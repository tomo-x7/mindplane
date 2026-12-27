package boardtools

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/agent"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
)

const pointerLifetime = 3 * time.Second

type point = agent.BoardPoint

type stroke struct {
	Points []point `json:"points"`
}

type lease struct {
	live           bool
	pointerID      string
	lastInk        time.Time
	observePointer func([]agent.BoardPoint)
}

type leaseKey struct{}

type hostState struct {
	Change   *board.ToolChange `json:"change"`
	Strokes  []stroke          `json:"strokes"`
	Captures []captureRequest  `json:"captures,omitempty"`
}

type GuestBoard interface {
	SearchTool(context.Context, string, int) (board.ToolIndex, error)
	InspectTool(context.Context, string) (board.ToolObject, error)
	ReadAttachmentTool(context.Context, string, int, int) (board.AttachmentText, error)
	PointTool(context.Context, []agent.BoardPoint) error
	EditTool(context.Context, board.ToolEdit) (board.ToolChange, error)
}

// Host exposes board tools on a separate loopback listener. Each provider
// turn receives a short-lived credential for this one board.
type Host struct {
	board          *board.Store
	guest          GuestBoard
	writable       bool
	server         *http.Server
	address        string
	publishPointer func(string, []agent.BoardPoint)

	mu       sync.Mutex
	leases   map[string]*lease
	watchers map[chan struct{}]struct{}
	strokes  map[*lease]stroke
	captures map[string]*capture
	change   *board.ToolChange
	done     chan struct{}
}

func Open(store *board.Store, writable bool) (*Host, error) {
	return open(store, nil, writable)
}

func OpenGuest(guest GuestBoard, writable bool) (*Host, error) {
	return open(nil, guest, writable)
}

func open(store *board.Store, guest GuestBoard, writable bool) (*Host, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	host := &Host{
		board: store, guest: guest, writable: writable, address: listener.Addr().String(),
		leases: make(map[string]*lease), watchers: make(map[chan struct{}]struct{}),
		strokes: make(map[*lease]stroke), captures: make(map[string]*capture), done: make(chan struct{}),
	}
	mcpServer := mcp.NewServer(&mcp.Implementation{Name: "mindplane-board", Version: "0.1.0"}, nil)
	host.addTools(mcpServer)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpServer }, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 128 << 10,
	})
	host.server = &http.Server{
		Handler: host.authorize(handler), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second,
	}
	go func() {
		if err := host.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("Mindplane MCP: %v", err)
		}
	}()
	return host, nil
}

func (host *Host) Close() error {
	host.mu.Lock()
	select {
	case <-host.done:
	default:
		close(host.done)
	}
	for _, access := range host.leases {
		access.live = false
	}
	clear(host.leases)
	host.mu.Unlock()
	return host.server.Close()
}

func (host *Host) Grant() (agent.MCPConnection, func(), error) {
	return host.GrantObserved(nil)
}

// PublishPointers is configured during Board Server setup, before turns begin.
func (host *Host) PublishPointers(publish func(string, []agent.BoardPoint)) {
	host.publishPointer = publish
}

func (host *Host) GrantObserved(observe func([]agent.BoardPoint)) (agent.MCPConnection, func(), error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return agent.MCPConnection{}, nil, err
	}
	token := hex.EncodeToString(secret[:])
	access := &lease{live: true, pointerID: rand.Text(), observePointer: observe}
	host.mu.Lock()
	select {
	case <-host.done:
		host.mu.Unlock()
		return agent.MCPConnection{}, nil, errors.New("board tools are stopping")
	default:
		host.leases[token] = access
		host.mu.Unlock()
	}
	return agent.MCPConnection{URL: "http://" + host.address + "/mcp", Token: token, CanEdit: host.writable}, func() {
		host.mu.Lock()
		defer host.mu.Unlock()
		access.live = false
		delete(host.leases, token)
		if _, ok := host.strokes[access]; ok {
			delete(host.strokes, access)
			host.publishLocked()
		}
	}, nil
}

