package nativerelease

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/disk"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/releaseauth"
)

var (
	errConflict = errors.New("version is already installed or there is no previous version")
	errBusy     = errors.New("another native release operation is in progress")
)

type State struct {
	Slot     string `json:"slot"`
	Current  string `json:"current"`
	Previous string `json:"previous,omitempty"`
}

type Manager struct {
	root   string
	key    ed25519.PublicKey
	github *githubSource
}

func Open(root, publicKey string) (*Manager, error) {
	return OpenWithGitHub(root, publicKey, "")
}

func OpenWithGitHub(root, publicKey, repository string) (*Manager, error) {
	if root == "" || (publicKey == "" && repository == "") {
		return nil, errors.New("native releases require a directory and a GitHub repository or Ed25519 public key")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	manager := &Manager{root: root}
	if publicKey != "" {
		key, err := releaseauth.Public(publicKey)
		if err != nil {
			return nil, err
		}
		manager.key = key
	}
	if repository != "" {
		source, err := newGitHubSource(repository)
		if err != nil {
			return nil, err
		}
		manager.github = source
	}
	return manager, nil
}

func (manager *Manager) State(slot string) (State, error) {
	if !validSlot(slot) {
		return State{}, invalidPackage
	}
	path := filepath.Join(manager.root, slot, "active.json")
	content, err := readFile(path, 4096)
	if errors.Is(err, os.ErrNotExist) {
		return State{Slot: slot}, nil
	}
	if err != nil {
		return State{}, err
	}
	var state State
	if json.Unmarshal(content, &state) != nil || state.Slot != slot || !versionName.MatchString(state.Current) ||
		(state.Previous != "" && (!versionName.MatchString(state.Previous) || state.Previous == state.Current)) {
		return State{}, invalidPackage
	}
	return state, nil
}

func (manager *Manager) States() ([]State, error) {
	states := []State{}
	entries, err := os.ReadDir(manager.root)
	if errors.Is(err, os.ErrNotExist) {
		return states, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !validSlot(entry.Name()) {
			continue
		}
		state, err := manager.State(entry.Name())
		if err != nil {
			return nil, err
		}
		if state.Current != "" {
			states = append(states, state)
		}
	}
	slices.SortFunc(states, func(a, b State) int { return strings.Compare(a.Slot, b.Slot) })
	return states, nil
}

func (manager *Manager) lock(ctx context.Context, slot string) (string, func(), error) {
	if !validSlot(slot) {
		return "", nil, invalidPackage
	}
	folder := filepath.Join(manager.root, slot)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", nil, err
	}
	lock := flock.New(filepath.Join(folder, ".lock"))
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	ok, err := lock.TryLockContext(ctx, 50*time.Millisecond)
	if err != nil || !ok {
		lock.Close()
		return "", nil, errBusy
	}
	return folder, func() { lock.Close() }, nil
}

func (manager *Manager) Install(ctx context.Context, archive []byte, signature string) (State, error) {
	if len(manager.key) == 0 || len(archive) > MaxPackage || !releaseauth.Verify(manager.key, archive, signature) {
		return State{}, invalidPackage
	}
	return manager.install(ctx, archive, nil, "")
}

func (manager *Manager) install(ctx context.Context, archive []byte, origin *githubOrigin, slot string) (State, error) {
	manifest, metadata, metadataSignature, program, err := manager.unpack(archive, origin != nil)
	if err != nil {
		return State{}, err
	}
	if origin != nil && (manifest.Slot != slot || manifest.Version != origin.Tag[1:]) {
		return State{}, invalidPackage
	}
	folder, unlock, err := manager.lock(ctx, manifest.Slot)
	if err != nil {
		return State{}, err
	}
	defer unlock()
	previous, err := manager.State(manifest.Slot)
	if err != nil {
		return State{}, err
	}
	destination := filepath.Join(folder, "v-"+manifest.Version)
	if origin != nil && !newerRelease(origin.Tag, previous.Current) {
		if previous.Current == manifest.Version {
			return manager.reuseGitHubVersion(destination, manifest, *origin, previous)
		}
		return State{}, errOldRelease
	}
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return State{}, err
		}
		if origin != nil {
			return manager.reuseGitHubVersion(destination, manifest, *origin, previous)
		}
		return State{}, errConflict
	}
	staging, err := os.MkdirTemp(folder, ".native-")
	if err != nil {
		return State{}, err
	}
	defer os.RemoveAll(staging)
	if err := disk.WriteAtomic(filepath.Join(staging, "manifest.json"), metadata); err != nil {
		return State{}, err
	}
	if origin == nil {
		if err := disk.WriteAtomic(filepath.Join(staging, "manifest.sig"), metadataSignature); err != nil {
			return State{}, err
		}
	} else {
		data, err := json.Marshal(origin)
		if err != nil {
			return State{}, err
		}
		if err := disk.WriteAtomic(filepath.Join(staging, "github.json"), data); err != nil {
			return State{}, err
		}
	}
	programFile := filepath.Join(staging, executable())
	if err := disk.WriteAtomic(programFile, program); err != nil {
		return State{}, err
	}
	if err := os.Chmod(programFile, 0o700); err != nil {
		return State{}, err
	}
	if err := os.Rename(staging, destination); err != nil {
		return State{}, err
	}
	state, err := writeState(folder, State{manifest.Slot, manifest.Version, previous.Current})
	if err != nil {
		os.RemoveAll(destination)
	}
	return state, err
}

