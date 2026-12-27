package webrelease

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/disk"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/releaseauth"
)

const (
	maxPackage  = 40 << 20
	maxExpanded = 80 << 20
	webAPI      = 2
	oldestAPI   = 1
)

var (
	versionName = regexp.MustCompile(`^[0-9][0-9A-Za-z_-]*(\.[0-9A-Za-z_-]+){0,8}$`)
	errPackage  = errors.New("invalid or incompatible Web UI package")
	errConflict = errors.New("version already installed or no previous release")
)

type releaseState struct {
	Current  string `json:"current"`
	Previous string `json:"previous,omitempty"`
}

type manifest struct {
	Version string `json:"version"`
	API     int    `json:"api"`
}

// Manager serves the bundled UI or a verified version installed by the Owner.
type Manager struct {
	builtin fs.FS
	root    string
	key     ed25519.PublicKey
	mu      sync.RWMutex
	state   releaseState
}

func Open(builtin, root, publicKeyFile string) (*Manager, error) {
	if info, err := os.Stat(filepath.Join(builtin, "index.html")); err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("Web UI missing in %q. Run pnpm install --frozen-lockfile and pnpm run build", builtin)
	}
	return OpenFS(os.DirFS(builtin), root, publicKeyFile)
}

func OpenFS(builtin fs.FS, root, publicKeyFile string) (*Manager, error) {
	manager := &Manager{builtin: builtin, root: root, state: releaseState{Current: "builtin"}}
	if !manager.exists("builtin") {
		return nil, errors.New("Web UI does not contain index.html")
	}
	if publicKeyFile == "" {
		return manager, nil
	}
	var err error
	manager.key, err = releaseauth.Public(publicKeyFile)
	if err != nil {
		return nil, err
	}
	stored, err := os.ReadFile(filepath.Join(root, "active.json"))
	if errors.Is(err, os.ErrNotExist) {
		return manager, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(stored, &manager.state); err != nil {
		return nil, err
	}
	if !manager.exists(manager.state.Current) || (manager.state.Previous != "" && !manager.exists(manager.state.Previous)) {
		return nil, errors.New("configured Web UI release files are missing")
	}
	return manager, nil
}

func (manager *Manager) files(version string) fs.FS {
	if version == "builtin" {
		return manager.builtin
	}
	return os.DirFS(filepath.Join(manager.root, version))
}

func (manager *Manager) exists(version string) bool {
	if version != "builtin" && !validVersion(version) {
		return false
	}
	info, err := fs.Stat(manager.files(version), "index.html")
	return err == nil && info.Mode().IsRegular()
}

func validVersion(value string) bool {
	return len(value) <= 64 && versionName.MatchString(value)
}

func (manager *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	manager.mu.RLock()
	state := manager.state
	manager.mu.RUnlock()

	current := manager.files(state.Current)
	if strings.HasPrefix(r.URL.Path, "/assets/") {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if fs.ValidPath(name) && state.Previous != "" {
			if _, err := fs.Stat(current, name); errors.Is(err, os.ErrNotExist) {
				current = manager.files(state.Previous)
			}
		}
	} else {
		w.Header().Set("Cache-Control", "no-store")
		// Two releases can contain an index with the same modification time.
		r = r.Clone(r.Context())
		r.Header.Del("If-Modified-Since")
		r.Header.Del("If-None-Match")
	}
	http.FileServerFS(current).ServeHTTP(w, r)
}

func (manager *Manager) Register(mux *http.ServeMux) {
	if len(manager.key) == 0 {
		return
	}
	mux.HandleFunc("GET /api/web-release", manager.info)
	mux.HandleFunc("PUT /api/web-release", manager.upload)
	mux.HandleFunc("POST /api/web-release/rollback", manager.rollback)
}

func (manager *Manager) info(w http.ResponseWriter, r *http.Request) {
	manager.mu.RLock()
	state := manager.state
	manager.mu.RUnlock()
	respond(w, state)
}

func (manager *Manager) upload(w http.ResponseWriter, r *http.Request) {
	signature, err := base64.StdEncoding.DecodeString(r.Header.Get("X-Mindplane-Signature"))
	if err != nil || len(signature) != ed25519.SignatureSize {
		http.Error(w, "expected an Ed25519 signature", http.StatusBadRequest)
		return
	}
	archive, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPackage))
	if err != nil {
		http.Error(w, "Web UI package could not be read within the size limit", http.StatusRequestEntityTooLarge)
		return
	}
	if !ed25519.Verify(manager.key, archive, signature) {
		http.Error(w, "Web UI signature is not valid", http.StatusBadRequest)
		return
	}
	state, err := manager.install(archive)
	if err != nil {
		switch {
		case errors.Is(err, errPackage):
			http.Error(w, err.Error(), http.StatusBadRequest)
		case errors.Is(err, errConflict):
			http.Error(w, err.Error(), http.StatusConflict)
		default:
			http.Error(w, "could not install Web UI", http.StatusInternalServerError)
		}
		return
	}
	respond(w, state)
}

