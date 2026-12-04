package nativeui

// Tests for the pan tool's drawing selection (interaction.go, drawing.go,
// drawingview.go): a click selects the stroke, arrow or ruler under the pointer,
// a drag moves it by the world delta with one undo step per drag and the round
// saved, Delete/Backspace removes it, and Escape, a tool switch or a click on
// empty map drops the selection — as the WebView's pan tool does. The drawing
// tools' own gestures, the eraser and the map's pan/zoom/focus are covered by
// drawing_test.go and interaction_test.go.

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
)

// selectableSession is a drawing test session on round 0 with a pen stroke, an
// arrow and a ruler laid out in fixed world positions, and the pan tool
// active. The ruler is a mark like the strokes, so it is selected, moved and
// deleted by its ID.
func selectableSession(t *testing.T) (*App, *replaySession) {
	t.Helper()
	a, p := drawingTestSession(t)
	p.roundIndex = 0
	p.adoptRound(0)
	p.tool = toolPan
	p.annotations = []session.TacticalAnnotation{
		{
			ID: "pen-1", Kind: annotationKindPen, Color: "#facc15",
			Points: [][2]float64{{-3000, 0}, {-1500, 800}, {-1000, 0}},
		},
		{
			ID: "arrow-1", Kind: annotationKindArrow, Color: "#38bdf8",
			Points: [][2]float64{{500, -2000}, {3000, -2400}},
		},
	}
	addRulerMark(p, [2]float64{-2500, 3000}, [2]float64{1500, 3000})
	return a, p
}

// pressAt presses the pan tool at a canvas point.
func pressAt(p *replaySession, canvasX, canvasY float32) bool {
	lx, ly := localOf(p, canvasX, canvasY)
	return input(p, ui.InputPointerDown, lx, ly, 0)
}

// moveTo moves the pan tool's press to a canvas point.
func moveTo(p *replaySession, canvasX, canvasY float32) bool {
	lx, ly := localOf(p, canvasX, canvasY)
	return input(p, ui.InputPointerMove, lx, ly, 0)
}

// releaseAt releases the pan tool's press at a canvas point.
func releaseAt(p *replaySession, canvasX, canvasY float32) bool {
	lx, ly := localOf(p, canvasX, canvasY)
	return input(p, ui.InputPointerUp, lx, ly, 0)
}

// clickAt clicks the pan tool at a canvas point.
func clickAt(p *replaySession, canvasX, canvasY float32) {
	pressAt(p, canvasX, canvasY)
	releaseAt(p, canvasX, canvasY)
}

// dragSelection drags the pan tool from one canvas point to another.
func dragSelection(p *replaySession, fromX, fromY, toX, toY float32) {
	pressAt(p, fromX, fromY)
	moveTo(p, (fromX+toX)/2, (fromY+toY)/2)
	moveTo(p, toX, toY)
	releaseAt(p, toX, toY)
}

// activeAnnotations returns the session's annotations by ID.
func activeAnnotations(p *replaySession) map[string]session.TacticalAnnotation {
	out := map[string]session.TacticalAnnotation{}
	for _, ann := range p.annotations {
		out[ann.ID] = ann
	}
	return out
}

