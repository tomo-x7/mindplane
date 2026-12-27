package peerboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/guestshare"
)

const (
	channelName       = "mindplane-board"
	channelProto      = "mindplane.board.v1"
	chunkSize         = 12 << 10
	maxMessage        = board.MaxSnapshotBytes + (1 << 10)
	maxControlMessage = 1 << 20
)

type request struct {
	ID   uint64          `json:"id"`
	Op   string          `json:"op"`
	Data json.RawMessage `json:"data,omitempty"`
}

type response struct {
	ID       uint64          `json:"id,omitempty"`
	Status   int             `json:"status,omitempty"`
	Data     json.RawMessage `json:"data,omitempty"`
	Revision *uint64         `json:"revision,omitempty"`
}

// Hub terminates peer connections on the authoritative Board Server.
type Hub struct {
	share   *guestshare.Share
	board   *board.Store
	api     *webrtc.API
	handler http.Handler
	ice     []webrtc.ICEServer

	mu    sync.Mutex
	peers map[*link]struct{}
	done  chan struct{}
}

type link struct {
	hub        *Hub
	conn       *webrtc.PeerConnection
	guest      guestshare.PeerGuest
	invitation string
	authorized chan struct{}
	done       chan struct{}
	once       sync.Once

	send sync.Mutex
	recv sync.Mutex
	body bytes.Buffer
}

func New(store *board.Store, share *guestshare.Share, ice []webrtc.ICEServer) *Hub {
	var settings webrtc.SettingEngine
	settings.SetIncludeLoopbackCandidate(true)
	return &Hub{board: store, api: webrtc.NewAPI(webrtc.WithSettingEngine(settings)),
		share: share, handler: share.GuestHandler(), ice: ice, peers: make(map[*link]struct{}), done: make(chan struct{})}
}

func (hub *Hub) iceServers() []webrtc.ICEServer {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return append([]webrtc.ICEServer{}, hub.ice...)
}

func (hub *Hub) setICE(ice []webrtc.ICEServer) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	hub.ice = ice
}

func (hub *Hub) Close() {
	hub.mu.Lock()
	select {
	case <-hub.done:
		hub.mu.Unlock()
		return
	default:
		close(hub.done)
	}
	all := make([]*link, 0, len(hub.peers))
	for peer := range hub.peers {
		all = append(all, peer)
	}
	hub.mu.Unlock()
	for _, peer := range all {
		peer.close()
	}
}

func (hub *Hub) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/guest/rtc", hub.info)
	mux.HandleFunc("POST /api/guest/rtc/offer", hub.offer)
}

func (hub *Hub) info(w http.ResponseWriter, r *http.Request) {
	if _, ok := hub.share.PeerGuest(r); !ok {
		http.Error(w, "guest session required", http.StatusUnauthorized)
		return
	}
	ice := hub.iceServers()
	writeJSON(w, struct {
		Servers []webrtc.ICEServer `json:"iceServers"`
	}{ice})
}

