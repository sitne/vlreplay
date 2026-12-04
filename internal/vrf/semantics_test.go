package vrf

import (
	"path/filepath"
	"testing"

	"github.com/parquet-go/parquet-go"
)

// writeSemanticsExport builds a small but semantically rich vrfkit export
// fixture: damage with vectors, an effect-RPC shot, armour + LifeChange HP,
// spike custody/progress, a kill and one ability lifetime.
func writeSemanticsExport(t *testing.T) (exportDir string, bundleDir string) {
	t.Helper()
	exportDir = t.TempDir()
	bundleDir = filepath.Join(t.TempDir(), "bundle")

	writeTestManifest(t, exportDir, Manifest{
		GUID:        []int64{1, 2, 3, 4},
		ReplayBuild: "++Ares-Core+release-13.10",
		LevelNamesAndTimes: []ManifestLevel{
			{Name: "/Game/Maps/Jam/Jam"},
		},
		DurationMs: 30000,
		Players: []ManifestPlayer{
			{Subject: "p0", ActorNetGUID: i64(10), CharacterNetGUID: i64(100), Team: "Blue", Agent: "wraith"},
			{Subject: "p1", ActorNetGUID: i64(11), CharacterNetGUID: i64(101), Team: "Red", Agent: "deadeye"},
		},
		NetFieldExportGroups: []ManifestGroup{{
			Path: "NetworkGameplayTagNodeIndex",
			Fields: []ManifestField{
				{Handle: 517, Name: "FiringState.AttackVector.1"},
				{Handle: 558, Name: "Character"},
			},
		}},
	})

	writeParquetTest(t, filepath.Join(exportDir, "actors.parquet"), []ActorRow{
		{TimeMs: 500, ActorNetGUID: 900, Event: "open", ClassPath: "/Game/Gear/HeavyArmorItem.HeavyArmorItem_C"},
		{TimeMs: 4000, ActorNetGUID: 950, Event: "open", ClassPath: "/Game/GameModes/Bomb/TimedBomb.TimedBomb_C",
			SpawnX: f32(5703), SpawnY: f32(-4054), SpawnZ: f32(302)},
		{TimeMs: 5000, ActorNetGUID: 500, Event: "open", ClassPath: "/Game/Characters/Cashew/Pawn_Cashew_4_Spider_LockOn",
			SpawnX: f32(1500), SpawnY: f32(2500), SpawnZ: f32(100), SpawnYaw: f32(45)},
		{TimeMs: 9000, ActorNetGUID: 500, Event: "close"},
	})
	writeParquetTest(t, filepath.Join(exportDir, "net_guids.parquet"), []NetGUIDRow{
		{NetGUID: 960, Path: str("BombDestination_A_Hall")},
	})
	writeParquetTest(t, filepath.Join(exportDir, "events.parquet"), []EventRow{
		{Group: "roundStarted", Time1: 0, Word0: i64(0)},
		{Group: "spikePlanted", Time1: 12000},
		{Group: "spikeDefused", Time1: 15000},
		{Group: "characterDeath", Time1: 6010, Word0: i64(101), Word1: i64(100)},
	})
	damageable := "/Script/ShooterGame.DamageableComponent_ClassNetCache"
	usable := "/Script/ShooterGame.UsableComponent"
	timedBomb := "/Game/GameModes/Bomb/TimedBomb.TimedBomb_C"
	fields := []FieldRow{
		{TimeMs: 0, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(2)},
		{TimeMs: 1000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(3)},
		{TimeMs: 3000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(4)},
		{TimeMs: 20000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(5)},
		{TimeMs: 2000, ActorNetGUID: 100, FieldName: "bCrouchHeld", ValueBool: boolPtr(true)},
		// Armour ownership.
		{TimeMs: 500, ActorNetGUID: 900, FieldName: "Owner", ValueI64: i64(100)},
		// Damage invocation (DamageDealt must win over DamageTaken).
		{TimeMs: 6000, PacketID: i64(1), ChannelIndex: i64(1), ActorNetGUID: 100, FieldName: "MulticastNotifyDamage_Point.DamageDealt", ValueF64: f64(50)},
		{TimeMs: 6000, PacketID: i64(1), ChannelIndex: i64(1), ActorNetGUID: 100, FieldName: "MulticastNotifyDamage_Point.DamageTaken", ValueF64: f64(10)},
		{TimeMs: 6000, PacketID: i64(1), ChannelIndex: i64(1), ActorNetGUID: 100, FieldName: "MulticastNotifyDamage_Point.DamageOrigin", ValueStr: str("(1,2,3)")},
		{TimeMs: 6000, PacketID: i64(1), ChannelIndex: i64(1), ActorNetGUID: 100, FieldName: "MulticastNotifyDamage_Point.DamageImpactLocation", ValueStr: str("(4,5,6)")},
		{TimeMs: 6000, PacketID: i64(1), ChannelIndex: i64(1), ActorNetGUID: 100, FieldName: "MulticastNotifyDamage_Point.DamagerPlayerState", ValueI64: i64(11)},
		{TimeMs: 6000, PacketID: i64(1), ChannelIndex: i64(1), ActorNetGUID: 100, FieldName: "MulticastNotifyDamage_Point.RegionalDamage", ValueI64: i64(1)},
		{TimeMs: 6000, PacketID: i64(1), ChannelIndex: i64(1), ActorNetGUID: 100, FieldName: "MulticastNotifyDamage_Point.bDamageKilledTarget", ValueBool: boolPtr(true)},
		// Effect-RPC shot.
		{TimeMs: 7000, PacketID: i64(2), ChannelIndex: i64(2), ActorNetGUID: 101, FieldName: "ReplayPlayContinuousEffectAtLocation.VectorValues", ValueStr: str(`[{"tag":517,"value":{"x":0.1,"y":0.2,"z":0.3}}]`)},
		{TimeMs: 7000, PacketID: i64(2), ChannelIndex: i64(2), ActorNetGUID: 101, FieldName: "ReplayPlayContinuousEffectAtLocation.ObjectValues", ValueStr: str(`[{"tag":558,"value":100}]`)},
		{TimeMs: 7000, PacketID: i64(2), ChannelIndex: i64(2), ActorNetGUID: 101, FieldName: "ReplayPlayContinuousEffectAtLocation.248", ValueStr: str("(100,200,300)")},
		// Life-change HP.
		{TimeMs: 6000, PacketID: i64(1), ChannelIndex: i64(1), ActorNetGUID: 100, GroupPath: str(damageable), FieldName: "MulticastNotifyDamage_Point.LifeChangeEvents[0].LifeResult", ValueF64: f64(40)},
		{TimeMs: 6000, PacketID: i64(1), ChannelIndex: i64(1), ActorNetGUID: 100, GroupPath: str(damageable), FieldName: "MulticastNotifyDamage_Point.LifeChangeEvents[0].ChangedComponent", ValueI64: i64(0)},
		{TimeMs: 6000, PacketID: i64(1), ChannelIndex: i64(1), ActorNetGUID: 100, GroupPath: str(damageable), FieldName: "MulticastNotifyDamage_Point.LifeChangeEvents[0].bAliveAfterChange", ValueBool: boolPtr(true)},
		// Spike progress.
		{TimeMs: 13000, ActorNetGUID: 960, GroupPath: str(usable), FieldName: "HighestProgress", ValueF64: f64(2.0)},
		{TimeMs: 14000, ActorNetGUID: 950, GroupPath: str(timedBomb), FieldName: "CurrentDefuser", ValueI64: i64(100)},
		{TimeMs: 14500, ActorNetGUID: 950, GroupPath: str(timedBomb), FieldName: "DefuseProgress", ValueF64: f64(3.5)},
	}
	writeParquetTest(t, filepath.Join(exportDir, "fields.parquet"), fields)
	var movement []MovementRow
	for i := 0; i < 20; i++ {
		tm := int64(1000 + i*200)
		movement = append(movement,
			MovementRow{TimeMs: tm, CharacterNetGUID: 100, PosX: float32(100 + i), PosY: 200, Yaw: 90},
			MovementRow{TimeMs: tm, CharacterNetGUID: 101, PosX: float32(300 + i), PosY: 400, Yaw: 270},
		)
	}
	writeParquetTest(t, filepath.Join(exportDir, "movement.parquet"), movement)
	return exportDir, bundleDir
}

