package ownerauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/disk"
)

const (
	Local          = "local"
	Pairing        = "pairing"
	Access         = "cloudflare-access"
	pairLifetime   = 10 * time.Minute
	deviceLifetime = 30 * 24 * time.Hour
	maxDevices     = 32
)

type Config struct {
	Mode           string
	Secure         bool
	DeviceFile     string
	AccessIssuer   string
	AccessAudience string
	OwnerEmail     string
}

type device struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Expires time.Time `json:"expires"`
}

type savedDevices struct {
	Version int               `json:"version"`
	Devices map[string]device `json:"devices"`
}

type Gate struct {
	cfg      Config
	verifier *oidc.IDTokenVerifier

	mu      sync.Mutex
	devices map[string]device
	revoked map[string]chan struct{}
	code    [32]byte
	expires time.Time
}

func Open(ctx context.Context, cfg Config) (*Gate, error) {
	gate := &Gate{cfg: cfg}
	switch cfg.Mode {
	case Local:
	case Pairing:
		gate.devices = make(map[string]device)
		gate.revoked = make(map[string]chan struct{})
		if err := gate.load(); err != nil {
			return nil, err
		}
		code, expiry := gate.rotate()
		log.Printf("Owner pairing code (valid until %s): %s", expiry.Format(time.RFC3339), code)
	case Access:
		issuer, err := url.Parse(cfg.AccessIssuer)
		if err != nil || issuer.Scheme != "https" || issuer.User != nil ||
			!strings.HasSuffix(issuer.Hostname(), ".cloudflareaccess.com") ||
			issuer.Port() != "" || issuer.RawQuery != "" || issuer.Fragment != "" ||
			(issuer.Path != "" && issuer.Path != "/") || cfg.AccessAudience == "" || cfg.OwnerEmail == "" {
			return nil, errors.New("Cloudflare Access requires an HTTPS team domain, application audience and owner email")
		}
		canonical := strings.TrimSuffix(cfg.AccessIssuer, "/")
		keys := oidc.NewRemoteKeySet(ctx, canonical+"/cdn-cgi/access/certs")
		gate.verifier = oidc.NewVerifier(canonical, keys, &oidc.Config{
			ClientID: cfg.AccessAudience, SupportedSigningAlgs: []string{"RS256"},
		})
	default:
		return nil, errors.New("authentication mode must be local, pairing or cloudflare-access")
	}
	return gate, nil
}

func (gate *Gate) load() error {
	file, err := os.Open(gate.cfg.DeviceFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 128<<10))
	if err != nil {
		return err
	}
	var state savedDevices
	if err := json.Unmarshal(data, &state); err != nil || state.Version != 1 || len(state.Devices) > maxDevices {
		return errors.New("invalid Owner device file")
	}
	now := time.Now()
	for hash, session := range state.Devices {
		if session.Expires.After(now) {
			gate.devices[hash] = session
			gate.revoked[hash] = make(chan struct{})
		}
	}
	return nil
}

func (gate *Gate) save(devices map[string]device) error {
	data, err := json.Marshal(savedDevices{1, devices})
	if err != nil {
		return err
	}
	return disk.WriteAtomic(gate.cfg.DeviceFile, data)
}

func (gate *Gate) rotate() (string, time.Time) {
	code := rand.Text()
	gate.mu.Lock()
	defer gate.mu.Unlock()
	gate.code, gate.expires = sha256.Sum256([]byte(code)), time.Now().Add(pairLifetime)
	return code, gate.expires
}

func (gate *Gate) cookieName() string {
	if gate.cfg.Secure {
		return "__Host-mindplane_owner"
	}
	return "mindplane_owner"
}

func hashToken(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

type identity struct {
	authorized bool
	expires    time.Time
	revoked    <-chan struct{}
	deviceID   string
}

type identityKey struct{}

func (gate *Gate) authenticate(r *http.Request) identity {
	switch gate.cfg.Mode {
	case Local:
		return identity{authorized: true}
	case Pairing:
		cookie, err := r.Cookie(gate.cookieName())
		if err != nil || len(cookie.Value) > 128 {
			return identity{}
		}
		hash := hashToken(cookie.Value)
		gate.mu.Lock()
		defer gate.mu.Unlock()
		session, found := gate.devices[hash]
		return identity{found && session.Expires.After(time.Now()), session.Expires, gate.revoked[hash], session.ID}
	case Access:
		token := r.Header.Get("Cf-Access-Jwt-Assertion")
		if token == "" || len(token) > 16<<10 {
			return identity{}
		}
		verified, err := gate.verifier.Verify(r.Context(), token)
		if err != nil {
			return identity{}
		}
		var claims struct {
			Email string `json:"email"`
		}
		if verified.Claims(&claims) != nil || !strings.EqualFold(claims.Email, gate.cfg.OwnerEmail) {
			return identity{}
		}
		return identity{authorized: true, expires: verified.Expiry}
	}
	return identity{}
}

func (gate *Gate) Guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api/owner/session" || r.URL.Path == "/api/owner/pair" {
			next.ServeHTTP(w, r)
			return
		}
		owner := gate.authenticate(r)
		if !owner.authorized {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "owner session required", http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), identityKey{}, owner)
		if !owner.expires.IsZero() {
			bounded, cancel := context.WithDeadline(ctx, owner.expires)
			defer cancel()
			ctx = bounded
			if owner.revoked != nil {
				go func() {
					select {
					case <-owner.revoked:
						cancel()
					case <-bounded.Done():
					}
				}()
			}
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (gate *Gate) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/owner/session", gate.status)
	if gate.cfg.Mode == Pairing {
		mux.HandleFunc("POST /api/owner/pair", gate.pair)
		mux.HandleFunc("POST /api/owner/pairing-code", gate.newCode)
		mux.HandleFunc("GET /api/owner/devices", gate.list)
		mux.HandleFunc("DELETE /api/owner/devices/{id}", gate.revoke)
	}
}

