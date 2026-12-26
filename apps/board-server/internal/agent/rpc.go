package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"time"
)

type rpcMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
	Raw    json.RawMessage `json:"-"`
}

type rpcRead struct {
	message rpcMessage
	err     error
}

type rpc struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stdout   io.ReadCloser
	cancel   context.CancelFunc
	messages chan rpcRead
	nextID   int
	version  bool
}

func openRPC(command string, args []string, dir string, env []string) (*rpc, error) {
	life, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(life, command, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.WaitDelay = 2 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		cancel()
		return nil, err
	}
	conn := &rpc{cmd: cmd, stdin: stdin, stdout: stdout, cancel: cancel, messages: make(chan rpcRead, 16)}
	go conn.read(life)
	return conn, nil
}

func (conn *rpc) read(ctx context.Context) {
	defer close(conn.messages)
	scanner := bufio.NewScanner(conn.stdout)
	scanner.Buffer(make([]byte, 16<<10), 2<<20)
	for scanner.Scan() {
		var message rpcMessage
		if err := json.Unmarshal(scanner.Bytes(), &message); err != nil {
			select {
			case conn.messages <- rpcRead{err: errors.New("invalid JSON from provider")}:
			case <-ctx.Done():
			}
			return
		}
		message.Raw = bytes.Clone(scanner.Bytes())
		select {
		case conn.messages <- rpcRead{message: message}:
		case <-ctx.Done():
			return
		}
	}
	if err := scanner.Err(); err != nil {
		select {
		case conn.messages <- rpcRead{err: err}:
		case <-ctx.Done():
		}
	}
}

func (conn *rpc) close() {
	conn.stdin.Close()
	conn.cancel()
	conn.stdout.Close()
	conn.cmd.Wait()
}

func (conn *rpc) send(ctx context.Context, fields map[string]any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if conn.version {
		fields["jsonrpc"] = "2.0"
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() {
		_, err := conn.stdin.Write(append(encoded, '\n'))
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (conn *rpc) next(ctx context.Context) (rpcMessage, error) {
	select {
	case in, ok := <-conn.messages:
		if !ok {
			return rpcMessage{}, errors.New("provider closed its output")
		}
		return in.message, in.err
	case <-ctx.Done():
		return rpcMessage{}, ctx.Err()
	}
}

func (conn *rpc) call(ctx context.Context, method string, params any, result any, handle func(rpcMessage) error) error {
	conn.nextID++
	id := conn.nextID
	if err := conn.send(ctx, map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return err
	}
	for {
		msg, err := conn.next(ctx)
		if err != nil {
			return err
		}
		if msg.Method == "" && string(msg.ID) == strconv.Itoa(id) {
			if len(msg.Error) != 0 && !bytes.Equal(msg.Error, []byte("null")) {
				var rpcError struct {
					Code int `json:"code"`
				}
				json.Unmarshal(msg.Error, &rpcError)
				if conn.version && rpcError.Code == -32000 {
					return ErrAuth
				}
				return fmt.Errorf("%s rejected by provider (JSON-RPC %d)", method, rpcError.Code)
			}
			return json.Unmarshal(msg.Result, result)
		}
		if err := handle(msg); err != nil {
			return err
		}
	}
}

func (conn *rpc) notification(ctx context.Context, method string, params any) error {
	fields := map[string]any{"method": method}
	if params != nil {
		fields["params"] = params
	}
	return conn.send(ctx, fields)
}

func (conn *rpc) reject(ctx context.Context, msg rpcMessage, result any) error {
	if len(msg.ID) == 0 || msg.Method == "" {
		return nil
	}
	fields := map[string]any{"id": msg.ID}
	if result == nil {
		fields["error"] = map[string]any{"code": -32601, "message": "Client operation unavailable"}
	} else {
		fields["result"] = result
	}
	return conn.send(ctx, fields)
}

func (conn *rpc) interrupt(method string, params any, request bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	if request {
		conn.send(ctx, map[string]any{"id": conn.nextID + 1, "method": method, "params": params})
	} else {
		conn.notification(ctx, method, params)
	}
	// A provider that ignores cancellation is stopped when the caller closes
	// the process. Give a cooperative provider a short opportunity to exit.
	select {
	case <-ctx.Done():
	case <-conn.messages:
	}
}
