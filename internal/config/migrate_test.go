package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

func mustNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("%s exists (err=%v), want it absent", path, err)
	}
}

// TestMigrateLegacyDataDirAbsent: nothing to migrate, nothing created.
func TestMigrateLegacyDataDirAbsent(t *testing.T) {
	parent := t.TempDir()
	target := filepath.Join(parent, "vlreplay")

	res := MigrateLegacyDataDir(target)
	if len(res.Sources) != 0 || res.Renamed || res.Copied != 0 || res.Err != nil {
		t.Fatalf("unexpected result for absent legacy dirs: %+v", res)
	}
	if res.Migrated() {
		t.Fatalf("Migrated() = true without sources")
	}
	mustNotExist(t, target)
}

// TestMigrateLegacyDataDirEmpty: an empty legacy directory is renamed into
// place and marked, without inventing files.
func TestMigrateLegacyDataDirEmpty(t *testing.T) {
	parent := t.TempDir()
	legacy := filepath.Join(parent, "v2t")
	mkdirs(t, legacy)
	target := filepath.Join(parent, "vlreplay")

	res := MigrateLegacyDataDir(target)
	if !res.Renamed || res.Copied != 0 || res.Err != nil {
		t.Fatalf("unexpected result for empty legacy dir: %+v", res)
	}
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		t.Fatalf("target dir %s missing after rename: %v", target, err)
	}
	if _, err := os.Stat(filepath.Join(target, migrationMarkerName)); err != nil {
		t.Fatalf("migration marker missing: %v", err)
	}
}

