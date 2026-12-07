package rounds

import (
	"errors"
	"testing"
)

const testStepMs = int64(500)

func intPtr(value int) *int { return &value }

func observation(tMs int64, timer, atk, def int, buy bool) Observation {
	return Observation{
		TMs:        tMs,
		RoundTimer: intPtr(timer),
		ScoreAtk:   intPtr(atk),
		ScoreDef:   intPtr(def),
		BuyPhase:   buy,
	}
}

func addSeconds(dst []Observation, tMs *int64, seconds, timer, atk, def int, buy bool) []Observation {
	for i := 0; i < seconds*2; i++ {
		dst = append(dst, Observation{
			TMs:        *tMs,
			RoundTimer: intPtr(timer),
			ScoreAtk:   intPtr(atk),
			ScoreDef:   intPtr(def),
			BuyPhase:   buy,
		})
		*tMs += testStepMs
	}
	return dst
}

// addCountdown appends seconds seconds of a timer counting down from from, two
// samples per second.
func addCountdown(dst []Observation, tMs *int64, from, seconds, atk, def int, buy bool) []Observation {
	for second := 0; second < seconds; second++ {
		dst = addSeconds(dst, tMs, 1, from-second, atk, def, buy)
	}
	return dst
}

// addRound appends one synthetic round: a two-second buy phase, four seconds of
// live countdown and a score increase held for three seconds. The next round
// starts at the returned position.
func addRound(dst []Observation, tMs *int64, atk, def int, winner string) []Observation {
	dst = addCountdown(dst, tMs, 100, 2, atk, def, true)
	dst = addCountdown(dst, tMs, 98, 4, atk, def, false)
	nextAtk, nextDef := atk, def
	switch winner {
	case WinnerAtk:
		nextAtk++
	case WinnerDef:
		nextDef++
	}
	return addCountdown(dst, tMs, 94, 3, nextAtk, nextDef, false)
}

func addTimerSeconds(dst []Observation, tMs *int64, timer, seconds int) []Observation {
	for i := 0; i < seconds*2; i++ {
		dst = append(dst, Observation{TMs: *tMs, RoundTimer: intPtr(timer)})
		*tMs += testStepMs
	}
	return dst
}

func addTimerCountdown(dst []Observation, tMs *int64, from, seconds int) []Observation {
	for second := 0; second < seconds; second++ {
		dst = addTimerSeconds(dst, tMs, from-second, 1)
	}
	return dst
}

func addBuySeconds(dst []Observation, tMs *int64, seconds int, buy bool) []Observation {
	for i := 0; i < seconds*2; i++ {
		dst = append(dst, Observation{TMs: *tMs, BuyPhase: buy})
		*tMs += testStepMs
	}
	return dst
}

func requireRounds(t *testing.T, got, want []Round) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d rounds, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("round %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	// The segmentation must be contiguous: the next round starts where the
	// previous one ended.
	for i := 1; i < len(got); i++ {
		if got[i].StartMs != got[i-1].EndMs {
			t.Errorf("round %d starts at %d, previous round ended at %d", i, got[i].StartMs, got[i-1].EndMs)
		}
	}
}

func TestSegmentsFromTimerAndScore(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	observations = addRound(observations, &tMs, 0, 0, WinnerAtk)
	observations = addRound(observations, &tMs, 1, 0, WinnerDef)
	observations = addRound(observations, &tMs, 1, 1, WinnerAtk)

	got, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	want := []Round{
		{Number: 1, StartMs: 0, EndMs: 9000, Winner: WinnerAtk, ScoreAtk: 1, ScoreDef: 0, Confidence: 1},
		{Number: 2, StartMs: 9000, EndMs: 18000, Winner: WinnerDef, ScoreAtk: 1, ScoreDef: 1, Confidence: 1},
		{Number: 3, StartMs: 18000, EndMs: 26500, Winner: WinnerAtk, ScoreAtk: 2, ScoreDef: 1, Confidence: 1},
	}
	requireRounds(t, got, want)
}

