package vod

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sitne/vlreplay/internal/procutil"
	"github.com/sitne/vlreplay/internal/videoexport"
)

// Tool names as they appear on PATH and in errors.
const (
	toolYTDLP  = "yt-dlp"
	toolFFmpeg = "ffmpeg"
)

// The pinned releases EnsureTools may install. Both are Windows x64 builds, the
// only platform this product ships on; every other platform resolves the tools
// from PATH and fails closed when they are missing.
//
// The hashes are the release artifacts' own SHA-256:
//   - yt-dlp.exe 2026.11.23: matches the SHA2-256SUMS published with the release.
//   - ffmpeg 9.1 essentials (GyanD/codexffmpeg): hash of the zip, verified by
//     hashing the downloaded archive. The extracted ffmpeg.exe has its own hash
//     recorded beside it on install (see ensureInstalled).
//
// A release asset can be replaced by a compromised upstream account; the pin is
// what turns that into a loud failure instead of a silently swapped binary.
const (
	ytdlpVersion      = "2026.11.23"
	ytdlpDownloadURL  = "https://github.com/yt-dlp/yt-dlp/releases/download/" + ytdlpVersion + "/yt-dlp.exe"
	ytdlpPinnedSHA256 = "622ed48023cac1daa52a3bf3a6ac38f03514de214b5f0fa069389fd0f6d17e5c"

	ffmpegVersion       = "9.1"
	ffmpegDownloadURL   = "https://github.com/GyanD/codexffmpeg/releases/download/" + ffmpegVersion + "/ffmpeg-" + ffmpegVersion + "-essentials_build.zip"
	ffmpegPinnedSHA256  = "b9bbbb3acece000cbeec994f856649354e52c773807841e78908374b24d658fd"
	ffmpegArchiveMember = "ffmpeg.exe" // installed from any directory in the archive

	// hashSidecarSuffix is appended to an installed tool's path; it records the
	// hash of the installed bytes (not of the archive they came from).
	hashSidecarSuffix = ".sha256"

	// toolDownloadTimeout bounds one tool download.
	toolDownloadTimeout = 10 * time.Minute
	// toolVersionTimeout bounds one `<tool> --version` probe. A binary that
	// cannot answer within it is reported as unknown, not as missing.
	toolVersionTimeout = 10 * time.Second
)

// probeToolVersion runs `<path> --version` and returns its first line. It is a
// variable so tests can pin a version string without executing a binary.
var probeToolVersion = func(ctx context.Context, path string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, toolVersionTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, "--version")
	procutil.HideWindow(cmd)
	cmd.Env = sanitizedChildEnv(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(line), nil
}

// Tools are the absolute paths of the external programs the frame pipeline
// runs. Resolve them with EnsureTools and pass the result to ExtractFrames.
type Tools struct {
	// YTDLP is the yt-dlp executable.
	YTDLP string
	// FFmpeg is the ffmpeg executable.
	FFmpeg string
	// Warnings are recoverable resolution notes: a PATH yt-dlp older than the
	// pinned release whose managed copy was substituted, or a version that
	// could not be compared. The tools are usable; the caller should show the
	// note.
	Warnings []string
}

// artifact describes one executable EnsureTools may install into
// <DataDir>/bin. It is a value rather than a set of globals so the install
// tests can point it at httptest without touching the production pins.
type artifact struct {
	// name is the tool name used in messages ("yt-dlp").
	name string
	// version is the pinned upstream version, for messages.
	version string
	// url is the immutable release asset.
	url string
	// sha256 is the lowercase hex SHA-256 of that asset. Empty disables the
	// download: EnsureTools fails closed rather than install an unverified
	// binary.
	sha256 string
	// binName is the installed file name ("yt-dlp.exe").
	binName string
	// member is the base name of the zip entry to install, matched
	// case-insensitively at any depth. Empty means the download is the binary.
	member string
	// maxBytes caps both the download and the extracted member.
	maxBytes int64
}

