package hudocr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// ModelName identifies the recognition model this package pins.
	ModelName = "PP-OCRv4 rec"

	// modelVersion is the upstream model family. It is reported in errors and
	// in docs/hudocr.md.
	modelVersion = "PP-OCRv4"

	// modelFileName is where the model is installed inside <DataDir>/runtime,
	// next to onnxruntime.dll installed by internal/infer.
	modelFileName = "ppocr-v4-rec.onnx"
	modelDirName  = "runtime"

	// modelPathEnv points at a model outside the data directory. It exists for
	// local evaluation and the opt-in real-model test; it bypasses the
	// download and the SHA-256 pin, so it must never be set in production.
	modelPathEnv = "VLREPLAY_HUDOCR_MODEL"

	// modelDownloadURL serves the exact ONNX file shipped in the RapidOCR
	// 1.4.4 wheel. The Hugging Face copy was downloaded and hashed; see
	// docs/hudocr.md for the verification steps.
	modelDownloadURL = "https://huggingface.co/SWHL/RapidOCR/resolve/main/PP-OCRv4/ch_PP-OCRv4_rec_infer.onnx"

	// modelSHA256 pins the exact model bytes EnsureModel installs. This is the
	// load-bearing pin: an installed model is re-hashed on every use and an
	// empty value makes EnsureModel fail closed.
	modelSHA256 = "48fc40f24f6d2a207a2b1091d3437eb3cc3eb6b676dc3ef9c37384005483683b"

	// modelDownloadTimeout bounds the first-use download. The model is about
	// 10.4 MiB.
	modelDownloadTimeout = 5 * time.Minute
	maxModelBytes        = 32 << 20
)

// modelArtifact describes one pinned model download. It is a value rather than
// a set of globals so tests can point the downloader at httptest without
// touching the production pins.
type modelArtifact struct {
	version string
	url     string
	sha256  string
}

var pinnedModel = modelArtifact{
	version: modelVersion,
	url:     modelDownloadURL,
	sha256:  modelSHA256,
}

// modelDownloadMu serialises first-use downloads inside this process so two
// callers cannot race the same target file.
var modelDownloadMu sync.Mutex

// EnsureModel returns a verified path to the pinned PP-OCR rec model inside
// <dataDir>/runtime, downloading it on first use. An installed model is hashed
// before it is used. The download is checked against the compiled-in SHA-256
// pin; an empty pin fails closed and nothing is downloaded.
func EnsureModel(ctx context.Context, dataDir string) (string, error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", fmt.Errorf("hudocr: data directory is empty")
	}
	client := &http.Client{Timeout: modelDownloadTimeout}
	return ensureModel(ctx, dataDir, pinnedModel, client)
}

// ResolveModel returns the model to load. VLREPLAY_HUDOCR_MODEL wins; otherwise
// the pinned copy under <dataDir>/runtime is installed on first use. The
// environment override is not hashed because it exists for local models and
// the opt-in test.
func ResolveModel(ctx context.Context, dataDir string) (string, error) {
	if path := strings.TrimSpace(os.Getenv(modelPathEnv)); path != "" {
		st, err := os.Stat(path)
		if err != nil {
			return "", fmt.Errorf("%w: %s=%s: %v", ErrModelMissing, modelPathEnv, path, err)
		}
		if st.IsDir() {
			return "", fmt.Errorf("%w: %s=%s is a directory", ErrModelMissing, modelPathEnv, path)
		}
		return path, nil
	}
	return EnsureModel(ctx, dataDir)
}

func ensureModel(ctx context.Context, dataDir string, artifact modelArtifact, client *http.Client) (string, error) {
	if strings.TrimSpace(artifact.sha256) == "" {
		return "", fmt.Errorf("%w (%s)", ErrModelPinMissing, artifact.version)
	}

	destPath := filepath.Join(dataDir, modelDirName, modelFileName)

	modelDownloadMu.Lock()
	defer modelDownloadMu.Unlock()

	if st, err := os.Stat(destPath); err == nil {
		if st.IsDir() {
			return "", fmt.Errorf("hudocr: %s is a directory, not the PP-OCR rec model", destPath)
		}
		if err := verifyFileSHA256(destPath, artifact.sha256, "installed PP-OCR rec model"); err != nil {
			return "", err
		}
		return destPath, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("hudocr: inspect %s: %w", destPath, err)
	}

	model, err := httpGetBytes(ctx, client, artifact.url, maxModelBytes)
	if err != nil {
		return "", fmt.Errorf("hudocr: download %s model: %w", artifact.version, err)
	}
	if err := verifySHA256(model, artifact.sha256, "PP-OCR rec model"); err != nil {
		return "", err
	}
	if err := writeAtomic(destPath, model); err != nil {
		return "", err
	}
	return destPath, nil
}

func httpGetBytes(ctx context.Context, client *http.Client, url string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: http %d", url, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("GET %s: response exceeds %d bytes", url, maxBytes)
	}
	return data, nil
}

func verifySHA256(data []byte, wantHex, label string) error {
	sum := sha256.Sum256(data)
	return compareSHA256(sum, wantHex, label)
}

func verifyFileSHA256(path, wantHex, label string) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("hudocr: hash %s: %w", label, err)
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return fmt.Errorf("hudocr: hash %s: %w", label, err)
	}
	var sum [sha256.Size]byte
	copy(sum[:], hash.Sum(nil))
	return compareSHA256(sum, wantHex, label)
}

func compareSHA256(sum [sha256.Size]byte, wantHex, label string) error {
	want := strings.ToLower(strings.TrimSpace(wantHex))
	got := hex.EncodeToString(sum[:])
	if got != want {
		return fmt.Errorf("hudocr: %s SHA-256 mismatch (want %s, got %s); delete the installed file and retry", label, want, got)
	}
	return nil
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("hudocr: create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".ppocr-*.tmp")
	if err != nil {
		return fmt.Errorf("hudocr: create temporary file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("hudocr: write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("hudocr: sync %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("hudocr: close %s: %w", tmpName, err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return fmt.Errorf("hudocr: chmod %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("hudocr: install %s: %w", path, err)
	}
	return nil
}
