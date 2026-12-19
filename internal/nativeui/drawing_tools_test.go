package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
)

// The split between the two hand-drawn tools: 直線 (the straight line, which
// keeps only its two ends and whose arrowhead is a style parameter) and フリー
// (the freehand stroke, which keeps the traced path and is thinned when it is
// committed). The rename is user-visible — the rail, the help table and the
// session's stored kinds are unchanged in behaviour — so these tests also pin
// that A and D still choose the tools they always did, and that the pan tool's
// selection, delete and undo work on the renamed tools' marks.

// drawFreehandPath feeds one freehand gesture through the map input: press at
// the first canvas point, a move for every later one, release at the last.
func drawFreehandPath(p *replaySession, points [][2]float32) {
	for i, point := range points {
		lx, ly := localOf(p, point[0], point[1])
		if i == 0 {
			input(p, ui.InputPointerDown, lx, ly, 0)
			continue
		}
		input(p, ui.InputPointerMove, lx, ly, 0)
	}
	last := points[len(points)-1]
	lx, ly := localOf(p, last[0], last[1])
	input(p, ui.InputPointerUp, lx, ly, 0)
}

// TestStraightToolDraftIsAlwaysTwoPoints pins the straight tool's geometry: no
// matter how many times the pointer moves, the draft is the press and the
// pointer as it is now, so the committed mark is the line between its ends and
// no intermediate sample is stored.
func TestStraightToolDraftIsAlwaysTwoPoints(t *testing.T) {
	_, p := drawingTestSession(t)
	p.roundIndex = 0
	p.adoptRound(0)
	p.tool = toolArrow

	startX, startY := canvasOf(p, -3000, 2000)
	sx, sy := localOf(p, startX, startY)
	if !input(p, ui.InputPointerDown, sx, sy, 0) {
		t.Fatal("the straight tool's press was not taken")
	}
	if p.draft == nil {
		t.Fatal("the press left no draft")
	}
	if len(p.draft.Points) != 2 {
		t.Fatalf("the draft starts with %d points, want 2", len(p.draft.Points))
	}
	if p.draft.Kind != annotationKindArrow {
		t.Errorf("draft kind = %q, want %q (the v1 straight hint)", p.draft.Kind, annotationKindArrow)
	}
	if p.draft.V != session.AnnotationVersion {
		t.Errorf("draft V = %d, want %d", p.draft.V, session.AnnotationVersion)
	}
	if p.draft.Style == nil {
		t.Fatal("the draft carries no v2 style")
	}
	if p.draft.Style.Dash != session.DashSolid ||
		p.draft.Style.StartCap != session.CapNone ||
		p.draft.Style.EndCap != session.CapArrow {
		t.Errorf("draft style = %+v, want solid/none/arrow", *p.draft.Style)
	}

	// Every move replaces the second point; the draft never grows.
	wantSecond := p.draft.Points[1]
	for _, world := range [][2]float64{{-1000, 1000}, {1000, -1500}, {3000, -3000}} {
		x, y := canvasOf(p, world[0], world[1])
		lx, ly := localOf(p, x, y)
		input(p, ui.InputPointerMove, lx, ly, 0)
		if p.draft == nil {
			t.Fatalf("the move to %v dropped the draft", world)
		}
		if len(p.draft.Points) != 2 {
			t.Fatalf("the draft has %d points after a move, want 2", len(p.draft.Points))
		}
		if got := worldDist(p.draft.Points[1], world); got > 0.01 {
			t.Errorf("the draft's second point is %v cm from the pointer, want it to follow", got)
		}
		wantSecond = world
	}

	// Releasing commits the same two points.
	lastX, lastY := canvasOf(p, wantSecond[0], wantSecond[1])
	lx, ly := localOf(p, lastX, lastY)
	input(p, ui.InputPointerUp, lx, ly, 0)
	if len(p.annotations) != 1 {
		t.Fatalf("%d annotations after the straight drag, want 1", len(p.annotations))
	}
	if got := len(p.annotations[0].Points); got != 2 {
		t.Fatalf("the committed straight mark has %d points, want 2", got)
	}
	if p.draft != nil {
		t.Error("a committed straight mark left its draft behind")
	}
}

