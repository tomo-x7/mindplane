package chatrun

import (
	"context"
	"slices"
	"unicode/utf16"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/agent"
)

type drawingCue struct {
	Offset int                `json:"offset"`
	Points []agent.BoardPoint `json:"points"`
}

type narration struct {
	chat  string
	Index int          `json:"index"`
	Cues  []drawingCue `json:"cues"`
}

func (service *Service) recordDrawing(ctx context.Context, chatID string, entry *liveTurn, points []agent.BoardPoint) {
	service.mu.Lock()
	defer service.mu.Unlock()
	if ctx.Err() != nil || service.running[chatID] != entry || len(entry.drawings) >= 24 {
		return
	}
	var offset int
	for _, r := range entry.partial.String() {
		offset += utf16.RuneLen(r)
	}
	entry.drawings = append(entry.drawings, drawingCue{Offset: offset, Points: slices.Clone(points)})
}

func (service *Service) saveNarrationLocked(chatID string, entry *liveTurn) {
	if len(entry.drawings) == 0 {
		return
	}
	state, err := service.board.Chat(chatID)
	index := len(state.Messages) - 1
	if err != nil || state.Turn == nil || state.Turn.ID != entry.id || index < 0 || state.Messages[index].Role != "assistant" {
		return
	}
	if len(service.narrations) >= 16 {
		service.narrations = slices.Delete(service.narrations, 0, 1)
	}
	service.narrations = append(service.narrations, narration{chat: chatID, Index: index, Cues: entry.drawings})
}
