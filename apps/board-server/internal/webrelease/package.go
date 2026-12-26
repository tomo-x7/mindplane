package webrelease

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"os"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/releaseauth"
)

// BuildPackage archives a built UI and signs the exact ZIP bytes.
func BuildPackage(dist, version, keyPath string) ([]byte, string, error) {
	if !validVersion(version) {
		return nil, "", errPackage
	}
	private, err := releaseauth.Private(keyPath)
	if err != nil {
		return nil, "", err
	}
	var output bytes.Buffer
	archive := zip.NewWriter(&output)
	manifestFile, err := archive.Create("mindplane-ui.json")
	if err != nil {
		return nil, "", err
	}
	if err := json.NewEncoder(manifestFile).Encode(manifest{Version: version, API: webAPI}); err != nil {
		return nil, "", err
	}
	files := os.DirFS(dist)
	var total int64
	err = fs.WalkDir(files, ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() || path == "mindplane-ui.json" {
			return errPackage
		}
		source, err := files.Open(path)
		if err != nil {
			return err
		}
		defer source.Close()
		info, err := source.Stat()
		if err != nil || info.Size() > maxExpanded-total {
			return errPackage
		}
		target, err := archive.Create(path)
		if err != nil {
			return err
		}
		count, err := io.Copy(target, io.LimitReader(source, maxExpanded-total+1))
		total += count
		if total > maxExpanded || count != info.Size() {
			return errPackage
		}
		return err
	})
	if err != nil {
		return nil, "", err
	}
	if err := archive.Close(); err != nil {
		return nil, "", err
	}
	if output.Len() > maxPackage {
		return nil, "", errPackage
	}
	reader, err := zip.NewReader(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		return nil, "", err
	}
	if _, err := inspect(reader); err != nil {
		return nil, "", err
	}
	return output.Bytes(), releaseauth.Sign(private, output.Bytes()), nil
}
