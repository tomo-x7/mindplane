package peerboard

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/guestshare"
)

func TestPeerSharesOnlyAuthorizedBoardOperations(t *testing.T) {
	store, err := board.Open(filepath.Join(t.TempDir(), "board.mindplane"), "")
	if err != nil {
		t.Fatal(err)
	}
	memory := strings.Repeat("large board content. ", 3500)
	initial, _ := json.Marshal(map[string]any{
		"version": 2, "revision": 0, "memory": memory, "objects": map[string]any{}, "views": map[string]any{},
		"chats": map[string]any{}, "drawing": map[string]any{"document": map[string]any{"store": map[string]any{}}},
	})
	put := httptest.NewRequest(http.MethodPut, "/api/board", bytes.NewReader(initial))
	put.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	store.ServeHTTP(rec, put)
	if rec.Code != http.StatusOK {
		t.Fatalf("prepare board: %s", rec.Body)
	}

	share := guestshare.New(store, false)
	defer share.Close()
	owner := http.NewServeMux()
	share.RegisterOwner(owner)
	issue := httptest.NewRequest(http.MethodPost, "/api/share/invitations", strings.NewReader(`{"role":"viewer","shareDiscussion":true}`))
	issue.Header.Set("Content-Type", "application/json")
	invite := httptest.NewRecorder()
	owner.ServeHTTP(invite, issue)
	var credentials struct{ ID, Token string }
	if invite.Code != http.StatusCreated || json.Unmarshal(invite.Body.Bytes(), &credentials) != nil {
		t.Fatalf("invite: %d", invite.Code)
	}

	hub := New(store, share, nil)
	defer hub.Close()
	var settings webrtc.SettingEngine
	settings.SetIncludeLoopbackCandidate(true)
	client, err := webrtc.NewAPI(webrtc.WithSettingEngine(settings)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	protocol := channelProto
	channel, err := client.CreateDataChannel(channelName, &webrtc.DataChannelInit{Protocol: &protocol})
	if err != nil {
		t.Fatal(err)
	}
	opened, closed := make(chan struct{}), make(chan struct{})
	channel.OnOpen(func() { close(opened) })
	channel.OnClose(func() { close(closed) })
	results := make(chan response, 8)
	var incoming bytes.Buffer
	channel.OnMessage(func(message webrtc.DataChannelMessage) {
		if len(message.Data) < 2 {
			return
		}
		incoming.Write(message.Data[1:])
		if message.Data[0] == 1 {
			var reply response
			if json.Unmarshal(incoming.Bytes(), &reply) == nil {
				results <- reply
			}
			incoming.Reset()
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	offer, err := client.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	ready := webrtc.GatheringCompletePromise(client)
	if err := client.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	answer, err := hub.AcceptRelay(ctx, credentials.ID, *client.LocalDescription())
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SetRemoteDescription(*answer); err != nil {
		t.Fatal(err)
	}
	select {
	case <-opened:
	case <-ctx.Done():
		t.Fatal("data channel could not connect")
	}

	call := func(id uint64, op string, data string, status int) response {
		t.Helper()
		message, _ := json.Marshal(request{ID: id, Op: op, Data: json.RawMessage(data)})
		if err := channel.Send(append([]byte{1}, message...)); err != nil {
			t.Fatal(err)
		}
		for {
			select {
			case reply := <-results:
				if reply.ID == id {
					if reply.Status != status {
						t.Fatalf("%s: got %d, want %d", op, reply.Status, status)
					}
					return reply
				}
			case <-ctx.Done():
				t.Fatalf("%s: %v", op, ctx.Err())
			}
		}
	}
	call(1, "board", "", http.StatusUnauthorized)
	data, _ := json.Marshal(map[string]string{"token": credentials.Token})
	call(2, "join", string(data), http.StatusCreated)
	reply := call(3, "board", "", http.StatusOK)
	var state struct {
		Memory string `json:"memory"`
	}
	if json.Unmarshal(reply.Data, &state) != nil || state.Memory != memory {
		t.Fatal("large response did not round-trip over the data channel")
	}
	call(4, "save", "{}", http.StatusForbidden)
	call(5, "/api/board", "", http.StatusBadRequest)
	revoked := httptest.NewRecorder()
	owner.ServeHTTP(revoked, httptest.NewRequest(http.MethodDelete, "/api/share/invitations/"+credentials.ID, nil))
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("revocation did not close the data channel")
	}
}
