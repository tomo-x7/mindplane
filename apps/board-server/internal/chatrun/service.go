package chatrun

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/agent"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
)

const (
	maxActive        = 4
	maxRun           = 5 * time.Minute
	maxQueuedPerChat = 8
	maxQueuedTotal   = 32
)

var (
	errBusy          = errors.New("chat already has an active turn")
	errCapacity      = errors.New("maximum simultaneous turns reached")
	errQueueFull     = errors.New("message queue is full")
	errStopping      = errors.New("chat service is stopping")
	errResponseLimit = errors.New("provider response exceeds transcript limit")
)

type liveTurn struct {
	id            string
	cancel        context.CancelFunc
	partial       strings.Builder
	lastSent      time.Time
	approval      *pendingApproval
	steering      chan<- agent.SteeringRequest
	pendingSteer  *steeringSubmission
	steerRequests map[string]*steeringSubmission
	session       *sessionRun
	drawings      []drawingCue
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
	Steer    bool             `json:"steer,omitempty"`
}

type chatState struct {
	Messages    []board.Message `json:"messages"`
	Turn        *turnState      `json:"turn"`
	Sequence    uint64          `json:"sequence"`
	Queued      []queuedTurn    `json:"queued,omitempty"`
	QueuePaused bool            `json:"queuePaused,omitempty"`
	Narrations  []narration     `json:"narrations,omitempty"`
}

type queuedTurn struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	provider agent.Provider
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
	tools    *BoardTools
	limit    *RunLimit
	native   nativeSessions

	mu         sync.Mutex
	running    map[string]*liveTurn
	failed     map[string]turnState
	queues     map[string][]queuedTurn
	queued     int
	watchers   map[chan string]struct{}
	sequence   uint64
	recent     []RunEvent
	narrations []narration
	done       chan struct{}
	tasks      sync.WaitGroup
}

type RunLimit struct{ slots chan struct{} }

type BoardTools struct {
	Grant    func(observe func([]agent.BoardPoint)) (agent.MCPConnection, func(), error)
	Writable bool
}

func NewRunLimit() *RunLimit { return &RunLimit{slots: make(chan struct{}, maxActive)} }

