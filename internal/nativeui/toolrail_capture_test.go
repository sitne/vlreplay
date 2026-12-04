package nativeui

// A human-review capture hook for the tool rail, following d_capture_test.go: it
// writes the replay screen with the rail open and folded to the directory named
// by V2T_NATIVE_CAPTURE_DIR (see output/ui-review/ui-toolrail). It skips without
// the variable, so the suite stays quiet.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestToolRailRenderCapture writes the rail's review frames: the replay at the
// default window and at the 960×600 floor, each with the rail open, plus the
// folded rail the map makes room for.
func TestToolRailRenderCapture(t *testing.T) {
	dir := os.Getenv("V2T_NATIVE_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set V2T_NATIVE_CAPTURE_DIR to write capture frames")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create capture dir: %v", err)
	}

	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	for _, size := range []struct {
		name string
		w, h int
	}{{"replay-1100x780", 1100, 780}, {"replay-960x600", 960, 600}} {
		tt := ui.NewTester(a.View, size.w, size.h)
		tt.Frame()
		writeCapture(t, filepath.Join(dir, "toolrail-open-"+size.name+".png"), tt.Image())

		if err := tt.Click("ツールレールを畳む"); err != nil {
			t.Fatalf("%s: click ツールレールを畳む: %v", size.name, err)
		}
		tt.Frame()
		writeCapture(t, filepath.Join(dir, "toolrail-folded-"+size.name+".png"), tt.Image())
		if err := tt.Click("ツールレールを開く"); err != nil {
			t.Fatalf("%s: click ツールレールを開く: %v", size.name, err)
		}
		tt.Frame()
	}

	// The palette popover the rail's swatch opens, so the reviewer can see what
	// the colour control reveals now that the swatch row lives there.
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	if err := tt.Click("描画色: " + drawColorName(a.rep.drawColor)); err != nil {
		t.Fatalf("click the current-colour swatch: %v", err)
	}
	tt.Frame()
	writeCapture(t, filepath.Join(dir, "toolrail-palette-popover.png"), tt.Image())
}