func TestVoteAbsorbsSingleFrameNoise(t *testing.T) {
	t.Run("timer", func(t *testing.T) {
		var (
			observations []Observation
			tMs          int64
		)
		observations = addTimerCountdown(observations, &tMs, 100, 30)
		// Frame 20 is the first sample of the 0:30 display second (90). Replace
		// one frame with an impossible upward value; a naive monotonic check
		// would report a round reset here.
		observations[20].RoundTimer = intPtr(120)

		got, err := Estimate(observations, Options{})
		if err != nil {
			t.Fatalf("Estimate: %v", err)
		}
		want := []Round{
			{Number: 1, StartMs: 0, EndMs: 29500, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3},
		}
		requireRounds(t, got, want)
	})

	t.Run("score", func(t *testing.T) {
		var (
			observations []Observation
			tMs          int64
		)
		observations = addRound(observations, &tMs, 0, 0, WinnerAtk)
		observations = addRound(observations, &tMs, 1, 0, WinnerDef)
		found := false
		for i := range observations {
			if observations[i].TMs == 14500 {
				observations[i].ScoreAtk = intPtr(5)
				observations[i].ScoreDef = intPtr(5)
				found = true
			}
		}
		if !found {
			t.Fatal("test setup did not find the frame to corrupt")
		}

		got, err := Estimate(observations, Options{})
		if err != nil {
			t.Fatalf("Estimate: %v", err)
		}
		want := []Round{
			{Number: 1, StartMs: 0, EndMs: 9000, Winner: WinnerAtk, ScoreAtk: 1, ScoreDef: 0, Confidence: 1},
			{Number: 2, StartMs: 9000, EndMs: 17500, Winner: WinnerDef, ScoreAtk: 1, ScoreDef: 1, Confidence: 1},
		}
		requireRounds(t, got, want)
	})
}

func TestTimerResetAndZeroPause(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	observations = addTimerCountdown(observations, &tMs, 100, 20) // 0..19.5s
	observations = addTimerSeconds(observations, &tMs, 0, 3)      // 20..22.5s
	observations = addTimerCountdown(observations, &tMs, 100, 10) // 23..32.5s

	got, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	want := []Round{
		{Number: 1, StartMs: 0, EndMs: 23000, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3},
		{Number: 2, StartMs: 23000, EndMs: 32500, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3},
	}
	requireRounds(t, got, want)
}

func TestBuyPhaseOnly(t *testing.T) {
	t.Run("rounds", func(t *testing.T) {
		var (
			observations []Observation
			tMs          int64
		)
		observations = addBuySeconds(observations, &tMs, 3, true)
		observations = addBuySeconds(observations, &tMs, 2, false)
		observations = addBuySeconds(observations, &tMs, 3, true)
		observations = addBuySeconds(observations, &tMs, 2, false)
		observations = addBuySeconds(observations, &tMs, 3, true)
		observations = addBuySeconds(observations, &tMs, 2, false)

		got, err := Estimate(observations, Options{})
		if err != nil {
			t.Fatalf("Estimate: %v", err)
		}
		want := []Round{
			{Number: 1, StartMs: 0, EndMs: 5000, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3},
			{Number: 2, StartMs: 5000, EndMs: 10000, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3},
			{Number: 3, StartMs: 10000, EndMs: 14500, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3},
		}
		requireRounds(t, got, want)
	})

	t.Run("leading non-round prefix is dropped", func(t *testing.T) {
		var (
			observations []Observation
			tMs          int64
		)
		observations = addBuySeconds(observations, &tMs, 2, false)
		observations = addBuySeconds(observations, &tMs, 3, true)
		observations = addBuySeconds(observations, &tMs, 2, false)
		observations = addBuySeconds(observations, &tMs, 3, true)
		observations = addBuySeconds(observations, &tMs, 2, false)
		observations = addBuySeconds(observations, &tMs, 3, true)
		observations = addBuySeconds(observations, &tMs, 2, false)

		got, err := Estimate(observations, Options{})
		if err != nil {
			t.Fatalf("Estimate: %v", err)
		}
		want := []Round{
			{Number: 1, StartMs: 2000, EndMs: 7000, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3},
			{Number: 2, StartMs: 7000, EndMs: 12000, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3},
			{Number: 3, StartMs: 12000, EndMs: 16500, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3},
		}
		requireRounds(t, got, want)
	})

	t.Run("one frame flicker", func(t *testing.T) {
		var (
			observations []Observation
			tMs          int64
		)
		observations = addBuySeconds(observations, &tMs, 4, true)
		observations[2].BuyPhase = false // single-frame flicker at t=1.0s
		observations = addBuySeconds(observations, &tMs, 2, false)

		got, err := Estimate(observations, Options{})
		if err != nil {
			t.Fatalf("Estimate: %v", err)
		}
		want := []Round{
			{Number: 1, StartMs: 0, EndMs: 5500, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3},
		}
		requireRounds(t, got, want)
	})
}

