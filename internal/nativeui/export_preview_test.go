package nativeui

// Tests for the export dialog's live preview (EXP-2) and its transport (EXP-19):
// the preview frame and layout, the preview clock, round navigation, the
// keyboard, how the preview follows the settings, the pixel match between a
// previewed frame and an exported one, and that the preview never starts, moves
// or races a real export.

import (
	"fmt"
	"image"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
)

// previewTestRenderSize is the frame size the synthetic pixel tests paint a
// preview at: 1280×720 keeps the overlay scale at 1, so a previewed and an
// exported frame can be compared without rescaling.
const previewTestRenderSize = 1280

// renderExportPreviewFrame paints a preview box the way the dialog does, into an
// image of boxW×boxH, so the tests can assert on preview pixels without a window.
func renderExportPreviewFrame(s *exportSnapshot, f *exportFrame, boxW, boxH int) *image.RGBA {
	return ui.Render(func(c *ui.Context) {
		ui.Box(c).Fill().Draw(func(pt *ui.Painter, r ui.Rect) {
			paintExportPreview(s, f, pt, r)
		})
	}, boxW, boxH, 1)
}

// previewTestSnapshot builds the renderer tests' synthetic snapshot at the
// preview's 1280×720 render size: the test map, two players, a kill feed and the
// round's drawing, so the preview's own paint path can be tested without a
// window.
func previewTestSnapshot(t *testing.T, opts exportSettings) *exportSnapshot {
	t.Helper()
	opts.width, opts.height = previewTestRenderSize, previewTestRenderSize*9/16
	return exportTestSnapshot(t, opts)
}

// subImage copies a window-space rect of img into an image of that size.
func subImage(img *image.RGBA, r ui.Rect) *image.RGBA {
	x0 := int(math.Round(float64(r.X)))
	y0 := int(math.Round(float64(r.Y)))
	w := int(math.Round(float64(r.W)))
	h := int(math.Round(float64(r.H)))
	b := img.Bounds()
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x0+w > b.Max.X {
		w = b.Max.X - x0
	}
	if y0+h > b.Max.Y {
		h = b.Max.Y - y0
	}
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		copy(out.Pix[y*out.Stride:(y+1)*out.Stride],
			img.Pix[(y0+y)*img.Stride+x0*4:(y0+y)*img.Stride+(x0+w)*4])
	}
	return out
}

// newPreviewHarness builds an App over a replay with rounds rounds of durationMs
// and opens the export dialog on it.
func newPreviewHarness(t *testing.T, rounds int, durationMs int64) *pickerHarness {
	t.Helper()
	h := newExportHarness(t)
	if rounds != 1 {
		writeV2TMatch(t, filepath.Join(h.paths.V2TLibraryDir, "matches"),
			"export-preview-rounds", "lotus", rounds, durationMs, "Munchkin", time.Now())
		h.app.Reload()
		if err := h.app.Open("export-preview-rounds"); err != nil {
			t.Fatalf("Open(export-preview-rounds): %v", err)
		}
	} else if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	h.app.SetExportOpen(true)
	return h
}

// previewTestSizeName names the window-size subtests.
func previewTestSizeName(w, h int) string { return fmt.Sprintf("%dx%d", w, h) }

// TestExportPreviewLayoutFitsWindows checks the dialog shows the live preview at
// 1100×780 and at 960×600, at the chosen export resolution's aspect, without
// pushing the settings or the footer out of the window (EXP-2).
func TestExportPreviewLayoutFitsWindows(t *testing.T) {
	h := newPreviewHarness(t, 1, 2000)
	for _, size := range [][2]int{{1100, 780}, {960, 600}, {1100, 1100}} {
		t.Run(previewTestSizeName(size[0], size[1]), func(t *testing.T) {
			tt := ui.NewTester(h.app.View, size[0], size[1])
			tt.Frame()
			st := &h.app.export
			lay := st.preview.layout
			if lay.previewW < 2 || lay.previewH < 2 {
				t.Fatalf("window %v: no preview in the layout (%+v); texts: %q",
					size, lay, tt.Texts())
			}
			// The preview keeps the chosen resolution's 16:9 aspect.
			if got, want := float64(lay.previewW/lay.previewH), 16.0/9.0; math.Abs(got-want) > 0.02 {
				t.Errorf("window %v: preview aspect = %.3f, want %.3f", size, got, want)
			}
			if lay.previewH < exportPreviewMinHeight {
				t.Errorf("window %v: preview height = %.1f, want at least %d",
					size, lay.previewH, exportPreviewMinHeight)
			}
			if lay.bodyH < exportPreviewMinSettings {
				t.Errorf("window %v: settings scroll = %.1f, want at least %d",
					size, lay.bodyH, exportPreviewMinSettings)
			}
			// It painted, inside the window and at the size it measured.
			r := st.preview.rect
			if r.W < 2 || r.H < 2 {
				t.Fatalf("window %v: the preview painted nothing (rect %+v)", size, r)
			}
			if r.X < 0 || r.Y < 0 || float64(r.X+r.W) > float64(size[0]) || float64(r.Y+r.H) > float64(size[1]) {
				t.Errorf("window %v: the preview rect %+v is outside the window", size, r)
			}
			if math.Abs(float64(r.W-lay.previewW)) > 1 || math.Abs(float64(r.H-lay.previewH)) > 1 {
				t.Errorf("window %v: preview rect %+v does not match the layout %.1fx%.1f",
					size, r, lay.previewW, lay.previewH)
			}
			// The preview paints actual frame content, not a flat fill.
			region := subImage(tt.Image(), r)
			if got := countDistinctColors(region, 3); got < 6 {
				t.Errorf("window %v: the preview has %d distinct colors, want a painted frame", size, got)
			}
			// The transport and the footer's start button stay reachable.
			for _, label := range []string{"再生", "前のラウンド", "次のラウンド", "UIを隠す (H)", "書き出しを開始"} {
				info, ok := tt.Access(label)
				if !ok {
					t.Errorf("window %v: %q is missing; texts: %q", size, label, tt.Texts())
					continue
				}
				if info.Bounds.Y+info.Bounds.H > float32(size[1]) {
					t.Errorf("window %v: %q is below the window (%+v)", size, label, info.Bounds)
				}
				if info.Bounds.X+info.Bounds.W > float32(size[0]) {
					t.Errorf("window %v: %q is right of the window (%+v)", size, label, info.Bounds)
				}
			}
		})
	}
}

