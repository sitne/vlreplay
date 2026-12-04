package nativeui

// Tests for the LOS-occluded ability fields (MAP-13): the port of
// computeRadialLosUv in src/lib/visibility.ts, the per-frame lazy build and the
// painter that draws the wall-clipped polygon instead of the plain circle —
// with the 壁遮蔽 setting off the same field draws its unclipped fan.

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
)

// nearWallMask is a 100×100 mask with a wall block just right of the map's
// centre: a fan from (0.5, 0.5) hits it two pixels along +U, so its east ray is
// clipped while the other directions reach the full range.
func nearWallMask() *wallMask {
	const size = 100
	m := &wallMask{size: size, solid: make([]uint8, size*size)}
	for y := 40; y < 60; y++ {
		for x := 52; x < 56; x++ {
			m.solid[y*size+x] = 1
		}
	}
	return m
}

// losTestSession builds a session over the synthetic map with one LOS field
// ability at the map's centre: a 400 cm recon circle at world (0, 0).
func losTestSession() *replaySession {
	p := hoverTestSession(360, 360)
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-los",
		name: "Recon Bolt", category: replay.CategoryRecon, team: teamDefender,
		color: "#38bdf8", x: 0, y: 0, radiusCm: 400, losOccluded: true,
		iconKey: "icon:missing",
	}}
	return p
}

// fanDistances returns the distance of every fan point from the origin.
func fanDistances(points []mapUV, origin mapUV) []float64 {
	out := make([]float64, 0, len(points))
	for _, point := range points {
		out = append(out, math.Hypot(point.u-origin.u, point.v-origin.v))
	}
	return out
}

// TestRadialLosUVClippedByMask checks the fan is a 64-point closed shape whose
// east ray stops at the mask's wall block while its west ray keeps the range.
func TestRadialLosUVClippedByMask(t *testing.T) {
	origin := mapUV{u: 0.5, v: 0.5}
	const rangeUv = 400 * 8e-5 // 400 cm on testMapAsset
	pts := computeRadialLosUV(origin.u, origin.v, rangeUv, nearWallMask(), nil, losRayCount)
	if len(pts) != losRayCount {
		t.Fatalf("fan points = %d, want %d", len(pts), losRayCount)
	}
	for i, point := range pts {
		if !finite(point.u) || !finite(point.v) {
			t.Fatalf("point %d = %+v is not finite", i, point)
		}
	}
	distances := fanDistances(pts, origin)
	// The block starts two mask pixels along +U: the ray stops near 0.02 UV.
	if got := distances[0]; got > 0.024 {
		t.Errorf("east ray = %v, want it clipped at the wall near 0.02", got)
	}
	// The opposite ray is unobstructed and reaches the full range.
	if got := distances[losRayCount/2]; math.Abs(got-rangeUv) > 1e-9 {
		t.Errorf("west ray = %v, want the full range %v", got, rangeUv)
	}
	// Some rays must be clipped, or the mask did nothing.
	clipped := 0
	for _, dist := range distances {
		if dist < rangeUv-1e-9 {
			clipped++
		}
	}
	if clipped == 0 {
		t.Error("no ray was clipped by the wall mask")
	}
}

// TestRadialLosUVWithoutMaskIsCircle checks a mask-less fan is a regular 64-gon
// at the full range, as the 壁遮蔽-off branch draws it.
func TestRadialLosUVWithoutMaskIsCircle(t *testing.T) {
	origin := mapUV{u: 0.4, v: 0.6}
	const rangeUv = 0.032
	pts := computeRadialLosUV(origin.u, origin.v, rangeUv, nil, nil, losRayCount)
	if len(pts) != losRayCount {
		t.Fatalf("fan points = %d, want %d", len(pts), losRayCount)
	}
	for i, dist := range fanDistances(pts, origin) {
		if math.Abs(dist-rangeUv) > 1e-9 {
			t.Errorf("ray %d = %v, want the full range %v", i, dist, rangeUv)
		}
	}
}

