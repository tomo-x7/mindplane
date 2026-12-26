package chatrun

import (
	"slices"
	"time"
)

type RunEvent struct {
	Time     time.Time `json:"time"`
	Provider string    `json:"provider"`
	State    string    `json:"state"`
	Problem  string    `json:"problem,omitempty"`
}

func (service *Service) recordLocked(provider, state, problem string) {
	const maxEvents = 24
	if len(service.recent) == maxEvents {
		copy(service.recent, service.recent[1:])
		service.recent = service.recent[:maxEvents-1]
	}
	service.recent = append(service.recent, RunEvent{time.Now(), provider, state, problem})
}

type RunStatus struct {
	Running int        `json:"running"`
	Events  []RunEvent `json:"events"`
}

func (service *Service) RunStatus() RunStatus {
	service.mu.Lock()
	defer service.mu.Unlock()
	events := slices.Clone(service.recent)
	slices.Reverse(events)
	return RunStatus{Running: len(service.running), Events: events}
}
