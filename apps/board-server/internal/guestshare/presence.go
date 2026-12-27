package guestshare

import (
	"math"
	"net/http"
	"regexp"
	"time"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
)

const (
	presenceLifetime = 2500 * time.Millisecond
	laserLifetime    = 1300 * time.Millisecond
	presenceInterval = 90 * time.Millisecond
	maxOwnerPointers = 8
)

var pointerID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

type presencePoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

func (point presencePoint) valid() bool {
	return math.Abs(point.X) <= 1e7 && math.Abs(point.Y) <= 1e7
}

type presenceStroke struct {
	Points  []presencePoint `json:"points"`
	Opacity float64         `json:"opacity"`
}

type presenceInput struct {
	Tab    string          `json:"tab,omitempty"`
	Cursor *presencePoint  `json:"cursor,omitempty"`
	Stroke *presenceStroke `json:"stroke,omitempty"`
}

func (input presenceInput) valid() bool {
	if input.Cursor != nil && !input.Cursor.valid() {
		return false
	}
	if input.Stroke == nil {
		return true
	}
	stroke := input.Stroke
	if len(stroke.Points) == 0 || len(stroke.Points) > 80 || stroke.Opacity < 0 || stroke.Opacity > 1 {
		return false
	}
	for _, point := range stroke.Points {
		if !point.valid() {
			return false
		}
	}
	return true
}

type pointerState struct {
	ID      string          `json:"id"`
	Role    string          `json:"role"`
	Cursor  *presencePoint  `json:"cursor,omitempty"`
	Stroke  *presenceStroke `json:"stroke,omitempty"`
	updated time.Time
}

func (share *Share) presence(owner bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input presenceInput
		if !readLimited(w, r, &input, 8192) {
			return
		}
		if !input.valid() || (owner && !pointerID.MatchString(input.Tab)) || (!owner && input.Tab != "") {
			http.Error(w, "invalid pointer", http.StatusBadRequest)
			return
		}
		share.mu.Lock()

		id, role := input.Tab, "owner"
		if owner {
			if r.Header.Get(board.EpochHeader) != share.board.Epoch() {
				share.mu.Unlock()
				http.Error(w, "board was replaced", http.StatusPreconditionFailed)
				return
			}
		} else {
			active, _ := share.authorizeLocked(r)
			if active == nil {
				share.mu.Unlock()
				http.Error(w, "guest session required", http.StatusUnauthorized)
				return
			}
			id, role = active.grant.info.ID, active.grant.info.Role
		}
		now := time.Now()
		share.purgeLocked()
		active := len(share.invites) > 0
		others := make([]pointerState, 0, len(share.pointers))
		if !active {
			clear(share.pointers)
		} else {
			ownerCount := 0
			for key, peer := range share.pointers {
				age := now.Sub(peer.updated)
				if age >= presenceLifetime {
					delete(share.pointers, key)
					continue
				}
				if peer.Role == "owner" {
					ownerCount++
				}
				if key == id {
					if age < presenceInterval {
						share.mu.Unlock()
						w.WriteHeader(http.StatusTooManyRequests)
						return
					}
					continue
				}
				if age >= laserLifetime {
					peer.Stroke = nil
				}
				if peer.Cursor != nil || peer.Stroke != nil {
					others = append(others, peer)
				}
			}
			if _, exists := share.pointers[id]; exists || !owner || ownerCount < maxOwnerPointers {
				share.pointers[id] = pointerState{ID: id, Role: role, Cursor: input.Cursor, Stroke: input.Stroke, updated: now}
			}
		}
		share.mu.Unlock()
		respond(w, http.StatusOK, struct {
			Active bool           `json:"active"`
			Peers  []pointerState `json:"peers"`
		}{active, others})
	}
}
