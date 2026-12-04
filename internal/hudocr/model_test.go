package hudocr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPinnedModelIsConfigured(t *testing.T) {
	if len(modelSHA256) != 64 {
		t.Fatalf("modelSHA256 = %q, want 64 hex characters", modelSHA256)
	}
	if _, err := hex.DecodeString(modelSHA256); err != nil {
		t.Fatalf("modelSHA256 is not hex: %v", err)
	}
	if strings.TrimSpace(modelDownloadURL) == "" {
		t.Fatal("modelDownloadURL is empty")
	}
	if !strings.HasSuffix(modelDownloadURL, "_rec_infer.onnx") {
		t.Fatalf("modelDownloadURL %q does not point at a rec ONNX file", modelDownloadURL)
	}
}

func TestEnsureModelDownloadsAndVerifies(t *testing.T) {
	payload := []byte("fake PP-OCRv4 rec model")
	artifact := modelArtifact{version: "test", url: "unused", sha256: sha256Hex(payload)}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Write(payload)
	}))
	defer server.Close()
	artifact.url = server.URL

	dataDir := t.TempDir()
	path, err := ensureModel(context.Background(), dataDir, artifact, server.Client())
	if err != nil {
		t.Fatalf("ensureModel: %v", err)
	}
	wantPath := filepath.Join(dataDir, modelDirName, modelFileName)
	if path != wantPath {
		t.Fatalf("path = %q, want %q", path, wantPath)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatalf("installed %q, want %q", got, payload)
	}

	// A second call verifies the installed file and does not touch the network.
	if _, err := ensureModel(context.Background(), dataDir, artifact, server.Client()); err != nil {
		t.Fatalf("second ensureModel: %v", err)
	}
	if requests != 1 {
		t.Fatalf("downloaded %d times, want 1", requests)
	}
}

func TestEnsureModelRejectsHashMismatch(t *testing.T) {
	payload := []byte("model")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(payload)
	}))
	defer server.Close()
	artifact := modelArtifact{
		version: "test",
		url:     server.URL,
		sha256:  strings.Repeat("0", 64),
	}

	dataDir := t.TempDir()
	_, err := ensureModel(context.Background(), dataDir, artifact, server.Client())
	if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("error = %v, want SHA-256 mismatch", err)
	}
	if _, statErr := os.Stat(filepath.Join(dataDir, modelDirName, modelFileName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("model was installed despite the mismatch: %v", statErr)
	}
}

func TestEnsureModelEmptyPinFailsClosed(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Write([]byte("model"))
	}))
	defer server.Close()
	artifact := modelArtifact{version: "test", url: server.URL, sha256: "  "}

	_, err := ensureModel(context.Background(), t.TempDir(), artifact, server.Client())
	if !errors.Is(err, ErrModelPinMissing) {
		t.Fatalf("error = %v, want ErrModelPinMissing", err)
	}
	if requests != 0 {
		t.Fatalf("downloaded %d times despite the missing pin", requests)
	}
}

func TestEnsureModelRevalidatesInstalledFile(t *testing.T) {
	dataDir := t.TempDir()
	installed := filepath.Join(dataDir, modelDirName, modelFileName)
	if err := os.MkdirAll(filepath.Dir(installed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installed, []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	artifact := modelArtifact{
		version: "test",
		url:     "http://example.invalid/model.onnx",
		sha256:  sha256Hex([]byte("expected")),
	}

	_, err := ensureModel(context.Background(), dataDir, artifact, http.DefaultClient)
	if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("error = %v, want installed-file SHA-256 mismatch", err)
	}
}

func TestEnsureModelRejectsTamperedProductionInstall(t *testing.T) {
	// Use the production pins but pre-install different bytes: EnsureModel must
	// hash the installed file and fail without touching the network.
	dataDir := t.TempDir()
	installed := filepath.Join(dataDir, modelDirName, modelFileName)
	if err := os.MkdirAll(filepath.Dir(installed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installed, []byte("not the pinned model"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := EnsureModel(context.Background(), dataDir)
	if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("error = %v, want installed-file SHA-256 mismatch", err)
	}
}

func TestEnsureModelHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()
	artifact := modelArtifact{version: "test", url: server.URL, sha256: strings.Repeat("a", 64)}

	_, err := ensureModel(context.Background(), t.TempDir(), artifact, server.Client())
	if err == nil || !strings.Contains(err.Error(), "http 500") {
		t.Fatalf("error = %v, want http 500", err)
	}
}

func TestEnsureModelRejectsEmptyDataDir(t *testing.T) {
	if _, err := EnsureModel(context.Background(), "  "); err == nil {
		t.Fatal("EnsureModel with an empty data directory succeeded")
	}
}

func TestResolveModelUsesEnvOverride(t *testing.T) {
	dir := t.TempDir()
	model := filepath.Join(dir, "custom.onnx")
	if err := os.WriteFile(model, []byte("model"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(modelPathEnv, model)

	got, err := ResolveModel(context.Background(), t.TempDir())
	if err != nil {
		t.Fatalf("ResolveModel: %v", err)
	}
	if got != model {
		t.Fatalf("ResolveModel = %q, want %q", got, model)
	}
}

func TestResolveModelRejectsMissingEnvFile(t *testing.T) {
	t.Setenv(modelPathEnv, filepath.Join(t.TempDir(), "missing.onnx"))

	_, err := ResolveModel(context.Background(), t.TempDir())
	if !errors.Is(err, ErrModelMissing) {
		t.Fatalf("error = %v, want ErrModelMissing", err)
	}
	if !strings.Contains(err.Error(), modelPathEnv) {
		t.Fatalf("error does not mention %s: %v", modelPathEnv, err)
	}
}

func TestResolveModelRejectsEnvDirectory(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(modelPathEnv, dir)

	_, err := ResolveModel(context.Background(), t.TempDir())
	if !errors.Is(err, ErrModelMissing) {
		t.Fatalf("error = %v, want ErrModelMissing", err)
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
