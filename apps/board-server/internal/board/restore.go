package board

import (
	"crypto/rand"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"strconv"
)

const EpochHeader = "X-Mindplane-Board-Epoch"

var ErrBoardReplaced = errors.New("board was replaced; reload the board")

// Epoch identifies the currently loaded board in an open owner tab.
func (board *Store) Epoch() string {
	board.mu.Lock()
	defer board.mu.Unlock()
	return board.epoch
}

func (board *Store) HasRunningGuestTurn(owners map[string]bool) bool {
	board.mu.Lock()
	defer board.mu.Unlock()
	for _, chat := range board.state.Chats {
		if owners[chat.GuestOwner] && chat.LastTurn != nil && chat.LastTurn.Status == TurnRunning {
			return true
		}
	}
	return false
}

// RegisterRestore adds owner endpoints. The guard coordinates replacement
// with live share sessions and chat runs before the board is changed.
func (board *Store) RegisterRestore(mux *http.ServeMux, guard func(func() error) error) {
	mux.HandleFunc("POST /api/board/restore", board.restoreHandler(guard, false))
	mux.HandleFunc("POST /api/board/backup/restore", board.restoreHandler(guard, true))
}

func (board *Store) restoreHandler(guard func(func() error) error, backup bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		revision, err := strconv.ParseUint(r.Header.Get("X-Mindplane-Revision"), 10, 64)
		if err != nil || revision >= maxRevision {
			http.Error(w, "current board revision is required", http.StatusBadRequest)
			return
		}
		var next boardState
		AllowTransfer(w)
		if !backup {
			media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || media != "application/octet-stream" {
				http.Error(w, "expected board file bytes", http.StatusUnsupportedMediaType)
				return
			}
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxArchiveSize))
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					http.Error(w, "board exceeds size limit", http.StatusRequestEntityTooLarge)
					return
				}
				http.Error(w, "could not read board file", http.StatusBadRequest)
				return
			}
			next, err = decodeBoardFile(data)
			if errors.Is(err, ErrBoardTooLarge) {
				http.Error(w, "board exceeds size limit", http.StatusRequestEntityTooLarge)
				return
			}
			if err != nil {
				http.Error(w, "invalid board file", http.StatusUnprocessableEntity)
				return
			}
		}
		err = guard(func() error { return board.restore(next, revision, backup) })
		switch {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, ErrRevisionConflict):
			http.Error(w, "board revision conflict", http.StatusConflict)
		case errors.Is(err, ErrTurnActive):
			http.Error(w, "chat runs or queued messages are active", http.StatusConflict)
		case errors.Is(err, os.ErrNotExist):
			http.Error(w, "no recovery copy", http.StatusNotFound)
		case errors.Is(err, errBoardContents), errors.Is(err, errBoardVersion):
			http.Error(w, "invalid recovery copy", http.StatusUnprocessableEntity)
		case errors.Is(err, ErrBoardTooLarge):
			http.Error(w, "board exceeds size limit", http.StatusRequestEntityTooLarge)
		default:
			log.Printf("restore board: %v", err)
			http.Error(w, "could not restore board", http.StatusInternalServerError)
		}
	}
}

func (board *Store) restore(next boardState, revision uint64, backup bool) error {
	board.mu.Lock()
	defer board.mu.Unlock()
	if revision != *board.state.Revision || revision >= maxRevision {
		return ErrRevisionConflict
	}
	if backup {
		var err error
		next, err = readBoard(board.path + ".bak")
		if err != nil {
			return err
		}
	}
	revision++
	next.Revision = &revision
	for id, chat := range next.Chats {
		if chat.LastTurn != nil && chat.LastTurn.Status == TurnRunning {
			chat.LastTurn = &Turn{ID: chat.LastTurn.ID, Status: TurnCanceled}
			next.Chats[id] = chat
		}
	}
	if err := board.commit(next); err != nil {
		return err
	}
	board.toolUndo = nil
	board.history, board.historySize = nil, 0
	board.epoch = rand.Text()
	return nil
}
