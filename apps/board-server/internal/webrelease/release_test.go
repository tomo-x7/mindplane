package webrelease

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSignedReleaseActivationAndRollback(t *testing.T) {
	root := t.TempDir()
	builtin := filepath.Join(root, "builtin")
	build := filepath.Join(root, "build")
	for dir, value := range map[string]string{builtin: "bundled", build: "new release"} {
		if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "assets", value+".js"), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyfile := filepath.Join(root, "private.pem")
	pkcs8, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyfile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}), 0o600); err != nil {
		t.Fatal(err)
	}

	archive, signature, err := BuildPackage(build, "1.0.0", keyfile)
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{builtin: os.DirFS(builtin), root: filepath.Join(root, "versions"), key: public, state: releaseState{Current: "builtin"}}
	mux := http.NewServeMux()
	manager.Register(mux)
	mux.Handle("/", manager)
	request := func(method, path, signature string, data []byte) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, bytes.NewReader(data))
		r.Header.Set("X-Mindplane-Signature", signature)
		mux.ServeHTTP(w, r)
		return w
	}
	tampered := bytes.Clone(archive)
	tampered[len(tampered)/2] ^= 1
	if w := request("PUT", "/api/web-release", signature, tampered); w.Code != 400 {
		t.Fatalf("tampered update: %d", w.Code)
	}
	if w := request("PUT", "/api/web-release", signature, archive); w.Code != 200 {
		t.Fatalf("signed update: %d %s", w.Code, w.Body)
	}
	if w := request("GET", "/", "", nil); w.Body.String() != "new release" {
		t.Fatalf("active UI: %q", w.Body)
	}
	if w := request("GET", "/assets/bundled.js", "", nil); w.Body.String() != "bundled" {
		t.Fatalf("previous page asset: %d %q", w.Code, w.Body)
	}
	if w := request("POST", "/api/web-release/rollback", "", nil); w.Code != 200 {
		t.Fatalf("rollback: %d", w.Code)
	}
	if w := request("GET", "/", "", nil); w.Body.String() != "bundled" {
		t.Fatalf("rolled back UI: %q", w.Body)
	}

	var zipData bytes.Buffer
	z := zip.NewWriter(&zipData)
	for path, content := range map[string]string{
		"index.html": "release", "mindplane-ui.json": `{"version":"1.0.1","api":1}`, "../unrelated": "out of package",
	} {
		entry, err := z.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		entry.Write([]byte(content))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	signed := base64.StdEncoding.EncodeToString(ed25519.Sign(private, zipData.Bytes()))
	if w := request("PUT", "/api/web-release", signed, zipData.Bytes()); w.Code != 400 {
		t.Fatalf("invalid path even with valid signature: %d", w.Code)
	}
}