func TestMissingObservations(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	observations = addRound(observations, &tMs, 0, 0, WinnerAtk)
	observations = addRound(observations, &tMs, 1, 0, WinnerDef)
	observations = addRound(observations, &tMs, 1, 1, WinnerAtk)

	for i := 0; i < len(observations); i += 5 {
		observations[i].RoundTimer = nil
	}
	for i := 0; i < len(observations); i += 7 {
		observations[i].ScoreAtk = nil
		observations[i].ScoreDef = nil
	}

	// Drop a two-second hole inside the second round's live phase. The timer
	// jumps down across it, which must not look like a reset.
	kept := observations[:0]
	for _, observation := range observations {
		if observation.TMs >= 12000 && observation.TMs < 14000 {
			continue
		}
		kept = append(kept, observation)
	}
	observations = kept

	// A row with no HUD values only extends the final round's end.
	observations = append(observations, Observation{TMs: 27000})

	got, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	want := []Round{
		{Number: 1, StartMs: 0, EndMs: 9000, Winner: WinnerAtk, ScoreAtk: 1, ScoreDef: 0, Confidence: 1},
		{Number: 2, StartMs: 9000, EndMs: 18000, Winner: WinnerDef, ScoreAtk: 1, ScoreDef: 1, Confidence: 1},
		{Number: 3, StartMs: 18000, EndMs: 27000, Winner: WinnerAtk, ScoreAtk: 2, ScoreDef: 1, Confidence: 1},
	}
	requireRounds(t, got, want)
}

