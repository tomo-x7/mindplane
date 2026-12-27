package board

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestAttachmentArchiveAndContext(t *testing.T) {
	state := newBoard()
	const id = "attachment:notes"
	attachment := boardObject{ID: id, Type: "attachment", Title: "議事録.MD",
		Attachment: &documentAttachment{Format: "md", Data: []byte("# original notes\n")}}
	state.Objects[id] = attachment
	if err := state.validate(); err != nil {
		t.Fatal(err)
	}
	archive, err := encodeArchive(state)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := decodeArchive(archive)
	if err != nil {
		t.Fatal(err)
	}
	if recovered := restored.Objects[id]; !bytes.Equal(recovered.Attachment.Data, attachment.Attachment.Data) {
		t.Fatalf("attachment lost in portable board: %v", recovered.Attachment)
	}
	metadata, err := json.Marshal(attachment.withoutAttachmentData())
	if err != nil || bytes.Contains(metadata, []byte(`"data"`)) {
		t.Fatalf("unexpected attachment metadata: %s (%v)", metadata, err)
	}
	ref := contextReference{Kind: "object", TargetID: id, Snapshot: &contextSnapshot{Title: attachment.Title, Value: metadata}}
	if !ref.validSnapshot() {
		t.Fatal("attachment metadata should be available as a chat reference")
	}
	ref.Snapshot = nil
	live := resolvePromptReference(restored, ref)
	if strings.Contains(live.Text, `"data"`) || live.Label != attachment.Title {
		t.Fatalf("unexpected attachment in the text prompt: %+v", live)
	}
	if !strings.Contains(live.Text, "original notes") {
		t.Fatalf("live prompt omitted attachment text: %s", live.Text)
	}
}

func TestAttachmentTextPagesPreserveUTF8(t *testing.T) {
	const original = "日本語のPDF本文"
	text := original
	doc := boardObject{Title: "notes.pdf", Type: "attachment", Attachment: &documentAttachment{
		Format: "pdf", Data: []byte("%PDF-1.7\n"), Text: &text,
	}}
	var recovered strings.Builder
	for offset := 0; ; {
		chunk := doc.attachmentText(offset, 5)
		recovered.WriteString(chunk.Text)
		if chunk.NextOffset == nil {
			break
		}
		if *chunk.NextOffset <= offset {
			t.Fatal("attachment cursor did not advance")
		}
		offset = *chunk.NextOffset
	}
	if recovered.String() != original {
		t.Fatalf("attachment pages lost text: %q", recovered.String())
	}
}

func TestInvalidAttachmentsAreRejected(t *testing.T) {
	for _, sample := range []struct {
		name, title, format string
		data                []byte
	}{
		{"mismatched type", "file.txt", "pdf", []byte("%PDF-1.4")},
		{"wrong magic", "file.pdf", "pdf", []byte("<html>")},
		{"oversized", "file.md", "md", make([]byte, maxAttachmentSize+1)},
		{"invalid utf8", "file.txt", "txt", []byte{255}},
		{"null byte", "file.txt", "txt", []byte{0}},
		{"path separators", "../file.txt", "txt", []byte("contents")},
	} {
		t.Run(sample.name, func(t *testing.T) {
			state := newBoard()
			state.Objects["attachment:test"] = boardObject{
				ID: "attachment:test", Type: "attachment", Title: sample.title,
				Attachment: &documentAttachment{Format: sample.format, Data: sample.data},
			}
			if err := state.validate(); err == nil {
				t.Fatal("invalid attachment accepted")
			}
		})
	}
}
