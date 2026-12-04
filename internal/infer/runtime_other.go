//go:build !windows

package infer

import "context"

// Session is a stub on non-Windows platforms: ONNX Runtime ships as a Windows
// x64 DLL in this spike, so there is nothing to load here.
type Session struct{}

// NewSession always returns ErrUnsupported outside Windows.
func NewSession(runtimePath, modelPath, inputName, outputName string) (*Session, error) {
	return nil, ErrUnsupported
}

// Open always returns ErrUnsupported outside Windows.
func Open(ctx context.Context, dataDir, inputName, outputName string) (*Session, error) {
	return nil, ErrUnsupported
}

// Run always returns ErrUnsupported outside Windows.
func (s *Session) Run(input []float32, shape []int64) ([]float32, []int64, error) {
	return nil, nil, ErrUnsupported
}

// Version returns an empty string outside Windows.
func (s *Session) Version() string { return "" }

// Close is a no-op outside Windows.
func (s *Session) Close() error { return nil }
