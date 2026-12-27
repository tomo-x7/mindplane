package board

import (
	"bytes"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxAttachmentSize        = 16 << 20
	maxExtractedTextBytes    = 512 << 10
	maxAttachmentReviewBytes = 24 << 10
)

type documentAttachment struct {
	Format    string  `json:"format"`
	Data      []byte  `json:"data,omitempty"`
	Text      *string `json:"text,omitempty"`
	Truncated bool    `json:"truncated,omitempty"`
}

func (object boardObject) validAttachment(metadataOnly bool) bool {
	document := object.Attachment
	if document == nil || object.Source != "" || object.Width != 0 || object.Height != 0 ||
		!validTitle(object.Title) || strings.ContainsAny(object.Title, "/\\") ||
		strings.ContainsFunc(object.Title, unicode.IsControl) {
		return false
	}
	extension := strings.ToLower(path.Ext(object.Title))
	if document.Format != strings.TrimPrefix(extension, ".") ||
		(extension != ".pdf" && extension != ".txt" && extension != ".md") {
		return false
	}
	if document.Text != nil && (len(*document.Text) > maxExtractedTextBytes || strings.ContainsRune(*document.Text, 0)) ||
		(document.Truncated && document.Text == nil) {
		return false
	}
	if metadataOnly {
		return len(document.Data) == 0 && (document.Text == nil || len(*document.Text) <= 32<<10)
	}
	if len(document.Data) == 0 || len(document.Data) > maxAttachmentSize {
		return false
	}
	if extension == ".pdf" {
		return bytes.HasPrefix(document.Data, []byte("%PDF-"))
	}
	return document.Text == nil && utf8.Valid(document.Data) && bytes.IndexByte(document.Data, 0) < 0
}

func (object boardObject) withoutAttachmentData() boardObject {
	if object.Attachment != nil {
		object.Attachment = &documentAttachment{Format: object.Attachment.Format}
	}
	return object
}

type AttachmentText struct {
	Title      string `json:"title"`
	Format     string `json:"format"`
	Text       string `json:"text"`
	NextOffset *int   `json:"nextOffset,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	Available  bool   `json:"available"`
}

func (object boardObject) attachmentText(offset, limit int) AttachmentText {
	document := object.Attachment
	result := AttachmentText{Title: object.Title, Format: document.Format, Truncated: document.Truncated}
	text := document.Data
	if document.Text != nil {
		text = []byte(*document.Text)
	} else if document.Format == "pdf" {
		return result
	}
	result.Available = len(bytes.TrimSpace(text)) > 0
	if !result.Available || offset < 0 || offset >= len(text) {
		return result
	}
	for offset < len(text) && !utf8.RuneStart(text[offset]) {
		offset++
	}
	if limit <= 0 || limit > maxAttachmentReviewBytes {
		limit = maxAttachmentReviewBytes
	}
	limit = max(4, limit)
	end := min(offset+limit, len(text))
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	result.Text = string(text[offset:end])
	if end < len(text) {
		result.NextOffset = &end
	}
	return result
}

func (board *Store) ReadAttachment(id string, offset, limit int) (AttachmentText, error) {
	board.mu.Lock()
	object, ok := board.state.Objects[id]
	board.mu.Unlock()
	if !ok || object.Type != "attachment" || object.Attachment == nil {
		return AttachmentText{}, ErrObjectNotFound
	}
	return object.attachmentText(offset, limit), nil
}
