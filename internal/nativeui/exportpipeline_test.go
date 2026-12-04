package nativeui

// Tests for the export pipeline itself: the snapshot captured on the UI thread,
// the worker's frame loop against a fake encoder, the real internal/videoexport
// Manager (when ffmpeg is on PATH) and the frame loop's race freedom.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/videoexport"
)

// exportTestReplay is the one-round replay the export tests open. The v2t
// adapter clamps a round to at least 2000 ms, so the current-round range is a
// 2 s clip: 60 frames at 30 fps, a second or two of video in a full test.
const exportTestReplay = "export-two-second"

// newExportHarness builds the picker test's temp-dir App over a library with one
// short replay. Background work runs synchronously, so a test's steps are
// deterministic; an export still runs on its own worker goroutine, so the tests
// that drive it through the UI pump frames until its phase reports done.
func newExportHarness(t *testing.T) *pickerHarness {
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
	writeV2TMatch(t, matches, exportTestReplay, "lotus", 1, 2000, "Munchkin", time.Now())

	h := &pickerHarness{t: t, paths: paths}
	h.app = New(paths)
	h.app.runBackground = func(fn func()) { fn() }
	h.app.api.listVRFs = func() ([]ingest.LocalVRFItem, error) { return nil, nil }
	h.app.api.listJobs = func() ([]ingest.IngestJob, error) { return nil, nil }
	return h
}

// ffmpegAvailable reports whether the export tests can drive the real manager.
func ffmpegAvailable() bool {
	_, err := exec.LookPath("ffmpeg")
	return err == nil
}

// TestExportSnapshotCapturesUIBundleState checks the snapshot captured on the UI
// thread carries everything the worker needs, and that it is independent of the
// interactive session: its own scene value, its own bitmaps and a copy of the
// drawings (so a later UI edit cannot change frames already being rendered).
func TestExportSnapshotCapturesUIBundleState(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	p := h.app.rep
	// Give the interactive session a drawing, as a coach would.
	p.drawRound = 0
	p.annotations = exportTestStroke("ann-1", colorGold)
	snap, err := h.app.buildExportSnapshot(p, exportSettings{
		width: 1280, height: 720, fps: 30, quality: "discord",
		buyMode: exportBuyNormal, speed: 1,
		includeDrawings: true, includeHUD: true, includeKillFeed: true,
	})
	if err != nil {
		t.Fatalf("buildExportSnapshot: %v", err)
	}
	if snap.bundle != p.bundle {
		t.Error("the snapshot does not carry the open bundle")
	}
	// The 2 s round with no buy phase at 1× makes 60 stepped frames plus the
	// clip's last frame; the 1000/30 ms accumulation adds one more, exactly as
	// JavaScript's doubles do (the last step lands at 1999.9999999999982).
	if len(snap.frames) != 62 {
		t.Errorf("snapshot frames = %d, want 62 (2 s at 30 fps + last)", len(snap.frames))
	}
	if snap.scene == nil || snap.scene.icons == nil {
		t.Fatal("the snapshot has no scene with its own icon map")
	}
	if snap.scene.annotations == nil {
		// The scene's drawings are set per frame from snap.drawings; the round's
		// copy must exist.
		if len(snap.drawings) == 0 {
			t.Error("the snapshot copied no drawings")
		}
	}
	// The snapshot's drawings are a deep copy: changing the live session's
	// stroke later must not change what the worker paints.
	if d := snap.drawings[0]; len(d.annotations) == 1 {
		p.annotations[0].Points[0][0] = 9999
		if d.annotations[0].Points[0][0] == 9999 {
			t.Error("the snapshot shares its annotation points with the live session")
		}
	} else {
		t.Errorf("snapshot drawings for round 0 = %+v, want the session's stroke", d)
	}
	// The frame's timeline starts at the round reset and steps by 1000/fps.
	if got, want := snap.frames[0].tMs, snap.span.startMs; got != want {
		t.Errorf("first frame t = %v, want the span start %v", got, want)
	}
	if got, want := snap.frames[1].tMs, snap.span.startMs+1000.0/30; got != want {
		t.Errorf("second frame t = %v, want %v", got, want)
	}
}

