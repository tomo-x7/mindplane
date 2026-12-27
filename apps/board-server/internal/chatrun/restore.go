package chatrun

import "github.com/tomo-x7/mindplane/apps/board-server/internal/board"

// ReplaceBoard holds off new local AI work while the board is replaced.
func (service *Service) ReplaceBoard(replace func() error) error {
	service.mu.Lock()
	defer service.mu.Unlock()
	if len(service.running) != 0 || service.queued != 0 {
		return board.ErrTurnActive
	}
	if err := replace(); err != nil {
		return err
	}
	clear(service.failed)
	clear(service.narrations)
	service.narrations = nil
	clear(service.native.saved)
	service.native.write()
	service.publishLocked("")
	return nil
}
