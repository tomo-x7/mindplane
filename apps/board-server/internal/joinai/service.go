package joinai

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
	"strconv"
	"sync"
	"time"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/agent"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/boardtools"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/chatrun"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/guestshare"
)

type Service struct {
	provider func() agent.Provider
	tools    bool
	writable bool
	mu       sync.Mutex
	sessions map[string]*session
	opening  int
	stopping bool
}

type session struct {
	remote  *remote
	chats   *chatrun.Service
	tools   *boardtools.Host
	handler http.Handler
	cancel  context.CancelFunc
	dir     string
}

func New(provider func() agent.Provider, tools, writable bool) *Service {
	return &Service{provider: provider, tools: tools, writable: writable, sessions: make(map[string]*session)}
}

func (service *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/join", service.join)
	mux.HandleFunc("/api/join/{id}/", service.route)
}

func (service *Service) join(w http.ResponseWriter, r *http.Request) {
	var input struct {
		URL string `json:"url"`
	}
	if !decode(w, r, &input, 64<<10) {
		return
	}
	provider := service.provider()
	if provider == nil {
		http.Error(w, "configure a local AI provider before joining", http.StatusPreconditionFailed)
		return
	}
	service.mu.Lock()
	if service.stopping || len(service.sessions)+service.opening >= 8 {
		service.mu.Unlock()
		http.Error(w, "guest session limit reached", http.StatusTooManyRequests)
		return
	}
	service.opening++
	service.mu.Unlock()

	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(45 * time.Second))
	ctx, cancel := context.WithTimeout(r.Context(), 38*time.Second)
	defer cancel()
	remote, err := openRemote(ctx, input.URL)
	service.mu.Lock()
	service.opening--
	if err != nil {
		service.mu.Unlock()
		http.Error(w, "could not connect using this invitation", http.StatusBadGateway)
		return
	}
	if service.stopping {
		service.mu.Unlock()
		remote.leave()
		http.Error(w, "guest service is stopping", http.StatusServiceUnavailable)
		return
	}
	id := rand.Text()
	var tools *boardtools.Host
	var toolAccess *chatrun.BoardTools
	if service.tools {
		tools, err = boardtools.OpenGuest(remote, service.writable)
		if err != nil {
			service.mu.Unlock()
			remote.leave()
			http.Error(w, "guest board tools could not start", http.StatusInternalServerError)
			return
		}
		toolAccess = &chatrun.BoardTools{Grant: tools.GrantObserved, Writable: service.writable}
	}
	lifetime, done := context.WithDeadline(context.Background(), remote.info.Expires)
	active := &session{remote: remote, chats: chatrun.New(remote, provider, toolAccess), cancel: done, tools: tools}
	if dir, err := os.MkdirTemp("", "mindplane-guest-sessions-"); err == nil {
		active.dir = dir
		active.chats.LoadNativeSessions(filepath.Join(dir, "ai-sessions.json"))
	}
	active.handler = active.routes()
	service.sessions[id] = active
	service.mu.Unlock()

	go service.watch(lifetime, id, active)
	reply(w, http.StatusCreated, map[string]string{"id": id})
}

func (service *Service) watch(ctx context.Context, id string, active *session) {
	tick := time.NewTicker(6 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			service.end(id, false)
			return
		case <-tick.C:
			probe, cancel := context.WithTimeout(ctx, 12*time.Second)
			_, status, _ := active.remote.request(probe, "info", nil)
			cancel()
			if status == http.StatusUnauthorized || status == http.StatusForbidden {
				service.end(id, false)
				return
			}
		}
	}
}

