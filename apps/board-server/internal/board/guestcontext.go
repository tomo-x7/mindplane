package board

import (
	"crypto/rand"
	"encoding/json"
	"maps"
	"slices"
)

type ContextTarget struct {
	Kind     string `json:"kind"`
	TargetID string `json:"targetId"`
}

// ChangeGuestContext edits live references on a chat owned by this invitation.
func (board *Store) ChangeGuestContext(actor GuestActor, chatID string, add []ContextTarget, remove string) (ChatState, error) {
	board.mu.Lock()
	defer board.mu.Unlock()
	chat, ok := board.state.Chats[chatID]
	if !ok {
		return ChatState{}, ErrChatNotFound
	}
	if chat.GuestOwner != actor.ID || actor.ID == "" {
		return ChatState{}, ErrChatReadOnly
	}
	if len(add) > 8 || (len(add) == 0) == (remove == "") || len(remove) > 128 {
		return ChatState{}, ErrGuestChat
	}
	references := slices.Clone(chat.References)
	if remove != "" {
		references = slices.DeleteFunc(references, func(ref contextReference) bool { return ref.ID == remove })
	}
	references, err := appendGuestReferences(board.state, actor, chatID, references, add)
	if err != nil {
		return ChatState{}, err
	}
	if len(references) == len(chat.References) {
		return ChatState{References: references}, nil
	}
	if *board.state.Revision == maxRevision {
		return ChatState{}, ErrRevisionConflict
	}
	chat.References = references
	next := board.state
	next.Chats = maps.Clone(next.Chats)
	next.Chats[chatID] = chat
	revision := *next.Revision + 1
	next.Revision = &revision
	if err := next.validate(); err != nil {
		return ChatState{}, ErrGuestChat
	}
	if err := board.commit(next); err != nil {
		return ChatState{}, err
	}
	board.signalGuestEdit(revision)
	return ChatState{References: references}, nil
}

func appendGuestReferences(state boardState, actor GuestActor, chatID string, references []contextReference, targets []ContextTarget) ([]contextReference, error) {
	for _, target := range targets {
		if len(target.TargetID) > 128 || !visibleContextTarget(state, actor, chatID, target) {
			return nil, ErrGuestChat
		}
		if !slices.ContainsFunc(references, func(ref contextReference) bool {
			return ref.Kind == target.Kind && ref.TargetID == target.TargetID && ref.Mode == "live"
		}) {
			references = append(references, contextReference{
				ID: "context:" + rand.Text(), Kind: target.Kind, TargetID: target.TargetID, Mode: "live",
			})
		}
	}
	return references, nil
}

func visibleContextTarget(state boardState, actor GuestActor, chatID string, target ContextTarget) bool {
	switch target.Kind {
	case "object":
		_, ok := state.Objects[target.TargetID]
		return ok
	case "drawing":
		var record drawingRecord
		return json.Unmarshal(state.Drawing.Document.Store[target.TargetID], &record) == nil && record.TypeName == "shape"
	case "chat":
		chat, ok := state.Chats[target.TargetID]
		return ok && target.TargetID != chatID && (actor.Discussion || chat.GuestOwner == actor.ID)
	default:
		return false
	}
}
