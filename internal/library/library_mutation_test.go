package library

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sitne/vlreplay/internal/config"
)

// TestLibraryPathGuardsAndSorting pins path containment, V2T companion file
// filtering, and replay list sorting/tie-breaking boundaries.
func TestLibraryPathGuardsAndSorting(t *testing.T) {
	base := t.TempDir()

	// sanitizeRelPath rejects traversal.
	if _, err := sanitizeRelPath("foo/../bar.json"); err == nil {
		t.Error("sanitizeRelPath allowed .. traversal")
	}
	if got, err := sanitizeRelPath("/sub/file.json"); err != nil || got != filepath.FromSlash("sub/file.json") {
		t.Errorf("sanitizeRelPath valid = (%q, %v)", got, err)
	}

	// containPath rejects base itself, parent, and sibling escape.
	if _, err := containPath(base, base); err == nil {
		t.Error("containPath allowed baseDir itself (rel == '.')")
	}
	if _, err := containPath(base, filepath.Dir(base)); err == nil {
		t.Error("containPath allowed parent directory")
	}
	if _, err := containPath(base, filepath.Join(base, "..", "escape.json")); err == nil {
		t.Error("containPath allowed ../escape.json")
	}
	if got, err := containPath(base, filepath.Join(base, "ok.json")); err != nil || got == "" {
		t.Errorf("containPath valid = (%q, %v)", got, err)
	}

	// scanV2TMatches skips _analytics.json and _timing.json, keeps real matches,
	// and ListReplays sorts by ModifiedMs desc, then Title asc on tie.
	v2tDir := t.TempDir()
	matchesDir := filepath.Join(v2tDir, "matches")
	if err := os.MkdirAll(matchesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	vlrrDir := t.TempDir()

	writeMap := func(path, mapName string, mod time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte(`{"replayData":{"map":"`+mapName+`","rounds":[{"durationMs":1000,"winner":"A"}]}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	tOld := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	tNew := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)

	writeMap(filepath.Join(matchesDir, "match_b.json"), "Bind", tOld)
	writeMap(filepath.Join(matchesDir, "match_a.json"), "Ascent", tOld)
	writeMap(filepath.Join(matchesDir, "match_a_analytics.json"), "Ascent", tNew)
	writeMap(filepath.Join(matchesDir, "match_a_timing.json"), "Ascent", tNew)
	writeMap(filepath.Join(matchesDir, "match_new.json"), "Haven", tNew)

	// Also verify DataDir/replays and VLRRReplaysDir scanning.
	bundleDir := filepath.Join(vlrrDir, "vlrr_one", "bundle")
	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(bundleDir, "replay.json"), []byte(`{"mapUrl":"/Game/Maps/Triad/Triad","rounds":[{"roundNumber":1,"endMs":1000}]}`), 0o644)
	os.WriteFile(filepath.Join(bundleDir, "events.json"), []byte(`{"rounds":[]}`), 0o644)
	os.Chtimes(filepath.Join(bundleDir, "replay.json"), tOld.Add(-time.Hour), tOld.Add(-time.Hour))

	store := NewStore(config.Paths{
		DataDir:        dataDir,
		V2TLibraryDir:  v2tDir,
		VLRRReplaysDir: vlrrDir,
	})
	items, err := store.ListReplays()
	if err != nil {
		t.Fatalf("ListReplays: %v", err)
	}
	if len(items) != 4 {
		t.Fatalf("got %d replays (%+v), want 4 (skipping _analytics and _timing)", len(items), items)
	}
	if items[0].ID != "match_new" {
		t.Errorf("items[0].ID = %q, want match_new (newest first)", items[0].ID)
	}
	// Tie-break on same ModifiedMs: Title ascending -> match_a before match_b.
	if items[1].ID != "match_a" || items[2].ID != "match_b" {
		t.Errorf("tie-break order = [%s, %s], want [match_a, match_b]", items[1].ID, items[2].ID)
	}
}
