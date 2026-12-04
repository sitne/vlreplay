package nativeui

// Unit tests for the export timeline builder (EXP-4/EXP-5), the port of
// buildExportTimeline in src/lib/exportRenderer.ts: the per-round clip window,
// the three buy-phase modes, the 1× / 1.5× / 2× step multiplier and the
// multi-round totals, plus the range spans and the burned-in speed label.

import (
	"testing"

	"github.com/sitne/vlreplay/internal/replay"
)

// exportTimelineTestBundle is the two-round bundle the timeline tests export:
// round 1 runs 0-30 s with its buy phase ending at 10 s, round 2 runs 30-60 s
// with its buy phase ending at 40 s and its post-round starting 1 s after the
// round's end, so the 3.2 s post-round clip tail matters.
func exportTimelineTestBundle() *replay.Bundle {
	post0 := int64(30_000)
	post1 := int64(61_000)
	return &replay.Bundle{
		Rounds: []replay.Round{
			{RoundNumber: 0, ResetMs: 0, StartMs: 0, BuyEndMs: 10_000, EndMs: 30_000, PostRoundMs: &post0},
			{RoundNumber: 1, ResetMs: 30_000, StartMs: 30_000, BuyEndMs: 40_000, EndMs: 60_000, PostRoundMs: &post1},
		},
		DurationMs: 61_000,
	}
}

// TestExportTimelineFrameCounts checks the React timeline builder's frame counts
// for all three buy modes and the three export speeds. A 10 fps span makes every
// step an exact multiple of 100 ms at 1×, so the expected counts are literal.
func TestExportTimelineFrameCounts(t *testing.T) {
	b := exportTimelineTestBundle()
	span := exportSpanAt(b, 0, exportRangeAll)
	cases := []struct {
		name  string
		mode  exportBuyMode
		speed float64
		want  int
	}{
		// skip2s, 1×: each round starts 2 s before its buy end (8 s and 38 s)
		// and steps 100 ms to the clip end: 220 frames + the clip's last frame.
		{"skip2s 1x", exportBuySkip2s, 1, 442},
		// skip2s, 2×: 110 + 1 per round.
		{"skip2s 2x", exportBuySkip2s, 2, 222},
		// skip2s, 1.5×: 150 ms steps; 22 s / 150 ms = 146.67 → 147 + 1.
		{"skip2s 1.5x", exportBuySkip2s, 1.5, 296},
		// normal, 1×: both rounds from their reset, 300 + 1 each.
		{"normal 1x", exportBuyNormal, 1, 602},
		// fast3x, 2×: the round starts at its reset; 25 buy frames (400 ms
		// steps over 0-10 s) then 100 live frames (200 ms steps) + the last
		// frame, per round.
		{"fast3x 2x", exportBuyFast3x, 2, 252},
		// fast3x, 1×: 34 buy frames (300 ms steps) then 198 live frames
		// (100 ms) + the last frame, per round.
		{"fast3x 1x", exportBuyFast3x, 1, 466},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frames := exportFramePoints(b, span, tc.mode, tc.speed, 10)
			if len(frames) != tc.want {
				t.Fatalf("frames = %d, want %d", len(frames), tc.want)
			}
			// The dialog's non-allocating count must agree with the slice.
			count := exportTimelineCount(b, span, exportSettings{buyMode: tc.mode, speed: tc.speed, fps: 10}, 0)
			if count != len(frames) {
				t.Fatalf("count = %d, want the timeline's %d", count, len(frames))
			}
			// A limited count stops at the limit.
			if limited := exportTimelineCount(b, span, exportSettings{buyMode: tc.mode, speed: tc.speed, fps: 10}, 10); limited != 10 {
				t.Fatalf("limited count = %d, want 10", limited)
			}
			for i, fp := range frames {
				if want := replay.FindRoundIndexAtTime(b.Rounds, fp.tMs); fp.roundIdx != want {
					t.Fatalf("frame %d = %+v, want round %d", i, fp, want)
				}
			}
		})
	}
}

