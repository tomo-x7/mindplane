package nativerelease

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"
)

func (manager *Manager) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/native-releases", manager.list)
	mux.HandleFunc("GET /api/native-releases/source", manager.sourceInfo)
	if len(manager.key) != 0 {
		mux.HandleFunc("PUT /api/native-releases", manager.upload)
	}
	if manager.github != nil {
		mux.HandleFunc("GET /api/native-releases/{slot}/update", manager.checkUpdate)
		mux.HandleFunc("POST /api/native-releases/{slot}/update", manager.update)
	}
	mux.HandleFunc("POST /api/native-releases/{slot}/rollback", manager.rollback)
}

func (manager *Manager) sourceInfo(w http.ResponseWriter, r *http.Request) {
	var repository string
	if manager.github != nil {
		repository = "https://github.com/" + manager.github.repository
	}
	writeJSON(w, struct {
		Repository   string `json:"repository,omitempty"`
		SignedUpload bool   `json:"signedUpload"`
	}{repository, len(manager.key) != 0})
}

func (manager *Manager) checkUpdate(w http.ResponseWriter, r *http.Request) {
	update, err := manager.CheckUpdate(r.Context(), r.PathValue("slot"))
	if err != nil {
		writeNativeError(w, err)
		return
	}
	writeJSON(w, update)
}

func (manager *Manager) update(w http.ResponseWriter, r *http.Request) {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	var request struct {
		Tag string `json:"tag"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&request); err != nil || !releaseTag.MatchString(request.Tag) || dec.Decode(new(any)) != io.EOF {
		writeNativeError(w, invalidPackage)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
	state, err := manager.UpdateFromGitHub(r.Context(), r.PathValue("slot"), request.Tag)
	if err != nil {
		writeNativeError(w, err)
		return
	}
	writeJSON(w, state)
}

func (manager *Manager) list(w http.ResponseWriter, r *http.Request) {
	states, err := manager.States()
	if err != nil {
		writeNativeError(w, err)
		return
	}
	writeJSON(w, states)
}

func (manager *Manager) upload(w http.ResponseWriter, r *http.Request) {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/zip" {
		http.Error(w, "expected application/zip", http.StatusUnsupportedMediaType)
		return
	}
	if r.Header.Get("X-Mindplane-Signature") == "" {
		writeNativeError(w, invalidPackage)
		return
	}
	deadline := time.Now().Add(2 * time.Minute)
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(deadline)
	_ = controller.SetWriteDeadline(deadline)
	archive, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxPackage))
	if err != nil {
		http.Error(w, "could not read native release ZIP within the size limit", http.StatusRequestEntityTooLarge)
		return
	}
	state, err := manager.Install(r.Context(), archive, r.Header.Get("X-Mindplane-Signature"))
	if err != nil {
		writeNativeError(w, err)
		return
	}
	writeJSON(w, state)
}

func (manager *Manager) rollback(w http.ResponseWriter, r *http.Request) {
	state, err := manager.Rollback(r.Context(), r.PathValue("slot"))
	if err != nil {
		writeNativeError(w, err)
		return
	}
	writeJSON(w, state)
}

func writeJSON(w http.ResponseWriter, data any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

func writeNativeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, invalidPackage):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, errConflict), errors.Is(err, errBusy), errors.Is(err, errOldRelease):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, errNoRelease):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, errFeed):
		http.Error(w, err.Error(), http.StatusBadGateway)
	default:
		http.Error(w, "could not access native releases", http.StatusInternalServerError)
	}
}
