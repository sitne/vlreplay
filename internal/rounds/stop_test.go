package rounds

import "testing"

// feedGuard feeds every observation to a new guard and returns its decision.
func feedGuard(t *testing.T, observations []Observation, options StopOptions) (Stop, bool) {
	t.Helper()
	guard, err := NewGuard(options)
	if err != nil {
		t.Fatalf("NewGuard: %v", err)
	}
	for _, observation := range observations {
		guard.Observe(observation)
	}
	return guard.Stopped()
}

// firstObservationWithScore is the timestamp of the first observation whose
// attacker score is atk.
func firstObservationWithScore(observations []Observation, atk int) int64 {
	for _, observation := range observations {
		if observation.ScoreAtk != nil && *observation.ScoreAtk == atk {
			return observation.TMs
		}
	}
	return -1
}

// lastReadableObservation is the timestamp of the last observation that carried
// a HUD field.
func lastReadableObservation(observations []Observation) int64 {
	var last int64
	for _, observation := range observations {
		if observation.RoundTimer != nil || observation.ScoreAtk != nil || observation.ScoreDef != nil {
			last = observation.TMs
		}
	}
	return last
}

// TestGuardStopsAtTheRegulationScore covers the 13th win: the guard decides the
// map on the score increase that reaches it, and stops at that observation.
func TestGuardStopsAtTheRegulationScore(t *testing.T) {
	observations := regulationObservations(t, 13)
	stop, ok := feedGuard(t, observations, StopOptions{})
	if !ok {
		t.Fatal("guard did not stop at 13 wins")
	}
	if stop.Reason != StopReasonScore {
		t.Errorf("reason = %q, want %q", stop.Reason, StopReasonScore)
	}
	if want := firstObservationWithScore(observations, 13); stop.TMs != want {
		t.Errorf("stop TMs = %d, want the first 13-score observation %d", stop.TMs, want)
	}
}

// TestGuardKeepsAnalyzingBeforeTheRegulationScore pins that 12 wins are not a
// decided map.
func TestGuardKeepsAnalyzingBeforeTheRegulationScore(t *testing.T) {
	if stop, ok := feedGuard(t, regulationObservations(t, 12), StopOptions{}); ok {
		t.Fatalf("guard stopped at 12 wins: %+v", stop)
	}
}

// regulationObservations builds count complete rounds won by the attacker.
func regulationObservations(t *testing.T, count int) []Observation {
	t.Helper()
	var (
		observations []Observation
		tMs          int64
	)
	for round := 0; round < count; round++ {
		observations = addRound(observations, &tMs, round, 0, WinnerAtk)
	}
	return observations
}

// TestGuardContinuesIntoOvertimeAndStopsAtTwentyFive follows 12-12 past 13 and
// 14 wins: once both sides reached 12 the regulation score decides nothing, and
// the map runs to the overtime score.
func TestGuardContinuesIntoOvertimeAndStopsAtTwentyFive(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	atk, def := 12, 12
	// Two overtime rounds split the score (13-13), then the attacker takes one
	// more for 14-12. None of these may stop the analysis.
	observations = addRound(observations, &tMs, atk, def, WinnerAtk)
	observations = addRound(observations, &tMs, atk+1, def, WinnerDef)
	observations = addRound(observations, &tMs, atk+1, def+1, WinnerAtk)
	if stop, ok := feedGuard(t, observations, StopOptions{}); ok {
		t.Fatalf("guard stopped at 14-12 overtime: %+v", stop)
	}

	// Continue alternating until the attacker reaches 25-24.
	atk, def = 14, 13
	for atk < OvertimeWinScore {
		winner := WinnerAtk
		if (atk+def)%2 == 1 {
			winner = WinnerDef
		}
		observations = addRound(observations, &tMs, atk, def, winner)
		if winner == WinnerAtk {
			atk++
		} else {
			def++
		}
	}
	stop, ok := feedGuard(t, observations, StopOptions{})
	if !ok {
		t.Fatalf("guard did not stop at the overtime score %d-%d", atk, def)
	}
	if stop.Reason != StopReasonScore {
		t.Errorf("reason = %q, want %q", stop.Reason, StopReasonScore)
	}
	if want := firstObservationWithScore(observations, OvertimeWinScore); stop.TMs != want {
		t.Errorf("stop TMs = %d, want the first %d-score observation %d", stop.TMs, OvertimeWinScore, want)
	}
}