// TestExportTimelineBuyModes checks where each buy mode starts and how fast it
// steps: normal and fast3x start at the reset (fast3x fast-forwards the buy
// phase), skip2s two seconds before the buy end.
func TestExportTimelineBuyModes(t *testing.T) {
	b := exportTimelineTestBundle()
	span := exportSpanAt(b, 0, exportRangeAll)
	for _, tc := range []struct {
		name  string
		mode  exportBuyMode
		first float64
		step  float64
	}{
		{"normal", exportBuyNormal, 0, 100},
		{"skip2s", exportBuySkip2s, 8_000, 100},
		{"fast3x", exportBuyFast3x, 0, 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frames := exportFramePoints(b, span, tc.mode, 1, 10)
			if len(frames) < 3 {
				t.Fatalf("frames = %d, want at least 3", len(frames))
			}
			if got := frames[0].tMs; got != tc.first {
				t.Errorf("first frame t = %v, want %v", got, tc.first)
			}
			if got := frames[1].tMs - frames[0].tMs; got != tc.step {
				t.Errorf("first step = %v ms, want %v", got, tc.step)
			}
		})
	}

	// Round 1's buy phase ends at 10 s: fast3x steps 300 ms through it, so the
	// frame at 9.9 s is followed by 10.2 s, and then 100 ms steps.
	frames := exportFramePoints(b, span, exportBuyFast3x, 1, 10)
	if got, want := frames[34].tMs, 10_200.0; got != want {
		t.Errorf("fast3x frame after the buy phase = %v, want %v", got, want)
	}
	if got, want := frames[35].tMs-frames[34].tMs, 100.0; got != want {
		t.Errorf("fast3x live step = %v ms, want %v", got, want)
	}
}

// TestExportTimelineClipEnd checks the per-round clip end and the last frame:
// the clip stops at endMs or 3.2 s after the post-round begins, whichever is
// sooner, and the final frame lands one millisecond before that.
func TestExportTimelineClipEnd(t *testing.T) {
	b := &replay.Bundle{
		Rounds: []replay.Round{
			// Post-round begins 1 s before the end: post + 3.2 s is after the
			// end, so the clip keeps the whole round.
			{RoundNumber: 0, ResetMs: 0, BuyEndMs: 0, EndMs: 20_000, PostRoundMs: int64Ptr(19_000)},
			// No post-round: the clip keeps the whole round too.
			{RoundNumber: 1, ResetMs: 20_000, BuyEndMs: 20_000, EndMs: 40_000},
		},
	}
	span := exportSpanAt(b, 0, exportRangeAll)
	frames := exportFramePoints(b, span, exportBuyNormal, 1, 10)
	counts := [2]int{}
	for _, fp := range frames {
		if fp.roundIdx >= 0 && fp.roundIdx < len(counts) {
			counts[fp.roundIdx]++
		}
	}
	// 20 s at 100 ms steps: 200 frames + the last frame.
	if counts != [2]int{201, 201} {
		t.Fatalf("frame counts = %v, want [201 201]", counts)
	}

	// A post-round that starts 5 s before the end clips at post + 3.2 s.
	b.Rounds[0].PostRoundMs = int64Ptr(15_000)
	span = exportSpanAt(b, 0, exportRangeAll)
	frames = exportFramePoints(b, span, exportBuyNormal, 1, 10)
	var clipped []exportFramePoint
	for _, fp := range frames {
		if fp.roundIdx == 0 {
			clipped = append(clipped, fp)
		}
	}
	// clipEnd = min(20000, 15000 + 3200) = 18200: 182 frames + last.
	if got, want := len(clipped), 183; got != want {
		t.Errorf("round with a 5 s post-round = %d frames, want %d", got, want)
	}
	if last := clipped[len(clipped)-1].tMs; last != 18_199 {
		t.Errorf("last clipped frame = %v, want 18199", last)
	}
	if got := exportRoundClipEnd(&b.Rounds[0]); got != 18_200 {
		t.Errorf("clipEnd = %v, want 18200", got)
	}
}

// TestExportTimelineNoBuy checks a round with no buy phase: skip2s cannot start
// before the reset, so every mode begins at the reset.
func TestExportTimelineNoBuy(t *testing.T) {
	b := &replay.Bundle{Rounds: []replay.Round{
		{RoundNumber: 0, ResetMs: 0, BuyEndMs: 0, EndMs: 5_000},
	}}
	span := exportSpanAt(b, 0, exportRangeCurrent)
	for _, mode := range []exportBuyMode{exportBuySkip2s, exportBuyFast3x, exportBuyNormal} {
		frames := exportFramePoints(b, span, mode, 1, 10)
		if len(frames) == 0 {
			t.Fatalf("mode %d produced no frame", mode)
		}
		if got := frames[0].tMs; got != 0 {
			t.Errorf("mode %d first frame = %v, want 0", mode, got)
		}
	}
}