// exportTestStroke is a one-segment pen stroke at the map centre.
func exportTestStroke(id, color string) []session.TacticalAnnotation {
	return []session.TacticalAnnotation{{
		ID:     id,
		Kind:   annotationKindPen,
		Color:  color,
		Points: [][2]float64{{0, 0}, {1000, 1000}},
	}}
}

// TestExportPipelineFakeEncoder runs the worker over the full 2 s range of the
// test replay with a fake encoder: every write must be JPEG data, the frame
// count must match, and the terminal event must carry the finished result.
func TestExportPipelineFakeEncoder(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	backend := &fakeExportBackend{caps: fakeCaps(true), dirPath: t.TempDir()}
	snap, err := h.app.buildExportSnapshot(h.app.rep, exportSettings{
		width: 1280, height: 720, fps: 30, quality: "discord",
	})
	if err != nil {
		t.Fatalf("buildExportSnapshot: %v", err)
	}
	events := make(chan exportEvent, exportEventBuffer)
	h.app.runExportWorker(snap, "0123456789abcdef", events, backend)
	var terminal *exportEvent
	progress := 0
	for ev := range events {
		switch ev.kind {
		case exportEventProgress:
			progress++
			if ev.done < 1 || ev.done > len(snap.frames) {
				t.Errorf("progress event done = %d, want 1..%d", ev.done, len(snap.frames))
			}
		default:
			e := ev
			terminal = &e
		}
		if terminal != nil {
			break
		}
	}
	if terminal == nil {
		t.Fatal("the worker sent no terminal event")
	}
	if terminal.kind != exportEventFinished {
		t.Fatalf("terminal event = %+v, want finished", *terminal)
	}
	if progress == 0 {
		t.Error("the worker sent no progress events")
	}
	if backend.framesWritten != len(snap.frames) {
		t.Errorf("frames written = %d, want %d", backend.framesWritten, len(snap.frames))
	}
	if backend.badPayload != 0 {
		t.Errorf("%d frame payloads were not JPEG data", backend.badPayload)
	}
	if !backend.finished {
		t.Error("the worker did not call Finish")
	}
	if terminal.frames != len(snap.frames) || terminal.sizeBytes <= 0 || terminal.path == "" {
		t.Errorf("terminal result = %+v, want frames/size/path", *terminal)
	}
	if _, err := os.Stat(terminal.path); err != nil {
		t.Errorf("the finished MP4 is not on disk: %v", err)
	}
}

// TestExportPipelineWriteError checks an encoder error fails the export with the
// manager's message instead of hanging or leaving a session open.
func TestExportPipelineWriteError(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	backend := &fakeExportBackend{
		caps:     fakeCaps(true),
		dirPath:  t.TempDir(),
		writeErr: &videoexport.Error{Status: 500, Message: "failed to write frames to ffmpeg: boom"},
	}
	snap, err := h.app.buildExportSnapshot(h.app.rep, exportSettings{width: 1280, height: 720, fps: 30, quality: "discord"})
	if err != nil {
		t.Fatalf("buildExportSnapshot: %v", err)
	}
	events := make(chan exportEvent, exportEventBuffer)
	h.app.runExportWorker(snap, "0123456789abcdef", events, backend)
	last := exportEvent{}
	for ev := range events {
		last = ev
		if ev.kind != exportEventProgress {
			break
		}
	}
	if last.kind != exportEventFailed {
		t.Fatalf("terminal event = %+v, want failed", last)
	}
	if last.err != "failed to write frames to ffmpeg: boom" {
		t.Errorf("error message = %q, want the manager's message", last.err)
	}
	if !backend.cancelled {
		t.Error("a failed export did not cancel the manager session")
	}
}

