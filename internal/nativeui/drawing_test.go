package nativeui

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/session"
)

// Tactical drawing layer tests: the world<->canvas projection the strokes live
// in, the tools' pointer gestures through mapInput (which the tester's
// Press/Move/Release deliver), the per-round session persistence, and the
// toolbar's buttons and keyboard shortcuts through ui.NewTester.

// testMapAsset is a synthetic map with the multipliers a real one has, so the
// drawing tests do not depend on the local replay library.
func testMapAsset() *assets.MapAsset {
	return &assets.MapAsset{
		DisplayName:  "テスト",
		MapURL:       "/Game/Maps/Test/Test",
		XMultiplier:  8e-5,
		YMultiplier:  -8e-5,
		XScalarToAdd: 0.5,
		YScalarToAdd: 0.5,
	}
}

// drawingTestSession builds an open replay session over the synthetic map and a
// temporary session store, for the drawing tests that need no real replay.
func drawingTestSession(t *testing.T) (*App, *replaySession) {
	t.Helper()
	a := &App{
		sessions:   session.NewStore(t.TempDir()),
		theme:      newTheme(),
		icons:      map[string]*ui.Bitmap{},
		iconMisses: map[string]bool{},
	}
	p := &replaySession{
		id:        "unit-test-replay",
		mapAsset:  testMapAsset(),
		rotation:  90,
		mapBounds: ui.Rect{X: 20, Y: 40, W: 600, H: 600},
		zoom:      1,
	}
	p.tool = toolPan
	p.drawColor = defaultDrawColor
	p.drawRound = -1
	p.sess = session.SessionData{Drawings: map[string]session.RoundDrawing{}}
	a.rep = p
	return a, p
}

// canvasOf maps a world point to canvas DIPs through the session's viewport.
func canvasOf(p *replaySession, worldX, worldY float64) (float32, float32) {
	vp := p.viewport()
	x, y := vp.worldToCanvas(p.mapAsset, p.rotation, worldX, worldY)
	return float32(x), float32(y)
}

// localOf turns canvas DIPs into the map-local coordinates mapInput takes.
func localOf(p *replaySession, x, y float32) (float32, float32) {
	return x - p.mapBounds.X, y - p.mapBounds.Y
}

// hitAt is the drawing under a canvas point.
func hitAt(p *replaySession, x, y float32) drawHit {
	lx, ly := localOf(p, x, y)
	return p.hitTestAt(lx, ly)
}

// eraseAtCanvas erases the drawing under a canvas point.
func eraseAtCanvas(p *replaySession, x, y float32, push bool) bool {
	lx, ly := localOf(p, x, y)
	return p.eraseAt(lx, ly, push)
}

// input sends one pointer event to the session's map input at a local point.
func input(p *replaySession, kind ui.InputKind, x, y float32, button int) bool {
	return p.mapInput(ui.InputEvent{Kind: kind, X: x, Y: y, Button: button})
}

// rulerMarkOf returns the round's ruler mark, or nil when it has none.
func rulerMarkOf(p *replaySession) *session.TacticalAnnotation {
	for i := range p.annotations {
		if p.annotations[i].Kind == annotationKindRuler {
			return &p.annotations[i]
		}
	}
	return nil
}

// addRulerMark gives the round the measurement a ruler drag would commit, in the
// same slot (the ruler tool keeps one measurement per round) and returns its ID.
func addRulerMark(p *replaySession, start, end [2]float64) string {
	mark := session.NewRulerMark(start, end)
	mark.ID = "ruler-1"
	p.annotations = replaceRulerMark(p.annotations, mark)
	return mark.ID
}

// drag draws a gesture through mapInput: press, two moves, release.
func drag(p *replaySession, fromX, fromY, toX, toY float32) {
	fx, fy := localOf(p, fromX, fromY)
	tx, ty := localOf(p, toX, toY)
	input(p, ui.InputPointerDown, fx, fy, 0)
	input(p, ui.InputPointerMove, (fx+tx)/2, (fy+ty)/2, 0)
	input(p, ui.InputPointerMove, tx, ty, 0)
	input(p, ui.InputPointerUp, tx, ty, 0)
}

// TestCanvasWorldRoundTrip checks canvasToWorld inverts worldToCanvas for every
// canonical rotation, at zoom and pan, within 1e-6 world centimetres.
func TestCanvasWorldRoundTrip(t *testing.T) {
	m := testMapAsset()
	worlds := [][2]float64{
		{0, 0},
		{1234.5, -678.25},
		{-5000, 7000},
		{998.75, 4501.25},
	}
	viewports := []ui.Rect{
		{X: 10, Y: 20, W: 800, H: 600},
		{X: 0, Y: 0, W: 420, H: 900},
	}
	for _, rect := range viewports {
		for _, zoom := range []float64{1, 2.3, 0.85} {
			vp := newMapViewportZoom(rect, zoom, 37, -19)
			for _, rotation := range []int{0, 90, 180, 270} {
				for _, world := range worlds {
					x, y := vp.worldToCanvas(m, rotation, world[0], world[1])
					back, ok := vp.canvasToWorld(m, rotation, x, y)
					if !ok {
						t.Fatalf("canvasToWorld(%v, %v) failed for rotation %d", x, y, rotation)
					}
					if math.Abs(back[0]-world[0]) > 1e-6 || math.Abs(back[1]-world[1]) > 1e-6 {
						t.Fatalf("rotation %d zoom %v: world (%v, %v) -> canvas (%v, %v) -> world (%v, %v)",
							rotation, zoom, world[0], world[1], x, y, back[0], back[1])
					}
				}
			}
		}
	}
}

