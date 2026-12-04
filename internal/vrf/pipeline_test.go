package vrf

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/parquet-go/parquet-go"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

func writeParquetTest[T any](t *testing.T, path string, rows []T) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	w := parquet.NewGenericWriter[T](f)
	if _, err := w.Write(rows); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close writer %s: %v", path, err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close file %s: %v", path, err)
	}
}

func i64(v int64) *int64     { return &v }
func f64(v float64) *float64 { return &v }
func str(v string) *string   { return &v }

func TestBuildBundleFromExportEndToEnd(t *testing.T) {
	exportDir := t.TempDir()
	bundleDir := filepath.Join(t.TempDir(), "bundle")

	manifest := Manifest{
		MatchID:    "m-001",
		Branch:     "13.10",
		MapURL:     "/Game/Maps/Jam/Jam",
		DurationMs: 20000,
		Players: []ManifestPlayer{
			{Subject: "p1", ActorNetGUID: i64(100), CharacterNetGUID: i64(101), Team: "Blue", Agent: "omen"},
			{Subject: "p2", ActorNetGUID: i64(200), CharacterNetGUID: i64(201), Team: "Red", Agent: "jett"},
		},
	}
	mRaw, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(exportDir, "manifest.json"), mRaw, 0o644); err != nil {
		t.Fatal(err)
	}

	writeParquetTest(t, filepath.Join(exportDir, "actors.parquet"), []ActorRow{
		{ActorNetGUID: 101, ClassPath: "/Game/Characters/Wraith/Wraith_PC_C"},
		{ActorNetGUID: 700, ClassPath: "/Game/Equippables/Guns/Rifles/AK/AssaultRifle_AK.AssaultRifle_AK_C"},
		{TimeMs: 5000, ActorNetGUID: 500, Event: "open", ClassPath: "/Game/Characters/Cashew/Pawn_Cashew_4_Spider_LockOn"},
	})
	writeParquetTest(t, filepath.Join(exportDir, "events.parquet"), []EventRow{
		{Group: "roundStarted", Time1: 1000, Word0: i64(0)},
		{Group: "spikePlanted", Time1: 8000},
	})
	writeParquetTest(t, filepath.Join(exportDir, "fields.parquet"), []FieldRow{
		{TimeMs: 0, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(2)},
		{TimeMs: 1000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(3)},
		{TimeMs: 3000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(4)},
		{TimeMs: 18000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(5)},
		{TimeMs: 8000, ActorNetGUID: 1, FieldName: "PlantedAtSite", ValueI64: i64(0)},
		{TimeMs: 2000, ActorNetGUID: 100, FieldName: "Money", ValueI64: i64(2900)},
		{TimeMs: 4000, ActorNetGUID: 101, FieldName: "MulticastNotifyDamage_Point.LifeChangeEvents[0].LifeResult", ValueF64: f64(82), GroupPath: str("/Script/ShooterGame.DamageableComponent_ClassNetCache")},
		{TimeMs: 4000, ActorNetGUID: 101, FieldName: "CurrentEquippable", ValueI64: i64(700)},
	})
	writeParquetTest(t, filepath.Join(exportDir, "movement.parquet"), []MovementRow{
		{TimeMs: 4000, CharacterNetGUID: 101, PosX: 1200, PosY: 3400, PosZ: 0, Yaw: 90},
		{TimeMs: 4000, CharacterNetGUID: 201, PosX: 5600, PosY: 7800, PosZ: 0, Yaw: 180},
	})

	bundle, err := BuildBundleFromExport(exportDir, bundleDir, "test-vrf-01", nil, nil)
	if err != nil {
		t.Fatalf("BuildBundleFromExport: %v", err)
	}
	if bundle.Version != replay.BundleVersion || len(bundle.Players) != 2 || len(bundle.Rounds) != 1 {
		t.Fatalf("unexpected bundle summary: v=%d players=%d rounds=%d", bundle.Version, len(bundle.Players), len(bundle.Rounds))
	}

	// Verify replay.json + rounds/r00.bin round-trip through internal/replay!
	raw, err := os.ReadFile(filepath.Join(bundleDir, "replay.json"))
	if err != nil {
		t.Fatalf("read replay.json: %v", err)
	}
	loaded, err := replay.LoadVLRR(raw)
	if err != nil {
		t.Fatalf("replay.LoadVLRR: %v", err)
	}
	loaded.SetDir(bundleDir)
	fs := loaded.FrameStateAt(4000)
	if !fs.Players[0].Pose.Valid || fs.Players[0].Pose.X != 1200 || fs.Players[0].Pose.Y != 3400 {
		t.Fatalf("unexpected player 0 pose at 4000ms: %+v", fs.Players[0].Pose)
	}
	if fs.Players[0].Weapon != "Vandal" || fs.Players[0].Money != 2900 || fs.Players[0].Hp != 82 {
		t.Fatalf("unexpected player 0 live state: weapon=%q money=%d hp=%d", fs.Players[0].Weapon, fs.Players[0].Money, fs.Players[0].Hp)
	}
	if len(loaded.Abilities) != 1 || loaded.Abilities[0].Name != "Stealth Drone" {
		t.Fatalf("expected Stealth Drone ability, got %+v", loaded.Abilities)
	}
}

