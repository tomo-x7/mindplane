package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// ErrAuth indicates the provider requires a refreshed local login.
var ErrAuth = errors.New("AI provider login required")

const chatInstructions = "You are assisting with a Mindplane board conversation. Answer the user in text, using the supplied board context. Do not run commands, read files, browse, or use tools."

// Provider runs a text turn and reports assistant text as it arrives.
type Provider interface {
	Name() string
	Run(context.Context, string, *MCPConnection, func(string) error) error
}

// MCPConnection grants one turn access to the local board tools.
type MCPConnection struct {
	URL   string
	Token string
}

type config struct {
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Env     []string `json:"env"`
	Model   string   `json:"model"`
	Approve bool     `json:"approve"`
}

type stdioProvider struct{ config }

// Load reads the trusted local operator's configuration. The HTTP API accepts
// chat input only and cannot choose an executable or its environment.
func Load(path string) (Provider, error) {
	if path == "" {
		return nil, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, (32<<10)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 32<<10 {
		return nil, errors.New("AI configuration exceeds 32 KiB")
	}
	var settings config
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&settings); err != nil {
		return nil, err
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, errors.New("AI configuration must be one JSON object")
	}
	switch settings.Type {
	case "codex":
		if settings.Command == "" {
			settings.Command = "codex"
		}
		settings.Args = append([]string{"app-server", "--listen", "stdio://"}, settings.Args...)
	case "claude":
		if settings.Command == "" {
			settings.Command = "claude"
		}
	case "antigravity":
		if settings.Command == "" {
			settings.Command = "agy"
		}
		settings.Args = append([]string{"acp"}, settings.Args...)
		if settings.Model != "" {
			return nil, errors.New("configure the Antigravity model in its CLI")
		}
	case "acp":
		if settings.Command == "" {
			return nil, errors.New("ACP configuration requires a command")
		}
		if settings.Model != "" {
			return nil, errors.New("use ACP command arguments to configure its model")
		}
	default:
		return nil, errors.New("AI provider type must be codex, antigravity, claude, or acp")
	}
	if settings.Approve && settings.Type != "acp" && settings.Type != "antigravity" {
		return nil, errors.New("interactive approval is supported by ACP providers")
	}
	envName := regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	for _, name := range settings.Env {
		if !envName.MatchString(name) {
			return nil, errors.New("AI env entries must be environment variable names")
		}
	}
	path, err = exec.LookPath(settings.Command)
	if err != nil {
		return nil, fmt.Errorf("locate AI executable: %w", err)
	}
	settings.Command, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return &stdioProvider{settings}, nil
}

func (provider *stdioProvider) Name() string {
	switch provider.Type {
	case "codex":
		return "Codex"
	case "claude":
		return "Claude"
	case "antigravity":
		return "Antigravity"
	default:
		return "ACP"
	}
}

func (provider *stdioProvider) Run(ctx context.Context, prompt string, tools *MCPConnection, emit func(string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "mindplane-ai-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	args := provider.Args
	if provider.Type == "claude" {
		args, err = provider.claudeArgs(dir, tools)
		if err != nil {
			return err
		}
	}
	conn, err := openRPC(provider.Command, args, dir, providerEnv(provider.Type, provider.Env))
	if err != nil {
		return err
	}
	defer conn.close()

	switch provider.Type {
	case "codex":
		return provider.codex(ctx, conn, dir, prompt, tools, emit)
	case "claude":
		return provider.claude(ctx, conn, prompt, emit)
	default:
		return provider.acp(ctx, conn, dir, prompt, tools, emit)
	}
}

func providerEnv(kind string, extra []string) []string {
	names := []string{
		"PATH", "HOME", "USER", "LOGNAME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH",
		"APPDATA", "LOCALAPPDATA", "SystemRoot", "COMSPEC", "PATHEXT", "TEMP", "TMP", "TMPDIR",
		"LANG", "LC_ALL", "HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY", "NO_PROXY",
		"https_proxy", "http_proxy", "all_proxy", "no_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR",
		"NODE_EXTRA_CA_CERTS", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME",
	}
	if kind == "codex" {
		names = append(names, "CODEX_HOME", "OPENAI_API_KEY", "CODEX_API_KEY")
	}
	seen := make(map[string]bool)
	env := make([]string, 0, len(names)+len(extra))
	for _, name := range append(names, extra...) {
		key := name
		if filepath.Separator == '\\' {
			key = strings.ToUpper(name)
		}
		if seen[key] {
			continue
		}
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
			seen[key] = true
		}
	}
	return env
}

func instructionsFor(tools *MCPConnection) string {
	if tools == nil {
		return chatInstructions
	}
	return "You are assisting with a Mindplane board conversation. Answer the user in text. Use only the authorized Mindplane board tools when useful. Do not run commands, read local files, or browse."
}
