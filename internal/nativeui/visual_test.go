package nativeui

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
)

// testPlayer builds a live player state for the visual mapping tests.
func testPlayer(slot int, team, subject, agent string) replay.PlayerLiveState {
	return replay.PlayerLiveState{
		Player: replay.Player{
			Slot:          slot,
			StartTeam:     team,
			AgentName:     agent,
			AgentUUID:     "uuid-" + agent,
			Subject:       subject,
			DeveloperName: agent,
		},
		Team:      team,
		Pose:      replay.Pose{X: float64(slot) * 100, Y: float64(slot) * 50, Yaw: float64(slot) * 30, Valid: true},
		Hp:        100,
		Alive:     true,
		Weapon:    "Vandal",
		Money:     3900,
		UltPoints: slot,
	}
}

// testFrame builds a frame with ten players, five a side.
func testFrame(tMs int64) *replay.FrameState {
	frame := &replay.FrameState{TMs: tMs, ClockText: "1:20"}
	for slot := 0; slot < 10; slot++ {
		team := teamDefender
		if slot >= 5 {
			team = teamAttacker
		}
		frame.Players = append(frame.Players, testPlayer(slot, team, "sub-"+itoa(slot), "Agent"+itoa(slot)))
	}
	return frame
}

// itoa is a tiny test helper.
func itoa(v int) string {
	if v < 10 {
		return string(rune('0' + v))
	}
	return string(rune('0'+v/10)) + string(rune('0'+v%10))
}

func TestHPBarSegments(t *testing.T) {
	cases := []struct {
		hp, shield, overheal   int
		health, shields, bonus float32
	}{
		{100, 0, 0, 2.0 / 3, 0, 0},
		{100, 50, 0, 2.0 / 3, 1.0 / 3, 0},
		{0, 0, 0, 0, 0, 0},
		{25, 50, 0, 25.0 / 150, 50.0 / 150, 0},
		// A total above the HUD's 150 point bar scales down to fill it.
		{150, 50, 50, 0.6, 0.2, 0.2},
		// Negative values are clamped, never drawn as a negative bar.
		{-10, -20, -30, 0, 0, 0},
	}
	for _, tc := range cases {
		health, shields, bonus := hpBarSegments(tc.hp, tc.shield, tc.overheal)
		if !closeEnough(health, tc.health) || !closeEnough(shields, tc.shields) || !closeEnough(bonus, tc.bonus) {
			t.Errorf("hpBarSegments(%d, %d, %d) = (%v, %v, %v), want (%v, %v, %v)",
				tc.hp, tc.shield, tc.overheal, health, shields, bonus, tc.health, tc.shields, tc.bonus)
		}
		if total := health + shields + bonus; total > 1.0001 {
			t.Errorf("hpBarSegments(%d, %d, %d) sums to %v, want at most 1", tc.hp, tc.shield, tc.overheal, total)
		}
	}
}

func closeEnough(a, b float32) bool {
	return math.Abs(float64(a-b)) < 1e-5
}

func TestKillMarkAlpha(t *testing.T) {
	cases := []struct{ ageMs, want float64 }{
		{0, 1},
		{3000, 1},
		{13000, 0.5},
		{23000, 0.42},
		{60000, 0.42},
	}
	for _, tc := range cases {
		if got := killMarkAlpha(tc.ageMs); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("killMarkAlpha(%v) = %v, want %v", tc.ageMs, got, tc.want)
		}
	}
}

