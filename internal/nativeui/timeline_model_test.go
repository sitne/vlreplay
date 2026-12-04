package nativeui

// Tests for the timeline's data model: the current round's scrub bar geometry,
// the round outcome tiles, kill filtering and positions, the clickable markers
// and the hover preview. All of these are pure functions of a bundle, so these
// tests build small synthetic bundles instead of opening a replay.

import (
	"math"
	"testing"

	"github.com/sitne/vlreplay/internal/replay"
)

// intPtr returns a pointer to v, for the bundle's optional slot fields.
func intPtr(v int) *int { return &v }

// modelPlayer is one player of a synthetic bundle.
func modelPlayer(slot int, startTeam, name string) replay.Player {
	return replay.Player{Slot: slot, StartTeam: startTeam, AgentName: name}
}

// modelKill is one kill of a synthetic bundle.
func modelKill(t int64, round int, killer *int, victim int) replay.KillEvent {
	return replay.KillEvent{T: t, Round: round, KillerSlot: killer, VictimSlot: victim}
}

func TestRoundBarGeometryPhases(t *testing.T) {
	round := &replay.Round{
		ResetMs: 1000, EndMs: 101000, BuyEndMs: 31000,
		PlantMs: int64Ptr(61000), DefuseMs: int64Ptr(71000), PostRoundMs: int64Ptr(91000),
	}
	g := newRoundBarGeometry(round)
	if g.durMs != 100000 {
		t.Fatalf("duration = %v, want 100000", g.durMs)
	}
	if !g.hasBuy {
		t.Error("round with a 30 s buy phase reports no buy phase")
	}
	if g.buyPct != 30 {
		t.Errorf("buyPct = %v, want 30", g.buyPct)
	}
	if g.plantPct == nil || *g.plantPct != 60 {
		t.Errorf("plantPct = %v, want 60", g.plantPct)
	}
	if g.defusePct == nil || *g.defusePct != 70 {
		t.Errorf("defusePct = %v, want 70", g.defusePct)
	}
	if g.explodePct != nil {
		t.Errorf("explodePct = %v, want nil (the round was defused)", *g.explodePct)
	}
	if g.postRoundPct == nil || *g.postRoundPct != 90 {
		t.Errorf("postRoundPct = %v, want 90", g.postRoundPct)
	}
	if g.liveEndPct != 60 {
		t.Errorf("liveEndPct = %v, want 60 (the plant)", g.liveEndPct)
	}
	if g.plantZoneEndPct == nil || *g.plantZoneEndPct != 70 {
		t.Errorf("plantZoneEndPct = %v, want 70 (the defuse)", g.plantZoneEndPct)
	}
	if g.postStartPct == nil || *g.postStartPct != 90 {
		t.Errorf("postStartPct = %v, want 90", g.postStartPct)
	}
	// Positions in the round's own 0-1 space.
	if got := g.fracOf(51000); math.Abs(got-0.5) > 1e-9 {
		t.Errorf("fracOf(51000) = %v, want 0.5", got)
	}
	if got := g.fracOf(0); got != 0 {
		t.Errorf("fracOf(before the round) = %v, want 0", got)
	}
	if got := g.fracOf(999999); got != 1 {
		t.Errorf("fracOf(past the round) = %v, want 1", got)
	}
	if got := g.msAtFrac(0.5); got != 51000 {
		t.Errorf("msAtFrac(0.5) = %v, want 51000", got)
	}
	if got := g.clampPct(-5000); got != 0 {
		t.Errorf("clampPct(-5000) = %v, want 0", got)
	}
	if got := g.clampPct(500000); got != 100 {
		t.Errorf("clampPct(500000) = %v, want 100", got)
	}
}

