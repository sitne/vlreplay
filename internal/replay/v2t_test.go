package replay

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/library"
)

// ptr returns a pointer to v, for the nullable bundle fields.
func ptr[T any](v T) *T { return &v }

// v2tMatchesDir returns the sibling v2t workspace's library matches directory,
// skipping the test where it is not checked out.
func v2tMatchesDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "v2t", "outputs", "library", "matches")
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Skipf("no v2t match library at %s", dir)
	}
	return dir
}

// realV2TMatch loads one real v2t match by name (preferring 94dbf607c284.json,
// the four-round Lotus match the batch tests use) and returns it with the
// assets metadata the app resolves maps and agents with.
func realV2TMatch(t *testing.T) (bundle *Bundle, meta *assets.Metadata, name string) {
	t.Helper()
	dir := v2tMatchesDir(t)
	preferred := filepath.Join(dir, "94dbf607c284.json")
	path := preferred
	if _, err := os.Stat(path); err != nil {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		path = ""
		for _, ent := range entries {
			match := ent.Name()
			if !strings.HasSuffix(match, ".json") ||
				strings.HasSuffix(match, "_analytics.json") ||
				strings.HasSuffix(match, "_timing.json") {
				continue
			}
			path = filepath.Join(dir, match)
			break
		}
		if path == "" {
			t.Skipf("no v2t match JSON under %s", dir)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	store := assets.NewStore(config.Resolve(t.TempDir()))
	meta, err = store.GetMetadata()
	if err != nil {
		t.Fatalf("assets metadata: %v", err)
	}
	bundle, err = LoadV2T(raw, library.SourceV2T, meta)
	if err != nil {
		t.Fatalf("LoadV2T(%s): %v", path, err)
	}
	return bundle, meta, filepath.Base(path)
}

// TestLoadV2T loads a real v2t VOD replay and checks the adapted bundle and the
// frame state it produces.
func TestLoadV2T(t *testing.T) {
	bundle, meta, name := realV2TMatch(t)
	t.Logf("loaded %s: map=%s rounds=%d durationMs=%d players=%d kills=%d hp=%d abilities=%d",
		name, bundle.MapURL, len(bundle.Rounds), bundle.DurationMs,
		len(bundle.Players), len(bundle.Kills), len(bundle.HpTimeline), len(bundle.Abilities))

	if len(bundle.Players) != 10 {
		t.Fatalf("players = %d, want 10", len(bundle.Players))
	}
	if len(bundle.Rounds) == 0 {
		t.Fatal("rounds = 0, want at least one")
	}
	if bundle.Branch != "v2t" {
		t.Errorf("branch = %q, want v2t", bundle.Branch)
	}
	if bundle.MapURL == "" {
		t.Error("mapUrl is empty")
	}
	if bundle.DurationMs <= 0 {
		t.Errorf("durationMs = %d, want > 0", bundle.DurationMs)
	}
	// The real map metadata should resolve "lotus"/"summit" to the level URL
	// the renderer needs.
	if len(meta.MapsByUrl) > 0 {
		found := false
		for _, m := range meta.MapsByUrl {
			if m.MapURL == bundle.MapURL {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("mapUrl %q is not one of the asset maps", bundle.MapURL)
		}
	}

	// Slots are unique and 5+5 across the two start teams.
	slots := make(map[int]bool, len(bundle.Players))
	startTeams := map[string]int{}
	for _, player := range bundle.Players {
		if slots[player.Slot] {
			t.Errorf("duplicate slot %d", player.Slot)
		}
		slots[player.Slot] = true
		startTeams[player.StartTeam]++
		if player.Subject == "" || player.AgentName == "" {
			t.Errorf("slot %d: subject %q agentName %q", player.Slot, player.Subject, player.AgentName)
		}
	}
	if startTeams["attacker"] != 5 || startTeams["defender"] != 5 {
		t.Errorf("start team split = %v, want 5 attacker and 5 defender", startTeams)
	}

	// The cumulative score never goes backwards across the replay.
	lastTotal := -1
	for i := range bundle.Rounds {
		round := &bundle.Rounds[i]
		if round.EndMs <= round.ResetMs {
			t.Errorf("round %d: endMs %d <= resetMs %d", i, round.EndMs, round.ResetMs)
		}
		if i > 0 && round.ResetMs != bundle.Rounds[i-1].EndMs {
			t.Errorf("round %d: resetMs %d does not follow the previous endMs %d",
				i, round.ResetMs, bundle.Rounds[i-1].EndMs)
		}
		total := round.ScoreDefenderStart + round.ScoreAttackerStart
		if total < lastTotal {
			t.Errorf("round %d: score total %d went backwards from %d", i, total, lastTotal)
		}
		lastTotal = total
	}

	// Poses at several moments: ten entries, at least one live, yaw normalized.
	for _, roundIndex := range []int{0, len(bundle.Rounds) / 2, len(bundle.Rounds) - 1} {
		round := bundle.Rounds[roundIndex]
		for _, fraction := range []float64{0.25, 0.5, 0.75} {
			tMs := round.ResetMs + int64(float64(round.EndMs-round.ResetMs)*fraction)
			poses := bundle.PoseAtMs(roundIndex, tMs)
			if len(poses) != 10 {
				t.Fatalf("round %d at %d ms: %d poses, want 10", roundIndex, tMs, len(poses))
			}
			valid := 0
			for slot, pose := range poses {
				if !pose.Valid {
					continue
				}
				valid++
				if pose.Yaw < 0 || pose.Yaw >= 360 {
					t.Errorf("round %d slot %d: yaw = %v, want [0, 360)", roundIndex, slot, pose.Yaw)
				}
				if pose.X == 0 && pose.Y == 0 {
					t.Errorf("round %d slot %d: valid pose at the world origin", roundIndex, slot)
				}
			}
			if valid == 0 {
				t.Errorf("round %d at %d ms: no valid poses", roundIndex, tMs)
			}
			// The full frame state at the same moment: players and sane hp.
			frame := bundle.FrameStateAt(tMs)
			if frame == nil {
				t.Fatalf("round %d at %d ms: nil frame state", roundIndex, tMs)
			}
			if len(frame.Players) != 10 {
				t.Errorf("frame players = %d, want 10", len(frame.Players))
			}
			for _, player := range frame.Players {
				if player.Hp < 0 || player.Hp > 100 {
					t.Errorf("round %d at %d ms: slot %d hp = %d, want 0..100",
						roundIndex, tMs, player.Player.Slot, player.Hp)
				}
				if player.Shield < 0 || player.Overheal < 0 {
					t.Errorf("round %d at %d ms: slot %d shield/overheal negative", roundIndex, tMs, player.Player.Slot)
				}
			}
			if frame.ClockText == "" || frame.RoundPhase == "" {
				t.Errorf("round %d at %d ms: empty phase/clock", roundIndex, tMs)
			}
		}
	}

	// The spike goes from carried/dropped to planted in a round that has a
	// plant, and the whole replay never reports a plant before its plant time.
	if planted := plantedRound(t, bundle); planted >= 0 {
		round := bundle.Rounds[planted]
		before := bundle.FrameStateAt(*round.PlantMs - 1)
		if before.Spike.Status == SpikeStatusPlanted {
			t.Errorf("round %d: spike already planted before plantMs", planted)
		}
		at := bundle.FrameStateAt(*round.PlantMs)
		if at.Spike.Status != SpikeStatusPlanted {
			t.Errorf("round %d at plantMs: spike status = %q, want planted", planted, at.Spike.Status)
		}
		if at.Spike.Pos == nil {
			t.Errorf("round %d at plantMs: planted spike has no position", planted)
		}
		if at.Spike.PlantMs == nil || *at.Spike.PlantMs != *round.PlantMs {
			t.Errorf("round %d: frame plantMs = %v, want %d", planted, at.Spike.PlantMs, *round.PlantMs)
		}
		if at.Spike.TimeRemainingSec == nil || *at.Spike.TimeRemainingSec <= 0 {
			t.Errorf("round %d: planted spike has no countdown", planted)
		}
	}
}

// plantedRound returns the first round index with a plant, or -1.
func plantedRound(t *testing.T, bundle *Bundle) int {
	t.Helper()
	for i := range bundle.Rounds {
		if bundle.Rounds[i].PlantMs != nil {
			return i
		}
	}
	return -1
}

// mockAssets is the asset metadata from v2tAdapter.test.ts: one map with A/B
// site callouts and agents reachable by uuid, developer name and spelling.
func mockAssets() *assets.Metadata {
	return &assets.Metadata{
		MapsByUrl: map[string]assets.MapAsset{
			"/Game/Maps/Jam/Jam": {
				UUID:         "lotus-uuid",
				DisplayName:  "Lotus",
				MapURL:       "/Game/Maps/Jam/Jam",
				XMultiplier:  0.000072,
				YMultiplier:  -0.000072,
				XScalarToAdd: 0.454789,
				YScalarToAdd: 0.966778,
				Callouts: []assets.MapCallout{
					{RegionName: "Site", SuperRegionName: "A", X: 7500, Y: 5700, Z: 300},
					{RegionName: "Site", SuperRegionName: "B", X: 6500, Y: 700, Z: 10},
				},
			},
		},
		AgentsByUuid: map[string]assets.AgentAsset{
			"omen-uuid": {
				UUID: "omen-uuid", DisplayName: "Omen", DeveloperName: "Wraith", Role: "Controller",
				Abilities: map[string]assets.AbilityAsset{
					"Ability2": {Slot: "Ability2", DisplayName: "Dark Cover", IconPath: ptr("/assets/v2t/abilities/omen/ability2.webp")},
				},
			},
			"sova-uuid": {
				UUID: "sova-uuid", DisplayName: "Sova", DeveloperName: "Hunter", Role: "Initiator",
				Abilities: map[string]assets.AbilityAsset{
					"Signature": {Slot: "Signature", DisplayName: "Recon Bolt", IconPath: ptr("/assets/v2t/abilities/sova/recon.webp")},
				},
			},
			"kay-uuid": {UUID: "kay-uuid", DisplayName: "KAY/O", DeveloperName: "Grenadier"},
		},
		AgentsByDev: map[string]assets.AgentAsset{
			"harbor": {UUID: "harbor-uuid", DisplayName: "Harbor", DeveloperName: "Mage"},
		},
		WeaponsByName: map[string]assets.WeaponAsset{},
	}
}

// v2tSampleDocJSON is the sampleDoc from v2tAdapter.test.ts: four rounds with a
// side switch, plants/defuses/explodes, every utility category and a roster
// that is not a clean 5+5 split.
const v2tSampleDocJSON = `{
  "replayData": {
    "map": "lotus",
    "agents": {"101": "omen", "202": "harbor", "303": "Wraith", "404": "kayo", "505": "unknown-hero"},
    "roster": {
      "101": {"name": "stax", "team": "B"},
      "202": {"name": "Karon", "team": "A"},
      "303": {"name": "t3xture", "team": "B"},
      "404": {"name": "Meteor", "team": "A"},
      "505": {"name": "Bench", "team": "C"}
    },
    "rounds": [
      {
        "roundNum": 1, "winner": "B", "winType": "opponentEliminated",
        "attackerTeam": "A", "durationMs": 90000, "freezetimeEndT": 30000,
        "events": [
          {"t": 31000, "type": "snapshot", "actorId": "101", "pos": {"x": 7200, "y": 5000}},
          {"t": 30000, "type": "snapshot", "actorId": "101", "pos": {"x": 7000, "y": 5000}, "viewVector": {"x": 1, "y": 0}},
          {"t": 30000, "type": "snapshot", "actorId": "202", "pos": {"x": 3000, "y": 4000}, "viewVector": {"x": -1, "y": 0}},
          {"t": 55000, "type": "plant", "actorId": "202", "pos": {"x": 7450, "y": 5650}},
          {"t": 62000, "type": "kill", "actorId": "101", "targetId": "202", "weapon": "vandal", "headshot": true, "wallbang": false, "targetPos": {"x": 7450, "y": 5650}}
        ],
        "playerStates": {
          "101": [{"t": 30000, "alive": true, "health": 100, "armor": 50, "weapon": "vandal", "money": 3900, "abilities": [{"id": "dark-cover", "charges": 2}]}],
          "202": [{"t": 30000, "alive": false, "health": 80, "armor": 25, "weapon": "ghost", "loadoutValue": 1800}]
        },
        "utilityVisuals": [
          {"tStart": 38000, "tEnd": 53000, "actorId": "101", "team": "B", "ability": "dark-cover", "shape": "circle", "pos": {"x": 6400, "y": 4000}, "radius": 410},
          {"tStart": 38000, "tEnd": null, "actorId": "202", "ability": "high-tide", "shape": "circle", "pos": {"x": 5000, "y": 3000}},
          {"tStart": 38000, "tEnd": null, "actorId": "202", "ability": "high-tide", "shape": "line", "pos": {"x": 5000, "y": 3000}, "endPos": {"x": 5500, "y": 3500}},
          {"tStart": 38000, "tEnd": 38100, "ability": "alarmbot", "shape": "circle", "pos": {"x": 4000, "y": 2000}},
          {"tStart": 38000, "tEnd": null, "actorId": "303", "ability": "recon-bolt", "shape": "circle", "pos": {"x": 4200, "y": 2200}},
          {"tStart": 38000, "tEnd": null, "actorId": "404", "ability": "flashpoint", "shape": "circle", "pos": {"x": 4300, "y": 2300}},
          {"tStart": 38000, "tEnd": null, "actorId": "101", "ability": "snake-bite", "shape": "circle", "pos": {"x": 4400, "y": 2400}},
          {"tStart": 38000, "tEnd": null, "actorId": "202", "ability": "snake-bite", "shape": "circle", "pos": {"x": 4500, "y": 2500}},
          {"tStart": 38000, "tEnd": null, "ability": "mystery-skill", "shape": "circle", "pos": {"x": 4600, "y": 2600}},
          {"tStart": 38000, "tEnd": null, "team": "A", "ability": "sky-smoke", "shape": "circle", "pos": {"x": 4700, "y": 2700}},
          {"tStart": 38000, "tEnd": null, "ability": "smoke", "shape": "circle", "pos": {"x": 4800, "y": 2800}}
        ],
        "utilityTrajectories": [
          {"actorId": "101", "ability": "frag_ment", "points": [
            {"t": 38500, "pos": {"x": 6000, "y": 4000}, "facing": {"x": 1, "y": 0}},
            {"t": 39200, "pos": {"x": 6400, "y": 4200}}
          ]},
          {"team": "B", "ability": "shock-bolt", "points": [
            {"t": 38500, "pos": {"x": 5000, "y": 3000}},
            {"t": 39000, "pos": {"x": 5100, "y": 3100}}
          ]},
          {"actorId": "101", "ability": "ignored", "points": [{"t": 39000, "pos": {"x": 0, "y": 0}}]}
        ]
      },
      {
        "roundNum": 2, "winner": "B", "winType": "bombDefused",
        "attackerTeam": "B", "durationMs": 60000, "freezetimeEndT": 15000,
        "events": [
          {"t": 25000, "type": "plant", "actorId": "101", "site": "B", "pos": {"x": 6500, "y": 700}},
          {"t": 50000, "type": "defuse", "actorId": "202"}
        ]
      },
      {
        "roundNum": 3, "winner": "B", "winType": "bombDetonated",
        "attackerTeam": "B", "durationMs": 60000, "freezetimeEndT": 15000,
        "events": [{"t": 55000, "type": "explode"}]
      },
      {
        "roundNum": 4, "winner": "A", "winType": "timeExpired",
        "attackerTeam": "B", "durationMs": 50000, "freezetimeEndT": 15000,
        "events": []
      }
    ]
  }
}`

// TestLoadV2TSyntheticDocument ports the assertions of v2tAdapter.test.ts: side
// switches, roster/slot order, agent resolution, plant sites, win types,
// utility classification and the score-at-time contract.
func TestLoadV2TSyntheticDocument(t *testing.T) {
	bundle, err := LoadV2TReplay("match_01", []byte(v2tSampleDocJSON), library.SourceV2T, mockAssets())
	if err != nil {
		t.Fatalf("LoadV2TReplay: %v", err)
	}

	if bundle.MapURL != "/Game/Maps/Jam/Jam" {
		t.Errorf("mapUrl = %q, want /Game/Maps/Jam/Jam", bundle.MapURL)
	}
	if len(bundle.Players) != 5 {
		t.Fatalf("players = %d, want 5", len(bundle.Players))
	}
	if got := bundle.DefaultCustomNames["v2t_101"]; got != "stax" {
		t.Errorf("default name for v2t_101 = %q, want stax", got)
	}
	wantAgents := map[string]string{
		"v2t_101": "Omen",
		"v2t_202": "Harbor",
		"v2t_303": "Omen",         // developerName "Wraith"
		"v2t_404": "KAY/O",        // compact alphanumeric match
		"v2t_505": "Unknown Hero", // fallback title case
	}
	for _, player := range bundle.Players {
		if want := wantAgents[player.Subject]; player.AgentName != want {
			t.Errorf("%s: agentName = %q, want %q", player.Subject, player.AgentName, want)
		}
	}
	// Round 1 slot order is the 5+5 split first (defenders then attackers), then
	// the overflow player: stax(B), t3xture(B), Karon(A), Meteor(A), Bench(C).
	wantSubjects := []string{"v2t_101", "v2t_303", "v2t_202", "v2t_404", "v2t_505"}
	for i, player := range bundle.Players {
		if player.Subject != wantSubjects[i] || player.Slot != i {
			t.Errorf("player %d = %s slot %d, want %s slot %d",
				i, player.Subject, player.Slot, wantSubjects[i], i)
		}
	}

	if len(bundle.Rounds) != 4 {
		t.Fatalf("rounds = %d, want 4", len(bundle.Rounds))
	}
	round0, round1, round2, round3 := bundle.Rounds[0], bundle.Rounds[1], bundle.Rounds[2], bundle.Rounds[3]
	if round0.BuyEndMs != 30000 {
		t.Errorf("round 1 buyEndMs = %d, want 30000", round0.BuyEndMs)
	}
	if round0.PlantMs == nil || *round0.PlantMs != 55000 {
		t.Errorf("round 1 plantMs = %v, want 55000", round0.PlantMs)
	}
	if round0.PlantSite == nil || *round0.PlantSite != "A" {
		t.Errorf("round 1 plantSite = %v, want A (inferred from the nearest site callout)", round0.PlantSite)
	}
	if round0.WinningSide == nil || *round0.WinningSide != "defender" {
		t.Errorf("round 1 winningSide = %v, want defender", round0.WinningSide)
	}
	if round0.Result == nil || *round0.Result != "elimination" {
		t.Errorf("round 1 result = %v, want elimination", round0.Result)
	}
	if !round1.SideSwitch || round1.AttackerStartTeam != "defender" {
		t.Errorf("round 2 sideSwitch/attackerStartTeam = %v/%q, want true/defender",
			round1.SideSwitch, round1.AttackerStartTeam)
	}
	if round1.WinningSide == nil || *round1.WinningSide != "attacker" {
		t.Errorf("round 2 winningSide = %v, want attacker", round1.WinningSide)
	}
	if round1.PlantSite == nil || *round1.PlantSite != "B" {
		t.Errorf("round 2 plantSite = %v, want B", round1.PlantSite)
	}
	if round1.DefuseMs == nil || *round1.DefuseMs != 140000 {
		t.Errorf("round 2 defuseMs = %v, want 140000", round1.DefuseMs)
	}
	if round1.Result == nil || *round1.Result != "defuse" {
		t.Errorf("round 2 result = %v, want defuse", round1.Result)
	}
	if round2.ExplodeMs == nil || *round2.ExplodeMs != 205000 {
		t.Errorf("round 3 explodeMs = %v, want 205000", round2.ExplodeMs)
	}
	if round2.Result == nil || *round2.Result != "detonate" {
		t.Errorf("round 3 result = %v, want detonate", round2.Result)
	}
	if round3.Result == nil || *round3.Result != "time_expired" {
		t.Errorf("round 4 result = %v, want time_expired", round3.Result)
	}
	// The round reset offsets are cumulative durations.
	wantResets := []int64{0, 90000, 150000, 210000}
	for i, round := range bundle.Rounds {
		if round.ResetMs != wantResets[i] {
			t.Errorf("round %d resetMs = %d, want %d", i, round.ResetMs, wantResets[i])
		}
	}

	// The frame at 38.6 s: every utility entry plus the two trajectories.
	frame := bundle.FrameStateAt(38600)
	if frame == nil {
		t.Fatal("nil frame state")
	}
	if len(frame.ActiveAbilities) != 13 {
		t.Errorf("activeAbilities = %d, want 13", len(frame.ActiveAbilities))
	}
	byClass := make(map[string]*ActiveAbilityState, len(frame.ActiveAbilities))
	for i := range frame.ActiveAbilities {
		ability := &frame.ActiveAbilities[i]
		byClass[ability.Instance.ClassPath] = ability
	}
	check := func(classPath, field string, want any) {
		t.Helper()
		ability, ok := byClass[classPath]
		if !ok {
			t.Errorf("%s: no active ability %q", field, classPath)
			return
		}
		var got any
		switch field {
		case "category":
			got = ability.Instance.Category
		case "shape":
			got = ability.Instance.Shape
		case "radiusCm":
			got = ability.Instance.RadiusCm
		case "color":
			got = ability.Instance.Color
		case "name":
			got = ability.Instance.Name
		case "losOccluded":
			got = ability.Instance.LOSOccluded
		case "subtleRing":
			got = ability.Instance.SubtleRing
		case "closeMs":
			got = ability.Instance.CloseMs
		}
		if got != want {
			t.Errorf("%s.%s = %v, want %v", classPath, field, got, want)
		}
	}
	check("v2t/dark-cover", "category", CategorySmoke)
	check("v2t/smoke", "category", CategorySmoke)
	check("v2t/smoke", "name", "Smoke")
	check("v2t/smoke", "radiusCm", 410.0)
	check("v2t/sky-smoke", "category", CategorySmoke)
	check("v2t/sky-smoke", "radiusCm", 450.0)
	check("v2t/sky-smoke", "color", "#ff4655")
	check("v2t/alarmbot", "category", CategoryTrap)
	check("v2t/alarmbot", "color", "#94a3b8")
	if ability := byClass["v2t/alarmbot"]; ability != nil {
		if ability.Instance.CloseMs == nil || *ability.Instance.CloseMs != 38000+25000 {
			t.Errorf("alarmbot closeMs = %v, want %d", ability.Instance.CloseMs, 38000+25000)
		}
	}
	check("v2t/recon-bolt", "category", CategoryRecon)
	check("v2t/recon-bolt", "losOccluded", true)
	check("v2t/recon-bolt", "shape", ShapePulse)
	check("v2t/flashpoint", "category", CategoryFlash)
	check("v2t/flashpoint", "subtleRing", true)
	check("v2t/mystery-skill", "category", CategoryOther)
	check("v2t/mystery-skill", "color", "#94a3b8")
	check("v2t_traj/frag-ment", "category", CategoryProjectile)
	check("v2t_traj/frag-ment", "shape", ShapePoint)

	// Both High Tide entries exist: a circle (smoke) and a line (wall).
	var highTideShapes []string
	for i := range frame.ActiveAbilities {
		ability := &frame.ActiveAbilities[i]
		if ability.Instance.ClassPath != "v2t/high-tide" {
			continue
		}
		highTideShapes = append(highTideShapes, ability.Instance.Shape)
		if ability.Instance.Shape == ShapeWall {
			if len(ability.WallPoints) != 2 {
				t.Errorf("high-tide wall wallPoints = %d, want 2", len(ability.WallPoints))
			}
		} else if ability.Instance.RadiusCm != 425 {
			t.Errorf("high-tide circle radiusCm = %v, want 425", ability.Instance.RadiusCm)
		}
	}
	if len(highTideShapes) != 2 || highTideShapes[0] != ShapeCircle || highTideShapes[1] != ShapeWall {
		t.Errorf("high-tide shapes = %v, want [circle wall]", highTideShapes)
	}

	// Molly colors follow the caster's side (the defender's is teal).
	var mollyColors []string
	for i := range frame.ActiveAbilities {
		ability := &frame.ActiveAbilities[i]
		if ability.Instance.ClassPath == "v2t/snake-bite" {
			mollyColors = append(mollyColors, ability.Instance.Color)
		}
	}
	if len(mollyColors) != 2 || mollyColors[0] != "#2dd4bf" || mollyColors[1] != "#fb923c" {
		t.Errorf("molly colors = %v, want [#2dd4bf #fb923c]", mollyColors)
	}

	// The projectile trajectory teams and the ignored single-point one.
	trajTeam := map[string][]string{}
	for i := range frame.ActiveAbilities {
		ability := &frame.ActiveAbilities[i]
		if ability.Instance.Category == CategoryProjectile {
			team := "<nil>"
			if ability.Instance.Team != nil {
				team = *ability.Instance.Team
			}
			trajTeam[ability.Instance.ClassPath] = append(trajTeam[ability.Instance.ClassPath], team)
		}
	}
	if len(trajTeam) != 2 {
		t.Errorf("trajectories = %v, want frag-ment and shock-bolt only", trajTeam)
	}

	// Player state at 38.6 s: hp/shield/money/ability charges from playerStates.
	defender := playerState(t, frame, "v2t_101")
	if defender.Hp != 100 || defender.Shield != 50 {
		t.Errorf("v2t_101 hp/shield = %d/%d, want 100/50", defender.Hp, defender.Shield)
	}
	if defender.Money != 3900 {
		t.Errorf("v2t_101 money = %d, want 3900", defender.Money)
	}
	if len(defender.AbilityCharges) != 1 || defender.AbilityCharges[0].ID != "dark-cover" || defender.AbilityCharges[0].Charges != 2 {
		t.Errorf("v2t_101 abilityCharges = %+v, want dark-cover x2", defender.AbilityCharges)
	}
	deadAttacker := playerState(t, frame, "v2t_202")
	if deadAttacker.Alive || deadAttacker.Hp != 0 {
		t.Errorf("v2t_202 alive/hp = %v/%d, want false/0", deadAttacker.Alive, deadAttacker.Hp)
	}
	if deadAttacker.Money != 1800 {
		t.Errorf("v2t_202 money = %d, want 1800 (loadoutValue fallback)", deadAttacker.Money)
	}

	// After the kill the spike is planted and the kill feed has the headshot.
	later := bundle.FrameStateAt(65000)
	if later == nil {
		t.Fatal("nil frame state at 65000")
	}
	if later.Spike.Status != SpikeStatusPlanted {
		t.Errorf("spike status at 65 s = %q, want planted", later.Spike.Status)
	}
	if len(later.RecentKills) != 1 || !later.RecentKills[0].Headshot {
		t.Errorf("recentKills at 65 s = %+v, want one headshot kill", later.RecentKills)
	}
}

// playerState finds a player's live state by subject.
func playerState(t *testing.T, frame *FrameState, subject string) *PlayerLiveState {
	t.Helper()
	for i := range frame.Players {
		if frame.Players[i].Player.Subject == subject {
			return &frame.Players[i]
		}
	}
	t.Fatalf("no player %q in the frame", subject)
	return nil
}

// TestLoadV2TScoreNeverAhead pins the score contract: the round's own score
// only shows once it ended, and the live frame reads the previous round's
// cumulative score mapped to the teams' current sides.
func TestLoadV2TScoreNeverAhead(t *testing.T) {
	bundle, err := LoadV2TReplay("score_sem", []byte(v2tSampleDocJSON), library.SourceV2T, mockAssets())
	if err != nil {
		t.Fatalf("LoadV2TReplay: %v", err)
	}
	round0, round1 := bundle.Rounds[0], bundle.Rounds[1]
	if round0.ScoreDefenderStart != 1 || round0.ScoreAttackerStart != 0 {
		t.Errorf("round 1 scores = %d/%d, want 1/0", round0.ScoreDefenderStart, round0.ScoreAttackerStart)
	}
	if round1.ScoreDefenderStart != 2 {
		t.Errorf("round 2 defender start score = %d, want 2", round1.ScoreDefenderStart)
	}
	// Round 1 buy time shows 0-0 although the round's fields already hold 1-0.
	buy := bundle.FrameStateAt(round0.ResetMs + 1000)
	if buy.ScoreDefender != 0 || buy.ScoreAttacker != 0 {
		t.Errorf("round 1 buy score = %d-%d, want 0-0", buy.ScoreDefender, buy.ScoreAttacker)
	}
	// Round 2 buy time: the team that started on defence won round 1 and now
	// attacks, so DEF 0 - 1 ATK.
	buy2 := bundle.FrameStateAt(round1.ResetMs + 1000)
	if buy2.ScoreDefender != 0 || buy2.ScoreAttacker != 1 {
		t.Errorf("round 2 buy score = %d-%d, want 0-1", buy2.ScoreDefender, buy2.ScoreAttacker)
	}
	// A v2t round's post-round time is its end, so until the next round starts
	// the frame still reads the previous round's score (round 1 shows 0-0).
	late := bundle.FrameStateAt(round0.EndMs - 1)
	if late.ScoreDefender != 0 || late.ScoreAttacker != 0 {
		t.Errorf("round 1 just before its end = %d-%d, want 0-0 (never ahead)", late.ScoreDefender, late.ScoreAttacker)
	}
	// The last round's own cumulative score shows once it ends: the team that
	// started on defence has 3 points and now attacks, so DEF 1 - ATK 3.
	last := bundle.Rounds[len(bundle.Rounds)-1]
	after := bundle.FrameStateAt(last.EndMs)
	if last.ScoreDefenderStart != 3 || last.ScoreAttackerStart != 1 {
		t.Errorf("last round scores = %d/%d, want 3/1", last.ScoreDefenderStart, last.ScoreAttackerStart)
	}
	if after.ScoreDefender != 1 || after.ScoreAttacker != 3 {
		t.Errorf("after the last round score = %d-%d, want DEF 1 - ATK 3", after.ScoreDefender, after.ScoreAttacker)
	}
}

// TestLoadV2TRosterKeyOrder pins the roster ordering: JavaScript's Object.keys
// puts integer-like ids first in ascending numeric order, so the adapter must
// too or players land in different slots than the WebView app.
func TestLoadV2TRosterKeyOrder(t *testing.T) {
	doc := `{"replayData":{"map":"lotus","agents":{},"roster":{
		"10":{"name":"ten","team":"A"},
		"2":{"name":"two","team":"A"},
		"bob":{"name":"bob","team":"B"},
		"alice":{"name":"alice","team":"B"}
	},"rounds":[{"roundNum":1,"attackerTeam":"A","durationMs":10000,"events":[]}]}}`
	bundle, err := LoadV2T([]byte(doc), library.SourceImported, nil)
	if err != nil {
		t.Fatalf("LoadV2T: %v", err)
	}
	// firstAtkTeam is A, so team B players are the defenders: bob and alice come
	// first (document order), then the attackers in JavaScript key order.
	want := []string{"v2t_bob", "v2t_alice", "v2t_2", "v2t_10"}
	if len(bundle.Players) != len(want) {
		t.Fatalf("players = %d, want %d", len(bundle.Players), len(want))
	}
	for i, player := range bundle.Players {
		if player.Subject != want[i] || player.Slot != i {
			t.Errorf("player %d = %s slot %d, want %s slot %d", i, player.Subject, player.Slot, want[i], i)
		}
	}
}

// TestLoadV2TMapFallback checks the map URL the adapter invents when no asset
// metadata matches, as v2tAdapter.test.ts does for "corrode_v2".
func TestLoadV2TMapFallback(t *testing.T) {
	doc := `{"replayData":{"map":"corrode_v2","agents":{},"roster":{},
		"rounds":[{"roundNum":1,"winner":null,"attackerTeam":"A","durationMs":500,"events":[]}]}}`
	bundle, err := LoadV2T([]byte(doc), library.SourceImported, nil)
	if err != nil {
		t.Fatalf("LoadV2T: %v", err)
	}
	if want := "/Game/Maps/Corrode V2/Corrode V2"; bundle.MapURL != want {
		t.Errorf("mapUrl = %q, want %q", bundle.MapURL, want)
	}
	if bundle.Rounds[0].EndMs != 2000 {
		t.Errorf("endMs = %d, want the 2000 ms duration floor", bundle.Rounds[0].EndMs)
	}
	if bundle.Rounds[0].WinningSide != nil {
		t.Errorf("winningSide = %v, want nil for a round with no winner", bundle.Rounds[0].WinningSide)
	}
}

// TestLoadV2TMalformed checks that broken documents return errors instead of
// panicking.
func TestLoadV2TMalformed(t *testing.T) {
	cases := map[string]string{
		"empty":           ``,
		"not json":        `{`,
		"no replayData":   `{"rounds":[]}`,
		"null replayData": `{"replayData": null}`,
		"no rounds":       `{"replayData":{"map":"lotus","roster":{},"rounds":[]}}`,
		"rounds null":     `{"replayData":{"map":"lotus","roster":{},"rounds":null}}`,
		"broken roster":   `{"replayData":{"map":"lotus","roster":[1,2],"rounds":[{"durationMs":1000}]}}`,
		"broken round":    `{"replayData":{"map":"lotus","roster":{},"rounds":[{"events":"nope"}]}}`,
	}
	for name, doc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := LoadV2T([]byte(doc), library.SourceV2T, nil); err == nil {
				t.Fatal("LoadV2T accepted a malformed document")
			}
		})
	}
}