// TestPanToolClickSelectsStroke checks a click on a pen stroke selects it without
// editing the round, recording an undo step or panning the map, and that the
// selection paints the highlight.
func TestPanToolClickSelectsStroke(t *testing.T) {
	_, p := selectableSession(t)
	before := p.cloneAnnotations()
	x, y := canvasOf(p, -1500, 800)
	clickAt(p, x, y)
	if p.selected.kind != drawHitAnnotation || p.selected.id != "pen-1" {
		t.Fatalf("selection after a click on the pen = %+v, want the pen annotation", p.selected)
	}
	if p.canUndo() {
		t.Error("a click that only selected a stroke recorded an undo step")
	}
	if p.pendingSave {
		t.Error("a click that only selected a stroke asked for a save")
	}
	if p.panX != 0 || p.panY != 0 {
		t.Errorf("clicking a stroke panned the map to (%v, %v)", p.panX, p.panY)
	}
	after := activeAnnotations(p)
	for i := range before {
		if after[before[i].ID].Points[0] != before[i].Points[0] {
			t.Errorf("selecting moved the %s", before[i].ID)
		}
	}

	// The selection is highlighted: the map painter draws the WebView's cyan
	// halo and endpoint dots only while the stroke is selected.
	paint := func(pt *ui.Painter, r ui.Rect) {
		drawTacticalLayer(p, pt, newMapViewport(r))
	}
	selected := renderPaint(t, 360, 360, paint)
	p.clearSelection()
	unselected := renderPaint(t, 360, 360, paint)
	if diff := frameDiff(selected, unselected); diff < 20 {
		t.Errorf("selected and unselected strokes differ in %d pixels, want the selection halo", diff)
	}
}

// TestPanToolClickSelectsRulerAndArrowTip checks the ruler mark is selectable
// through its line, and that an arrow is selected from its tip's extra
// tolerance.
func TestPanToolClickSelectsRulerAndArrowTip(t *testing.T) {
	_, p := selectableSession(t)
	ruler := rulerMarkOf(p)
	if ruler == nil {
		t.Fatal("the session has no ruler mark to select")
	}

	// The ruler's midpoint selects it.
	rx, ry := canvasOf(p, -500, 3000)
	clickAt(p, rx, ry)
	if p.selected.kind != drawHitAnnotation || p.selected.id != ruler.ID {
		t.Fatalf("selection after a click on the ruler = %+v, want the ruler mark %q", p.selected, ruler.ID)
	}
	// A click on empty map drops it.
	ex, ey := canvasOf(p, -3000, -3000)
	clickAt(p, ex, ey)
	if p.selected.valid() {
		t.Fatalf("a click on empty map left the selection %+v", p.selected)
	}

	// The arrow's tip is hit inside tolerance+8 DIPs but not beyond, as
	// hitTestDrawing's arrow tip tolerance does.
	tipX, tipY := canvasOf(p, 3000, -2400)
	startX, startY := canvasOf(p, 500, -2000)
	dx, dy := float64(tipX-startX), float64(tipY-startY)
	length := math.Hypot(dx, dy)
	ux, uy := float32(dx/length), float32(dy/length)
	clickAt(p, tipX+ux*15, tipY+uy*15)
	if p.selected.kind != drawHitAnnotation || p.selected.id != "arrow-1" {
		t.Fatalf("selection 15 DIPs past the arrow's tip = %+v, want the arrow", p.selected)
	}
	p.clearSelection()
	clickAt(p, tipX+ux*25, tipY+uy*25)
	if p.selected.valid() {
		t.Fatalf("a click 25 DIPs past the arrow's tip selected %+v", p.selected)
	}
}

