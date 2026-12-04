package assets

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sitne/vlreplay/internal/config"
)

func TestBundledAssetsFallbackAndLocalOverride(t *testing.T) {
	bundled := filepath.Join(t.TempDir(), "bundled")
	local := filepath.Join(t.TempDir(), "local")
	if err := os.MkdirAll(filepath.Join(bundled, "images", "maps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(local, "images", "maps"), 0o755); err != nil {
		t.Fatal(err)
	}

	mapsJSON := `{"status":200,"data":[{"uuid":"92584fbe-486a-b1b2-9faa-39b0f486b498","displayName":"Sunset","mapUrl":"/Game/Maps/Juliett/Juliett","xMultiplier":0.000078,"yMultiplier":-0.000078}]}`
	if err := os.WriteFile(filepath.Join(bundled, "maps.json"), []byte(mapsJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	bundledPNG := filepath.Join(bundled, "images", "maps", "92584fbe-486a-b1b2-9faa-39b0f486b498_display.png")
	if err := os.WriteFile(bundledPNG, []byte("png-bundled"), 0o644); err != nil {
		t.Fatal(err)
	}

	st := NewStore(config.Paths{
		BundledAssetsDir: bundled,
		LocalAssetsDir:   local,
	})
	meta, err := st.GetMetadata()
	if err != nil {
		t.Fatalf("GetMetadata with bundled assets: %v", err)
	}
	m, ok := meta.MapsByUrl["/Game/Maps/Juliett/Juliett"]
	if !ok || m.DisplayIconPath == nil || *m.DisplayIconPath != "/assets/bundled/maps/92584fbe-486a-b1b2-9faa-39b0f486b498_display.png" {
		t.Fatalf("expected bundled map icon path, got %+v", m.DisplayIconPath)
	}
	resolved, err := st.ResolveImagePath("bundled/maps/92584fbe-486a-b1b2-9faa-39b0f486b498_display.png")
	if err != nil || resolved != bundledPNG {
		t.Fatalf("ResolveImagePath(bundled/...) = %q, err=%v", resolved, err)
	}
}