// TestLoadDispatcher checks Load detects v2t and vlrr payloads from their shape
// (not only the library source label) and labels the bundle with the source.
func TestLoadDispatcher(t *testing.T) {
	vlrrRaw := []byte(`{"version":7,"branch":"vlrr","mapUrl":"/Game/Maps/Jam/Jam","durationMs":1000,
		"players":[{"slot":0,"subject":"p0","startTeam":"defender"}],
		"rounds":[{"index":0,"resetMs":0,"endMs":1000,"attackerStartTeam":"attacker"}]}`)

	v2tRaw := []byte(`{"replayData":{"map":"lotus","agents":{},"roster":{"1":{"name":"a","team":"A"}},
		"rounds":[{"roundNum":1,"attackerTeam":"A","durationMs":10000,"events":[]}]}}`)

	cases := []struct {
		name       string
		loaded     library.LoadedReplay
		wantErr    bool
		wantV2T    bool
		wantBranch string
	}{
		{
			name:    "v2t source with v2t payload",
			loaded:  library.LoadedReplay{ID: "v1", Source: library.SourceV2T, RawJSON: v2tRaw},
			wantV2T: true,
		},
		{
			name:    "imported v2t payload",
			loaded:  library.LoadedReplay{ID: "imp_v2t", Source: library.SourceImported, RawJSON: v2tRaw},
			wantV2T: true,
		},
		{
			name:       "vlrr source with vlrr payload",
			loaded:     library.LoadedReplay{ID: "r1", Source: library.SourceVLRR, RawJSON: vlrrRaw},
			wantBranch: "vlrr",
		},
		{
			name:       "imported vlrr payload",
			loaded:     library.LoadedReplay{ID: "imp_vlrr", Source: library.SourceImported, RawJSON: vlrrRaw},
			wantBranch: "vlrr",
		},
		{
			name:    "unsupported payload",
			loaded:  library.LoadedReplay{ID: "x", Source: library.SourceImported, RawJSON: []byte(`{"foo":1}`)},
			wantErr: true,
		},
		{
			name:    "empty payload",
			loaded:  library.LoadedReplay{ID: "x", Source: library.SourceV2T},
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bundle, err := Load(&tc.loaded, mockAssets())
			if tc.wantErr {
				if err == nil {
					t.Fatal("Load accepted an unsupported payload")
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if bundle.Source != tc.loaded.Source {
				t.Errorf("source = %q, want %q", bundle.Source, tc.loaded.Source)
			}
			if tc.wantV2T {
				if bundle.Branch != "v2t" || len(bundle.PoseAt(0, 0)) != 10 {
					t.Errorf("v2t payload adapted as branch %q", bundle.Branch)
				}
				if bundle.poseTracks == nil {
					t.Error("v2t bundle has no pose tracks")
				}
			}
			if tc.wantBranch != "" && bundle.Branch != tc.wantBranch {
				t.Errorf("branch = %q, want %q", bundle.Branch, tc.wantBranch)
			}
		})
	}
}

// TestV2TIsDocument checks the shape probe the dispatcher can use.
func TestV2TIsDocument(t *testing.T) {
	if !V2TIsDocument([]byte(`{"replayData":{"map":"lotus"}}`)) {
		t.Error("V2TIsDocument = false for a v2t document")
	}
	if V2TIsDocument([]byte(`{"rounds":[]}`)) {
		t.Error("V2TIsDocument = true for a vlrr bundle")
	}
	if V2TIsDocument([]byte(`{"replayData":null}`)) {
		t.Error("V2TIsDocument = true for a null replayData")
	}
	if V2TIsDocument([]byte(`not json`)) {
		t.Error("V2TIsDocument = true for invalid JSON")
	}
}

// TestV2TPoseTrackSorting checks the adapter's snapshot tracks are sorted per
// slot, so out-of-order events still sample correctly.
func TestV2TPoseTrackSorting(t *testing.T) {
	doc := `{"replayData":{"map":"lotus","agents":{},"roster":{"1":{"name":"a","team":"A"}},
		"rounds":[{"roundNum":1,"attackerTeam":"A","durationMs":10000,"freezetimeEndT":3000,"events":[
			{"t":5000,"type":"snapshot","actorId":"1","pos":{"x":500,"y":500}},
			{"t":2000,"type":"snapshot","actorId":"1","pos":{"x":100,"y":100}}
		]}]}}`
	bundle, err := LoadV2T([]byte(doc), library.SourceV2T, nil)
	if err != nil {
		t.Fatalf("LoadV2T: %v", err)
	}
	poses := bundle.PoseAtMs(0, 3500)
	if !poses[0].Valid {
		t.Fatal("slot 0 pose is invalid")
	}
	if poses[0].X < 100 || poses[0].X > 500 {
		t.Errorf("slot 0 x = %v, want between the two snapshot x values", poses[0].X)
	}
	// At 5000 the player is exactly on the later sample.
	if pose := bundle.PoseAtMs(0, 5000)[0]; pose.X != 500 {
		t.Errorf("x at 5000 = %v, want 500", pose.X)
	}
}

// jsonRoundTrip marshals v and decodes it back, so tests can assert on the JSON
// shape of the frame state.
func jsonRoundTrip(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return out
}

// BenchmarkFrameStateAtV2T measures the per-frame cost on a real v2t replay:
// the renderer asks for a frame state up to 60 times a second.
func BenchmarkFrameStateAtV2T(b *testing.B) {
	dir := filepath.Join("..", "..", "..", "v2t", "outputs", "library", "matches")
	raw, err := os.ReadFile(filepath.Join(dir, "94dbf607c284.json"))
	if err != nil {
		b.Skipf("no v2t match library at %s", dir)
	}
	bundle, err := LoadV2T(raw, library.SourceV2T, nil)
	if err != nil {
		b.Fatalf("LoadV2T: %v", err)
	}
	duration := bundle.TotalDuration()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Walk the timeline like playback does.
		tMs := int64(float64(i%600) / 600 * duration)
		if frame := bundle.FrameStateAt(tMs); frame == nil {
			b.Fatal("nil frame state")
		}
	}
}

