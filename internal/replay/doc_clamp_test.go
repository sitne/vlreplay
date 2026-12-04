package replay

import (
	"math"
	"testing"
)

// TestRoundToMsClampsAbsurdValues pins the bound that keeps one corrupt number
// from turning the whole timeline negative: int64(math.Round(1e300)) is
// implementation-defined and yields MinInt64 on amd64.
func TestRoundToMsClampsAbsurdValues(t *testing.T) {
	cases := []struct {
		name string
		in   float64
		want int64
	}{
		{name: "zero", in: 0, want: 0},
		{name: "rounds", in: 29_999.6, want: 30_000},
		{name: "negative", in: -1_000, want: -1_000},
		{name: "huge", in: 1e300, want: maxDocumentMs},
		{name: "hugely negative", in: -1e300, want: -maxDocumentMs},
		{name: "infinite", in: math.Inf(1), want: 0},
		{name: "NaN", in: math.NaN(), want: 0},
	}
	for _, tc := range cases {
		if got := roundToMs(tc.in); got != tc.want {
			t.Errorf("%s: roundToMs(%v) = %d, want %d", tc.name, tc.in, got, tc.want)
		}
	}
}

// TestClampDocInt pins the hp/shield/balance clamp: the same conversion made
// 1e300 read as a negative hp while the player stayed alive.
func TestClampDocInt(t *testing.T) {
	cases := []struct {
		name   string
		in     float64
		lo, hi int
		want   int
	}{
		{name: "health", in: 100, lo: 0, hi: 200, want: 100},
		{name: "overheal", in: 150, lo: 0, hi: 200, want: 150},
		{name: "negative", in: -20, lo: 0, hi: 200, want: 0},
		{name: "absurd", in: 1e300, lo: 0, hi: 200, want: 200},
		{name: "NaN", in: math.NaN(), lo: 0, hi: 200, want: 0},
		{name: "money", in: 1e300, lo: 0, hi: 1_000_000, want: 1_000_000},
	}
	for _, tc := range cases {
		if got := clampDocInt(tc.in, tc.lo, tc.hi); got != tc.want {
			t.Errorf("%s: clampDocInt(%v, %d, %d) = %d, want %d", tc.name, tc.in, tc.lo, tc.hi, got, tc.want)
		}
	}
}