// TestCanvasToWorldWithoutMap checks the projection refuses to invent a world
// point when there is no map or no laid-out square.
func TestCanvasToWorldWithoutMap(t *testing.T) {
	vp := newMapViewportZoom(ui.Rect{W: 500, H: 500}, 1, 0, 0)
	if _, ok := vp.canvasToWorld(nil, 0, 100, 100); ok {
		t.Error("canvasToWorld with no map reported a point")
	}
	if _, ok := vp.canvasToWorld(testMapAsset(), 0, math.NaN(), 100); ok {
		t.Error("canvasToWorld with NaN reported a point")
	}
}

// TestPenStrokeAndWorldStability draws a pen stroke through the map input, then
// zooms and pans, and checks the stroke kept exactly its world points while its
// canvas position followed the viewport.
func TestPenStrokeAndWorldStability(t *testing.T) {
	_, p := drawingTestSession(t)
	p.roundIndex = 0
	p.adoptRound(0)
	p.tool = toolPen

	startX, startY := canvasOf(p, 1000, 500)
	endX, endY := canvasOf(p, 3000, -1500)
	drag(p, startX, startY, endX, endY)

	if len(p.annotations) != 1 {
		t.Fatalf("%d annotations after a pen drag, want 1", len(p.annotations))
	}
	stroke := p.annotations[0]
	if stroke.Kind != annotationKindPen {
		t.Errorf("kind = %q, want %q", stroke.Kind, annotationKindPen)
	}
	if stroke.Color != defaultDrawColor {
		t.Errorf("color = %q, want %q", stroke.Color, defaultDrawColor)
	}
	if len(stroke.Points) < 2 {
		t.Fatalf("stroke has %d points, want a polyline", len(stroke.Points))
	}
	// The stroke begins and ends where the pointer went, in world coordinates.
	// The pointer is float32 DIPs, so a canvas point carries about 1e-5 px of
	// rounding; at this map's ~20 cm per px that is a hundredth of a millimetre,
	// the tolerance here.
	const worldTolerance = 0.01
	if got := worldDist(stroke.Points[0], [2]float64{1000, 500}); got > worldTolerance {
		t.Errorf("stroke starts %v cm from the press point", got)
	}
	last := stroke.Points[len(stroke.Points)-1]
	if got := worldDist(last, [2]float64{3000, -1500}); got > worldTolerance {
		t.Errorf("stroke ends %v cm from the release point", got)
	}
	if !p.canUndo() {
		t.Error("a committed stroke recorded no undo step")
	}
	if !p.pendingSave {
		t.Error("a committed stroke did not ask for a save")
	}

	// Zoom in and pan: the world points must not move, only their projection.
	before := p.cloneAnnotations()[0].Points
	firstCanvasX, firstCanvasY := canvasOf(p, before[0][0], before[0][1])
	p.zoomAround(2.4, 300, 300)
	p.panX, p.panY = 55, -35
	after := p.annotations[0].Points
	if len(after) != len(before) {
		t.Fatalf("stroke has %d points after the viewport changed, want %d", len(after), len(before))
	}
	moved := false
	for i := range before {
		if math.Abs(after[i][0]-before[i][0]) > 1e-9 || math.Abs(after[i][1]-before[i][1]) > 1e-9 {
			t.Fatalf("point %d moved in world space: (%v, %v) -> (%v, %v)",
				i, before[i][0], before[i][1], after[i][0], after[i][1])
		}
		canvasX, canvasY := canvasOf(p, after[i][0], after[i][1])
		if canvasX != firstCanvasX || canvasY != firstCanvasY {
			moved = true
		}
		back, ok := p.viewport().canvasToWorld(p.mapAsset, p.rotation,
			float64(canvasX), float64(canvasY))
		if !ok {
			t.Fatalf("point %d: canvasToWorld failed after the viewport changed", i)
		}
		if math.Abs(back[0]-after[i][0]) > worldTolerance || math.Abs(back[1]-after[i][1]) > worldTolerance {
			t.Fatalf("point %d: world (%v, %v) -> canvas (%v, %v) -> world (%v, %v)",
				i, after[i][0], after[i][1], canvasX, canvasY, back[0], back[1])
		}
	}
	if !moved {
		t.Error("the zoom and pan did not move the stroke on the canvas")
	}
}

// TestArrowGestureAndDiscardedClick draws an arrow, and checks a click without a
// drag leaves no annotation behind, as the WebView's thresholds do.
func TestArrowGestureAndDiscardedClick(t *testing.T) {
	_, p := drawingTestSession(t)
	p.roundIndex = 0
	p.adoptRound(0)
	p.tool = toolArrow
	p.drawColor = "#38bdf8"

	x1, y1 := canvasOf(p, -2000, 1000)
	x2, y2 := canvasOf(p, 2500, 3200)
	drag(p, x1, y1, x2, y2)
	if len(p.annotations) != 1 {
		t.Fatalf("%d annotations after an arrow drag, want 1", len(p.annotations))
	}
	arrow := p.annotations[0]
	if arrow.Kind != annotationKindArrow {
		t.Errorf("kind = %q, want %q", arrow.Kind, annotationKindArrow)
	}
	if arrow.Color != "#38bdf8" {
		t.Errorf("color = %q, want the selected シアン", arrow.Color)
	}
	if len(arrow.Points) != 2 {
		t.Fatalf("arrow has %d points, want 2", len(arrow.Points))
	}

	// A click with no drag is discarded, like the WebView's < 40 cm rule.
	lx, ly := localOf(p, x1, y1)
	input(p, ui.InputPointerDown, lx, ly, 0)
	input(p, ui.InputPointerUp, lx, ly, 0)
	if len(p.annotations) != 1 {
		t.Fatalf("%d annotations after a click, want the arrow alone", len(p.annotations))
	}
	if p.draft != nil {
		t.Error("a discarded gesture left its draft behind")
	}
}

