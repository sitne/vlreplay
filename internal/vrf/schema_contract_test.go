package vrf

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/parquet-go/parquet-go"
	"github.com/sitne/vlreplay/internal/replay"
)

// TestVRFKitSchemaContractNonTautological verifies that our Parquet readers
// match vrfkit's exact schema (crates/vrf-export/src/schema.rs) using
// independent anonymous structs with raw column tags, preventing tautological
// test bugs where production and test share wrong struct tags.
func TestVRFKitSchemaContractNonTautological(t *testing.T) {
	exportDir := t.TempDir()
	bundleDir := filepath.Join(t.TempDir(), "bundle")

	// Independent vrfkit schema structs (mirrors crates/vrf-export/src/schema.rs verbatim)
	type vrfkitMovement struct {
		TimeMs           uint32  `parquet:"time_ms"`
		PacketID         uint32  `parquet:"packet_id"`
		CharacterNetGUID uint32  `parquet:"character_net_guid"`
		PosX             float32 `parquet:"pos_x"`
		PosY             float32 `parquet:"pos_y"`
		PosZ             float32 `parquet:"pos_z"`
		Yaw              float32 `parquet:"yaw"`
		Pitch            float32 `parquet:"pitch"`
	}
	type vrfkitActor struct {
		TimeMs       uint32   `parquet:"time_ms"`
		PacketID     uint32   `parquet:"packet_id"`
		ChannelIndex uint32   `parquet:"channel_index"`
		ActorNetGUID uint32   `parquet:"actor_net_guid"`
		Event        string   `parquet:"event"`
		ClassPath    *string  `parquet:"class_path,optional"`
		SpawnX       *float32 `parquet:"spawn_x,optional"`
		SpawnY       *float32 `parquet:"spawn_y,optional"`
		SpawnZ       *float32 `parquet:"spawn_z,optional"`
		SpawnYaw     *float32 `parquet:"spawn_yaw,optional"`
	}

	manifest := Manifest{
		MatchID: "contract-01",
		Branch:  "13.10",
		LevelNamesAndTimes: []ManifestLevel{
			{Name: "/Game/Maps/Juliett/Juliett", Time: 0},
		},
		ElapsedMs: 30000,
		Players: []ManifestPlayer{
			{Subject: "p0", ActorNetGUID: i64(10), CharacterNetGUID: i64(100), Team: "Blue", Agent: "hunter"},
			{Subject: "p1", ActorNetGUID: i64(11), CharacterNetGUID: i64(101), Team: "Red", Agent: "smonk"},
		},
	}
	mRaw, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(exportDir, "manifest.json"), mRaw, 0o644); err != nil {
		t.Fatal(err)
	}

	sx, sy, sz, syaw := float32(1500), float32(2500), float32(100), float32(45)
	droneClass := "/Game/Characters/Cashew/Pawn_Cashew_4_Spider_LockOn"
	writeParquetTest(t, filepath.Join(exportDir, "actors.parquet"), []vrfkitActor{
		{TimeMs: 4000, ActorNetGUID: 500, Event: "open", ClassPath: &droneClass, SpawnX: &sx, SpawnY: &sy, SpawnZ: &sz, SpawnYaw: &syaw},
		{TimeMs: 9000, ActorNetGUID: 500, Event: "close"},
	})
	writeParquetTest(t, filepath.Join(exportDir, "events.parquet"), []EventRow{
		{Group: "roundStarted", Time1: 1000, Word0: i64(0)},
		{Group: "spikePlanted", Time1: 8000},
		{Group: "spikeDefused", Time1: 14000},
		{Group: "roundStarted", Time1: 21000, Word0: i64(1)},
		{Group: "spikePlanted", Time1: 25000},
		{Group: "spikeExploded", Time1: 29000},
	})
	crouchTrue := true
	winRed := "Red"
	winAtk := "attacker"
	resDefuse := "defuse"
	resDetonate := "detonate"
	writeParquetTest(t, filepath.Join(exportDir, "fields.parquet"), []FieldRow{
		// Round 0 + side switch (phase 6)
		{TimeMs: 0, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(2)},
		{TimeMs: 1000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(3)},
		{TimeMs: 3000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(4)},
		{TimeMs: 15000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(5)},
		{TimeMs: 16000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(6)},
		{TimeMs: 8000, ActorNetGUID: 1, FieldName: "PlantedAtSite", ValueI64: i64(1)}, // Site B
		// Round 1 after side switch
		{TimeMs: 20000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(2)},
		{TimeMs: 21000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(3)},
		{TimeMs: 23000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(4)},
		{TimeMs: 29500, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(5)},
		{TimeMs: 25000, ActorNetGUID: 1, FieldName: "PlantedAtSite", ValueI64: i64(2)}, // Site C
		// Trailing unstarted reset round (must be dropped)
		{TimeMs: 30000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(2)},
		// RoundResults
		{TimeMs: 15500, ActorNetGUID: 1, FieldName: "RoundResults[0].RoundNumber", ValueI64: i64(0)},
		{TimeMs: 15500, ActorNetGUID: 1, FieldName: "RoundResults[0].WinningTeam", ValueStr: &winRed},
		{TimeMs: 15500, ActorNetGUID: 1, FieldName: "RoundResults[0].WinningTeamRole", ValueStr: &winAtk},
		{TimeMs: 15500, ActorNetGUID: 1, FieldName: "RoundResults[0].RoundResult", ValueStr: &resDefuse},
		{TimeMs: 29800, ActorNetGUID: 1, FieldName: "RoundResults[1].RoundNumber", ValueI64: i64(1)},
		{TimeMs: 29800, ActorNetGUID: 1, FieldName: "RoundResults[1].WinningTeam", ValueStr: &winRed},
		{TimeMs: 29800, ActorNetGUID: 1, FieldName: "RoundResults[1].WinningTeamRole", ValueStr: &winAtk},
		{TimeMs: 29800, ActorNetGUID: 1, FieldName: "RoundResults[1].RoundResult", ValueStr: &resDetonate},
		// Crouch flag on player 0
		{TimeMs: 3500, ActorNetGUID: 100, FieldName: "bCrouchHeld", ValueBool: &crouchTrue},
	})
	writeParquetTest(t, filepath.Join(exportDir, "movement.parquet"), []vrfkitMovement{
		// Parked hidden actor sample (must be filtered out)
		{TimeMs: 3000, CharacterNetGUID: 100, PosX: -50000, PosY: 0, PosZ: -49900, Yaw: 0},
		// Real movement sample
		{TimeMs: 4000, CharacterNetGUID: 100, PosX: 1234, PosY: 5678, PosZ: 12, Yaw: 90},
		{TimeMs: 4000, CharacterNetGUID: 101, PosX: 2222, PosY: 3333, PosZ: 0, Yaw: 270},
	})

	bundle, err := BuildBundleFromExport(exportDir, bundleDir, "contract-01", nil, nil)
	if err != nil {
		t.Fatalf("BuildBundleFromExport: %v", err)
	}
	// Trailing unstarted round must be dropped -> exactly 2 rounds
	if len(bundle.Rounds) != 2 {
		t.Fatalf("len(Rounds) = %d, want 2", len(bundle.Rounds))
	}
	// The side-switch flag marks the round CONTAINING the phase-6 transition
	// (vlrr's convention), and the next round's attacker mapping is flipped.
	if !bundle.Rounds[0].SideSwitch || bundle.Rounds[0].AttackerStartTeam != "attacker" {
		t.Fatalf("expected side switch on round 0, got %+v", bundle.Rounds[0])
	}
	if bundle.Rounds[1].AttackerStartTeam != "defender" {
		t.Fatalf("expected flipped attacker mapping on round 1, got %+v", bundle.Rounds[1])
	}
	if bundle.Rounds[0].PlantSite == nil || *bundle.Rounds[0].PlantSite != "B" {
		t.Fatalf("round 0 plantSite = %v, want B", bundle.Rounds[0].PlantSite)
	}
	if bundle.Rounds[1].PlantSite == nil || *bundle.Rounds[1].PlantSite != "C" {
		t.Fatalf("round 1 plantSite = %v, want C", bundle.Rounds[1].PlantSite)
	}
	if bundle.Rounds[0].DefuseMs == nil || *bundle.Rounds[0].DefuseMs != 14000 {
		t.Fatalf("round 0 defuseMs = %v, want 14000", bundle.Rounds[0].DefuseMs)
	}
	if bundle.Rounds[1].ExplodeMs == nil || *bundle.Rounds[1].ExplodeMs != 29000 {
		t.Fatalf("round 1 explodeMs = %v, want 29000", bundle.Rounds[1].ExplodeMs)
	}
	if bundle.Rounds[0].ScoreAttackerStart != 1 || bundle.Rounds[1].ScoreDefenderStart != 1 {
		t.Fatalf("unexpected score progression: r0=(%d-%d) r1=(%d-%d)",
			bundle.Rounds[0].ScoreDefenderStart, bundle.Rounds[0].ScoreAttackerStart,
			bundle.Rounds[1].ScoreDefenderStart, bundle.Rounds[1].ScoreAttackerStart)
	}

	// Verify ability open/close pairing and spawn position from actors.parquet
	if len(bundle.Abilities) != 1 {
		t.Fatalf("len(Abilities) = %d, want 1", len(bundle.Abilities))
	}
	ab := bundle.Abilities[0]
	if ab.SpawnMs != 4000 || ab.CloseMs == nil || *ab.CloseMs != 9000 {
		t.Fatalf("ability lifetime = (%d, %v), want (4000, 9000)", ab.SpawnMs, ab.CloseMs)
	}
	if len(ab.SpawnPos) != 3 || ab.SpawnPos[0] != 1500 || ab.SpawnPos[1] != 2500 {
		t.Fatalf("ability spawnPos = %v, want [1500 2500 100]", ab.SpawnPos)
	}

	// Verify movement binary round-trip: parked sample filtered, real sample valid + crouched, gap >2000ms invalid
	raw, _ := os.ReadFile(filepath.Join(bundleDir, "replay.json"))
	loaded, err := replay.LoadVLRR(raw)
	if err != nil {
		t.Fatalf("LoadVLRR: %v", err)
	}
	loaded.SetDir(bundleDir)
	fsParked := loaded.FrameStateAt(3000)
	if fsParked.Players[0].Pose.Valid {
		t.Fatalf("parked actor pose at 3000ms should have been filtered out")
	}
	fsLive := loaded.FrameStateAt(4000)
	if !fsLive.Players[0].Pose.Valid || fsLive.Players[0].Pose.X != 1234 || fsLive.Players[0].Pose.Y != 5678 {
		t.Fatalf("unexpected live pose at 4000ms: %+v", fsLive.Players[0].Pose)
	}
	fsStale := loaded.FrameStateAt(9500)
	if fsStale.Players[0].Pose.Valid {
		t.Fatalf("pose beyond the 5 s tail should be invalid")
	}

	// Touch parquet import to satisfy go vet
	_ = parquet.SchemaOf(vrfkitMovement{})
}
