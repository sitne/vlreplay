package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/parquet-go/parquet-go"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/videoexport"
	"github.com/sitne/vlreplay/internal/vrf"
)

// TestStandaloneDataDirLifecycleE2E exercises the complete standalone desktop
// flow with NO sibling vlrr or v2t directories:
// VRF bundle build -> library discover -> load + agent enrich + movement poses -> delete -> 0 items.
func TestStandaloneDataDirLifecycleE2E(t *testing.T) {
	dataDir := t.TempDir()
	exportDir := t.TempDir()
	replayID := "sunset-e2e-12345678"
	bundleDir := filepath.Join(dataDir, "replays", replayID, "bundle")

	// Write minimal valid vrfkit export matching schema.rs
	psGUID := int64(10)
	charGUID := int64(100)
	manifest := vrf.Manifest{
		MatchID: "e2e-01",
		Branch:  "13.10",
		LevelNamesAndTimes: []vrf.ManifestLevel{
			{Name: "/Game/Maps/Juliett/Juliett", Time: 0},
		},
		ElapsedMs: 15000,
		Players: []vrf.ManifestPlayer{
			{Subject: "s0", ActorNetGUID: &psGUID, CharacterNetGUID: &charGUID, Team: "Blue", Agent: "hunter"},
		},
	}
	mRaw, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(exportDir, "manifest.json"), mRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	writePQ := func(name string, rows any) {
		f, err := os.Create(filepath.Join(exportDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		switch r := rows.(type) {
		case []vrf.FieldRow:
			w := parquet.NewGenericWriter[vrf.FieldRow](f)
			_, _ = w.Write(r)
			_ = w.Close()
		case []vrf.MovementRow:
			w := parquet.NewGenericWriter[vrf.MovementRow](f)
			_, _ = w.Write(r)
			_ = w.Close()
		}
	}
	p2, p3, p4, p5 := int64(2), int64(3), int64(4), int64(5)
	writePQ("fields.parquet", []vrf.FieldRow{
		{TimeMs: 0, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: &p2},
		{TimeMs: 1000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: &p3},
		{TimeMs: 3000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: &p4},
		{TimeMs: 12000, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: &p5},
	})
	writePQ("movement.parquet", []vrf.MovementRow{
		{TimeMs: 4000, CharacterNetGUID: 100, PosX: 500, PosY: 600, PosZ: 0, Yaw: 90},
	})

	if _, err := vrf.BuildBundleFromExport(exportDir, bundleDir, replayID, nil, nil); err != nil {
		t.Fatalf("BuildBundleFromExport: %v", err)
	}

	// Standalone Paths: ONLY DataDir + BundledAssetsDir (no VLRRReplaysDir / V2TLibraryDir!)
	bundledDir := filepath.Join(t.TempDir(), "bundled")
	if err := os.MkdirAll(bundledDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(bundledDir, "agents.json"), []byte(`{"status":200,"data":[{"uuid":"320b2a48-4d9b-a075-30f1-1f93a9b638fa","displayName":"Sova","developerName":"Hunter","isPlayableCharacter":true}]}`), 0o644)

	paths := config.Paths{
		DataDir:          dataDir,
		BundledAssetsDir: bundledDir,
		LocalAssetsDir:   filepath.Join(dataDir, "assets"),
	}
	libStore := library.NewStore(paths)
	assetStore := assets.NewStore(paths)
	sessStore := session.NewStore(dataDir)
	ingestMgr := ingest.NewManager(paths)
	exportMgr := videoexport.NewManager(filepath.Join(dataDir, "exports"))
	defer exportMgr.Shutdown()
	svc := NewReplayService(paths, libStore, assetStore, sessStore, ingestMgr, exportMgr, "test", "0.2.1", nil, nil)

	// 1. Discover
	list, err := svc.ListReplays()
	if err != nil || len(list) != 1 || list[0].ID != replayID {
		t.Fatalf("ListReplays = %+v, err=%v", list, err)
	}

	// 2. Load + enrich agent name from BundledAssetsDir + verify movement pose
	loaded, err := libStore.LoadReplay(replayID)
	if err != nil {
		t.Fatalf("LoadReplay: %v", err)
	}
	meta, err := assetStore.GetMetadata()
	if err != nil {
		t.Fatalf("GetMetadata: %v", err)
	}
	bundle, err := replay.Load(loaded, meta)
	if err != nil {
		t.Fatalf("replay.Load: %v", err)
	}
	if bundle.Players[0].AgentName != "Sova" {
		t.Fatalf("expected enriched AgentName Sova, got %q", bundle.Players[0].AgentName)
	}
	bundle.SetDir(bundleDir)
	fs := bundle.FrameStateAt(4000)
	if !fs.Players[0].Pose.Valid || fs.Players[0].Pose.X != 500 || fs.Players[0].Pose.Y != 600 {
		t.Fatalf("expected valid pose (500, 600), got %+v", fs.Players[0].Pose)
	}

	// 3. Delete must succeed on standalone DataDir/replays/<id> (regression test for replay not found)
	delRes, err := svc.DeleteReplay(replayID)
	if err != nil {
		t.Fatalf("DeleteReplay failed on standalone DataDir replay: %v", err)
	}
	if len(delRes.Deleted) == 0 {
		t.Fatalf("expected non-empty Deleted list")
	}
	after, err := svc.ListReplays()
	if err != nil || len(after) != 0 {
		t.Fatalf("expected 0 replays after delete, got %+v (err=%v)", after, err)
	}
}
