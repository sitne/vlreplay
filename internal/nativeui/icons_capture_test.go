package nativeui

// A human-review capture hook for the icon refresh: it writes the replay
// screen's top bar (the rotate control) and transport row (the ±5 s seeks) to
// the directory named by V2T_NATIVE_CAPTURE_DIR (see
// output/ui-review/ui-icons). It skips without the variable, so the suite stays
// quiet.

import (
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestIconRefreshCapture writes the two rows the icon refresh changes, cropped
// out of the 1100×780 replay screen so the 16 px glyphs can be inspected at
// 1:1, plus the full frame for context.
func TestIconRefreshCapture(t *testing.T) {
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
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	frame := tt.Image()
	writeCapture(t, filepath.Join(dir, "icons-full-1100x780.png"), frame)

	// The top bar: from the window's top edge to just below the rotate pill.
	rotate, ok := tt.Access(rotateButtonName)
	if !ok {
		t.Fatalf("the rotate control is missing; texts: %q", tt.Texts())
	}
	top := image.Rect(0, 0, frame.Bounds().Dx(), int(rotate.Bounds.Y+rotate.Bounds.H)+8)
	writeCapture(t, filepath.Join(dir, "icons-topbar-1100x780.png"), cropRGBA(frame, top))

	// The transport row: every button of the round/seek/play group, expanded
	// vertically so the row's own padding is included, across the full width.
	rowTop, rowBottom := -1, 0
	for _, name := range []string{"前のラウンド", "5秒戻る", "再生", "5秒進む", "次のラウンド"} {
		info, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("the %q transport button is missing; texts: %q", name, tt.Texts())
		}
		y0, y1 := int(info.Bounds.Y), int(info.Bounds.Y+info.Bounds.H)
		if rowTop < 0 || y0 < rowTop {
			rowTop = y0
		}
		if y1 > rowBottom {
			rowBottom = y1
		}
	}
	transport := image.Rect(0, rowTop-10, frame.Bounds().Dx(), rowBottom+10)
	writeCapture(t, filepath.Join(dir, "icons-transport-1100x780.png"), cropRGBA(frame, transport))
}

// cropRGBA copies r out of src into a new image, clamped to src's bounds.
func cropRGBA(src *image.RGBA, r image.Rectangle) *image.RGBA {
	r = r.Intersect(src.Bounds())
	dst := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(dst, dst.Bounds(), src, r.Min, draw.Src)
	return dst
}
