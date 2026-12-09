package nativeui

// TestEstimatedPlayerIconRendersDimmedAgent pins the "alive agents never vanish"
// map rule: an alive player without a confirmed pose is drawn as their actual
// agent icon at reduced opacity inside a dashed ring, so ten agents stay
// visible while an estimated position still reads differently from a confirmed
// one.

import (
	"image"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

// estimatedTestBitmap is an opaque 8x8 agent portrait, the smallest icon the
// icon path accepts.
func estimatedTestBitmap() *ui.Bitmap {
	icon := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range icon.Pix {
		icon.Pix[i] = 0xff
	}
	return ui.NewBitmap(icon)
}

// drawOnePlayer renders one player icon on a 300 px map and returns the frame
// with the icon's canvas position and radius.
func drawOnePlayer(t *testing.T, pv playerVisual) (*image.RGBA, float32, float32, float32) {
	t.Helper()
	p := &replaySession{
		mapAsset:    testMapAsset(),
		rotation:    0,
		iconScale:   1,
		hoverSlot:   focusNone,
		focusedSlot: focusNone,
		icons:       map[string]*ui.Bitmap{"agent-jett": estimatedTestBitmap()},
	}
	p.visual = &frameVisual{}
	p.visual.players[0] = pv
	p.visual.order = []int{0}
	const size = 300
	vp := newMapViewport(ui.Rect{W: size, H: size})
	img := renderPaint(t, size, size, func(pt *ui.Painter, r ui.Rect) {
		drawPlayerIcons(p, pt, vp)
	})
	x, y := vp.worldToCanvas(p.mapAsset, p.rotation, pv.x, pv.y)
	return img, float32(x), float32(y), p.iconRadius(vp)
}

// meanLumaInDisc is the average brightness of the pixels inside a disc, or -1
// when the disc is empty.
func meanLumaInDisc(img *image.RGBA, cx, cy, radius float32) float64 {
	b := img.Bounds()
	sum, count := 0.0, 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if math.Hypot(float64(float32(x)-cx), float64(float32(y)-cy)) > float64(radius) {
				continue
			}
			i := img.PixOffset(x, y)
			sum += 0.299*float64(img.Pix[i]) + 0.587*float64(img.Pix[i+1]) + 0.114*float64(img.Pix[i+2])
			count++
		}
	}
	if count == 0 {
		return -1
	}
	return sum / float64(count)
}

func TestEstimatedPlayerIconRendersDimmedAgent(t *testing.T) {
	base := playerVisual{
		present: true, slot: 0, team: teamDefender, alive: true,
		agentName: "Jett", agentUUID: "agent-jett", hp: 100,
		x: 1000, y: 1000,
	}
	confirmed := base
	confirmed.poseValid = true
	estimated := base
	estimated.poseValid = false

	confirmedImg, _, _, _ := drawOnePlayer(t, confirmed)
	estImg, ex, ey, r := drawOnePlayer(t, estimated)
	if r < 6 {
		t.Fatalf("test icon radius = %v, want a readable icon", r)
	}

	// The estimated player is still a full icon, not the old featureless dot.
	iconBox := imgAround(ex, ey, int(r)+1)
	if got := paintedPixelsIn(estImg, iconBox); got < 100 {
		t.Fatalf("the estimated icon painted only %d pixels in %v, want a full agent icon", got, iconBox)
	}
	if got := paintedPixelsIn(estImg, iconBox); got > 4*paintedPixelsIn(confirmedImg, iconBox) {
		t.Errorf("the estimated icon painted %d px against the confirmed %d px",
			got, paintedPixelsIn(confirmedImg, iconBox))
	}

	// It is clearly dimmed compared with the confirmed icon, but not invisible.
	estLuma := meanLumaInDisc(estImg, ex, ey, r*0.8)
	confLuma := meanLumaInDisc(confirmedImg, ex, ey, r*0.8)
	if confLuma <= 0 || estLuma <= 0 {
		t.Fatalf("luma of the confirmed/estimated icon = %v/%v", confLuma, estLuma)
	}
	if estLuma >= confLuma*0.85 {
		t.Errorf("estimated icon luma %.0f is not dimmed against the confirmed %.0f", estLuma, confLuma)
	}
	if estLuma < confLuma*0.25 {
		t.Errorf("estimated icon luma %.0f against the confirmed %.0f is too faint to read", estLuma, confLuma)
	}

	// The muted dashed ring sits on the icon's edge.
	ringPainted := 0
	for y := int(ey - r - 3); y <= int(ey+r+3); y++ {
		for x := int(ex - r - 3); x <= int(ex+r+3); x++ {
			d := math.Hypot(float64(float32(x)-ex), float64(float32(y)-ey))
			if d < float64(r)-0.5 || d > float64(r)+2 {
				continue
			}
			if x < estImg.Bounds().Min.X || y < estImg.Bounds().Min.Y ||
				x >= estImg.Bounds().Max.X || y >= estImg.Bounds().Max.Y {
				continue
			}
			if estImg.RGBAAt(x, y) != estImg.RGBAAt(0, 0) {
				ringPainted++
			}
		}
	}
	if ringPainted == 0 {
		t.Error("the estimated icon has no muted ring on its edge")
	}
}

// TestEstimatedPlayerAtTheOriginIsHidden checks the (0, 0) sentinel keeps its
// meaning: an unconfirmed pose at the world origin draws nothing, so a truly
// unknown position is not painted onto the map's centre.
func TestEstimatedPlayerAtTheOriginIsHidden(t *testing.T) {
	pv := playerVisual{
		present: true, slot: 0, team: teamDefender, alive: true,
		agentName: "Jett", agentUUID: "agent-jett", x: 0, y: 0,
	}
	img, _, _, _ := drawOnePlayer(t, pv)
	if got := paintedPixels(img); got != 0 {
		t.Fatalf("an estimated player at (0, 0) painted %d pixels, want none", got)
	}
}