var (
	pinnedYTDLP = artifact{
		name:     toolYTDLP,
		version:  ytdlpVersion,
		url:      ytdlpDownloadURL,
		sha256:   ytdlpPinnedSHA256,
		binName:  binaryName(toolYTDLP),
		maxBytes: 64 << 20,
	}
	pinnedFFmpeg = artifact{
		name:     toolFFmpeg,
		version:  ffmpegVersion,
		url:      ffmpegDownloadURL,
		sha256:   ffmpegPinnedSHA256,
		binName:  binaryName(toolFFmpeg),
		member:   ffmpegArchiveMember,
		maxBytes: 256 << 20,
	}

	// installMu serialises first-use installs inside this process so two
	// callers cannot race the same target file.
	installMu sync.Mutex
)

// binaryName returns the tool's file name on this platform.
func binaryName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// pinnedArtifact returns the installable artifact for a tool on this platform.
// The pinned builds are Windows binaries, so other platforms get an empty
// artifact: EnsureTools then reports ErrPinMissing instead of installing a
// Windows executable on Linux or macOS.
func pinnedArtifact(name string) artifact {
	if runtime.GOOS != "windows" {
		return artifact{name: name, binName: binaryName(name)}
	}
	switch name {
	case toolYTDLP:
		return pinnedYTDLP
	case toolFFmpeg:
		return pinnedFFmpeg
	}
	return artifact{name: name, binName: binaryName(name)}
}

// EnsureTools resolves yt-dlp and ffmpeg, installing a pinned copy of either
// into <dataDir>/bin when it is missing.
//
// PATH wins while it is current: a yt-dlp at or above the pinned release is
// used as-is, so a user who updates the tool keeps their copy and the app never
// shadows a working install. A PATH yt-dlp older than the pin is replaced by
// the managed build (installed on first use), because yt-dlp's extractors go
// stale within weeks and an old build fails the download with HTTP 403. A
// version that cannot be read is kept with a warning instead: a wrapper script
// or a fork is not proof that the binary is unusable.
//
// A tool that is neither on PATH nor installed is downloaded only when its
// compiled-in pin is non-empty; the download is hashed before anything is
// written, and the installed copy is re-verified on every later call.
func EnsureTools(ctx context.Context, dataDir string) (Tools, error) {
	if err := ctx.Err(); err != nil {
		return Tools{}, err
	}
	client := &http.Client{Timeout: toolDownloadTimeout}

	var tools Tools
	if path, err := exec.LookPath(toolYTDLP); err == nil {
		managed, warning, err := preferPinnedYTDLP(ctx, dataDir, path, client)
		if err != nil {
			return Tools{}, fmt.Errorf("vod: %s: %w", toolYTDLP, err)
		}
		tools.YTDLP = path
		if managed != "" {
			tools.YTDLP = managed
		}
		if warning != "" {
			tools.Warnings = append(tools.Warnings, warning)
		}
	} else {
		path, err := ensureInstalled(ctx, dataDir, pinnedArtifact(toolYTDLP), client)
		if err != nil {
			return Tools{}, fmt.Errorf("vod: %s: %w", toolYTDLP, err)
		}
		tools.YTDLP = path
	}
	// Reuse the encoder's discovery so the export dialog and the VOD pipeline
	// never disagree about which ffmpeg is installed.
	if path := videoexport.FindFFmpeg(); path != "" {
		tools.FFmpeg = path
	} else {
		path, err := ensureInstalled(ctx, dataDir, pinnedArtifact(toolFFmpeg), client)
		if err != nil {
			return Tools{}, fmt.Errorf("vod: %s: %w", toolFFmpeg, err)
		}
		tools.FFmpeg = path
	}
	return tools, nil
}