// TestGuardStopsAfterAHUDOutage covers the post-match screen: a run of frames
// with no timer and no score ends the analysis at the last readable frame, and
// the frame that completes the run is the one that stops it.
func TestGuardStopsAfterAHUDOutage(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	for i := 0; i < 4; i++ {
		observations = append(observations, observation(tMs, 100-i, 0, 0, i == 0))
		tMs += testStepMs
	}
	lastReadable := lastReadableObservation(observations)
	for i := 0; i < DefaultHUDOutageFrames-1; i++ {
		observations = append(observations, Observation{TMs: tMs})
		tMs += testStepMs
	}
	// One frame short of the threshold still keeps the analysis running.
	if stop, ok := feedGuard(t, observations, StopOptions{}); ok {
		t.Fatalf("guard stopped one frame before the %d-frame threshold: %+v", DefaultHUDOutageFrames, stop)
	}

	observations = append(observations, Observation{TMs: tMs})
	stop, ok := feedGuard(t, observations, StopOptions{})
	if !ok {
		t.Fatalf("guard did not stop at %d unreadable frames", DefaultHUDOutageFrames)
	}
	if stop.Reason != StopReasonHUDMissing {
		t.Errorf("reason = %q, want %q", stop.Reason, StopReasonHUDMissing)
	}
	if stop.TMs != lastReadable {
		t.Errorf("stop TMs = %d, want the last readable frame %d", stop.TMs, lastReadable)
	}
}

// TestGuardHUDOutageNeedsAReadablePrefix keeps a stream that never showed a HUD
// from ending at its first frame: there is no match frame to keep.
func TestGuardHUDOutageNeedsAReadablePrefix(t *testing.T) {
	var observations []Observation
	for i := 0; i < DefaultHUDOutageFrames+5; i++ {
		observations = append(observations, Observation{TMs: int64(i) * testStepMs})
	}
	if stop, ok := feedGuard(t, observations, StopOptions{}); ok {
		t.Fatalf("guard stopped a stream with no readable HUD: %+v", stop)
	}
}

// TestGuardHonorsTheOutageOption checks the configurable threshold and that a
// negative value disables the check.
func TestGuardHonorsTheOutageOption(t *testing.T) {
	observations := []Observation{
		observation(0, 100, 0, 0, false),
		{TMs: 500},
		{TMs: 1000},
	}
	if stop, ok := feedGuard(t, observations, StopOptions{HUDOutageFrames: 2}); !ok || stop.Reason != StopReasonHUDMissing {
		t.Fatalf("HUDOutageFrames=2: stop = %+v, ok = %v", stop, ok)
	}
	if stop, ok := feedGuard(t, observations, StopOptions{HUDOutageFrames: -1}); ok {
		t.Fatalf("HUDOutageFrames=-1 stopped: %+v", stop)
	}
}

// TestGuardRejectsInvalidVoteWindow mirrors New's validation.
func TestGuardRejectsInvalidVoteWindow(t *testing.T) {
	for _, window := range []int{-1, 1, 2, 6} {
		if _, err := NewGuard(StopOptions{VoteWindow: window}); err == nil {
			t.Errorf("NewGuard(VoteWindow=%d) = nil error", window)
		}
	}
}

// TestGuardStopsIncrementallyOnAStalledScore covers the desk while the frames
// are still being read: after the last scored round, DefaultStalledRounds buy
// edges end the stream at the first of them, which is the end of the match.
func TestGuardStopsIncrementallyOnAStalledScore(t *testing.T) {
	build := func(phantomRounds int) ([]Observation, int64) {
		var (
			observations []Observation
			tMs          int64
		)
		for round := 0; round < 4; round++ {
			observations = addRound(observations, &tMs, round, 0, WinnerAtk)
		}
		lastScoredEnd := tMs
		for round := 0; round < phantomRounds; round++ {
			observations = addRound(observations, &tMs, 4, 0, "")
		}
		return observations, lastScoredEnd
	}

	observations, lastScoredEnd := build(DefaultStalledRounds - 1)
	if stop, ok := feedGuard(t, observations, StopOptions{}); ok {
		t.Fatalf("guard stopped after %d phantom rounds: %+v", DefaultStalledRounds-1, stop)
	}

	observations, lastScoredEnd = build(DefaultStalledRounds)
	stop, ok := feedGuard(t, observations, StopOptions{})
	if !ok {
		t.Fatalf("guard did not stop after %d phantom rounds", DefaultStalledRounds)
	}
	if stop.Reason != StopReasonStalled {
		t.Errorf("reason = %q, want %q", stop.Reason, StopReasonStalled)
	}
	if stop.TMs != lastScoredEnd {
		t.Errorf("stop TMs = %d, want the last scored round's end %d", stop.TMs, lastScoredEnd)
	}
}

