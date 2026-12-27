package chatrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/agent"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
)

var submissionID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)

func (service *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ai", service.info)
	mux.HandleFunc("GET /api/chats/{chat}", service.read)
	mux.HandleFunc("DELETE /api/chats/{chat}", service.remove)
	mux.HandleFunc("POST /api/chats/{chat}/turns", service.start)
	mux.HandleFunc("POST /api/chats/{chat}/queue/resume", service.resume)
	mux.HandleFunc("DELETE /api/chats/{chat}/turns/{turn}", service.stop)
	mux.HandleFunc("POST /api/chats/{chat}/turns/{turn}/approval", service.approval)
	mux.HandleFunc("POST /api/chats/{chat}/turns/{turn}/steer", service.steerTurn)
	mux.HandleFunc("GET /api/chat-events", service.events)
}

func (service *Service) info(w http.ResponseWriter, r *http.Request) {
	info := struct {
		Enabled    bool   `json:"enabled"`
		Name       string `json:"name,omitempty"`
		Cancel     bool   `json:"cancel"`
		BoardTools bool   `json:"boardTools"`
		BoardEdits bool   `json:"boardEdits"`
	}{}
	service.mu.Lock()
	provider := service.provider
	service.mu.Unlock()
	if provider != nil {
		info.Enabled, info.Name, info.Cancel = true, provider.Name(), true
	}
	if service.tools != nil {
		info.BoardTools, info.BoardEdits = true, service.tools.Writable
	}
	writeJSON(w, http.StatusOK, info)
}

func (service *Service) read(w http.ResponseWriter, r *http.Request) {
	state, err := service.state(r.PathValue("chat"))
	if err != nil {
		chatError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (service *Service) remove(w http.ResponseWriter, r *http.Request) {
	store, ok := service.board.(interface {
		DeleteChat(string, string) (uint64, error)
	})
	if !ok {
		http.Error(w, "chat deletion is unavailable", http.StatusMethodNotAllowed)
		return
	}
	id := r.PathValue("chat")
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.running[id] != nil || len(service.queues[id]) > 0 {
		chatError(w, errBusy)
		return
	}
	revision, err := store.DeleteChat(id, r.Header.Get(board.EpochHeader))
	if err != nil {
		chatError(w, err)
		return
	}
	delete(service.failed, id)
	if _, ok := service.native.saved[id]; ok {
		delete(service.native.saved, id)
		service.native.write()
	}
	writeJSON(w, http.StatusOK, struct {
		Revision uint64 `json:"revision"`
	}{revision})
}

type userSubmission struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

func readSubmission(w http.ResponseWriter, r *http.Request) (userSubmission, bool) {
	var submission userSubmission
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return submission, false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&submission); err != nil {
		var size *http.MaxBytesError
		if errors.As(err, &size) {
			http.Error(w, "message exceeds size limit", http.StatusRequestEntityTooLarge)
			return submission, false
		}
		http.Error(w, "invalid chat submission", http.StatusBadRequest)
		return submission, false
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		http.Error(w, "expected one chat submission", http.StatusBadRequest)
		return submission, false
	}
	submission.Text = strings.TrimSpace(submission.Text)
	if !submissionID.MatchString(submission.ID) || submission.Text == "" || len(submission.Text) > 32<<10 {
		http.Error(w, "invalid submission ID or message length", http.StatusBadRequest)
		return submission, false
	}
	return submission, true
}

func (service *Service) start(w http.ResponseWriter, r *http.Request) {
	submission, ok := readSubmission(w, r)
	if !ok {
		return
	}
	state, err := service.submit(r.PathValue("chat"), submission.ID, submission.Text, r.Header.Get(board.EpochHeader))
	if err != nil {
		chatError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, state)
}

func (service *Service) steerTurn(w http.ResponseWriter, r *http.Request) {
	submission, ok := readSubmission(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	state, err := service.steer(ctx, r.PathValue("chat"), r.PathValue("turn"),
		submission.ID, submission.Text, r.Header.Get(board.EpochHeader))
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, state)
	case errors.Is(err, errSteerSave):
		http.Error(w, "steering was accepted but could not be saved", http.StatusInsufficientStorage)
	case errors.Is(err, errSteerUnavailable), errors.Is(err, agent.ErrSteerRejected):
		http.Error(w, "steering is unavailable for the active turn", http.StatusConflict)
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		http.Error(w, "steering acknowledgement is pending", http.StatusGatewayTimeout)
	default:
		chatError(w, err)
	}
}

func (service *Service) stop(w http.ResponseWriter, r *http.Request) {
	if err := service.cancel(r.PathValue("chat"), r.PathValue("turn")); err != nil {
		chatError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (service *Service) resume(w http.ResponseWriter, r *http.Request) {
	state, err := service.resumeQueue(r.PathValue("chat"))
	if err != nil {
		chatError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, state)
}

func (service *Service) approval(w http.ResponseWriter, r *http.Request) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	var choice struct {
		ID     string `json:"id"`
		Option string `json:"optionId"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&choice) != nil {
		http.Error(w, "invalid approval choice", http.StatusBadRequest)
		return
	}
	if !service.approve(r.PathValue("chat"), r.PathValue("turn"), choice.ID, choice.Option) {
		http.Error(w, "approval is no longer pending", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (service *Service) events(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	writer := http.NewResponseController(w)
	send := func(data string) error {
		writer.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.WriteString(w, data); err != nil {
			return err
		}
		return writer.Flush()
	}

	changes, unsubscribe := service.subscribe()
	defer unsubscribe()
	if err := send(": connected\n\n"); err != nil {
		return
	}
	ping := time.NewTicker(12 * time.Second)
	defer ping.Stop()
	for {
		select {
		case id, ok := <-changes:
			if !ok {
				return
			}
			data, _ := json.Marshal(id)
			if err := send(fmt.Sprintf("data: %s\n\n", data)); err != nil {
				return
			}
		case <-ping.C:
			if err := send(": keepalive\n\n"); err != nil {
				return
			}
		case <-r.Context().Done():
			return
		case <-service.done:
			return
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

func chatError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, board.ErrChatNotFound), errors.Is(err, board.ErrTurnNotFound):
		http.Error(w, "chat or turn not found", http.StatusNotFound)
	case errors.Is(err, board.ErrChatReadOnly):
		http.Error(w, "chat belongs to another participant", http.StatusForbidden)
	case errors.Is(err, board.ErrBoardReplaced):
		http.Error(w, err.Error(), http.StatusPreconditionFailed)
	case errors.Is(err, errBusy), errors.Is(err, board.ErrTurnActive), errors.Is(err, board.ErrRevisionConflict):
		http.Error(w, "chat already has an active turn", http.StatusConflict)
	case errors.Is(err, errCapacity):
		http.Error(w, "maximum simultaneous turns reached", http.StatusTooManyRequests)
	case errors.Is(err, errQueueFull):
		http.Error(w, "message queue is full", http.StatusTooManyRequests)
	case errors.Is(err, board.ErrBoardTooLarge):
		http.Error(w, "board exceeds size limit", http.StatusRequestEntityTooLarge)
	case errors.Is(err, errStopping):
		http.Error(w, "chat service is stopping", http.StatusServiceUnavailable)
	default:
		http.Error(w, "could not save chat", http.StatusInternalServerError)
	}
}
