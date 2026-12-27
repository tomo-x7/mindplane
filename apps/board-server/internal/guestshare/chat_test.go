package guestshare

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
)

func TestGuestAIKeepsConversationOnHostWithScopedOwnership(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.mindplane")
	store, err := board.Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	share := New(store, false)
	t.Cleanup(share.Close)
	owner := http.NewServeMux()
	share.RegisterOwner(owner)
	guest := share.GuestHandler()

	call := func(handler http.Handler, method, path string, data any, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(method, path, bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			request.AddCookie(cookie)
		}
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, request)
		if result.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, result.Code, want, result.Body.String())
		}
		return result
	}
	const hostID, guestID = "chat:host0001", "chat:guest001"
	call(store, "PUT", "/api/board", map[string]any{
		"version": 2, "revision": 0, "memory": "private memory",
		"drawing": map[string]any{"document": map[string]any{"store": map[string]any{}}},
		"objects": map[string]any{}, "views": map[string]any{}, "chats": map[string]any{
			hostID: map[string]any{"id": hostID, "title": "Host", "messages": []board.Message{{Role: "user", Text: "private question"}}},
		},
	}, nil, http.StatusOK)

	invite := func(role string, ai, discussion bool) *http.Cookie {
		t.Helper()
		out := call(owner, "POST", "/api/share/invitations", map[string]any{
			"role": role, "allowAI": ai, "shareDiscussion": discussion,
		}, nil, http.StatusCreated)
		var issued struct{ Token string }
		if err := json.Unmarshal(out.Body.Bytes(), &issued); err != nil {
			t.Fatal(err)
		}
		mode := ""
		if ai {
			mode = "own-ai"
		} else {
			call(guest, "POST", "/api/guest/join", map[string]string{"token": issued.Token, "mode": "own-ai"}, nil, http.StatusUnauthorized)
		}
		joined := call(guest, "POST", "/api/guest/join", map[string]string{"token": issued.Token, "mode": mode}, nil, http.StatusCreated)
		return joined.Result().Cookies()[0]
	}
	first := invite("editor", true, false)
	other := invite("editor", true, false)
	viewer := invite("viewer", false, true)

	const chatAPI = "/api/guest/chat"
	call(guest, "POST", chatAPI, ChatRequest{Action: "create", Chat: guestID, Title: "Guest"}, viewer, http.StatusForbidden)
	call(guest, "POST", chatAPI, ChatRequest{Action: "create", Chat: guestID, Title: "Guest", Source: hostID}, first, http.StatusNotFound)
	call(guest, "POST", chatAPI, ChatRequest{Action: "create", Chat: guestID, Title: "Guest"}, first, http.StatusOK)
	call(guest, "POST", chatAPI, ChatRequest{Action: "read", Chat: guestID}, other, http.StatusNotFound)
	reference := ChatRequest{Action: "context", Chat: guestID, Targets: []board.ContextTarget{{Kind: "chat", TargetID: hostID}}}
	call(guest, "POST", chatAPI, reference, other, http.StatusForbidden)
	call(guest, "POST", chatAPI, reference, first, http.StatusBadRequest)
	begin := ChatRequest{Action: "begin", Chat: guestID, Turn: "turn-0001", Text: "Guest question"}
	call(guest, "POST", chatAPI, begin, other, http.StatusForbidden)
	prompt := call(guest, "POST", chatAPI, begin, first, http.StatusOK)
	if !strings.Contains(prompt.Body.String(), "Guest question") || strings.Contains(prompt.Body.String(), "private") {
		t.Fatalf("guest prompt has wrong scope: %s", prompt.Body.String())
	}
	call(guest, "POST", chatAPI, begin, first, http.StatusOK)
	call(guest, "POST", chatAPI, ChatRequest{Action: "begin", Chat: guestID, Turn: "turn-0002", Text: "Too soon"}, first, http.StatusConflict)
	if _, _, err := store.BeginTurn(guestID, "host-turn", "Attempt by host", true); !errors.Is(err, board.ErrChatReadOnly) {
		t.Fatalf("host took ownership of guest conversation: %v", err)
	}

	edits := "/api/guest/tools"
	change := board.ToolEdit{Action: "create", Kind: "frame", Revision: 2}
	call(guest, "POST", edits, ToolRequest{Action: "edit", Edit: &change}, viewer, http.StatusForbidden)
	call(guest, "POST", edits, ToolRequest{Action: "edit", Edit: &change}, first, http.StatusOK)
	call(guest, "POST", edits, ToolRequest{Action: "edit", Edit: &change}, first, http.StatusConflict)
	visible := call(guest, "POST", edits, ToolRequest{Action: "search"}, first, http.StatusOK)
	if strings.Contains(visible.Body.String(), hostID) || strings.Contains(visible.Body.String(), "private") {
		t.Fatalf("guest tool can see private discussions: %s", visible.Body.String())
	}
	finish := ChatRequest{Action: "finish", Chat: guestID, Turn: "turn-0001", Status: board.TurnComplete, Text: "Guest AI response"}
	call(guest, "POST", chatAPI, finish, first, http.StatusOK)
	call(guest, "POST", chatAPI, finish, first, http.StatusOK)
	call(guest, "POST", chatAPI, ChatRequest{Action: "begin", Chat: guestID, Turn: "turn-0002", Text: "Next question"}, first, http.StatusOK)
	call(guest, "DELETE", "/api/guest/session", nil, first, http.StatusNoContent)
	call(guest, "POST", chatAPI, finish, first, http.StatusUnauthorized)

	reopened, err := board.Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := reopened.Chat(guestID)
	if err != nil || saved.Turn == nil || saved.Turn.Status != board.TurnCanceled || len(saved.Messages) != 3 ||
		saved.Messages[1].Text != "Guest AI response" {
		t.Fatalf("guest conversation was not retained exactly once: %+v, %v", saved, err)
	}
	original, err := reopened.Chat(hostID)
	if err != nil || len(original.Messages) != 1 || original.Messages[0].Text != "private question" {
		t.Fatalf("host conversation was changed: %+v, %v", original, err)
	}
}
