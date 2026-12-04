package nativeui

// Tests for the 定規 display layer (drawing.go, drawingview.go, settings.go): a
// ruler is a mark, so the layer only decides whether it is painted and whether
// the hit test sees it — the data, the undo history and the session file keep
// the measurement either way.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
)

// rulerOnlySession is an open round whose only drawing is a distance
// measurement, committed to the session as a drawn ruler is.
func rulerOnlySession(t *testing.T) (*App, *replaySession, string) {
	t.Helper()
	a, p := drawingTestSession(t)
	p.roundIndex = 0
	p.adoptRound(0)
	id := addRulerMark(p, [2]float64{-2500, 3000}, [2]float64{1500, 3000})
	p.commitDrawing()
	return a, p, id
}

// paintTactical is a renderPaint callback for the round's tactical layer.
func paintTactical(p *replaySession) func(pt *ui.Painter, r ui.Rect) {
	return func(pt *ui.Painter, r ui.Rect) {
		drawTacticalLayer(p, pt, newMapViewport(r))
	}
}

// TestRulerLayerHidesTheMeasurement checks the 定規 layer: on by default the
// measurement paints and is selectable, off it paints nothing and cannot be
// selected, and the round, the undo history and the saved session keep it.
func TestRulerLayerHidesTheMeasurement(t *testing.T) {
	a, p, id := rulerOnlySession(t)
	paint := paintTactical(p)
	midX, midY := canvasOf(p, -500, 3000)

	if !p.showRuler() {
		t.Fatal("a session that never applied display settings hides the ruler")
	}
	if got := paintedPixels(renderPaint(t, 600, 600, paint)); got == 0 {
		t.Fatal("the ruler painted no pixels with the 定規 layer on")
	}
	if hit := hitAt(p, midX, midY); hit.id != id {
		t.Fatalf("hit on the shown ruler = %+v, want %q", hit, id)
	}

	// The layer off is what applyDisplayPrefs installs for showRuler=false.
	p.pushUndo()
	undoSteps := len(p.undo)
	p.display.hideRuler = true
	if got := paintedPixels(renderPaint(t, 600, 600, paint)); got != 0 {
		t.Errorf("the hidden ruler still painted %d pixels", got)
	}
	if hit := hitAt(p, midX, midY); hit.valid() {
		t.Errorf("a hidden ruler is selectable: %+v", hit)
	}
	if len(p.undo) != undoSteps {
		t.Error("hiding the ruler recorded an undo step")
	}
	if len(p.annotations) != 1 || p.annotations[0].ID != id {
		t.Fatalf("hiding the layer changed the round: %+v", p.annotations)
	}
	// The round in the session, and on disk, still carries the measurement.
	if got := len(p.sess.Drawings[p.roundKey()].Annotations); got != 1 {
		t.Errorf("hiding the layer dropped the round's marks: %+v", p.sess.Drawings)
	}
	a.applyPending()
	data, err := a.sessions.Get(p.id)
	if err != nil {
		t.Fatalf("session Get: %v", err)
	}
	marks := data.Drawings[p.roundKey()].Annotations
	if len(marks) != 1 || marks[0].ID != id || marks[0].Kind != session.RulerMarkKind {
		t.Fatalf("the hidden ruler is not in the saved round: %+v", marks)
	}
	if marks[0].Label == "" {
		t.Error("the saved ruler lost its read-out")
	}

	// Turning the layer back on paints it again.
	p.display.hideRuler = false
	if got := paintedPixels(renderPaint(t, 600, 600, paint)); got == 0 {
		t.Error("the ruler did not come back when the layer was turned on")
	}
	if hit := hitAt(p, midX, midY); hit.id != id {
		t.Errorf("hit on the shown ruler = %+v, want %q", hit, id)
	}
}

// TestRulerLayerHidesTheDraftToo checks a ruler being dragged follows the same
// layer: with 定規 off, the half-dragged measurement paints nothing.
func TestRulerLayerHidesTheDraftToo(t *testing.T) {
	_, p := drawingTestSession(t)
	p.roundIndex = 0
	p.adoptRound(0)
	p.tool = toolRuler
	paint := paintTactical(p)

	startX, startY := canvasOf(p, -2000, -1000)
	endX, endY := canvasOf(p, 2000, 2000)
	lx, ly := localOf(p, startX, startY)
	input(p, ui.InputPointerDown, lx, ly, 0)
	ex, ey := localOf(p, endX, endY)
	input(p, ui.InputPointerMove, ex, ey, 0)
	if p.draft == nil {
		t.Fatal("the ruler drag did not draft a measurement")
	}
	if got := paintedPixels(renderPaint(t, 600, 600, paint)); got == 0 {
		t.Fatal("the dragged ruler painted no pixels with the layer on")
	}
	p.display.hideRuler = true
	if got := paintedPixels(renderPaint(t, 600, 600, paint)); got != 0 {
		t.Errorf("a hidden draft painted %d pixels", got)
	}
	// The drag still commits: hiding a layer is not cancelling the gesture.
	p.display.hideRuler = false
	input(p, ui.InputPointerUp, ex, ey, 0)
	if rulerMarkOf(p) == nil {
		t.Fatal("the ruler drag did not commit with the layer off")
	}
}

