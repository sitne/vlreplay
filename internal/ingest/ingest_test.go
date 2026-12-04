package ingest

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/session"
)

func TestComputeIDDiscoverAndCachedVRF(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", filepath.Join(tmp, "empty_localappdata"))
	vlrrRoot := filepath.Join(tmp, "vlrr")
	replaysDir := filepath.Join(vlrrRoot, "cache", "replays")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(vlrrRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	sampleVRF := filepath.Join(vlrrRoot, "demo_match.vrf")
	payload := bytes.Repeat([]byte("VRFDATA"), 15000) // > 64 KiB to exercise head+tail hash
	if err := os.WriteFile(sampleVRF, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	rid, size, _, err := ComputeVRFReplayID(sampleVRF)
	if err != nil {
		t.Fatalf("ComputeVRFReplayID failed: %v", err)
	}
	if size != int64(len(payload)) || len(rid) < 12 {
		t.Fatalf("unexpected replay ID / size: %s (%d)", rid, size)
	}

	// Pre-populate a cache entry the parser can actually serve: the ingest job
	// now asks vrf.BundleUsable, the same predicate the pipeline uses, so an
	// unreadable bundle is no longer reported as cached.
	writeUsableVRFBundle(t, filepath.Join(replaysDir, rid, "bundle"), rid)

	mgr := NewManager(config.Paths{
		VLRRRootDir:    vlrrRoot,
		VLRRReplaysDir: replaysDir,
		DataDir:        dataDir,
	})
	items, err := mgr.ListLocalVRFs()
	if err != nil {
		t.Fatalf("ListLocalVRFs failed: %v", err)
	}
	if len(items) != 1 || items[0].ReplayID != rid || !items[0].Cached {
		t.Fatalf("expected 1 cached local VRF item, got %+v", items)
	}

	job, err := mgr.StartLocalVRFJob(items[0].VRFKey)
	if err != nil {
		t.Fatalf("StartLocalVRFJob failed: %v", err)
	}
	if job.Status != "completed" || job.ReplayID != rid {
		t.Fatalf("expected immediate cached completion, got %+v", job)
	}
}

func TestUploadAndParseVRFRunner(t *testing.T) {
	tmp := t.TempDir()
	mgr := NewManager(config.Paths{
		VLRRRootDir:    tmp,
		VLRRReplaysDir: filepath.Join(tmp, "replays"),
		DataDir:        filepath.Join(tmp, "data"),
	})
	mgr.vrfRunner = func(vrfPath string, onProgress func(float64, string)) (string, error) {
		onProgress(0.5, "extracting movement")
		rid, _, _, _ := ComputeVRFReplayID(vrfPath)
		return rid, nil
	}

	if _, err := mgr.UploadAndParseVRF("bad.json", bytes.NewBufferString("{}")); err == nil {
		t.Fatal("expected rejection for non-.vrf extension")
	}

	job, err := mgr.UploadAndParseVRF("scrim_lotus.vrf", bytes.NewBufferString("fake-vrf-bytes"))
	if err != nil {
		t.Fatalf("UploadAndParseVRF failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur, err := mgr.GetJob(job.JobID)
		if err != nil {
			t.Fatal(err)
		}
		if cur.Status == "completed" {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timed out waiting for VRF parse job completion")
}

func TestStartVRFFileJobZeroCopyAndNotify(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	srcPath := filepath.Join(tmp, "direct_match.vrf")
	if err := os.WriteFile(srcPath, []byte("direct-vrf-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(config.Paths{
		VLRRRootDir:    tmp,
		VLRRReplaysDir: filepath.Join(tmp, "replays"),
		DataDir:        dataDir,
	})
	var gotPath string
	mgr.vrfRunner = func(vrfPath string, onProgress func(float64, string)) (string, error) {
		gotPath = vrfPath
		onProgress(0.5, "parsing")
		rid, _, _, _ := ComputeVRFReplayID(vrfPath)
		return rid, nil
	}
	var notifyCount atomic.Int32
	mgr.SetOnJobChange(func() {
		notifyCount.Add(1)
	})

	if _, err := mgr.StartVRFFileJob(filepath.Join(tmp, "bad.json")); err == nil {
		t.Fatal("expected rejection for non-.vrf extension")
	}

	job, err := mgr.StartVRFFileJob(srcPath)
	if err != nil {
		t.Fatalf("StartVRFFileJob failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur, err := mgr.GetJob(job.JobID)
		if err != nil {
			t.Fatal(err)
		}
		if cur.Status == "completed" {
			if gotPath != srcPath {
				t.Fatalf("vrfRunner got %q, want original path %q", gotPath, srcPath)
			}
			if _, err := os.Stat(filepath.Join(dataDir, "uploads")); !os.IsNotExist(err) {
				t.Fatalf("uploads directory should not be created for zero-copy local VRF, stat err=%v", err)
			}
			if notifyCount.Load() < 2 {
				t.Fatalf("expected onJobChange notifications >= 2, got %d", notifyCount.Load())
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timed out waiting for zero-copy VRF parse job completion")
}

func TestValidateVLRURL(t *testing.T) {
	valid := []struct{ raw, want string }{
		{"https://www.vlr.gg/12345/foo", "https://www.vlr.gg/12345/foo"},
		{"vlr.gg/12345", "https://vlr.gg/12345"},
		{"http://vlr.gg/999", "http://vlr.gg/999"},
		{"  https://vlr.gg/42  ", "https://vlr.gg/42"},
	}
	for _, tc := range valid {
		got, err := validateVLRURL(tc.raw)
		if err != nil {
			t.Errorf("validateVLRURL(%q) = error %v, want nil", tc.raw, err)
			continue
		}
		if got != tc.want {
			t.Errorf("validateVLRURL(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
	if _, err := validateVLRURL("HTTPS://VLR.GG/7"); err != nil {
		t.Errorf("validateVLRURL(uppercase scheme/host) = %v, want nil", err)
	}

	invalid := []string{
		"",
		"   ",
		"https://evil.example/?u=vlr.gg/12345",
		"https://vlr.gg.evil.com/123",
		"https://evil.example/vlr.gg/123",
		"https://vlr.gg/abc",
		"https://vlr.gg",
		"https://vlr.gg/",
		"ftp://vlr.gg/123",
		"javascript:alert(1)",
		"//vlr.gg/123",
		"https://evil.example@vlr.gg/123",
	}
	for _, raw := range invalid {
		if _, err := validateVLRURL(raw); err == nil {
			t.Errorf("validateVLRURL(%q) = nil, want error", raw)
		}
	}
}

func TestInspectVLRRejectsLookalikeURLsWithoutNetwork(t *testing.T) {
	// Invalid hosts must be rejected before any HTTP call is attempted.
	mgr := NewManager(config.Paths{DataDir: t.TempDir()})
	for _, raw := range []string{
		"https://evil.example/?u=vlr.gg/12345",
		"https://vlr.gg.evil.com/123",
	} {
		if _, err := mgr.InspectVLR(raw); err == nil || !strings.Contains(err.Error(), "invalid VLR.gg match URL") {
			t.Errorf("InspectVLR(%q) = %v, want pre-network 'invalid VLR.gg match URL'", raw, err)
		}
	}
}

func TestComputeVRFReplayIDWithDottedStemIsAcceptedByStores(t *testing.T) {
	vrfPath := filepath.Join(t.TempDir(), "match.v1.vrf")
	if err := os.WriteFile(vrfPath, []byte("fake-vrf-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	rid, _, _, err := ComputeVRFReplayID(vrfPath)
	if err != nil {
		t.Fatalf("ComputeVRFReplayID failed: %v", err)
	}
	if !strings.Contains(rid, ".") {
		t.Fatalf("expected a dotted replay id derived from a dotted .vrf name, got %q", rid)
	}
	if err := library.ValidateID(rid); err != nil {
		t.Fatalf("library must accept vlrr-derived replay id %q: %v", rid, err)
	}
	if err := session.ValidateID(rid); err != nil {
		t.Fatalf("session store must accept vlrr-derived replay id %q: %v", rid, err)
	}
}

// writeUsableVRFBundle writes a bundle that vrf.BundleUsable accepts: the pinned
// version, a map, ten players, one round and a movement binary with live
// samples.
func writeUsableVRFBundle(t *testing.T, bundleDir, replayID string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(bundleDir, "rounds"), 0o755); err != nil {
		t.Fatal(err)
	}
	players := make([]map[string]any, 10)
	for i := range players {
		players[i] = map[string]any{"slot": i, "agentName": "Omen"}
	}
	replayJSON, err := json.Marshal(map[string]any{
		"version": 7, "replayId": replayID, "mapUrl": "/Game/Maps/Jam/Jam", "durationMs": 80,
		"players": players,
		"rounds": []map[string]any{{
			"index": 0, "roundNumber": 0, "resetMs": 0, "startMs": 0,
			"buyEndMs": 40, "endMs": 80, "movementFile": "rounds/r00.bin",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "replay.json"), replayJSON, 0o644); err != nil {
		t.Fatal(err)
	}
	summary := []byte(`{"version":7,"replayId":"` + replayID + `","mapUrl":"/Game/Maps/Jam/Jam","mapName":"Lotus","durationMs":80,"roundCount":1}`)
	if err := os.WriteFile(filepath.Join(bundleDir, "summary.json"), summary, 0o644); err != nil {
		t.Fatal(err)
	}

	const frames, playersPerFrame = 2, 10
	bin := make([]byte, 16+frames*playersPerFrame*5*4)
	binary.LittleEndian.PutUint32(bin[0:4], frames)
	binary.LittleEndian.PutUint32(bin[4:8], 0)   // startMs
	binary.LittleEndian.PutUint32(bin[8:12], 40) // stepMs
	binary.LittleEndian.PutUint32(bin[12:16], playersPerFrame)
	for f := 0; f < frames; f++ {
		for p := 0; p < playersPerFrame; p++ {
			off := 16 + (f*playersPerFrame+p)*5*4
			binary.LittleEndian.PutUint32(bin[off:], math.Float32bits(float32(100+f)))
			binary.LittleEndian.PutUint32(bin[off+4:], math.Float32bits(float32(100+p)))
			binary.LittleEndian.PutUint32(bin[off+8:], math.Float32bits(0))
			binary.LittleEndian.PutUint32(bin[off+12:], math.Float32bits(90))
			binary.LittleEndian.PutUint32(bin[off+16:], math.Float32bits(1)) // flags: valid
		}
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "rounds", "r00.bin"), bin, 0o644); err != nil {
		t.Fatal(err)
	}
}