func TestRoundBarGeometryWithoutBuyOrPost(t *testing.T) {
	// A buy end at the reset is not a buy phase, and a round with no post-round
	// moment has none of the derived zones.
	round := &replay.Round{ResetMs: 0, EndMs: 100000, BuyEndMs: 0}
	g := newRoundBarGeometry(round)
	if g.hasBuy {
		t.Error("round with no buy time reports a buy phase")
	}
	if g.buyPct != 0 {
		t.Errorf("buyPct = %v, want 0", g.buyPct)
	}
	if g.liveEndPct != 100 {
		t.Errorf("liveEndPct = %v, want 100", g.liveEndPct)
	}
	if g.plantZoneEndPct != nil || g.postStartPct != nil || g.postRoundPct != nil {
		t.Errorf("zones without plant/post = %v/%v/%v, want nil",
			g.plantZoneEndPct, g.postStartPct, g.postRoundPct)
	}
}

// TestRoundBarGeometryPlantZoneFromExplode checks the planted zone ends at the
// earliest of the defuse, explode and post moments after the plant, and that a
// round without a recorded post-round start begins its post zone there, as
// TimelineBar.tsx:166-172 derives both.
func TestRoundBarGeometryPlantZoneFromExplode(t *testing.T) {
	round := &replay.Round{
		ResetMs: 0, EndMs: 100000, BuyEndMs: 30000,
		PlantMs: int64Ptr(60000), ExplodeMs: int64Ptr(80000),
	}
	g := newRoundBarGeometry(round)
	if g.liveEndPct != 60 {
		t.Errorf("liveEndPct = %v, want 60", g.liveEndPct)
	}
	if g.plantZoneEndPct == nil || *g.plantZoneEndPct != 80 {
		t.Fatalf("plantZoneEndPct = %v, want 80 (the explode)", g.plantZoneEndPct)
	}
	if g.postStartPct == nil || *g.postStartPct != 80 {
		t.Errorf("postStartPct = %v, want the plant zone end 80", g.postStartPct)
	}
}

func TestRoundBarGeometryClampsBuyEnd(t *testing.T) {
	// A buy end past the round end clamps into it, and is no buy phase.
	round := &replay.Round{ResetMs: 500, EndMs: 100500, BuyEndMs: 200000}
	g := newRoundBarGeometry(round)
	if g.buyEndMs != 100500 {
		t.Errorf("buyEndMs = %v, want the round end 100500", g.buyEndMs)
	}
	if g.buyPct != 100 {
		t.Errorf("buyPct = %v, want 100", g.buyPct)
	}
	if g.hasBuy {
		t.Error("a buy end past the round end reports a buy phase")
	}
}

func TestRoundBarGeometryDegenerate(t *testing.T) {
	for name, round := range map[string]*replay.Round{
		"nil":       nil,
		"no length": {ResetMs: 5000, EndMs: 5000},
		"backwards": {ResetMs: 9000, EndMs: 1000},
	} {
		g := newRoundBarGeometry(round)
		for _, got := range []float64{g.buyPct, g.liveEndPct, g.fracOf(12345)} {
			if math.IsNaN(got) || math.IsInf(got, 0) || got < 0 || got > 100 {
				t.Errorf("%s: geometry value %v is not a finite percentage", name, got)
			}
		}
		if g.fracOf(0) < 0 || g.fracOf(0) > 1 {
			t.Errorf("%s: fracOf(0) = %v, want 0-1", name, g.fracOf(0))
		}
	}
}

