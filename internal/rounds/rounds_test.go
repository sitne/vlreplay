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
		{Number: 1, StartMs: 0, EndMs: 9000, Winner: WinnerAtk, ScoreAtk: 1, ScoreDef: 0, Confidence: 1, StartKind: StartBuy},
		{Number: 2, StartMs: 9000, EndMs: 18000, Winner: WinnerDef, ScoreAtk: 1, ScoreDef: 1, Confidence: 1, StartKind: StartBuy},
		{Number: 3, StartMs: 18000, EndMs: 26500, Winner: WinnerAtk, ScoreAtk: 2, ScoreDef: 1, Confidence: 1, StartKind: StartBuy},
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
			{Number: 1, StartMs: 0, EndMs: 9000, Winner: WinnerAtk, ScoreAtk: 1, ScoreDef: 0, Confidence: 1, StartKind: StartBuy},
			{Number: 2, StartMs: 9000, EndMs: 17500, Winner: WinnerDef, ScoreAtk: 1, ScoreDef: 1, Confidence: 1, StartKind: StartBuy},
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
		{Number: 2, StartMs: 23000, EndMs: 32500, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3, StartKind: StartLive},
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
			{Number: 1, StartMs: 0, EndMs: 5000, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3, StartKind: StartBuy},
			{Number: 2, StartMs: 5000, EndMs: 10000, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3, StartKind: StartBuy},
			{Number: 3, StartMs: 10000, EndMs: 14500, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3, StartKind: StartBuy},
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
			{Number: 1, StartMs: 2000, EndMs: 7000, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3, StartKind: StartBuy},
			{Number: 2, StartMs: 7000, EndMs: 12000, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3, StartKind: StartBuy},
			{Number: 3, StartMs: 12000, EndMs: 16500, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3, StartKind: StartBuy},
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
			{Number: 1, StartMs: 0, EndMs: 5500, Winner: "", ScoreAtk: 0, ScoreDef: 0, Confidence: 0.3, StartKind: StartBuy},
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
		{Number: 1, StartMs: 0, EndMs: 9000, Winner: WinnerAtk, ScoreAtk: 1, ScoreDef: 0, Confidence: 1, StartKind: StartBuy},
		{Number: 2, StartMs: 9000, EndMs: 18000, Winner: WinnerDef, ScoreAtk: 1, ScoreDef: 1, Confidence: 1, StartKind: StartBuy},
		{Number: 3, StartMs: 18000, EndMs: 27000, Winner: WinnerAtk, ScoreAtk: 2, ScoreDef: 1, Confidence: 1, StartKind: StartBuy},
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
		{Number: 21, StartMs: 0, EndMs: 9000, Winner: WinnerAtk, ScoreAtk: 11, ScoreDef: 10, Confidence: 1, StartKind: StartBuy},
		{Number: 22, StartMs: 9000, EndMs: 18000, Winner: WinnerDef, ScoreAtk: 11, ScoreDef: 11, Confidence: 1, StartKind: StartBuy},
		{Number: 23, StartMs: 18000, EndMs: 27000, Winner: WinnerAtk, ScoreAtk: 12, ScoreDef: 11, Confidence: 1, StartKind: StartBuy},
		{Number: 24, StartMs: 27000, EndMs: 36000, Winner: WinnerDef, ScoreAtk: 12, ScoreDef: 12, Confidence: 1, StartKind: StartBuy},
		{Number: 25, StartMs: 36000, EndMs: 45000, Winner: WinnerAtk, ScoreAtk: 13, ScoreDef: 12, Confidence: 1, StartKind: StartBuy},
		{Number: 26, StartMs: 45000, EndMs: 54000, Winner: WinnerDef, ScoreAtk: 13, ScoreDef: 13, Confidence: 1, StartKind: StartBuy},
		{Number: 27, StartMs: 54000, EndMs: 62500, Winner: WinnerAtk, ScoreAtk: 14, ScoreDef: 13, Confidence: 1, StartKind: StartBuy},
	}
	requireRounds(t, got, want)
	if got[4].Number != 25 {
		t.Fatalf("first overtime round number = %d, want 25", got[4].Number)
	}
}

