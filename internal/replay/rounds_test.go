package replay

import "testing"

func i64(v int64) *int64   { return &v }
func str(v string) *string { return &v }

// testRound is a round with a 30 second buy phase, a plant at 60 s, a defuse
// at 90 s, a post-round at 95 s and an end at 100 s.
func testRound() Round {
	return Round{
		Index:              0,
		RoundNumber:        0,
		ResetMs:            0,
		StartMs:            1000,
		BuyEndMs:           30_000,
		PostRoundMs:        i64(95_000),
		EndMs:              100_000,
		AttackerStartTeam:  "attacker",
		PlantMs:            i64(60_000),
		DefuseMs:           i64(90_000),
		PlantSite:          str("A"),
		Result:             str("defuse"),
		ScoreDefenderStart: 1,
		ScoreAttackerStart: 0,
		MovementFile:       "rounds/r00.bin",
	}
}

func TestFindRoundIndexAtTime(t *testing.T) {
	rounds := []Round{{ResetMs: 0}, {ResetMs: 1000}, {ResetMs: 2000}}
	cases := []struct {
		t    float64
		want int
	}{
		{-5, 0},
		{0, 0},
		{999, 0},
		{1000, 1},
		{1999, 1},
		{2000, 2},
		{1e9, 2},
	}
	for _, tc := range cases {
		if got := FindRoundIndexAtTime(rounds, tc.t); got != tc.want {
			t.Errorf("FindRoundIndexAtTime(%v) = %d, want %d", tc.t, got, tc.want)
		}
	}
	if got := FindRoundIndexAtTime(nil, 100); got != 0 {
		t.Errorf("FindRoundIndexAtTime(nil) = %d, want 0", got)
	}
}

func TestFormatClock(t *testing.T) {
	cases := map[float64]string{
		0:     "0:00",
		-3:    "0:00",
		59.2:  "1:00", // rounds up, as stateAtTime's Math.ceil does
		60:    "1:00",
		100:   "1:40",
		9.1:   "0:10",
		125.4: "2:06",
	}
	for sec, want := range cases {
		if got := FormatClock(sec); got != want {
			t.Errorf("FormatClock(%v) = %q, want %q", sec, got, want)
		}
	}
}

func TestRoundPhaseAt(t *testing.T) {
	r := testRound()
	cases := []struct {
		name  string
		tMs   float64
		phase Phase
		clock string
	}{
		{"buy start", 0, PhaseBuy, "0:30"},
		{"buy middle", 10_000, PhaseBuy, "0:20"},
		{"live start", 30_000, PhaseLive, "1:40"},
		{"live middle", 40_000, PhaseLive, "1:30"},
		{"planted", 65_000, PhasePlanted, "0:40"},
		{"just after plant", 60_000, PhasePlanted, "0:45"},
		{"defused falls back to the live clock", 92_000, PhaseLive, "0:38"},
		{"post round", 96_000, PhasePost, "0:00"},
		{"round end", 100_000, PhasePost, "0:00"},
	}
	for _, tc := range cases {
		got := r.PhaseAt(tc.tMs)
		if got.Phase != tc.phase || got.Clock != tc.clock {
			t.Errorf("%s: PhaseAt(%v) = %s %q, want %s %q",
				tc.name, tc.tMs, got.Phase, got.Clock, tc.phase, tc.clock)
		}
	}
}

func TestRoundPhaseAtWithoutPlant(t *testing.T) {
	r := testRound()
	r.PlantMs = nil
	if got := r.PhaseAt(65_000); got.Phase != PhaseLive || got.Clock != "1:05" {
		t.Errorf("PhaseAt(65000) = %s %q, want live 1:05", got.Phase, got.Clock)
	}
}

func TestScoreAt(t *testing.T) {
	b := &Bundle{Rounds: []Round{
		{ResetMs: 0, EndMs: 100_000, AttackerStartTeam: "attacker", ScoreDefenderStart: 1, ScoreAttackerStart: 0},
		{ResetMs: 100_000, EndMs: 200_000, PostRoundMs: i64(195_000), AttackerStartTeam: "defender", ScoreDefenderStart: 1, ScoreAttackerStart: 1},
	}}
	// Round 1 live (first round): no result shown yet.
	if def, atk := b.ScoreAt(0, 50_000); def != 0 || atk != 0 {
		t.Errorf("round 1 live score = %d-%d, want 0-0", def, atk)
	}
	// Round 1 after the round ended: the round's own fields.
	if def, atk := b.ScoreAt(0, 100_000); def != 1 || atk != 0 {
		t.Errorf("round 1 ended score = %d-%d, want defender 1, attacker 0", def, atk)
	}
	// Round 2 live, sides switched: only round 1's score shows, mapped to the
	// teams holding each side now. The team that started on defence (1 point)
	// attacks in round 2, so DEF 0 - 1 ATK.
	if def, atk := b.ScoreAt(1, 150_000); def != 0 || atk != 1 {
		t.Errorf("round 2 live score = %d-%d, want defender 0, attacker 1", def, atk)
	}
	// Round 2 ended.
	if def, atk := b.ScoreAt(1, 196_000); def != 1 || atk != 1 {
		t.Errorf("round 2 ended score = %d-%d, want 1-1", def, atk)
	}
}

func TestPlayerOnAttack(t *testing.T) {
	r := &Round{AttackerStartTeam: "attacker"}
	if !PlayerOnAttack(&Player{StartTeam: "attacker"}, r) {
		t.Error("an attacker startTeam should play attack when the attackers started")
	}
	if PlayerOnAttack(&Player{StartTeam: "defender"}, r) {
		t.Error("a defender startTeam should not play attack when the attackers started")
	}
	r = &Round{AttackerStartTeam: "defender"}
	if PlayerOnAttack(&Player{StartTeam: "attacker"}, r) {
		t.Error("an attacker startTeam should defend after a side switch")
	}
}
