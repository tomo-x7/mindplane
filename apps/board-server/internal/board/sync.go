package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"mime"
	"net/http"
	"reflect"
	"strconv"
)

const (
	syncVersion      = 1
	maxSyncRevisions = 128
	maxSyncRecords   = 8192
)

var errSyncHistory = errors.New("board snapshot required")

// Null deletes a record. An attachment without data reuses the existing bytes
// for that same object. Drawing assets are already separate from their shapes.
type recordPatch[T any] map[string]*T

type boardPatch struct {
	Drawing recordPatch[json.RawMessage] `json:"drawing,omitempty"`
	Objects recordPatch[boardObject]     `json:"objects,omitempty"`
	Views   recordPatch[chatView]        `json:"views,omitempty"`
	Chats   recordPatch[boardChat]       `json:"chats,omitempty"`
	Memory  *string                      `json:"memory,omitempty"`
}

type boardDelta struct {
	From     *uint64    `json:"from"`
	Revision uint64     `json:"revision"`
	Changes  boardPatch `json:"changes"`
}

type visibility struct {
	present bool
	owner   string
}

func (v visibility) visible(actor *GuestActor) bool {
	return v.present && (actor == nil || actor.Discussion || (actor.ID != "" && actor.ID == v.owner))
}

// Retain IDs and prior visibility only. Deltas read payloads from current
// state, so revision history does not keep removed attachments alive.
type revisionChange struct {
	from                             uint64
	drawing, objects, attachmentData map[string]struct{}
	views, chats                     map[string]visibility
	memory                           bool
}

func (entry revisionChange) size() int {
	return 1 + len(entry.drawing) + len(entry.objects) + len(entry.attachmentData) + len(entry.views) + len(entry.chats)
}

func changedRecords[T any, D any](before, after map[string]T, same func(T, T) bool, prior func(T, bool) D) map[string]D {
	var dirty map[string]D
	put := func(id string, record T, exists bool) {
		if dirty == nil {
			dirty = make(map[string]D)
		}
		dirty[id] = prior(record, exists)
	}
	for id, old := range before {
		if current, exists := after[id]; !exists || !same(old, current) {
			put(id, old, true)
		}
	}
	for id := range after {
		if old, exists := before[id]; !exists {
			put(id, old, false)
		}
	}
	return dirty
}

func viewOwner(state boardState, view chatView, exists bool) visibility {
	return visibility{present: exists, owner: state.Chats[view.ChatID].GuestOwner}
}

func chatOwner(chat boardChat, exists bool) visibility {
	return visibility{present: exists, owner: chat.GuestOwner}
}

func sameChatMetadata(a, b boardChat) bool {
	a.Messages, a.LastTurn = nil, nil
	b.Messages, b.LastTurn = nil, nil
	return reflect.DeepEqual(a, b)
}

func sameAttachmentData(a, b *documentAttachment) bool {
	return a == b || a != nil && b != nil && bytes.Equal(a.Data, b.Data)
}

func (board *Store) recordRevision(before, after boardState) {
	from := *before.Revision
	if *after.Revision != from+1 {
		board.history, board.historySize = nil, 0
		return
	}
	entry := revisionChange{
		from: from,
		drawing: changedRecords(before.Drawing.Document.Store, after.Drawing.Document.Store,
			func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }, func(json.RawMessage, bool) struct{} { return struct{}{} }),
		objects: changedRecords(before.Objects, after.Objects, func(a, b boardObject) bool { return reflect.DeepEqual(a, b) }, func(boardObject, bool) struct{} { return struct{}{} }),
		views: changedRecords(before.Views, after.Views,
			func(a, b chatView) bool { return a == b && viewOwner(before, a, true) == viewOwner(after, b, true) },
			func(view chatView, exists bool) visibility { return viewOwner(before, view, exists) }),
		chats:  changedRecords(before.Chats, after.Chats, sameChatMetadata, chatOwner),
		memory: before.Memory != after.Memory,
	}
	for id := range entry.objects {
		if !sameAttachmentData(before.Objects[id].Attachment, after.Objects[id].Attachment) {
			if entry.attachmentData == nil {
				entry.attachmentData = make(map[string]struct{})
			}
			entry.attachmentData[id] = struct{}{}
		}
	}
	size := entry.size()
	if size > maxSyncRecords {
		board.history, board.historySize = nil, 0
		return
	}
	for len(board.history) >= maxSyncRevisions || board.historySize+size > maxSyncRecords {
		board.historySize -= board.history[0].size()
		board.history[0] = revisionChange{}
		board.history = board.history[1:]
	}
	board.history = append(board.history, entry)
	board.historySize += size
}

func patches[T any](current map[string]T, dirty map[string]struct{}) recordPatch[T] {
	out := make(recordPatch[T], len(dirty))
	for id := range dirty {
		if record, exists := current[id]; exists {
			out[id] = &record
		} else {
			out[id] = nil
		}
	}
	return out
}

func visiblePatches[T any](current map[string]T, dirty map[string]visibility, actor *GuestActor, owner func(T, bool) visibility) recordPatch[T] {
	out := make(recordPatch[T])
	for id, previous := range dirty {
		record, exists := current[id]
		if owner(record, exists).visible(actor) {
			out[id] = &record
		} else if previous.visible(actor) {
			out[id] = nil
		}
	}
	return out
}

