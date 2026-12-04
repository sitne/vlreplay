package nativeui

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
)

// TestRenderCapture writes replay-screen frames to the directory named by
// V2T_NATIVE_CAPTURE_DIR, for a human to look at. It skips without the
// variable, so the suite stays quiet; the milestones use it to check the map,
// the HUD, the kill feed, the spike marker and the timeline.
func TestRenderCapture(t *testing.T) {
	dir := os.Getenv("V2T_NATIVE_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set V2T_NATIVE_CAPTURE_DIR to write capture frames")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create capture dir: %v", err)
	}
	a := newTestApp(t)

	// One vlrr and one v2t replay, each at a moment with kills (if the
	// replay has any) and at a plant (if it has one).
	var vlrr, v2t *library.ReplaySummary
	for i := range a.items {
		switch a.items[i].Source {
		case library.SourceVLRR:
			if vlrr == nil {
				vlrr = &a.items[i]
			}
		case library.SourceV2T:
			if v2t == nil {
				v2t = &a.items[i]
			}
		}
	}
	if vlrr == nil && v2t == nil {
		t.Skip("no replays in the local library")
	}
	for _, item := range []*library.ReplaySummary{vlrr, v2t} {
		if item == nil {
			continue
		}
		if err := a.Open(item.ID); err != nil {
			t.Fatalf("Open(%q): %v", item.ID, err)
		}
		tt := ui.NewTester(a.View, 1280, 860)
		seek := func(ms float64, name string) {
			a.rep.clock.seek(ms, tt.Now())
			tt.Frame()
			writeCapture(t, filepath.Join(dir, string(item.Source)+"-"+item.ID+"-"+name+".png"), tt.Image())
		}
		var mid float64
		if n := len(a.rep.bundle.Rounds); n > 0 {
			r := a.rep.bundle.Rounds[0]
			mid = float64(r.ResetMs+r.EndMs) / 2
			seek(mid, "mid")
		}
		if kill := firstKillAfter(a.rep.bundle, int64(mid)); kill != nil {
			seek(float64(kill.T), "kill")
		}
		if tMs, ok := firstPlant(a.rep.bundle); ok {
			seek(float64(tMs+700), "plant")
			seek(float64(tMs+6000), "plant-late")
		}
	}

	// The top bar's chrome at the default window and at the 960×600 floor: one
	// frame each, because the bar's three groups must stay on one 32-DIP line at
	// both (chrome_test.go pins the layout, this shows it). The last frame turns
	// the map and opens the drawer, the bar's two accent states.
	if vlrr != nil {
		if err := a.Open(vlrr.ID); err != nil {
			t.Fatalf("Open(%q): %v", vlrr.ID, err)
		}
		for _, tc := range []struct{ w, h int }{{1100, 780}, {960, 600}} {
			tt := ui.NewTester(a.View, tc.w, tc.h)
			if n := len(a.rep.bundle.Rounds); n > 0 {
				r := a.rep.bundle.Rounds[0]
				a.rep.clock.seek(float64(r.ResetMs+r.EndMs)/2, tt.Now())
			}
			tt.Frame()
			writeCapture(t, filepath.Join(dir, fmt.Sprintf("chrome-%dx%d.png", tc.w, tc.h)), tt.Image())
		}
		accent := ui.NewTester(a.View, 1100, 780)
		a.rep.rotateMap(1)
		a.SetDrawerOpen(true)
		accent.Frame()
		writeCapture(t, filepath.Join(dir, "chrome-accent-1100x780.png"), accent.Image())
		a.SetDrawerOpen(false)
	}
}

// firstKillAfter returns the bundle's first kill at or after tMs.
func firstKillAfter(bundle *replay.Bundle, tMs int64) *replay.KillEvent {
	if bundle == nil {
		return nil
	}
	for i := range bundle.Kills {
		if bundle.Kills[i].T >= tMs {
			return &bundle.Kills[i]
		}
	}
	return nil
}

// firstPlant returns the first planted spike moment of the bundle.
func firstPlant(bundle *replay.Bundle) (int64, bool) {
	if bundle == nil {
		return 0, false
	}
	for i := range bundle.Rounds {
		if bundle.Rounds[i].PlantMs != nil {
			return *bundle.Rounds[i].PlantMs, true
		}
	}
	return 0, false
}

// writeCapture writes one frame as a PNG.
func writeCapture(t *testing.T, path string, img *image.RGBA) {
	t.Helper()
	if img == nil {
		t.Fatalf("no frame image for %s", path)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
	t.Logf("wrote %s", path)
}
