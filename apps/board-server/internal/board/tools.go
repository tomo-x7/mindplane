package board

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
)

var (
	ErrRevisionConflict = errors.New("board revision changed; read the board again")
	ErrObjectNotFound   = errors.New("board object not found")
	ErrNoToolUndo       = errors.New("no AI edit to undo at this revision")
)

type ToolItem struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title,omitempty"`
}

type ToolIndex struct {
	Revision uint64     `json:"revision"`
	Memory   string     `json:"memory"`
	Items    []ToolItem `json:"items"`
}

type ToolObject struct {
	Revision uint64 `json:"revision"`
	JSON     string `json:"json"`
}

type ToolEdit struct {
	Revision uint64   `json:"revision" jsonschema:"current revision returned by mindplane_search"`
	Action   string   `json:"action" jsonschema:"create, update, delete, or memory"`
	ID       string   `json:"id,omitempty" jsonschema:"existing object ID for update or delete"`
	Kind     string   `json:"kind,omitempty" jsonschema:"frame, mermaid, rectangle, ellipse, triangle, line, note, text, or arrow for create"`
	Title    *string  `json:"title,omitempty"`
	Text     *string  `json:"text,omitempty" jsonschema:"note or text content, or new shared memory for the memory action"`
	Source   *string  `json:"source,omitempty" jsonschema:"Mermaid diagram source"`
	X        *float64 `json:"x,omitempty"`
	Y        *float64 `json:"y,omitempty"`
	Width    *float64 `json:"width,omitempty" jsonschema:"frame or geometric shape width, or line/arrow horizontal offset"`
	Height   *float64 `json:"height,omitempty" jsonschema:"frame or geometric shape height, or line/arrow vertical offset"`
	Color    *string  `json:"color,omitempty" jsonschema:"shape color: black, grey, light-violet, violet, blue, light-blue, yellow, orange, green, light-green, light-red, red"`
	Fill     *string  `json:"fill,omitempty" jsonschema:"geometric shape fill: none, semi, solid, or pattern"`
	Rotation *float64 `json:"rotation,omitempty" jsonschema:"shape rotation in radians"`
}

type ToolChange struct {
	Revision uint64 `json:"revision"`
	ID       string `json:"id,omitempty"`
	Undo     bool   `json:"undo"`
}

type toolUndo struct {
	revision uint64
	drawing  drawingSnapshot
	objects  map[string]boardObject
	memory   string
}

func (board *Store) Search(query string, limit int) ToolIndex {
	board.mu.Lock()
	state := board.state
	board.mu.Unlock()
	return searchBoard(state, query, limit)
}

func searchBoard(state boardState, query string, limit int) ToolIndex {

	needle := strings.ToLower(strings.TrimSpace(query))
	items := make([]ToolItem, 0)
	add := func(id, kind, label string) {
		if needle == "" || strings.Contains(strings.ToLower(id+" "+kind+" "+label), needle) {
			items = append(items, ToolItem{id, kind, limitText(label, 300)})
		}
	}
	for id, object := range state.Objects {
		add(id, object.Type, object.Title)
	}
	for id, chat := range state.Chats {
		add(id, "chat", chat.Title)
	}
	for id, value := range state.Drawing.Document.Store {
		var shape toolShape
		if json.Unmarshal(value, &shape) == nil && shape.TypeName == "shape" {
			text, _ := shape.Props["text"].(string)
			add(id, shape.Type, text)
		}
	}
	slices.SortFunc(items, func(a, b ToolItem) int { return strings.Compare(a.ID, b.ID) })
	if limit <= 0 {
		limit = 30
	}
	return ToolIndex{Revision: *state.Revision, Memory: limitText(state.Memory, 8000), Items: items[:min(limit, len(items), 100)]}
}

func (board *Store) Inspect(id string) (ToolObject, error) {
	board.mu.Lock()
	state := board.state
	board.mu.Unlock()
	return inspectBoard(state, id)
}

func inspectBoard(state boardState, id string) (ToolObject, error) {

	var data []byte
	if item, ok := state.Objects[id]; ok {
		metadata := item.withoutAttachmentData()
		if item.Attachment != nil {
			excerpt := item.attachmentText(0, 8<<10)
			if excerpt.Available {
				metadata.Attachment.Text = &excerpt.Text
				metadata.Attachment.Truncated = excerpt.Truncated || excerpt.NextOffset != nil
			}
		}
		data, _ = json.Marshal(metadata)
	} else if chat, ok := state.Chats[id]; ok {
		messages := make([]Message, 0, 12)
		for _, msg := range chat.Messages[max(0, len(chat.Messages)-12):] {
			messages = append(messages, Message{Role: msg.Role, Text: limitText(msg.Text, 2000)})
		}
		data, _ = json.Marshal(struct {
			Title    string    `json:"title"`
			Messages []Message `json:"messages"`
		}{chat.Title, messages})
	} else if raw, ok := state.Drawing.Document.Store[id]; ok {
		var shape toolShape
		if json.Unmarshal(raw, &shape) == nil && shape.TypeName == "shape" {
			// Large hand-drawn strokes can include thousands of coordinates.
			// Keep the rest of the structured object available to the caller.
			if len(raw) > 24<<10 {
				delete(shape.Props, "points")
				delete(shape.Props, "pts")
				raw, _ = json.Marshal(shape)
			}
			data = raw
		}
	}
	if len(data) == 0 {
		return ToolObject{}, ErrObjectNotFound
	}
	if len(data) > 128<<10 {
		return ToolObject{}, errors.New("object is too large for a text response")
	}
	return ToolObject{*state.Revision, string(data)}, nil
}

