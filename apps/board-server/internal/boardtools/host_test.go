package boardtools

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
)

type bearerTransport string

func (token bearerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	request.Header.Set("Authorization", "Bearer "+string(token))
	return http.DefaultTransport.RoundTrip(request)
}

func TestToolsScopedToTurnAndRevision(t *testing.T) {
	store, err := board.Open(filepath.Join(t.TempDir(), "board.mindplane"), "")
	if err != nil {
		t.Fatal(err)
	}
	host, err := Open(store, true)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	connection, revoke, err := host.Grant()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	api := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	client, err := api.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: connection.URL, HTTPClient: &http.Client{Transport: bearerTransport(connection.Token)},
		DisableStandaloneSSE: true, MaxRetries: -1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	invoke := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		response, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	response := invoke("mindplane_edit", map[string]any{"revision": 0, "action": "create", "kind": "note", "text": "AI note"})
	if response.IsError {
		t.Fatalf("edit failed: %+v", response)
	}
	response = invoke("mindplane_edit", map[string]any{"revision": 0, "action": "memory", "text": "stale edit"})
	if !response.IsError {
		t.Fatal("stale edit unexpectedly succeeded")
	}
	result := store.Search("AI note", 1)
	if result.Revision != 1 || len(result.Items) != 1 || result.Items[0].Type != "note" || result.Memory != "" {
		t.Fatalf("unexpected board: %+v", result)
	}

	response = invoke("mindplane_point", map[string]any{"points": []map[string]int{{"x": 1, "y": 2}, {"x": 3, "y": 4}}})
	if response.IsError || len(host.state().Strokes) != 1 || store.Search("", 100).Revision != 1 {
		t.Fatalf("temporary point changed board: %+v", response)
	}
	revoke()
	if len(host.state().Strokes) != 0 {
		t.Fatal("revoked turn still has a temporary stroke")
	}
	if _, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "mindplane_search"}); err == nil {
		t.Fatal("revoked token was accepted")
	}
	if _, err := store.UndoTool(0); !errors.Is(err, board.ErrRevisionConflict) {
		t.Fatalf("unsafe undo: %v", err)
	}
	if _, err := store.UndoTool(1); err != nil {
		t.Fatal(err)
	}
	if result := store.Search("", 100); result.Revision != 2 || len(result.Items) != 0 {
		t.Fatalf("undo did not restore board: %+v", result)
	}
}
