package guestshare

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"sync"
	"time"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
)

const (
	inviteLife     = 15 * time.Minute
	sessionLife    = 2 * time.Hour
	maxInvitations = 32
)

type Invitation struct {
	ID              string    `json:"id"`
	Role            string    `json:"role"`
	ShareDiscussion bool      `json:"shareDiscussion"`
	AllowAI         bool      `json:"allowAI,omitempty"`
	Expires         time.Time `json:"expires"`
	Joined          bool      `json:"joined"`
}

type grant struct {
	info    Invitation
	token   [32]byte
	cleanup func()
}

type RelayInvitation struct {
	URL      string `json:"url"`
	GuestWeb string `json:"guestWeb"`
	Room     string `json:"room"`
	Token    string `json:"token"`
}

type RelayIssuer func(context.Context, string) (RelayInvitation, func(), error)

type session struct {
	grant *grant
	done  chan struct{}
}

// Share grants short-lived access to the current host board through direct
// HTTP(S). Credentials are separate from Owner authentication and board data.
type Share struct {
	board       *board.Store
	secure      bool
	base        string
	mu          sync.Mutex
	invites     map[string]*grant
	sessions    map[[32]byte]*session
	pointers    map[string]pointerState
	aiPointers  map[string]pointerState
	done        chan struct{}
	relay       RelayIssuer
	chatUpdates func(string)
}

func New(store *board.Store, secure bool) *Share {
	return NewAt(store, secure, "")
}

func NewAt(store *board.Store, secure bool, base string) *Share {
	return &Share{
		board: store, secure: secure, base: base, invites: make(map[string]*grant), sessions: make(map[[32]byte]*session),
		pointers: make(map[string]pointerState), done: make(chan struct{}), chatUpdates: func(string) {},
	}
}

func (share *Share) OnChatUpdate(fn func(string)) { share.chatUpdates = fn }

// ReplaceBoard excludes concurrent guest requests and revokes all invitations
// after a successful replacement. Those invitations only cover the old board.
func (share *Share) ReplaceBoard(replace func() error) error {
	share.mu.Lock()
	defer share.mu.Unlock()
	owners := make(map[string]bool)
	for id, invite := range share.invites {
		if invite.info.AllowAI && invite.info.Joined {
			owners[id] = true
		}
	}
	if share.board.HasRunningGuestTurn(owners) {
		return board.ErrTurnActive
	}
	if err := replace(); err != nil {
		return err
	}
	for id := range share.invites {
		share.dropLocked(id)
	}
	clear(share.pointers)
	clear(share.aiPointers)
	return nil
}

func (share *Share) RegisterOwner(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/share/invitations", share.list)
	mux.HandleFunc("POST /api/share/invitations", share.create)
	mux.HandleFunc("DELETE /api/share/invitations/{id}", share.revoke)
	mux.HandleFunc("GET /api/share/events", share.ownerEvents)
	mux.HandleFunc("POST /api/share/presence", share.presence(true))
}

func (share *Share) GuestHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/guest/join", share.join)
	mux.HandleFunc("GET /api/guest/session", share.info)
	mux.HandleFunc("GET /api/guest/board", share.read)
	mux.HandleFunc("GET /api/guest/revision", share.revision)
	mux.HandleFunc("PUT /api/guest/board", share.save)
	mux.HandleFunc("PATCH /api/guest/board", share.save)
	mux.HandleFunc("POST /api/guest/chat", share.chat)
	mux.HandleFunc("POST /api/guest/tools", share.tools)
	mux.HandleFunc("POST /api/guest/presence", share.presence(false))
	mux.HandleFunc("GET /api/guest/events", share.guestEvents)
	mux.HandleFunc("DELETE /api/guest/session", share.leave)
	return mux
}

func (share *Share) cookieName() string {
	if share.secure {
		return "__Secure-mindplane_guest"
	}
	return "mindplane_guest"
}

