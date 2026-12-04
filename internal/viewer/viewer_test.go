package viewer

import (
	"math"
	"testing"
	"time"

	"github.com/sitne/vlreplay/internal/assets"
)

func TestClockPlayPauseSeekSpeed(t *testing.T) {
	var clk Clock
	clk.SetDuration(10_000)
	t0 := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	clk.Play(t0)
	if !clk.IsPlaying() {
		t.Fatal("clock should be playing")
	}
	if got := clk.Advance(t0.Add(2 * time.Second)); math.Abs(got-2000) > 1e-6 {
		t.Fatalf("Advance(+2s) = %v, want 2000", got)
	}

	clk.SetSpeed(2, t0.Add(2*time.Second))
	if got := clk.Advance(t0.Add(4 * time.Second)); math.Abs(got-6000) > 1e-6 {
		t.Fatalf("Advance(+2s at 2x) = %v, want 6000", got)
	}

	// Advancing past duration clamps and pauses.
	if got := clk.Advance(t0.Add(10 * time.Second)); math.Abs(got-10000) > 1e-6 {
		t.Fatalf("Advance(past end) = %v, want 10000", got)
	}
	if clk.IsPlaying() {
		t.Fatal("clock should pause at end of duration")
	}

	// Play from end wraps to 0.
	clk.Play(t0.Add(11 * time.Second))
	if clk.T() != 0 {
		t.Fatalf("Play from end T = %v, want 0", clk.T())
	}

	if rate, ok := ParseSpeedLabel("1.5x"); !ok || math.Abs(rate-1.5) > 1e-6 {
		t.Fatalf("ParseSpeedLabel(1.5x) = %v, %v", rate, ok)
	}
	if _, ok := ParseSpeedLabel("bad"); ok {
		t.Fatal("ParseSpeedLabel(bad) should fail")
	}
}

func TestViewportWorldCanvasRoundtripAllRotations(t *testing.T) {
	m := &assets.MapAsset{
		XMultiplier:  7e-5,
		YMultiplier:  -7e-5,
		XScalarToAdd: 0.5,
		YScalarToAdd: 0.5,
	}
	vp := NewViewport(20, 40, 600, 600, 1.5, 30, -20)
	wx, wy := 1250.0, -3400.0
	for _, rot := range []int{0, 90, 180, 270} {
		cx, cy := vp.WorldToCanvas(m, rot, wx, wy)
		got, ok := vp.CanvasToWorld(m, rot, cx, cy)
		if !ok {
			t.Fatalf("rot=%d: CanvasToWorld failed", rot)
		}
		if math.Abs(got[0]-wx) > 1e-4 || math.Abs(got[1]-wy) > 1e-4 {
			t.Fatalf("rot=%d: roundtrip (%v,%v), want (%v,%v)", rot, got[0], got[1], wx, wy)
		}
	}
}

func TestStratBoardHeadlessCameraAndLayers(t *testing.T) {
	m := &assets.MapAsset{
		DisplayName:  "Ascent",
		XMultiplier:  7e-5,
		YMultiplier:  -7e-5,
		XScalarToAdd: 0.5,
		YScalarToAdd: 0.5,
		Callouts: []assets.MapCallout{
			{RegionName: "Spawn", SuperRegionName: "Defender Side", X: 3000, Y: 0},
			{RegionName: "Spawn", SuperRegionName: "Attacker Side", X: -3000, Y: 0},
		},
	}
	b := NewStratBoard(m)
	if b.Mode != ModeStratBoard {
		t.Fatalf("mode = %v, want ModeStratBoard", b.Mode)
	}
	if !b.Layers.ShowCallouts || !b.Layers.ShowRuler || b.Layers.ShowTrails {
		t.Fatalf("unexpected default layers: %+v", b.Layers)
	}
	baseRot := b.Camera.Rotation()
	b.Camera.Rotate(1)
	if got := b.Camera.Rotation(); got != (baseRot+90)%360 {
		t.Fatalf("rotated = %d, want %d", got, (baseRot+90)%360)
	}
	b.Camera.Zoom = 2.0
	b.Camera.PanX = 50
	b.Camera.Reset()
	if b.Camera.Zoom != 1 || b.Camera.PanX != 0 || b.Camera.Rotation() != baseRot {
		t.Fatalf("camera after Reset = %+v", b.Camera)
	}
}