func (service *Service) route(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	service.mu.Lock()
	active := service.sessions[id]
	service.mu.Unlock()
	if active == nil {
		http.Error(w, "guest session ended", http.StatusUnauthorized)
		return
	}
	prefix := "/api/join/" + id
	if r.Method == http.MethodDelete && r.URL.Path == prefix+"/api/session" {
		service.end(id, true)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	active.chats.SetProvider(service.provider())
	http.StripPrefix(prefix, active.handler).ServeHTTP(w, r)
}

func (service *Service) end(id string, leave bool) {
	service.mu.Lock()
	active := service.sessions[id]
	delete(service.sessions, id)
	service.mu.Unlock()
	if active == nil {
		return
	}
	active.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	active.chats.Stop(ctx)
	if active.dir != "" {
		os.RemoveAll(active.dir)
	}
	if active.tools != nil {
		active.tools.Close()
	}
	if leave {
		active.remote.leave()
	} else {
		active.remote.close()
	}
}

func (service *Service) Close() {
	service.mu.Lock()
	service.stopping = true
	var ids []string
	for id := range service.sessions {
		ids = append(ids, id)
	}
	service.mu.Unlock()
	var finished sync.WaitGroup
	for _, id := range ids {
		finished.Go(func() { service.end(id, true) })
	}
	finished.Wait()
}

func (active *session) routes() *http.ServeMux {
	mux := http.NewServeMux()
	active.chats.Register(mux)
	mux.HandleFunc("GET /api/session", active.forward("info"))
	mux.HandleFunc("GET /api/revision", active.forward("revision"))
	mux.HandleFunc("GET /api/board", active.forward("board"))
	mux.HandleFunc("PUT /api/board", active.forward("save"))
	mux.HandleFunc("PATCH /api/board", active.forward("patch"))
	mux.HandleFunc("POST /api/presence", active.forward("presence"))
	mux.HandleFunc("POST /api/contribution", active.contribute)
	return mux
}

func (active *session) forward(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		operation := op
		var body []byte
		if op == "board" && r.URL.Query().Has("since") {
			since, err := strconv.ParseUint(r.URL.Query().Get("since"), 10, 53)
			if err != nil {
				http.Error(w, "invalid board revision", http.StatusBadRequest)
				return
			}
			operation, body = "delta", strconv.AppendUint(nil, since, 10)
		}
		timeout := 12 * time.Second
		if op == "board" || op == "save" || op == "patch" {
			board.AllowTransfer(w)
			timeout = board.TransferTimeout
		}
		if op == "save" || op == "patch" || op == "presence" {
			media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if media != "application/json" {
				http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
				return
			}
			var err error
			limit := int64(board.MaxSnapshotBytes)
			if op == "presence" {
				limit = 8192
			}
			body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
			if err != nil || !json.Valid(body) {
				var limit *http.MaxBytesError
				if errors.As(err, &limit) {
					http.Error(w, "request exceeds size limit", http.StatusRequestEntityTooLarge)
					return
				}
				http.Error(w, "invalid request body", http.StatusBadRequest)
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		out, status, err := active.remote.request(ctx, operation, body)
		if err != nil || status < 100 || status >= 600 {
			http.Error(w, "host is not reachable", http.StatusBadGateway)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if json.Valid(out) {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		w.Write(out)
	}
}

func (active *session) contribute(w http.ResponseWriter, r *http.Request) {
	var input guestshare.ChatRequest
	if !decode(w, r, &input, 4096) {
		return
	}
	if input.Action != "create" && input.Action != "place" && input.Action != "context" {
		http.Error(w, "invalid contribution", http.StatusBadRequest)
		return
	}
	result, err := active.remote.chat(input)
	if err != nil {
		http.Error(w, "host did not save the contribution", http.StatusBadGateway)
		return
	}
	if input.Action == "context" || input.Action == "create" {
		reply(w, http.StatusOK, result)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func decode(w http.ResponseWriter, r *http.Request, value any, limit int64) bool {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	var extra json.RawMessage
	if decoder.Decode(value) != nil || decoder.Decode(&extra) != io.EOF {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return false
	}
	return true
}

func reply(w http.ResponseWriter, status int, out any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(out)
}