func TestHalftimeBoundaryContract(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	atk, def := 0, 0
	for round := 0; round < 13; round++ {
		observations = addRound(observations, &tMs, atk, def, WinnerAtk)
		atk++
	}
	got, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if len(got) != 13 {
		t.Fatalf("got %d rounds, want 13: %+v", len(got), got)
	}
	for i, round := range got {
		if round.Number != i+1 {
			t.Errorf("round %d Number = %d, want %d", i, round.Number, i+1)
		}
	}
	if got[11].Number != 12 || got[12].Number != 13 {
		t.Fatalf("halftime rounds = R%d, R%d; want R12, R13", got[11].Number, got[12].Number)
	}
	if got[11].EndMs != got[12].StartMs {
		t.Errorf("R12 end %d != R13 start %d", got[11].EndMs, got[12].StartMs)
	}
	start, ok := HalftimeStartMs(got)
	if !ok {
		t.Fatal("HalftimeStartMs found no second half")
	}
	if start != got[12].StartMs {
		t.Errorf("HalftimeStartMs = %d, want R13 start %d", start, got[12].StartMs)
	}
	if HalftimeRound != OvertimeEntryScore+1 {
		t.Errorf("HalftimeRound = %d, want OvertimeEntryScore+1", HalftimeRound)
	}
	if HalftimeRound != 13 {
		t.Errorf("HalftimeRound = %d, want 13", HalftimeRound)
	}
}

func TestSideSwappedForRound(t *testing.T) {
	cases := []struct {
		round int
		want  bool
	}{
		{1, false}, {12, false},
		{13, true}, {24, true},
		{25, false}, {26, true}, {27, false}, {28, true}, {29, false}, {30, true},
	}
	for _, tc := range cases {
		if got := SideSwappedForRound(tc.round); got != tc.want {
			t.Errorf("SideSwappedForRound(%d) = %v, want %v", tc.round, got, tc.want)
		}
	}
}