func (hub *Hub) offer(w http.ResponseWriter, r *http.Request) {
	guest, ok := hub.share.PeerGuest(r)
	if !ok {
		http.Error(w, "guest session required", http.StatusUnauthorized)
		return
	}
	var offer webrtc.SessionDescription
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if err := decoder.Decode(&offer); err != nil || offer.Type != webrtc.SDPTypeOffer || offer.SDP == "" {
		http.Error(w, "invalid WebRTC offer", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	answer, err := hub.Accept(ctx, guest, offer)
	if err != nil {
		http.Error(w, "WebRTC negotiation could not finish", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, answer)
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(value)
}

func (hub *Hub) Accept(ctx context.Context, guest guestshare.PeerGuest, offer webrtc.SessionDescription) (*webrtc.SessionDescription, error) {
	return hub.accept(ctx, guest, "", offer, hub.iceServers())
}

func (hub *Hub) AcceptRelay(ctx context.Context, invitation string, offer webrtc.SessionDescription) (*webrtc.SessionDescription, error) {
	return hub.accept(ctx, guestshare.PeerGuest{}, invitation, offer, hub.iceServers())
}

func (hub *Hub) accept(ctx context.Context, guest guestshare.PeerGuest, invitation string, offer webrtc.SessionDescription, ice []webrtc.ICEServer) (*webrtc.SessionDescription, error) {
	hub.mu.Lock()
	select {
	case <-hub.done:
		hub.mu.Unlock()
		return nil, errors.New("peer listener is stopping")
	default:
	}
	if len(hub.peers) >= 32 {
		hub.mu.Unlock()
		return nil, errors.New("peer limit reached")
	}
	conn, err := hub.api.NewPeerConnection(webrtc.Configuration{ICEServers: ice})
	if err != nil {
		hub.mu.Unlock()
		return nil, err
	}
	peer := &link{hub: hub, conn: conn, guest: guest, invitation: invitation, done: make(chan struct{}), authorized: make(chan struct{})}
	if guest.Cookie != nil {
		close(peer.authorized)
	}
	hub.peers[peer] = struct{}{}
	hub.mu.Unlock()

	opened := make(chan struct{})
	var once sync.Once
	conn.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() != channelName || dc.Protocol() != channelProto || !dc.Ordered() {
			dc.Close()
			return
		}
		use := false
		once.Do(func() { use = true })
		if !use {
			dc.Close()
			return
		}
		queue := make(chan request, 4)
		dc.OnOpen(func() {
			close(opened)
			go peer.serve(dc, queue)
			go func() {
				timer := time.NewTimer(8 * time.Second)
				defer timer.Stop()
				select {
				case <-peer.authorized:
					peer.watch(dc)
				case <-timer.C:
					peer.close()
				case <-peer.done:
				}
			}()
		})
		dc.OnClose(func() { go peer.close() })
		dc.OnMessage(func(message webrtc.DataChannelMessage) {
			if message.IsString || !peer.read(message.Data, queue) {
				go peer.close()
			}
		})
	})
	conn.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			go peer.close()
		}
	})

	ok := false
	defer func() {
		if !ok {
			peer.close()
		}
	}()
	if err := conn.SetRemoteDescription(offer); err != nil {
		return nil, err
	}
	answer, err := conn.CreateAnswer(nil)
	if err != nil {
		return nil, err
	}
	candidates := webrtc.GatheringCompletePromise(conn)
	if err := conn.SetLocalDescription(answer); err != nil {
		return nil, err
	}
	select {
	case <-candidates:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-peer.done:
		return nil, errors.New("peer closed during negotiation")
	}
	local := conn.LocalDescription()
	if local == nil {
		return nil, errors.New("local SDP is missing")
	}
	ok = true
	go func() {
		timer := time.NewTimer(20 * time.Second)
		defer timer.Stop()
		select {
		case <-opened:
		case <-peer.done:
		case <-timer.C:
			peer.close()
		}
	}()
	return local, nil
}

func (peer *link) close() {
	peer.once.Do(func() {
		close(peer.done)
		peer.hub.mu.Lock()
		delete(peer.hub.peers, peer)
		peer.hub.mu.Unlock()
		peer.conn.Close()
	})
}

func (peer *link) read(frame []byte, queue chan<- request) bool {
	peer.recv.Lock()
	defer peer.recv.Unlock()
	var message request
	limit := maxControlMessage
	select {
	case <-peer.authorized:
		if peer.guest.Info.Role == "editor" {
			limit = maxMessage
		}
	default:
	}
	complete, err := readFrame(&peer.body, frame, limit, &message)
	if err != nil {
		return false
	}
	if !complete {
		return true
	}
	if message.ID == 0 {
		return false
	}
	select {
	case queue <- message:
		return true
	default:
		return false
	}
}