func (manager *Manager) install(data []byte) (releaseState, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(reader.File) > 2048 {
		return releaseState{}, errPackage
	}
	release, err := inspect(reader)
	if err != nil {
		return releaseState{}, err
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	dest := filepath.Join(manager.root, release.Version)
	if _, err := os.Stat(dest); err == nil {
		return manager.state, errConflict
	} else if !errors.Is(err, os.ErrNotExist) {
		return manager.state, err
	}
	if err := os.MkdirAll(manager.root, 0o700); err != nil {
		return manager.state, err
	}
	staging, err := os.MkdirTemp(manager.root, ".web-")
	if err != nil {
		return manager.state, err
	}
	defer os.RemoveAll(staging)
	for _, file := range reader.File {
		if file.FileInfo().IsDir() {
			continue
		}
		if err := extract(file, filepath.Join(staging, filepath.FromSlash(file.Name))); err != nil {
			return manager.state, err
		}
	}
	if err := os.Rename(staging, dest); err != nil {
		return manager.state, err
	}
	next, err := manager.activate(releaseState{Current: release.Version, Previous: manager.state.Current})
	if err != nil {
		// An unpublished package can be retried after a state-file error.
		os.RemoveAll(dest)
	}
	return next, err
}

func inspect(reader *zip.Reader) (manifest, error) {
	var release manifest
	var total uint64
	index := false
	seen := make(map[string]bool, len(reader.File))
	for _, file := range reader.File {
		name := strings.TrimSuffix(file.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, `\:`) || seen[name] {
			return release, errPackage
		}
		seen[name] = true
		if file.FileInfo().IsDir() {
			continue
		}
		if !file.Mode().IsRegular() || file.UncompressedSize64 > maxExpanded-total {
			return release, errPackage
		}
		total += file.UncompressedSize64
		if name == "index.html" {
			index = true
		}
		if name == "mindplane-ui.json" {
			handle, err := file.Open()
			if err != nil {
				return release, errPackage
			}
			content, err := io.ReadAll(io.LimitReader(handle, 4097))
			handle.Close()
			if err != nil || len(content) > 4096 || json.Unmarshal(content, &release) != nil {
				return release, errPackage
			}
		}
	}
	if !index || !validVersion(release.Version) || release.API < oldestAPI || release.API > webAPI {
		return release, errPackage
	}
	return release, nil
}

func extract(file *zip.File, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	source, err := file.Open()
	if err != nil {
		return errPackage
	}
	defer source.Close()
	output, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(output, io.LimitReader(source, int64(file.UncompressedSize64)+1))
	closeErr := output.Close()
	if copyErr != nil || written != int64(file.UncompressedSize64) {
		return errPackage
	}
	return closeErr
}

func (manager *Manager) rollback(w http.ResponseWriter, r *http.Request) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if !manager.exists(manager.state.Previous) {
		http.Error(w, errConflict.Error(), http.StatusConflict)
		return
	}
	state, err := manager.activate(releaseState{Current: manager.state.Previous, Previous: manager.state.Current})
	if err != nil {
		http.Error(w, "could not restore Web UI", http.StatusInternalServerError)
		return
	}
	respond(w, state)
}

func (manager *Manager) activate(next releaseState) (releaseState, error) {
	data, _ := json.Marshal(next)
	if err := disk.WriteAtomic(filepath.Join(manager.root, "active.json"), data); err != nil {
		return manager.state, err
	}
	manager.state = next
	return next, nil
}

func respond(w http.ResponseWriter, state releaseState) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(state)
}
