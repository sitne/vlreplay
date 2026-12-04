package nativeui

// Tests for the ability fidelity passes that need more than the frame state
// alone: the flight trails of projectiles and point utilities (MAP-15/16), the
// residual flight path of a finished projectile (MAP-17), a point utility's own
// vision cone (MAP-16) with its wall and closed-door occlusion, and the
// point-utility yaw arrowhead. Pure geometry tests cover the windows and fades;
// pixel tests prove the painters really draw each piece.

import (
	"image"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
)

// abilityFxSession is a session over the synthetic map with nothing on it, for
// the ability-painter tests: each test adds the ability it paints.
func abilityFxSession(size float32) *replaySession {
	p := hoverTestSession(size, size)
	p.mapBounds = ui.Rect{X: 0, Y: 0, W: size, H: size}
	p.focusedSlot = focusNone
	p.visual.tMs = 6000
	return p
}

// abilityFxCanvas maps a world point to canvas pixels in a test session.
func abilityFxCanvas(t *testing.T, p *replaySession, worldX, worldY float64) (float32, float32) {
	t.Helper()
	vp := newMapViewport(p.mapBounds)
	x, y := vp.worldToCanvas(p.mapAsset, p.rotation, worldX, worldY)
	if !finite(x) || !finite(y) {
		t.Fatalf("world (%v, %v) has no canvas position", worldX, worldY)
	}
	return float32(x), float32(y)
}

// abilityFxPaint renders the session's ability pass at a square size.
func abilityFxPaint(t *testing.T, p *replaySession, size int) *image.RGBA {
	t.Helper()
	return renderPaint(t, size, size, func(pt *ui.Painter, r ui.Rect) {
		drawAbilities(p, pt, newMapViewport(p.mapBounds))
	})
}

// abilityFxWallMask builds a vision mask whose solid band spans the raw-UV
// columns [from, to).
func abilityFxWallMask(from, to int) *wallMask {
	mask := &wallMask{size: wallMaskSize, solid: make([]uint8, wallMaskSize*wallMaskSize)}
	if from < 0 {
		from = 0
	}
	if to > wallMaskSize {
		to = wallMaskSize
	}
	for y := 0; y < wallMaskSize; y++ {
		for x := from; x < to; x++ {
			mask.solid[y*wallMaskSize+x] = 1
		}
	}
	return mask
}

// TestAbilityFlightTrailWindowsAndIdleFade checks renderer.ts's trail window
// (5 s, 12 s for a drone), its 40 cm length floor and its idle fade: full for a
// second, fading out at 2.2 s for everything but a drone.
func TestAbilityFlightTrailWindowsAndIdleFade(t *testing.T) {
	// A stationary projectile: the current pose is the last track's, so the
	// idle clock starts at the last sampled move.
	stationary := func(category string) *abilityVisual {
		return &abilityVisual{
			category: category, x: 0, y: -500, hasPos: true,
			spawnMs: 1000, spawnPos: [2]float64{0, -2000}, hasSpawnPos: true,
			tracks: []abilityTrack{{t: 2000, x: 0, y: -1500}, {t: 3000, x: 0, y: -500}},
		}
	}
	ab := stationary(replay.CategoryProjectile)
	points, alpha, ok := abilityFlightTrail(ab, 4000)
	if !ok {
		t.Fatal("the trail was not drawn 1 s after the last move")
	}
	// The spawn, both tracks and the current pose.
	if len(points) != 4 {
		t.Errorf("trail points = %d, want the spawn, two tracks and the pose", len(points))
	}
	if math.Abs(alpha-1) > 1e-9 {
		t.Errorf("trail alpha at idle 1 s = %v, want 1", alpha)
	}
	if _, alpha, ok = abilityFlightTrail(ab, 4200); !ok || math.Abs(alpha-(1-200.0/1200)) > 1e-9 {
		t.Errorf("trail at idle 1.2 s = (%v, %v), want the fade's %v", alpha, ok, 1-200.0/1200)
	}
	if _, _, ok = abilityFlightTrail(ab, 5300); ok {
		t.Error("the trail still draws after 2.2 s of idle")
	}

	// A drone ignores the idle fade but keeps its own 12 s window.
	drone := stationary(replay.CategoryDrone)
	if _, alpha, ok = abilityFlightTrail(drone, 5300); !ok || math.Abs(alpha-1) > 1e-9 {
		t.Errorf("drone trail at idle 2.3 s = (%v, %v), want it full", alpha, ok)
	}
	if points, _, ok = abilityFlightTrail(drone, 12000); !ok || len(points) != 4 {
		t.Errorf("drone trail at 11 s = (%d points, %v), want the spawn and tracks", len(points), ok)
	}
	if points, _, ok = abilityFlightTrail(drone, 13500); !ok || len(points) != 3 {
		t.Errorf("drone trail at 12.5 s = (%d points, %v), want the spawn dropped", len(points), ok)
	}
	// The non-drone window drops an old spawn and track when the projectile is
	// still moving (a stationary pose would also trip the idle fade).
	ab.y = 0
	if points, alpha, ok = abilityFlightTrail(ab, 7500); !ok || len(points) != 2 || alpha != 1 {
		t.Errorf("projectile trail at 7.5 s = (%d points, alpha %v, %v), want only the last track and pose",
			len(points), alpha, ok)
	}

	// A path shorter than 40 cm is not drawn at all.
	short := &abilityVisual{
		category: replay.CategoryProjectile, x: 0, y: -20, hasPos: true,
		spawnMs: 5000, spawnPos: [2]float64{0, 0}, hasSpawnPos: true,
		tracks: []abilityTrack{{t: 5500, x: 0, y: -10}},
	}
	if _, _, ok = abilityFlightTrail(short, 5600); ok {
		t.Error("a 30 cm trail was drawn, want the 40 cm floor to drop it")
	}
}

