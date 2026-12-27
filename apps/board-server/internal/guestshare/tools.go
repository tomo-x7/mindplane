package guestshare

import (
	"errors"
	"net/http"
	"time"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/agent"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
)

type ToolRequest struct {
	Action string             `json:"action"`
	Query  string             `json:"query,omitempty"`
	Limit  int                `json:"limit,omitempty"`
	Offset int                `json:"offset,omitempty"`
	ID     string             `json:"id,omitempty"`
	Points []agent.BoardPoint `json:"points,omitempty"`
	Edit   *board.ToolEdit    `json:"edit,omitempty"`
}

func (share *Share) tools(w http.ResponseWriter, r *http.Request) {
	var in ToolRequest
	if !readLimited(w, r, &in, 160<<10) {
		return
	}
	share.mu.Lock()
	defer share.mu.Unlock()
	active, _ := share.authorizeLocked(r)
	if active == nil {
		http.Error(w, "guest session required", http.StatusUnauthorized)
		return
	}
	info := active.grant.info
	if !info.AllowAI {
		http.Error(w, "invitation does not include guest AI", http.StatusForbidden)
		return
	}
	actor := board.GuestActor{ID: info.ID, Discussion: info.ShareDiscussion}
	switch in.Action {
	case "search":
		respond(w, http.StatusOK, share.board.GuestSearch(actor, in.Query, in.Limit))
	case "get":
		object, err := share.board.GuestInspect(actor, in.ID)
		if err != nil {
			http.Error(w, "board item unavailable", http.StatusNotFound)
			return
		}
		respond(w, http.StatusOK, object)
	case "attachment":
		result, err := share.board.ReadAttachment(in.ID, in.Offset, in.Limit)
		if err != nil {
			http.Error(w, "attachment unavailable", http.StatusNotFound)
			return
		}
		respond(w, http.StatusOK, result)
	case "point":
		if !validAIPointer(in.Points) {
			http.Error(w, "invalid AI pointer", http.StatusBadRequest)
			return
		}
		last := share.aiPointers["guest-ai:"+info.ID]
		if time.Since(last.updated) < 200*time.Millisecond {
			http.Error(w, "wait before sending another laser stroke", http.StatusTooManyRequests)
			return
		}
		share.setAIPointerLocked(info.ID, "guest-ai", in.Points)
		respond(w, http.StatusOK, map[string]bool{"visible": true})
	case "edit":
		if in.Edit == nil {
			http.Error(w, "edit is required", http.StatusBadRequest)
			return
		}
		change, err := share.board.ApplyGuestTool(*in.Edit)
		switch {
		case errors.Is(err, board.ErrRevisionConflict):
			http.Error(w, "board revision changed; read the board again", http.StatusConflict)
		case errors.Is(err, board.ErrChatReadOnly):
			http.Error(w, "shared memory is read-only", http.StatusForbidden)
		case err != nil:
			http.Error(w, "host did not apply the board edit", http.StatusBadRequest)
		default:
			respond(w, http.StatusOK, change)
		}
	default:
		http.Error(w, "unknown board tool", http.StatusBadRequest)
	}
}
