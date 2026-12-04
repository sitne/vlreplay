package vodanalyze

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// Output precision. Normalised map coordinates and scores are rounded to four
// decimals so the JSON is stable across floating-point noise (1e-4 is well
// below one minimap pixel at the supported sizes).
const (
	coordDecimals = 4
	scoreDecimals = 4
	fpsDecimals   = 3
)

// WriteJSON writes the analysis as indented UTF-8 JSON, atomically replacing
// path. A missing parent directory is created.
func (a *Analysis) WriteJSON(path string) error {
	if a == nil {
		return errors.New("vodanalyze: nil analysis")
	}
	target := strings.TrimSpace(path)
	if target == "" {
		return errors.New("vodanalyze: output path is empty")
	}
	data, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return fmt.Errorf("vodanalyze: encode analysis: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("vodanalyze: create output directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".vodanalyze-*.json.tmp")
	if err != nil {
		return fmt.Errorf("vodanalyze: create temporary output: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("vodanalyze: write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("vodanalyze: sync %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("vodanalyze: close %s: %w", tmpName, err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return fmt.Errorf("vodanalyze: chmod %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return fmt.Errorf("vodanalyze: publish %s: %w", target, err)
	}
	return nil
}

// roundCoord clamps a normalised coordinate to [0, 1] and rounds it.
func roundCoord(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < 0 {
		v = 0
	} else if v > 1 {
		v = 1
	}
	return roundTo(v, coordDecimals)
}

// roundScore clamps a detector score to [0, 1] and rounds it.
func roundScore(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < 0 {
		v = 0
	} else if v > 1 {
		v = 1
	}
	return roundTo(v, scoreDecimals)
}

// roundFPS rounds the sampling rate for the JSON contract.
func roundFPS(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return roundTo(v, fpsDecimals)
}

// roundTo rounds v to the given number of decimal places and removes negative
// zero, which encoding/json would otherwise write as "-0".
func roundTo(v float64, decimals int) float64 {
	scale := math.Pow10(decimals)
	r := math.Round(v*scale) / scale
	if r == 0 {
		return 0
	}
	return r
}
