package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestCodexThreadReceivesOnlyItsGrantedBoardTools(t *testing.T) {
	for _, scenario := range []struct {
		name  string
		tools *MCPConnection
	}{
		{"none", nil},
		{"read", &MCPConnection{URL: "http://127.0.0.1:12345/mcp", Token: "fixture-token"}},
		{"write", &MCPConnection{URL: "http://127.0.0.1:12345/mcp", Token: "fixture-token", CanEdit: true}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Setenv("MINDPLANE_CODEX_MCP_FIXTURE", scenario.name)
			provider := &stdioProvider{config: config{
				Type: "codex", Command: os.Args[0], Args: []string{"-test.run=^TestCodexToolFixture$"},
				Env: []string{"MINDPLANE_CODEX_MCP_FIXTURE"},
			}}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			var response string
			err := provider.Run(ctx, "fixture", scenario.tools, func(text string) error {
				response += text
				return nil
			})
			if err != nil || response != "fixture reply" {
				t.Fatalf("Codex session: %q, %v", response, err)
			}
		})
	}
}

func TestCodexToolFixture(t *testing.T) {
	mode := os.Getenv("MINDPLANE_CODEX_MCP_FIXTURE")
	if mode == "" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	output := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		var message rpcMessage
		if json.Unmarshal(scanner.Bytes(), &message) != nil {
			os.Exit(1)
		}
		reply := func(result any) {
			output.Encode(map[string]any{"id": message.ID, "result": result})
		}
		switch message.Method {
		case "initialize":
			reply(map[string]string{"userAgent": "mindplane/0.172.0"})
		case "initialized":
		case "thread/start":
			var options struct {
				Sandbox        string `json:"sandbox"`
				ApprovalPolicy string `json:"approvalPolicy"`
				Config         struct {
					Servers map[string]struct {
						URL                 string            `json:"url"`
						Headers             map[string]string `json:"http_headers"`
						DefaultApprovalMode string            `json:"default_tools_approval_mode"`
						Tools               map[string]struct {
							ApprovalMode string `json:"approval_mode"`
						} `json:"tools"`
					} `json:"mcp_servers"`
				} `json:"config"`
			}
			if json.Unmarshal(message.Params, &options) != nil || options.Config.Servers == nil ||
				options.Sandbox != "read-only" || options.ApprovalPolicy != "never" {
				os.Exit(1)
			}
			servers := options.Config.Servers
			if mode == "read" || mode == "write" {
				server := servers["mindplane"]
				if len(servers) != 1 || server.URL != "http://127.0.0.1:12345/mcp" ||
					server.Headers["Authorization"] != "Bearer fixture-token" || server.DefaultApprovalMode != "" {
					os.Exit(1)
				}
				if mode == "write" && (len(server.Tools) != 1 || server.Tools["mindplane_edit"].ApprovalMode != "approve") {
					os.Exit(1)
				}
				if mode == "read" && len(server.Tools) != 0 {
					os.Exit(1)
				}
			} else if len(servers) != 0 {
				os.Exit(1)
			}
			reply(map[string]any{"thread": map[string]string{"id": "fixture-thread"}})
		case "turn/start":
			reply(map[string]any{"turn": map[string]string{"id": "fixture-turn"}})
			output.Encode(map[string]any{"method": "item/agentMessage/delta", "params": map[string]string{
				"threadId": "fixture-thread", "delta": "fixture reply",
			}})
			output.Encode(map[string]any{"method": "turn/completed", "params": map[string]any{
				"threadId": "fixture-thread", "turn": map[string]string{"status": "completed"},
			}})
			os.Exit(0)
		default:
			os.Exit(1)
		}
	}
	os.Exit(1)
}