func (share *Share) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Role            string `json:"role"`
		ShareDiscussion bool   `json:"shareDiscussion"`
		AllowAI         bool   `json:"allowAI"`
	}
	if !readRequest(w, r, &in) {
		return
	}
	if in.Role != "viewer" && in.Role != "editor" {
		http.Error(w, "expected viewer or editor role", http.StatusBadRequest)
		return
	}
	if in.AllowAI && in.Role != "editor" {
		http.Error(w, "guest AI requires an editor invitation", http.StatusBadRequest)
		return
	}

	token := rand.Text() + rand.Text()
	share.mu.Lock()
	share.purgeLocked()
	if len(share.invites) >= maxInvitations {
		share.mu.Unlock()
		http.Error(w, "invitation limit reached", http.StatusConflict)
		return
	}
	info := Invitation{ID: rand.Text(), Role: in.Role, ShareDiscussion: in.ShareDiscussion, AllowAI: in.AllowAI, Expires: time.Now().Add(inviteLife)}
	issued := &grant{info: info, token: sha256.Sum256([]byte(token))}
	share.invites[info.ID] = issued
	share.mu.Unlock()

	var signal *RelayInvitation
	if share.relay != nil {
		relay, cleanup, err := share.relay(r.Context(), info.ID)
		if err != nil {
			share.mu.Lock()
			share.dropLocked(info.ID)
			share.mu.Unlock()
			http.Error(w, "could not open signaling room", http.StatusBadGateway)
			return
		}
		share.mu.Lock()
		if share.invites[info.ID] != issued {
			share.mu.Unlock()
			cleanup()
			http.Error(w, "invitation ended", http.StatusConflict)
			return
		}
		issued.cleanup = cleanup
		share.mu.Unlock()
		signal = &relay
	}
	respond(w, http.StatusCreated, struct {
		Invitation
		Token string           `json:"token"`
		Relay *RelayInvitation `json:"relay,omitempty"`
	}{info, token, signal})
}

func (share *Share) UseRelay(issuer RelayIssuer) { share.relay = issuer }

func (share *Share) list(w http.ResponseWriter, r *http.Request) {
	share.mu.Lock()
	share.purgeLocked()
	result := make([]Invitation, 0, len(share.invites))
	for _, grant := range share.invites {
		result = append(result, grant.info)
	}
	share.mu.Unlock()
	respond(w, http.StatusOK, result)
}

func (share *Share) join(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
		Mode  string `json:"mode"`
	}
	if !readRequest(w, r, &in) {
		return
	}
	peer, ok := share.PeerJoinMode(in.Token, "", in.Mode)
	if !ok {
		http.Error(w, "invitation is unavailable", http.StatusUnauthorized)
		return
	}
	http.SetCookie(w, peer.Cookie)
	respond(w, http.StatusCreated, peer.Info)
}

func (share *Share) authorizeLocked(r *http.Request) (*session, [32]byte) {
	cookie, err := r.Cookie(share.cookieName())
	if err != nil || len(cookie.Value) < 32 || len(cookie.Value) > 128 {
		return nil, [32]byte{}
	}
	hash := sha256.Sum256([]byte(cookie.Value))
	active := share.sessions[hash]
	if active != nil && !active.grant.info.Expires.After(time.Now()) {
		share.dropLocked(active.grant.info.ID)
		return nil, hash
	}
	return active, hash
}

func (share *Share) info(w http.ResponseWriter, r *http.Request) {
	share.mu.Lock()
	active, _ := share.authorizeLocked(r)
	var info Invitation
	if active != nil {
		info = active.grant.info
	}
	share.mu.Unlock()
	if active == nil {
		http.Error(w, "guest session required", http.StatusUnauthorized)
		return
	}
	respond(w, http.StatusOK, info)
}

func (share *Share) read(w http.ResponseWriter, r *http.Request) {
	share.mu.Lock()
	active, _ := share.authorizeLocked(r)
	if active == nil {
		share.mu.Unlock()
		http.Error(w, "guest session required", http.StatusUnauthorized)
		return
	}
	if r.URL.Query().Has("since") {
		actor := board.GuestActor{ID: active.grant.info.ID, Discussion: active.grant.info.ShareDiscussion}
		result, _, err := share.board.Delta(r.URL.Query().Get("since"), &actor)
		share.mu.Unlock()
		board.WriteDelta(w, result, err)
		return
	}
	state := share.board.GuestBoard(active.grant.info.ShareDiscussion, active.grant.info.ID)
	share.mu.Unlock()
	board.AllowTransfer(w)
	respond(w, http.StatusOK, state)
}

