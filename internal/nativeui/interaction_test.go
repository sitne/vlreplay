package nativeui

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/library"
)

// firstV2T opens the first v2t replay in the local library: its poses come
// from the JSON snapshot tracks, so they are always available.
func firstV2T(t *testing.T, a *App) *replaySession {
	t.Helper()
	for i := range a.items {
		if a.items[i].Source != library.SourceV2T {
			continue
		}
		if err := a.Open(a.items[i].ID); err != nil {
			t.Fatalf("Open(%q): %v", a.items[i].ID, err)
		}
		return a.rep
	}
	t.Skip("no v2t replays in the local library")
	return nil
}

// firstPlayerOnMap returns a slot with a valid pose and its canvas position.
func firstPlayerOnMap(t *testing.T, p *replaySession) (int, float64, float64) {
	t.Helper()
	vp := newMapViewportZoom(p.mapBounds, p.zoom, p.panX, p.panY)
	for slot := range p.visual.players {
		pv := &p.visual.players[slot]
		if !pv.present || !pv.poseValid {
			continue
		}
		x, y := vp.worldToCanvas(p.mapAsset, p.rotation, pv.x, pv.y)
		if math.IsNaN(x) || math.IsNaN(y) {
			continue
		}
		return slot, x, y
	}
	t.Fatal("no player with a valid pose in the frame")
	return 0, 0, 0
}

func TestMapHoverZoomPanAndFocus(t *testing.T) {
	a := newTestApp(t)
	p := firstV2T(t, a)
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()

	slot, x, y := firstPlayerOnMap(t, p)
	tt.Move(float32(x), float32(y))
	tt.Frame()
	if p.hoverSlot != slot {
		t.Fatalf("hoverSlot = %d after hovering slot %d's icon, want it", p.hoverSlot, slot)
	}

	tt.ClickAt(float32(x), float32(y))
	tt.Frame()
	if p.focusedSlot != slot {
		t.Fatalf("focusedSlot = %d after clicking slot %d's icon, want it", p.focusedSlot, slot)
	}
	// Clicking the same icon again clears the focus. The clicks are kept more
	// than a double-click interval apart: two clicks in quick succession are a
	// double click, which opens the player detail dialog instead (see
	// TestMapDoubleClickOpensPlayerDetail).
	tt.Advance(time.Second)
	tt.ClickAt(float32(x), float32(y))
	tt.Frame()
	if p.focusedSlot != focusNone {
		t.Fatalf("focusedSlot = %d after clicking it again, want none", p.focusedSlot)
	}

	// The wheel zooms around the pointer.
	before := p.zoom
	tt.Wheel(float32(x), float32(y), 0, -120)
	tt.Frame()
	if p.zoom <= before {
		t.Fatalf("zoom = %v after scrolling up, want > %v", p.zoom, before)
	}
	if p.zoom > mapZoomMax || p.zoom < mapZoomMin {
		t.Fatalf("zoom = %v outside [%v, %v]", p.zoom, mapZoomMin, mapZoomMax)
	}

	// Dragging pans, and the pan stays clamped.
	panX, panY := p.panX, p.panY
	tt.Press(float32(x), float32(y))
	tt.Move(float32(x-40), float32(y-25))
	tt.Release(float32(x-40), float32(y-25))
	tt.Frame()
	if p.panX == panX && p.panY == panY {
		t.Fatalf("pan did not move: (%v, %v)", p.panX, p.panY)
	}
	clampedX, clampedY := clampMapPan(p.mapBounds, p.zoom, p.panX, p.panY)
	if math.Abs(p.panX-clampedX) > 0.01 || math.Abs(p.panY-clampedY) > 0.01 {
		t.Fatalf("pan (%v, %v) is not clamped to (%v, %v)", p.panX, p.panY, clampedX, clampedY)
	}

	// 表示リセット restores the fitted view.
	p.resetView()
	tt.Frame()
	if p.zoom != 1 || p.panX != 0 || p.panY != 0 {
		t.Fatalf("resetView left zoom=%v pan=(%v, %v)", p.zoom, p.panX, p.panY)
	}
}

func TestMapZoomKeepsPointUnderPointer(t *testing.T) {
	r := ui.Rect{X: 100, Y: 50, W: 800, H: 600}
	p := &replaySession{mapBounds: r, zoom: 1}
	// A point a quarter to the right and a third down the map square.
	before := newMapViewportZoom(r, p.zoom, p.panX, p.panY)
	px, py := before.originX+before.size*0.25, before.originY+before.size*0.33
	localX := float32(px - float64(r.X))
	localY := float32(py - float64(r.Y))
	p.zoomAround(2, localX, localY)
	after := newMapViewportZoom(r, p.zoom, p.panX, p.panY)
	gotX := after.originX + after.size*0.25
	gotY := after.originY + after.size*0.33
	if math.Abs(gotX-px) > 0.5 || math.Abs(gotY-py) > 0.5 {
		t.Fatalf("point under pointer moved: (%v, %v) -> (%v, %v)", px, py, gotX, gotY)
	}
}

func TestHasValidPoses(t *testing.T) {
	p := &replaySession{visual: &frameVisual{}}
	if p.hasValidPoses() {
		t.Fatal("empty visual reports valid poses")
	}
	p.visual.players[3] = playerVisual{present: true, poseValid: true}
	if !p.hasValidPoses() {
		t.Fatal("a present, valid pose is not reported")
	}
	p.visual.players[3].poseValid = false
	if p.hasValidPoses() {
		t.Fatal("an invalid pose is reported as valid")
	}
}

func TestSmoothWheelZoomClampsAndEases(t *testing.T) {
	p := &replaySession{
		zoom:      1.0,
		mapBounds: ui.Rect{X: 0, Y: 0, W: 800, H: 800},
	}
	// Simulate a large Windows 3-line wheel notch (DY = 360).
	if !p.mapInput(ui.InputEvent{Kind: ui.InputScroll, DY: 360, X: 400, Y: 400}) {
		t.Fatalf("expected InputScroll to be handled")
	}
	if !p.zoomAnimating {
		t.Fatalf("expected zoom animation to be active")
	}
	// Target zoom should be gently reduced (~0.866x), NOT a jarring 0.6x leap.
	if p.zoomTarget < 0.80 || p.zoomTarget > 0.92 {
		t.Fatalf("zoomTarget = %.3f, want within [0.80, 0.92]", p.zoomTarget)
	}
	// Advance frames until settled.
	steps := 0
	for p.zoomAnimating && steps < 120 {
		p.stepZoomAnim(1.0 / 60.0)
		steps++
	}
	if p.zoomAnimating {
		t.Fatalf("zoom animation did not settle within 120 frames (zoom=%.4f target=%.4f)", p.zoom, p.zoomTarget)
	}
	if math.Abs(p.zoom-p.zoomTarget) > 0.002 {
		t.Fatalf("final zoom = %.4f, want %.4f", p.zoom, p.zoomTarget)
	}
}