// TestExportPreviewDefaults checks the preview opens paused, on the round the
// replay was showing, snapped to a real export frame, with its transport shown.
func TestExportPreviewDefaults(t *testing.T) {
	h := newPreviewHarness(t, 1, 2000)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export
	if st.preview.playing {
		t.Error("the preview opened playing")
	}
	if !st.preview.pointOK {
		t.Fatal("the preview resolved no frame")
	}
	span := h.app.exportSpanFor(h.app.rep, st.currentSettings())
	if !span.ok {
		t.Fatal("the dialog's span is not ok")
	}
	if st.preview.ms < span.startMs || st.preview.ms > span.endMs {
		t.Errorf("preview cursor = %.1f, want inside the span %.1f..%.1f",
			st.preview.ms, span.startMs, span.endMs)
	}
	// The cursor is one of the export timeline's own frames.
	frames := exportTimeline(h.app.rep.bundle, span, st.currentSettings())
	found := false
	for _, fp := range frames {
		if fp == st.preview.point {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("preview point %+v is not one of the export's %d frames", st.preview.point, len(frames))
	}
	// The preview's round is the round the replay was showing.
	ri := h.app.rep.roundIndex
	if st.preview.point.roundIdx != ri {
		t.Errorf("preview round = %d, want the shown round %d", st.preview.point.roundIdx, ri)
	}
	for _, want := range []string{"再生", "前のラウンド", "次のラウンド", "UIを隠す (H)"} {
		if !tt.HasText(want) {
			t.Errorf("the preview transport does not show %q; texts: %q", want, tt.Texts())
		}
	}
}

// TestExportPreviewMatchesExportedFrame is the pixel test: the preview's frame at
// the export's own resolution must be the frame the export writes for the same
// time — same HUD, kill feed and drawings (EXP-2/EXP-11).
func TestExportPreviewMatchesExportedFrame(t *testing.T) {
	h := newPreviewHarness(t, 1, 2000)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export
	p := h.app.rep
	// Give the session a drawing and team names, so the compared frame carries
	// the burned-in extras too.
	p.drawRound = 0
	p.roundIndex = 0
	p.annotations = exportTestStroke("ann-preview", colorGold)
	st.defName, st.atkName = "OZE", "CGA"
	span := h.app.exportSpanFor(p, st.currentSettings())
	if !span.ok {
		t.Fatal("no span")
	}
	h.app.previewSeek((span.startMs + span.endMs) / 2)
	tt.Frame()

	// The live preview frame, as the dialog paints it, at the export resolution.
	exported, previewFrame := h.app.exportPreviewFrameState(p, st, previewTestRenderSize, previewTestRenderSize*9/16)
	if exported == nil || previewFrame == nil {
		t.Fatal("the preview resolved no frame")
	}
	previewImage := renderExportPreviewFrame(exported, previewFrame, previewTestRenderSize, previewTestRenderSize*9/16)

	// The export path's frame for the same time: a snapshot captured exactly as
	// a real export captures it, at the same resolution.
	settings := st.currentSettings()
	settings.width, settings.height = previewTestRenderSize, previewTestRenderSize*9/16
	snap, err := h.app.buildExportSnapshotSpan(p, settings, span)
	if err != nil {
		t.Fatalf("buildExportSnapshotSpan: %v", err)
	}
	var exportFrame *exportFrame
	for i := range snap.frames {
		if snap.frames[i].tMs == previewFrame.tMs {
			exportFrame = snap.frameAt(i)
			break
		}
	}
	if exportFrame == nil {
		t.Fatalf("the export snapshot has no frame at the preview's time %v", previewFrame.tMs)
	}
	exportImage := renderExportFrame(snap, exportFrame)

	// Both render the same frame data with the same painters, so the images must
	// agree; a handful of antialiasing pixels is tolerated.
	diff := countDifferentPixels(previewImage, exportImage)
	total := previewTestRenderSize * (previewTestRenderSize * 9 / 16)
	if diff > total/500 {
		t.Fatalf("the preview differs from the exported frame in %d pixels (of %d, %.2f%%)",
			diff, total, 100*float64(diff)/float64(total))
	}
	if got := countDistinctColors(previewImage, 3); got < 8 {
		t.Errorf("the preview image has %d distinct colors, want a painted frame", got)
	}
}

// TestExportPreviewMatchesExportedFrameRealReplay is the same pixel comparison
// on a real local replay (map art, agent icons and movement): the live preview's
// frame and the frame the export writes at the same time differ only by
// antialiasing. It skips when the local library has no vlrr replay.
func TestExportPreviewMatchesExportedFrameRealReplay(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	if p.bundle == nil || len(p.bundle.Rounds) == 0 {
		t.Skip("the replay has no rounds")
	}
	a.SetExportOpen(true)
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	st := &a.export
	span := a.exportSpanFor(p, st.currentSettings())
	if !span.ok {
		t.Skip("the replay has no exportable span")
	}
	// Seek into the round's play, where map art and players are drawn.
	a.previewSeek(span.startMs + (span.endMs-span.startMs)*0.5)
	tt.Frame()
	settings := st.currentSettings()
	settings.width, settings.height = previewTestRenderSize, previewTestRenderSize*9/16
	exported, previewFrame := a.exportPreviewFrameState(p, st, settings.width, settings.height)
	if exported == nil || previewFrame == nil {
		t.Fatal("the preview resolved no frame")
	}
	previewImage := renderExportPreviewFrame(exported, previewFrame, settings.width, settings.height)
	snap, err := a.buildExportSnapshotSpan(p, settings, span)
	if err != nil {
		t.Fatalf("buildExportSnapshotSpan: %v", err)
	}
	var exportFrame *exportFrame
	for i := range snap.frames {
		if math.Abs(snap.frames[i].tMs-previewFrame.tMs) < 1e-6 {
			exportFrame = snap.frameAt(i)
			break
		}
	}
	if exportFrame == nil {
		t.Fatalf("the export snapshot has no frame at the preview's time %v", previewFrame.tMs)
	}
	exportImage := renderExportFrame(snap, exportFrame)
	diff := countDifferentPixels(previewImage, exportImage)
	total := settings.width * settings.height
	if diff > total/500 {
		t.Fatalf("the preview differs from the exported frame in %d pixels (of %d, %.2f%%)",
			diff, total, 100*float64(diff)/float64(total))
	}
	if got := countDistinctColors(previewImage, 7); got < 20 {
		t.Errorf("the preview image has %d distinct colors, want a painted map", got)
	}
	t.Logf("real replay %q: preview and export frame agree (diff %d/%d pixels)", item.ID, diff, total)
}

func TestExportPreviewWindowPixels(t *testing.T) {
	h := newPreviewHarness(t, 1, 2000)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export
	r := st.preview.rect
	if r.W < 2 || r.H < 2 {
		t.Fatalf("the preview painted nothing (rect %+v)", r)
	}
	w, hh := int(math.Round(float64(r.W))), int(math.Round(float64(r.H)))
	snap, frame := h.app.exportPreviewFrameState(h.app.rep, st, w, hh)
	if snap == nil || frame == nil {
		t.Fatal("the preview resolved no frame")
	}
	want := renderExportPreviewFrame(snap, frame, w, hh)
	got := subImage(tt.Image(), r)
	if diff := countDifferentPixels(got, want); diff != 0 {
		t.Fatalf("the window's preview pixels differ from the painted frame in %d pixels", diff)
	}
}

// TestExportPreviewSettingsPaint checks the preview repaints when the settings
// that shape the burnt-in frame change: the HUD overlay, the team names, the
// drawings and the burned-in speed label (EXP-5/EXP-9/EXP-10/EXP-11).
func TestExportPreviewSettingsPaint(t *testing.T) {
	h := newPreviewHarness(t, 1, 2000)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export
	p := h.app.rep
	p.drawRound = 0
	p.roundIndex = 0
	p.annotations = exportTestStroke("ann-preview", colorGold)

	render := func(t *testing.T) *image.RGBA {
		t.Helper()
		snap, frame := h.app.exportPreviewFrameState(p, st, previewTestRenderSize, previewTestRenderSize*9/16)
		if snap == nil || frame == nil {
			t.Fatal("the preview resolved no frame")
		}
		return renderExportPreviewFrame(snap, frame, previewTestRenderSize, previewTestRenderSize*9/16)
	}

	base := render(t)
	if st.includeHUD {
		st.includeHUD = false
		tt.Frame()
		noHUD := render(t)
		if diff := countDifferentPixels(base, noHUD); diff < 500 {
			t.Errorf("HUD on/off differ in %d pixels, want the burned-in HUD repainted", diff)
		}
		st.includeHUD = true
		tt.Frame()
	}
	// The team names are drawn on the scoreboard.
	base = render(t)
	st.defName, st.atkName = "OZE", "CGA"
	tt.Frame()
	named := render(t)
	if diff := countDifferentPixels(base, named); diff == 0 {
		t.Error("the team names did not reach the preview")
	}
	st.defName, st.atkName = "", ""
	tt.Frame()
	// The round's drawing is burnt in while the option is on (the harness replay
	// has no map art to pin strokes to, so the drawing option is tested on the
	// synthetic renderer snapshot instead — see TestPaintExportPreviewOptions).
	st.includeDrawings = true
	tt.Frame()
	// The speed label burnt into the bottom-left pill changes with the speed.
	st.speed = 2
	tt.Frame()
	fast := render(t)
	st.speed = 1
	tt.Frame()
	slow := render(t)
	if diff := countDifferentPixels(fast, slow); diff == 0 {
		t.Error("the burned-in speed label did not reach the preview")
	}
	st.speed = exportDefaultSpeed
	tt.Frame()
}

// TestPaintExportPreviewOptions checks paintExportPreview itself — the renderer
// the dialog paints through — honours the burnt-in options on a snapshot with map
// art: the HUD overlay, the round's drawing and the team names all change the
// preview's pixels, and the preview is the export frame at the preview's size.
func TestPaintExportPreviewOptions(t *testing.T) {
	size := previewTestRenderSize
	height := size * 9 / 16
	base := exportSettings{
		width: size, height: height, fps: 30,
		includeHUD: true, includeKillFeed: true, includeDrawings: true,
		speed: 2, defName: "OZE", atkName: "CGA",
	}
	render := func(t *testing.T, opts exportSettings, frame *exportFrame) *image.RGBA {
		t.Helper()
		snap := previewTestSnapshot(t, opts)
		return renderExportPreviewFrame(snap, frame, size, height)
	}
	with := func(fn func(*exportSettings)) exportSettings {
		out := base
		fn(&out)
		return out
	}
	baseImage := render(t, base, exportTestFrameWithDrawings(previewTestSnapshot(t, base)))

	noHUD := render(t, with(func(s *exportSettings) { s.includeHUD = false }), exportTestFrame())
	if diff := countDifferentPixels(baseImage, noHUD); diff < 500 {
		t.Errorf("HUD on/off differ in %d pixels, want the HUD repainted", diff)
	}
	noFeed := render(t, with(func(s *exportSettings) { s.includeKillFeed = false }), exportTestFrameWithDrawings(previewTestSnapshot(t, base)))
	if diff := countDifferentPixels(baseImage, noFeed); diff == 0 {
		t.Error("the kill feed option did not reach the preview")
	}
	noDrawings := render(t, with(func(s *exportSettings) { s.includeDrawings = false }), exportTestFrame())
	full := image.Rect(0, 0, size, height)
	goldOn := countColor(baseImage, full, ui.Hex(colorGold))
	goldOff := countColor(noDrawings, full, ui.Hex(colorGold))
	if goldOn <= goldOff {
		t.Errorf("gold stroke pixels with drawings = %d, without = %d, want the stroke painted",
			goldOn, goldOff)
	}
	named := render(t, with(func(s *exportSettings) { s.defName, s.atkName = "", "" }), exportTestFrame())
	if diff := countDifferentPixels(baseImage, named); diff == 0 {
		t.Error("the team names did not reach the preview")
	}
}

// TestExportPreviewTransport checks the preview clock and its transport: play and
// pause advance and hold the cursor, the 前のラウンド/次のラウンド buttons move between rounds and
// stop at the ends, and seeking clamps into the configured range (EXP-19).
func TestExportPreviewTransport(t *testing.T) {
	h := newPreviewHarness(t, 3, 2000)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export
	p := h.app.rep

	// Open on the first round; 前のラウンド is disabled there, 次のラウンド works.
	if got := st.preview.point.roundIdx; got != 0 {
		t.Fatalf("preview opened on round %d, want 0", got)
	}
	if info, ok := tt.Access("前のラウンド"); !ok || !info.Disabled {
		t.Errorf("前のラウンド = %+v (found %v), want it disabled on the first round", info, ok)
	}
	if err := tt.Click("次のラウンド"); err != nil {
		t.Fatalf("click 次のラウンド: %v", err)
	}
	tt.Frame()
	if got := st.preview.point.roundIdx; got != 1 {
		t.Fatalf("preview after 次のラウンド on round %d, want 1", got)
	}
	if want := float64(p.bundle.Rounds[1].ResetMs); st.preview.ms != want {
		t.Errorf("preview after 次のラウンド = %.1f, want the round start %.1f", st.preview.ms, want)
	}
	if err := tt.Click("次のラウンド"); err != nil {
		t.Fatalf("click 次のラウンド: %v", err)
	}
	tt.Frame()
	if got := st.preview.point.roundIdx; got != 2 {
		t.Fatalf("preview after second 次のラウンド on round %d, want 2", got)
	}
	if info, ok := tt.Access("次のラウンド"); !ok || !info.Disabled {
		t.Errorf("次のラウンド = %+v (found %v), want it disabled on the last round", info, ok)
	}
	if err := tt.Click("前のラウンド"); err != nil {
		t.Fatalf("click 前のラウンド: %v", err)
	}
	tt.Frame()
	if got := st.preview.point.roundIdx; got != 1 {
		t.Errorf("preview after 前のラウンド on round %d, want 1", got)
	}

	// Play advances the preview clock at the export speed; pause holds it. 全体
	// fixes the range across every round, so the clamp assertions below are
	// about the range rather than about 現在のラウンド following the cursor.
	if err := tt.Click("全体"); err != nil {
		t.Fatalf("click 全体: %v", err)
	}
	tt.Frame()
	span := h.app.exportSpanFor(p, st.currentSettings())
	if !span.ok {
		t.Fatal("no span")
	}
	h.app.previewSeek(span.startMs)
	tt.Frame()
	startMs := st.preview.ms
	if err := tt.Click("再生"); err != nil {
		t.Fatalf("click 再生: %v", err)
	}
	tt.Frame()
	if !st.preview.playing {
		t.Fatal("再生 did not start the preview clock")
	}
	tt.Advance(60 * time.Millisecond)
	tt.Frame()
	advanced := st.preview.ms
	if advanced <= startMs {
		t.Errorf("the playing preview did not advance: %.1f → %.1f", startMs, advanced)
	}
	if err := tt.Click("一時停止"); err != nil {
		t.Fatalf("click 一時停止: %v", err)
	}
	tt.Frame()
	if st.preview.playing {
		t.Fatal("一時停止 did not stop the preview clock")
	}
	held := st.preview.ms
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if st.preview.ms != held {
		t.Errorf("the paused preview moved: %.1f → %.1f", held, st.preview.ms)
	}

	// Play clamps at the end of the range and stops.
	h.app.previewSeek(span.endMs)
	tt.Frame()
	if err := tt.Click("再生"); err != nil {
		t.Fatalf("click 再生 at the end: %v", err)
	}
	tt.Frame()
	if !st.preview.playing {
		t.Fatal("再生 at the end did not restart the preview from the range start")
	}
	if st.preview.ms < span.startMs || st.preview.ms > span.endMs {
		t.Errorf("restarted preview cursor = %.1f, want inside the range", st.preview.ms)
	}
	tt.Advance(5 * time.Second)
	tt.Frame()
	if st.preview.playing {
		t.Error("the preview kept playing past the end of the range")
	}
	if st.preview.ms > span.endMs {
		t.Errorf("the preview ran past the range end: %.1f > %.1f", st.preview.ms, span.endMs)
	}

	// Seeking clamps into the configured range.
	h.app.previewSeek(-1e9)
	tt.Frame()
	if st.preview.ms < span.startMs {
		t.Errorf("seeking far left gave %.1f, want the range start %.1f", st.preview.ms, span.startMs)
	}
	h.app.previewSeek(1e9)
	tt.Frame()
	if st.preview.ms > span.endMs {
		t.Errorf("seeking far right gave %.1f, want the range end %.1f", st.preview.ms, span.endMs)
	}
}

// TestExportPreviewKeyboard checks EXP-19: Space toggles the preview clock, H
// hides the settings half of the dialog and ←/→ seek a second inside the range,
// while the main replay's keyboard stays out of the dialog.
func TestExportPreviewKeyboard(t *testing.T) {
	h := newPreviewHarness(t, 3, 2000)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export
	// The preview box takes the keyboard focus as the dialog opens (it is the
	// dialog's Space/←→ target and now carries a visible focus ring, I-01);
	// clicking it keeps the focus there, so the dialog's keys stay the preview's.
	tt.ClickAt(st.preview.rect.X+st.preview.rect.W/2, st.preview.rect.Y+st.preview.rect.H/2)
	tt.Frame()

	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if !st.preview.playing {
		t.Fatal("Space did not start the preview")
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if st.preview.playing {
		t.Fatal("Space did not stop the preview")
	}

	before := st.preview.ms
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if st.preview.ms <= before {
		t.Errorf("→ did not seek forward: %.1f → %.1f", before, st.preview.ms)
	}
	if step := st.preview.ms - before; math.Abs(step-1000) > 100 {
		t.Errorf("→ seeked %v ms, want about a second", step)
	}
	before = st.preview.ms
	tt.Key(ui.Shift, ui.KeyLeft)
	tt.Frame()
	if st.preview.ms >= before {
		t.Errorf("Shift+← did not seek back: %.1f → %.1f", before, st.preview.ms)
	}

	// H hides the settings, the header keeps the way back.
	if !tt.HasText("購入フェーズ") {
		t.Fatalf("the settings are missing before H; texts: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyH)
	tt.Frame()
	if !st.preview.hideUI {
		t.Fatal("H did not hide the preview UI")
	}
	if tt.HasText("購入フェーズ") {
		t.Errorf("H left the settings built; texts: %q", tt.Texts())
	}
	// The preview takes the room the settings had, but stays inside the window.
	if st.preview.rect.H < 2 || float64(st.preview.rect.Y+st.preview.rect.H) > 780 {
		t.Errorf("hidden-UI preview rect %+v does not fit the 1100×780 window", st.preview.rect)
	}
	if !tt.HasText("設定を表示 (H)") {
		t.Errorf("H left no way back; texts: %q", tt.Texts())
	}
	if tt.HasText("UIを隠す (H)") {
		t.Errorf("the hidden preview still offers the hide button; texts: %q", tt.Texts())
	}
	if err := tt.Click("設定を表示 (H)"); err != nil {
		t.Fatalf("click 設定を表示 (H): %v", err)
	}
	tt.Frame()
	if st.preview.hideUI || !tt.HasText("購入フェーズ") {
		t.Error("設定を表示 (H) did not bring the settings back")
	}
}

// TestExportPreviewNeverStartsExport checks the preview transport only moves the
// preview: no export session starts, no frame is written and the main replay
// stays paused behind the dialog.
func TestExportPreviewNeverStartsExport(t *testing.T) {
	h := newPreviewHarness(t, 3, 2000)
	backend := &fakeExportBackend{caps: fakeCaps(true), dirPath: t.TempDir()}
	h.app.exportAPI = backend
	h.app.export.caps = fakeCaps(true)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export

	h.app.previewSeek(float64(h.app.rep.bundle.Rounds[1].ResetMs) + 500)
	h.app.previewTogglePlaying()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("次のラウンド"); err != nil {
		t.Fatalf("click 次のラウンド: %v", err)
	}
	tt.Frame()
	if st.phase != exportIdle || st.pendingStart {
		t.Errorf("the preview started an export: phase %v pending %v", st.phase, st.pendingStart)
	}
	if backend.started != nil {
		t.Error("the preview opened a manager session")
	}
	if h.app.rep.clock.isPlaying() {
		t.Error("the replay started playing while the export dialog was open")
	}
}

// TestExportPreviewExportFromPreviewRound checks starting an export while the
// preview shows another round exports that configured round from its own start:
// the preview cursor only picks the 現在のラウンド target, never the export's
// first frame.
func TestExportPreviewExportFromPreviewRound(t *testing.T) {
	h := newPreviewHarness(t, 3, 2000)
	backend := &fakeExportBackend{caps: fakeCaps(true), dirPath: t.TempDir()}
	h.app.exportAPI = backend
	h.app.export.caps = fakeCaps(true)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export
	p := h.app.rep

	if err := tt.Click("次のラウンド"); err != nil {
		t.Fatalf("click 次のラウンド: %v", err)
	}
	tt.Frame()
	if got := st.preview.point.roundIdx; got != 1 {
		t.Fatalf("the preview is on round %d, want round 1", got)
	}
	// Seek into the middle of the round: the export must still start at its
	// beginning.
	h.app.previewSeek(st.preview.ms + 500)
	tt.Frame()
	if err := tt.Click("書き出しを開始"); err != nil {
		t.Fatalf("click 書き出しを開始: %v", err)
	}
	tt.Frame() // applyExportStart
	deadline := time.Now().Add(120 * time.Second)
	for st.phase != exportDone && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(2 * time.Millisecond)
	}
	if st.phase != exportDone {
		t.Fatalf("phase = %v after the export, want done (err %q)", st.phase, st.errMsg)
	}
	span := exportSpanRounds(p.bundle, 1, 1)
	wantFrames := exportTimelineCount(p.bundle, span, st.currentSettings(), 0)
	if st.total != wantFrames {
		t.Errorf("exported %d frames, want round 2's %d", st.total, wantFrames)
	}
	if backend.started == nil {
		t.Fatal("the backend's Start was never called")
	}
	if !strings.Contains(backend.started.hint, "R2") {
		t.Errorf("filename hint = %q, want the previewed round R2", backend.started.hint)
	}
	if backend.framesWritten != wantFrames {
		t.Errorf("frames written = %d, want %d", backend.framesWritten, wantFrames)
	}
}

// TestExportPreviewPausesForExportAndClose checks the preview stops for a real
// export and closing/reopening the dialog pauses and resets it (EXP-2/EXP-16).
func TestExportPreviewPausesForExportAndClose(t *testing.T) {
	h := newPreviewHarness(t, 3, 2000)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export

	// A running export owns the bundle: the preview stops and its transport is
	// disabled, and the preview panel gives the room to the progress read-out.
	st.preview.playing = true
	st.phase = exportRendering
	st.done, st.total = 1, 60
	st.events = make(chan exportEvent, 4)
	tt.Frame()
	if st.preview.playing {
		t.Error("the preview kept playing during an export")
	}
	if st.preview.layout.previewW != 0 {
		t.Errorf("the preview still takes room during an export: %+v", st.preview.layout)
	}
	if info, ok := tt.Access("再生"); ok && !info.Disabled {
		t.Errorf("再生 = %+v, want it disabled during an export", info)
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if st.preview.playing {
		t.Error("Space started the preview during an export")
	}
	st.events <- exportEvent{kind: exportEventCancelled}
	tt.Frame()
	if st.phase != exportIdle {
		t.Fatalf("phase after the cancelled event = %v, want idle", st.phase)
	}
	if st.preview.layout.previewW < 2 {
		t.Error("the preview did not come back after the export")
	}

	// The finished result hides the preview the same way, and Space never runs
	// the clock behind it.
	st.phase = exportDone
	st.name, st.path, st.sizeBytes, st.frames = "x.mp4", "/tmp/x.mp4", 10, 30
	tt.Frame()
	h.app.previewTogglePlaying()
	tt.Frame()
	if st.preview.playing {
		t.Error("the preview clock ran behind the finished result")
	}
	if st.preview.layout.previewW != 0 {
		t.Errorf("the finished result still shows the preview: %+v", st.preview.layout)
	}
	st.phase = exportIdle
	tt.Frame()

	// Closing pauses the preview clock and reopening starts it over at the
	// replay's playhead, paused.
	h.app.previewSeek(float64(h.app.rep.bundle.Rounds[2].ResetMs))
	st.preview.playing = true
	h.app.SetExportOpen(false)
	if st.preview.playing {
		t.Error("closing the dialog left the preview playing")
	}
	if st.preview.pointOK {
		t.Error("closing the dialog kept the preview's frame")
	}
	h.app.SetExportOpen(true)
	tt.Frame()
	if st.preview.playing {
		t.Error("reopening the dialog started the preview")
	}
	if !st.preview.pointOK {
		t.Error("reopening the dialog resolved no preview frame")
	}
	if st.preview.hideUI {
		t.Error("reopening the dialog kept the hidden-UI state")
	}
	if got := st.preview.point.roundIdx; got != h.app.rep.roundIndex {
		t.Errorf("reopened preview round = %d, want the replay's round %d",
			got, h.app.rep.roundIndex)
	}
}

// TestExportPreviewRangeReflected checks the range choice and the export speed
// reach the preview: 全体 widens it across every round and the buy modes change
// which timeline frames a cursor over the buy phase resolves to (EXP-3/EXP-4).
func TestExportPreviewRangeReflected(t *testing.T) {
	h := newPreviewHarness(t, 3, 2000)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export
	p := h.app.rep

	// 全体: the preview's range spans every round, and its transport can walk
	// them without the range following the cursor.
	if err := tt.Click("全体"); err != nil {
		t.Fatalf("click 全体: %v", err)
	}
	tt.Frame()
	span := h.app.exportSpanFor(p, st.currentSettings())
	if span.firstRound != 0 || span.lastRound != len(p.bundle.Rounds)-1 {
		t.Fatalf("all-rounds span = %+v, want every round", span)
	}
	h.app.previewSeek(span.endMs)
	tt.Frame()
	if st.preview.ms > span.endMs || st.preview.ms < span.startMs {
		t.Errorf("preview cursor %.1f outside the all-rounds span %.1f..%.1f",
			st.preview.ms, span.startMs, span.endMs)
	}
	// The seek slider follows the round, not the whole range: the current
	// round's bounds are inside the span.
	ri := st.preview.point.roundIdx
	round := p.bundle.Rounds[ri]
	if st.preview.ms < float64(round.ResetMs) || st.preview.ms > float64(round.EndMs) {
		t.Errorf("preview cursor %.1f outside its round %d", st.preview.ms, ri)
	}

	// 現在のラウンド follows the preview: pressing 次のラウンド in that mode re-resolves
	// the range to the new round.
	if err := tt.Click("現在のラウンド"); err != nil {
		t.Fatalf("click 現在のラウンド: %v", err)
	}
	tt.Frame()
	if err := tt.Click("前のラウンド"); err != nil {
		t.Fatalf("click 前のラウンド: %v", err)
	}
	tt.Frame()
	cur := h.app.exportSpanFor(p, st.currentSettings())
	if cur.firstRound != st.preview.point.roundIdx || cur.lastRound != cur.firstRound {
		t.Errorf("現在のラウンド span = %+v, want the preview's round %d",
			cur, st.preview.point.roundIdx)
	}
}

// TestExportNearestFramePoint checks the preview's frame resolution against the
// export timeline: the frame is always one of the timeline's own frames, it is
// the nearest one, a cursor in the buy phase resolves to the first exported
// frame, and the three buy modes resolve different frames there (EXP-4/EXP-5).
func TestExportNearestFramePoint(t *testing.T) {
	b := exportTimelineTestBundle()
	span := exportSpanAt(b, 0, exportRangeAll)
	for _, tc := range []struct {
		name string
		s    exportSettings
	}{
		{"skip2s 2x", exportSettings{buyMode: exportBuySkip2s, speed: 2, fps: 30}},
		{"normal 1x", exportSettings{buyMode: exportBuyNormal, speed: 1, fps: 30}},
		{"fast3x 2x", exportSettings{buyMode: exportBuyFast3x, speed: 2, fps: 30}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			timeline := exportTimeline(b, span, tc.s)
			byTime := func(fp exportFramePoint) bool {
				for _, want := range timeline {
					if want == fp {
						return true
					}
				}
				return false
			}
			for _, at := range []float64{0, 1_000, 9_500, 15_000, 29_999, 30_000, 45_000, 60_000, 61_000} {
				got, ok := exportNearestFramePoint(b, span, tc.s, at)
				if !ok {
					t.Fatalf("no frame near %v", at)
				}
				if !byTime(got) {
					t.Fatalf("frame near %v = %+v, which is not in the export timeline", at, got)
				}
				// The preview works inside the cursor's round, as 現在のラウンド
				// does: the nearest frame of that round is what it paints.
				clamped := exportClampMs(at, span.startMs, span.endMs)
				ri := replay.FindRoundIndexAtTime(b.Rounds, clamped)
				var nearest exportFramePoint
				best := math.Inf(1)
				for _, fp := range timeline {
					if fp.roundIdx != ri {
						continue
					}
					if d := math.Abs(fp.tMs - clamped); d < best {
						best, nearest = d, fp
					}
				}
				if got != nearest {
					t.Fatalf("frame near %v = %+v (%.1f away), want the round's nearest %+v (%.1f away)",
						at, got, math.Abs(got.tMs-clamped), nearest, best)
				}
			}
			// A cursor in the buy phase a mode clips away resolves to the round's
			// first exported frame.
			got, ok := exportNearestFramePoint(b, span, tc.s, 2_000)
			if !ok {
				t.Fatal("no frame near the buy phase")
			}
			if tc.s.buyMode == exportBuySkip2s && got != timeline[0] {
				t.Errorf("skip2s cursor in the buy phase resolved %+v, want the first exported frame %+v",
					got, timeline[0])
			}
		})
	}
	// The buy modes disagree inside the buy phase: normal steps 1000/30 ms from
	// the reset, fast3x takes three of those steps at a time.
	normal := exportSettings{buyMode: exportBuyNormal, speed: 1, fps: 30}
	fast := exportSettings{buyMode: exportBuyFast3x, speed: 1, fps: 30}
	at := 2_551.0
	n, _ := exportNearestFramePoint(b, span, normal, at)
	f, _ := exportNearestFramePoint(b, span, fast, at)
	if n == f {
		t.Errorf("normal and fast3x resolved the same frame %+v inside the buy phase", n)
	}
	if math.Abs(f.tMs-at) < math.Abs(n.tMs-at) {
		t.Errorf("fast3x frame %+v is nearer %v than normal's %+v; the fast mode steps over the buy phase",
			f, at, n)
	}
}

// TestExportRoundWalkMatchesTimeline checks the single-round walk the preview
// uses is exactly the per-round part of the export timeline (the refactor that
// lets the preview resolve a frame without walking the whole range).
func TestExportRoundWalkMatchesTimeline(t *testing.T) {
	b := exportTimelineTestBundle()
	b.Rounds = append(b.Rounds, replay.Round{
		RoundNumber: 2, ResetMs: 60_000, BuyEndMs: 70_000, EndMs: 90_000,
	})
	span := exportSpanAt(b, 0, exportRangeAll)
	for _, mode := range []exportBuyMode{exportBuySkip2s, exportBuyFast3x, exportBuyNormal} {
		all := exportFramePoints(b, span, mode, 2, 30)
		for ri := range b.Rounds {
			var want []exportFramePoint
			for _, fp := range all {
				if fp.roundIdx == ri {
					want = append(want, fp)
				}
			}
			var got []exportFramePoint
			exportRoundWalk(b, span, ri, mode, 2, 30, func(fp exportFramePoint) bool {
				got = append(got, fp)
				return true
			})
			if len(got) != len(want) {
				t.Fatalf("mode %d round %d: walk has %d frames, timeline %d",
					mode, ri, len(got), len(want))
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("mode %d round %d frame %d = %+v, timeline %+v",
						mode, ri, i, got[i], want[i])
				}
			}
		}
	}
}

// TestExportPreviewSquareSize checks a square export previews square: the layout
// follows the chosen resolution's aspect (EXP-2/EXP-6).
func TestExportPreviewSquareSize(t *testing.T) {
	h := newPreviewHarness(t, 1, 2000)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export
	if err := tt.Click("1080×1080 (1:1)"); err != nil {
		t.Fatalf("click the square resolution: %v", err)
	}
	tt.Frame()
	lay := st.preview.layout
	if lay.previewW < 2 || lay.previewH < 2 {
		t.Fatalf("the square preview is missing: %+v", lay)
	}
	if math.Abs(float64(lay.previewW-lay.previewH)) > 1 {
		t.Errorf("square export preview = %.1fx%.1f, want a square", lay.previewW, lay.previewH)
	}
	region := subImage(tt.Image(), st.preview.rect)
	if got := countDistinctColors(region, 3); got < 6 {
		t.Errorf("the square preview has %d distinct colors, want a painted frame", got)
	}
}

// TestExportPreviewPausesReplayOnOpen checks EXP-1/EXP-2: opening the dialog
// pauses the replay and the preview starts on the round that was showing.
func TestExportPreviewPausesReplayOnOpen(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	p := h.app.rep
	p.clock.seek(1200, time.Now())
	p.clock.play(time.Now())
	p.prepare(p.clock.T())
	h.app.SetExportOpen(true)
	if p.clock.isPlaying() {
		t.Error("opening the export dialog left the replay playing")
	}
	st := &h.app.export
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	if !st.preview.pointOK {
		t.Fatal("the preview resolved no frame")
	}
	ri := replay.FindRoundIndexAtTime(p.bundle.Rounds, p.clock.T())
	if got := st.preview.point.roundIdx; got != ri {
		t.Errorf("the preview opened on round %d, want the paused round %d", got, ri)
	}
	if got := st.preview.ms; got < float64(p.bundle.Rounds[ri].ResetMs) ||
		got > float64(p.bundle.Rounds[ri].EndMs) {
		t.Errorf("the preview opened at %.0f, outside the paused round", got)
	}
}

// TestExportNewExportKeepsSettings checks the result-state polish: 新しい書き出し
// clears the finished result but keeps the settings the user chose, so a second
// export is one click away.
func TestExportNewExportKeepsSettings(t *testing.T) {
	h := newPreviewHarness(t, 3, 2000)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export
	if err := tt.Click("3倍速で早送り"); err != nil {
		t.Fatalf("click 3倍速で早送り: %v", err)
	}
	tt.Frame()
	if err := tt.Click("1.5x"); err != nil {
		t.Fatalf("click 1.5x: %v", err)
	}
	tt.Frame()
	st.defName, st.atkName = "OZE", "CGA"
	st.phase = exportDone
	st.name, st.path, st.sizeBytes, st.frames = "x.mp4", "/tmp/x.mp4", 10, 30
	tt.Frame()
	if err := tt.Click("新しい書き出し"); err != nil {
		t.Fatalf("click 新しい書き出し: %v", err)
	}
	tt.Frame()
	if st.phase != exportIdle {
		t.Fatalf("phase after 新しい書き出し = %v, want idle", st.phase)
	}
	if st.buyMode != exportBuyFast3x || !exportSpeedEquals(st.speed, 1.5) ||
		st.defName != "OZE" || st.atkName != "CGA" {
		t.Errorf("新しい書き出し lost the settings: buy=%v speed=%v names=%q/%q",
			st.buyMode, st.speed, st.defName, st.atkName)
	}
	if st.preview.layout.previewW < 2 {
		t.Error("新しい書き出し did not bring the preview back")
	}
}

// TestExportPreviewSeekSlider checks the round-local seek slider: a click near
// its right end moves the preview cursor into the right part of the round and a
// click at its left end returns it to the round start (EXP-19).
func TestExportPreviewSeekSlider(t *testing.T) {
	h := newPreviewHarness(t, 1, 4000)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export
	p := h.app.rep
	span := h.app.exportSpanFor(p, st.currentSettings())
	if !span.ok {
		t.Fatal("no span")
	}
	var slider ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleSlider && strings.Contains(info.Description, "ラウンド内をシーク") {
			slider = info
			break
		}
	}
	if slider.Bounds.W < 20 {
		t.Fatalf("the preview's seek slider is missing: %+v; texts: %q", slider, tt.Texts())
	}
	clickFrac := func(frac float32) {
		tt.ClickAt(slider.Bounds.X+slider.Bounds.W*frac, slider.Bounds.Y+slider.Bounds.H/2)
		tt.Frame()
	}
	clickFrac(0.85)
	round := p.bundle.Rounds[st.preview.point.roundIdx]
	mid := float64(round.ResetMs) + float64(round.EndMs-round.ResetMs)*0.75
	if st.preview.ms < mid {
		t.Errorf("the slider at 85%% gave %.0f, want it past %.0f", st.preview.ms, mid)
	}
	if st.preview.ms > float64(round.EndMs) {
		t.Errorf("the slider gave %.0f, past the round's end %d", st.preview.ms, round.EndMs)
	}
	clickFrac(0.02)
	if st.preview.ms > float64(round.ResetMs)+500 {
		t.Errorf("the slider at its left end gave %.0f, want the round start %d",
			st.preview.ms, round.ResetMs)
	}
	if !st.preview.pointOK {
		t.Error("the slider left the preview without a frame")
	}
}

// TestExportPreviewPlayRollsIntoNextRound checks playing in the default
// 現在のラウンド mode rolls on into the following round, because that range
// follows the preview, and that the previewed round changes with it (EXP-2).
func TestExportPreviewPlayRollsIntoNextRound(t *testing.T) {
	h := newPreviewHarness(t, 3, 2000)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export
	if got := st.preview.point.roundIdx; got != 0 {
		t.Fatalf("preview opened on round %d, want 0", got)
	}
	h.app.previewSeek(st.preview.ms)
	h.app.previewTogglePlaying()
	tt.Frame()
	if !st.preview.playing {
		t.Fatal("the preview did not start playing")
	}
	// The tester's clock moves in steps the preview ticks clamp to 100 ms, so a
	// handful of frames crosses the 2 s round at the default 2× speed.
	deadline := time.Now().Add(5 * time.Second)
	for st.preview.point.roundIdx == 0 && time.Now().Before(deadline) {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	if st.preview.point.roundIdx == 0 {
		t.Fatalf("playing did not roll into the next round (cursor %.0f, playing %v)",
			st.preview.ms, st.preview.playing)
	}
	if !st.preview.playing {
		t.Error("the preview stopped at the round boundary instead of rolling on")
	}
	// The follow-up round is now the 現在のラウンド range.
	span := h.app.exportSpanFor(h.app.rep, st.currentSettings())
	if span.firstRound != st.preview.point.roundIdx {
		t.Errorf("range after rolling = %+v, want the preview's round %d",
			span, st.preview.point.roundIdx)
	}
}

// TestExportPreviewEscapeClosesAndPauses checks Escape still closes the dialog
// (the modal's own key) and the preview clock stops with it.
func TestExportPreviewEscapeClosesAndPauses(t *testing.T) {
	h := newPreviewHarness(t, 2, 2000)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export
	h.app.previewTogglePlaying()
	tt.Frame()
	if !st.preview.playing {
		t.Fatal("the preview did not start playing")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if st.open {
		t.Fatal("Escape did not close the export dialog")
	}
	if st.preview.playing {
		t.Error("closing the dialog with Escape left the preview playing")
	}
	if h.app.rep.clock.isPlaying() {
		// The main replay stays paused: opening the dialog paused it, as React
		// pauses playback when the export overlay opens.
		t.Error("closing the export dialog resumed the replay")
	}
}

// TestExportPreviewPaintSpeed logs how fast the preview paints a frame, so the
// report can state the live preview's measured cost. It is not an assertion
// test: the preview only has to stay interactive.
func TestExportPreviewPaintSpeed(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	h := newPreviewHarness(t, 1, 2000)
	tt := ui.NewTester(h.app.View, 1200, 900)
	tt.Frame()
	st := &h.app.export
	r := st.preview.rect
	w, hh := int(r.W), int(r.H)
	snap, frame := h.app.exportPreviewFrameState(h.app.rep, st, w, hh)
	if snap == nil || frame == nil {
		t.Fatal("the preview resolved no frame")
	}
	started := time.Now()
	const n = 20
	for i := 0; i < n; i++ {
		_ = renderExportPreviewFrame(snap, frame, w, hh)
	}
	per := time.Since(started) / n
	t.Logf("preview %dx%d: %v per frame (%.1f ms, %.0f fps)",
		w, hh, per, float64(per.Microseconds())/1000, 1/per.Seconds())
}
