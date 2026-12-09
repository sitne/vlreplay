package vodreplay

import (
	"math"
	"testing"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

func sideHUDTestMapAsset() *assets.MapAsset {
	return &assets.MapAsset{
		DisplayName:  "Sunset",
		XMultiplier:  8e-5,
		YMultiplier:  -8e-5,
		XScalarToAdd: 0.5,
		YScalarToAdd: 0.5,
	}
}

func ultTestFrame(tMs int64, observed []int, ready map[int]bool) vodanalyze.SideHUDFrame {
	frame := vodanalyze.SideHUDFrame{TMs: tMs, Visible: true}
	for i := range frame.HP {
		frame.HP[i] = 100
	}
	for _, card := range observed {
		frame.UltObserved[card] = true
	}
	for card, value := range ready {
		frame.UltReady[card] = value
	}
	return frame
}

// TestBuildUltTelemetryMapsCardConsumptionsToSlots pins the deterministic
// mapping: only a card whose agent slug matches its bundle player supplies
// telemetry, and a ready-to-charging transition becomes a round-scoped cast.
func TestBuildUltTelemetryMapsCardConsumptionsToSlots(t *testing.T) {
	players := makeTenPlayers()
	agents := [replay.RosterSize]string{"sova", "chamber", "omen", "sage", "neon", "chamber", "sage", "omen", "fade", "neon"}
	frames := []vodanalyze.SideHUDFrame{}
	for ms := int64(500); ms <= 3000; ms += 500 {
		frames = append(frames, ultTestFrame(ms, []int{2}, map[int]bool{2: ms < 2000}))
	}
	analysis := &vodanalyze.Analysis{SideHUD: frames, SideHUDAgents: agents}
	rounds := []replay.Round{{Index: 0, RoundNumber: 1, ResetMs: 0, EndMs: 30_000, AttackerStartTeam: "attacker"}}

	telemetry := buildUltTelemetry(analysis, rounds, players)
	if len(telemetry) != 1 {
		t.Fatalf("telemetry rounds = %d, want 1", len(telemetry))
	}
	slot := telemetry[0][2]
	if slot == nil {
		t.Fatalf("slot 2 telemetry is missing: %+v", telemetry[0])
	}
	if slot.observed != len(frames) {
		t.Errorf("observed frames = %d, want %d", slot.observed, len(frames))
	}
	if len(slot.consumptions) != 1 || slot.consumptions[0] != 2000 {
		t.Errorf("consumptions = %v, want [2000]", slot.consumptions)
	}
	if telemetry[0][3] != nil {
		t.Errorf("slot 3 got telemetry from a card that was never ready: %+v", telemetry[0][3])
	}

	outside := []vodanalyze.SideHUDFrame{
		ultTestFrame(40_000, []int{2}, map[int]bool{2: true}),
		ultTestFrame(40_500, []int{2}, map[int]bool{2: true}),
		ultTestFrame(41_000, []int{2}, map[int]bool{2: false}),
	}
	outsideAnalysis := &vodanalyze.Analysis{SideHUD: outside, SideHUDAgents: agents}
	if got := buildUltTelemetry(outsideAnalysis, rounds, players); len(got) != 1 || got[0] != nil {
		t.Errorf("out-of-round consumptions produced %+v, want no round telemetry", got)
	}
}

// TestBuildUltTelemetryRequiresAnAgentMatch pins the attribution guard: a side
// HUD card without a matching agent slug is not trusted, so a card cannot
// spend another player's ultimate.
func TestBuildUltTelemetryRequiresAnAgentMatch(t *testing.T) {
	players := makeTenPlayers()
	agents := [replay.RosterSize]string{"sova", "chamber", "jett", "sage", "neon", "chamber", "sage", "omen", "fade", "neon"}
	frames := []vodanalyze.SideHUDFrame{
		ultTestFrame(1000, []int{2}, map[int]bool{2: true}),
		ultTestFrame(1500, []int{2}, map[int]bool{2: true}),
		ultTestFrame(2000, []int{2}, map[int]bool{2: false}),
	}
	analysis := &vodanalyze.Analysis{SideHUD: frames, SideHUDAgents: agents}
	rounds := []replay.Round{{Index: 0, ResetMs: 0, EndMs: 30_000, AttackerStartTeam: "attacker"}}
	if got := buildUltTelemetry(analysis, rounds, players); len(got) != 1 || got[0] != nil {
		t.Fatalf("mismatched card produced %+v, want no telemetry", got)
	}
	if got := buildUltTelemetry(&vodanalyze.Analysis{SideHUD: frames}, rounds, players); len(got) != 0 {
		t.Fatalf("unresolved side HUD agents produced %+v, want no telemetry", got)
	}
}

func makeTenPlayers() []replay.Player {
	agents := []string{"Sova", "Chamber", "Omen", "Sage", "Neon", "Chamber", "Sage", "Omen", "Fade", "Neon"}
	out := make([]replay.Player, 10)
	for i := 0; i < 10; i++ {
		team := "defender"
		if i >= 5 {
			team = "attacker"
		}
		out[i] = replay.Player{
			Slot:          i,
			Subject:       "p",
			AgentName:     agents[i],
			DeveloperName: agents[i],
			StartTeam:     team,
		}
	}
	return out
}

func TestFuseSideHUDEventsRejectsMassFadeFalseDeaths(t *testing.T) {
	players := makeTenPlayers()
	tracks := make([][]trackPoint, 10)
	for i := 0; i < 10; i++ {
		for ms := int64(0); ms <= 20000; ms += 500 {
			tracks[i] = append(tracks[i], trackPoint{tMs: ms, u: 0.2 + 0.03*float64(i), v: 0.5})
		}
	}
	sideHUD := []vodanalyze.SideHUDFrame{}
	for ms := int64(0); ms <= 5000; ms += 500 {
		sideHUD = append(sideHUD, vodanalyze.SideHUDFrame{
			TMs:     ms,
			Visible: true,
			HP:      [10]int{100, 100, 100, 100, 100, 100, 100, 100, 100, 100},
		})
	}
	// Simulate broadcast cut where 6 players drop to 0 simultaneously.
	for ms := int64(5500); ms <= 7000; ms += 500 {
		sideHUD = append(sideHUD, vodanalyze.SideHUDFrame{
			TMs:     ms,
			Visible: true,
			HP:      [10]int{0, 0, 0, 0, 100, 0, 0, 100, 100, 100},
		})
	}
	analysis := &vodanalyze.Analysis{
		SideHUD:       sideHUD,
		SideHUDAgents: [10]string{"sova", "chamber", "omen", "sage", "neon", "chamber", "sage", "omen", "fade", "neon"},
	}
	rounds := []replay.Round{{Index: 0, RoundNumber: 1, ResetMs: 0, EndMs: 20000, AttackerStartTeam: "attacker"}}
	_, kills, _, _ := fuseSideHUDEvents(analysis, rounds, players, tracks, sideHUDTestMapAsset(), 0, nil, nil)
	if len(kills) != 0 {
		t.Fatalf("got %d kills during mass HUD fade, want 0", len(kills))
	}
	if len(tracks[0]) < 30 {
		t.Fatalf("tracks[0] was truncated to %d points after cancelled mass death", len(tracks[0]))
	}
}

func TestFuseSideHUDEventsUsesKillFeedAndSecondHalfSpikeTeam(t *testing.T) {
	players := makeTenPlayers()
	tracks := make([][]trackPoint, 10)
	for i := 0; i < 10; i++ {
		// Place slot 0 (Sova, StartTeam=defender, attacking in 2nd half) right next to spike at (0.5, 0.5).
		u := 0.1 + 0.02*float64(i)
		if i == 0 {
			u = 0.55
		}
		// Place slot 9 (Neon, StartTeam=attacker, defending in 2nd half) far away so killfeed must beat nearest-opponent.
		if i == 9 {
			u = 0.9
		}
		for ms := int64(0); ms <= 15000; ms += 500 {
			tracks[i] = append(tracks[i], trackPoint{tMs: ms, u: u, v: 0.5})
		}
	}
	sideHUD := []vodanalyze.SideHUDFrame{
		{TMs: 1000, Visible: true, LeftIsAttacker: true, HP: [10]int{100, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
		{TMs: 1500, Visible: true, LeftIsAttacker: true, HP: [10]int{100, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
		{TMs: 2000, Visible: true, LeftIsAttacker: true, HP: [10]int{0, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
		{TMs: 2500, Visible: true, LeftIsAttacker: true, HP: [10]int{0, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
		{TMs: 3000, Visible: true, LeftIsAttacker: true, HP: [10]int{0, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
		{TMs: 5000, Visible: true, LeftIsAttacker: true, SpikePlanted: true, HP: [10]int{0, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
		{TMs: 5500, Visible: true, LeftIsAttacker: true, SpikePlanted: true, HP: [10]int{0, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
	}
	analysis := &vodanalyze.Analysis{
		SideHUD:       sideHUD,
		SideHUDAgents: [10]string{"sova", "chamber", "omen", "sage", "neon", "chamber", "sage", "omen", "fade", "neon"},
		KillFeed: []vodanalyze.KillFeedObservation{
			{TMs: 2200, KillerAgent: "neon", KillerRole: "defense", VictimAgent: "sova", VictimRole: "attack", Confidence: 0.8},
		},
		SpikeSamples: []vodanalyze.SpikeSample{
			{TMs: 1200, X: 0.55, Y: 0.5, Pixels: 10},
			{TMs: 5200, X: 0.12, Y: 0.5, Pixels: 10},
		},
	}
	rounds := []replay.Round{{Index: 0, RoundNumber: 15, ResetMs: 0, EndMs: 15000, AttackerStartTeam: "defender"}}
	_, kills, planted, deathByRound := fuseSideHUDEvents(analysis, rounds, players, tracks, sideHUDTestMapAsset(), 0, nil, nil)
	if len(kills) != 1 {
		t.Fatalf("got %d kills, want 1", len(kills))
	}
	if kills[0].VictimSlot != 0 || kills[0].KillerSlot == nil || *kills[0].KillerSlot != 9 {
		t.Fatalf("kill attribution = victim %d killer %v, want victim 0 killer 9 (from killfeed)", kills[0].VictimSlot, kills[0].KillerSlot)
	}
	carriers := buildSpikeCarrierTimeline(analysis, rounds, players, tracks, planted, deathByRound, sideHUDTestMapAsset())
	if len(carriers) == 0 || carriers[0].Kind != replay.SpikeCarrierPlayer || carriers[0].Slot == nil || *carriers[0].Slot != 0 {
		t.Fatalf("2nd-half spike carrier = %+v, want player slot 0 (StartTeam=defender attacking in 2nd half)", carriers)
	}
	if len(planted) != 1 || planted[0].PlanterSlot == nil || *planted[0].PlanterSlot != 1 {
		t.Fatalf("2nd-half planter = %+v, want slot 1 (alive StartTeam=defender near 0.12)", planted)
	}
}

func TestApplyVLRPlayerNames(t *testing.T) {
	players := makeTenPlayers()
	roster := []RosterPlayer{
		{Name: "BRIAN", Team: "B", Agent: "sova"},
		{Name: "SacrificE", Team: "A", Agent: "neon"},
		{Name: "Dep", Team: "B", Agent: "neon"},
	}
	applyVLRPlayerNames(players, roster, "attacker")
	if players[0].Subject != "BRIAN" {
		t.Fatalf("slot 0 (def sova) subject = %q, want BRIAN", players[0].Subject)
	}
	if players[4].Subject != "Dep" {
		t.Fatalf("slot 4 (def neon) subject = %q, want Dep", players[4].Subject)
	}
	if players[9].Subject != "SacrificE" {
		t.Fatalf("slot 9 (atk neon) subject = %q, want SacrificE", players[9].Subject)
	}
}

func TestFuseCardEconomyPopulatesMoneyAndShield(t *testing.T) {
	players := makeTenPlayers()
	analysis := &vodanalyze.Analysis{
		SideHUD: []vodanalyze.SideHUDFrame{
			{TMs: 5000, Visible: true, LeftIsAttacker: false, HP: [10]int{100, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
		},
		SideHUDAgents: [10]string{"sova", "chamber", "omen", "sage", "neon", "chamber", "sage", "omen", "fade", "neon"},
	}
	rounds := []replay.Round{{Index: 0, RoundNumber: 1, ResetMs: 0, EndMs: 40000, AttackerStartTeam: "attacker"}}
	samples := []CardEconomySample{
		{
			TMs:    5000,
			Shield: [10]int{50, 25, -1, -1, -1, 50, -1, -1, -1, -1},
			Money:  [10]int{2400, 1800, -1, -1, -1, 3100, -1, -1, -1, -1},
		},
	}
	var hp []replay.HpSnapshot
	econ := fuseCardEconomy(samples, analysis, rounds, players, []map[int]int64{{}}, &hp)
	if len(econ) != 3 {
		t.Fatalf("got %d economy changes, want 3: %+v", len(econ), econ)
	}
	if len(hp) != 3 || hp[0].Shield != 50 {
		t.Fatalf("got hp snapshots %+v, want 3 shield snapshots starting with shield=50", hp)
	}
}

// TestSmokeRadiusUsesAbilityCatalog pins the smoke radius source: the catalog
// smoke ability of the team, snapped to the observed minimap area when there is
// one.
func TestSmokeRadiusUsesAbilityCatalog(t *testing.T) {
	generic := replay.SmokeRadiusCmForAgent("")
	// Omen's official 4.1 m radius equals the generic fallback, so distinct
	// catalog coverage uses Astra's 4.75 m Nebula.
	omen := replay.SmokeRadiusCmForAgent("omen")
	astra := replay.SmokeRadiusCmForAgent("astra")
	brimstone := replay.SmokeRadiusCmForAgent("brimstone")
	if generic != 410 || omen != 410 || astra != 475 || brimstone != 450 {
		t.Fatalf("catalog radii = generic %v omen %v astra %v brimstone %v, want 410/410/475/450", generic, omen, astra, brimstone)
	}
	players := makeTenPlayers()
	players[2].AgentName, players[2].DeveloperName = "Astra", "astra" // defender slot 2
	if got := smokeRadiusForTeam(players, "defender", 0, false); got != astra {
		t.Errorf("defender smoke radius = %v, want the catalog Astra radius %v", got, astra)
	}
	players[4].AgentName, players[4].DeveloperName = "Brimstone", "brimstone"
	if got := smokeRadiusForTeam(players, "defender", 0, false); got != astra {
		t.Errorf("unobserved two-controller radius = %v, want the first catalog ability %v", got, astra)
	}
	if got := smokeRadiusForTeam(players, "defender", brimstone+10, true); got != brimstone {
		t.Errorf("observed radius near brimstone = %v, want %v", got, brimstone)
	}
	if got := smokeRadiusForTeam(players, "defender", astra-10, true); got != astra {
		t.Errorf("observed radius near astra = %v, want %v", got, astra)
	}
	if got := smokeRadiusForTeam(makeTenPlayers(), "defender", 0, false); got != omen {
		t.Errorf("Omen-only smoke radius = %v, want the Omen catalog radius %v", got, omen)
	}
	if got := smokeRadiusForTeam(nil, "attacker", 0, false); got != replay.SmokeRadiusCmForAgent("") {
		t.Errorf("smokeless team radius = %v, want the catalog fallback %v", got, replay.SmokeRadiusCmForAgent(""))
	}
}

// TestSmokeObservedRadiusRoundTripsArea proves the minimap area is converted
// with the map calibration and the smoke detector's grid, so a catalog-sized
// blob measures back to its catalog radius.
func TestSmokeObservedRadiusRoundTripsArea(t *testing.T) {
	m := sideHUDTestMapAsset()
	transform := vodanalyze.Transform{Size: 192}
	wantCm := replay.SmokeRadiusCmForAgent("omen")
	cellAreaCm2 := 1.0 / (192.0 * 192.0 * math.Abs(m.XMultiplier) * math.Abs(m.YMultiplier))
	avgArea := math.Pi * wantCm * wantCm / cellAreaCm2
	gotCm, ok := smokeObservedRadiusCm(avgArea, transform, m)
	if !ok {
		t.Fatal("smokeObservedRadiusCm rejected a calibrated measurement")
	}
	if math.Abs(gotCm-wantCm) > wantCm*0.01 {
		t.Errorf("observed radius = %.1f cm, want the catalog %.1f cm", gotCm, wantCm)
	}
	if _, ok := smokeObservedRadiusCm(avgArea, vodanalyze.Transform{}, m); ok {
		t.Error("smokeObservedRadiusCm accepted a smoke with no minimap transform")
	}
	if _, ok := smokeObservedRadiusCm(avgArea, transform, &assets.MapAsset{}); ok {
		t.Error("smokeObservedRadiusCm accepted an uncalibrated map")
	}
}

// TestBuildMinimapSmokesEnforcesCatalogDuration pins the smoke lifetime gate:
// blobs shorter than the catalog minimum are noise, while a real smoke clipped
// by the round boundary is kept.
func TestBuildMinimapSmokesEnforcesCatalogDuration(t *testing.T) {
	analysis := &vodanalyze.Analysis{
		FPS:       2,
		Transform: vodanalyze.Transform{Size: 192},
		Smokes: []vodanalyze.MinimapSmoke{
			{StartMs: 40_000, EndMs: 45_000, X: 0.5, Y: 0.5, Team: "atk"},
			{StartMs: 50_000, EndMs: 58_000, X: 0.5, Y: 0.5, Team: "atk"},
			{StartMs: 97_000, EndMs: 100_000, X: 0.5, Y: 0.5, Team: "def"},
		},
	}
	rounds := []replay.Round{{Index: 0, RoundNumber: 0, ResetMs: 0, BuyEndMs: 30_000, EndMs: 100_000, AttackerStartTeam: "attacker"}}
	smokes := buildMinimapSmokes(analysis, rounds, makeTenPlayers(), 200_000, sideHUDTestMapAsset())
	if len(smokes) != 2 {
		t.Fatalf("got %d smokes, want the 8 s smoke and the round-clipped smoke: %+v", len(smokes), smokes)
	}
	if smokes[0].SpawnMs != 50_000 || smokes[1].SpawnMs != 97_000 {
		t.Errorf("smoke spawns = %d, %d; want 50000, 97000", smokes[0].SpawnMs, smokes[1].SpawnMs)
	}
}

// TestFuseCardEconomyKeepsObservedHp pins the shield snapshot's health: the
// latest observed value is carried over instead of a fabricated 100.
func TestFuseCardEconomyKeepsObservedHp(t *testing.T) {
	players := makeTenPlayers()
	analysis := &vodanalyze.Analysis{
		SideHUD: []vodanalyze.SideHUDFrame{
			{TMs: 1000, Visible: true, HP: [10]int{42, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
			{TMs: 1500, Visible: true, HP: [10]int{42, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
			{TMs: 3000, Visible: true, HP: [10]int{42, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
		},
		SideHUDAgents: [10]string{"sova", "chamber", "omen", "sage", "neon", "chamber", "sage", "omen", "fade", "neon"},
	}
	rounds := []replay.Round{{Index: 0, RoundNumber: 1, ResetMs: 0, EndMs: 40000, AttackerStartTeam: "attacker"}}
	samples := []CardEconomySample{{TMs: 3000, Shield: [10]int{25, -1, -1, -1, -1, -1, -1, -1, -1, -1}}}

	tracks := make([][]trackPoint, 10)
	for i := 0; i < 10; i++ {
		tracks[i] = []trackPoint{{tMs: 0, u: 0.2 + 0.03*float64(i), v: 0.5}}
	}
	hp, _, _, _ := fuseSideHUDEvents(analysis, rounds, players, tracks, sideHUDTestMapAsset(), 0, nil, nil)
	fuseCardEconomy(samples, analysis, rounds, players, []map[int]int64{{}}, &hp)
	found := false
	for _, snap := range hp {
		if snap.Slot != 0 || snap.Shield != 25 {
			continue
		}
		found = true
		if snap.Hp != 42 {
			t.Errorf("shield snapshot hp = %d, want the observed 42", snap.Hp)
		}
	}
	if !found {
		t.Fatalf("got hp snapshots %+v, want one shield=25 snapshot for slot 0", hp)
	}
}

// TestFilterMassFadeDeathsKeepsKillFeedBackedCluster pins S9: simultaneous
// deaths backed by the killfeed survive, while an uncorroborated broadcast cut
// is still rejected.
func TestFilterMassFadeDeathsKeepsKillFeedBackedCluster(t *testing.T) {
	fourK := []pendingDeath{{slot: 0, dMs: 1000}, {slot: 1, dMs: 1200}, {slot: 2, dMs: 1400}, {slot: 3, dMs: 1600}}
	confirmed := []bool{true, false, false, false}
	if got := filterMassFadeDeaths(fourK, confirmed, 0, false); len(got) != 4 {
		t.Errorf("killfeed-backed 4K = %d deaths, want all 4 kept: %+v", len(got), got)
	}
	if got := filterMassFadeDeaths(fourK, nil, 0, false); len(got) != 0 {
		t.Errorf("uncorroborated 4K = %d deaths, want 0: %+v", len(got), got)
	}
	if got := filterMassFadeDeaths(fourK, nil, 1500, true); len(got) != 4 {
		t.Errorf("4K around a spike detonation = %d deaths, want all 4 kept: %+v", len(got), got)
	}
	sixFade := make([]pendingDeath, 6)
	for i := range sixFade {
		sixFade[i] = pendingDeath{slot: i, dMs: 5500}
	}
	if got := filterMassFadeDeaths(sixFade, make([]bool, 6), 20000, true); len(got) != 0 {
		t.Errorf("uncorroborated 6-card broadcast cut = %d deaths, want 0: %+v", len(got), got)
	}
}

// TestFuseSideHUDEventsKeepsKillFeedBackedMultikill keeps the broadcast-cut
// rejection end to end while a real 4K backed by the killfeed survives.
func TestFuseSideHUDEventsKeepsKillFeedBackedMultikill(t *testing.T) {
	players := makeTenPlayers()
	tracks := make([][]trackPoint, 10)
	for i := 0; i < 10; i++ {
		for ms := int64(0); ms <= 20000; ms += 500 {
			tracks[i] = append(tracks[i], trackPoint{tMs: ms, u: 0.2 + 0.03*float64(i), v: 0.5})
		}
	}
	sideHUD := []vodanalyze.SideHUDFrame{}
	for ms := int64(0); ms <= 4000; ms += 500 {
		sideHUD = append(sideHUD, vodanalyze.SideHUDFrame{
			TMs: ms, Visible: true, HP: [10]int{100, 100, 100, 100, 100, 100, 100, 100, 100, 100},
		})
	}
	for ms := int64(4500); ms <= 6000; ms += 500 {
		sideHUD = append(sideHUD, vodanalyze.SideHUDFrame{
			TMs: ms, Visible: true, HP: [10]int{0, 0, 0, 100, 100, 0, 100, 100, 100, 100},
		})
	}
	analysis := &vodanalyze.Analysis{
		SideHUD:       sideHUD,
		SideHUDAgents: [10]string{"sova", "chamber", "omen", "sage", "neon", "chamber", "sage", "omen", "fade", "neon"},
		KillFeed: []vodanalyze.KillFeedObservation{
			{TMs: 4500, KillerAgent: "sova", KillerRole: "attack", VictimAgent: "chamber", VictimRole: "defense"},
			{TMs: 4500, KillerAgent: "sova", KillerRole: "attack", VictimAgent: "omen", VictimRole: "defense"},
			{TMs: 4500, KillerAgent: "sova", KillerRole: "attack", VictimAgent: "sage", VictimRole: "defense"},
		},
	}
	rounds := []replay.Round{{Index: 0, RoundNumber: 1, ResetMs: 0, EndMs: 20000, AttackerStartTeam: "attacker"}}
	_, kills, _, _ := fuseSideHUDEvents(analysis, rounds, players, tracks, sideHUDTestMapAsset(), 0, nil, nil)
	if len(kills) != 4 {
		t.Fatalf("got %d kills for a killfeed-backed 4K, want 4: %+v", len(kills), kills)
	}

	// The same HUD fade without killfeed entries is still a false death burst.
	tracks = make([][]trackPoint, 10)
	for i := 0; i < 10; i++ {
		for ms := int64(0); ms <= 20000; ms += 500 {
			tracks[i] = append(tracks[i], trackPoint{tMs: ms, u: 0.2 + 0.03*float64(i), v: 0.5})
		}
	}
	analysis.KillFeed = nil
	_, kills, _, _ = fuseSideHUDEvents(analysis, rounds, players, tracks, sideHUDTestMapAsset(), 0, nil, nil)
	if len(kills) != 0 {
		t.Fatalf("got %d kills for an uncorroborated 4-card fade, want 0: %+v", len(kills), kills)
	}
}

// TestFuseSideHUDEventsRestoresRevivedTrack pins the revive contract: a team
// with a revive agent (Sage, or Phoenix's run-it-back) keeps the player's
// post-revive track at the observed revive health, while a team with no revive
// agent stays latched dead and never fabricates a 50 HP resurrection.
func TestFuseSideHUDEventsRestoresRevivedTrack(t *testing.T) {
	fullHP := [replay.RosterSize]int{}
	for i := range fullHP {
		fullHP[i] = replay.DefaultReviveHp
	}
	deadFirst := fullHP
	deadFirst[0] = 0
	revivedTrack := func(t *testing.T, agents [replay.RosterSize]string) (int, int) {
		t.Helper()
		players := makeTenPlayers()
		for i := 0; i < replay.RosterSize; i++ {
			players[i].AgentName = agents[i]
			players[i].DeveloperName = agents[i]
		}
		tracks := make([][]trackPoint, replay.RosterSize)
		for i := 0; i < replay.RosterSize; i++ {
			for ms := int64(0); ms <= 20000; ms += 500 {
				tracks[i] = append(tracks[i], trackPoint{tMs: ms, u: 0.2 + 0.03*float64(i), v: 0.5})
			}
		}
		sideHUD := []vodanalyze.SideHUDFrame{
			{TMs: 1000, Visible: true, HP: fullHP},
			{TMs: 1500, Visible: true, HP: fullHP},
			{TMs: 2000, Visible: true, HP: deadFirst},
			{TMs: 2500, Visible: true, HP: deadFirst},
			{TMs: 3000, Visible: true, HP: deadFirst},
			{TMs: 9000, Visible: true, HP: fullHP},
			{TMs: 9500, Visible: true, HP: fullHP},
			{TMs: 10000, Visible: true, HP: fullHP},
			{TMs: 10500, Visible: true, HP: fullHP},
		}
		analysis := &vodanalyze.Analysis{SideHUD: sideHUD, SideHUDAgents: agents}
		rounds := []replay.Round{{Index: 0, RoundNumber: 1, ResetMs: 0, EndMs: 20000, AttackerStartTeam: "attacker"}}
		hp, _, _, _ := fuseSideHUDEvents(analysis, rounds, players, tracks, sideHUDTestMapAsset(), 0, nil, nil)
		revived := false
		reviveHp := 0
		for _, snap := range hp {
			if snap.Slot == 0 && snap.Alive && snap.T > 8000 {
				revived = true
				reviveHp = snap.Hp
			}
		}
		if revived {
			tot := 0
			for _, pt := range tracks[0] {
				if pt.tMs > 11500 {
					tot++
				}
			}
			return tot, reviveHp
		}
		return -1, 0
	}

	withSage := [replay.RosterSize]string{"sova", "chamber", "omen", "sage", "neon", "chamber", "sage", "omen", "fade", "neon"}
	if points, hp := revivedTrack(t, withSage); points < 10 || hp != replay.DefaultReviveHp {
		t.Errorf("Sage revive kept %d points at %d HP, want the post-revive track at %d HP",
			points, hp, replay.DefaultReviveHp)
	}
	withPhoenix := [replay.RosterSize]string{"phoenix", "chamber", "omen", "jett", "neon", "chamber", "jett", "omen", "fade", "neon"}
	if points, hp := revivedTrack(t, withPhoenix); points < 10 || hp != replay.DefaultReviveHp {
		t.Errorf("Phoenix run-it-back kept %d points at %d HP, want the post-ult track at %d HP",
			points, hp, replay.DefaultReviveHp)
	}
	noRevive := [replay.RosterSize]string{"sova", "chamber", "omen", "jett", "neon", "chamber", "jett", "omen", "fade", "neon"}
	if points, hp := revivedTrack(t, noRevive); points != -1 || hp != 0 {
		t.Errorf("non-revive team emitted a %d HP alive snapshot or kept %d post-death points, want a dead latch",
			hp, points)
	}
}

// TestReviveHpUsesObservedOrDefault pins the revive snapshot health: the HUD
// value when it was observed, replay.DefaultReviveHp otherwise.
func TestReviveHpUsesObservedOrDefault(t *testing.T) {
	fullHP := [replay.RosterSize]int{}
	for i := range fullHP {
		fullHP[i] = replay.DefaultReviveHp
	}
	wounded := fullHP
	wounded[0] = 87
	frames := []vodanalyze.SideHUDFrame{
		{TMs: 1000, Visible: true, HP: wounded},
		{TMs: 1500, Visible: false, HP: fullHP},
	}
	for _, tc := range []struct {
		name string
		tMs  int64
		card int
		want int
	}{
		{name: "observed health", tMs: 1000, card: 0, want: 87},
		{name: "hidden HUD frame", tMs: 1500, card: 0, want: replay.DefaultReviveHp},
		{name: "missing frame", tMs: 5000, card: 0, want: replay.DefaultReviveHp},
		{name: "unmapped card", tMs: 1000, card: -1, want: replay.DefaultReviveHp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := reviveHpAt(frames, tc.tMs, tc.card); got != tc.want {
				t.Errorf("reviveHpAt(%d, %d) = %d, want %d", tc.tMs, tc.card, got, tc.want)
			}
		})
	}
}

func sideHUDTestTracks(endMs int64) [][]trackPoint {
	tracks := make([][]trackPoint, replay.RosterSize)
	for i := range tracks {
		for ms := int64(0); ms <= endMs; ms += 500 {
			tracks[i] = append(tracks[i], trackPoint{tMs: ms, u: 0.2 + 0.03*float64(i), v: 0.5})
		}
	}
	return tracks
}

func fusePlantedRound(t *testing.T, plantStartMs, elapsedMs int64, winner string) (replay.Round, replay.SpikePlantedEvent) {
	t.Helper()
	players := makeTenPlayers()
	roundEndMs := plantStartMs + 500 + elapsedMs
	tracks := sideHUDTestTracks(roundEndMs)
	fullHP := [replay.RosterSize]int{}
	for i := range fullHP {
		fullHP[i] = replay.DefaultReviveHp
	}
	sideHUD := make([]vodanalyze.SideHUDFrame, 0, roundEndMs/500+1)
	for ms := int64(0); ms <= roundEndMs; ms += 500 {
		sideHUD = append(sideHUD, vodanalyze.SideHUDFrame{
			TMs:          ms,
			Visible:      true,
			SpikePlanted: ms >= plantStartMs,
			HP:           fullHP,
		})
	}
	analysis := &vodanalyze.Analysis{
		SideHUD:       sideHUD,
		SideHUDAgents: [replay.RosterSize]string{"sova", "chamber", "omen", "sage", "neon", "chamber", "sage", "omen", "fade", "neon"},
	}
	win := winner
	bundleRounds := []replay.Round{{
		Index: 0, RoundNumber: 0, ResetMs: 0, EndMs: roundEndMs,
		AttackerStartTeam: "attacker", WinningSide: &win,
	}}
	_, _, planted, _ := fuseSideHUDEvents(analysis, bundleRounds, players, tracks, sideHUDTestMapAsset(), 0, nil, nil)
	if len(planted) != 1 {
		t.Fatalf("got %d planted events, want 1", len(planted))
	}
	return bundleRounds[0], planted[0]
}

// TestSpikeOutcomeMatchesVALORANTRules pins the post-plant clock: a defender win
// before the 7 s defuse completes is an elimination, not a defuse; a defender
// win after it is a defuse; and the spike explodes when the 45 s fuse runs out.
func TestSpikeOutcomeMatchesVALORANTRules(t *testing.T) {
	cases := []struct {
		name        string
		elapsedMs   int64
		winner      string
		wantDefuse  bool
		wantExplode bool
	}{
		{name: "five second elimination is not a defuse", elapsedMs: 5_000, winner: "defender"},
		{name: "defender win at the minimum defuse time", elapsedMs: replay.DefaultDefuseMs, winner: "defender", wantDefuse: true},
		{name: "defender win after the minimum defuse time", elapsedMs: 8_000, winner: "defender", wantDefuse: true},
		{name: "post-plant elimination win is not an explosion", elapsedMs: 10_000, winner: "attacker"},
		{name: "attacker win one second before the fuse is not an explosion", elapsedMs: 44_000, winner: "attacker"},
		{name: "attacker win at the fuse is an explosion", elapsedMs: replay.DefaultSpikeMs, winner: "attacker", wantExplode: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			round, event := fusePlantedRound(t, 1_000, tc.elapsedMs, tc.winner)
			if event.T != 1_500 {
				t.Fatalf("plant time = %d, want the second planted frame 1500", event.T)
			}
			if got, want := event.DefuseMs != nil, tc.wantDefuse; got != want {
				t.Fatalf("defuse recorded = %v, want %v (elapsed %d ms, winner %s)",
					got, want, tc.elapsedMs, tc.winner)
			}
			if got, want := event.ExplodeMs != nil, tc.wantExplode; got != want {
				t.Fatalf("explosion recorded = %v, want %v (elapsed %d ms, winner %s)",
					got, want, tc.elapsedMs, tc.winner)
			}
			if tc.wantDefuse {
				if *event.DefuseMs != round.EndMs {
					t.Errorf("defuse time = %d, want the round end %d", *event.DefuseMs, round.EndMs)
				}
				if round.DefuseMs == nil || *round.DefuseMs != *event.DefuseMs {
					t.Errorf("round defuse = %v, want the planted event's %d", round.DefuseMs, *event.DefuseMs)
				}
			} else if round.DefuseMs != nil {
				t.Errorf("round defuse = %d, want none", *round.DefuseMs)
			}
			if tc.wantExplode {
				if *event.ExplodeMs != round.EndMs {
					t.Errorf("explode time = %d, want the round end %d", *event.ExplodeMs, round.EndMs)
				}
				if round.ExplodeMs == nil || *round.ExplodeMs != *event.ExplodeMs {
					t.Errorf("round explode = %v, want the planted event's %d", round.ExplodeMs, *event.ExplodeMs)
				}
			} else if round.ExplodeMs != nil {
				t.Errorf("round explode = %d, want none", *round.ExplodeMs)
			}
		})
	}
}

// TestSpikeOutcomeUsesObservedDefuseDisappearance pins the second defuse signal:
// the planted indicator clearing before the fuse is a defuse even when the round
// boundary alone would be too late to be consistent with a defuse.
func TestSpikeOutcomeUsesObservedDefuseDisappearance(t *testing.T) {
	frames := make([]vodanalyze.SideHUDFrame, 0, 121)
	for ms := int64(0); ms <= 60_000; ms += 500 {
		frames = append(frames, vodanalyze.SideHUDFrame{
			TMs: ms, Visible: true, SpikePlanted: ms < 30_000,
		})
	}
	winner := "defender"
	round := replay.Round{ResetMs: 0, EndMs: 60_000, WinningSide: &winner}
	out := spikeOutcome(round, frames, true, 1_500, 2)
	if out.defuseMs == nil || *out.defuseMs != 30_000 {
		t.Fatalf("defuse = %v, want the indicator's clearing time 30000", out.defuseMs)
	}
	if out.explodeMs != nil {
		t.Errorf("explode = %d, want none for a defused spike", *out.explodeMs)
	}
}
