package vodreplay

// Contract tests for the VOD replay accuracy fixes: round start kinds and the
// buy barrier, hidden invalid poses, side inference for VLR names, and the
// physical trajectory lint.

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/rounds"
	"github.com/sitne/vlreplay/internal/viewer"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

// TestBuildRoundsBuyEndFollowsStartKind pins the buy-phase contract: only a
// StartBuy start is a buy phase. A StartLive (the 1:40 barrier drop),
// StartScore or StartStream start is already live, so buyEndMs is exactly the
// round start and no 30 s is fabricated on top of it.
func TestBuildRoundsBuyEndFollowsStartKind(t *testing.T) {
	input := []rounds.Round{
		{Number: 1, StartMs: 0, EndMs: 60_000, StartKind: rounds.StartLive, Confidence: 0.8},
		{Number: 2, StartMs: 61_000, EndMs: 120_000, StartKind: rounds.StartBuy, Confidence: 0.8},
		{Number: 3, StartMs: 121_000, EndMs: 180_000, StartKind: rounds.StartBuy, BuyEndMs: 145_000, Confidence: 0.8},
		{Number: 4, StartMs: 181_000, EndMs: 240_000, StartKind: rounds.StartScore, Confidence: 0.8},
		{Number: 5, StartMs: 241_000, EndMs: 300_000, StartKind: rounds.StartStream, Confidence: 0.8},
	}
	warnings := &warningList{}
	built := buildRounds(input, DefaultBuyPhaseMs, true, nil, warnings)
	want := []int64{0, 91_000, 145_000, 181_000, 241_000}
	if len(built) != len(want) {
		t.Fatalf("buildRounds returned %d rounds, want %d", len(built), len(want))
	}
	for i, expected := range want {
		if got := built[i].BuyEndMs; got != expected {
			t.Errorf("round %d buyEndMs = %d, want %d (reset %d, start kind %v)",
				i, got, expected, built[i].ResetMs, input[i].StartKind)
		}
		if got := built[i].BuyEndMs; got < built[i].ResetMs {
			t.Errorf("round %d buyEndMs = %d is before its reset %d", i, got, built[i].ResetMs)
		}
	}
	// Only the one StartBuy round without an observed barrier drop needed the
	// default, and only that round may be called an estimate.
	items := warnings.list()
	if len(items) != 1 || !strings.Contains(items[0], "buyEndMs was estimated") {
		t.Errorf("warnings = %v, want only the StartBuy estimate", items)
	}
}

// TestBuildTrimsBlankIntroBeforeFirstRound pins the leading-blank trim: a
// broadcast that opens on 24 s of intro screen must not place round one's
// movement window over it.
func TestBuildTrimsBlankIntroBeforeFirstRound(t *testing.T) {
	const (
		firstObsMs = int64(24_000)
		roundEndMs = int64(100_000)
	)
	m := testMapAsset(t)
	analysis := &vodanalyze.Analysis{MapName: "ascent", FPS: 2}
	for tMs := firstObsMs; tMs <= roundEndMs; tMs += 500 {
		agents := make([]vodanalyze.TrackedAgent, 0, 2)
		for slot := 0; slot < 2; slot++ {
			x, y := worldPath(tMs, slot)
			uv := viewer.WorldToRawUV(x, y, m)
			agents = append(agents, vodanalyze.TrackedAgent{
				ID: fmt.Sprintf("a%d", slot+1), Agent: "jett", Role: "atk", X: uv.U, Y: uv.V, Score: 0.9,
			})
		}
		analysis.Frames = append(analysis.Frames, vodanalyze.Frame{TMs: tMs, Agents: agents})
	}
	input := []rounds.Round{{
		Number: 1, StartMs: 0, EndMs: roundEndMs, Winner: rounds.WinnerAtk,
		Confidence: 0.9, StartKind: rounds.StartStream,
	}}
	bundle, err := Build(analysis, input, testMetadata(), Options{Dir: t.TempDir(), ReplayID: "blank-intro"})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	wantReset := firstObsMs - blankLeadBufferMs
	if got := bundle.Rounds[0].ResetMs; got != wantReset {
		t.Errorf("round 1 resetMs = %d, want %d (first observation %d)", got, wantReset, firstObsMs)
	}
	if got := bundle.Rounds[0].BuyEndMs; got != wantReset {
		t.Errorf("round 1 buyEndMs = %d, want the StartStream reset %d", got, wantReset)
	}
	if got := bundle.Rounds[0].EndMs; got != roundEndMs {
		t.Errorf("round 1 endMs = %d, want %d", got, roundEndMs)
	}
}

