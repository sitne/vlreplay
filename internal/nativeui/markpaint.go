package nativeui

// Thin MyGo renderer adapter for tactical marks. All style normalization,
// dash-array calculation, cap retraction, and arrowhead/bar geometry live in
// internal/tactical so Native and Web renderers stay in lockstep.

import (
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/tactical"
)

// Package-local aliases to internal/tactical constants for existing callers
// and tests inside internal/nativeui.
const (
	markPenWidth   = tactical.PenWidth
	markArrowWidth = tactical.ArrowWidth
	markUnderExtra = tactical.UnderExtra
	markUnderMin   = tactical.UnderMin
	markHaloExtra  = tactical.HaloExtra
	markDotRadius  = tactical.DotRadius
	markBarLength  = tactical.BarLength

	markHeadMin    = tactical.HeadMin
	markHeadMax    = tactical.HeadMax
	markHeadShare  = tactical.HeadShare
	markHeadSpread = tactical.HeadSpread
	markHeadNotch  = tactical.HeadNotch

	markDashOn  = tactical.DashOn
	markDashOff = tactical.DashOff
	markDotOn   = tactical.DotOn
	markDotOff  = tactical.DotOff
)

var (
	markUnderColor     = ui.Hex(colorBGDeep).Alpha(0.6)
	markHeadUnderColor = ui.Hex(colorBGDeep).Alpha(0.72)
)

// markPaint is the resolved style and DIP width for one annotation.
type markPaint struct {
	style session.AnnotationStyle
	width float32
}

func markPaintFor(ann *session.TacticalAnnotation) markPaint {
	p := tactical.MarkPaintFor(ann)
	return markPaint{style: p.Style, width: p.Width}
}

func markOutlineWidth(width float32) float32 {
	return tactical.OutlineWidth(width)
}

func markDashArray(style session.AnnotationStyle, width float32) (on, off float32) {
	return tactical.DashArray(style, width)
}

func markSpan(pts [][2]float32) float32 {
	return tactical.Span(pts)
}

func markHeadLength(span float32) float32 {
	return tactical.HeadLength(span)
}

func direction(tip, from [2]float32) [2]float32 {
	return tactical.Direction(tip, from)
}

func retract(p, toward [2]float32, d float32) [2]float32 {
	return tactical.Retract(p, toward, d)
}

func markBodyPoints(pts [][2]float32, style session.AnnotationStyle, head float32) [][2]float32 {
	return tactical.BodyPoints(pts, style, head)
}

// markBodyPath builds the MyGo path for the body with the resolved dash pattern.
func markBodyPath(pts [][2]float32, style session.AnnotationStyle, width float32) *ui.Path {
	path := (&ui.Path{}).MoveTo(pts[0][0], pts[0][1])
	for _, p := range pts[1:] {
		path.LineTo(p[0], p[1])
	}
	switch style.Dash {
	case session.DashDashed, session.DashDotted:
		on, off := tactical.DashArray(style, width)
		path.Dash(0, on, off)
	}
	return path
}

// paintMarkDIPs paints one mark in canvas DIPs using MyGo's ui.Painter.
func paintMarkDIPs(pt *ui.Painter, pts [][2]float32, color ui.Color, width float32, style session.AnnotationStyle, halo ui.Color) {
	if pt == nil || len(pts) < 2 || !(width > 0) {
		return
	}
	head := tactical.HeadLength(tactical.Span(pts))
	path := markBodyPath(tactical.BodyPoints(pts, style, head), style, width)
	if halo.A != 0 {
		pt.StrokePath(path, width+tactical.HaloExtra, halo)
	}
	pt.StrokePath(path, tactical.OutlineWidth(width), markUnderColor)
	pt.StrokePath(path, width, color)

	ends := [2]struct {
		tip  [2]float32
		prev [2]float32
		cap  string
	}{
		{tip: pts[0], prev: pts[1], cap: style.StartCap},
		{tip: pts[len(pts)-1], prev: pts[len(pts)-2], cap: style.EndCap},
	}
	for _, end := range ends {
		if end.cap == session.CapNone || head <= 0 {
			continue
		}
		dir := tactical.Direction(end.tip, end.prev)
		if dir == ([2]float32{}) {
			continue
		}
		paintMarkCap(pt, end.tip, dir, end.cap, color, width, head, halo)
	}
}

func paintMarkCap(pt *ui.Painter, tip, dir [2]float32, cap string, color ui.Color, width, head float32, halo ui.Color) {
	switch cap {
	case session.CapArrow:
		path := markArrowHead(tip, dir, head)
		if halo.A != 0 {
			pt.StrokePath(path, 5, halo)
		}
		pt.StrokePath(path, 2.4, markHeadUnderColor)
		pt.FillPath(path, color)
	case session.CapDot:
		dot := (&ui.Path{}).Circle(tip[0], tip[1], tactical.DotRadius)
		if halo.A != 0 {
			pt.FillPath((&ui.Path{}).Circle(tip[0], tip[1], tactical.DotRadius+2.2), halo)
		}
		pt.FillPath(dot, color)
		pt.StrokePath(dot, 1.2, markHeadUnderColor)
	case session.CapBar:
		a, b := tactical.BarCapSegment(tip, dir)
		path := (&ui.Path{}).MoveTo(a[0], a[1]).LineTo(b[0], b[1])
		if halo.A != 0 {
			pt.StrokePath(path, width+tactical.HaloExtra, halo)
		}
		pt.StrokePath(path, tactical.OutlineWidth(width), markUnderColor)
		pt.StrokePath(path, width, color)
	}
}

func markArrowHead(tip, dir [2]float32, head float32) *ui.Path {
	v := tactical.ArrowHeadVertices(tip, dir, head)
	return (&ui.Path{}).
		MoveTo(v[0][0], v[0][1]).
		LineTo(v[1][0], v[1][1]).
		LineTo(v[2][0], v[2][1]).
		LineTo(v[3][0], v[3][1]).
		Close()
}
