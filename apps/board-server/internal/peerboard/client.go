package peerboard

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/guestshare"
)

var (
	roomID          = regexp.MustCompile(`^[A-Z2-7]{26}$`)
	relayKey        = regexp.MustCompile(`^[A-Z2-7]{52}$`)
	ErrClosed       = errors.New("peer connection closed")
	ErrSessionEnded = errors.New("invitation or guest session ended")
)

type Client struct {
	conn     *webrtc.PeerConnection
	channel  *webrtc.DataChannel
	done     chan struct{}
	once     sync.Once
	send     chan struct{}
	replies  chan response
	revision atomic.Uint64
	next     uint64
}

type Joined struct {
	Session guestshare.Invitation `json:"session"`
	Resume  string                `json:"resume"`
}

// Connect uses the same relay and board protocol as a static browser guest.
func Connect(ctx context.Context, endpoint, room, relayToken, token string, resume bool) (*Client, Joined, error) {
	var joined Joined
	if !secureURL(endpoint) || !roomID.MatchString(room) || !relayKey.MatchString(relayToken) {
		return nil, joined, errors.New("invalid relay invitation")
	}
	relay := &Relay{url: strings.TrimRight(endpoint, "/"), client: &http.Client{
		Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	data, err := relay.request(ctx, http.MethodGet, room, "ice", relayToken, nil)
	if err != nil {
		return nil, joined, err
	}
	var config struct {
		Servers []webrtc.ICEServer `json:"iceServers"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, joined, err
	}
	var settings webrtc.SettingEngine
	settings.SetIncludeLoopbackCandidate(true)
	conn, err := webrtc.NewAPI(webrtc.WithSettingEngine(settings)).NewPeerConnection(webrtc.Configuration{ICEServers: config.Servers})
	if err != nil {
		return nil, joined, err
	}
	client := &Client{conn: conn, done: make(chan struct{}), send: make(chan struct{}, 1), replies: make(chan response, 4)}
	success := false
	defer func() {
		if !success {
			client.Close()
		}
	}()
	proto := channelProto
	channel, err := conn.CreateDataChannel(channelName, &webrtc.DataChannelInit{Protocol: &proto})
	if err != nil {
		return nil, joined, err
	}
	client.channel = channel
	opened := make(chan struct{})
	channel.OnOpen(func() { close(opened) })
	channel.OnClose(func() { go client.Close() })
	conn.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			go client.Close()
		}
	})
	var incoming bytes.Buffer
	channel.OnMessage(func(message webrtc.DataChannelMessage) {
		var reply response
		complete, err := readFrame(&incoming, message.Data, maxMessage, &reply)
		if err != nil || message.IsString {
			go client.Close()
			return
		}
		if !complete {
			return
		}
		if reply.Revision != nil {
			client.revision.Store(*reply.Revision)
			return
		}
		select {
		case client.replies <- reply:
		default:
			go client.Close()
		}
	})

	offer, err := conn.CreateOffer(nil)
	if err != nil {
		return nil, joined, err
	}
	gathered := webrtc.GatheringCompletePromise(conn)
	if err := conn.SetLocalDescription(offer); err != nil {
		return nil, joined, err
	}
	select {
	case <-gathered:
	case <-ctx.Done():
		return nil, joined, ctx.Err()
	}
	attempt := rand.Text()
	if _, err := relay.request(ctx, http.MethodPost, room, "offer", relayToken, struct {
		webrtc.SessionDescription
		Attempt string `json:"attempt"`
	}{*conn.LocalDescription(), attempt}); err != nil {
		return nil, joined, err
	}
	answer, err := awaitAnswer(ctx, relay, room, relayToken, attempt)
	if err != nil {
		return nil, joined, err
	}
	if err := conn.SetRemoteDescription(answer); err != nil {
		return nil, joined, err
	}
	select {
	case <-opened:
	case <-client.done:
		return nil, joined, ErrClosed
	case <-ctx.Done():
		return nil, joined, ctx.Err()
	}
	op := "join"
	if resume {
		op = "resume"
	}
	request, _ := json.Marshal(map[string]string{"token": token, "mode": "own-ai"})
	content, status, err := client.Request(ctx, op, request)
	if err != nil {
		return nil, joined, err
	}
	if status != http.StatusCreated || json.Unmarshal(content, &joined) != nil || joined.Resume == "" {
		return nil, joined, ErrSessionEnded
	}
	success = true
	return client, joined, nil
}

func awaitAnswer(ctx context.Context, relay *Relay, room, token, attempt string) (answer webrtc.SessionDescription, err error) {
	tick := time.NewTicker(650 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return answer, ctx.Err()
		case <-tick.C:
		}
		data, err := relay.request(ctx, http.MethodGet, room, "answer?attempt="+url.QueryEscape(attempt), token, nil)
		if err != nil {
			return answer, err
		}
		if len(data) != 0 {
			err := json.Unmarshal(data, &answer)
			return answer, err
		}
	}
}

func (client *Client) Revision() uint64      { return client.revision.Load() }
func (client *Client) Done() <-chan struct{} { return client.done }

func (client *Client) Close() {
	client.once.Do(func() { close(client.done) })
	client.conn.Close()
}

func (client *Client) Request(ctx context.Context, operation string, data json.RawMessage) (json.RawMessage, int, error) {
	select {
	case client.send <- struct{}{}:
		defer func() { <-client.send }()
	case <-client.done:
		return nil, 0, ErrClosed
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	}
	client.next++
	packet, err := json.Marshal(request{ID: client.next, Op: operation, Data: data})
	if err != nil {
		return nil, 0, err
	}
	if err := sendFrames(ctx, client.channel, client.done, packet); err != nil {
		client.Close()
		return nil, 0, err
	}
	for {
		select {
		case reply := <-client.replies:
			if reply.ID == client.next {
				return reply.Data, reply.Status, nil
			}
		case <-client.done:
			// A reply may have arrived immediately before the peer closed.
			select {
			case reply := <-client.replies:
				if reply.ID == client.next {
					return reply.Data, reply.Status, nil
				}
			default:
			}
			return nil, 0, ErrClosed
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		}
	}
}

func readFrame(body *bytes.Buffer, frame []byte, limit int, out any) (bool, error) {
	if len(frame) < 2 || len(frame) > chunkSize+1 || frame[0] > 1 || body.Len()+len(frame)-1 > limit {
		return false, errors.New("invalid peer frame")
	}
	body.Write(frame[1:])
	if frame[0] == 0 {
		return false, nil
	}
	err := json.Unmarshal(body.Bytes(), out)
	if body.Cap() > maxControlMessage {
		*body = bytes.Buffer{}
	} else {
		body.Reset()
	}
	return true, err
}

func sendFrames(ctx context.Context, dc *webrtc.DataChannel, done <-chan struct{}, data []byte) error {
	if len(data) > maxMessage {
		return errors.New("peer message exceeds size limit")
	}
	for len(data) != 0 {
		for dc.BufferedAmount() > 256<<10 {
			timer := time.NewTimer(10 * time.Millisecond)
			select {
			case <-done:
				timer.Stop()
				return io.ErrClosedPipe
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		n := min(chunkSize, len(data))
		frame := make([]byte, n+1)
		copy(frame[1:], data[:n])
		data = data[n:]
		if len(data) == 0 {
			frame[0] = 1
		}
		if err := dc.Send(frame); err != nil {
			return err
		}
	}
	return nil
}
