package hudocr

import "testing"

func TestNormalizeText(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "uppercase", in: "Round 5", want: "ROUND 5"},
		{name: "fullwidth", in: "９，９００", want: "9,900"},
		{name: "fullwidth colon", in: "１：４０", want: "1:40"},
		{name: "collapse spaces", in: "DEF   0 -  2 ATK", want: "DEF 0 - 2 ATK"},
		{name: "drops unsupported", in: "HP 100%", want: "HP 100"},
		{name: "tabs", in: "1:\t40", want: "1: 40"},
		{name: "empty", in: "", want: ""},
		{name: "trailing space", in: "  12  ", want: "12"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := NormalizeText(test.in); got != test.want {
				t.Fatalf("NormalizeText(%q) = %q, want %q", test.in, got, test.want)
			}
		})
	}
}

func TestParseNumber(t *testing.T) {
	tests := []struct {
		in   string
		want int
		ok   bool
	}{
		{in: "9,900", want: 9900, ok: true},
		{in: "9.900", want: 9900, ok: true},
		{in: " 9,900 ", want: 9900, ok: true},
		{in: "9900", want: 9900, ok: true},
		{in: "9 900", want: 9900, ok: true},
		{in: "100", want: 100, ok: true},
		{in: "O", want: 0, ok: true},
		{in: "1OO", want: 100, ok: true},
		{in: "SO", want: 50, ok: true},
		{in: "B", want: 8, ok: true},
		{in: "DEF 0 - 2 ATK", ok: false},
		{in: "", ok: false},
		{in: "12x", ok: false},
		{in: "1234567890", ok: false},
	}
	for _, test := range tests {
		t.Run(test.in, func(t *testing.T) {
			got, ok := ParseNumber(test.in)
			if ok != test.ok || (ok && got != test.want) {
				t.Fatalf("ParseNumber(%q) = (%d, %v), want (%d, %v)", test.in, got, ok, test.want, test.ok)
			}
		})
	}
}

func TestParseTimer(t *testing.T) {
	tests := []struct {
		in   string
		want int
		ok   bool
	}{
		{in: "0:39", want: 39, ok: true},
		{in: "1:40", want: 100, ok: true},
		{in: "1: 40", want: 100, ok: true},
		{in: "1 : 40", want: 100, ok: true},
		{in: "1:39", want: 99, ok: true},
		{in: "0:09", want: 9, ok: true},
		{in: "1:4O", want: 100, ok: true},
		{in: "1;40", want: 100, ok: true},
		{in: "1.40", want: 100, ok: true},
		{in: "14.64", want: 14, ok: true},
		{in: "0:60", ok: false},
		{in: "14:64", ok: false},
		{in: "ROUND 5", ok: false},
		{in: "9,900", ok: false},
		{in: "", ok: false},
	}
	for _, test := range tests {
		t.Run(test.in, func(t *testing.T) {
			got, ok := ParseTimer(test.in)
			if ok != test.ok || (ok && got != test.want) {
				t.Fatalf("ParseTimer(%q) = (%d, %v), want (%d, %v)", test.in, got, ok, test.want, test.ok)
			}
		})
	}
}

func TestParseScore(t *testing.T) {
	tests := []struct {
		in          string
		left, right int
		ok          bool
	}{
		{in: "DEF 0 - 2 ATK", left: 0, right: 2, ok: true},
		{in: "13 - 7", left: 13, right: 7, ok: true},
		{in: "13–7", left: 13, right: 7, ok: true},
		{in: "0 - 12", left: 0, right: 12, ok: true},
		{in: "DEF 0 2 ATK", ok: false},
		{in: "13", ok: false},
		{in: "", ok: false},
	}
	for _, test := range tests {
		t.Run(test.in, func(t *testing.T) {
			left, right, ok := ParseScore(test.in)
			if ok != test.ok || (ok && (left != test.left || right != test.right)) {
				t.Fatalf("ParseScore(%q) = (%d, %d, %v), want (%d, %d, %v)",
					test.in, left, right, ok, test.left, test.right, test.ok)
			}
		})
	}
}