// TestExportTimelineMultiRoundTotal checks a whole-replay timeline covers every
// round in order with non-decreasing times.
func TestExportTimelineMultiRoundTotal(t *testing.T) {
	b := exportTimelineTestBundle()
	b.Rounds = append(b.Rounds, replay.Round{
		RoundNumber: 2, ResetMs: 60_000, BuyEndMs: 70_000, EndMs: 90_000,
	})
	b.DurationMs = 90_000
	span := exportSpanAt(b, 0, exportRangeAll)
	frames := exportFramePoints(b, span, exportBuyNormal, 1, 10)
	seen := map[int]bool{}
	prevRound := -1
	prevT := -1.0
	for i, fp := range frames {
		seen[fp.roundIdx] = true
		if fp.roundIdx < prevRound {
			t.Fatalf("frame %d goes back to round %d after %d", i, fp.roundIdx, prevRound)
		}
		if fp.roundIdx != prevRound {
			prevRound, prevT = fp.roundIdx, fp.tMs
			continue
		}
		if fp.tMs < prevT {
			t.Fatalf("frame %d time %v goes back after %v", i, fp.tMs, prevT)
		}
		prevT = fp.tMs
	}
	for ri := 0; ri < 3; ri++ {
		if !seen[ri] {
			t.Errorf("round %d has no frame", ri)
		}
	}
	// A 90 s replay at 1× / 10 fps is 900 steps plus the last frame per round.
	if got, want := len(frames), 903; got != want {
		t.Errorf("frames = %d, want %d", got, want)
	}
}

// TestExportTimelineRealFPS checks a realistic frame rate: a 2 s round with no
// buy phase at 2× makes 30 stepped frames plus the clip's last frame.
func TestExportTimelineRealFPS(t *testing.T) {
	b := &replay.Bundle{Rounds: []replay.Round{
		{RoundNumber: 0, ResetMs: 0, BuyEndMs: 0, EndMs: 2_000},
	}}
	span := exportSpanAt(b, 0, exportRangeCurrent)
	frames := exportFramePoints(b, span, exportBuySkip2s, exportDefaultSpeed, 30)
	if got, want := len(frames), 31; got != want {
		t.Fatalf("frames = %d, want %d (30 steps + last)", got, want)
	}
	if got, want := frames[1].tMs-frames[0].tMs, 2*1000.0/30; got != want {
		t.Errorf("2x step = %v, want %v", got, want)
	}
	if last := frames[len(frames)-1].tMs; last != 1_999 {
		t.Errorf("last frame = %v, want 1999", last)
	}
	// At 1× the 1000/30 ms steps accumulate to one extra step (the last step
	// before 2 s lands at 1999.9999999999982, as JavaScript's doubles do), so
	// the round makes 61 stepped frames plus its last frame.
	if got, want := len(exportFramePoints(b, span, exportBuySkip2s, 1, 30)), 62; got != want {
		t.Errorf("1x frames = %d, want %d", got, want)
	}
}