func (peer *link) write(dc *webrtc.DataChannel, message response) error {
	data, err := json.Marshal(message)
	if err != nil || len(data) > maxMessage {
		return errors.New("peer message exceeds size limit")
	}
	peer.send.Lock()
	defer peer.send.Unlock()
	timeout := 8 * time.Second
	if len(data) > maxControlMessage {
		timeout = board.TransferTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return sendFrames(ctx, dc, peer.done, data)
}

func (peer *link) serve(dc *webrtc.DataChannel, queue <-chan request) {
	for {
		select {
		case <-peer.done:
			return
		case message := <-queue:
			reply := peer.dispatch(message)
			if peer.write(dc, reply) != nil {
				peer.close()
				return
			}
		}
	}
}

func (peer *link) watch(dc *webrtc.DataChannel) {
	expiry := time.NewTimer(time.Until(peer.guest.Expires))
	defer expiry.Stop()
	for {
		revision, changed := peer.hub.board.WatchCanvas()
		if peer.write(dc, response{Revision: &revision}) != nil {
			peer.close()
			return
		}
		select {
		case <-peer.done:
			return
		case <-peer.guest.Done:
			peer.close()
			return
		case <-expiry.C:
			peer.close()
			return
		case <-changed:
		}
	}
}

type memoryResponse struct {
	header http.Header
	status int
	buffer bytes.Buffer
}

func (writer *memoryResponse) Header() http.Header { return writer.header }
func (writer *memoryResponse) WriteHeader(status int) {
	if writer.status == 0 {
		writer.status = status
	}
}
func (writer *memoryResponse) Write(data []byte) (int, error) {
	writer.WriteHeader(http.StatusOK)
	if writer.buffer.Len()+len(data) > maxMessage {
		return 0, errors.New("peer response exceeds limit")
	}
	return writer.buffer.Write(data)
}

func (peer *link) dispatch(message request) response {
	if peer.guest.Cookie == nil {
		if (message.Op != "join" && message.Op != "resume") || peer.invitation == "" {
			return response{ID: message.ID, Status: http.StatusUnauthorized}
		}
		var credentials struct {
			Token string `json:"token"`
			Mode  string `json:"mode"`
		}
		if json.Unmarshal(message.Data, &credentials) != nil {
			return response{ID: message.ID, Status: http.StatusBadRequest}
		}
		var guest guestshare.PeerGuest
		var ok bool
		if message.Op == "resume" {
			guest, ok = peer.hub.share.PeerResume(credentials.Token, peer.invitation)
		} else {
			guest, ok = peer.hub.share.PeerJoinMode(credentials.Token, peer.invitation, credentials.Mode)
		}
		if !ok {
			return response{ID: message.ID, Status: http.StatusUnauthorized}
		}
		peer.guest = guest
		close(peer.authorized)
		data, _ := json.Marshal(struct {
			Session any    `json:"session"`
			Resume  string `json:"resume"`
		}{guest.Info, guest.Cookie.Value})
		return response{ID: message.ID, Status: http.StatusCreated, Data: data}
	}
	var method, path string
	switch message.Op {
	case "info":
		method, path = http.MethodGet, "/api/guest/session"
	case "board":
		method, path = http.MethodGet, "/api/guest/board"
	case "delta":
		var since *uint64
		if json.Unmarshal(message.Data, &since) != nil || since == nil {
			return response{ID: message.ID, Status: http.StatusBadRequest}
		}
		method, path = http.MethodGet, "/api/guest/board?since="+strconv.FormatUint(*since, 10)
	case "revision":
		method, path = http.MethodGet, "/api/guest/revision"
	case "save":
		method, path = http.MethodPut, "/api/guest/board"
	case "patch":
		method, path = http.MethodPatch, "/api/guest/board"
	case "chat":
		method, path = http.MethodPost, "/api/guest/chat"
	case "tools":
		method, path = http.MethodPost, "/api/guest/tools"
	case "presence":
		method, path = http.MethodPost, "/api/guest/presence"
	case "leave":
		method, path = http.MethodDelete, "/api/guest/session"
	default:
		return response{ID: message.ID, Status: http.StatusBadRequest}
	}
	req, err := http.NewRequest(method, "http://mindplane-internal"+path, bytes.NewReader(message.Data))
	if err != nil {
		return response{ID: message.ID, Status: http.StatusBadRequest}
	}
	req.AddCookie(peer.guest.Cookie)
	req.Header.Set("Content-Type", "application/json")
	out := &memoryResponse{header: make(http.Header)}
	peer.hub.handler.ServeHTTP(out, req)
	data := out.buffer.Bytes()
	if !json.Valid(data) {
		data, _ = json.Marshal(fmt.Sprint(out.status))
	}
	return response{ID: message.ID, Status: out.status, Data: data}
}

var _ io.Writer = (*memoryResponse)(nil)
