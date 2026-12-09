package nativeui

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
)

func TestReplayErgonomicsKeyboardZoomAndReset(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	p.resetView()
	h.tt.Frame()

	base := p.zoom
	h.tt.Key(ui.Cmd, ui.KeyEqual)
	h.tt.Frame()
	if p.zoom <= base {
		t.Fatalf("Ctrl+= left zoom at %v, want more than %v", p.zoom, base)
	}
	zoomed := p.zoom

	h.tt.Key(ui.Cmd, ui.KeyMinus)
	h.tt.Frame()
	if p.zoom >= zoomed {
		t.Fatalf("Ctrl+- left zoom at %v, want less than %v", p.zoom, zoomed)
	}

	p.zoom = 2.5
	p.panX, p.panY = 44, -18
	p.rotateMap(1)
	h.tt.Frame()
	h.tt.Key(ui.Cmd, ui.Key0)
	h.tt.Frame()
	if p.zoom != 1 || p.panX != 0 || p.panY != 0 {
		t.Fatalf("Ctrl+0 left zoom=%v pan=(%v, %v)", p.zoom, p.panX, p.panY)
	}
	if p.rotation != p.canonicalRotation {
		t.Fatalf("Ctrl+0 left rotation %d, want canonical %d", p.rotation, p.canonicalRotation)
	}
}

func TestReplayErgonomicsAltLeftReturnsToLibrary(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	h.tt.Key(ui.Alt, ui.KeyLeft)
	h.tt.Frame()
	if h.app.screen != screenLibrary {
		t.Fatalf("Alt+Left left screen at %v, want the library", h.app.screen)
	}
	if h.app.rep != nil {
		t.Fatal("Alt+Left left the replay session open")
	}
}

func TestReplayErgonomicsHomeEndSeekRoundBounds(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	g := p.barGeometry()

	h.tt.Key(0, ui.KeyEnd)
	h.tt.Frame()
	if math.Abs(p.tMs-g.endMs) > 1 {
		t.Fatalf("End seeked to %v, want the round end %v", p.tMs, g.endMs)
	}

	g = p.barGeometry()
	h.tt.Key(0, ui.KeyHome)
	h.tt.Frame()
	if math.Abs(p.tMs-g.startMs) > 1 {
		t.Fatalf("Home seeked to %v, want the round start %v", p.tMs, g.startMs)
	}
}

func TestReplayErgonomicsPageKeysStepRounds(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	if p.bundle == nil || len(p.bundle.Rounds) < 2 {
		t.Skip("the replay has fewer than two rounds")
	}
	start := p.roundIndex
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Frame()
	if p.roundIndex != start+1 {
		t.Fatalf("PageDown moved to round %d, want %d", p.roundIndex, start+1)
	}
	h.tt.Key(0, ui.KeyPageUp)
	h.tt.Frame()
	if p.roundIndex != start {
		t.Fatalf("PageUp moved to round %d, want %d", p.roundIndex, start)
	}
}

func TestReplayErgonomicsTimelineWheelSeek(t *testing.T) {
	_, tt, p := openTimelineReplay(t, 1280, 860)
	timelineSeekRound(t, tt, p, 0, 10000)
	x, y := timelineTrackCenter(p, 0.5)
	base := p.tMs

	tt.Wheel(x, y, 0, -120)
	tt.Frame()
	if math.Abs(p.tMs-(base+seekStepMs)) > 2 {
		t.Fatalf("wheel up seeked to %v, want %v", p.tMs, base+seekStepMs)
	}

	afterForward := p.tMs
	tt.Wheel(x, y, 0, 120)
	tt.Frame()
	if math.Abs(p.tMs-(afterForward-seekStepMs)) > 2 {
		t.Fatalf("wheel down seeked to %v, want %v", p.tMs, afterForward-seekStepMs)
	}

	base = p.tMs
	g := p.barGeometry()
	fine, ok := p.timelineWheelTarget(ui.InputEvent{
		Kind: ui.InputScroll, DY: -120, Mods: ui.Shift,
	}, g)
	if !ok {
		t.Fatal("Shift+wheel produced no seek target")
	}
	if math.Abs(fine-(base+seekStepFineMs)) > 2 {
		t.Fatalf("Shift+wheel target = %v, want %v", fine, base+seekStepFineMs)
	}
}

