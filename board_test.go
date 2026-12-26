package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

const boardEdit = `{"version":1,"revision":0,"drawing":{"document":{"store":{"shape:1":{"id":"shape:1","type":"shape"}}}}}`

func TestConcurrentSavesAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "board.json")
	board, err := openBoard(path)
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

	reopened, err := openBoard(path)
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
		!strings.Contains(string(state.Drawing), `"shape:1"`) {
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
