package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// legacyDataDirNames are the per-user data directories of the pre-rebrand
// releases, in merge order:
//
//   - "v2t" — the old MyGo desktop app (%APPDATA%\v2t), which holds
//     native_state.json, sessions/, window-state.json;
//   - "v2t-go" — the old CLI/--web fallback (%APPDATA%\v2t-go), which holds
//     sessions/, imported/, replay_titles.json and assets/.
//
// Data from the desktop app wins over the old CLI fallback when both hold the
// same relative path, so the desktop tree comes first.
var legacyDataDirNames = []string{"v2t", "v2t-go"}

// migrationMarkerName is written inside the target directory once a migration
// ran, so later starts do not walk the legacy trees again.
const migrationMarkerName = ".legacy-data-migration.json"

// MigrationResult reports what MigrateLegacyDataDir did.
type MigrationResult struct {
	// TargetDir is the data directory the migration merged into.
	TargetDir string
	// Sources lists the legacy directories that existed, in merge order.
	Sources []string
	// Renamed is true when the first legacy directory was moved into place
	// instead of copied.
	Renamed bool
	// Copied is the number of files copied; Skipped is the number of files
	// left alone because the target already had them.
	Copied  int
	Skipped int
	// Err is non-nil when part of the merge failed. The caller should log it;
	// a partial migration never deletes source data.
	Err error
}

// Migrated reports whether any data was carried over.
func (r MigrationResult) Migrated() bool { return r.Renamed || r.Copied > 0 }

type migrationMarker struct {
	Sources []string  `json:"sources"`
	Renamed bool      `json:"renamed,omitempty"`
	Copied  int       `json:"copied"`
	Skipped int       `json:"skipped,omitempty"`
	At      time.Time `json:"at"`
}

// MigrateLegacyDataDir merges pre-rebrand user data from the legacy
// %APPDATA%\v2t and %APPDATA%\v2t-go directories into targetDir.
//
// It must run before targetDir is created (the desktop entry point resolves
// %APPDATA%\vlreplay without creating it for this reason). When targetDir does
// not exist yet the first legacy directory is renamed into place; otherwise,
// and for every further legacy directory, only missing files are copied, so an
// existing (possibly partially populated) target is never overwritten and
// source data is never deleted by the copy path. A completed migration writes
// a marker into targetDir so later starts do not repeat the walk.
//
// Rename failures (for example an empty target directory created by an older
// build, or a file locked by another process) fall back to the copy-merge path;
// that fallback is expected, not an error.
func MigrateLegacyDataDir(targetDir string) MigrationResult {
	res := MigrationResult{TargetDir: targetDir}
	if strings.TrimSpace(targetDir) == "" {
		return res
	}
	if _, err := os.Stat(filepath.Join(targetDir, migrationMarkerName)); err == nil {
		return res
	}
	parent := filepath.Dir(targetDir)
	for _, name := range legacyDataDirNames {
		legacy := filepath.Join(parent, name)
		if info, err := os.Stat(legacy); err == nil && info.IsDir() {
			res.Sources = append(res.Sources, legacy)
		}
	}
	if len(res.Sources) == 0 {
		return res
	}

	targetExists := false
	if info, err := os.Stat(targetDir); err == nil && info.IsDir() {
		targetExists = true
	}
	remaining := res.Sources
	if !targetExists {
		if err := os.Rename(res.Sources[0], targetDir); err == nil {
			res.Renamed = true
			remaining = res.Sources[1:]
		}
	}
	for _, src := range remaining {
		copied, skipped, err := mergeMissingFiles(src, targetDir)
		res.Copied += copied
		res.Skipped += skipped
		if err != nil {
			res.Err = errors.Join(res.Err, fmt.Errorf("merge %s: %w", src, err))
		}
	}
	if res.Renamed || res.Copied > 0 {
		if err := writeMigrationMarker(targetDir, res); err != nil {
			res.Err = errors.Join(res.Err, fmt.Errorf("write migration marker: %w", err))
		}
	}
	return res
}

// mergeMissingFiles copies every regular file under srcDir that dstDir does
// not already have, creating the needed directories. Existing files are never
// overwritten.
func mergeMissingFiles(srcDir, dstDir string) (copied, skipped int, err error) {
	var firstErr error
	walkErr := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, entryErr error) error {
		if entryErr != nil {
			if firstErr == nil {
				firstErr = entryErr
			}
			return nil
		}
		rel, relErr := filepath.Rel(srcDir, path)
		if relErr != nil {
			if firstErr == nil {
				firstErr = relErr
			}
			return nil
		}
		if rel == "." {
			return nil
		}
		dst := filepath.Join(dstDir, rel)
		if d.IsDir() {
			if mkErr := os.MkdirAll(dst, 0o755); mkErr != nil {
				if firstErr == nil {
					firstErr = mkErr
				}
			}
			return nil
		}
		if !d.Type().IsRegular() {
			// Symlinks, devices and other special entries are not user data
			// the app can read back; leave them alone.
			skipped++
			return nil
		}
		if _, statErr := os.Stat(dst); statErr == nil {
			skipped++
			return nil
		}
		if copyErr := copyFileExclusive(path, dst); copyErr != nil {
			if firstErr == nil {
				firstErr = copyErr
			}
			return nil
		}
		copied++
		return nil
	})
	if walkErr != nil && firstErr == nil {
		firstErr = walkErr
	}
	return copied, skipped, firstErr
}

// copyFileExclusive copies src to dst without overwriting an existing dst.
func copyFileExclusive(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	mode := info.Mode().Perm()
	if mode == 0 {
		mode = 0o644
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return closeErr
	}
	if written != info.Size() {
		_ = os.Remove(dst)
		return fmt.Errorf("short copy of %s: wrote %d of %d bytes", src, written, info.Size())
	}
	return nil
}

func writeMigrationMarker(targetDir string, res MigrationResult) error {
	marker := migrationMarker{
		Sources: res.Sources,
		Renamed: res.Renamed,
		Copied:  res.Copied,
		Skipped: res.Skipped,
		At:      time.Now().UTC(),
	}
	data, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(targetDir, migrationMarkerName), append(data, '\n'), 0o644)
}
