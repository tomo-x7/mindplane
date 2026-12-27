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
	"slices"
	"strings"
)

// ErrAuth indicates the provider requires a refreshed local login.
var ErrAuth = errors.New("AI provider login required")

var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

const chatInstructions = "You are assisting with a Mindplane board conversation. Answer the user in text, using the supplied board context. Do not run commands, read files, browse, or use tools."

// Provider runs a text turn and reports assistant text as it arrives.
type Provider interface {
	Name() string
	Run(context.Context, string, *MCPConnection, func(string) error) error
}

// MCPConnection grants one turn access to the local board tools.
type MCPConnection struct {
	URL     string
	Token   string
	CanEdit bool
}

type BoardPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type config struct {
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Release string   `json:"release"`
	Args    []string `json:"args"`
	Env     []string `json:"env"`
	Model   string   `json:"model"`
	Models  []string `json:"models"`
	Approve bool     `json:"approve"`
}

type stdioProvider struct {
	config
	resolveRelease func(string) (string, error)
}

// Load reads the trusted local operator's configuration. The HTTP API accepts
// chat input only and cannot choose an executable or its environment.
func Load(path string) (Provider, error) {
	return load(path, nil)
}

func load(path string, resolveRelease func(string) (string, error)) (Provider, error) {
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
	return buildProvider(settings, resolveRelease)
}

func buildProvider(settings config, resolveRelease func(string) (string, error)) (Provider, error) {
	if settings.Release != "" && (settings.Command != "" || resolveRelease == nil) {
		return nil, errors.New("a managed AI release needs the native release directory and cannot specify command")
	}
	switch settings.Type {
	case "codex":
		if settings.Command == "" && settings.Release == "" {
			settings.Command = "codex"
		}
		settings.Args = append([]string{"app-server", "--listen", "stdio://"}, settings.Args...)
	case "claude":
		if settings.Command == "" && settings.Release == "" {
			settings.Command = "claude"
		}
	case "antigravity":
		if settings.Command == "" && settings.Release == "" {
			settings.Command = "agy"
		}
		settings.Args = append([]string{"acp", "--sandbox"}, settings.Args...)
		if settings.Model != "" || len(settings.Models) != 0 {
			return nil, errors.New("configure the Antigravity model in its CLI")
		}
	case "acp":
		if settings.Command == "" && settings.Release == "" {
			return nil, errors.New("ACP configuration requires a command or managed release")
		}
		if settings.Model != "" || len(settings.Models) != 0 {
			return nil, errors.New("use ACP command arguments to configure its model")
		}
	default:
		return nil, errors.New("AI provider type must be codex, antigravity, claude, or acp")
	}
	if settings.Approve && settings.Type != "acp" && settings.Type != "antigravity" {
		return nil, errors.New("interactive approval is supported by ACP providers")
	}
	if settings.Model != "" && !modelName.MatchString(settings.Model) {
		return nil, errors.New("invalid default model ID")
	}
	if len(settings.Models) > 32 {
		return nil, errors.New("too many explicitly selectable models")
	}
	for _, id := range settings.Models {
		if !modelName.MatchString(id) {
			return nil, errors.New("invalid selectable model ID")
		}
	}
	envName := regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	for _, name := range settings.Env {
		if !envName.MatchString(name) {
			return nil, errors.New("AI env entries must be environment variable names")
		}
	}
	if settings.Release != "" {
		if _, err := resolveRelease(settings.Release); err != nil {
			return nil, fmt.Errorf("locate managed AI release: %w", err)
		}
		return &stdioProvider{config: settings, resolveRelease: resolveRelease}, nil
	}
	path, err := exec.LookPath(settings.Command)
	if err != nil {
		return nil, fmt.Errorf("locate AI executable: %w", err)
	}
	settings.Command, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return &stdioProvider{config: settings}, nil
}

func selectModel(provider Provider, model string) (Provider, error) {
	if model == "" {
		return provider, nil
	}
	configured, ok := provider.(*stdioProvider)
	if !ok || !slices.Contains(configured.Models, model) {
		return nil, errors.New("model is not configured for this provider")
	}
	selected := *configured
	selected.Model = model
	return &selected, nil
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
	command := provider.Command
	if provider.Release != "" {
		command, err = provider.resolveRelease(provider.Release)
		if err != nil {
			return fmt.Errorf("locate managed AI release: %w", err)
		}
	}
	workspace := dir
	native := nativeSession(ctx)
	if provider.Type != "codex" && native != nil && native.Directory != "" {
		if err := os.MkdirAll(native.Directory, 0o700); err == nil {
			workspace = native.Directory
		} else {
			ctx = WithNativeSession(ctx, nil)
		}
	}
	if provider.Type == "claude" {
		return provider.runClaude(ctx, command, dir, workspace, prompt, tools, emit)
	}
	conn, err := openRPC(command, provider.Args, workspace, providerEnv(provider.Type, provider.Env))
	if err != nil {
		return err
	}
	defer conn.close()

	switch provider.Type {
	case "codex":
		return provider.codex(ctx, conn, dir, prompt, tools, emit)
	default:
		return provider.acp(ctx, conn, workspace, prompt, tools, emit)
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
	const boardInstructions = "You are assisting with a Mindplane board conversation. Use only the authorized Mindplane board tools. Do not run commands, read local files, or browse. Use mindplane_search and mindplane_get for board items. Use mindplane_screenshot when available and visual layout matters."
	if !tools.CanEdit {
		return boardInstructions + " Board access is read-only. Explain that limitation if the user asks you to edit."
	}
	return boardInstructions + " When the user asks you to edit or draw on the board, perform the requested work with mindplane_edit. Read the current board revision and the target items first. Use the revision returned by each successful edit for the next edit. If the revision changes, read the affected board items again. Only edit when asked, and only report changes confirmed by a successful tool result."
}
