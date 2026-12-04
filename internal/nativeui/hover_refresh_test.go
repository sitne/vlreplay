package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
)

// TestRefreshHoverResolvesTheCurrentFrame pins the still-pointer refresh: the
// hover target is only resolved on pointer movement, so a card left over a
// playing replay kept the values (and the player) from the last move.
func TestRefreshHoverResolvesTheCurrentFrame(t *testing.T) {
	p := &replaySession{
		mapAsset:  &assets.MapAsset{XMultiplier: 8e-5, YMultiplier: -8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5},
		mapBounds: ui.Rect{W: 800, H: 800},
		zoom:      1,
		visual:    &frameVisual{order: []int{3}},
	}
	p.visual.players[3] = playerVisual{present: true, poseValid: true, alive: true, x: 1000, y: 1000}

	vp := newMapViewportZoom(p.mapBounds, p.zoom, p.panX, p.panY)
	cx, cy := vp.worldToCanvas(p.mapAsset, p.rotation, 1000, 1000)
	localX := float32(cx - float64(p.mapBounds.X))
	localY := float32(cy - float64(p.mapBounds.Y))
	p.hoverAt(localX, localY)
	if p.hoverSlot != 3 {
		t.Fatalf("hover over the player = slot %d, want 3", p.hoverSlot)
	}

	// The player moves out from under the still pointer: the next frame has to
	// notice, or the card keeps describing a player who is no longer there.
	p.visual.players[3].x, p.visual.players[3].y = 20000, 20000
	p.refreshHover()
	if p.hoverSlot != focusNone {
		t.Errorf("hover after the player moved away = slot %d, want none", p.hoverSlot)
	}
}
