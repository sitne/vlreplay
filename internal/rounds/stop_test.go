package rounds

import (
	"math"
	"testing"
)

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

// TestGuardContinuesIntoOvertimeAndStopsOnWinByTwo pins unbounded overtime:
// 12-12 -> 13-12 continues, 14-12 ends; 24-24 -> 25-24 continues, 26-24 ends.
func TestGuardContinuesIntoOvertimeAndStopsOnWinByTwo(t *testing.T) {
	t.Run("12-12 to 14-12", func(t *testing.T) {
		var (
			observations []Observation
			tMs          int64
		)
		observations = addRound(observations, &tMs, 12, 12, WinnerAtk)
		if stop, ok := feedGuard(t, observations, StopOptions{}); ok {
			t.Fatalf("guard stopped at 13-12 overtime: %+v", stop)
		}
		observations = addRound(observations, &tMs, 13, 12, WinnerAtk)
		stop, ok := feedGuard(t, observations, StopOptions{})
		if !ok || stop.Reason != StopReasonScore {
			t.Fatalf("guard did not stop at 14-12: %+v, %v", stop, ok)
		}
		if want := firstObservationWithScore(observations, 14); stop.TMs != want {
			t.Errorf("stop TMs = %d, want the first 14-score observation %d", stop.TMs, want)
		}
	})

	t.Run("24-24 to 26-24", func(t *testing.T) {
		var (
			observations []Observation
			tMs          int64
		)
		observations = addRound(observations, &tMs, 24, 24, WinnerAtk)
		if stop, ok := feedGuard(t, observations, StopOptions{}); ok {
			t.Fatalf("guard stopped at 25-24 overtime: %+v", stop)
		}
		observations = addRound(observations, &tMs, 25, 24, WinnerAtk)
		stop, ok := feedGuard(t, observations, StopOptions{})
		if !ok || stop.Reason != StopReasonScore {
			t.Fatalf("guard did not stop at 26-24: %+v, %v", stop, ok)
		}
		if want := firstObservationWithScore(observations, 26); stop.TMs != want {
			t.Errorf("stop TMs = %d, want the first 26-score observation %d", stop.TMs, want)
		}
	})
}

// readableOutage builds a readable prefix at one observation per second
// followed by count unreadable observations, one second apart. The prefix holds
// the given score.
func readableOutage(prefix, atk, def, count int) []Observation {
	return readableOutageStep(prefix, atk, def, count, 1000)
}

// readableOutageStep is readableOutage on a custom frame interval.
func readableOutageStep(prefix, atk, def, count int, stepMs int64) []Observation {
	var (
		observations []Observation
		tMs          int64
	)
	for i := 0; i < prefix; i++ {
		observations = append(observations, observation(tMs, 100-i, atk, def, false))
		tMs += stepMs
	}
	for i := 0; i < count; i++ {
		observations = append(observations, Observation{TMs: tMs})
		tMs += stepMs
	}
	return observations
}

// TestGuardKeepsRunningThroughATacticalTimeout is the regression this guard was
// recalibrated for: a timeout hides the timer and the score for about 30
// seconds, which must not end the analysis while the score is still undecided.
func TestGuardKeepsRunningThroughATacticalTimeout(t *testing.T) {
	// Twice the timeout: still far short of the 90-second threshold.
	observations := readableOutage(5, 6, 4, 2*30)
	if stop, ok := feedGuard(t, observations, StopOptions{FPS: 1}); ok {
		t.Fatalf("guard stopped inside a tactical timeout: %+v", stop)
	}
}

// TestGuardStopsAfterALongHUDOutage covers the real post-match screen: once the
// HUD has been gone for the 90-second threshold, the analysis ends at the last
// readable frame even when the score never came back.
func TestGuardStopsAfterALongHUDOutage(t *testing.T) {
	short := readableOutage(5, 6, 4, DefaultHUDOutageFrames-1)
	if stop, ok := feedGuard(t, short, StopOptions{FPS: 1}); ok {
		t.Fatalf("guard stopped one frame before %d: %+v", DefaultHUDOutageFrames, stop)
	}

	observations := readableOutage(5, 6, 4, DefaultHUDOutageFrames)
	stop, ok := feedGuard(t, observations, StopOptions{FPS: 1})
	if !ok {
		t.Fatalf("guard did not stop at %d unreadable frames", DefaultHUDOutageFrames)
	}
	if stop.Reason != StopReasonHUDMissing {
		t.Errorf("reason = %q, want %q", stop.Reason, StopReasonHUDMissing)
	}
	if want := lastReadableObservation(observations); stop.TMs != want {
		t.Errorf("stop TMs = %d, want the last readable frame %d", stop.TMs, want)
	}
}

