package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
)

const (
	boardVersion = 2
	maxBoardSize = 16 << 20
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
	Source string `json:"source,omitempty"`
}

type chatView struct {
	ID     string `json:"id"`
	ChatID string `json:"chatId"`
	position
	Collapsed bool `json:"collapsed,omitempty"`
}

type boardChat struct {
	ID       string        `json:"id"`
	Title    string        `json:"title"`
	Messages []chatMessage `json:"messages"`
}

type chatMessage struct {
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
	if state.Revision == nil || *state.Revision > maxRevision ||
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
			if strings.TrimSpace(object.Source) == "" || len(object.Source) > 32<<10 {
				return errors.New("invalid Mermaid source")
			}
		case "frame":
			if object.Source != "" {
				return errors.New("frame has unexpected source")
			}
		default:
			return errors.New("unsupported board object")
		}
	}
	for id, chat := range state.Chats {
		if !reserve(id, chat.ID) || !validTitle(chat.Title) || chat.Messages == nil {
			return errors.New("invalid chat")
		}
		for _, message := range chat.Messages {
			if (message.Role != "user" && message.Role != "assistant") || strings.TrimSpace(message.Text) == "" || len(message.Text) > 128<<10 {
				return errors.New("invalid chat message")
			}
		}
	}
	for id, view := range state.Views {
		if !reserve(id, view.ID) || !view.position.valid() {
			return errors.New("invalid chat view")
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
