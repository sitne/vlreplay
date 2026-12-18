package decision2

import (
	"testing"
)

func testObservation(timestampSec float64, phase string, left, right int) FrameDecision {
	return FrameDecision{
		TimestampSec:         timestampSec,
		IsLiveMatch:          true,
		LiveProb:             0.99,
		Phase:                phase,
		PhaseConfidence:      0.95,
		LeftScore:            intPtr(left),
		RightScore:           intPtr(right),
		LeftScoreConfidence:  0.95,
		RightScoreConfidence: 0.95,
	}
}

func TestPredictBuyEndSec(t *testing.T) {
	buy := testObservation(200, PhaseBuy, 1, 0)
	buy.TimerSec = intPtr(17)
	buy.TimerConfidence = 0.92

	combat := testObservation(222, PhaseCombat, 1, 0)
	combat.TimerSec = intPtr(95)
	combat.TimerConfidence = 0.92

	spike := combat
	spike.SpikePlanted = true

	lowPhase := combat
	lowPhase.PhaseConfidence = 0.59

	lowTimer := combat
	lowTimer.TimerConfidence = 0.64

	buyMax := testObservation(200, PhaseBuy, 1, 0)
	buyMax.TimerSec = intPtr(45)
	buyMax.TimerConfidence = 0.9

	buyTooLong := buyMax
	buyTooLong.TimerSec = intPtr(46)

	combatMax := testObservation(200, PhaseCombat, 1, 0)
	combatMax.TimerSec = intPtr(100)
	combatMax.TimerConfidence = 0.9

	combatTooLong := combatMax
	combatTooLong.TimerSec = intPtr(101)

	postRound := combat
	postRound.Phase = PhasePostRound

	noTimer := combat
	noTimer.TimerSec = nil

	notLive := combat
	notLive.IsLiveMatch = false

	clampToZero := testObservation(1, PhaseCombat, 1, 0)
	clampToZero.TimerSec = intPtr(50)
	clampToZero.TimerConfidence = 0.9

	tests := []struct {
		name     string
		obs      FrameDecision
		target   float64
		minTimer float64
		wantSec  float64
		wantOK   bool
	}{
		{name: "buy timer back-calculates barrier end", obs: buy, target: 2, minTimer: 0.65, wantSec: 215, wantOK: true},
		{name: "combat timer back-calculates barrier end", obs: combat, target: 2, minTimer: 0.65, wantSec: 215, wantOK: true},
		{name: "spike planted cannot predict", obs: spike, target: 2, minTimer: 0.65, wantOK: false},
		{name: "low phase confidence cannot predict", obs: lowPhase, target: 2, minTimer: 0.65, wantOK: false},
		{name: "low timer confidence cannot predict", obs: lowTimer, target: 2, minTimer: 0.65, wantOK: false},
		{name: "custom lower timer confidence accepts", obs: lowTimer, target: 2, minTimer: 0.60, wantSec: 215, wantOK: true},
		{name: "buy timer 45 is allowed", obs: buyMax, target: 2, minTimer: 0.65, wantSec: 243, wantOK: true},
		{name: "buy timer 46 is rejected", obs: buyTooLong, target: 2, minTimer: 0.65, wantOK: false},
		{name: "combat timer 100 is allowed", obs: combatMax, target: 2, minTimer: 0.65, wantSec: 198, wantOK: true},
		{name: "combat timer 101 is rejected", obs: combatTooLong, target: 2, minTimer: 0.65, wantOK: false},
		{name: "post round cannot predict", obs: postRound, target: 2, minTimer: 0.65, wantOK: false},
		{name: "missing timer cannot predict", obs: noTimer, target: 2, minTimer: 0.65, wantOK: false},
		{name: "non-live frame cannot predict", obs: notLive, target: 2, minTimer: 0.65, wantOK: false},
		{name: "custom target changes the anchor", obs: buy, target: 5, minTimer: 0.65, wantSec: 212, wantOK: true},
		{name: "prediction clamps to zero", obs: clampToZero, target: 2, minTimer: 0.65, wantSec: 0, wantOK: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotSec, gotOK := PredictBuyEndSec(tc.obs, tc.target, tc.minTimer)
			if gotOK != tc.wantOK || gotSec != tc.wantSec {
				t.Errorf("PredictBuyEndSec = (%v, %v), want (%v, %v)", gotSec, gotOK, tc.wantSec, tc.wantOK)
			}
		})
	}
}

