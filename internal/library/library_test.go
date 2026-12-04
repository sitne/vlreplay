package library

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sitne/vlreplay/internal/config"
)

func TestListLoadImportAndContainment(t *testing.T) {
	tmp := t.TempDir()
	v2tLib := filepath.Join(tmp, "v2t_lib")
	vlrrDir := filepath.Join(tmp, "vlrr_replays")
	dataDir := filepath.Join(tmp, "data")

	if err := os.MkdirAll(filepath.Join(v2tLib, "matches"), 0o755); err != nil {
		t.Fatal(err)
	}
	v2tPayload := `{"replayData":{"map":"lotus","roster":{"115":{"name":"Munchkin","team":"B"}},"rounds":[{"roundNum":1,"winner":"B","attackerTeam":"A","durationMs":90000,"events":[]}]}}`
	if err := os.WriteFile(filepath.Join(v2tLib, "matches", "abc123.json"), []byte(v2tPayload), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2tLib, "matches", "abc123_analytics.json"), []byte(`{"schemaVersion":1}`), 0o644); err != nil {
		t.Fatal(err)
	}

	vlrrBundle := filepath.Join(vlrrDir, "vrf_match_1", "bundle")
	if err := os.MkdirAll(filepath.Join(vlrrBundle, "rounds"), 0o755); err != nil {
		t.Fatal(err)
	}
	vlrrPayload := `{"version":7,"mapUrl":"/Game/Maps/Jam/Jam","durationMs":120000,"players":[{"agentName":"Omen"}],"rounds":[{"index":0,"roundNumber":0,"scoreDefenderStart":1,"scoreAttackerStart":0,"movementFile":"rounds/r00.bin"}]}`
	if err := os.WriteFile(filepath.Join(vlrrBundle, "replay.json"), []byte(vlrrPayload), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vlrrBundle, "summary.json"), []byte(`{"mapName":"Lotus","mapUrl":"/Game/Maps/Jam/Jam","durationMs":120000}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vlrrBundle, "rounds", "r00.bin"), []byte{1, 2, 3, 4}, 0o644); err != nil {
		t.Fatal(err)
	}

	st := NewStore(config.Paths{
		V2TLibraryDir:  v2tLib,
		VLRRReplaysDir: vlrrDir,
		DataDir:        dataDir,
	})

	items, err := st.ListReplays()
	if err != nil {
		t.Fatalf("ListReplays failed: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 replays (1 v2t + 1 vlrr), got %d: %+v", len(items), items)
	}

	loadedV2T, err := st.LoadReplay("abc123")
	if err != nil {
		t.Fatalf("LoadReplay v2t failed: %v", err)
	}
	if loadedV2T.Source != SourceV2T || len(loadedV2T.AnalyticsJSON) == 0 {
		t.Fatalf("expected v2t source with analytics json")
	}

	loadedVLRR, err := st.LoadReplay("vrf_match_1")
	if err != nil {
		t.Fatalf("LoadReplay vlrr failed: %v", err)
	}
	if loadedVLRR.Source != SourceVLRR || loadedVLRR.MovementBase == "" {
		t.Fatalf("expected vlrr source with movement base")
	}

	if _, err := st.ResolveReplayAsset("vrf_match_1", "../secret.txt"); err == nil {
		t.Fatal("expected path traversal rejection")
	}
	binPath, err := st.ResolveReplayAsset("vrf_match_1", "rounds/r00.bin")
	if err != nil || filepath.Base(binPath) != "r00.bin" {
		t.Fatalf("expected resolved r00.bin, got %q, err=%v", binPath, err)
	}

	impSummary, err := st.ImportReplayBytes("custom-lotus.json", []byte(v2tPayload))
	if err != nil {
		t.Fatalf("ImportReplayBytes failed: %v", err)
	}
	if impSummary.Source != SourceImported || impSummary.RoundCount != 1 {
		t.Fatalf("unexpected imported summary: %+v", impSummary)
	}
	if _, err := st.ImportReplayBytes("invalid.json", []byte(`{"foo":"bar"}`)); err == nil {
		t.Fatal("expected error importing non-replay JSON")
	}
}

func TestValidateIDDottedAndUnsafe(t *testing.T) {
	valid := []string{
		"match.v1-abcdef01",
		"a.b-c_d",
		"match_123",
		"imp_lotus_abcd1234",
		"a.1.b.2",
		strings.Repeat("a", 128),
	}
	for _, id := range valid {
		if err := ValidateID(id); err != nil {
			t.Errorf("ValidateID(%q) = %v, want nil", id, err)
		}
	}

	invalid := []string{
		"",
		".",
		"..",
		"...",
		".hidden",
		"x.",
		"con",
		"CON.txt",
		"lpt1",
		"Com7.backup",
		"a/b",
		`a\b`,
		"a b",
		" a",
		"a ",
		"a\tb",
		"a..b",
		strings.Repeat("a", 129),
	}
	for _, id := range invalid {
		if err := ValidateID(id); err == nil {
			t.Errorf("ValidateID(%q) = nil, want error", id)
		}
	}
}

func TestListAndLoadDottedVLRRReplayID(t *testing.T) {
	tmp := t.TempDir()
	vlrrDir := filepath.Join(tmp, "replays")
	bundleDir := filepath.Join(vlrrDir, "match.v1-abcd1234", "bundle")
	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	replayPayload := `{"version":7,"mapUrl":"/Game/Maps/Jam/Jam","durationMs":120000,"players":[{"agentName":"Omen"}],"rounds":[{"index":0,"roundNumber":0,"scoreDefenderStart":1,"scoreAttackerStart":0,"movementFile":"rounds/r00.bin"}]}`
	if err := os.WriteFile(filepath.Join(bundleDir, "replay.json"), []byte(replayPayload), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "summary.json"), []byte(`{"mapName":"Lotus","mapUrl":"/Game/Maps/Jam/Jam","durationMs":120000}`), 0o644); err != nil {
		t.Fatal(err)
	}

	st := NewStore(config.Paths{
		VLRRReplaysDir: vlrrDir,
		DataDir:        filepath.Join(tmp, "data"),
	})

	items, err := st.ListReplays()
	if err != nil {
		t.Fatalf("ListReplays failed: %v", err)
	}
	var found *ReplaySummary
	for i := range items {
		if items[i].ID == "match.v1-abcd1234" {
			found = &items[i]
		}
	}
	if found == nil {
		t.Fatalf("expected dotted vlrr replay id in library list, got %+v", items)
	}
	if found.Source != SourceVLRR || found.MapName != "Lotus" || found.Path == "" {
		t.Fatalf("unexpected dotted replay summary: %+v", found)
	}

	loaded, err := st.LoadReplay("match.v1-abcd1234")
	if err != nil {
		t.Fatalf("LoadReplay(dotted id) failed: %v", err)
	}
	if loaded.Source != SourceVLRR || loaded.ID != "match.v1-abcd1234" {
		t.Fatalf("unexpected loaded replay: %+v", loaded)
	}
	if loaded.MovementBase != "/replays/match.v1-abcd1234/" {
		t.Fatalf("unexpected movement base %q", loaded.MovementBase)
	}
}

// writeFixtureFile writes content and pins its modification time so titles built
// from modTime are deterministic.
func writeFixtureFile(t *testing.T, path, content string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %q: %v", path, err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatalf("chtimes %q: %v", path, err)
	}
}

func TestDefaultTitleUsesLocalTimeAndHidesIDs(t *testing.T) {
	fixed := time.Date(2025, 11, 24, 20, 15, 0, 0, time.Local)
	wantTime := fixed.Format("01/02 15:04")

	v2tPayload := `{"replayData":{"map":"lotus","roster":{"115":{"name":"Munchkin","team":"B"}},"rounds":[{"roundNum":1,"winner":"B","attackerTeam":"A","durationMs":90000,"events":[]}]}}`
	vlrrPayload := `{"version":7,"mapUrl":"/Game/Maps/Jam/Jam","durationMs":120000,"players":[{"agentName":"Omen"}],"rounds":[{"index":0,"roundNumber":0,"scoreDefenderStart":1,"scoreAttackerStart":0}]}`

	cases := []struct {
		name       string
		build      func(t *testing.T, root string) (config.Paths, string)
		wantPrefix string
	}{
		{
			name: "v2t",
			build: func(t *testing.T, root string) (config.Paths, string) {
				libDir := filepath.Join(root, "v2t_lib")
				const id = "94dbf607c284"
				writeFixtureFile(t, filepath.Join(libDir, "matches", id+".json"), v2tPayload, fixed)
				return config.Paths{V2TLibraryDir: libDir}, id
			},
			wantPrefix: "Lotus",
		},
		{
			name: "vlrr dotted id",
			build: func(t *testing.T, root string) (config.Paths, string) {
				replaysDir := filepath.Join(root, "vlrr_replays")
				const id = "match.v1-abcd1234"
				bundle := filepath.Join(replaysDir, id, "bundle")
				writeFixtureFile(t, filepath.Join(bundle, "replay.json"), vlrrPayload, fixed)
				writeFixtureFile(t, filepath.Join(bundle, "summary.json"),
					`{"mapName":"Lotus","mapUrl":"/Game/Maps/Jam/Jam","durationMs":120000}`, fixed)
				return config.Paths{VLRRReplaysDir: replaysDir}, id
			},
			wantPrefix: "Lotus",
		},
		{
			name: "v2t empty map name",
			build: func(t *testing.T, root string) (config.Paths, string) {
				libDir := filepath.Join(root, "v2t_lib")
				const id = "a1b2c3d4e5f6"
				writeFixtureFile(t, filepath.Join(libDir, "matches", id+".json"),
					`{"replayData":{"map":"","roster":{},"rounds":[]}}`, fixed)
				return config.Paths{V2TLibraryDir: libDir}, id
			},
			wantPrefix: "リプレイ",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			paths, id := tc.build(t, t.TempDir())
			items, err := NewStore(paths).ListReplays()
			if err != nil {
				t.Fatalf("ListReplays failed: %v", err)
			}
			var title string
			for _, item := range items {
				if item.ID == id {
					title = item.Title
				}
			}
			if title == "" {
				t.Fatalf("replay %q missing from library list: %+v", id, items)
			}

			want := tc.wantPrefix + " · " + wantTime
			if title != want {
				t.Fatalf("Title = %q, want %q", title, want)
			}
			pattern := "^" + regexp.QuoteMeta(tc.wantPrefix) + ` · \d{2}/\d{2} \d{2}:\d{2}$`
			if !regexp.MustCompile(pattern).MatchString(title) {
				t.Fatalf("Title = %q does not match %q", title, pattern)
			}

			shortID := id
			if len(shortID) > 8 {
				shortID = shortID[:8]
			}
			for _, leak := range []string{id, shortID, "VRF"} {
				if strings.Contains(title, leak) {
					t.Fatalf("Title = %q leaks replay id fragment %q", title, leak)
				}
			}
			if n := len([]rune(title)); n > 60 {
				t.Fatalf("Title = %q is %d runes, want <= 60", title, n)
			}
		})
	}
}

func TestDefaultTitleFallsBackForEmptyMapName(t *testing.T) {
	fixed := time.Date(2025, 1, 2, 15, 4, 0, 0, time.Local)
	want := "リプレイ · " + fixed.Format("01/02 15:04")
	for _, name := range []string{"", "   ", "Unknown", "unknown"} {
		if got := defaultTitle(name, fixed); got != want {
			t.Errorf("defaultTitle(%q) = %q, want %q", name, got, want)
		}
	}
	if got, wantMap := defaultTitle("Lotus", fixed), "Lotus · "+fixed.Format("01/02 15:04"); got != wantMap {
		t.Errorf("defaultTitle(%q) = %q, want %q", "Lotus", got, wantMap)
	}
}

func TestImportReplayBytesRemovesOrphanWhenUnsupported(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	st := NewStore(config.Paths{DataDir: dataDir})

	// Passes the initial replayData/rounds probe but is neither valid v2t nor vlrr.
	if _, err := st.ImportReplayBytes("broken.json", []byte(`{"replayData":123}`)); err == nil {
		t.Fatal("expected unsupported replay structure error")
	}

	impDir := filepath.Join(dataDir, "imported")
	entries, err := os.ReadDir(impDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		t.Fatalf("failed to inspect imported dir: %v", err)
	}
	for _, ent := range entries {
		t.Fatalf("failed import left an orphan file behind: %s", ent.Name())
	}
}
