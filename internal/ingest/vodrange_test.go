package ingest

import (
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/vod"
)

func TestParseVODTimestamp(t *testing.T) {
	cases := []struct {
		url     string
		wantID  string
		wantSec int
		wantOK  bool
	}{
		{"https://www.youtube.com/watch?v=0xw0Jb5pZP4&t=5120s", "yt:0xw0Jb5pZP4", 5120, true},
		{"https://youtu.be/0xw0Jb5pZP4?t=1h25m20s", "yt:0xw0Jb5pZP4", 5120, true},
		{"https://www.youtube.com/live/0xw0Jb5pZP4?t=3600", "yt:0xw0Jb5pZP4", 3600, true},
		{"https://www.twitch.tv/videos/2123456789?t=01h25m20s", "tw:2123456789", 5120, true},
		{"https://www.youtube.com/watch?v=0xw0Jb5pZP4", "yt:0xw0Jb5pZP4", 0, false},
	}
	for _, tc := range cases {
		id, sec, ok := ParseVODTimestamp(tc.url)
		if id != tc.wantID || sec != tc.wantSec || ok != tc.wantOK {
			t.Errorf("ParseVODTimestamp(%q) = (%q, %d, %v), want (%q, %d, %v)",
				tc.url, id, sec, ok, tc.wantID, tc.wantSec, tc.wantOK)
		}
	}
}

func TestClockSecRoundTrip(t *testing.T) {
	if got := FormatClockSec(5120); got != "1:25:20" {
		t.Fatalf("FormatClockSec(5120) = %q, want 1:25:20", got)
	}
	if sec, ok := ParseClockSec("1:25:20"); !ok || sec != 5120 {
		t.Fatalf("ParseClockSec(1:25:20) = (%d, %v)", sec, ok)
	}
	if sec, ok := ParseClockSec("45:10"); !ok || sec != 2710 {
		t.Fatalf("ParseClockSec(45:10) = (%d, %v)", sec, ok)
	}
}

func TestEstimateVLRMapVODRange(t *testing.T) {
	maps := []VLRMapInfo{
		{
			MapIndex: 0, MapName: "Ascent", ScoreA: 13, ScoreB: 9, Supported: true,
			VodURLs: []string{
				"https://www.twitch.tv/videos/999?t=01h00m00s",
				"https://www.youtube.com/watch?v=0xw0Jb5pZP4&t=5120s",
			},
		},
		{
			MapIndex: 1, MapName: "Lotus", ScoreA: 13, ScoreB: 11, Supported: true,
			VodURLs: []string{
				"https://www.youtube.com/watch?v=0xw0Jb5pZP4&t=8900s",
			},
		},
	}

	// Map 0: prefers YouTube ?t=5120s (-30s lead-in = 5090s) and caps at Map 1's 8900s.
	est0 := EstimateVLRMapVODRange(maps, 0, nil, "")
	if !est0.HasTimestamp || est0.Source != VODRangeNextMap {
		t.Fatalf("est0 = %+v, want VODRangeNextMap", est0)
	}
	if est0.StartSec == nil || *est0.StartSec != 5090 {
		t.Fatalf("est0.StartSec = %v, want 5090", est0.StartSec)
	}
	if est0.EndSec == nil || *est0.EndSec != 8900 {
		t.Fatalf("est0.EndSec = %v, want 8900", est0.EndSec)
	}

	// Map 1 (final map): caps via score_estimate = 8900 + 24*160 + 600 = 13340.
	est1 := EstimateVLRMapVODRange(maps, 1, nil, "")
	if est1.Source != VODRangeScoreEstimate {
		t.Fatalf("est1.Source = %q, want %q", est1.Source, VODRangeScoreEstimate)
	}
	if est1.StartSec == nil || *est1.StartSec != 8870 {
		t.Fatalf("est1.StartSec = %v, want 8870", est1.StartSec)
	}
	if est1.EndSec == nil || *est1.EndSec != 13340 {
		t.Fatalf("est1.EndSec = %v, want 13340", est1.EndSec)
	}

	// Archive URL without ?t= flags manual range needed.
	noTS := []VLRMapInfo{{MapIndex: 0, MapName: "Bind", VodURLs: []string{"https://www.youtube.com/watch?v=0xw0Jb5pZP4"}}}
	estNoTS := EstimateVLRMapVODRange(noTS, 0, nil, "")
	if estNoTS.HasTimestamp || estNoTS.Source != VODRangeManualNeeded || estNoTS.StartSec != nil {
		t.Fatalf("estNoTS = %+v, want manual_needed with nil StartSec", estNoTS)
	}
}

