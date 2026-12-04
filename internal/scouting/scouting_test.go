package scouting

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/replay"
)

func ptrInt(v int) *int       { return &v }
func ptrStr(v string) *string { return &v }
func ptrI64(v int64) *int64   { return &v }

// testBundle is a hand-built 2-round bundle with four players, one roster
// starting on attack and one on defence, plus abilities, pickups and buys that
// exercise the analysis rules.
func testBundle() *replay.Bundle {
	atk := "attacker"
	def := "defender"
	return &replay.Bundle{
		Version:  replay.BundleVersion,
		ReplayID: "rep-1",
		MapURL:   "/Game/Maps/Jam/Jam",
		Players: []replay.Player{
			{Slot: 0, Subject: "p0", AgentName: "Fade", StartTeam: "attacker"},
			{Slot: 1, Subject: "p1", AgentName: "Omen", StartTeam: "attacker"},
			{Slot: 2, Subject: "p2", AgentName: "Viper", StartTeam: "defender"},
			{Slot: 3, Subject: "p3", AgentName: "Cypher", StartTeam: "defender"},
		},
		Rounds: []replay.Round{
			{Index: 0, RoundNumber: 0, ResetMs: 0, StartMs: 0, BuyEndMs: 1000, EndMs: 20000, AttackerStartTeam: "attacker", WinningSide: &atk, ScoreDefenderStart: 0, ScoreAttackerStart: 1},
			{Index: 1, RoundNumber: 1, ResetMs: 20000, StartMs: 20000, BuyEndMs: 21000, EndMs: 40000, AttackerStartTeam: "attacker", WinningSide: &def, ScoreDefenderStart: 1, ScoreAttackerStart: 1},
		},
		WeaponTimeline: []replay.WeaponChange{
			{T: 1500, Slot: 0, Weapon: "Operator"},  // round 0 buy-window buy
			{T: 5000, Slot: 1, Weapon: "Operator"},  // round 0 mid-round pickup
			{T: 20200, Slot: 2, Weapon: "Outlaw"},   // round 1 buy-window buy
			{T: 20300, Slot: 2, Weapon: "Outlaw"},   // duplicate same buy
			{T: 30000, Slot: 0, Weapon: "Operator"}, // round 1 mid-round pickup
		},
		Abilities: []replay.AbilityInstance{
			{ID: "a1", Name: "Haunt", Category: replay.CategoryRecon, Team: &atk, Slot: ptrInt(0), SpawnMs: 2500},
			{ID: "a2", Name: "Haunt", Category: replay.CategoryRecon, Team: &atk, Slot: ptrInt(0), SpawnMs: 22500},
			{ID: "orb1", Name: "Ult Orb", Category: replay.CategoryOrb, Slot: ptrInt(0), SpawnMs: 2600},
			{ID: "orb2", Name: "Ult Orb", Category: replay.CategoryOrb, Slot: ptrInt(0), SpawnMs: 22600},
			{ID: "pass1", Name: "Astra Star", Category: replay.CategoryStar, AbilitySlot: ptrStr("Passive"), Slot: ptrInt(2), SpawnMs: 2700},
			{ID: "pass2", Name: "Astra Star", Category: replay.CategoryStar, AbilitySlot: ptrStr("Passive"), Slot: ptrInt(2), SpawnMs: 22700},
			{ID: "d1", Name: "Toxic Screen", Category: replay.CategoryWall, Team: &def, Slot: ptrInt(2), SpawnMs: 2800},
			{ID: "d2", Name: "Toxic Screen", Category: replay.CategoryWall, Team: &def, Slot: ptrInt(2), SpawnMs: 22800},
			{ID: "u1", Name: "Mystery", Category: replay.CategoryOther, SpawnMs: 2900},
			{ID: "u2", Name: "Mystery", Category: replay.CategoryOther, SpawnMs: 22900},
		},
	}
}