func TestRoundOutcomeOf(t *testing.T) {
	cases := []struct {
		name       string
		round      *replay.Round
		winLabel   string
		winSide    string
		kind       roundOutcomeKind
		reason     string
		winColor   string
		winOpacity float32
	}{
		{
			name:     "defender defuse",
			round:    &replay.Round{WinningSide: strPtr(teamDefender), Result: strPtr("defuse")},
			winLabel: "守備勝利", winSide: teamDefender, kind: roundOutcomeDefuse,
			reason: "スパイク解除", winColor: colorWinDefender, winOpacity: 1,
		},
		{
			name:     "attacker detonate",
			round:    &replay.Round{WinningSide: strPtr(teamAttacker), Result: strPtr("detonate")},
			winLabel: "攻め勝利", winSide: teamAttacker, kind: roundOutcomeDetonate,
			reason: "スパイク爆破", winColor: colorWinAttacker, winOpacity: 1,
		},
		{
			name:     "time expired",
			round:    &replay.Round{WinningSide: strPtr(teamDefender), Result: strPtr("time_expired")},
			winLabel: "守備勝利", winSide: teamDefender, kind: roundOutcomeTimeExpired,
			reason: "時間切れ防衛", winColor: colorWinDefender, winOpacity: 1,
		},
		{
			name:     "elimination",
			round:    &replay.Round{WinningSide: strPtr(teamAttacker), Result: strPtr("elimination")},
			winLabel: "攻め勝利", winSide: teamAttacker, kind: roundOutcomeElimination,
			reason: "殲滅決着", winColor: colorWinAttacker, winOpacity: 1,
		},
		{
			name:     "unknown winner",
			round:    &replay.Round{},
			winLabel: "未決", kind: roundOutcomeNone, reason: "未決",
			winColor: colorWinUnknown, winOpacity: 0.45,
		},
		{
			// A round with a defuse timing is a defuse even without a result.
			name:     "defuse timing only",
			round:    &replay.Round{DefuseMs: int64Ptr(1000)},
			winLabel: "未決", kind: roundOutcomeDefuse, reason: "スパイク解除",
			winColor: colorWinUnknown, winOpacity: 0.45,
		},
		{
			// The defuse check comes before the detonate one, as React's does.
			name: "defuse beats explode",
			round: &replay.Round{
				WinningSide: strPtr(teamDefender), Result: strPtr("detonate"),
				DefuseMs: int64Ptr(1000), ExplodeMs: int64Ptr(2000),
			},
			winLabel: "守備勝利", winSide: teamDefender, kind: roundOutcomeDefuse,
			reason: "スパイク解除", winColor: colorWinDefender, winOpacity: 1,
		},
	}
	for _, tc := range cases {
		got := roundOutcomeOf(tc.round)
		if got.winLabel != tc.winLabel || got.winningSide != tc.winSide ||
			got.kind != tc.kind || got.reasonLabel != tc.reason {
			t.Errorf("%s: outcome = %+v, want %q/%q/%v/%q",
				tc.name, got, tc.winLabel, tc.winSide, tc.kind, tc.reason)
		}
		if got.winColorHex() != tc.winColor {
			t.Errorf("%s: win color = %q, want %q", tc.name, got.winColorHex(), tc.winColor)
		}
		if got.winAlpha() != tc.winOpacity {
			t.Errorf("%s: win alpha = %v, want %v", tc.name, got.winAlpha(), tc.winOpacity)
		}
	}
	if got := roundOutcomeOf(nil); got.winLabel != "未決" || got.kind != roundOutcomeNone {
		t.Errorf("nil round outcome = %+v, want 未決/無", got)
	}
}

// modelSwitchBundle builds 26 rounds: the sides switch at index 2 (the round
// that starts on defence) and overtime starts at round number 24.
func modelSwitchBundle() *replay.Bundle {
	rounds := make([]replay.Round, 26)
	for i := range rounds {
		team := teamAttacker
		if i >= 2 {
			team = teamDefender
		}
		rounds[i] = replay.Round{
			Index: i, RoundNumber: i, ResetMs: int64(i) * 100000,
			EndMs: int64(i+1) * 100000, BuyEndMs: int64(i)*100000 + 30000,
			AttackerStartTeam: team,
		}
	}
	return &replay.Bundle{Rounds: rounds}
}

