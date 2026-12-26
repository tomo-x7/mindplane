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
	root string
	key  ed25519.PublicKey
}

func Open(root, publicKey string) (*Manager, error) {
	if root == "" || publicKey == "" {
		return nil, errors.New("native release directory and Ed25519 public key are required")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	key, err := releaseauth.Public(publicKey)
	if err != nil {
		return nil, err
	}
	return &Manager{root: root, key: key}, nil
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
	if len(archive) > MaxPackage || !releaseauth.Verify(manager.key, archive, signature) {
		return State{}, invalidPackage
	}
	manifest, metadata, metadataSignature, program, err := manager.unpack(archive)
	if err != nil {
		return State{}, err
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
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return State{}, errConflict
		}
		return State{}, err
	}
	staging, err := os.MkdirTemp(folder, ".native-")
	if err != nil {
		return State{}, err
	}
	defer os.RemoveAll(staging)
	if err := disk.WriteAtomic(filepath.Join(staging, "manifest.json"), metadata); err != nil {
		return State{}, err
	}
	if err := disk.WriteAtomic(filepath.Join(staging, "manifest.sig"), metadataSignature); err != nil {
		return State{}, err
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

func (manager *Manager) unpack(archive []byte) (manifest Manifest, metadata, signature, program []byte, err error) {
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil || len(reader.File) != 3 {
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
	if signature, err = zipMember(files["manifest.sig"], 256); err != nil {
		return
	}
	if manifest, err = manager.checkManifest(metadata, signature); err != nil {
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

func (manager *Manager) checkManifest(metadata, signature []byte) (Manifest, error) {
	var manifest Manifest
	if !releaseauth.Verify(manager.key, metadata, string(signature)) || json.Unmarshal(metadata, &manifest) != nil ||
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
	signature, err := readFile(filepath.Join(folder, "manifest.sig"), 256)
	if err != nil {
		return "", err
	}
	manifest, err := manager.checkManifest(metadata, signature)
	if err != nil || manifest.Slot != slot || manifest.Version != version {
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

func (manager *Manager) ResolveAdapter(slot string) (string, error) {
	if !slotName.MatchString(slot) {
		return "", invalidPackage
	}
	return manager.Resolve(slot)
}