func TestReplayErgonomicsMapCursorHover(t *testing.T) {
	_, p := drawingTestSession(t)
	p.tool = toolPan
	p.visual = &frameVisual{}
	p.visual.players[0] = playerVisual{present: true, poseValid: true, alive: true}
	p.visual.order = []int{0}

	x, y := canvasOf(p, 0, 0)
	p.hoverAt(x-p.mapBounds.X, y-p.mapBounds.Y)
	if got := mapCursor(p); got != ui.CursorPointer {
		t.Fatalf("cursor over a player = %v, want pointer", got)
	}

	p.annotations = []session.TacticalAnnotation{{
		ID:     "pen-ergonomics",
		Kind:   annotationKindPen,
		Color:  "#facc15",
		Points: [][2]float64{{-2000, 2400}, {2000, 2400}},
	}}
	x, y = canvasOf(p, 0, 2400)
	p.hoverAt(x-p.mapBounds.X, y-p.mapBounds.Y)
	if got := mapCursor(p); got != ui.CursorMove {
		t.Fatalf("cursor over a drawing = %v, want move", got)
	}

	p.clearHover()
	p.annotations = nil
	if got := mapCursor(p); got != ui.CursorGrab {
		t.Fatalf("cursor over empty map = %v, want grab", got)
	}
}

func TestReplayErgonomicsRightDragPans(t *testing.T) {
	_, p := drawingTestSession(t)
	beforeX, beforeY := p.panX, p.panY

	input(p, ui.InputPointerDown, 30, 30, 1)
	input(p, ui.InputPointerMove, 36, 33, 1)
	if !p.dragging {
		t.Fatal("a right drag past the slop did not start a pan")
	}
	input(p, ui.InputPointerMove, 60, 48, 1)
	input(p, ui.InputPointerUp, 60, 48, 1)
	if p.dragging {
		t.Fatal("the right drag did not end on release")
	}
	if p.rightPending {
		t.Fatal("the right drag left a pending context click")
	}
	if p.panX == beforeX && p.panY == beforeY {
		t.Fatalf("the right drag did not pan: (%v, %v)", p.panX, p.panY)
	}
}

func TestReplayErgonomicsShortRightClickCancelsDrawing(t *testing.T) {
	_, p := drawingTestSession(t)
	p.tool = toolPen
	cx, cy := canvasOf(p, 0, 0)
	lx, ly := localOf(p, cx, cy)

	input(p, ui.InputPointerDown, lx, ly, 0)
	input(p, ui.InputPointerMove, lx+24, ly+16, 0)
	if !p.drawActive {
		t.Fatal("the pen press did not start a drawing gesture")
	}
	panX, panY := p.panX, p.panY

	input(p, ui.InputPointerDown, lx+24, ly+16, 1)
	input(p, ui.InputPointerUp, lx+24, ly+16, 1)
	if p.drawActive {
		t.Fatal("a short right click did not cancel the drawing gesture")
	}
	if p.dragging {
		t.Fatal("a short right click started a pan")
	}
	if p.panX != panX || p.panY != panY {
		t.Fatalf("a short right click panned to (%v, %v)", p.panX, p.panY)
	}
}

func TestReplayErgonomicsDrawerEscapeKeepsTool(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	p.tool = toolPen
	h.app.SetDrawerOpen(true)
	h.tt.Frame()
	clickLabel(t, h.tt, "仮説を追加")
	h.tt.Frame()
	if !h.app.drawer.textFocused {
		t.Fatal("the drawer's hypothesis field did not take the focus")
	}

	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if p.tool != toolPen {
		t.Fatalf("Escape from the drawer field switched the tool to %v", p.tool)
	}
	if !h.app.drawer.open {
		t.Fatal("Escape from the drawer field closed the drawer")
	}
}
