package nativerelease

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGitHubReleaseUpdateAndRollbackWithoutKeys(t *testing.T) {
	if (runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows") ||
		(runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("unsupported release target")
	}
	const slot = "board-server"
	const repo = "https://github.com/example/mindplane"
	root := t.TempDir()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "linux" {
		program = filepath.Join(root, "test-program")
		if err := os.WriteFile(program, testELF(), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	versions := map[string][]byte{}
	for _, version := range []string{"1.1.0", "1.10.0"} {
		archive, signature, err := BuildPackage(program, "", Manifest{Slot: slot, Version: version, OS: runtime.GOOS, Arch: runtime.GOARCH})
		if err != nil || signature != "" {
			t.Fatalf("package %s: version has unexpected signature or error %v", version, err)
		}
		versions["v"+version] = archive
	}

	manager, err := OpenWithGitHub(root, "", repo)
	if err != nil {
		t.Fatal(err)
	}
	latest := "v1.1.0"
	badDigest := false
	downloads := 0
	manager.github.client.Transport = releaseTransport(func(r *http.Request) *http.Response {
		var body []byte
		status := http.StatusOK
		switch {
		case r.URL.String() == "https://api.github.com/repos/example/mindplane/releases/latest":
			body = releaseMetadata(t, latest, versions[latest], badDigest)
		case strings.HasPrefix(r.URL.String(), "https://api.github.com/repos/example/mindplane/releases/tags/"):
			tag := filepath.Base(r.URL.Path)
			if archive := versions[tag]; archive != nil {
				body = releaseMetadata(t, tag, archive, badDigest)
			} else {
				status = http.StatusNotFound
			}
		case strings.HasPrefix(r.URL.String(), "https://github.com/example/mindplane/releases/download/") && filepath.Base(r.URL.Path) == assetName(slot):
			downloads++
			body = versions[filepath.Base(filepath.Dir(r.URL.Path))]
		default:
			t.Fatalf("unexpected GitHub request: %s", r.URL)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body)), Header: make(http.Header)}
	})

	ctx := context.Background()
	check, err := manager.CheckUpdate(ctx, slot)
	if err != nil || !check.Available || check.Tag != latest || downloads != 0 {
		t.Fatalf("check fetched the wrong release or downloaded the archive: %+v, %v", check, err)
	}
	if _, err := manager.Install(ctx, versions[latest], strings.Repeat("A", 86)+"=="); !errors.Is(err, invalidPackage) {
		t.Fatalf("unsigned local upload was accepted: %v", err)
	}
	state, err := manager.UpdateFromGitHub(ctx, slot, latest)
	if err != nil || state.Current != "1.1.0" {
		t.Fatalf("initial install: %+v, %v", state, err)
	}
	latest = "v1.10.0"
	badDigest = true
	if _, err := manager.UpdateFromGitHub(ctx, slot, ""); !errors.Is(err, errFeed) {
		t.Fatalf("archive with the wrong GitHub digest was accepted: %v", err)
	}
	state, err = manager.State(slot)
	if err != nil || state.Current != "1.1.0" {
		t.Fatalf("failed update changed state: %+v, %v", state, err)
	}
	badDigest = false
	state, err = manager.UpdateFromGitHub(ctx, slot, "")
	if err != nil || state.Current != "1.10.0" || state.Previous != "1.1.0" {
		t.Fatalf("numeric version selection failed: %+v, %v", state, err)
	}
	if _, err := manager.UpdateFromGitHub(ctx, slot, "v1.1.0"); !errors.Is(err, errOldRelease) {
		t.Fatalf("an older GitHub version overwrote the active version: %v", err)
	}
	reopened, err := OpenWithGitHub(root, "", repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Resolve(slot); err != nil {
		t.Fatalf("registered GitHub version could not be launched offline: %v", err)
	}
	otherRepo, err := OpenWithGitHub(root, "", "https://github.com/other/mindplane")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := otherRepo.Resolve(slot); !errors.Is(err, invalidPackage) {
		t.Fatalf("launch from a different trust source: %v", err)
	}
	if state, err := reopened.Rollback(ctx, slot); err != nil || state.Current != "1.1.0" {
		t.Fatalf("rollback: %+v, %v", state, err)
	}
	if state, err := manager.UpdateFromGitHub(ctx, slot, latest); err != nil || state.Current != "1.10.0" {
		t.Fatalf("could not reapply existing release after rollback: %+v, %v", state, err)
	}
}

func releaseMetadata(t *testing.T, tag string, archive []byte, badDigest bool) []byte {
	t.Helper()
	checksum := digest(archive)
	if badDigest {
		checksum = strings.Repeat("0", 64)
	}
	data, err := json.Marshal(githubRelease{
		Tag: tag, Assets: []githubAsset{{
			Name: assetName("board-server"), State: "uploaded", Digest: "sha256:" + checksum, Size: int64(len(archive)),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestGitHubRepositoryAndDownloadHostRestrictions(t *testing.T) {
	valid := "https://github.com/Example/Mindplane.git/"
	if got, err := parseGitHubRepository(valid); err != nil || got != "example/mindplane" {
		t.Fatalf("repository normalization: %q, %v", got, err)
	}
	for _, value := range []string{
		"http://github.com/example/mindplane", "https://github.com.evil.example/example/mindplane",
		"https://user@github.com/example/mindplane", "https://github.com:443/example/mindplane",
		"https://github.com/example/mindplane/releases", "https://github.com/example/mindplane?key=x",
		"https://github.com/example/mindplane#fragment", "https://github.com/example/../different",
	} {
		if _, err := parseGitHubRepository(value); err == nil {
			t.Errorf("accepted %s", value)
		}
	}
	for _, test := range []struct {
		from    string
		to      string
		allowed bool
	}{
		{"github.com", "https://release-assets.githubusercontent.com/file", true},
		{"api.github.com", "https://api.github.com/repositories/42/releases/latest", true},
		{"api.github.com", "https://github.com/user/repo", false},
		{"github.com", "https://release-assets.githubusercontent.com.invalid/file", false},
		{"github.com", "http://release-assets.githubusercontent.com/file", false},
		{"github.com", "http://127.0.0.1/file", false},
	} {
		target, err := url.Parse(test.to)
		if err != nil {
			t.Fatal(err)
		}
		if allowedGitHubRedirect(test.from, target) != test.allowed {
			t.Errorf("unexpected redirect decision for %s → %s", test.from, test.to)
		}
	}
}

type releaseTransport func(*http.Request) *http.Response

func (transport releaseTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return transport(r), nil
}

// A minimal ELF header exercises archive verification without compiling a
// second executable in the Linux test suite.
func testELF() []byte {
	header := make([]byte, 64)
	copy(header, "\x7fELF\x02\x01\x01")
	binary.LittleEndian.PutUint16(header[16:], 2)
	machine := uint16(62)
	if runtime.GOARCH == "arm64" {
		machine = 183
	}
	binary.LittleEndian.PutUint16(header[18:], machine)
	binary.LittleEndian.PutUint32(header[20:], 1)
	binary.LittleEndian.PutUint16(header[52:], 64)
	return header
}
