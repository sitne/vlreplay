package nativeui

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
)

// lotusMap is the real Lotus metadata from the vlrr asset cache (spawn
// callouts included), for the canonical-rotation test.
func lotusMap() *assets.MapAsset {
	m := &assets.MapAsset{
		DisplayName:  "Lotus",
		MapURL:       "/Game/Maps/Jam/Jam",
		XMultiplier:  7.2e-05,
		YMultiplier:  -7.2e-05,
		XScalarToAdd: 0.454789,
		YScalarToAdd: 0.917752,
	}
	m.Callouts = []assets.MapCallout{
		{RegionName: "Site", SuperRegionName: "A", X: 7735.5396, Y: 5557.309},
		{RegionName: "Site", SuperRegionName: "B", X: 6368.0327, Y: 668.18317},
		{RegionName: "Site", SuperRegionName: "C", X: 6676.6636, Y: -4265.876},
		{RegionName: "Spawn", SuperRegionName: "Defender Side", X: 9686.767, Y: 1697.8223},
		{RegionName: "Spawn", SuperRegionName: "Attacker Side", X: 1401.2915, Y: 777.29834},
	}
	return m
}

func TestRotateUV(t *testing.T) {
	// The values src/lib/coords.test.ts checks.
	cases := []struct {
		rot  int
		want mapUV
	}{
		{0, mapUV{0.2, 0.35}},
		{90, mapUV{0.6499999999999999, 0.2}},
		{180, mapUV{0.8, 0.6499999999999999}},
		{270, mapUV{0.35, 0.8}},
	}
	for _, tc := range cases {
		got := rotateUV(mapUV{0.2, 0.35}, tc.rot)
		if math.Abs(got.u-tc.want.u) > 1e-12 || math.Abs(got.v-tc.want.v) > 1e-12 {
			t.Errorf("rotateUV(0.2, 0.35, %d) = %+v, want %+v", tc.rot, got, tc.want)
		}
	}
	// Each rotation is undone by rotating back to 0 the same number of times.
	for _, rot := range []int{0, 90, 180, 270} {
		p := mapUV{0.31, 0.72}
		for i := 0; i < 4; i++ {
			p = rotateUV(p, rot)
		}
		if math.Abs(p.u-0.31) > 1e-12 || math.Abs(p.v-0.72) > 1e-12 {
			t.Errorf("four %d degree rotations = %+v, want the original", rot, p)
		}
	}
}

func TestRotateUVVec(t *testing.T) {
	cases := []struct {
		rot    int
		du, dv float64
		wantDU float64
		wantDV float64
	}{
		{0, 0.3, -0.4, 0.3, -0.4},
		{90, 0.3, -0.4, 0.4, 0.3},
		{180, 0.3, -0.4, -0.3, 0.4},
		{270, 0.3, -0.4, -0.4, -0.3},
	}
	for _, tc := range cases {
		du, dv := rotateUVVec(tc.du, tc.dv, tc.rot)
		if math.Abs(du-tc.wantDU) > 1e-12 || math.Abs(dv-tc.wantDV) > 1e-12 {
			t.Errorf("rotateUVVec(%v, %v, %d) = (%v, %v), want (%v, %v)",
				tc.du, tc.dv, tc.rot, du, dv, tc.wantDU, tc.wantDV)
		}
	}
}

func TestNewMapViewport(t *testing.T) {
	// 88% of the shorter side, centered, as getMapViewportTransform does at
	// zoom 1 and no pan.
	vp := newMapViewport(ui.Rect{X: 10, Y: 20, W: 1000, H: 600})
	if math.Abs(vp.size-528) > 1e-6 {
		t.Errorf("size = %v, want 528", vp.size)
	}
	if math.Abs(vp.centerX-510) > 1e-6 || math.Abs(vp.centerY-320) > 1e-6 {
		t.Errorf("center = (%v, %v), want (510, 320)", vp.centerX, vp.centerY)
	}
	if math.Abs(vp.originX-246) > 1e-6 || math.Abs(vp.originY-56) > 1e-6 {
		t.Errorf("origin = (%v, %v), want (246, 56)", vp.originX, vp.originY)
	}
	if got := vp.rect(); got.X != 246 || got.Y != 56 || got.W != 528 || got.H != 528 {
		t.Errorf("rect = %+v, want the same square", got)
	}
}

