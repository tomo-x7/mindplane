package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestClaudeStreamJSON(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINDPLANE_CLAUDE_TEST", "1")
	provider := &stdioProvider{config: config{
		Type: "claude", Command: executable, Args: []string{"-test.run=^TestClaudeFixture$", "--"},
		Env: []string{"MINDPLANE_CLAUDE_TEST"},
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var response strings.Builder
	err = provider.Run(ctx, "Claude input", nil, func(chunk string) error {
		response.WriteString(chunk)
		return nil
	})
	if err != nil || response.String() != "Claude response" {
		t.Fatalf("Claude turn: %q, %v", response.String(), err)
	}
	t.Setenv("MINDPLANE_CLAUDE_TEST", "logged-out")
	err = provider.Run(ctx, "Claude input", nil, func(chunk string) error {
		t.Fatalf("unexpected output during an authentication failure: %q", chunk)
		return nil
	})
	if !errors.Is(err, ErrAuth) {
		t.Fatalf("Claude login error: %v", err)
	}
}

func TestClaudeFixture(t *testing.T) {
	mode := os.Getenv("MINDPLANE_CLAUDE_TEST")
	if mode == "" {
		return
	}
	input := bufio.NewScanner(os.Stdin)
	if !input.Scan() || !strings.Contains(input.Text(), "Claude input") {
		os.Exit(2)
	}
	if input.Scan() {
		os.Exit(2)
	}
	output := json.NewEncoder(os.Stdout)
	if mode == "logged-out" {
		output.Encode(map[string]any{"type": "result", "subtype": "success", "is_error": true, "result": "Not logged in · Please run /login"})
		os.Exit(0)
	}
	output.Encode(map[string]any{"type": "stream_event", "event": map[string]any{
		"type": "content_block_delta", "delta": map[string]string{"type": "text_delta", "text": "Claude response"},
	}})
	output.Encode(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": "Claude response"})
	os.Exit(0)
}
