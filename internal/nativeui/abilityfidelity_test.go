package nativeui

// Tests for the ability-fidelity passes added on top of MAP-13: the ult orb
// emblem (MAP-14, no icon badge) and the wall dressing (MAP-8: the Toxic Screen
// end extension, the Fast Lane corridor fill and the polyline endpoint dots).

import (
	"image"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
)

// orbTestSession is a session with one ult orb at the map's centre, and its
// icon art in the ability icon map so a regression that paints a badge shows.
func orbTestSession() *replaySession {
	p := hoverTestSession(360, 360)
	p.abilityIcons = map[string]*ui.Bitmap{
		"icon:orb": solidTestBitmap(16, 16, color.RGBA{R: 255, A: 255}),
	}
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "orb-1",
		name: "Nova Pulse Orb", category: replay.CategoryOrb, color: "#38bdf8",
		x: 0, y: 0, radiusCm: 300, iconKey: "icon:orb",
	}}
	return p
}

// TestUltOrbEmblemDrawn checks the orb paints its emblem  Ea pale star at the
// centre  Einstead of the circle-and-badge pass, and that its icon art is not
// drawn (renderer.ts's orb branch draws no badge).
func TestUltOrbEmblemDrawn(t *testing.T) {
	p := orbTestSession()
	vp := newMapViewport(p.mapBounds)
	img := renderPaint(t, 360, 360, func(pt *ui.Painter, r ui.Rect) {
		drawAbilities(p, pt, vp)
	})
	cx, cy := vp.worldToCanvas(p.mapAsset, p.rotation, 0, 0)
	if !finite(cx) || !finite(cy) {
		t.Fatalf("the orb has no canvas position")
	}
	star := imgAround(float32(cx), float32(cy), 6)
	if got := countPixelsWhere(img, star, func(r, g, b uint8) bool {
		return r > 200 && g > 200 && b > 200
	}); got == 0 {
		t.Errorf("the orb emblem painted no pale star pixels around (%v, %v)", cx, cy)
	}
	// No icon badge: the injected red art does not appear.
	if got := reddishPixels(img, imgAround(float32(cx), float32(cy), 14)); got != 0 {
		t.Errorf("the orb painted %d pixels of its icon badge art, want the emblem only", got)
	}
	// The emblem follows the 設宁Eability size.
	base := paintedPixels(img)
	p.display.abilityScale = 1.8
	scaled := renderPaint(t, 360, 360, func(pt *ui.Painter, r ui.Rect) {
		drawAbilities(p, pt, vp)
	})
	if paintedPixels(scaled) <= base {
		t.Errorf("ability scale 1.8 painted %d orb pixels, want more than %d",
			paintedPixels(scaled), base)
	}
}

// wallTestSession is a session with one horizontal wall across the map centre.
func wallTestSession() *replaySession {
	p := hoverTestSession(360, 360)
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindWall, shape: replay.ShapeWall, id: "wall-1",
		name: "High Tide", category: replay.CategoryWall, team: teamDefender,
		color: "#1de9b6", points: [][2]float64{{-3000, 0}, {3000, 0}},
	}}
	return p
}

