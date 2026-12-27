package agent

import (
	"encoding/json"
	"errors"
	"maps"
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
	managed        map[string]managedSettings
	state          string
	resolveRelease func(string) (string, error)
	codexLogin     codexLogin
}

type providerSelection struct {
	ID    string `json:"id"`
	Model string `json:"model,omitempty"`
}

type registryState struct {
	providerSelection
	Managed map[string]managedSettings `json:"managed,omitempty"`
}

var providerID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// OpenRegistry uses configurations provisioned on the host filesystem. The
// Owner UI can also configure the built-in providers without executable paths.
func OpenRegistry(first, dir, state string, resolveRelease func(string) (string, error)) (*Registry, Provider, error) {
	registry := &Registry{first: first, dir: dir, state: state, resolveRelease: resolveRelease, managed: make(map[string]managedSettings)}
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
		var saved registryState
		if json.Unmarshal(record, &saved) != nil || !validSelectionID(saved.ID) {
			return nil, nil, errors.New("invalid persisted AI selection")
		}
		for id, settings := range saved.Managed {
			if err := settings.validate(id); err != nil {
				return nil, nil, err
			}
			registry.managed[id] = settings
		}
		registry.current, registry.model = saved.ID, saved.Model
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	provider, err := registry.provider(registry.current)
	if registry.current == "default" && first != "" && err != nil {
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

func validSelectionID(id string) bool {
	if id == "" || providerID.MatchString(id) {
		return true
	}
	kind, managed := strings.CutPrefix(id, "managed:")
	return managed && isManagedKind(kind)
}

func (registry *Registry) provider(id string) (Provider, error) {
	if id == "" {
		return nil, nil
	}
	if kind, managed := strings.CutPrefix(id, "managed:"); managed {
		if settings, ok := registry.managed[kind]; ok {
			return settings.build(kind)
		}
		return nil, errors.New("managed provider is not configured")
	}
	if path := registry.entries()[id]; path != "" {
		return load(path, registry.resolveRelease)
	}
	return nil, errors.New("unknown local provider")
}

func (registry *Registry) save(selection providerSelection, managed map[string]managedSettings) error {
	data, err := json.Marshal(registryState{providerSelection: selection, Managed: managed})
	if err != nil {
		return err
	}
	if err := disk.WriteAtomic(registry.state, data); err != nil {
		return err
	}
	registry.current, registry.model, registry.managed = selection.ID, selection.Model, managed
	return nil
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
	for kind, settings := range registry.managed {
		provider, err := settings.build(kind)
		name := managedNames[kind]
		if provider != nil {
			name = provider.Name()
		}
		result = append(result, providerChoice{
			ID: "managed:" + kind, Name: name + "（Web 設定）", Available: err == nil,
			DefaultModel: settings.Model, Models: settings.Models,
		})
	}
	slices.SortFunc(result, func(left, right providerChoice) int { return strings.Compare(left.ID, right.ID) })
	return result
}

func (registry *Registry) selectProvider(selection providerSelection, configure func(Provider)) error {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	provider, err := registry.provider(selection.ID)
	if err != nil {
		return err
	}
	provider, err = selectModel(provider, selection.Model)
	if err != nil {
		return err
	}
	if err := registry.save(selection, registry.managed); err != nil {
		return err
	}
	configure(provider)
	return nil
}

func (registry *Registry) Register(mux *http.ServeMux, configure func(Provider)) {
	registry.registerManaged(mux, configure)
	registry.registerLogin(mux)
	mux.HandleFunc("GET /api/ai/providers", func(w http.ResponseWriter, r *http.Request) {
		registry.mu.Lock()
		id, model := registry.current, registry.model
		choices, managed := registry.choices(), maps.Clone(registry.managed)
		registry.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(struct {
			Active  string                     `json:"active"`
			Model   string                     `json:"model,omitempty"`
			Choices []providerChoice           `json:"choices"`
			Managed map[string]managedSettings `json:"managed"`
		}{id, model, choices, managed})
	})
	mux.HandleFunc("POST /api/ai/selection", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
			return
		}
		var selection providerSelection
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&selection); err != nil || !validSelectionID(selection.ID) {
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