func TestBuildFrameVisualPlayers(t *testing.T) {
	frame := testFrame(60_000)
	frame.Players[0].Hp = 42
	frame.Players[0].Shield = 25
	frame.Players[0].HasSpike = true
	frame.Players[4].Alive = false
	frame.Players[4].DeathPos = []float64{10, 20}
	frame.Players[5].Weapon = ""
	frame.Players[7].Pose.Valid = false
	frame.Players[7].Pose.X = math.NaN()

	v := buildFrameVisual(frame, map[string]string{"sub-6": "カスタム名"})
	if v.tMs != 60_000 {
		t.Errorf("visual tMs = %d, want 60000", v.tMs)
	}
	// Slots are indexed by the player's own slot, not by list position.
	if !v.players[3].present || v.players[3].label != "Agent3" {
		t.Errorf("slot 3 = %+v, want Agent3", v.players[3])
	}
	if got := v.players[0]; got.hp != 42 || got.shield != 25 || !got.hasSpike || got.money != 3900 {
		t.Errorf("slot 0 = %+v, want hp 42 shield 25 with the spike", got)
	}
	if !v.players[4].hasDeath || v.players[4].deathX != 10 || v.players[4].deathY != 20 {
		t.Errorf("dead slot 4 = %+v, want the death position (10, 20)", v.players[4])
	}
	if v.players[5].weapon != "✦" {
		t.Errorf("empty weapon = %q, want the placeholder", v.players[5].weapon)
	}
	if v.players[7].poseValid {
		t.Error("a NaN pose is marked valid")
	}
	if got := v.players[6].label; got != "カスタム名" {
		t.Errorf("custom-named slot 6 = %q, want カスタム名", got)
	}
	// Defenders come first, then attackers, each by slot.
	want := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	if len(v.order) != len(want) {
		t.Fatalf("order = %v, want %v", v.order, want)
	}
	for i := range want {
		if v.order[i] != want[i] {
			t.Fatalf("order = %v, want %v", v.order, want)
		}
	}
	if got := v.defenders(); len(got) != 5 {
		t.Errorf("defenders = %v, want five slots", got)
	}
	if got := v.attackers(); len(got) != 5 {
		t.Errorf("attackers = %v, want five slots", got)
	}
}

func TestBuildFrameVisualKillFeed(t *testing.T) {
	frame := testFrame(60_000)
	killer := 6
	// RecentKills arrives newest first.
	frame.RecentKills = []replay.KillEvent{
		{T: 59_000, KillerSlot: &killer, VictimSlot: 1, Weapon: "Vandal", Headshot: true},
		{T: 57_000, KillerSlot: nil, VictimSlot: 2, Weapon: "Spike"},
		{T: 55_000, KillerSlot: &killer, VictimSlot: 3, Weapon: "", Wallbang: true},
	}
	v := buildFrameVisual(frame, nil)
	if len(v.feed) != 3 {
		t.Fatalf("feed rows = %d, want 3", len(v.feed))
	}
	if v.feed[0].tMs != 59_000 || v.feed[2].tMs != 55_000 {
		t.Errorf("feed order = %d, %d, %d, want newest first",
			v.feed[0].tMs, v.feed[1].tMs, v.feed[2].tMs)
	}
	if v.feed[0].killerName != "Agent6" || v.feed[0].killerTeam != teamAttacker {
		t.Errorf("first killer = %q (%q), want Agent6 on attack", v.feed[0].killerName, v.feed[0].killerTeam)
	}
	if v.feed[0].victimName != "Agent1" || !v.feed[0].headshot || v.feed[0].wallbang {
		t.Errorf("first victim = %+v, want Agent1 with a headshot only", v.feed[0])
	}
	if v.feed[1].killerName != "スパイク" || v.feed[1].killerTeam != "" {
		t.Errorf("spike kill = %+v, want the spike as the killer", v.feed[1])
	}
	if v.feed[1].weapon != "Spike" {
		t.Errorf("spike kill weapon = %q, want Spike", v.feed[1].weapon)
	}
	if v.feed[2].weapon != "✦" || !v.feed[2].wallbang {
		t.Errorf("empty-weapon kill = %+v, want the placeholder and a wallbang", v.feed[2])
	}
}

func TestBuildFrameVisualDeathMarks(t *testing.T) {
	frame := testFrame(60_000)
	frame.RoundDeaths = []replay.RoundDeath{
		{Slot: 1, Team: teamDefender, X: 100, Y: 200, T: 59_000},
		{Slot: 2, Team: teamAttacker, X: 300, Y: 400, T: 30_000},
		{Slot: 3, Team: teamDefender, X: math.NaN(), Y: 500, T: 50_000},
		// A death after the frame time clamps to age zero.
		{Slot: 4, Team: teamAttacker, X: 700, Y: 800, T: 70_000},
	}
	v := buildFrameVisual(frame, nil)
	if len(v.marks) != 3 {
		t.Fatalf("marks = %d, want 3 (the NaN one skipped)", len(v.marks))
	}
	if v.marks[0].ageMs != 1000 || v.marks[1].ageMs != 30_000 {
		t.Errorf("mark ages = %v, %v, want 1000, 30000", v.marks[0].ageMs, v.marks[1].ageMs)
	}
	if v.marks[2].ageMs != 0 {
		t.Errorf("future death age = %v, want 0", v.marks[2].ageMs)
	}
	if v.marks[0].team != teamDefender || v.marks[1].team != teamAttacker {
		t.Errorf("mark teams = %v, %v", v.marks[0].team, v.marks[1].team)
	}
}