func (limit *RunLimit) acquire() bool {
	select {
	case limit.slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (limit *RunLimit) release() { <-limit.slots }

func New(store Transcript, provider agent.Provider, tools *BoardTools) *Service {
	return NewWithLimit(store, provider, tools, NewRunLimit())
}

func NewWithLimit(store Transcript, provider agent.Provider, tools *BoardTools, limit *RunLimit) *Service {
	return &Service{
		board: store, provider: provider, tools: tools, limit: limit, native: newNativeSessions(), running: make(map[string]*liveTurn),
		failed: make(map[string]turnState), watchers: make(map[chan string]struct{}), done: make(chan struct{}),
		queues: make(map[string][]queuedTurn),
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
	for _, item := range service.narrations {
		if item.chat == id {
			state.Narrations = append(state.Narrations, item)
		}
	}
	state.Queued = slices.Clone(service.queues[id])
	state.QueuePaused = len(state.Queued) > 0 && service.running[id] == nil
	switch {
	case saved.Turn == nil:
	case service.running[id] != nil:
		active := service.running[id]
		state.Turn = &turnState{Turn: *saved.Turn, Partial: active.partial.String(), Approval: active.approval, Steer: active.steering != nil}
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

func (service *Service) submit(chatID, turnID, text, epoch string) (chatState, error) {
	service.mu.Lock()
	defer service.mu.Unlock()

	select {
	case <-service.done:
		return chatState{}, errStopping
	default:
	}
	if store, ok := service.board.(interface{ Epoch() string }); ok && epoch != "" && store.Epoch() != epoch {
		return chatState{}, board.ErrBoardReplaced
	}
	provider := service.provider
	if active := service.running[chatID]; active != nil || len(service.queues[chatID]) != 0 {
		return service.enqueueLocked(chatID, turnID, text, provider)
	}
	if err := service.startLocked(chatID, queuedTurn{ID: turnID, Text: text, provider: provider}); err != nil {
		return chatState{}, err
	}
	service.publishLocked(chatID)
	return service.stateLocked(chatID)
}

func (service *Service) enqueueLocked(chatID, turnID, text string, provider agent.Provider) (chatState, error) {
	state, err := service.stateLocked(chatID)
	if err != nil {
		return chatState{}, err
	}
	if slices.ContainsFunc(state.Messages, func(message board.Message) bool { return message.ID == turnID }) ||
		slices.ContainsFunc(state.Queued, func(turn queuedTurn) bool { return turn.ID == turnID }) {
		return state, nil
	}
	if provider == nil {
		return chatState{}, errBusy
	}
	if len(state.Queued) >= maxQueuedPerChat || service.queued >= maxQueuedTotal {
		return chatState{}, errQueueFull
	}
	service.queues[chatID] = append(service.queues[chatID], queuedTurn{ID: turnID, Text: text, provider: provider})
	service.queued++
	service.publishLocked(chatID)
	return service.stateLocked(chatID)
}

func (service *Service) startLocked(chatID string, turn queuedTurn) error {
	run := turn.provider != nil
	if run && !service.limit.acquire() {
		return errCapacity
	}
	session := service.prepareNativeLocked(chatID, turn.provider)
	prompt, added, err := service.board.BeginTurn(chatID, turn.ID, turn.Text, run)
	if err != nil || !added {
		service.releaseNativeLocked(session)
		if run {
			service.limit.release()
		}
		return err
	}
	delete(service.failed, chatID)
	if provider := turn.provider; provider != nil {
		ctx, cancel := context.WithTimeout(context.Background(), maxRun)
		entry := &liveTurn{id: turn.ID, cancel: cancel, session: session}
		service.running[chatID] = entry
		service.recordLocked(provider.Name(), "started", "")
		service.tasks.Go(func() { service.run(ctx, chatID, entry, prompt, provider) })
	}
	return nil
}

func (service *Service) advanceLocked(chatID string) error {
	if len(service.queues[chatID]) == 0 || service.running[chatID] != nil {
		return nil
	}
	select {
	case <-service.done:
		return errStopping
	default:
	}
	for len(service.queues[chatID]) != 0 && service.running[chatID] == nil {
		if err := service.startLocked(chatID, service.queues[chatID][0]); err != nil {
			return err
		}
		service.removeQueuedLocked(chatID, 0)
	}
	return nil
}

func (service *Service) removeQueuedLocked(chatID string, index int) {
	remaining := slices.Delete(service.queues[chatID], index, index+1)
	if len(remaining) == 0 {
		delete(service.queues, chatID)
	} else {
		service.queues[chatID] = remaining
	}
	service.queued--
}

func (service *Service) resumeQueue(chatID string) (chatState, error) {
	service.mu.Lock()
	defer service.mu.Unlock()
	if err := service.advanceLocked(chatID); err != nil {
		return chatState{}, err
	}
	service.publishLocked(chatID)
	return service.stateLocked(chatID)
}

func (service *Service) run(ctx context.Context, chatID string, entry *liveTurn, prompt string, provider agent.Provider) {
	defer entry.cancel()
	var tools *agent.MCPConnection
	if service.tools != nil {
		connection, revoke, err := service.tools.Grant(func(points []agent.BoardPoint) {
			service.recordDrawing(ctx, chatID, entry, points)
		})
		if err != nil {
			service.mu.Lock()
			log.Printf("AI board tools: %v", err)
			saveErr := service.board.FinishTurn(chatID, entry.id, board.TurnFailed, "")
			service.releaseNativeLocked(entry.session)
			delete(service.running, chatID)
			service.limit.release()
			service.recordLocked(provider.Name(), board.TurnFailed, "board_tools")
			if saveErr == nil {
				_ = service.advanceLocked(chatID)
			}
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
	runContext = agent.WithSteering(runContext, func(pipe chan<- agent.SteeringRequest) {
		service.bindSteering(chatID, entry, pipe)
	})
	if entry.session != nil {
		entry.session.request.CurrentPrompt = board.CurrentPrompt(prompt)
		runContext = agent.WithNativeSession(runContext, &entry.session.request)
	}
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
	saveErr := service.board.FinishTurn(chatID, entry.id, status, answer)
	service.finishNativeLocked(chatID, entry.session, status == board.TurnComplete && saveErr == nil)
	if status == board.TurnComplete && saveErr == nil {
		service.saveNarrationLocked(chatID, entry)
	}
	if err := saveErr; err != nil {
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
	service.limit.release()
	if failure, ok := service.failed[chatID]; ok {
		service.recordLocked(provider.Name(), board.TurnFailed, failure.Problem)
	} else {
		service.recordLocked(provider.Name(), status, "")
	}
	if saveErr == nil {
		_ = service.advanceLocked(chatID)
	}
	service.publishLocked(chatID)
}

func (service *Service) cancel(chatID, turnID string) error {
	service.mu.Lock()
	defer service.mu.Unlock()
	if active := service.running[chatID]; active != nil && active.id == turnID {
		active.steering = nil
		active.cancel()
		service.publishLocked(chatID)
		return nil
	}
	if index := slices.IndexFunc(service.queues[chatID], func(turn queuedTurn) bool { return turn.ID == turnID }); index != -1 {
		service.removeQueuedLocked(chatID, index)
		service.publishLocked(chatID)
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
