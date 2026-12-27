package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
)

const (
	boardVersion = 2
	// MaxSnapshotBytes bounds the serialized board across storage and transport.
	MaxSnapshotBytes = 64 << 20
	// Keep revisions exactly representable by JavaScript clients.
	maxRevision = 1<<53 - 1
)

var errBoardVersion = errors.New("unsupported board version")

type boardState struct {
	Version  int                    `json:"version"`
	Revision *uint64                `json:"revision"`
	Drawing  drawingSnapshot        `json:"drawing"`
	Objects  map[string]boardObject `json:"objects"`
	Views    map[string]chatView    `json:"views"`
	Chats    map[string]boardChat   `json:"chats"`
	Memory   string                 `json:"memory,omitempty"`
}

type drawingSnapshot struct {
	Document struct {
		Store map[string]json.RawMessage `json:"store"`
	} `json:"document"`
}

type drawingRecord struct {
	ID       string `json:"id"`
	TypeName string `json:"typeName"`
	Type     string `json:"type"`
	Source   string `json:"src"`
	Props    struct {
		AssetID string `json:"assetId"`
	} `json:"props"`
}

type position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type boardObject struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
	position
	Source     string              `json:"source,omitempty"`
	Width      float64             `json:"width,omitempty"`
	Height     float64             `json:"height,omitempty"`
	Attachment *documentAttachment `json:"attachment,omitempty"`
}

type chatView struct {
	ID     string `json:"id"`
	ChatID string `json:"chatId"`
	position
	Collapsed bool    `json:"collapsed,omitempty"`
	Width     float64 `json:"width,omitempty"`
	Height    float64 `json:"height,omitempty"`
}

type boardChat struct {
	ID         string             `json:"id"`
	Title      string             `json:"title"`
	AutoTitle  bool               `json:"autoTitle,omitempty"`
	Messages   []Message          `json:"messages"`
	SourceChat string             `json:"sourceChatId,omitempty"`
	References []contextReference `json:"references,omitempty"`
	LastTurn   *Turn              `json:"lastTurn,omitempty"`
	GuestOwner string             `json:"guestOwner,omitempty"`
}

type contextReference struct {
	ID       string           `json:"id"`
	Kind     string           `json:"kind"`
	TargetID string           `json:"targetId"`
	Mode     string           `json:"mode"`
	Snapshot *contextSnapshot `json:"snapshot,omitempty"`
}

type contextSnapshot struct {
	Title string          `json:"title"`
	Value json.RawMessage `json:"value"`
}

// Message is a saved entry in a chat transcript.
type Message struct {
	ID   string `json:"id,omitempty"`
	Role string `json:"role"`
	Text string `json:"text"`
}

func newBoard() boardState {
	var rev uint64
	state := boardState{
		Version:  boardVersion,
		Revision: &rev,
		Objects:  make(map[string]boardObject),
		Views:    make(map[string]chatView),
		Chats:    make(map[string]boardChat),
	}
	state.Drawing.Document.Store = make(map[string]json.RawMessage)
	return state
}

func decodeBoard(data []byte, allowLegacy bool) (boardState, error) {
	var state boardState
	if err := json.Unmarshal(data, &state); err != nil {
		return state, err
	}
	if allowLegacy && state.Version == 1 {
		empty := newBoard()
		state.Version = boardVersion
		state.Objects, state.Views, state.Chats = empty.Objects, empty.Views, empty.Chats
	}
	return state, state.validate()
}

