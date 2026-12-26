package chatrun

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/agent"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
)

const (
	maxActive = 4
	maxRun    = 5 * time.Minute
)

var (
	errBusy          = errors.New("chat already has an active turn")
	errCapacity      = errors.New("maximum simultaneous turns reached")
	errStopping      = errors.New("chat service is stopping")
	errResponseLimit = errors.New("provider response exceeds transcript limit")
)

type liveTurn struct {
	id       string
	cancel   context.CancelFunc
	partial  strings.Builder
	lastSent time.Time
	approval *pendingApproval
}

type pendingApproval struct {
	ID string `json:"id"`
	agent.Permission
	reply chan string
}

type turnState struct {
	board.Turn
	Partial  string           `json:"partial,omitempty"`
	Problem  string           `json:"problem,omitempty"`
	Approval *pendingApproval `json:"approval,omitempty"`
}

type chatState struct {
	Messages []board.Message `json:"messages"`
	Turn     *turnState      `json:"turn"`
	Sequence uint64          `json:"sequence"`
}

type Transcript interface {
	Chat(string) (board.ChatState, error)
	BeginTurn(chatID, turnID, text string, run bool) (string, bool, error)
	FinishTurn(chatID, turnID, status, text string) error
}

// Service owns work that continues independently of the browser request.
type Service struct {
	board    Transcript
	provider agent.Provider
	grant    func() (agent.MCPConnection, func(), error)

	mu       sync.Mutex
	running  map[string]*liveTurn
	failed   map[string]turnState
	watchers map[chan string]struct{}
	sequence uint64
	recent   []RunEvent
	done     chan struct{}
	tasks    sync.WaitGroup
}

func New(store Transcript, provider agent.Provider, grant func() (agent.MCPConnection, func(), error)) *Service {
	return &Service{
		board: store, provider: provider, grant: grant, running: make(map[string]*liveTurn),
		failed: make(map[string]turnState), watchers: make(map[chan string]struct{}), done: make(chan struct{}),
	}
}

func (service *Service) Provider() agent.Provider {
	service.mu.Lock()
	defer service.mu.Unlock()
	return service.provider
}

func (service *Service) Notify(id string) {
	service.mu.Lock()
	defer service.mu.Unlock()
	service.publishLocked(id)
}

func (service *Service) SetProvider(provider agent.Provider) {
	service.mu.Lock()
	defer service.mu.Unlock()
	service.provider = provider
}

func (service *Service) state(id string) (chatState, error) {
	service.mu.Lock()
	defer service.mu.Unlock()
	return service.stateLocked(id)
}

func (service *Service) stateLocked(id string) (chatState, error) {
	saved, err := service.board.Chat(id)
	if err != nil {
		return chatState{}, err
	}
	state := chatState{Messages: saved.Messages, Sequence: service.sequence}
	switch {
	case saved.Turn == nil:
	case service.running[id] != nil:
		state.Turn = &turnState{Turn: *saved.Turn, Partial: service.running[id].partial.String(), Approval: service.running[id].approval}
	case service.failed[id].ID == saved.Turn.ID:
		failed := service.failed[id]
		state.Turn = &failed
	case saved.Turn.Status == board.TurnRunning:
		state.Turn = &turnState{Turn: board.Turn{ID: saved.Turn.ID, Status: "interrupted"}, Problem: "server_restarted"}
	default:
		state.Turn = &turnState{Turn: *saved.Turn}
	}
	return state, nil
}

func (service *Service) submit(chatID, turnID, text string) (chatState, error) {
	service.mu.Lock()
	defer service.mu.Unlock()

	select {
	case <-service.done:
		return chatState{}, errStopping
	default:
	}
	if active := service.running[chatID]; active != nil {
		if active.id == turnID {
			return service.stateLocked(chatID)
		}
		return chatState{}, errBusy
	}
	provider := service.provider
	run := provider != nil
	if run && len(service.running) >= maxActive {
		return chatState{}, errCapacity
	}
	prompt, added, err := service.board.BeginTurn(chatID, turnID, text, run)
	if err != nil {
		return chatState{}, err
	}
	if !added {
		return service.stateLocked(chatID)
	}
	delete(service.failed, chatID)
	if run {
		ctx, cancel := context.WithTimeout(context.Background(), maxRun)
		entry := &liveTurn{id: turnID, cancel: cancel}
		service.running[chatID] = entry
		service.recordLocked(provider.Name(), "started", "")
		service.tasks.Go(func() { service.run(ctx, chatID, entry, prompt, provider) })
	}
	service.publishLocked(chatID)
	return service.stateLocked(chatID)
}