func TestRoundSwitchOf(t *testing.T) {
	bundle := modelSwitchBundle()
	cases := []struct {
		index      int
		otStart    bool
		halfSwitch bool
		text       string
	}{
		{index: 0},
		{index: 1},
		{index: 2, halfSwitch: true, text: " (攻守交代)"},
		{index: 3},
		{index: 24, otStart: true, text: " (OT)"},
		{index: 25, text: " (OT)"},
	}
	for _, tc := range cases {
		got := roundSwitchOf(bundle, tc.index)
		if got.otStart != tc.otStart || got.halfSwitch != tc.halfSwitch || got.text != tc.text {
			t.Errorf("round %d switch = %+v, want ot=%v half=%v text=%q",
				tc.index, got, tc.otStart, tc.halfSwitch, tc.text)
		}
	}
	if got := roundSwitchOf(nil, 3); got != (roundSwitch{}) {
		t.Errorf("switch of no bundle = %+v, want none", got)
	}
	// A bundle with no attackerStartTeam still reports a switch from SideSwitch.
	fallback := &replay.Bundle{Rounds: []replay.Round{
		{Index: 0, RoundNumber: 0},
		{Index: 1, RoundNumber: 1, SideSwitch: true},
	}}
	if got := roundSwitchOf(fallback, 1); !got.halfSwitch {
		t.Errorf("SideSwitch-only bundle switch = %+v, want the half switch", got)
	}
}

func TestRoundTileTitleAndAriaLabel(t *testing.T) {
	bundle := modelSwitchBundle()
	bundle.Rounds[0].WinningSide = strPtr(teamDefender)
	bundle.Rounds[0].Result = strPtr("defuse")
	bundle.Rounds[2].WinningSide = strPtr(teamAttacker)
	bundle.Rounds[2].Result = strPtr("elimination")
	if got, want := roundTileTitle(bundle, 0), "ラウンド 1 · 守備勝利 (スパイク解除)"; got != want {
		t.Errorf("round 1 title = %q, want %q", got, want)
	}
	if got, want := roundTileTitle(bundle, 2), "ラウンド 3 (攻守交代) · 攻め勝利 (殲滅決着)"; got != want {
		t.Errorf("round 3 title = %q, want %q", got, want)
	}
	if got, want := roundTileAriaLabel(3), "ラウンド 3 へ移動"; got != want {
		t.Errorf("aria label = %q, want %q", got, want)
	}
	if got := roundTileTitle(bundle, 99); got != "" {
		t.Errorf("out of range title = %q, want empty", got)
	}
}

// TestRoundKillMarkersFilterByBundleIndex checks the audit's React bug is not
// copied: a kill belongs to the round whose place in the bundle matches its
// round field, not to a round whose own `index` field matches it.
func TestRoundKillMarkersFilterByBundleIndex(t *testing.T) {
	bundle := &replay.Bundle{
		Players: []replay.Player{
			modelPlayer(0, teamAttacker, "Alice"),
			modelPlayer(1, teamDefender, "Bob"),
			modelPlayer(2, teamAttacker, "Cara"),
			modelPlayer(3, teamDefender, "Dan"),
		},
		Rounds: []replay.Round{
			{Index: 0, RoundNumber: 0, ResetMs: 0, EndMs: 100000, BuyEndMs: 30000},
			{
				Index: 9, RoundNumber: 1, ResetMs: 100000, EndMs: 200000,
				BuyEndMs: 130000, AttackerStartTeam: teamAttacker,
			},
		},
		Kills: []replay.KillEvent{
			modelKill(50000, 0, intPtr(0), 1),
			modelKill(150000, 1, intPtr(2), 3),
			// Its round matches the second round's own index field (9), which
			// is not its place in the bundle: the React filter would have
			// included it in round 2.
			modelKill(160000, 9, intPtr(0), 1),
		},
	}
	labels := roundPlayerLabels(bundle, nil)
	g := newRoundBarGeometry(&bundle.Rounds[1])
	kills := roundKillMarkers(bundle, 1, g, labels)
	if len(kills) != 1 {
		t.Fatalf("round 2 kills = %+v, want only the bundle index 1 kill", kills)
	}
	kill := kills[0]
	if kill.tMs != 150000 || math.Abs(kill.frac-0.5) > 1e-9 {
		t.Errorf("kill = t %d frac %v, want t 150000 frac 0.5", kill.tMs, kill.frac)
	}
	if kill.killerLabel != "Cara" || kill.victimLabel != "Dan" {
		t.Errorf("kill labels = %q → %q, want Cara → Dan", kill.killerLabel, kill.victimLabel)
	}
	if kill.colorHex != colorAttacker {
		t.Errorf("kill colour = %q, want the attacker red %q", kill.colorHex, colorAttacker)
	}
	if got, want := killMarkerTitle(kill, g), "キル: Cara → Dan (0:50)"; got != want {
		t.Errorf("kill title = %q, want %q", got, want)
	}
	// Round 1's own kills come back, and none of them is the index-field kill.
	first := roundKillMarkers(bundle, 0, newRoundBarGeometry(&bundle.Rounds[0]), labels)
	if len(first) != 1 || first[0].tMs != 50000 {
		t.Errorf("round 1 kills = %+v, want only t 50000", first)
	}
	// Out of range rounds have no kills.
	for _, index := range []int{-1, 2} {
		if got := roundKillMarkers(bundle, index, g, labels); got != nil {
			t.Errorf("round index %d kills = %+v, want none", index, got)
		}
	}
}