// TestMigrateLegacyDataDirRenamesAndMergesBoth covers the normal upgrade path:
// %APPDATA%\v2t (desktop) is renamed into place and %APPDATA%\v2t-go (old
// --web fallback) is merged in without overwriting desktop data.
func TestMigrateLegacyDataDirRenamesAndMergesBoth(t *testing.T) {
	parent := t.TempDir()
	desktop := filepath.Join(parent, "v2t")
	web := filepath.Join(parent, "v2t-go")
	writeFile(t, filepath.Join(desktop, "native_state.json"), `{"desktop":true}`)
	writeFile(t, filepath.Join(desktop, "sessions", "shared.json"), "desktop-version")
	writeFile(t, filepath.Join(desktop, "window-state.json"), "desktop-window")
	writeFile(t, filepath.Join(web, "sessions", "shared.json"), "web-version")
	writeFile(t, filepath.Join(web, "sessions", "web-only.json"), "web-session")
	writeFile(t, filepath.Join(web, "replay_titles.json"), `{"web":true}`)
	writeFile(t, filepath.Join(web, "imported", "imported.vrf"), "replay bytes")
	target := filepath.Join(parent, "vlreplay")

	res := MigrateLegacyDataDir(target)
	if !res.Renamed {
		t.Fatalf("first legacy dir should be renamed, got %+v", res)
	}
	if len(res.Sources) != 2 {
		t.Fatalf("Sources = %v, want both legacy dirs", res.Sources)
	}
	if res.Copied != 3 || res.Skipped != 1 {
		t.Fatalf("Copied/Skipped = %d/%d, want 3/1 (web-only.json, replay_titles.json, imported.vrf copied; shared.json skipped): %+v", res.Copied, res.Skipped, res)
	}
	if res.Err != nil {
		t.Fatalf("unexpected migration error: %v", res.Err)
	}

	if got := readFile(t, filepath.Join(target, "native_state.json")); got != `{"desktop":true}` {
		t.Errorf("native_state.json = %q", got)
	}
	if got := readFile(t, filepath.Join(target, "sessions", "shared.json")); got != "desktop-version" {
		t.Errorf("sessions/shared.json = %q, want the desktop version to win", got)
	}
	for _, name := range []string{"sessions/web-only.json", "replay_titles.json", "imported/imported.vrf"} {
		if _, err := os.Stat(filepath.Join(target, filepath.FromSlash(name))); err != nil {
			t.Errorf("merged file %s missing: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(target, migrationMarkerName)); err != nil {
		t.Errorf("migration marker missing: %v", err)
	}
	// The renamed source is gone; the copied source is kept intact.
	mustNotExist(t, desktop)
	if _, err := os.Stat(filepath.Join(web, "replay_titles.json")); err != nil {
		t.Errorf("copy fallback must not delete source data: %v", err)
	}
}

// TestMigrateLegacyDataDirRenameFailureMerges covers the broken-old-build case
// where %APPDATA%\vlreplay already exists (created before migration ran): the
// rename cannot happen, so files are merged copy-first and existing target
// files are preserved.
func TestMigrateLegacyDataDirRenameFailureMerges(t *testing.T) {
	parent := t.TempDir()
	target := filepath.Join(parent, "vlreplay")
	writeFile(t, filepath.Join(target, "native_state.json"), "target-version")
	writeFile(t, filepath.Join(parent, "v2t", "native_state.json"), "legacy-desktop")
	writeFile(t, filepath.Join(parent, "v2t", "sessions", "a.json"), "a")
	writeFile(t, filepath.Join(parent, "v2t-go", "sessions", "b.json"), "b")

	res := MigrateLegacyDataDir(target)
	if res.Renamed {
		t.Fatalf("rename must fail when the target exists: %+v", res)
	}
	if res.Err != nil {
		t.Fatalf("unexpected migration error: %v", res.Err)
	}
	if res.Copied != 2 || res.Skipped != 1 {
		t.Fatalf("Copied/Skipped = %d/%d, want 2/1: %+v", res.Copied, res.Skipped, res)
	}
	if got := readFile(t, filepath.Join(target, "native_state.json")); got != "target-version" {
		t.Errorf("existing target file was overwritten: %q", got)
	}
	for _, name := range []string{"sessions/a.json", "sessions/b.json"} {
		if _, err := os.Stat(filepath.Join(target, filepath.FromSlash(name))); err != nil {
			t.Errorf("merged file %s missing: %v", name, err)
		}
	}
}

// TestMigrateLegacyDataDirMarkerStopsRepeat: once a migration is marked, a
// later legacy change is not re-merged (the marker records that the upgrade
// already happened; source data is left for the user).
func TestMigrateLegacyDataDirMarkerStopsRepeat(t *testing.T) {
	parent := t.TempDir()
	target := filepath.Join(parent, "vlreplay")
	writeFile(t, filepath.Join(target, "keep.txt"), "target")
	writeFile(t, filepath.Join(parent, "v2t-go", "first.json"), "1")

	first := MigrateLegacyDataDir(target)
	if first.Copied != 1 || first.Err != nil {
		t.Fatalf("first migration: %+v", first)
	}
	writeFile(t, filepath.Join(parent, "v2t-go", "second.json"), "2")
	second := MigrateLegacyDataDir(target)
	if second.Copied != 0 || second.Renamed || second.Err != nil {
		t.Fatalf("second migration should be a no-op: %+v", second)
	}
	mustNotExist(t, filepath.Join(target, "second.json"))
}

// TestMigrateLegacyDataDirDoesNotTouchUnrelatedDirs: siblings with other names
// are not migration sources.
func TestMigrateLegacyDataDirDoesNotTouchUnrelatedDirs(t *testing.T) {
	parent := t.TempDir()
	writeFile(t, filepath.Join(parent, "v2t-old", "x.json"), "x")
	target := filepath.Join(parent, "vlreplay")
	res := MigrateLegacyDataDir(target)
	if len(res.Sources) != 0 || res.Migrated() {
		t.Fatalf("unrelated sibling was treated as legacy data: %+v", res)
	}
	mustNotExist(t, target)
}

// TestMigrateLegacyDataDirSkipsSymlink: special entries are not copied (and do
// not abort the walk).
func TestMigrateLegacyDataDirSkipsSymlink(t *testing.T) {
	if _, err := os.Lstat(os.DevNull); err != nil {
		t.Skip("no /dev/null")
	}
	parent := t.TempDir()
	legacy := filepath.Join(parent, "v2t")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(legacy, "link")
	if err := os.Symlink(os.DevNull, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	writeFile(t, filepath.Join(legacy, "real.json"), "real")
	target := filepath.Join(parent, "vlreplay")
	// Rename moves the whole directory including the symlink, which is fine;
	// force the copy path by creating the target first.
	mkdirs(t, target)
	res := MigrateLegacyDataDir(target)
	if res.Copied != 1 || res.Skipped != 1 || res.Err != nil {
		t.Fatalf("unexpected result: %+v", res)
	}
	if _, err := os.Lstat(filepath.Join(target, "link")); !os.IsNotExist(err) {
		t.Fatalf("symlink was copied: %v", err)
	}
	if got := readFile(t, filepath.Join(target, "real.json")); strings.TrimSpace(got) != "real" {
		t.Fatalf("real.json = %q", got)
	}
}
