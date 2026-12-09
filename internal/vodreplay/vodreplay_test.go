package vodreplay

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/minimap"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/rounds"
	"github.com/sitne/vlreplay/internal/viewer"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

const (
	testMapURL      = "/Game/Maps/Ascent/Ascent"
	testXMultiplier = 7.2e-5
	testYMultiplier = -7.2e-5
)

// testAgentSlugs are the ten agents syntheticAnalysis assigns, one per roster
// slot. Each side picks a distinct agent, which is the shape a real match has.
var testAgentSlugs = []string{
	"jett", "omen", "sova", "raze", "neon",
	"cypher", "sage", "killjoy", "viper", "breach",
}

// testAgentDisplay returns the display name testMetadata uses for a slug.
func testAgentDisplay(slug string) string {
	return strings.ToUpper(slug[:1]) + slug[1:]
}

// testMetadata is a one-map asset catalog with the calibration multipliers a
// real map asset carries and one agent asset per testAgentSlugs entry.
func testMetadata() *assets.Metadata {
	agents := make(map[string]assets.AgentAsset, len(testAgentSlugs))
	for _, slug := range testAgentSlugs {
		agents[slug] = assets.AgentAsset{
			UUID:          "agent-" + slug,
			DisplayName:   testAgentDisplay(slug),
			DeveloperName: testAgentDisplay(slug),
		}
	}
	return &assets.Metadata{
		MapsByUrl: map[string]assets.MapAsset{
			testMapURL: {
				UUID:         "map-ascent",
				DisplayName:  "Ascent",
				MapURL:       testMapURL,
				XMultiplier:  testXMultiplier,
				YMultiplier:  testYMultiplier,
				XScalarToAdd: 0.5,
				YScalarToAdd: 0.5,
			},
		},
		AgentsByDev: agents,
	}
}

// testMapAsset returns the single map asset testMetadata carries.
func testMapAsset(t *testing.T) *assets.MapAsset {
	t.Helper()
	m := testMetadata().MapsByUrl[testMapURL]
	return &m
}

// worldPath is the synthetic trajectory every test analysis follows: a slow
// diagonal walk whose world position is a linear function of the analysis
// clock, so an interpolated movement binary reproduces it exactly.
func worldPath(tMs int64, slot int) (float64, float64) {
	t := float64(tMs)
	return 400 + float64(slot)*50 + t*0.004, 400 + float64(slot)*30 + t*0.003
}

// syntheticAnalysis builds an analysis of playerCount agents stepping from
// startMs to endMs. Positions are converted through viewer.WorldToRawUV so the
// normalised coordinates are the ones vodanalyze would report for that world
// path.
func syntheticAnalysis(t *testing.T, playerCount int, startMs, endMs, stepMs int64) *vodanalyze.Analysis {
	t.Helper()
	m := testMapAsset(t)
	analysis := &vodanalyze.Analysis{MapName: "ascent", FPS: 2, Frames: []vodanalyze.Frame{}}
	for tMs := startMs; tMs <= endMs; tMs += stepMs {
		frame := vodanalyze.Frame{TMs: tMs, Agents: []vodanalyze.TrackedAgent{}}
		for slot := 0; slot < playerCount; slot++ {
			worldX, worldY := worldPath(tMs, slot)
			uv := viewer.WorldToRawUV(worldX, worldY, m)
			role := "atk"
			if slot%2 == 1 {
				role = "def"
			}
			frame.Agents = append(frame.Agents, vodanalyze.TrackedAgent{
				ID:    fmt.Sprintf("a%d", slot+1),
				Agent: testAgentSlugs[slot%len(testAgentSlugs)],
				Role:  role,
				X:     uv.U,
				Y:     uv.V,
				Score: 0.9,
			})
		}
		analysis.Frames = append(analysis.Frames, frame)
	}
	return analysis
}

// testRounds is a two-round match: a 40 s round and a 40 s round one second
// later, both longer than the default 30 s buy phase. Both are buy-phase starts,
// which is the only start kind the buy phase may be estimated for.
func testRounds() []rounds.Round {
	return []rounds.Round{
		{Number: 1, StartMs: 0, EndMs: 40_000, Winner: rounds.WinnerAtk, ScoreAtk: 0, ScoreDef: 0, Confidence: 0.9, StartKind: rounds.StartBuy},
		{Number: 2, StartMs: 41_000, EndMs: 81_000, Winner: rounds.WinnerDef, ScoreAtk: 1, ScoreDef: 0, Confidence: 0.8, StartKind: rounds.StartBuy},
	}
}

// loadBundle reads the bundle's replay.json back through replay.Load, the same
// path the app uses.
func loadBundle(t *testing.T, dir string, meta *assets.Metadata) (*replay.Bundle, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "replay.json"))
	if err != nil {
		t.Fatalf("read replay.json: %v", err)
	}
	bundle, err := replay.Load(&library.LoadedReplay{ID: "vod-test", Source: library.SourceVLRR, RawJSON: raw}, meta)
	if err != nil {
		t.Fatalf("replay.Load rejected the bundle: %v", err)
	}
	return bundle, raw
}