func TestBuildFrameVisualSpike(t *testing.T) {
	frame := testFrame(60_000)
	frame.Spike = replay.LiveSpikeState{
		Status:         replay.SpikeStatusPlanted,
		Pos:            []float64{1234, 5678},
		Site:           strPtr("A"),
		ActiveProgress: &replay.SpikeProgress{Kind: "defuse", Progress: 0.4},
	}
	v := buildFrameVisual(frame, nil)
	if !v.spike.visible || v.spike.x != 1234 || v.spike.y != 5678 {
		t.Errorf("planted spike = %+v, want visible at its position", v.spike)
	}
	if v.spike.site != "A" || v.spike.clock != "1:20" {
		t.Errorf("planted spike site/clock = %q/%q, want A and 1:20", v.spike.site, v.spike.clock)
	}
	if v.spike.progressKind != "defuse" || !closeEnough(float32(v.spike.progress), 0.4) {
		t.Errorf("spike progress = %+v, want the defuse at 40%%", v.spike)
	}
	if label := spikeMarkerLabel(&v.spike); label != "A · 1:20" {
		t.Errorf("spike marker label = %q, want A · 1:20", label)
	}

	// A carried spike has no map marker: its carrier's icon shows the badge.
	frame.Spike = replay.LiveSpikeState{Status: replay.SpikeStatusCarried, Pos: []float64{1, 2}}
	if v := buildFrameVisual(frame, nil); v.spike.visible {
		t.Error("a carried spike draws a map marker")
	}
	// A dropped spike does have one, and no timer.
	frame.Spike = replay.LiveSpikeState{Status: replay.SpikeStatusDropped, Pos: []float64{1, 2}}
	if v := buildFrameVisual(frame, nil); !v.spike.visible || v.spike.clock != "" {
		t.Errorf("dropped spike = %+v, want visible without a clock", v.spike)
	}
	if label := spikeMarkerLabel(&spikeVisual{status: replay.SpikeStatusDefused}); label != "解除" {
		t.Errorf("defused label = %q, want 解除", label)
	}
}

func TestBuildFrameVisualAbilities(t *testing.T) {
	frame := testFrame(60_000)
	track := func(tMs int64, x, y float64) replay.AbilityTrackPoint {
		return replay.AbilityTrackPoint{T: tMs, X: x, Y: y}
	}
	slot := 3
	team := teamDefender
	frame.ActiveAbilities = []replay.ActiveAbilityState{
		{
			Instance: replay.AbilityInstance{
				Shape: replay.ShapeWall, Color: "#a855f7", RadiusCm: 700,
				WallPoints: []replay.AbilityTrackPoint{track(1_000, 10, 20), track(2_000, 30, 40)},
				Tracks:     []replay.AbilityTrackPoint{track(1_000, 10, 20), track(2_000, 30, 40)},
			},
			Pos: []float64{10, 20}, RemainingFrac: 0.75,
		},
		{
			// A wall with no wall points falls back to its tracks up to now.
			Instance: replay.AbilityInstance{
				Shape: replay.ShapeWall, Color: "#22c55e",
				Tracks: []replay.AbilityTrackPoint{track(1_000, 1, 2), track(2_000, 3, 4), track(90_000, 5, 6)},
			},
			Pos: []float64{1, 2},
		},
		{
			Instance: replay.AbilityInstance{
				Shape: replay.ShapeCircle, Category: replay.CategorySmoke,
				Color: "#38bdf8", RadiusCm: 400, Team: &team, Slot: &slot,
			},
			Pos: []float64{500, 600}, RemainingFrac: 0.5,
		},
		{
			Instance: replay.AbilityInstance{
				Shape: replay.ShapeWave, Color: "#f97316",
				Meta: map[string]any{"widthCm": 900.0},
			},
			Pos: []float64{700, 800}, Yaw: floatPtr(90),
		},
		{
			Instance: replay.AbilityInstance{
				Shape: replay.ShapeRect, Color: "#eab308",
				Meta: map[string]any{"widthCm": 256.0, "depthCm": 110.0},
			},
			Pos: []float64{900, 1000}, Yaw: floatPtr(0),
		},
		{
			// Missing its position and not a wall: nothing to draw.
			Instance: replay.AbilityInstance{Shape: replay.ShapeCircle, RadiusCm: 100},
			Pos:      nil,
		},
	}
	frame.ActiveGroundVolumes = []replay.ActiveGroundVolumeState{
		{
			Instance: replay.GroundVolumeInstance{Color: "#f59e0b"},
			Polygons: [][][]float64{
				{{0, 0}, {100, 0}, {100, 100}},
				{{1, 2}, {3, 4}}, // too few points
			},
		},
	}
	frame.ActiveDoors = []replay.LiveDoorState{
		{
			P1: []float64{0, 0}, P2: []float64{100, 100},
			State: replay.DoorStateClosed, Progress: 1,
			Hp: floatPtr(40), MaxHp: floatPtr(100),
		},
		{P1: []float64{0, 0}}, // incomplete
	}

	v := buildFrameVisual(frame, nil)
	if len(v.abilities) != 5 {
		t.Fatalf("abilities = %d, want 5 drawn shapes", len(v.abilities))
	}
	wall := v.abilities[0]
	if wall.kind != abilityKindWall || len(wall.points) != 2 || wall.points[0] != [2]float64{10, 20} {
		t.Errorf("wall = %+v, want two points from wallPoints", wall)
	}
	if fallback := v.abilities[1]; fallback.kind != abilityKindWall || len(fallback.points) != 2 {
		t.Errorf("track-fallback wall = %+v, want two points up to the frame", fallback)
	}
	smoke := v.abilities[2]
	if smoke.kind != abilityKindCircle || smoke.radiusCm != 400 || smoke.category != replay.CategorySmoke {
		t.Errorf("smoke = %+v, want a 400 cm circle", smoke)
	}
	if smoke.team != teamDefender || !closeEnough(float32(smoke.remaining), 0.5) {
		t.Errorf("smoke team/remaining = %q/%v, want defender/0.5", smoke.team, smoke.remaining)
	}
	if wave := v.abilities[3]; wave.kind != abilityKindWave || wave.widthCm != 900 || !wave.hasYaw {
		t.Errorf("wave = %+v, want a 900 cm wave with a yaw", wave)
	}
	if rect := v.abilities[4]; rect.kind != abilityKindRect || rect.widthCm != 256 || rect.depthCm != 110 {
		t.Errorf("rect = %+v, want 256x110", rect)
	}

	if len(v.volumes) != 1 || len(v.volumes[0].polygons) != 1 {
		t.Errorf("volumes = %+v, want one polygon", v.volumes)
	}
	if len(v.doors) != 1 || !v.doors[0].hasHP || v.doors[0].state != replay.DoorStateClosed {
		t.Errorf("doors = %+v, want one closed door with hp", v.doors)
	}
}