// TestHitTestEraserUndoRedo checks the eraser's hit test picks exactly the mark
// (stroke, arrow or ruler) under the pointer, and that undo and redo restore and
// re-apply the deletion.
func TestHitTestEraserUndoRedo(t *testing.T) {
	a, p := drawingTestSession(t)
	p.roundIndex = 0
	p.adoptRound(0)
	pen := session.TacticalAnnotation{
		ID: "pen-1", Kind: annotationKindPen, Color: "#facc15",
		Points: [][2]float64{{-3000, 0}, {-1500, 800}, {-1000, 0}},
	}
	arrow := session.TacticalAnnotation{
		ID: "arrow-1", Kind: annotationKindArrow, Color: "#38bdf8",
		Points: [][2]float64{{500, -2000}, {3000, -2400}},
	}
	p.annotations = []session.TacticalAnnotation{pen, arrow}
	rulerID := addRulerMark(p, [2]float64{-2500, 3000}, [2]float64{1500, 3000})
	if got := len(p.annotations); got != 3 {
		t.Fatalf("%d marks on the round, want the two strokes and the ruler", got)
	}

	// A point on the pen's middle segment hits the pen.
	penMidX, penMidY := canvasOf(p, -1500, 800)
	if hit := hitAt(p, penMidX, penMidY); hit.kind != drawHitAnnotation || hit.id != "pen-1" {
		t.Fatalf("hit on the pen = %+v, want the pen annotation", hit)
	}
	// A point 9 DIPs from the pen still hits it; 30 DIPs away misses it.
	if hit := hitAt(p, penMidX+9, penMidY); hit.id != "pen-1" {
		t.Fatalf("hit 9 DIPs from the pen = %+v, want the pen annotation", hit)
	}
	if hit := hitAt(p, penMidX, penMidY-30); hit.valid() {
		t.Fatalf("hit 30 DIPs from every drawing = %+v, want nothing", hit)
	}
	// The arrow's shaft and its tip both hit it.
	arrowMidX, arrowMidY := canvasOf(p, 1750, -2200)
	if hit := hitAt(p, arrowMidX, arrowMidY); hit.id != "arrow-1" {
		t.Fatalf("hit on the arrow = %+v, want the arrow annotation", hit)
	}
	arrowTipX, arrowTipY := canvasOf(p, 3000, -2400)
	if hit := hitAt(p, arrowTipX, arrowTipY); hit.id != "arrow-1" {
		t.Fatalf("hit on the arrow's tip = %+v, want the arrow annotation", hit)
	}
	// The ruler is a mark like the strokes, and sorts before them, so a stroke
	// crossing it keeps winning the click.
	rulerMidX, rulerMidY := canvasOf(p, -500, 3000)
	if hit := hitAt(p, rulerMidX, rulerMidY); hit.kind != drawHitAnnotation || hit.id != rulerID {
		t.Fatalf("hit on the ruler = %+v, want the ruler mark %q", hit, rulerID)
	}

	// The eraser deletes exactly the mark under it.
	p.tool = toolEraser
	ex, ey := localOf(p, penMidX, penMidY)
	if !input(p, ui.InputPointerDown, ex, ey, 0) {
		t.Fatal("the eraser press on the pen was not taken")
	}
	input(p, ui.InputPointerUp, ex, ey, 0)
	if len(p.annotations) != 2 || p.annotations[0].ID != rulerID || p.annotations[1].ID != "arrow-1" {
		t.Fatalf("marks after erasing the pen = %+v, want the ruler and the arrow", p.annotations)
	}
	// Undo restores it, and redo deletes it again.
	if !p.undoDrawing() {
		t.Fatal("undo after an erase reported nothing to undo")
	}
	if len(p.annotations) != 3 {
		t.Fatalf("%d marks after undo, want the pen back", len(p.annotations))
	}
	if !p.canRedo() {
		t.Error("undo did not leave a redo step")
	}
	if !p.redoDrawing() {
		t.Fatal("redo reported nothing to redo")
	}
	if len(p.annotations) != 2 || p.annotations[1].ID != "arrow-1" {
		t.Fatalf("marks after redo = %+v, want the arrow and the ruler", p.annotations)
	}

	// The eraser also deletes the ruler, and undo brings the ruler back.
	if !eraseAtCanvas(p, rulerMidX, rulerMidY, true) {
		t.Fatal("the eraser did not delete the ruler")
	}
	if rulerMarkOf(p) != nil {
		t.Fatal("the ruler mark is still there after erasing it")
	}
	if !p.undoDrawing() || rulerMarkOf(p) == nil {
		t.Fatal("undo did not restore the ruler")
	}
	// A save was requested by the last committed change; flush it.
	a.applyPending()
}