func (share *Share) revision(w http.ResponseWriter, r *http.Request) {
	if _, ok := share.PeerGuest(r); !ok {
		http.Error(w, "guest session required", http.StatusUnauthorized)
		return
	}
	rev, _ := share.board.WatchCanvas()
	respond(w, http.StatusOK, map[string]uint64{"revision": rev})
}

func (share *Share) save(w http.ResponseWriter, r *http.Request) {
	share.mu.Lock()
	active, _ := share.authorizeLocked(r)
	share.mu.Unlock()
	if active == nil {
		http.Error(w, "guest session required", http.StatusUnauthorized)
		return
	}
	if active.grant.info.Role != "editor" {
		http.Error(w, "invitation is read-only", http.StatusForbidden)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	board.AllowTransfer(w)
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, board.MaxSnapshotBytes))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			http.Error(w, "board exceeds size limit", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "could not read board", http.StatusBadRequest)
		}
		return
	}
	share.mu.Lock()
	current, _ := share.authorizeLocked(r)
	if current != active {
		share.mu.Unlock()
		http.Error(w, "guest session ended", http.StatusUnauthorized)
		return
	}
	var revision uint64
	if r.Method == http.MethodPatch {
		revision, err = share.board.ApplyPatch(data, "", true)
	} else {
		revision, err = share.board.SaveGuest(data)
	}
	share.mu.Unlock()
	switch {
	case errors.Is(err, board.ErrRevisionConflict):
		http.Error(w, "board revision conflict", http.StatusConflict)
	case errors.Is(err, board.ErrBoardTooLarge):
		http.Error(w, "board exceeds size limit", http.StatusRequestEntityTooLarge)
	case errors.Is(err, board.ErrGuestSnapshot):
		http.Error(w, "invalid board snapshot", http.StatusBadRequest)
	case err != nil:
		http.Error(w, "could not save board", http.StatusInternalServerError)
	default:
		respond(w, http.StatusOK, map[string]uint64{"revision": revision})
	}
}

func (share *Share) revoke(w http.ResponseWriter, r *http.Request) {
	share.mu.Lock()
	id := r.PathValue("id")
	_, found := share.invites[id]
	if found {
		share.dropLocked(id)
	}
	share.mu.Unlock()
	if !found {
		http.Error(w, "invitation not found", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (share *Share) leave(w http.ResponseWriter, r *http.Request) {
	share.mu.Lock()
	active, _ := share.authorizeLocked(r)
	if active != nil {
		share.dropLocked(active.grant.info.ID)
	}
	share.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name: share.cookieName(), Path: share.base + "/api/guest/", HttpOnly: true, Secure: share.secure, SameSite: http.SameSiteStrictMode, MaxAge: -1,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (share *Share) purgeLocked() {
	now := time.Now()
	for id, grant := range share.invites {
		if !grant.info.Expires.After(now) {
			share.dropLocked(id)
		}
	}
}

func (share *Share) dropLocked(id string) {
	grant := share.invites[id]
	delete(share.invites, id)
	delete(share.pointers, id)
	delete(share.aiPointers, "guest-ai:"+id)
	if grant != nil && grant.cleanup != nil {
		go grant.cleanup()
	}
	for hash, active := range share.sessions {
		if active.grant.info.ID == id {
			close(active.done)
			delete(share.sessions, hash)
		}
	}
	if grant != nil && grant.info.AllowAI && grant.info.Joined {
		if changed, err := share.board.EndGuestChats(id); err == nil {
			for _, chat := range changed {
				share.chatUpdates(chat)
			}
		} else {
			log.Printf("end guest chats: %v", err)
		}
	}
}

func (share *Share) ownerEvents(w http.ResponseWriter, r *http.Request) {
	watch := share.board.WatchGuestEdits
	if r.URL.Query().Get("canvas") == "1" {
		watch = share.board.WatchCanvas
	}
	stream(w, r, share.done, watch)
}

func (share *Share) guestEvents(w http.ResponseWriter, r *http.Request) {
	share.mu.Lock()
	active, _ := share.authorizeLocked(r)
	share.mu.Unlock()
	if active == nil {
		http.Error(w, "guest session required", http.StatusUnauthorized)
		return
	}
	expiry := time.NewTimer(time.Until(active.grant.info.Expires))
	defer expiry.Stop()
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		select {
		case <-r.Context().Done():
		case <-active.done:
		case <-expiry.C:
		}
	}()
	stream(w, r, gone, share.board.WatchCanvas)
}

func stream(w http.ResponseWriter, r *http.Request, ended <-chan struct{}, watch func() (uint64, <-chan struct{})) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	response := http.NewResponseController(w)
	send := func(data string) error {
		response.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.WriteString(w, data); err != nil {
			return err
		}
		return response.Flush()
	}
	revision, changed := watch()
	if send(fmt.Sprintf("data: %d\n\n", revision)) != nil {
		return
	}
	ping := time.NewTicker(12 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-changed:
			revision, changed = watch()
			if send(fmt.Sprintf("data: %d\n\n", revision)) != nil {
				return
			}
		case <-ping.C:
			if send(": keepalive\n\n") != nil {
				return
			}
		case <-ended:
			return
		case <-r.Context().Done():
			return
		}
	}
}

func readRequest(w http.ResponseWriter, r *http.Request, to any) bool {
	return readLimited(w, r, to, 4096)
}

func readLimited(w http.ResponseWriter, r *http.Request, to any, limit int64) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if decoder.Decode(to) != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return false
	}
	var extra json.RawMessage
	if decoder.Decode(&extra) != io.EOF {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return false
	}
	return true
}

