package vod

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sitne/vlreplay/internal/videoexport"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// serve starts a test download server and counts the requests it answers.
func serve(t *testing.T, status int, payload []byte) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write(payload)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func testArtifact(url, hash string) artifact {
	return artifact{
		name:     toolYTDLP,
		version:  "test",
		url:      url,
		sha256:   hash,
		binName:  binaryName(toolYTDLP),
		maxBytes: 1 << 20,
	}
}

func zipBytes(t *testing.T, members map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range members {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			t.Fatalf("create zip member: %v", err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("write zip member: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestEnsureToolsUsesPATH(t *testing.T) {
	binDir := t.TempDir()
	wantYTDLP := filepath.Join(binDir, binaryName(toolYTDLP))
	wantFFmpeg := filepath.Join(binDir, binaryName(toolFFmpeg))
	for _, path := range []string{wantYTDLP, wantFFmpeg} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatalf("write fake tool: %v", err)
		}
	}
	// Only the fake directory is searchable, so the CI image's real ffmpeg
	// cannot leak in and the download path cannot be reached.
	t.Setenv("PATH", binDir)
	if _, err := exec.LookPath(toolYTDLP); err != nil {
		t.Fatalf("test setup: %v", err)
	}

	dataDir := t.TempDir()
	tools, err := EnsureTools(context.Background(), dataDir)
	if err != nil {
		t.Fatalf("EnsureTools: %v", err)
	}
	if tools.YTDLP != wantYTDLP {
		t.Errorf("YTDLP = %q, want the PATH entry %q", tools.YTDLP, wantYTDLP)
	}
	if tools.FFmpeg != wantFFmpeg {
		t.Errorf("FFmpeg = %q, want the PATH entry %q", tools.FFmpeg, wantFFmpeg)
	}
	if names := dirEntries(t, filepath.Join(dataDir, "bin")); len(names) != 0 {
		t.Errorf("PATH resolution must not install anything, found %v", names)
	}
}

// fakePATH points PATH at a directory holding fake yt-dlp and ffmpeg binaries,
// so EnsureTools resolves both without touching the network or the host's
// installs. It returns the two paths.
func fakePATH(t *testing.T) (ytdlp, ffmpeg string) {
	t.Helper()
	binDir := t.TempDir()
	ytdlp = filepath.Join(binDir, binaryName(toolYTDLP))
	ffmpeg = filepath.Join(binDir, binaryName(toolFFmpeg))
	for _, path := range []string{ytdlp, ffmpeg} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatalf("write fake tool: %v", err)
		}
	}
	t.Setenv("PATH", binDir)
	return ytdlp, ffmpeg
}

// stubToolVersion pins the `<tool> --version` probe for one test.
func stubToolVersion(t *testing.T, version string, probeErr error) {
	t.Helper()
	previous := probeToolVersion
	probeToolVersion = func(context.Context, string) (string, error) {
		return version, probeErr
	}
	t.Cleanup(func() { probeToolVersion = previous })
}

// installManagedYTDLP places a managed copy at <dataDir>/bin/<name>, the way a
// previous run would have left it, and returns its path.
func installManagedYTDLP(t *testing.T, dataDir string) string {
	t.Helper()
	path := filepath.Join(dataDir, "bin", binaryName(toolYTDLP))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create managed bin dir: %v", err)
	}
	if err := os.WriteFile(path, []byte("managed yt-dlp"), 0o755); err != nil {
		t.Fatalf("write managed yt-dlp: %v", err)
	}
	return path
}

// TestCompareToolVersions pins the dotted-numeric comparison the yt-dlp check
// depends on, including the cases it must refuse to compare.
func TestCompareToolVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
		ok   bool
	}{
		{"2026.11.23", "2026.11.23", 0, true},
		{"2026.11.22", "2026.11.23", -1, true},
		{"2026.12.01", "2026.11.23", 1, true},
		{"2025.1.1", "2026.11.23", -1, true},
		{"2026.11.23.120000", "2026.11.23", 1, true},
		{"", "2026.11.23", 0, false},
		{"nightly", "2026.11.23", 0, false},
		{"2026.11.23-rc1", "2026.11.23", 0, false},
	}
	for _, tc := range cases {
		got, ok := compareToolVersions(tc.a, tc.b)
		if got != tc.want || ok != tc.ok {
			t.Errorf("compareToolVersions(%q, %q) = (%d, %v), want (%d, %v)",
				tc.a, tc.b, got, ok, tc.want, tc.ok)
		}
	}
}