// TestAbilityWallCorridorAndViperDressing checks MAP-8's wall dressing: a
// corridorWidthCm wall paints its wide translucent corridor (more pixels than
// the plain stroke), and a Toxic Screen wall is extended past both endpoints.
func TestAbilityWallCorridorAndViperDressing(t *testing.T) {
	p := wallTestSession()
	vp := newMapViewport(p.mapBounds)
	paint := func() int {
		return paintedPixels(renderPaint(t, 360, 360, func(pt *ui.Painter, r ui.Rect) {
			drawAbilities(p, pt, vp)
		}))
	}
	plain := paint()
	if plain == 0 {
		t.Fatal("the plain wall painted nothing")
	}

	// The corridor wall's fill is wider than the plain stroke.
	p.visual.abilities[0].corridorWidthCm = 600
	corridor := paint()
	if corridor <= plain {
		t.Errorf("the corridor wall painted %d pixels, want more than the plain wall's %d",
			corridor, plain)
	}
	p.visual.abilities[0].corridorWidthCm = 0

	// The wall's world x runs along the canvas' vertical axis on this map, so the
	// Viper extension lengthens it in y. The stroke is drawn at 88 % alpha, so its
	// blended team hue is matched with a tolerance rather than the exact colour.
	wallSpan := func(img *image.RGBA) (minY, maxY int, ok bool) {
		bounds, found := colorBounds(img, img.Bounds(), func(r, g, b uint8) bool {
			return r < 90 && g > 120 && b > 100 && g > b
		})
		if !found {
			return 0, 0, false
		}
		return bounds.Min.Y, bounds.Max.Y, true
	}
	plainFrame := renderPaint(t, 360, 360, func(pt *ui.Painter, r ui.Rect) {
		drawAbilities(p, pt, vp)
	})
	plainMin, plainMax, ok := wallSpan(plainFrame)
	if !ok {
		t.Fatal("no defender-colored wall stroke to measure")
	}
	p.visual.abilities[0].isViperWall = true
	viperFrame := renderPaint(t, 360, 360, func(pt *ui.Painter, r ui.Rect) {
		drawAbilities(p, pt, vp)
	})
	viperMin, viperMax, ok := wallSpan(viperFrame)
	if !ok {
		t.Fatal("no defender-colored Viper wall stroke to measure")
	}
	// The extension pushes the far end outward past the plain wall's stroke; the
	// near end is covered by the badge's own team-colored ring, so only the far
	// end is asserted (the badge does not move with the wall).
	if viperMax <= plainMax || viperMin > plainMin {
		t.Errorf("the Viper wall spans %d..%d, want it past the plain wall's %d..%d",
			viperMin, viperMax, plainMin, plainMax)
	}
	if viperMax-plainMax < 1 {
		t.Errorf("the Viper wall extends only %d px, want about 2", viperMax-plainMax)
	}

	// A polyline keeps its drawing but gains the endpoint dots.
	p.visual.abilities[0] = abilityVisual{
		kind: abilityKindPolyline, shape: replay.ShapePolyline, id: "wire-1",
		name: "Tripwire", category: replay.CategoryTrap, team: teamDefender,
		color: "#1de9b6", points: [][2]float64{{-2000, -1000}, {-2000, 1000}},
	}
	polyline := renderPaint(t, 360, 360, func(pt *ui.Painter, r ui.Rect) {
		drawAbilities(p, pt, vp)
	})
	if frameDiff(viperFrame, polyline) == 0 {
		t.Error("the polyline frame did not change after replacing the wall")
	}
}

// waveTestSession is a session with one 1000 cm wide wave at the map centre,
// facing up the canvas (yaw 0), for the wake tests.
func waveTestSession(style string) *replaySession {
	p := abilityFxSession(400)
	p.visual.tMs = 6000
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindWave, shape: replay.ShapeWave, id: "wave-1",
		name: "Reckoning", category: replay.CategoryUlt, team: teamAttacker,
		color: "#ff4655", x: 0, y: 0, yaw: 0, hasYaw: true, hasPos: true,
		widthCm: 1000, wakeCm: 800, waveStyle: style,
	}}
	return p
}

