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

var errClaudeSessionMissing = errors.New("Claude native session was unavailable at startup")

func (provider *stdioProvider) runClaude(ctx context.Context, command, transient, workspace, prompt string, tools *MCPConnection, emit func(string) error) error {
	args, err := provider.claudeArgs(transient, tools)
	if err != nil {
		return err
	}
	session := nativeSession(ctx)
	persistent := session != nil && workspace != transient
	if !persistent {
		args = append(args, "--no-session-persistence")
	}
	run := func(runArgs []string, text string) error {
		conn, err := openRPC(command, runArgs, workspace, providerEnv(provider.Type, provider.Env))
		if err != nil {
			return err
		}
		defer conn.close()
		return provider.claude(ctx, conn, text, persistent, emit)
	}
	if persistent && (session.Resume != "" || session.Fork != "") {
		resumeArgs := slices.Clone(args)
		if session.Fork != "" {
			resumeArgs = append(resumeArgs, "--resume", session.Fork, "--fork-session")
		} else {
			resumeArgs = append(resumeArgs, "--resume", session.Resume)
		}
		if err := run(resumeArgs, session.CurrentPrompt); !errors.Is(err, errClaudeSessionMissing) {
			if session.Resume != "" && session.ID != session.Resume || session.Fork != "" && session.ID == session.Fork {
				session.ID = ""
			}
			return err
		}
		session.Resume, session.Fork = "", ""
	}
	return run(args, prompt)
}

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
		"--output-format", "stream-json", "--verbose", "--include-partial-messages",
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

func (provider *stdioProvider) claude(ctx context.Context, conn *rpc, prompt string, persistent bool, emit func(string) error) error {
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
			Type           string   `json:"type"`
			Subtype        string   `json:"subtype"`
			IsError        bool     `json:"is_error"`
			Result         string   `json:"result"`
			SessionID      string   `json:"session_id"`
			StartupFailure string   `json:"startup_failure_reason"`
			Turns          int      `json:"num_turns"`
			Errors         []string `json:"errors"`
			Event          struct {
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
				if !streamed && item.Turns == 0 &&
					(item.StartupFailure == "resume_target_not_found" || slices.ContainsFunc(item.Errors, func(message string) bool {
						return strings.HasPrefix(message, "No conversation found with session ID:")
					})) {
					return errClaudeSessionMissing
				}
				if item.IsError && strings.HasPrefix(strings.ToLower(strings.TrimSpace(item.Result)), "not logged in") {
					return ErrAuth
				}
				return errors.New("Claude stream returned an unsuccessful turn")
			}
			if persistent {
				nativeSession(ctx).ID = item.SessionID
			}
			if !streamed {
				return emit(item.Result)
			}
			return nil
		}
	}
}