func (host *Host) authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" || r.Host != host.address || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+host.address) {
			http.NotFound(w, r)
			return
		}
		secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		host.mu.Lock()
		access := host.leases[secret]
		host.mu.Unlock()
		if !ok || access == nil {
			http.Error(w, "board tool connection requires an active turn", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), leaseKey{}, access)))
	})
}

func (host *Host) addTools(server *mcp.Server) {
	type search struct {
		Query string `json:"query,omitempty"`
		Limit int    `json:"limit,omitempty"`
	}
	type item struct {
		ID string `json:"id"`
	}
	type pointer struct {
		Points []point `json:"points" jsonschema:"between 2 and 128 board coordinates"`
	}
	type document struct {
		ID     string `json:"id"`
		Offset int    `json:"offset,omitempty" jsonschema:"UTF-8 byte offset from nextOffset in the previous response"`
		Limit  int    `json:"limit,omitempty" jsonschema:"maximum bytes per response, up to 24576"`
	}
	type result struct {
		Visible bool `json:"visible"`
	}
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mcp.AddTool(server, &mcp.Tool{
		Name: "mindplane_search", Description: "Find board drawings, charts, frames, attachments, or chats and get shared memory and board revision.",
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args search) (*mcp.CallToolResult, board.ToolIndex, error) {
		if err := host.access(ctx); err != nil {
			return nil, board.ToolIndex{}, err
		}
		if host.guest != nil {
			out, err := host.guest.SearchTool(ctx, args.Query, args.Limit)
			return nil, out, err
		}
		return nil, host.board.Search(args.Query, args.Limit), nil
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "mindplane_get", Description: "Get a board item by ID. Attachment results include available preview text; use mindplane_read_attachment for more.",
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args item) (*mcp.CallToolResult, board.ToolObject, error) {
		if err := host.access(ctx); err != nil {
			return nil, board.ToolObject{}, err
		}
		if host.guest != nil {
			out, err := host.guest.InspectTool(ctx, args.ID)
			return nil, out, err
		}
		result, err := host.board.Inspect(args.ID)
		return nil, result, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "mindplane_read_attachment", Description: "Read available PDF, text, or Markdown content by board attachment ID. Use nextOffset to read further.",
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args document) (*mcp.CallToolResult, board.AttachmentText, error) {
		if err := host.access(ctx); err != nil {
			return nil, board.AttachmentText{}, err
		}
		if host.guest != nil {
			out, err := host.guest.ReadAttachmentTool(ctx, args.ID, args.Offset, args.Limit)
			return nil, out, err
		}
		out, err := host.board.ReadAttachment(args.ID, args.Offset, args.Limit)
		return nil, out, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name: "mindplane_point", Description: "Show a temporary laser stroke in board coordinates to board participants for up to three seconds.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args pointer) (*mcp.CallToolResult, result, error) {
		err := host.point(ctx, args.Points)
		return nil, result{err == nil}, err
	})
	if host.guest == nil {
		mcp.AddTool(server, &mcp.Tool{
			Name: "mindplane_screenshot", Description: "Capture the viewport from an open owner browser, including visible cards. Requires an open board.",
			Annotations: readOnly,
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			png, err := host.screenshot(ctx)
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{Data: png, MIMEType: "image/png"}}}, nil, nil
		})
	}
	if host.writable {
		mcp.AddTool(server, &mcp.Tool{
			Name: "mindplane_edit", Description: "Apply one authorized edit using the current revision from mindplane_search or the previous edit result. Create or edit shapes in board coordinates, update a frame or Mermaid diagram, or delete an item. Use title for frames/charts, source for Mermaid, and text for notes or shared memory.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args board.ToolEdit) (*mcp.CallToolResult, board.ToolChange, error) {
			host.mu.Lock()
			defer host.mu.Unlock()
			if _, err := accessLocked(ctx); err != nil {
				return nil, board.ToolChange{}, err
			}
			if host.guest != nil {
				change, err := host.guest.EditTool(ctx, args)
				return nil, change, err
			}
			result, err := host.board.ApplyTool(args)
			if err == nil {
				host.change = &result
				host.publishLocked()
			}
			return nil, result, err
		})
	}
}

func (host *Host) access(ctx context.Context) error {
	host.mu.Lock()
	defer host.mu.Unlock()
	_, err := accessLocked(ctx)
	return err
}

