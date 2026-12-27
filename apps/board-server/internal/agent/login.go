package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"sync"
	"time"
)

var loginCommands = map[string][]string{
	"codex":       {"login", "status"},
	"claude":      {"auth", "status", "--json"},
	"antigravity": {"login", "--status"},
}

var deviceCode = regexp.MustCompile(`^[A-Za-z0-9-]{4,32}$`)

type codexLogin struct {
	mu      sync.Mutex
	attempt *loginAttempt
}

type loginAttempt struct {
	id       string
	status   string
	cancel   context.CancelFunc
	finished chan struct{}
}

func (registry *Registry) loginProvider(kind string) (*stdioProvider, string, error) {
	if !isManagedKind(kind) {
		return nil, "", errors.New("unknown built-in provider")
	}
	registry.mu.Lock()
	selected, _ := registry.provider(registry.current)
	registry.mu.Unlock()
	provider, _ := selected.(*stdioProvider)
	if provider == nil || provider.Type != kind {
		base, err := (managedSettings{}).build(kind)
		if err != nil {
			return nil, "", err
		}
		provider = base.(*stdioProvider)
	}
	command := provider.Command
	if provider.Release != "" {
		resolved, err := provider.resolveRelease(provider.Release)
		if err != nil {
			return nil, "", err
		}
		command = resolved
	}
	return provider, command, nil
}

func loginJSON(w http.ResponseWriter, status int, result any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(result)
}

func (registry *Registry) registerLogin(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ai/providers/auth/{kind}", func(w http.ResponseWriter, r *http.Request) {
		kind := r.PathValue("kind")
		if !isManagedKind(kind) {
			http.NotFound(w, r)
			return
		}
		status := "not_installed"
		provider, command, err := registry.loginProvider(kind)
		if err == nil {
			ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, command, loginCommands[kind]...)
			cmd.Env = providerEnv(kind, provider.Env)
			cmd.Dir = os.TempDir()
			cmd.WaitDelay = time.Second
			var exit *exec.ExitError
			switch err := cmd.Run(); {
			case err == nil:
				status = "signed_in"
			case errors.As(err, &exit) && exit.ExitCode() == 1:
				status = "login_required"
			default:
				status = "unknown"
			}
		}
		loginJSON(w, http.StatusOK, map[string]string{"status": status})
	})
	mux.HandleFunc("POST /api/ai/providers/auth/codex/device", registry.startCodexLogin)
	mux.HandleFunc("GET /api/ai/providers/auth/codex/device/{attempt}", registry.codexLogin.status)
	mux.HandleFunc("DELETE /api/ai/providers/auth/codex/device/{attempt}", registry.codexLogin.stop)
}

func (registry *Registry) CloseLogin() {
	registry.codexLogin.mu.Lock()
	active := registry.codexLogin.attempt
	registry.codexLogin.mu.Unlock()
	if active == nil {
		return
	}
	active.cancel()
	select {
	case <-active.finished:
	case <-time.After(time.Second):
	}
}

func (registry *Registry) startCodexLogin(w http.ResponseWriter, r *http.Request) {
	provider, command, err := registry.loginProvider("codex")
	if err != nil {
		http.Error(w, "Codex CLI unavailable", http.StatusServiceUnavailable)
		return
	}
	login := &registry.codexLogin
	login.mu.Lock()
	if active := login.attempt; active != nil {
		select {
		case <-active.finished:
		default:
			login.mu.Unlock()
			http.Error(w, "Codex device login is already pending", http.StatusConflict)
			return
		}
	}
	life, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	attempt := &loginAttempt{id: rand.Text(), status: "pending", cancel: cancel, finished: make(chan struct{})}
	login.attempt = attempt
	login.mu.Unlock()

	startup, stopStartup := context.WithCancel(r.Context())
	stopOnShutdown := context.AfterFunc(life, stopStartup)
	conn, status, err := startDeviceCode(startup, command, provider)
	stopOnShutdown()
	stopStartup()
	if err != nil {
		login.complete(attempt, "failed")
		http.Error(w, "Codex device login is unavailable", http.StatusBadGateway)
		return
	}
	loginJSON(w, http.StatusAccepted, map[string]string{
		"attempt": attempt.id, "code": status.UserCode, "url": status.VerificationURL,
	})
	go func() {
		outcome := "failed"
		defer func() {
			conn.close()
			login.complete(attempt, outcome)
		}()
		for {
			msg, err := conn.next(life)
			if err != nil {
				return
			}
			if len(msg.ID) != 0 && msg.Method != "" {
				if conn.reject(life, msg, nil) != nil {
					return
				}
			}
			if msg.Method != "account/login/completed" {
				continue
			}
			var completed struct {
				ID      string `json:"loginId"`
				Success bool   `json:"success"`
			}
			if json.Unmarshal(msg.Params, &completed) == nil && completed.ID == status.LoginID {
				if completed.Success {
					outcome = "signed_in"
				}
				return
			}
		}
	}()
}

type deviceChallenge struct {
	Type            string `json:"type"`
	LoginID         string `json:"loginId"`
	UserCode        string `json:"userCode"`
	VerificationURL string `json:"verificationUrl"`
}

func startDeviceCode(ctx context.Context, command string, provider *stdioProvider) (*rpc, deviceChallenge, error) {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	var challenge deviceChallenge
	conn, err := openRPC(command, provider.Args, os.TempDir(), providerEnv(provider.Type, provider.Env))
	if err != nil {
		return nil, challenge, err
	}
	reject := func(msg rpcMessage) error { return conn.reject(ctx, msg, nil) }
	if _, err = initializeCodex(ctx, conn, reject); err == nil {
		err = conn.call(ctx, "account/login/start", map[string]string{"type": "chatgptDeviceCode"}, &challenge, reject)
	}
	target, parseErr := url.Parse(challenge.VerificationURL)
	if err != nil || challenge.Type != "chatgptDeviceCode" || challenge.LoginID == "" ||
		!deviceCode.MatchString(challenge.UserCode) || parseErr != nil || target.Scheme != "https" ||
		target.Host != "auth.openai.com" || target.User != nil || target.Path != "/codex/device" ||
		target.RawQuery != "" || target.Fragment != "" {
		conn.close()
		return nil, deviceChallenge{}, errors.New("unsupported Codex device code response")
	}
	return conn, challenge, nil
}

func (login *codexLogin) complete(attempt *loginAttempt, status string) {
	login.mu.Lock()
	defer login.mu.Unlock()
	attempt.cancel()
	if attempt.status == "pending" {
		attempt.status = status
	}
	close(attempt.finished)
}

func (login *codexLogin) status(w http.ResponseWriter, r *http.Request) {
	login.mu.Lock()
	var status string
	if attempt := login.attempt; attempt != nil && attempt.id == r.PathValue("attempt") {
		status = attempt.status
	}
	login.mu.Unlock()
	if status == "" {
		http.NotFound(w, r)
		return
	}
	loginJSON(w, http.StatusOK, map[string]string{"status": status})
}

func (login *codexLogin) stop(w http.ResponseWriter, r *http.Request) {
	login.mu.Lock()
	defer login.mu.Unlock()
	if attempt := login.attempt; attempt != nil && attempt.id == r.PathValue("attempt") && attempt.status == "pending" {
		attempt.status = "canceled"
		attempt.cancel()
	}
	w.WriteHeader(http.StatusNoContent)
}
