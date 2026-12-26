package boardtools

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"image/png"
	"io"
	"net/http"
	"strconv"
	"time"
)

type captureRequest struct {
	ID       string `json:"id"`
	Revision uint64 `json:"revision"`
}

type capture struct {
	request captureRequest
	result  chan []byte
}

func (host *Host) screenshot(ctx context.Context) ([]byte, error) {
	var randomID [12]byte
	if _, err := rand.Read(randomID[:]); err != nil {
		return nil, err
	}
	id := hex.EncodeToString(randomID[:])
	host.mu.Lock()
	if _, err := accessLocked(ctx); err != nil {
		host.mu.Unlock()
		return nil, err
	}
	if len(host.watchers) == 0 || len(host.captures) >= 4 {
		host.mu.Unlock()
		return nil, errors.New("no owner viewport is available for capture")
	}
	request := captureRequest{ID: id, Revision: host.board.Revision()}
	ticket := &capture{request: request, result: make(chan []byte, 1)}
	host.captures[id] = ticket
	host.publishLocked()
	host.mu.Unlock()
	defer func() {
		host.mu.Lock()
		delete(host.captures, id)
		host.publishLocked()
		host.mu.Unlock()
	}()

	timeout := time.NewTimer(6 * time.Second)
	defer timeout.Stop()
	select {
	case image := <-ticket.result:
		return image, nil
	case <-timeout.C:
		return nil, errors.New("the board browser did not provide a screenshot")
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-host.done:
		return nil, errors.New("board tools are stopping")
	}
}

func (host *Host) receiveCapture(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	revision, err := strconv.ParseUint(r.Header.Get("X-Mindplane-Revision"), 10, 64)
	if err != nil || r.Header.Get("Content-Type") != "image/png" {
		http.Error(w, "expected PNG and board revision", http.StatusBadRequest)
		return
	}
	host.mu.Lock()
	ticket := host.captures[id]
	host.mu.Unlock()
	if ticket == nil || revision < ticket.request.Revision {
		http.Error(w, "capture unavailable at this revision", http.StatusConflict)
		return
	}
	image, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 3<<20))
	if err != nil {
		http.Error(w, "capture exceeds size limit", http.StatusRequestEntityTooLarge)
		return
	}
	size, err := png.DecodeConfig(bytes.NewReader(image))
	if err != nil || size.Width > 1440 || size.Height > 1080 {
		http.Error(w, "invalid PNG size", http.StatusBadRequest)
		return
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.captures[id] != ticket {
		http.Error(w, "capture expired", http.StatusNotFound)
		return
	}
	delete(host.captures, id)
	ticket.result <- image
	w.WriteHeader(http.StatusNoContent)
}