func TestBuildFrameVisualEmpty(t *testing.T) {
	if v := buildFrameVisual(nil, nil); v == nil {
		t.Fatal("buildFrameVisual(nil) = nil")
	} else if len(v.order) != 0 || len(v.feed) != 0 || len(v.marks) != 0 || v.spike.visible {
		t.Errorf("visual of no frame = %+v, want empty", v)
	}
	frame := &replay.FrameState{TMs: 0, Players: []replay.PlayerLiveState{{Player: replay.Player{Slot: -1}}}}
	v := buildFrameVisual(frame, nil)
	if len(v.order) != 0 {
		t.Errorf("order = %v, want no slots for a bad slot index", v.order)
	}
	if v.labelAt(3) != "?" || v.teamAt(3) != "" {
		t.Errorf("labelAt/teamAt of a missing slot = %q/%q, want ? and empty", v.labelAt(3), v.teamAt(3))
	}
}

func TestParseColor(t *testing.T) {
	fallback := ui.Hex(colorAccent)
	cases := []struct {
		in   string
		want string // "" means the fallback
	}{
		{"#a855f7", "#a855f7"},
		{"a855f7", "#a855f7"},
		{"#fff", "#fff"},
		{"#a855f7cc", "#a855f7cc"},
		{"", ""},
		{"red", ""},
		{"#12345", ""},
	}
	for _, tc := range cases {
		want := fallback
		if tc.want != "" {
			want = ui.Hex(tc.want)
		}
		got := parseColor(tc.in, fallback)
		if got != want {
			t.Errorf("parseColor(%q) = %v, want %v", tc.in, got, want)
		}
	}
}

func TestTruncateRunes(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"Clove", 5, "Clove"},
		{"abcdefgh", 5, "abcd…"},
		{"日本語の名前です", 4, "日本語…"},
		{"ab", 1, "a"},
	}
	for _, tc := range cases {
		if got := truncateRunes(tc.in, tc.n); got != tc.want {
			t.Errorf("truncateRunes(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}

func strPtr(s string) *string     { return &s }
func int64Ptr(v int64) *int64     { return &v }
func floatPtr(v float64) *float64 { return &v }