// TestFreehandCommitThinsPoints pins the freehand tool's commit: a stroke that
// traced many samples is thinned with Douglas-Peucker to the points its shape
// actually needs, while its first and last points — where the user pressed and
// released — are kept exactly.
func TestFreehandCommitThinsPoints(t *testing.T) {
	_, p := drawingTestSession(t)
	p.roundIndex = 0
	p.adoptRound(0)
	p.tool = toolPen

	// A long horizontal stroke with a sub-tolerance wobble: every sample sits
	// well under 2 DIP from the line, so thinning should keep only its ends.
	r := p.mapBounds
	var canvasPoints [][2]float32
	const steps = 24
	for i := 0; i <= steps; i++ {
		x := r.X + 40 + float32(i)*10
		y := r.Y + r.H/2
		if i%2 == 1 {
			y += 0.6
		}
		canvasPoints = append(canvasPoints, [2]float32{x, y})
	}
	drawFreehandPath(p, canvasPoints)
	if len(p.annotations) != 1 {
		t.Fatalf("%d annotations after the freehand drag, want 1", len(p.annotations))
	}
	stroke := p.annotations[0]
	if stroke.Kind != annotationKindPen {
		t.Errorf("stroke kind = %q, want %q", stroke.Kind, annotationKindPen)
	}
	if stroke.V != session.AnnotationVersion {
		t.Errorf("stroke V = %d, want %d", stroke.V, session.AnnotationVersion)
	}
	if stroke.Style == nil {
		t.Fatal("the committed stroke carries no v2 style")
	}
	if stroke.Style.Dash != session.DashSolid ||
		stroke.Style.StartCap != session.CapNone ||
		stroke.Style.EndCap != session.CapNone {
		t.Errorf("freehand style = %+v, want a solid line with no caps", *stroke.Style)
	}
	if len(stroke.Points) >= len(canvasPoints) {
		t.Fatalf("the committed stroke has %d points, want fewer than the %d traced",
			len(stroke.Points), len(canvasPoints))
	}
	if len(stroke.Points) > 4 {
		t.Errorf("the wobbling stroke kept %d points, want the shape thinned to its ends",
			len(stroke.Points))
	}
}

// TestFreehandThinningKeepsShapeAndEnds checks the thinning itself: a corner is
// kept as a corner, and the stroke's first and last points are never dropped.
func TestFreehandThinningKeepsShapeAndEnds(t *testing.T) {
	_, p := drawingTestSession(t)

	var points [][2]float64
	const leg = 20
	for i := 0; i <= leg; i++ {
		x := float64(i) * 200 // 200 cm apart, the pen's threshold is 45 cm
		y := 0.0
		if i%2 == 1 {
			y = 8 // under half a canvas DIP: thinning drops these
		}
		points = append(points, [2]float64{x, y})
	}
	corner := [2]float64{float64(leg) * 200, 0}
	for i := 1; i <= leg; i++ {
		x := corner[0]
		y := float64(i) * 200
		if i%2 == 1 {
			x += 8
		}
		points = append(points, [2]float64{x, y})
	}

	thinned := p.simplifyFreehand(points)
	if len(thinned) >= len(points) {
		t.Fatalf("thinning kept %d of %d points, want fewer", len(thinned), len(points))
	}
	if thinned[0] != points[0] {
		t.Errorf("thinned start = %v, want %v", thinned[0], points[0])
	}
	if last := thinned[len(thinned)-1]; last != points[len(points)-1] {
		t.Errorf("thinned end = %v, want %v", last, points[len(points)-1])
	}
	// The right-angle corner is what makes the stroke a corner rather than a
	// straight line, so it must survive exactly.
	found := false
	for _, point := range thinned {
		if point == corner {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("thinning dropped the stroke's corner %v; kept %v", corner, thinned)
	}
	// Two arms of the corner survive as segments rather than being collapsed.
	if len(thinned) < 3 {
		t.Errorf("thinned corner stroke has %d points, want at least 3", len(thinned))
	}
}

// TestRenamedToolsKeepShortcuts switches the tools the way the current UI
// offers them and by the shortcuts that were always theirs: A selects the
// straight tool, D toggles the freehand tool from 移動 (a second D returns to
// 移動), and S switches straight↔freehand inside the line family. The five
// tools now share the rail's three toggles (移動 / 線 / 消しゴム); the 直線 and
// フリー names live on the shared context bar that 線 opens, so the accessible
// text a speech-input user says for those two modes is still 直線 / フリー
// rather than a shortcut.
func TestRenamedToolsKeepShortcuts(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()

	// The rail's one line toggle is named 線; the straight and freehand modes
	// are not separate rail toggles anymore.
	line, ok := tt.AccessByRole(ui.RoleToggleButton, "線")
	if !ok {
		t.Fatalf("no toggle button named 線; access: %+v", tt.AccessAll())
	}
	if line.Checked {
		t.Error("線 starts checked")
	}

	// D is the freehand toggle from 移動: it chooses the pen, and a second D
	// returns to 移動 (the left-hand "2nd press = Select" behaviour, #52).
	tt.Key(0, ui.KeyD)
	tt.Frame()
	if p.tool != toolPen {
		t.Fatalf("D gave tool=%v, want the freehand tool", p.tool)
	}
	if line, _ := tt.AccessByRole(ui.RoleToggleButton, "線"); !line.Checked {
		t.Error("D did not check the line toggle")
	}
	tt.Key(0, ui.KeyD)
	tt.Frame()
	if p.tool != toolPan {
		t.Fatalf("a second D gave tool=%v, want the pan/select tool", p.tool)
	}

	// A selects the straight tool, and S switches inside the line family
	// between 直線 and フリー without leaving the line toggle.
	tt.Key(0, ui.KeyA)
	tt.Frame()
	if p.tool != toolArrow {
		t.Fatalf("A gave tool=%v, want the straight tool", p.tool)
	}
	if line, _ := tt.AccessByRole(ui.RoleToggleButton, "線"); !line.Checked {
		t.Error("A did not check the line toggle")
	}
	tt.Key(0, ui.KeyS)
	tt.Frame()
	if p.tool != toolPen {
		t.Fatalf("S from 直線 gave tool=%v, want the freehand tool", p.tool)
	}
	tt.Key(0, ui.KeyS)
	tt.Frame()
	if p.tool != toolArrow {
		t.Fatalf("S from フリー gave tool=%v, want the straight tool", p.tool)
	}

	// The line context bar's mode buttons choose the same tools under the
	// names 直線 and フリー.
	for _, label := range []string{"直線", "フリー"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, label); !ok {
			t.Fatalf("no context-bar button named %q; access: %+v", label, tt.AccessAll())
		}
	}
	if err := tt.Click("直線"); err != nil {
		t.Fatalf("click 直線: %v", err)
	}
	tt.Frame()
	if p.tool != toolArrow {
		t.Fatalf("clicking 直線 gave tool=%v, want the straight tool", p.tool)
	}
	if err := tt.Click("フリー"); err != nil {
		t.Fatalf("click フリー: %v", err)
	}
	tt.Frame()
	if p.tool != toolPen {
		t.Fatalf("clicking フリー gave tool=%v, want the freehand tool", p.tool)
	}
}