func TestRoundPlayerLabels(t *testing.T) {
	bundle := &replay.Bundle{Players: []replay.Player{
		{Slot: 0, Subject: "sub-a", AgentName: "Jett", DeveloperName: "Dev Jett"},
		{Slot: 1, AgentName: "Sova"},
		{Slot: 2, DeveloperName: "Dev Omen"},
		{Slot: 3},
		{Slot: 12, AgentName: "out of range"},
	}}
	labels := roundPlayerLabels(bundle, map[string]string{"sub-a": "コーチ命名"})
	want := [10]string{"コーチ命名", "Sova", "Dev Omen", "P4"}
	for i, w := range want {
		if labels[i] != w {
			t.Errorf("label %d = %q, want %q", i, labels[i], w)
		}
	}
	for _, slot := range []int{4, 9} {
		if labels[slot] != "" {
			t.Errorf("label %d = %q, want empty", slot, labels[slot])
		}
	}
	if got := playerLabelAt(labels, nil); got != "スパイク" {
		t.Errorf("spike kill label = %q, want スパイク", got)
	}
	if got := playerLabelAt(labels, intPtr(4)); got != "#5" {
		t.Errorf("unknown slot label = %q, want #5", got)
	}
	if got := roundPlayerLabels(nil, nil); got != ([10]string{}) {
		t.Errorf("nil bundle labels = %v, want empty", got)
	}
}