// TestEnsureToolsPrefersTheManagedYTDLPWhenPATHIsOld is the real-VOD fix: a
// PATH yt-dlp older than the pin answers YouTube with HTTP 403, so the managed
// pinned build is used instead and the substitution is reported.
func TestEnsureToolsPrefersTheManagedYTDLPWhenPATHIsOld(t *testing.T) {
	fakePATH(t)
	dataDir := t.TempDir()
	managed := installManagedYTDLP(t, dataDir)
	stubToolVersion(t, "2024.01.01", nil)

	tools, err := EnsureTools(context.Background(), dataDir)
	if err != nil {
		t.Fatalf("EnsureTools: %v", err)
	}
	if tools.YTDLP != managed {
		t.Fatalf("YTDLP = %q, want the managed build %q", tools.YTDLP, managed)
	}
	if len(tools.Warnings) != 1 || !strings.Contains(tools.Warnings[0], "older than") {
		t.Fatalf("Warnings = %v, want one warning about the old PATH build", tools.Warnings)
	}
	if !strings.Contains(tools.Warnings[0], "2024.01.01") || !strings.Contains(tools.Warnings[0], ytdlpVersion) {
		t.Errorf("warning %q does not name both versions", tools.Warnings[0])
	}
}

// TestEnsureToolsKeepsCurrentPATHYTDLP checks the check is not a takeover: a
// yt-dlp at the pinned version (or newer) keeps working unchanged.
func TestEnsureToolsKeepsCurrentPATHYTDLP(t *testing.T) {
	wantYTDLP, _ := fakePATH(t)
	dataDir := t.TempDir()
	stubToolVersion(t, ytdlpVersion, nil)

	tools, err := EnsureTools(context.Background(), dataDir)
	if err != nil {
		t.Fatalf("EnsureTools: %v", err)
	}
	if tools.YTDLP != wantYTDLP {
		t.Fatalf("YTDLP = %q, want the PATH entry %q", tools.YTDLP, wantYTDLP)
	}
	if len(tools.Warnings) != 0 {
		t.Fatalf("Warnings = %v, want none for a current PATH build", tools.Warnings)
	}
	if names := dirEntries(t, filepath.Join(dataDir, "bin")); len(names) != 0 {
		t.Errorf("a current PATH build must not install anything, found %v", names)
	}
}

// TestEnsureToolsKeepsPATHWhenTheVersionCannotBeRead pins the documented
// fallback: an unreadable version is a warning, not a reason to replace a
// binary that may work.
func TestEnsureToolsKeepsPATHWhenTheVersionCannotBeRead(t *testing.T) {
	wantYTDLP, _ := fakePATH(t)
	stubToolVersion(t, "", errors.New("exec: not a valid application"))

	tools, err := EnsureTools(context.Background(), t.TempDir())
	if err != nil {
		t.Fatalf("EnsureTools: %v", err)
	}
	if tools.YTDLP != wantYTDLP {
		t.Fatalf("YTDLP = %q, want the PATH entry %q", tools.YTDLP, wantYTDLP)
	}
	if len(tools.Warnings) != 1 || !strings.Contains(tools.Warnings[0], "cannot read") {
		t.Fatalf("Warnings = %v, want one unreadable-version warning", tools.Warnings)
	}
}

// TestEnsureToolsKeepsPATHWhenTheVersionIsNotComparable covers a fork or a
// wrapper that prints something other than dotted numbers.
func TestEnsureToolsKeepsPATHWhenTheVersionIsNotComparable(t *testing.T) {
	wantYTDLP, _ := fakePATH(t)
	stubToolVersion(t, "nightly", nil)

	tools, err := EnsureTools(context.Background(), t.TempDir())
	if err != nil {
		t.Fatalf("EnsureTools: %v", err)
	}
	if tools.YTDLP != wantYTDLP {
		t.Fatalf("YTDLP = %q, want the PATH entry %q", tools.YTDLP, wantYTDLP)
	}
	if len(tools.Warnings) != 1 || !strings.Contains(tools.Warnings[0], "cannot be compared") {
		t.Fatalf("Warnings = %v, want one comparison warning", tools.Warnings)
	}
}

