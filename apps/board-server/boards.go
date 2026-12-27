package boardserver

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/agent"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/boardtools"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/chatrun"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/disk"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/guestshare"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/ownerauth"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/peerboard"
)

var boardID = regexp.MustCompile(`^[A-Z2-7]{26}$`)

type boardListing struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type boardOptions struct {
	gate              *ownerauth.Gate
	web               http.Handler
	secure            bool
	tools, writes     bool
	peer              bool
	signaling         string
	guestWeb          string
	signalCreateToken string
	ice               peerboard.ICEOptions
	aiLimit           *chatrun.RunLimit
}

type boardRuntime struct {
	owner  *http.ServeMux
	routes *http.ServeMux
	share  *guestshare.Share
	peers  *peerboard.Hub
	tools  *boardtools.Host
	chats  *chatrun.Service
}

func (runtime *boardRuntime) close(ctx context.Context) {
	if runtime.chats != nil {
		runtime.chats.Stop(ctx)
	}
	if runtime.share != nil {
		runtime.share.Close()
	}
	if runtime.peers != nil {
		runtime.peers.Close()
	}
	if runtime.tools != nil {
		runtime.tools.Close()
	}
}

func openBoardRuntime(path, legacy, scope string, params boardOptions, provider agent.Provider) (_ *boardRuntime, err error) {
	store, err := board.Open(path, legacy)
	if err != nil {
		return nil, err
	}
	app := &boardRuntime{owner: http.NewServeMux(), routes: http.NewServeMux()}
	defer func() {
		if err != nil {
			app.close(context.Background())
		}
	}()
	var tools *chatrun.BoardTools
	if params.tools {
		app.tools, err = boardtools.Open(store, params.writes)
		if err != nil {
			return nil, err
		}
		tools = &chatrun.BoardTools{Grant: app.tools.GrantObserved, Writable: params.writes}
		app.tools.Register(app.owner)
	}
	app.chats = chatrun.NewWithLimit(store, provider, tools, params.aiLimit)
	app.chats.LoadNativeSessions(filepath.Join(filepath.Dir(path), "ai-sessions.json"))
	app.chats.Register(app.owner)
	app.share = guestshare.NewAt(store, params.secure, scope)
	if app.tools != nil {
		app.tools.PublishPointers(app.share.ShareHostPointer)
	}
	app.share.OnChatUpdate(app.chats.Notify)
	app.share.RegisterOwner(app.owner)
	app.routes.Handle("/api/guest/", app.share.GuestHandler())
	app.owner.Handle("/api/board", store)
	app.owner.HandleFunc("/api/board/archive", store.Download)
	app.owner.HandleFunc("GET /api/board/backup", store.DownloadBackup)
	store.RegisterRestore(app.owner, func(replace func() error) error {
		return app.share.ReplaceBoard(func() error { return app.chats.ReplaceBoard(replace) })
	})
	app.owner.HandleFunc("GET /api/diagnostics", func(w http.ResponseWriter, r *http.Request) {
		writeBoardJSON(w, http.StatusOK, struct {
			Storage board.StorageStatus `json:"storage"`
			AI      chatrun.RunStatus   `json:"ai"`
			WebRTC  bool                `json:"webrtc"`
			Relay   bool                `json:"relay"`
		}{store.StorageStatus(), app.chats.RunStatus(), params.peer, params.signaling != ""})
	})
	app.owner.Handle("/", params.web)
	if params.peer {
		settings, ice, err := peerboard.OpenICESettings(filepath.Join(filepath.Dir(path), "network.json"), params.ice)
		if err != nil {
			return nil, err
		}
		app.peers = peerboard.New(store, app.share, ice)
		app.peers.Register(app.routes)
		settings.RegisterOwner(app.owner, app.peers)
		if params.signaling != "" {
			relay, err := peerboard.NewRelay(app.peers, params.signaling, params.guestWeb, params.signalCreateToken)
			if err != nil {
				return nil, err
			}
			app.share.UseRelay(relay.Invite)
		}
	}
	return app, nil
}

type boards struct {
	mu       sync.Mutex
	root     string
	params   boardOptions
	provider agent.Provider
	entries  []boardListing
	loaded   map[string]*boardRuntime
	closed   bool
}

