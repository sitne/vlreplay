package vodreplay

import (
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
	_, kills, _, _ := fuseSideHUDEvents(analysis, rounds, players, tracks, sideHUDTestMapAsset())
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
	_, kills, planted, deathByRound := fuseSideHUDEvents(analysis, rounds, players, tracks, sideHUDTestMapAsset())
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

// TestSmokeRadiusUsesAbilityCatalog pins the smoke radius source: the
// controller's abilities.json radius, not a local constant.
func TestSmokeRadiusUsesAbilityCatalog(t *testing.T) {
	if got, want := smokeRadiusForTeam(makeTenPlayers(), "defender"), 400.0; got != want {
		t.Errorf("defender (omen) smoke radius = %v, want the catalog omen radius %v", got, want)
	}
	players := makeTenPlayers()
	players[2].AgentName, players[2].DeveloperName = "Brimstone", "brimstone"
	if got, want := smokeRadiusForTeam(players, "defender"), 450.0; got != want {
		t.Errorf("brimstone team smoke radius = %v, want the catalog brimstone radius %v", got, want)
	}
	if got, want := smokeRadiusForTeam(nil, "attacker"), replay.SmokeRadiusCmForAgent(""); got != want {
		t.Errorf("smokeless team radius = %v, want the catalog fallback %v", got, want)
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
	hp, _, _, _ := fuseSideHUDEvents(analysis, rounds, players, tracks, sideHUDTestMapAsset())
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
	_, kills, _, _ := fuseSideHUDEvents(analysis, rounds, players, tracks, sideHUDTestMapAsset())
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
	_, kills, _, _ = fuseSideHUDEvents(analysis, rounds, players, tracks, sideHUDTestMapAsset())
	if len(kills) != 0 {
		t.Fatalf("got %d kills for an uncorroborated 4-card fade, want 0: %+v", len(kills), kills)
	}
}

// TestFuseSideHUDEventsRestoresRevivedTrack pins S8: a Sage team's revived
// player keeps their post-revive track, while a team without Sage or Clove
// stays latched dead.
func TestFuseSideHUDEventsRestoresRevivedTrack(t *testing.T) {
	revivedTrack := func(t *testing.T, agents [10]string) int {
		t.Helper()
		players := makeTenPlayers()
		for i := 0; i < 10; i++ {
			players[i].AgentName = agents[i]
			players[i].DeveloperName = agents[i]
		}
		tracks := make([][]trackPoint, 10)
		for i := 0; i < 10; i++ {
			for ms := int64(0); ms <= 20000; ms += 500 {
				tracks[i] = append(tracks[i], trackPoint{tMs: ms, u: 0.2 + 0.03*float64(i), v: 0.5})
			}
		}
		sideHUD := []vodanalyze.SideHUDFrame{
			{TMs: 1000, Visible: true, HP: [10]int{100, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
			{TMs: 1500, Visible: true, HP: [10]int{100, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
			{TMs: 2000, Visible: true, HP: [10]int{0, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
			{TMs: 2500, Visible: true, HP: [10]int{0, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
			{TMs: 3000, Visible: true, HP: [10]int{0, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
			{TMs: 9000, Visible: true, HP: [10]int{100, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
			{TMs: 9500, Visible: true, HP: [10]int{100, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
			{TMs: 10000, Visible: true, HP: [10]int{100, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
			{TMs: 10500, Visible: true, HP: [10]int{100, 100, 100, 100, 100, 100, 100, 100, 100, 100}},
		}
		analysis := &vodanalyze.Analysis{SideHUD: sideHUD, SideHUDAgents: agents}
		rounds := []replay.Round{{Index: 0, RoundNumber: 1, ResetMs: 0, EndMs: 20000, AttackerStartTeam: "attacker"}}
		hp, _, _, _ := fuseSideHUDEvents(analysis, rounds, players, tracks, sideHUDTestMapAsset())
		revived := false
		for _, snap := range hp {
			if snap.Slot == 0 && snap.Alive && snap.T > 8000 {
				revived = true
			}
		}
		if revived {
			tot := 0
			for _, pt := range tracks[0] {
				if pt.tMs > 11500 {
					tot++
				}
			}
			return tot
		}
		return -1
	}

	withSage := [10]string{"sova", "chamber", "omen", "sage", "neon", "chamber", "sage", "omen", "fade", "neon"}
	if got := revivedTrack(t, withSage); got < 10 {
		t.Errorf("revived track kept %d points after the revive, want the post-revive track", got)
	}
	noRevive := [10]string{"sova", "chamber", "omen", "jett", "neon", "chamber", "jett", "omen", "fade", "neon"}
	if got := revivedTrack(t, noRevive); got != -1 {
		t.Errorf("non-revive team emitted an alive snapshot or kept %d post-death points, want a dead latch", got)
	}
}
