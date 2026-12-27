package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"
)

func (provider *stdioProvider) acp(ctx context.Context, conn *rpc, dir, prompt string, tools *MCPConnection, emit func(string) error) error {
	conn.version = true
	sessionID := ""
	handle := func(msg rpcMessage) error {
		if msg.Method == "session/request_permission" {
			var request struct {
				SessionID string             `json:"sessionId"`
				Options   []PermissionOption `json:"options"`
				Tool      struct {
					Title string          `json:"title"`
					Raw   json.RawMessage `json:"rawInput"`
				} `json:"toolCall"`
			}
			outcome := map[string]string{"outcome": "cancelled"}
			if provider.Approve && json.Unmarshal(msg.Params, &request) == nil && sessionID != "" && sessionID == request.SessionID {
				permission := Permission{Title: clip(request.Tool.Title, 300), Details: clip(string(request.Tool.Raw), 2400)}
				for _, option := range request.Options {
					if option.Kind == "allow_once" && len(request.Tool.Raw) > 2400 {
						continue
					}
					if option.ID != "" && (option.Kind == "allow_once" || option.Kind == "reject_once") && len(permission.Options) < 12 {
						option.Name = clip(option.Name, 100)
						permission.Options = append(permission.Options, option)
					}
				}
				selection := askApproval(ctx, permission)
				for _, option := range permission.Options {
					if selection == option.ID {
						outcome = map[string]string{"outcome": "selected", "optionId": selection}
						break
					}
				}
			}
			return conn.reject(ctx, msg, map[string]any{"outcome": outcome})
		}
		if msg.Method == "session/update" {
			var update struct {
				SessionID string `json:"sessionId"`
				Update    struct {
					Kind    string `json:"sessionUpdate"`
					Content struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"content"`
				} `json:"update"`
			}
			if err := json.Unmarshal(msg.Params, &update); err != nil {
				return err
			}
			if sessionID != "" && update.SessionID == sessionID && update.Update.Kind == "agent_message_chunk" && update.Update.Content.Type == "text" {
				return emit(update.Update.Content.Text)
			}
		}
		return conn.reject(ctx, msg, nil)
	}

	var init struct {
		ProtocolVersion int `json:"protocolVersion"`
		Capabilities    struct {
			LoadSession bool `json:"loadSession"`
			Session     struct {
				Resume json.RawMessage `json:"resume"`
				Fork   json.RawMessage `json:"fork"`
			} `json:"sessionCapabilities"`
			MCP struct {
				HTTP bool `json:"http"`
			} `json:"mcpCapabilities"`
		} `json:"agentCapabilities"`
	}
	if err := conn.call(ctx, "initialize", map[string]any{
		"protocolVersion": 1, "clientCapabilities": map[string]any{}, "clientInfo": map[string]string{"name": "mindplane", "version": "0.1.0"},
	}, &init, handle); err != nil {
		return err
	}
	if init.ProtocolVersion != 1 {
		return errors.New("provider does not support ACP v1")
	}

	var session struct {
		ID string `json:"sessionId"`
	}
	servers := []any{}
	var enabledTools *MCPConnection
	if tools != nil && init.Capabilities.MCP.HTTP {
		enabledTools = tools
		servers = append(servers, map[string]any{
			"type": "http", "name": "mindplane", "url": tools.URL,
			"headers": []map[string]string{{"name": "Authorization", "value": "Bearer " + tools.Token}},
		})
	}
	options := map[string]any{"cwd": dir, "mcpServers": servers}
	native := nativeSession(ctx)
	resumeSupported := len(init.Capabilities.Session.Resume) > 0 && init.Capabilities.Session.Resume[0] == '{'
	forkSupported := len(init.Capabilities.Session.Fork) > 0 && init.Capabilities.Session.Fork[0] == '{'
	if native != nil {
		var loaded json.RawMessage
		if native.Resume != "" && (resumeSupported || init.Capabilities.LoadSession) {
			options["sessionId"] = native.Resume
			method := "session/load"
			if resumeSupported {
				method = "session/resume"
			}
			if conn.call(ctx, method, options, &loaded, handle) == nil {
				session.ID = native.Resume
			}
		} else if native.Fork != "" && forkSupported {
			options["sessionId"] = native.Fork
			if err := conn.call(ctx, "session/fork", options, &session, handle); err != nil || session.ID == native.Fork {
				session.ID = ""
			}
		}
		delete(options, "sessionId")
		if session.ID != "" {
			prompt = native.CurrentPrompt
		}
	}
	if session.ID == "" {
		if err := conn.call(ctx, "session/new", options, &session, handle); err != nil {
			return err
		}
	}
	if session.ID == "" {
		return errors.New("provider returned no session ID")
	}
	sessionID = session.ID
	var result struct {
		StopReason string `json:"stopReason"`
	}
	err := conn.call(ctx, "session/prompt", map[string]any{
		"sessionId": sessionID, "prompt": []map[string]string{{"type": "text", "text": instructionsFor(enabledTools) + "\n\n" + prompt}},
	}, &result, handle)
	if ctx.Err() != nil {
		conn.interrupt("session/cancel", map[string]string{"sessionId": sessionID}, false)
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	switch result.StopReason {
	case "end_turn", "max_tokens", "max_turn_requests":
		if native != nil && (init.Capabilities.LoadSession || resumeSupported || forkSupported) {
			native.ID = sessionID
		}
		return nil
	case "cancelled":
		return context.Canceled
	default:
		return fmt.Errorf("ACP prompt terminated (%s)", result.StopReason)
	}
}

func clip(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	for limit > 0 && !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit] + "…"
}