// TestPanToolDragMovesStrokeAndPersists checks a drag on a selected stroke moves
// every point by the world delta, saves the round, records exactly one undo step
// per drag, and that undo/redo swap the pre-drag and moved positions.
func TestPanToolDragMovesStrokeAndPersists(t *testing.T) {
	a, p := selectableSession(t)
	before := activeAnnotations(p)["pen-1"].Points
	// Drag the pen's middle point by (+1200, -600) world centimetres.
	fromX, fromY := canvasOf(p, -1500, 800)
	toX, toY := canvasOf(p, -300, 200)
	dragSelection(p, fromX, fromY, toX, toY)

	const worldTolerance = 0.02
	moved := activeAnnotations(p)["pen-1"]
	if len(moved.Points) != len(before) {
		t.Fatalf("the moved stroke has %d points, want %d", len(moved.Points), len(before))
	}
	for i := range before {
		want := [2]float64{before[i][0] + 1200, before[i][1] - 600}
		if got := worldDist(moved.Points[i], want); got > worldTolerance {
			t.Errorf("point %d moved to %+v, want %+v (off by %v cm)", i, moved.Points[i], want, got)
		}
	}
	if got := len(p.undo); got != 1 {
		t.Errorf("the drag recorded %d undo steps, want 1", got)
	}
	if !p.pendingSave {
		t.Error("the drag did not ask for the round to be saved")
	}
	if p.panX != 0 || p.panY != 0 {
		t.Errorf("moving a stroke panned the map to (%v, %v)", p.panX, p.panY)
	}
	if p.selected.id != "pen-1" {
		t.Errorf("the drag dropped the selection: %+v", p.selected)
	}

	// The session on disk has the moved points.
	a.applyPending()
	data, err := a.sessions.Get(p.id)
	if err != nil {
		t.Fatalf("session Get: %v", err)
	}
	saved, ok := data.Drawings["0"]
	if !ok {
		t.Fatalf("the round was not persisted: %+v", data.Drawings)
	}
	var persisted *session.TacticalAnnotation
	for i := range saved.Annotations {
		if saved.Annotations[i].ID == "pen-1" {
			persisted = &saved.Annotations[i]
		}
	}
	if persisted == nil {
		t.Fatalf("the round's saved annotations = %+v, want the moved pen stroke", saved.Annotations)
	}
	for i := range before {
		if got := worldDist(persisted.Points[i], moved.Points[i]); got > 1e-6 {
			t.Errorf("persisted point %d = %+v, want %+v", i, persisted.Points[i], moved.Points[i])
		}
	}

	// One undo restores the pre-drag position (and clears the selection), redo
	// re-applies the drag.
	if !p.undoDrawing() {
		t.Fatal("the drag cannot be undone")
	}
	restored := activeAnnotations(p)["pen-1"]
	for i := range before {
		if worldDist(restored.Points[i], before[i]) > 1e-9 {
			t.Errorf("undo restored point %d to %+v, want %+v", i, restored.Points[i], before[i])
		}
	}
	if p.selected.valid() {
		t.Error("undo kept the selection")
	}
	if !p.redoDrawing() {
		t.Fatal("the drag cannot be redone")
	}
	redone := activeAnnotations(p)["pen-1"]
	for i := range before {
		want := [2]float64{before[i][0] + 1200, before[i][1] - 600}
		if worldDist(redone.Points[i], want) > worldTolerance {
			t.Errorf("redo point %d = %+v, want %+v", i, redone.Points[i], want)
		}
	}

	// A second drag pushes a second step, so a whole drag is one undo step.
	movedMidX, movedMidY := canvasOf(p, -300, 200)
	dragSelection(p, movedMidX, movedMidY, movedMidX+20, movedMidY+10)
	if got := len(p.undo); got != 2 {
		t.Errorf("undo steps after a second drag = %d, want 2 (one per drag)", got)
	}
}

// TestPanToolRulerMoveAndDelete checks the ruler mark is movable by its line and
// deletable, with one undo step per change.
func TestPanToolRulerMoveAndDelete(t *testing.T) {
	_, p := selectableSession(t)
	before := *rulerMarkOf(p)
	fromX, fromY := canvasOf(p, -500, 3000)
	toX, toY := canvasOf(p, 500, 4000) // world delta (+1000, +1000)
	dragSelection(p, fromX, fromY, toX, toY)
	moved := rulerMarkOf(p)
	if moved == nil {
		t.Fatal("the ruler mark disappeared after the drag")
	}
	const worldTolerance = 0.02
	for _, tc := range []struct {
		got, want [2]float64
	}{
		{moved.Points[0], [2]float64{before.Points[0][0] + 1000, before.Points[0][1] + 1000}},
		{moved.Points[1], [2]float64{before.Points[1][0] + 1000, before.Points[1][1] + 1000}},
	} {
		if worldDist(tc.got, tc.want) > worldTolerance {
			t.Errorf("ruler endpoint = %+v, want %+v", tc.got, tc.want)
		}
	}
	// A translation does not change the measurement, so the saved read-out is
	// still the one the drag found.
	if moved.Label != before.Label {
		t.Errorf("the moved ruler's label = %q, want the unchanged %q", moved.Label, before.Label)
	}
	if got := len(p.undo); got != 1 {
		t.Errorf("the ruler drag recorded %d undo steps, want 1", got)
	}
	if p.pendingSave != true {
		t.Error("the ruler drag did not ask for a save")
	}
	// Delete removes the moved ruler and undo brings it back.
	if !p.deleteSelected() {
		t.Fatal("deleteSelected did not delete the selected ruler")
	}
	if rulerMarkOf(p) != nil {
		t.Fatal("the ruler mark survived the delete")
	}
	if p.selected.valid() {
		t.Error("deleting the ruler kept the selection")
	}
	if !p.undoDrawing() || rulerMarkOf(p) == nil {
		t.Fatal("undo did not restore the deleted ruler")
	}
}

