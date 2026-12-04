package nativeui

// A synthetic, self-contained replay corpus for the tests that must also run
// where the developer's sibling v2t/vlrr workspaces are absent (CI): the
// responsive layout checks, the desktop shell and the inline title rename.
//
// A developer machine's real local corpus is preferred when it has a vlrr
// replay, so those tests keep exercising real data there; otherwise these
// helpers write a minimal vlrr bundle (one round, ten players, a movement
// binary) into a temp directory and build the app over it. That is what stops
// the layout regression tests from silently skipping in CI, which is how the
// 960x600 map-height regression (UI-1) shipped unnoticed.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/library"
)

const (
	// syntheticReplayID names the synthetic vlrr replay. The library derives
	// the title from the bundle's summary.json, so the tests never depend on a
	// real replay's title.
	syntheticReplayID = "synthetic-lotus-0001"
	// syntheticMapURL ends in the map's code name so library.mapNameFromURL
	// resolves it to Lotus without an asset catalog.
	syntheticMapURL = "https://valorant-api.com/v1/maps/jam"
)

// syntheticPaths writes the synthetic corpus under t.TempDir and returns the
// Paths pointing at it: a fresh data directory, the synthetic vlrr replay
// cache, and no v2t library or asset caches (a CI checkout ships no
// resources/assets tree).
func syntheticPaths(t *testing.T) config.Paths {
	t.Helper()
	root := t.TempDir()
	replaysDir := filepath.Join(root, "vlrr", "cache", "replays")
	bundleDir := filepath.Join(replaysDir, syntheticReplayID, "bundle")
	if err := os.MkdirAll(filepath.Join(bundleDir, "rounds"), 0o755); err != nil {
		t.Fatalf("create synthetic bundle dir: %v", err)
	}
	writeSyntheticReplayJSON(t, filepath.Join(bundleDir, "replay.json"))
	writeSyntheticSummaryJSON(t, filepath.Join(bundleDir, "summary.json"))
	writeSyntheticMovement(t, filepath.Join(bundleDir, "rounds", "round-01.bin"))

	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("create synthetic data dir: %v", err)
	}
	return config.Paths{
		VLRRRootDir:    filepath.Join(root, "vlrr"),
		VLRRReplaysDir: replaysDir,
		DataDir:        dataDir,
	}
}

// writeSyntheticReplayJSON writes the minimal vlrr ReplayBundle the replay
// loader accepts: BundleVersion, a supported map URL, ten players and one round
// whose timings describe a real round.
func writeSyntheticReplayJSON(t *testing.T, path string) {
	t.Helper()
	players := make([]map[string]any, 0, 10)
	agents := []string{"Alpha", "Bravo", "Charlie", "Delta", "Echo",
		"Foxtrot", "Golf", "Hotel", "India", "Juliett"}
	for slot := range agents {
		team := "defender"
		rawTeam := "Blue"
		if slot >= 5 {
			team, rawTeam = "attacker", "Red"
		}
		players = append(players, map[string]any{
			"subject":       "synthetic-" + agents[slot],
			"agentUuid":     "",
			"agentName":     agents[slot],
			"developerName": agents[slot],
			"startTeam":     team,
			"rawTeam":       rawTeam,
			"slot":          slot,
		})
	}
	bundle := map[string]any{
		"version":      7, // replay.BundleVersion
		"replayId":     syntheticReplayID,
		"matchId":      "synthetic-match-0001",
		"mapUrl":       syntheticMapURL,
		"durationMs":   120000,
		"timestampUtc": "2026-01-01T00:00:00Z",
		"players":      players,
		"rounds": []map[string]any{{
			"index":              0,
			"roundNumber":        0,
			"resetMs":            0,
			"startMs":            0,
			"buyEndMs":           30000,
			"endMs":              115000,
			"movementFile":       "rounds/round-01.bin",
			"scoreDefenderStart": 0,
			"scoreAttackerStart": 0,
		}},
		"spike": map[string]any{},
	}
	raw, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		t.Fatalf("encode synthetic replay.json: %v", err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write synthetic replay.json: %v", err)
	}
}

// writeSyntheticSummaryJSON writes the bundle summary the library reads for the
// map name and duration, so the library row and the replay title are stable.
func writeSyntheticSummaryJSON(t *testing.T, path string) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"version":    7,
		"mapUrl":     syntheticMapURL,
		"mapName":    "Lotus",
		"durationMs": 120000,
	})
	if err != nil {
		t.Fatalf("encode synthetic summary.json: %v", err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write synthetic summary.json: %v", err)
	}
}

// writeSyntheticMovement writes one round's movement binary: the 4 x uint32
// header and one frame per second of the round, with ten players spread around
// the map so the replay frame has poses to draw.
func writeSyntheticMovement(t *testing.T, path string) {
	t.Helper()
	const (
		frames  = 120
		players = 10
		stepMs  = 1000
	)
	var buf bytes.Buffer
	for _, h := range []uint32{frames, 0, stepMs, players} {
		if err := binary.Write(&buf, binary.LittleEndian, h); err != nil {
			t.Fatalf("encode synthetic movement header: %v", err)
		}
	}
	for frame := 0; frame < frames; frame++ {
		for slot := 0; slot < players; slot++ {
			samples := []float32{
				float32(-3000 + slot*600 + frame*10), // x, world cm
				float32(2000 + slot*200),             // y, world cm
				0,                                    // z
				90,                                   // yaw, degrees
				0,                                    // flags
			}
			for _, sample := range samples {
				if err := binary.Write(&buf, binary.LittleEndian, sample); err != nil {
					t.Fatalf("encode synthetic movement sample: %v", err)
				}
			}
		}
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write synthetic movement binary: %v", err)
	}
}

// hasVLRRReplay reports whether the library has a replay the shared harnesses
// can open.
func hasVLRRReplay(a *App) bool {
	for _, item := range a.items {
		if item.Source == library.SourceVLRR {
			return true
		}
	}
	return false
}

// portableCorpusApp builds an app over the real local corpus when it has a
// vlrr replay, else over the synthetic one. Tests that use it therefore run in
// CI as well as on a developer machine.
func portableCorpusApp(t *testing.T) (*App, config.Paths) {
	t.Helper()
	paths := testPaths(t)
	a := New(paths)
	if hasVLRRReplay(a) {
		return a, paths
	}
	synthetic := syntheticPaths(t)
	a = New(synthetic)
	if !hasVLRRReplay(a) {
		t.Fatalf("the synthetic corpus produced no loadable vlrr replay; items: %+v", a.items)
	}
	return a, synthetic
}

// portableVLRR returns the first vlrr replay of a portableCorpusApp.
func portableVLRR(t *testing.T, a *App) library.ReplaySummary {
	t.Helper()
	for _, item := range a.items {
		if item.Source == library.SourceVLRR {
			return item
		}
	}
	t.Fatalf("no vlrr replay in the portable corpus")
	return library.ReplaySummary{}
}

// newPortableDialogHarness is newDialogHarness over the portable corpus: a real
// local replay on a workstation, the synthetic bundle in CI.
func newPortableDialogHarness(t *testing.T, width, height int) *dialogHarness {
	t.Helper()
	a, paths := portableCorpusApp(t)
	return newDialogHarnessFrom(t, a, paths, width, height)
}
