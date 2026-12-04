//go:build !windows

package infer

import (
	"context"
	"errors"
	"testing"
)

func TestNonWindowsStubReturnsUnsupported(t *testing.T) {
	if _, err := NewSession("onnxruntime.dll", "model.onnx", "input", "output"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("NewSession error = %v, want ErrUnsupported", err)
	}
	if _, err := Open(context.Background(), t.TempDir(), "", ""); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Open error = %v, want ErrUnsupported", err)
	}

	session := &Session{}
	if _, _, err := session.Run([]float32{1}, []int64{1}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Run error = %v, want ErrUnsupported", err)
	}
	if session.Version() != "" {
		t.Fatalf("Version = %q, want empty", session.Version())
	}
	if err := session.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