// TestRulerGesture draws a ruler through the map input and checks it is saved as
// a ruler mark: its two points are the world points it was drawn between, its
// label is the distance in metres, and its style is the plain one the painter
// replaces with the ruler overlay's fixed look.
func TestRulerGesture(t *testing.T) {
	_, p := drawingTestSession(t)
	p.roundIndex = 0
	p.adoptRound(0)
	p.tool = toolRuler

	startX, startY := canvasOf(p, -2000, -1000)
	endX, endY := canvasOf(p, 2000, 2000)
	drag(p, startX, startY, endX, endY)

	mark := rulerMarkOf(p)
	if mark == nil {
		t.Fatal("no ruler mark after a ruler drag")
	}
	if len(p.annotations) != 1 {
		t.Fatalf("%d marks after the ruler drag, want the measurement alone", len(p.annotations))
	}
	// The pointer is float32 DIPs, so the world points it reached carry a
	// hundredth of a centimetre of rounding at this map scale.
	const worldTolerance = 0.01
	if got := worldDist(mark.Points[0], [2]float64{-2000, -1000}); got > worldTolerance {
		t.Errorf("ruler starts %v cm from the press point", got)
	}
	if got := worldDist(mark.Points[len(mark.Points)-1], [2]float64{2000, 2000}); got > worldTolerance {
		t.Errorf("ruler ends %v cm from the release point", got)
	}
	// 4000 cm across and 3000 cm down is 50 m, saved as the mark's read-out.
	if got := session.RulerLengthCm(mark.Points[0], mark.Points[1]) / 100; math.Abs(got-50) > 1e-4 {
		t.Errorf("ruler measures %v m, want 50", got)
	}
	if want := "50.0 m  (近接武器 7.4s / ライフル 9.3s)"; mark.Label != want {
		t.Errorf("ruler label = %q, want %q", mark.Label, want)
	}
	if mark.Color != session.RulerMarkColor || mark.Kind != annotationKindRuler {
		t.Errorf("ruler mark = %+v, want kind %q in %s", mark, annotationKindRuler, session.RulerMarkColor)
	}
	if mark.Style == nil || mark.Style.Dash != session.DashSolid ||
		mark.Style.StartCap != session.CapNone || mark.Style.EndCap != session.CapNone {
		t.Errorf("ruler style = %+v, want solid with no caps", mark.Style)
	}
	// The start and end are drawn back at the dragged canvas points.
	sx, sy := canvasOf(p, mark.Points[0][0], mark.Points[0][1])
	if math.Abs(float64(sx-startX)) > 0.01 || math.Abs(float64(sy-startY)) > 0.01 {
		t.Errorf("ruler start draws at (%v, %v), want (%v, %v)", sx, sy, startX, startY)
	}

	// Replacing a ruler is one undo step: the tool keeps one measurement per
	// round, and undo returns the previous one.
	prevStart, prevEnd := mark.Points[0], mark.Points[1]
	nextX, nextY := canvasOf(p, 4000, 4000)
	drag(p, startX, startY, nextX, nextY)
	if got := rulerMarkOf(p); got == nil {
		t.Fatal("no ruler after the second drag")
	} else if len(p.annotations) != 1 {
		t.Fatalf("%d marks after the second drag, want one measurement", len(p.annotations))
	}
	if got := len(p.undo); got != 2 {
		t.Fatalf("undo steps after two ruler drags = %d, want 2", got)
	}
	if !p.undoDrawing() || rulerMarkOf(p) == nil {
		t.Fatal("undo did not restore the previous ruler")
	}
	restored := rulerMarkOf(p)
	if restored.Points[0] != prevStart || restored.Points[1] != prevEnd {
		t.Fatalf("ruler after undo = %+v, want the previous %v→%v", restored.Points, prevStart, prevEnd)
	}

	// A click with no drag keeps the ruler as it was.
	lx, ly := localOf(p, startX, startY)
	input(p, ui.InputPointerDown, lx, ly, 0)
	input(p, ui.InputPointerUp, lx, ly, 0)
	if got := rulerMarkOf(p); got == nil || got.Points[1] != prevEnd {
		t.Fatalf("a ruler click changed the ruler to %+v", got)
	}
}

// TestClearAndUndo checks 全消去 empties the round — the ruler mark included —
// keeps one undo step and lets undo bring everything back.
func TestClearAndUndo(t *testing.T) {
	_, p := drawingTestSession(t)
	p.roundIndex = 0
	p.adoptRound(0)
	p.annotations = []session.TacticalAnnotation{{
		ID: "pen-1", Kind: annotationKindPen, Color: "#facc15",
		Points: [][2]float64{{0, 0}, {1000, 1000}},
	}}
	addRulerMark(p, [2]float64{0, 0}, [2]float64{1000, 0})
	if !p.clearDrawings() {
		t.Fatal("clearDrawings reported nothing to clear")
	}
	if p.hasDrawings() {
		t.Fatalf("drawings left after clear: %+v", p.annotations)
	}
	if _, ok := p.sess.Drawings[p.roundKey()]; ok {
		t.Errorf("the cleared round is still in the session: %+v", p.sess.Drawings)
	}
	if !p.undoDrawing() {
		t.Fatal("clear left no undo step")
	}
	if len(p.annotations) != 2 || rulerMarkOf(p) == nil {
		t.Fatalf("undo after clear restored %d marks: %+v", len(p.annotations), p.annotations)
	}
	p.clearDrawings()
	if !p.undoDrawing() {
		t.Fatal("a second clear cannot be undone")
	}
}

