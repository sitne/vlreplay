package vrf

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/parquet-go/parquet-go"
)

// writeTestManifest writes a minimal vrfkit manifest.json.
func writeTestManifest(t *testing.T, exportDir string, m Manifest) {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exportDir, "manifest.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaContractRejectsRenamedColumn(t *testing.T) {
	exportDir := t.TempDir()
	writeTestManifest(t, exportDir, Manifest{
		LevelNamesAndTimes: []ManifestLevel{{Name: "/Game/Maps/Jam/Jam"}},
		DurationMs:         10000,
		Players:            []ManifestPlayer{{Subject: "p0", ActorNetGUID: i64(10), CharacterNetGUID: i64(100)}},
	})
	writeParquetTest(t, filepath.Join(exportDir, "fields.parquet"), []FieldRow{
		{TimeMs: 0, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(2)},
	})
	// pos_x renamed to pos_x_renamed: the builder must refuse instead of
	// silently reading X=0 for every sample.
	type badMovement struct {
		TimeMs           int64   `parquet:"time_ms"`
		CharacterNetGUID int64   `parquet:"character_net_guid"`
		PosXR            float32 `parquet:"pos_x_renamed"`
		PosY             float32 `parquet:"pos_y"`
		PosZ             float32 `parquet:"pos_z"`
		Yaw              float32 `parquet:"yaw"`
	}
	writeParquetTest(t, filepath.Join(exportDir, "movement.parquet"), []badMovement{
		{TimeMs: 1000, CharacterNetGUID: 100, PosXR: 1, PosY: 2, Yaw: 3},
	})

	_, err := BuildBundleFromExport(exportDir, filepath.Join(t.TempDir(), "bundle"), "schema-01", nil, nil)
	if err == nil {
		t.Fatal("expected a schema mismatch error, got nil")
	}
	if !errors.Is(err, ErrSchemaMismatch) {
		t.Fatalf("expected ErrSchemaMismatch, got %v", err)
	}
}

func TestStrictTablesRejectIncompleteExport(t *testing.T) {
	exportDir := t.TempDir()
	writeTestManifest(t, exportDir, Manifest{
		LevelNamesAndTimes: []ManifestLevel{{Name: "/Game/Maps/Jam/Jam"}},
		DurationMs:         10000,
		Players:            []ManifestPlayer{{Subject: "p0", ActorNetGUID: i64(10), CharacterNetGUID: i64(100)}},
	})
	writeParquetTest(t, filepath.Join(exportDir, "fields.parquet"), []FieldRow{
		{TimeMs: 0, ActorNetGUID: 1, FieldName: "MulticastSetPhase.NewPhase", ValueI64: i64(2)},
	})
	writeParquetTest(t, filepath.Join(exportDir, "movement.parquet"), []MovementRow{
		{TimeMs: 1000, CharacterNetGUID: 100, PosX: 1, PosY: 2, Yaw: 3},
	})
	if _, err := BuildBundleFromExportStrict(exportDir, filepath.Join(t.TempDir(), "bundle"), "strict-01", nil, nil); err == nil {
		t.Fatal("expected an incomplete-export error, got nil")
	}
}

func TestManifestValidationRejectsNonExportJSON(t *testing.T) {
	exportDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(exportDir, "manifest.json"), []byte(`{"hello":"world"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeParquetTest(t, filepath.Join(exportDir, "fields.parquet"), []FieldRow{})
	writeParquetTest(t, filepath.Join(exportDir, "movement.parquet"), []MovementRow{})
	if _, err := BuildBundleFromExport(exportDir, filepath.Join(t.TempDir(), "bundle"), "manifest-01", nil, nil); err == nil {
		t.Fatal("expected manifest validation error, got nil")
	}
}

// TestConcurrentBuildSameCache is the regression test for the same-cache race:
// two builds targeting one bundle directory must serialise instead of
// interleaving staging/replay.json writes.
func TestConcurrentBuildSameCache(t *testing.T) {
	exportDir, _ := writeSemanticsExport(t)
	bundleDir := filepath.Join(t.TempDir(), "bundle")

	const workers = 4
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func() {
			_, err := BuildBundleFromExport(exportDir, bundleDir, "concurrent-01", nil, nil)
			errCh <- err
		}()
	}
	for i := 0; i < workers; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("concurrent build failed: %v", err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(bundleDir, "replay.json"))
	if err != nil {
		t.Fatalf("read replay.json: %v", err)
	}
	if !json.Valid(raw) {
		t.Fatal("replay.json is not valid JSON after concurrent builds")
	}
	// The movement binaries must survive the concurrent writes too.
	if _, err := os.Stat(filepath.Join(bundleDir, "rounds", "r00.bin")); err != nil {
		t.Fatalf("missing movement binary: %v", err)
	}
}

// touchParquetSchema keeps the parquet-go import used by helpers honest.
var _ = parquet.SchemaOf(struct{}{})