// BenchmarkPoseAtV2T measures pose sampling alone.
func BenchmarkPoseAtV2T(b *testing.B) {
	dir := filepath.Join("..", "..", "..", "v2t", "outputs", "library", "matches")
	raw, err := os.ReadFile(filepath.Join(dir, "94dbf607c284.json"))
	if err != nil {
		b.Skipf("no v2t match library at %s", dir)
	}
	bundle, err := LoadV2T(raw, library.SourceV2T, nil)
	if err != nil {
		b.Fatalf("LoadV2T: %v", err)
	}
	round := bundle.Rounds[len(bundle.Rounds)/2]
	tMs := (round.ResetMs + round.EndMs) / 2
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if poses := bundle.PoseAtMs(len(bundle.Rounds)/2, tMs); len(poses) != 10 {
			b.Fatalf("poses = %d", len(poses))
		}
	}
}

func TestResolveMapAssetPrefersCalibratedLocal(t *testing.T) {
	localIcon := "/assets/bundled/maps/sunset_display.png"
	meta := &assets.Metadata{
		MapsByUrl: map[string]assets.MapAsset{
			"/Game/Maps/AAA_Uncalibrated/Sunset": {
				DisplayName: "Sunset",
				MapURL:      "/Game/Maps/AAA_Uncalibrated/Sunset",
			},
			"/Game/Maps/Juliett/Juliett": {
				DisplayName:     "Sunset",
				MapURL:          "/Game/Maps/Juliett/Juliett",
				XMultiplier:     0.000078,
				YMultiplier:     -0.000078,
				DisplayIconPath: &localIcon,
			},
		},
	}
	got := ResolveMapAsset("sunset", meta)
	if got == nil || got.MapURL != "/Game/Maps/Juliett/Juliett" {
		t.Fatalf("ResolveMapAsset(sunset) = %+v, want calibrated Juliett", got)
	}
}