// TestEstimateVLRMapVODRangeClampsToTheExtractorLimit pins the case a real
// broadcast produced: the next map starts 4734 s after this one, past the
// extractor's 75-minute cap. The estimate is trimmed to the cap and says so,
// instead of failing the run later with vod.ErrRangeTooLong.
func TestEstimateVLRMapVODRangeClampsToTheExtractorLimit(t *testing.T) {
	maps := []VLRMapInfo{
		{
			MapIndex: 0, MapName: "Ascent", ScoreA: 13, ScoreB: 9, Supported: true,
			VodURLs: []string{"https://www.youtube.com/watch?v=0xw0Jb5pZP4&t=1500s"},
		},
		{
			MapIndex: 1, MapName: "Lotus", ScoreA: 13, ScoreB: 11, Supported: true,
			VodURLs: []string{"https://www.youtube.com/watch?v=0xw0Jb5pZP4&t=6204s"},
		},
	}
	est := EstimateVLRMapVODRange(maps, 0, nil, "")
	if est.Source != VODRangeNextMap {
		t.Fatalf("Source = %q, want %q", est.Source, VODRangeNextMap)
	}
	if est.StartSec == nil || *est.StartSec != 1500-vodStartLeadInSec {
		t.Fatalf("StartSec = %v, want %d", est.StartSec, 1500-vodStartLeadInSec)
	}
	wantEnd := 1500 - vodStartLeadInSec + vod.MaxRangeSeconds
	if est.EndSec == nil || *est.EndSec != wantEnd {
		t.Fatalf("EndSec = %v, want the clamped %d", est.EndSec, wantEnd)
	}
	if got := *est.EndSec - *est.StartSec; got != vod.MaxRangeSeconds {
		t.Errorf("clamped window = %d s, want %d", got, vod.MaxRangeSeconds)
	}
	if len(est.Warnings) != 1 {
		t.Fatalf("Warnings = %v, want the clamp reported once", est.Warnings)
	}
	for _, want := range []string{"1:15:00", "1:39:30", "1:43:24"} {
		if !strings.Contains(est.Warnings[0], want) {
			t.Errorf("warning %q does not mention %s", est.Warnings[0], want)
		}
	}
}

// TestEstimateVLRMapVODRangeClampsTheScoreEstimate covers the other branch: an
// overtime score line makes (rounds*160s + 600s) longer than the cap.
func TestEstimateVLRMapVODRangeClampsTheScoreEstimate(t *testing.T) {
	maps := []VLRMapInfo{{
		MapIndex: 0, MapName: "Sunset", ScoreA: 14, ScoreB: 14, Supported: true,
		VodURLs: []string{"https://www.youtube.com/watch?v=0xw0Jb5pZP4&t=1500s"},
	}}
	est := EstimateVLRMapVODRange(maps, 0, nil, "")
	if est.Source != VODRangeScoreEstimate {
		t.Fatalf("Source = %q, want %q", est.Source, VODRangeScoreEstimate)
	}
	if got := *est.EndSec - *est.StartSec; got != vod.MaxRangeSeconds {
		t.Fatalf("window = %d s, want %d (clamped)", got, vod.MaxRangeSeconds)
	}
	if len(est.Warnings) != 1 {
		t.Fatalf("Warnings = %v, want the clamp reported once", est.Warnings)
	}
}

// TestEstimateVLRMapVODRangeKeepsRangesInsideTheCap checks the clamp is not
// noisy: a window that already fits keeps its exact end and has no warnings.
func TestEstimateVLRMapVODRangeKeepsRangesInsideTheCap(t *testing.T) {
	maps := []VLRMapInfo{{
		MapIndex: 0, MapName: "Ascent", ScoreA: 13, ScoreB: 11, Supported: true,
		VodURLs: []string{"https://www.youtube.com/watch?v=0xw0Jb5pZP4&t=1500s"},
	}}
	est := EstimateVLRMapVODRange(maps, 0, nil, "")
	want := 1500 + (13+11)*vodSecPerRound + vodEndBufferSec
	if est.EndSec == nil || *est.EndSec != want {
		t.Fatalf("EndSec = %v, want the unclamped %d", est.EndSec, want)
	}
	if len(est.Warnings) != 0 {
		t.Fatalf("Warnings = %v, want none for a window inside the cap", est.Warnings)
	}
}
