package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestBoardDeltaReusesAttachmentAndRecoversAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.mindplane")
	store, err := Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	request := func(store *Store, method, path, body, epoch string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(EpochHeader, epoch)
		res := httptest.NewRecorder()
		store.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, res.Code, status, res.Body)
		}
		return res
	}
	initial := request(store, "GET", "/api/board", "", "", 200)
	epoch := initial.Header().Get(EpochHeader)
	if !strings.Contains(initial.Body.String(), `"syncVersion":1`) || epoch == "" {
		t.Fatal("board snapshot did not advertise delta support")
	}
	pdf := append([]byte("%PDF-"), bytes.Repeat([]byte("example "), 250_000)...)
	object := boardObject{ID: "file", Type: "attachment", Title: "paper.pdf", Attachment: &documentAttachment{Format: "pdf", Data: pdf}}
	add, err := json.Marshal(map[string]any{"revision": 0, "changes": boardPatch{Objects: recordPatch[boardObject]{"file": &object}}})
	if err != nil {
		t.Fatal(err)
	}
	request(store, "PATCH", "/api/board", string(add), epoch, 200)
	const move = `{"revision":1,"changes":{"objects":{"file":{"id":"file","type":"attachment","title":"paper.pdf","x":20,"y":10,"attachment":{"format":"pdf"}}}}}`
	request(store, "PATCH", "/api/board", move, epoch, 200)
	request(store, "PATCH", "/api/board", move, epoch, 409)
	res := request(store, "GET", "/api/board?since=1", "", "", 200)
	var delta boardDelta
	if err := json.Unmarshal(res.Body.Bytes(), &delta); err != nil {
		t.Fatal(err)
	}
	moved := delta.Changes.Objects["file"]
	if res.Body.Len() > 512 || delta.Revision != 2 || moved == nil || moved.X != 20 || moved.Attachment == nil || moved.Attachment.Data != nil {
		t.Fatalf("expected compact move delta, got %d bytes", res.Body.Len())
	}
	full, _, err := store.Delta("0", nil)
	if err != nil || full.Changes.Objects["file"].Attachment == nil || !bytes.Equal(full.Changes.Objects["file"].Attachment.Data, pdf) {
		t.Fatal("delta from before file creation is missing the file bytes")
	}
	const remove = `{"revision":2,"changes":{"objects":{"file":null}}}`
	reopened, err := Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(reopened.state.Objects["file"].Attachment.Data, pdf) {
		t.Fatal("attachment bytes did not survive persistence")
	}
	request(reopened, "PATCH", "/api/board", remove, epoch, 409)
	request(reopened, "GET", "/api/board?since=1", "", "", 409)
	request(reopened, "PATCH", "/api/board", remove, reopened.Epoch(), 200)
	res = request(reopened, "GET", "/api/board?since=2", "", "", 200)
	if !strings.Contains(res.Body.String(), `"file":null`) {
		t.Fatalf("missing deletion: %s", res.Body)
	}
}

func TestBoardDeltaBoundsHistoryAndFiltersChatVisibility(t *testing.T) {
	// Exercise the journal without doing disk writes for each simulated revision.
	before := newBoard()
	store := &Store{state: before}
	for i := uint64(1); i <= maxSyncRevisions+1; i++ {
		next := before
		revision := i
		next.Revision = &revision
		store.recordRevision(before, next)
		store.state, before = next, next
	}
	if _, _, err := store.Delta("0", nil); !errors.Is(err, errSyncHistory) {
		t.Fatalf("old revision needs a fresh snapshot: %v", err)
	}

	previousRevision, newRevision := uint64(4), uint64(5)
	before = newBoard()
	before.Revision = &previousRevision
	before.Chats["guest-chat"] = boardChat{ID: "guest-chat", GuestOwner: "guest"}
	before.Views["guest-view"] = chatView{ID: "guest-view", ChatID: "guest-chat"}
	before.Chats["host-chat"] = boardChat{ID: "host-chat"}
	before.Views["host-view"] = chatView{ID: "host-view", ChatID: "host-chat"}

	after := newBoard()
	after.Revision = &newRevision
	after.Memory = "Private memory"
	after.Chats["another-chat"] = boardChat{ID: "another-chat", GuestOwner: "other", Title: "Also private"}
	store = &Store{state: after}
	store.recordRevision(before, after)
	delta, _, err := store.Delta("4", &GuestActor{ID: "guest"})
	if err != nil {
		t.Fatal(err)
	}
	chat, hadChat := delta.Changes.Chats["guest-chat"]
	view, hadView := delta.Changes.Views["guest-view"]
	if !hadChat || chat != nil || !hadView || view != nil || len(delta.Changes.Chats) != 1 ||
		len(delta.Changes.Views) != 1 || delta.Changes.Memory != nil {
		t.Fatalf("guest delta has incorrect discussion visibility: %+v", delta.Changes)
	}
	shared, _, err := store.Delta("4", &GuestActor{ID: "guest", Discussion: true})
	if err != nil || len(shared.Changes.Chats) != 3 || len(shared.Changes.Views) != 2 ||
		shared.Changes.Memory == nil || *shared.Changes.Memory != "Private memory" {
		t.Fatalf("shared discussion changes are missing: %+v (%v)", shared.Changes, err)
	}
}
