package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
)

func initializeCodex(ctx context.Context, conn *rpc, handle func(rpcMessage) error) (string, error) {
	var initialized struct {
		UserAgent string `json:"userAgent"`
	}
	if err := conn.call(ctx, "initialize", map[string]any{
		"clientInfo": map[string]string{"name": "mindplane", "title": "Mindplane", "version": "0.1.0"},
	}, &initialized, handle); err != nil {
		return "", err
	}
	return initialized.UserAgent, conn.notification(ctx, "initialized", nil)
}

func (provider *stdioProvider) codex(ctx context.Context, conn *rpc, dir, prompt string, tools *MCPConnection, emit func(string) error) error {
	var threadID string
	var turnID string
	var status string
	var errorInfo json.RawMessage
	var streamed bool
	handle := func(msg rpcMessage) error {
		if len(msg.ID) != 0 && msg.Method != "" {
			switch msg.Method {
			case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
				return conn.reject(ctx, msg, map[string]string{"decision": "decline"})
			default:
				return conn.reject(ctx, msg, nil)
			}
		}
		switch msg.Method {
		case "item/agentMessage/delta":
			var event struct {
				ThreadID string `json:"threadId"`
				Delta    string `json:"delta"`
			}
			if err := json.Unmarshal(msg.Params, &event); err != nil {
				return err
			}
			if threadID != "" && event.ThreadID == threadID && event.Delta != "" {
				streamed = true
				return emit(event.Delta)
			}
		case "item/completed":
			var event struct {
				ThreadID string `json:"threadId"`
				Item     struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"item"`
			}
			if err := json.Unmarshal(msg.Params, &event); err != nil {
				return err
			}
			if threadID != "" && event.ThreadID == threadID && !streamed && event.Item.Type == "agentMessage" {
				return emit(event.Item.Text)
			}
		case "turn/completed":
			var event struct {
				ThreadID string `json:"threadId"`
				Turn     struct {
					Status string `json:"status"`
					Error  *struct {
						Info json.RawMessage `json:"codexErrorInfo"`
					} `json:"error"`
				} `json:"turn"`
			}
			if err := json.Unmarshal(msg.Params, &event); err != nil {
				return err
			}
			if threadID != "" && event.ThreadID == threadID {
				status = event.Turn.Status
				if event.Turn.Error != nil {
					errorInfo = event.Turn.Error.Info
				}
			}
		}
		return nil
	}

	userAgent, err := initializeCodex(ctx, conn, handle)
	if err != nil {
		return err
	}
	servers := make(map[string]any)
	if tools != nil {
		server := map[string]any{
			"url": tools.URL, "http_headers": map[string]string{"Authorization": "Bearer " + tools.Token},
		}
		if tools.CanEdit {
			// This tool already has a write grant scoped to the current board turn.
			// Keep app-server's approval policy for commands, files and other tools.
			server["tools"] = map[string]any{
				"mindplane_edit": map[string]string{"approval_mode": "approve"},
			}
		}
		servers["mindplane"] = server
	}
	params := map[string]any{
		"cwd": dir, "sandbox": "read-only", "approvalPolicy": "never", "ephemeral": true,
		"developerInstructions": instructionsFor(tools),
		"config":                map[string]any{"web_search": "disabled", "mcp_servers": servers},
	}
	if provider.Model != "" {
		params["model"] = provider.Model
	}
	session := nativeSession(ctx)
	var resumed bool
	threadID, resumed, err = openCodexThread(ctx, conn, params, session, handle)
	if err != nil {
		return err
	}
	if resumed {
		prompt = session.CurrentPrompt
	}

	var turn struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	err = conn.call(ctx, "turn/start", map[string]any{
		"threadId": threadID, "input": []map[string]string{{"type": "text", "text": prompt}},
	}, &turn, handle)
	turnID = turn.Turn.ID
	var steering chan SteeringRequest
	if bind, ok := ctx.Value(steeringKey{}).(func(chan<- SteeringRequest)); ok &&
		err == nil && ctx.Err() == nil && status == "" && turnID != "" && codexSupportsSteer(userAgent) {
		steering = make(chan SteeringRequest, 1)
		bind(steering)
		defer bind(nil)
	}
	for err == nil && status == "" {
		select {
		case in, open := <-conn.messages:
			switch {
			case !open:
				err = errors.New("provider closed its output")
			case in.err != nil:
				err = in.err
			default:
				err = handle(in.message)
			}
		case next := <-steering:
			next.Complete(codexSteer(ctx, conn, threadID, turnID, next.Text, func(msg rpcMessage) error {
				err = handle(msg)
				return err
			}))
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	if ctx.Err() != nil {
		if turnID != "" {
			conn.interrupt("turn/interrupt", map[string]string{"threadId": threadID, "turnId": turnID}, true)
		}
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	switch status {
	case "completed":
		if session != nil {
			session.ID = threadID
		}
		return nil
	case "interrupted":
		return context.Canceled
	default:
		if bytes.Equal(errorInfo, []byte(`"unauthorized"`)) {
			return ErrAuth
		}
		return errors.New("Codex turn failed")
	}
}

func openCodexThread(ctx context.Context, conn *rpc, params map[string]any, session *NativeSession, handle func(rpcMessage) error) (string, bool, error) {
	call := func(method string, args map[string]any) (string, error) {
		var result struct {
			Thread struct {
				ID string `json:"id"`
			} `json:"thread"`
		}
		err := conn.call(ctx, method, args, &result, handle)
		if err != nil {
			return "", err
		}
		if result.Thread.ID == "" {
			return "", errors.New("Codex returned no thread ID")
		}
		return result.Thread.ID, nil
	}
	if session != nil {
		params["ephemeral"] = false
		existing, method := session.Resume, "thread/resume"
		if session.Fork != "" {
			existing, method = session.Fork, "thread/fork"
		}
		if existing != "" {
			options := maps.Clone(params)
			options["threadId"] = existing
			if method == "thread/resume" {
				delete(options, "ephemeral")
			}
			id, err := call(method, options)
			if err == nil && (id == existing) == (method == "thread/resume") {
				return id, true, nil
			}
		}
	}
	id, err := call("thread/start", params)
	return id, false, err
}
