package agent

import (
	"context"
	"errors"
	"regexp"
	"strconv"
)

var ErrSteerRejected = errors.New("provider did not accept steering for the active turn")

type SteeringRequest struct {
	Text     string
	Complete func(error)
}

type steeringKey struct{}

func WithSteering(ctx context.Context, bind func(chan<- SteeringRequest)) context.Context {
	return context.WithValue(ctx, steeringKey{}, bind)
}

var codexVersion = regexp.MustCompile(`^[^/\s]+/([0-9]+)\.([0-9]+)\.`)

func codexSupportsSteer(agent string) bool {
	version := codexVersion.FindStringSubmatch(agent)
	if version == nil {
		return false
	}
	major, majorErr := strconv.Atoi(version[1])
	minor, minorErr := strconv.Atoi(version[2])
	return majorErr == nil && minorErr == nil && (major >= 1 || minor >= 100)
}

func codexSteer(ctx context.Context, conn *rpc, threadID, turnID, text string, handle func(rpcMessage) error) error {
	var result struct {
		TurnID string `json:"turnId"`
	}
	if err := conn.call(ctx, "turn/steer", map[string]any{
		"threadId": threadID, "expectedTurnId": turnID,
		"input": []map[string]string{{"type": "text", "text": text}},
	}, &result, handle); err != nil || result.TurnID != turnID {
		return ErrSteerRejected
	}
	return nil
}
