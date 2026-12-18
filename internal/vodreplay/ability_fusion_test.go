package vodreplay

import (
	"math"
	"testing"

	"github.com/sitne/vlreplay/internal/replay"
)

func TestFuseAbilities_SmokeMatchedToGlobalControllerDrop(t *testing.T) {
	rounds := []replay.Round{
		{
			Index:             0,
			RoundNumber:       0,
			ResetMs:           0,
			StartMs:           0,
			BuyEndMs:          10000,
			EndMs:             100000,
			AttackerStartTeam: "attacker",
		},
	}
	players := []replay.Player{
		{Slot: 0, AgentName: "Omen", DeveloperName: "Omen", StartTeam: "attacker"},
		{Slot: 1, AgentName: "Jett", DeveloperName: "Jett", StartTeam: "attacker"},
		{Slot: 5, AgentName: "Brimstone", DeveloperName: "Brimstone", StartTeam: "defender"},
	}
	// Omen is far away (8000 cm from smoke), which must succeed because Omen
	// has global smoke range.
	poses := []PlayerPoseSample{
		{TMs: 20000, Slot: 0, Agent: "Omen", Team: "attacker", X: 0, Y: 0, Yaw: 45, Alive: true},
		{TMs: 20000, Slot: 1, Agent: "Jett", Team: "attacker", X: 7900, Y: 0, Yaw: 0, Alive: true},
		{TMs: 20000, Slot: 5, Agent: "Brimstone", Team: "defender", X: 8000, Y: 100, Yaw: 180, Alive: true},
	}
	drops := []FusedChargeDrop{
		{
			TMs:         20000,
			Slot:        0,
			Agent:       "Omen",
			Team:        "attacker",
			AbilitySlot: "E",
			AbilityName: "Dark Cover",
			Category:    replay.CategorySmoke,
			PrevCharges: 2,
			Charges:     1,
		},
	}
	utils := []FusedUtilityInput{
		{
			StartMs:   20800,
			EndMs:     35800,
			X:         8000,
			Y:         0,
			Team:      "attacker",
			Category:  replay.CategorySmoke,
			AgentHint: "omen",
		},
	}

	instances, charges := FuseAbilities(rounds, players, poses, drops, utils)

	if len(charges) != 1 {
		t.Fatalf("expected 1 charge change, got %d", len(charges))
	}
	if charges[0].T != 20000 || charges[0].Slot != 0 || len(charges[0].Charges) != 1 || charges[0].Charges[0].Charges != 1 {
		t.Fatalf("unexpected charge change: %+v", charges[0])
	}

	if len(instances) != 1 {
		t.Fatalf("expected 1 ability instance, got %d", len(instances))
	}
	inst := instances[0]
	if inst.ID == "" {
		t.Fatalf("expected non-empty ID")
	}
	if inst.Slot == nil || *inst.Slot != 0 {
		t.Fatalf("expected matched slot 0, got %v", inst.Slot)
	}
	if inst.Team == nil || *inst.Team != "attacker" {
		t.Fatalf("expected team attacker, got %v", inst.Team)
	}
	if inst.Category != replay.CategorySmoke || inst.Shape != replay.ShapeCircle {
		t.Fatalf("unexpected category/shape: %s/%s", inst.Category, inst.Shape)
	}
	if inst.SpawnMs != 20800 || inst.CloseMs == nil || *inst.CloseMs != 35800 {
		t.Fatalf("unexpected timing: spawn=%d close=%v", inst.SpawnMs, inst.CloseMs)
	}
	if len(inst.SpawnPos) != 2 || inst.SpawnPos[0] != 8000 || inst.SpawnPos[1] != 0 {
		t.Fatalf("unexpected spawnPos: %v", inst.SpawnPos)
	}
	if inst.RadiusCm <= 0 {
		t.Fatalf("expected positive radius, got %f", inst.RadiusCm)
	}
}

func TestFuseAbilities_WallDeployableRangeGate(t *testing.T) {
	rounds := []replay.Round{
		{Index: 0, ResetMs: 0, StartMs: 0, BuyEndMs: 10000, EndMs: 100000, AttackerStartTeam: "attacker"},
	}
	players := []replay.Player{
		{Slot: 2, AgentName: "Sage", DeveloperName: "Sage", StartTeam: "defender"},
	}
	// Sage is 6000 cm away (> 4500 cm local cast gate) for the first wall,
	// and 1500 cm away (<= 4500 cm) for the second wall.
	poses := []PlayerPoseSample{
		{TMs: 25000, Slot: 2, Agent: "Sage", Team: "defender", X: 0, Y: 0, Yaw: 90, Alive: true},
		{TMs: 50000, Slot: 2, Agent: "Sage", Team: "defender", X: 1000, Y: 0, Yaw: 90, Alive: true},
	}
	drops := []FusedChargeDrop{
		{
			TMs:         25000,
			Slot:        2,
			Agent:       "Sage",
			Team:        "defender",
			AbilitySlot: "C",
			AbilityName: "Barrier Orb",
			Category:    replay.CategoryWall,
			PrevCharges: 1,
			Charges:     0,
		},
		{
			TMs:         50000,
			Slot:        2,
			Agent:       "Sage",
			Team:        "defender",
			AbilitySlot: "C",
			AbilityName: "Barrier Orb",
			Category:    replay.CategoryWall,
			PrevCharges: 1,
			Charges:     0,
		},
	}
	utils := []FusedUtilityInput{
		{
			StartMs:  25400,
			EndMs:    40400,
			X:        6000,
			Y:        0,
			Team:     "defender",
			Category: replay.CategoryWall,
		},
		{
			StartMs:  50400,
			EndMs:    65400,
			X:        2500,
			Y:        0,
			Team:     "defender",
			Category: replay.CategoryWall,
		},
	}

	instances, _ := FuseAbilities(rounds, players, poses, drops, utils)
	if len(instances) != 2 {
		t.Fatalf("expected 2 wall instances, got %d", len(instances))
	}

	// Out-of-range wall must not be attributed to Sage.
	if instances[0].Slot != nil {
		t.Fatalf("expected out-of-range wall slot to be nil, got %d", *instances[0].Slot)
	}
	// In-range wall must be attributed to Sage (slot 2).
	if instances[1].Slot == nil || *instances[1].Slot != 2 {
		t.Fatalf("expected in-range wall slot 2, got %v", instances[1].Slot)
	}
	if instances[1].Shape != replay.ShapeWall {
		t.Fatalf("expected shape wall, got %s", instances[1].Shape)
	}
}