// preferPinnedYTDLP decides between the PATH yt-dlp and the managed pinned one.
// It returns the managed path when the PATH build is older than the pin, an
// empty path when PATH should be used, and the warning to record either way.
//
// A build at or above the pin is kept silently. An older build is replaced by
// the managed copy; when this platform has no installable pin but a managed
// copy already exists it is used, and when neither is possible PATH is kept
// with a warning that says the build is old. An unreadable or unparsable
// version keeps PATH and only warns.
func preferPinnedYTDLP(ctx context.Context, dataDir, path string, client *http.Client) (string, string, error) {
	version, err := probeToolVersion(ctx, path)
	if err != nil {
		return "", fmt.Sprintf("cannot read the PATH yt-dlp version (%v); using %s as-is (pinned %s)",
			err, path, ytdlpVersion), nil
	}
	cmp, ok := compareToolVersions(version, ytdlpVersion)
	if !ok {
		return "", fmt.Sprintf("PATH yt-dlp reports version %q, which cannot be compared with the pinned %s; using it as-is",
			version, ytdlpVersion), nil
	}
	if cmp >= 0 {
		return "", "", nil
	}
	managed, installErr := ensureInstalled(ctx, dataDir, pinnedArtifact(toolYTDLP), client)
	if installErr == nil {
		return managed, fmt.Sprintf("PATH yt-dlp %s is older than the pinned %s; using the managed build %s",
			version, ytdlpVersion, managed), nil
	}
	if errors.Is(installErr, ErrPinMissing) {
		return "", fmt.Sprintf("PATH yt-dlp %s is older than the pinned %s and no managed build can be installed on this platform; update yt-dlp if the download fails",
			version, ytdlpVersion), nil
	}
	return "", "", installErr
}

// compareToolVersions compares two dotted numeric versions such as "2026.11.23".
// It reports -1 when a is older, 0 when equal and 1 when newer. ok is false when
// either string is not a dotted numeric version; a caller must then keep the
// binary it has instead of guessing.
func compareToolVersions(a, b string) (int, bool) {
	as, aok := splitToolVersion(a)
	bs, bok := splitToolVersion(b)
	if !aok || !bok {
		return 0, false
	}
	for i := 0; i < len(as) || i < len(bs); i++ {
		av, bv := 0, 0
		if i < len(as) {
			av = as[i]
		}
		if i < len(bs) {
			bv = bs[i]
		}
		switch {
		case av < bv:
			return -1, true
		case av > bv:
			return 1, true
		}
	}
	return 0, true
}

// splitToolVersion turns "2026.11.23" into [2026, 11, 23]. An empty component or
// a non-numeric one (a "nightly" build name, a wrapper's extra text) makes the
// version uncomparable.
func splitToolVersion(raw string) ([]int, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, false
	}
	parts := strings.Split(trimmed, ".")
	out := make([]int, 0, len(parts))
	for _, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// ensureInstalled returns <dataDir>/bin/<binName>, installing art first when
// it is missing. An existing copy is verified against its recorded hash; a
// missing pin refuses the download before any request is made.
func ensureInstalled(ctx context.Context, dataDir string, art artifact, client *http.Client) (string, error) {
	if art.name == "" || art.binName == "" {
		return "", fmt.Errorf("%w: unknown tool", ErrToolNotFound)
	}
	if strings.TrimSpace(dataDir) == "" {
		return "", fmt.Errorf("%w: %s is not on PATH and no data directory is configured to install it",
			ErrToolNotFound, art.name)
	}
	dest := filepath.Join(dataDir, "bin", art.binName)
	if path, ok, err := existingInstall(dest); err != nil {
		return "", err
	} else if ok {
		return path, nil
	}

	if strings.TrimSpace(art.url) == "" || strings.TrimSpace(art.sha256) == "" {
		return "", fmt.Errorf("%w: no pinned %s release can be installed automatically; put %s on PATH",
			ErrPinMissing, art.name, art.name)
	}

	installMu.Lock()
	defer installMu.Unlock()
	// Another goroutine may have installed it while this one waited.
	if path, ok, err := existingInstall(dest); err != nil {
		return "", err
	} else if ok {
		return path, nil
	}

	archive, err := httpGet(ctx, client, art.url, art.maxBytes)
	if err != nil {
		return "", fmt.Errorf("download %s %s: %w", art.name, art.version, err)
	}
	if err := verifySHA256(archive, art.sha256, art.name+" "+art.version); err != nil {
		return "", err
	}
	binary, err := archiveBinary(archive, art)
	if err != nil {
		return "", err
	}
	if err := writeAtomic(dest, binary, 0o755); err != nil {
		return "", err
	}
	// Record the installed file's own hash. The archive pin does not describe
	// the extracted binary (the ffmpeg zip wraps ffmpeg.exe), and writing the
	// archive hash here would make every later run fail its verification.
	if err := recordHash(dest, binary); err != nil {
		// An install that cannot be re-verified later must not stay behind,
		// otherwise the next call would trust it unsupervised.
		_ = os.Remove(dest)
		return "", err
	}
	return dest, nil
}

