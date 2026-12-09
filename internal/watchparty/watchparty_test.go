package watchparty

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/scouting"
)

func TestSyncSegmentsToRoundsAndExtendedBreakdown(t *testing.T) {
	analysis := &scouting.Analysis{
		RoundSummary: []scouting.RoundSummaryItem{
			{RoundNumber: 1, WinningSide: "defender", DurationSec: 80},
			{RoundNumber: 2, WinningSide: "attacker", DurationSec: 90},
			{RoundNumber: 3, WinningSide: "defender", DurationSec: 85},
		},
	}
	anchors := BuildRoundAnchors(analysis)
	if len(anchors) != 3 || anchors[0].ScoreA != 0 || anchors[1].ScoreA != 1 || anchors[2].ScoreB != 1 {
		t.Fatalf("unexpected anchors: %+v", anchors)
	}

	samples := []ScoreSample{
		{VODOffsetSec: 3610, LeftScore: 0, RightScore: 0, Valid: true},
		{VODOffsetSec: 3695, LeftScore: 1, RightScore: 0, Valid: true},
		// Streamer pauses on Round 2 (score 1-0 stays for 3 minutes) to break down the execute!
		{VODOffsetSec: 3825, LeftScore: 1, RightScore: 0, Valid: true},
		{VODOffsetSec: 3910, LeftScore: 1, RightScore: 1, Valid: true},
	}
	segs := []Segment{
		{ID: "c0", VODOffsetSec: 3600, DurationSec: 60},
		{ID: "c1", VODOffsetSec: 3660, DurationSec: 60},
		{ID: "c2", VODOffsetSec: 3800, DurationSec: 60},
		{ID: "c3", VODOffsetSec: 3880, DurationSec: 60},
	}

	synced := SyncSegmentsToRounds(anchors, samples, segs)
	if synced[0].RoundNum != 1 {
		t.Fatalf("c0 round = %d, want 1", synced[0].RoundNum)
	}
	if synced[1].RoundNum != 2 || synced[1].IsExtendedBreakdown {
		t.Fatalf("c1 = %+v, want round 2 normal", synced[1])
	}
	if synced[2].RoundNum != 2 || !synced[2].IsExtendedBreakdown {
		t.Fatalf("c2 = %+v, want round 2 extended breakdown", synced[2])
	}
	if synced[3].RoundNum != 3 {
		t.Fatalf("c3 round = %d, want 3", synced[3].RoundNum)
	}
}

func TestRoundVODLinksGroupsAndSortsByRound(t *testing.T) {
	tracks := []TrackIndex{
		{
			Streamer: "Sliggy",
			Platform: "twitch",
			Language: "en",
			Segments: []Segment{
				{RoundNum: 2, VODOffsetSec: 3740, DeepLinkURL: "https://example.com/t=3740", Topic: "retake_defense", IsExtendedBreakdown: true},
				{RoundNum: 0, VODOffsetSec: 3500},
				{RoundNum: 2, VODOffsetSec: 3620, DeepLinkURL: "https://example.com/t=3620", Text: "B split execute"},
				{RoundNum: 1, VODOffsetSec: 3660, DeepLinkURL: "https://example.com/t=3660"},
			},
		},
		{
			Streamer: "Laz",
			Platform: "youtube",
			Language: "ja",
			Segments: []Segment{
				{RoundNum: 1, VODOffsetSec: 3580, DeepLinkURL: "https://example.com/t=3580"},
			},
		},
	}

	links := RoundVODLinks(tracks)
	if len(links) != 2 {
		t.Fatalf("RoundVODLinks rounds = %d, want 2 (round 0 must be skipped)", len(links))
	}
	if _, ok := links[0]; ok {
		t.Fatalf("RoundVODLinks unexpectedly contains round 0: %+v", links[0])
	}

	round1 := links[1]
	if len(round1) != 2 {
		t.Fatalf("round 1 links = %d, want 2", len(round1))
	}
	if round1[0].Streamer != "Laz" || round1[0].Platform != "youtube" || round1[0].Language != "ja" {
		t.Fatalf("round 1 first link = %+v, want Laz/youtube/ja", round1[0])
	}
	if round1[0].VODOffsetSec != 3580 || round1[1].VODOffsetSec != 3660 {
		t.Fatalf("round 1 offsets = [%d %d], want [3580 3660]", round1[0].VODOffsetSec, round1[1].VODOffsetSec)
	}
	if round1[0].DeepLinkURL != "https://example.com/t=3580" {
		t.Fatalf("round 1 deep link = %q", round1[0].DeepLinkURL)
	}

	round2 := links[2]
	if len(round2) != 2 {
		t.Fatalf("round 2 links = %d, want 2", len(round2))
	}
	if round2[0].VODOffsetSec != 3620 || round2[1].VODOffsetSec != 3740 {
		t.Fatalf("round 2 offsets = [%d %d], want [3620 3740]", round2[0].VODOffsetSec, round2[1].VODOffsetSec)
	}
	if round2[0].Text != "B split execute" {
		t.Fatalf("round 2 first text = %q, want the segment text", round2[0].Text)
	}
	if round2[1].Text != "retake_defense" || !round2[1].IsExtendedBreakdown {
		t.Fatalf("round 2 second link = %+v, want topic text and extended breakdown", round2[1])
	}
	if round2[0].IsExtendedBreakdown {
		t.Fatalf("round 2 first link = %+v, want a normal segment", round2[0])
	}
}