// TestPanToolClickEmptyDeselectsAndPans checks a click on empty map (or another
// player, or no drawing) clears the selection while a drag on empty map still
// pans the map, as before the selection existed.
func TestPanToolClickEmptyDeselectsAndPans(t *testing.T) {
	_, p := selectableSession(t)
	x, y := canvasOf(p, -1500, 800)
	clickAt(p, x, y)
	if !p.selected.valid() {
		t.Fatal("the stroke was not selected")
	}
	ex, ey := canvasOf(p, -3500, -3500)
	clickAt(p, ex, ey)
	if p.selected.valid() {
		t.Fatalf("a click on empty map kept the selection %+v", p.selected)
	}
	if p.pendingFocus != focusNone {
		t.Errorf("pendingFocus after an empty click = %d, want none", p.pendingFocus)
	}

	// Dragging empty map still pans, clamped exactly as before.
	dragSelection(p, ex, ey, ex+40, ey-25)
	if p.panX == 0 && p.panY == 0 {
		t.Errorf("dragging empty map did not pan: (%v, %v)", p.panX, p.panY)
	}
	clampedX, clampedY := clampMapPan(p.mapBounds, p.zoom, p.panX, p.panY)
	if math.Abs(p.panX-clampedX) > 0.01 || math.Abs(p.panY-clampedY) > 0.01 {
		t.Errorf("pan (%v, %v) is not clamped to (%v, %v)", p.panX, p.panY, clampedX, clampedY)
	}
}

// TestPanToolDragCancelRestores checks a cancelled press on a stroke puts the
// drawings back and keeps the selection.
func TestPanToolDragCancelRestores(t *testing.T) {
	_, p := selectableSession(t)
	before := activeAnnotations(p)["pen-1"].Points
	fromX, fromY := canvasOf(p, -1500, 800)
	pressAt(p, fromX, fromY)
	moveTo(p, fromX+60, fromY+40)
	if !p.moveActive {
		t.Fatal("the press on the stroke did not start a move")
	}
	lx, ly := localOf(p, fromX+60, fromY+40)
	p.mapInput(ui.InputEvent{Kind: ui.InputPointerUp, X: lx, Y: ly, Button: 0, Canceled: true})
	if p.moveActive {
		t.Error("the cancelled press left the move active")
	}
	after := activeAnnotations(p)["pen-1"]
	for i := range before {
		if worldDist(after.Points[i], before[i]) > 1e-9 {
			t.Errorf("a cancelled move left point %d at %+v, want %+v", i, after.Points[i], before[i])
		}
	}
	if p.canUndo() {
		t.Error("a cancelled move recorded an undo step")
	}
	if !p.selected.valid() {
		t.Error("a cancelled move dropped the selection")
	}
}

