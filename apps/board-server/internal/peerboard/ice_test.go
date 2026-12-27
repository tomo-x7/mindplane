package peerboard

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestICESettingsUpdateAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.json")
	startup := ICEOptions{TURN: []string{"turn:startup.example"}, Username: "initial", Credential: "environment-secret"}
	settings, servers, err := OpenICESettings(path, startup)
	if err != nil {
		t.Fatal(err)
	}
	hub := &Hub{ice: servers}
	mux := http.NewServeMux()
	settings.RegisterOwner(mux, hub)
	request := func(method, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/network/ice", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		return res
	}
	config := `{"stun":["stun:stun.example"],"turn":["turn:relay.example?transport=tcp"],"username":"new"}`
	if res := request("PUT", config); res.Code != http.StatusNoContent {
		t.Fatalf("save: %d %s", res.Code, res.Body)
	}
	persisted, err := os.ReadFile(path)
	if err != nil || bytes.Contains(persisted, []byte("environment-secret")) {
		t.Fatalf("environment password should remain outside the settings file: %v", err)
	}
	if got := hub.iceServers(); len(got) != 2 || got[1].Username != "new" || got[1].Credential != "environment-secret" {
		t.Fatal("valid settings were not applied to the peer hub")
	}
	if res := request("PUT", `{"stun":["https://wrong.example"]}`); res.Code != http.StatusBadRequest {
		t.Fatalf("invalid address: %d %s", res.Code, res.Body)
	}
	if got := hub.iceServers(); len(got) != 2 || got[0].URLs[0] != "stun:stun.example" {
		t.Fatal("invalid settings changed the hub")
	}
	replaced := strings.TrimSuffix(config, "}") + `,"credential":"saved-secret"}`
	if res := request("PUT", replaced); res.Code != http.StatusNoContent {
		t.Fatalf("password update: %d %s", res.Code, res.Body)
	}
	if res := request("GET", ""); res.Code != http.StatusOK ||
		strings.Contains(res.Body.String(), "secret") || !strings.Contains(res.Body.String(), `"hasCredential":true`) {
		t.Fatalf("redacted response: %d %s", res.Code, res.Body)
	}
	_, restarted, err := OpenICESettings(path, ICEOptions{})
	if err != nil || len(restarted) != 2 || restarted[1].Credential != "saved-secret" {
		t.Fatalf("restart did not restore the last saved settings: %v", err)
	}
	if res := request("PUT", `{"stun":[],"turn":[]}`); res.Code != http.StatusNoContent {
		t.Fatalf("clear: %d %s", res.Code, res.Body)
	}
	persisted, err = os.ReadFile(path)
	if err != nil || bytes.Contains(persisted, []byte("saved-secret")) || len(hub.iceServers()) != 0 {
		t.Fatalf("cleared TURN settings were retained: %v", err)
	}
}
