package chatrun

import (
	"context"
	"errors"
	"slices"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/agent"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
)

var (
	errSteerUnavailable = errors.New("steering is not available for this turn")
	errSteerSave        = errors.New("accepted steering could not be saved to the board")
)

type steeringTranscript interface {
	SaveSteer(chatID, turnID, messageID, text string) error
}

type steeringSubmission struct {
	id, text string
	done     chan struct{}
	err      error
}

func (service *Service) bindSteering(chatID string, entry *liveTurn, pipe chan<- agent.SteeringRequest) {
	if _, ok := service.board.(steeringTranscript); !ok {
		return
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	entry.steering = pipe
	service.publishLocked(chatID)
	if pipe == nil && entry.pendingSteer != nil {
		entry.pendingSteer.err = agent.ErrSteerRejected
		close(entry.pendingSteer.done)
		entry.pendingSteer = nil
	}
}

func (service *Service) steer(ctx context.Context, chatID, turnID, id, text, epoch string) (chatState, error) {
	service.mu.Lock()
	pending, state, err := service.startSteerLocked(chatID, turnID, id, text, epoch)
	service.mu.Unlock()
	if pending == nil {
		return state, err
	}
	select {
	case <-ctx.Done():
		return chatState{}, ctx.Err()
	case <-pending.done:
		if pending.err != nil {
			return chatState{}, pending.err
		}
		return service.state(chatID)
	}
}

func (service *Service) startSteerLocked(chatID, turnID, id, text, epoch string) (*steeringSubmission, chatState, error) {
	if store, ok := service.board.(interface{ Epoch() string }); ok && store.Epoch() != epoch {
		return nil, chatState{}, board.ErrBoardReplaced
	}
	state, err := service.stateLocked(chatID)
	if err != nil {
		return nil, chatState{}, err
	}
	if index := slices.IndexFunc(state.Messages, func(msg board.Message) bool { return msg.ID == id }); index >= 0 {
		if msg := state.Messages[index]; msg.Role == "user" && msg.Text == text {
			return nil, state, nil
		}
		return nil, chatState{}, errSteerUnavailable
	}
	if slices.ContainsFunc(state.Queued, func(entry queuedTurn) bool { return entry.ID == id }) {
		return nil, chatState{}, errSteerUnavailable
	}
	active := service.running[chatID]
	if active == nil || active.id != turnID || active.steering == nil {
		return nil, chatState{}, errSteerUnavailable
	}
	if existing := active.steerRequests[id]; existing != nil {
		if existing.text != text {
			return nil, chatState{}, errSteerUnavailable
		}
		return existing, chatState{}, nil
	}
	if active.pendingSteer != nil {
		return nil, chatState{}, errSteerUnavailable
	}
	if len(active.steerRequests) >= 16 {
		return nil, chatState{}, errCapacity
	}

	request := &steeringSubmission{id: id, text: text, done: make(chan struct{})}
	if active.steerRequests == nil {
		active.steerRequests = make(map[string]*steeringSubmission)
	}
	active.steerRequests[id] = request
	active.pendingSteer = request
	active.steering <- agent.SteeringRequest{Text: text, Complete: func(err error) {
		service.mu.Lock()
		defer service.mu.Unlock()
		if err == nil {
			store := service.board.(steeringTranscript)
			if saveErr := store.SaveSteer(chatID, turnID, request.id, request.text); saveErr != nil {
				err = errors.Join(errSteerSave, saveErr)
			}
		}
		request.err = err
		close(request.done)
		if errors.Is(err, agent.ErrSteerRejected) {
			// An input raced a completed turn or the provider rejected a
			// protocol it advertised. The queue remains available.
			active.steering = nil
		}
		active.pendingSteer = nil
		service.publishLocked(chatID)
	}}
	return request, chatState{}, nil
}