// TestEndOfGameStalledDesk builds a match that ends at 4-0 and is followed by
// three rounds with the same score, which is what the desk looks like to the
// segmenter: the analysis must end at the fourth round's end.
func TestEndOfGameStalledDesk(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	for round := 0; round < 4; round++ {
		observations = addRound(observations, &tMs, round, 0, WinnerAtk)
	}
	for round := 0; round < DefaultStalledRounds; round++ {
		observations = addRound(observations, &tMs, 4, 0, "")
	}
	estimated, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if len(estimated) != 4+DefaultStalledRounds {
		t.Fatalf("rounds = %d, want %d", len(estimated), 4+DefaultStalledRounds)
	}

	stop, ok := EndOfGame(nil, estimated, StopOptions{})
	if !ok {
		t.Fatal("EndOfGame found no stop")
	}
	if stop.Reason != StopReasonStalled {
		t.Errorf("reason = %q, want %q", stop.Reason, StopReasonStalled)
	}
	if want := estimated[3].EndMs; stop.TMs != want {
		t.Errorf("stop TMs = %d, want the last scored round's end %d", stop.TMs, want)
	}

	if stop, ok := EndOfGame(nil, estimated, StopOptions{StalledRounds: DefaultStalledRounds + 1}); ok {
		t.Errorf("StalledRounds=%d stopped: %+v", DefaultStalledRounds+1, stop)
	}
	if stop, ok := EndOfGame(nil, estimated, StopOptions{StalledRounds: -1}); ok {
		t.Errorf("StalledRounds=-1 stopped: %+v", stop)
	}
}

// TestEndOfGamePrefersTheEarliestStop keeps the desk from hiding an earlier
// score stall behind a later HUD outage.
func TestEndOfGamePrefersTheEarliestStop(t *testing.T) {
	early := Stop{TMs: 20_000, Reason: StopReasonHUDMissing}
	estimated := []Round{
		{Number: 1, StartMs: 0, EndMs: 5000},
		{Number: 2, StartMs: 5000, EndMs: 10_000, ScoreAtk: 1, ScoreDef: 0},
		{Number: 3, StartMs: 10_000, EndMs: 15_000, ScoreAtk: 1, ScoreDef: 0},
		{Number: 4, StartMs: 15_000, EndMs: 20_000, ScoreAtk: 1, ScoreDef: 0},
		{Number: 5, StartMs: 20_000, EndMs: 25_000, ScoreAtk: 1, ScoreDef: 0},
	}
	stop, ok := EndOfGame(&early, estimated, StopOptions{})
	if !ok || stop.TMs != 10_000 || stop.Reason != StopReasonStalled {
		t.Fatalf("EndOfGame = %+v, %v; want the earlier stalled stop at 10000", stop, ok)
	}

	earlier := Stop{TMs: 1000, Reason: StopReasonScore}
	stop, ok = EndOfGame(&earlier, estimated, StopOptions{})
	if !ok || stop != earlier {
		t.Fatalf("EndOfGame = %+v, %v; want the earlier score stop", stop, ok)
	}
}

// TestEndOfGameWithoutAScoreReference leaves a stream alone when no round ever
// changed the score: there is nothing that says where the match ended.
func TestEndOfGameWithoutAScoreReference(t *testing.T) {
	estimated := []Round{
		{Number: 1, StartMs: 0, EndMs: 5000},
		{Number: 2, StartMs: 5000, EndMs: 10_000},
		{Number: 3, StartMs: 10_000, EndMs: 15_000},
		{Number: 4, StartMs: 15_000, EndMs: 20_000},
	}
	if stop, ok := EndOfGame(nil, estimated, StopOptions{}); ok {
		t.Fatalf("EndOfGame stopped without a score change: %+v", stop)
	}
}
