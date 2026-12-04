package nativeui

// Tests for the vision wall mask and the cone ray caster (vision.go), the port of
// src/lib/visibility.ts: the mask built from a minimap's alpha cutout, the ray
// walk through a synthetic mask and its blocker segments, the mask cache, and
// the cone fan's shape, direction and rotation.

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

// syntheticWallMask is a 100x100 mask with one wall block, for the ray tests:
// columns 60-69, rows 35-64 are solid, everything else floor.
func syntheticWallMask() *wallMask {
	const size = 100
	m := &wallMask{size: size, solid: make([]uint8, size*size)}
	for y := 35; y < 65; y++ {
		for x := 60; x < 70; x++ {
			m.solid[y*size+x] = 1
		}
	}
	return m
}

// maskSolidCounts returns how many pixels of a mask are walls and floor.
func maskSolidCounts(m *wallMask) (solid, floor int) {
	for _, s := range m.solid {
		if s == 1 {
			solid++
		} else {
			floor++
		}
	}
	return solid, floor
}

// TestBuildWallMaskAlphaCutout builds the mask from a synthetic minimap: a
// transparent border is void (walls) and the opaque centre is floor, as the
// TS `alpha < 85` rule.
func TestBuildWallMaskAlphaCutout(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, wallMaskSize, wallMaskSize))
	for y := 64; y < wallMaskSize-64; y++ {
		for x := 64; x < wallMaskSize-64; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 0x40, G: 0x80, B: 0xc0, A: 0xff})
		}
	}
	mask := buildWallMask(img)
	if mask == nil {
		t.Fatal("buildWallMask returned nil for an image with an alpha cutout")
	}
	if mask.size != wallMaskSize || len(mask.solid) != wallMaskSize*wallMaskSize {
		t.Fatalf("mask = %dx%d, want %dx%d", mask.size, len(mask.solid), wallMaskSize, wallMaskSize)
	}
	if got := mask.solid[0]; got != 1 {
		t.Errorf("the transparent corner is solid = %d, want 1", got)
	}
	if got := mask.solid[wallMaskSize*wallMaskSize/2+wallMaskSize/2]; got != 0 {
		t.Errorf("the opaque centre is solid = %d, want 0", got)
	}
	solid, floor := maskSolidCounts(mask)
	if solid <= wallMaskSize/2 || floor == 0 {
		t.Errorf("mask counts = %d walls / %d floor, want both parts", solid, floor)
	}
}

// TestBuildWallMaskScales checks a small image is scaled to the 512 square
// before its alpha is read.
func TestBuildWallMaskScales(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 8; y < 56; y++ {
		for x := 8; x < 56; x++ {
			img.SetRGBA(x, y, color.RGBA{A: 0xff})
		}
	}
	mask := buildWallMask(img)
	if mask == nil {
		t.Fatal("buildWallMask returned nil for a transparent-bordered image")
	}
	centre := wallMaskSize*wallMaskSize/2 + wallMaskSize/2
	if mask.solid[centre] != 0 {
		t.Error("the scaled image's opaque centre is solid")
	}
	if mask.solid[4] != 1 {
		t.Error("the scaled image's transparent corner is floor")
	}
}

// TestBuildWallMaskOpaqueIsNil checks an image with no alpha cutout disables the
// mask, as buildWallMask returning null does in the WebView.
func TestBuildWallMaskOpaqueIsNil(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i+0] = 0x20
		img.Pix[i+1] = 0x30
		img.Pix[i+2] = 0x40
		img.Pix[i+3] = 0xff
	}
	if mask := buildWallMask(img); mask != nil {
		t.Fatalf("buildWallMask(fully opaque) = %+v, want nil", mask)
	}
	if mask := buildWallMask(nil); mask != nil {
		t.Fatalf("buildWallMask(nil) = %+v, want nil", mask)
	}
}