func (board *Store) ApplyTool(edit ToolEdit) (ToolChange, error) {
	return board.applyTool(edit, false)
}

func (board *Store) ApplyGuestTool(edit ToolEdit) (ToolChange, error) {
	if edit.Action == "memory" {
		return ToolChange{}, ErrChatReadOnly
	}
	return board.applyTool(edit, true)
}

func (board *Store) applyTool(edit ToolEdit, guest bool) (ToolChange, error) {
	board.mu.Lock()
	defer board.mu.Unlock()
	current := board.state
	if edit.Revision != *current.Revision || edit.Revision == maxRevision {
		return ToolChange{}, ErrRevisionConflict
	}

	next := current
	next.Objects = maps.Clone(next.Objects)
	next.Drawing.Document.Store = maps.Clone(next.Drawing.Document.Store)
	id := edit.ID
	switch edit.Action {
	case "memory":
		if edit.Text == nil || len(*edit.Text) > 128<<10 {
			return ToolChange{}, errors.New("invalid shared memory")
		}
		next.Memory = *edit.Text
	case "create":
		var bytes [12]byte
		if _, err := rand.Read(bytes[:]); err != nil {
			return ToolChange{}, err
		}
		id = "ai:" + hex.EncodeToString(bytes[:])
		if err := createToolItem(&next, id, edit); err != nil {
			return ToolChange{}, err
		}
	case "update":
		if err := updateToolItem(&next, id, edit); err != nil {
			return ToolChange{}, err
		}
	case "delete":
		if _, ok := next.Objects[id]; ok {
			delete(next.Objects, id)
		} else if raw, ok := next.Drawing.Document.Store[id]; ok {
			var shape toolShape
			if json.Unmarshal(raw, &shape) != nil || shape.TypeName != "shape" {
				return ToolChange{}, ErrObjectNotFound
			}
			delete(next.Drawing.Document.Store, id)
		} else {
			return ToolChange{}, ErrObjectNotFound
		}
	default:
		return ToolChange{}, errors.New("unsupported board edit")
	}

	revision := edit.Revision + 1
	next.Revision = &revision
	if err := next.validate(); err != nil {
		return ToolChange{}, err
	}
	if err := board.commit(next); err != nil {
		return ToolChange{}, err
	}
	board.toolUndo = &toolUndo{revision, current.Drawing, current.Objects, current.Memory}
	if guest {
		board.signalGuestEdit(revision)
	}
	return ToolChange{revision, id, true}, nil
}

func (board *Store) UndoTool(revision uint64) (ToolChange, error) {
	board.mu.Lock()
	defer board.mu.Unlock()
	if revision != *board.state.Revision || revision == maxRevision {
		return ToolChange{}, ErrRevisionConflict
	}
	undo := board.toolUndo
	if undo == nil || undo.revision != revision {
		return ToolChange{}, ErrNoToolUndo
	}
	next := board.state
	next.Drawing, next.Objects, next.Memory = undo.drawing, undo.objects, undo.memory
	revision++
	next.Revision = &revision
	if err := board.commit(next); err != nil {
		return ToolChange{}, err
	}
	board.toolUndo = nil
	return ToolChange{Revision: revision}, nil
}

type toolShape struct {
	ID       string         `json:"id"`
	TypeName string         `json:"typeName"`
	Type     string         `json:"type"`
	X        float64        `json:"x"`
	Y        float64        `json:"y"`
	Rot      float64        `json:"rot"`
	Z        float64        `json:"z"`
	Props    map[string]any `json:"props"`
}

