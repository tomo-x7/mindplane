package chatrun

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/agent"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/board"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/disk"
)

type savedSession struct {
	Provider string            `json:"provider"`
	ID       string            `json:"id"`
	History  [sha256.Size]byte `json:"history"`
}

type nativeSessions struct {
	path     string
	saved    map[string]savedSession
	reserved map[string]bool
}

type sessionRun struct {
	key      string
	reserved string
	request  agent.NativeSession
}

func newNativeSessions() nativeSessions {
	return nativeSessions{saved: make(map[string]savedSession), reserved: make(map[string]bool)}
}

// LoadNativeSessions is called before HTTP routes are served. The sidecar is
// local to this board and is never included in a portable archive.
func (service *Service) LoadNativeSessions(path string) {
	resolved, err := filepath.Abs(path)
	if err != nil {
		log.Print("AI native session index path could not be resolved")
		return
	}
	path = resolved
	service.native.path = path
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var saved map[string]savedSession
	if err != nil || json.Unmarshal(data, &saved) != nil || saved == nil {
		log.Print("AI native session index could not be loaded")
		return
	}
	service.native.saved = saved
}

func historyHash(messages []board.Message) [sha256.Size]byte {
	data, _ := json.Marshal(messages)
	return sha256.Sum256(data)
}

func (service *Service) prepareNativeLocked(chat string, provider agent.Provider) *sessionRun {
	capability, ok := provider.(interface{ NativeSessionKey() string })
	if !ok {
		return nil
	}
	key := capability.NativeSessionKey()
	if key == "" {
		return nil
	}
	run := &sessionRun{key: key}
	if service.native.path != "" {
		workRoot := filepath.Join(filepath.Dir(service.native.path), "native-ai-workspaces")
		run.request.Directory = filepath.Join(workRoot, strings.ReplaceAll(key, ":", "-"))
	}
	state, err := service.board.Chat(chat)
	if err != nil {
		return run
	}
	history := historyHash(state.Messages)
	native := service.native.saved[chat]
	fork := false
	if native.ID == "" && state.SourceChat != "" && service.running[state.SourceChat] == nil {
		native = service.native.saved[state.SourceChat]
		fork = true
	}
	if native.Provider == key && native.History == history && agent.ValidNativeSessionID(native.ID) && !service.native.reserved[native.ID] {
		run.reserved = native.ID
		service.native.reserved[native.ID] = true
		if fork {
			run.request.Fork = native.ID
		} else {
			run.request.Resume = native.ID
		}
	}
	return run
}

func (service *Service) releaseNativeLocked(run *sessionRun) {
	if run != nil {
		delete(service.native.reserved, run.reserved)
	}
}

func (service *Service) finishNativeLocked(chat string, run *sessionRun, complete bool) {
	service.releaseNativeLocked(run)
	if !complete || run == nil || !agent.ValidNativeSessionID(run.request.ID) {
		return
	}
	state, err := service.board.Chat(chat)
	if err != nil {
		return
	}
	service.native.saved[chat] = savedSession{Provider: run.key, ID: run.request.ID, History: historyHash(state.Messages)}
	service.native.write()
}

func (sessions *nativeSessions) write() {
	if sessions.path == "" {
		return
	}
	data, err := json.Marshal(sessions.saved)
	if err != nil || disk.WriteAtomic(sessions.path, data) != nil {
		log.Print("AI native session index could not be saved")
	}
}
