package webrelease

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"os"
)

// BuildPackage archives a built UI and signs the exact ZIP bytes.
func BuildPackage(dist, version, keyPath string) ([]byte, string, error) {
	if !validVersion(version) {
		return nil, "", errors.New("invalid version")
	}
	key, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, "", err
	}
	block, _ := pem.Decode(key)
	if block == nil {
		return nil, "", errors.New("expected Ed25519 PKCS#8 private key in PEM format")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, "", err
	}
	private, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, "", errors.New("expected Ed25519 private key")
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
	signature := ed25519.Sign(private, output.Bytes())
	return output.Bytes(), base64.StdEncoding.EncodeToString(signature), nil
}