func TestWorldToCanvas(t *testing.T) {
	// A map with an identity transform: world (x, y) in 0..1 maps to
	// raw UV (u = y, v = x) for this made-up metadata.
	m := &assets.MapAsset{MapURL: "identity", XMultiplier: 1, YMultiplier: -1, YScalarToAdd: 1}
	vp := newMapViewport(ui.Rect{W: 100, H: 100})
	// u = 0.5, v = 0.25 + 1 - 0.25? world (0.25, 0.5): u = 0.5, v = 0.75.
	x, y := vp.worldToCanvas(m, 0, 0.25, 0.5)
	if math.Abs(x-(vp.originX+0.5*vp.size)) > 1e-6 || math.Abs(y-(vp.originY+0.75*vp.size)) > 1e-6 {
		t.Errorf("worldToCanvas(0.25, 0.5) = (%v, %v), want uv (0.5, 0.75)", x, y)
	}
	// Rotating the map by 90 degrees moves the same world point to
	// (1 - v, u) = (0.25, 0.5), which is where the rotated image shows it.
	x, y = vp.worldToCanvas(m, 90, 0.25, 0.5)
	if math.Abs(x-(vp.originX+0.25*vp.size)) > 1e-6 || math.Abs(y-(vp.originY+0.5*vp.size)) > 1e-6 {
		t.Errorf("worldToCanvas at 90 degrees = (%v, %v), want uv (0.25, 0.5)", x, y)
	}
}

func TestYawToCanvasAngle(t *testing.T) {
	// Yaw 0 looks along world +x. With xMultiplier 1 and yMultiplier -1, the
	// raw direction is (du, dv) = (0, -1), so at rotation 0 the facing line
	// points up the canvas (angle -90 degrees).
	m := &assets.MapAsset{XMultiplier: 1, YMultiplier: -1}
	if got := yawToCanvasAngle(m, 0, 0); math.Abs(got+math.Pi/2) > 1e-9 {
		t.Errorf("yaw 0 at rotation 0 = %v rad, want -pi/2", got)
	}
	// Rotating the map 90 degrees turns that direction a quarter turn with it,
	// as rotateUvVec does: (-dv, du) = (1, 0), so the line points right.
	if got := yawToCanvasAngle(m, 90, 0); math.Abs(got) > 1e-9 {
		t.Errorf("yaw 0 at rotation 90 = %v rad, want 0", got)
	}
}

func TestCanonicalRotation(t *testing.T) {
	// Lotus: the attacker spawn is already at the bottom of the raw texture,
	// so the canonical orientation is 0 degrees, as in the WebView renderer.
	if got := canonicalRotation(lotusMap()); got != 0 {
		t.Errorf("canonicalRotation(Lotus) = %d, want 0", got)
	}
	// No callouts at all falls back to 90.
	if got := canonicalRotation(&assets.MapAsset{}); got != 90 {
		t.Errorf("canonicalRotation(no callouts) = %d, want 90", got)
	}
	if got := canonicalRotation(nil); got != 90 {
		t.Errorf("canonicalRotation(nil) = %d, want 90", got)
	}
	// A map whose defender spawn is at the bottom of the raw texture (and its
	// attacker spawn at the top) is turned all the way round to put the
	// defenders at the top.
	m := &assets.MapAsset{XMultiplier: 1, YMultiplier: -1, YScalarToAdd: 1}
	m.Callouts = []assets.MapCallout{
		{RegionName: "Spawn", SuperRegionName: "Defender Side", X: 0.1, Y: 0.5},
		{RegionName: "Spawn", SuperRegionName: "Attacker Side", X: 0.9, Y: 0.5},
	}
	if got := canonicalRotation(m); got != 180 {
		t.Errorf("canonicalRotation(defenders at the bottom) = %d, want 180", got)
	}
	// A side without a "Spawn" callout still counts, by its first callout:
	// here the defender lobby sits at the bottom of the raw texture, so the
	// default 90 is not chosen.
	m = &assets.MapAsset{XMultiplier: 1, YMultiplier: -1, YScalarToAdd: 1}
	m.Callouts = []assets.MapCallout{
		{RegionName: "Lobby", SuperRegionName: "Defender Side", X: 0.9, Y: 0.5},
		{RegionName: "Lobby", SuperRegionName: "Attacker Side", X: 0.1, Y: 0.5},
	}
	if got := canonicalRotation(m); got != 0 {
		t.Errorf("canonicalRotation(first callouts, defenders low) = %d, want 0", got)
	}
}

