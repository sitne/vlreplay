package rounds

import "testing"

func TestAlignWithVLRFullMatch(t *testing.T) {
	truth := make([]VLRRoundTruth, 0, 24)
	for number := 1; number <= 24; number++ {
		side, outcome := "attacker", "elim"
		if number%2 == 0 {
			side, outcome = "defender", "defuse"
		}
		if number%4 == 0 {
			outcome = "detonate"
		}
		truth = append(truth, VLRRoundTruth{Number: number, WinnerSide: side, Outcome: outcome})
	}

	estimated := make([]Round, 0, 24)
	for number := 1; number <= 24; number++ {
		winner := ""
		if number%3 == 0 {
			winner = WinnerDef
		} else if number%3 == 1 {
			winner = WinnerAtk
		}
		estimated = append(estimated, Round{
			Number:   number,
			StartMs:  int64(number * 100_000),
			EndMs:    int64(number*100_000 + 90_000),
			Winner:   winner,
			ScoreAtk: (number + 1) / 2,
			ScoreDef: number / 2,
		})
	}

	aligned := AlignWithVLR(estimated, truth)
	if len(aligned) != 24 {
		t.Fatalf("len = %d, want 24", len(aligned))
	}
	for i, got := range aligned {
		want := truth[i]
		if got.Number != want.Number {
			t.Errorf("round %d Number = %d, want %d", i, got.Number, want.Number)
		}
		if got.StartMs != estimated[i].StartMs || got.EndMs != estimated[i].EndMs {
			t.Errorf("round %d timestamps = %d..%d, want %d..%d", i, got.StartMs, got.EndMs, estimated[i].StartMs, estimated[i].EndMs)
		}
		if wantSide := vlrWinnerFromSide(want.WinnerSide); got.Winner != wantSide {
			t.Errorf("round %d Winner = %q, want %q", i, got.Winner, wantSide)
		}
		if got.Result != want.Outcome {
			t.Errorf("round %d Result = %q, want %q", i, got.Result, want.Outcome)
		}
		if got.ScoreAtk != estimated[i].ScoreAtk || got.ScoreDef != estimated[i].ScoreDef {
			t.Errorf("round %d scores = %d-%d, want %d-%d", i, got.ScoreAtk, got.ScoreDef, estimated[i].ScoreAtk, estimated[i].ScoreDef)
		}
	}
	if estimated[23].Winner != WinnerDef || estimated[23].Result != "" {
		t.Errorf("AlignWithVLR mutated its input: %+v", estimated[23])
	}
}

func TestAlignWithVLRPartialClip(t *testing.T) {
	truth := []VLRRoundTruth{
		{Number: 8, WinnerSide: "attacker", Outcome: "defuse"},
		{Number: 9, WinnerSide: "defender", Outcome: "detonate"},
		{Number: 10, WinnerSide: "attacker", Outcome: "time"},
	}
	estimated := []Round{
		{Number: 1, StartMs: 1_000, EndMs: 61_000, Winner: WinnerDef, ScoreAtk: 5, ScoreDef: 3},
		{Number: 2, StartMs: 61_000, EndMs: 121_000, Winner: WinnerAtk, ScoreAtk: 6, ScoreDef: 3},
		{Number: 3, StartMs: 121_000, EndMs: 181_000, ScoreAtk: 6, ScoreDef: 4},
	}

	aligned := AlignWithVLR(estimated, truth)
	if len(aligned) != 3 {
		t.Fatalf("len = %d, want 3 (the clip must not be padded or truncated)", len(aligned))
	}
	for i, got := range aligned {
		want := truth[i]
		if got.Number != want.Number {
			t.Errorf("round %d Number = %d, want %d", i, got.Number, want.Number)
		}
		if got.StartMs != estimated[i].StartMs || got.EndMs != estimated[i].EndMs {
			t.Errorf("round %d timestamps changed", i)
		}
		if got.Winner != vlrWinnerFromSide(want.WinnerSide) {
			t.Errorf("round %d Winner = %q, want %q", i, got.Winner, vlrWinnerFromSide(want.WinnerSide))
		}
		if got.Result != want.Outcome {
			t.Errorf("round %d Result = %q, want %q", i, got.Result, want.Outcome)
		}
	}
}

func TestAlignWithVLREmptyTruthKeepsEstimate(t *testing.T) {
	estimated := []Round{{Number: 1, StartMs: 0, EndMs: 10, Winner: WinnerAtk}}
	aligned := AlignWithVLR(estimated, nil)
	if len(aligned) != 1 || aligned[0].Winner != WinnerAtk {
		t.Fatalf("AlignWithVLR without truth = %+v, want the estimate unchanged", aligned)
	}
}