func TestEnsureInstalledFailsClosedWithoutPin(t *testing.T) {
	srv, hits := serve(t, http.StatusOK, []byte("unverified binary"))
	dataDir := t.TempDir()
	art := testArtifact(srv.URL, "")

	_, err := ensureInstalled(context.Background(), dataDir, art, srv.Client())
	if !errors.Is(err, ErrPinMissing) {
		t.Fatalf("error = %v, want ErrPinMissing", err)
	}
	if got := hits.Load(); got != 0 {
		t.Errorf("an unpinned tool must not be requested, got %d requests", got)
	}
	if _, statErr := os.Stat(filepath.Join(dataDir, "bin", art.binName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("nothing may be installed without a pin")
	}
}

func TestEnsureInstalledFailsClosedWithoutURL(t *testing.T) {
	art := testArtifact("", sha256Hex([]byte("binary")))
	_, err := ensureInstalled(context.Background(), t.TempDir(), art, http.DefaultClient)
	if !errors.Is(err, ErrPinMissing) {
		t.Fatalf("error = %v, want ErrPinMissing", err)
	}
}

func TestEnsureInstalledDownloadsPinnedBinary(t *testing.T) {
	payload := []byte("#!/bin/sh\necho pinned\n")
	srv, hits := serve(t, http.StatusOK, payload)
	dataDir := t.TempDir()
	art := testArtifact(srv.URL+"/yt-dlp.exe", sha256Hex(payload))

	path, err := ensureInstalled(context.Background(), dataDir, art, srv.Client())
	if err != nil {
		t.Fatalf("ensureInstalled: %v", err)
	}
	wantPath := filepath.Join(dataDir, "bin", art.binName)
	if path != wantPath {
		t.Fatalf("path = %q, want %q", path, wantPath)
	}
	installed, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read installed tool: %v", err)
	}
	if !bytes.Equal(installed, payload) {
		t.Errorf("installed bytes != downloaded bytes")
	}
	sidecar, err := os.ReadFile(path + hashSidecarSuffix)
	if err != nil {
		t.Fatalf("read sidecar: %v", err)
	}
	if got := strings.TrimSpace(string(sidecar)); got != sha256Hex(payload) {
		t.Errorf("sidecar = %q, want the installed binary's hash %q", got, sha256Hex(payload))
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o100 == 0 {
			t.Errorf("installed tool is not executable: %v", info.Mode())
		}
	}
	// No staging file may survive the install.
	for _, name := range dirEntries(t, filepath.Join(dataDir, "bin")) {
		if strings.HasSuffix(name, ".tmp") {
			t.Errorf("temporary download %q survived the install", name)
		}
	}

	// A second resolve verifies the installed copy instead of downloading it
	// again.
	path2, err := ensureInstalled(context.Background(), dataDir, art, srv.Client())
	if err != nil {
		t.Fatalf("second ensureInstalled: %v", err)
	}
	if path2 != path {
		t.Errorf("second resolve = %q, want %q", path2, path)
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("the tool was downloaded %d times, want 1", got)
	}
}

func TestEnsureInstalledRejectsChecksumMismatch(t *testing.T) {
	payload := []byte("swapped binary")
	srv, _ := serve(t, http.StatusOK, payload)
	dataDir := t.TempDir()
	art := testArtifact(srv.URL, sha256Hex([]byte("the binary we pinned")))

	_, err := ensureInstalled(context.Background(), dataDir, art, srv.Client())
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("error = %v, want ErrChecksumMismatch", err)
	}
	binDir := filepath.Join(dataDir, "bin")
	if names := dirEntries(t, binDir); len(names) != 0 {
		t.Errorf("a rejected download must leave nothing behind, found %v", names)
	}
}

func TestEnsureInstalledRejectsOversizedDownload(t *testing.T) {
	srv, _ := serve(t, http.StatusOK, bytes.Repeat([]byte("x"), 4096))
	art := testArtifact(srv.URL, sha256Hex(nil))
	art.maxBytes = 1024

	_, err := ensureInstalled(context.Background(), t.TempDir(), art, srv.Client())
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("error = %v, want a size-limit failure", err)
	}
}

func TestEnsureInstalledExtractsZipMember(t *testing.T) {
	want := []byte("MZ fake ffmpeg")
	archive := zipBytes(t, map[string][]byte{
		"ffmpeg-9.1-essentials_build/bin/ffmpeg.exe":  want,
		"ffmpeg-9.1-essentials_build/bin/ffprobe.exe": []byte("MZ fake ffprobe"),
	})
	srv, _ := serve(t, http.StatusOK, archive)
	dataDir := t.TempDir()
	art := testArtifact(srv.URL, sha256Hex(archive))
	art.name = toolFFmpeg
	art.binName = binaryName(toolFFmpeg)
	art.member = ffmpegArchiveMember

	path, err := ensureInstalled(context.Background(), dataDir, art, srv.Client())
	if err != nil {
		t.Fatalf("ensureInstalled: %v", err)
	}
	installed, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read installed tool: %v", err)
	}
	if !bytes.Equal(installed, want) {
		t.Errorf("installed the wrong archive member")
	}
	// The sidecar must describe the extracted binary, not the archive: storing
	// the archive hash here made every later run fail its verification (the
	// same bug the vrfkit installer had).
	sidecar, err := os.ReadFile(path + hashSidecarSuffix)
	if err != nil {
		t.Fatalf("read sidecar: %v", err)
	}
	if got := strings.TrimSpace(string(sidecar)); got != sha256Hex(want) {
		t.Errorf("sidecar = %q, want the extracted binary's hash %q", got, sha256Hex(want))
	}
	if names := dirEntries(t, filepath.Dir(path)); len(names) != 2 {
		t.Errorf("only the tool and its sidecar may be installed, found %v", names)
	}
}

