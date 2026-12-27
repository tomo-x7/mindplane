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

func TestAutomaticChatTitleUsesOnlyTheFirstMessage(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "board.mindplane"), "")
	if err != nil {
		t.Fatal(err)
	}
	const initial = `{"version":2,"revision":0,"drawing":{"document":{"store":{}}},"objects":{},"views":{},"chats":{"draft":{"id":"draft","title":"新しいチャット","autoTitle":true,"messages":[]},"named":{"id":"named","title":"既存の名前","messages":[]}}}`
	if status := saveBoardForTest(store, initial); status != http.StatusOK {
		t.Fatalf("save initial chats: %d", status)
	}
	if _, _, err := store.BeginTurn("draft", "first", "  最初の質問\n 続き ", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.BeginTurn("draft", "next", "次の質問", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.BeginTurn("named", "first", "既存のチャットへの質問", false); err != nil {
		t.Fatal(err)
	}
	if store.Revision() != 2 || store.state.Chats["draft"].Title != "最初の質問 続き" ||
		store.state.Chats["draft"].AutoTitle || store.state.Chats["named"].Title != "既存の名前" {
		t.Fatalf("unexpected titles or revision: %+v at %d", store.state.Chats, store.Revision())
	}
	delta, _, err := store.Delta("1", nil)
	if err != nil || delta.Changes.Chats["draft"] == nil || delta.Changes.Chats["draft"].Title != "最初の質問 続き" {
		t.Fatalf("automatic title was not synchronized: %+v (%v)", delta, err)
	}
}
