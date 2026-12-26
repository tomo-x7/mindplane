package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

const (
	boardVersion = 1
	maxBoardSize = 16 << 20
)

type boardState struct {
	Version  int             `json:"version"`
	Revision *uint64         `json:"revision"`
	Drawing  json.RawMessage `json:"drawing"`
}

type boardStore struct {
	mu    sync.Mutex
	path  string
	state boardState
}

func openBoard(path string) (*boardStore, error) {
	var revision uint64
	board := &boardStore{
		path: path,
		state: boardState{
			Version:  boardVersion,
			Revision: &revision,
			Drawing:  json.RawMessage(`{"document":{"store":{}}}`),
		},
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return board, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open board: %w", err)
	}
	defer file.Close()

	contents, err := io.ReadAll(io.LimitReader(file, maxBoardSize+1))
	if err != nil {
		return nil, fmt.Errorf("read board: %w", err)
	}
	if len(contents) > maxBoardSize {
		return nil, errors.New("board file exceeds size limit")
	}
	state, err := decodeBoard(contents)
	if err != nil {
		return nil, fmt.Errorf("read board: %w", err)
	}
	board.state = state
	return board, nil
}

func decodeBoard(data []byte) (boardState, error) {
	var state boardState
	if err := json.Unmarshal(data, &state); err != nil {
		return state, err
	}
	if state.Version != boardVersion {
		return state, errors.New("unsupported board version")
	}
	if state.Revision == nil {
		return state, errors.New("board revision is required")
	}

	var drawing struct {
		Document struct {
			Store map[string]struct {
				ID string `json:"id"`
			} `json:"store"`
		} `json:"document"`
	}
	if err := json.Unmarshal(state.Drawing, &drawing); err != nil || drawing.Document.Store == nil {
		return state, errors.New("invalid drawing snapshot")
	}
	for id, record := range drawing.Document.Store {
		if id == "" || record.ID != id {
			return state, errors.New("invalid drawing record ID")
		}
	}
	return state, nil
}

func (board *boardStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		board.mu.Lock()
		state := board.state
		board.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(state)
	case http.MethodPut:
		board.save(w, r)
	default:
		w.Header().Set("Allow", "GET, PUT")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (board *boardStore) save(w http.ResponseWriter, r *http.Request) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}

	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBoardSize))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, "board exceeds size limit", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		http.Error(w, "could not read board", http.StatusBadRequest)
		return
	}
	next, err := decodeBoard(data)
	if err != nil {
		http.Error(w, "invalid board snapshot", http.StatusBadRequest)
		return
	}

	board.mu.Lock()
	defer board.mu.Unlock()
	if *next.Revision != *board.state.Revision {
		http.Error(w, "board was updated elsewhere", http.StatusConflict)
		return
	}
	*next.Revision = *board.state.Revision + 1
	encoded, err := json.Marshal(next)
	if err != nil {
		http.Error(w, "could not encode board", http.StatusInternalServerError)
		return
	}
	if len(encoded) > maxBoardSize {
		http.Error(w, "board exceeds size limit", http.StatusRequestEntityTooLarge)
		return
	}
	if err := writeBoard(board.path, encoded); err != nil {
		log.Printf("save board: %v", err)
		http.Error(w, "could not save board", http.StatusInternalServerError)
		return
	}
	board.state = next
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(struct {
		Revision uint64 `json:"revision"`
	}{*next.Revision})
}

func writeBoard(path string, data []byte) error {
	folder := filepath.Dir(path)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(folder, ".mindplane-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()

	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
