package agent

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"mime"
	"net/http"
)

var managedNames = map[string]string{
	"codex": "Codex", "claude": "Claude", "antigravity": "Antigravity",
}

func isManagedKind(kind string) bool {
	return managedNames[kind] != ""
}

type managedSettings struct {
	Model  string   `json:"model,omitempty"`
	Models []string `json:"models,omitempty"`
}

func (settings managedSettings) validate(kind string) error {
	if !isManagedKind(kind) {
		return errors.New("unknown built-in provider")
	}
	if kind == "antigravity" && (settings.Model != "" || len(settings.Models) != 0) {
		return errors.New("configure the Antigravity model in its CLI")
	}
	if settings.Model != "" && !modelName.MatchString(settings.Model) {
		return errors.New("invalid default model ID")
	}
	if len(settings.Models) > 32 {
		return errors.New("too many explicitly selectable models")
	}
	for _, model := range settings.Models {
		if !modelName.MatchString(model) {
			return errors.New("invalid selectable model ID")
		}
	}
	return nil
}

func (settings managedSettings) build(kind string) (Provider, error) {
	return buildProvider(config{Type: kind, Model: settings.Model, Models: settings.Models}, nil)
}

func (registry *Registry) setManaged(kind string, settings *managedSettings, configure func(Provider)) error {
	registry.mu.Lock()
	defer registry.mu.Unlock()

	next := maps.Clone(registry.managed)
	selection := providerSelection{ID: registry.current, Model: registry.model}
	active := selection.ID == "managed:"+kind
	var provider Provider
	if settings == nil {
		delete(next, kind)
		if active {
			selection = providerSelection{}
		}
	} else {
		next[kind] = *settings
		if active {
			provider, _ = settings.build(kind)
			if selected, err := selectModel(provider, selection.Model); err == nil {
				provider = selected
			} else {
				selection.Model = ""
			}
		}
	}
	if err := registry.save(selection, next); err != nil {
		return err
	}
	if active {
		configure(provider)
	}
	return nil
}

func (registry *Registry) registerManaged(mux *http.ServeMux, configure func(Provider)) {
	handle := func(w http.ResponseWriter, r *http.Request) {
		kind := r.PathValue("kind")
		if !isManagedKind(kind) {
			http.NotFound(w, r)
			return
		}
		var settings *managedSettings
		if r.Method == http.MethodPut {
			media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || media != "application/json" {
				http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
				return
			}
			decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
			decoder.DisallowUnknownFields()
			settings = &managedSettings{}
			var extra json.RawMessage
			if decoder.Decode(settings) != nil || decoder.Decode(&extra) != io.EOF {
				http.Error(w, "invalid built-in provider settings", http.StatusBadRequest)
				return
			}
			if err := settings.validate(kind); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		if err := registry.setManaged(kind, settings, configure); err != nil {
			http.Error(w, "could not save provider settings", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
	mux.HandleFunc("PUT /api/ai/providers/managed/{kind}", handle)
	mux.HandleFunc("DELETE /api/ai/providers/managed/{kind}", handle)
}