func TestAnalyzeSeparatesRostersAndExcludesNonAgentPickups(t *testing.T) {
	an := Analyze(testBundle())
	if an.TotalRounds != 2 || an.MapCode != "Jam" {
		t.Fatalf("unexpected header: rounds=%d mapCode=%q", an.TotalRounds, an.MapCode)
	}
	if an.ScoreDef != 1 || an.ScoreAtk != 1 {
		t.Fatalf("score = DEF %d ATK %d, want 1-1", an.ScoreDef, an.ScoreAtk)
	}
	if len(an.Teams) != 2 {
		t.Fatalf("teams = %+v, want 2 start-team rosters", an.Teams)
	}
	for _, team := range an.Teams {
		switch team.StartTeam {
		case "attacker":
			if team.RoundsOnAttack != 2 || team.RoundsOnDefense != 0 {
				t.Errorf("attacker-start roster rounds: %+v", team)
			}
		case "defender":
			if team.RoundsOnAttack != 0 || team.RoundsOnDefense != 2 {
				t.Errorf("defender-start roster rounds: %+v", team)
			}
		default:
			t.Errorf("unexpected start team %q", team.StartTeam)
		}
	}

	if len(an.CoreRoutines) != 2 {
		t.Fatalf("core routines = %+v, want exactly Haunt (ATK) and Toxic Screen (DEF); Ult Orb/Passive must be excluded", an.CoreRoutines)
	}
	byName := make(map[string]OpeningRoutine, len(an.CoreRoutines))
	for _, r := range an.CoreRoutines {
		byName[r.AbilityName] = r
	}
	haunt, ok := byName["Haunt"]
	if !ok {
		t.Fatalf("missing Haunt routine: %+v", an.CoreRoutines)
	}
	if haunt.StartTeam != "attacker" || haunt.Side != "ATK" || haunt.AgentName != "Fade" || haunt.Count != 2 || haunt.SideRounds != 2 {
		t.Errorf("Haunt routine = %+v, want attacker/ATK/Fade 2 of 2", haunt)
	}
	if haunt.Rounds[0] != 1 || haunt.Rounds[1] != 2 {
		t.Errorf("Haunt rounds = %v, want [1 2]", haunt.Rounds)
	}
	if _, ok := byName["Ult Orb"]; ok {
		t.Errorf("Ult Orb must not be a core routine: %+v", an.CoreRoutines)
	}
	if _, ok := byName["Astra Star"]; ok {
		t.Errorf("passive ability must not be a core routine: %+v", an.CoreRoutines)
	}
	toxic, ok := byName["Toxic Screen"]
	if !ok {
		t.Fatalf("missing Toxic Screen routine: %+v", an.CoreRoutines)
	}
	if toxic.StartTeam != "defender" || toxic.Side != "DEF" || toxic.Count != 2 {
		t.Errorf("Toxic Screen routine = %+v, want defender/DEF 2 rounds", toxic)
	}

	if len(an.OpUsage) != 2 {
		t.Fatalf("op usage = %+v, want 2 buy-window purchases", an.OpUsage)
	}
	if an.OpUsage[0].RoundNumber != 1 || an.OpUsage[0].Slot != 0 || an.OpUsage[0].AgentName != "Fade" || an.OpUsage[0].Side != "ATK" {
		t.Errorf("first op = %+v", an.OpUsage[0])
	}
	if an.OpUsage[1].RoundNumber != 2 || an.OpUsage[1].Slot != 2 || an.OpUsage[1].AgentName != "Viper" || an.OpUsage[1].Side != "DEF" {
		t.Errorf("second op = %+v", an.OpUsage[1])
	}
	if len(an.OpRounds) != 2 || an.OpRounds[0] != 1 || an.OpRounds[1] != 2 {
		t.Errorf("op rounds = %v, want [1 2]", an.OpRounds)
	}
	facts := strings.Join(an.Facts, "\n")
	for _, want := range []string{
		"Total rounds: 2",
		"Rounds with a buy-window Operator/Outlaw purchase: 2 (2 player-round entries)",
		"Recurring opening routines: 2",
		"Agent abilities skipped because their roster/side could not be resolved",
	} {
		if !strings.Contains(facts, want) {
			t.Errorf("facts missing %q:\n%s", want, facts)
		}
	}
}

func TestAnalyzeRoutineThresholdScalesWithSideRounds(t *testing.T) {
	atk := "attacker"
	b := testBundle()
	// Three rounds on one side: 2/3 is below ceil(0.45*3)=2? 2 >= 2, so it is
	// kept; add a fourth round so 2/4 still passes but a 1/3 usage does not.
	b.Rounds = b.Rounds[:1]
	b.Abilities = b.Abilities[:1]
	if got := Analyze(b); len(got.CoreRoutines) != 0 {
		t.Fatalf("a single round must not produce a routine: %+v", got.CoreRoutines)
	}
	// Rebuild three rounds where Haunt appears twice and Omen's Paranoia once.
	b = testBundle()
	b.Rounds = []replay.Round{
		{Index: 0, RoundNumber: 0, ResetMs: 0, BuyEndMs: 1000, EndMs: 20000, AttackerStartTeam: "attacker"},
		{Index: 1, RoundNumber: 1, ResetMs: 20000, BuyEndMs: 21000, EndMs: 40000, AttackerStartTeam: "attacker"},
		{Index: 2, RoundNumber: 2, ResetMs: 40000, BuyEndMs: 41000, EndMs: 60000, AttackerStartTeam: "attacker"},
	}
	b.Abilities = []replay.AbilityInstance{
		{ID: "h1", Name: "Haunt", Category: replay.CategoryRecon, Team: &atk, Slot: ptrInt(0), SpawnMs: 2500},
		{ID: "h2", Name: "Haunt", Category: replay.CategoryRecon, Team: &atk, Slot: ptrInt(0), SpawnMs: 22500},
		{ID: "p1", Name: "Paranoia", Category: replay.CategoryFlash, Team: &atk, Slot: ptrInt(1), SpawnMs: 42500},
	}
	got := Analyze(b)
	if len(got.CoreRoutines) != 1 || got.CoreRoutines[0].AbilityName != "Haunt" {
		t.Fatalf("expected only Haunt (2/3) to pass the routine threshold, got %+v", got.CoreRoutines)
	}
	if got.CoreRoutines[0].SideRounds != 3 {
		t.Errorf("sideRounds = %d, want 3", got.CoreRoutines[0].SideRounds)
	}
}