// TestExportPipelineRealFFmpeg exports a real one-second range of a real replay
// through internal/videoexport's real Manager and checks the MP4 it publishes.
// It skips when ffmpeg is not on PATH or the local library has no vlrr replay.
func TestExportPipelineRealFFmpeg(t *testing.T) {
	if !ffmpegAvailable() {
		t.Skip("ffmpeg is not on PATH")
	}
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
	span := normalizeSpan(float64(round.ResetMs), float64(round.ResetMs)+1000, 0, 0)
	settings := exportSettings{
		width: 1280, height: 720, fps: 30, quality: "discord",
		buyMode: exportBuyNormal, speed: 1,
		includeDrawings: true, includeHUD: true, includeKillFeed: true,
	}
	snap, err := a.buildExportSnapshotSpan(p, settings, span)
	if err != nil {
		t.Fatalf("buildExportSnapshotSpan: %v", err)
	}
	if len(snap.frames) < 20 {
		t.Fatalf("frames = %d, want the 1 s span's ~30 frames", len(snap.frames))
	}

	dir := t.TempDir()
	mgr := videoexport.NewManager(dir)
	started, err := mgr.Start(snap.width, snap.height, snap.fps, snap.quality, snap.filenameHint)
	if err != nil {
		t.Fatalf("manager Start: %v", err)
	}
	startedAt := time.Now()
	events := make(chan exportEvent, exportEventBuffer)
	a.runExportWorker(snap, started.ExportID, events, mgr)
	elapsed := time.Since(startedAt)
	var terminal exportEvent
	for ev := range events {
		terminal = ev
		if ev.kind != exportEventProgress {
			break
		}
	}
	if terminal.kind != exportEventFinished {
		t.Fatalf("terminal event = %+v, want finished", terminal)
	}
	path, name, err := mgr.DownloadPath(started.ExportID)
	if err != nil {
		t.Fatalf("manager DownloadPath: %v", err)
	}
	if filepath.Ext(path) != ".mp4" {
		t.Errorf("finished path = %q, want an .mp4", path)
	}
	if name == "" {
		t.Error("the manager reports no download name")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat finished MP4: %v", err)
	}
	if info.Size() <= 0 {
		t.Errorf("finished MP4 size = %d, want > 0", info.Size())
	}
	if terminal.sizeBytes != info.Size() {
		t.Errorf("reported size = %d, file size = %d", terminal.sizeBytes, info.Size())
	}
	// Finish publishes the MP4 and removes the manager's other artifacts.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read exports dir: %v", err)
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".mp4" {
			t.Errorf("exports dir kept %q after Finish, want only the published MP4", entry.Name())
		}
	}
	t.Logf("exported %d frames of 1280x720 in %v (%.1f frames/s, %.0f KB)",
		len(snap.frames), elapsed.Round(time.Millisecond),
		float64(len(snap.frames))/elapsed.Seconds(), float64(info.Size())/1024)
}