// TestGuardStopsOnThePostMatchScreenAfterTheDecidingScore pins the short run:
// once the score reached the win target no timeout can follow, so the match ends
// at the post-match screen much sooner. Overtime needs its own target, so 30
// seconds at 12-12 is still not evidence of the end.
func TestGuardStopsOnThePostMatchScreenAfterTheDecidingScore(t *testing.T) {
	short := readableOutage(5, 13, 11, DefaultDecidedHUDOutageFrames-1)
	if stop, ok := feedGuard(t, short, StopOptions{FPS: 1}); ok {
		t.Fatalf("guard stopped one frame before the decided run: %+v", stop)
	}

	observations := readableOutage(5, 13, 11, DefaultDecidedHUDOutageFrames)
	stop, ok := feedGuard(t, observations, StopOptions{FPS: 1})
	if !ok {
		t.Fatal("guard did not stop after the deciding score")
	}
	if stop.Reason != StopReasonHUDMissing {
		t.Errorf("reason = %q, want %q", stop.Reason, StopReasonHUDMissing)
	}
	if want := lastReadableObservation(observations); stop.TMs != want {
		t.Errorf("stop TMs = %d, want the last readable frame %d", stop.TMs, want)
	}

	if stop, ok := feedGuard(t, readableOutage(5, 12, 12, DefaultDecidedHUDOutageFrames), StopOptions{FPS: 1}); ok {
		t.Fatalf("guard stopped at 12-12 before the overtime target: %+v", stop)
	}
	if stop, ok := feedGuard(t, readableOutage(5, 14, 12, DefaultDecidedHUDOutageFrames), StopOptions{FPS: 1}); !ok || stop.Reason != StopReasonHUDMissing {
		t.Fatalf("guard did not stop after the overtime score: %+v, %v", stop, ok)
	}
	if stop, ok := feedGuard(t, readableOutage(5, 25, 24, DefaultDecidedHUDOutageFrames), StopOptions{FPS: 1}); ok {
		t.Fatalf("guard stopped at 25-24 before the win-by-two target: %+v", stop)
	}
}

// TestGuardNeedsTheFullOutageInWallTime covers a rate higher than the one the
// frames really use: 90 observations at 500 ms are only 45 seconds, so the
// default threshold must still wait for the 90 seconds a timeout cannot reach.
func TestGuardNeedsTheFullOutageInWallTime(t *testing.T) {
	if stop, ok := feedGuard(t, readableOutageStep(5, 6, 4, DefaultHUDOutageFrames, 500), StopOptions{FPS: 1}); ok {
		t.Fatalf("guard stopped after 45 seconds of the default window: %+v", stop)
	}
	if _, ok := feedGuard(t, readableOutageStep(5, 6, 4, 2*DefaultHUDOutageFrames, 500), StopOptions{FPS: 1}); !ok {
		t.Fatal("guard did not stop after 90 seconds of wall time")
	}
}

// TestGuardScalesTheHUDOutageWithFPS pins the fps proportionality: the same 90
// observations are 90 seconds at 1 fps but only half the window at 2 fps.
func TestGuardScalesTheHUDOutageWithFPS(t *testing.T) {
	observations := readableOutage(5, 6, 4, DefaultHUDOutageFrames)
	if stop, ok := feedGuard(t, observations, StopOptions{FPS: 2}); ok {
		t.Fatalf("2 fps stopped at half the 90-second window: %+v", stop)
	}
	if _, ok := feedGuard(t, observations, StopOptions{FPS: 1}); !ok {
		t.Fatal("1 fps did not stop at the 90-second window")
	}
}

// TestGuardHUDOutageFramesFollowFPS checks the frame count the threshold turns
// into, including the unusable rates that fall back to the 1 fps default.
func TestGuardHUDOutageFramesFollowFPS(t *testing.T) {
	cases := []struct {
		fps  float64
		want int
	}{
		{0, DefaultHUDOutageFrames},
		{-1, DefaultHUDOutageFrames},
		{1, 90},
		{2, 180},
		{2.5, 225},
		{math.NaN(), DefaultHUDOutageFrames},
		{math.Inf(1), DefaultHUDOutageFrames},
	}
	for _, tc := range cases {
		if got := normalizeHUDOutage(0, tc.fps); got != tc.want {
			t.Errorf("normalizeHUDOutage(0, %v) = %d, want %d", tc.fps, got, tc.want)
		}
	}
	if got := normalizeHUDOutage(7, 2); got != 7 {
		t.Errorf("explicit frames = %d, want 7", got)
	}
	if got := normalizeHUDOutage(-1, 2); got != -1 {
		t.Errorf("disabled frames = %d, want -1", got)
	}
	if got := normalizeHUDOutage(0, 1e18); got != maxHUDOutageFrames {
		t.Errorf("absurd rate frames = %d, want the %d cap", got, maxHUDOutageFrames)
	}
}

// TestGuardHUDOutageNeedsAReadablePrefix keeps a stream that never showed a HUD
// from ending at its first frame: there is no match frame to keep.
func TestGuardHUDOutageNeedsAReadablePrefix(t *testing.T) {
	var observations []Observation
	for i := 0; i < DefaultHUDOutageFrames+5; i++ {
		observations = append(observations, Observation{TMs: int64(i) * 1000})
	}
	if stop, ok := feedGuard(t, observations, StopOptions{FPS: 1}); ok {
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
