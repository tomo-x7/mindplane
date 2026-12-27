package joinai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/agent"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/guestshare"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/peerboard"
)

var joinToken = regexp.MustCompile(`^[A-Z2-7]{52}$`)
var boardPath = regexp.MustCompile(`^/boards/[A-Z2-7]{26}/?$`)

type remote struct {
	address  string
	base     string
	relayURL string
	room     string
	relayKey string
	client   *http.Client
	info     guestshare.Invitation

	mu     sync.Mutex
	peer   *peerboard.Client
	resume string
	ended  bool
}

func openRemote(ctx context.Context, invitation string) (*remote, error) {
	link, err := url.Parse(invitation)
	if err != nil || !validAddress(link) {
		return nil, errors.New("invalid invitation URL")
	}
	params, err := url.ParseQuery(link.Fragment)
	if err != nil || !joinToken.MatchString(params.Get("join")) {
		return nil, errors.New("invitation token is missing or invalid")
	}
	if params.Get("ai") != "1" {
		return nil, errors.New("invitation does not offer guest AI")
	}
	host := strings.ToLower(link.Host)
	if (link.Port() == "443" && link.Scheme == "https") || (link.Port() == "80" && link.Scheme == "http") {
		host = strings.TrimSuffix(host, ":"+link.Port())
	}
	remote := &remote{address: link.Scheme + "://" + host, relayURL: params.Get("signal"),
		room: params.Get("room"), relayKey: params.Get("relay")}
	if remote.relayURL != "" {
		peer, joined, err := peerboard.Connect(ctx, remote.relayURL, remote.room, remote.relayKey, params.Get("join"), false)
		if err != nil {
			return nil, err
		}
		remote.peer, remote.resume, remote.info = peer, joined.Resume, joined.Session
	} else {
		if link.Path != "" && link.Path != "/" {
			if !boardPath.MatchString(link.Path) || link.RawPath != "" {
				return nil, errors.New("invalid board invitation path")
			}
			remote.base = strings.TrimSuffix(link.Path, "/")
		}
		jar, err := cookiejar.New(nil)
		if err != nil {
			return nil, err
		}
		remote.client = &http.Client{Jar: jar,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		in, _ := json.Marshal(map[string]string{"token": params.Get("join"), "mode": "own-ai"})
		data, status, err := remote.fetch(ctx, http.MethodPost, "join", in)
		if err != nil {
			return nil, err
		}
		if status != http.StatusCreated || json.Unmarshal(data, &remote.info) != nil {
			return nil, errors.New("invitation could not be accepted")
		}
	}
	if !remote.info.AllowAI || remote.info.Role != "editor" {
		remote.leave()
		return nil, errors.New("host did not grant guest AI access")
	}
	return remote, nil
}

func validAddress(address *url.URL) bool {
	if address == nil || address.User != nil || address.Hostname() == "" || address.Opaque != "" {
		return false
	}
	ip := net.ParseIP(address.Hostname())
	return address.Scheme == "https" ||
		(address.Scheme == "http" && (address.Hostname() == "localhost" || ip != nil && ip.IsLoopback()))
}

func (remote *remote) fetch(ctx context.Context, method, path string, data []byte) (json.RawMessage, int, error) {
	boardTransfer := path == "board" || strings.HasPrefix(path, "board?since=")
	if !boardTransfer {
		bounded, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		ctx = bounded
	}
	req, err := http.NewRequestWithContext(ctx, method, remote.address+remote.base+"/api/guest/"+path, bytes.NewReader(data))
	if err != nil {
		return nil, 0, err
	}
	if len(data) != 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", remote.address)
	}
	response, err := remote.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	limit := int64(1 << 20)
	if boardTransfer {
		limit = board.MaxSnapshotBytes + (1 << 10) // JSON response framing.
	}
	out, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if int64(len(out)) > limit {
		return nil, 0, board.ErrBoardTooLarge
	}
	return out, response.StatusCode, err
}

func (remote *remote) request(ctx context.Context, operation string, data json.RawMessage) (json.RawMessage, int, error) {
	if remote.relayURL == "" {
		switch operation {
		case "info":
			return remote.fetch(ctx, http.MethodGet, "session", nil)
		case "revision":
			return remote.fetch(ctx, http.MethodGet, "revision", nil)
		case "board":
			return remote.fetch(ctx, http.MethodGet, "board", nil)
		case "delta":
			since, err := strconv.ParseUint(string(data), 10, 53)
			if err != nil {
				return nil, http.StatusBadRequest, nil
			}
			return remote.fetch(ctx, http.MethodGet, "board?since="+strconv.FormatUint(since, 10), nil)
		case "patch":
			return remote.fetch(ctx, http.MethodPatch, "board", data)
		case "chat", "tools", "presence":
			return remote.fetch(ctx, http.MethodPost, operation, data)
		case "save":
			return remote.fetch(ctx, http.MethodPut, "board", data)
		case "leave":
			return remote.fetch(ctx, http.MethodDelete, "session", nil)
		}
		return nil, 0, errors.New("invalid guest operation")
	}

	remote.mu.Lock()
	if remote.ended || !time.Now().Before(remote.info.Expires) {
		remote.mu.Unlock()
		return nil, http.StatusUnauthorized, nil
	}
	select {
	case <-remote.peer.Done():
		// Requests after a disconnect use fresh ICE credentials and an existing
		// grant. The signaling service never receives the board session token.
		peer, _, err := peerboard.Connect(ctx, remote.relayURL, remote.room, remote.relayKey, remote.resume, true)
		if err != nil {
			if errors.Is(err, peerboard.ErrSessionEnded) {
				remote.ended = true
				remote.mu.Unlock()
				return nil, http.StatusUnauthorized, nil
			}
			remote.mu.Unlock()
			return nil, 0, err
		}
		remote.peer = peer
	default:
	}
	peer := remote.peer
	remote.mu.Unlock()
	return peer.Request(ctx, operation, data)
}

