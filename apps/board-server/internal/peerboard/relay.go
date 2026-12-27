package peerboard

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/guestshare"
)

// Relay uses the optional signaling service to exchange only offers and
// answers. All board data and board authorization stay on the peer channel.
type Relay struct {
	hub    *Hub
	url    string
	web    string
	secret string
	client *http.Client
}

func NewRelay(hub *Hub, endpoint, guestWeb, secret string) (*Relay, error) {
	if !secureURL(endpoint) || !secureURL(guestWeb) || len(secret) < 24 || len(secret) > 256 {
		return nil, errors.New("signaling requires HTTPS signaling and guest UI URLs and MINDPLANE_SIGNAL_CREATE_TOKEN")
	}
	return &Relay{
		hub: hub, url: strings.TrimRight(endpoint, "/"), web: guestWeb, secret: secret,
		client: &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("signaling redirects are disabled")
		}},
	}, nil
}

func secureURL(address string) bool {
	parsed, err := url.Parse(address)
	if err != nil || parsed.User != nil || parsed.Hostname() == "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	// Allow loopback HTTP for the all-local integration test.
	ip := net.ParseIP(parsed.Hostname())
	return parsed.Scheme == "https" || (parsed.Scheme == "http" && (parsed.Hostname() == "localhost" || ip != nil && ip.IsLoopback()))
}

func (relay *Relay) Invite(ctx context.Context, room string) (guestshare.RelayInvitation, func(), error) {
	hostToken, joinToken := rand.Text()+rand.Text(), rand.Text()+rand.Text()
	ice := relay.hub.iceServers()
	params := map[string]any{"hostToken": hostToken, "joinToken": joinToken, "iceServers": ice}
	if _, err := relay.request(ctx, http.MethodPost, room, "", relay.secret, params); err != nil {
		return guestshare.RelayInvitation{}, nil, err
	}
	life, cancel := context.WithTimeout(context.Background(), 135*time.Minute)
	go relay.answer(life, room, hostToken, ice)
	cleanup := func() {
		cancel()
		ctx, stop := context.WithTimeout(context.Background(), 4*time.Second)
		defer stop()
		relay.request(ctx, http.MethodDelete, room, "", hostToken, nil)
	}
	return guestshare.RelayInvitation{URL: relay.url, GuestWeb: relay.web, Room: room, Token: joinToken}, cleanup, nil
}

func (relay *Relay) answer(ctx context.Context, room, token string, ice []webrtc.ICEServer) {
	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()
	var latest string
	initialDeadline := time.Now().Add(15 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-relay.hub.done:
			return
		case <-ticker.C:
		}
		if latest == "" && time.Now().After(initialDeadline) {
			return
		}
		data, err := relay.request(ctx, http.MethodGet, room, "offer?after="+url.QueryEscape(latest), token, nil)
		if err != nil || len(data) == 0 {
			continue
		}
		var offer struct {
			webrtc.SessionDescription
			Attempt string `json:"attempt"`
		}
		if json.Unmarshal(data, &offer) != nil || offer.Type != webrtc.SDPTypeOffer || offer.SDP == "" || offer.Attempt == "" {
			continue
		}
		latest = offer.Attempt
		ticker.Reset(4 * time.Second)
		negotiation, cancel := context.WithTimeout(ctx, 8*time.Second)
		answer, err := relay.hub.accept(negotiation, guestshare.PeerGuest{}, room, offer.SessionDescription, ice)
		cancel()
		if err != nil {
			log.Printf("Peer signaling negotiation: %v", err)
			continue
		}
		reply := struct {
			*webrtc.SessionDescription
			Attempt string `json:"attempt"`
		}{answer, offer.Attempt}
		if _, err := relay.request(ctx, http.MethodPost, room, "answer", token, reply); err != nil {
			log.Printf("Publish peer answer: %v", err)
		}
	}
}

func (relay *Relay) request(ctx context.Context, method, room, action, secret string, data any) ([]byte, error) {
	endpoint := relay.url + "/rooms/" + url.PathEscape(room)
	if action != "" {
		endpoint += "/" + action
	}
	var body io.Reader
	if data != nil {
		encoded, err := json.Marshal(data)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := relay.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return nil, ErrSessionEnded
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil, fmt.Errorf("signaling returned HTTP %d", res.StatusCode)
	}
	content, err := io.ReadAll(io.LimitReader(res.Body, (72<<10)+1))
	if len(content) > 72<<10 {
		return nil, errors.New("signaling response exceeds size limit")
	}
	return content, err
}