// TestRadialLosUVDoorsBlock checks a vision-blocking door segment clamps the fan
// exactly as a wall does, as renderer.ts's closedDoorSegments do.
func TestRadialLosUVDoorsBlock(t *testing.T) {
	origin := mapUV{u: 0.5, v: 0.5}
	blocker := uvSegment{u1: 0.52, v1: 0.3, u2: 0.52, v2: 0.7}
	pts := computeRadialLosUV(origin.u, origin.v, 0.032, nil, []uvSegment{blocker}, losRayCount)
	if got := math.Hypot(pts[0].u-origin.u, pts[0].v-origin.v); got > 0.021 {
		t.Errorf("east ray past a closed door = %v, want it clamped at 0.02", got)
	}
	// Without the blocker the same ray reaches its range.
	open := computeRadialLosUV(origin.u, origin.v, 0.032, nil, nil, losRayCount)
	if got := math.Hypot(open[0].u-origin.u, open[0].v-origin.v); got < 0.031 {
		t.Errorf("east ray without the door = %v, want the full range", got)
	}
}

// TestRadialLosUVGuards checks broken data never produces a polygon of NaNs, and
// that the ray count has the TS floor of 8.
func TestRadialLosUVGuards(t *testing.T) {
	for _, tc := range []struct {
		name    string
		u, v    float64
		rangeUv float64
	}{
		{"nan origin", math.NaN(), 0.5, 0.03},
		{"inf origin v", 0.5, math.Inf(1), 0.03},
		{"nan range", 0.5, 0.5, math.NaN()},
		{"zero range", 0.5, 0.5, 0},
		{"negative range", 0.5, 0.5, -0.03},
	} {
		if pts := computeRadialLosUV(tc.u, tc.v, tc.rangeUv, nil, nil, losRayCount); pts != nil {
			t.Errorf("%s: points = %v, want nil", tc.name, pts)
		}
	}
	if pts := computeRadialLosUV(0.5, 0.5, 0.03, nil, nil, 2); len(pts) != losMinRayCount {
		t.Errorf("ray count 2 gave %d points, want the %d floor", len(pts), losMinRayCount)
	}
}

// TestLOSFieldActive checks the WebView's `losOccluded && radiusCm >= 400` gate.
func TestLOSFieldActive(t *testing.T) {
	base := abilityVisual{losOccluded: true, radiusCm: losMinRadiusCm}
	if !losFieldActive(&base) {
		t.Error("a 400 cm losOccluded ability is not an active LOS field")
	}
	base.radiusCm = losMinRadiusCm - 1
	if losFieldActive(&base) {
		t.Error("a 399 cm ability is an active LOS field")
	}
	base.radiusCm = 4000
	base.losOccluded = false
	if losFieldActive(&base) {
		t.Error("an ability without losOccluded is an active LOS field")
	}
	if losFieldActive(nil) {
		t.Error("nil is an active LOS field")
	}
}

// TestEnsureLOSFieldsClipsWithMask checks the prepared frame's LOS polygon is
// built from the mask and the closed doors, and that a non-LOS ability gets no
// polygon.
func TestEnsureLOSFieldsClipsWithMask(t *testing.T) {
	p := losTestSession()
	p.wallMask = nearWallMask()
	p.visual.doors = []doorVisual{{
		x1: 0, y1: 0, x2: 0, y2: 3000, blocksVision: true,
	}}
	p.visual.abilities = append(p.visual.abilities, abilityVisual{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-smoke",
		category: replay.CategorySmoke, color: "#38bdf8", radiusCm: 400,
	})
	if got := p.losFieldPoints(1, &p.visual.abilities[1]); got != nil {
		t.Errorf("a non-LOS ability got a LOS polygon: %v", got)
	}
	pts := p.losFieldPoints(0, &p.visual.abilities[0])
	if len(pts) != losRayCount {
		t.Fatalf("LOS polygon points = %d, want %d", len(pts), losRayCount)
	}
	origin := worldToRawUV(0, 0, p.mapAsset)
	raw := computeRadialLosUV(origin.u, origin.v, cmToUvRadius(400, p.mapAsset), nil, nil, losRayCount)
	dist := fanDistances(pts, origin)
	rawDist := fanDistances(raw, origin)
	clipped := 0
	for i := range dist {
		if dist[i] < rawDist[i]-1e-9 {
			clipped++
		}
	}
	if clipped == 0 {
		t.Error("the prepared LOS polygon is not clipped by the mask or the door")
	}
	for i := range pts {
		if !finite(pts[i].u) || !finite(pts[i].v) {
			t.Fatalf("prepared LOS point %d = %+v is not finite", i, pts[i])
		}
	}
	// The build is cached for the frame: clearing the mask pointer rebuilds, but
	// a second call at the same mask does not.
	if again := p.losFieldPoints(0, &p.visual.abilities[0]); len(again) != len(pts) {
		t.Errorf("second lookup returned %d points, want the cached %d", len(again), len(pts))
	}
}