func (remote *remote) leave() {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	remote.request(ctx, "leave", nil)
	remote.close()
}

func (remote *remote) close() {
	remote.mu.Lock()
	defer remote.mu.Unlock()
	remote.ended = true
	if remote.peer != nil {
		remote.peer.Close()
	}
}

func (remote *remote) chat(request guestshare.ChatRequest) (guestshare.ChatResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	payload, err := json.Marshal(request)
	if err != nil {
		return guestshare.ChatResult{}, err
	}
	data, status, err := remote.request(ctx, "chat", payload)
	if err != nil {
		return guestshare.ChatResult{}, err
	}
	var out guestshare.ChatResult
	if status == http.StatusOK {
		err := json.Unmarshal(data, &out)
		return out, err
	}
	switch status {
	case http.StatusNotFound:
		return out, board.ErrChatNotFound
	case http.StatusConflict:
		return out, board.ErrTurnActive
	case http.StatusForbidden, http.StatusUnauthorized:
		return out, board.ErrChatReadOnly
	case http.StatusRequestEntityTooLarge:
		return out, board.ErrBoardTooLarge
	case http.StatusBadRequest:
		return out, board.ErrGuestChat
	default:
		return out, fmt.Errorf("host replied HTTP %d", status)
	}
}

func (remote *remote) Chat(id string) (board.ChatState, error) {
	out, err := remote.chat(guestshare.ChatRequest{Action: "read", Chat: id})
	return out.ChatState, err
}

func (remote *remote) DeleteChat(id, _ string) (uint64, error) {
	out, err := remote.chat(guestshare.ChatRequest{Action: "delete", Chat: id})
	return out.Revision, err
}

func (remote *remote) BeginTurn(id, turn, text string, run bool) (string, bool, error) {
	if !run {
		return "", false, errors.New("guest server has no AI provider")
	}
	out, err := remote.chat(guestshare.ChatRequest{Action: "begin", Chat: id, Turn: turn, Text: text})
	return out.Prompt, out.Added, err
}

func (remote *remote) FinishTurn(id, turn, status, text string) error {
	request := guestshare.ChatRequest{Action: "finish", Chat: id, Turn: turn, Status: status, Text: strings.ToValidUTF8(text, "�")}
	_, err := remote.chat(request)
	// A brief disconnect may happen after the host commits the result.
	// Repeating the finish is idempotent for the same turn and state.
	if err != nil && !errors.Is(err, board.ErrChatReadOnly) && !errors.Is(err, board.ErrBoardTooLarge) &&
		!errors.Is(err, board.ErrGuestChat) && !errors.Is(err, board.ErrChatNotFound) {
		_, err = remote.chat(request)
	}
	return err
}

func (remote *remote) SaveSteer(id, turn, message, text string) error {
	_, err := remote.chat(guestshare.ChatRequest{Action: "steer", Chat: id, Turn: turn, Message: message, Text: text})
	return err
}

func (remote *remote) tool(ctx context.Context, request guestshare.ToolRequest, result any) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	payload, err := json.Marshal(request)
	if err != nil {
		return err
	}
	out, status, err := remote.request(ctx, "tools", payload)
	if err != nil {
		return err
	}
	switch status {
	case http.StatusOK:
		return json.Unmarshal(out, result)
	case http.StatusConflict:
		return board.ErrRevisionConflict
	case http.StatusUnauthorized, http.StatusForbidden:
		return errors.New("the host did not authorize this tool")
	default:
		return errors.New("the board item or edit was rejected by the host")
	}
}

func (remote *remote) SearchTool(ctx context.Context, query string, limit int) (out board.ToolIndex, err error) {
	err = remote.tool(ctx, guestshare.ToolRequest{Action: "search", Query: query, Limit: limit}, &out)
	return out, err
}

func (remote *remote) InspectTool(ctx context.Context, id string) (out board.ToolObject, err error) {
	err = remote.tool(ctx, guestshare.ToolRequest{Action: "get", ID: id}, &out)
	return out, err
}

func (remote *remote) ReadAttachmentTool(ctx context.Context, id string, offset, limit int) (out board.AttachmentText, err error) {
	err = remote.tool(ctx, guestshare.ToolRequest{Action: "attachment", ID: id, Offset: offset, Limit: limit}, &out)
	return
}

func (remote *remote) EditTool(ctx context.Context, edit board.ToolEdit) (out board.ToolChange, err error) {
	err = remote.tool(ctx, guestshare.ToolRequest{Action: "edit", Edit: &edit}, &out)
	return out, err
}

func (remote *remote) PointTool(ctx context.Context, points []agent.BoardPoint) error {
	var result struct {
		Visible bool `json:"visible"`
	}
	return remote.tool(ctx, guestshare.ToolRequest{Action: "point", Points: points}, &result)
}
