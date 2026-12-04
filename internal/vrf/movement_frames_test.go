package vrf

import "testing"

// TestMovementFramesFor pins the frame count a round binary declares and its
// bound: a manifest with a corrupt duration used to reach make() with an
// enormous count and panic instead of writing a capped binary.
func TestMovementFramesFor(t *testing.T) {
	cases := []struct {
		name       string
		start, end int64
		want       int
	}{
		{name: "one step", start: 0, end: 40, want: 2},
		{name: "exact second", start: 0, end: 1_000, want: 26},
		{name: "full round", start: 10_000, end: 110_000, want: 2_501},
		{name: "zero length", start: 5_000, end: 5_000, want: 1},
		{name: "end before start", start: 5_000, end: 100, want: 1},
		{name: "negative start", start: -1_000, end: 1_000, want: 51},
		{name: "absurd duration", start: 0, end: 1 << 60, want: maxBundleMovementFrames},
		{name: "duration near int64 max", start: 0, end: 1<<62 - 1, want: maxBundleMovementFrames},
	}
	for _, tc := range cases {
		if got := movementFramesFor(tc.start, tc.end); got != tc.want {
			t.Errorf("%s: movementFramesFor(%d, %d) = %d, want %d",
				tc.name, tc.start, tc.end, got, tc.want)
		}
	}
}
