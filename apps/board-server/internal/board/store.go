package board

import (
	"bytes"
	"crypto/rand"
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
	"time"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/disk"
)

var errBoardContents = errors.New("invalid board contents")

const TransferTimeout = 2 * time.Minute

// AllowTransfer extends the server deadlines for a bounded board transfer.
func AllowTransfer(w http.ResponseWriter) {
	controller := http.NewResponseController(w)
	deadline := time.Now().Add(TransferTimeout)
	_ = controller.SetReadDeadline(deadline)
	_ = controller.SetWriteDeadline(deadline)
}

// Store owns the validated board and persists revision-checked updates.
type Store struct {
	mu            sync.Mutex
	path          string
	state         boardState
	hasFile       bool
	toolUndo      *toolUndo
	canvasChanged chan struct{}
	guestChanged  chan struct{}
	guestRevision uint64
	epoch         string
	history       []revisionChange
	historySize   int
}

// Open loads the board file, its recovery copy, or the legacy working file.
func Open(path, legacyPath string) (*Store, error) {
	state, err := readBoard(path)
	if err == nil {
		return &Store{path: path, state: state, hasFile: true, epoch: rand.Text()}, nil
	}
	if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, errBoardContents) {
		return nil, err
	}

	backup, backupErr := readBoard(path + ".bak")
	if backupErr == nil {
		log.Printf("restored board from backup %q at revision %d", path+".bak", *backup.Revision)
		return &Store{path: path, state: backup, hasFile: true, epoch: rand.Text()}, nil
	}
	if !errors.Is(backupErr, os.ErrNotExist) || !errors.Is(err, os.ErrNotExist) {
		return nil, errors.Join(err, backupErr)
	}

	if legacyPath != "" {
		state, err = readBoard(legacyPath)
		if err == nil {
			return &Store{path: path, state: state, hasFile: true, epoch: rand.Text()}, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return &Store{path: path, state: newBoard(), epoch: rand.Text()}, nil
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
	state, err := decodeBoardFile(contents)
	if errors.Is(err, errBoardVersion) {
		return state, fmt.Errorf("read %q: %w", path, err)
	}
	if err != nil {
		return state, fmt.Errorf("%w: read %q: %v", errBoardContents, path, err)
	}
	return state, nil
}

func decodeBoardFile(contents []byte) (boardState, error) {
	if bytes.HasPrefix(contents, []byte("PK\x03\x04")) {
		return decodeArchive(contents)
	}
	if len(contents) > MaxSnapshotBytes {
		return boardState{}, ErrBoardTooLarge
	}
	return decodeBoard(contents, true)
}

func (board *Store) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		if r.URL.Query().Has("since") {
			result, epoch, err := board.Delta(r.URL.Query().Get("since"), nil)
			w.Header().Set(EpochHeader, epoch)
			WriteDelta(w, result, err)
			return
		}
		AllowTransfer(w)
		board.mu.Lock()
		state := board.state
		w.Header().Set(EpochHeader, board.epoch)
		board.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(struct {
			boardState
			SyncVersion int `json:"syncVersion"`
		}{state, syncVersion})
	case http.MethodPatch:
		board.patch(w, r)
	case http.MethodPut:
		board.save(w, r)
	default:
		w.Header().Set("Allow", "GET, PUT, PATCH")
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
	download(w, state, "board.mindplane")
}

type StorageStatus struct {
	Revision  uint64 `json:"revision"`
	HasBackup bool   `json:"hasBackup"`
}

func (board *Store) StorageStatus() StorageStatus {
	board.mu.Lock()
	defer board.mu.Unlock()
	info, err := os.Stat(board.path + ".bak")
	return StorageStatus{Revision: *board.state.Revision, HasBackup: err == nil && info.Mode().IsRegular()}
}

func (board *Store) DownloadBackup(w http.ResponseWriter, r *http.Request) {
	board.mu.Lock()
	backup, err := readBoard(board.path + ".bak")
	board.mu.Unlock()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "no recovery copy", http.StatusNotFound)
		} else {
			http.Error(w, "recovery copy could not be read", http.StatusUnprocessableEntity)
		}
		return
	}
	download(w, backup, "board-recovery.mindplane")
}

func download(w http.ResponseWriter, state boardState, filename string) {
	AllowTransfer(w)
	archive, err := encodeArchive(state)
	if err != nil {
		log.Printf("export board: %v", err)
		http.Error(w, "could not export board", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Write(archive)
}

func (board *Store) save(w http.ResponseWriter, r *http.Request) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}

	AllowTransfer(w)
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxSnapshotBytes))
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
	if err := preserveChatState(board.state.Chats, next.Chats); err != nil {
		http.Error(w, "chat has an active turn", http.StatusConflict)
		return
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

func preserveChatState(current, next map[string]boardChat) error {
	// A snapshot can change chat metadata and layout. Transcript updates come
	// from the chat API and may have arrived since this browser last read it.
	for id, chat := range next {
		chat.LastTurn = nil
		chat.GuestOwner = ""
		if previous, ok := current[id]; ok {
			chat.Messages, chat.LastTurn = previous.Messages, previous.LastTurn
			if previous.GuestOwner != "" {
				chat = previous
			}
		}
		next[id] = chat
	}
	for id, chat := range current {
		if chat.LastTurn != nil && chat.LastTurn.Status == TurnRunning {
			if _, ok := next[id]; !ok {
				return ErrRevisionConflict
			}
		}
	}
	return nil
}

// commit replaces the immutable in-memory state only after a durable file
// replacement. The caller holds mu across the read, edit and commit.
func (board *Store) commit(next boardState) error {
	encoded, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if len(encoded) > MaxSnapshotBytes {
		return ErrBoardTooLarge
	}
	if err := board.persist(next, encoded); err != nil {
		return err
	}
	revisionChanged := *board.state.Revision != *next.Revision
	if revisionChanged {
		board.recordRevision(board.state, next)
	}
	board.state, board.hasFile = next, true
	if revisionChanged && board.canvasChanged != nil {
		close(board.canvasChanged)
		board.canvasChanged = nil
	}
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
		if err := disk.WriteAtomic(board.path+".bak", backup); err != nil {
			return err
		}
	}
	return disk.WriteAtomic(board.path, encoded)
}
