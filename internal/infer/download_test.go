package infer

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func buildRuntimeArchive(t *testing.T, member string, dll []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(member)
	if err != nil {
		t.Fatalf("create archive member: %v", err)
	}
	if _, err := w.Write(dll); err != nil {
		t.Fatalf("write archive member: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}
	return buf.Bytes()
}

// runtimeTestServer serves archive and records how often it was hit, so tests
// can assert that a verified installed file or an empty pin never downloads.
func runtimeTestServer(t *testing.T, archive []byte) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if archive == nil {
			http.Error(w, "no archive configured", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(archive)
	}))
	t.Cleanup(server.Close)
	return server, &hits
}

func testArtifact(serverURL string, archive, dll []byte) runtimeArtifact {
	return runtimeArtifact{
		version:       "test",
		url:           serverURL,
		archiveSHA256: sha256Hex(archive),
		dllSHA256:     sha256Hex(dll),
		archiveMember: runtimeArchiveMember,
	}
}

func TestEnsureRuntimeDownloadsVerifiedDLL(t *testing.T) {
	dll := []byte("fake-onnxruntime-dll-bytes")
	archive := buildRuntimeArchive(t, runtimeArchiveMember, dll)
	server, hits := runtimeTestServer(t, archive)

	dataDir := t.TempDir()
	path, err := ensureRuntime(context.Background(), dataDir, testArtifact(server.URL, archive, dll), server.Client())
	if err != nil {
		t.Fatalf("ensureRuntime: %v", err)
	}

	wantPath := filepath.Join(dataDir, runtimeDirName, runtimeDLLName)
	if path != wantPath {
		t.Fatalf("path = %q, want %q", path, wantPath)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read installed DLL: %v", err)
	}
	if !bytes.Equal(got, dll) {
		t.Fatalf("installed DLL = %q, want %q", got, dll)
	}
	if hits.Load() != 1 {
		t.Fatalf("download hits = %d, want 1", hits.Load())
	}
}

func TestEnsureRuntimeVerifiesInstalledDLLWithoutDownload(t *testing.T) {
	dll := []byte("already-installed-dll")
	archive := buildRuntimeArchive(t, runtimeArchiveMember, dll)
	server, hits := runtimeTestServer(t, archive)
	artifact := testArtifact(server.URL, archive, dll)

	dataDir := t.TempDir()
	installed := filepath.Join(dataDir, runtimeDirName, runtimeDLLName)
	if err := os.MkdirAll(filepath.Dir(installed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installed, dll, 0o644); err != nil {
		t.Fatal(err)
	}

	path, err := ensureRuntime(context.Background(), dataDir, artifact, server.Client())
	if err != nil {
		t.Fatalf("ensureRuntime: %v", err)
	}
	if path != installed {
		t.Fatalf("path = %q, want %q", path, installed)
	}
	if hits.Load() != 0 {
		t.Fatalf("download hits = %d, want 0 for an installed DLL", hits.Load())
	}

	// The installed bytes are re-hashed on every use: tampering must fail
	// instead of silently re-downloading over the file.
	if err := os.WriteFile(installed, []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureRuntime(context.Background(), dataDir, artifact, server.Client()); err == nil {
		t.Fatal("ensureRuntime accepted a tampered installed DLL")
	}
	if hits.Load() != 0 {
		t.Fatalf("download hits after tamper = %d, want 0", hits.Load())
	}
}

func TestEnsureRuntimeRejectsArchiveHashMismatch(t *testing.T) {
	dll := []byte("dll-bytes")
	archive := buildRuntimeArchive(t, runtimeArchiveMember, dll)
	server, hits := runtimeTestServer(t, archive)
	artifact := testArtifact(server.URL, archive, dll)
	artifact.archiveSHA256 = sha256Hex([]byte("a different archive"))

	dataDir := t.TempDir()
	_, err := ensureRuntime(context.Background(), dataDir, artifact, server.Client())
	if err == nil {
		t.Fatal("ensureRuntime accepted an archive with the wrong SHA-256")
	}
	if !strings.Contains(err.Error(), "archive") {
		t.Fatalf("error does not name the archive: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dataDir, runtimeDirName, runtimeDLLName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("DLL was installed despite the archive mismatch: %v", statErr)
	}
	if hits.Load() != 1 {
		t.Fatalf("download hits = %d, want 1", hits.Load())
	}
}

func TestEnsureRuntimeRejectsDLLHashMismatch(t *testing.T) {
	dll := []byte("dll-bytes")
	archive := buildRuntimeArchive(t, runtimeArchiveMember, dll)
	server, _ := runtimeTestServer(t, archive)
	artifact := testArtifact(server.URL, archive, dll)
	artifact.dllSHA256 = sha256Hex([]byte("a different dll"))

	dataDir := t.TempDir()
	_, err := ensureRuntime(context.Background(), dataDir, artifact, server.Client())
	if err == nil {
		t.Fatal("ensureRuntime accepted a DLL with the wrong SHA-256")
	}
	if !strings.Contains(err.Error(), "onnxruntime.dll") {
		t.Fatalf("error does not name onnxruntime.dll: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dataDir, runtimeDirName, runtimeDLLName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("unverified DLL was installed: %v", statErr)
	}
}

func TestEnsureRuntimeRefusesEmptyPin(t *testing.T) {
	dll := []byte("dll-bytes")
	archive := buildRuntimeArchive(t, runtimeArchiveMember, dll)
	server, hits := runtimeTestServer(t, archive)

	cases := []struct {
		name   string
		mutate func(*runtimeArtifact)
	}{
		{"dll pin", func(a *runtimeArtifact) { a.dllSHA256 = "" }},
		{"archive pin", func(a *runtimeArtifact) { a.archiveSHA256 = "" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			artifact := testArtifact(server.URL, archive, dll)
			tc.mutate(&artifact)
			_, err := ensureRuntime(context.Background(), t.TempDir(), artifact, server.Client())
			if !errors.Is(err, ErrRuntimePinMissing) {
				t.Fatalf("error = %v, want ErrRuntimePinMissing", err)
			}
			if hits.Load() != 0 {
				t.Fatalf("download hits = %d, want 0 when the pin is empty", hits.Load())
			}
		})
	}
}

func TestEnsureRuntimeRejectsArchiveWithoutDLL(t *testing.T) {
	dll := []byte("dll-bytes")
	archive := buildRuntimeArchive(t, "runtimes/win-x64/native/not-the-runtime.dll", dll)
	server, _ := runtimeTestServer(t, archive)
	artifact := testArtifact(server.URL, archive, dll)

	_, err := ensureRuntime(context.Background(), t.TempDir(), artifact, server.Client())
	if err == nil {
		t.Fatal("ensureRuntime accepted an archive without onnxruntime.dll")
	}
	if !strings.Contains(err.Error(), runtimeArchiveMember) {
		t.Fatalf("error does not name %s: %v", runtimeArchiveMember, err)
	}
}

func TestEnsureRuntimeReportsHTTPFailure(t *testing.T) {
	server, _ := runtimeTestServer(t, nil)
	artifact := runtimeArtifact{
		version:       "test",
		url:           server.URL,
		archiveSHA256: sha256Hex([]byte("anything")),
		dllSHA256:     sha256Hex([]byte("anything")),
		archiveMember: runtimeArchiveMember,
	}

	_, err := ensureRuntime(context.Background(), t.TempDir(), artifact, server.Client())
	if err == nil {
		t.Fatal("ensureRuntime accepted an HTTP 500 response")
	}
	if !strings.Contains(err.Error(), "http 500") {
		t.Fatalf("error does not report the HTTP status: %v", err)
	}
}