func TestEmptyInput(t *testing.T) {
	for _, observations := range [][]Observation{
		nil,
		{},
		{{TMs: 0}, {TMs: 500}, {TMs: 1000}},
	} {
		got, err := Estimate(observations, Options{})
		if err != nil {
			t.Fatalf("Estimate: %v", err)
		}
		if len(got) != 0 {
			t.Errorf("Estimate(%v) = %+v, want no rounds", observations, got)
		}
	}

	segmenter, err := New(Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if got := segmenter.Segments(); got != nil {
		t.Errorf("empty Segmenter.Segments() = %+v, want nil", got)
	}
}

func TestOvertime(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	atk, def := 10, 10
	winners := []string{WinnerAtk, WinnerDef, WinnerAtk, WinnerDef, WinnerAtk, WinnerDef, WinnerAtk}
	for _, winner := range winners {
		observations = addRound(observations, &tMs, atk, def, winner)
		if winner == WinnerAtk {
			atk++
		} else {
			def++
		}
	}

	got, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	want := []Round{
		{Number: 21, StartMs: 0, EndMs: 9000, Winner: WinnerAtk, ScoreAtk: 11, ScoreDef: 10, Confidence: 1},
		{Number: 22, StartMs: 9000, EndMs: 18000, Winner: WinnerDef, ScoreAtk: 11, ScoreDef: 11, Confidence: 1},
		{Number: 23, StartMs: 18000, EndMs: 27000, Winner: WinnerAtk, ScoreAtk: 12, ScoreDef: 11, Confidence: 1},
		{Number: 24, StartMs: 27000, EndMs: 36000, Winner: WinnerDef, ScoreAtk: 12, ScoreDef: 12, Confidence: 1},
		{Number: 25, StartMs: 36000, EndMs: 45000, Winner: WinnerAtk, ScoreAtk: 13, ScoreDef: 12, Confidence: 1},
		{Number: 26, StartMs: 45000, EndMs: 54000, Winner: WinnerDef, ScoreAtk: 13, ScoreDef: 13, Confidence: 1},
		{Number: 27, StartMs: 54000, EndMs: 62500, Winner: WinnerAtk, ScoreAtk: 14, ScoreDef: 13, Confidence: 1},
	}
	requireRounds(t, got, want)
	if got[4].Number != 25 {
		t.Fatalf("first overtime round number = %d, want 25", got[4].Number)
	}
}

func TestScoreJumpDoesNotFabricateRounds(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	observations = addCountdown(observations, &tMs, 100, 2, 0, 0, true)
	observations = addCountdown(observations, &tMs, 98, 2, 0, 0, false)
	observations = addCountdown(observations, &tMs, 96, 3, 2, 0, false)

	got, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	want := []Round{
		{Number: 2, StartMs: 0, EndMs: 6500, Winner: WinnerAtk, ScoreAtk: 2, ScoreDef: 0, Confidence: 0.7},
	}
	requireRounds(t, got, want)
}

func TestScoreOnlyUsesScoreBoundaries(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	addScore := func(seconds, atk, def int) {
		for i := 0; i < seconds*2; i++ {
			observations = append(observations, Observation{
				TMs:      tMs,
				ScoreAtk: intPtr(atk),
				ScoreDef: intPtr(def),
			})
			tMs += testStepMs
		}
	}
	addScore(2, 0, 0)
	addScore(2, 1, 0)
	addScore(2, 1, 1)
	addScore(2, 2, 1)

	got, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	want := []Round{
		{Number: 1, StartMs: 0, EndMs: 2000, Winner: WinnerAtk, ScoreAtk: 1, ScoreDef: 0, Confidence: 0.4},
		{Number: 2, StartMs: 2000, EndMs: 4000, Winner: WinnerDef, ScoreAtk: 1, ScoreDef: 1, Confidence: 0.5},
		{Number: 3, StartMs: 4000, EndMs: 7500, Winner: WinnerAtk, ScoreAtk: 2, ScoreDef: 1, Confidence: 0.5},
	}
	requireRounds(t, got, want)
}

func TestScoreEventFrom(t *testing.T) {
	tests := []struct {
		name       string
		accepted   scorePair
		value      scorePair
		wantOK     bool
		wantWinner string
		wantConf   float64
	}{
		{"attacker single", scorePair{atk: 5, def: 3}, scorePair{atk: 6, def: 3}, true, WinnerAtk, 1.0},
		{"defender single", scorePair{atk: 5, def: 3}, scorePair{atk: 5, def: 4}, true, WinnerDef, 1.0},
		{"attacker jump", scorePair{atk: 5, def: 3}, scorePair{atk: 7, def: 3}, true, WinnerAtk, 0.7},
		{"defender jump", scorePair{atk: 5, def: 3}, scorePair{atk: 5, def: 5}, true, WinnerDef, 0.7},
		{"both sides", scorePair{atk: 5, def: 3}, scorePair{atk: 6, def: 4}, true, "", 0.5},
		{"regression", scorePair{atk: 5, def: 3}, scorePair{atk: 4, def: 3}, false, "", 0},
		{"one side regression", scorePair{atk: 5, def: 3}, scorePair{atk: 6, def: 2}, false, "", 0},
		{"no change", scorePair{atk: 5, def: 3}, scorePair{atk: 5, def: 3}, false, "", 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			event, ok := scoreEventFrom(voteUpdate[scorePair]{
				Value:     test.value,
				Confirmed: true,
				Changed:   true,
				AtMs:      1000,
			}, test.accepted)
			if ok != test.wantOK {
				t.Fatalf("scoreEventFrom ok = %v, want %v", ok, test.wantOK)
			}
			if !ok {
				return
			}
			if event.winner != test.wantWinner || event.confidence != test.wantConf {
				t.Errorf("scoreEventFrom = winner %q confidence %v, want %q %v",
					event.winner, event.confidence, test.wantWinner, test.wantConf)
			}
			if event.atk != test.value.atk || event.def != test.value.def || event.tMs != 1000 {
				t.Errorf("scoreEventFrom = %+v, want score %+v at 1000ms", event, test.value)
			}
		})
	}
}

