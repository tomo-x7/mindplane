package guestshare

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
)

func TestGuestRolesPreserveHostChatAndRejectStaleEdits(t *testing.T) {
	store, err := board.Open(filepath.Join(t.TempDir(), "board.mindplane"), "")
	if err != nil {
		t.Fatal(err)
	}
	initial := `{"version":2,"revision":0,"drawing":{"document":{"store":{}}},"objects":{},"views":{},"chats":{"chat:1":{"id":"chat:1","title":"Private","messages":[{"role":"user","text":"Private chat"}]}},"memory":"Private memory"}`
	rec := httptest.NewRecorder()
	put := httptest.NewRequest("PUT", "/api/board", strings.NewReader(initial))
	put.Header.Set("Content-Type", "application/json")
	store.ServeHTTP(rec, put)
	if rec.Code != 200 {
		t.Fatalf("host state: %d %s", rec.Code, rec.Body)
	}

	share := New(store, false)
	owner := http.NewServeMux()
	share.RegisterOwner(owner)
	guest := share.GuestHandler()
	send := func(handler http.Handler, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, r)
		return out
	}
	join := func(role string, discussion bool) (string, *http.Cookie) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"role": role, "shareDiscussion": discussion})
		issued := send(owner, "POST", "/api/share/invitations", string(body), nil)
		var invite struct{ ID, Token string }
		if issued.Code != 201 || json.Unmarshal(issued.Body.Bytes(), &invite) != nil {
			t.Fatalf("invite: %d %s", issued.Code, issued.Body)
		}
		payload := `{"token":"` + invite.Token + `"}`
		joined := send(guest, "POST", "/api/guest/join", payload, nil)
		if joined.Code != 201 {
			t.Fatalf("guest join: %d %s", joined.Code, joined.Body)
		}
		if replay := send(guest, "POST", "/api/guest/join", payload, nil); replay.Code != 401 {
			t.Fatal("one-time invitation reused")
		}
		return invite.ID, joined.Result().Cookies()[0]
	}
	viewID, viewer := join("viewer", true)
	viewed := send(guest, "GET", "/api/guest/board", "", viewer)
	if viewed.Code != 200 || !strings.Contains(viewed.Body.String(), "Private chat") {
		t.Fatalf("shared chat: %d %s", viewed.Code, viewed.Body)
	}
	drawing := `{"version":2,"revision":1,"drawing":{"document":{"store":{}}},"objects":{"frame:1":{"id":"frame:1","type":"frame","title":"Guest frame","x":0,"y":0,"width":150,"height":120}},"memory":"overwritten","chats":{}}`
	if denied := send(guest, "PUT", "/api/guest/board", drawing, viewer); denied.Code != 403 {
		t.Fatalf("viewer edited board: %d", denied.Code)
	}
	_, editor := join("editor", false)
	visible := send(guest, "GET", "/api/guest/board", "", editor)
	if visible.Code != 200 || strings.Contains(visible.Body.String(), "Private") {
		t.Fatalf("private discussion exposed: %d %s", visible.Code, visible.Body)
	}
	if edit := send(guest, "PUT", "/api/guest/board", drawing, editor); edit.Code != 200 {
		t.Fatalf("guest edit: %d %s", edit.Code, edit.Body)
	}
	if stale := send(guest, "PUT", "/api/guest/board", drawing, editor); stale.Code != 409 {
		t.Fatalf("stale guest edit: %d", stale.Code)
	}
	const patch = `{"revision":2,"changes":{"objects":{"frame:1":null}}}`
	if denied := send(guest, "PATCH", "/api/guest/board", patch, viewer); denied.Code != 403 {
		t.Fatalf("viewer patched board: %d", denied.Code)
	}
	const privatePatch = `{"revision":2,"changes":{"memory":"overwritten","chats":{"chat:1":null}}}`
	if denied := send(guest, "PATCH", "/api/guest/board", privatePatch, editor); denied.Code != 400 {
		t.Fatalf("guest patched private fields: %d", denied.Code)
	}
	if edit := send(guest, "PATCH", "/api/guest/board", patch, editor); edit.Code != 200 {
		t.Fatalf("guest patch: %d %s", edit.Code, edit.Body)
	}
	if delta := send(guest, "GET", "/api/guest/board?since=2", "", editor); delta.Code != 200 ||
		!strings.Contains(delta.Body.String(), `"frame:1":null`) || strings.Contains(delta.Body.String(), "Private") {
		t.Fatalf("invalid guest delta: %d %s", delta.Code, delta.Body)
	}
	if host := store.GuestBoard(true, ""); host.Memory != "Private memory" || len(host.Chats) != 1 || len(host.Objects) != 0 {
		t.Fatalf("guest overwrote host fields: %+v", host)
	}
	if revoke := send(owner, "DELETE", "/api/share/invitations/"+viewID, "", nil); revoke.Code != 204 {
		t.Fatalf("revoke: %d", revoke.Code)
	}
	if denied := send(guest, "GET", "/api/guest/board", "", viewer); denied.Code != 401 {
		t.Fatalf("revoked viewer: %d", denied.Code)
	}
}
