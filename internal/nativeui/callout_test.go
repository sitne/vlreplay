package nativeui

// Tests for the map's callout region names (draw.go): a real map's callouts
// draw their region names when コールアウト表示 is on, labels that would overlap
// are skipped, a very small map square draws none, and turning the layer off
// removes every label.

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
)

// calloutPaint renders drawCalloutSites at one size.
func calloutPaint(t *testing.T, p *replaySession, width, height int) *image.RGBA {
	t.Helper()
	return renderPaint(t, width, height, func(pt *ui.Painter, r ui.Rect) {
		drawCalloutSites(p, pt, newMapViewport(r))
	})
}

// paintedPixelsIn counts the pixels inside r that differ from the frame's
// background (its top-left pixel, which renderPaint fills).
func paintedPixelsIn(img *image.RGBA, r image.Rectangle) int {
	if img == nil {
		return 0
	}
	bg := img.RGBAAt(img.Bounds().Min.X, img.Bounds().Min.Y)
	r = r.Intersect(img.Bounds())
	count := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if img.RGBAAt(x, y) != bg {
				count++
			}
		}
	}
	return count
}

// TestCalloutRegionNamesOnRealMap checks a real map's non-site callouts draw
// their region name at their world position, and that the layer toggle removes
// it.
func TestCalloutRegionNamesOnRealMap(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	if p.mapAsset == nil || len(p.mapAsset.Callouts) == 0 {
		t.Skip("the open replay's map has no callouts")
	}
	const width, height = 480, 480
	vp := newMapViewport(ui.Rect{W: width, H: height})
	var target *assets.MapCallout
	for i := range p.mapAsset.Callouts {
		c := &p.mapAsset.Callouts[i]
		name := c.RegionName
		if name == "" || name == "Site" || name == "Spawn" {
			continue
		}
		x, y := vp.worldToCanvas(p.mapAsset, p.rotation, c.X, c.Y)
		if !inMap(vp, x, y) {
			continue
		}
		target = c
		break
	}
	if target == nil {
		t.Skip("no region-name callout lies inside the drawn map square")
	}
	x, y := vp.worldToCanvas(p.mapAsset, p.rotation, target.X, target.Y)
	labelRect := image.Rect(int(x)-30, int(y)-12, int(x)+30, int(y)+14)
	shown := calloutPaint(t, p, width, height)
	if got := paintedPixelsIn(shown, labelRect); got == 0 {
		t.Errorf("the callout %q painted no pixels at its position (%v, %v)", target.RegionName, x, y)
	}
	p.display.hideCallouts = true
	hidden := calloutPaint(t, p, width, height)
	if got := paintedPixelsIn(hidden, image.Rect(0, 0, width, height)); got != 0 {
		t.Errorf("callouts off still painted %d pixels", got)
	}
	p.display.hideCallouts = false
}

// calloutTestSession builds a session over a synthetic map with the given
// callouts, for the overlap and small-map rules.
func calloutTestSession(callouts ...assets.MapCallout) *replaySession {
	return &replaySession{
		mapAsset: &assets.MapAsset{
			DisplayName:  "テスト",
			XMultiplier:  8e-5,
			YMultiplier:  -8e-5,
			XScalarToAdd: 0.5,
			YScalarToAdd: 0.5,
			Callouts:     callouts,
		},
		rotation: 0,
	}
}

// TestCalloutRegionNamesSkipOverlaps checks two callouts on the same spot paint
// one label, not two, and two distant ones both draw.
func TestCalloutRegionNamesSkipOverlaps(t *testing.T) {
	a := assets.MapCallout{RegionName: "Main", SuperRegionName: "A", X: 0, Y: 0}
	b := assets.MapCallout{RegionName: "Lobby", SuperRegionName: "A", X: 0, Y: 0}
	far := assets.MapCallout{RegionName: "Tree", SuperRegionName: "B", X: 3000, Y: -3000}

	one := paintedPixels(calloutPaint(t, calloutTestSession(a), 800, 800))
	sameSpot := paintedPixels(calloutPaint(t, calloutTestSession(a, b), 800, 800))
	if sameSpot != one {
		t.Errorf("two labels on the same spot painted %d pixels, want one label's %d", sameSpot, one)
	}
	distant := paintedPixels(calloutPaint(t, calloutTestSession(a, far), 800, 800))
	if distant <= one {
		t.Errorf("two distant labels painted %d pixels, want more than one label's %d", distant, one)
	}
}

// TestCalloutRegionNamesSkipSmallMaps checks a map square too small for region
// names draws none, while a large one draws them. The callout's super-region is
// not A/B/C, so MAP-4's site letters stay out of the measurement.
func TestCalloutRegionNamesSkipSmallMaps(t *testing.T) {
	p := calloutTestSession(assets.MapCallout{RegionName: "Main", SuperRegionName: "D", X: 0, Y: 0})
	small := paintedPixels(calloutPaint(t, p, 300, 300))
	if small != 0 {
		t.Errorf("a 300 px map painted %d region-name pixels, want none", small)
	}
	large := paintedPixels(calloutPaint(t, p, 800, 800))
	if large == 0 {
		t.Error("an 800 px map painted no region name")
	}
}

// TestCalloutSiteLettersStillDraw checks the A/B/C site letters keep drawing
// (larger and gold) beside the region names.
func TestCalloutSiteLettersStillDraw(t *testing.T) {
	p := calloutTestSession(assets.MapCallout{RegionName: "Site", SuperRegionName: "A", X: 0, Y: 0})
	img := calloutPaint(t, p, 800, 800)
	if got := paintedPixels(img); got == 0 {
		t.Fatal("the callout layer painted nothing")
	}
	// The site letter is gold at 55% over the background: some pixel in the map
	// centre must be warmer than the background.
	vp := newMapViewport(ui.Rect{W: 800, H: 800})
	x, y := vp.worldToCanvas(p.mapAsset, p.rotation, 0, 0)
	cx, cy := int(x), int(y)
	found := false
	for dy := -20; dy <= 20 && !found; dy++ {
		for dx := -20; dx <= 20; dx++ {
			r, g, b, _ := img.RGBAAt(cx+dx, cy+dy).RGBA()
			if r > g+8 && g > b+8 {
				found = true
				break
			}
		}
	}
	if !found {
		t.Errorf("no gold site letter pixels around the callout at (%v, %v)", x, y)
	}
}

// TestCalloutHelpers checks the label measurement and overlap test the callout
// painter uses.
func TestCalloutHelpers(t *testing.T) {
	if got := labelWidth("Main", 10); got <= 0 || got != 4*10*0.62 {
		t.Errorf("labelWidth(Main, 10) = %v, want %v", got, 4*10*0.62)
	}
	if got := labelWidth("メイン", 10); got != 3*10 {
		t.Errorf("labelWidth(wide runes, 10) = %v, want 30", got)
	}
	if !overlapsAny(ui.Rect{X: 0, Y: 0, W: 10, H: 10}, []ui.Rect{{X: 5, Y: 5, W: 10, H: 10}}) {
		t.Error("overlapsAny missed overlapping boxes")
	}
	if overlapsAny(ui.Rect{X: 0, Y: 0, W: 10, H: 10}, []ui.Rect{{X: 20, Y: 20, W: 10, H: 10}}) {
		t.Error("overlapsAny reported separate boxes as overlapping")
	}
}