func TestBuyCountdownTimerDoesNotSplit(t *testing.T) {
	// The broadcast timer can count the buy phase down from 0:30 and then
	// restart at 1:40 for the live round. Both are timer resets; only the buy
	// rising edge is a round start.
	var (
		observations []Observation
		tMs          int64
	)
	addPhase := func(seconds, from int, buy bool, atk, def int) {
		for second := 0; second < seconds; second++ {
			for i := 0; i < 2; i++ {
				observations = append(observations, observation(tMs, from-second, atk, def, buy))
				tMs += testStepMs
			}
		}
	}
	addRound := func(atk, def int, winner string) {
		addPhase(2, 30, true, atk, def)
		addPhase(4, 100, false, atk, def)
		nextAtk, nextDef := atk, def
		if winner == WinnerAtk {
			nextAtk++
		} else {
			nextDef++
		}
		addPhase(3, 96, false, nextAtk, nextDef)
	}
	addRound(0, 0, WinnerAtk)
	addRound(1, 0, WinnerDef)

	got, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	want := []Round{
		{Number: 1, StartMs: 0, EndMs: 9000, Winner: WinnerAtk, ScoreAtk: 1, ScoreDef: 0, Confidence: 1},
		{Number: 2, StartMs: 9000, EndMs: 17500, Winner: WinnerDef, ScoreAtk: 1, ScoreDef: 1, Confidence: 1},
	}
	requireRounds(t, got, want)
}

func TestTimerResetInsideRoundDoesNotSplitWhenBuyPhaseIsPresent(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	observations = addRound(observations, &tMs, 0, 0, WinnerAtk)
	observations = addRound(observations, &tMs, 1, 0, WinnerDef)
	observations = addRound(observations, &tMs, 1, 1, WinnerAtk)

	// Round two's live timer jumps to 100 for one display second, then resumes.
	// The reset is real HUD noise (the timer restarts at the barrier drop), not
	// a round start; because buy rising edges exist it must be ignored.
	for i := range observations {
		if observations[i].TMs == 12000 || observations[i].TMs == 12500 {
			observations[i].RoundTimer = intPtr(100)
		}
	}

	got, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	want := []Round{
		{Number: 1, StartMs: 0, EndMs: 9000, Winner: WinnerAtk, ScoreAtk: 1, ScoreDef: 0, Confidence: 1},
		{Number: 2, StartMs: 9000, EndMs: 18000, Winner: WinnerDef, ScoreAtk: 1, ScoreDef: 1, Confidence: 1},
		{Number: 3, StartMs: 18000, EndMs: 26500, Winner: WinnerAtk, ScoreAtk: 2, ScoreDef: 1, Confidence: 1},
	}
	requireRounds(t, got, want)
}

func TestVoteWindow(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	observations = addRound(observations, &tMs, 0, 0, WinnerAtk)
	observations = addRound(observations, &tMs, 1, 0, WinnerDef)

	got, err := Estimate(observations, Options{VoteWindow: 5})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	want := []Round{
		{Number: 1, StartMs: 0, EndMs: 9000, Winner: WinnerAtk, ScoreAtk: 1, ScoreDef: 0, Confidence: 1},
		{Number: 2, StartMs: 9000, EndMs: 17500, Winner: WinnerDef, ScoreAtk: 1, ScoreDef: 1, Confidence: 1},
	}
	requireRounds(t, got, want)
}

func TestNewRejectsInvalidVoteWindow(t *testing.T) {
	for _, window := range []int{-1, 1, 2, 6, 10} {
		if _, err := New(Options{VoteWindow: window}); !errors.Is(err, ErrVoteWindow) {
			t.Errorf("New(VoteWindow=%d) error = %v, want ErrVoteWindow", window, err)
		}
	}
	for _, window := range []int{0, MinVoteWindow, 4, MaxVoteWindow} {
		if _, err := New(Options{VoteWindow: window}); err != nil {
			t.Errorf("New(VoteWindow=%d) = %v, want no error", window, err)
		}
	}
}

