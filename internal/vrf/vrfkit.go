// Package vrf implements a Pure Go .vrf -> 2D ReplayBundle pipeline driven by
// the vrfkit Rust CLI (vrfkit validate + vrfkit export -> Parquet -> bundle).
// This removes the Python / uv / vlrr runtime dependency for .vrf ingestion.
package vrf

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/procutil"
)

var nonSafeStemRe = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// expectedVRFKitVersion is the vrfkit release the Parquet schema contract and
// every extractor in this package are pinned to. Override with
// VRFKIT_EXPECTED_VERSION only after verifying the export schema still matches.
const expectedVRFKitVersion = "0.7.0"

// FindVRFKit locates the vrfkit binary without requiring Python or uv.
//
// Search order (trusted locations only; the current working directory is
// deliberately NOT consulted, so opening a .vrf from an attacker-controlled
// folder cannot execute a vrfkit.exe dropped beside it):
//  1. VRFKIT_BIN environment variable
//  2. <DataDir>/bin (where EnsureVRFKit installs the verified download)
//  3. Next to the running executable (or its resources/ directory)
//  4. Sibling VLRR_ROOT_DIR/vendor/vrfkit/target/release/
//  5. System PATH
func FindVRFKit(paths config.Paths) string {
	exeName := "vrfkit"
	if runtime.GOOS == "windows" {
		exeName = "vrfkit.exe"
	}

	if env := strings.TrimSpace(os.Getenv("VRFKIT_BIN")); env != "" {
		if st, err := os.Stat(env); err == nil && !st.IsDir() {
			return env
		}
	}

	var candidates []string
	if paths.DataDir != "" {
		candidates = append(candidates, filepath.Join(paths.DataDir, "bin", exeName))
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, exeName),
			filepath.Join(dir, "resources", exeName),
		)
	}
	if paths.VLRRRootDir != "" {
		candidates = append(candidates,
			filepath.Join(paths.VLRRRootDir, "vendor", "vrfkit", "target", "release", exeName),
		)
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	if p, err := exec.LookPath(exeName); err == nil {
		return p
	}
	return ""
}

// versionRe extracts a semantic version from `vrfkit --version` output
// ("vrfkit 0.7.0").
var versionRe = regexp.MustCompile(`(\d+\.\d+\.\d+)`)

// VRFKitVersion runs `vrfkit --version` and returns the bare version string.
func VRFKitVersion(ctx context.Context, bin string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--version")
	procutil.HideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("vrfkit --version failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	m := versionRe.FindStringSubmatch(string(out))
	if len(m) != 2 {
		return "", fmt.Errorf("vrfkit --version returned an unrecognised version: %q", strings.TrimSpace(string(out)))
	}
	return m[1], nil
}

// CheckVRFKitVersion refuses to run an unpinned vrfkit: every Parquet schema and
// field-name assumption in this package is pinned to expectedVRFKitVersion, so a
// newer/older binary would otherwise silently misparse.
func CheckVRFKitVersion(ctx context.Context, bin string) error {
	want := expectedVRFKitVersion
	overridden := false
	if env := strings.TrimSpace(os.Getenv("VRFKIT_EXPECTED_VERSION")); env != "" {
		want = strings.TrimPrefix(env, "v")
		overridden = true
	}
	got, err := VRFKitVersion(ctx, bin)
	if err != nil {
		return err
	}
	if got != want {
		if overridden {
			// The operator explicitly accepted the risk; the strict table
			// contract still runs, and the emit message notes the mismatch.
			fmt.Fprintf(os.Stderr, "vrf: using vrfkit %s (expected %s, overridden by VRFKIT_EXPECTED_VERSION)\n", got, want)
			return nil
		}
		return fmt.Errorf("vrfkit %s is not supported (need %s); set VRFKIT_EXPECTED_VERSION only after verifying the export schema", got, want)
	}
	return nil
}

// ComputeReplayID matches vlrr's compute_replay_id: stem + 8-hex SHA-256 of
// file size plus the first and last 64 KiB of the .vrf file.
func ComputeReplayID(vrfPath string) (string, error) {
	f, err := os.Open(vrfPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	var sizeBuf [8]byte
	binary.LittleEndian.PutUint64(sizeBuf[:], uint64(st.Size()))
	h.Write(sizeBuf[:])

	buf := make([]byte, 65536)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	h.Write(buf[:n])
	if st.Size() > 65536 {
		if _, err := f.Seek(st.Size()-65536, io.SeekStart); err == nil {
			n2, err2 := io.ReadFull(f, buf)
			if err2 == nil || errors.Is(err2, io.EOF) || errors.Is(err2, io.ErrUnexpectedEOF) {
				h.Write(buf[:n2])
			}
		}
	}

	stem := strings.TrimSuffix(filepath.Base(vrfPath), filepath.Ext(vrfPath))
	safeStem := nonSafeStemRe.ReplaceAllString(stem, "_")
	if len(safeStem) > 40 {
		safeStem = safeStem[:40]
	}
	if safeStem == "" {
		safeStem = "replay"
	}
	return fmt.Sprintf("%s-%s", safeStem, hex.EncodeToString(h.Sum(nil))[:8]), nil
}

// RunVRFKitExport runs `vrfkit validate` and `vrfkit export --checkpoints` into
// exportDir. Validation failures (exit 1) are tolerated exactly like vlrr: the
// export is still attempted, and only exit >= 2 is fatal.
func RunVRFKitExport(ctx context.Context, vrfkitBin, vrfPath, exportDir string, onProgress func(float64, string)) error {
	if onProgress != nil {
		onProgress(0.08, "vrfkit で .vrf ファイルを検証しています...")
	}
	valCmd := exec.CommandContext(ctx, vrfkitBin, "validate", vrfPath)
	procutil.HideWindow(valCmd)
	valOut, err := valCmd.CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() >= 2 {
			msg := strings.TrimSpace(string(valOut))
			if msg == "" {
				msg = err.Error()
			}
			return fmt.Errorf("vrfkit validate failed: %s", msg)
		}
	}

	if onProgress != nil {
		onProgress(0.18, "vrfkit でリプレイデータを抽出しています...")
	}
	stageDir := exportDir + ".tmp"
	_ = os.RemoveAll(stageDir)
	if err := os.MkdirAll(filepath.Dir(exportDir), 0o755); err != nil {
		return err
	}

	expCmd := exec.CommandContext(ctx, vrfkitBin, "export", vrfPath, "--out", stageDir, "--checkpoints")
	procutil.HideWindow(expCmd)
	if out, err := expCmd.CombinedOutput(); err != nil {
		_ = os.RemoveAll(stageDir)
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("vrfkit export failed: %s", msg)
	}

	if err := requireTables(stageDir); err != nil {
		_ = os.RemoveAll(stageDir)
		return err
	}
	if st, err := os.Stat(filepath.Join(stageDir, "manifest.json")); err != nil || st.IsDir() {
		_ = os.RemoveAll(stageDir)
		return fmt.Errorf("vrfkit export missing required file: manifest.json")
	}
	// Mark the export complete only after every table is present.
	if err := writeAtomic(filepath.Join(stageDir, ".complete"), []byte("ok")); err != nil {
		_ = os.RemoveAll(stageDir)
		return err
	}
	_ = os.RemoveAll(exportDir)
	if err := os.Rename(stageDir, exportDir); err != nil {
		_ = os.RemoveAll(stageDir)
		return err
	}
	return nil
}
