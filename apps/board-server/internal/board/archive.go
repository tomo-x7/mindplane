package board

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const maxArchiveSize = MaxSnapshotBytes + (1 << 20)

type boardManifest struct {
	Format   string  `json:"format"`
	Version  int     `json:"version"`
	Revision *uint64 `json:"revision"`
}

type archiveObjects struct {
	Shapes  map[string]json.RawMessage `json:"shapes"`
	Objects map[string]boardObject     `json:"objects"`
}

func encodeArchive(state boardState) ([]byte, error) {
	objects := archiveObjects{make(map[string]json.RawMessage), state.Objects}
	assets := make(map[string]json.RawMessage)
	for id, raw := range state.Drawing.Document.Store {
		var record drawingRecord
		if err := json.Unmarshal(raw, &record); err != nil {
			return nil, err
		}
		if record.TypeName == "asset" {
			assets[id] = raw
		} else {
			objects.Shapes[id] = raw
		}
	}

	var output bytes.Buffer
	archive := zip.NewWriter(&output)
	for _, entry := range []struct {
		name string
		data any
	}{
		{"manifest.json", boardManifest{"mindplane", state.Version, state.Revision}},
		{"objects.json", objects},
		{"views.json", state.Views},
		{"chats.json", state.Chats},
		{"assets.json", assets},
		{"memory.json", state.Memory},
	} {
		file, err := archive.Create(entry.name)
		if err != nil {
			return nil, err
		}
		if err := json.NewEncoder(file).Encode(entry.data); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func decodeArchive(data []byte) (boardState, error) {
	var state boardState
	var manifest boardManifest
	var objects archiveObjects
	var assets map[string]json.RawMessage
	entries := map[string]any{
		"manifest.json": &manifest, "objects.json": &objects, "views.json": &state.Views,
		"chats.json": &state.Chats, "assets.json": &assets, "memory.json": &state.Memory,
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return state, err
	}
	remaining := int64(maxArchiveSize)
	for _, file := range archive.File {
		target, found := entries[file.Name]
		if !found || file.UncompressedSize64 > uint64(remaining) {
			return state, errors.New("unexpected or oversized board archive entry")
		}
		reader, err := file.Open()
		if err != nil {
			return state, err
		}
		contents, err := io.ReadAll(io.LimitReader(reader, remaining+1))
		reader.Close()
		if err != nil {
			return state, err
		}
		remaining -= int64(len(contents))
		if remaining < 0 {
			return state, errors.New("board archive exceeds size limit")
		}
		if err := json.Unmarshal(contents, target); err != nil {
			return state, fmt.Errorf("%s: %w", file.Name, err)
		}
		delete(entries, file.Name)
	}
	// Portable boards written before shared memory had no memory entry.
	delete(entries, "memory.json")
	if len(entries) != 0 || manifest.Format != "mindplane" || objects.Shapes == nil || assets == nil {
		return state, errors.New("incomplete board archive")
	}
	if manifest.Version != boardVersion {
		return state, errBoardVersion
	}
	for id, raw := range assets {
		if _, found := objects.Shapes[id]; found {
			return state, errors.New("duplicate drawing record")
		}
		objects.Shapes[id] = raw
	}
	state.Version, state.Revision = manifest.Version, manifest.Revision
	state.Drawing.Document.Store = objects.Shapes
	state.Objects = objects.Objects
	return state, state.validate()
}
