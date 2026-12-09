package vodreplay

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

const (
	testNavWallLeft   = 30
	testNavWallRight  = 36
	testNavWallTop    = 40
	testNavWallBottom = 88
	testNavRightLeft  = 92
	testNavRightRight = 98
	testNavBarHeight  = 6
)

func testNavImage() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, navGridSize, navGridSize))
	floor := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	wall := color.NRGBA{}
	for y := 0; y < navGridSize; y++ {
		for x := 0; x < navGridSize; x++ {
			img.SetNRGBA(x, y, floor)
		}
	}
	clear := func(x0, y0, x1, y1 int) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				img.SetNRGBA(x, y, wall)
			}
		}
	}
	clear(testNavWallLeft, testNavWallTop, testNavWallRight, testNavWallBottom)
	clear(testNavRightLeft, testNavWallTop, testNavRightRight, testNavWallBottom)
	clear(testNavWallLeft, testNavWallTop, testNavRightRight, testNavWallTop+testNavBarHeight)
	return img
}

func testNavEndpoints() (float64, float64, float64, float64) {
	return 16.5 / navGridSize, 60.5 / navGridSize,
		55.5 / navGridSize, 60.5 / navGridSize
}

func testNavPolylineLength(path [][2]float64) float64 {
	total := 0.0
	for i := 1; i < len(path); i++ {
		total += math.Hypot(path[i][0]-path[i-1][0], path[i][1]-path[i-1][1])
	}
	return total
}

