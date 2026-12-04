package replay

import "testing"

// These cases port src/lib/analyticsText.test.ts one for one.
func TestLocalizeSwingDescription(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "kill template keeps simple names",
			in:   "Izu eliminated Ash",
			want: "Izu が Ash を倒した",
		},
		{
			name: "kill template keeps names with spaces and parentheses",
			in:   "Skye (Alpha) eliminated BuZz",
			want: "Skye (Alpha) が BuZz を倒した",
		},
		{
			name: "kill template keeps multi-word names",
			in:   "ten z eliminated john doe",
			want: "ten z が john doe を倒した",
		},
		{
			name: "plant template",
			in:   "Spike planted",
			want: "スパイク設置",
		},
		{
			name: "plant template is trimmed first",
			in:   "  Spike planted  ",
			want: "スパイク設置",
		},
		{
			name: "unknown text is passed through trimmed",
			in:   "  Round MVP: Izu  ",
			want: "Round MVP: Izu",
		},
		{
			name: "template missing the killer is passed through",
			in:   "eliminated Ash",
			want: "eliminated Ash",
		},
		{
			name: "empty input",
			in:   "",
			want: "",
		},
		{
			name: "whitespace input",
			in:   "   ",
			want: "",
		},
		{
			// The JavaScript regex's first group is greedy, so the last
			// " eliminated " wins; the Go port matches it with LastIndex.
			name: "greedy split matches the JavaScript original",
			in:   "a eliminated b eliminated c",
			want: "a eliminated b が c を倒した",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := LocalizeSwingDescription(tt.in); got != tt.want {
				t.Errorf("LocalizeSwingDescription(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// These cases port the formatFormationLegend half of
// src/lib/analyticsText.test.ts.
func TestFormatFormationLegend(t *testing.T) {
	tests := []struct {
		name string
		meta FormationMeta
		want string
	}{
		{
			name: "producer lane order A-Mid-B",
			meta: FormationMeta{FormationLanes: "A-Mid-B"},
			want: "隊形 = レーン別人数（A・Mid・B の順）",
		},
		{
			name: "producer lane order A-B-C",
			meta: FormationMeta{FormationLanes: "A-B-C"},
			want: "隊形 = レーン別人数（A・B・C の順）",
		},
		{
			name: "falls back to A・Mid・B without formationLanes",
			meta: FormationMeta{},
			want: "隊形 = レーン別人数（A・Mid・B の順）",
		},
		{
			name: "appends recorded shapes",
			meta: FormationMeta{FormationLanes: "A-B-C", AtkShape: "rush", DefShape: "default"},
			want: "隊形 = レーン別人数（A・B・C の順） · 攻め形: rush · 守り形: default",
		},
		{
			name: "skips unknown and blank shapes",
			meta: FormationMeta{FormationLanes: "A-Mid-B", AtkShape: "unknown", DefShape: " "},
			want: "隊形 = レーン別人数（A・Mid・B の順）",
		},
		{
			name: "skips an UNKNOWN shape case-insensitively",
			meta: FormationMeta{AtkShape: "UNKNOWN", DefShape: "default"},
			want: "隊形 = レーン別人数（A・Mid・B の順） · 守り形: default",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatFormationLegend(tt.meta); got != tt.want {
				t.Errorf("FormatFormationLegend(%+v) = %q, want %q", tt.meta, got, tt.want)
			}
		})
	}
}

func TestExtrasAnalyticsRoundAndLocalizedSwings(t *testing.T) {
	extras := &Extras{Analytics: &AnalyticsDocument{
		Map:     "lotus",
		NRounds: 2,
		Rounds: []AnalyticsRound{
			{
				RoundNum: 1,
				KeySwings: []KeySwing{
					{T: 82_600, Kind: "kill", DeltaWinProb: -0.1326, Description: "iZu eliminated Ash"},
					{T: 90_000, Kind: "plant", DeltaWinProb: 0.2, Description: "Spike planted"},
				},
			},
			{RoundNum: 2, KeySwings: []KeySwing{{T: 120_000, Kind: "kill", DeltaWinProb: 0.1, Description: "Munchkin eliminated stax"}}},
		},
	}}

	round := extras.AnalyticsRound(1)
	if round == nil || round.RoundNum != 1 {
		t.Fatalf("AnalyticsRound(1) = %+v, want round 1", round)
	}
	if got := extras.AnalyticsRound(3); got != nil {
		t.Errorf("AnalyticsRound(3) = %+v, want nil", got)
	}
	if got := extras.AnalyticsRound(0); got != nil {
		t.Errorf("AnalyticsRound(0) = %+v, want nil", got)
	}

	swings := extras.LocalizedSwings(1)
	if len(swings) != 2 {
		t.Fatalf("LocalizedSwings(1) len = %d, want 2", len(swings))
	}
	want := []LocalizedSwing{
		{T: 82_600, DeltaWinProb: -0.1326, Text: "iZu が Ash を倒した"},
		{T: 90_000, DeltaWinProb: 0.2, Text: "スパイク設置"},
	}
	for i := range want {
		if swings[i] != want[i] {
			t.Errorf("LocalizedSwings(1)[%d] = %+v, want %+v", i, swings[i], want[i])
		}
	}
	if got := extras.LocalizedSwings(9); got != nil {
		t.Errorf("LocalizedSwings(9) = %+v, want nil", got)
	}

	var nilExtras *Extras
	if got := nilExtras.AnalyticsRound(1); got != nil {
		t.Errorf("nil Extras AnalyticsRound = %+v, want nil", got)
	}
	if got := nilExtras.LocalizedSwings(1); got != nil {
		t.Errorf("nil Extras LocalizedSwings = %+v, want nil", got)
	}
	if got := (&Extras{}).LocalizedSwings(1); got != nil {
		t.Errorf("extras without analytics LocalizedSwings = %+v, want nil", got)
	}
}