// TestRoundBarMarkers checks the clickable marker set and their pointer
// targets: kills above the track, the spike below it. The buy phase's edge is a
// boundary tick, not a marker: its two pills were the duplicate labels the
// bar's own end labels now replace.
func TestRoundBarMarkers(t *testing.T) {
	bundle := &replay.Bundle{
		Players: []replay.Player{
			modelPlayer(0, teamAttacker, "Alice"),
			modelPlayer(1, teamDefender, "Bob"),
		},
		Rounds: []replay.Round{{
			Index: 0, RoundNumber: 0, ResetMs: 0, EndMs: 100000, BuyEndMs: 30000,
			AttackerStartTeam: teamAttacker,
			PlantMs:           int64Ptr(60000), DefuseMs: int64Ptr(70000),
			ExplodeMs: int64Ptr(80000), PostRoundMs: int64Ptr(90000),
			WinningSide: strPtr(teamDefender), Result: strPtr("defuse"),
		}},
		Kills: []replay.KillEvent{modelKill(50000, 0, intPtr(0), 1)},
	}
	labels := roundPlayerLabels(bundle, nil)
	g := newRoundBarGeometry(&bundle.Rounds[0])
	markers := roundBarMarkers(bundle, 0, g, labels)
	type want struct {
		kind  timelineMarkerKind
		lane  timelineMarkerLane
		tMs   float64
		frac  float64
		color string
	}
	wants := []want{
		{markerPlant, markerLaneBottom, 60000, 0.6, colorSpikePlanted},
		{markerDefuse, markerLaneBottom, 70000, 0.7, colorSpikeDefused},
		{markerExplode, markerLaneBottom, 80000, 0.8, colorSpikeExploded},
		{markerKill, markerLaneTop, 50000, 0.5, colorAttacker},
	}
	if len(markers) != len(wants) {
		t.Fatalf("markers = %d, want %d (%+v)", len(markers), len(wants), markers)
	}
	for i, w := range wants {
		got := markers[i]
		if got.kind != w.kind || got.lane != w.lane || got.tMs != w.tMs ||
			math.Abs(got.frac-w.frac) > 1e-9 || got.colorHex != w.color {
			t.Errorf("marker %d = %+v, want %+v", i, got, w)
		}
		if got.hitRadiusPx <= 0 {
			t.Errorf("marker %d has no pointer target", i)
		}
		if got.label == "" {
			t.Errorf("marker %d has no title", i)
		}
	}

	// Pointer targets, in the bar's own 1000 px width.
	const width = 1000
	hit := func(x float64, lane timelineMarkerLane) (timelineMarkerKind, bool) {
		m, ok := hitTimelineMarker(markers, x, width, lane)
		return m.kind, ok
	}
	cases := []struct {
		x    float64
		lane timelineMarkerLane
		want timelineMarkerKind
		ok   bool
	}{
		{x: 600, lane: markerLaneBottom, want: markerPlant, ok: true},
		{x: 700, lane: markerLaneBottom, want: markerDefuse, ok: true},
		{x: 800, lane: markerLaneBottom, want: markerExplode, ok: true},
		{x: 500, lane: markerLaneTop, want: markerKill, ok: true},
		// The buy phase's edge carries no marker of its own any more, and the
		// wrong lane, or the track itself, presses nothing.
		{x: 300, lane: markerLaneBottom, ok: false},
		{x: 320, lane: markerLaneBottom, ok: false},
		{x: 500, lane: markerLaneBottom, ok: false},
		{x: 600, lane: markerLaneTop, ok: false},
		{x: 500, lane: markerLaneNone, ok: false},
	}
	for _, tc := range cases {
		got, ok := hit(tc.x, tc.lane)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("hit at x=%v lane %v = %v/%v, want %v/%v",
				tc.x, tc.lane, got, ok, tc.want, tc.ok)
		}
	}
	// Two close kills: the nearer one wins.
	bundle.Kills = []replay.KillEvent{
		modelKill(50000, 0, intPtr(0), 1),
		modelKill(52000, 0, intPtr(1), 0),
	}
	markers = roundBarMarkers(bundle, 0, g, labels)
	if m, ok := hitTimelineMarker(markers, 515, width, markerLaneTop); !ok || m.tMs != 52000 {
		t.Errorf("nearest of two kills = %+v/%v, want the t=52000 one", m, ok)
	}
}