// TestEnsureLOSFieldsIgnoringWalls checks 壁遮蔽 off gives the LOS field its
// unclipped fan, as renderer.ts passes a null mask when wallOcclusion is off.
func TestEnsureLOSFieldsIgnoringWalls(t *testing.T) {
	p := losTestSession()
	p.wallMask = nearWallMask()
	p.display.ignoreWalls = true
	pts := p.losFieldPoints(0, &p.visual.abilities[0])
	if len(pts) != losRayCount {
		t.Fatalf("LOS polygon points = %d, want %d", len(pts), losRayCount)
	}
	origin := worldToRawUV(0, 0, p.mapAsset)
	rangeUv := cmToUvRadius(400, p.mapAsset)
	for i, dist := range fanDistances(pts, origin) {
		if math.Abs(dist-rangeUv) > 1e-9 {
			t.Errorf("ray %d = %v, want the unclipped range %v", i, dist, rangeUv)
		}
	}
}

// TestLOSFieldPixelsDifferFromCircle checks the painter draws the LOS field's
// clipped polygon rather than the plain circle: the painted frame changes when
// the mask appears, and 壁遮蔽 off paints the raw fan back.
func TestLOSFieldPixelsDifferFromCircle(t *testing.T) {
	p := losTestSession()
	vp := newMapViewport(p.mapBounds)
	paint := func(pt *ui.Painter, r ui.Rect) { drawAbilities(p, pt, vp) }

	raw := renderPaint(t, 360, 360, paint)
	if paintedPixels(raw) == 0 {
		t.Fatal("the LOS field painted nothing")
	}
	p.wallMask = nearWallMask()
	p.visual.losBuilt = false
	clipped := renderPaint(t, 360, 360, paint)
	if diff := frameDiff(raw, clipped); diff <= 0 {
		t.Error("the wall mask did not change the painted LOS field")
	}
	p.display.ignoreWalls = true
	p.visual.losBuilt = false
	unclipped := renderPaint(t, 360, 360, paint)
	if diff := frameDiff(raw, unclipped); diff != 0 {
		t.Errorf("壁遮蔽 off did not paint the raw fan: %d pixels differ", diff)
	}
	// The ability layer's toggle still hides the whole field.
	p.display.hideAbilities = true
	if got := paintedPixels(renderPaint(t, 360, 360, paint)); got != 0 {
		t.Errorf("hiding the ability layer left %d LOS field pixels", got)
	}
}

