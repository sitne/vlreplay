package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMigrationResultAndMergeMissingBoundaries pins Migrated() boolean logic
// and nested-directory merging behavior.
func TestMigrationResultAndMergeMissingBoundaries(t *testing.T) {
	if (MigrationResult{}).Migrated() {
		t.Error("empty MigrationResult should not report Migrated")
	}
	if !(MigrationResult{Renamed: true}).Migrated() {
		t.Error("Renamed=true should report Migrated")
	}
	if !(MigrationResult{Copied: 1}).Migrated() {
		t.Error("Copied=1 should report Migrated")
	}
	if (MigrationResult{Copied: -1}).Migrated() {
		t.Error("Copied=-1 should not report Migrated")
	}

	src := t.TempDir()
	dst := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "nested", "a.txt"), []byte("from-src"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "keep.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "keep.txt"), []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}

	copied, skipped, err := mergeMissingFiles(src, dst)
	if err != nil {
		t.Fatalf("mergeMissingFiles: %v", err)
	}
	if copied != 1 || skipped != 1 {
		t.Fatalf("mergeMissingFiles = (copied=%d, skipped=%d), want (1, 1)", copied, skipped)
	}
	got, _ := os.ReadFile(filepath.Join(dst, "keep.txt"))
	if string(got) != "existing" {
		t.Errorf("existing file overwritten: got %q", string(got))
	}
}
