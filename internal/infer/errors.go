package infer

import "errors"

var (
	// ErrUnsupported is returned by the non-Windows stub. ONNX Runtime is a
	// Windows-only dependency of this spike.
	ErrUnsupported = errors.New("infer: ONNX Runtime inference is only supported on Windows")

	// ErrRuntimeMissing reports that the ONNX Runtime DLL could not be found.
	// Callers can use errors.Is to offer "download the runtime" guidance.
	ErrRuntimeMissing = errors.New("infer: ONNX Runtime DLL not found")

	// ErrModelMissing reports that no .onnx model could be resolved. The model
	// is deliberately not downloaded; see model.go.
	ErrModelMissing = errors.New("infer: ONNX model not found")

	// ErrRuntimePinMissing reports that the compiled-in SHA-256 pin is empty.
	// EnsureRuntime fails closed in that case instead of downloading an
	// unverified binary.
	ErrRuntimePinMissing = errors.New("infer: ONNX Runtime SHA-256 pin is not configured")

	// ErrSessionClosed is returned when Run is called after Close.
	ErrSessionClosed = errors.New("infer: session is closed")
)
