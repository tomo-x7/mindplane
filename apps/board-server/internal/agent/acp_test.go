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

func TestACPTextAndPermission(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINDPLANE_ACP_TEST", "yes")
	t.Setenv("MINDPLANE_NOT_FOR_PROVIDER", "private")
	provider := &stdioProvider{config: config{
		Type: "acp", Command: executable, Args: []string{"-test.run=^TestACPFixture$"},
		Env: []string{"MINDPLANE_ACP_TEST"},
	}}
	var response strings.Builder
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = provider.Run(ctx, "Question", nil, func(text string) error {
		response.WriteString(text)
		return nil
	})
	if err != nil || response.String() != "first second" {
		t.Fatalf("ACP response: %q %v", response.String(), err)
	}
	t.Setenv("MINDPLANE_ACP_TEST", "login")
	err = provider.Run(ctx, "Question", nil, func(text string) error {
		t.Fatalf("unexpected output before authentication: %q", text)
		return nil
	})
	if !errors.Is(err, ErrAuth) {
		t.Fatalf("ACP login error: %v", err)
	}
}

func TestACPCancellation(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINDPLANE_ACP_TEST", "cancel")
	provider := &stdioProvider{config: config{
		Type: "acp", Command: executable, Args: []string{"-test.run=^TestACPFixture$"},
		Env: []string{"MINDPLANE_ACP_TEST"},
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = provider.Run(ctx, "Question", nil, func(text string) error {
		if text == "first" {
			cancel()
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestACPFixture(t *testing.T) {
	mode := os.Getenv("MINDPLANE_ACP_TEST")
	if mode == "" {
		return
	}
	if os.Getenv("MINDPLANE_NOT_FOR_PROVIDER") != "" {
		os.Exit(2)
	}
	input := bufio.NewScanner(os.Stdin)
	output := json.NewEncoder(os.Stdout)
	update := func(text string) {
		output.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
			"sessionId": "example", "update": map[string]any{
				"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": text},
			},
		}})
	}
	var promptID json.RawMessage
	for input.Scan() {
		var message rpcMessage
		if json.Unmarshal(input.Bytes(), &message) != nil {
			os.Exit(2)
		}
		reply := func(data any) {
			output.Encode(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": data})
		}
		switch message.Method {
		case "initialize":
			reply(map[string]int{"protocolVersion": 1})
		case "session/new":
			if mode == "login" {
				output.Encode(map[string]any{"jsonrpc": "2.0", "id": message.ID, "error": map[string]any{
					"code": -32000, "message": "Authentication required",
				}})
				os.Exit(0)
			}
			reply(map[string]string{"sessionId": "example"})
		case "session/prompt":
			promptID = message.ID
			if !strings.Contains(string(message.Params), "Question") {
				os.Exit(2)
			}
			if mode == "cancel" {
				update("first")
			} else {
				output.Encode(map[string]any{"jsonrpc": "2.0", "id": 991, "method": "session/request_permission", "params": map[string]string{"sessionId": "example"}})
			}
		case "":
			if string(message.ID) != "991" || !strings.Contains(string(message.Result), "cancelled") {
				os.Exit(2)
			}
			update("first")
			update(" second")
			output.Encode(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]string{"stopReason": "end_turn"}})
			os.Exit(0)
		case "session/cancel":
			output.Encode(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]string{"stopReason": "cancelled"}})
			os.Exit(0)
		}
	}
	os.Exit(2)
}