// TestEraserToolStillDeletesDirectly checks the eraser keeps its own behaviour:
// switching to it drops a pan-tool selection, and a press on a stroke deletes it
// in one undoable step.
func TestEraserToolStillDeletesDirectly(t *testing.T) {
	_, p := selectableSession(t)
	x, y := canvasOf(p, -1500, 800)
	clickAt(p, x, y)
	if !p.selected.valid() {
		t.Fatal("the stroke was not selected")
	}
	p.setTool(toolEraser)
	if p.selected.valid() {
		t.Error("switching to the eraser kept the selection")
	}
	ex, ey := localOf(p, x, y)
	if !input(p, ui.InputPointerDown, ex, ey, 0) {
		t.Fatal("the eraser press was not taken")
	}
	input(p, ui.InputPointerUp, ex, ey, 0)
	if _, ok := activeAnnotations(p)["pen-1"]; ok {
		t.Error("the eraser did not delete the pen stroke")
	}
	if got := len(p.undo); got != 1 {
		t.Errorf("the eraser recorded %d undo steps, want 1", got)
	}
}

// TestSelectionEscapeToolSwitchAndDeleteKeys drives the selection through the
// real replay screen's keyboard: V selects with a click on the stroke, Escape
// drops the selection (and a second Escape leaves the replay), D switches tools
// and drops the selection, and Delete removes the selected stroke from the
// session file.
func TestSelectionEscapeToolSwitchAndDeleteKeys(t *testing.T) {
	a := newTestApp(t)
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
	r := p.mapBounds
	cx, cy := r.X+r.W/2, r.Y+r.H/2

	// Draw a pen stroke, then select it with the pan tool.
	if err := tt.Click("フリー"); err != nil {
		t.Fatalf("click フリー: %v", err)
	}
	tt.Frame()
	tt.Press(cx-80, cy-40)
	tt.Move(cx-20, cy)
	tt.Move(cx+40, cy+40)
	tt.Release(cx+40, cy+40)
	tt.Frame()
	if len(p.annotations) != 1 {
		t.Fatalf("%d annotations after the pen drag, want 1", len(p.annotations))
	}
	strokeID := p.annotations[0].ID
	if err := tt.Click("移動"); err != nil {
		t.Fatalf("click 移動: %v", err)
	}
	tt.Frame()
	mid := p.annotations[0].Points[len(p.annotations[0].Points)/2]
	vp := p.viewport()
	selectX, selectY := vp.worldToCanvas(p.mapAsset, p.rotation, mid[0], mid[1])
	tt.ClickAt(float32(selectX), float32(selectY))
	tt.Frame()
	if p.selected.kind != drawHitAnnotation || p.selected.id != strokeID {
		t.Fatalf("selection after clicking the stroke = %+v, want it", p.selected)
	}

	// Escape clears the selection and stays on the replay; the next Escape
	// leaves for the library as it did before.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if p.selected.valid() {
		t.Fatalf("Escape left the selection %+v", p.selected)
	}
	if a.screen != screenReplay {
		t.Fatalf("the first Escape left the replay (screen %v)", a.screen)
	}
	// Select again, switch to the pen: the tool switch drops the selection.
	tt.ClickAt(float32(selectX), float32(selectY))
	tt.Frame()
	if !p.selected.valid() {
		t.Fatal("the second click did not select the stroke")
	}
	tt.Key(0, ui.KeyD)
	tt.Frame()
	if p.selected.valid() {
		t.Errorf("switching to the pen kept the selection %+v", p.selected)
	}
	if p.tool != toolPen {
		t.Fatalf("tool = %v after D, want the pen", p.tool)
	}

	// Back to the pan tool, select, and Delete: the stroke is gone from the frame
	// and from the round's saved drawings.
	if err := tt.Click("移動"); err != nil {
		t.Fatalf("click 移動: %v", err)
	}
	tt.Frame()
	tt.ClickAt(float32(selectX), float32(selectY))
	tt.Frame()
	if !p.selected.valid() {
		t.Fatal("the stroke was not selected before Delete")
	}
	roundKey := p.roundKey()
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	if len(p.annotations) != 0 {
		t.Fatalf("%d annotations after Delete, want none", len(p.annotations))
	}
	if p.selected.valid() {
		t.Error("Delete kept the selection")
	}
	data, err := a.sessions.Get(item.ID)
	if err != nil {
		t.Fatalf("session Get(%q): %v", item.ID, err)
	}
	if _, ok := data.Drawings[roundKey]; ok {
		t.Fatalf("the deleted stroke is still on disk: %+v", data.Drawings)
	}
	// Undo brings it back, and it is saved again.
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if len(p.annotations) != 1 || p.annotations[0].ID != strokeID {
		t.Fatalf("undo after Delete restored %+v, want the stroke %q", p.annotations, strokeID)
	}
	data, err = a.sessions.Get(item.ID)
	if err != nil {
		t.Fatalf("session Get(%q) after undo: %v", item.ID, err)
	}
	if got := len(data.Drawings[roundKey].Annotations); got != 1 {
		t.Fatalf("undo persisted %d annotations, want 1", got)
	}

	// Backspace is the same shortcut.
	tt.ClickAt(float32(selectX), float32(selectY))
	tt.Frame()
	if !p.selected.valid() {
		t.Fatal("the stroke was not selected before Backspace")
	}
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(p.annotations) != 0 {
		t.Fatalf("%d annotations after Backspace, want none", len(p.annotations))
	}
}

