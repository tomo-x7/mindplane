package board

import (
	"crypto/rand"
	"maps"
	"slices"
)

var ErrGuestChat = ErrGuestSnapshot

type GuestActor struct {
	ID         string
	Discussion bool
}

func (board *Store) CreateGuestChat(actor GuestActor, id, title, source string, autoTitle bool) error {
	board.mu.Lock()
	defer board.mu.Unlock()
	state := board.state
	if existing, ok := state.Chats[id]; ok {
		if existing.GuestOwner == actor.ID && existing.SourceChat == source && (existing.Title == title || autoTitle) {
			return nil
		}
		return ErrGuestChat
	}
	chat := boardChat{ID: id, Title: title, AutoTitle: autoTitle && source == "", GuestOwner: actor.ID, Messages: []Message{}, SourceChat: source}
	if source != "" {
		original, ok := state.Chats[source]
		if !ok || (!actor.Discussion && original.GuestOwner != actor.ID) {
			return ErrChatNotFound
		}
		chat.Messages = slices.Clone(original.Messages)
	}
	next := state
	next.Chats = maps.Clone(next.Chats)
	next.Chats[id] = chat
	if *state.Revision == maxRevision {
		return ErrRevisionConflict
	}
	revision := *state.Revision + 1
	next.Revision = &revision
	if err := next.validate(); err != nil {
		return ErrGuestChat
	}
	if err := board.commit(next); err != nil {
		return err
	}
	board.signalGuestEdit(revision)
	return nil
}

func (board *Store) GuestChat(actor GuestActor, id string) (ChatState, error) {
	board.mu.Lock()
	defer board.mu.Unlock()
	chat, found := board.state.Chats[id]
	if !found || (chat.GuestOwner != actor.ID && !actor.Discussion) {
		return ChatState{}, ErrChatNotFound
	}
	state := ChatState{Messages: slices.Clone(chat.Messages)}
	if chat.GuestOwner == actor.ID {
		state.SourceChat = chat.SourceChat
		if chat.LastTurn != nil {
			turn := *chat.LastTurn
			state.Turn = &turn
		}
	}
	return state, nil
}

func (board *Store) BeginGuestTurn(actor GuestActor, id, turn, text string) (string, bool, error) {
	return board.beginTurn(id, turn, text, true, actor.ID, actor.Discussion)
}

func (board *Store) FinishGuestTurn(actor GuestActor, id, turn, status, text string) error {
	return board.finishTurn(id, turn, status, text, actor.ID)
}

func (board *Store) SaveGuestSteer(actor GuestActor, chat, turn, message, text string) error {
	return board.saveSteer(chat, turn, message, text, actor.ID)
}

func (board *Store) EndGuestChats(owner string) ([]string, error) {
	board.mu.Lock()
	defer board.mu.Unlock()
	var changed []string
	next := board.state
	for id, chat := range board.state.Chats {
		if chat.GuestOwner != owner || chat.LastTurn == nil || chat.LastTurn.Status != TurnRunning {
			continue
		}
		if changed == nil {
			next.Chats = maps.Clone(next.Chats)
		}
		chat.LastTurn = &Turn{ID: chat.LastTurn.ID, Status: TurnCanceled}
		next.Chats[id] = chat
		changed = append(changed, id)
	}
	if changed == nil {
		return nil, nil
	}
	return changed, board.commit(next)
}

// PlaceGuestChat creates a canvas view of a chat owned by this invitation.
func (board *Store) PlaceGuestChat(actor GuestActor, id string, x, y float64) error {
	board.mu.Lock()
	defer board.mu.Unlock()
	chat, ok := board.state.Chats[id]
	if !ok || chat.GuestOwner != actor.ID {
		return ErrChatNotFound
	}
	at := position{X: x, Y: y}
	if !at.valid() || *board.state.Revision == maxRevision {
		return ErrGuestChat
	}
	next := board.state
	next.Views = maps.Clone(next.Views)
	viewID := "view:" + rand.Text()
	next.Views[viewID] = chatView{ID: viewID, ChatID: id, position: at}
	revision := *next.Revision + 1
	next.Revision = &revision
	if err := board.commit(next); err != nil {
		return err
	}
	board.signalGuestEdit(revision)
	return nil
}

func (board *Store) guestToolState(actor GuestActor) boardState {
	board.mu.Lock()
	defer board.mu.Unlock()
	state := board.state
	if !actor.Discussion {
		state.Memory = ""
		state.Chats = make(map[string]boardChat)
		for id, chat := range board.state.Chats {
			if chat.GuestOwner == actor.ID {
				state.Chats[id] = chat
			}
		}
	}
	return state
}

func (board *Store) GuestSearch(actor GuestActor, query string, limit int) ToolIndex {
	return searchBoard(board.guestToolState(actor), query, limit)
}

func (board *Store) GuestInspect(actor GuestActor, id string) (ToolObject, error) {
	return inspectBoard(board.guestToolState(actor), id)
}
