package nativeui

// Tests for the spike artwork (MAP-23, THM-2) and the planted spike marker's
// blast gradient: the SVG plates/hexagon ported from spikeGeometry.ts draw at
// every marker size, and the planted blast paints its radial falloff.

import (
	"image"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
)

// TestSpikeArtworkShapes checks drawSpikeGlyph paints the ported artwork at
// every size the app uses it: a dark outline from both paths and light plates,
// within the SVG's own 128×116 aspect.
func TestSpikeArtworkShapes(t *testing.T) {
	for _, radius := range []float32{8, 12, 18, 28} {
		img := renderPaint(t, 100, 100, func(pt *ui.Painter, r ui.Rect) {
			// A magenta outline keeps the stroke distinguishable from the
			// dark test background, which the real callers pass as the stroke.
			drawSpikeGlyph(pt, 50, 50, radius, ui.Hex(colorText), ui.Hex("#ff00ff"))
		})
		box, ok := colorBounds(img, img.Bounds(), func(r, g, b uint8) bool {
			return r > 200 && g > 200 && b > 200
		})
		if !ok {
			t.Fatalf("radius %v painted no plate fill", radius)
		}
		// The view box spans 128×116 units at 58 units to the radius; the
		// fill's edges are antialiased, so allow a couple of pixels.
		wantW := 129.0 / spikeArtScaleBase * float64(radius)
		wantH := 116.5 / spikeArtScaleBase * float64(radius)
		if math.Abs(float64(box.Dx())-wantW) > 3 {
			t.Errorf("radius %v plates are %d px wide, want about %.0f", radius, box.Dx(), wantW)
		}
		if math.Abs(float64(box.Dy())-wantH) > 3 {
			t.Errorf("radius %v plates are %d px tall, want about %.0f", radius, box.Dy(), wantH)
		}
		// Both artwork paths are outlined: the hexagon's stroke shows inside
		// the plates' triangle cut-outs, away from the plate fill.
		if got := countPixelsWhere(img, img.Bounds(), func(r, g, b uint8) bool {
			return r > 180 && b > 180 && g < 80
		}); got == 0 {
			t.Errorf("radius %v painted no outline at all", radius)
		}
	}
}

// TestDrawSpikeGlyphScales checks the artwork scales with its radius: a bigger
// marker paints proportionally more pixels.
func TestDrawSpikeGlyphScales(t *testing.T) {
	paint := func(radius float32) int {
		img := renderPaint(t, 120, 120, func(pt *ui.Painter, r ui.Rect) {
			drawSpikeGlyph(pt, 60, 60, radius, ui.Hex(colorText), ui.Hex(colorBGDeep))
		})
		return paintedPixels(img)
	}
	small, large := paint(10), paint(30)
	if small == 0 || large == 0 {
		t.Fatalf("the glyph painted nothing at 10 (%d) or 30 (%d) px", small, large)
	}
	if large <= small*4 {
		t.Errorf("radius 30 painted %d pixels, want far more than radius 10's %d", large, small)
	}
}

// TestSpikePlantedBlastGradient checks the planted spike's blast gradient
// (MAP-23): the red field is strongest inside the 75 % band and weakest at the
// rim, and the spike artwork itself paints bright at the centre.
func TestSpikePlantedBlastGradient(t *testing.T) {
	p := abilityFxSession(300)
	p.visual.tMs = 6000
	p.visual.spike = spikeVisual{
		visible: true, status: replay.SpikeStatusPlanted, x: 0, y: 0, blastRadiusCm: 3150,
	}
	vp := newMapViewport(p.mapBounds)
	img := renderPaint(t, 300, 300, func(pt *ui.Painter, r ui.Rect) {
		drawSpikeMarker(p, pt, vp)
	})
	cx, cy := abilityFxCanvas(t, p, 0, 0)
	blast := float32(cmToUvRadius(p.visual.spike.blastRadiusCm, p.mapAsset) * vp.size)
	if blast < 40 {
		t.Fatalf("blast radius = %v px, want a broad field", blast)
	}
	center := img.RGBAAt(int(cx), int(cy))
	if center.R < 150 || center.G < 150 || center.B < 150 {
		t.Errorf("the spike artwork's centre = %v, want its bright fill", center)
	}
	inner := img.RGBAAt(int(cx)+int(blast*0.45), int(cy))
	outer := img.RGBAAt(int(cx)+int(blast*0.9), int(cy))
	bg := img.RGBAAt(1, 1)
	if inner.R <= outer.R+8 {
		t.Errorf("blast reds: 45%% band %d, 90%% band %d, want the inner band stronger",
			inner.R, outer.R)
	}
	if outer.R <= bg.R || int(outer.R) < int(inner.R)-40 {
		t.Errorf("blast 90%% band = %v, want a faint red field over the background %v", outer, bg)
	}
	// Beyond the blast radius the map is untouched.
	beyond := img.RGBAAt(int(cx)+int(blast)+6, int(cy))
	if beyond != bg {
		t.Errorf("pixel outside the blast radius = %v, want the background %v", beyond, bg)
	}
}

// TestSpikeMarkerScalesWithAbilitySize checks the marker and its blast follow
// the 設定 ability size, as renderer.ts's 0.65+0.35·scale formula does.
func TestSpikeMarkerScalesWithAbilitySize(t *testing.T) {
	p := abilityFxSession(300)
	p.visual.tMs = 6000
	p.visual.spike = spikeVisual{
		visible: true, status: replay.SpikeStatusPlanted, x: 0, y: 0, blastRadiusCm: 3150,
	}
	paint := func() *image.RGBA {
		vp := newMapViewport(p.mapBounds)
		return renderPaint(t, 300, 300, func(pt *ui.Painter, r ui.Rect) {
			drawSpikeMarker(p, pt, vp)
		})
	}
	base := paint()
	p.display.abilityScale = 1.8
	scaled := paint()
	if frameDiff(base, scaled) == 0 {
		t.Error("the ability icon size did not scale the spike marker")
	}
}
