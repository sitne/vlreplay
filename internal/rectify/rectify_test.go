package rectify

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func TestTransformRoundTripAndValid(t *testing.T) {
	tr := Transform{TX: 256.75, TY: 192.125, Scale: 180.5, RotRad: 0.073}
	if !tr.Valid() {
		t.Fatalf("expected valid transform")
	}
	for _, uv := range [][2]float64{{0, 0}, {0.5, 0.5}, {1, 1}, {0.123, 0.876}} {
		px, py := tr.NormToFrame(uv[0], uv[1])
		u2, v2 := tr.FrameToNorm(px, py)
		if math.Abs(u2-uv[0]) > 1e-12 || math.Abs(v2-uv[1]) > 1e-12 {
			t.Errorf("round-trip mismatch for %v: got (%g,%g)", uv, u2, v2)
		}
	}
	if (Transform{Scale: 0}).Valid() || (Transform{TX: math.NaN(), Scale: 100}).Valid() {
		t.Errorf("expected invalid transform")
	}
}

func TestColorFitStabilityAndRobustness(t *testing.T) {
	const n = 256
	clean, obs, alpha := make([]float64, 3*n), make([]float64, 3*n), make([]float32, n)
	trueFit := ColorFit{GainR: 1.15, GainG: 0.92, GainB: 1.08, BiasR: -0.04, BiasG: 0.05, BiasB: 0.02}
	for i := 0; i < n; i++ {
		f := float64(i) / float64(n-1)
		r, g, b := clamp01(0.1+0.7*f), clamp01(0.15+0.65*math.Sin(f*math.Pi*0.8)), clamp01(0.8-0.65*f)
		clean[3*i], clean[3*i+1], clean[3*i+2] = r, g, b
		obs[3*i], obs[3*i+1], obs[3*i+2] = trueFit.Apply(r, g, b)
		alpha[i] = 1.0
	}
	for i := 0; i < n; i += 13 {
		obs[3*i], obs[3*i+1], obs[3*i+2] = 1.0, 0.0, 0.0
	}
	got := fitColorPlanes(clean, obs, alpha, defaultColorFitOptions())
	if !got.Valid() || math.Abs(got.GainR-trueFit.GainR) > 0.08 || math.Abs(got.BiasG-trueFit.BiasG) > 0.05 {
		t.Fatalf("colorfit mismatch: got=%+v want=%+v", got, trueFit)
	}
}

func makeSyntheticCleanMap(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if math.Hypot(float64(x)/float64(w)-0.5, float64(y)/float64(h)-0.5) > 0.46 {
				continue
			}
			r, g, b := 0.25+0.35*(float64(x)/float64(w)), 0.30+0.35*(float64(y)/float64(h)), 0.35
			if (x >= 16 && x < 24) || (y >= 28 && y < 36) {
				r, g, b = r+0.25, g+0.20, b-0.10
			}
			img.SetNRGBA(x, y, color.NRGBA{R: floatToByte(r), G: floatToByte(g), B: floatToByte(b), A: 255})
		}
	}
	return img
}

func TestAlignAndRectifyDiffSynthetic(t *testing.T) {
	clean := makeSyntheticCleanMap(64, 64)
	trueTr := Transform{TX: 64, TY: 64, Scale: 64, RotRad: 0.0}
	cf := ColorFit{GainR: 1.05, GainG: 0.95, GainB: 1.0, BiasR: 0.02, BiasG: -0.02, BiasB: 0.0}
	frame := image.NewNRGBA(image.Rect(0, 0, 128, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			u, v := trueTr.FrameToNorm(float64(x), float64(y))
			bg := color.NRGBA{R: 20, G: 22, B: 28, A: 255}
			if u < 0 || u >= 1 || v < 0 || v >= 1 {
				frame.SetNRGBA(x, y, bg)
				continue
			}
			sr, sg, sb, sa := sampleBilinearRGBA(clean, u*64-0.5, v*64-0.5)
			if sa < 0.5 {
				frame.SetNRGBA(x, y, bg)
				continue
			}
			fr, fg, fb := cf.Apply(sr, sg, sb)
			if math.Hypot(u-0.5, v-0.5) < 0.06 {
				fr, fg, fb = 1.0, 0.05, 0.05
			}
			frame.SetNRGBA(x, y, color.NRGBA{R: floatToByte(fr), G: floatToByte(fg), B: floatToByte(fb), A: 255})
		}
	}
	rec, err := NewRectifier(clean, Config{OutputWidth: 64, OutputHeight: 64, InitialTransform: trueTr})
	if err != nil {
		t.Fatalf("NewRectifier: %v", err)
	}
	gotTr, score, err := rec.Align(frame)
	if err != nil || score < 0.7 || math.Hypot(gotTr.TX-trueTr.TX, gotTr.TY-trueTr.TY) > 2.0 {
		t.Fatalf("Align unexpected: tr=%+v score=%.3f err=%v", gotTr, score, err)
	}
	out, err := rec.RectifyAndDiff(frame, gotTr)
	if err != nil || out.Crop == nil || out.Diff == nil || out.DiffGray == nil || len(out.MapAlpha) != 64*64 {
		t.Fatalf("RectifyAndDiff unexpected err=%v", err)
	}
	if out.DiffGray.GrayAt(32, 32).Y < 40 {
		t.Fatalf("expected residual diff at injected blob center, got %d", out.DiffGray.GrayAt(32, 32).Y)
	}
}
