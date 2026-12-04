package assets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/config"
)

func TestHybridAssetsAndContainment(t *testing.T) {
	tmp := t.TempDir()
	vlrrDir := filepath.Join(tmp, "vlrr_assets")
	v2tDir := filepath.Join(tmp, "v2t_assets")

	if err := os.MkdirAll(filepath.Join(vlrrDir, "images", "maps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(v2tDir, "maps"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(vlrrDir, "images", "maps", "m1_displayicon.png"), []byte("pngdata"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2tDir, "maps", "summit.webp"), []byte("webpdata"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(vlrrDir, "maps.json"), []byte(`{
		"data": [{
			"uuid": "m1",
			"displayName": "Lotus",
			"mapUrl": "/Game/Maps/Jam/Jam",
			"xMultiplier": 0.000072,
			"yMultiplier": -0.000072,
			"xScalarToAdd": 0.45,
			"yScalarToAdd": 0.96,
			"callouts": [{"regionName": "Site", "superRegionName": "A", "location": {"x": 1, "y": 2, "z": 3}}]
		}]
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(v2tDir, "maps.json"), []byte(`[
		{
			"id": "abcdef0123456789abcdef0123456789",
			"name": "Summit",
			"slug": "summit",
			"level": "Plummet",
			"path": "ShooterGame/Content/Maps/Plummet/Plummet_PrimaryAsset",
			"transform": {"xMultiplier": 0.00008, "yMultiplier": -0.00008, "xScalarToAdd": 0.5, "yScalarToAdd": 0.5},
			"callouts": [{"name": "Spawn", "super": "DefenderSide", "x": 100, "y": 200, "z": 0}]
		}
	]`), 0o644); err != nil {
		t.Fatal(err)
	}

	st := NewStore(config.Paths{
		VLRRAssetsDir: vlrrDir,
		V2TAssetsDir:  v2tDir,
	})

	meta, err := st.GetMetadata()
	if err != nil {
		t.Fatalf("GetMetadata failed: %v", err)
	}
	lotus, ok := meta.MapsByUrl["/Game/Maps/Jam/Jam"]
	if !ok || lotus.DisplayIconPath == nil || *lotus.DisplayIconPath != "/assets/vlrr/maps/m1_displayicon.png" {
		t.Fatalf("expected Lotus from vlrr assets, got %+v", lotus)
	}
	summit, ok := meta.MapsByUrl["/Game/Maps/Plummet/Plummet"]
	if !ok || summit.DisplayIconPath == nil || *summit.DisplayIconPath != "/assets/v2t/maps/summit.webp" {
		t.Fatalf("expected Summit merged from v2t assets, got %+v", summit)
	}
	if summit.Callouts[0].SuperRegionName != "Defender Side" {
		t.Fatalf("expected normalized super region, got %q", summit.Callouts[0].SuperRegionName)
	}

	if _, err := st.ResolveImagePath("vlrr/../../secret"); err == nil {
		t.Fatal("expected traversal rejection")
	}
	if _, err := st.ResolveImagePath("unknown/foo.png"); err == nil {
		t.Fatal("expected prefix rejection")
	}
}

// TestGetMetadataEmptyReturnsError checks the clean-machine case: empty asset
// directories must fail loudly instead of looking like loaded metadata.
func TestGetMetadataEmptyReturnsError(t *testing.T) {
	tmp := t.TempDir()
	v2tDir := filepath.Join(tmp, "v2t")
	vlrrDir := filepath.Join(tmp, "vlrr")
	if err := os.MkdirAll(v2tDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(vlrrDir, 0o755); err != nil {
		t.Fatal(err)
	}

	st := NewStore(config.Paths{V2TAssetsDir: v2tDir, VLRRAssetsDir: vlrrDir})
	meta, err := st.GetMetadata()
	if err == nil {
		t.Fatalf("expected an error for empty assets, got metadata %+v", meta)
	}
	if !strings.Contains(err.Error(), "no map, agent or weapon") {
		t.Fatalf("error %q does not explain the missing metadata", err)
	}
	if !strings.Contains(err.Error(), v2tDir) || !strings.Contains(err.Error(), vlrrDir) {
		t.Fatalf("error %q does not name the searched directories", err)
	}
}

// TestGetMetadataNoDirsReturnsError checks that a Paths with no asset root at
// all (the old shipped-build situation) reports an error.
func TestGetMetadataNoDirsReturnsError(t *testing.T) {
	st := NewStore(config.Paths{})
	if _, err := st.GetMetadata(); err == nil {
		t.Fatal("expected an error when no asset directory is configured")
	}
}

// writeBundledFixture writes the asset layout the build scripts stage into
// resources/: v2t/ mirrors the v2t gs assets and vlrr/ mirrors the vlrr cache.
func writeBundledFixture(t *testing.T, bundle string) {
	t.Helper()
	v2t := filepath.Join(bundle, "assets", "v2t")
	vlrr := filepath.Join(bundle, "assets", "vlrr")
	if err := os.MkdirAll(filepath.Join(v2t, "maps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vlrr, "images", "maps"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(v2t, "maps.json"): `[{
			"id": "abcdef0123456789abcdef0123456789",
			"name": "Summit",
			"slug": "summit",
			"level": "Plummet",
			"path": "ShooterGame/Content/Maps/Plummet/Plummet_PrimaryAsset",
			"transform": {"xMultiplier": 0.00008, "yMultiplier": -0.00008, "xScalarToAdd": 0.5, "yScalarToAdd": 0.5},
			"callouts": [{"name": "Spawn", "super": "DefenderSide", "x": 100, "y": 200, "z": 0}]
		}]`,
		filepath.Join(v2t, "maps", "summit.webp"): "webpdata",
		filepath.Join(vlrr, "maps.json"): `{
			"data": [{
				"uuid": "m1",
				"displayName": "Lotus",
				"mapUrl": "/Game/Maps/Jam/Jam",
				"xMultiplier": 0.000072,
				"yMultiplier": -0.000072,
				"xScalarToAdd": 0.45,
				"yScalarToAdd": 0.96,
				"callouts": []
			}]
		}`,
		filepath.Join(vlrr, "images", "maps", "m1_displayicon.png"): "pngdata",
	}
	for path, body := range files {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
}

// TestBundledAssetRootEndToEnd checks config.Resolve's bundled root and the
// store together: the layout the build stages next to the executable serves the
// metadata, the callouts and both image trees with no development sibling.
func TestBundledAssetRootEndToEnd(t *testing.T) {
	t.Setenv("V2T_RESOURCES_DIR", t.TempDir())
	for _, key := range []string{"V2T_ASSETS_DIR", "VLRR_ASSETS_DIR"} {
		t.Setenv(key, "")
	}
	bundle := os.Getenv("V2T_RESOURCES_DIR")
	writeBundledFixture(t, bundle)

	paths := config.Resolve(t.TempDir())
	st := NewStore(paths)
	meta, err := st.GetMetadata()
	if err != nil {
		t.Fatalf("GetMetadata from the bundled root: %v", err)
	}

	summit, ok := meta.MapsByUrl["/Game/Maps/Plummet/Plummet"]
	if !ok || summit.DisplayIconPath == nil || *summit.DisplayIconPath != "/assets/v2t/maps/summit.webp" {
		t.Fatalf("expected the bundled v2t map, got %+v", summit)
	}
	if len(summit.Callouts) != 1 || summit.Callouts[0].SuperRegionName != "Defender Side" {
		t.Fatalf("expected the v2t callouts, got %+v", summit.Callouts)
	}
	lotus, ok := meta.MapsByUrl["/Game/Maps/Jam/Jam"]
	if !ok || lotus.DisplayIconPath == nil || *lotus.DisplayIconPath != "/assets/vlrr/maps/m1_displayicon.png" {
		t.Fatalf("expected the bundled vlrr map, got %+v", lotus)
	}

	for _, key := range []string{"v2t/maps/summit.webp", "vlrr/maps/m1_displayicon.png"} {
		path, err := st.ResolveImagePath(key)
		if err != nil {
			t.Fatalf("ResolveImagePath(%q): %v", key, err)
		}
		if info, err := os.Stat(path); err != nil || info.Size() == 0 {
			t.Fatalf("resolved image %q is not the bundled file %q: %v", key, path, err)
		}
		if !strings.HasPrefix(path, bundle) {
			t.Fatalf("resolved image %q escaped the bundled root: %q", key, path)
		}
	}
}

// TestLocalSyncedMetadataBeatsStaleVlrrCache pins the precedence introduced for
// POST /api/assets/sync: the freshly synced valorant-api JSON in LocalAssetsDir
// must win over an older vlrr cache, otherwise the UI keeps showing stale
// callouts/art after a successful sync.
func TestLocalSyncedMetadataBeatsStaleVlrrCache(t *testing.T) {
	tmp := t.TempDir()
	local := filepath.Join(tmp, "local")
	vlrr := filepath.Join(tmp, "vlrr")
	for _, dir := range []string{local, vlrr} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	localJSON := `{"status":200,"data":[{"uuid":"local-1","displayName":"Local Lotus","mapUrl":"/Game/Maps/Jam/Jam","displayIcon":"https://example.invalid/local.png"}]}`
	vlrrJSON := `{"status":200,"data":[{"uuid":"old-1","displayName":"Old Lotus","mapUrl":"/Game/Maps/Jam/Jam","displayIcon":"https://example.invalid/old.png"}]}`
	if err := os.WriteFile(filepath.Join(local, "maps.json"), []byte(localJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vlrr, "maps.json"), []byte(vlrrJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	st := NewStore(config.Paths{LocalAssetsDir: local, VLRRAssetsDir: vlrr})
	meta, err := st.GetMetadata()
	if err != nil {
		t.Fatalf("GetMetadata: %v", err)
	}
	got, ok := meta.MapsByUrl["/Game/Maps/Jam/Jam"]
	if !ok {
		t.Fatalf("map missing from metadata: %+v", meta.MapsByUrl)
	}
	if got.DisplayName != "Local Lotus" {
		t.Fatalf("display name = %q, want the freshly synced Local Lotus (stale vlrr cache won)", got.DisplayName)
	}
}