func (gate *Gate) status(w http.ResponseWriter, r *http.Request) {
	owner := gate.authenticate(r)
	respond(w, http.StatusOK, struct {
		Mode          string `json:"mode"`
		Authenticated bool   `json:"authenticated"`
	}{gate.cfg.Mode, owner.authorized})
}

func (gate *Gate) pair(w http.ResponseWriter, r *http.Request) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	var args struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&args) != nil {
		http.Error(w, "invalid pairing request", http.StatusBadRequest)
		return
	}
	var extra json.RawMessage
	if decoder.Decode(&extra) != io.EOF {
		http.Error(w, "invalid pairing request", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(args.Name)
	if len(name) > 160 {
		http.Error(w, "device name is too long", http.StatusBadRequest)
		return
	}
	if name == "" {
		name = "Browser"
	}
	digest := sha256.Sum256([]byte(strings.ToUpper(strings.TrimSpace(args.Code))))
	gate.mu.Lock()
	defer gate.mu.Unlock()
	now := time.Now()
	if !gate.expires.After(now) || subtle.ConstantTimeCompare(digest[:], gate.code[:]) != 1 {
		http.Error(w, "incorrect or expired pairing code", http.StatusUnauthorized)
		return
	}
	devices := maps.Clone(gate.devices)
	for hash, device := range devices {
		if !device.Expires.After(now) {
			delete(devices, hash)
		}
	}
	if len(devices) >= maxDevices {
		http.Error(w, "device limit reached", http.StatusConflict)
		return
	}
	token := rand.Text() + rand.Text()
	hash := hashToken(token)
	expires := now.Add(deviceLifetime)
	devices[hash] = device{rand.Text(), name, expires}
	if err := gate.save(devices); err != nil {
		log.Printf("save Owner device: %v", err)
		http.Error(w, "could not save device", http.StatusInternalServerError)
		return
	}
	for old, signal := range gate.revoked {
		if _, found := devices[old]; !found {
			close(signal)
			delete(gate.revoked, old)
		}
	}
	gate.devices, gate.expires = devices, time.Time{}
	gate.revoked[hash] = make(chan struct{})
	http.SetCookie(w, &http.Cookie{
		Name: gate.cookieName(), Value: token, Path: "/", Expires: expires, HttpOnly: true,
		Secure: gate.cfg.Secure, SameSite: http.SameSiteStrictMode,
	})
	respond(w, http.StatusCreated, map[string]bool{"paired": true})
}

func (gate *Gate) newCode(w http.ResponseWriter, r *http.Request) {
	code, expires := gate.rotate()
	respond(w, http.StatusOK, map[string]any{"code": code, "expires": expires})
}

func (gate *Gate) list(w http.ResponseWriter, r *http.Request) {
	owner, _ := r.Context().Value(identityKey{}).(identity)
	type entry struct {
		device
		Current bool `json:"current"`
	}
	devices := make([]entry, 0)
	gate.mu.Lock()
	now := time.Now()
	for _, session := range gate.devices {
		if session.Expires.After(now) {
			devices = append(devices, entry{session, session.ID == owner.deviceID})
		}
	}
	gate.mu.Unlock()
	slices.SortFunc(devices, func(a, b entry) int { return strings.Compare(a.ID, b.ID) })
	respond(w, http.StatusOK, devices)
}

func (gate *Gate) revoke(w http.ResponseWriter, r *http.Request) {
	gate.mu.Lock()
	defer gate.mu.Unlock()
	for hash, session := range gate.devices {
		if session.ID != r.PathValue("id") {
			continue
		}
		remaining := maps.Clone(gate.devices)
		delete(remaining, hash)
		if err := gate.save(remaining); err != nil {
			log.Printf("revoke Owner device: %v", err)
			http.Error(w, "could not revoke device", http.StatusInternalServerError)
			return
		}
		close(gate.revoked[hash])
		delete(gate.revoked, hash)
		gate.devices = remaining
		respond(w, http.StatusOK, map[string]bool{"revoked": true})
		return
	}
	http.Error(w, "device not found", http.StatusNotFound)
}

func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Print(fmt.Errorf("write Owner response: %w", err))
	}
}