func TestInspectScopesAbilitiesToRoundAndBoundsOutput(t *testing.T) {
	// Rounds deliberately overlap: without the round-index filter, a long
	// window for round 1 would include round 2's ability at 41000 ms.
	b := testBundle()
	b.Rounds = []replay.Round{
		{Index: 0, RoundNumber: 0, ResetMs: 0, BuyEndMs: 1000, EndMs: 50000, AttackerStartTeam: "attacker"},
		{Index: 1, RoundNumber: 1, ResetMs: 40000, BuyEndMs: 41000, EndMs: 80000, AttackerStartTeam: "attacker"},
	}
	b.Kills = []replay.KillEvent{
		{T: 2000, Round: 0, VictimSlot: 2},
		{T: 3000, Round: 0, VictimSlot: 3},
		{T: 41000, Round: 1, VictimSlot: 0},
	}
	atk := "attacker"
	b.Abilities = []replay.AbilityInstance{
		{ID: "a0", Name: "Haunt", Category: replay.CategoryRecon, Team: &atk, Slot: ptrInt(0), SpawnMs: 2000},
		{ID: "a1", Name: "Paranoia", Category: replay.CategoryFlash, Team: &atk, Slot: ptrInt(1), SpawnMs: 2500},
		{ID: "a2", Name: "Snake Bite", Category: replay.CategoryMolly, Team: &atk, Slot: ptrInt(2), SpawnMs: 41000},
	}

	res, err := InspectRoundWithOptions(b, 1, InspectOptions{FromSec: 0, ToSec: 45, Limit: 1, IncludeSampleFrame: true})
	if err != nil {
		t.Fatalf("InspectRoundWithOptions: %v", err)
	}
	if len(res.Kills) != 1 || !res.Truncated || res.OmittedKills != 1 {
		t.Fatalf("kills = %+v truncated=%v omitted=%d, want 1 shown / 1 omitted", res.Kills, res.Truncated, res.OmittedKills)
	}
	if len(res.Abilities) != 1 || res.Abilities[0].Name != "Haunt" {
		t.Fatalf("abilities = %+v, want the round-1 opening ability only", res.Abilities)
	}
	if res.OmittedAbilities != 1 {
		t.Errorf("omittedAbilities = %d, want 1", res.OmittedAbilities)
	}
	for _, ab := range res.Abilities {
		if ab.Name == "Snake Bite" {
			t.Errorf("next-round ability leaked into round 1: %+v", ab)
		}
	}
	if res.SampleFrame == nil {
		t.Fatal("expected a compact sample frame")
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, forbidden := range []string{`"recentShots"`, `"activeAbilities"`, `"roundDeaths"`} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("compact inspect output still contains %s: %s", forbidden, raw)
		}
	}
	if !strings.Contains(string(raw), `"roundPhase"`) {
		t.Errorf("sample frame missing roundPhase: %s", raw)
	}

	if _, err := InspectRoundWithOptions(b, 1, InspectOptions{FromSec: 0, ToSec: 400}); err == nil {
		t.Fatal("expected a window-limit error")
	}
	if _, err := InspectRound(b, 0, 0, 10); err == nil {
		t.Fatal("expected an out-of-range round error")
	}
}

func TestInspectEmptySlicesMarshalAsArrays(t *testing.T) {
	b := &replay.Bundle{
		Version:  replay.BundleVersion,
		ReplayID: "empty",
		Players: []replay.Player{
			{Slot: 0, AgentName: "Fade", StartTeam: "attacker"},
			{Slot: 1, AgentName: "Viper", StartTeam: "defender"},
		},
		Rounds: []replay.Round{
			{Index: 0, RoundNumber: 0, ResetMs: 0, BuyEndMs: 1000, EndMs: 20000, AttackerStartTeam: "attacker"},
		},
	}
	res, err := InspectRoundWithOptions(b, 1, InspectOptions{FromSec: 0, ToSec: 5, IncludeSampleFrame: false})
	if err != nil {
		t.Fatalf("InspectRoundWithOptions: %v", err)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"kills":[]`) || !strings.Contains(string(raw), `"abilities":[]`) {
		t.Fatalf("empty slices must marshal as [] not null: %s", raw)
	}
	if strings.Contains(string(raw), `"sampleFrame"`) {
		t.Fatalf("sampleFrame must be omitted when not requested: %s", raw)
	}
}
