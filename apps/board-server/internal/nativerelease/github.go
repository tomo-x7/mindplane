package nativerelease

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var (
	repositoryPath = regexp.MustCompile(`^/[a-zA-Z0-9][a-zA-Z0-9-]{0,38}/[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,99}$`)
	releaseTag     = regexp.MustCompile(`^v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
	errNoRelease   = errors.New("no compatible GitHub release asset")
	errFeed        = errors.New("GitHub release could not be read or verified")
	errOldRelease  = errors.New("GitHub release is older than the installed version")
)

type githubSource struct {
	repository string
	client     *http.Client
}

type githubRelease struct {
	Tag        string        `json:"tag_name"`
	Draft      bool          `json:"draft"`
	Prerelease bool          `json:"prerelease"`
	Assets     []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
	State  string `json:"state"`
	Size   int64  `json:"size"`
}

type Update struct {
	Tag       string `json:"tag"`
	Current   string `json:"current"`
	Available bool   `json:"available"`
}

type githubOrigin struct {
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	Asset      string `json:"asset"`
	Digest     string `json:"sha256"`
}

func parseGitHubRepository(value string) (string, error) {
	address, err := url.Parse(value)
	if err != nil || address.Scheme != "https" || !strings.EqualFold(address.Host, "github.com") ||
		address.User != nil || address.RawQuery != "" || address.ForceQuery || address.Fragment != "" ||
		address.RawPath != "" || strings.Contains(value, "#") {
		return "", errors.New("release repository must be an HTTPS github.com/OWNER/REPO URL")
	}
	path := strings.TrimSuffix(strings.TrimSuffix(address.Path, "/"), ".git")
	if !repositoryPath.MatchString(path) {
		return "", errors.New("release repository must be an HTTPS github.com/OWNER/REPO URL")
	}
	return strings.ToLower(strings.TrimPrefix(path, "/")), nil
}

func newGitHubSource(value string) (*githubSource, error) {
	repo, err := parseGitHubRepository(value)
	if err != nil {
		return nil, err
	}
	return &githubSource{repository: repo, client: &http.Client{
		Timeout: 90 * time.Second,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !allowedGitHubRedirect(via[0].URL.Host, next.URL) {
				return errFeed
			}
			return nil
		},
	}}, nil
}

func allowedGitHubRedirect(from string, next *url.URL) bool {
	if next.Scheme != "https" || next.User != nil {
		return false
	}
	switch from {
	case "api.github.com":
		return next.Host == "api.github.com"
	case "github.com":
		switch next.Host {
		case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
			return true
		}
	}
	return false
}

func (source *githubSource) get(ctx context.Context, address, accept string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errFeed
	}
	request.Header.Set("Accept", accept)
	response, err := source.client.Do(request)
	if err != nil {
		return nil, errFeed
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusNotFound:
		return nil, errNoRelease
	case http.StatusOK:
	default:
		return nil, fmt.Errorf("%w (HTTP %d)", errFeed, response.StatusCode)
	}
	data, err := readLimit(response.Body, limit)
	if err != nil {
		return nil, errFeed
	}
	return data, nil
}

func assetName(slot string) string {
	return fmt.Sprintf("mindplane-%s-%s-%s.zip", slot, runtime.GOOS, runtime.GOARCH)
}

func (source *githubSource) find(ctx context.Context, slot, tag string) (githubOrigin, int64, error) {
	if !validSlot(slot) || (tag != "" && !releaseTag.MatchString(tag)) {
		return githubOrigin{}, 0, invalidPackage
	}
	endpoint := "https://api.github.com/repos/" + source.repository + "/releases/latest"
	if tag != "" {
		endpoint = "https://api.github.com/repos/" + source.repository + "/releases/tags/" + tag
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	data, err := source.get(ctx, endpoint, "application/vnd.github+json", 2<<20)
	if err != nil {
		return githubOrigin{}, 0, err
	}
	var release githubRelease
	if json.Unmarshal(data, &release) != nil {
		return githubOrigin{}, 0, errFeed
	}
	if release.Draft || release.Prerelease || !releaseTag.MatchString(release.Tag) || (tag != "" && tag != release.Tag) {
		return githubOrigin{}, 0, errNoRelease
	}
	name := assetName(slot)
	for _, asset := range release.Assets {
		if asset.Name != name || asset.State != "uploaded" {
			continue
		}
		hash, ok := strings.CutPrefix(asset.Digest, "sha256:")
		if !ok || !digestPattern.MatchString(hash) || asset.Size <= 0 || asset.Size > MaxPackage {
			return githubOrigin{}, 0, errFeed
		}
		return githubOrigin{source.repository, release.Tag, name, hash}, asset.Size, nil
	}
	return githubOrigin{}, 0, errNoRelease
}

func (source *githubSource) download(ctx context.Context, origin githubOrigin, size int64) ([]byte, error) {
	endpoint := "https://github.com/" + origin.Repository + "/releases/download/" + origin.Tag + "/" + origin.Asset
	data, err := source.get(ctx, endpoint, "application/octet-stream", size)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != size || digest(data) != origin.Digest {
		return nil, errFeed
	}
	return data, nil
}

// newerRelease compares stable release versions. Legacy named versions are
// incomparable and can be migrated to the GitHub release stream.
func newerRelease(tag, current string) bool {
	wanted := releaseTag.FindStringSubmatch(tag)
	if wanted == nil {
		return false
	}
	installed := releaseTag.FindStringSubmatch("v" + current)
	if installed == nil {
		return true
	}
	for i := 1; i < len(wanted); i++ {
		next, _ := strconv.Atoi(wanted[i])
		old, _ := strconv.Atoi(installed[i])
		if next != old {
			return next > old
		}
	}
	return false
}

func (manager *Manager) CheckUpdate(ctx context.Context, slot string) (Update, error) {
	if manager.github == nil {
		return Update{}, errNoRelease
	}
	origin, _, err := manager.github.find(ctx, slot, "")
	if err != nil {
		return Update{}, err
	}
	state, err := manager.State(slot)
	if err != nil {
		return Update{}, err
	}
	return Update{origin.Tag, state.Current, newerRelease(origin.Tag, state.Current)}, nil
}

func (manager *Manager) UpdateFromGitHub(ctx context.Context, slot, tag string) (State, error) {
	if manager.github == nil {
		return State{}, errNoRelease
	}
	origin, size, err := manager.github.find(ctx, slot, tag)
	if err != nil {
		return State{}, err
	}
	state, err := manager.State(slot)
	if err != nil {
		return State{}, err
	}
	if state.Current == origin.Tag[1:] {
		if _, err := manager.verifyProgram(slot, state.Current); err != nil {
			return State{}, err
		}
		return state, nil
	}
	if !newerRelease(origin.Tag, state.Current) {
		return State{}, errOldRelease
	}
	data, err := manager.github.download(ctx, origin, size)
	if err != nil {
		return State{}, err
	}
	return manager.install(ctx, data, &origin, slot)
}