// TestBuildAbilityVisualsReadsRenderHints checks buildAbilityVisuals carries the
// bundle's meta hints into abilityVisual: the ability cone, the flight trail
// data, the residual flight path, the wave/rect styles and the window clipping.
func TestBuildAbilityVisualsReadsRenderHints(t *testing.T) {
	frame := testFrame(6000)
	slot, team := 0, teamDefender
	frame.ActiveAbilities = []replay.ActiveAbilityState{{
		Instance: replay.AbilityInstance{
			ID: "drone-1", Shape: replay.ShapePoint, Category: replay.CategoryDrone,
			Name: "Owl Drone", Color: "#1de9b6", Slot: &slot, Team: &team,
			SpawnMs: 1000, SpawnPos: []float64{100, 200}, SpawnYaw: floatPtr(45),
			Tracks: []replay.AbilityTrackPoint{
				{T: 1000, X: 10, Y: 20},
				{T: 9000, X: 30, Y: 40}, // after the frame
			},
			Meta: map[string]any{
				"visionRangeCm": 1500.0,
				"visionFovDeg":  72.0,
				"showTrail":     true,
				"steered":       true,
				"waveStyle":     "tidal",
				"rectStyle":     "hazard",
				"stopMs":        2500.0,
				"flightPath":    []any{[]any{10.0, 20.0}, []any{30.0, 40.0}},
				"flightEndMs":   4000.0,
			},
		},
		Pos: []float64{500, 600}, Yaw: floatPtr(90),
	}}
	v := buildFrameVisual(frame, nil)
	if len(v.abilities) != 1 {
		t.Fatalf("abilities = %d, want 1", len(v.abilities))
	}
	ab := v.abilities[0]
	if ab.visionRangeCm != 1500 || ab.visionFovDeg != 72 {
		t.Errorf("ability vision = %v cm / %v deg, want 1500/72", ab.visionRangeCm, ab.visionFovDeg)
	}
	if !ab.showTrail || !ab.steered {
		t.Errorf("showTrail/steered = %v/%v, want both set", ab.showTrail, ab.steered)
	}
	if ab.waveStyle != "tidal" || ab.rectStyle != "hazard" {
		t.Errorf("waveStyle/rectStyle = %q/%q, want tidal/hazard", ab.waveStyle, ab.rectStyle)
	}
	if !ab.hasStop || ab.stopMs != 2500 {
		t.Errorf("stop = (%v, %d), want (true, 2500)", ab.hasStop, ab.stopMs)
	}
	if !ab.hasPos || !ab.hasYaw || ab.yaw != 90 {
		t.Errorf("pose = (%v, %v) yaw %v, want a 90 degree pose", ab.hasPos, ab.hasYaw, ab.yaw)
	}
	if ab.ownerSlot != 0 {
		t.Errorf("owner slot = %d, want 0", ab.ownerSlot)
	}
	if !ab.hasSpawnPos || ab.spawnPos != [2]float64{100, 200} {
		t.Errorf("spawn = (%v, %v), want (100, 200)", ab.hasSpawnPos, ab.spawnPos)
	}
	// The track after the frame is clipped, and the one before it is kept.
	if len(ab.tracks) != 1 || ab.tracks[0].t != 1000 {
		t.Errorf("tracks = %+v, want only the frame's own sample", ab.tracks)
	}
	if !ab.hasFlight || len(ab.flightPath) != 2 || ab.flightEndMs != 4000 {
		t.Errorf("flight path = (%v, %+v, end %d), want two points ending at 4000",
			ab.hasFlight, ab.flightPath, ab.flightEndMs)
	}
}

