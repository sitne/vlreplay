package titles

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return raw
}

func TestSetGetClear(t *testing.T) {
	store := NewStore(t.TempDir())
	if got := store.Get("match.v1-abc"); got != "" {
		t.Fatalf("expected empty title before set, got %q", got)
	}

	saved, err := store.Set("match.v1-abc", "  Bind   retakes ")
	if err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	if saved != "Bind retakes" {
		t.Fatalf("expected whitespace-collapsed title, got %q", saved)
	}
	if got := store.Get("match.v1-abc"); got != "Bind retakes" {
		t.Fatalf("Get returned %q", got)
	}

	cleared, err := store.Set("match.v1-abc", "   \n\t ")
	if err != nil {
		t.Fatalf("clear failed: %v", err)
	}
	if cleared != "" {
		t.Fatalf("expected empty saved title on clear, got %q", cleared)
	}
	if got := store.Get("match.v1-abc"); got != "" {
		t.Fatalf("expected override removed, got %q", got)
	}
}

func TestSetsArePersistedAtomicallyAndReadable(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	if _, err := store.Set("id-one", "First"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Set("id-two", "Second"); err != nil {
		t.Fatal(err)
	}

	raw := readFile(t, store.Path())
	var onDisk map[string]string
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("replay_titles.json is not valid JSON: %v (%s)", err, raw)
	}
	if onDisk["id-one"] != "First" || onDisk["id-two"] != "Second" {
		t.Fatalf("unexpected on-disk titles: %v", onDisk)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), ".tmp") {
			t.Fatalf("atomic write left a temp file behind: %s", ent.Name())
		}
	}

	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o644 {
		t.Fatalf("expected 0644 permissions, got %v", info.Mode().Perm())
	}
	if runtime.GOOS == "windows" && info.IsDir() {
		t.Fatalf("expected a regular file, got a directory")
	}

	// A second store over the same directory sees the persisted map.
	if got := NewStore(dir).Get("id-two"); got != "Second" {
		t.Fatalf("reloaded store returned %q", got)
	}
	if list := NewStore(dir).List(); len(list) != 2 {
		t.Fatalf("expected 2 titles after reload, got %v", list)
	}
}

func TestCorruptOrMissingFileIsTolerated(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	if list := store.List(); len(list) != 0 {
		t.Fatalf("expected empty list for missing file, got %v", list)
	}
	if _, err := store.Set("id-one", "Title"); err != nil {
		t.Fatalf("Set on missing file failed: %v", err)
	}

	for _, corrupt := range []string{"{not json", `["a","b"]`, `{"id-one":42,"id-two":"kept"}`} {
		if err := os.WriteFile(store.Path(), []byte(corrupt), 0o644); err != nil {
			t.Fatal(err)
		}
		list := store.List()
		if corrupt == `{"id-one":42,"id-two":"kept"}` {
			if list["id-two"] != "kept" || len(list) != 1 {
				t.Fatalf("expected non-string values to be dropped, got %v", list)
			}
		} else if len(list) != 0 {
			t.Fatalf("expected corrupt file (%s) to load as empty, got %v", corrupt, list)
		}
		if got := store.Get("id-one"); got != "" && corrupt != `{"id-one":42,"id-two":"kept"}` {
			t.Fatalf("expected empty Get for corrupt file, got %q", got)
		}
	}

	// A corrupt file is overwritten cleanly by the next write, keeping the
	// entries that were still valid.
	if _, err := store.Set("id-three", "Recovered"); err != nil {
		t.Fatalf("Set after corrupt file failed: %v", err)
	}
	var onDisk map[string]string
	if err := json.Unmarshal(readFile(t, store.Path()), &onDisk); err != nil {
		t.Fatalf("recovered file is not valid JSON: %v", err)
	}
	if onDisk["id-three"] != "Recovered" || onDisk["id-two"] != "kept" || len(onDisk) != 2 {
		t.Fatalf("unexpected recovered map: %v", onDisk)
	}
}

func TestInvalidIDsRejected(t *testing.T) {
	store := NewStore(t.TempDir())
	for _, id := range []string{"", "..", "a/b", "a\\b", ".hidden", "CON.txt", "name.", "a b"} {
		if _, err := store.Set(id, "x"); err == nil {
			t.Fatalf("expected Set(%q) to be rejected", id)
		}
		if _, err := store.Delete(id); err == nil {
			t.Fatalf("expected Delete(%q) to be rejected", id)
		}
	}
	if _, err := store.Set("match.v1-abcdef01", "ok"); err != nil {
		t.Fatalf("valid dotted id should be accepted: %v", err)
	}
}

func TestTitleLengthIsCappedAt120Runes(t *testing.T) {
	store := NewStore(t.TempDir())
	long := strings.Repeat("あ", 140)
	saved, err := store.Set("id-one", long+"   ")
	if err != nil {
		t.Fatal(err)
	}
	if got := utf8.RuneCountInString(saved); got != MaxTitleLen {
		t.Fatalf("expected %d runes, got %d", MaxTitleLen, got)
	}
	if strings.HasSuffix(saved, " ") {
		t.Fatal("capped title must not end with a space")
	}
}

func TestDeleteReportsWhetherOverrideExisted(t *testing.T) {
	store := NewStore(t.TempDir())
	if removed, err := store.Delete("id-one"); err != nil || removed {
		t.Fatalf("expected no-op delete for missing title, removed=%v err=%v", removed, err)
	}
	if _, err := store.Set("id-one", "T"); err != nil {
		t.Fatal(err)
	}
	removed, err := store.Delete("id-one")
	if err != nil || !removed {
		t.Fatalf("expected removed=true, got removed=%v err=%v", removed, err)
	}
	if got := store.Get("id-one"); got != "" {
		t.Fatalf("expected title to be gone, got %q", got)
	}
}

func TestStorePathIsInsideDataDir(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	if filepath.Dir(store.Path()) != dir {
		t.Fatalf("expected %s inside %s", store.Path(), dir)
	}
	if filepath.Base(store.Path()) != "replay_titles.json" {
		t.Fatalf("unexpected file name: %s", filepath.Base(store.Path()))
	}
}

// TestCorruptTitlesFileIsQuarantinedAndRecovered pins the way out of a corrupt
// file: List/Get used to hide every override and Set/Delete refused to write, so
// the app could never recover. The unreadable file is now moved aside (kept for
// inspection) and a fresh one is written on the next set.
func TestCorruptTitlesFileIsQuarantinedAndRecovered(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	if err := os.WriteFile(store.Path(), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	if list := store.List(); len(list) != 0 {
		t.Fatalf("List on a corrupt file = %v, want empty", list)
	}
	if _, err := store.Set("id-one", "Round 1"); err != nil {
		t.Fatalf("Set after a corrupt file failed: %v", err)
	}
	if got := store.Get("id-one"); got != "Round 1" {
		t.Fatalf("Get after recovery = %q, want %q", got, "Round 1")
	}

	backups, err := filepath.Glob(filepath.Join(dir, fileName+".corrupt-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 {
		t.Fatalf("quarantined copies = %v, want exactly one", backups)
	}
	raw, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "{not json" {
		t.Errorf("quarantined copy = %q, want the original bytes", raw)
	}
}
