package guestshare

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
)

func TestSharedPointersAreTransientAndRevocable(t *testing.T) {
	store, err := board.Open(filepath.Join(t.TempDir(), "board.mindplane"), "")
	if err != nil {
		t.Fatal(err)
	}
	share := New(store, false)
	owner := http.NewServeMux()
	share.RegisterOwner(owner)
	guest := share.GuestHandler()
	send := func(handler http.Handler, method, path, body string, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(board.EpochHeader, store.Epoch())
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s got %d (want %d): %s", method, path, w.Code, status, w.Body)
		}
		return w
	}
	issued := send(owner, "POST", "/api/share/invitations", `{"role":"viewer"}`, nil, 201)
	var invite struct{ ID, Token string }
	if err := json.Unmarshal(issued.Body.Bytes(), &invite); err != nil {
		t.Fatal(err)
	}
	joined := send(guest, "POST", "/api/guest/join", `{"token":"`+invite.Token+`"}`, nil, 201)
	cookie := joined.Result().Cookies()[0]
	const client = "67804413-12e3-4fbf-88d0-b895c9381136"
	const hostPath = "/api/share/presence"
	const guestPath = "/api/guest/presence"
	const hostInput = `{"tab":"` + client + `","cursor":{"x":20,"y":30}}`
	const guestInput = `{"cursor":{"x":40,"y":50},"stroke":{"points":[{"x":40,"y":50},{"x":42,"y":55}],"opacity":1}}`
	send(guest, "POST", guestPath, guestInput, nil, 401)
	send(guest, "POST", guestPath, hostInput, cookie, 400)
	send(guest, "POST", guestPath, `{"cursor":{"x":10000001,"y":50}}`, cookie, 400)
	send(owner, "POST", hostPath, hostInput, nil, 200)
	toGuest := send(guest, "POST", guestPath, guestInput, cookie, 200)
	if !strings.Contains(toGuest.Body.String(), `"role":"owner"`) {
		t.Fatalf("guest did not receive the host pointer: %s", toGuest.Body)
	}
	send(guest, "POST", guestPath, guestInput, cookie, 429)

	age := func(id string, elapsed time.Duration) {
		state := share.pointers[id]
		state.updated = time.Now().Add(-elapsed)
		share.pointers[id] = state
	}
	age(client, presenceInterval)
	toHost := send(owner, "POST", hostPath, hostInput, nil, 200)
	if !strings.Contains(toHost.Body.String(), `"stroke"`) || strings.Contains(toHost.Body.String(), cookie.Value) {
		t.Fatalf("unexpected presence response: %s", toHost.Body)
	}
	age(client, presenceInterval)
	age(invite.ID, laserLifetime)
	toHost = send(owner, "POST", hostPath, hostInput, nil, 200)
	if strings.Contains(toHost.Body.String(), `"stroke"`) || !strings.Contains(toHost.Body.String(), `"cursor"`) {
		t.Fatalf("old laser was not removed independently of the cursor: %s", toHost.Body)
	}
	age(client, presenceInterval)
	age(invite.ID, presenceLifetime)
	toHost = send(owner, "POST", hostPath, hostInput, nil, 200)
	if len(share.pointers) != 1 || !strings.Contains(toHost.Body.String(), `"peers":[]`) {
		t.Fatalf("inactive cursor survived: %s", toHost.Body)
	}
	send(guest, "POST", guestPath, guestInput, cookie, 200)
	send(owner, "DELETE", "/api/share/invitations/"+invite.ID, "", nil, 204)
	send(guest, "POST", guestPath, guestInput, cookie, 401)
	if _, found := share.pointers[invite.ID]; found || *store.GuestBoard(true, "").Revision != 0 {
		t.Fatal("revoked presence or a persisted board edit survived")
	}
}
