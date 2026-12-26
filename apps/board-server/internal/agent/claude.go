package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func (provider *stdioProvider) claudeArgs(dir string, tools *MCPConnection) ([]string, error) {
	servers := make(map[string]any)
	if tools != nil {
		servers["mindplane"] = map[string]any{
			"type": "http", "url": tools.URL, "headers": map[string]string{"Authorization": "Bearer " + tools.Token},
		}
	}
	data, err := json.Marshal(map[string]any{"mcpServers": servers})
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "mcp.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return nil, err
	}
	args := append(slices.Clone(provider.Args), "--print", "--input-format", "stream-json",
		"--output-format", "stream-json", "--verbose", "--include-partial-messages", "--no-session-persistence",
		"--tools", "", "--strict-mcp-config", "--mcp-config", path, "--permission-mode", "dontAsk",
		"--append-system-prompt", instructionsFor(tools))
	if tools != nil {
		args = append(args, "--allowedTools", "mcp__mindplane__*")
	}
	if provider.Model != "" {
		args = append(args, "--model", provider.Model)
	}
	return args, nil
}

func (provider *stdioProvider) claude(ctx context.Context, conn *rpc, prompt string, emit func(string) error) error {
	if err := conn.send(ctx, map[string]any{
		"type": "user",
		"message": map[string]any{
			"role": "user", "content": []map[string]string{{"type": "text", "text": prompt}},
		},
	}); err != nil {
		return err
	}
	conn.stdin.Close()

	streamed := false
	for {
		message, err := conn.next(ctx)
		if err != nil {
			return err
		}
		var item struct {
			Type    string `json:"type"`
			Subtype string `json:"subtype"`
			IsError bool   `json:"is_error"`
			Result  string `json:"result"`
			Event   struct {
				Type  string `json:"type"`
				Delta struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"delta"`
			} `json:"event"`
		}
		if err := json.Unmarshal(message.Raw, &item); err != nil {
			return err
		}
		switch item.Type {
		case "stream_event":
			if item.Event.Type == "content_block_delta" && item.Event.Delta.Type == "text_delta" {
				streamed = true
				if err := emit(item.Event.Delta.Text); err != nil {
					return err
				}
			}
		case "result":
			if item.IsError || item.Subtype != "success" {
				if item.IsError && strings.HasPrefix(strings.ToLower(strings.TrimSpace(item.Result)), "not logged in") {
					return ErrAuth
				}
				return errors.New("Claude stream returned an unsuccessful turn")
			}
			if !streamed {
				return emit(item.Result)
			}
			return nil
		}
	}
}