func (manager *Manager) reuseGitHubVersion(directory string, manifest Manifest, origin githubOrigin, state State) (State, error) {
	record, err := readGitHubOrigin(directory)
	if err != nil || record != origin {
		return State{}, errConflict
	}
	if _, err := manager.verifyProgram(manifest.Slot, manifest.Version); err != nil {
		return State{}, err
	}
	if state.Current == manifest.Version {
		return state, nil
	}
	return writeState(filepath.Dir(directory), State{manifest.Slot, manifest.Version, state.Current})
}

func (manager *Manager) unpack(archive []byte, fromGitHub bool) (manifest Manifest, metadata, signature, program []byte, err error) {
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	wantFiles := 3
	if fromGitHub {
		wantFiles = 2
	}
	if err != nil || len(reader.File) != wantFiles {
		return manifest, nil, nil, nil, invalidPackage
	}
	files := make(map[string]*zip.File)
	for _, file := range reader.File {
		if !file.Mode().IsRegular() || files[file.Name] != nil {
			return manifest, nil, nil, nil, invalidPackage
		}
		files[file.Name] = file
	}
	if metadata, err = zipMember(files["manifest.json"], 4096); err != nil {
		return
	}
	if !fromGitHub {
		signature, err = zipMember(files["manifest.sig"], 256)
		if err != nil {
			return
		}
		if !releaseauth.Verify(manager.key, metadata, string(signature)) {
			err = invalidPackage
			return
		}
	}
	if manifest, err = checkManifest(metadata); err != nil {
		return
	}
	if program, err = zipMember(files["program"], maxProgram); err != nil {
		return
	}
	if digest(program) != manifest.SHA256 || !matchesTarget(program, manifest.OS, manifest.Arch) {
		err = invalidPackage
	}
	return
}

func zipMember(file *zip.File, limit int64) ([]byte, error) {
	if file == nil || file.UncompressedSize64 > uint64(limit) {
		return nil, invalidPackage
	}
	reader, err := file.Open()
	if err != nil {
		return nil, invalidPackage
	}
	defer reader.Close()
	content, err := readLimit(reader, limit)
	if err != nil || uint64(len(content)) != file.UncompressedSize64 {
		return nil, invalidPackage
	}
	return content, nil
}

func checkManifest(metadata []byte) (Manifest, error) {
	var manifest Manifest
	if json.Unmarshal(metadata, &manifest) != nil ||
		!manifest.valid() || manifest.OS != runtime.GOOS || manifest.Arch != runtime.GOARCH {
		return Manifest{}, invalidPackage
	}
	return manifest, nil
}

func (manager *Manager) Rollback(ctx context.Context, slot string) (State, error) {
	folder, unlock, err := manager.lock(ctx, slot)
	if err != nil {
		return State{}, err
	}
	defer unlock()
	state, err := manager.State(slot)
	if err != nil {
		return State{}, err
	}
	if state.Previous == "" {
		return State{}, errConflict
	}
	if _, err := manager.verifyProgram(slot, state.Previous); err != nil {
		return State{}, err
	}
	return writeState(folder, State{slot, state.Previous, state.Current})
}

func writeState(folder string, state State) (State, error) {
	data, err := json.Marshal(state)
	if err != nil {
		return State{}, err
	}
	return state, disk.WriteAtomic(filepath.Join(folder, "active.json"), data)
}

func executable() string {
	if runtime.GOOS == "windows" {
		return "program.exe"
	}
	return "program"
}

func (manager *Manager) Resolve(slot string) (string, error) {
	state, err := manager.State(slot)
	if err != nil {
		return "", err
	}
	if state.Current == "" {
		return "", os.ErrNotExist
	}
	return manager.verifyProgram(slot, state.Current)
}

func (manager *Manager) verifyProgram(slot, version string) (string, error) {
	folder := filepath.Join(manager.root, slot, "v-"+version)
	metadata, err := readFile(filepath.Join(folder, "manifest.json"), 4096)
	if err != nil {
		return "", err
	}
	manifest, err := checkManifest(metadata)
	if err != nil || manifest.Slot != slot || manifest.Version != version {
		return "", invalidPackage
	}
	signature, err := readFile(filepath.Join(folder, "manifest.sig"), 256)
	if errors.Is(err, os.ErrNotExist) && manager.github != nil {
		origin, err := readGitHubOrigin(folder)
		if err != nil || origin.Repository != manager.github.repository || origin.Tag != "v"+version ||
			origin.Asset != assetName(slot) || !digestPattern.MatchString(origin.Digest) {
			return "", invalidPackage
		}
	} else if err != nil || len(manager.key) == 0 || !releaseauth.Verify(manager.key, metadata, string(signature)) {
		return "", invalidPackage
	}
	programFile := filepath.Join(folder, executable())
	program, err := os.Open(programFile)
	if err != nil {
		return "", err
	}
	defer program.Close()
	hash := sha256.New()
	written, err := io.Copy(hash, io.LimitReader(program, maxProgram+1))
	if err != nil || written > maxProgram || hex.EncodeToString(hash.Sum(nil)) != manifest.SHA256 {
		return "", invalidPackage
	}
	return programFile, nil
}

func readGitHubOrigin(folder string) (githubOrigin, error) {
	record, err := readFile(filepath.Join(folder, "github.json"), 4096)
	if err != nil {
		return githubOrigin{}, err
	}
	var origin githubOrigin
	if err := json.Unmarshal(record, &origin); err != nil {
		return githubOrigin{}, invalidPackage
	}
	return origin, nil
}

func (manager *Manager) ResolveAdapter(slot string) (string, error) {
	if !slotName.MatchString(slot) {
		return "", invalidPackage
	}
	return manager.Resolve(slot)
}
