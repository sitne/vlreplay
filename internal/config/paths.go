package config

import (
	"os"
	"path/filepath"
	"strings"
)

// envResourcesDir overrides the directories searched for the app's bundled
// resources (ResourceDirs). It points at the project's resources/ directory, or
// at the directory the packaged app keeps next to its executable.
const (
	envResourcesDir       = "VLREPLAY_RESOURCES_DIR"
	envLegacyResourcesDir = "V2T_RESOURCES_DIR"
)

// Paths holds resolved local directories for v2t/vlrr libraries, assets, and persistent user data.
type Paths struct {
	V2TLibraryDir    string
	V2TAssetsDir     string
	VLRRRootDir      string
	VLRRReplaysDir   string
	VLRRAssetsDir    string
	BundledAssetsDir string
	LocalAssetsDir   string
	DataDir          string
}

func firstExistingDir(candidates ...string) string {
	for _, c := range candidates {
		if c == "" {
			continue
		}
		abs, err := filepath.Abs(c)
		if err != nil {
			continue
		}
		if info, err := os.Stat(abs); err == nil && info.IsDir() {
			return abs
		}
	}
	return ""
}

// ResourceDirs returns the directories that may hold the app's bundled runtime
// resources — the assets/ tree and the built frontend in dist/ — in precedence
// order:
//
//  1. the executable's directory, where `mygo build` puts the contents of the
//     project's resources/ directory;
//  2. the resources/ subdirectory beside it, the layout of a staged build and
//     of a macOS app bundle (Contents/Resources);
//  3. the working directory, then its resources/ directory, where `go run` and
//     `go test` find the checked-out project.
//
// A packaged app therefore runs from the assets it shipped with without the
// development repositories beside it, and a development run uses the project's
// resources/ directory. V2T_RESOURCES_DIR, when set, is the only directory
// searched, which makes the bundle relocatable.
func ResourceDirs() []string {
	v := strings.TrimSpace(os.Getenv(envResourcesDir))
	if v == "" {
		v = strings.TrimSpace(os.Getenv(envLegacyResourcesDir))
	}
	if v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			return []string{abs}
		}
		return []string{v}
	}
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		dirs = append(dirs, dir)
		if filepath.Base(dir) == "MacOS" && filepath.Base(filepath.Dir(dir)) == "Contents" {
			dirs = append(dirs, filepath.Join(filepath.Dir(dir), "Resources"))
		}
		dirs = append(dirs, filepath.Join(dir, "resources"))
	}
	if cwd, err := os.Getwd(); err == nil {
		dirs = append(dirs, cwd, filepath.Join(cwd, "resources"))
	}
	return dirs
}

// ResourcePath returns the first existing file or directory at parts under one
// of ResourceDirs, or "" when none has it. It is how a packaged `--web` finds
// dist/, and how Resolve finds the bundled assets/ tree.
func ResourcePath(parts ...string) string {
	return resourcePathIn(ResourceDirs(), parts...)
}

func resourcePathIn(dirs []string, parts ...string) string {
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		p := filepath.Join(append([]string{dir}, parts...)...)
		if _, err := os.Stat(p); err == nil {
			if abs, absErr := filepath.Abs(p); absErr == nil {
				return abs
			}
			return p
		}
	}
	return ""
}

// resourceDirIn is resourcePathIn restricted to directories: an asset root is a
// directory, never a single file.
func resourceDirIn(dirs []string, parts ...string) string {
	p := resourcePathIn(dirs, parts...)
	if p == "" {
		return ""
	}
	if info, err := os.Stat(p); err == nil && info.IsDir() {
		return p
	}
	return ""
}

// resolveAssetDir resolves an asset directory for one of the two asset
// producers, in precedence order: a V2T_* environment override, then the
// bundled root, then the development sibling under one of roots. A packaged
// app must run the assets it shipped with even when the development
// repositories are beside it, so the bundled root wins over the siblings.
// roots are roots for the sibling search only, and relParts is the sibling path
// from a root (such as ../v2t/data/assets/gs).
func resolveAssetDir(envKey, bundled string, roots []string, relParts ...string) string {
	if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
		return v
	}
	if bundled != "" {
		return bundled
	}
	var candidates []string
	for _, r := range roots {
		candidates = append(candidates, filepath.Join(append([]string{r}, relParts...)...))
	}
	return firstExistingDir(candidates...)
}

// Resolve finds sibling v2t and vlrr workspaces from env vars, cwd, or executable parent dirs.
// Assets resolve from the bundled resources first (ResourceDirs), then from the
// development siblings.
func Resolve(userDataDir string) Paths {
	roots := []string{"."}
	if cwd, err := os.Getwd(); err == nil {
		roots = append(roots, cwd, filepath.Dir(cwd), filepath.Dir(filepath.Dir(cwd)))
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		roots = append(roots, exeDir, filepath.Dir(exeDir), filepath.Dir(filepath.Dir(exeDir)))
	}

	resolveSibling := func(envKey string, relParts ...string) string {
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			if abs, err := filepath.Abs(v); err == nil {
				return abs
			}
			return v
		}
		var candidates []string
		for _, r := range roots {
			joined := append([]string{r}, relParts...)
			candidates = append(candidates, filepath.Join(joined...))
		}
		return firstExistingDir(candidates...)
	}

	resourceDirs := ResourceDirs()
	bundledV2T := resourceDirIn(resourceDirs, "assets", "v2t")
	bundledVLRR := resourceDirIn(resourceDirs, "assets", "vlrr")
	bundledLocal := resourceDirIn(resourceDirs, "assets", "local")

	dataDir := strings.TrimSpace(os.Getenv("VLREPLAY_DATA_DIR"))
	if dataDir == "" {
		dataDir = strings.TrimSpace(os.Getenv("V2T_GO_DATA_DIR"))
	}
	if dataDir == "" {
		dataDir = strings.TrimSpace(userDataDir)
	}
	if dataDir == "" {
		if cfgDir, err := os.UserConfigDir(); err == nil {
			dataDir = filepath.Join(cfgDir, "vlreplay")
		} else if home, err := os.UserHomeDir(); err == nil {
			dataDir = filepath.Join(home, ".vlreplay")
		} else {
			dataDir = filepath.Join(".", ".vlreplay")
		}
	}
	if abs, err := filepath.Abs(dataDir); err == nil {
		dataDir = abs
	}

	return Paths{
		V2TLibraryDir:    resolveSibling("V2T_LIBRARY_DIR", "..", "v2t", "outputs", "library"),
		V2TAssetsDir:     resolveAssetDir("V2T_ASSETS_DIR", bundledV2T, roots, "..", "v2t", "data", "assets", "gs"),
		VLRRRootDir:      resolveSibling("VLRR_ROOT_DIR", "..", "vlrr"),
		VLRRReplaysDir:   resolveSibling("VLRR_REPLAYS_DIR", "..", "vlrr", "cache", "replays"),
		VLRRAssetsDir:    resolveAssetDir("VLRR_ASSETS_DIR", bundledVLRR, roots, "..", "vlrr", "cache", "assets"),
		BundledAssetsDir: bundledLocal,
		LocalAssetsDir:   filepath.Join(dataDir, "assets"),
		DataDir:          dataDir,
	}
}
