package ingest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/sitne/vlreplay/internal/config"
)

// TestFractionProgressClamps keeps the local pipeline's 0..1 values intact.
func TestFractionProgressClamps(t *testing.T) {
	cases := []struct {
		in     float64
		status string
		want   float64
	}{
		{in: 0.08, want: 0.08},
		{in: 1, want: 1},
		{in: 1.5, want: 1},
		{in: -1, want: 0},
		{in: 0.5, status: "completed", want: 1},
	}
	for _, tc := range cases {
		if got := fractionProgress(tc.in, tc.status); got != tc.want {
			t.Errorf("fractionProgress(%v, %q) = %v, want %v", tc.in, tc.status, got, tc.want)
		}
	}
}

// TestIsVRFCachedUsesTheParserPredicate pins the shared predicate: a bundle the
// parser refuses must not be reported as a cached, completed replay. The old
// check only looked at version/mapUrl/player count, so a bundle with no movement
// data at all still counted as cached and the job "completed" without parsing.
func TestIsVRFCachedUsesTheParserPredicate(t *testing.T) {
	dataDir := t.TempDir()
	mgr := NewManager(config.Paths{DataDir: dataDir})

	const id = "match-nomovement-1234"
	bundleDir := filepath.Join(dataDir, "replays", id, "bundle")
	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	players := make([]map[string]any, 10)
	for i := range players {
		players[i] = map[string]any{"slot": i, "agentName": "Omen"}
	}
	payload, err := json.Marshal(map[string]any{
		"version": 7, "mapUrl": "/Game/Maps/Jam/Jam", "durationMs": 1000,
		"players": players,
		"rounds":  []map[string]any{{"index": 0, "roundNumber": 0, "resetMs": 0, "startMs": 0, "buyEndMs": 100, "endMs": 1000}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "replay.json"), payload, 0o644); err != nil {
		t.Fatal(err)
	}

	if mgr.isVRFCached(id) {
		t.Errorf("isVRFCached(%q) = true for a bundle with no movement data, which the parser refuses", id)
	}
}