// existingInstall checks an already installed tool and reports whether it can
// be used.
func existingInstall(dest string) (string, bool, error) {
	info, err := os.Stat(dest)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("inspect %s: %w", dest, err)
	}
	if info.IsDir() {
		return "", false, fmt.Errorf("%s is a directory, not a tool", dest)
	}
	if err := verifyInstalled(dest); err != nil {
		return "", false, err
	}
	return dest, true, nil
}

// verifyInstalled re-hashes a tool this app installed. A missing sidecar means
// the file was placed there by hand, which is not ours to reject.
func verifyInstalled(path string) error {
	recorded, err := os.ReadFile(path + hashSidecarSuffix)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", path+hashSidecarSuffix, err)
	}
	want := strings.ToLower(strings.TrimSpace(string(recorded)))
	if want == "" {
		return nil
	}
	got, err := fileSHA256(path)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("%w: installed %s changed since it was verified; delete %s and retry",
			ErrChecksumMismatch, filepath.Base(path), path)
	}
	return nil
}

// recordHash writes the SHA-256 of an installed binary beside it.
func recordHash(path string, data []byte) error {
	sum := sha256.Sum256(data)
	return writeAtomic(path+hashSidecarSuffix, []byte(hex.EncodeToString(sum[:])+"\n"), 0o644)
}

// archiveBinary returns the executable inside a verified download: either the
// download itself or one member of the release zip.
func archiveBinary(archive []byte, art artifact) ([]byte, error) {
	if art.member == "" {
		return archive, nil
	}
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("open %s %s archive: %w", art.name, art.version, err)
	}
	want := strings.ToLower(art.member)
	for _, file := range zr.File {
		name := strings.ReplaceAll(file.Name, "\\", "/")
		if !strings.EqualFold(filepath.Base(name), want) {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("open %s in %s archive: %w", file.Name, art.name, err)
		}
		data, readErr := io.ReadAll(io.LimitReader(rc, art.maxBytes+1))
		closeErr := rc.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read %s from %s archive: %w", file.Name, art.name, readErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close %s in %s archive: %w", file.Name, art.name, closeErr)
		}
		if int64(len(data)) > art.maxBytes {
			return nil, fmt.Errorf("%s in %s archive exceeds %d bytes", file.Name, art.name, art.maxBytes)
		}
		return data, nil
	}
	return nil, fmt.Errorf("%s %s archive does not contain %s", art.name, art.version, art.member)
}

// httpGet fetches url with a hard size cap.
func httpGet(ctx context.Context, client *http.Client, url string, maxBytes int64) ([]byte, error) {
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

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func compareSHA256(sum [sha256.Size]byte, wantHex, label string) error {
	want := strings.ToLower(strings.TrimSpace(wantHex))
	got := hex.EncodeToString(sum[:])
	if got != want {
		return fmt.Errorf("%w: %s has SHA-256 %s, want %s; delete the download and retry",
			ErrChecksumMismatch, label, got, want)
	}
	return nil
}

// writeAtomic writes data to path through a temporary file in the same
// directory, so a partial download can never be mistaken for an installed
// tool.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".vod-tool-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close %s: %w", tmpName, err)
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return fmt.Errorf("chmod %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("install %s: %w", path, err)
	}
	return nil
}
