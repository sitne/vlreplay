package videoexport

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// requireFFmpeg skips the calling test when ffmpeg is not installed.
func requireFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not on PATH")
	}
}

// solidJPEG renders one solid-colour JPEG frame at the given size.
func solidJPEG(t *testing.T, width, height int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("jpeg.Encode failed: %v", err)
	}
	return buf.Bytes()
}

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	mgr := NewManager(filepath.Join(t.TempDir(), "exports"))
	t.Cleanup(mgr.Shutdown)
	return mgr
}

func TestCapabilities(t *testing.T) {
	mgr := newTestManager(t)
	caps := mgr.Capabilities()

	if caps.MaxBatchBytes != 16*1024*1024 {
		t.Fatalf("unexpected maxBatchBytes: %d", caps.MaxBatchBytes)
	}
	if len(caps.Sizes) != 3 {
		t.Fatalf("expected 3 sizes, got %+v", caps.Sizes)
	}
	wantSizes := []Size{{1080, 1080}, {1280, 720}, {1920, 1080}}
	for i, want := range wantSizes {
		if caps.Sizes[i] != want {
			t.Fatalf("size[%d] = %+v, want %+v", i, caps.Sizes[i], want)
		}
	}
	if len(caps.FPS) != 2 || caps.FPS[0] != 24 || caps.FPS[1] != 30 {
		t.Fatalf("unexpected fps: %v", caps.FPS)
	}
	if len(caps.Qualities) != 3 || caps.Qualities[0] != "discord" || caps.Qualities[1] != "balanced" || caps.Qualities[2] != "high" {
		t.Fatalf("unexpected qualities: %v", caps.Qualities)
	}

	_, lookErr := exec.LookPath("ffmpeg")
	if caps.Available != (lookErr == nil) {
		t.Fatalf("available=%v does not match PATH lookup err=%v", caps.Available, lookErr)
	}
	if caps.Available && (caps.FFmpegPath == "" || !filepath.IsAbs(caps.FFmpegPath)) {
		t.Fatalf("expected an absolute ffmpeg path, got %q", caps.FFmpegPath)
	}
}

func TestSanitizeName(t *testing.T) {
	cases := map[string]string{
		"":                          "replay.mp4",
		"   ":                       "replay.mp4",
		"Replay":                    "Replay.mp4",
		"Replay.MP4":                "Replay.mp4",
		"  ..my replay..  ":         "my replay.mp4",
		`bad/name:with*chars?"<>\|`: "bad_name_with_chars.mp4",
		"_._":                       "replay.mp4",
	}
	for input, want := range cases {
		if got := sanitizeName(input); got != want {
			t.Fatalf("sanitizeName(%q) = %q, want %q", input, got, want)
		}
	}

	long := strings.Repeat("a", 200)
	got := sanitizeName(long)
	if want := strings.Repeat("a", 86) + ".mp4"; got != want {
		t.Fatalf("expected name capped at 86 characters, got %d chars", len(got))
	}

	// Control characters never reach the filename.
	if got := sanitizeName("a\x00b\nc"); strings.ContainsAny(got, "\x00\n") {
		t.Fatalf("control characters survived sanitizing: %q", got)
	}
}

func TestStartValidation(t *testing.T) {
	mgr := newTestManager(t)
	cases := []struct {
		name    string
		width   int
		height  int
		fps     int
		quality string
		status  int
	}{
		{"bad resolution", 320, 180, 30, "discord", 400},
		{"bad fps", 1280, 720, 60, "discord", 400},
		{"bad quality", 1280, 720, 30, "ultra", 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := mgr.Start(tc.width, tc.height, tc.fps, tc.quality, "x")
			if err == nil {
				t.Fatal("expected an error")
			}
			if got := StatusOf(err); got != tc.status {
				t.Fatalf("expected status %d, got %d (%v)", tc.status, got, err)
			}
		})
	}
}