// TestAbilityVisionConeWallOcclusion checks a point utility's cone is cast
// through the same wall mask the player cones use: the rays stop at the solid
// band, and 壁遮蔽 off lets them reach the full range.
func TestAbilityVisionConeWallOcclusion(t *testing.T) {
	p := abilityFxSession(400)
	p.wallMask = abilityFxWallMask(256, 300)
	// World y -625 puts the drone at raw u 0.45, pointed east (raw angle 0).
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapePoint, id: "drone", name: "Owl Drone",
		category: replay.CategoryDrone, team: teamDefender, color: "#1de9b6",
		x: 0, y: -625, hasPos: true, yaw: 90, hasYaw: true,
		visionRangeCm: 3000, visionFovDeg: 60,
	}}
	ab := &p.visual.abilities[0]
	points := p.abilityConePoints(0, ab)
	if len(points) != visionRayCount+1 {
		t.Fatalf("cone points = %d, want an origin and %d rays", len(points), visionRayCount)
	}
	for i := 1; i < len(points); i++ {
		// A ray's endpoint lands on the first mask pixel past the wall plane,
		// so it can overshoot u=0.5 by up to one 512-grid step.
		if points[i].u > 0.5+1.0/wallMaskSize {
			t.Errorf("ray %d reaches u=%v, past the wall at u=0.5", i, points[i].u)
		}
	}
	middle := points[1+visionRayCount/2]
	if math.Abs(middle.u-0.5) > 0.005 {
		t.Errorf("the middle ray stops at u=%v, want the wall at 0.5", middle.u)
	}

	// 壁遮蔽 off: the same fan sees no walls and reaches its range (3000 cm is
	// the 0.24 UV cap).
	p.display.ignoreWalls = true
	points = p.abilityConePoints(0, ab)
	middle = points[1+visionRayCount/2]
	if math.Abs(middle.u-0.69) > 0.01 {
		t.Errorf("with walls ignored the middle ray stops at u=%v, want 0.69", middle.u)
	}
}

// TestAbilityVisionConeDoorBlocker checks a closed door that blocks vision
// clamps the ability cone, and a door that does not block vision is ignored.
func TestAbilityVisionConeDoorBlocker(t *testing.T) {
	p := abilityFxSession(400)
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapePoint, id: "drone", name: "Owl Drone",
		category: replay.CategoryDrone, team: teamDefender, color: "#1de9b6",
		x: 0, y: -625, hasPos: true, yaw: 90, hasYaw: true,
		visionRangeCm: 3000, visionFovDeg: 60,
	}}
	// The door's jambs put it at raw u 0.48, across the cone's middle ray.
	p.visual.doors = []doorVisual{{
		x1: 2500, y1: -250, x2: -2500, y2: -250, id: "door", blocksVision: true,
	}}
	ab := &p.visual.abilities[0]
	points := p.abilityConePoints(0, ab)
	middle := points[1+visionRayCount/2]
	if math.Abs(middle.u-0.48) > 0.005 {
		t.Errorf("the cone stops at u=%v, want the closed door at 0.48", middle.u)
	}

	// A door that does not block vision does not stop the fan.
	p.visual.doors[0].blocksVision = false
	p.visual.abilityConesBuilt = false
	points = p.abilityConePoints(0, ab)
	middle = points[1+visionRayCount/2]
	if math.Abs(middle.u-0.69) > 0.01 {
		t.Errorf("a non-blocking door stopped the cone at u=%v, want the full range 0.69", middle.u)
	}
}

