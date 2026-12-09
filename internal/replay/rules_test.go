package replay

// Tests for the data-derived game-rule clocks: the default fallbacks, the
// conservative derivation from a bundle's own round timings, and PhaseAt using
// the resolved values.

import (
	"testing"
)

func TestRulesDefaultsForHandBuiltBundle(t *testing.T) {
	var nilBundle *Bundle
	if got := nilBundle.Rules(); got.SpikeMs != DefaultSpikeMs || got.RoundMs != DefaultRoundMs {
		t.Errorf("nil bundle rules = %+v, want the defaults", got)
	}
	empty := &Bundle{}
	if got := empty.Rules(); got.SpikeMs != DefaultSpikeMs || got.RoundMs != DefaultRoundMs {
		t.Errorf("empty bundle rules = %+v, want the defaults", got)
	}
	var nilRound *Round
	if got := nilRound.SpikeTimerMs(); got != DefaultSpikeMs {
		t.Errorf("nil round spike timer = %d, want %d", got, DefaultSpikeMs)
	}
	if got := nilRound.RoundTimerMs(); got != DefaultRoundMs {
		t.Errorf("nil round round timer = %d, want %d", got, DefaultRoundMs)
	}
	// The existing clock behaviour is unchanged for a round built by hand.
	round := testRound()
	if got := round.PhaseAt(65_000); got.Phase != PhasePlanted || got.Clock != "0:40" {
		t.Errorf("PhaseAt(65000) = %s %q, want planted 0:40", got.Phase, got.Clock)
	}
	if got := round.PhaseAt(40_000); got.Phase != PhaseLive || got.Clock != "1:30" {
		t.Errorf("PhaseAt(40000) = %s %q, want live 1:30", got.Phase, got.Clock)
	}
}

