package livestate

import "testing"

func liveSignal(tms int64) Signal {
	return Signal{TMs: tms, MinimapScore: 0.90, HUDVisible: true, TimerVisible: true, SpikePlanted: false, TopBarVisible: true, MapOverviewScore: 0.02}
}

func postPlantSignal(tms int64) Signal {
	return Signal{TMs: tms, MinimapScore: 0.85, HUDVisible: true, TimerVisible: false, SpikePlanted: true, TopBarVisible: true, MapOverviewScore: 0.02}
}

func darkFrame(tms int64) Signal {
	return Signal{TMs: tms}
}

func timeoutSignal(tms int64) Signal {
	return Signal{TMs: tms, MinimapScore: 0.10, HUDVisible: false, TimerVisible: true, SpikePlanted: false, TopBarVisible: true, MapOverviewScore: 0.05}
}

func mapOverviewSignal(tms int64) Signal {
	return Signal{TMs: tms, MinimapScore: 0.12, HUDVisible: false, TimerVisible: false, SpikePlanted: false, TopBarVisible: true, MapOverviewScore: 0.92}
}

func TestLiveGating(t *testing.T) {
	clf := NewClassifier(DefaultConfig())
	var last Result
	for i := 0; i < 5; i++ {
		last = clf.Step(liveSignal(int64(i * 100)))
	}
	if last.State != StateLive || !last.IsLive() || last.Confidence <= 0.5 {
		t.Fatalf("unexpected live result: %+v", last)
	}
	for i := 5; i < 12; i++ {
		last = clf.Step(postPlantSignal(int64(i * 100)))
	}
	if last.State != StatePostPlant || !last.IsLive() {
		t.Fatalf("expected StatePostPlant, got %+v", last)
	}
}

func TestSingleFrameFlickerImmunity(t *testing.T) {
	clf := NewClassifier(DefaultConfig())
	for i := 0; i < 6; i++ {
		clf.Step(liveSignal(int64(i * 100)))
	}
	drop := clf.Step(darkFrame(600))
	if drop.State == StateReplay || drop.State == StateTransition || !drop.IsLive() {
		t.Fatalf("single dark frame flipped state to %s (conf=%.3f)", drop.State, drop.Confidence)
	}
	seq := []Signal{
		liveSignal(0), liveSignal(100), liveSignal(200), liveSignal(300),
		darkFrame(400), liveSignal(500), liveSignal(600), liveSignal(700),
	}
	for i, r := range clf.DecodeViterbi(seq) {
		if r.State != StateLive || !r.IsLive() {
			t.Fatalf("viterbi frame %d: expected StateLive, got %s", i, r.State)
		}
	}
}

func TestTimeoutAndReplaySuppression(t *testing.T) {
	clf := NewClassifier(DefaultConfig())
	for i := 0; i < 5; i++ {
		clf.Step(liveSignal(int64(i * 100)))
	}
	var last Result
	for i := 5; i < 15; i++ {
		last = clf.Step(timeoutSignal(int64(i * 100)))
	}
	if last.State != StateTimeout || last.IsLive() {
		t.Fatalf("expected StateTimeout, got %+v", last)
	}
	clf.Reset()
	for i := 0; i < 5; i++ {
		clf.Step(liveSignal(int64(i * 100)))
	}
	for i := 5; i < 15; i++ {
		last = clf.Step(darkFrame(int64(i * 100)))
	}
	if last.IsLive() {
		t.Fatalf("expected non-live during sustained dark frames, got %s", last.State)
	}
}

func TestDecodeViterbiMultiPhaseAndReset(t *testing.T) {
	clf := NewClassifier(DefaultConfig())
	var seq []Signal
	tMs := int64(0)
	add := func(n int, fn func(int64) Signal) {
		for i := 0; i < n; i++ {
			seq = append(seq, fn(tMs))
			tMs += 100
		}
	}
	add(6, liveSignal)
	add(1, darkFrame)
	add(5, liveSignal)
	add(8, postPlantSignal)
	add(8, timeoutSignal)
	add(8, mapOverviewSignal)

	res := clf.DecodeViterbi(seq)
	if len(res) != len(seq) || res[6].State != StateLive || res[15].State != StatePostPlant || res[24].State != StateTimeout || res[len(res)-1].State != StateMapOverview {
		t.Fatalf("unexpected viterbi sequence endpoints: %v %v %v %v", res[6].State, res[15].State, res[24].State, res[len(res)-1].State)
	}
	if clf.DecodeViterbi(nil) != nil {
		t.Fatalf("expected nil for empty input")
	}
	clf.Reset()
	if got := clf.Step(liveSignal(0)); got.State != StateLive {
		t.Fatalf("expected StateLive after Reset, got %s", got.State)
	}
}
