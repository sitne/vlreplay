package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
)

// TestDeadPlayerWithDeathMarkIsNotClickable pins the hit test to what the map
// draws: a player who fell this round is the death cross, so the icon's old spot
// used to stay clickable and swallowed clicks meant for the map.
func TestDeadPlayerWithDeathMarkIsNotClickable(t *testing.T) {
	p := &replaySession{
		mapAsset:  &assets.MapAsset{XMultiplier: 8e-5, YMultiplier: -8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5},
		mapBounds: ui.Rect{W: 800, H: 800},
		zoom:      1,
		visual:    &frameVisual{order: []int{3}},
	}
	p.visual.players[3] = playerVisual{
		present: true, poseValid: true, alive: false, hasDeath: true,
		x: 1000, y: 1000,
	}
	vp := newMapViewportZoom(p.mapBounds, p.zoom, p.panX, p.panY)
	cx, cy := vp.worldToCanvas(p.mapAsset, p.rotation, 1000, 1000)
	localX := float32(cx - float64(p.mapBounds.X))
	localY := float32(cy - float64(p.mapBounds.Y))

	if got := p.hitTestPlayer(localX, localY); got != focusNone {
		t.Errorf("click on a fallen player's last position = slot %d, want nothing", got)
	}

	// A dead player the map still draws (a dim disc, no death mark yet) stays
	// clickable.
	p.visual.players[3].hasDeath = false
	if got := p.hitTestPlayer(localX, localY); got != 3 {
		t.Errorf("click on a dead player without a death mark = slot %d, want 3", got)
	}
}
