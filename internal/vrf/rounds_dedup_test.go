package vrf

import (
	"testing"

	"github.com/sitne/vlreplay/internal/replay"
)

func phaseField(tMs, phase int64) FieldRow {
	return FieldRow{TimeMs: tMs, FieldName: "MulticastSetPhase.NewPhase", ValueI64: &phase}
}

// TestExtractRoundsRejectsZeroLengthRounds pins the two guards that keep a
// duplicate phase-2 row (or an export that lost its closing phase) from
// producing endMs == resetMs: replay.Validate refuses such a bundle, and a
// refused bundle used to be re-exported on every open.
func TestExtractRoundsRejectsZeroLengthRounds(t *testing.T) {
	fields := []FieldRow{
		phaseField(0, 2),
		phaseField(1_000, 3),
		phaseField(3_000, 4),
		phaseField(5_000, 5),
		phaseField(20_000, 2),
		phaseField(20_000, 2), // duplicate row for the same round
		phaseField(26_000, 3),
		phaseField(28_000, 5),
	}
	rounds, _ := extractRounds(fields, nil, nil, 60_000, nil, "")
	if len(rounds) == 0 {
		t.Fatal("extractRounds produced no rounds")
	}
	for i := range rounds {
		if rounds[i].EndMs <= rounds[i].ResetMs {
			t.Errorf("round %d has reset=%d end=%d: a zero-length round fails validation",
				i, rounds[i].ResetMs, rounds[i].EndMs)
		}
	}
	// The duplicate row must not split the round it belongs to in two.
	if len(rounds) != 2 {
		t.Errorf("rounds = %d, want 2 (the duplicate phase 2 is the same round)", len(rounds))
	}
}

// TestExtractRoundsKeepsLaterRoundsApart checks the guard does not merge a
// genuine second round into the first one.
func TestExtractRoundsKeepsLaterRoundsApart(t *testing.T) {
	fields := []FieldRow{
		phaseField(0, 2),
		phaseField(1_000, 3),
		phaseField(30_000, 2),
		phaseField(31_000, 3),
	}
	rounds, _ := extractRounds(fields, nil, nil, 60_000, nil, "")
	if len(rounds) != 2 {
		t.Fatalf("rounds = %d, want 2", len(rounds))
	}
	if rounds[0].ResetMs != 0 || rounds[1].ResetMs != 30_000 {
		t.Errorf("resets = %d,%d, want 0,30000", rounds[0].ResetMs, rounds[1].ResetMs)
	}
	if rounds[0].EndMs != 30_000 {
		t.Errorf("round 0 end = %d, want the next reset 30000", rounds[0].EndMs)
	}
	if got := replay.FindRoundIndexAtTime(rounds, 30_500); got != 1 {
		t.Errorf("FindRoundIndexAtTime(30500) = %d, want round 1", got)
	}
}