func openBoards(mainPath, legacy string, params boardOptions, provider agent.Provider) (*boards, error) {
	catalog := &boards{
		root: filepath.Join(filepath.Dir(mainPath), "boards"), params: params, provider: provider,
		entries: []boardListing{}, loaded: make(map[string]*boardRuntime),
	}
	data, err := os.ReadFile(filepath.Join(catalog.root, "index.json"))
	if err == nil {
		if err := json.Unmarshal(data, &catalog.entries); err != nil {
			return nil, err
		}
		seen := make(map[string]bool)
		for _, entry := range catalog.entries {
			if !boardID.MatchString(entry.ID) || seen[entry.ID] || !validBoardTitle(entry.Title) {
				return nil, errors.New("invalid local board catalog")
			}
			seen[entry.ID] = true
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	primary, err := openBoardRuntime(mainPath, legacy, "", params, provider)
	if err != nil {
		return nil, err
	}
	catalog.loaded[""] = primary
	return catalog, nil
}

func validBoardTitle(title string) bool {
	return strings.TrimSpace(title) != "" && len(title) <= 512 && !strings.ContainsAny(title, "\x00\r\n")
}

func (catalog *boards) register(owner *http.ServeMux, routes *http.ServeMux) {
	owner.HandleFunc("GET /api/boards", func(w http.ResponseWriter, r *http.Request) {
		catalog.mu.Lock()
		list := append([]boardListing{{ID: "", Title: "メインボード"}}, catalog.entries...)
		catalog.mu.Unlock()
		writeBoardJSON(w, http.StatusOK, list)
	})
	owner.HandleFunc("POST /api/boards", catalog.create)
	routes.Handle("/boards/{board}/", http.HandlerFunc(catalog.serveBoard))
}

func (catalog *boards) create(w http.ResponseWriter, r *http.Request) {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	var input struct{ Title string }
	var extra json.RawMessage
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(&extra) != io.EOF || !validBoardTitle(input.Title) {
		http.Error(w, "invalid board name", http.StatusBadRequest)
		return
	}
	entry, err := catalog.add(strings.TrimSpace(input.Title))
	if err != nil {
		http.Error(w, "could not create board", http.StatusInternalServerError)
		return
	}
	writeBoardJSON(w, http.StatusCreated, entry)
}

func (catalog *boards) add(title string) (boardListing, error) {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if catalog.closed {
		return boardListing{}, errors.New("board server is stopping")
	}
	entry := boardListing{ID: rand.Text(), Title: title}
	next := append(catalog.entries, entry)
	data, err := json.Marshal(next)
	if err != nil {
		return boardListing{}, err
	}
	if err := disk.WriteAtomic(filepath.Join(catalog.root, "index.json"), data); err != nil {
		return boardListing{}, err
	}
	catalog.entries = next
	return entry, nil
}

func (catalog *boards) serveBoard(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("board")
	handler, err := catalog.load(id)
	if errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "board could not be opened", http.StatusServiceUnavailable)
		return
	}
	http.StripPrefix("/boards/"+id, handler).ServeHTTP(w, r)
}

func (catalog *boards) load(id string) (http.Handler, error) {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if catalog.closed {
		return nil, errors.New("board server is stopping")
	}
	if app, ok := catalog.loaded[id]; ok {
		return app.routes, nil
	}
	for _, entry := range catalog.entries {
		if entry.ID != id {
			continue
		}
		app, err := openBoardRuntime(filepath.Join(catalog.root, id, "board.mindplane"), "", "/boards/"+id, catalog.params, catalog.provider)
		if err != nil {
			return nil, err
		}
		app.routes.Handle("/", catalog.params.gate.Guard(app.owner))
		catalog.loaded[id] = app
		return app.routes, nil
	}
	return nil, os.ErrNotExist
}

func (catalog *boards) selectProvider(provider agent.Provider) {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	catalog.provider = provider
	for _, app := range catalog.loaded {
		app.chats.SetProvider(provider)
	}
}

func (catalog *boards) currentProvider() agent.Provider {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	return catalog.provider
}

func (catalog *boards) close(ctx context.Context) {
	catalog.mu.Lock()
	if catalog.closed {
		catalog.mu.Unlock()
		return
	}
	catalog.closed = true
	apps := catalog.loaded
	catalog.mu.Unlock()
	var shutdown sync.WaitGroup
	for _, app := range apps {
		shutdown.Go(func() { app.close(ctx) })
	}
	shutdown.Wait()
}

func writeBoardJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}
