package vrf

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/sitne/vlreplay/internal/config"
)

const (
	vrfkitReleaseVersion = "v0.7.0"
	vrfkitWinZipURL      = "https://github.com/yakisoba0728/vrfkit/releases/download/v0.7.0/vrfkit-v0.7.0-windows-x64.zip"
	vrfkitWinShaURL      = "https://github.com/yakisoba0728/vrfkit/releases/download/v0.7.0/vrfkit-v0.7.0-windows-x64.zip.sha256"
	// vrfkitPinnedSHA256 pins the release archive so a compromised release
	// account cannot swap the binary. Empty means "trust on first use": the
	// downloaded hash is recorded beside the binary and every later run
	// re-verifies it.
	vrfkitPinnedSHA256 = ""
)

// EnsureVRFKit returns a usable vrfkit binary path, downloading and verifying
// the pinned Windows release into <DataDir>/bin/vrfkit.exe if missing so even
// the standalone vlreplay-windows-amd64.exe works out of the box.
var vrfkitDownloadMu sync.Mutex

func EnsureVRFKit(ctx context.Context, paths config.Paths, onProgress func(float64, string)) (string, error) {
	if existing := FindVRFKit(paths); existing != "" {
		if err := verifyInstalledVRFKit(existing); err != nil {
			return "", err
		}
		return existing, nil
	}
	vrfkitDownloadMu.Lock()
	defer vrfkitDownloadMu.Unlock()
	if existing := FindVRFKit(paths); existing != "" {
		if err := verifyInstalledVRFKit(existing); err != nil {
			return "", err
		}
		return existing, nil
	}
	if runtime.GOOS != "windows" {
		return "", fmt.Errorf("vrfkit binary not found (install yakisoba0728/vrfkit %s and set VRFKIT_BIN or put it on PATH)", vrfkitReleaseVersion)
	}
	if paths.DataDir == "" {
		return "", fmt.Errorf("vrfkit binary not found and DataDir is not set")
	}
	destPath := filepath.Join(paths.DataDir, "bin", "vrfkit.exe")
	if st, err := os.Stat(destPath); err == nil && !st.IsDir() && st.Size() > 0 {
		if err := verifyInstalledVRFKit(destPath); err != nil {
			return "", err
		}
		return destPath, nil
	}

	if onProgress != nil {
		onProgress(0.05, "vrfkit.exe ("+vrfkitReleaseVersion+") を初回ダウンロードしています...")
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	shaRaw, err := httpGetBytes(ctx, client, vrfkitWinShaURL, 4096)
	if err != nil {
		return "", fmt.Errorf("download vrfkit sha256: %w", err)
	}
	fields := strings.Fields(string(shaRaw))
	if len(fields) == 0 {
		return "", fmt.Errorf("invalid vrfkit sha256 file")
	}
	wantHash := strings.ToLower(fields[0])
	if vrfkitPinnedSHA256 != "" && wantHash != vrfkitPinnedSHA256 {
		return "", fmt.Errorf("vrfkit release sha256 %s does not match the pinned hash %s", wantHash, vrfkitPinnedSHA256)
	}

	zipRaw, err := httpGetBytes(ctx, client, vrfkitWinZipURL, 128*1024*1024)
	if err != nil {
		return "", fmt.Errorf("download vrfkit archive: %w", err)
	}
	sum := sha256.Sum256(zipRaw)
	gotHash := hex.EncodeToString(sum[:])
	if gotHash != wantHash {
		return "", fmt.Errorf("vrfkit sha256 mismatch: want %s, got %s", wantHash, gotHash)
	}

	zr, err := zip.NewReader(bytes.NewReader(zipRaw), int64(len(zipRaw)))
	if err != nil {
		return "", fmt.Errorf("open vrfkit zip: %w", err)
	}
	for _, f := range zr.File {
		if !strings.EqualFold(filepath.Base(f.Name), "vrfkit.exe") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		binBytes, readErr := io.ReadAll(rc)
		_ = rc.Close()
		if readErr != nil {
			return "", readErr
		}
		if err := writeAtomic(destPath, binBytes); err != nil {
			return "", err
		}
		// Record the binary's own hash next to it so later runs can detect
		// tampering without re-downloading the release manifest.
		if err := recordInstalledVRFKitHash(destPath, binBytes); err != nil {
			return "", err
		}
		return destPath, nil
	}
	return "", fmt.Errorf("vrfkit.exe not found in downloaded archive")
}

// recordInstalledVRFKitHash writes the sidecar verifyInstalledVRFKit compares
// against: the SHA-256 of the binary itself, not of the archive it came from.
func recordInstalledVRFKitHash(binPath string, binBytes []byte) error {
	sum := sha256.Sum256(binBytes)
	return writeAtomic(binPath+".sha256", []byte(hex.EncodeToString(sum[:])+"\n"))
}

// verifyInstalledVRFKit re-verifies a binary this app installed: when a recorded
// hash exists the installed bytes must hash to the same value.
func verifyInstalledVRFKit(bin string) error {
	recorded, err := os.ReadFile(bin + ".sha256")
	if err != nil || len(strings.TrimSpace(string(recorded))) == 0 {
		return nil
	}
	want := strings.TrimSpace(string(recorded))
	data, err := os.ReadFile(bin)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != want {
		return fmt.Errorf("installed vrfkit binary hash mismatch (want %s): delete %s and retry", want, bin)
	}
	return nil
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
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBytes))
}