// TestBuildRoundsKeepsEarlyLiveStart covers the trim guard: when one slot is
// tracked inside the first five seconds the round was already live and its
// start must not move.
func TestBuildRoundsKeepsEarlyLiveStart(t *testing.T) {
	tracks := make([][]trackPoint, 2)
	for slot := range tracks {
		tracks[slot] = []trackPoint{{tMs: 24_000, u: 0.2, v: 0.5}}
	}
	tracks[0] = append(tracks[0], trackPoint{tMs: 1_000, u: 0.2, v: 0.5})
	input := []rounds.Round{{
		Number: 1, StartMs: 0, EndMs: 100_000, StartKind: rounds.StartStream, Confidence: 0.9,
	}}
	built := buildRounds(input, 0, false, tracks, &warningList{})
	if got := built[0].ResetMs; got != 0 {
		t.Fatalf("round 1 resetMs = %d, want the observed live start 0", got)
	}
}

// TestFuseSideHUDEventsClampsBuyEndBeforeKill pins the Layer-1 guard: a death
// before the estimated barrier drop corrects BuyEndMs back to StartMs and never
// moves the kill timestamp forward.
func TestFuseSideHUDEventsClampsBuyEndBeforeKill(t *testing.T) {
	players := makeTenPlayers()
	tracks := sideHUDTestTracks(20_000)
	fullHP := [replay.RosterSize]int{}
	for i := range fullHP {
		fullHP[i] = replay.DefaultReviveHp
	}
	killed := fullHP
	killed[0] = 0
	sideHUD := []vodanalyze.SideHUDFrame{
		{TMs: 500, Visible: true, HP: fullHP},
		{TMs: 1000, Visible: true, HP: fullHP},
		{TMs: 1500, Visible: true, HP: killed},
		{TMs: 2000, Visible: true, HP: killed},
		{TMs: 2500, Visible: true, HP: killed},
	}
	analysis := &vodanalyze.Analysis{SideHUD: sideHUD, SideHUDAgents: [replay.RosterSize]string{
		"sova", "chamber", "omen", "sage", "neon", "chamber", "sage", "omen", "fade", "neon",
	}}
	roundsIn := []replay.Round{{
		Index: 0, RoundNumber: 0, ResetMs: 0, StartMs: 0, BuyEndMs: 20_000, EndMs: 20_000,
		AttackerStartTeam: "attacker",
	}}
	_, kills, _, _ := fuseSideHUDEvents(analysis, roundsIn, players, tracks, sideHUDTestMapAsset(), 0, nil, nil)
	if len(kills) != 1 {
		t.Fatalf("got %d kills, want the one confirmed death", len(kills))
	}
	if kills[0].T != 1_500 {
		t.Errorf("kill time = %d, want the observed death at 1500", kills[0].T)
	}
	if got := roundsIn[0].BuyEndMs; got != roundsIn[0].StartMs {
		t.Errorf("buyEndMs = %d, want it clamped to startMs %d", got, roundsIn[0].StartMs)
	}
}

// TestBuildRoundsEstimatesVideoStartBuyPhase pins the Haven-R1 case: a round
// that starts with the video and lasts longer than the live clock began behind
// the buy barrier even though no StartBuy edge was observed, so the blue buy
// bar and countdown must stay visible instead of vanishing. A short video-start
// round and a confirmed live start stay unbought.
func TestBuildRoundsEstimatesVideoStartBuyPhase(t *testing.T) {
	input := []rounds.Round{
		{Number: 1, StartMs: 0, EndMs: 160_000, StartKind: rounds.StartStream, Confidence: 0.9},
		{Number: 2, StartMs: 160_000, EndMs: 200_000, StartKind: rounds.StartStream, Confidence: 0.9},
		{Number: 3, StartMs: 200_000, EndMs: 320_000, StartKind: rounds.StartLive, Confidence: 0.9},
	}
	warnings := &warningList{}
	built := buildRounds(input, DefaultBuyPhaseMs, false, nil, warnings)
	if got := built[0].BuyEndMs; got != 30_000 {
		t.Errorf("video-start round buyEndMs = %d, want the 30 s estimate", got)
	}
	if got := built[0].BuyEndMs - built[0].ResetMs; got != DefaultBuyPhaseMs {
		t.Errorf("video-start buy phase = %d ms, want %d", got, DefaultBuyPhaseMs)
	}
	for _, i := range []int{1, 2} {
		if got := built[i].BuyEndMs; got != built[i].ResetMs {
			t.Errorf("round %d buyEndMs = %d, want its reset %d", i, got, built[i].ResetMs)
		}
	}
	if !hasWarning(warnings.list(), "buy phase was estimated") {
		t.Errorf("warnings = %v, want the estimated buy phase reported", warnings.list())
	}

	custom := buildRounds(input[:1], 45_000, false, nil, &warningList{})
	if got := custom[0].BuyEndMs; got != 45_000 {
		t.Errorf("video-start buyEndMs with an explicit 45 s buy = %d, want 45000", got)
	}
}

