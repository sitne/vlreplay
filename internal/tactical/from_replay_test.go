package tactical

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/session"
)

func ptrInt(v int) *int           { return &v }
func ptrInt64(v int64) *int64     { return &v }
func ptrFloat(v float64) *float64 { return &v }
func ptrStr(v string) *string     { return &v }

// writeSyntheticMovementBin writes a valid vlrr binary movement file
// (4 x uint32 header + numFrames * 10 * 5 float32 samples).
func writeSyntheticMovementBin(t *testing.T, dir, relPath string, startMs, stepMs uint32, frames [][10][5]float32) {
	t.Helper()
	full := filepath.Join(dir, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	numFrames := uint32(len(frames))
	const numPlayers = uint32(10)
	buf := make([]byte, 16+int(numFrames)*int(numPlayers)*5*4)
	binary.LittleEndian.PutUint32(buf[0:4], numFrames)
	binary.LittleEndian.PutUint32(buf[4:8], startMs)
	binary.LittleEndian.PutUint32(buf[8:12], stepMs)
	binary.LittleEndian.PutUint32(buf[12:16], numPlayers)

	off := 16
	for f := range frames {
		for p := 0; p < 10; p++ {
			for k := 0; k < 5; k++ {
				binary.LittleEndian.PutUint32(buf[off:off+4], math.Float32bits(frames[f][p][k]))
				off += 4
			}
		}
	}
	if err := os.WriteFile(full, buf, 0o644); err != nil {
		t.Fatalf("write movement bin: %v", err)
	}
}

// buildSyntheticBundle creates a 10-player replay.Bundle with one full round
// (RoundNumber=3, BuyEndMs=30000, PlantMs=48000, EndMs=70000), real movement
// binaries, deaths, spike events, and diverse abilities.
func buildSyntheticBundle(t *testing.T) *replay.Bundle {
	t.Helper()
	dir := t.TempDir()

	// 41 frames from 30_000 ms to 70_000 ms at 1_000 ms steps (40 seconds).
	// Slots 0..4 are attackers, slots 5..9 are defenders.
	// Defenders at buy-end (30s): 2-1-2 formation across X:
	//   slot 5: -4000 (L), slot 6: -3600 (L), slot 7: 0 (M), slot 8: 3700 (R), slot 9: 4100 (R)
	// Attackers at buy-end (30s): 1-3-1 formation across X:
	//   slot 0: -4000 (L), slot 1: -200 (M), slot 2: 0 (M), slot 3: 250 (M), slot 4: 4000 (R)
	baseX := [10]float32{-4000, -200, 0, 250, 4000, -4000, -3600, 0, 3700, 4100}
	baseY := [10]float32{-2000, -1800, -1800, -1800, -2000, 2000, 2100, 1500, 2000, 2100}

	frames := make([][10][5]float32, 41)
	for f := range frames {
		dt := float32(f) // seconds after BuyEndMs
		for slot := 0; slot < 10; slot++ {
			x := baseX[slot]
			y := baseY[slot]
			// Slot 0 (Jett) moves steadily +120 cm/sec in X and +80 cm/sec in Y (trail test).
			if slot == 0 {
				x += dt * 120
				y += dt * 80
			}
			// Slot 5 (Killjoy) stays completely stationary (no trail expected).
			frames[f][slot] = [5]float32{x, y, 0, 90, 1} // flags=1 => Valid
		}
	}

	moveRel := filepath.Join("rounds", "round_0.bin")
	writeSyntheticMovementBin(t, dir, moveRel, 30_000, 1_000, frames)

	players := []replay.Player{
		{Subject: "p0", AgentUUID: "u-jett", AgentName: "Jett", StartTeam: "attacker", Slot: 0},
		{Subject: "p1", AgentUUID: "u-omen", AgentName: "Omen", StartTeam: "attacker", Slot: 1},
		{Subject: "p2", AgentUUID: "u-viper", AgentName: "Viper", StartTeam: "attacker", Slot: 2},
		{Subject: "p3", AgentUUID: "u-breach", AgentName: "Breach", StartTeam: "attacker", Slot: 3},
		{Subject: "p4", AgentUUID: "u-brim", AgentName: "Brimstone", StartTeam: "attacker", Slot: 4},
		{Subject: "p5", AgentUUID: "u-kj", AgentName: "Killjoy", StartTeam: "defender", Slot: 5},
		{Subject: "p6", AgentUUID: "u-sova", AgentName: "Sova", StartTeam: "defender", Slot: 6},
		{Subject: "p7", AgentUUID: "u-cypher", AgentName: "Cypher", StartTeam: "defender", Slot: 7},
		{Subject: "p8", AgentUUID: "u-sage", AgentName: "Sage", StartTeam: "defender", Slot: 8},
		{Subject: "p9", AgentUUID: "u-jett2", AgentName: "Jett", StartTeam: "defender", Slot: 9},
	}

	b := &replay.Bundle{
		Version:    1,
		ReplayID:   "synth-replay-1",
		MapURL:     "/Game/Maps/Ascent/Ascent",
		DurationMs: 70_000,
		Players:    players,
		Rounds: []replay.Round{
			{
				Index:             0,
				RoundNumber:       3,
				ResetMs:           25_000,
				StartMs:           25_000,
				BuyEndMs:          30_000,
				EndMs:             70_000,
				AttackerStartTeam: "attacker",
				PlantMs:           ptrInt64(48_000),
				PlantSite:         ptrStr("A"),
				PlantPos:          []float64{2500, 1200, 0},
				MovementFile:      moveRel,
			},
		},
		HpTimeline: []replay.HpSnapshot{
			// Slot 9 dies at 50_000 ms (after Spike Plant at 48s, before +25s at 55s).
			{T: 50_000, Slot: 9, Hp: 0, Alive: false},
		},
		Spike: replay.SpikeTimeline{
			CarrierTimeline: []replay.SpikeCarrierPoint{
				{T: 30_000, Kind: replay.SpikeCarrierPlayer, Slot: ptrInt(0), InHand: false},
			},
		},
		Abilities: []replay.AbilityInstance{
			// Active smoke at +10s (40_000 ms): Omen Dark Cover.
			{
				ID:          "ab-smoke",
				Round:       0,
				Slot:        ptrInt(1),
				Team:        ptrStr("attacker"),
				Name:        "Dark Cover",
				Category:    replay.CategorySmoke,
				Shape:       replay.ShapeCircle,
				RadiusCm:    410,
				AbilitySlot: ptrStr("ability2"),
				SpawnMs:     38_000,
				CloseMs:     ptrInt64(53_000),
				SpawnPos:    []float64{1200, 800, 0},
			},
			// Active wall with WallPoints at +10s (40_000 ms): Viper Toxic Screen.
			{
				ID:          "ab-wall",
				Round:       0,
				Slot:        ptrInt(2),
				Team:        ptrStr("attacker"),
				Name:        "Toxic Screen",
				Category:    replay.CategoryWall,
				Shape:       replay.ShapeWall,
				AbilitySlot: ptrStr("ability2"),
				SpawnMs:     37_000,
				CloseMs:     ptrInt64(52_000),
				SpawnPos:    []float64{100, 200, 0},
				WallPoints: []replay.AbilityTrackPoint{
					{T: 37_000, X: 100, Y: 200, Z: 0},
					{T: 37_500, X: 900, Y: 1000, Z: 0},
				},
			},
			// Active directional cone using SpawnYaw (0 deg = +X) at +10s: Omen Paranoia.
			{
				ID:          "ab-cone",
				Round:       0,
				Slot:        ptrInt(1),
				Team:        ptrStr("attacker"),
				Name:        "Paranoia",
				Category:    replay.CategoryFlash,
				Shape:       replay.ShapeCone,
				RadiusCm:    1000,
				AbilitySlot: ptrStr("ability1"),
				SpawnMs:     39_500,
				CloseMs:     ptrInt64(41_000),
				SpawnPos:    []float64{500, 500, 0},
				SpawnYaw:    ptrFloat(0),
			},
			// Active molly at +10s: Brimstone Incendiary.
			{
				ID:          "ab-molly",
				Round:       0,
				Slot:        ptrInt(4),
				Team:        ptrStr("attacker"),
				Name:        "Incendiary",
				Category:    replay.CategoryMolly,
				Shape:       replay.ShapeCircle,
				RadiusCm:    420,
				AbilitySlot: ptrStr("grenade"),
				SpawnMs:     39_000,
				CloseMs:     ptrInt64(46_000),
				SpawnPos:    []float64{1600, 900, 0},
			},
			// Recent flash that closed 1.5s before +10s (38_500 ms), with SpawnYaw = 90 deg (+Y).
			{
				ID:          "ab-recent-flash",
				Round:       0,
				Slot:        ptrInt(3),
				Team:        ptrStr("attacker"),
				Name:        "Flashpoint",
				Category:    replay.CategoryFlash,
				Shape:       replay.ShapeCone,
				AbilitySlot: ptrStr("ability1"),
				SpawnMs:     37_500,
				CloseMs:     ptrInt64(38_500),
				SpawnPos:    []float64{300, 400, 0},
				SpawnYaw:    ptrFloat(90),
			},
		},
		Dir: dir,
	}
	return b
}

func TestBuildStratBoardFromReplay_MultiStepAndSpikePlant(t *testing.T) {
	b := buildSyntheticBundle(t)

	draft, err := BuildStratBoardFromReplay(b, 3, ReplayBoardOptions{
		Title:   "Ascent R3 Defense Review",
		Side:    SideDefense,
		MapKey:  "ascent",
		MapName: "Ascent",
	})
	if err != nil {
		t.Fatalf("BuildStratBoardFromReplay: %v", err)
	}
	if draft.RoundNumber != 3 {
		t.Fatalf("RoundNumber = %d, want 3", draft.RoundNumber)
	}
	if draft.FormationL2R != "2-1-2" {
		t.Fatalf("FormationL2R = %q, want 2-1-2", draft.FormationL2R)
	}

	// Default offsets {0, 10, 25} => 30000, 40000, 55000 + Spike Plant at 48000 => 4 steps sorted.
	wantTs := []int64{30_000, 40_000, 48_000, 55_000}
	if len(draft.StepTimestampsMs) != len(wantTs) || len(draft.Board.Steps) != len(wantTs) {
		t.Fatalf("steps=%d timestamps=%v, want %v", len(draft.Board.Steps), draft.StepTimestampsMs, wantTs)
	}
	for i, want := range wantTs {
		if draft.StepTimestampsMs[i] != want {
			t.Errorf("StepTimestampsMs[%d] = %d, want %d", i, draft.StepTimestampsMs[i], want)
		}
	}

	// Verify Spike Plant step (index 2, t=48000) has plant name and planted spike token at (2500, 1200).
	plantStep := draft.Board.Steps[2]
	if !strings.Contains(plantStep.Name, "Spike Plant") || !strings.Contains(plantStep.Name, "A") {
		t.Errorf("plant step name = %q, want Spike Plant (A)", plantStep.Name)
	}
	var spikeTok *BoardToken
	for i := range plantStep.Tokens {
		if plantStep.Tokens[i].Kind == TokenSpike {
			spikeTok = &plantStep.Tokens[i]
			break
		}
	}
	if spikeTok == nil {
		t.Fatal("missing Spike token on Spike Plant step")
	}
	if spikeTok.X != 2500 || spikeTok.Y != 1200 {
		t.Errorf("spike pos = (%v, %v), want (2500, 1200)", spikeTok.X, spikeTok.Y)
	}

	// Verify alive player count: 10 alive at buy-end, 9 alive at +25s (slot 9 died at 50s).
	countAgents := func(step StratStep) int {
		n := 0
		for _, tok := range step.Tokens {
			if tok.Kind == TokenAgent {
				n++
			}
		}
		return n
	}
	if got := countAgents(draft.Board.Steps[0]); got != 10 {
		t.Errorf("buy-end alive agents = %d, want 10", got)
	}
	if got := countAgents(draft.Board.Steps[3]); got != 9 {
		t.Errorf("+25s alive agents = %d, want 9 (slot 9 dead)", got)
	}

	// Verify agent token color and compositions.
	if len(draft.Board.AttackComp) != 5 || len(draft.Board.DefenseComp) != 5 {
		t.Errorf("comps = atk:%v def:%v, want 5 each", draft.Board.AttackComp, draft.Board.DefenseComp)
	}
	for _, tok := range draft.Board.Steps[0].Tokens {
		if tok.Kind == TokenAgent && tok.Label == "Jett" {
			if tok.Color != AgentColor("Jett") {
				t.Errorf("Jett color = %q, want %q", tok.Color, AgentColor("Jett"))
			}
		}
	}

	// Attack-side formation at buy-end should be 1-3-1.
	atkDraft, err := BuildStratBoardFromReplay(b, 3, ReplayBoardOptions{
		Side: SideAttack,
	})
	if err != nil {
		t.Fatalf("BuildStratBoardFromReplay(attack): %v", err)
	}
	if atkDraft.FormationL2R != "1-3-1" {
		t.Errorf("attack FormationL2R = %q, want 1-3-1", atkDraft.FormationL2R)
	}
	if atkDraft.Board.MapKey != "ascent" || atkDraft.Board.MapName != "Ascent" {
		t.Errorf("derived map meta = (%q, %q), want (ascent, Ascent)", atkDraft.Board.MapKey, atkDraft.Board.MapName)
	}
}

func TestBuildStratBoardFromReplay_AbilityConversion(t *testing.T) {
	b := buildSyntheticBundle(t)

	draft, err := BuildStratBoardFromReplay(b, 3, ReplayBoardOptions{
		Side:            SideAttack,
		PhaseOffsetsSec: []float64{10}, // t = 40_000 ms
	})
	if err != nil {
		t.Fatalf("BuildStratBoardFromReplay: %v", err)
	}
	// Step 0 is +10s (40_000 ms), Step 1 is Spike Plant (48_000 ms).
	step := draft.Board.Steps[0]

	byName := make(map[string]BoardToken)
	for _, tok := range step.Tokens {
		if tok.AbilityName != "" {
			byName[tok.AbilityName] = tok
		}
	}

	// 1. Smoke: Omen Dark Cover.
	smoke, ok := byName["Dark Cover"]
	if !ok {
		t.Fatal("missing Dark Cover token")
	}
	if smoke.Kind != TokenSmoke || smoke.Shape != ShapeCircle || smoke.RadiusCm != 410 {
		t.Errorf("smoke = %+v, want kind=smoke shape=circle radius=410", smoke)
	}

	// 2. Wall with WallPoints: Viper Toxic Screen.
	wall, ok := byName["Toxic Screen"]
	if !ok {
		t.Fatal("missing Toxic Screen token")
	}
	if wall.Kind != TokenWall || wall.Shape != ShapeWall {
		t.Errorf("wall = %+v, want kind=wall shape=wall", wall)
	}
	if wall.X != 100 || wall.Y != 200 || wall.EndX != 900 || wall.EndY != 1000 {
		t.Errorf("wall endpoints = (%v,%v)->(%v,%v), want (100,200)->(900,1000)",
			wall.X, wall.Y, wall.EndX, wall.EndY)
	}

	// 3. Directional cone using SpawnYaw=0 (+X) and RadiusCm=1000: Omen Paranoia.
	cone, ok := byName["Paranoia"]
	if !ok {
		t.Fatal("missing Paranoia token")
	}
	if cone.Shape != ShapeCone || !cone.IsTwoPoint() {
		t.Errorf("cone = %+v, want shape=cone two-point", cone)
	}
	if math.Abs(cone.EndX-1500) > 1e-3 || math.Abs(cone.EndY-500) > 1e-3 {
		t.Errorf("cone End = (%v,%v), want (1500,500) for yaw=0 len=1000", cone.EndX, cone.EndY)
	}

	// 4. Molly: Brimstone Incendiary.
	molly, ok := byName["Incendiary"]
	if !ok {
		t.Fatal("missing Incendiary token")
	}
	if molly.Kind != TokenMolly || molly.Shape != ShapeCircle || molly.RadiusCm != 420 {
		t.Errorf("molly = %+v, want kind=molly shape=circle radius=420", molly)
	}

	// 5. Recent flash closed 1.5s before t=40_000, projected along SpawnYaw=90 (+Y).
	flash, ok := byName["Flashpoint"]
	if !ok {
		t.Fatal("missing recent Flashpoint token")
	}
	if flash.Kind != TokenFlash || flash.Shape != ShapeCone {
		t.Errorf("flash = %+v, want kind=flash shape=cone", flash)
	}
	if math.Abs(flash.EndX-300) > 1e-3 || math.Abs(flash.EndY-(400+defaultConeLengthCm)) > 1e-3 {
		t.Errorf("flash End = (%v,%v), want (300,%v)", flash.EndX, flash.EndY, 400+defaultConeLengthCm)
	}
}

func TestBuildStratBoardFromReplay_IncludeTrails(t *testing.T) {
	b := buildSyntheticBundle(t)

	draft, err := BuildStratBoardFromReplay(b, 3, ReplayBoardOptions{
		Side:            SideAttack,
		PhaseOffsetsSec: []float64{10}, // t = 40_000 ms (6s lookback = 34_000..40_000)
		IncludeTrails:   true,
	})
	if err != nil {
		t.Fatalf("BuildStratBoardFromReplay: %v", err)
	}

	step := draft.Board.Steps[0]
	// Only slot 0 (Jett) moved; the other 9 players stayed stationary.
	if len(step.Annotations) != 1 {
		t.Fatalf("trail annotations = %d, want 1 (only moving Jett)", len(step.Annotations))
	}
	ann := step.Annotations[0]
	if ann.Kind != KindArrow {
		t.Errorf("trail Kind = %q, want %q", ann.Kind, KindArrow)
	}
	if ann.Style == nil || ann.Style.EndCap != session.CapArrow {
		t.Errorf("trail Style = %+v, want EndCap=%q", ann.Style, session.CapArrow)
	}
	if ann.Color != AgentColor("Jett") {
		t.Errorf("trail Color = %q, want %q", ann.Color, AgentColor("Jett"))
	}
	if len(ann.Points) < 2 {
		t.Fatalf("trail Points = %v, want >= 2 points", ann.Points)
	}
	// At t=40s (dt=10), Jett is at (-4000+1200, -2000+800) = (-2800, -1200).
	last := ann.Points[len(ann.Points)-1]
	if math.Abs(last[0]-(-2800)) > 1 || math.Abs(last[1]-(-1200)) > 1 {
		t.Errorf("trail end = %v, want (-2800, -1200)", last)
	}
}

func TestComputeFormationL2R(t *testing.T) {
	tests := []struct {
		name string
		xs   []float64
		want string
	}{
		{name: "empty", xs: nil, want: ""},
		{name: "2-1-2", xs: []float64{-4000, -3500, 0, 3600, 4000}, want: "2-1-2"},
		{name: "1-3-1", xs: []float64{-4000, -200, 0, 300, 4000}, want: "1-3-1"},
		{name: "3-0-2", xs: []float64{-4000, -3800, -3600, 3700, 4000}, want: "3-0-2"},
		{name: "1-2-2", xs: []float64{-4000, -100, 200, 3500, 4000}, want: "1-2-2"},
		{name: "5-stack left", xs: []float64{-4000, -3900, -3800, -3700, -3600}, want: "5-0-0"},
		{name: "5-stack mid", xs: []float64{-100, 0, 50, 100, 200}, want: "0-5-0"},
		{name: "5-stack right", xs: []float64{3600, 3700, 3800, 3900, 4000}, want: "0-0-5"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ComputeFormationL2R(tc.xs); got != tc.want {
				t.Errorf("ComputeFormationL2R(%v) = %q, want %q", tc.xs, got, tc.want)
			}
		})
	}
}

func TestBuildStratBoardFromReplay_Errors(t *testing.T) {
	if _, err := BuildStratBoardFromReplay(nil, 1, ReplayBoardOptions{}); err == nil {
		t.Error("expected error for nil bundle")
	}
	if _, err := BuildStratBoardFromReplay(&replay.Bundle{}, 1, ReplayBoardOptions{}); err == nil {
		t.Error("expected error for empty rounds")
	}
	b := buildSyntheticBundle(t)
	if _, err := BuildStratBoardFromReplay(b, 99, ReplayBoardOptions{}); err == nil {
		t.Error("expected error for missing round 99")
	}
}