// TestAbilityVisionConePainted checks the cone painter fills the fan in front of
// the ability, leaves the area behind the wall empty, and draws no radius circle
// (a point utility has none).
func TestAbilityVisionConePainted(t *testing.T) {
	p := abilityFxSession(400)
	p.wallMask = abilityFxWallMask(256, 300)
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapePoint, id: "drone", name: "Owl Drone",
		category: replay.CategoryDrone, team: teamDefender, color: "#1de9b6",
		x: 0, y: -625, hasPos: true, yaw: 90, hasYaw: true,
		visionRangeCm: 3000, visionFovDeg: 90,
	}}
	img := abilityFxPaint(t, p, 400)
	ox, oy := abilityFxCanvas(t, p, 0, -625)
	// The wall sits at raw u 0.5: 17.6 px right of the origin in a 400 px
	// canvas (the map square is 352 px).
	inCone := image.Rect(int(ox)+6, int(oy)-8, int(ox)+14, int(oy)+8)
	if got := paintedPixelsIn(img, inCone); got == 0 {
		t.Errorf("the cone fan painted no pixels in front of the ability at %v", inCone)
	}
	behindWall := image.Rect(int(ox)+22, int(oy)-8, int(ox)+34, int(oy)+8)
	if got := paintedPixelsIn(img, behindWall); got != 0 {
		t.Errorf("the wall-clipped cone painted %d pixels behind the wall at %v", got, behindWall)
	}
	// 壁遮蔽 off paints the far side of the wall too.
	p.display.ignoreWalls = true
	img = abilityFxPaint(t, p, 400)
	if got := paintedPixelsIn(img, behindWall); got == 0 {
		t.Errorf("with walls ignored the cone painted nothing behind the wall at %v", behindWall)
	}
	// No radius circle: the area opposite the cone stays empty.
	behind := image.Rect(int(ox)-70, int(oy)-8, int(ox)-30, int(oy)+8)
	if got := paintedPixelsIn(img, behind); got != 0 {
		t.Errorf("the point utility painted %d circle pixels behind it at %v", got, behind)
	}
}

// TestProjectileFlightTrailAndArrow checks a projectile draws its dashed
// trajectory, the yaw arrowhead while it still moves, and the hideBadge dot:
// the pieces renderer.ts's projectile branch draws (MAP-15).
func TestProjectileFlightTrailAndArrow(t *testing.T) {
	p := abilityFxSession(400)
	newProjectile := func() *abilityVisual {
		return &abilityVisual{
			kind: abilityKindCircle, shape: replay.ShapePoint, id: "proj", name: "Rocket",
			category: replay.CategoryProjectile, team: teamAttacker, color: "#ff4655",
			x: 0, y: 0, hasPos: true, yaw: 90, hasYaw: true,
			spawnMs: 5500, spawnPos: [2]float64{0, -1500}, hasSpawnPos: true,
			tracks: []abilityTrack{{t: 5900, x: 0, y: -700}},
		}
	}
	p.visual.abilities = []abilityVisual{*newProjectile()}
	img := abilityFxPaint(t, p, 400)
	cx, cy := abilityFxCanvas(t, p, 0, 0)
	// The trail runs from the spawn (world y -1500) to the projectile.
	midX, midY := abilityFxCanvas(t, p, 0, -700)
	if got := paintedPixelsIn(img, imgAround(midX, midY, 5)); got == 0 {
		t.Errorf("the projectile trail painted no pixels at its track point (%v, %v)", midX, midY)
	}
	// The arrowhead's tip sits badgeR*0.82+6 px along the yaw: yaw 90 points
	// along +u, the canvas' x axis on this map.
	tip := image.Rect(int(cx)+12, int(cy)-3, int(cx)+17, int(cy)+4)
	if got := paintedPixelsIn(img, tip); got == 0 {
		t.Errorf("the projectile's arrowhead painted no pixels at its tip %v", tip)
	}

	// Once the last track is more than 100 ms old the arrowhead stops.
	p.visual.tMs = 6000
	p.visual.abilities[0].tracks[0].t = 5800
	stale := abilityFxPaint(t, p, 400)
	if frameDiff(img, stale) == 0 {
		t.Error("the stale projectile frame is identical, want the arrowhead gone")
	}
	if got := paintedPixelsIn(stale, tip); got != 0 {
		t.Errorf("a stale projectile still painted its arrowhead (%d pixels)", got)
	}

	// hideBadge draws the small dot instead of an icon badge.
	p.visual.tMs = 6000
	p.visual.abilities[0] = *newProjectile()
	p.visual.abilities[0].hideBadge = true
	dot := abilityFxPaint(t, p, 400)
	if got := countPixelsWhere(dot, imgAround(cx, cy, 6), func(r, g, b uint8) bool {
		return r > 150 && g < 110 && b < 110
	}); got == 0 {
		t.Error("a hideBadge projectile painted no dot in its own colour")
	}
}