// TestExportPipelineRealCancel cancels a real manager session through the worker:
// it must stop after the first progress event, call Cancel and leave no partial
// file or live session behind.
func TestExportPipelineRealCancel(t *testing.T) {
	if !ffmpegAvailable() {
		t.Skip("ffmpeg is not on PATH")
	}
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	round := p.bundle.Rounds[0]
	// A 3 s explicit span with the normal buy mode and 1× speed keeps the worker
	// busy long enough to cancel after its first frame.
	span := normalizeSpan(float64(round.ResetMs), float64(round.ResetMs)+3000, 0, 0)
	snap, err := a.buildExportSnapshotSpan(p, exportSettings{
		width: 1280, height: 720, fps: 30, quality: "discord", includeHUD: true,
		buyMode: exportBuyNormal, speed: 1,
	}, span)
	if err != nil {
		t.Fatalf("buildExportSnapshotSpan: %v", err)
	}
	if len(snap.frames) < 30 {
		t.Fatalf("frames = %d, want enough to cancel mid-export", len(snap.frames))
	}

	dir := t.TempDir()
	mgr := videoexport.NewManager(dir)
	started, err := mgr.Start(snap.width, snap.height, snap.fps, snap.quality, snap.filenameHint)
	if err != nil {
		t.Fatalf("manager Start: %v", err)
	}
	events := make(chan exportEvent, exportEventBuffer)
	a.export.cancel.Store(false)
	done := make(chan struct{})
	go func() {
		a.runExportWorker(snap, started.ExportID, events, mgr)
		close(done)
	}()

	// Wait for the first rendered frame, then cancel like the dialog does.
	select {
	case ev := <-events:
		if ev.kind != exportEventProgress {
			t.Fatalf("first event = %+v, want progress", ev)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the worker produced no frame within 30 s")
	}
	a.export.cancel.Store(true)

	terminal := exportEvent{}
	timeout := time.After(60 * time.Second)
loop:
	for {
		select {
		case ev := <-events:
			if ev.kind != exportEventProgress {
				terminal = ev
				break loop
			}
		case <-timeout:
			t.Fatal("the export did not stop after cancel within 60 s")
		}
	}
	<-done
	a.export.cancel.Store(false)
	if terminal.kind != exportEventCancelled {
		t.Fatalf("terminal event = %+v, want cancelled", terminal)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read exports dir: %v", err)
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".mp4" || strings.HasPrefix(entry.Name(), "0123456789abcdef") {
			t.Errorf("cancelled export left %q in the exports dir", entry.Name())
		}
	}
	// The manager's session is gone: writing to it now fails.
	if _, err := mgr.WriteFrames(started.ExportID, []byte("x"), 1); err == nil {
		t.Error("the cancelled session still accepts frames")
	}
}

// TestExportPipelineRaceFree exercises the UI thread and the export worker at the
// same time under go test -race: the worker renders and encodes the test
// replay's 60 frames while the tester keeps building frames (the replay screen,
// frozen by the busy phase, and the dialog polling progress).
func TestExportPipelineRaceFree(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	backend := &fakeExportBackend{caps: fakeCaps(true), dirPath: t.TempDir()}
	h.app.exportAPI = backend
	h.app.SetExportOpen(true)
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if err := tt.Click("書き出しを開始"); err != nil {
		t.Fatalf("click 書き出しを開始: %v", err)
	}
	tt.Frame() // the worker starts on its own goroutine
	deadline := time.Now().Add(60 * time.Second)
	for h.app.export.phase != exportDone && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(2 * time.Millisecond)
	}
	if h.app.export.phase != exportDone {
		t.Fatalf("phase = %v (err %q), want done", h.app.export.phase, h.app.export.errMsg)
	}
	if backend.framesWritten != h.app.export.total {
		t.Errorf("frames written = %d, want the dialog's timeline %d",
			backend.framesWritten, h.app.export.total)
	}
	if backend.framesWritten == 0 {
		t.Error("the export wrote no frames")
	}
	if !tt.HasText("書き出し完了") {
		t.Errorf("the dialog does not show the finished export; texts: %q", tt.Texts())
	}
}

// TestExportPipelineCancelWhileFinishingDiscardsTheFile pins the late cancel:
// the encoder can take minutes after the last frame, and a cancel that lands
// during that wait used to be ignored, publishing an MP4 the user had asked
// not to have.
func TestExportPipelineCancelWhileFinishingDiscardsTheFile(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	backend := &fakeExportBackend{caps: fakeCaps(true), dirPath: t.TempDir()}
	backend.onFinish = func() { h.app.export.cancel.Store(true) }
	snap, err := h.app.buildExportSnapshot(h.app.rep, exportSettings{width: 1280, height: 720, fps: 30, quality: "discord"})
	if err != nil {
		t.Fatalf("buildExportSnapshot: %v", err)
	}

	events := make(chan exportEvent, exportEventBuffer)
	h.app.runExportWorker(snap, "0123456789abcdef", events, backend)

	last := exportEvent{}
	for ev := range events {
		last = ev
		if ev.kind != exportEventProgress {
			break
		}
	}
	if last.kind != exportEventCancelled {
		t.Fatalf("terminal event = %+v, want cancelled", last)
	}
	if _, err := os.Stat(backend.path); !os.IsNotExist(err) {
		t.Errorf("the MP4 was published anyway (%v); a cancel during Finish must remove it", err)
	}
}