// TestLOSFieldOnRealMapMask builds a LOS field against a real map's wall mask and
// checks it really is clipped there: a floor pixel with a wall a few mask pixels
// to its east must produce a shorter east ray than the full range.
func TestLOSFieldOnRealMapMask(t *testing.T) {
	a := New(testPaths(t))
	lotus := a.resolveMap("/Game/Maps/Jam/Jam", "Lotus")
	if lotus == nil || lotus.DisplayIconPath == nil {
		t.Skip("the local asset cache has no Lotus minimap")
	}
	mask := a.wallMaskFor(lotus)
	if mask == nil {
		t.Skip("the Lotus minimap has no wall mask")
	}
	// A floor pixel with a wall within four pixels straight to its right, and
	// open floor to its left: the fan's east ray hits, its west ray does not.
	size := mask.size
	px, py := -1, -1
	for y := 6; y < size-6 && px < 0; y++ {
		for x := 6; x < size-12; x++ {
			if mask.solid[y*size+x] == 1 {
				continue
			}
			if mask.solid[y*size+x+4] == 0 || mask.solid[y*size+x-6] == 1 {
				continue
			}
			px, py = x, y
			break
		}
	}
	if px < 0 {
		t.Skip("no floor pixel with a nearby wall in the Lotus mask")
	}
	raw := mapUV{u: (float64(px) + 0.5) / float64(size), v: (float64(py) + 0.5) / float64(size)}
	world, ok := rawUVToWorld(raw, lotus)
	if !ok {
		t.Fatalf("raw UV %+v has no world position", raw)
	}
	p := hoverTestSession(400, 400)
	p.mapAsset = lotus
	p.wallMask = mask
	p.rotation = 0
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-real-los",
		name: "Recon Bolt", category: replay.CategoryRecon, color: "#38bdf8",
		x: world[0], y: world[1], radiusCm: 400, losOccluded: true,
	}}
	pts := p.losFieldPoints(0, &p.visual.abilities[0])
	if len(pts) != losRayCount {
		t.Fatalf("real-map LOS polygon points = %d, want %d", len(pts), losRayCount)
	}
	origin := worldToRawUV(world[0], world[1], lotus)
	rangeUv := cmToUvRadius(400, lotus)
	distances := fanDistances(pts, origin)
	minDist, maxDist := math.Inf(1), 0.0
	for i, dist := range distances {
		if !finite(dist) || dist <= 0 {
			t.Fatalf("ray %d = %v, want a positive finite distance", i, dist)
		}
		minDist = math.Min(minDist, dist)
		maxDist = math.Max(maxDist, dist)
	}
	if !(minDist < rangeUv*0.9) {
		t.Errorf("closest real-map ray = %v, want a wall-clipped ray below %v", minDist, rangeUv*0.9)
	}
	if !(maxDist > rangeUv*0.95) {
		t.Errorf("longest real-map ray = %v, want an open ray near %v", maxDist, rangeUv)
	}

	// The painter draws it on the real map without a NaN.
	vp := newMapViewport(p.mapBounds)
	img := renderPaint(t, 400, 400, func(pt *ui.Painter, r ui.Rect) {
		drawAbilities(p, pt, vp)
	})
	if paintedPixels(img) == 0 {
		t.Error("the real-map LOS field painted no pixels")
	}
}

// TestLOSFieldOnRealReplayIfPresent checks a real replay whose bundle declares a
// LOS field prepares and paints it; the local library may have none, so it
// skips rather than failing.
func TestLOSFieldOnRealReplayIfPresent(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	var found *replay.AbilityInstance
	for i := range p.bundle.Abilities {
		inst := &p.bundle.Abilities[i]
		if inst.LOSOccluded && inst.RadiusCm >= losMinRadiusCm && inst.CloseMs != nil {
			found = inst
			break
		}
	}
	if found == nil {
		t.Skip("the local library has no LOS-occluded ability")
	}
	p.prepare(float64(found.SpawnMs) + 100)
	if p.visual == nil {
		t.Fatal("no visual at the LOS ability's spawn")
	}
	for i := range p.visual.abilities {
		ab := &p.visual.abilities[i]
		if ab.id != found.ID {
			continue
		}
		if !losFieldActive(ab) {
			t.Fatalf("the replay's LOS ability is not active: %+v", ab)
		}
		pts := p.losFieldPoints(i, ab)
		if len(pts) < 3 {
			t.Fatalf("the replay's LOS field has %d points", len(pts))
		}
		for j := range pts {
			if !finite(pts[j].u) || !finite(pts[j].v) {
				t.Fatalf("replay LOS point %d = %+v is not finite", j, pts[j])
			}
		}
		return
	}
	t.Skipf("the replay's LOS ability %q is not active at its spawn", found.ID)
}

// TestLOSFieldHoverStillWorks checks hovering the LOS field's position still
// resolves the ability (and its tooltip), so the clipped polygon did not break
// the hover target.
func TestLOSFieldHoverStillWorks(t *testing.T) {
	p := losTestSession()
	p.wallMask = nearWallMask()
	cx, cy := hoverWorldCanvas(t, p, 0, 0)
	target := hoverAtCanvas(p, float64(cx), float64(cy))
	if target.kind != hoverAbility {
		t.Fatalf("hover over the LOS field = %+v, want the ability", target)
	}
	if target.abilityID != "ab-los" {
		t.Errorf("hovered ability = %q, want ab-los", target.abilityID)
	}
	// The polygon exists for the same frame the hover resolved.
	if got := p.losFieldPoints(0, &p.visual.abilities[0]); len(got) != losRayCount {
		t.Errorf("LOS polygon points = %d, want %d", len(got), losRayCount)
	}
}
