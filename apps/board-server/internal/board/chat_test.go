package board

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestTurnPreservesTranscriptAcrossCanvasSavesAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.mindplane")
	store, err := Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	store.state.Memory = "Design decision"
	store.state.Chats["chat:1"] = boardChat{ID: "chat:1", Title: "Topic", Messages: []Message{}}
	stale, err := json.Marshal(store.state)
	if err != nil {
		t.Fatal(err)
	}

	prompt, added, err := store.BeginTurn("chat:1", "request:1", "Current question", true)
	if err != nil || !added || !strings.Contains(prompt, "Design decision") || !strings.Contains(prompt, "Current question") {
		t.Fatalf("begin turn: %v %t %q", err, added, prompt)
	}
	if err := store.FinishTurn("chat:1", "request:1", TurnComplete, "Answer"); err != nil {
		t.Fatal(err)
	}
	if status := saveBoardForTest(store, string(stale)); status != http.StatusOK {
		t.Fatalf("canvas save at its original revision: %d", status)
	}
	store, err = Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, added, err := store.BeginTurn("chat:1", "request:1", "Current question", true); err != nil || added {
		t.Fatalf("replayed submission: %v %t", err, added)
	}
	saved, err := store.Chat("chat:1")
	if err != nil || saved.Turn == nil || saved.Turn.Status != TurnComplete ||
		len(saved.Messages) != 2 || saved.Messages[0].Text != "Current question" || saved.Messages[1].Text != "Answer" {
		t.Fatalf("transcript was lost: %+v %v", saved, err)
	}
}
