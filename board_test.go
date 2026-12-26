package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const boardEdit = `{"version":2,"revision":0,"drawing":{"document":{"store":{"shape:1":{"id":"shape:1","typeName":"shape","type":"draw","x":0,"y":0,"rot":0,"z":1,"props":{}}}}},"objects":{},"views":{},"chats":{}}`

func TestConcurrentSavesAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "board.json")
	board, err := openBoard(path, "")
	if err != nil {
		t.Fatal(err)
	}

	results := make(chan int, 2)
	for range 2 {
		go func() {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPut, "/api/board", strings.NewReader(boardEdit))
			request.Header.Set("Content-Type", "application/json")
			board.ServeHTTP(response, request)
			results <- response.Code
		}()
	}
	count := map[int]int{<-results: 1}
	count[<-results]++
	if count[http.StatusOK] != 1 || count[http.StatusConflict] != 1 {
		t.Fatalf("concurrent results: %v", count)
	}

	reopened, err := openBoard(path, "")
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	reopened.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/board", nil))
	var state boardState
	if err := json.Unmarshal(response.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || state.Revision == nil || *state.Revision != 1 ||
		state.Drawing.Document.Store["shape:1"] == nil {
		t.Fatalf("GET after reopen: %d %s", response.Code, response.Body.String())
	}
}

func TestLocalOnly(t *testing.T) {
	const address = "127.0.0.1:3000"
	const origin = "http://" + address
	handler := localOnly(map[string]string{address: origin}, http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) },
	))
	tests := []struct {
		method string
		host   string
		origin string
		header string
		value  string
		want   int
	}{
		{http.MethodGet, address, "", "", "", http.StatusNoContent},
		{http.MethodPut, address, origin, "Sec-Fetch-Site", "same-origin", http.StatusNoContent},
		{http.MethodGet, "foreign.example:3000", "", "", "", http.StatusForbidden},
		{http.MethodPut, address, "", "", "", http.StatusForbidden},
		{http.MethodPut, address, "https://foreign.example", "", "", http.StatusForbidden},
		{http.MethodGet, address, "", "X-Forwarded-For", "192.0.2.1", http.StatusForbidden},
		{http.MethodGet, address, "", "Sec-Fetch-Site", "cross-site", http.StatusForbidden},
	}
	for _, tt := range tests {
		request := httptest.NewRequest(tt.method, "http://"+tt.host+"/api/board", nil)
		request.Header.Set("Origin", tt.origin)
		if tt.header != "" {
			request.Header.Set(tt.header, tt.value)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != tt.want {
			t.Errorf("%s %s origin %q %s=%q: got %d, want %d",
				tt.method, tt.host, tt.origin, tt.header, tt.value, response.Code, tt.want)
		}
	}
}

func TestArchiveMigrationAndRecovery(t *testing.T) {
	base := t.TempDir()
	legacyPath := filepath.Join(base, "board.json")
	path := filepath.Join(base, "board.mindplane")
	legacy := `{"version":1,"revision":0,"drawing":{"document":{"store":{}}}}`
	if err := os.WriteFile(legacyPath, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	board, err := openBoard(path, legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	if board.state.Version != boardVersion || *board.state.Revision != 0 || board.state.Objects == nil {
		t.Fatalf("unexpected migrated state: %+v", board.state)
	}

	const first = `{"version":2,"revision":0,"drawing":{"document":{"store":{
		"asset:1":{"id":"asset:1","typeName":"asset","src":"data:image/png;base64,AA==","w":1,"h":1},
		"shape:1":{"id":"shape:1","typeName":"shape","type":"image","x":0,"y":0,"rot":0,"z":1,"props":{"assetId":"asset:1"}}
	}}},"objects":{"mermaid:1":{"id":"mermaid:1","type":"mermaid","title":"Chart","x":4,"y":8,"source":"flowchart LR\nA --> B"}},
	"views":{"view:1":{"id":"view:1","chatId":"chat:1","x":2,"y":3}},
	"chats":{"chat:1":{"id":"chat:1","title":"Chat","messages":[{"role":"user","text":"Hello"}]}}}`
	if status := saveBoardForTest(board, first); status != http.StatusOK {
		t.Fatalf("initial archive save: %d", status)
	}

	response := httptest.NewRecorder()
	board.download(response, httptest.NewRequest(http.MethodGet, "/api/board/archive", nil))
	portable, err := decodeArchive(response.Body.Bytes())
	if err != nil || response.Code != http.StatusOK {
		t.Fatalf("download: %d %v", response.Code, err)
	}
	if portable.Chats["chat:1"].Messages[0].Text != "Hello" || portable.Views["view:1"].ChatID != "chat:1" ||
		portable.Objects["mermaid:1"].X != 4 || portable.Drawing.Document.Store["asset:1"] == nil {
		t.Fatalf("download lost content: %+v", portable)
	}
	if status := saveBoardForTest(board, strings.Replace(first, `"revision":0`, `"revision":1`, 1)); status != http.StatusOK {
		t.Fatalf("second archive save: %d", status)
	}
	if err := os.WriteFile(path, []byte("interrupted write"), 0o600); err != nil {
		t.Fatal(err)
	}
	recovered, err := openBoard(path, legacyPath)
	if err != nil || *recovered.state.Revision != 1 {
		t.Fatalf("previous revision was not restored: %v", err)
	}

	if err := os.WriteFile(path, []byte(`{"version":99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openBoard(path, legacyPath); !errors.Is(err, errBoardVersion) {
		t.Fatalf("newer board was not protected from fallback: %v", err)
	}
}

func saveBoardForTest(board *boardStore, content string) int {
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPut, "/api/board", strings.NewReader(content))
	request.Header.Set("Content-Type", "application/json")
	board.ServeHTTP(response, request)
	return response.Code
}