// TestPannedRotatedMinimapStaysCenteredAndClipped checks that panning a
// rotated minimap moves the bitmap in the pan direction (rather than rotating
// the pan offset around the unpanned canvas center) and that map drawing never
// bleeds outside the map canvas bounds.
func TestPannedRotatedMinimapStaysCenteredAndClipped(t *testing.T) {
	canvas := ui.Rect{X: 160, Y: 120, W: 640, H: 400}
	vp := newMapViewportZoom(canvas, 1.5, -180, -40)
	if math.Abs(vp.centerX-(vp.originX+vp.size/2)) > 1e-6 || math.Abs(vp.centerY-(vp.originY+vp.size/2)) > 1e-6 {
		t.Fatalf("panned viewport center = (%v, %v), want (%v, %v)",
			vp.centerX, vp.centerY, vp.originX+vp.size/2, vp.originY+vp.size/2)
	}

	// Build a solid bright-green minimap bitmap so its painted area is easy to
	// distinguish from the dark slate backdrop.
	raw := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			raw.SetRGBA(x, y, color.RGBA{R: 20, G: 220, B: 40, A: 255})
		}
	}
	sess := &replaySession{
		mapAsset: &assets.MapAsset{DisplayName: "Haven"},
		bitmap:   ui.NewBitmap(raw),
		rotation: 90,
		zoom:     1.5,
		panX:     -180,
		panY:     -40,
	}
	a := &App{}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Size(900, 600).Draw(func(pt *ui.Painter, _ ui.Rect) {
			a.drawMapFrame(sess, pt, canvas)
		})
	}, 900, 600)
	img := tt.Image()

	// 1. Nothing may bleed above the map canvas (y < canvas.Y).
	for y := 0; y < int(canvas.Y)-2; y += 4 {
		for x := 0; x < 900; x += 4 {
			c := img.RGBAAt(x, y)
			if c.G > 150 && c.R < 80 {
				t.Fatalf("minimap bled above canvas at (%d, %d): %v", x, y, c)
			}
		}
	}

	// 2. The panned minimap's center inside the canvas must show the green bitmap.
	cx, cy := int(math.Round(vp.centerX)), int(math.Round(vp.centerY))
	if cx < int(canvas.X) || cx >= int(canvas.X+canvas.W) || cy < int(canvas.Y) || cy >= int(canvas.Y+canvas.H) {
		t.Fatalf("test setup: center (%d, %d) outside canvas %+v", cx, cy, canvas)
	}
	got := img.RGBAAt(cx, cy)
	if got.G < 150 || got.R > 80 {
		t.Fatalf("expected minimap bitmap at panned center (%d, %d), got %v", cx, cy, got)
	}
}