// TestFuseSideHUDEventsCapsVideoStartBuyAtFirstLiveEvent pins the Layer-1
// invariant on the estimated video-start buy phase: the estimate never runs
// past the first confirmed kill or plant, so no kill or plant is ever written
// inside the buy window.
func TestFuseSideHUDEventsCapsVideoStartBuyAtFirstLiveEvent(t *testing.T) {
	players := makeTenPlayers()
	fullHP := [replay.RosterSize]int{}
	for i := range fullHP {
		fullHP[i] = replay.DefaultReviveHp
	}
	killed := fullHP
	killed[0] = 0

	cases := []struct {
		name       string
		buyEnd     int64
		roundEnd   int64
		deathMs    int64
		wantBuyEnd int64
	}{
		{name: "a late first kill starts the buy phase", buyEnd: 0, roundEnd: 60_000, deathMs: 24_000, wantBuyEnd: 24_000},
		{name: "an early kill caps the length estimate", buyEnd: 30_000, roundEnd: 160_000, deathMs: 10_000, wantBuyEnd: 10_000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tracks := sideHUDTestTracks(tc.roundEnd)
			sideHUD := make([]vodanalyze.SideHUDFrame, 0, tc.roundEnd/500+1)
			for ms := int64(0); ms <= tc.roundEnd; ms += 500 {
				hp := fullHP
				if ms >= tc.deathMs {
					hp = killed
				}
				sideHUD = append(sideHUD, vodanalyze.SideHUDFrame{TMs: ms, Visible: true, HP: hp})
			}
			analysis := &vodanalyze.Analysis{
				SideHUD: sideHUD,
				SideHUDAgents: [replay.RosterSize]string{
					"sova", "chamber", "omen", "sage", "neon", "chamber", "sage", "omen", "fade", "neon",
				},
				KillFeed: []vodanalyze.KillFeedObservation{{
					TMs: tc.deathMs, KillerAgent: "chamber", KillerRole: "attack",
					VictimAgent: "sova", VictimRole: "defense", Confidence: 0.8,
				}},
			}
			roundsIn := []replay.Round{{
				Index: 0, RoundNumber: 0, ResetMs: 0, StartMs: 0, BuyEndMs: tc.buyEnd, EndMs: tc.roundEnd,
				AttackerStartTeam: "attacker",
			}}
			warnings := &warningList{}
			_, kills, _, _ := fuseSideHUDEvents(analysis, roundsIn, players, tracks, sideHUDTestMapAsset(),
				DefaultBuyPhaseMs, []rounds.StartKind{rounds.StartStream}, warnings)
			if got := roundsIn[0].BuyEndMs; got != tc.wantBuyEnd {
				t.Fatalf("buyEndMs = %d, want %d", got, tc.wantBuyEnd)
			}
			if len(kills) != 1 {
				t.Fatalf("got %d kills, want the one confirmed death", len(kills))
			}
			for _, kill := range kills {
				if kill.T < roundsIn[0].BuyEndMs {
					t.Fatalf("kill at %d ms is inside the buy phase ending at %d ms",
						kill.T, roundsIn[0].BuyEndMs)
				}
			}
		})
	}
}

