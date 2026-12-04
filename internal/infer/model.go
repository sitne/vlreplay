package infer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// modelFileName is the model the app looks for next to the runtime DLL.
	modelFileName = "model.onnx"

	// modelPathEnv points at a model outside the data directory. It exists
	// because the VL model that vlreplay should ship or fetch has not been
	// chosen yet.
	modelPathEnv = "VLREPLAY_ONNX_MODEL"
)

// ResolveModel returns the .onnx model to load. VLREPLAY_ONNX_MODEL wins;
// otherwise <dataDir>/runtime/model.onnx is used. The model is never
// downloaded by this package.
//
// TODO(model): once the VL model is chosen and hosted, pin its URL and SHA-256
// here (and call a model downloader from ResolveModel) the same way
// EnsureRuntime pins the runtime. Dropping an arbitrary third-party model into
// users' data directories is intentionally not done.
func ResolveModel(dataDir string) (string, error) {
	if path := strings.TrimSpace(os.Getenv(modelPathEnv)); path != "" {
		st, err := os.Stat(path)
		if err != nil {
			return "", fmt.Errorf("%w: %s: %v", ErrModelMissing, path, err)
		}
		if st.IsDir() {
			return "", fmt.Errorf("%w: %s is a directory", ErrModelMissing, path)
		}
		return path, nil
	}

	path := filepath.Join(dataDir, runtimeDirName, modelFileName)
	st, err := os.Stat(path)
	if err == nil && !st.IsDir() {
		return path, nil
	}
	return "", fmt.Errorf("%w: place a .onnx model at %s or set %s", ErrModelMissing, path, modelPathEnv)
}
