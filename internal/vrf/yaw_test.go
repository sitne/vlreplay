package vrf

import (
	"math"
	"testing"
)

// TestInterpolateYawStaysInRange pins the fold: math.Mod keeps the sign of the
// dividend, so a negative yaw in the data produced a negative angle and the
// reader's short-arc lerp went the long way round.
func TestInterpolateYawStaysInRange(t *testing.T) {
	cases := []struct {
		name     string
		from, to float64
		alpha    float64
	}{
		{name: "no wrap", from: 10, to: 20, alpha: 0.5},
		{name: "across north", from: 350, to: 10, alpha: 0.5},
		{name: "negative source", from: -400, to: -380, alpha: 0.5},
		{name: "negative target", from: 10, to: -10, alpha: 0.5},
		{name: "full turn", from: 0, to: 720, alpha: 0.5},
	}
	for _, tc := range cases {
		got := interpolateYaw(tc.from, tc.to, tc.alpha)
		if math.IsNaN(got) || math.IsInf(got, 0) {
			t.Errorf("%s: interpolateYaw(%v, %v) = %v", tc.name, tc.from, tc.to, got)
			continue
		}
		if got < 0 || got >= 360 {
			t.Errorf("%s: interpolateYaw(%v, %v) = %v, want [0, 360)", tc.name, tc.from, tc.to, got)
		}
	}
}

// TestInterpolateYawTakesTheShortWay keeps the behaviour the lerp exists for.
func TestInterpolateYawTakesTheShortWay(t *testing.T) {
	if got := interpolateYaw(350, 10, 0.5); math.Abs(got-0) > 0.001 && math.Abs(got-360) > 0.001 {
		t.Errorf("interpolateYaw(350, 10, 0.5) = %v, want 0 (the short way across north)", got)
	}
}
