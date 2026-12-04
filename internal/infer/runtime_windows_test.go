//go:build windows

package infer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"
)

// TestOrtAPILayoutSize pins the number of OrtApi slots modelled in
// ortAPILayout. A mismatch means the padding between named slots no longer
// matches onnxruntime_c_api.h, which would call the wrong function pointer.
func TestOrtAPILayoutSize(t *testing.T) {
	const slots = 101
	want := uintptr(slots) * unsafe.Sizeof(uintptr(0))
	if got := unsafe.Sizeof(ortAPILayout{}); got != want {
		t.Fatalf("ortAPILayout is %d bytes, want %d (%d slots); update the layout against onnxruntime_c_api.h", got, want, slots)
	}
}

func TestNewSessionReportsMissingRuntime(t *testing.T) {
	dir := t.TempDir()
	_, err := NewSession(
		filepath.Join(dir, "onnxruntime.dll"),
		filepath.Join(dir, "model.onnx"),
		"input",
		"output",
	)
	if !errors.Is(err, ErrRuntimeMissing) {
		t.Fatalf("error = %v, want ErrRuntimeMissing", err)
	}
}

func TestNewSessionReportsMissingModel(t *testing.T) {
	dir := t.TempDir()
	runtimePath := filepath.Join(dir, "onnxruntime.dll")
	if err := os.WriteFile(runtimePath, []byte("not a real DLL"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := NewSession(runtimePath, filepath.Join(dir, "missing.onnx"), "input", "output")
	if !errors.Is(err, ErrModelMissing) {
		t.Fatalf("error = %v, want ErrModelMissing", err)
	}
}

// TestRunRealModel is the opt-in end-to-end spike. It only runs when both env
// vars point at a real runtime and model, so CI never downloads or bundles a
// model.
func TestRunRealModel(t *testing.T) {
	runtimePath := strings.TrimSpace(os.Getenv("VLREPLAY_ONNXRUNTIME_DLL"))
	modelPath := strings.TrimSpace(os.Getenv("VLREPLAY_ONNX_MODEL"))
	if runtimePath == "" || modelPath == "" {
		t.Skip("set VLREPLAY_ONNXRUNTIME_DLL and VLREPLAY_ONNX_MODEL to run the real ONNX Runtime inference")
	}

	inputName := envOrDefault("VLREPLAY_ONNX_INPUT_NAME", "input")
	outputName := envOrDefault("VLREPLAY_ONNX_OUTPUT_NAME", "output")
	session, err := NewSession(runtimePath, modelPath, inputName, outputName)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer session.Close()
	t.Logf("loaded ONNX Runtime %s", session.Version())
	if session.Version() == "" {
		t.Error("Version is empty")
	}

	input := []float32{1, 2, 3}
	output, shape, err := session.Run(input, []int64{1, 3})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	t.Logf("input shape [1 3] -> output shape %v values %v", shape, output)
	if len(output) == 0 {
		t.Fatal("Run returned no output values")
	}
	var elements int64 = 1
	for _, dim := range shape {
		elements *= dim
	}
	if int64(len(output)) != elements {
		t.Fatalf("output has %d values but shape %v needs %d", len(output), shape, elements)
	}

	if err := session.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, _, err := session.Run(input, []int64{1, 3}); !errors.Is(err, ErrSessionClosed) {
		t.Fatalf("Run after Close error = %v, want ErrSessionClosed", err)
	}
}

func envOrDefault(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
