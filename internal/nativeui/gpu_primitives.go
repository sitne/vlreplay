package nativeui

import "github.com/egoist/mygo/ui"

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