func TestBadAndUnknownIDs(t *testing.T) {
	mgr := newTestManager(t)
	frame := []byte{0xff, 0xd8, 0xff, 0xd9}

	if _, err := mgr.WriteFrames("not-an-id", frame, 1); StatusOf(err) != 400 {
		t.Fatalf("expected 400 for a malformed id, got %v", err)
	}
	if _, err := mgr.WriteFrames("0123456789abcdef", frame, 1); StatusOf(err) != 404 {
		t.Fatalf("expected 404 for an unknown id, got %v", err)
	}
	if _, err := mgr.Finish("0123456789abcdef"); StatusOf(err) != 404 {
		t.Fatalf("expected 404 for finishing an unknown id, got %v", err)
	}
	if _, _, err := mgr.DownloadPath("0123456789abcdef"); StatusOf(err) != 404 {
		t.Fatalf("expected 404 for downloading an unknown id, got %v", err)
	}
	if _, _, err := mgr.DownloadPath("../escape"); StatusOf(err) != 400 {
		t.Fatalf("expected 400 for a traversal id, got %v", err)
	}
	if err := mgr.Cancel("not-an-id"); StatusOf(err) != 400 {
		t.Fatalf("expected 400 cancelling a malformed id, got %v", err)
	}
	if err := mgr.Cancel("0123456789abcdef"); err != nil {
		t.Fatalf("cancelling an unknown id must be a no-op, got %v", err)
	}
}

func TestWriteFramesRejectsEmptyAndOversizedBatches(t *testing.T) {
	requireFFmpeg(t)
	mgr := newTestManager(t)
	start, err := mgr.Start(1280, 720, 30, "discord", "batch checks")
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() { _ = mgr.Cancel(start.ExportID) }()

	if _, err := mgr.WriteFrames(start.ExportID, nil, 1); StatusOf(err) != 400 {
		t.Fatalf("expected 400 for an empty payload, got %v", err)
	}
	if _, err := mgr.WriteFrames(start.ExportID, []byte("x"), 0); StatusOf(err) != 400 {
		t.Fatalf("expected 400 for zero frames, got %v", err)
	}
	if _, err := mgr.WriteFrames(start.ExportID, []byte("x"), MaxBatchFrames+1); StatusOf(err) != 400 {
		t.Fatalf("expected 400 for too many frames, got %v", err)
	}
	oversized := make([]byte, MaxBatchBytes+1)
	if _, err := mgr.WriteFrames(start.ExportID, oversized, 1); StatusOf(err) != 413 {
		t.Fatalf("expected 413 for an oversized batch, got %v", err)
	}
}

func TestConcurrentSessionRejected(t *testing.T) {
	requireFFmpeg(t)
	mgr := newTestManager(t)
	first, err := mgr.Start(1280, 720, 30, "discord", "first")
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() { _ = mgr.Cancel(first.ExportID) }()

	if _, err := mgr.Start(1280, 720, 24, "balanced", "second"); StatusOf(err) != 409 {
		t.Fatalf("expected a 409 for a concurrent session, got %v", err)
	}

	// Cancelling the first session frees the slot again.
	if err := mgr.Cancel(first.ExportID); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if _, err := mgr.Start(1280, 720, 24, "balanced", "second"); err != nil {
		t.Fatalf("Start after cancel failed: %v", err)
	}
}

