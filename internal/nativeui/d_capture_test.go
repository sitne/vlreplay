package nativeui

// A human-review capture hook for the D batch, following render_capture_test.go:
// it writes the accessibility/interaction residuals' surfaces as PNGs to the
// directory named by V2T_NATIVE_CAPTURE_DIR (see output/ui-review/d-batch).
// It skips without the variable, so the suite stays quiet.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestDRenderCapture writes the D batch's review frames: the replay at the
// 960×600 floor with the 44 px rail targets, the export dialog's visible
// preview focus, its running-export status focus, and the settings sheet at
// 125 % text size.
func TestDRenderCapture(t *testing.T) {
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
	}{{"replay-960x600", 960, 600}, {"replay-1100x780", 1100, 780}} {
		tt := ui.NewTester(a.View, size.w, size.h)
		tt.Frame()
		writeCapture(t, filepath.Join(dir, "d-"+size.name+".png"), tt.Image())
	}
	// The settings sheet with the 125 % text-size preference installed.
	a.settings.textScale = 1.25
	tt := ui.NewTester(a.View, 1280, 860)
	tt.Frame()
	a.SetSettingsOpen(true)
	tt.Frame()
	writeCapture(t, filepath.Join(dir, "d-settings-125.png"), tt.Image())
	a.settings.textScale = 1
	a.applyTextScale(1)

	// The export dialog's two auto-focused surfaces.
	h, et := openExportDialogForTest(t)
	writeCapture(t, filepath.Join(dir, "d-export-preview-focus.png"), et.Image())
	st := &h.app.export
	st.phase = exportRendering
	st.done, st.total = 10, 100
	et.Frame()
	writeCapture(t, filepath.Join(dir, "d-export-progress-focus.png"), et.Image())
}