// TestApplyVLRPlayerNamesInfersSidesWithoutHint pins the cross-team name fix: an
// empty TeamAFirstHalfSide must not stop the side inference, and the unique Fade
// and Sova agents decide which roster team attacks, so the mirrored SacrificE /
// Dep Neon pair is never swapped across teams.
func TestApplyVLRPlayerNamesInfersSidesWithoutHint(t *testing.T) {
	players := makeTenPlayers()
	// Defenders (slots 0-4): Sova, Chamber, Omen, Sage, Neon.
	// Attackers (slots 5-9): Chamber, Sage, Omen, Fade, Neon.
	roster := []RosterPlayer{
		{Name: "SacrificE", Team: "A", Agent: "neon"},
		{Name: "KIRA", Team: "A", Agent: "fade"},
		{Name: "Dep", Team: "B", Agent: "neon"},
		{Name: "BRIAN", Team: "B", Agent: "sova"},
	}
	names := applyVLRPlayerNames(players, roster, "")
	if len(names) != 4 {
		t.Fatalf("assigned %d names, want all 4 unambiguous roster players: %v", len(names), names)
	}
	if got := players[9].Subject; got != "SacrificE" {
		t.Errorf("attacker Neon subject = %q, want SacrificE (Team A attacks)", got)
	}
	if got := players[4].Subject; got != "Dep" {
		t.Errorf("defender Neon subject = %q, want Dep (Team B defends)", got)
	}
	if got := players[8].Subject; got != "KIRA" {
		t.Errorf("attacker Fade subject = %q, want KIRA", got)
	}
	if got := players[0].Subject; got != "BRIAN" {
		t.Errorf("defender Sova subject = %q, want BRIAN", got)
	}
}

// TestApplyVLRPlayerNamesLeavesMirroredAgentsUnnamed pins the safety net: a full
// mirror with no side evidence must not greedily first-fit the mirrored agent
// across teams, because that is exactly the swap this fix removes.
func TestApplyVLRPlayerNamesLeavesMirroredAgentsUnnamed(t *testing.T) {
	players := makeTenPlayers()
	for i := range players {
		players[i].AgentName = "Neon"
		players[i].DeveloperName = "neon"
	}
	roster := []RosterPlayer{
		{Name: "SacrificE", Team: "A", Agent: "neon"},
		{Name: "Dep", Team: "B", Agent: "neon"},
	}
	if names := applyVLRPlayerNames(players, roster, ""); names != nil {
		t.Fatalf("mirrored roster was assigned without side evidence: %v", names)
	}
	for i := range players {
		if players[i].Subject != "p" {
			t.Fatalf("player %d was renamed to %q by a mirrored guess", i, players[i].Subject)
		}
	}
}

