package agent

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/disk"
)

type providerChoice struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Available    bool     `json:"available"`
	DefaultModel string   `json:"defaultModel,omitempty"`
	Models       []string `json:"models,omitempty"`
}

type Registry struct {
	mu             sync.Mutex
	first          string
	dir            string
	current        string
	model          string
	state          string
	resolveRelease func(string) (string, error)
}

type providerSelection struct {
	ID    string `json:"id"`
	Model string `json:"model,omitempty"`
}

var providerID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// OpenRegistry uses configurations provisioned on the host filesystem. The
// Owner UI can select a name from this list, never specify a command or path.
func OpenRegistry(first, dir, state string, resolveRelease func(string) (string, error)) (*Registry, Provider, error) {
	registry := &Registry{first: first, dir: dir, state: state, resolveRelease: resolveRelease}
	if dir != "" {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return nil, nil, errors.New("AI providers path must be a directory")
		}
	}
	if first != "" {
		registry.current = "default"
	}
	record, err := os.ReadFile(state)
	if err == nil {
		var selected providerSelection
		if json.Unmarshal(record, &selected) != nil || (selected.ID != "" && !providerID.MatchString(selected.ID)) {
			return nil, nil, errors.New("invalid persisted AI selection")
		}
		registry.current, registry.model = selected.ID, selected.Model
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	path := registry.entries()[registry.current]
	if path == "" {
		return registry, nil, nil
	}
	provider, err := load(path, registry.resolveRelease)
	if path == first && err != nil {
		return nil, nil, err
	}
	if selected, err := selectModel(provider, registry.model); err == nil {
		provider = selected
	} else {
		registry.model = ""
	}
	return registry, provider, nil
}

func (registry *Registry) entries() map[string]string {
	entries := make(map[string]string)
	if registry.dir != "" {
		files, _ := os.ReadDir(registry.dir)
		for _, file := range files {
			name := strings.TrimSuffix(file.Name(), ".json")
			info, err := file.Info()
			if err == nil && info.Mode().IsRegular() && strings.HasSuffix(file.Name(), ".json") && providerID.MatchString(name) {
				entries[name] = filepath.Join(registry.dir, file.Name())
			}
		}
	}
	if registry.first != "" {
		entries["default"] = registry.first
	}
	return entries
}

func (registry *Registry) choices() []providerChoice {
	result := []providerChoice{{ID: "", Name: "ローカル記録", Available: true}}
	for id, path := range registry.entries() {
		provider, err := load(path, registry.resolveRelease)
		name := id
		if err == nil && id == "default" {
			name = provider.Name()
		}
		entry := providerChoice{ID: id, Name: name, Available: err == nil}
		if configured, ok := provider.(*stdioProvider); ok {
			entry.DefaultModel, entry.Models = configured.Model, configured.Models
		}
		result = append(result, entry)
	}
	slices.SortFunc(result, func(left, right providerChoice) int { return strings.Compare(left.ID, right.ID) })
	return result
}

func (registry *Registry) selectProvider(selection providerSelection, configure func(Provider)) error {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	var provider Provider
	if selection.ID != "" {
		path := registry.entries()[selection.ID]
		if path == "" {
			return errors.New("unknown local provider")
		}
		var err error
		provider, err = load(path, registry.resolveRelease)
		if err != nil {
			return errors.New("local provider is unavailable")
		}
	}
	provider, err := selectModel(provider, selection.Model)
	if err != nil {
		return err
	}
	data, _ := json.Marshal(selection)
	if err := disk.WriteAtomic(registry.state, data); err != nil {
		return err
	}
	registry.current, registry.model = selection.ID, selection.Model
	configure(provider)
	return nil
}

func (registry *Registry) Register(mux *http.ServeMux, configure func(Provider)) {
	mux.HandleFunc("GET /api/ai/providers", func(w http.ResponseWriter, r *http.Request) {
		registry.mu.Lock()
		id, model := registry.current, registry.model
		registry.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(struct {
			Active  string           `json:"active"`
			Model   string           `json:"model,omitempty"`
			Choices []providerChoice `json:"choices"`
		}{id, model, registry.choices()})
	})
	mux.HandleFunc("POST /api/ai/selection", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
			return
		}
		var selection providerSelection
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&selection); err != nil || (selection.ID != "" && !providerID.MatchString(selection.ID)) {
			http.Error(w, "invalid provider selection", http.StatusBadRequest)
			return
		}
		if err := registry.selectProvider(selection, configure); err != nil {
			http.Error(w, "could not select provider", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