// TestExportSpanModes checks the range choices' spans: current is the round
// showing, all is the whole replay, and custom clamps and swaps its rounds.
func TestExportSpanModes(t *testing.T) {
	b := exportTimelineTestBundle()
	current := exportSpanAtMode(b, 35_000, exportSettings{rangeMode: exportRangeCurrent})
	if current.firstRound != 1 || current.lastRound != 1 || current.startMs != 30_000 {
		t.Fatalf("current span = %+v, want round 1", current)
	}
	all := exportSpanAtMode(b, 0, exportSettings{rangeMode: exportRangeAll})
	if all.firstRound != 0 || all.lastRound != 1 {
		t.Fatalf("all span = %+v, want rounds 0-1", all)
	}
	custom := exportSpanAtMode(b, 0, exportSettings{
		rangeMode: exportRangeCustom, fromRound: 1, toRound: 0,
	})
	if custom.firstRound != 0 || custom.lastRound != 1 {
		t.Fatalf("reversed custom span = %+v, want rounds 0-1", custom)
	}
	custom = exportSpanAtMode(b, 0, exportSettings{
		rangeMode: exportRangeCustom, fromRound: -5, toRound: 99,
	})
	if custom.firstRound != 0 || custom.lastRound != 1 {
		t.Fatalf("clamped custom span = %+v, want rounds 0-1", custom)
	}
	one := exportSpanAtMode(b, 0, exportSettings{
		rangeMode: exportRangeCustom, fromRound: 1, toRound: 1,
	})
	if one.firstRound != 1 || one.lastRound != 1 || one.startMs != 30_000 {
		t.Fatalf("one-round custom span = %+v, want round 1", one)
	}
	if span := exportSpanAtMode(nil, 0, exportSettings{rangeMode: exportRangeAll}); span.ok {
		t.Errorf("nil bundle span = %+v, want not ok", span)
	}
	if frames := exportFramePoints(nil, all, exportBuyNormal, 1, 30); frames != nil {
		t.Errorf("nil bundle frames = %v, want nil", frames)
	}
	if frames := exportFramePoints(b, exportSpan{}, exportBuyNormal, 1, 30); frames != nil {
		t.Errorf("empty span frames = %v, want nil", frames)
	}
}

// TestExportSpeedHelpers checks the speed normalisation and the label React
// burns into the video.
func TestExportSpeedHelpers(t *testing.T) {
	for _, tc := range []struct {
		in   float64
		want float64
	}{{0, 2}, {-1, 2}, {0.5, 1}, {1, 1}, {1.5, 1.5}, {2, 2}} {
		if got := exportSpeedOrDefault(tc.in); got != tc.want {
			t.Errorf("speed %v → %v, want %v", tc.in, got, tc.want)
		}
	}
	for _, tc := range []struct {
		speed float64
		want  string
	}{{1, ""}, {1.5, "1.5x"}, {2, "2x"}, {0, "2x"}} {
		if got := exportSpeedLabel(tc.speed); got != tc.want {
			t.Errorf("speed label %v = %q, want %q", tc.speed, got, tc.want)
		}
	}
	if got := exportSpeedOrDefault(exportSettings{}.speed); got != exportDefaultSpeed {
		t.Errorf("default speed = %v, want %v", got, exportDefaultSpeed)
	}
}

// TestExportFilenameHint checks the manager's filename hint carries the team
// names, the replay title and the exported rounds, the way the WebView overlay's
// download name does.
func TestExportFilenameHint(t *testing.T) {
	current := exportSpan{firstRound: 2, lastRound: 2, ok: true}
	all := exportSpan{firstRound: 0, lastRound: 11, ok: true}
	if got, want := exportFilenameHint("Ascent vs Lotus", "Ascent", current, ""), "Ascent vs Lotus R3"; got != want {
		t.Errorf("current-round hint = %q, want %q", got, want)
	}
	if got, want := exportFilenameHint("Ascent vs Lotus", "Ascent", all, ""), "Ascent vs Lotus R1-R12"; got != want {
		t.Errorf("all-rounds hint = %q, want %q", got, want)
	}
	if got, want := exportFilenameHint("", "Ascent", current, ""), "Ascent R3"; got != want {
		t.Errorf("map-name fallback = %q, want %q", got, want)
	}
	if got, want := exportFilenameHint("", "", current, ""), "replay R3"; got != want {
		t.Errorf("empty title fallback = %q, want %q", got, want)
	}
	// EXP-9: the team label prefixes the name, as React joins teams and title.
	if got, want := exportFilenameHint("Lotus", "Lotus", current, "OZE vs CGA"), "OZE vs CGA - Lotus R3"; got != want {
		t.Errorf("team-name hint = %q, want %q", got, want)
	}
	if got, want := exportFilenameHint("", "Lotus", current, "OZE"), "OZE - Lotus R3"; got != want {
		t.Errorf("one-team hint = %q, want %q", got, want)
	}
	if got, want := exportFilenameHint("Lotus", "Lotus", current, "  "), "Lotus R3"; got != want {
		t.Errorf("blank team label hint = %q, want %q", got, want)
	}
}