func TestNewNavGridRejectsNilAndEmpty(t *testing.T) {
	if got := newNavGrid(nil); got != nil {
		t.Fatalf("newNavGrid(nil) = %v, want nil", got)
	}
	if got := newNavGrid(image.NewNRGBA(image.Rect(0, 0, 0, 0))); got != nil {
		t.Fatalf("newNavGrid(empty) = %v, want nil", got)
	}
	wide := image.NewNRGBA(image.Rect(0, 0, 37, 211))
	for y := 0; y < 211; y++ {
		for x := 0; x < 37; x++ {
			wide.SetNRGBA(x, y, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
		}
	}
	grid := newNavGrid(wide)
	if grid == nil {
		t.Fatal("newNavGrid(37x211 floor) = nil, want a grid")
	}
	if !grid.walkableUV(0.5, 0.5) {
		t.Fatal("the middle of an all-floor image is not walkable")
	}
	if !grid.walkableUV(1, 1) {
		t.Fatal("the far corner of an all-floor image is not walkable")
	}
	if grid.walkableUV(-0.01, 0.5) || grid.walkableUV(0.5, 1.01) {
		t.Fatal("UV outside [0,1] reported walkable")
	}
}

func TestNavGridAlphaThreshold(t *testing.T) {
	floorImg := image.NewNRGBA(image.Rect(0, 0, navGridSize, navGridSize))
	floorImg.SetNRGBA(64, 64, color.NRGBA{R: 1, G: 2, B: 3, A: 25})
	grid := newNavGrid(floorImg)
	if grid == nil {
		t.Fatal("newNavGrid(one floor pixel) = nil")
	}
	if !grid.walkableUV(64.5/navGridSize, 64.5/navGridSize) {
		t.Fatal("alpha 25 was not treated as floor")
	}
	wallImg := image.NewNRGBA(image.Rect(0, 0, navGridSize, navGridSize))
	wallImg.SetNRGBA(64, 64, color.NRGBA{R: 1, G: 2, B: 3, A: 24})
	grid = newNavGrid(wallImg)
	if grid == nil {
		t.Fatal("newNavGrid(one transparent pixel) = nil")
	}
	if grid.walkableUV(64.5/navGridSize, 64.5/navGridSize) {
		t.Fatal("alpha 24 was treated as floor")
	}
}

func TestNavGridPathRoutesAroundWall(t *testing.T) {
	grid := newNavGrid(testNavImage())
	if grid == nil {
		t.Fatal("newNavGrid(testNavImage()) = nil")
	}
	aU, aV, bU, bV := testNavEndpoints()
	if !grid.walkableUV(aU, aV) || !grid.walkableUV(bU, bV) {
		t.Fatalf("endpoints (%.4f, %.4f) and (%.4f, %.4f) must be walkable", aU, aV, bU, bV)
	}
	if grid.lineClearUV(aU, aV, bU, bV) {
		t.Fatal("the straight line between the endpoints crosses the wall but was reported clear")
	}
	path := grid.PathUV(aU, aV, bU, bV)
	if len(path) < 3 {
		t.Fatalf("PathUV returned %d points, want at least 3 to route around the wall", len(path))
	}
	wantStart := [2]float64{aU, aV}
	wantEnd := [2]float64{bU, bV}
	if path[0] != wantStart {
		t.Fatalf("path starts at %v, want %v", path[0], wantStart)
	}
	if path[len(path)-1] != wantEnd {
		t.Fatalf("path ends at %v, want %v", path[len(path)-1], wantEnd)
	}
	maxV := 0.0
	for i, p := range path {
		if !grid.walkableUV(p[0], p[1]) {
			t.Fatalf("path point %d at (%.5f, %.5f) is not walkable", i, p[0], p[1])
		}
		if p[1] > maxV {
			maxV = p[1]
		}
		if i > 0 && !grid.lineClearUV(path[i-1][0], path[i-1][1], p[0], p[1]) {
			t.Fatalf("path segment %d is not clear of walls", i-1)
		}
	}
	if maxV <= float64(testNavWallBottom-2)/navGridSize {
		t.Fatalf("path maximum v = %.5f, want a detour below the wall arms (%.5f)", maxV, float64(testNavWallBottom-2)/navGridSize)
	}
	if grid.lineClearUV(aU, aV, bU, bV) {
		t.Fatal("the direct line became clear after routing")
	}
}

func TestNavGridGeodesicDist(t *testing.T) {
	grid := newNavGrid(testNavImage())
	aU, aV, bU, bV := testNavEndpoints()
	const cmPerUV = 1500.0
	euclidean := math.Hypot(bU-aU, bV-aV) * cmPerUV
	got := grid.GeodesicDistCm(aU, aV, bU, bV, cmPerUV)
	if got <= euclidean {
		t.Fatalf("geodesic distance %.3f cm does not exceed the Euclidean %.3f cm", got, euclidean)
	}
	path := grid.PathUV(aU, aV, bU, bV)
	if len(path) < 3 {
		t.Fatalf("PathUV returned %d points, want a detour", len(path))
	}
	want := testNavPolylineLength(path) * cmPerUV
	if math.Abs(got-want) > 1e-6 {
		t.Fatalf("geodesic distance %.9f cm, want the polyline length %.9f cm", got, want)
	}
	wallU := float64(testNavWallLeft+2) + 0.5
	wallV := 60.5
	if grid.walkableUV(wallU/navGridSize, wallV/navGridSize) {
		t.Fatal("a cell inside the wall arm is walkable")
	}
	direct := math.Hypot(wallU/navGridSize-aU, wallV/navGridSize-aV) * cmPerUV
	if fallback := grid.GeodesicDistCm(aU, aV, wallU/navGridSize, wallV/navGridSize, cmPerUV); math.Abs(fallback-direct) > 1e-9 {
		t.Fatalf("non-walkable endpoint distance %.9f cm, want the Euclidean fallback %.9f cm", fallback, direct)
	}
	outside := math.Hypot(bU-(-0.2), bV-aV) * cmPerUV
	if fallback := grid.GeodesicDistCm(-0.2, aV, bU, bV, cmPerUV); math.Abs(fallback-outside) > 1e-9 {
		t.Fatalf("out-of-range endpoint distance %.9f cm, want the Euclidean fallback %.9f cm", fallback, outside)
	}
	var nilGrid *navGrid
	if fallback := nilGrid.GeodesicDistCm(aU, aV, bU, bV, cmPerUV); math.Abs(fallback-euclidean) > 1e-9 {
		t.Fatalf("nil grid distance %.9f cm, want the Euclidean fallback %.9f cm", fallback, euclidean)
	}
}

func TestNavGridSamplePathStaysWalkable(t *testing.T) {
	grid := newNavGrid(testNavImage())
	aU, aV, bU, bV := testNavEndpoints()
	path := grid.PathUV(aU, aV, bU, bV)
	if len(path) < 3 {
		t.Fatalf("PathUV returned %d points, want a detour", len(path))
	}
	firstPath := [2]float64{aU, aV}
	lastPath := [2]float64{bU, bV}
	firstU, firstV := grid.SamplePath(path, 0)
	if firstU != firstPath[0] || firstV != firstPath[1] {
		t.Fatalf("SamplePath(path, 0) = (%.9f, %.9f), want the first point", firstU, firstV)
	}
	lastU, lastV := grid.SamplePath(path, 1)
	if lastU != lastPath[0] || lastV != lastPath[1] {
		t.Fatalf("SamplePath(path, 1) = (%.9f, %.9f), want the last point", lastU, lastV)
	}
	if u, v := grid.SamplePath(path, math.NaN()); u != firstPath[0] || v != firstPath[1] {
		t.Fatalf("SamplePath(path, NaN) = (%.9f, %.9f), want the first point", u, v)
	}
	if u, v := grid.SamplePath(path, -0.5); u != firstPath[0] || v != firstPath[1] {
		t.Fatalf("SamplePath(path, -0.5) = (%.9f, %.9f), want the first point", u, v)
	}
	if u, v := grid.SamplePath(path, 1.5); u != lastPath[0] || v != lastPath[1] {
		t.Fatalf("SamplePath(path, 1.5) = (%.9f, %.9f), want the last point", u, v)
	}
	if u, v := SamplePath(nil, 0.5); u != 0 || v != 0 {
		t.Fatalf("SamplePath(nil, 0.5) = (%.9f, %.9f), want (0, 0)", u, v)
	}
	if u, v := SamplePath([][2]float64{{0.25, 0.75}}, 0.5); u != 0.25 || v != 0.75 {
		t.Fatalf("SamplePath(single, 0.5) = (%.9f, %.9f), want the point", u, v)
	}
	zero := [][2]float64{{0.25, 0.75}, {0.25, 0.75}, {0.25, 0.75}}
	if u, v := grid.SamplePath(zero, 0.5); u != 0.25 || v != 0.75 {
		t.Fatalf("SamplePath(zero length, 0.5) = (%.9f, %.9f), want the point", u, v)
	}

	const samples = 512
	total := testNavPolylineLength(path)
	step := total / samples
	sum := 0.0
	prevU, prevV := grid.SamplePath(path, 0)
	for i := 1; i <= samples; i++ {
		frac := float64(i) / samples
		u, v := grid.SamplePath(path, frac)
		if !grid.walkableUV(u, v) {
			t.Fatalf("sample at frac %.4f = (%.6f, %.6f) is not walkable", frac, u, v)
		}
		d := math.Hypot(u-prevU, v-prevV)
		if d > step+1e-9 {
			t.Fatalf("sample step at frac %.4f is %.9f, longer than the uniform arc step %.9f", frac, d, step)
		}
		sum += d
		prevU, prevV = u, v
	}
	if math.Abs(sum-total) > total*0.01 {
		t.Fatalf("summed sample chords %.9f, want the polyline length %.9f", sum, total)
	}
}

func TestSampleResolvedTrackAtUsesNavGrid(t *testing.T) {
	grid := newNavGrid(testNavImage())
	if grid == nil {
		t.Fatal("newNavGrid(testNavImage()) = nil")
	}
	mapAsset := &assets.MapAsset{
		XMultiplier:  8e-5,
		YMultiplier:  -8e-5,
		XScalarToAdd: 0.5,
		YScalarToAdd: 0.5,
	}
	aU, aV := 17.5/navGridSize, 60.5/navGridSize
	bU, bV := 37.5/navGridSize, 60.5/navGridSize
	if !grid.walkableUV(aU, aV) || !grid.walkableUV(bU, bV) {
		t.Fatal("integration endpoints must be walkable")
	}
	if grid.lineClearUV(aU, aV, bU, bV) {
		t.Fatal("the integration segment must cross the wall")
	}
	aX, aY, ok := normToWorld(aU, aV, mapAsset)
	if !ok {
		t.Fatal("normToWorld failed for the first endpoint")
	}
	bX, bY, ok := normToWorld(bU, bV, mapAsset)
	if !ok {
		t.Fatal("normToWorld failed for the second endpoint")
	}
	points := []resolvedTrackPoint{
		{trackPoint: trackPoint{tMs: 0, u: aU, v: aV}, worldX: aX, worldY: aY},
		{trackPoint: trackPoint{tMs: 4000, u: bU, v: bV}, worldX: bX, worldY: bY},
	}
	spec := replay.DefaultMobilitySpec()
	walk := walkEnvelope{
		maxSpeedCmPerSec: spec.BaseSpeedCmPerSec.KnifeRun,
		marginCm:         spec.TrackerMarginCm,
		nav:              grid,
		mapAsset:         mapAsset,
	}
	gap := points[1].tMs - points[0].tMs
	euclidean := math.Hypot(bX-aX, bY-aY)
	if euclidean > walk.reachCm(gap) {
		t.Fatalf("Euclidean gap %.1f cm exceeds the walk reach %.1f cm", euclidean, walk.reachCm(gap))
	}
	const midMs = int64(2000)
	x, y, ok := sampleResolvedTrackAt(points, midMs, DefaultMaxSampleGapMs, walk)
	if !ok {
		t.Fatal("sampleResolvedTrackAt returned ok=false across a walkable gap")
	}
	sampledU := y*mapAsset.XMultiplier + mapAsset.XScalarToAdd
	sampledV := x*mapAsset.YMultiplier + mapAsset.YScalarToAdd
	if !grid.walkableUV(sampledU, sampledV) {
		t.Fatalf("sampled UV (%.6f, %.6f) is not walkable", sampledU, sampledV)
	}
	linearU := aU + (bU-aU)*0.5
	linearV := aV + (bV-aV)*0.5
	if math.Abs(sampledU-linearU) < 1e-9 && math.Abs(sampledV-linearV) < 1e-9 {
		t.Fatalf("sampled UV (%.6f, %.6f) equals the straight-line interpolation; want a detour", sampledU, sampledV)
	}
	if sampledV <= linearV {
		t.Fatalf("sampled v %.6f is not below the straight line %.6f", sampledV, linearV)
	}
}
