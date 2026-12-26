package board

import (
	"encoding/json"
	"errors"
)

var ErrGuestSnapshot = errors.New("invalid guest board snapshot")

type GuestBoard struct {
	Version  int                    `json:"version"`
	Revision *uint64                `json:"revision"`
	Drawing  drawingSnapshot        `json:"drawing"`
	Objects  map[string]boardObject `json:"objects"`
	Views    map[string]chatView    `json:"views"`
	Chats    map[string]boardChat   `json:"chats"`
	Memory   string                 `json:"memory,omitempty"`
}

func (board *Store) GuestBoard(shareDiscussion bool) GuestBoard {
	board.mu.Lock()
	defer board.mu.Unlock()
	state := board.state
	view := GuestBoard{
		Version: state.Version, Revision: state.Revision, Drawing: state.Drawing, Objects: state.Objects,
		Views: make(map[string]chatView), Chats: make(map[string]boardChat),
	}
	if shareDiscussion {
		view.Views, view.Memory = state.Views, state.Memory
		for id, chat := range state.Chats {
			chat.References, chat.LastTurn = nil, nil
			view.Chats[id] = chat
		}
	}
	return view
}

func (board *Store) SaveGuest(data []byte) (uint64, error) {
	var submitted struct {
		Version  int                    `json:"version"`
		Revision *uint64                `json:"revision"`
		Drawing  drawingSnapshot        `json:"drawing"`
		Objects  map[string]boardObject `json:"objects"`
	}
	if err := json.Unmarshal(data, &submitted); err != nil || submitted.Version != boardVersion || submitted.Revision == nil {
		return 0, ErrGuestSnapshot
	}
	board.mu.Lock()
	defer board.mu.Unlock()
	if *submitted.Revision != *board.state.Revision || *submitted.Revision == maxRevision {
		return 0, ErrRevisionConflict
	}
	next := board.state
	next.Drawing, next.Objects = submitted.Drawing, submitted.Objects
	revision := *submitted.Revision + 1
	next.Revision = &revision
	if err := next.validate(); err != nil {
		return 0, ErrGuestSnapshot
	}
	if err := board.commit(next); err != nil {
		return 0, err
	}
	board.guestRevision = revision
	if board.guestChanged != nil {
		close(board.guestChanged)
		board.guestChanged = nil
	}
	return revision, nil
}

// WatchCanvas reports the current revision and a signal for the next change.
func (board *Store) WatchCanvas() (uint64, <-chan struct{}) {
	board.mu.Lock()
	defer board.mu.Unlock()
	if board.canvasChanged == nil {
		board.canvasChanged = make(chan struct{})
	}
	return *board.state.Revision, board.canvasChanged
}

// WatchGuestEdits reports the latest change explicitly made by a guest.
func (board *Store) WatchGuestEdits() (uint64, <-chan struct{}) {
	board.mu.Lock()
	defer board.mu.Unlock()
	if board.guestChanged == nil {
		board.guestChanged = make(chan struct{})
	}
	return board.guestRevision, board.guestChanged
}
