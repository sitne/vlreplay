package vodreplay

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sitne/vlreplay/internal/replay"
)

// writeBundle writes the bundle directory: every round's movement binary first,
// then replay.json, then summary.json.
//
// replay.json is deliberately last: it names the movement files, so a directory
// without it is an incomplete bundle rather than a loadable one whose poses are
// all missing. Each file is written to a temporary file in the destination
// directory and renamed over the target, so a concurrent reader sees either the
// old file or the complete new one.
func writeBundle(dir string, bundle *replay.Bundle, tracks [][]trackPoint, cfg buildConfig, warnings *warningList) error {
	if err := os.MkdirAll(filepath.Join(dir, "rounds"), 0o755); err != nil {
		return fmt.Errorf("vodreplay: create bundle directory: %w", err)
	}
	for i := range bundle.Rounds {
		round := &bundle.Rounds[i]
		raw, err := movementBinary(*round, tracks, cfg)
		if err != nil {
			return err
		}
		path := filepath.Join(dir, filepath.FromSlash(round.MovementFile))
		if err := writeAtomic(path, raw); err != nil {
			return fmt.Errorf("vodreplay: write %s: %w", round.MovementFile, err)
		}
	}

	manifest, err := json.Marshal(bundle)
	if err != nil {
		return fmt.Errorf("vodreplay: encode replay.json: %w", err)
	}
	if err := writeAtomic(filepath.Join(dir, "replay.json"), manifest); err != nil {
		return fmt.Errorf("vodreplay: write replay.json: %w", err)
	}

	summary, err := json.Marshal(bundleSummary(bundle, cfg, warnings))
	if err != nil {
		return fmt.Errorf("vodreplay: encode summary.json: %w", err)
	}
	if err := writeAtomic(filepath.Join(dir, "summary.json"), summary); err != nil {
		return fmt.Errorf("vodreplay: write summary.json: %w", err)
	}
	return nil
}

// bundleSummary is the small document the library lists a bundle by, in the same
// shape internal/vrf writes for a VRF bundle. The warnings are duplicated here
// because replay.json has no field for them (Bundle.Warnings is not part of the
// bundle format) and a caller reading only the directory should still see them.
func bundleSummary(bundle *replay.Bundle, cfg buildConfig, warnings *warningList) map[string]any {
	summary := map[string]any{
		"version":     replay.BundleVersion,
		"replayId":    bundle.ReplayID,
		"mapUrl":      bundle.MapURL,
		"mapName":     cfg.mapAsset.DisplayName,
		"durationMs":  bundle.DurationMs,
		"roundCount":  len(bundle.Rounds),
		"playerCount": len(bundle.Players),
	}
	if list := warnings.list(); len(list) > 0 {
		summary["warnings"] = list
	}
	return summary
}

// writeAtomic writes data to path through a temporary file in the same
// directory, so the target is never observed half-written. It is the same
// pattern internal/vrf uses for bundle files.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".vodreplay-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