func TestObserveRejectsOutOfOrderObservations(t *testing.T) {
	segmenter, err := New(Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := segmenter.Observe(Observation{TMs: 1000}); err != nil {
		t.Fatalf("Observe(1000): %v", err)
	}
	if err := segmenter.Observe(Observation{TMs: 999}); !errors.Is(err, ErrObservationOrder) {
		t.Fatalf("Observe(999) error = %v, want ErrObservationOrder", err)
	}
	// A rejected observation must not change the accepted timeline.
	if err := segmenter.Observe(Observation{TMs: 1000}); err != nil {
		t.Fatalf("Observe(1000) after rejection: %v", err)
	}

	if _, err := Estimate([]Observation{{TMs: 1000}, {TMs: 999}}, Options{}); !errors.Is(err, ErrObservationOrder) {
		t.Fatalf("Estimate(out of order) error = %v, want ErrObservationOrder", err)
	}
}

func TestEstimatePreservesInitialScoreOnFirstRoundWithoutScoreEvent(t *testing.T) {
	i := func(v int) *int { return &v }
	obs := []Observation{
		{TMs: 0, BuyPhase: true, RoundTimer: i(29), ScoreAtk: i(0), ScoreDef: i(0)},
		{TMs: 500, BuyPhase: true, RoundTimer: i(29), ScoreAtk: i(0), ScoreDef: i(0)},
		{TMs: 1000, BuyPhase: true, RoundTimer: i(28), ScoreAtk: i(0), ScoreDef: i(0)},
		{TMs: 30000, BuyPhase: false, RoundTimer: i(100), ScoreAtk: i(0), ScoreDef: i(0)},
		{TMs: 30500, BuyPhase: false, RoundTimer: i(100), ScoreAtk: i(0), ScoreDef: i(0)},
		{TMs: 31000, BuyPhase: false, RoundTimer: i(99), ScoreAtk: i(0), ScoreDef: i(0)},
		{TMs: 90000, BuyPhase: true, RoundTimer: i(29), ScoreAtk: i(0), ScoreDef: i(0)},
		{TMs: 90500, BuyPhase: true, RoundTimer: i(29), ScoreAtk: i(0), ScoreDef: i(0)},
		{TMs: 91000, BuyPhase: true, RoundTimer: i(28), ScoreAtk: i(0), ScoreDef: i(0)},
		{TMs: 150000, BuyPhase: false, RoundTimer: i(40), ScoreAtk: i(1), ScoreDef: i(0)},
		{TMs: 150500, BuyPhase: false, RoundTimer: i(40), ScoreAtk: i(1), ScoreDef: i(0)},
		{TMs: 151000, BuyPhase: false, RoundTimer: i(39), ScoreAtk: i(1), ScoreDef: i(0)},
	}
	got, err := Estimate(obs, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if len(got) < 2 {
		t.Fatalf("got %d rounds, want >= 2: %+v", len(got), got)
	}
	if got[0].Number != 1 || got[0].ScoreAtk != 0 || got[0].ScoreDef != 0 {
		t.Fatalf("R1 = %+v, want Number=1 Score=0-0", got[0])
	}
}

func TestEstimateSplitsLongGluedSpanOnTimerReset(t *testing.T) {
	i := func(v int) *int { return &v }
	var obs []Observation
	for step := 0; step <= 440; step++ {
		tMs := int64(step) * 500
		sec := step / 2
		buy := (sec >= 2 && sec < 15)
		timer := 100 - (sec - 15)
		if sec < 15 {
			timer = 29 - sec
		} else if sec >= 115 {
			timer = 100 - (sec - 115)
		}
		if timer < 0 {
			timer = 0
		}
		obs = append(obs, Observation{
			TMs:        tMs,
			BuyPhase:   buy,
			RoundTimer: i(timer),
			ScoreAtk:   i(0),
			ScoreDef:   i(0),
		})
	}
	got, err := Estimate(obs, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if len(got) < 2 {
		t.Fatalf("expected long 220s span to split on timer reset, got %d round(s): %+v", len(got), got)
	}
}

func TestIgnoresShortTimerNoiseSplits(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	observations = addTimerCountdown(observations, &tMs, 95, 10)
	observations = addTimerSeconds(observations, &tMs, 90, 2) // +5s OCR jitter (<12s jump)
	observations = addTimerCountdown(observations, &tMs, 85, 8)
	observations = addTimerSeconds(observations, &tMs, 100, 2) // <20s from start, no score change
	observations = addTimerCountdown(observations, &tMs, 98, 25)

	got, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d rounds, want 1 (noise splits should be ignored): %+v", len(got), got)
	}
}