func TestBuildRoundsMultiMapResetAndReplayFiltering(t *testing.T) {
	observations := []FrameDecision{
		testObservation(100, PhaseCombat, 11, 10),
		testObservation(130, PhaseCombat, 10, 10),
		testObservation(180, PhaseCombat, 12, 10),
		testObservation(500, PhaseBuy, 0, 0),
		testObservation(590, PhaseCombat, 0, 1),
	}
	observations[3].LeftScoreConfidence = 0.98
	observations[3].RightScoreConfidence = 0.98
	observations[4].LeftScoreConfidence = 0.98
	observations[4].RightScoreConfidence = 0.98
	observations[4].SpikePlanted = true
	observations[4].SpikePlantedProb = 0.92

	rounds := BuildRoundsFromObservations(observations, 700.0, DefaultMinConfidence)
	if len(rounds) != 4 {
		t.Fatalf("round count = %d, want 4", len(rounds))
	}
	type identity struct {
		mapIndex, roundNumber, left, right int
	}
	wantIdentity := []identity{{1, 22, 11, 10}, {1, 23, 12, 10}, {2, 1, 0, 0}, {2, 2, 0, 1}}
	for i, want := range wantIdentity {
		got := identity{rounds[i].MapIndex, rounds[i].RoundNumber, rounds[i].LeftScore, rounds[i].RightScore}
		if got != want {
			t.Errorf("round[%d] identity = %+v, want %+v", i, got, want)
		}
	}
	wantStarts := []float64{100, 180, 500, 590}
	wantEnds := []float64{180, 210, 590, 620}
	wantDurations := []float64{80, 30, 90, 30}
	wantConfidence := []float64{0.95, 0.95, 0.98, 0.98}
	wantSpike := []bool{false, false, false, true}
	for i := range rounds {
		if rounds[i].StartSec != wantStarts[i] {
			t.Errorf("round[%d].StartSec = %v, want %v", i, rounds[i].StartSec, wantStarts[i])
		}
		if rounds[i].EndSec == nil || *rounds[i].EndSec != wantEnds[i] {
			t.Errorf("round[%d].EndSec = %v, want %v", i, rounds[i].EndSec, wantEnds[i])
		}
		if rounds[i].DurationSec == nil || *rounds[i].DurationSec != wantDurations[i] {
			t.Errorf("round[%d].DurationSec = %v, want %v", i, rounds[i].DurationSec, wantDurations[i])
		}
		if rounds[i].Confidence != wantConfidence[i] {
			t.Errorf("round[%d].Confidence = %v, want %v", i, rounds[i].Confidence, wantConfidence[i])
		}
		if rounds[i].SpikePlanted != wantSpike[i] {
			t.Errorf("round[%d].SpikePlanted = %v, want %v", i, rounds[i].SpikePlanted, wantSpike[i])
		}
	}
}

func TestBuildRoundsMisreadScoreInsidePreviousRound(t *testing.T) {
	r12Start := 27590.0
	buy := testObservation(r12Start, PhaseBuy, 6, 5)
	buy.PhaseConfidence = 0.95
	buy.LeftScoreConfidence = 0.98
	buy.RightScoreConfidence = 0.98
	buy.TimerSec = intPtr(2)
	buy.TimerConfidence = 0.96

	phantom := testObservation(r12Start+73, PhaseCombat, 6, 6)
	phantom.LeftScoreConfidence = 0.99
	phantom.RightScoreConfidence = 0.99
	phantom.TimerSec = intPtr(29)
	phantom.TimerConfidence = 0.95

	real := testObservation(r12Start+165, PhaseCombat, 6, 6)
	real.LeftScoreConfidence = 0.99
	real.RightScoreConfidence = 0.99
	real.TimerSec = intPtr(85)
	real.TimerConfidence = 0.96

	observations := []FrameDecision{buy, phantom, real}
	rounds := BuildRoundsFromObservations(observations, 30000.0, DefaultMinConfidence)
	if len(rounds) != 2 {
		t.Fatalf("round count = %d, want 2 (phantom score read must be dropped)", len(rounds))
	}
	if rounds[0].StartSec != r12Start {
		t.Errorf("round[0].StartSec = %v, want %v", rounds[0].StartSec, r12Start)
	}
	if rounds[0].LeftScore != 6 || rounds[0].RightScore != 5 {
		t.Errorf("round[0] score = %d-%d, want 6-5", rounds[0].LeftScore, rounds[0].RightScore)
	}
	if rounds[1].StartSec != r12Start+148 {
		t.Errorf("round[1].StartSec = %v, want %v", rounds[1].StartSec, r12Start+148)
	}
	if rounds[1].LeftScore != 6 || rounds[1].RightScore != 6 {
		t.Errorf("round[1] score = %d-%d, want 6-6", rounds[1].LeftScore, rounds[1].RightScore)
	}

	phantomOnly := BuildRoundsFromObservations(observations[:2], 30000.0, DefaultMinConfidence)
	if len(phantomOnly) != 1 {
		t.Fatalf("phantom-only round count = %d, want 1", len(phantomOnly))
	}
	if phantomOnly[0].LeftScore != 6 || phantomOnly[0].RightScore != 5 {
		t.Errorf("phantom-only kept round score = %d-%d, want 6-5",
			phantomOnly[0].LeftScore, phantomOnly[0].RightScore)
	}
}

