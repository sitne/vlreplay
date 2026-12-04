package nativeui

import (
	"math"
	"testing"

	"github.com/sitne/vlreplay/internal/assets"
)

// TestZeroMultiplierMapProjectsInvertibly is the regression test for the maps
// whose metadata carries no multiplier (the bundled catalogue has 0 for the
// TDM, Skirmish and Range maps): worldToRawUV used to drop the multiplier and
// project every point onto the same UV, so the whole map collapsed into one
// pixel and the inverse was a different projection.
func TestZeroMultiplierMapProjectsInvertibly(t *testing.T) {
	m := &assets.MapAsset{XMultiplier: 0, YMultiplier: 0, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	points := [][2]float64{{0, 0}, {5000, 3000}, {-4000, 7000}, {9389.229, 9809.754}}
	seen := map[mapUV]bool{}
	for _, p := range points {
		uv := worldToRawUV(p[0], p[1], m)
		if seen[uv] {
			t.Fatalf("world point %v projected onto a UV another point already used: %+v", p, uv)
		}
		seen[uv] = true
		back, ok := rawUVToWorld(uv, m)
		if !ok {
			t.Fatalf("rawUVToWorld rejected the projection of %v: %+v", p, uv)
		}
		if math.Abs(back[0]-p[0]) > 1 || math.Abs(back[1]-p[1]) > 1 {
			t.Errorf("projection of %v came back as %v", p, back)
		}
	}
}

// TestWorldToRawUVUsesTheMetadata keeps the normal maps exact: the fallback must
// only apply to a missing multiplier.
func TestWorldToRawUVUsesTheMetadata(t *testing.T) {
	m := &assets.MapAsset{XMultiplier: 8e-5, YMultiplier: -8e-5, XScalarToAdd: 0.45, YScalarToAdd: 0.96}
	uv := worldToRawUV(1000, 2000, m)
	wantU := 2000*8e-5 + 0.45
	wantV := 1000*-8e-5 + 0.96
	if math.Abs(uv.u-wantU) > 1e-12 || math.Abs(uv.v-wantV) > 1e-12 {
		t.Errorf("worldToRawUV = %+v, want {u:%v v:%v}", uv, wantU, wantV)
	}
}
