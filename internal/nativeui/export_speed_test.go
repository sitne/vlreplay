package nativeui

// A pacing measurement for the export pipeline, for a human: the milestone's
// 10 s 1080p60 case (~600 frames) exported while the UI keeps pumping frames,
// then the same export cancelled halfway. It needs no ffmpeg (the encoder is
// faked) and skips unless V2T_EXPORT_SPEED is set, so the suite stays quiet.
//
//	go test ./internal/nativeui -run TestExportSpeedPaced -v
//	(set V2T_EXPORT_SPEED=1)

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/videoexport"
)

// newExportSpeedHarness builds an App over a 10-second, one-round replay.
func newExportSpeedHarness(t *testing.T) *pickerHarness {
	t.Helper()
	dir := t.TempDir()
	paths := config.Paths{
		V2TLibraryDir: filepath.Join(dir, "library"),
		DataDir:       filepath.Join(dir, "data"),
	}
	matches := filepath.Join(paths.V2TLibraryDir, "matches")
	if err := os.MkdirAll(matches, 0o755); err != nil {
		t.Fatalf("mkdir matches: %v", err)
	}
	if err := os.MkdirAll(paths.DataDir, 0o755); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}
	writeV2TMatch(t, matches, "export-long", "lotus", 1, 10_000, "Munchkin", time.Now())
	h := &pickerHarness{t: t, paths: paths}
	h.app = New(paths)
	h.app.runBackground = func(fn func()) { fn() }
	h.app.api.listVRFs = func() ([]ingest.LocalVRFItem, error) { return nil, nil }
	h.app.api.listJobs = func() ([]ingest.IngestJob, error) { return nil, nil }
	return h
}

// TestExportSpeedPaced measures a 10 s 1080p60 export with the UI pumping frames,
// and how fast キャンセル stops a second one.
func TestExportSpeedPaced(t *testing.T) {
	if os.Getenv("V2T_EXPORT_SPEED") == "" {
		t.Skip("set V2T_EXPORT_SPEED to measure the export pipeline")
	}
	h := newExportSpeedHarness(t)
	if err := h.app.Open("export-long"); err != nil {
		t.Fatalf("Open: %v", err)
	}
	caps := videoexport.Capabilities{
		Available: true, FFmpegPath: "/fake/ffmpeg",
		Sizes:     []videoexport.Size{{Width: 1080, Height: 1080}, {Width: 1280, Height: 720}, {Width: 1920, Height: 1080}},
		FPS:       []int{24, 30, 60}, // fake encoder accepts 60, as the dialog's FPS choice needs
		Qualities: []string{"discord", "balanced", "high"},
	}
	h.app.exportAPI = &fakeExportBackend{caps: caps, dirPath: t.TempDir()}
	// 1080p, 60 fps, 標準 quality.
	h.app.export.size = 1
	h.app.export.fps = 60
	h.app.export.quality = 1
	h.app.SetExportOpen(true)
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if err := tt.Click("書き出しを開始"); err != nil {
		t.Fatalf("click 書き出しを開始: %v", err)
	}
	started := time.Now()
	tt.Frame()
	deadline := time.Now().Add(10 * time.Minute)
	for h.app.export.phase != exportDone && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(2 * time.Millisecond)
	}
	elapsed := time.Since(started)
	st := &h.app.export
	if st.phase != exportDone {
		t.Fatalf("phase = %v (err %q), want done", st.phase, st.errMsg)
	}
	t.Logf("UI-paced export: %d frames of 1920x1080 at 60 fps in %v (%.1f frames/s)",
		st.total, elapsed.Round(time.Millisecond), float64(st.total)/elapsed.Seconds())

	// A second export, cancelled about a fifth of the way in.
	backend := &fakeExportBackend{caps: caps, dirPath: t.TempDir()}
	h.app.exportAPI = backend
	h.app.export.phase = exportIdle
	tt.Frame()
	if err := tt.Click("書き出しを開始"); err != nil {
		t.Fatalf("click 書き出しを開始: %v", err)
	}
	tt.Frame()
	for backend.framesWritten < 120 && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(2 * time.Millisecond)
	}
	cancelAt := time.Now()
	if err := tt.Click("キャンセル"); err != nil {
		t.Fatalf("click キャンセル: %v", err)
	}
	clicked := time.Since(cancelAt)
	for h.app.export.phase != exportIdle && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(2 * time.Millisecond)
	}
	t.Logf("cancel: after %d frames, the click was handled in %v and the dialog returned to idle %v after it",
		backend.framesWritten, clicked.Round(time.Millisecond), time.Since(cancelAt).Round(time.Millisecond))
	if !backend.cancelled {
		t.Error("cancel did not reach the encoder")
	}
}
