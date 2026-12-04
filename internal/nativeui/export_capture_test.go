package nativeui

// A human-review capture hook for the video export, the export renderer's
// counterpart of render_capture_test.go and the picker's V2T_PICKER_CAPTURE: it
// writes frames as PNG files to the directory named by V2T_EXPORT_CAPTURE and
// skips without it, so the suite stays quiet. It is how the dialog's four states
// and an exported MP4's first frame were eyeballed while building the feature.

import (
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/videoexport"
)

// exportCaptureDir is the capture directory, or a skip.
func exportCaptureDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("V2T_EXPORT_CAPTURE")
	if dir == "" {
		t.Skip("set V2T_EXPORT_CAPTURE to write capture images")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create capture dir: %v", err)
	}
	return dir
}

// writeExportCapture writes one frame as a PNG.
func writeExportCapture(t *testing.T, dir, name string, img *image.RGBA) {
	t.Helper()
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", name, err)
	}
	t.Logf("wrote %s", filepath.Join(dir, name))
}

// TestExportCaptureDialog writes the export dialog in its idle, progress,
// finished and failed states.
func TestExportCaptureDialog(t *testing.T) {
	dir := exportCaptureDir(t)
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	h.app.SetExportOpen(true)
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	writeExportCapture(t, dir, "export-dialog-idle.png", tt.Image())

	st := &h.app.export
	st.phase = exportRendering
	st.done, st.total = 24, 60
	st.current = 800
	st.started = time.Now().Add(-3 * time.Second)
	st.events = make(chan exportEvent, 4)
	tt.Frame()
	writeExportCapture(t, dir, "export-dialog-progress.png", tt.Image())

	st.phase = exportDone
	st.events = nil
	st.name = "Lotus R1.mp4"
	st.path = filepath.Join(t.TempDir(), "0123456789abcdef.mp4")
	st.sizeBytes = 4_300_000
	st.frames = 60
	tt.Frame()
	writeExportCapture(t, dir, "export-dialog-done.png", tt.Image())

	st.phase = exportFailed
	st.errMsg = "unsupported resolution"
	tt.Frame()
	writeExportCapture(t, dir, "export-dialog-error.png", tt.Image())
}

// TestExportCaptureFrames writes a synthetic 1920×1080 frame (two players, a
// kill feed and a drawing) and a real replay's frame.
func TestExportCaptureFrames(t *testing.T) {
	dir := exportCaptureDir(t)
	snap := exportTestSnapshot(t, exportSettings{
		width: 1920, height: 1080, fps: 30,
		includeDrawings: true, includeHUD: true, includeKillFeed: true,
	})
	writeExportCapture(t, dir, "export-frame-synthetic-1080p.png",
		renderExportFrame(snap, exportTestFrameWithDrawings(snap)))

	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	if p.bundle == nil || len(p.bundle.Rounds) == 0 {
		t.Skip("the replay has no rounds")
	}
	round := p.bundle.Rounds[0]
	span := normalizeSpan(float64(round.ResetMs), float64(round.ResetMs)+2000, 0, 0)
	p.clock.seek(float64(round.ResetMs)+1000, time.Time{})
	p.prepare(p.clock.T())
	p.annotations = exportTestStroke("ann-capture", colorGold)
	p.drawRound = 0
	snap, err := a.buildExportSnapshotSpan(p, exportSettings{
		width: 1920, height: 1080, fps: 30, quality: "discord",
		includeDrawings: true, includeHUD: true, includeKillFeed: true,
	}, span)
	if err != nil {
		t.Fatalf("buildExportSnapshotSpan: %v", err)
	}
	writeExportCapture(t, dir, "export-frame-real-1080p.png",
		renderExportFrame(snap, snap.frameAt(len(snap.frames)/2)))
}

// TestExportCaptureHUDStates writes the burned-in HUD's harder states for a
// human to look at: ten player cards (one dead, one carrying the spike), the
// planted scoreboard with its clock and plant site, and the defuse progress bar.
func TestExportCaptureHUDStates(t *testing.T) {
	dir := exportCaptureDir(t)
	snap := exportTestSnapshot(t, exportSettings{
		width: 1920, height: 1080, fps: 30, includeHUD: true,
		defName: "OZE", atkName: "CGA", speed: 2,
	})
	frame := exportTestFullFrame()
	frame.attackerStart = teamDefender // the start-defence team attacks: names swap
	frame.roundPhase = "planted"
	frame.clockText = "0:31"
	frame.defScore, frame.atkScore = 11, 9
	frame.visual.spike.status = "planted"
	frame.visual.spike.site = "B"
	frame.spikeProgress = &exportSpikeProgress{kind: "defuse", progress: 0.42, slot: 5}
	writeExportCapture(t, dir, "export-hud-planted-defuse-1080p.png", renderExportFrame(snap, frame))

	frame.spikeProgress = nil
	frame.roundPhase = "post"
	frame.clockText = "0:00"
	frame.visual.spike.status = "defused"
	writeExportCapture(t, dir, "export-hud-defused-1080p.png", renderExportFrame(snap, frame))
}

// TestExportCaptureRealExport runs a real 1 s 1920×1080 export (30 frames at the
// manager's 30 fps) through internal/videoexport, logs the measured speed and
// file size, and writes the MP4's first frame beside the captures. It needs
// ffmpeg and a local vlrr replay, and is meant for a human to read, not for
// assertions.
func TestExportCaptureRealExport(t *testing.T) {
	dir := exportCaptureDir(t)
	if !ffmpegAvailable() {
		t.Skip("ffmpeg is not on PATH")
	}
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	span := normalizeSpan(float64(p.bundle.Rounds[0].ResetMs), float64(p.bundle.Rounds[0].ResetMs)+1000, 0, 0)
	snap, err := a.buildExportSnapshotSpan(p, exportSettings{
		width: 1920, height: 1080, fps: 30, quality: "high",
		buyMode: exportBuyNormal, speed: 1,
		includeDrawings: true, includeHUD: true, includeKillFeed: true,
	}, span)
	if err != nil {
		t.Fatalf("buildExportSnapshotSpan: %v", err)
	}
	if len(snap.frames) < 20 {
		t.Fatalf("frames = %d, want the 1 s span's ~30 frames", len(snap.frames))
	}
	t.Logf("title %q map %q pill %q", snap.title, snap.mapName,
		exportPillText(snap, snap.frameAt(0)))
	mp4Dir := t.TempDir()
	mgr := videoexport.NewManager(mp4Dir)
	started, err := mgr.Start(snap.width, snap.height, snap.fps, snap.quality, snap.filenameHint)
	if err != nil {
		t.Fatalf("manager Start: %v", err)
	}
	startedAt := time.Now()
	events := make(chan exportEvent, exportEventBuffer)
	a.runExportWorker(snap, started.ExportID, events, mgr)
	elapsed := time.Since(startedAt)
	path, _, err := mgr.DownloadPath(started.ExportID)
	if err != nil {
		t.Fatalf("DownloadPath: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %q: %v", path, err)
	}
	t.Logf("%d frames of %dx%d @%d fps: %v (%.1f frames/s), %s MP4 (%.0f KB)",
		len(snap.frames), snap.width, snap.height, snap.fps,
		elapsed.Round(time.Millisecond), float64(len(snap.frames))/elapsed.Seconds(),
		filepath.Base(path), float64(info.Size())/1024)
	cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-i", path,
		"-frames:v", "1", filepath.Join(dir, "export-mp4-first-frame.png"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg extract: %v (%s)", err, out)
	}
}