func (state boardState) validate() error {
	if state.Version <= 0 {
		return errors.New("missing board version")
	}
	if state.Version != boardVersion {
		return errBoardVersion
	}
	if state.Revision == nil || *state.Revision > maxRevision || len(state.Memory) > 128<<10 ||
		state.Drawing.Document.Store == nil || state.Objects == nil || state.Views == nil || state.Chats == nil {
		return errors.New("missing or invalid board fields")
	}

	records := state.Drawing.Document.Store
	assets := make(map[string]bool)
	var assetRefs []string
	for id, raw := range records {
		var record drawingRecord
		if err := json.Unmarshal(raw, &record); err != nil || !validID(id, record.ID) {
			return errors.New("invalid drawing record")
		}
		switch record.TypeName {
		case "asset":
			if !strings.HasPrefix(record.Source, "data:image/png;base64,") && !strings.HasPrefix(record.Source, "data:image/jpeg;base64,") {
				return errors.New("invalid image asset")
			}
			assets[id] = true
		case "shape":
			switch record.Type {
			case "image":
				assetRefs = append(assetRefs, record.Props.AssetID)
			case "draw", "highlight", "geo", "arrow", "line", "text", "note":
			default:
				return errors.New("unsupported drawing shape")
			}
		default:
			return errors.New("unsupported drawing record")
		}
	}
	for _, id := range assetRefs {
		if !assets[id] {
			return errors.New("image asset reference is missing")
		}
	}

	ids := make(map[string]bool, len(records)+len(state.Objects)+len(state.Views)+len(state.Chats))
	for id := range records {
		ids[id] = true
	}
	reserve := func(id, declared string) bool {
		if ids[id] || !validID(id, declared) {
			return false
		}
		ids[id] = true
		return true
	}

	for id, object := range state.Objects {
		if !reserve(id, object.ID) || !validTitle(object.Title) || !object.position.valid() {
			return errors.New("invalid board object")
		}
		switch object.Type {
		case "mermaid":
			if strings.TrimSpace(object.Source) == "" || len(object.Source) > 32<<10 ||
				object.Width != 0 || object.Height != 0 || object.Attachment != nil {
				return errors.New("invalid Mermaid source")
			}
		case "frame":
			if object.Source != "" || object.Width < 120 || object.Width > 4000 ||
				object.Height < 80 || object.Height > 4000 || object.Attachment != nil {
				return errors.New("invalid frame dimensions or source")
			}
		case "attachment":
			if !object.validAttachment(false) {
				return errors.New("invalid board attachment")
			}
		default:
			return errors.New("unsupported board object")
		}
	}
	for id, chat := range state.Chats {
		if !reserve(id, chat.ID) || !validTitle(chat.Title) || chat.Messages == nil {
			return errors.New("invalid chat")
		}
		if chat.SourceChat != "" {
			if _, found := state.Chats[chat.SourceChat]; !found || chat.SourceChat == id {
				return errors.New("invalid chat fork source")
			}
		}
		for _, ref := range chat.References {
			if !reserve(ref.ID, ref.ID) || ref.TargetID == "" || len(ref.TargetID) > 128 ||
				(ref.Kind != "drawing" && ref.Kind != "object" && ref.Kind != "chat") ||
				(ref.Kind == "chat" && ref.TargetID == id) {
				return errors.New("invalid chat context reference")
			}
			switch ref.Mode {
			case "live":
				if ref.Snapshot != nil {
					return errors.New("live reference contains a snapshot")
				}
			case "snapshot":
				if !ref.validSnapshot() {
					return errors.New("invalid context snapshot")
				}
			default:
				return errors.New("unsupported context reference mode")
			}
		}
		if !validMessages(chat.Messages) || (chat.LastTurn != nil && !chat.LastTurn.valid()) {
			return errors.New("invalid chat messages")
		}
	}
	for id, view := range state.Views {
		if !reserve(id, view.ID) || !view.position.valid() {
			return errors.New("invalid chat view")
		}
		if (view.Width != 0 && (view.Width < 280 || view.Width > 4000)) ||
			(view.Height != 0 && (view.Height < 220 || view.Height > 4000)) {
			return errors.New("invalid chat view dimensions")
		}
		if _, found := state.Chats[view.ChatID]; !found {
			return fmt.Errorf("chat view %q refers to an unknown chat", id)
		}
	}
	return nil
}

func validID(key, id string) bool {
	return key != "" && key == id && len(id) <= 128
}

func validTitle(value string) bool {
	return strings.TrimSpace(value) != "" && len(value) <= 512
}

func (p position) valid() bool {
	return math.Abs(p.X) <= 1e7 && math.Abs(p.Y) <= 1e7
}

func (ref contextReference) validSnapshot() bool {
	snapshot := ref.Snapshot
	if snapshot == nil || !validTitle(snapshot.Title) {
		return false
	}
	encoded, err := json.Marshal(snapshot.Value)
	if err != nil || len(encoded) > 256<<10 {
		return false
	}
	switch ref.Kind {
	case "object":
		var object boardObject
		if json.Unmarshal(snapshot.Value, &object) != nil || object.ID != ref.TargetID {
			return false
		}
		return object.Type == "mermaid" || object.Type == "frame" ||
			(object.Type == "attachment" && object.validAttachment(true))
	case "drawing":
		var value struct {
			Shape drawingRecord `json:"shape"`
		}
		return json.Unmarshal(snapshot.Value, &value) == nil &&
			value.Shape.ID == ref.TargetID && value.Shape.TypeName == "shape"
	case "chat":
		var value struct {
			Messages []Message `json:"messages"`
		}
		return json.Unmarshal(snapshot.Value, &value) == nil && validMessages(value.Messages)
	}
	return false
}

func validMessages(messages []Message) bool {
	if messages == nil {
		return false
	}
	for _, message := range messages {
		if (message.Role != "user" && message.Role != "assistant") ||
			strings.TrimSpace(message.Text) == "" || len(message.Text) > 128<<10 {
			return false
		}
	}
	return true
}
