package infer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveModelUsesEnvOverride(t *testing.T) {
	dir := t.TempDir()
	model := filepath.Join(dir, "custom.onnx")
	if err := os.WriteFile(model, []byte("model"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(modelPathEnv, model)

	got, err := ResolveModel(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveModel: %v", err)
	}
	if got != model {
		t.Fatalf("ResolveModel = %q, want %q", got, model)
	}
}

func TestResolveModelFallsBackToDataDir(t *testing.T) {
	dataDir := t.TempDir()
	model := filepath.Join(dataDir, runtimeDirName, modelFileName)
	if err := os.MkdirAll(filepath.Dir(model), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(model, []byte("model"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(modelPathEnv, "")

	got, err := ResolveModel(dataDir)
	if err != nil {
		t.Fatalf("ResolveModel: %v", err)
	}
	if got != model {
		t.Fatalf("ResolveModel = %q, want %q", got, model)
	}
}

func TestResolveModelMissing(t *testing.T) {
	t.Setenv(modelPathEnv, "")

	_, err := ResolveModel(t.TempDir())
	if !errors.Is(err, ErrModelMissing) {
		t.Fatalf("error = %v, want ErrModelMissing", err)
	}
	if !strings.Contains(err.Error(), modelPathEnv) {
		t.Fatalf("error does not explain %s: %v", modelPathEnv, err)
	}
}

func TestResolveModelRejectsMissingEnvFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.onnx")
	t.Setenv(modelPathEnv, missing)

	_, err := ResolveModel(t.TempDir())
	if !errors.Is(err, ErrModelMissing) {
		t.Fatalf("error = %v, want ErrModelMissing", err)
	}
}