func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

// PeerGuest is a board-scoped session for a trusted, local peer bridge.
type PeerGuest struct {
	Cookie  *http.Cookie
	Done    <-chan struct{}
	Expires time.Time
	Info    Invitation
}

func (share *Share) PeerGuest(r *http.Request) (PeerGuest, bool) {
	share.mu.Lock()
	defer share.mu.Unlock()
	active, _ := share.authorizeLocked(r)
	if active == nil {
		return PeerGuest{}, false
	}
	cookie, _ := r.Cookie(share.cookieName())
	return PeerGuest{Cookie: cookie, Done: active.done, Expires: active.grant.info.Expires, Info: active.grant.info}, true
}

func (share *Share) Close() {
	share.mu.Lock()
	defer share.mu.Unlock()
	select {
	case <-share.done:
		return
	default:
		close(share.done)
	}
	for id := range share.invites {
		share.dropLocked(id)
	}
}

func (share *Share) PeerJoin(raw, invitationID string) (PeerGuest, bool) {
	return share.PeerJoinMode(raw, invitationID, "")
}

func (share *Share) PeerJoinMode(raw, invitationID, mode string) (PeerGuest, bool) {
	if len(raw) < 32 || len(raw) > 128 {
		return PeerGuest{}, false
	}
	if mode != "" && mode != "own-ai" {
		return PeerGuest{}, false
	}
	digest := sha256.Sum256([]byte(raw))
	share.mu.Lock()
	defer share.mu.Unlock()
	share.purgeLocked()
	for id, grant := range share.invites {
		if (invitationID != "" && id != invitationID) || grant.info.Joined || grant.token != digest {
			continue
		}
		if mode == "own-ai" && !grant.info.AllowAI {
			return PeerGuest{}, false
		}
		grant.info.Joined = true
		grant.info.Expires = time.Now().Add(sessionLife)
		token := rand.Text() + rand.Text()
		active := &session{grant: grant, done: make(chan struct{})}
		share.sessions[sha256.Sum256([]byte(token))] = active
		cookie := &http.Cookie{
			Name: share.cookieName(), Value: token, Path: share.base + "/api/guest/", Expires: grant.info.Expires,
			Secure: share.secure, HttpOnly: true, SameSite: http.SameSiteStrictMode,
		}
		return PeerGuest{Cookie: cookie, Done: active.done, Expires: grant.info.Expires, Info: grant.info}, true
	}
	return PeerGuest{}, false
}

// PeerResume uses the already issued guest session, not the one-time invite.
func (share *Share) PeerResume(token, inviteID string) (PeerGuest, bool) {
	if len(token) < 32 || len(token) > 128 {
		return PeerGuest{}, false
	}
	share.mu.Lock()
	defer share.mu.Unlock()
	share.purgeLocked()
	active := share.sessions[sha256.Sum256([]byte(token))]
	if active == nil || active.grant.info.ID != inviteID {
		return PeerGuest{}, false
	}
	cookie := &http.Cookie{Name: share.cookieName(), Value: token}
	return PeerGuest{Cookie: cookie, Done: active.done, Expires: active.grant.info.Expires, Info: active.grant.info}, true
}