func TestEndToEndMP4(t *testing.T) {
	requireFFmpeg(t)
	mgr := newTestManager(t)
	started := time.Now()

	start, err := mgr.Start(1280, 720, 30, "discord", "Replay Test.mp4")
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if len(start.ExportID) != 16 || strings.ToLower(start.ExportID) != start.ExportID {
		t.Fatalf("expected a 16-char lowercase hex id, got %q", start.ExportID)
	}
	if start.DownloadName != "Replay Test.mp4" {
		t.Fatalf("unexpected download name: %q", start.DownloadName)
	}

	colors := []color.RGBA{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}}
	frames := make([][]byte, len(colors))
	for i, c := range colors {
		frames[i] = solidJPEG(t, 1280, 720, c)
	}

	batch1 := bytes.Join(frames[:2], nil)
	res, err := mgr.WriteFrames(start.ExportID, batch1, 2)
	if err != nil {
		t.Fatalf("WriteFrames batch 1 failed: %v", err)
	}
	if res.FramesWritten != 2 {
		t.Fatalf("expected 2 frames written, got %d", res.FramesWritten)
	}
	res, err = mgr.WriteFrames(start.ExportID, frames[2], 1)
	if err != nil {
		t.Fatalf("WriteFrames batch 2 failed: %v", err)
	}
	if res.FramesWritten != 3 {
		t.Fatalf("expected 3 frames written, got %d", res.FramesWritten)
	}

	finished, err := mgr.Finish(start.ExportID)
	if err != nil {
		t.Fatalf("Finish failed: %v", err)
	}
	if finished.ExportID != start.ExportID {
		t.Fatalf("unexpected export id: %q", finished.ExportID)
	}
	if finished.Frames != 3 {
		t.Fatalf("expected 3 frames in the result, got %d", finished.Frames)
	}
	if finished.SizeBytes <= 1000 {
		t.Fatalf("expected an MP4 bigger than 1000 bytes, got %d", finished.SizeBytes)
	}
	if want := "/api/export/video/" + start.ExportID + "/download"; finished.DownloadURL != want {
		t.Fatalf("unexpected downloadUrl: %q", finished.DownloadURL)
	}
	if finished.DownloadName != "Replay Test.mp4" {
		t.Fatalf("unexpected downloadName: %q", finished.DownloadName)
	}

	finalPath := filepath.Join(mgr.Dir(), start.ExportID+".mp4")
	raw, err := os.ReadFile(finalPath)
	if err != nil {
		t.Fatalf("expected finished MP4 at %s: %v", finalPath, err)
	}
	if len(raw) != int(finished.SizeBytes) {
		t.Fatalf("sizeBytes=%d does not match file size %d", finished.SizeBytes, len(raw))
	}
	if !bytes.Equal(raw[4:8], []byte("ftyp")) {
		t.Fatalf("finished file is not a valid MP4 box: % x", raw[:12])
	}
	if _, err := os.Stat(filepath.Join(mgr.Dir(), start.ExportID+".part.mp4")); !os.IsNotExist(err) {
		t.Fatalf("part file must be renamed away, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(mgr.Dir(), start.ExportID+".stderr.log")); !os.IsNotExist(err) {
		t.Fatalf("stderr log must be removed after success, stat err=%v", err)
	}

	path, name, err := mgr.DownloadPath(start.ExportID)
	if err != nil {
		t.Fatalf("DownloadPath failed: %v", err)
	}
	if path != finalPath || name != "Replay Test.mp4" {
		t.Fatalf("unexpected download resolution: %q %q", path, name)
	}
	if elapsed := time.Since(started); elapsed > 20*time.Second {
		t.Fatalf("end-to-end export took %v, expected under 20s", elapsed)
	}
}

func TestCancelRemovesPartialFiles(t *testing.T) {
	requireFFmpeg(t)
	mgr := newTestManager(t)
	start, err := mgr.Start(1280, 720, 30, "high", "cancelled")
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if _, err := mgr.WriteFrames(start.ExportID, solidJPEG(t, 1280, 720, color.RGBA{1, 2, 3, 255}), 1); err != nil {
		t.Fatalf("WriteFrames failed: %v", err)
	}
	if err := mgr.Cancel(start.ExportID); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	for _, suffix := range []string{".part.mp4", ".stderr.log", ".mp4"} {
		if _, err := os.Stat(filepath.Join(mgr.Dir(), start.ExportID+suffix)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed, stat err=%v", suffix, err)
		}
	}
	// The session is gone, so the slot is free and the id is unknown.
	if _, err := mgr.WriteFrames(start.ExportID, []byte("x"), 1); StatusOf(err) != 404 {
		t.Fatalf("expected 404 after cancel, got %v", err)
	}
}

