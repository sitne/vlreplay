package infer

import (
	"archive/zip"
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
	// runtimeVersion is the ONNX Runtime version this spike pins.
	runtimeVersion = "1.23.2"

	// runtimeDownloadURL is Microsoft's official CPU build published as the
	// Microsoft.ML.OnnxRuntime NuGet package. The package is used instead of
	// the GitHub release ZIP because only this channel is verified by the
	// pins below; the archive carries the Windows x64 DLL under
	// runtimeArchiveMember.
	runtimeDownloadURL = "https://api.nuget.org/v3-flatcontainer/microsoft.ml.onnxruntime/1.23.2/microsoft.ml.onnxruntime.1.23.2.nupkg"

	// runtimeArchiveSHA256 pins the whole download so a swapped package is
	// rejected before it is unzipped.
	runtimeArchiveSHA256 = "25fe172f7fcdf34f2b5b02c8b997f6b88abc282956849d4af4335af23d0c4e4a"

	// runtimeDLLSHA256 pins the exact onnxruntime.dll this app loads. This is
	// the load-bearing pin: the installed file is re-verified against it on
	// every use, and an empty value makes EnsureRuntime fail closed.
	runtimeDLLSHA256 = "dec964ab1ee36cc9b0ae247d13b376627992fc57dec0454354017ab8fd84f1ea"

	runtimeArchiveMember = "runtimes/win-x64/native/onnxruntime.dll"
	runtimeDLLName       = "onnxruntime.dll"
	runtimeDirName       = "runtime"

	// runtimePathEnv overrides the DLL location, mainly for the opt-in
	// inference test that points at a locally installed runtime.
	runtimePathEnv = "VLREPLAY_ONNXRUNTIME_DLL"

	maxRuntimeArchiveBytes = 256 << 20
	maxRuntimeDLLBytes     = 64 << 20
	runtimeDownloadTimeout = 10 * time.Minute
)

// runtimeArtifact describes one pinned runtime download. It is a value rather
// than a set of globals so the downloader tests can point it at httptest
// without touching the production pins.
type runtimeArtifact struct {
	version       string
	url           string
	archiveSHA256 string
	dllSHA256     string
	archiveMember string
}

var pinnedRuntime = runtimeArtifact{
	version:       runtimeVersion,
	url:           runtimeDownloadURL,
	archiveSHA256: runtimeArchiveSHA256,
	dllSHA256:     runtimeDLLSHA256,
	archiveMember: runtimeArchiveMember,
}

// runtimeDownloadMu serialises first-use downloads inside this process so two
// callers cannot race the same target file.
var runtimeDownloadMu sync.Mutex

// EnsureRuntime returns a verified path to onnxruntime.dll inside
// <dataDir>/runtime, downloading Microsoft's CPU build on first use. An
// already installed file is hashed before it is used. Every archive and DLL is
// checked against the compiled-in SHA-256 pins; an empty pin fails closed and
// nothing is downloaded.
func EnsureRuntime(ctx context.Context, dataDir string) (string, error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", fmt.Errorf("infer: data directory is empty")
	}
	client := &http.Client{Timeout: runtimeDownloadTimeout}
	return ensureRuntime(ctx, dataDir, pinnedRuntime, client)
}

// ResolveRuntime picks the runtime DLL to load: VLREPLAY_ONNXRUNTIME_DLL when
// set (used by the opt-in inference test and local debugging), otherwise the
// pinned copy under <dataDir>/runtime.
func ResolveRuntime(ctx context.Context, dataDir string) (string, error) {
	if path := strings.TrimSpace(os.Getenv(runtimePathEnv)); path != "" {
		st, err := os.Stat(path)
		if err != nil {
			return "", fmt.Errorf("%w: %s: %v", ErrRuntimeMissing, path, err)
		}
		if st.IsDir() {
			return "", fmt.Errorf("%w: %s is a directory", ErrRuntimeMissing, path)
		}
		return path, nil
	}
	return EnsureRuntime(ctx, dataDir)
}