// TestWallMaskRealMap loads a real map asset through the app and checks the mask
// is built and has both walls and floor, and that the App caches it by map URL.
func TestWallMaskRealMap(t *testing.T) {
	a := New(testPaths(t))
	lotus := a.resolveMap("/Game/Maps/Jam/Jam", "Lotus")
	if lotus == nil || lotus.DisplayIconPath == nil {
		t.Skip("the local asset cache has no Lotus minimap")
	}
	mask := a.wallMaskFor(lotus)
	if mask == nil {
		t.Fatal("wallMaskFor(Lotus) = nil, want a mask from the real minimap art")
	}
	solid, floor := maskSolidCounts(mask)
	if solid == 0 || floor == 0 {
		t.Errorf("Lotus mask = %d walls / %d floor, want both", solid, floor)
	}
	if again := a.wallMaskFor(lotus); again != mask {
		t.Error("wallMaskFor decoded the same map twice instead of caching it")
	}
}

// TestWallMaskWebPArt decodes a v2t WebP minimap (the format the v2t asset cache
// stores) and builds its mask through the shared stdlib decode path.
func TestWallMaskWebPArt(t *testing.T) {
	paths := testPaths(t)
	if paths.V2TAssetsDir == "" {
		t.Skip("no v2t asset directory")
	}
	path := filepath.Join(paths.V2TAssetsDir, "maps", "lotus.webp")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("no v2t Lotus WebP art: %v", err)
	}
	img, err := decodeImage(raw)
	if err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	if img.Bounds().Dx() == 0 || img.Bounds().Dy() == 0 {
		t.Fatal("decoded the WebP art to an empty image")
	}
	mask := buildWallMask(img)
	if mask == nil {
		t.Fatal("buildWallMask(v2t Lotus WebP) = nil, want a mask")
	}
	solid, floor := maskSolidCounts(mask)
	if solid == 0 || floor == 0 {
		t.Errorf("v2t Lotus mask = %d walls / %d floor, want both", solid, floor)
	}
}

// TestCastRayToWallHitsWall checks a ray towards the synthetic wall block stops
// at it, well inside the cone's range.
func TestCastRayToWallHitsWall(t *testing.T) {
	hit := castRayToWall(0.5, 0.5, 0, visionRangeUV, syntheticWallMask(), nil)
	if math.Abs(hit.v-0.5) > 1e-9 {
		t.Errorf("hit.v = %v, want 0.5 (an angle-0 ray)", hit.v)
	}
	dist := math.Hypot(hit.u-0.5, hit.v-0.5)
	if dist >= visionRangeUV {
		t.Errorf("hit distance = %v, want inside the %v range", dist, visionRangeUV)
	}
	// The block starts at column 60 of 100: u = 0.6, one pixel step past the
	// origin, so the hit lands in [0.59, 0.61].
	if hit.u < 0.58 || hit.u > 0.62 {
		t.Errorf("hit.u = %v, want the wall edge near 0.6", hit.u)
	}
}

// TestCastRayToWallWithoutMask checks a ray with no mask reaches its full range.
func TestCastRayToWallWithoutMask(t *testing.T) {
	hit := castRayToWall(0.5, 0.5, 0, visionRangeUV, nil, nil)
	if math.Abs(hit.u-(0.5+visionRangeUV)) > 1e-9 || math.Abs(hit.v-0.5) > 1e-9 {
		t.Errorf("hit = %+v, want (0.675, 0.5)", hit)
	}
	// A mask-less ray also reaches the range diagonally.
	hit = castRayToWall(0.5, 0.5, math.Pi/4, visionRangeUV, nil, nil)
	dist := math.Hypot(hit.u-0.5, hit.v-0.5)
	if math.Abs(dist-visionRangeUV) > 1e-9 {
		t.Errorf("diagonal hit distance = %v, want %v", dist, visionRangeUV)
	}
}

