package hudocr

import "testing"

func TestInterpretAcceptsInRangeValues(t *testing.T) {
	tests := []struct {
		name  string
		raw   Raw
		kind  Kind
		check func(t *testing.T, value Value)
	}{
		{
			name: "hp at maximum", raw: Raw{Text: "100"}, kind: KindHP,
			check: func(t *testing.T, value Value) {
				if value.Number != 100 {
					t.Fatalf("Number = %d, want 100", value.Number)
				}
			},
		},
		{
			name: "hp at zero", raw: Raw{Text: "0"}, kind: KindHP,
			check: func(t *testing.T, value Value) {
				if value.Number != 0 {
					t.Fatalf("Number = %d, want 0", value.Number)
				}
			},
		},
		{
			name: "shield at maximum", raw: Raw{Text: "50"}, kind: KindShield,
			check: func(t *testing.T, value Value) {
				if value.Number != 50 {
					t.Fatalf("Number = %d, want 50", value.Number)
				}
			},
		},
		{
			name: "money with comma", raw: Raw{Text: "9,000"}, kind: KindMoney,
			check: func(t *testing.T, value Value) {
				if value.Number != 9000 {
					t.Fatalf("Number = %d, want 9000", value.Number)
				}
			},
		},
		{
			name: "money with period misread", raw: Raw{Text: "9.000"}, kind: KindMoney,
			check: func(t *testing.T, value Value) {
				if value.Number != 9000 {
					t.Fatalf("Number = %d, want 9000", value.Number)
				}
			},
		},
		{
			name: "timer at maximum", raw: Raw{Text: "2:00"}, kind: KindTimer,
			check: func(t *testing.T, value Value) {
				if value.Number != MaxTimerSeconds {
					t.Fatalf("Number = %d, want %d", value.Number, MaxTimerSeconds)
				}
			},
		},
		{
			name: "timer normal", raw: Raw{Text: "0:39"}, kind: KindTimer,
			check: func(t *testing.T, value Value) {
				if value.Number != 39 {
					t.Fatalf("Number = %d, want 39", value.Number)
				}
			},
		},
		{
			name: "score at maximum", raw: Raw{Text: "99 - 0"}, kind: KindScore,
			check: func(t *testing.T, value Value) {
				if value.Left != 99 || value.Right != 0 {
					t.Fatalf("Value = %+v, want left 99 right 0", value)
				}
			},
		},
		{
			name: "score 31 is valid overtime", raw: Raw{Text: "31 - 24"}, kind: KindScore,
			check: func(t *testing.T, value Value) {
				if value.Left != 31 || value.Right != 24 {
					t.Fatalf("Value = %+v, want left 31 right 24", value)
				}
			},
		},
		{
			name: "score with labels", raw: Raw{Text: "DEF 0 - 2 ATK"}, kind: KindScore,
			check: func(t *testing.T, value Value) {
				if value.Left != 0 || value.Right != 2 {
					t.Fatalf("Value = %+v, want left 0 right 2", value)
				}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			value, ok := Interpret(test.raw, test.kind)
			if !ok {
				t.Fatalf("Interpret(%+v, %q) = false, want true", test.raw, test.kind)
			}
			if value.Kind != test.kind {
				t.Fatalf("Kind = %q, want %q", value.Kind, test.kind)
			}
			test.check(t, value)
		})
	}
}

func TestInterpretRejectsOutOfRangeValues(t *testing.T) {
	tests := []struct {
		name string
		raw  Raw
		kind Kind
	}{
		{name: "hp over maximum", raw: Raw{Text: "101"}, kind: KindHP},
		{name: "hp labelled score", raw: Raw{Text: "DEF 0 - 2 ATK"}, kind: KindHP},
		{name: "hp empty", raw: Raw{}, kind: KindHP},
		{name: "shield over maximum", raw: Raw{Text: "51"}, kind: KindShield},
		{name: "money over maximum", raw: Raw{Text: "9,001"}, kind: KindMoney},
		{name: "money 9900 is impossible", raw: Raw{Text: "9,900"}, kind: KindMoney},
		{name: "money 9900 with period", raw: Raw{Text: "9.900"}, kind: KindMoney},
		{name: "timer over maximum", raw: Raw{Text: "2:01"}, kind: KindTimer},
		{name: "timer 10:00 is impossible", raw: Raw{Text: "10:00"}, kind: KindTimer},
		{name: "timer bad seconds", raw: Raw{Text: "0:60"}, kind: KindTimer},
		{name: "score over maximum", raw: Raw{Text: "100 - 0"}, kind: KindScore},
		{name: "score right over maximum", raw: Raw{Text: "0 - 100"}, kind: KindScore},
		{name: "score without separator", raw: Raw{Text: "DEF 0 2 ATK"}, kind: KindScore},
		{name: "unknown kind", raw: Raw{Text: "100"}, kind: Kind("ultimate")},
		{name: "empty kind", raw: Raw{Text: "100"}, kind: Kind("")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			value, ok := Interpret(test.raw, test.kind)
			if ok {
				t.Fatalf("Interpret(%+v, %q) = %+v, true; want ok=false", test.raw, test.kind, value)
			}
			if value != (Value{}) {
				t.Fatalf("Interpret returned %+v on failure, want the zero Value", value)
			}
		})
	}
}