// TestBuildWritesLoadableBundle is the contract test: a synthetic two-round,
// ten-player analysis becomes a bundle directory that replay.Load,
// replay.Validate and replay's movement sampler all accept, and the poses it
// draws are the world positions the analysis was built from.
func TestBuildWritesLoadableBundle(t *testing.T) {
	dir := t.TempDir()
	meta := testMetadata()
	analysis := syntheticAnalysis(t, 10, 0, 81_000, 500)

	bundle, err := Build(analysis, testRounds(), meta, Options{
		Dir: dir, ReplayID: "vod-test", BuyPhaseMs: DefaultBuyPhaseMs,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, name := range []string{"replay.json", "summary.json", "rounds/r00.bin", "rounds/r01.bin"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Fatalf("bundle is missing %s: %v", name, err)
		}
	}
	if bundle.BundleDir() != dir {
		t.Errorf("BundleDir() = %q, want %q", bundle.BundleDir(), dir)
	}
	if bundle.Source != library.SourceVLRR {
		t.Errorf("Source = %q, want %q", bundle.Source, library.SourceVLRR)
	}
	if len(bundle.Warnings) != 0 {
		t.Errorf("Build recorded warnings for a complete analysis: %v", bundle.Warnings)
	}

	loaded, _ := loadBundle(t, dir, meta)
	if len(loaded.Warnings) != 0 {
		t.Errorf("replay.Load recorded warnings for a complete bundle: %v", loaded.Warnings)
	}
	if warnings := replay.Validate(loaded); len(warnings) != 0 {
		t.Errorf("replay.Validate rejected the bundle's content: %v", warnings)
	}
	if loaded.Version != replay.BundleVersion {
		t.Errorf("version = %d, want %d", loaded.Version, replay.BundleVersion)
	}
	if loaded.MapURL != testMapURL {
		t.Errorf("mapUrl = %q, want %q", loaded.MapURL, testMapURL)
	}
	if loaded.DurationMs != 81_000 {
		t.Errorf("durationMs = %d, want 81000", loaded.DurationMs)
	}
	if len(loaded.Players) != 10 {
		t.Fatalf("players = %d, want 10", len(loaded.Players))
	}
	for slot := range loaded.Players {
		player := &loaded.Players[slot]
		if want := fmt.Sprintf("a%d", slot+1); player.Subject != want {
			t.Errorf("player %d subject = %q, want %q", slot, player.Subject, want)
		}
		if player.Slot != slot {
			t.Errorf("player %d slot = %d, want %d", slot, player.Slot, slot)
		}
		slug := testAgentSlugs[slot%len(testAgentSlugs)]
		if want := "agent-" + slug; player.AgentUUID != want {
			t.Errorf("player %d agentUUID = %q, want %q", slot, player.AgentUUID, want)
		}
		if want := testAgentDisplay(slug); player.AgentName != want || player.DeveloperName != want {
			t.Errorf("player %d agent = %q/%q, want %q", slot, player.AgentName, player.DeveloperName, want)
		}
		wantTeam := "attacker"
		if slot%2 == 1 {
			wantTeam = "defender"
		}
		if player.StartTeam != wantTeam {
			t.Errorf("player %d startTeam = %q, want %q", slot, player.StartTeam, wantTeam)
		}
	}

	if len(loaded.Rounds) != 2 {
		t.Fatalf("rounds = %d, want 2", len(loaded.Rounds))
	}
	first, second := loaded.Rounds[0], loaded.Rounds[1]
	if first.ResetMs != 0 || first.StartMs != 0 || first.BuyEndMs != 30_000 || first.EndMs != 40_000 {
		t.Errorf("round 0 timing = reset %d start %d buyEnd %d end %d, want 0/0/30000/40000",
			first.ResetMs, first.StartMs, first.BuyEndMs, first.EndMs)
	}
	if first.RoundNumber != 0 || first.Index != 0 || first.AttackerStartTeam != "attacker" {
		t.Errorf("round 0 identity = %+v", first)
	}
	if first.WinningSide == nil || *first.WinningSide != "attacker" {
		t.Errorf("round 0 winningSide = %v, want attacker", first.WinningSide)
	}
	if second.ResetMs != 41_000 || second.BuyEndMs != 71_000 || second.EndMs != 81_000 {
		t.Errorf("round 1 timing = reset %d buyEnd %d end %d, want 41000/71000/81000",
			second.ResetMs, second.BuyEndMs, second.EndMs)
	}
	if second.ScoreAttackerStart != 1 || second.ScoreDefenderStart != 0 {
		t.Errorf("round 1 scores = atk %d def %d, want 1/0", second.ScoreAttackerStart, second.ScoreDefenderStart)
	}
	for i := range loaded.Rounds {
		if want := fmt.Sprintf("rounds/r%02d.bin", i); loaded.Rounds[i].MovementFile != want {
			t.Errorf("round %d movementFile = %q, want %q", i, loaded.Rounds[i].MovementFile, want)
		}
	}

	loaded.SetDir(dir)
	if problems := loaded.ValidateMovements(); len(problems) != 0 {
		t.Fatalf("movement binaries do not match their rounds: %v", problems)
	}
	for _, check := range []struct {
		round int
		tMs   int64
		slot  int
	}{
		{round: 0, tMs: 20_000, slot: 3},
		{round: 0, tMs: 0, slot: 0},
		{round: 1, tMs: 60_800, slot: 7},
	} {
		wantX, wantY := worldPath(check.tMs, check.slot)
		poses := loaded.PoseAt(check.round, float64(check.tMs))
		pose := poses[check.slot]
		if !pose.Valid {
			t.Fatalf("round %d %d ms slot %d: pose is not valid", check.round, check.tMs, check.slot)
		}
		if math.Abs(pose.X-wantX) > 0.5 || math.Abs(pose.Y-wantY) > 0.5 {
			t.Errorf("round %d %d ms slot %d: pose = (%.3f, %.3f), want (%.3f, %.3f)",
				check.round, check.tMs, check.slot, pose.X, pose.Y, wantX, wantY)
		}
	}
}

// TestBuildSummaryDocument checks the listing document beside replay.json.
func TestBuildSummaryDocument(t *testing.T) {
	dir := t.TempDir()
	analysis := syntheticAnalysis(t, 10, 0, 40_000, 500)
	if _, err := Build(analysis, testRounds()[:1], testMetadata(), Options{Dir: dir, ReplayID: "vod-test"}); err != nil {
		t.Fatalf("Build: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "summary.json"))
	if err != nil {
		t.Fatalf("read summary.json: %v", err)
	}
	var summary struct {
		Version     int      `json:"version"`
		ReplayID    string   `json:"replayId"`
		MapName     string   `json:"mapName"`
		MapURL      string   `json:"mapUrl"`
		DurationMs  int64    `json:"durationMs"`
		RoundCount  int      `json:"roundCount"`
		PlayerCount int      `json:"playerCount"`
		Warnings    []string `json:"warnings"`
	}
	if err := json.Unmarshal(raw, &summary); err != nil {
		t.Fatalf("decode summary.json: %v", err)
	}
	if summary.Version != replay.BundleVersion || summary.ReplayID != "vod-test" {
		t.Errorf("summary header = %+v", summary)
	}
	if summary.MapName != "Ascent" || summary.MapURL != testMapURL {
		t.Errorf("summary map = %q %q, want Ascent %q", summary.MapName, summary.MapURL, testMapURL)
	}
	if summary.DurationMs != 40_000 || summary.RoundCount != 1 || summary.PlayerCount != 10 {
		t.Errorf("summary counts = %+v", summary)
	}
	// The round input carries no buy timing, so Build estimates it and says so.
	if len(summary.Warnings) != 1 || !strings.Contains(summary.Warnings[0], "buyEndMs was estimated") {
		t.Errorf("summary warnings = %v, want the buy-phase estimate", summary.Warnings)
	}
}

// TestBuildFewerThanTenPlayers proves a partial roster is kept as tracked and
// surfaced as a warning, not padded or refused: replay.Validate's own
// "want 10" warning then reaches a caller that loads the bundle.
func TestBuildFewerThanTenPlayers(t *testing.T) {
	dir := t.TempDir()
	analysis := syntheticAnalysis(t, 6, 0, 40_000, 500)
	bundle, err := Build(analysis, testRounds()[:1], testMetadata(), Options{Dir: dir, ReplayID: "partial"})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(bundle.Players) != 6 {
		t.Fatalf("players = %d, want the 6 tracked agents", len(bundle.Players))
	}
	if !hasWarning(bundle.Warnings, "tracked 6 agents") {
		t.Errorf("Build warnings = %v, want a partial-roster warning", bundle.Warnings)
	}

	loaded, _ := loadBundle(t, dir, testMetadata())
	if len(loaded.Players) != 6 {
		t.Fatalf("loaded players = %d, want 6", len(loaded.Players))
	}
	if !hasWarning(loaded.Warnings, "want 10") {
		t.Errorf("load warnings = %v, want replay.Validate's roster warning", loaded.Warnings)
	}
	loaded.SetDir(dir)
	if problems := loaded.ValidateMovements(); len(problems) != 0 {
		t.Errorf("movement binaries do not match a 6-player roster: %v", problems)
	}
}

// TestBuildRejectsAnOverfullRoster is the bundle invariant: more than ten
// tracked players would be silently outside the slots the viewer draws, so
// Build refuses instead of writing a bundle replay.Validate only warns about.
func TestBuildRejectsAnOverfullRoster(t *testing.T) {
	dir := t.TempDir()
	analysis := syntheticAnalysis(t, 11, 0, 10_000, 500)
	_, err := Build(analysis, testRounds()[:1], testMetadata(), Options{Dir: dir, ReplayID: "overflow"})
	if !errors.Is(err, ErrTooManyPlayers) {
		t.Fatalf("Build error = %v, want ErrTooManyPlayers", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "replay.json")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("Build wrote replay.json despite the overfull roster: %v", statErr)
	}
}

// TestBuildHoldsStaleTrackAtTheLastConfirmedSpot checks a track that stops
// being detected stays on the map: the last confirmed coordinates are held with
// the valid bit clear, which the viewer draws as a dimmed estimated icon
// instead of dropping the player.
func TestBuildHoldsStaleTrackAtTheLastConfirmedSpot(t *testing.T) {
	dir := t.TempDir()
	m := testMapAsset(t)
	// slot 0 is tracked for the whole round, slot 1 only for its first 500 ms.
	analysis := &vodanalyze.Analysis{MapName: "ascent", FPS: 2, Frames: []vodanalyze.Frame{}}
	for tMs := int64(0); tMs <= 10_000; tMs += 500 {
		frame := vodanalyze.Frame{TMs: tMs}
		for slot := 0; slot < 2; slot++ {
			if slot == 1 && tMs > 500 {
				continue
			}
			x, y := worldPath(tMs, slot)
			uv := viewer.WorldToRawUV(x, y, m)
			frame.Agents = append(frame.Agents, vodanalyze.TrackedAgent{
				ID: fmt.Sprintf("a%d", slot+1), Agent: "jett", Role: "atk", X: uv.U, Y: uv.V,
			})
		}
		analysis.Frames = append(analysis.Frames, frame)
	}
	roundInput := []rounds.Round{{Number: 1, StartMs: 0, EndMs: 10_000, Winner: rounds.WinnerDef}}
	bundle, err := Build(analysis, roundInput, testMetadata(), Options{
		Dir: dir, ReplayID: "stale", BuyPhaseMs: 5_000, MaxSampleGapMs: 2_000,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	bundle.SetDir(dir)

	pose := bundle.PoseAt(0, 9_000)[1]
	if pose.Valid {
		t.Fatalf("stale track is still valid at 9000 ms: %+v", pose)
	}
	wantX, wantY := worldPath(500, 1)
	if math.Abs(pose.X-wantX) > 1 || math.Abs(pose.Y-wantY) > 1 {
		t.Errorf("stale pose = (%.3f, %.3f), want the last confirmed (%.3f, %.3f)",
			pose.X, pose.Y, wantX, wantY)
	}
	if live := bundle.PoseAt(0, 9_000)[0]; !live.Valid {
		t.Errorf("the continuously tracked slot lost its pose at 9000 ms: %+v", live)
	}
}

// TestBuildRejectsUnusableInput covers every input Build refuses outright,
// because the bundle it would write could not be loaded back.
func TestBuildRejectsUnusableInput(t *testing.T) {
	dir := t.TempDir()
	analysis := syntheticAnalysis(t, 10, 0, 40_000, 500)
	noPlayers := &vodanalyze.Analysis{
		MapName: "ascent", FPS: 2,
		Frames: []vodanalyze.Frame{{TMs: 0}, {TMs: 500}},
	}
	unknownMap := syntheticAnalysis(t, 10, 0, 40_000, 500)
	unknownMap.MapName = "not-a-map"
	otherMap := testMetadata()
	delete(otherMap.MapsByUrl, testMapURL)

	cases := []struct {
		name     string
		analysis *vodanalyze.Analysis
		rounds   []rounds.Round
		meta     *assets.Metadata
		opts     Options
		want     error
	}{
		{name: "nil analysis", analysis: nil, rounds: testRounds(), meta: testMetadata(), opts: Options{Dir: dir}, want: ErrEmptyAnalysis},
		{name: "no frames", analysis: &vodanalyze.Analysis{MapName: "ascent"}, rounds: testRounds(), meta: testMetadata(), opts: Options{Dir: dir}, want: ErrEmptyAnalysis},
		{name: "no rounds", analysis: analysis, rounds: nil, meta: testMetadata(), opts: Options{Dir: dir}, want: ErrNoRounds},
		{name: "no metadata", analysis: analysis, rounds: testRounds(), meta: nil, opts: Options{Dir: dir}, want: ErrNoMetadata},
		{name: "no directory", analysis: analysis, rounds: testRounds(), meta: testMetadata(), opts: Options{}, want: ErrNoOutputDir},
		{name: "unknown map", analysis: unknownMap, rounds: testRounds(), meta: testMetadata(), opts: Options{Dir: dir}, want: ErrUnknownMap},
		{name: "map missing from metadata", analysis: analysis, rounds: testRounds(), meta: otherMap, opts: Options{Dir: dir}, want: ErrUnknownMap},
		{name: "no players", analysis: noPlayers, rounds: testRounds(), meta: testMetadata(), opts: Options{Dir: dir}, want: ErrNoPlayers},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bundle, err := Build(tc.analysis, tc.rounds, tc.meta, tc.opts)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Build error = %v, want %v", err, tc.want)
			}
			if bundle != nil {
				t.Errorf("Build returned a bundle alongside %v", err)
			}
		})
	}
}

// TestBuildRepairsRoundTimings checks the round repairs that keep the written
// bundle loadable: a zero-length round and an unsorted round list. Both are
// warnings on the built bundle, and replay still reads the result.
func TestBuildRepairsRoundTimings(t *testing.T) {
	dir := t.TempDir()
	analysis := syntheticAnalysis(t, 10, 0, 5_000, 500)
	roundInput := []rounds.Round{
		{Number: 2, StartMs: 1_000, EndMs: 1_000, Winner: rounds.WinnerAtk},
		{Number: 1, StartMs: 500, EndMs: 4_000, Winner: rounds.WinnerDef},
	}
	bundle, err := Build(analysis, roundInput, testMetadata(), Options{Dir: dir, ReplayID: "repaired"})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !hasWarning(bundle.Warnings, "clamped to a 1 ms window") {
		t.Errorf("Build warnings = %v, want the zero-length round repair", bundle.Warnings)
	}
	if !hasWarning(bundle.Warnings, "not in start-time order") {
		t.Errorf("Build warnings = %v, want the round-order repair", bundle.Warnings)
	}

	loaded, _ := loadBundle(t, dir, testMetadata())
	if len(loaded.Rounds) != 2 {
		t.Fatalf("loaded rounds = %d, want 2", len(loaded.Rounds))
	}
	if loaded.Rounds[0].ResetMs != 500 || loaded.Rounds[1].ResetMs != 1_000 {
		t.Errorf("round order = %d, %d; want 500, 1000", loaded.Rounds[0].ResetMs, loaded.Rounds[1].ResetMs)
	}
	if got := loaded.Rounds[1].EndMs; got != 1_001 {
		t.Errorf("clamped round endMs = %d, want 1001", got)
	}
	// Overlapping rounds are a warning, not a load failure.
	if !hasWarning(loaded.Warnings, "inside round") {
		t.Errorf("load warnings = %v, want the overlap warning", loaded.Warnings)
	}
}

// TestBuildBuyPhaseOption checks an explicit buy phase is used verbatim and is
// not reported as an estimate.
func TestBuildBuyPhaseOption(t *testing.T) {
	dir := t.TempDir()
	analysis := syntheticAnalysis(t, 10, 0, 40_000, 500)
	bundle, err := Build(analysis, testRounds()[:1], testMetadata(), Options{
		Dir: dir, ReplayID: "buy", BuyPhaseMs: 45_000,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if got := bundle.Rounds[0].BuyEndMs; got != 40_000 {
		// 45 s would run past the 40 s round, so it is clamped to the end.
		t.Errorf("buyEndMs = %d, want the round end 40000", got)
	}
	if hasWarning(bundle.Warnings, "buyEndMs was estimated") {
		t.Errorf("Build warned about estimating a buy phase the caller supplied: %v", bundle.Warnings)
	}
}

// estimatedRounds runs the real round estimator over a synthetic two-round HUD
// series: an attacker win followed by a defender win. It is the shape the VOD
// pipeline hands to Build.
func estimatedRounds(t *testing.T) []rounds.Round {
	t.Helper()
	var observations []rounds.Observation
	tMs := int64(0)
	hold := func(seconds, timer, atk, def int, buy bool) {
		for i := 0; i < seconds*2; i++ {
			atkValue, defValue := atk, def
			observations = append(observations, rounds.Observation{
				TMs:        tMs,
				RoundTimer: &timer,
				ScoreAtk:   &atkValue,
				ScoreDef:   &defValue,
				BuyPhase:   buy,
			})
			tMs += 500
		}
	}
	// Round 1: buy phase, live countdown, then the attacker score increase.
	hold(2, 100, 0, 0, true)
	hold(4, 98, 0, 0, false)
	hold(3, 94, 1, 0, false)
	// Round 2: the same shape, won by the defenders.
	hold(2, 100, 1, 0, true)
	hold(4, 98, 1, 0, false)
	hold(3, 94, 1, 1, false)

	estimated, err := rounds.Estimate(observations, rounds.Options{})
	if err != nil {
		t.Fatalf("rounds.Estimate: %v", err)
	}
	if len(estimated) != 2 {
		t.Fatalf("rounds.Estimate returned %d rounds, want 2: %+v", len(estimated), estimated)
	}
	return estimated
}

// TestBuildReflectsRoundsResult checks the bridge itself: a []rounds.Round from
// the estimator keeps its winner and scores in the written replay bundle.
func TestBuildReflectsRoundsResult(t *testing.T) {
	dir := t.TempDir()
	analysis := syntheticAnalysis(t, 10, 0, 18_000, 500)
	bundle, err := Build(analysis, estimatedRounds(t), testMetadata(), Options{
		Dir: dir, ReplayID: "rounds-wire", BuyPhaseMs: DefaultBuyPhaseMs,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(bundle.Warnings) != 0 {
		t.Errorf("Build warnings = %v, want none for confident rounds", bundle.Warnings)
	}

	want := []struct {
		side     string
		atk, def int
	}{
		{side: "attacker", atk: 1, def: 0},
		{side: "defender", atk: 1, def: 1},
	}
	if len(bundle.Rounds) != len(want) {
		t.Fatalf("rounds = %d, want %d", len(bundle.Rounds), len(want))
	}
	for i, expected := range want {
		round := bundle.Rounds[i]
		if round.WinningSide == nil || *round.WinningSide != expected.side {
			t.Errorf("round %d winningSide = %v, want %s", i, round.WinningSide, expected.side)
		}
		if round.ScoreAttackerStart != expected.atk || round.ScoreDefenderStart != expected.def {
			t.Errorf("round %d score = atk %d def %d, want %d/%d",
				i, round.ScoreAttackerStart, round.ScoreDefenderStart, expected.atk, expected.def)
		}
	}

	loaded, _ := loadBundle(t, dir, testMetadata())
	if len(loaded.Rounds) != len(want) {
		t.Fatalf("loaded rounds = %d, want %d", len(loaded.Rounds), len(want))
	}
	for i, expected := range want {
		round := loaded.Rounds[i]
		if round.WinningSide == nil || *round.WinningSide != expected.side {
			t.Errorf("loaded round %d winningSide = %v, want %s", i, round.WinningSide, expected.side)
		}
		if round.ScoreAttackerStart != expected.atk || round.ScoreDefenderStart != expected.def {
			t.Errorf("loaded round %d score = atk %d def %d, want %d/%d",
				i, round.ScoreAttackerStart, round.ScoreDefenderStart, expected.atk, expected.def)
		}
	}
}

// TestBuildKeepsScoreMonotonic checks the cumulative score the bundle reports
// never decreases from one round to the next.
func TestBuildKeepsScoreMonotonic(t *testing.T) {
	dir := t.TempDir()
	analysis := syntheticAnalysis(t, 10, 0, 18_000, 500)
	bundle, err := Build(analysis, estimatedRounds(t), testMetadata(), Options{
		Dir: dir, ReplayID: "rounds-monotonic", BuyPhaseMs: DefaultBuyPhaseMs,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(bundle.Rounds) != 2 {
		t.Fatalf("rounds = %d, want 2", len(bundle.Rounds))
	}
	for i := 1; i < len(bundle.Rounds); i++ {
		previous, current := bundle.Rounds[i-1], bundle.Rounds[i]
		if current.ScoreAttackerStart < previous.ScoreAttackerStart {
			t.Errorf("round %d attacker score %d is below round %d's %d",
				i, current.ScoreAttackerStart, i-1, previous.ScoreAttackerStart)
		}
		if current.ScoreDefenderStart < previous.ScoreDefenderStart {
			t.Errorf("round %d defender score %d is below round %d's %d",
				i, current.ScoreDefenderStart, i-1, previous.ScoreDefenderStart)
		}
	}
}

// TestBuildWarnsOnLowConfidenceRound checks the estimator's confidence reaches
// the caller: a round below 0.5 is called out as an estimate, 0.5 is not.
func TestBuildWarnsOnLowConfidenceRound(t *testing.T) {
	for _, tc := range []struct {
		name       string
		confidence float64
		want       bool
	}{
		{name: "below the threshold", confidence: 0.49, want: true},
		{name: "at the threshold", confidence: 0.5, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			analysis := syntheticAnalysis(t, 10, 0, 40_000, 500)
			input := []rounds.Round{{
				Number: 1, StartMs: 0, EndMs: 40_000, Winner: rounds.WinnerAtk, Confidence: tc.confidence,
			}}
			bundle, err := Build(analysis, input, testMetadata(), Options{
				Dir: dir, ReplayID: "low-confidence", BuyPhaseMs: DefaultBuyPhaseMs,
			})
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if got := hasWarning(bundle.Warnings, "round 1 is estimated"); got != tc.want {
				t.Errorf("low-confidence warning = %v, want %v (warnings %v)", got, tc.want, bundle.Warnings)
			}
		})
	}
}

// hasWarning reports whether warnings contains substr.
func hasWarning(warnings []string, substr string) bool {
	for _, warning := range warnings {
		if strings.Contains(warning, substr) {
			return true
		}
	}
	return false
}

// agentTrackAnalysis builds a one-player analysis whose track is labelled with
// labels in order, one frame each.
func agentTrackAnalysis(labels []string, scores []float64) *vodanalyze.Analysis {
	analysis := &vodanalyze.Analysis{MapName: "ascent", FPS: 2}
	for i, label := range labels {
		score := 0.9
		if i < len(scores) {
			score = scores[i]
		}
		analysis.Frames = append(analysis.Frames, vodanalyze.Frame{
			TMs: int64(i) * 500,
			Agents: []vodanalyze.TrackedAgent{{
				ID: "a1", Agent: label, Role: "atk", X: 0.5, Y: 0.5, Score: score,
			}},
		})
	}
	return analysis
}

// TestBuildKeepsOneAgentIdentityPerTrack pins the identity contract: a VALORANT
// player keeps one agent for the whole map, so a single misread frame must not
// split the track, create a second player, or rename the player.
func TestBuildKeepsOneAgentIdentityPerTrack(t *testing.T) {
	dir := t.TempDir()
	analysis := agentTrackAnalysis([]string{"chamber", "jett", "jett", "jett", "jett"}, nil)
	bundle, err := Build(analysis, testRounds()[:1], testMetadata(), Options{
		Dir: dir, ReplayID: "agent-mode", BuyPhaseMs: DefaultBuyPhaseMs,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(bundle.Players) != 1 {
		t.Fatalf("players = %d, want the one tracked player", len(bundle.Players))
	}
	player := bundle.Players[0]
	if player.AgentUUID != "agent-jett" {
		t.Errorf("agentUUID = %q, want agent-jett (the majority label)", player.AgentUUID)
	}
	if player.AgentName != "Jett" || player.DeveloperName != "Jett" {
		t.Errorf("agent = %q/%q, want the single Jett identity", player.AgentName, player.DeveloperName)
	}
}

// TestBuildBreaksAnAgentVoteTieByScore pins the deterministic tie-break when the
// detector is evenly split: the higher summed score decides, and the player
// still carries exactly one identity rather than drifting between agents.
func TestBuildBreaksAnAgentVoteTieByScore(t *testing.T) {
	dir := t.TempDir()
	analysis := agentTrackAnalysis(
		[]string{"jett", "jett", "omen", "omen"},
		[]float64{0.1, 0.1, 0.9, 0.9},
	)
	bundle, err := Build(analysis, testRounds()[:1], testMetadata(), Options{
		Dir: dir, ReplayID: "agent-tie", BuyPhaseMs: DefaultBuyPhaseMs,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(bundle.Players) != 1 {
		t.Fatalf("players = %d, want the one tracked player", len(bundle.Players))
	}
	player := bundle.Players[0]
	if player.AgentUUID != "agent-omen" {
		t.Errorf("agentUUID = %q, want agent-omen (the higher-scored tie)", player.AgentUUID)
	}
	if player.AgentName != "Omen" || player.DeveloperName != "Omen" {
		t.Errorf("agent = %q/%q, want the single Omen identity", player.AgentName, player.DeveloperName)
	}
}

// TestBuildWarnsOnDuplicateAgentNames pins the defensive fallback for an
// analysis that bypassed the roster repair: three players on one side carrying
// one agent is impossible in a real match, so Build reports it and keeps the
// real label instead of inventing a second agent identity for anyone.
func TestBuildWarnsOnDuplicateAgentNames(t *testing.T) {
	dir := t.TempDir()
	mapAsset := testMapAsset(t)
	analysis := &vodanalyze.Analysis{MapName: "ascent", FPS: 2}
	for frame := 0; frame < 2; frame++ {
		agents := make([]vodanalyze.TrackedAgent, 0, 3)
		for slot := 0; slot < 3; slot++ {
			worldX, worldY := worldPath(int64(frame)*500, slot)
			uv := viewer.WorldToRawUV(worldX, worldY, mapAsset)
			agents = append(agents, vodanalyze.TrackedAgent{
				ID: fmt.Sprintf("def%d", slot+1), Agent: "chamber", Role: "def",
				X: uv.U, Y: uv.V, Score: 0.9,
			})
		}
		analysis.Frames = append(analysis.Frames, vodanalyze.Frame{TMs: int64(frame) * 500, Agents: agents})
	}

	bundle, err := Build(analysis, testRounds()[:1], testMetadata(), Options{
		Dir: dir, ReplayID: "agent-duplicate", BuyPhaseMs: DefaultBuyPhaseMs,
	})
	if err != nil {
		t.Fatalf("Build refused a duplicate agent label: %v", err)
	}
	if len(bundle.Players) != 3 {
		t.Fatalf("players = %d, want the 3 tracked players", len(bundle.Players))
	}
	if !hasWarning(bundle.Warnings, `3 defender players labelled "chamber"`) {
		t.Errorf("Build warnings = %v, want the duplicate-agent warning", bundle.Warnings)
	}
	if !hasWarning(bundle.Warnings, `"chamber (2)", "chamber (3)"`) {
		t.Errorf("Build warnings = %v, want the ambiguity display names", bundle.Warnings)
	}
	// The duplicates stay separate players and are not renamed to another
	// agent: only the display name carries the ambiguity.
	wantNames := []string{"chamber", "chamber (2)", "chamber (3)"}
	for i, want := range wantNames {
		if got := bundle.Players[i].AgentName; got != want {
			t.Errorf("player %d agentName = %q, want %q", i, got, want)
		}
		if got := bundle.Players[i].DeveloperName; got != "chamber" {
			t.Errorf("player %d developerName = %q, want the canonical chamber", i, got)
		}
	}
	// The warning does not make the bundle unreadable.
	loaded, _ := loadBundle(t, dir, testMetadata())
	if len(loaded.Players) != 3 {
		t.Fatalf("loaded players = %d, want 3", len(loaded.Players))
	}
	for i, want := range wantNames {
		if got := loaded.Players[i].AgentName; got != want {
			t.Errorf("loaded player %d agentName = %q, want %q", i, got, want)
		}
	}
}

// TestBuildAllowsTheSameAgentOnBothSides keeps the duplicate warning scoped to
// one side: both teams may pick the same agent.
func TestBuildAllowsTheSameAgentOnBothSides(t *testing.T) {
	dir := t.TempDir()
	mapAsset := testMapAsset(t)
	analysis := &vodanalyze.Analysis{MapName: "ascent", FPS: 2}
	for frame := 0; frame < 2; frame++ {
		agents := make([]vodanalyze.TrackedAgent, 0, 2)
		for slot, role := range []string{"atk", "def"} {
			worldX, worldY := worldPath(int64(frame)*500, slot)
			uv := viewer.WorldToRawUV(worldX, worldY, mapAsset)
			agents = append(agents, vodanalyze.TrackedAgent{
				ID: fmt.Sprintf("p%d", slot+1), Agent: "chamber", Role: role,
				X: uv.U, Y: uv.V, Score: 0.9,
			})
		}
		analysis.Frames = append(analysis.Frames, vodanalyze.Frame{TMs: int64(frame) * 500, Agents: agents})
	}
	bundle, err := Build(analysis, testRounds()[:1], testMetadata(), Options{
		Dir: dir, ReplayID: "agent-mirror", BuyPhaseMs: DefaultBuyPhaseMs,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if hasWarning(bundle.Warnings, "players labelled") {
		t.Errorf("Build warned about the same agent on both sides: %v", bundle.Warnings)
	}
	// The same agent on opposite sides is legitimate and does not get the
	// ambiguity suffix: the display names stay plain.
	for i := range bundle.Players {
		if got := bundle.Players[i].AgentName; got != "chamber" {
			t.Errorf("player %d agentName = %q, want the plain chamber", i, got)
		}
	}
}

// TestBuildStartTeamUsesTheFirstHalfRoles pins the side vote across the swap:
// the marker role is the current side, so a player tracked through both halves
// must be named from the first half only, and a player first seen after the half
// must have the observed side inverted.
func TestBuildStartTeamUsesTheFirstHalfRoles(t *testing.T) {
	dir := t.TempDir()
	mapAsset := testMapAsset(t)
	analysis := &vodanalyze.Analysis{MapName: "ascent", FPS: 2}
	// The second half is longer than the first, so the whole-track majority is
	// the post-swap role and only the first-half vote can name the start side.
	for tMs := int64(0); tMs <= 22_000; tMs += 500 {
		agents := make([]vodanalyze.TrackedAgent, 0, 2)
		role := "atk"
		if tMs >= 10_000 {
			role = "def"
		}
		for slot, id := range []string{"a1", "a2"} {
			if id == "a2" && tMs < 10_000 {
				// The second player was only tracked after the swap.
				continue
			}
			worldX, worldY := worldPath(tMs, slot)
			uv := viewer.WorldToRawUV(worldX, worldY, mapAsset)
			agents = append(agents, vodanalyze.TrackedAgent{
				ID: id, Agent: testAgentSlugs[slot], Role: role,
				X: uv.U, Y: uv.V, Score: 0.9,
			})
		}
		analysis.Frames = append(analysis.Frames, vodanalyze.Frame{TMs: tMs, Agents: agents})
	}
	matchRounds := []rounds.Round{
		{Number: 1, StartMs: 0, EndMs: 9_000, Winner: rounds.WinnerAtk, ScoreAtk: 0, ScoreDef: 0, Confidence: 0.9},
		{Number: rounds.HalftimeRound, StartMs: 10_000, EndMs: 22_000, Winner: rounds.WinnerDef, ScoreAtk: 1, ScoreDef: 0, Confidence: 0.8},
	}

	bundle, err := Build(analysis, matchRounds, testMetadata(), Options{
		Dir: dir, ReplayID: "start-team-half", BuyPhaseMs: DefaultBuyPhaseMs,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(bundle.Players) != 2 {
		t.Fatalf("players = %d, want 2", len(bundle.Players))
	}
	for i, player := range bundle.Players {
		if player.StartTeam != "attacker" {
			t.Errorf("player %d (%s) startTeam = %q, want the first-half side attacker",
				i, player.Subject, player.StartTeam)
		}
	}
}

// TestBuildStartTeamFollowsTheMajorityRole pins the side vote: the first
// observation used to fix a track's start team, so a ring misread for one frame
// at the start of the round put the player on the wrong side for the whole
// bundle. A 20-minute window came out with six attackers and four defenders
// from exactly that; the first half's majority now decides.
func TestBuildStartTeamFollowsTheMajorityRole(t *testing.T) {
	dir := t.TempDir()
	analysis := &vodanalyze.Analysis{MapName: "ascent", FPS: 2}
	for frame := 0; frame < 10; frame++ {
		role := minimap.RoleDefense
		if frame == 0 {
			// One misread ring on the first frame of the round.
			role = minimap.RoleAttack
		}
		analysis.Frames = append(analysis.Frames, vodanalyze.Frame{
			TMs: int64(frame) * 500,
			Agents: []vodanalyze.TrackedAgent{{
				ID: "a1", Agent: "jett", Role: role, X: 0.5, Y: 0.5, Score: 0.9,
			}},
		})
	}

	bundle, err := Build(analysis, testRounds()[:1], testMetadata(), Options{
		Dir: dir, ReplayID: "start-team", BuyPhaseMs: DefaultBuyPhaseMs,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(bundle.Players) != 1 {
		t.Fatalf("players = %d, want 1", len(bundle.Players))
	}
	if got := bundle.Players[0].StartTeam; got != "defender" {
		t.Fatalf("startTeam = %q, want the nine-frame majority %q", got, "defender")
	}
}

// TestBuildRoundsSwapSidesOnTheOfficialSchedule pins the round side fields to
// the canonical rounds schedule: R1-R12 keep round one's sides, R13-R24 are
// swapped, and every overtime round swaps back and forth from R25.
func TestBuildRoundsSwapSidesOnTheOfficialSchedule(t *testing.T) {
	input := make([]rounds.Round, 0, 29)
	for number := 1; number <= 29; number++ {
		startMs := int64(number-1) * 120_000
		input = append(input, rounds.Round{
			Number: number, StartMs: startMs, EndMs: startMs + 110_000, Winner: rounds.WinnerAtk,
		})
	}
	warnings := &warningList{}
	built := buildRounds(input, DefaultBuyPhaseMs, false, nil, warnings)
	if len(built) != len(input) {
		t.Fatalf("buildRounds returned %d rounds, want %d", len(built), len(input))
	}
	previousSwapped := false
	for i := range built {
		number := input[i].Number
		swapped := rounds.SideSwappedForRound(number)
		wantAtk := "attacker"
		if swapped {
			wantAtk = "defender"
		}
		if got := built[i].AttackerStartTeam; got != wantAtk {
			t.Errorf("R%d attackerStartTeam = %q, want %q", number, got, wantAtk)
		}
		if got := built[i].RoundNumber; got != number-1 {
			t.Errorf("R%d roundNumber = %d, want %d", number, got, number-1)
		}
		wantSwitch := number > 1 && swapped != previousSwapped
		if got := built[i].SideSwitch; got != wantSwitch {
			t.Errorf("R%d sideSwitch = %v, want %v", number, got, wantSwitch)
		}
		previousSwapped = swapped
	}
	for _, roundNumber := range []int{25, 26, 27} {
		builtRound := built[roundNumber-1]
		wantAtk := "attacker"
		if rounds.SideSwappedForRound(roundNumber) {
			wantAtk = "defender"
		}
		if builtRound.AttackerStartTeam != wantAtk {
			t.Errorf("R%d attackerStartTeam = %q, want %q from the overtime swap schedule",
				roundNumber, builtRound.AttackerStartTeam, wantAtk)
		}
	}
}

// TestBuildStartTeamUndoesOvertimeSwaps pins the roster side vote in overtime:
// a range that starts at R25 (round one's sides) keeps the observed role, while
// a range at R26 (swapped) names the opposite start side.
func TestBuildStartTeamUndoesOvertimeSwaps(t *testing.T) {
	cases := []struct {
		name        string
		roundNumber int
		role        string
		want        string
	}{
		{name: "R25 attack is round one's attacker", roundNumber: 25, role: "atk", want: "attacker"},
		{name: "R25 defense is round one's defender", roundNumber: 25, role: "def", want: "defender"},
		{name: "R26 attack is round one's defender", roundNumber: 26, role: "atk", want: "defender"},
		{name: "R26 defense is round one's attacker", roundNumber: 26, role: "def", want: "attacker"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			analysis := &vodanalyze.Analysis{MapName: "ascent", FPS: 2}
			for tMs := int64(0); tMs <= 10_000; tMs += 500 {
				analysis.Frames = append(analysis.Frames, vodanalyze.Frame{
					TMs: tMs,
					Agents: []vodanalyze.TrackedAgent{{
						ID: "a1", Agent: "jett", Role: tc.role, X: 0.5, Y: 0.5, Score: 0.9,
					}},
				})
			}
			input := []rounds.Round{{Number: tc.roundNumber, StartMs: 0, EndMs: 10_000, Winner: rounds.WinnerAtk}}
			bundle, err := Build(analysis, input, testMetadata(), Options{
				Dir: t.TempDir(), ReplayID: "ot-start-team", BuyPhaseMs: DefaultBuyPhaseMs,
			})
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if len(bundle.Players) != 1 {
				t.Fatalf("players = %d, want 1", len(bundle.Players))
			}
			if got := bundle.Players[0].StartTeam; got != tc.want {
				t.Errorf("R%d %q startTeam = %q, want %q", tc.roundNumber, tc.role, got, tc.want)
			}
		})
	}
}
