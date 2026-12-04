package vodanalyze

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/sitne/vlreplay/internal/minimap"
)

// benchResize is a pixel-area resize used only to paint the agent face the
// classical detector expects. It mirrors the detector's template preparation
// closely enough for a stable synthetic NCC peak.
func benchResize(src *image.NRGBA, w, h int) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	for y := 0; y < h; y++ {
		y0 := float64(y) * float64(sh) / float64(h)
		y1 := float64(y+1) * float64(sh) / float64(h)
		for x := 0; x < w; x++ {
			x0 := float64(x) * float64(sw) / float64(w)
			x1 := float64(x+1) * float64(sw) / float64(w)
			var r, g, b, a, total float64
			for sy := int(math.Floor(y0)); sy < int(math.Ceil(y1)); sy++ {
				for sx := int(math.Floor(x0)); sx < int(math.Ceil(x1)); sx++ {
					wy := math.Min(y1, float64(sy+1)) - math.Max(y0, float64(sy))
					wx := math.Min(x1, float64(sx+1)) - math.Max(x0, float64(sx))
					wt := wy * wx
					c := src.NRGBAAt(sx, sy)
					r += float64(c.R) * wt
					g += float64(c.G) * wt
					b += float64(c.B) * wt
					a += float64(c.A) * wt
					total += wt
				}
			}
			out.SetNRGBA(x, y, color.NRGBA{
				R: uint8(r/total + 0.5),
				G: uint8(g/total + 0.5),
				B: uint8(b/total + 0.5),
				A: uint8(a/total + 0.5),
			})
		}
	}
	return out
}

// benchFace crops the central fraction of the icon, resizes it to the
// detector's icon size, and keeps the inner square that becomes the NCC
// template. Painting that square makes the synthetic marker detectable.
func benchFace(icon image.Image, size, inner int, crop float64) *image.NRGBA {
	src := image.NewNRGBA(icon.Bounds())
	for y := 0; y < icon.Bounds().Dy(); y++ {
		for x := 0; x < icon.Bounds().Dx(); x++ {
			src.Set(x, y, icon.At(x, y))
		}
	}
	mx := int((1 - crop) * float64(src.Bounds().Dx()) * 0.5)
	my := int((1 - crop) * float64(src.Bounds().Dy()) * 0.5)
	sub := src.SubImage(image.Rect(mx, my, src.Bounds().Dx()-mx, src.Bounds().Dy()-my)).(*image.NRGBA)
	resized := benchResize(sub, size, size)
	trim := (size - inner) / 2
	innerImg := resized.SubImage(image.Rect(trim, trim, trim+inner, trim+inner)).(*image.NRGBA)
	out := image.NewNRGBA(image.Rect(0, 0, inner, inner))
	for y := 0; y < inner; y++ {
		for x := 0; x < inner; x++ {
			out.Set(x, y, innerImg.At(x, y))
		}
	}
	return out
}

// drawBenchMarker paints the team ring and the face patch at (cx, cy).
func drawBenchMarker(frame *image.NRGBA, cx, cy int, ring color.NRGBA, face *image.NRGBA) {
	for y := cy - 9; y <= cy+9; y++ {
		for x := cx - 9; x <= cx+9; x++ {
			d := math.Hypot(float64(x-cx), float64(y-cy))
			if d >= 6 && d <= 9 {
				frame.SetNRGBA(x, y, ring)
			}
		}
	}
	half := face.Bounds().Dx() / 2
	for y := 0; y < face.Bounds().Dy(); y++ {
		for x := 0; x < face.Bounds().Dx(); x++ {
			frame.SetNRGBA(cx-half+x, cy-half+y, face.NRGBAAt(x, y))
		}
	}
}

// BenchmarkDetectAndTrack reports the cost of one 560x520 frame: a real
// ClassicalDetector pass plus one tracker update of the detections.
func BenchmarkDetectAndTrack(b *testing.B) {
	const width, height = 560, 520
	icons := map[string]image.Image{
		"jett": testAgentIcon(0),
		"omen": testAgentIcon(1),
	}
	background := image.NewNRGBA(image.Rect(0, 0, width, height))
	frame := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			c := color.NRGBA{R: 60, G: 70, B: 80, A: 255}
			background.SetNRGBA(x, y, c)
			frame.SetNRGBA(x, y, c)
		}
	}

	transform := minimap.Transform{X0: 60, Y0: 40, Size: 415}
	detector, err := minimap.NewClassicalDetector(minimap.ClassicalConfig{
		Transform:     transform,
		AgentIcons:    icons,
		AttackAgents:  []string{"jett"},
		DefenseAgents: []string{"omen"},
		Background:    background,
	})
	if err != nil {
		b.Fatal(err)
	}
	drawBenchMarker(frame, 180, 160, color.NRGBA{R: 220, G: 30, B: 40, A: 255}, benchFace(icons["jett"], 13, 11, 0.72))
	drawBenchMarker(frame, 340, 300, color.NRGBA{R: 20, G: 200, B: 160, A: 255}, benchFace(icons["omen"], 13, 11, 0.72))
	roi := detector.ROI()
	tracker := newTracker(TrackingOptions{MaxAge: DefaultMaxAge, MaxDistanceFraction: DefaultMaxDistanceFraction}, DefaultFPS)

	b.ReportAllocs()
	b.ResetTimer()
	start := time.Now()
	for i := 0; i < b.N; i++ {
		candidates, err := detector.Detect(frame, roi)
		if err != nil {
			b.Fatal(err)
		}
		if len(candidates) == 0 {
			b.Fatal("synthetic frame produced no candidates")
		}
		tracker.update(i, candidates, transform)
	}
	elapsed := time.Since(start)
	b.ReportMetric(float64(elapsed.Nanoseconds())/float64(b.N)/1e6, "ms/frame")
}