func ensureRuntime(ctx context.Context, dataDir string, artifact runtimeArtifact, client *http.Client) (string, error) {
	if strings.TrimSpace(artifact.dllSHA256) == "" {
		return "", fmt.Errorf("%w (runtime %s)", ErrRuntimePinMissing, artifact.version)
	}
	if strings.TrimSpace(artifact.archiveSHA256) == "" {
		return "", fmt.Errorf("%w (runtime archive %s)", ErrRuntimePinMissing, artifact.version)
	}

	destPath := filepath.Join(dataDir, runtimeDirName, runtimeDLLName)

	runtimeDownloadMu.Lock()
	defer runtimeDownloadMu.Unlock()

	if st, err := os.Stat(destPath); err == nil {
		if st.IsDir() {
			return "", fmt.Errorf("infer: %s is a directory, not the ONNX Runtime DLL", destPath)
		}
		if err := verifyFileSHA256(destPath, artifact.dllSHA256, "installed onnxruntime.dll"); err != nil {
			return "", err
		}
		return destPath, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("infer: inspect %s: %w", destPath, err)
	}

	archiveDir := filepath.Dir(destPath)
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		return "", fmt.Errorf("infer: create %s: %w", archiveDir, err)
	}
	archivePath, archiveSum, err := httpDownloadTempFile(ctx, client, artifact.url, archiveDir, maxRuntimeArchiveBytes)
	if err != nil {
		return "", fmt.Errorf("infer: download ONNX Runtime %s: %w", artifact.version, err)
	}
	defer os.Remove(archivePath)
	if err := compareSHA256(archiveSum, artifact.archiveSHA256, "ONNX Runtime archive"); err != nil {
		return "", err
	}

	dllBytes, err := extractZipMemberFromFile(archivePath, artifact.archiveMember, maxRuntimeDLLBytes)
	if err != nil {
		return "", err
	}
	if err := verifySHA256(dllBytes, artifact.dllSHA256, "onnxruntime.dll"); err != nil {
		return "", err
	}
	if err := writeAtomic(destPath, dllBytes); err != nil {
		return "", err
	}
	return destPath, nil
}

// httpDownloadTempFile streams url into a temporary file inside dir while
// hashing it, avoiding buffering a ~120 MiB NuGet package in memory.
func httpDownloadTempFile(ctx context.Context, client *http.Client, url, dir string, maxBytes int64) (string, [sha256.Size]byte, error) {
	var zero [sha256.Size]byte
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", zero, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", zero, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", zero, fmt.Errorf("GET %s: http %d", url, resp.StatusCode)
	}
	tmp, err := os.CreateTemp(dir, ".onnxruntime-archive-*.tmp")
	if err != nil {
		return "", zero, err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	hasher := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(resp.Body, maxBytes+1))
	closeErr := tmp.Close()
	if err != nil {
		return "", zero, err
	}
	if closeErr != nil {
		return "", zero, closeErr
	}
	if n > maxBytes {
		return "", zero, fmt.Errorf("GET %s: response exceeds %d bytes", url, maxBytes)
	}
	var sum [sha256.Size]byte
	copy(sum[:], hasher.Sum(nil))
	cleanup = false
	return tmpName, sum, nil
}

func extractZipMemberFromFile(archivePath, member string, maxBytes int64) ([]byte, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return nil, fmt.Errorf("infer: open ONNX Runtime archive: %w", err)
	}
	defer zr.Close()
	want := strings.TrimPrefix(strings.ReplaceAll(member, "\\", "/"), "/")
	for _, file := range zr.File {
		name := strings.TrimPrefix(strings.ReplaceAll(file.Name, "\\", "/"), "/")
		if !strings.EqualFold(name, want) {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("infer: open %s in archive: %w", member, err)
		}
		data, readErr := io.ReadAll(io.LimitReader(rc, maxBytes+1))
		closeErr := rc.Close()
		if readErr != nil {
			return nil, fmt.Errorf("infer: read %s from archive: %w", member, readErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("infer: close %s in archive: %w", member, closeErr)
		}
		if int64(len(data)) > maxBytes {
			return nil, fmt.Errorf("infer: %s in archive exceeds %d bytes", member, maxBytes)
		}
		return data, nil
	}
	return nil, fmt.Errorf("infer: ONNX Runtime archive does not contain %s", member)
}

func verifySHA256(data []byte, wantHex, label string) error {
	sum := sha256.Sum256(data)
	return compareSHA256(sum, wantHex, label)
}

func verifyFileSHA256(path, wantHex, label string) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("infer: hash %s: %w", label, err)
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return fmt.Errorf("infer: hash %s: %w", label, err)
	}
	var sum [sha256.Size]byte
	copy(sum[:], hash.Sum(nil))
	return compareSHA256(sum, wantHex, label)
}

func compareSHA256(sum [sha256.Size]byte, wantHex, label string) error {
	want := strings.ToLower(strings.TrimSpace(wantHex))
	got := hex.EncodeToString(sum[:])
	if got != want {
		return fmt.Errorf("infer: %s SHA-256 mismatch (want %s, got %s); delete the installed file and retry", label, want, got)
	}
	return nil
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("infer: create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".onnxruntime-*.tmp")
	if err != nil {
		return fmt.Errorf("infer: create temporary file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("infer: write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("infer: sync %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("infer: close %s: %w", tmpName, err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return fmt.Errorf("infer: chmod %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("infer: install %s: %w", path, err)
	}
	return nil
}
