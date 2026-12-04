package config

import (
	"os"
	"path/filepath"
	"testing"
)

func mkdirs(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
	}
}

func absPath(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatalf("abs %s: %v", p, err)
	}
	return abs
}

// clearAssetEnv neutralizes the asset variables a developer may have exported,
// so a test sees only the values it sets.
func clearAssetEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{envResourcesDir, "V2T_ASSETS_DIR", "VLRR_ASSETS_DIR"} {
		t.Setenv(key, "")
	}
}

func TestResourcePathInPrefersEarlierDir(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	mkdirs(t, filepath.Join(second, "assets", "v2t"))
	if got := resourcePathIn([]string{first, second}, "assets", "v2t"); got != absPath(t, filepath.Join(second, "assets", "v2t")) {
		t.Fatalf("without the path in the first dir, got %q", got)
	}
	mkdirs(t, filepath.Join(first, "assets", "v2t"))
	if got := resourcePathIn([]string{first, second}, "assets", "v2t"); got != absPath(t, filepath.Join(first, "assets", "v2t")) {
		t.Fatalf("the earlier dir must win, got %q", got)
	}
}

func TestResourcePathInMissingReturnsEmpty(t *testing.T) {
	if got := resourcePathIn([]string{t.TempDir(), ""}, "assets", "v2t"); got != "" {
		t.Fatalf("got %q, want no path", got)
	}
	if got := resourcePathIn(nil, "assets"); got != "" {
		t.Fatalf("got %q, want no path", got)
	}
}

func TestResourceDirInRequiresDirectory(t *testing.T) {
	root := t.TempDir()
	mkdirs(t, filepath.Join(root, "assets"))
	if err := os.WriteFile(filepath.Join(root, "assets", "v2t"), []byte("file, not dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := resourceDirIn([]string{root}, "assets", "v2t"); got != "" {
		t.Fatalf("a file must not resolve as an asset root, got %q", got)
	}
}

func TestResourceDirsEnvOverrideIsTheOnlyDir(t *testing.T) {
	clearAssetEnv(t)
	root := t.TempDir()
	t.Setenv(envResourcesDir, root)
	dirs := ResourceDirs()
	if len(dirs) != 1 || dirs[0] != absPath(t, root) {
		t.Fatalf("V2T_RESOURCES_DIR must be the only searched dir, got %q", dirs)
	}
}

func TestResourceDirsDefaultOrder(t *testing.T) {
	clearAssetEnv(t)
	dirs := ResourceDirs()
	if len(dirs) < 2 {
		t.Fatalf("ResourceDirs returned %q", dirs)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("os.Executable: %v", err)
	}
	if dirs[0] != filepath.Dir(exe) {
		t.Fatalf("the executable dir must come first, got %q", dirs[0])
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Skipf("os.Getwd: %v", err)
	}
	want := map[string]bool{cwd: false, filepath.Join(cwd, "resources"): false}
	for _, dir := range dirs {
		if _, ok := want[dir]; ok {
			want[dir] = true
		}
	}
	for dir, found := range want {
		if !found {
			t.Errorf("ResourceDirs %q is missing %q", dirs, dir)
		}
	}
}

func TestResolveUsesBundledAssets(t *testing.T) {
	clearAssetEnv(t)
	bundle := t.TempDir()
	v2t := filepath.Join(bundle, "assets", "v2t")
	vlrr := filepath.Join(bundle, "assets", "vlrr")
	mkdirs(t, v2t, vlrr)
	t.Setenv(envResourcesDir, bundle)

	paths := Resolve("")
	if paths.V2TAssetsDir != absPath(t, v2t) {
		t.Fatalf("V2TAssetsDir = %q, want the bundled root %q", paths.V2TAssetsDir, v2t)
	}
	if paths.VLRRAssetsDir != absPath(t, vlrr) {
		t.Fatalf("VLRRAssetsDir = %q, want the bundled root %q", paths.VLRRAssetsDir, vlrr)
	}
}

func TestResolveFindResourceForWebDist(t *testing.T) {
	clearAssetEnv(t)
	bundle := t.TempDir()
	mkdirs(t, filepath.Join(bundle, "dist"))
	t.Setenv(envResourcesDir, bundle)
	if got := ResourcePath("dist"); got != absPath(t, filepath.Join(bundle, "dist")) {
		t.Fatalf("ResourcePath(dist) = %q, want %q", got, filepath.Join(bundle, "dist"))
	}
}

func TestResolveAssetDirBundledBeatsSibling(t *testing.T) {
	clearAssetEnv(t)
	code := t.TempDir()
	repo := filepath.Join(code, "v2t-go")
	sibling := filepath.Join(code, "v2t", "data", "assets", "gs")
	bundleAssets := filepath.Join(repo, "resources", "assets", "v2t")
	mkdirs(t, repo, sibling, bundleAssets)

	if got := resolveAssetDir("V2T_ASSETS_DIR", bundleAssets, []string{repo}, "..", "v2t", "data", "assets", "gs"); got != absPath(t, bundleAssets) {
		t.Fatalf("bundled root must beat the development sibling, got %q", got)
	}
	if got := resolveAssetDir("V2T_ASSETS_DIR", "", []string{repo}, "..", "v2t", "data", "assets", "gs"); got != absPath(t, sibling) {
		t.Fatalf("without bundled assets the development sibling resolves, got %q", got)
	}
}

func TestResolveAssetDirEnvBeatsBundled(t *testing.T) {
	clearAssetEnv(t)
	code := t.TempDir()
	bundleAssets := filepath.Join(code, "bundle", "v2t")
	envAssets := filepath.Join(code, "custom", "v2t")
	mkdirs(t, bundleAssets, envAssets)
	t.Setenv("V2T_ASSETS_DIR", envAssets)

	if got := resolveAssetDir("V2T_ASSETS_DIR", bundleAssets, nil, "..", "v2t", "data", "assets", "gs"); got != absPath(t, envAssets) {
		t.Fatalf("V2T_ASSETS_DIR must win over the bundled root, got %q", got)
	}
}

func TestResolveBundledAssetsPerSource(t *testing.T) {
	clearAssetEnv(t)
	bundle := t.TempDir()
	v2t := filepath.Join(bundle, "assets", "v2t")
	mkdirs(t, v2t) // no vlrr/ in this bundle
	t.Setenv(envResourcesDir, bundle)
	paths := Resolve("")
	if paths.V2TAssetsDir != absPath(t, v2t) {
		t.Fatalf("V2TAssetsDir = %q, want %q", paths.V2TAssetsDir, v2t)
	}
	// The missing half falls back to the sibling resolution rather than
	// pointing into a bundled directory that is not there.
	if paths.VLRRAssetsDir == filepath.Join(absPath(t, bundle), "assets", "vlrr") {
		t.Fatalf("VLRRAssetsDir points at a missing bundled dir: %q", paths.VLRRAssetsDir)
	}
}
