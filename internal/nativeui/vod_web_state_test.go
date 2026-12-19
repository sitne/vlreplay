package nativeui

import "testing"

func TestVODWebNotReadyIsNeverOutOfRange(t *testing.T) {
	// A VOD starting at 06:01:18 (21678 s). Before the iframe is ready its
	// currentTime is 0; a naive range check would call that -21,678,000 ms and
	// flash the out-of-range warning during loading.
	snap, ok := parseVODWebState([]float64{0, 1, 0, 0}, 21678)
	if !ok {
		t.Fatal("not-ready state must decode")
	}
	if snap.ready {
		t.Fatalf("state[2]=0 must decode as not ready: %+v", snap)
	}
	if snap.inReplayRange(3118000) {
		t.Fatalf("not-ready snapshot must not be in replay range: %+v", snap)
	}
}

func TestVODWebSnapshotDecodesRangeAndOptions(t *testing.T) {
	// 06:09:47 - 06:01:18 = 509 s into the replay.
	snap, ok := parseVODWebState([]float64{22187, 1, 1, 0, 0, 1.5, 2}, 21678)
	if !ok {
		t.Fatal("ready state must decode")
	}
	if !snap.ready || !snap.paused || snap.muted {
		t.Fatalf("decoded flags wrong: %+v", snap)
	}
	if snap.rate != 1.5 {
		t.Fatalf("rate = %v, want 1.5", snap.rate)
	}
	if !snap.hasState || snap.state != 2 || !snap.settledPaused() || snap.playing() {
		t.Fatalf("paused state flags wrong: %+v", snap)
	}
	if snap.ms != 509000 {
		t.Fatalf("ms = %v, want 509000", snap.ms)
	}
	if !snap.inReplayRange(3118000) {
		t.Fatalf("509 s must be inside the replay: %+v", snap)
	}
	// A native scrub beyond the analysed window is outside, and still ready.
	out, _ := parseVODWebState([]float64{30026, 1, 1, 0}, 21678)
	if out.inReplayRange(3118000) {
		t.Fatalf("8:20:26 must be out of range: %+v", out)
	}
	// YouTube may not expose isMuted/getPlaybackRate on older players; the
	// short state array must still decode with safe defaults.
	short, ok := parseVODWebState([]float64{22187, 0, 1, 0}, 21678)
	if !ok || !short.ready || short.paused || short.rate != 1 || short.muted {
		t.Fatalf("short state defaults wrong: %+v ok=%v", short, ok)
	}
	// Buffering at the seek target is not a settled pause: a paused seek is
	// only finished once YouTube actually reports paused/ended/cued, otherwise
	// the buffering → playing transition would start the app clock.
	buffering, _ := parseVODWebState([]float64{22187, 1, 1, 0, 0, 1, 3}, 21678)
	if buffering.playing() || buffering.settledPaused() {
		t.Fatalf("buffering must be neither playing nor settled paused: %+v", buffering)
	}
	playing, _ := parseVODWebState([]float64{22188, 0, 1, 0, 0, 1, 1}, 21678)
	if !playing.playing() || playing.settledPaused() {
		t.Fatalf("state 1 must be playing: %+v", playing)
	}
}

func TestVODWebSpeedLabelsAreSupportedByYouTube(t *testing.T) {
	want := map[string]bool{"0.25x": true, "0.5x": true, "1x": true, "1.5x": true, "2x": true}
	for _, label := range webPlaybackSpeedLabels {
		rate, ok := parseSpeedLabel(label)
		if !ok || rate <= 0 || rate > 2 {
			t.Fatalf("web speed label %q is not usable: rate=%v ok=%v", label, rate, ok)
		}
		if !want[label] {
			t.Fatalf("unexpected web speed label %q", label)
		}
		delete(want, label)
	}
	if len(want) != 0 {
		t.Fatalf("missing web speed labels: %v", want)
	}
}