// TestMapViewMutationBoundaryGuards pins exact rotation, unprojection, zoom
// fallback, and pan-clamping boundaries identified by mutation testing.
func TestMapViewMutationBoundaryGuards(t *testing.T) {
	// 1. rotateUV & unrotateUV exact values for all 4 right angles.
	uv := mapUV{u: 0.2, v: 0.7}
	rotCases := []struct {
		rot  int
		want mapUV
	}{
		{0, mapUV{u: 0.2, v: 0.7}},
		{90, mapUV{u: 0.3, v: 0.2}},
		{180, mapUV{u: 0.8, v: 0.3}},
		{270, mapUV{u: 0.7, v: 0.8}},
	}
	for _, tc := range rotCases {
		got := rotateUV(uv, tc.rot)
		if math.Abs(got.u-tc.want.u) > 1e-9 || math.Abs(got.v-tc.want.v) > 1e-9 {
			t.Fatalf("rotateUV(%+v, %d) = %+v, want %+v", uv, tc.rot, got, tc.want)
		}
		back := unrotateUV(got, tc.rot)
		if math.Abs(back.u-uv.u) > 1e-9 || math.Abs(back.v-uv.v) > 1e-9 {
			t.Fatalf("unrotateUV(rotateUV(%+v, %d)) = %+v", uv, tc.rot, back)
		}
	}

	// 2. worldToRawUV & rawUVToWorld exact round-trip + invalid multiplier/NaN guards.
	m := lotusMap()
	raw := worldToRawUV(2400, -1800, m)
	w, ok := rawUVToWorld(raw, m)
	if !ok || math.Abs(w[0]-2400) > 1e-4 || math.Abs(w[1]-(-1800)) > 1e-4 {
		t.Fatalf("rawUVToWorld(worldToRawUV(2400,-1800)) = (%v, %v), want (2400, -1800)", w, ok)
	}
	if _, ok := rawUVToWorld(raw, nil); ok {
		t.Error("rawUVToWorld(nil) should fail")
	}
	if fb, ok := rawUVToWorld(mapUV{u: 0.8, v: 0.4}, &assets.MapAsset{XMultiplier: 0, YMultiplier: 0}); !ok || math.Abs(fb[0]-(-5000)) > 1e-4 || math.Abs(fb[1]-10000) > 1e-4 {
		t.Fatalf("rawUVToWorld zero-multiplier fallback = (%v, %v), want (-5000, 10000)", fb, ok)
	}
	if _, ok := rawUVToWorld(mapUV{u: math.NaN(), v: 0.5}, m); ok {
		t.Error("rawUVToWorld(NaN) should fail")
	}

	// 3. newMapViewportZoom: zoom <= 0 falls back to 1, while zoom > 0 scales.
	r := ui.Rect{X: 100, Y: 50, W: 800, H: 600}
	z1 := newMapViewportZoom(r, 1, 0, 0)
	z0 := newMapViewportZoom(r, 0, 0, 0)
	zNeg := newMapViewportZoom(r, -2, 0, 0)
	z2 := newMapViewportZoom(r, 2, 0, 0)
	if z0.size != z1.size || zNeg.size != z1.size {
		t.Fatalf("zoom<=0 fallback failed: z0=%v zNeg=%v want=%v", z0.size, zNeg.size, z1.size)
	}
	if math.Abs(z2.size-z1.size*2) > 1e-6 {
		t.Fatalf("zoom=2 size=%v, want %v", z2.size, z1.size*2)
	}

	// 4. Pan clamping at both negative and positive extremes keeps minVisible on screen.
	minVis := math.Min(z1.size*0.25, math.Min(800, 600)*0.3)
	left := newMapViewportZoom(r, 1, -99999, -99999)
	right := newMapViewportZoom(r, 1, 99999, 99999)
	wantMinX := float64(r.X) - z1.size + minVis
	wantMaxX := float64(r.X) + float64(r.W) - minVis
	wantMinY := float64(r.Y) - z1.size + minVis
	wantMaxY := float64(r.Y) + float64(r.H) - minVis
	if math.Abs(left.originX-wantMinX) > 1e-6 || math.Abs(left.originY-wantMinY) > 1e-6 {
		t.Fatalf("left/top pan clamp = (%v,%v), want (%v,%v)", left.originX, left.originY, wantMinX, wantMinY)
	}
	if math.Abs(right.originX-wantMaxX) > 1e-6 || math.Abs(right.originY-wantMaxY) > 1e-6 {
		t.Fatalf("right/bottom pan clamp = (%v,%v), want (%v,%v)", right.originX, right.originY, wantMaxX, wantMaxY)
	}
}