func TestBuildRoundsValidationConfidenceAndSorting(t *testing.T) {
	nonLive := testObservation(50, PhaseCombat, 1, 0)
	nonLive.IsLiveMatch = false
	timeout := testObservation(60, PhaseTimeoutOrReplay, 1, 0)
	missingScore := testObservation(70, PhaseCombat, 1, 0)
	missingScore.RightScore = nil
	lowConfidence := testObservation(80, PhaseCombat, 1, 0)
	lowConfidence.LeftScoreConfidence = 0.60
	lowConfidence.RightScoreConfidence = 0.90
	validLate := testObservation(200, PhaseCombat, 0, 0)
	validEarly := testObservation(100, PhaseCombat, 0, 0)
	observations := []FrameDecision{
		validLate, nonLive, timeout, missingScore, lowConfidence, validEarly,
	}

	rounds := BuildRoundsFromObservations(observations, 300.0, DefaultMinConfidence)
	if len(rounds) != 1 {
		t.Fatalf("round count = %d, want 1 after validity filters", len(rounds))
	}
	if rounds[0].StartSec != 100 || rounds[0].EndSec == nil || *rounds[0].EndSec != 215 {
		t.Errorf("round bounds = [%v, %v], want [100, 215] from sorted valid observations",
			rounds[0].StartSec, rounds[0].EndSec)
	}
	if rounds[0].DurationSec == nil || *rounds[0].DurationSec != 115 {
		t.Errorf("DurationSec = %v, want 115", rounds[0].DurationSec)
	}
	if rounds[0].Confidence != 0.95 {
		t.Errorf("Confidence = %v, want min(0.99, 0.95) = 0.95", rounds[0].Confidence)
	}
	if observations[0].TimestampSec != 200 {
		t.Error("BuildRoundsFromObservations must not reorder the caller's slice")
	}

	looser := BuildRoundsFromObservations(observations, 300.0, 0.60)
	if len(looser) != 1 {
		t.Fatalf("round count with minConfidence 0.60 = %d, want 1", len(looser))
	}
	if looser[0].LeftScore != 1 || looser[0].RightScore != 0 || looser[0].StartSec != 80 {
		t.Errorf("looser threshold did not admit the 0.60-confidence round: %+v", looser[0])
	}
	if looser[0].Confidence != 0.60 {
		t.Errorf("Confidence = %v, want 0.60", looser[0].Confidence)
	}
	if observations[0].TimestampSec != 200 {
		t.Error("round building must not reorder the caller's slice at any threshold")
	}

	empty := BuildRoundsFromObservations(nil, 100, DefaultMinConfidence)
	if empty == nil || len(empty) != 0 {
		t.Errorf("nil observations should produce a non-nil empty slice")
	}
	allInvalid := BuildRoundsFromObservations([]FrameDecision{nonLive, timeout, missingScore.RemoveScores()}, 100, DefaultMinConfidence)
	if allInvalid == nil || len(allInvalid) != 0 {
		t.Errorf("invalid observations should produce a non-nil empty slice")
	}
}

func (d FrameDecision) RemoveScores() FrameDecision {
	d.LeftScore = nil
	d.RightScore = nil
	return d
}

func TestBuildRoundsNoTimerFallbackSkipsPostRound(t *testing.T) {
	first := testObservation(100, PhaseCombat, 0, 0)
	nextLive := testObservation(200, PhaseCombat, 1, 0)
	nextPost := testObservation(210, PhasePostRound, 1, 0)
	rounds := BuildRoundsFromObservations([]FrameDecision{first, nextLive, nextPost}, 400.0, DefaultMinConfidence)
	if len(rounds) != 2 {
		t.Fatalf("round count = %d, want 2", len(rounds))
	}
	if rounds[0].StartSec != 100 || rounds[0].EndSec == nil || *rounds[0].EndSec != 200 {
		t.Errorf("round[0] bounds = [%v, %v], want [100, 200]", rounds[0].StartSec, rounds[0].EndSec)
	}
	if rounds[1].StartSec != 200 {
		t.Errorf("round[1].StartSec = %v, want the non-post-round observation at 200", rounds[1].StartSec)
	}
	if rounds[1].EndSec == nil || *rounds[1].EndSec != 230 {
		t.Errorf("round[1].EndSec = %v, want 230 from last live timestamp + 15", rounds[1].EndSec)
	}
	if rounds[0].DurationSec == nil || *rounds[0].DurationSec != 100 ||
		rounds[1].DurationSec == nil || *rounds[1].DurationSec != 30 {
		t.Errorf("durations = (%v, %v), want (100, 30)", rounds[0].DurationSec, rounds[1].DurationSec)
	}
}
