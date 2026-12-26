package chatrun

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/agent"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
)

type controlledProvider struct {
	ready  chan struct{}
	finish chan struct{}
}

func (p controlledProvider) Name() string { return "test" }

func (p controlledProvider) Run(ctx context.Context, _ string, _ *agent.MCPConnection, emit func(string) error) error {
	if err := emit("First part"); err != nil {
		return err
	}
	p.ready <- struct{}{}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.finish:
		return emit(" and second part.")
	}
}

func TestIndependentTurnsWithCancellationAndReconnect(t *testing.T) {
	store, err := board.Open(filepath.Join(t.TempDir(), "board.mindplane"), "")
	if err != nil {
		t.Fatal(err)
	}
	setup := `{"version":2,"revision":0,"drawing":{"document":{"store":{}}},"objects":{},"views":{},"chats":{
		"chat:1":{"id":"chat:1","title":"First","messages":[]},"chat:2":{"id":"chat:2","title":"Second","messages":[]}}}`
	put := httptest.NewRequest(http.MethodPut, "/api/board", strings.NewReader(setup))
	put.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	store.ServeHTTP(rec, put)
	if rec.Code != http.StatusOK {
		t.Fatalf("set up chats: %s", rec.Body)
	}

	provider := controlledProvider{ready: make(chan struct{}, 2), finish: make(chan struct{})}
	service := New(store, provider, nil)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		service.Stop(ctx)
	}()
	for _, id := range []string{"chat:1", "chat:2"} {
		state, err := service.submit(id, "request-"+id, "question")
		if err != nil || state.Turn == nil || state.Turn.Status != board.TurnRunning {
			t.Fatalf("start %s: %+v %v", id, state, err)
		}
	}
	for range 2 {
		select {
		case <-provider.ready:
		case <-time.After(time.Second):
			t.Fatal("both chats did not run in parallel")
		}
	}
	if _, err := service.submit("chat:1", "request-extra", "again"); err != errBusy {
		t.Fatalf("second turn in the same chat: %v", err)
	}
	state, err := service.state("chat:2")
	if err != nil || state.Turn.Partial != "First part" {
		t.Fatalf("reconnect state: %+v %v", state, err)
	}
	if err := service.cancel("chat:1", "request-chat:1"); err != nil {
		t.Fatal(err)
	}
	select {
	case provider.finish <- struct{}{}:
	case <-time.After(time.Second):
		t.Fatal("second chat did not remain active")
	}
	for id, want := range map[string]string{"chat:1": board.TurnCanceled, "chat:2": board.TurnComplete} {
		deadline := time.Now().Add(time.Second)
		for {
			saved, err := store.Chat(id)
			if err == nil && saved.Turn.Status == want && len(saved.Messages) == 2 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: expected %s and 2 messages, got %+v (%v)", id, want, saved, err)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}