// TestCastRayToWallBlockers checks a blocker segment clamps a ray before its
// range, as a closed door does.
func TestCastRayToWallBlockers(t *testing.T) {
	blocker := uvSegment{u1: 0.55, v1: 0.3, u2: 0.55, v2: 0.7}
	hit := castRayToWall(0.5, 0.5, 0, visionRangeUV, nil, []uvSegment{blocker})
	if math.Abs(hit.u-0.55) > 1e-9 {
		t.Errorf("hit.u = %v, want the door at 0.55", hit.u)
	}
	// A segment behind the ray, or parallel to it, does not block.
	behind := uvSegment{u1: 0.4, v1: 0.3, u2: 0.4, v2: 0.7}
	if got := castRayToWall(0.5, 0.5, 0, visionRangeUV, nil, []uvSegment{behind}); got.u <= 0.5+visionRangeUV-1e-9 {
		t.Errorf("a segment behind the origin clamped the ray to %+v", got)
	}
	parallel := uvSegment{u1: 0.5, v1: 0.5, u2: 0.7, v2: 0.5}
	if got := castRayToWall(0.5, 0.5, 0, visionRangeUV, nil, []uvSegment{parallel}); got.u < 0.5+visionRangeUV-1e-9 {
		t.Errorf("a segment along the ray clamped it to %+v", got)
	}
}

// TestVisionConePoints checks the fan's shape: origin first, 34 rays after it,
// and every point inside the UV square for a centre origin.
func TestVisionConePoints(t *testing.T) {
	origin := mapUV{u: 0.5, v: 0.5}
	pts := computeVisionConeUV(origin, -math.Pi/2, 0, nil, visionRangeUV, visionFOVRad, nil)
	if len(pts) != visionRayCount+1 {
		t.Fatalf("cone points = %d, want %d", len(pts), visionRayCount+1)
	}
	if pts[0] != origin {
		t.Errorf("the first point = %+v, want the origin %+v", pts[0], origin)
	}
	for i, p := range pts {
		if p.u < 0 || p.u > 1 || p.v < 0 || p.v > 1 {
			t.Errorf("point %d = %+v is outside the UV square", i, p)
		}
	}
}

// TestVisionConeDirection checks a cone points where its yaw says: on a map
// whose raw V axis runs against world X, yaw 0 faces raw -V, and yaw 90 faces
// raw +U.
func TestVisionConeDirection(t *testing.T) {
	m := &assets.MapAsset{XMultiplier: 1, YMultiplier: -1, XScalarToAdd: 0, YScalarToAdd: 1}
	middleRay := func(pts []mapUV) mapUV { return pts[1+visionRayCount/2] }

	origin := mapUV{u: 0.5, v: 0.5}
	up := computeVisionConeRawUV(origin.u, origin.v, yawDegToRawUVAngle(m, 0),
		visionFOVRad, visionRangeUV, nil, visionRayCount, nil)
	mid := middleRay(up)
	if !(mid.v < origin.v) {
		t.Errorf("yaw 0's centre ray = %+v, want v below the origin's %v", mid, origin.v)
	}
	if math.Abs(mid.u-origin.u) > 0.02 {
		t.Errorf("yaw 0's centre ray drifted in u to %v", mid.u)
	}

	right := computeVisionConeRawUV(origin.u, origin.v, yawDegToRawUVAngle(m, 90),
		visionFOVRad, visionRangeUV, nil, visionRayCount, nil)
	mid = middleRay(right)
	if !(mid.u > origin.u) {
		t.Errorf("yaw 90's centre ray = %+v, want u above the origin's %v", mid, origin.u)
	}
	if math.Abs(mid.v-origin.v) > 0.02 {
		t.Errorf("yaw 90's centre ray drifted in v to %v", mid.v)
	}
}

// TestVisionConeRotation checks computeVisionConeUV is exactly the raw fan
// rotated by rotateUv, for all four quarter turns.
func TestVisionConeRotation(t *testing.T) {
	origin := mapUV{u: 0.43, v: 0.61}
	raw := computeVisionConeRawUV(origin.u, origin.v, 0.7, visionFOVRad, visionRangeUV,
		syntheticWallMask(), visionRayCount, nil)
	for _, rot := range []int{0, 90, 180, 270} {
		got := computeVisionConeUV(origin, 0.7, rot, syntheticWallMask(),
			visionRangeUV, visionFOVRad, nil)
		if len(got) != len(raw) {
			t.Fatalf("rotation %d: %d points, want %d", rot, len(got), len(raw))
		}
		for i := range raw {
			want := rotateUV(raw[i], rot)
			if math.Abs(got[i].u-want.u) > 1e-12 || math.Abs(got[i].v-want.v) > 1e-12 {
				t.Errorf("rotation %d point %d = %+v, want %+v", rot, i, got[i], want)
			}
		}
	}
}

