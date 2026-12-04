package nativeui

import "github.com/egoist/mygo/ui"

// GPU-native SDF circle primitives.
//
// In MyGo, Painter.Fill / Painter.Stroke / Painter.StrokeDashed / Painter.Line
// emit instanced GPU shader quads with zero CPU coverage-mask rasterization and
// zero path-atlas texture uploads. Painter.FillPath / Painter.StrokePath instead
// rasterize the full path bounding box on the CPU whenever coordinates change
// (such as every pixel of a map pan, zoom, or replay frame).

func fillCircle(pt *ui.Painter, cx, cy, r float32, c ui.Color) {
	if r <= 0 {
		return
	}
	pt.Fill(ui.Rect{X: cx - r, Y: cy - r, W: r * 2, H: r * 2}, c, r)
}

func strokeCircle(pt *ui.Painter, cx, cy, r, w float32, c ui.Color) {
	if r <= 0 || w <= 0 {
		return
	}
	pt.Stroke(ui.Rect{X: cx - r, Y: cy - r, W: r * 2, H: r * 2}, c, r, w)
}

func strokeCircleDashed(pt *ui.Painter, cx, cy, r, w float32, c ui.Color) {
	if r <= 0 || w <= 0 {
		return
	}
	pt.StrokeDashed(ui.Rect{X: cx - r, Y: cy - r, W: r * 2, H: r * 2}, c, r, w)
}