func TestNearestTimelineEvent(t *testing.T) {
	bundle := &replay.Bundle{
		Players: []replay.Player{
			modelPlayer(0, teamAttacker, "Alice"),
			modelPlayer(1, teamDefender, "Bob"),
		},
		Rounds: []replay.Round{{
			Index: 0, RoundNumber: 0, ResetMs: 0, EndMs: 100000, BuyEndMs: 30000,
			PlantMs: int64Ptr(60000), DefuseMs: int64Ptr(70000),
			ExplodeMs: int64Ptr(80000), PostRoundMs: int64Ptr(90000),
		}},
		Kills: []replay.KillEvent{modelKill(50000, 0, intPtr(0), 1)},
	}
	g := newRoundBarGeometry(&bundle.Rounds[0])
	events := roundHoverEvents(bundle, 0, g, roundPlayerLabels(bundle, nil))
	if len(events) != 6 {
		t.Fatalf("hover events = %d, want 6 (%+v)", len(events), events)
	}
	// React's precedence: the buy end, the post-round start, then the kills,
	// then the plant, defuse and explode.
	if events[0].label != "ラウンド開始 (1:40)" || math.Abs(events[0].frac-0.3) > 1e-9 {
		t.Errorf("first event = %+v, want the buy end at 0.3", events[0])
	}
	if events[1].label != "ラウンド決着" || math.Abs(events[1].frac-0.9) > 1e-9 {
		t.Errorf("second event = %+v, want the post start at 0.9", events[1])
	}
	if events[2].label != "キル: Alice → Bob (0:50)" {
		t.Errorf("third event = %q, want the kill", events[2].label)
	}
	cases := []struct {
		frac float64
		want string
		ok   bool
	}{
		{frac: 0.303, want: "ラウンド開始 (1:40)", ok: true},
		{frac: 0.5, want: "キル: Alice → Bob (0:50)", ok: true},
		{frac: 0.605, want: "スパイク設置 (1:00)", ok: true},
		{frac: 0.702, want: "スパイク解除 (1:10)", ok: true},
		{frac: 0.801, want: "スパイク爆破 (1:20)", ok: true},
		{frac: 0.905, want: "ラウンド決着", ok: true},
		{frac: 0.05, ok: false},
		{frac: 0.45, ok: false},
	}
	for _, tc := range cases {
		got, ok := nearestTimelineEvent(events, tc.frac, timelineScrubTolerance)
		if ok != tc.ok || (ok && got.label != tc.want) {
			t.Errorf("nearest at %v = %q/%v, want %q/%v", tc.frac, got.label, ok, tc.want, tc.ok)
		}
	}
	// Ties go to the earlier event.
	tie := []timelineEventNote{{frac: 0.5, label: "first"}, {frac: 0.5, label: "second"}}
	if got, ok := nearestTimelineEvent(tie, 0.5, 0.01); !ok || got.label != "first" {
		t.Errorf("tie = %q/%v, want first", got.label, ok)
	}
	if _, ok := nearestTimelineEvent(nil, 0.5, 0.01); ok {
		t.Error("no events reported a match")
	}
}

func TestRoundHoverTooltip(t *testing.T) {
	round := &replay.Round{
		RoundNumber: 2, ResetMs: 1000, EndMs: 101000, BuyEndMs: 31000,
		PlantMs: int64Ptr(61000), PostRoundMs: int64Ptr(91000),
	}
	bundle := &replay.Bundle{Rounds: []replay.Round{*round}}
	g := newRoundBarGeometry(round)
	events := roundHoverEvents(bundle, 0, g, roundPlayerLabels(bundle, nil))
	cases := []struct {
		ms   float64
		want string
	}{
		{ms: 11000, want: "購入 0:20 · 経過 0:10"},
		{ms: 51000, want: "ラウンド中 1:20 · 経過 0:50"},
		{ms: 61000, want: "設置 0:45 · 経過 1:00 · スパイク設置 (1:00)"},
		{ms: 95000, want: "ポスト 0:00 · 経過 1:34"},
	}
	for _, tc := range cases {
		if got := roundHoverTooltip(round, g, events, tc.ms); got != tc.want {
			t.Errorf("tooltip at %v = %q, want %q", tc.ms, got, tc.want)
		}
	}
	if got := roundHoverTooltip(nil, g, events, 0); got != "" {
		t.Errorf("tooltip of no round = %q, want empty", got)
	}
}

func TestRoundPhaseLabels(t *testing.T) {
	labels := map[replay.Phase]string{
		replay.PhaseBuy:     "購入",
		replay.PhaseLive:    "ラウンド中",
		replay.PhasePlanted: "設置",
		replay.PhasePost:    "ポスト",
	}
	colors := map[replay.Phase]string{
		replay.PhaseBuy:     colorAccent,
		replay.PhaseLive:    colorDefenderBorder,
		replay.PhasePlanted: colorDanger,
		replay.PhasePost:    colorTextMuted,
	}
	for phase, want := range labels {
		if got := roundPhaseShortLabel(phase); got != want {
			t.Errorf("phase %q label = %q, want %q", phase, got, want)
		}
		if got := roundPhaseColorHex(phase); got != colors[phase] {
			t.Errorf("phase %q colour = %q, want %q", phase, got, colors[phase])
		}
	}
}