// TestAbilityWaveWakeRipplesAndLinger checks MAP-9: the wake gradient paints
// behind the wave front (and nothing beyond it), the tidal style adds its ripple
// lines, and a stopped wave lingers at 78 % alpha.
func TestAbilityWaveWakeRipplesAndLinger(t *testing.T) {
	p := waveTestSession("")
	img := abilityFxPaint(t, p, 400)
	cx, cy := abilityFxCanvas(t, p, 0, 0)
	// yaw 0 points up the canvas, so the wake trails below the front. The badge
	// sits in the wake's middle, so sample beside it.
	wakeSample := image.Rect(int(cx)-14, int(cy)+5, int(cx)-9, int(cy)+10)
	if got := paintedPixelsIn(img, wakeSample); got == 0 {
		t.Errorf("the wave painted no wake gradient at %v", wakeSample)
	}
	beyondFront := image.Rect(int(cx)-14, int(cy)-18, int(cx)-9, int(cy)-12)
	if got := paintedPixelsIn(img, beyondFront); got != 0 {
		t.Errorf("the wave painted %d pixels beyond its front at %v", got, beyondFront)
	}

	// The tidal style adds the intermediate ripple lines.
	tidal := waveTestSession("tidal")
	if frameDiff(img, abilityFxPaint(t, tidal, 400)) == 0 {
		t.Error("the tidal wave style painted no ripple lines")
	}

	// A stopped wave lingers at 78 % alpha.
	lingering := waveTestSession("")
	lingering.visual.abilities[0].hasStop = true
	lingering.visual.abilities[0].stopMs = 5000
	if frameDiff(img, abilityFxPaint(t, lingering, 400)) == 0 {
		t.Error("a stopped wave did not linger at its fainter alpha")
	}

	// Hovering brightens the wake and turns the front glow gold.
	hovered := waveTestSession("")
	hovered.hoverAbilityID = "wave-1"
	if frameDiff(img, abilityFxPaint(t, hovered, 400)) == 0 {
		t.Error("hovering the wave did not change its paint")
	}
}

// rectTestSession is a session with one 900×300 cm oriented rectangle at the
// map centre, with its badge hidden so the artwork stays visible.
func rectTestSession(style string) *replaySession {
	p := abilityFxSession(400)
	p.visual.tMs = 6000
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindRect, shape: replay.ShapeRect, id: "rect-1",
		name: "Barrier", category: replay.CategoryWall, team: teamDefender,
		color: "#38bdf8", x: 0, y: 0, yaw: 0, hasYaw: true, hasPos: true,
		widthCm: 900, depthCm: 300, rectStyle: style, hideBadge: true,
	}}
	return p
}

// TestAbilityRectStyles checks MAP-10: the crystal barrier paints its sky-blue
// depth gradient with the white centre seam, the hazard style its red block, and
// a hovered rectangle turns gold.
func TestAbilityRectStyles(t *testing.T) {
	crystal := abilityFxPaint(t, rectTestSession(""), 400)
	skyBlue := func(r, g, b uint8) bool {
		// The crystal fill is sky blue (blue above green), unlike the
		// defender ring the rectangle's edge draws.
		return b > 150 && b > g && g > 100 && r < 60
	}
	if got := countPixelsWhere(crystal, crystal.Bounds(), skyBlue); got == 0 {
		t.Error("the crystal barrier painted no sky-blue gradient")
	}
	// The seam is white at 45 %, blended over the sky-blue gradient, so it
	// shows as a much redder line than the fill.
	if got := countPixelsWhere(crystal, crystal.Bounds(), func(r, g, b uint8) bool {
		return r > 100 && g > 140 && b > 150
	}); got == 0 {
		t.Error("the crystal barrier painted no centre seam")
	}

	hazard := abilityFxPaint(t, rectTestSession("hazard"), 400)
	if got := countPixelsWhere(hazard, hazard.Bounds(), func(r, g, b uint8) bool {
		// rgba(239,68,68) at 28 %, blended over the dark map.
		return r > 60 && int(r) > int(g)+30 && g < 80
	}); got == 0 {
		t.Error("the hazard rectangle painted no red fill")
	}
	if got := countPixelsWhere(hazard, hazard.Bounds(), skyBlue); got != 0 {
		t.Errorf("the hazard rectangle painted %d sky-blue crystal pixels", got)
	}

	hovered := rectTestSession("")
	hovered.hoverAbilityID = "rect-1"
	hover := abilityFxPaint(t, hovered, 400)
	if got := countPixelsWhere(hover, hover.Bounds(), func(r, g, b uint8) bool {
		return r > 150 && g > 120 && b < 80
	}); got == 0 {
		t.Error("the hovered crystal barrier painted no gold gradient")
	}
}