// TestMovementBinaryKeepsAlivePlayersOnTheMap separates the two reasons a
// frame has no confirmed pose: an alive player the tracker lost is written at
// their last confirmed spot with the valid bit clear (the viewer draws an
// estimated icon there), while a confirmed death is the hidden zero pose the
// death cross replaces.
func TestMovementBinaryKeepsAlivePlayersOnTheMap(t *testing.T) {
	m := &assets.MapAsset{DisplayName: "Sunset", XMultiplier: 7.8e-5, YMultiplier: -7.8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	uv := viewer.WorldToRawUV(2000, 0, m)
	track := []trackPoint{
		{tMs: 0, u: uv.U, v: uv.V},
		{tMs: 200, u: uv.U, v: uv.V},
	}
	cfg := buildConfig{
		mapAsset:  m,
		players:   []replay.Player{{DeveloperName: "cypher", StartTeam: "defender"}},
		frameStep: DefaultFrameStepMs,
		maxGap:    DefaultMaxSampleGapMs,
	}
	round := replay.Round{Index: 0, ResetMs: 0, EndMs: 6_000}

	t.Run("an alive dropout holds the last confirmed spot", func(t *testing.T) {
		raw, err := movementBinary(round, [][]trackPoint{track}, cfg)
		if err != nil {
			t.Fatalf("movementBinary: %v", err)
		}
		frames := decodeMovementFrames(t, raw)
		sawLive := false
		for _, fr := range frames {
			if fr.valid {
				if math.Abs(fr.x-2000) <= 25 {
					sawLive = true
				}
				continue
			}
			if math.Abs(fr.x-2000) > 25 || math.Abs(fr.y) > 1 {
				t.Fatalf("unobserved alive frame at %d ms carries (%.1f, %.1f), want the last confirmed (2000, 0)",
					fr.tMs, fr.x, fr.y)
			}
		}
		if !sawLive {
			t.Fatal("the track never rendered a valid pose at its observed position")
		}
	})

	t.Run("a confirmed death writes the hidden zero pose", func(t *testing.T) {
		deadCfg := cfg
		deadCfg.deathByRound = []map[int]int64{{0: 1_000}}
		raw, err := movementBinary(round, [][]trackPoint{track}, deadCfg)
		if err != nil {
			t.Fatalf("movementBinary: %v", err)
		}
		for _, fr := range decodeMovementFrames(t, raw) {
			if fr.tMs < 1_000 {
				continue
			}
			if fr.valid || fr.x != 0 || fr.y != 0 {
				t.Fatalf("confirmed-dead frame at %d ms = (%v, %v, valid=%v), want the hidden (0, 0, valid=false)",
					fr.tMs, fr.x, fr.y, fr.valid)
			}
		}
	})
}

// TestLintSlotTrajectoryEnforcesOmenGlobalTeleportBudget pins the ability
// budget: Omen's global from-the-shadows is maxPerRound 1 in mobility.json, so
// a second global jump in the same round is rejected even though the global
// envelope makes any distance plausible.
func TestLintSlotTrajectoryEnforcesOmenGlobalTeleportBudget(t *testing.T) {
	spec := replay.DefaultMobilitySpec()
	m := &assets.MapAsset{DisplayName: "Sunset", XMultiplier: 7.8e-5, YMultiplier: -7.8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	pt := func(tMs int64, wx, wy float64) trackPoint {
		uv := viewer.WorldToRawUV(wx, wy, m)
		return trackPoint{tMs: tMs, u: uv.U, v: uv.V}
	}
	points := []trackPoint{
		pt(0, 0, 0),
		pt(500, 0, 0),
		pt(2000, 6000, 0), // global teleport #1
		pt(2500, 6000, 0),
		pt(3000, 6000, 0),
		pt(4500, 12000, 0), // global teleport #2: budget already spent
		pt(5000, 12000, 0),
		pt(5500, 12000, 0),
	}
	out := lintSlotTrajectory(points, 0, 0, "omen", "sunset", m, spec, false, DefaultFrameStepMs, DefaultMaxSampleGapMs)
	uses := 0
	for _, p := range out {
		if p.ruleTag == "ability:from-the-shadows" {
			uses++
		}
		if p.tMs >= 4500 && p.worldX > 8000 {
			t.Fatalf("second global teleport was accepted at %d ms: (%.0f, %.0f)", p.tMs, p.worldX, p.worldY)
		}
	}
	if uses != 1 {
		t.Fatalf("from-the-shadows uses = %d in one round, want the maxPerRound 1", uses)
	}
}

// TestLintSlotTrajectoryRejectsImpossibleOcclusionGap pins the physical gap
// rule: an 80 m cross-map jump after 1.5 s of occlusion is impossible for a
// normal agent (673 cm/s covers 10.1 m in 1.5 s) and must be rejected, while a
// genuine 20 s occlusion (134 m of reach) still reacquires the track.
func TestLintSlotTrajectoryRejectsImpossibleOcclusionGap(t *testing.T) {
	spec := replay.DefaultMobilitySpec()
	m := &assets.MapAsset{DisplayName: "Sunset", XMultiplier: 7.8e-5, YMultiplier: -7.8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	pt := func(tMs int64, wx, wy float64) trackPoint {
		uv := viewer.WorldToRawUV(wx, wy, m)
		return trackPoint{tMs: tMs, u: uv.U, v: uv.V}
	}
	t.Run("80 m after 1.5 s is an ID swap", func(t *testing.T) {
		points := []trackPoint{
			pt(0, 0, 0),
			pt(500, 0, 0),
			pt(2000, 8000, 0),
			pt(2500, 8000, 0),
			pt(3000, 8000, 0),
		}
		out := lintSlotTrajectory(points, 0, 0, "cypher", "sunset", m, spec, false, DefaultFrameStepMs, DefaultMaxSampleGapMs)
		for _, p := range out {
			if p.worldX > 4000 {
				t.Fatalf("impossible 80 m gap reacquire was accepted at %d ms: (%.0f, %.0f)", p.tMs, p.worldX, p.worldY)
			}
		}
	})
	t.Run("20 s occlusion reacquires", func(t *testing.T) {
		points := []trackPoint{
			pt(0, 0, 0),
			pt(500, 0, 0),
			pt(20_500, 6000, 0),
			pt(21_000, 6000, 0),
			pt(21_500, 6000, 0),
		}
		out := lintSlotTrajectory(points, 0, 0, "cypher", "sunset", m, spec, false, DefaultFrameStepMs, DefaultMaxSampleGapMs)
		found := false
		for _, p := range out {
			if p.tMs == 20_500 && math.Abs(p.worldX-6000) <= 25 {
				found = true
			}
		}
		if !found {
			t.Fatalf("a physically possible 20 s reacquire was dropped: %+v", out)
		}
	})
}

// TestSampleResolvedTrackKeepsAlivePlayersVisible pins the continuity rule: an
// alive player stays on the map across a tracker dropout. A walkable gap of up
// to five seconds is smoothly interpolated and marked valid; a longer or
// physically impossible gap holds the last confirmed spot with valid=false
// instead of dropping the agent to (0, 0).
func TestSampleResolvedTrackKeepsAlivePlayersVisible(t *testing.T) {
	walk := testWalkEnvelope()
	if reach := walk.reachCm(5000); reach <= 3000 {
		t.Fatalf("the test walk envelope reaches %.0f cm in 5 s, want more than 3000", reach)
	}
	if walk.reachCm(1000) <= 500 {
		t.Fatalf("the test walk envelope reaches %.0f cm in 1 s, want more than 500", walk.reachCm(1000))
	}

	short := []resolvedTrackPoint{
		{tMs: 0, worldX: 0, worldY: 0},
		{tMs: 1000, worldX: 500, worldY: 0},
	}
	if x, _, ok := sampleResolvedTrackAt(short, 500, DefaultMaxSampleGapMs, walk); !ok || math.Abs(x-250) > 1 {
		t.Errorf("1000 ms gap sample = (%.1f, ok=%v), want the interpolated midpoint 250", x, ok)
	}

	// Five seconds is the continuity window: the old 1.2 s cap made four or
	// five alive agents vanish from the map after a brief dropout.
	five := []resolvedTrackPoint{
		{tMs: 0, worldX: 0, worldY: 0},
		{tMs: 5000, worldX: 3000, worldY: 0},
	}
	if x, _, ok := sampleResolvedTrackAt(five, 2500, DefaultMaxSampleGapMs, walk); !ok || math.Abs(x-1500) > 1 {
		t.Errorf("5000 ms walkable gap sample = (%.1f, ok=%v), want the interpolated midpoint 1500", x, ok)
	}

	// A gap longer than the continuity window keeps the last confirmed spot,
	// unconfirmed, rather than returning (0, 0).
	long := []resolvedTrackPoint{
		{tMs: 0, worldX: 100, worldY: 0},
		{tMs: 6000, worldX: 3000, worldY: 0},
	}
	for _, tMs := range []int64{200, 3000, 5900} {
		x, y, ok := sampleResolvedTrackAt(long, tMs, DefaultMaxSampleGapMs, walk)
		if ok {
			t.Errorf("%d ms sample inside a 6 s hole is valid (%v, %v); want an unconfirmed hold", tMs, x, y)
		}
		if x != 100 || y != 0 {
			t.Errorf("%d ms sample inside a 6 s hole = (%.1f, %.1f), want the last confirmed (100, 0)", tMs, x, y)
		}
	}
	if x, _, ok := sampleResolvedTrackAt(long, 6000, DefaultMaxSampleGapMs, walk); !ok || math.Abs(x-3000) > 1 {
		t.Errorf("reacquire frame = (%.1f, ok=%v), want the observed 3000", x, ok)
	}

	// A gap the player cannot physically walk is an unobserved transition: the
	// agent is held at the last confirmed spot, never slid across the map.
	unwalkable := []resolvedTrackPoint{
		{tMs: 0, worldX: 0, worldY: 0},
		{tMs: 1000, worldX: 5000, worldY: 0},
	}
	if x, _, ok := sampleResolvedTrackAt(unwalkable, 500, DefaultMaxSampleGapMs, walk); ok || x != 0 {
		t.Errorf("unwalkable gap sample = (%.1f, ok=%v), want the held (0, ok=false)", x, ok)
	}

	// A teleport or gap-tagged reacquire is not walkable at any gap length.
	teleport := []resolvedTrackPoint{
		{tMs: 0, worldX: 0, worldY: 0},
		{tMs: 900, worldX: 400, worldY: 0, snapBreak: true, ruleTag: "ability:shrouded-step"},
	}
	for _, tMs := range []int64{40, 500, 880} {
		if x, _, ok := sampleResolvedTrackAt(teleport, tMs, DefaultMaxSampleGapMs, walk); ok || x != 0 {
			t.Errorf("teleport interval sample at %d ms = (%.1f, ok=%v), want the held (0, ok=false)", tMs, x, ok)
		}
	}
	if x, _, ok := sampleResolvedTrackAt(teleport, 900, DefaultMaxSampleGapMs, walk); !ok || math.Abs(x-400) > 1 {
		t.Errorf("teleport reacquire frame = (%.1f, ok=%v), want the observed 400", x, ok)
	}
}

// TestMovementBinaryNoImpossibleShortWindowJumps pins the 1 s-window metric end
// to end: a 100 m cross-map reacquire after 2 s of occlusion is an outlier and
// must not produce two valid frames 500..1200 ms apart whose distance exceeds
// what running speed can cover.
func TestMovementBinaryNoImpossibleShortWindowJumps(t *testing.T) {
	spec := replay.DefaultMobilitySpec()
	m := &assets.MapAsset{DisplayName: "Sunset", XMultiplier: 7.8e-5, YMultiplier: -7.8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	pt := func(tMs int64, wx, wy float64) trackPoint {
		uv := viewer.WorldToRawUV(wx, wy, m)
		return trackPoint{tMs: tMs, u: uv.U, v: uv.V}
	}
	track := []trackPoint{
		pt(0, 0, 0),
		pt(500, 0, 0),
		pt(2500, 10_000, 0),
		pt(3000, 10_000, 0),
		pt(3500, 10_000, 0),
	}
	cfg := buildConfig{
		mapAsset:  m,
		players:   []replay.Player{{DeveloperName: "cypher", StartTeam: "defender"}},
		frameStep: DefaultFrameStepMs,
		maxGap:    DefaultMaxSampleGapMs,
	}
	round := replay.Round{Index: 0, ResetMs: 0, EndMs: 4_000}
	raw, err := movementBinary(round, [][]trackPoint{track}, cfg)
	if err != nil {
		t.Fatalf("movementBinary: %v", err)
	}
	frames := decodeMovementFrames(t, raw)
	last := movementDecodedFrame{tMs: -1}
	for _, fr := range frames {
		if !fr.valid {
			continue
		}
		if math.Hypot(fr.x-10_000, fr.y) < 500 {
			t.Fatalf("impossible reacquire leaked at %d ms: (%.0f, %.0f)", fr.tMs, fr.x, fr.y)
		}
		if last.tMs >= 0 {
			dtMs := fr.tMs - last.tMs
			if dtMs >= 500 && dtMs <= 1200 {
				reach := spec.BaseSpeedCmPerSec.KnifeRun*float64(dtMs)/1000.0 + spec.TrackerMarginCm
				if dist := math.Hypot(fr.x-last.x, fr.y-last.y); dist > reach {
					t.Fatalf("valid frames at %d ms and %d ms are %.0f cm apart in a %d ms window, beyond the %.0f cm reach",
						last.tMs, fr.tMs, dist, dtMs, reach)
				}
			}
		}
		last = fr
	}
}

// TestLintSlotTrajectoryRoundStartRelocationDoesNotBurnUltBudget pins the buy
// phase spawn relocation rule: a cross-map step while the tracker settles onto
// the new spawn is an unobserved "gap" transition, not a 40 ms
// from-the-shadows snap, and it must not consume the ultimate's single cast.
func TestLintSlotTrajectoryRoundStartRelocationDoesNotBurnUltBudget(t *testing.T) {
	spec := replay.DefaultMobilitySpec()
	m := &assets.MapAsset{DisplayName: "Sunset", XMultiplier: 7.8e-5, YMultiplier: -7.8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	pt := func(tMs int64, wx, wy float64) trackPoint {
		uv := viewer.WorldToRawUV(wx, wy, m)
		return trackPoint{tMs: tMs, u: uv.U, v: uv.V}
	}
	const (
		relocationMs = int64(2520)
		ultMs        = int64(8000)
	)
	points := []trackPoint{
		pt(0, 0, 0),
		pt(500, 0, 0),
		pt(1000, 0, 0),
		pt(relocationMs, 9500, 0), // buy-phase round-start spawn relocation
		pt(3000, 9500, 0),
		pt(3500, 9500, 0),
		pt(ultMs, 0, 0), // live-phase from-the-shadows cast
		pt(8500, 0, 0),
		pt(9000, 0, 0),
	}
	out := lintSlotTrajectory(points, 0, 5000, "omen", "sunset", m, spec, false, DefaultFrameStepMs, DefaultMaxSampleGapMs)
	uses, ultSeen := 0, int64(-1)
	for _, p := range out {
		if p.tMs < relocationMs {
			t.Fatalf("stale pre-spawn pose at %d ms survived the relocation", p.tMs)
		}
		if p.ruleTag == "ability:from-the-shadows" {
			uses++
			ultSeen = p.tMs
		}
		if p.tMs == relocationMs {
			if p.ruleTag != "gap" || !p.snapBreak {
				t.Fatalf("buy-phase relocation at %d ms = rule %q snapBreak=%v, want an unobserved gap",
					p.tMs, p.ruleTag, p.snapBreak)
			}
			if math.Abs(p.worldX-9500) > 25 {
				t.Fatalf("relocation landed at (%.0f, %.0f), want the observed spawn near 9500", p.worldX, p.worldY)
			}
		}
	}
	if uses != 1 || ultSeen != ultMs {
		t.Fatalf("from-the-shadows uses = %d (first at %d ms), want exactly 1 at the live cast %d ms",
			uses, ultSeen, ultMs)
	}
}

// TestLintSlotTrajectoryEnforcesLocalTeleportBudgets pins the per-round ability
// budgets of the local teleports: Omen's shrouded-step max 2/round and
// Chamber's rendezvous max 3/round (its 30 s cooldown satisfied between casts).
func TestLintSlotTrajectoryEnforcesLocalTeleportBudgets(t *testing.T) {
	spec := replay.DefaultMobilitySpec()
	m := &assets.MapAsset{DisplayName: "Haven", XMultiplier: 7.5e-5, YMultiplier: -7.5e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	pt := func(tMs int64, wx, wy float64) trackPoint {
		uv := viewer.WorldToRawUV(wx, wy, m)
		return trackPoint{tMs: tMs, u: uv.U, v: uv.V}
	}
	// build lays a 500 ms sample grid and relocates by jumpCm at each jump time.
	build := func(jumpCm float64, jumpTimes []int64, endMs int64) []trackPoint {
		var points []trackPoint
		for tMs := int64(0); tMs <= endMs; tMs += 500 {
			x := 0.0
			for _, at := range jumpTimes {
				if tMs >= at {
					x += jumpCm
				}
			}
			points = append(points, pt(tMs, x, 0))
		}
		return points
	}
	countTag := func(out []resolvedTrackPoint, tag string) int {
		n := 0
		for _, p := range out {
			if p.ruleTag == tag {
				n++
			}
		}
		return n
	}

	t.Run("shrouded-step max 2", func(t *testing.T) {
		step := testAgentAbility(t, spec, "omen", "shrouded-step")
		jumps := []int64{1000, 4000, 7000}
		out := lintSlotTrajectory(build(step.MaxRangeCm*0.9, jumps, 8000), 0, 0, "omen", "haven", m, spec, false, DefaultFrameStepMs, DefaultMaxSampleGapMs)
		if got := countTag(out, "ability:shrouded-step"); got != step.MaxPerRound {
			t.Fatalf("shrouded-step uses = %d, want maxPerRound %d", got, step.MaxPerRound)
		}
		if got := countTag(out, "ability:from-the-shadows"); got != 0 {
			t.Fatalf("shrouded-step casts were misattributed to from-the-shadows: %d", got)
		}
	})

	t.Run("rendezvous max 3", func(t *testing.T) {
		rdv := testAgentAbility(t, spec, "chamber", "rendezvous")
		jumps := []int64{1000, 32000, 63000, 94000}
		if rdv.CooldownMs > jumps[1]-jumps[0] {
			t.Fatalf("test jumps are inside the %d ms cooldown", rdv.CooldownMs)
		}
		out := lintSlotTrajectory(build(rdv.MaxRangeCm*0.9, jumps, jumps[len(jumps)-1]+1000), 0, 0, "chamber", "haven", m, spec, false, DefaultFrameStepMs, DefaultMaxSampleGapMs)
		if got := countTag(out, "ability:rendezvous"); got != rdv.MaxPerRound {
			t.Fatalf("rendezvous uses = %d, want maxPerRound %d", got, rdv.MaxPerRound)
		}
	})
}
