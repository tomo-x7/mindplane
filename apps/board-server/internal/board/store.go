package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var errBoardContents = errors.New("invalid board contents")

// Store owns the validated board and persists revision-checked updates.
type Store struct {
	mu       sync.Mutex
	path     string
	state    boardState
	hasFile  bool
	toolUndo *toolUndo
}

// Open loads the board file, its recovery copy, or the legacy working file.
func Open(path, legacyPath string) (*Store, error) {
	state, err := readBoard(path)
	if err == nil {
		return &Store{path: path, state: state, hasFile: true}, nil
	}
	if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, errBoardContents) {
		return nil, err
	}

	backup, backupErr := readBoard(path + ".bak")
	if backupErr == nil {
		log.Printf("restored board from backup %q at revision %d", path+".bak", *backup.Revision)
		return &Store{path: path, state: backup, hasFile: true}, nil
	}
	if !errors.Is(backupErr, os.ErrNotExist) || !errors.Is(err, os.ErrNotExist) {
		return nil, errors.Join(err, backupErr)
	}

	if legacyPath != "" {
		state, err = readBoard(legacyPath)
		if err == nil {
			return &Store{path: path, state: state, hasFile: true}, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return &Store{path: path, state: newBoard()}, nil
}

func readBoard(path string) (boardState, error) {
	file, err := os.Open(path)
	if err != nil {
		return boardState{}, err
	}
	defer file.Close()
	contents, err := io.ReadAll(io.LimitReader(file, maxArchiveSize+1))
	if err != nil {
		return boardState{}, err
	}
	if len(contents) > maxArchiveSize {
		return boardState{}, fmt.Errorf("%w: %q exceeds size limit", errBoardContents, path)
	}
	var state boardState
	if bytes.HasPrefix(contents, []byte("PK\x03\x04")) {
		state, err = decodeArchive(contents)
	} else if len(contents) <= maxBoardSize {
		state, err = decodeBoard(contents, true)
	} else {
		err = errors.New("JSON board exceeds size limit")
	}
	if errors.Is(err, errBoardVersion) {
		return state, fmt.Errorf("read %q: %w", path, err)
	}
	if err != nil {
		return state, fmt.Errorf("%w: read %q: %v", errBoardContents, path, err)
	}
	return state, nil
}

func (board *Store) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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

// Download serves a portable archive of the latest saved revision.
func (board *Store) Download(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	board.mu.Lock()
	state := board.state
	board.mu.Unlock()
	archive, err := encodeArchive(state)
	if err != nil {
		log.Printf("export board: %v", err)
		http.Error(w, "could not export board", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="board.mindplane"`)
	w.Write(archive)
}

func (board *Store) save(w http.ResponseWriter, r *http.Request) {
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
	next, err := decodeBoard(data, false)
	if err != nil {
		http.Error(w, "invalid board snapshot", http.StatusBadRequest)
		return
	}

	board.mu.Lock()
	defer board.mu.Unlock()
	if *next.Revision != *board.state.Revision || *next.Revision == maxRevision {
		http.Error(w, "board revision conflict", http.StatusConflict)
		return
	}
	*next.Revision = *board.state.Revision + 1
	// A snapshot can change chat metadata and layout. Transcript updates come
	// from the chat API and may have arrived since this browser last read it.
	for id, chat := range next.Chats {
		chat.LastTurn = nil
		if current, ok := board.state.Chats[id]; ok {
			chat.Messages, chat.LastTurn = current.Messages, current.LastTurn
		}
		next.Chats[id] = chat
	}
	for id, chat := range board.state.Chats {
		if chat.LastTurn != nil && chat.LastTurn.Status == TurnRunning {
			if _, ok := next.Chats[id]; !ok {
				http.Error(w, "chat has an active turn", http.StatusConflict)
				return
			}
		}
	}

	if err := board.commit(next); errors.Is(err, ErrBoardTooLarge) {
		http.Error(w, "board exceeds size limit", http.StatusRequestEntityTooLarge)
		return
	} else if err != nil {
		log.Printf("save board: %v", err)
		http.Error(w, "could not save board", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(struct {
		Revision uint64 `json:"revision"`
	}{*next.Revision})
}

// commit replaces the immutable in-memory state only after a durable file
// replacement. The caller holds mu across the read, edit and commit.
func (board *Store) commit(next boardState) error {
	encoded, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if len(encoded) > maxBoardSize {
		return ErrBoardTooLarge
	}
	if err := board.persist(next, encoded); err != nil {
		return err
	}
	board.state, board.hasFile = next, true
	return nil
}

func (board *Store) persist(next boardState, encoded []byte) error {
	useJSON := strings.EqualFold(filepath.Ext(board.path), ".json")
	if !useJSON {
		var err error
		encoded, err = encodeArchive(next)
		if err != nil {
			return err
		}
	}
	if board.hasFile {
		var backup []byte
		var err error
		if useJSON {
			backup, err = json.Marshal(board.state)
		} else {
			backup, err = encodeArchive(board.state)
		}
		if err != nil {
			return err
		}
		if err := writeBoardFile(board.path+".bak", backup); err != nil {
			return err
		}
	}
	return writeBoardFile(board.path, encoded)
}

func writeBoardFile(path string, data []byte) error {
	folder := filepath.Dir(path)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(folder, ".mindplane-*.tmp")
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