// TestPanToolDragMovesRealStrokeThroughTester drags a stroke on the real replay
// screen with the mouse and checks it moved on the map and was saved.
func TestPanToolDragMovesRealStrokeThroughTester(t *testing.T) {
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
	tt.Press(cx-60, cy-30)
	tt.Move(cx-10, cy)
	tt.Move(cx+40, cy+30)
	tt.Release(cx+40, cy+30)
	tt.Frame()
	if len(p.annotations) != 1 {
		t.Fatalf("%d annotations after the pen drag, want 1", len(p.annotations))
	}
	before := p.cloneAnnotations()[0].Points
	if err := tt.Click("移動"); err != nil {
		t.Fatalf("click 移動: %v", err)
	}
	tt.Frame()
	vp := p.viewport()
	mid := before[len(before)/2]
	midX, midY := vp.worldToCanvas(p.mapAsset, p.rotation, mid[0], mid[1])
	// The drag is 55×35 DIPs; at this map's scale that is a real world delta.
	tt.Press(float32(midX), float32(midY))
	tt.Move(float32(midX)+30, float32(midY)+18)
	tt.Move(float32(midX)+55, float32(midY)+35)
	tt.Release(float32(midX)+55, float32(midY)+35)
	tt.Frame()
	moved := p.annotations[0].Points
	if len(moved) != len(before) {
		t.Fatalf("the moved stroke has %d points, want %d", len(moved), len(before))
	}
	// Every point moved by the same world delta, and the drag did not pan.
	dx := moved[0][0] - before[0][0]
	dy := moved[0][1] - before[0][1]
	if math.Hypot(dx, dy) < 100 {
		t.Fatalf("the drag moved the stroke by (%v, %v) cm, want a real move", dx, dy)
	}
	for i := range before {
		if math.Abs(moved[i][0]-before[i][0]-dx) > 0.05 || math.Abs(moved[i][1]-before[i][1]-dy) > 0.05 {
			t.Fatalf("point %d moved by (%v, %v), want (%v, %v)",
				i, moved[i][0]-before[i][0], moved[i][1]-before[i][1], dx, dy)
		}
	}
	if p.panX != 0 || p.panY != 0 {
		t.Errorf("the stroke drag panned the map to (%v, %v)", p.panX, p.panY)
	}
	// Two changes so far: the pen stroke's creation and the drag, one step each.
	if got := len(p.undo); got != 2 {
		t.Errorf("undo steps = %d after drawing and dragging, want 2 (one per change)", got)
	}
	data, err := a.sessions.Get(item.ID)
	if err != nil {
		t.Fatalf("session Get(%q): %v", item.ID, err)
	}
	saved := data.Drawings[p.roundKey()].Annotations
	if len(saved) != 1 {
		t.Fatalf("persisted %d annotations, want 1", len(saved))
	}
	if math.Abs(saved[0].Points[0][0]-moved[0][0]) > 1e-6 {
		t.Errorf("persisted point = %+v, want the moved %+v", saved[0].Points[0], moved[0])
	}
}