func TestReplayToReplayAndRoundSearch(t *testing.T) {
	dir := t.TempDir()
	idxA := &RoundIndex{
		Version:  1,
		ReplayID: "match_a",
		MapCode:  "Ascent",
		Rounds: []IndexedRound{
			{ReplayID: "match_a", MapCode: "Ascent", RoundNumber: 4, AttackStyle: "split_execute", PlantSite: "B", Embedding: []float32{1, 0, 0}},
			{ReplayID: "match_a", MapCode: "Ascent", RoundNumber: 9, AttackStyle: "fast_rush", PlantSite: "A", Embedding: []float32{0, 1, 0}},
		},
	}
	idxB := &RoundIndex{
		Version:  1,
		ReplayID: "match_b",
		MapCode:  "Ascent",
		Rounds: []IndexedRound{
			{ReplayID: "match_b", MapCode: "Ascent", RoundNumber: 7, AttackStyle: "split_execute", PlantSite: "B", Embedding: []float32{0.95, 0.05, 0}},
		},
	}
	if err := SaveRoundIndex(filepath.Join(dir, "rounds_match_a.json"), idxA); err != nil {
		t.Fatal(err)
	}
	if err := SaveRoundIndex(filepath.Join(dir, "rounds_match_b.json"), idxB); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadRoundDir(dir)
	if err != nil || len(loaded) != 2 {
		t.Fatalf("LoadRoundDir err=%v len=%d", err, len(loaded))
	}

	// Replay-to-Replay: find rounds in OTHER matches similar to match_a R4
	simHits, err := FindSimilarRounds(loaded, "match_a", 4, RoundSearchFilter{ExcludeReplayID: "match_a", TopK: 3})
	if err != nil || len(simHits) != 1 || simHits[0].Round.ReplayID != "match_b" || simHits[0].Round.RoundNumber != 7 {
		t.Fatalf("unexpected Replay-to-Replay hits: err=%v hits=%+v", err, simHits)
	}
}

func TestEnrichPlaybookAndMarkdown(t *testing.T) {
	pb := &scouting.Playbook{
		SchemaVersion: scouting.PlaybookSchemaVersion,
		Title:         "ENVY vs YFP Scouting",
		TargetTeam:    "YFP",
		MapName:       "Ascent",
		Patterns: []scouting.PlaybookPattern{
			{Side: "ATK", Name: "B Split Execute", Rounds: []int{2, 6}, Wins: 1, Losses: 1, Description: "Market + B Main split."},
		},
	}
	roundIdx := &RoundIndex{
		ReplayID: "m1",
		Rounds: []IndexedRound{
			{RoundNumber: 2, AttackStyle: "split_execute", DefenseStyle: "retake_setup"},
			{RoundNumber: 6, AttackStyle: "split_execute", DefenseStyle: "standard_spread"},
		},
	}
	tracks := []*TrackIndex{
		{
			Streamer: "Sliggy",
			Language: "en",
			Segments: []Segment{
				{RoundNum: 2, Topic: "site_execute", TacticalProb: 0.82, IsExtendedBreakdown: true, DeepLinkURL: "https://www.twitch.tv/videos/2949268840?t=1h02m00s"},
				{RoundNum: 6, Topic: "economy_buy", TacticalProb: 0.70, DeepLinkURL: "https://www.twitch.tv/videos/2949268840?t=1h06m00s"},
			},
		},
	}

	ep := EnrichPlaybook(pb, roundIdx, tracks)
	if ep.AttackStyleCounts["split_execute"] != 2 {
		t.Fatalf("AttackStyleCounts = %+v", ep.AttackStyleCounts)
	}
	if len(ep.PatternRefs["B Split Execute"]) != 2 {
		t.Fatalf("PatternRefs = %+v", ep.PatternRefs)
	}
	md := RenderEnrichedPlaybookMarkdown(ep)
	for _, want := range []string{"AI Tactical Tag Summary", "`split_execute` (2)", "Watch Party Commentary by Pattern", "[Pause Breakdown]", "https://www.twitch.tv/videos/2949268840?t=1h02m00s"} {
		if !strings.Contains(md, want) {
			t.Fatalf("rendered markdown missing %q:\n%s", want, md)
		}
	}
}
