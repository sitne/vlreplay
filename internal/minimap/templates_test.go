package minimap

import (
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/config"
)

func writeTestPNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAgentIconsAndMapFromAssets(t *testing.T) {
	root := t.TempDir()
	// The store's V2TAssetsDir is the directory that contains agents/ and
	// maps/ (the v2t "gs" root). The asset key is .webp, but image.Decode
	// sniffs the content; PNG bytes keep the test free of a WebP encoder.
	writeTestPNG(t, filepath.Join(root, "agents", "jett.webp"), newSyntheticIcon(0))
	writeTestPNG(t, filepath.Join(root, "maps", "ascent.webp"), syntheticMapImage(64))

	store := assets.NewStore(config.Paths{V2TAssetsDir: root})
	icons, err := LoadAgentIcons(store, []string{"jett", "jett"})
	if err != nil {
		t.Fatalf("LoadAgentIcons: %v", err)
	}
	if len(icons) != 1 || icons["jett"] == nil {
		t.Fatalf("icons = %v, want one jett entry", icons)
	}
	if _, err := LoadAgentIcons(store, []string{"missing"}); !errors.Is(err, ErrMissingAgentIcon) {
		t.Fatalf("missing icon error = %v, want ErrMissingAgentIcon", err)
	}
	if _, err := LoadMapIcon(store, "ascent"); err != nil {
		t.Fatalf("LoadMapIcon: %v", err)
	}
	if _, err := LoadMapIcon(nil, "ascent"); err == nil {
		t.Fatal("LoadMapIcon(nil) succeeded")
	}
}

func TestNewClassicalDetectorValidatesConfig(t *testing.T) {
	if _, err := NewClassicalDetector(ClassicalConfig{}); !errors.Is(err, ErrInvalidTransform) {
		t.Fatalf("zero transform error = %v, want ErrInvalidTransform", err)
	}
	_, err := NewClassicalDetector(ClassicalConfig{
		Transform:    Transform{Size: 415},
		AttackAgents: []string{"jett"},
		AgentIcons:   map[string]image.Image{},
		CropFraction: 2,
	})
	if err == nil {
		t.Fatal("crop fraction 2 accepted")
	}
	_, err = NewClassicalDetector(ClassicalConfig{
		Transform:    Transform{Size: 415},
		AttackAgents: []string{"jett"},
		AgentIcons:   map[string]image.Image{},
	})
	if !errors.Is(err, ErrMissingAgentIcon) {
		t.Fatalf("missing template error = %v, want ErrMissingAgentIcon", err)
	}
	if _, err := NewClassicalDetector(ClassicalConfig{
		Transform:     Transform{Size: 415},
		MaxCandidates: -1,
	}); err == nil {
		t.Fatal("negative max candidates accepted")
	}
}

func TestLoadMapAndAgentsFromBundledAndLocalAssets(t *testing.T) {
	bundledDir := t.TempDir()
	localDir := t.TempDir()

	mapsJSON := `{"data":[{"uuid":"92584fbe-486a-b1b2-9faa-39b0f486b498","displayName":"Sunset","mapUrl":"/Game/Maps/Juliett/Juliett"}]}`
	if err := os.WriteFile(filepath.Join(bundledDir, "maps.json"), []byte(mapsJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTestPNG(t, filepath.Join(bundledDir, "images", "maps", "92584fbe-486a-b1b2-9faa-39b0f486b498_display.png"), syntheticMapImage(64))

	agentsJSON := `{"data":[` +
		`{"uuid":"601dbbe7-43ce-be57-2a40-4abd24953621","displayName":"KAY/O","developerName":"Grenadier","isPlayableCharacter":true},` +
		`{"uuid":"bb2a4828-46eb-8cd1-e765-15848cb04d63","displayName":"Neon","developerName":"Sprinter","isPlayableCharacter":true}` +
		`]}`
	if err := os.WriteFile(filepath.Join(localDir, "agents.json"), []byte(agentsJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTestPNG(t, filepath.Join(localDir, "images", "agents", "601dbbe7-43ce-be57-2a40-4abd24953621_icon.png"), newSyntheticIcon(0))
	writeTestPNG(t, filepath.Join(localDir, "images", "agents", "bb2a4828-46eb-8cd1-e765-15848cb04d63_killfeed.png"), newSyntheticIcon(1))

	store := assets.NewStore(config.Paths{
		BundledAssetsDir: bundledDir,
		LocalAssetsDir:   localDir,
	})

	for _, slug := range []string{"Sunset", "sunset", "Juliett"} {
		if _, err := LoadMapIcon(store, slug); err != nil {
			t.Fatalf("LoadMapIcon(%q): %v", slug, err)
		}
	}

	icons, missing, err := LoadAgentIconsAvailable(store, []string{"kayo", "neon", "missing"})
	if err != nil {
		t.Fatalf("LoadAgentIconsAvailable: %v", err)
	}
	if icons["kayo"] == nil || icons["neon"] == nil {
		t.Fatalf("icons = %v, want kayo and neon loaded", icons)
	}
	if len(missing) != 1 || missing[0] != "missing" {
		t.Fatalf("missing = %v, want [missing]", missing)
	}
}