func TestScoreSumAndWinnerMonotonic(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	atk, def := 0, 0
	for round := 0; round < 24; round++ {
		winner := WinnerAtk
		if round%2 == 1 {
			winner = WinnerDef
		}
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
	if len(got) != 24 {
		t.Fatalf("got %d rounds, want 24: %+v", len(got), got)
	}
	previousAtk, previousDef := 0, 0
	for i, round := range got {
		if round.Number != i+1 {
			t.Errorf("round %d Number = %d, want %d", i, round.Number, i+1)
		}
		if previousAtk+previousDef != round.Number-1 {
			t.Errorf("round %d carried score %d-%d sums to %d, want Number-1 = %d",
				i, previousAtk, previousDef, previousAtk+previousDef, round.Number-1)
		}
		if round.Winner == "" {
			t.Errorf("round %d has no winner", i)
			continue
		}
		if round.ScoreAtk+round.ScoreDef != round.Number {
			t.Errorf("round %d score %d-%d sums to %d, want Number %d",
				i, round.ScoreAtk, round.ScoreDef, round.ScoreAtk+round.ScoreDef, round.Number)
		}
		deltaAtk := round.ScoreAtk - previousAtk
		deltaDef := round.ScoreDef - previousDef
		if deltaAtk+deltaDef != 1 {
			t.Errorf("round %d score moved by %d+%d, want exactly one winner", i, deltaAtk, deltaDef)
		}
		if round.Winner == WinnerAtk && deltaAtk != 1 || round.Winner == WinnerDef && deltaDef != 1 {
			t.Errorf("round %d winner %q does not match score delta %d-%d", i, round.Winner, deltaAtk, deltaDef)
		}
		previousAtk, previousDef = round.ScoreAtk, round.ScoreDef
	}
}

func TestOvertimeWinByTwo(t *testing.T) {
	scores := []struct {
		atk, def int
		want     bool
	}{
		{13, 11, true}, {13, 12, false}, {12, 11, false}, {12, 12, false},
		{14, 12, true}, {14, 13, false},
		{24, 24, false}, {25, 24, false}, {26, 24, true},
		{30, 29, false}, {31, 29, true},
	}
	for _, tc := range scores {
		score := scorePair{atk: tc.atk, def: tc.def}
		if got := scoreWinsMap(score); got != tc.want {
			t.Errorf("scoreWinsMap(%d-%d) = %v, want %v", tc.atk, tc.def, got, tc.want)
		}
		if got := scoreDecidesMap(scoreEvent{atk: tc.atk, def: tc.def}); got != tc.want {
			t.Errorf("scoreDecidesMap(%d-%d) = %v, want %v", tc.atk, tc.def, got, tc.want)
		}
	}

	build := func(atk, def int) []Round {
		var (
			observations []Observation
			tMs          int64
		)
		observations = addRound(observations, &tMs, atk, def, WinnerAtk)
		observations = addRound(observations, &tMs, atk+1, def, WinnerAtk)
		got, err := Estimate(observations, Options{})
		if err != nil {
			t.Fatalf("Estimate(%d-%d): %v", atk, def, err)
		}
		return got
	}
	for _, start := range []scorePair{{atk: 12, def: 12}, {atk: 24, def: 24}} {
		got := build(start.atk, start.def)
		if len(got) != 2 {
			t.Fatalf("overtime from %d-%d gave %d rounds, want 2: %+v", start.atk, start.def, len(got), got)
		}
		first := scorePair{atk: got[0].ScoreAtk, def: got[0].ScoreDef}
		second := scorePair{atk: got[1].ScoreAtk, def: got[1].ScoreDef}
		if scoreWinsMap(first) {
			t.Errorf("%d-%d should continue overtime", first.atk, first.def)
		}
		if !scoreWinsMap(second) {
			t.Errorf("%d-%d should end overtime by two", second.atk, second.def)
		}
		if got[0].Number != start.atk+start.def+1 || got[1].Number != start.atk+start.def+2 {
			t.Errorf("overtime numbers = R%d, R%d; want R%d, R%d",
				got[0].Number, got[1].Number, start.atk+start.def+1, start.atk+start.def+2)
		}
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
		{Number: 2, StartMs: 0, EndMs: 6500, Winner: WinnerAtk, ScoreAtk: 2, ScoreDef: 0, Confidence: 0.7, StartKind: StartBuy},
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
		{Number: 2, StartMs: 2000, EndMs: 4000, Winner: WinnerDef, ScoreAtk: 1, ScoreDef: 1, Confidence: 0.5, StartKind: StartScore},
		{Number: 3, StartMs: 4000, EndMs: 7500, Winner: WinnerAtk, ScoreAtk: 2, ScoreDef: 1, Confidence: 0.5, StartKind: StartScore},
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
		{Number: 1, StartMs: 0, EndMs: 9000, Winner: WinnerAtk, ScoreAtk: 1, ScoreDef: 0, Confidence: 1, StartKind: StartBuy, BuyEndMs: 2000},
		{Number: 2, StartMs: 9000, EndMs: 17500, Winner: WinnerDef, ScoreAtk: 1, ScoreDef: 1, Confidence: 1, StartKind: StartBuy, BuyEndMs: 11000},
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
		{Number: 1, StartMs: 0, EndMs: 9000, Winner: WinnerAtk, ScoreAtk: 1, ScoreDef: 0, Confidence: 1, StartKind: StartBuy},
		{Number: 2, StartMs: 9000, EndMs: 18000, Winner: WinnerDef, ScoreAtk: 1, ScoreDef: 1, Confidence: 1, StartKind: StartBuy},
		{Number: 3, StartMs: 18000, EndMs: 26500, Winner: WinnerAtk, ScoreAtk: 2, ScoreDef: 1, Confidence: 1, StartKind: StartBuy},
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
		{Number: 1, StartMs: 0, EndMs: 9000, Winner: WinnerAtk, ScoreAtk: 1, ScoreDef: 0, Confidence: 1, StartKind: StartBuy},
		{Number: 2, StartMs: 9000, EndMs: 17500, Winner: WinnerDef, ScoreAtk: 1, ScoreDef: 1, Confidence: 1, StartKind: StartBuy},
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

func TestEstimateClassifiesLiveTimerResetAsStartLive(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	observations = addTimerCountdown(observations, &tMs, 100, 25)
	// The 1:40 countdown restarts at the barrier drop. Its 100 s reading is a
	// live clock, not a buy clock, so the boundary must be StartLive.
	observations = addTimerCountdown(observations, &tMs, 100, 5)

	got, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d rounds, want 2: %+v", len(got), got)
	}
	if got[0].StartKind != StartStream {
		t.Errorf("R1 StartKind = %v, want StartStream", got[0].StartKind)
	}
	if got[1].StartKind != StartLive {
		t.Fatalf("R2 StartKind = %v, want StartLive", got[1].StartKind)
	}
	if got[1].StartKind == StartBuy {
		t.Fatal("a 100 s reset was classified as a buy-phase start")
	}
	if got[1].BuyEndMs != 0 {
		t.Errorf("R2 BuyEndMs = %d, want 0 for a live start", got[1].BuyEndMs)
	}
}

func TestEstimateRecordsObservedBuyEndMs(t *testing.T) {
	const liveResetMs = int64(30_000)
	var (
		observations []Observation
		tMs          int64
	)
	// A buy clock counts down from 0:30, then the live clock restarts at 1:40
	// exactly 30 s later: that reset is the measured end of the buy phase.
	observations = addCountdown(observations, &tMs, 30, 30, 0, 0, true)
	observations = addCountdown(observations, &tMs, 100, 10, 0, 0, false)

	got, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d rounds, want 2: %+v", len(got), got)
	}
	if got[0].StartKind != StartBuy {
		t.Fatalf("R1 StartKind = %v, want StartBuy", got[0].StartKind)
	}
	if got[0].BuyEndMs != liveResetMs {
		t.Fatalf("R1 BuyEndMs = %d, want the live reset at %d", got[0].BuyEndMs, liveResetMs)
	}
	if got[1].StartKind != StartLive {
		t.Errorf("R2 StartKind = %v, want StartLive", got[1].StartKind)
	}
	if got[1].BuyEndMs != 0 {
		t.Errorf("R2 BuyEndMs = %d, want 0 for a live start", got[1].BuyEndMs)
	}
}

func TestEstimateSplitsOversizedSpanWithoutBuyRise(t *testing.T) {
	const (
		maxRoundMs = int64(175_000)
		resetMs    = int64(125_000)
	)
	var (
		observations []Observation
		tMs          int64
	)
	// A 250 s span with one score result and no buy-phase rising edge: the
	// live clock counts down from 1:40, idles at zero, then restarts at 1:40
	// halfway through. buyRiseSeen stays false, so the reset must split the
	// span without the buy-edge prerequisite.
	addLiveSecond := func(timer, atk int) {
		observations = addSeconds(observations, &tMs, 1, timer, atk, 0, false)
	}
	for second := 0; second < 125; second++ {
		atk := 0
		if tMs >= 120_000 {
			atk = 1
		}
		addLiveSecond(max(100-second, 0), atk)
	}
	for second := 0; second < 125; second++ {
		addLiveSecond(max(100-second, 0), 1)
	}

	got, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if len(got) < 2 {
		t.Fatalf("250 s span with one score result and a reset in the middle gave %d round(s), want at least 2: %+v", len(got), got)
	}
	split := false
	for i, round := range got {
		if span := round.EndMs - round.StartMs; span > maxRoundMs {
			t.Errorf("round %d spans %dms, want <= %dms", i, span, maxRoundMs)
		}
		if round.StartMs == resetMs {
			split = true
		}
	}
	if !split {
		t.Errorf("no round starts at the live reset %dms: %+v", resetMs, got)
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
	if got[0].Number != 1 || got[0].Winner != "" || got[0].ScoreAtk != 0 || got[0].ScoreDef != 0 {
		t.Fatalf("round = %+v, want Number=1 Score=0-0 with no winner", got[0])
	}
}

// phantom is a mid-match span that has no score result: a timer-reset glitch
// or a tech pause. Its buy flag rises like a real round's so the segmenter
// makes a boundary for it.
type phantom struct {
	afterLive int // the round index whose live phase is interrupted
	pauseMs   int
}

// addScoredRound appends a buy phase, a live phase and the score result. A
// phantom pause inside the live phase holds the already-scored result.
func addScoredRound(dst []Observation, tMs *int64, atk, def int, winner string, pauseMs int) []Observation {
	dst = addCountdown(dst, tMs, 30, 2, atk, def, true)
	dst = addCountdown(dst, tMs, 100, 10, atk, def, false)
	nextAtk, nextDef := atk, def
	switch winner {
	case WinnerAtk:
		nextAtk++
	case WinnerDef:
		nextDef++
	}
	dst = addCountdown(dst, tMs, 90, 2, nextAtk, nextDef, false)
	if pauseMs > 0 {
		dst = addCountdown(dst, tMs, 88, 1, nextAtk, nextDef, false)
		// A tech pause or timer glitch: the buy flag rises again but the score
		// keeps the result it already showed.
		dst = addCountdown(dst, tMs, 87, 1, nextAtk, nextDef, true)
		dst = addCountdown(dst, tMs, 86, pauseMs/1000, nextAtk, nextDef, false)
	}
	return dst
}

func TestTechPausesAndTimerGlitchesDoNotInflateRounds(t *testing.T) {
	winners := make([]string, 0, 24)
	for i := 0; i < 22; i++ {
		if i%2 == 0 {
			winners = append(winners, WinnerAtk)
		} else {
			winners = append(winners, WinnerDef)
		}
	}
	winners = append(winners, WinnerAtk, WinnerAtk) // 13-11

	phantoms := []phantom{
		{afterLive: 2, pauseMs: 14_000},  // short timer reset
		{afterLive: 4, pauseMs: 33_000},  // tech pause
		{afterLive: 6, pauseMs: 15_000},  // short timer reset
		{afterLive: 9, pauseMs: 45_000},  // tech pause
		{afterLive: 11, pauseMs: 19_000}, // short timer reset
		{afterLive: 17, pauseMs: 17_000}, // short timer reset
	}

	var (
		observations []Observation
		tMs          int64
		pauses       = make([]int, len(winners))
	)
	for _, p := range phantoms {
		pauses[p.afterLive] = p.pauseMs
	}
	atk, def := 0, 0
	for i, winner := range winners {
		observations = addScoredRound(observations, &tMs, atk, def, winner, pauses[i])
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
	if len(got) != 24 {
		t.Fatalf("got %d rounds, want the 24-round 13-11 map: %+v", len(got), got)
	}
	wantAtk, wantDef := 0, 0
	for i, round := range got {
		if winners[i] == WinnerAtk {
			wantAtk++
		} else {
			wantDef++
		}
		if round.Number != i+1 {
			t.Errorf("round %d Number = %d, want %d", i, round.Number, i+1)
		}
		if round.ScoreAtk != wantAtk || round.ScoreDef != wantDef {
			t.Errorf("round %d score = %d-%d, want %d-%d", i, round.ScoreAtk, round.ScoreDef, wantAtk, wantDef)
		}
		if round.Winner != winners[i] {
			t.Errorf("round %d winner = %q, want %q", i, round.Winner, winners[i])
		}
	}
	if last := got[len(got)-1]; last.Number != 24 || last.ScoreAtk != 13 || last.ScoreDef != 11 || last.Winner != WinnerAtk {
		t.Fatalf("final round = %+v, want R24 13-11 atk", last)
	}
	// Round 18's span runs through the 17 s timer glitch that interrupted it:
	// 2 s buy, 10 s live, 2 s result, two 1 s lead-ins and the glitch itself.
	const glitchedRound = 17
	wantMs := int64((2 + 10 + 2 + 1 + 1 + 17) * 1000)
	if span := got[glitchedRound].EndMs - got[glitchedRound].StartMs; span != wantMs {
		t.Errorf("round %d spans %dms, want the glitch folded into the %dms round", glitchedRound, span, wantMs)
	}
}

func TestCollapseUnscored(t *testing.T) {
	scored := func(atk, def int) roundSpan {
		return roundSpan{winner: WinnerAtk, scoreAtk: atk, scoreDef: def, hasResult: true}
	}
	unscored := func() roundSpan { return roundSpan{} }

	tests := []struct {
		name  string
		spans []roundSpan
		want  []roundSpan
	}{
		{
			name:  "missing next score collapses every span",
			spans: []roundSpan{scored(1, 0), unscored(), unscored(), scored(2, 0)},
			want:  []roundSpan{scored(1, 0), scored(2, 0)},
		},
		{
			name:  "skipped score keeps one missed round",
			spans: []roundSpan{scored(1, 0), unscored(), unscored(), scored(3, 0)},
			want:  []roundSpan{scored(1, 0), unscored(), scored(3, 0)},
		},
		{
			name:  "leading no-score span collapses into the first scored round",
			spans: []roundSpan{unscored(), unscored(), scored(1, 0), scored(2, 0)},
			want:  []roundSpan{scored(1, 0), scored(2, 0)},
		},
		{
			name:  "trailing in-progress span stays",
			spans: []roundSpan{scored(1, 0), scored(2, 0), unscored()},
			want:  []roundSpan{scored(1, 0), scored(2, 0), unscored()},
		},
		{
			name:  "a span before a skipped score is kept",
			spans: []roundSpan{scored(1, 0), unscored(), scored(3, 0), unscored(), scored(4, 0)},
			want:  []roundSpan{scored(1, 0), unscored(), scored(3, 0), scored(4, 0)},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := collapseUnscored(test.spans)
			if len(got) != len(test.want) {
				t.Fatalf("collapseUnscored = %+v, want %+v", got, test.want)
			}
			for i := range test.want {
				if got[i].hasResult != test.want[i].hasResult {
					t.Errorf("span %d hasResult = %v, want %v", i, got[i].hasResult, test.want[i].hasResult)
				}
				if got[i].hasResult && (got[i].scoreAtk != test.want[i].scoreAtk || got[i].scoreDef != test.want[i].scoreDef) {
					t.Errorf("span %d score = %d-%d, want %d-%d", i,
						got[i].scoreAtk, got[i].scoreDef, test.want[i].scoreAtk, test.want[i].scoreDef)
				}
			}
		})
	}
}

func TestMissedScoreGapPreservesMissedRound(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	// Round one ends 1-0. The OCR then misses the 2-0 result: no score event
	// fires for the second round, whose buy edge still makes a boundary. The
	// third round's result arrives as a +2 jump, so the missed round is real
	// and must survive the collapse.
	observations = addScoredRound(observations, &tMs, 0, 0, WinnerAtk, 0)
	observations = addCountdown(observations, &tMs, 30, 2, 1, 0, true)
	observations = addCountdown(observations, &tMs, 100, 12, 1, 0, false)
	observations = addCountdown(observations, &tMs, 30, 2, 1, 0, true)
	observations = addCountdown(observations, &tMs, 100, 4, 1, 0, false)
	observations = addCountdown(observations, &tMs, 96, 3, 3, 0, false)

	got, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d rounds, want the missed round preserved: %+v", len(got), got)
	}
	if got[0].Number != 1 || got[0].ScoreAtk != 1 || got[0].ScoreDef != 0 || got[0].Winner != WinnerAtk {
		t.Errorf("R1 = %+v, want 1-0 atk", got[0])
	}
	if got[1].Number != 2 || got[1].Winner != "" || got[1].ScoreAtk != 1 || got[1].ScoreDef != 0 {
		t.Errorf("R2 = %+v, want the unobserved 1-0 round", got[1])
	}
	if got[2].Number != 3 || got[2].ScoreAtk != 3 || got[2].ScoreDef != 0 || got[2].Winner != WinnerAtk {
		t.Errorf("R3 = %+v, want 3-0 atk", got[2])
	}
}

func TestTrailingWinnerlessRoundNumbersAfterCarry(t *testing.T) {
	var (
		observations []Observation
		tMs          int64
	)
	// A 13-11 match cut after the final result, then one more buy phase whose
	// result never arrives: the in-progress round is R25, not a rescored R24.
	atk, def := 12, 11
	observations = addScoredRound(observations, &tMs, atk, def, WinnerAtk, 0)
	observations = addCountdown(observations, &tMs, 30, 2, 13, 11, true)
	observations = addCountdown(observations, &tMs, 100, 4, 13, 11, false)

	got, err := Estimate(observations, Options{})
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d rounds, want the result and the in-progress round: %+v", len(got), got)
	}
	if got[0].Number != 24 || got[0].ScoreAtk != 13 || got[0].ScoreDef != 11 || got[0].Winner != WinnerAtk {
		t.Errorf("R24 = %+v, want 13-11 atk", got[0])
	}
	if got[1].Number != 25 || got[1].Winner != "" || got[1].ScoreAtk != 13 || got[1].ScoreDef != 11 {
		t.Errorf("in-progress round = %+v, want R25 at 13-11", got[1])
	}
}