// TestSessionDrawingRoundTrip draws in two rounds, flushes the save and reloads
// the session from disk through session.Store, checking each round's drawings
// survive under its own key and that the session's other fields are preserved.
func TestSessionDrawingRoundTrip(t *testing.T) {
	a, p := drawingTestSession(t)
	// Fields this milestone does not edit must survive a drawing save.
	p.sess.CustomNames = map[string]string{"subject-1": "カスタム名"}
	p.sess.Hypotheses = []session.Hypothesis{{ID: "h1", Title: "仮説", Status: "unverified"}}
	p.sess.Annotations = []session.NoteAnnotation{{ID: "n1", RoundNum: 0, TimeMs: 1000, Text: "メモ"}}

	p.roundIndex = 0
	p.adoptRound(0)
	p.tool = toolPen
	x1, y1 := canvasOf(p, -1000, 500)
	x2, y2 := canvasOf(p, 1500, -500)
	drag(p, x1, y1, x2, y2)
	if len(p.annotations) != 1 {
		t.Fatalf("round 0 has %d annotations, want 1", len(p.annotations))
	}
	round0World := p.cloneAnnotations()[0].Points
	a.applyPending() // writes the session

	// Round 1 starts with no drawings of its own.
	p.roundIndex = 1
	p.adoptRound(1)
	if p.hasDrawings() {
		t.Fatalf("round 1 starts with drawings: %+v", p.annotations)
	}
	if p.canUndo() || p.canRedo() {
		t.Error("the undo history survived the round switch")
	}
	p.tool = toolArrow
	p.drawColor = "#ff4655"
	x3, y3 := canvasOf(p, 500, 3000)
	x4, y4 := canvasOf(p, 3500, 1000)
	drag(p, x3, y3, x4, y4)
	if len(p.annotations) != 1 {
		t.Fatalf("round 1 has %d annotations, want 1", len(p.annotations))
	}
	if got := rulerMarkOf(p); got != nil {
		t.Fatalf("round 1 picked up a ruler mark: %+v", got)
	}
	round1World := p.cloneAnnotations()[0].Points
	a.applyPending()

	// Reload the session from the store, as opening the replay again would.
	data, err := a.sessions.Get(p.id)
	if err != nil {
		t.Fatalf("Get(%q): %v", p.id, err)
	}
	rd0, ok0 := data.Drawings["0"]
	rd1, ok1 := data.Drawings["1"]
	if !ok0 || !ok1 {
		t.Fatalf("drawings keys = %v, want 0 and 1", data.Drawings)
	}
	if len(rd0.Annotations) != 1 || rd0.Annotations[0].Kind != annotationKindPen {
		t.Fatalf("round 0 persisted %+v, want one pen annotation", rd0.Annotations)
	}
	if len(rd1.Annotations) != 1 || rd1.Annotations[0].Kind != annotationKindArrow {
		t.Fatalf("round 1 persisted %+v, want one arrow annotation", rd1.Annotations)
	}
	if rd0.Annotations[0].ID == rd1.Annotations[0].ID {
		t.Error("the two rounds' annotations share an ID")
	}
	if rd1.Annotations[0].Color != "#ff4655" {
		t.Errorf("round 1 color = %q, want 赤", rd1.Annotations[0].Color)
	}
	for i := range round0World {
		got := rd0.Annotations[0].Points[i]
		if math.Abs(got[0]-round0World[i][0]) > 1e-9 || math.Abs(got[1]-round0World[i][1]) > 1e-9 {
			t.Errorf("round 0 point %d persisted (%v, %v), want (%v, %v)",
				i, got[0], got[1], round0World[i][0], round0World[i][1])
		}
	}
	for i := range round1World {
		got := rd1.Annotations[0].Points[i]
		if math.Abs(got[0]-round1World[i][0]) > 1e-9 || math.Abs(got[1]-round1World[i][1]) > 1e-9 {
			t.Errorf("round 1 point %d persisted (%v, %v), want (%v, %v)",
				i, got[0], got[1], round1World[i][0], round1World[i][1])
		}
	}
	if data.CustomNames["subject-1"] != "カスタム名" {
		t.Errorf("custom names after the save = %v", data.CustomNames)
	}
	if len(data.Hypotheses) != 1 || data.Hypotheses[0].Title != "仮説" {
		t.Errorf("hypotheses after the save = %+v", data.Hypotheses)
	}
	if len(data.Annotations) != 1 || data.Annotations[0].Text != "メモ" {
		t.Errorf("note annotations after the save = %+v", data.Annotations)
	}

	// Switching back to round 0 shows its drawing again.
	p.roundIndex = 0
	p.adoptRound(0)
	if len(p.annotations) != 1 || p.annotations[0].Kind != annotationKindPen {
		t.Fatalf("round 0 reloaded %+v, want the pen annotation", p.annotations)
	}
}

