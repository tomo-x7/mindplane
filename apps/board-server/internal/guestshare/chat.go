package guestshare

import (
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
)

var (
	chatID = regexp.MustCompile(`^chat:[A-Za-z0-9_-]{8,100}$`)
	turnID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)
)

type ChatRequest struct {
	Action          string                `json:"action"`
	Chat            string                `json:"chat"`
	Turn            string                `json:"turn,omitempty"`
	Message         string                `json:"message,omitempty"`
	Title           string                `json:"title,omitempty"`
	AutoTitle       bool                  `json:"autoTitle,omitempty"`
	Source          string                `json:"source,omitempty"`
	Text            string                `json:"text,omitempty"`
	Status          string                `json:"status,omitempty"`
	X               float64               `json:"x,omitempty"`
	Y               float64               `json:"y,omitempty"`
	Targets         []board.ContextTarget `json:"targets,omitempty"`
	RemoveReference string                `json:"removeReference,omitempty"`
}

type ChatResult struct {
	board.ChatState
	Prompt   string `json:"prompt,omitempty"`
	Added    bool   `json:"added,omitempty"`
	Revision uint64 `json:"revision,omitempty"`
}

func (share *Share) chat(w http.ResponseWriter, r *http.Request) {
	var request ChatRequest
	if !readLimited(w, r, &request, 800<<10) {
		return
	}
	if request.Chat == "" || len(request.Chat) > 128 || (request.Action == "create" && !chatID.MatchString(request.Chat)) {
		http.Error(w, "invalid chat ID", http.StatusBadRequest)
		return
	}
	share.mu.Lock()
	active, _ := share.authorizeLocked(r)
	if active == nil {
		share.mu.Unlock()
		http.Error(w, "guest session required", http.StatusUnauthorized)
		return
	}
	info := active.grant.info
	if !info.AllowAI && (request.Action != "read" || !info.ShareDiscussion) {
		share.mu.Unlock()
		http.Error(w, "invitation does not include guest AI", http.StatusForbidden)
		return
	}
	actor := board.GuestActor{ID: info.ID, Discussion: info.ShareDiscussion}
	result, err := share.applyChat(actor, request)
	share.mu.Unlock()
	if err != nil {
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, board.ErrChatNotFound), errors.Is(err, board.ErrTurnNotFound):
			status = http.StatusNotFound
		case errors.Is(err, board.ErrChatReadOnly):
			status = http.StatusForbidden
		case errors.Is(err, board.ErrTurnActive), errors.Is(err, board.ErrRevisionConflict):
			status = http.StatusConflict
		case errors.Is(err, board.ErrBoardTooLarge):
			status = http.StatusRequestEntityTooLarge
		case errors.Is(err, board.ErrGuestChat):
			status = http.StatusBadRequest
		}
		http.Error(w, http.StatusText(status), status)
		return
	}
	if request.Action == "begin" || request.Action == "finish" || request.Action == "steer" {
		share.chatUpdates(request.Chat)
	}
	respond(w, http.StatusOK, result)
}

func (share *Share) applyChat(actor board.GuestActor, request ChatRequest) (result ChatResult, err error) {
	switch request.Action {
	case "create":
		result.ChatState, err = share.board.CreateGuestChat(actor, request.Chat, strings.TrimSpace(request.Title), request.Source, request.AutoTitle, request.Targets)
	case "delete":
		result.Revision, err = share.board.DeleteGuestChat(actor, request.Chat)
	case "read":
		result.ChatState, err = share.board.GuestChat(actor, request.Chat)
	case "place":
		err = share.board.PlaceGuestChat(actor, request.Chat, request.X, request.Y)
	case "context":
		result.ChatState, err = share.board.ChangeGuestContext(actor, request.Chat, request.Targets, request.RemoveReference)
	case "begin":
		request.Text = strings.TrimSpace(request.Text)
		if !turnID.MatchString(request.Turn) || request.Text == "" || len(request.Text) > 32<<10 {
			return result, board.ErrGuestChat
		}
		result.Prompt, result.Added, err = share.board.BeginGuestTurn(actor, request.Chat, request.Turn, request.Text)
	case "finish":
		switch request.Status {
		case board.TurnCanceled, board.TurnComplete, board.TurnFailed:
		default:
			return result, board.ErrGuestChat
		}
		if !turnID.MatchString(request.Turn) || len(request.Text) > board.MaxMessageBytes {
			return result, board.ErrGuestChat
		}
		err = share.board.FinishGuestTurn(actor, request.Chat, request.Turn, request.Status, request.Text)
	case "steer":
		request.Text = strings.TrimSpace(request.Text)
		if !turnID.MatchString(request.Turn) || !turnID.MatchString(request.Message) ||
			request.Text == "" || len(request.Text) > 32<<10 {
			return result, board.ErrGuestChat
		}
		err = share.board.SaveGuestSteer(actor, request.Chat, request.Turn, request.Message, request.Text)
	default:
		err = board.ErrGuestChat
	}
	return result, err
}