func (service *Service) run(ctx context.Context, chatID string, entry *liveTurn, prompt string, provider agent.Provider) {
	defer entry.cancel()
	var tools *agent.MCPConnection
	if service.grant != nil {
		connection, revoke, err := service.grant()
		if err != nil {
			service.mu.Lock()
			log.Printf("AI board tools: %v", err)
			service.board.FinishTurn(chatID, entry.id, board.TurnFailed, "")
			delete(service.running, chatID)
			service.recordLocked(provider.Name(), board.TurnFailed, "board_tools")
			service.publishLocked(chatID)
			service.mu.Unlock()
			return
		}
		tools = &connection
		defer revoke()
	}
	runContext := agent.WithApproval(ctx, func(wait context.Context, permission agent.Permission) string {
		return service.requestApproval(wait, chatID, entry, permission)
	})
	err := provider.Run(runContext, prompt, tools, func(text string) error {
		service.mu.Lock()
		defer service.mu.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(text) > board.MaxMessageBytes-entry.partial.Len() {
			return errResponseLimit
		}
		entry.partial.WriteString(text)
		if time.Since(entry.lastSent) >= 90*time.Millisecond {
			entry.lastSent = time.Now()
			service.publishLocked(chatID)
		}
		return nil
	})

	service.mu.Lock()
	defer service.mu.Unlock()

	status := board.TurnComplete
	switch {
	case errors.Is(ctx.Err(), context.Canceled), errors.Is(err, context.Canceled):
		status = board.TurnCanceled
	case err != nil, ctx.Err() != nil, strings.TrimSpace(entry.partial.String()) == "":
		status = board.TurnFailed
		if err != nil {
			log.Printf("AI turn failed: %v", err)
		}
	}

	answer := entry.partial.String()
	if errors.Is(err, agent.ErrAuth) {
		service.failed[chatID] = turnState{Turn: board.Turn{ID: entry.id, Status: board.TurnFailed}, Problem: "login_required"}
	}
	if err := service.board.FinishTurn(chatID, entry.id, status, answer); err != nil {
		log.Printf("save AI result: %v", err)
		if errors.Is(err, board.ErrBoardTooLarge) {
			// The previous board was already close to its storage limit.
			if err := service.board.FinishTurn(chatID, entry.id, board.TurnFailed, ""); err != nil {
				log.Printf("save AI turn status: %v", err)
			}
		}
		service.failed[chatID] = turnState{
			Turn: board.Turn{ID: entry.id, Status: board.TurnFailed}, Partial: answer, Problem: "save_failed",
		}
	}
	delete(service.running, chatID)
	if failure, ok := service.failed[chatID]; ok {
		service.recordLocked(provider.Name(), board.TurnFailed, failure.Problem)
	} else {
		service.recordLocked(provider.Name(), status, "")
	}
	service.publishLocked(chatID)
}

func (service *Service) cancel(chatID, turnID string) error {
	service.mu.Lock()
	defer service.mu.Unlock()
	if active := service.running[chatID]; active != nil && active.id == turnID {
		active.cancel()
		return nil
	}
	return board.ErrTurnNotFound
}

func (service *Service) subscribe() (chan string, func()) {
	service.mu.Lock()
	defer service.mu.Unlock()
	updates := make(chan string, 16)
	service.watchers[updates] = struct{}{}
	return updates, func() {
		service.mu.Lock()
		defer service.mu.Unlock()
		delete(service.watchers, updates)
	}
}

func (service *Service) publishLocked(id string) {
	service.sequence++
	for watcher := range service.watchers {
		select {
		case watcher <- id:
		default:
			// Force a stalled client to reconnect and reload the latest state.
			delete(service.watchers, watcher)
			close(watcher)
		}
	}
}

func (service *Service) Stop(ctx context.Context) {
	service.mu.Lock()
	select {
	case <-service.done:
	default:
		close(service.done)
	}
	for _, turn := range service.running {
		turn.cancel()
	}
	service.mu.Unlock()

	finished := make(chan struct{})
	go func() {
		service.tasks.Wait()
		close(finished)
	}()
	select {
	case <-finished:
	case <-ctx.Done():
	}
}

func (service *Service) requestApproval(ctx context.Context, chatID string, entry *liveTurn, request agent.Permission) string {
	pending := &pendingApproval{ID: rand.Text(), Permission: request, reply: make(chan string, 1)}
	service.mu.Lock()
	entry.approval = pending
	service.publishLocked(chatID)
	service.mu.Unlock()
	var selection string
	select {
	case selection = <-pending.reply:
	case <-ctx.Done():
	}
	service.mu.Lock()
	if entry.approval == pending {
		entry.approval = nil
		service.publishLocked(chatID)
	}
	service.mu.Unlock()
	return selection
}

func (service *Service) approve(chatID, turnID, requestID, optionID string) bool {
	service.mu.Lock()
	defer service.mu.Unlock()
	entry := service.running[chatID]
	if entry == nil || entry.id != turnID || entry.approval == nil || entry.approval.ID != requestID {
		return false
	}
	pending := entry.approval
	for _, option := range pending.Options {
		if option.ID == optionID {
			entry.approval = nil
			pending.reply <- optionID
			service.publishLocked(chatID)
			return true
		}
	}
	return false
}
