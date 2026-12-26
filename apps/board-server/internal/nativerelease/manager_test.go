package nativerelease

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSignedNativeInstallRollbackAndOnDiskIntegrity(t *testing.T) {
	if (runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows") ||
		(runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("native releases target Windows, macOS and Linux on 64-bit CPU")
	}
	dir := t.TempDir()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x509.MarshalPKIXPublicKey(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	writeKey := func(name, tag string, value []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: tag, Bytes: value}), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	public := writeKey("public.pem", "PUBLIC KEY", pub)
	private := writeKey("private.pem", "PRIVATE KEY", priv)
	root := filepath.Join(dir, "releases")
	manager, err := Open(root, public)
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const server = "board-server"
	const adapter = "adapter-test"
	packageFor := func(slot, version string) ([]byte, string) {
		t.Helper()
		out, signature, err := BuildPackage(program, private, Manifest{Slot: slot, Version: version, OS: runtime.GOOS, Arch: runtime.GOARCH})
		if err != nil {
			t.Fatal(err)
		}
		return out, signature
	}
	v1, sig1 := packageFor(server, "v1")
	if state, err := manager.Install(ctx, v1, sig1); err != nil || state.Current != "v1" {
		t.Fatalf("install: %+v, %v", state, err)
	}
	v2, sig2 := packageFor(server, "v2")
	if _, err := manager.Install(ctx, v2, sig1); !errors.Is(err, invalidPackage) {
		t.Fatalf("accepted archive with wrong signature: %v", err)
	}
	if _, err := manager.Install(ctx, v1, sig1); !errors.Is(err, errConflict) {
		t.Fatalf("overwrote existing version: %v", err)
	}
	if state, err := manager.Install(ctx, v2, sig2); err != nil || state.Current != "v2" || state.Previous != "v1" {
		t.Fatalf("install update: %+v, %v", state, err)
	}
	extra, sigExtra := packageFor(adapter, "a1")
	if _, err := manager.Install(ctx, extra, sigExtra); err != nil {
		t.Fatal(err)
	}
	active, err := manager.Resolve(server)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(active, []byte("corrupted binary"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Resolve(server); !errors.Is(err, invalidPackage) {
		t.Fatalf("started damaged executable: %v", err)
	}
	secondManager, err := Open(root, public)
	if err != nil {
		t.Fatal(err)
	}
	if state, err := secondManager.Rollback(ctx, server); err != nil || state.Current != "v1" || state.Previous != "v2" {
		t.Fatalf("rollback: %+v, %v", state, err)
	}
	if _, err := secondManager.Resolve(server); err != nil {
		t.Fatal(err)
	}
	if _, err := secondManager.ResolveAdapter(adapter); err != nil {
		t.Fatal(err)
	}
	if state, err := secondManager.State(adapter); err != nil || state.Current != "a1" || state.Previous != "" {
		t.Fatalf("unrelated adapter changed: %+v, %v", state, err)
	}
}
