package adapters

import (
	"context"
	"math"
	"path/filepath"
	"testing"

	"github.com/sitne/vlreplay/internal/spec"
)

func TestLoadRealValorantGSSnapshot(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata", "spec_snapshot")
	store := spec.NewFSStore(dir)
	snap, err := store.LoadSnapshot(context.Background())
	if err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}
	if snap.Build() != "13.11.00.6022148" {
		t.Fatalf("build = %q, want 13.11.00.6022148", snap.Build())
	}
	if snap.Source() != "https://valorant.gs/api/v1" {
		t.Fatalf("source = %q, want https://valorant.gs/api/v1", snap.Source())
	}
	if len(snap.Maps()) < 12 {
		t.Fatalf("maps count = %d, want >= 12 playable maps with valid transforms", len(snap.Maps()))
	}
	if len(snap.Agents()) < 25 {
		t.Fatalf("agents count = %d, want >= 25 real agents", len(snap.Agents()))
	}
	ascent, ok := snap.MapBySlug("ascent")
	if !ok {
		t.Fatalf("ascent not found in real snapshot")
	}
	if len(ascent.Callouts()) == 0 {
		t.Fatalf("ascent has no callouts")
	}
	if len(ascent.Markers()) == 0 {
		t.Fatalf("ascent has no markers")
	}
	// Verify UV <-> World roundtrip on real Ascent transform.
	wx, wy := 6153.585, -6626.2114
	u, v := ascent.Transform.WorldToUV(wx, wy)
	rx, ry := ascent.Transform.UVToWorld(u, v)
	if math.Abs(rx-wx) > 1e-4 || math.Abs(ry-wy) > 1e-4 {
		t.Fatalf("Ascent roundtrip mismatch: got (%.6f, %.6f) want (%.6f, %.6f)", rx, ry, wx, wy)
	}
	t.Logf("Real snapshot OK: build=%s maps=%d agents=%d ascent_callouts=%d ascent_markers=%d",
		snap.Build(), len(snap.Maps()), len(snap.Agents()), len(ascent.Callouts()), len(ascent.Markers()))
}