// TestResidualFlightPathFade checks MAP-17: a finished projectile's meta.flight
// path draws after its end time, fades out after 2.4 s and a hover keeps it.
func TestResidualFlightPathFade(t *testing.T) {
	p := abilityFxSession(400)
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "dart", name: "Recon Dart",
		category: replay.CategoryRecon, team: teamAttacker, color: "#ff4655",
		x: 0, y: 0, hasPos: true, radiusCm: 300,
		flightPath: [][2]float64{{0, -1500}, {0, 0}}, hasFlight: true, flightEndMs: 5900,
	}}
	// Sample the path away from the ability's circle and badge.
	pathX, pathY := abilityFxCanvas(t, p, 0, -1100)
	sample := imgAround(pathX, pathY, 4)
	img := abilityFxPaint(t, p, 400)
	if got := paintedPixelsIn(img, sample); got == 0 {
		t.Errorf("the residual flight path painted no pixels at %v", sample)
	}

	// Three seconds after the flight end it has faded out.
	p.visual.abilities[0].flightEndMs = 3000
	img = abilityFxPaint(t, p, 400)
	if got := paintedPixelsIn(img, sample); got != 0 {
		t.Errorf("the residual path painted %d pixels 3 s after the flight ended", got)
	}

	// Hovering keeps it visible and brightens it.
	p.hoverAbilityID = "dart"
	if got := paintedPixelsIn(abilityFxPaint(t, p, 400), sample); got == 0 {
		t.Error("a hovered projectile did not keep its residual flight path")
	}
}

// TestPointUtilityArrowAndBlend checks a point utility draws its yaw arrowhead
// (MAP-16) and a flight trail, and that its cone disappears with 視界表示 off.
func TestPointUtilityArrowAndBlend(t *testing.T) {
	p := abilityFxSession(480)
	newDrone := func() *abilityVisual {
		return &abilityVisual{
			kind: abilityKindCircle, shape: replay.ShapePoint, id: "drone", name: "Owl Drone",
			category: replay.CategoryDrone, team: teamDefender, color: "#1de9b6",
			x: 0, y: 0, hasPos: true, yaw: 0, hasYaw: true,
			spawnMs: 4000, spawnPos: [2]float64{0, -1200}, hasSpawnPos: true,
			tracks: []abilityTrack{{t: 5000, x: 0, y: -600}, {t: 5500, x: 0, y: -300}},
			// 600 cm of cone, small enough to fit the canvas.
			visionRangeCm: 600, visionFovDeg: 90,
		}
	}
	p.visual.abilities = []abilityVisual{*newDrone()}
	img := abilityFxPaint(t, p, 480)
	cx, cy := abilityFxCanvas(t, p, 0, 0)
	// The trail runs from the spawn to the drone's pose.
	trackX, trackY := abilityFxCanvas(t, p, 0, -600)
	if got := paintedPixelsIn(img, imgAround(trackX, trackY, 4)); got == 0 {
		t.Errorf("the drone trail painted no pixels at %v", imgAround(trackX, trackY, 4))
	}
	// yaw 0 points up the canvas; the arrowhead's tip is beyond the badge.
	tip := image.Rect(int(cx)-3, int(cy)-17, int(cx)+4, int(cy)-11)
	if got := paintedPixelsIn(img, tip); got == 0 {
		t.Errorf("the drone's arrowhead painted no pixels at its tip %v", tip)
	}
	// The vision cone reaches up and to the right of the drone, outside both
	// the badge disc and the arrowhead's triangle.
	conePoint := image.Rect(int(cx)+6, int(cy)-16, int(cx)+11, int(cy)-12)
	if got := paintedPixelsIn(img, conePoint); got == 0 {
		t.Error("the point utility's vision cone painted nothing in front of it")
	}

	// 視界表示 off removes the cone but keeps the badge and trail.
	p.display.hideVision = true
	noVision := abilityFxPaint(t, p, 480)
	if frameDiff(img, noVision) == 0 {
		t.Error("hiding 視界表示 did not change the point utility's cone")
	}
}
