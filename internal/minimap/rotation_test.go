package minimap

import (
	"math"
	"testing"
)

func TestRotateNormQuarterTurnsRoundTrip(t *testing.T) {
	points := [][2]float64{{0, 0}, {1, 0}, {0, 1}, {1, 1}, {0.25, 0.8}}
	for turns := 0; turns < 4; turns++ {
		for _, p := range points {
			x, y := RotateNormQuarterTurns(p[0], p[1], turns)
			bx, by := RotateNormQuarterTurns(x, y, -turns)
			if math.Abs(bx-p[0]) > 1e-12 || math.Abs(by-p[1]) > 1e-12 {
				t.Fatalf("turns=%d point=%v round trip = (%v, %v)", turns, p, bx, by)
			}
		}
	}

	for _, p := range points {
		x, y := RotateNormQuarterTurns(p[0], p[1], 4)
		if x != p[0] || y != p[1] {
			t.Fatalf("four turns of %v = (%v, %v), want identity", p, x, y)
		}
	}
	x, y := RotateNormQuarterTurns(0.2, 0.7, -1)
	nx, ny := RotateNormQuarterTurns(0.2, 0.7, 3)
	if x != nx || y != ny {
		t.Fatalf("-1 turns = (%v, %v), want 3 turns (%v, %v)", x, y, nx, ny)
	}
}

func TestRotateNormQuarterTurnsMatchesTransform(t *testing.T) {
	points := [][2]float64{{0, 0}, {1, 0}, {0, 1}, {1, 1}, {0.25, 0.8}}
	tr := Transform{X0: 100, Y0: 40, Size: 400}
	for k := 0; k < 4; k++ {
		tr.RotK = k
		for _, p := range points {
			ru, rv := RotateNormQuarterTurns(p[0], p[1], k)
			fx, fy := tr.NormToFrame(p[0], p[1])
			if wantX := float64(tr.X0) + ru*float64(tr.Size); math.Abs(fx-wantX) > 1e-9 {
				t.Fatalf("RotK=%d NormToFrame x = %v, want %v", k, fx, wantX)
			}
			if wantY := float64(tr.Y0) + rv*float64(tr.Size); math.Abs(fy-wantY) > 1e-9 {
				t.Fatalf("RotK=%d NormToFrame y = %v, want %v", k, fy, wantY)
			}
			u, v := tr.FrameToNorm(fx, fy)
			if math.Abs(u-p[0]) > 1e-9 || math.Abs(v-p[1]) > 1e-9 {
				t.Fatalf("RotK=%d FrameToNorm round trip = (%v, %v), want %v", k, u, v, p)
			}
		}
	}
}