// TestLoadSessionAdoptsDrawings checks a session written by another client (or
// an earlier run) is loaded when the replay opens: the round's strokes appear on
// its key, in world coordinates, and the v1 ruler slot arrives as a ruler mark.
func TestLoadSessionAdoptsDrawings(t *testing.T) {
	store := session.NewStore(t.TempDir())
	saved, err := store.Save("unit-test-replay", session.SessionData{
		Drawings: map[string]session.RoundDrawing{
			"2": {
				Annotations: []session.TacticalAnnotation{{
					ID: "ann-loaded", Kind: annotationKindPen, Color: "#38bdf8",
					Points: [][2]float64{{-1200, 400}, {-200, 1400}},
				}},
				Ruler: &session.RulerMeasurement{
					Start: [2]float64{0, 0},
					End:   [2]float64{2000, 0},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	a := &App{sessions: store, theme: newTheme()}
	p := &replaySession{id: saved.ReplayID, mapAsset: testMapAsset(), rotation: 90,
		mapBounds: ui.Rect{X: 20, Y: 40, W: 600, H: 600}, zoom: 1}
	a.loadSession(p)
	if p.drawRound != -1 {
		t.Errorf("drawRound = %d before the first round is prepared, want -1", p.drawRound)
	}
	if p.drawColor != defaultDrawColor {
		t.Errorf("drawColor = %q, want %q", p.drawColor, defaultDrawColor)
	}
	p.roundIndex = 2
	p.adoptRound(2)
	if len(p.annotations) != 2 {
		t.Fatalf("marks after adopting round 2 = %+v, want the stroke and the ruler", p.annotations)
	}
	// The stroke keeps its ID (the ruler mark is the one that sorts first).
	stroke := p.annotations[1]
	if stroke.ID != "ann-loaded" || stroke.Kind != annotationKindPen {
		t.Fatalf("loaded stroke = %+v", stroke)
	}
	if stroke.Points[0] != [2]float64{-1200, 400} {
		t.Errorf("loaded points = %+v", stroke.Points)
	}
	mark := rulerMarkOf(p)
	if mark == nil {
		t.Fatalf("the v1 ruler did not arrive as a ruler mark: %+v", p.annotations)
	}
	if got := session.RulerLengthCm(mark.Points[0], mark.Points[1]) / 100; got != 20 {
		t.Fatalf("loaded ruler = %v m, want 20", got)
	}
	if want := "20.0 m  (近接武器 3.0s / ライフル 3.7s)"; mark.Label != want {
		t.Errorf("loaded ruler label = %q, want %q", mark.Label, want)
	}
	// A round the session has no key for starts empty.
	p.roundIndex = 3
	p.adoptRound(3)
	if p.hasDrawings() {
		t.Fatalf("round 3 has drawings: %+v", p.annotations)
	}
}

// TestDrawingToolShortcutsAndPlayback checks V/M/D/A/E switch the tools and that
// Space, ←/→ and Escape keep working beside them.
func TestDrawingToolShortcutsAndPlayback(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()

	keys := []struct {
		key  ui.Key
		want tacticalTool
	}{
		{ui.KeyM, toolRuler},
		{ui.KeyD, toolPen},
		{ui.KeyA, toolArrow},
		{ui.KeyE, toolEraser},
		{ui.KeyV, toolPan},
	}
	for _, tc := range keys {
		tt.Key(0, tc.key)
		tt.Frame()
		if p.tool != tc.want {
			t.Fatalf("tool = %v after %v, want %v", p.tool, tc.key, tc.want)
		}
	}

	// The playback keys are not shadowed by the drawing shortcuts.
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if !p.clock.isPlaying() {
		t.Fatal("Space did not start playback with the drawing shortcuts added")
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if p.clock.isPlaying() {
		t.Fatal("Space did not pause playback")
	}
	before := p.clock.T()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if p.clock.T() <= before {
		t.Fatalf("→ did not seek forward from %v", before)
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if got := p.clock.T(); math.Abs(got-before) > 2 {
		t.Fatalf("← seeked to %v, want back to %v", got, before)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.screen != screenLibrary {
		t.Fatalf("screen = %v after Escape, want the library", a.screen)
	}
}

// TestToolbarButtonsAndRealReplayPersistence exercises the toolbar and the
// drawing layer on a real replay through ui.NewTester: the tool and colour
// buttons, a pen stroke and an arrow drawn with Press/Move/Release, the eraser,
// and the per-round session file the changes are saved to.
func TestToolbarButtonsAndRealReplayPersistence(t *testing.T) {
	a := newTestApp(t)
	// Keep the test off the user's real session files.
	a.sessions = session.NewStore(t.TempDir())
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	if p.mapBounds.W <= 1 {
		t.Fatalf("map canvas has no box: %+v", p.mapBounds)
	}

	// Every tool button selects its tool.
	for _, spec := range tacticalTools {
		if err := tt.Click(spec.label); err != nil {
			t.Fatalf("click %q: %v", spec.label, err)
		}
		tt.Frame()
		if p.tool != spec.tool {
			t.Fatalf("tool = %v after clicking %q, want %v", p.tool, spec.label, spec.tool)
		}
	}
	// Every colour of the active palette is selectable through the rail's
	// swatch, which opens the palette and line popover (the rail keeps one
	// current-colour swatch — eight 44 px chips will not stack in a 44 px
	// column).
	openDrawPresetPopover(t, tt, a)
	for _, swatch := range drawColors {
		if err := tt.Click("パレットの色: " + swatch.label); err != nil {
			t.Fatalf("click %q: %v", swatch.label, err)
		}
		tt.Frame()
		if p.drawColor != swatch.color {
			t.Fatalf("drawColor = %q after clicking %q, want %q", p.drawColor, swatch.label, swatch.color)
		}
	}
	// The popover floats over the map, so it closes before the strokes below.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.annotPresets.open {
		t.Fatal("Escape left the palette popover open over the map")
	}

	// Draw a pen stroke, then an arrow, inside the map square.
	roundKey := p.roundKey()
	r := p.mapBounds
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	if err := tt.Click("フリー"); err != nil {
		t.Fatalf("click フリー: %v", err)
	}
	tt.Frame()
	tt.Press(cx-60, cy-40)
	tt.Move(cx-20, cy-10)
	tt.Move(cx+10, cy+20)
	tt.Release(cx+10, cy+20)
	tt.Frame()
	if len(p.annotations) != 1 || p.annotations[0].Kind != annotationKindPen {
		t.Fatalf("annotations after the pen drag = %+v", p.annotations)
	}
	penID := p.annotations[0].ID

	if err := tt.Click("直線"); err != nil {
		t.Fatalf("click 直線: %v", err)
	}
	tt.Frame()
	tt.Press(cx+40, cy+60)
	tt.Move(cx+80, cy+90)
	tt.Release(cx+80, cy+90)
	tt.Frame()
	if len(p.annotations) != 2 {
		t.Fatalf("%d annotations after the arrow drag, want 2", len(p.annotations))
	}

	// The drawings are on disk under the round's key, by the time the frame
	// that committed them has run.
	data, err := a.sessions.Get(item.ID)
	if err != nil {
		t.Fatalf("session Get(%q): %v", item.ID, err)
	}
	saved, ok := data.Drawings[roundKey]
	if !ok {
		t.Fatalf("session drawings = %v, want the key %q", data.Drawings, roundKey)
	}
	if len(saved.Annotations) != 2 {
		t.Fatalf("persisted %d annotations, want 2", len(saved.Annotations))
	}

	// The wheel zooms under the pointer; the stroke keeps its world points, so
	// its canvas position follows the viewport instead of the map.
	worldBefore := append([][2]float64(nil), p.annotations[0].Points...)
	zoomVP := p.viewport()
	canvasXBefore, canvasYBefore := zoomVP.worldToCanvas(p.mapAsset, p.rotation,
		worldBefore[0][0], worldBefore[0][1])
	tt.Wheel(cx, cy, 0, -240)
	tt.Frame()
	if p.zoom <= 1 {
		t.Fatalf("zoom = %v after scrolling up over the map, want > 1", p.zoom)
	}
	if len(p.annotations) != 2 || len(p.annotations[0].Points) != len(worldBefore) {
		t.Fatalf("the wheel changed the drawings: %+v", p.annotations)
	}
	for i := range worldBefore {
		if p.annotations[0].Points[i] != worldBefore[i] {
			t.Fatalf("wheel zoom moved point %d in world space: (%v, %v) -> (%v, %v)",
				i, worldBefore[i][0], worldBefore[i][1], p.annotations[0].Points[i][0], p.annotations[0].Points[i][1])
		}
	}
	zoomVP = p.viewport()
	canvasXAfter, canvasYAfter := zoomVP.worldToCanvas(p.mapAsset, p.rotation,
		worldBefore[0][0], worldBefore[0][1])
	if canvasXAfter == canvasXBefore && canvasYAfter == canvasYBefore {
		t.Error("the wheel did not move the stroke on the canvas")
	}
	// ズーム・パン・回転をリセット, now in the drawing toolbar, restores the fitted view.
	if err := tt.Click("ズーム・パン・回転をリセット"); err != nil {
		t.Fatalf("click ズーム・パン・回転をリセット: %v", err)
	}
	tt.Frame()
	if p.zoom != 1 || p.panX != 0 || p.panY != 0 {
		t.Fatalf("ズーム・パン・回転をリセット left zoom=%v pan=(%v, %v)", p.zoom, p.panX, p.panY)
	}

	// The eraser deletes the stroke under the pointer, and 戻す brings it back.
	if err := tt.Click("消しゴム"); err != nil {
		t.Fatalf("click 消しゴム: %v", err)
	}
	tt.Frame()
	vp := p.viewport()
	mid := p.annotations[0].Points[len(p.annotations[0].Points)/2]
	eraseX, eraseY := vp.worldToCanvas(p.mapAsset, p.rotation, mid[0], mid[1])
	tt.ClickAt(float32(eraseX), float32(eraseY))
	tt.Frame()
	if len(p.annotations) != 1 {
		t.Fatalf("%d annotations after erasing one, want 1", len(p.annotations))
	}
	if p.annotations[0].ID == penID {
		t.Fatal("the eraser deleted the arrow rather than the pen stroke under it")
	}
	if err := tt.Click("元に戻す"); err != nil {
		t.Fatalf("click 元に戻す: %v", err)
	}
	tt.Frame()
	if len(p.annotations) != 2 {
		t.Fatalf("%d annotations after undo, want 2", len(p.annotations))
	}
	if err := tt.Click("やり直し"); err != nil {
		t.Fatalf("click やり直し: %v", err)
	}
	tt.Frame()
	if len(p.annotations) != 1 {
		t.Fatalf("%d annotations after redo, want 1", len(p.annotations))
	}
	// The eraser's redo is saved too.
	data, err = a.sessions.Get(item.ID)
	if err != nil {
		t.Fatalf("session Get(%q) after redo: %v", item.ID, err)
	}
	if got := len(data.Drawings[roundKey].Annotations); got != 1 {
		t.Fatalf("persisted %d annotations after redo, want 1", got)
	}

	// 全消去 clears the round and saves the empty state.
	if err := tt.Click("全消去"); err != nil {
		t.Fatalf("click 全消去: %v", err)
	}
	tt.Frame()
	if p.hasDrawings() {
		t.Fatalf("drawings after 全消去 = %+v", p.annotations)
	}
	data, err = a.sessions.Get(item.ID)
	if err != nil {
		t.Fatalf("session Get(%q) after 全消去: %v", item.ID, err)
	}
	if _, ok := data.Drawings[roundKey]; ok {
		t.Fatalf("the round's drawings key survived the clear: %v", data.Drawings)
	}
}

// TestDrawingsFollowRoundSwitch draws on two rounds of a real replay and seeks
// between them, checking the drawing layer swaps with the round: the strokes are
// per round and come back when the round does.
func TestDrawingsFollowRoundSwitch(t *testing.T) {
	a := newTestApp(t)
	a.sessions = session.NewStore(t.TempDir())
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	if len(p.bundle.Rounds) < 2 {
		t.Skip("the first vlrr replay has fewer than two rounds")
	}
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	if p.roundIndex != 0 {
		t.Fatalf("a fresh replay starts on round index %d, want 0", p.roundIndex)
	}
	r := p.mapBounds
	cx, cy := r.X+r.W/2, r.Y+r.H/2

	if err := tt.Click("フリー"); err != nil {
		t.Fatalf("click フリー: %v", err)
	}
	tt.Frame()
	tt.Press(cx-50, cy-30)
	tt.Move(cx+20, cy+10)
	tt.Release(cx+20, cy+10)
	tt.Frame()
	if len(p.annotations) != 1 {
		t.Fatalf("round 1 has %d annotations, want 1", len(p.annotations))
	}
	firstID := p.annotations[0].ID

	// Seek across the boundary into round 2: its drawing layer starts empty.
	p.clock.seek(float64(p.bundle.Rounds[1].ResetMs)+1000, tt.Now())
	tt.Frame()
	if p.roundIndex != 1 {
		t.Fatalf("roundIndex = %d after seeking into round 2, want 1", p.roundIndex)
	}
	if p.hasDrawings() {
		t.Fatalf("round 2 shows round 1's drawings: %+v", p.annotations)
	}
	if err := tt.Click("直線"); err != nil {
		t.Fatalf("click 直線: %v", err)
	}
	tt.Frame()
	tt.Press(cx+30, cy-40)
	tt.Move(cx+90, cy-80)
	tt.Release(cx+90, cy-80)
	tt.Frame()
	if len(p.annotations) != 1 || p.annotations[0].Kind != annotationKindArrow {
		t.Fatalf("round 2 annotations = %+v, want one arrow", p.annotations)
	}
	if p.annotations[0].ID == firstID {
		t.Fatal("the two rounds' annotations share an ID")
	}

	// Seeking back to round 1 brings its stroke back.
	p.clock.seek(float64(p.bundle.Rounds[0].ResetMs)+1000, tt.Now())
	tt.Frame()
	if p.roundIndex != 0 {
		t.Fatalf("roundIndex = %d after seeking back, want 0", p.roundIndex)
	}
	if len(p.annotations) != 1 || p.annotations[0].ID != firstID {
		t.Fatalf("round 1 reloaded %+v, want the pen stroke %q", p.annotations, firstID)
	}

	// Both rounds are in the session file under their own keys.
	data, err := a.sessions.Get(item.ID)
	if err != nil {
		t.Fatalf("session Get(%q): %v", item.ID, err)
	}
	if len(data.Drawings) != 2 {
		t.Fatalf("session drawings = %v, want one entry per round", data.Drawings)
	}
	if _, ok := data.Drawings["0"]; !ok {
		t.Errorf("no drawings under the round key %q", "0")
	}
	if _, ok := data.Drawings["1"]; !ok {
		t.Errorf("no drawings under the round key %q", "1")
	}
}

// TestDrawingUndoRedoShortcuts checks Ctrl+Z undoes a stroke and Ctrl+Y and
// Ctrl+Shift+Z redo it, saving each result, as the WebView's shortcuts do.
func TestDrawingUndoRedoShortcuts(t *testing.T) {
	a := newTestApp(t)
	a.sessions = session.NewStore(t.TempDir())
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	r := p.mapBounds
	cx, cy := r.X+r.W/2, r.Y+r.H/2

	if err := tt.Click("フリー"); err != nil {
		t.Fatalf("click フリー: %v", err)
	}
	tt.Frame()
	tt.Press(cx-40, cy-20)
	tt.Move(cx+30, cy+15)
	tt.Release(cx+30, cy+15)
	tt.Frame()
	if len(p.annotations) != 1 {
		t.Fatalf("%d annotations after the pen drag, want 1", len(p.annotations))
	}

	roundKey := p.roundKey()
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if p.hasDrawings() {
		t.Fatalf("drawings after Ctrl+Z = %+v, want none", p.annotations)
	}
	data, err := a.sessions.Get(item.ID)
	if err != nil {
		t.Fatalf("session Get(%q) after undo: %v", item.ID, err)
	}
	if _, ok := data.Drawings[roundKey]; ok {
		t.Fatalf("Ctrl+Z left the round's drawings on disk: %v", data.Drawings)
	}

	tt.Key(ui.Ctrl, ui.KeyY)
	tt.Frame()
	if len(p.annotations) != 1 {
		t.Fatalf("%d annotations after Ctrl+Y, want the stroke back", len(p.annotations))
	}
	data, err = a.sessions.Get(item.ID)
	if err != nil {
		t.Fatalf("session Get(%q) after redo: %v", item.ID, err)
	}
	if got := len(data.Drawings[roundKey].Annotations); got != 1 {
		t.Fatalf("persisted %d annotations after Ctrl+Y, want 1", got)
	}

	// Ctrl+Shift+Z redoes after another undo.
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if p.hasDrawings() {
		t.Fatalf("drawings after the second Ctrl+Z = %+v, want none", p.annotations)
	}
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyZ)
	tt.Frame()
	if len(p.annotations) != 1 {
		t.Fatalf("%d annotations after Ctrl+Shift+Z, want the stroke back", len(p.annotations))
	}
}

// TestReplayScreenResizesWithToolbar checks the drawing toolbar does not stop
// the replay screen from laying out at the shipped 960×600 floor (the old
// 720×480 frame is unreachable, F-28), and that its icon buttons stay usable
// there.
func TestReplayScreenResizesWithToolbar(t *testing.T) {
	a := newTestApp(t)
	a.sessions = session.NewStore(t.TempDir())
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	tt.SetSize(960, 600)
	tt.Frame()
	if img := tt.Image(); img == nil || img.Bounds().Dx() != 960 {
		t.Fatalf("frame after resizing = %v, want 960 px wide", bounds(img))
	}
	for _, label := range []string{"移動", "定規", "フリー", "直線", "消しゴム", "元に戻す", "やり直し", "全消去", "ズーム・パン・回転をリセット"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("the 960 px layout does not show %q; texts: %q", label, tt.Texts())
		}
	}
	if err := tt.Click("フリー"); err != nil {
		t.Fatalf("click フリー at 960 px: %v", err)
	}
	tt.Frame()
	if a.rep.tool != toolPen {
		t.Fatalf("tool = %v after clicking フリー at 960 px, want pen", a.rep.tool)
	}
}