func TestFuseAbilities_FlashFallbackUsesCasterPoseAndYaw(t *testing.T) {
	rounds := []replay.Round{
		{Index: 1, ResetMs: 100000, StartMs: 100000, BuyEndMs: 110000, EndMs: 200000, AttackerStartTeam: "attacker"},
	}
	players := []replay.Player{
		{Slot: 3, AgentName: "Breach", DeveloperName: "Breach", StartTeam: "attacker"},
	}
	poses := []PlayerPoseSample{
		{TMs: 120000, Slot: 3, Agent: "Breach", Team: "attacker", X: 3200, Y: -1450, Yaw: 132.5, Alive: true},
	}
	drops := []FusedChargeDrop{
		{
			TMs:         120000,
			Slot:        3,
			Agent:       "Breach",
			Team:        "attacker",
			AbilitySlot: "Q",
			AbilityName: "Flashpoint",
			Category:    replay.CategoryFlash,
			PrevCharges: 2,
			Charges:     1,
		},
	}

	instances, charges := FuseAbilities(rounds, players, poses, drops, nil)
	if len(charges) != 1 {
		t.Fatalf("expected 1 charge change, got %d", len(charges))
	}
	if len(instances) != 1 {
		t.Fatalf("expected 1 synthesized directional flash, got %d", len(instances))
	}

	inst := instances[0]
	if inst.Round != 1 {
		t.Fatalf("expected round 1, got %d", inst.Round)
	}
	if inst.Slot == nil || *inst.Slot != 3 {
		t.Fatalf("expected slot 3, got %v", inst.Slot)
	}
	if inst.Category != replay.CategoryFlash || inst.Shape != replay.ShapeCone {
		t.Fatalf("expected flash/cone, got %s/%s", inst.Category, inst.Shape)
	}
	if len(inst.SpawnPos) != 2 || inst.SpawnPos[0] != 3200 || inst.SpawnPos[1] != -1450 {
		t.Fatalf("expected caster spawnPos [3200 -1450], got %v", inst.SpawnPos)
	}
	if inst.SpawnYaw == nil || math.Abs(*inst.SpawnYaw-132.5) > 1e-6 {
		t.Fatalf("expected SpawnYaw 132.5, got %v", inst.SpawnYaw)
	}
	if inst.SpawnMs != 120000 || inst.CloseMs == nil || *inst.CloseMs <= inst.SpawnMs {
		t.Fatalf("unexpected flash timing: spawn=%d close=%v", inst.SpawnMs, inst.CloseMs)
	}
}

func TestFuseAbilities_DeadCasterRejected(t *testing.T) {
	rounds := []replay.Round{
		{Index: 0, ResetMs: 0, StartMs: 0, BuyEndMs: 10000, EndMs: 100000, AttackerStartTeam: "attacker"},
	}
	players := []replay.Player{
		{Slot: 0, AgentName: "Omen", DeveloperName: "Omen", StartTeam: "attacker"},
		{Slot: 4, AgentName: "Sova", DeveloperName: "Sova", StartTeam: "attacker"},
	}
	poses := []PlayerPoseSample{
		{TMs: 30000, Slot: 0, Agent: "Omen", Team: "attacker", X: 1000, Y: 1000, Yaw: 10, Alive: false},
		{TMs: 31000, Slot: 4, Agent: "Sova", Team: "attacker", X: 2000, Y: 1500, Yaw: 210, Alive: false},
	}
	drops := []FusedChargeDrop{
		{
			TMs:         30000,
			Slot:        0,
			Agent:       "Omen",
			Team:        "attacker",
			AbilitySlot: "E",
			AbilityName: "Dark Cover",
			Category:    replay.CategorySmoke,
			PrevCharges: 1,
			Charges:     0,
		},
		{
			TMs:         31000,
			Slot:        4,
			Agent:       "Sova",
			Team:        "attacker",
			AbilitySlot: "E",
			AbilityName: "Recon Bolt",
			Category:    replay.CategoryRecon,
			PrevCharges: 1,
			Charges:     0,
		},
	}
	utils := []FusedUtilityInput{
		{
			StartMs:  30500,
			EndMs:    45500,
			X:        1200,
			Y:        1000,
			Team:     "attacker",
			Category: replay.CategorySmoke,
		},
	}

	instances, charges := FuseAbilities(rounds, players, poses, drops, utils)
	if len(charges) != 2 {
		t.Fatalf("expected 2 charge changes recorded, got %d", len(charges))
	}
	// Only the minimap smoke should appear (unattributed, Slot == nil).
	// The dead Sova's recon drop must NOT synthesize a directional ability.
	if len(instances) != 1 {
		t.Fatalf("expected 1 instance (unattributed smoke only), got %d", len(instances))
	}
	if instances[0].Slot != nil {
		t.Fatalf("expected dead caster Omen to be rejected (Slot == nil), got %d", *instances[0].Slot)
	}
}