// TestRenamedToolsKeepSelectionUndoDelete draws with both renamed tools and
// checks the pan tool still selects a committed mark, Delete still removes it
// and undo still restores it.
func TestRenamedToolsKeepSelectionUndoDelete(t *testing.T) {
	_, p := drawingTestSession(t)
	p.roundIndex = 0
	p.adoptRound(0)

	// A freehand stroke and a straight line, drawn by the renamed tools.
	p.tool = toolPen
	r := p.mapBounds
	free := [][2]float32{
		{r.X + 80, r.Y + 80},
		{r.X + 140, r.Y + 120},
		{r.X + 200, r.Y + 160},
	}
	drawFreehandPath(p, free)
	p.tool = toolArrow
	x1, y1 := canvasOf(p, 2000, -2000)
	x2, y2 := canvasOf(p, 4000, -1000)
	drag(p, x1, y1, x2, y2)
	if len(p.annotations) != 2 {
		t.Fatalf("%d annotations after both drags, want 2", len(p.annotations))
	}
	freeID := p.annotations[0].ID

	// The pan tool selects the freehand stroke where it still passes, deletes
	// it, and undo brings it back.
	p.tool = toolPan
	middle := p.annotations[0].Points[len(p.annotations[0].Points)/2]
	mx, my := canvasOf(p, middle[0], middle[1])
	lx, ly := localOf(p, mx, my)
	hit := p.hitTestAt(lx, ly)
	if hit.kind != drawHitAnnotation || hit.id != freeID {
		t.Fatalf("hit at the freehand stroke = %+v, want the stroke %q", hit, freeID)
	}
	if !p.beginSelectionMove(hit, middle) || !p.endSelectionMove(false) {
		t.Fatal("the pan tool did not select the freehand stroke")
	}
	if !p.deleteSelected() {
		t.Fatal("deleteSelected reported nothing to delete")
	}
	if len(p.annotations) != 1 || p.annotations[0].ID == freeID {
		t.Fatalf("annotations after deleting the freehand stroke = %+v", p.annotations)
	}
	if !p.undoDrawing() {
		t.Fatal("deleting the freehand stroke left no undo step")
	}
	if len(p.annotations) != 2 {
		t.Fatalf("%d annotations after undo, want the freehand stroke back", len(p.annotations))
	}
	if p.annotations[0].ID != freeID {
		t.Fatalf("undo restored %+v, want the stroke %q first", p.annotations, freeID)
	}
}
