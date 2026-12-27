package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// NativeSession is owned by one provider run. The board transcript stays
// authoritative, while a compatible provider can reuse its own session.
type NativeSession struct {
	Resume, Fork  string
	CurrentPrompt string
	Directory     string
	ID            string
}

type nativeSessionKey struct{}

func WithNativeSession(ctx context.Context, session *NativeSession) context.Context {
	return context.WithValue(ctx, nativeSessionKey{}, session)
}

func nativeSession(ctx context.Context) *NativeSession {
	session, _ := ctx.Value(nativeSessionKey{}).(*NativeSession)
	return session
}

var providerSessionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

func ValidNativeSessionID(id string) bool { return providerSessionID.MatchString(id) }

func (provider *stdioProvider) NativeSessionKey() string {
	switch provider.Type {
	case "codex", "claude", "antigravity", "acp":
		if provider.Type == "claude" {
			for _, arg := range provider.Args {
				flag, _, _ := strings.Cut(arg, "=")
				switch flag {
				case "--resume", "-r", "--continue", "-c", "--session-id", "--fork-session", "--no-session-persistence":
					return ""
				}
			}
		}
		values, _ := json.Marshal([]any{provider.Type, provider.Command, provider.Release, provider.Args, provider.Env})
		return fmt.Sprintf("%s:%x", provider.Type, sha256.Sum256(values))
	default:
		return ""
	}
}