// TestYawDegToRawUVAngle checks the yaw-to-raw-UV angle matches the TS formula
// on a real map's multipliers.
func TestYawDegToRawUVAngle(t *testing.T) {
	m := lotusMap()
	for _, yaw := range []float64{0, 37.5, 90, 180, 271.25} {
		rad := yaw * math.Pi / 180
		want := math.Atan2(math.Cos(rad)*m.YMultiplier, math.Sin(rad)*m.XMultiplier)
		if got := yawDegToRawUVAngle(m, yaw); math.Abs(got-want) > 1e-12 {
			t.Errorf("yawDegToRawUVAngle(%v) = %v, want %v", yaw, got, want)
		}
	}
	if got := yawDegToRawUVAngle(nil, 90); got != 0 {
		t.Errorf("yawDegToRawUVAngle(nil) = %v, want 0", got)
	}
}

// TestClosedDoorSegments checks only the vision-blocking doors with finite jambs
// become raw-UV blocker segments.
func TestClosedDoorSegments(t *testing.T) {
	m := &assets.MapAsset{XMultiplier: 1, YMultiplier: -1, XScalarToAdd: 0, YScalarToAdd: 1}
	doors := []replay.LiveDoorState{
		{P1: []float64{0.2, 0.2}, P2: []float64{0.2, 0.8}, BlocksVision: true},
		{P1: []float64{0.5, 0.5}, P2: []float64{0.6, 0.6}, BlocksVision: false},
		{P1: []float64{math.NaN(), 0}, P2: []float64{0.9, 0.9}, BlocksVision: true},
		{P1: []float64{0.1}, P2: []float64{0.2, 0.3}, BlocksVision: true},
	}
	segs := closedDoorSegments(doors, m)
	if len(segs) != 1 {
		t.Fatalf("blocker segments = %v, want only the closed door", segs)
	}
	// world (x, y) -> raw (u = y, v = 1 - x) on this map.
	if math.Abs(segs[0].u1-0.2) > 1e-12 || math.Abs(segs[0].v1-0.8) > 1e-12 {
		t.Errorf("segment start = (%v, %v), want (0.2, 0.8)", segs[0].u1, segs[0].v1)
	}
	if math.Abs(segs[0].u2-0.8) > 1e-12 || math.Abs(segs[0].v2-0.8) > 1e-12 {
		t.Errorf("segment end = (%v, %v), want (0.8, 0.8)", segs[0].u2, segs[0].v2)
	}
	if got := closedDoorSegments(nil, m); got != nil {
		t.Errorf("closedDoorSegments(nil) = %v, want nil", got)
	}
}

// TestVisionConeDoorsBlock checks a closed door clamps the cone before its full
// range, as the WebView's closedDoorSegments do.
func TestVisionConeDoorsBlock(t *testing.T) {
	blocker := uvSegment{u1: 0.55, v1: 0.3, u2: 0.55, v2: 0.7}
	blocked := computeVisionConeRawUV(0.5, 0.5, 0, visionFOVRad, visionRangeUV,
		nil, visionRayCount, []uvSegment{blocker})
	open := computeVisionConeRawUV(0.5, 0.5, 0, visionFOVRad, visionRangeUV,
		nil, visionRayCount, nil)
	blockedMid := blocked[1+visionRayCount/2]
	openMid := open[1+visionRayCount/2]
	blockedDist := math.Hypot(blockedMid.u-0.5, blockedMid.v-0.5)
	openDist := math.Hypot(openMid.u-0.5, openMid.v-0.5)
	if !(blockedDist < openDist) {
		t.Errorf("door-blocked middle ray = %v, want shorter than the open cone's %v",
			blockedDist, openDist)
	}
	if blockedDist > 0.06 {
		t.Errorf("door-blocked middle ray = %v, want it clamped near the door at 0.05", blockedDist)
	}
}
