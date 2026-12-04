package replay

import (
	"os"
	"path/filepath"
	"testing"
)

// findSampleVLRR returns a real vlrr replay.json from the sibling vlrr
// workspace, skipping the test where it is not checked out.
func findSampleVLRR(t *testing.T) (bundleDir, replayPath string) {
	t.Helper()
	root := filepath.Join("..", "..", "..", "vlrr", "cache", "replays")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Skipf("no vlrr replay cache at %s: %v", root, err)
	}
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		dir := filepath.Join(root, ent.Name(), "bundle")
		path := filepath.Join(dir, "replay.json")
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return dir, path
		}
	}
	t.Skipf("no vlrr replay bundle under %s", root)
	return "", ""
}

func TestLoadVLRRRealReplay(t *testing.T) {
	dir, path := findSampleVLRR(t)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	b, err := LoadVLRR(raw)
	if err != nil {
		t.Fatalf("LoadVLRR(%s): %v", path, err)
	}
	if len(b.Players) != 10 {
		t.Fatalf("players = %d, want 10", len(b.Players))
	}
	if len(b.Rounds) == 0 {
		t.Fatal("rounds = 0, want at least one")
	}
	if b.MapURL == "" {
		t.Error("mapUrl is empty")
	}
	if b.DurationMs <= 0 {
		t.Errorf("durationMs = %d, want > 0", b.DurationMs)
	}
	slots := make(map[int]bool, len(b.Players))
	for _, p := range b.Players {
		if slots[p.Slot] {
			t.Errorf("duplicate slot %d", p.Slot)
		}
		slots[p.Slot] = true
	}
	b.SetDir(dir)
	round := b.Rounds[0]
	if round.MovementFile == "" {
		t.Fatal("first round has no movementFile")
	}
	// Sample the middle of the first round: at least one player should have a
	// pose, and every pose must be inside the map's world coordinates.
	mid := float64(round.ResetMs+round.EndMs) / 2
	poses := b.PoseAt(0, mid)
	if len(poses) != 10 {
		t.Fatalf("PoseAt returned %d poses, want 10", len(poses))
	}
	valid := 0
	for slot, p := range poses {
		if p.Valid {
			valid++
			if p.X == 0 && p.Y == 0 {
				t.Errorf("slot %d has a valid pose at the world origin", slot)
			}
			if p.Yaw < 0 || p.Yaw >= 360 {
				t.Errorf("slot %d yaw = %v, want [0, 360)", slot, p.Yaw)
			}
		}
	}
	if valid == 0 {
		t.Errorf("no valid poses at %v ms in round 1", mid)
	}
	// The first round's phase at its midpoint is not the post-round.
	if got := round.PhaseAt(mid); got.Phase == PhasePost {
		t.Errorf("PhaseAt(%v) = post, want buy/live/planted", mid)
	}
}

func TestLoadVLRRRejectsV2T(t *testing.T) {
	v2t := []byte(`{"replayData":{"map":"lotus","roster":{},"rounds":[]}}`)
	if _, err := LoadVLRR(v2t); err == nil {
		t.Fatal("LoadVLRR accepted a v2t ReplayDocument")
	}
	if _, err := LoadVLRR(nil); err == nil {
		t.Fatal("LoadVLRR accepted empty JSON")
	}
	if _, err := LoadVLRR([]byte(`{"rounds":[]}`)); err == nil {
		t.Fatal("LoadVLRR accepted a bundle without rounds")
	}
}