func (board *Store) Delta(rawSince string, actor *GuestActor) (boardDelta, string, error) {
	since, err := strconv.ParseUint(rawSince, 10, 53)
	if err != nil {
		return boardDelta{}, "", err
	}
	board.mu.Lock()
	defer board.mu.Unlock()
	state := board.state
	result := boardDelta{From: &since, Revision: *state.Revision}
	if since == result.Revision {
		return result, board.epoch, nil
	}
	if since > result.Revision || len(board.history) == 0 || since < board.history[0].from {
		return boardDelta{}, board.epoch, errSyncHistory
	}
	drawing, objects, changedData := make(map[string]struct{}), make(map[string]struct{}), make(map[string]struct{})
	views, chats := make(map[string]visibility), make(map[string]visibility)
	// Walk backwards so a record keeps its visibility at the requested revision.
	for index := len(board.history) - 1; index >= 0 && board.history[index].from >= since; index-- {
		entry := board.history[index]
		maps.Copy(drawing, entry.drawing)
		maps.Copy(objects, entry.objects)
		maps.Copy(changedData, entry.attachmentData)
		maps.Copy(views, entry.views)
		maps.Copy(chats, entry.chats)
		if entry.memory && (actor == nil || actor.Discussion) {
			result.Changes.Memory = &state.Memory
		}
	}
	result.Changes.Drawing = patches(state.Drawing.Document.Store, drawing)
	result.Changes.Objects = patches(state.Objects, objects)
	for id, object := range result.Changes.Objects {
		if object != nil && object.Attachment != nil {
			if _, changed := changedData[id]; !changed {
				attachment := *object.Attachment
				attachment.Data = nil
				object.Attachment = &attachment
			}
		}
	}
	result.Changes.Views = visiblePatches(state.Views, views, actor,
		func(view chatView, exists bool) visibility { return viewOwner(state, view, exists) })
	result.Changes.Chats = visiblePatches(state.Chats, chats, actor, chatOwner)
	if actor != nil {
		for _, chat := range result.Changes.Chats {
			if chat != nil {
				*chat = guestChat(*chat, actor.ID)
			}
		}
	}
	return result, board.epoch, nil
}

func WriteDelta(w http.ResponseWriter, result boardDelta, err error) {
	AllowTransfer(w)
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case errors.Is(err, errSyncHistory):
		http.Error(w, errSyncHistory.Error(), http.StatusConflict)
		return
	case err != nil:
		http.Error(w, "invalid board revision", http.StatusBadRequest)
		return
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		log.Printf("encode board delta: %v", err)
		http.Error(w, "could not read board", http.StatusInternalServerError)
		return
	}
	if len(encoded) > MaxSnapshotBytes {
		http.Error(w, errSyncHistory.Error(), http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(encoded)
}

func applyPatch[T any](current map[string]T, changes recordPatch[T]) map[string]T {
	if len(changes) == 0 {
		return current
	}
	next := maps.Clone(current)
	for id, record := range changes {
		if record == nil {
			delete(next, id)
		} else {
			next[id] = *record
		}
	}
	return next
}

func (board *Store) ApplyPatch(data []byte, epoch string, guest bool) (uint64, error) {
	var submitted struct {
		Revision *uint64     `json:"revision"`
		Changes  *boardPatch `json:"changes"`
	}
	if json.Unmarshal(data, &submitted) != nil || submitted.Revision == nil || submitted.Changes == nil {
		return 0, ErrGuestSnapshot
	}
	changes := *submitted.Changes
	if guest && (changes.Memory != nil || len(changes.Views) != 0 || len(changes.Chats) != 0) {
		return 0, ErrGuestSnapshot
	}
	board.mu.Lock()
	defer board.mu.Unlock()
	current := board.state
	if (!guest && board.epoch != epoch) || *submitted.Revision != *current.Revision || *current.Revision >= maxRevision {
		return 0, ErrRevisionConflict
	}
	for id, object := range changes.Objects {
		if object != nil && object.Attachment != nil && object.Attachment.Data == nil {
			previous := current.Objects[id].Attachment
			if previous == nil || previous.Format != object.Attachment.Format {
				return 0, ErrGuestSnapshot
			}
			object.Attachment.Data = previous.Data
		}
	}
	next := current
	next.Drawing.Document.Store = applyPatch(current.Drawing.Document.Store, changes.Drawing)
	next.Objects = applyPatch(current.Objects, changes.Objects)
	next.Views = applyPatch(current.Views, changes.Views)
	next.Chats = applyPatch(current.Chats, changes.Chats)
	if changes.Memory != nil {
		next.Memory = *changes.Memory
	}
	if len(changes.Chats) > 0 {
		if err := preserveChatState(current.Chats, next.Chats); err != nil {
			return 0, err
		}
	}
	revision := *current.Revision + 1
	next.Revision = &revision
	if err := next.validate(); err != nil {
		return 0, ErrGuestSnapshot
	}
	if err := board.commit(next); err != nil {
		return 0, err
	}
	if guest {
		board.signalGuestEdit(revision)
	}
	return revision, nil
}

func (board *Store) patch(w http.ResponseWriter, r *http.Request) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	AllowTransfer(w)
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxSnapshotBytes))
	if err == nil {
		var revision uint64
		revision, err = board.ApplyPatch(data, r.Header.Get(EpochHeader), false)
		if err == nil {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]uint64{"revision": revision})
			return
		}
	} else {
		var limit *http.MaxBytesError
		if !errors.As(err, &limit) {
			err = ErrGuestSnapshot
		}
	}
	var limit *http.MaxBytesError
	switch {
	case errors.Is(err, ErrRevisionConflict):
		http.Error(w, "board revision conflict", http.StatusConflict)
	case errors.Is(err, ErrGuestSnapshot):
		http.Error(w, "invalid board changes", http.StatusBadRequest)
	case errors.Is(err, ErrBoardTooLarge), errors.As(err, &limit):
		http.Error(w, "board exceeds size limit", http.StatusRequestEntityTooLarge)
	default:
		log.Printf("patch board: %v", err)
		http.Error(w, "could not save board", http.StatusInternalServerError)
	}
}