func encodeIntPackedTest(v uint64) []byte {
	var out []byte
	for {
		b := byte((v & 0x7f) << 1)
		v >>= 7
		if v != 0 {
			b |= 1
		}
		out = append(out, b)
		if v == 0 {
			break
		}
	}
	return out
}

func TestBuildBundleObserversTeamsMapAndPhaseGuard(t *testing.T) {
	exportDir := t.TempDir()
	bundleDir := filepath.Join(t.TempDir(), "bundle")

	// 10 real players + 2 observer PlayerStates (no CharacterNetGUID), no team field in manifest,
	// map provided only via level_names_and_times (matching real vrfkit exports).
	players := make([]ManifestPlayer, 0, 12)
	var fields []FieldRow
	var actors []ActorRow
	for i := 0; i < 10; i++ {
		psGUID := int64(1000 + i)
		charGUID := int64(2000 + i)
		players = append(players, ManifestPlayer{
			Subject:          "subj-" + string(rune('a'+i)),
			ActorNetGUID:     i64(psGUID),
			CharacterNetGUID: i64(charGUID),
		})
		actors = append(actors, ActorRow{
			ActorNetGUID: charGUID,
			ClassPath:    "/Game/Characters/Hunter/Hunter_PC_C",
		})
		teamActor := uint64(50) // Blue (defender)
		if i >= 5 {
			teamActor = 51 // Red (attacker)
		}
		fields = append(fields, FieldRow{
			TimeMs:       100,
			ActorNetGUID: psGUID,
			FieldName:    "AssignedTeamState",
			RawBits:      encodeIntPackedTest(teamActor),
		})
	}
	// 2 observers with no character pawn
	players = append(players,
		ManifestPlayer{Subject: "obs-1", ActorNetGUID: i64(1010)},
		ManifestPlayer{Subject: "obs-2", ActorNetGUID: i64(1011)},
	)

	// BaseTeamState TeamComponent -> net_guids 60 (Blue) & 61 (Red)
	fields = append(fields,
		FieldRow{TimeMs: 50, ActorNetGUID: 50, FieldName: "TeamComponent", RawBits: encodeIntPackedTest(60)},
		FieldRow{TimeMs: 50, ActorNetGUID: 51, FieldName: "TeamComponent", RawBits: encodeIntPackedTest(61)},
		// Round 0 with a spurious pre-buy phase-5 blip at 1500ms before buyEndMs at 3000ms
		FieldRow{TimeMs: 0, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(2)},
		FieldRow{TimeMs: 1000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(3)},
		FieldRow{TimeMs: 1500, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(5)},
		FieldRow{TimeMs: 3000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(4)},
		FieldRow{TimeMs: 18000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(5)},
	)

	manifest := Manifest{
		MatchID: "m-002",
		Branch:  "13.10",
		LevelNamesAndTimes: []ManifestLevel{
			{Name: "/Game/Maps/Ascent/Ascent", Time: 0},
		},
		ElapsedMs: 25000,
		Players:   players,
	}
	mRaw, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(exportDir, "manifest.json"), mRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	writeParquetTest(t, filepath.Join(exportDir, "actors.parquet"), actors)
	writeParquetTest(t, filepath.Join(exportDir, "net_guids.parquet"), []NetGUIDRow{
		{NetGUID: 60, Path: str("BlueTeamComponent")},
		{NetGUID: 61, Path: str("RedTeamComponent")},
	})
	writeParquetTest(t, filepath.Join(exportDir, "events.parquet"), []EventRow{
		{Group: "roundStarted", Time1: 1000, Word0: i64(0)},
	})
	writeParquetTest(t, filepath.Join(exportDir, "fields.parquet"), fields)
	writeParquetTest(t, filepath.Join(exportDir, "movement.parquet"), []MovementRow{
		{TimeMs: 4000, CharacterNetGUID: 2000, PosX: 100, PosY: 200, PosZ: 0, Yaw: 45},
	})

	bundle, err := BuildBundleFromExport(exportDir, bundleDir, "test-vrf-02", nil, nil)
	if err != nil {
		t.Fatalf("BuildBundleFromExport: %v", err)
	}
	if bundle.MapURL != "/Game/Maps/Ascent/Ascent" {
		t.Fatalf("MapURL = %q, want /Game/Maps/Ascent/Ascent", bundle.MapURL)
	}
	if len(bundle.Players) != 10 {
		t.Fatalf("len(Players) = %d, want 10 (observers excluded)", len(bundle.Players))
	}
	defCount, atkCount := 0, 0
	for i, pl := range bundle.Players {
		if pl.Slot != i {
			t.Fatalf("player %d has slot %d", i, pl.Slot)
		}
		if pl.StartTeam == "defender" {
			defCount++
		} else if pl.StartTeam == "attacker" {
			atkCount++
		}
	}
	if defCount != 5 || atkCount != 5 {
		t.Fatalf("teams = %d DEF / %d ATK, want 5 / 5", defCount, atkCount)
	}
	if bundle.Rounds[0].PostRoundMs == nil || *bundle.Rounds[0].PostRoundMs != 18000 {
		t.Fatalf("postRoundMs = %v, want 18000 (pre-buy phase-5 blip ignored)", bundle.Rounds[0].PostRoundMs)
	}

	raw, _ := os.ReadFile(filepath.Join(bundleDir, "replay.json"))
	loaded, err := replay.LoadVLRR(raw)
	if err != nil {
		t.Fatalf("LoadVLRR: %v", err)
	}
	loaded.SetDir(bundleDir)
	if warns := append(loaded.Warnings, loaded.ValidateMovements()...); len(warns) != 0 {
		t.Fatalf("expected 0 bundle warnings, got %v", warns)
	}
}

func TestLookupEquippableDynamicFromWeaponsJSON(t *testing.T) {
	meta := &assets.Metadata{
		WeaponsByName: map[string]assets.WeaponAsset{
			"novarifle": {
				DisplayName: "NovaRifle",
				Category:    "EEquippableCategory::Rifle",
				AssetPath:   "ShooterGame/Content/Equippables/Guns/Rifles/Nova/NovaPrimaryAsset",
			},
		},
	}
	info, ok := LookupEquippableWithMeta("/Game/Equippables/Guns/Rifles/Nova/AssaultRifle_Nova.AssaultRifle_Nova_C", meta)
	if !ok || info.Name != "NovaRifle" {
		t.Fatalf("expected dynamic weapon lookup NovaRifle, got %+v (ok=%v)", info, ok)
	}
}
