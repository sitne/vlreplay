package nativeui

// Shared helpers for the help, settings, player-detail and shortcut tests: an
// app over a throwaway data directory with a real replay of the local library
// open mid-round, an accessible-label click helper, and the pixel helpers the
// layer toggle tests assert with.
//
// The data directory is a temp one (testPaths), so a test never reads or writes
// the user's sessions, titles or native app state, and a second App built over
// the same paths sees exactly what the first one saved.

import (
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/library"
)

// newLibraryApp builds the app over the local library with a throwaway data
// directory, skipping when the library is empty.
func newLibraryApp(t *testing.T) (*App, config.Paths) {
	t.Helper()
	paths := testPaths(t)
	a := New(paths)
	if len(a.items) == 0 {
		t.Skip("no replays in the local library")
	}
	return a, paths
}

// dialogHarness is a library app with a real vlrr replay open at the middle of
// its first round, and the tester driving its view.
type dialogHarness struct {
	t     *testing.T
	app   *App
	paths config.Paths
	item  library.ReplaySummary
	tt    *ui.Tester
}

// newDialogHarness builds the harness: a temp-data app, the first vlrr replay of
// the local library (skipped when there is none), and a tester at width×height.
func newDialogHarness(t *testing.T, width, height int) *dialogHarness {
	t.Helper()
	a, paths := newLibraryApp(t)
	return newDialogHarnessFrom(t, a, paths, width, height)
}

// newDialogHarnessFrom builds the harness over an app the caller already built
// (the local-corpus app, or the synthetic-corpus one in CI:
// newPortableDialogHarness).
func newDialogHarnessFrom(t *testing.T, a *App, paths config.Paths, width, height int) *dialogHarness {
	t.Helper()
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, width, height)
	h := &dialogHarness{t: t, app: a, paths: paths, item: item, tt: tt}
	h.seekMidRound()
	return h
}

// seekMidRound puts the playhead in the middle of the first round, where the
// frame has players on the map and data in the HUD.
func (h *dialogHarness) seekMidRound() {
	round := h.app.rep.bundle.Rounds[0]
	h.app.rep.clock.seek(float64(round.ResetMs+round.EndMs)/2, h.tt.Now())
	h.tt.Frame()
}

// secondApp builds another app over the same data directory, as a restart
// would, and returns it with a tester.
func (h *dialogHarness) secondApp(width, height int) (*App, *ui.Tester) {
	h.t.Helper()
	a := New(h.paths)
	return a, ui.NewTester(a.View, width, height)
}

// clickLabel clicks the center of the element whose accessible name is label (a
// Label rather than its visible text), as a control read out by assistive
// technology is reached.
func clickLabel(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	info, ok := tt.Access(label)
	if !ok {
		t.Fatalf("no element labeled %q; texts: %q", label, tt.Texts())
	}
	r := info.Bounds
	if r.W <= 0 || r.H <= 0 {
		t.Fatalf("%q has no visible box: %+v", label, r)
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
}

// renderPaint renders paint into a dark box of width×height and returns the
// frame, for the layer tests' pixel assertions. It is the map painter's own code
// path (the Draw callback draws into a real frame at scale 1), without the map
// image or the rest of the replay screen.
func renderPaint(t *testing.T, width, height int, paint func(pt *ui.Painter, r ui.Rect)) *image.RGBA {
	t.Helper()
	img := ui.Render(func(c *ui.Context) {
		c.SetTheme(newTheme())
		ui.Box(c).Fill().Children(func() {
			ui.Box(c).Fill().Draw(func(pt *ui.Painter, r ui.Rect) {
				pt.Fill(r, ui.Hex(colorBGDeep), 0)
				paint(pt, r)
			})
		})
	}, width, height, 1)
	if img == nil {
		t.Fatal("ui.Render returned no frame")
	}
	return img
}

// paintedPixels counts the pixels that differ from the frame's top-left pixel
// (the solid background renderPaint fills).
func paintedPixels(img *image.RGBA) int {
	b := img.Bounds()
	bg := img.RGBAAt(b.Min.X, b.Min.Y)
	count := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.RGBAAt(x, y) != bg {
				count++
			}
		}
	}
	return count
}

// frameDiff counts the pixels where two frames differ.
func frameDiff(a, b *image.RGBA) int {
	if a == nil || b == nil || a.Bounds() != b.Bounds() {
		return -1
	}
	bounds := a.Bounds()
	count := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				count++
			}
		}
	}
	return count
}

// readNativeState reads the persisted app state file of a data directory.
func readNativeState(t *testing.T, paths config.Paths) nativeStateFile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(paths.DataDir, nativeStateFilename))
	if err != nil {
		t.Fatalf("read %s: %v", nativeStateFilename, err)
	}
	var doc nativeStateFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode %s: %v", nativeStateFilename, err)
	}
	return doc
}

// stateFileExists reports whether a data directory has a native state file.
func stateFileExists(paths config.Paths) bool {
	_, err := os.Stat(filepath.Join(paths.DataDir, nativeStateFilename))
	return err == nil
}