// TestRulerLayerRowInSettingsSheet checks the 設定 sheet's 表示レイヤー list has a
// 定規 row that flips the layer for the open replay and the state file, leaving
// the round's measurement in place.
func TestRulerLayerRowInSettingsSheet(t *testing.T) {
	h := newDialogHarness(t, 1280, 900)
	p := h.app.rep
	addRulerMark(p, [2]float64{-1000, 0}, [2]float64{1000, 0})
	p.commitDrawing()

	// The replay top bar opens the 設定 sheet from its icon-only 表示設定を開く
	// control (the UI-chrome pass); the ⚙ glyph it used to paint is gone.
	openSettingsDialog(t, h)
	if !h.tt.HasText("表示レイヤー") || !h.tt.HasText("定規表示") {
		t.Fatalf("the sheet has no 定規 row; texts: %q", h.tt.Texts())
	}
	if err := h.tt.Click("定規表示"); err != nil {
		t.Fatalf("click 定規表示: %v", err)
	}
	drainSettingsFrame(h)
	if h.app.settings.layers.showRuler {
		t.Error("the 定規表示 checkbox did not turn the layer off")
	}
	if !p.display.hideRuler {
		t.Error("the layer change did not reach the open replay's display")
	}
	if doc := readNativeState(t, h.paths); doc.Layers.ShowRuler {
		t.Error("native_state.json still has showRuler on")
	}
	if rulerMarkOf(p) == nil {
		t.Error("turning the layer off dropped the round's ruler")
	}

	// The same row turns it back on, and the state file follows.
	if err := h.tt.Click("定規表示"); err != nil {
		t.Fatalf("click 定規表示 again: %v", err)
	}
	drainSettingsFrame(h)
	if !h.app.settings.layers.showRuler || p.display.hideRuler {
		t.Error("the 定規表示 checkbox did not turn the layer back on")
	}
	if doc := readNativeState(t, h.paths); !doc.Layers.ShowRuler {
		t.Error("native_state.json did not keep showRuler on")
	}
	// 既定に戻す leaves it on, as the default is.
	if err := h.tt.Click("既定に戻す"); err != nil {
		t.Fatalf("click 既定に戻す: %v", err)
	}
	drainSettingsFrame(h)
	if !h.app.settings.layers.showRuler {
		t.Error("既定に戻す turned the 定規 layer off")
	}
}

// TestRulerLayerDefaultsOn checks the layer is on by default and stays on for a
// state file written before it existed, so an existing drawing looks exactly as
// it did before the ruler became a mark.
func TestRulerLayerDefaultsOn(t *testing.T) {
	if !defaultLayerPrefs().showRuler {
		t.Fatal("the 定規 layer is not on by default")
	}
	// A zero-value display (an export snapshot, a hand-built session) shows the
	// ruler too: the default is on in the renderer as well.
	if (renderDisplay{}).hideRuler {
		t.Error("the zero-value renderDisplay hides the ruler")
	}

	paths := testPaths(t)
	if err := os.MkdirAll(paths.DataDir, 0o755); err != nil {
		t.Fatalf("create data dir: %v", err)
	}
	// An older state file: the WebView's layers and the native ones, no
	// showRuler key at all.
	raw := `{"version":1,"layers":{"showVision":true,"wallOcclusion":true,
		"showAbilities":true,"showTracers":true,"showTrails":false,
		"showCallouts":true,"showKillFeed":true,"showHPBars":true}}`
	statePath := filepath.Join(paths.DataDir, nativeStateFilename)
	if err := os.WriteFile(statePath, []byte(raw), 0o644); err != nil {
		t.Fatalf("write the old state file: %v", err)
	}
	a := New(paths)
	if !a.settings.layers.showRuler {
		t.Error("a state file without showRuler turned the 定規 layer off")
	}
	// The next save writes the key, so the choice survives from then on.
	a.saveNativeState()
	if doc := readNativeState(t, paths); !doc.Layers.ShowRuler {
		t.Error("the saved state file did not record showRuler")
	}
}