func TestDeriveSpikeMs(t *testing.T) {
	cases := []struct {
		name   string
		rounds []Round
		want   int64
		wantOK bool
	}{
		{
			name:   "real corpus noise resolves to 45 s",
			rounds: []Round{{PlantMs: i64(196_306), ExplodeMs: i64(241_312)}, {PlantMs: i64(328_759), ExplodeMs: i64(373_760)}},
			want:   45_000,
			wantOK: true,
		},
		{
			name:   "a 50 second spike is followed",
			rounds: []Round{{PlantMs: i64(10_000), ExplodeMs: i64(60_002)}},
			want:   50_000,
			wantOK: true,
		},
		{
			name:   "inconsistent observations keep the default",
			rounds: []Round{{PlantMs: i64(10_000), ExplodeMs: i64(55_000)}, {PlantMs: i64(20_000), ExplodeMs: i64(68_000)}},
			wantOK: false,
		},
		{
			name:   "an implausible spike is not a rule",
			rounds: []Round{{PlantMs: i64(10_000), ExplodeMs: i64(14_000)}},
			wantOK: false,
		},
		{
			name:   "a defused spike says nothing",
			rounds: []Round{{PlantMs: i64(10_000), DefuseMs: i64(30_000)}},
			wantOK: false,
		},
		{
			name:   "no rounds at all",
			rounds: nil,
			wantOK: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := deriveSpikeMs(tc.rounds)
			if ok != tc.wantOK {
				t.Fatalf("deriveSpikeMs = (%d, %v), want ok=%v", got, ok, tc.wantOK)
			}
			if ok && got != tc.want {
				t.Errorf("deriveSpikeMs = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestDeriveRoundMs(t *testing.T) {
	cases := []struct {
		name   string
		rounds []Round
		want   int64
		wantOK bool
	}{
		{
			name: "a nearly exhausted real round keeps the default",
			rounds: []Round{{
				ResetMs: 0, BuyEndMs: 30_000, PostRoundMs: i64(129_988), EndMs: 137_000,
			}},
			wantOK: false,
		},
		{
			name: "a producer placing buyEnd early is tolerated",
			rounds: []Round{{
				ResetMs: 0, BuyEndMs: 28_600, PostRoundMs: i64(131_500), EndMs: 140_000,
			}},
			wantOK: false,
		},
		{
			name: "a 120 second round clock is followed",
			rounds: []Round{{
				ResetMs: 0, BuyEndMs: 30_000, PostRoundMs: i64(150_000), EndMs: 160_000,
			}},
			want:   120_000,
			wantOK: true,
		},
		{
			name: "a planted round cannot prove a longer clock",
			rounds: []Round{{
				ResetMs: 0, BuyEndMs: 30_000, PostRoundMs: i64(150_000), EndMs: 160_000,
				PlantMs: i64(40_000), ExplodeMs: i64(85_000),
			}},
			wantOK: false,
		},
		{
			name: "the longest plant-free round wins",
			rounds: []Round{
				{ResetMs: 0, BuyEndMs: 30_000, PostRoundMs: i64(60_000), EndMs: 70_000},
				{ResetMs: 70_000, BuyEndMs: 90_000, PostRoundMs: i64(210_000), EndMs: 220_000},
			},
			want:   120_000,
			wantOK: true,
		},
		{
			// A VOD round has no postRoundMs: endMs is where the next round
			// started, long pauses included, so its 160 s span proves nothing.
			name: "a round without a post window keeps the default",
			rounds: []Round{{
				ResetMs: 0, BuyEndMs: 30_000, EndMs: 190_000,
			}},
			wantOK: false,
		},
		{
			name: "an implausibly long clock is not a rule",
			rounds: []Round{{
				ResetMs: 0, BuyEndMs: 30_000, PostRoundMs: i64(230_000), EndMs: 240_000,
			}},
			wantOK: false,
		},
		{
			name: "no plant-free rounds",
			rounds: []Round{{
				ResetMs: 0, BuyEndMs: 30_000, EndMs: 200_000,
				PlantMs: i64(40_000), ExplodeMs: i64(85_000),
			}},
			wantOK: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := deriveRoundMs(tc.rounds)
			if ok != tc.wantOK {
				t.Fatalf("deriveRoundMs = (%d, %v), want ok=%v", got, ok, tc.wantOK)
			}
			if ok && got != tc.want {
				t.Errorf("deriveRoundMs = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestLoadVLRRDerivedSpikeTimer checks a loaded bundle whose own rounds show a
// 50 second spike counts down from 50, while a bundle whose timings match the
// defaults is unchanged.
func TestLoadVLRRDerivedSpikeTimer(t *testing.T) {
	raw := []byte(`{
		"version": 7,
		"durationMs": 95000,
		"players": [{"slot": 0}],
		"rounds": [{
			"index": 0, "roundNumber": 0, "resetMs": 0, "startMs": 0,
			"buyEndMs": 30000, "postRoundMs": 95000, "endMs": 95000,
			"plantMs": 40000, "explodeMs": 90000, "attackerStartTeam": "attacker"
		}]
	}`)
	bundle, err := LoadVLRR(raw)
	if err != nil {
		t.Fatalf("LoadVLRR: %v", err)
	}
	if rules := bundle.Rules(); rules.SpikeMs != 50_000 || rules.RoundMs != DefaultRoundMs {
		t.Fatalf("rules = %+v, want spike 50000 and the default round clock", rules)
	}
	if got := bundle.Rounds[0].SpikeTimerMs(); got != 50_000 {
		t.Errorf("round spike timer = %d, want 50000", got)
	}
	if got := bundle.Rounds[0].PhaseAt(45_000); got.Phase != PhasePlanted || got.Clock != "0:45" {
		t.Errorf("PhaseAt(45000) = %s %q, want planted 0:45", got.Phase, got.Clock)
	}
	if got := bundle.Rounds[0].PhaseAt(45_000).RemainingSec; got != 45 {
		t.Errorf("remaining = %v, want 45", got)
	}
}

// TestLoadVLRRDerivedRoundTimer checks a loaded bundle whose plant-free rounds
// outlast the default round clock follows its own data.
func TestLoadVLRRDerivedRoundTimer(t *testing.T) {
	raw := []byte(`{
		"version": 7,
		"durationMs": 200000,
		"players": [{"slot": 0}],
		"rounds": [{
			"index": 0, "roundNumber": 0, "resetMs": 0, "startMs": 0,
			"buyEndMs": 30000, "postRoundMs": 150000, "endMs": 200000,
			"attackerStartTeam": "attacker"
		}]
	}`)
	bundle, err := LoadVLRR(raw)
	if err != nil {
		t.Fatalf("LoadVLRR: %v", err)
	}
	if rules := bundle.Rules(); rules.RoundMs != 120_000 || rules.SpikeMs != DefaultSpikeMs {
		t.Fatalf("rules = %+v, want a 120 s round clock and the default spike", rules)
	}
	if got := bundle.Rounds[0].PhaseAt(30_000); got.Phase != PhaseLive || got.Clock != "2:00" {
		t.Errorf("PhaseAt(30000) = %s %q, want live 2:00", got.Phase, got.Clock)
	}
	if got := bundle.Rounds[0].PhaseAt(90_000); got.Clock != "1:00" {
		t.Errorf("PhaseAt(90000) = %q, want 1:00", got.Clock)
	}
}

// TestLoadVODRoundTimingsKeepTheDefaultRoundClock is the 2:24 regression: a
// VOD round's endMs is where the next round's buy phase started, so a 160 s
// plant-free round without a post-round window must not stretch the 100 s live
// clock that the HUD counts down.
func TestLoadVODRoundTimingsKeepTheDefaultRoundClock(t *testing.T) {
	raw := []byte(`{
		"version": 7,
		"durationMs": 380000,
		"players": [{"slot": 0}],
		"rounds": [
			{"index": 0, "roundNumber": 0, "resetMs": 0, "startMs": 0,
			 "buyEndMs": 30000, "endMs": 190000, "attackerStartTeam": "attacker"},
			{"index": 1, "roundNumber": 1, "resetMs": 190000, "startMs": 190000,
			 "buyEndMs": 220000, "endMs": 380000, "attackerStartTeam": "attacker"}
		]
	}`)
	bundle, err := LoadVLRR(raw)
	if err != nil {
		t.Fatalf("LoadVLRR: %v", err)
	}
	if rules := bundle.Rules(); rules.RoundMs != DefaultRoundMs || rules.SpikeMs != DefaultSpikeMs {
		t.Fatalf("rules = %+v, want the 100 s round clock and the 45 s spike", rules)
	}
	for i := range bundle.Rounds {
		if got := bundle.Rounds[i].RoundTimerMs(); got != 100_000 {
			t.Errorf("round %d timer = %d, want 100000", i, got)
		}
	}
	if got := bundle.Rounds[0].PhaseAt(30_000); got.Phase != PhaseLive || got.Clock != "1:40" {
		t.Errorf("PhaseAt(30000) = %s %q, want live 1:40", got.Phase, got.Clock)
	}
	if got := bundle.Rounds[0].PhaseAt(54_000); got.Clock != "1:16" {
		t.Errorf("PhaseAt(54000) = %q, want 1:16: the clock may not start at 2:24", got.Clock)
	}
	if got := bundle.Rounds[0].PhaseAt(130_000); got.Clock != "0:00" {
		t.Errorf("PhaseAt(130000) = %q, want the clock exhausted", got.Clock)
	}
}

// TestRoundTimersStampEveryRound checks a bundle applies its resolved rule to
// every round, including rounds whose own events are not conclusive.
func TestRoundTimersStampEveryRound(t *testing.T) {
	rounds := []Round{
		{ResetMs: 0, BuyEndMs: 30_000, EndMs: 90_000, PlantMs: i64(40_000), ExplodeMs: i64(80_000)},
		{ResetMs: 90_000, BuyEndMs: 120_000, PostRoundMs: i64(240_000), EndMs: 250_000},
	}
	bundle := &Bundle{Rounds: rounds}
	bundle.resolveRules()
	for i := range bundle.Rounds {
		if got := bundle.Rounds[i].SpikeTimerMs(); got != 40_000 {
			t.Errorf("round %d spike timer = %d, want the derived 40000", i, got)
		}
		if got := bundle.Rounds[i].RoundTimerMs(); got != 120_000 {
			t.Errorf("round %d round timer = %d, want the derived 120000", i, got)
		}
	}
	// A hand-built round outside the bundle keeps the defaults.
	if got := (&Round{EndMs: 100_000}).RoundTimerMs(); got != DefaultRoundMs {
		t.Errorf("unloaded round timer = %d, want %d", got, DefaultRoundMs)
	}
}