func accessLocked(ctx context.Context) (*lease, error) {
	access, _ := ctx.Value(leaseKey{}).(*lease)
	if access == nil || !access.live {
		return nil, errors.New("the AI turn has ended")
	}
	return access, nil
}

func (host *Host) point(ctx context.Context, points []point) error {
	if len(points) < 2 || len(points) > 128 {
		return errors.New("expected between 2 and 128 stroke points")
	}
	for _, p := range points {
		if !(math.Abs(p.X) <= 1e7 && math.Abs(p.Y) <= 1e7) {
			return errors.New("invalid stroke coordinates")
		}
	}

	host.mu.Lock()
	access, err := accessLocked(ctx)
	if err != nil {
		host.mu.Unlock()
		return err
	}
	stamp := time.Now()
	if stamp.Sub(access.lastInk) < 200*time.Millisecond {
		host.mu.Unlock()
		return errors.New("wait before sending another laser stroke")
	}
	access.lastInk = stamp
	if host.guest == nil {
		host.strokes[access] = stroke{points}
		host.publishLocked()
	}
	host.mu.Unlock()
	if host.guest != nil {
		if err := host.guest.PointTool(ctx, points); err != nil {
			return err
		}
	} else {
		time.AfterFunc(pointerLifetime, func() {
			host.mu.Lock()
			defer host.mu.Unlock()
			if access.lastInk.Equal(stamp) {
				delete(host.strokes, access)
				host.publishLocked()
			}
		})
		if host.publishPointer != nil {
			host.publishPointer(access.pointerID, points)
		}
	}
	if access.observePointer != nil {
		access.observePointer(points)
	}
	return nil
}

func (host *Host) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/board-tools/events", host.events)
	mux.HandleFunc("POST /api/board-tools/undo", host.undo)
	mux.HandleFunc("POST /api/board-tools/captures/{id}", host.receiveCapture)
}

func (host *Host) publishLocked() {
	for watcher := range host.watchers {
		select {
		case watcher <- struct{}{}:
		default:
		}
	}
}

func (host *Host) state() hostState {
	host.mu.Lock()
	defer host.mu.Unlock()
	state := hostState{Change: host.change, Strokes: make([]stroke, 0, len(host.strokes))}
	for _, stroke := range host.strokes {
		state.Strokes = append(state.Strokes, stroke)
	}
	for _, ticket := range host.captures {
		state.Captures = append(state.Captures, ticket.request)
	}
	return state
}

func (host *Host) events(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	writer := http.NewResponseController(w)
	send := func(value string) error {
		writer.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.WriteString(w, value); err != nil {
			return err
		}
		return writer.Flush()
	}
	updates := make(chan struct{}, 1)
	host.mu.Lock()
	host.watchers[updates] = struct{}{}
	host.mu.Unlock()
	defer func() {
		host.mu.Lock()
		delete(host.watchers, updates)
		host.mu.Unlock()
	}()
	push := func() error {
		bytes, _ := json.Marshal(host.state())
		return send(fmt.Sprintf("data: %s\n\n", bytes))
	}
	if err := push(); err != nil {
		return
	}
	ping := time.NewTicker(12 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-updates:
			if err := push(); err != nil {
				return
			}
		case <-ping.C:
			if err := send(": keepalive\n\n"); err != nil {
				return
			}
		case <-host.done:
			return
		case <-r.Context().Done():
			return
		}
	}
}

func (host *Host) undo(w http.ResponseWriter, r *http.Request) {
	var args struct {
		Revision uint64 `json:"revision"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		http.Error(w, "invalid board revision", http.StatusBadRequest)
		return
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	result, err := host.board.UndoTool(args.Revision)
	if err != nil {
		if errors.Is(err, board.ErrRevisionConflict) || errors.Is(err, board.ErrNoToolUndo) {
			http.Error(w, "AI edit cannot be undone at this revision", http.StatusConflict)
		} else {
			http.Error(w, "could not save undo", http.StatusInternalServerError)
		}
		return
	}
	host.change = &result
	host.publishLocked()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(result)
}
