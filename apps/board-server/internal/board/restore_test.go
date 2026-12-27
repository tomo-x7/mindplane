package board

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestRestorePreservesPreviousBoardAndAdvancesRevision(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.mindplane")
	store, err := Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if code := saveBoardForTest(store, boardEdit); code != http.StatusOK {
		t.Fatalf("save current board: %d", code)
	}
	imported := newBoard()
	imported.Memory = "restored memo"
	imported.Chats["chat:restored"] = boardChat{
		ID: "chat:restored", Title: "Restored", Messages: []Message{},
		LastTurn: &Turn{ID: "previous-run", Status: TurnRunning},
	}
	archive, err := encodeArchive(imported)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	store.RegisterRestore(mux, func(change func() error) error { return change() })
	post := func(endpoint, revision string, body []byte) int {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/octet-stream")
		r.Header.Set("X-Mindplane-Revision", revision)
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if code := post("/api/board/restore", "0", archive); code != http.StatusConflict {
		t.Fatalf("stale restore: %d", code)
	}
	if code := post("/api/board/restore", "1", []byte("invalid")); code != http.StatusUnprocessableEntity {
		t.Fatalf("corrupt restore: %d", code)
	}
	before := store.Epoch()
	if code := post("/api/board/restore", "1", archive); code != http.StatusNoContent {
		t.Fatalf("restore: %d", code)
	}
	state, err := readBoard(path)
	if err != nil || *state.Revision != 2 || state.Memory != "restored memo" ||
		state.Chats["chat:restored"].LastTurn.Status != TurnCanceled || store.Epoch() == before {
		t.Fatalf("restored state: %+v, %v", state, err)
	}
	backup, err := readBoard(path + ".bak")
	if err != nil || *backup.Revision != 1 || backup.Drawing.Document.Store["shape:1"] == nil {
		t.Fatalf("recovery copy: %+v, %v", backup, err)
	}
	if code := post("/api/board/backup/restore", "2", nil); code != http.StatusNoContent {
		t.Fatalf("restore backup: %d", code)
	}
	if *store.state.Revision != 3 || store.state.Drawing.Document.Store["shape:1"] == nil {
		t.Fatalf("recovered state: %+v", store.state)
	}
}