func TestFinishRejectsEmptyOutput(t *testing.T) {
	requireFFmpeg(t)
	mgr := newTestManager(t)
	// No frames at all: ffmpeg exits successfully but writes no file.
	start, err := mgr.Start(1280, 720, 30, "discord", "empty")
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if _, err := mgr.Finish(start.ExportID); StatusOf(err) != 500 {
		t.Fatalf("expected 500 for an empty encode, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(mgr.Dir(), start.ExportID+".part.mp4")); !os.IsNotExist(err) {
		t.Fatalf("failed export must not leave a part file, stat err=%v", err)
	}
}

func TestCleanupStale(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "exports")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(dir)
	old := time.Now().Add(-7 * time.Hour)
	files := map[string]time.Time{
		"aaaaaaaaaaaaaaaa.part.mp4":   time.Now(),
		"aaaaaaaaaaaaaaaa.stderr.log": time.Now(),
		"bbbbbbbbbbbbbbbb.mp4":        old,
		"cccccccccccccccc.mp4":        time.Now(),
	}
	for name, modTime := range files {
		full := filepath.Join(dir, name)
		if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(full, modTime, modTime); err != nil {
			t.Fatal(err)
		}
	}
	// A directory must be left alone.
	if err := os.MkdirAll(filepath.Join(dir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}

	mgr.CleanupStale()

	for _, gone := range []string{"aaaaaaaaaaaaaaaa.part.mp4", "aaaaaaaaaaaaaaaa.stderr.log", "bbbbbbbbbbbbbbbb.mp4"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be cleaned up, stat err=%v", gone, err)
		}
	}
	for _, kept := range []string{"cccccccccccccccc.mp4", "subdir"} {
		if _, err := os.Stat(filepath.Join(dir, kept)); err != nil {
			t.Fatalf("expected %s to survive cleanup: %v", kept, err)
		}
	}
}

func TestReaperKillsIdleSession(t *testing.T) {
	requireFFmpeg(t)
	mgr := newTestManager(t)
	start, err := mgr.Start(1280, 720, 30, "discord", "idle")
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	// Backdate the session's activity instead of sleeping for three minutes.
	mgr.mu.Lock()
	s := mgr.sessions[start.ExportID]
	mgr.mu.Unlock()
	if s == nil {
		t.Fatal("expected a live session")
	}
	s.lastActivity.Store(time.Now().Add(-SessionIdleTTL - time.Second).UnixNano())

	if _, err := mgr.WriteFrames(start.ExportID, []byte("x"), 1); StatusOf(err) != 404 {
		t.Fatalf("expected the reaper to drop the idle session, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(mgr.Dir(), start.ExportID+".part.mp4")); !os.IsNotExist(err) {
		t.Fatalf("reaped session must remove its part file, stat err=%v", err)
	}
}

func TestFindFFmpegInToolsDir(t *testing.T) {
	t.Setenv("PATH", "")
	dataDir := t.TempDir()
	toolsDir := filepath.Join(dataDir, "tools")
	if err := os.MkdirAll(toolsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := "ffmpeg"
	if runtime.GOOS == "windows" {
		bin = "ffmpeg.exe"
	}
	managed := filepath.Join(toolsDir, bin)
	if err := os.WriteFile(managed, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := NewManager(filepath.Join(dataDir, "exports"))
	m.SetToolsDir(toolsDir)
	caps := m.Capabilities()
	if !caps.Available || caps.FFmpegPath != managed {
		t.Fatalf("Capabilities() = {Available:%v FFmpegPath:%q}, want %q", caps.Available, caps.FFmpegPath, managed)
	}
}
