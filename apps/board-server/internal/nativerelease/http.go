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
	mux.HandleFunc("PUT /api/native-releases", manager.upload)
	mux.HandleFunc("POST /api/native-releases/{slot}/rollback", manager.rollback)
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
	case errors.Is(err, errConflict), errors.Is(err, errBusy):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		http.Error(w, "could not access native releases", http.StatusInternalServerError)
	}
}