func f32(v float32) *float32 { return &v }
func boolPtr(v bool) *bool   { return &v }

// TestSemanticsAgainstReference asserts the vlrr-parity semantics that the
// previous implementation got wrong, on a small deterministic fixture.
func TestSemanticsAgainstReference(t *testing.T) {
	exportDir, bundleDir := writeSemanticsExport(t)
	bundle, err := BuildBundleFromExport(exportDir, bundleDir, "semantics-01", nil, nil)
	if err != nil {
		t.Fatalf("BuildBundleFromExport: %v", err)
	}

	// Damage: DamageDealt (not DamageTaken), with origin/impact vectors.
	if len(bundle.Damages) != 1 {
		t.Fatalf("len(Damages) = %d, want 1", len(bundle.Damages))
	}
	d := bundle.Damages[0]
	if d.Damage != 50 {
		t.Errorf("damage = %v, want 50 (DamageDealt, not DamageTaken)", d.Damage)
	}
	if !floatSliceEq(d.Origin, []float64{1, 2, 3}) || !floatSliceEq(d.Impact, []float64{4, 5, 6}) {
		t.Errorf("origin/impact = %v/%v, want [1 2 3]/[4 5 6]", d.Origin, d.Impact)
	}
	if d.Region != "head" {
		t.Errorf("region = %q, want head", d.Region)
	}
	if d.AttackerSlot == nil || *d.AttackerSlot != 1 {
		t.Errorf("attackerSlot = %v, want 1", d.AttackerSlot)
	}

	// Kills come from characterDeath with the killer resolved.
	if len(bundle.Kills) != 1 {
		t.Fatalf("len(Kills) = %d, want 1", len(bundle.Kills))
	}
	if k := bundle.Kills[0]; k.VictimSlot != 0 || k.KillerSlot == nil || *k.KillerSlot != 1 {
		t.Errorf("kill = %+v, want victim 0 / killer 1", k)
	}

	// Shots: one effect-RPC invocation with origin/dir and the firing slot.
	if len(bundle.Shots) != 1 {
		t.Fatalf("len(Shots) = %d, want 1", len(bundle.Shots))
	}
	shot := bundle.Shots[0]
	if shot.Slot != 1 {
		t.Errorf("shot slot = %d, want 1 (firing pawn)", shot.Slot)
	}
	if !floatSliceEq(shot.Origin, []float64{100, 200, 300}) || !floatSliceEq(shot.Dir, []float64{0.1, 0.2, 0.3}) {
		t.Errorf("shot origin/dir = %v/%v", shot.Origin, shot.Dir)
	}

	// HP: shield from the armour item, hp from the LifeChange, dead after kill.
	sawShield, sawAliveFalse := false, false
	for _, h := range bundle.HpTimeline {
		if h.Slot == 0 && h.Shield == 50 {
			sawShield = true
		}
		if h.Slot == 0 && !h.Alive {
			sawAliveFalse = true
		}
	}
	if !sawShield {
		t.Error("expected a shield=50 snapshot for slot 0 (HeavyArmorItem)")
	}
	if !sawAliveFalse {
		t.Error("expected alive=false after the characterDeath")
	}

	// Spike: plant/defuse progress normalised to 0..1, and the plant position
	// from the TimedBomb actor.
	var plantProgress, defuseProgress float64
	for _, p := range bundle.Spike.ProgressTimeline {
		if p.Kind == "plant" && p.T == 13000 {
			plantProgress = p.Progress
		}
		if p.Kind == "defuse" && p.T == 14500 {
			defuseProgress = p.Progress
		}
	}
	if plantProgress != 0.5 {
		t.Errorf("plant progress = %v, want 0.5", plantProgress)
	}
	if defuseProgress != 0.5 {
		t.Errorf("defuse progress = %v, want 0.5", defuseProgress)
	}
	if len(bundle.Spike.PlantedEvents) != 1 {
		t.Fatalf("len(PlantedEvents) = %d, want 1", len(bundle.Spike.PlantedEvents))
	}
	planted := bundle.Spike.PlantedEvents[0]
	if !floatSliceEq(planted.Pos, []float64{5703, -4054, 302}) {
		t.Errorf("plant pos = %v, want [5703 -4054 302]", planted.Pos)
	}
	if planted.Site == nil || *planted.Site != "A" {
		t.Errorf("plant site = %v, want A", planted.Site)
	}

	// Round timing: last round end is max(duration, postRound+7000).
	last := bundle.Rounds[len(bundle.Rounds)-1]
	if last.EndMs != 30000 {
		t.Errorf("last round endMs = %d, want 30000", last.EndMs)
	}

	// Ability lifetime from the actors.parquet open/close pair.
	if len(bundle.Abilities) != 1 {
		t.Fatalf("len(Abilities) = %d, want 1", len(bundle.Abilities))
	}
	if ab := bundle.Abilities[0]; ab.Name != "Stealth Drone" || ab.SpawnMs != 5000 ||
		ab.CloseMs == nil || *ab.CloseMs != 9000 {
		t.Errorf("ability = %+v, want Stealth Drone 5000-9000", ab)
	}

	// Schema-versioned bundle shape.
	if bundle.Version == 0 || bundle.MatchID != "[1, 2, 3, 4]" ||
		bundle.Branch != "++Ares-Core+release-13.10" {
		t.Errorf("metadata = version %d matchId %q branch %q", bundle.Version, bundle.MatchID, bundle.Branch)
	}
}

var _ = parquet.SchemaOf(struct{}{})
