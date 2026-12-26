package ownerauth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/golang-jwt/jwt/v5"
)

func TestPairingIsSingleUseAndDeviceRevocationPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	gate, err := Open(context.Background(), Config{Mode: Pairing, DeviceFile: path})
	if err != nil {
		t.Fatal(err)
	}
	bind := func(auth *Gate) http.Handler {
		mux := http.NewServeMux()
		auth.Register(mux)
		mux.HandleFunc("GET /api/board", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
		return auth.Guard(mux)
	}
	testRequest := func(handler http.Handler, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	handler := bind(gate)
	if result := testRequest(handler, "GET", "/api/board", "", nil); result.Code != 401 {
		t.Fatalf("anonymous access: %d", result.Code)
	}
	code, _ := gate.rotate()
	body := `{"code":"` + code + `","name":"Owner laptop"}`
	paired := testRequest(handler, "POST", "/api/owner/pair", body, nil)
	if paired.Code != 201 {
		t.Fatalf("pair: %d %s", paired.Code, paired.Body)
	}
	cookie := paired.Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("bad device cookie: %+v", cookie)
	}
	if replay := testRequest(handler, "POST", "/api/owner/pair", body, nil); replay.Code != 401 {
		t.Fatalf("code reused: %d", replay.Code)
	}

	reopened, err := Open(context.Background(), Config{Mode: Pairing, DeviceFile: path})
	if err != nil {
		t.Fatal(err)
	}
	handler = bind(reopened)
	if result := testRequest(handler, "GET", "/api/board", "", cookie); result.Code != 204 {
		t.Fatalf("device after restart: %d", result.Code)
	}
	session := reopened.devices[hashToken(cookie.Value)]
	if revoked := testRequest(handler, "DELETE", "/api/owner/devices/"+session.ID, "", cookie); revoked.Code != 200 {
		t.Fatalf("revoke: %d", revoked.Code)
	}
	if result := testRequest(handler, "GET", "/api/board", "", cookie); result.Code != 401 {
		t.Fatalf("revoked access: %d", result.Code)
	}
}

func TestCloudflareAccessRequiresSignatureAudienceExpiryAndOwner(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const issuer = "https://example.cloudflareaccess.com"
	gate := &Gate{
		cfg: Config{Mode: Access, OwnerEmail: "owner@example.net"},
		verifier: oidc.NewVerifier(issuer, &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}, &oidc.Config{
			ClientID: "app-aud", SupportedSigningAlgs: []string{"RS256"},
		}),
	}
	next := gate.Guard(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	now := time.Now()
	for _, tc := range []struct {
		name, email, audience, issuer string
		expiry                        time.Time
		key                           *rsa.PrivateKey
		want                          int
	}{
		{"valid", "owner@example.net", "app-aud", issuer, now.Add(time.Hour), key, 204},
		{"other owner", "different@example.net", "app-aud", issuer, now.Add(time.Hour), key, 401},
		{"audience", "owner@example.net", "other-app", issuer, now.Add(time.Hour), key, 401},
		{"issuer", "owner@example.net", "app-aud", "https://other.cloudflareaccess.com", now.Add(time.Hour), key, 401},
		{"expiry", "owner@example.net", "app-aud", issuer, now.Add(-time.Hour), key, 401},
		{"signature", "owner@example.net", "app-aud", issuer, now.Add(time.Hour), other, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
				"email": tc.email, "aud": []string{tc.audience}, "iss": tc.issuer, "sub": "device",
				"exp": tc.expiry.Unix(), "iat": now.Add(-2 * time.Hour).Unix(),
			}).SignedString(tc.key)
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("GET", "/api/board", nil)
			r.Header.Set("Cf-Access-Jwt-Assertion", token)
			w := httptest.NewRecorder()
			next.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Errorf("response %d want %d", w.Code, tc.want)
			}
		})
	}
}
