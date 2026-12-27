package board

import (
	"bytes"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxAttachmentSize = 16 << 20

type documentAttachment struct {
	Format string `json:"format"`
	Data   []byte `json:"data,omitempty"`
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
	if metadataOnly {
		return len(document.Data) == 0
	}
	if len(document.Data) == 0 || len(document.Data) > maxAttachmentSize {
		return false
	}
	if extension == ".pdf" {
		return bytes.HasPrefix(document.Data, []byte("%PDF-"))
	}
	return utf8.Valid(document.Data) && bytes.IndexByte(document.Data, 0) < 0
}

// Text-only tools and chat context use attachment metadata. The original bytes
// remain available in the board for participants to download.
func (object boardObject) withoutAttachmentData() boardObject {
	if object.Attachment != nil {
		object.Attachment = &documentAttachment{Format: object.Attachment.Format}
	}
	return object
}