func TestEnsureInstalledRejectsArchiveWithoutMember(t *testing.T) {
	archive := zipBytes(t, map[string][]byte{"bin/ffprobe.exe": []byte("MZ")})
	srv, _ := serve(t, http.StatusOK, archive)
	art := testArtifact(srv.URL, sha256Hex(archive))
	art.member = ffmpegArchiveMember

	_, err := ensureInstalled(context.Background(), t.TempDir(), art, srv.Client())
	if err == nil || !strings.Contains(err.Error(), "does not contain") {
		t.Fatalf("error = %v, want a missing-member failure", err)
	}
}

func TestEnsureInstalledVerifiesExistingCopy(t *testing.T) {
	payload := []byte("installed binary")
	art := testArtifact("http://127.0.0.1:1/should-not-be-called", sha256Hex(payload))
	dataDir := t.TempDir()
	dest := filepath.Join(dataDir, "bin", art.binName)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, payload, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest+hashSidecarSuffix, []byte(sha256Hex(payload)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	path, err := ensureInstalled(context.Background(), dataDir, art, http.DefaultClient)
	if err != nil {
		t.Fatalf("ensureInstalled: %v", err)
	}
	if path != dest {
		t.Fatalf("path = %q, want the installed %q", path, dest)
	}

	// A hand-placed tool without a sidecar is accepted (the app did not
	// install it, so it has no hash to compare against).
	if err := os.Remove(dest + hashSidecarSuffix); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureInstalled(context.Background(), dataDir, art, http.DefaultClient); err != nil {
		t.Fatalf("a tool without a sidecar must be accepted: %v", err)
	}

	// A tampered file is rejected, not silently re-downloaded.
	if err := os.WriteFile(dest+hashSidecarSuffix, []byte(sha256Hex(payload)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("tampered!"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureInstalled(context.Background(), dataDir, art, http.DefaultClient); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("error = %v, want ErrChecksumMismatch", err)
	}
}

func TestEnsureInstalledRequiresDataDir(t *testing.T) {
	art := testArtifact("http://127.0.0.1:1/tool", sha256Hex([]byte("x")))
	for _, dataDir := range []string{"", "   "} {
		if _, err := ensureInstalled(context.Background(), dataDir, art, http.DefaultClient); !errors.Is(err, ErrToolNotFound) {
			t.Errorf("ensureInstalled(%q) = %v, want ErrToolNotFound", dataDir, err)
		}
	}
}

func TestPinnedArtifactsAreVerifiable(t *testing.T) {
	for _, art := range []artifact{pinnedYTDLP, pinnedFFmpeg} {
		if len(art.sha256) != sha256.Size*2 {
			t.Errorf("%s pin %q is not a SHA-256 hex digest", art.name, art.sha256)
		}
		if art.sha256 != strings.ToLower(art.sha256) {
			t.Errorf("%s pin must be lowercase hex", art.name)
		}
		if art.url == "" || !strings.HasPrefix(art.url, "https://github.com/") {
			t.Errorf("%s url %q is not a GitHub release asset", art.name, art.url)
		}
		if !strings.Contains(art.url, art.version) {
			t.Errorf("%s url %q does not name the pinned version %q", art.name, art.url, art.version)
		}
		if art.name == toolFFmpeg && art.member == "" {
			t.Errorf("the ffmpeg artifact must name the archive member to install")
		}
	}
}

func TestPinnedArtifactIsWindowsOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		if got := pinnedArtifact(toolYTDLP); got != pinnedYTDLP {
			t.Errorf("pinnedArtifact(yt-dlp) = %+v, want the pinned release", got)
		}
		return
	}
	// The pinned builds are Windows executables; other platforms must fall
	// back to PATH and fail closed instead of installing a .exe.
	for _, name := range []string{toolYTDLP, toolFFmpeg} {
		art := pinnedArtifact(name)
		if art.url != "" || art.sha256 != "" {
			t.Errorf("%s is offered for install on %s: %+v", name, runtime.GOOS, art)
		}
	}
}

func TestFindFFmpegIsSharedWithTheExporter(t *testing.T) {
	// The VOD pipeline and the export encoder must resolve the same binary.
	binDir := t.TempDir()
	ffmpeg := filepath.Join(binDir, binaryName(toolFFmpeg))
	if err := os.WriteFile(ffmpeg, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	if got := videoexport.FindFFmpeg(); got != ffmpeg {
		t.Fatalf("videoexport.FindFFmpeg() = %q, want %q", got, ffmpeg)
	}
}