func createToolItem(state *boardState, id string, edit ToolEdit) error {
	switch edit.Kind {
	case "frame", "mermaid":
		object := boardObject{ID: id, Type: edit.Kind, Title: "AI " + edit.Kind}
		if edit.Kind == "frame" {
			object.Width, object.Height = 450, 290
		}
		editObject(&object, edit)
		state.Objects[id] = object
	case "rectangle", "ellipse", "triangle", "note", "text", "line", "arrow":
		kind := edit.Kind
		shape := toolShape{ID: id, TypeName: "shape", Type: kind, Props: map[string]any{
			"color": "blue", "size": "m", "font": "sans", "scale": 1,
		}}
		for _, raw := range state.Drawing.Document.Store {
			var existing struct {
				Z float64 `json:"z"`
			}
			if json.Unmarshal(raw, &existing) == nil {
				shape.Z = max(shape.Z, existing.Z)
			}
		}
		shape.Z++
		switch kind {
		case "rectangle", "ellipse", "triangle":
			shape.Type = "geo"
			maps.Copy(shape.Props, map[string]any{"geo": kind, "w": 140.0, "h": 90.0, "dash": "solid", "fill": "none"})
		case "note":
			shape.Props["color"] = "yellow"
		case "text":
			shape.Props["autosize"] = true
		case "line", "arrow":
			maps.Copy(shape.Props, map[string]any{"dx": 140.0, "dy": 0.0, "bend": 0.0, "dash": "solid"})
		}
		return editDrawing(state, shape, nil, edit)
	default:
		return errors.New("unsupported board item type")
	}
	return nil
}

func updateToolItem(state *boardState, id string, edit ToolEdit) error {
	if object, found := state.Objects[id]; found {
		editObject(&object, edit)
		state.Objects[id] = object
		return nil
	}
	raw, found := state.Drawing.Document.Store[id]
	var shape toolShape
	if !found || json.Unmarshal(raw, &shape) != nil || shape.TypeName != "shape" || shape.Props == nil {
		return ErrObjectNotFound
	}
	return editDrawing(state, shape, raw, edit)
}

func editObject(object *boardObject, edit ToolEdit) {
	setIf(&object.X, edit.X)
	setIf(&object.Y, edit.Y)
	setIf(&object.Width, edit.Width)
	setIf(&object.Height, edit.Height)
	setIf(&object.Title, edit.Title)
	setIf(&object.Source, edit.Source)
}

func setIf[T any](target, source *T) {
	if source != nil {
		*target = *source
	}
}

func editDrawing(state *boardState, shape toolShape, existing json.RawMessage, edit ToolEdit) error {
	setIf(&shape.X, edit.X)
	setIf(&shape.Y, edit.Y)
	if !(position{shape.X, shape.Y}).valid() {
		return errors.New("invalid drawing coordinates")
	}
	if edit.Rotation != nil {
		if math.Abs(*edit.Rotation) > 2*math.Pi {
			return errors.New("invalid drawing rotation")
		}
		shape.Rot = *edit.Rotation
	}
	if edit.Color != nil {
		colors := []string{"black", "grey", "light-violet", "violet", "blue", "light-blue",
			"yellow", "orange", "green", "light-green", "light-red", "red"}
		if shape.Type == "image" || !slices.Contains(colors, *edit.Color) {
			return errors.New("invalid drawing color")
		}
		shape.Props["color"] = *edit.Color
	}
	if edit.Fill != nil {
		if shape.Type != "geo" || !slices.Contains([]string{"none", "semi", "solid", "pattern"}, *edit.Fill) {
			return errors.New("invalid geometric shape fill")
		}
		shape.Props["fill"] = *edit.Fill
	}
	if edit.Text != nil {
		if len(*edit.Text) > 24<<10 || (shape.Type != "text" && shape.Type != "note") {
			return errors.New("invalid text edit")
		}
		shape.Props["text"] = *edit.Text
	}
	if edit.Width != nil || edit.Height != nil {
		switch shape.Type {
		case "geo", "image":
			for key, val := range map[string]*float64{"w": edit.Width, "h": edit.Height} {
				if val != nil {
					if *val < 1 || *val > 4000 {
						return errors.New("invalid drawing dimensions")
					}
					shape.Props[key] = *val
				}
			}
		case "line", "arrow":
			for key, val := range map[string]*float64{"dx": edit.Width, "dy": edit.Height} {
				if val != nil {
					if math.Abs(*val) > 4000 {
						return errors.New("invalid line or arrow offset")
					}
					shape.Props[key] = *val
				}
			}
		default:
			return errors.New("this drawing type has no editable dimensions")
		}
	}
	var data []byte
	var err error
	if existing == nil {
		data, err = json.Marshal(shape)
	} else {
		// Preserve fields introduced by the drawing SDK, including metadata
		// that this tool does not edit.
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(existing, &fields); err != nil {
			return err
		}
		fields["x"], _ = json.Marshal(shape.X)
		fields["y"], _ = json.Marshal(shape.Y)
		if edit.Rotation != nil {
			fields["rot"], _ = json.Marshal(shape.Rot)
		}
		fields["props"], _ = json.Marshal(shape.Props)
		data, err = json.Marshal(fields)
	}
	if err == nil {
		state.Drawing.Document.Store[shape.ID] = data
	}
	return err
}

// Revision reports the last committed visual edit.
func (board *Store) Revision() uint64 {
	board.mu.Lock()
	defer board.mu.Unlock()
	return *board.state.Revision
}
