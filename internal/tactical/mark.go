// Package tactical holds UI-framework-independent tactical drawing & board
// logic shared between the Native UI (MyGo) and the Web UI (WASM).
//
// Nothing in this package may import MyGo or syscall/js: renderers consume the
// resolved styles, dash patterns, and screen-space geometry produced here and
// issue their own native or Canvas 2D draw calls.
package tactical

import (
	"math"

	"github.com/sitne/vlreplay/internal/session"
)

// Kind constants matching session.TacticalAnnotation.Kind.
const (
	KindPen   = "pen"
	KindArrow = "arrow"
)

// Line widths and cap dimensions in DIP (screen pixels at 1x).
const (
	PenWidth   float32 = 2.6
	ArrowWidth float32 = 2.8

	UnderExtra float32 = 1.8
	UnderMin   float32 = 4.5
	HaloExtra  float32 = 5.4

	DotRadius float32 = 3.5
	BarLength float32 = 10
)

// Arrowhead geometry constants.
const (
	HeadMin    float32 = 12
	HeadMax    float32 = 20
	HeadShare  float32 = 0.24
	HeadSpread         = 27 * math.Pi / 180
	HeadNotch  float32 = 0.68
)

// Fixed dash/dot patterns in DIP.
const (
	DashOn  float32 = 8
	DashOff float32 = 6
	DotOn   float32 = 2
	DotOff  float32 = 4
)

// MarkPaint is the resolved rendering specification for one annotation.
type MarkPaint struct {
	Style session.AnnotationStyle
	Width float32
}

// MarkPaintFor resolves an annotation's v2 style and width using
// session.NormalizeAnnotation defaults so v1 and v2 marks render identically
// across Native and Web renderers.
func MarkPaintFor(ann *session.TacticalAnnotation) MarkPaint {
	if ann == nil {
		return MarkPaint{Width: PenWidth}
	}
	style := session.AnnotationStyle{}
	if ann.Style != nil {
		style = *ann.Style
	}
	copied := session.TacticalAnnotation{Kind: ann.Kind, Width: ann.Width, Style: &style}
	session.NormalizeAnnotation(&copied)
	width := PenWidth
	if ann.Kind == KindArrow {
		width = ArrowWidth
	}
	if copied.Width > 0 {
		width = float32(copied.Width)
	}
	return MarkPaint{Style: style, Width: width}
}

// OutlineWidth returns the dark under-stroke width for a given mark width.
func OutlineWidth(width float32) float32 {
	return float32(math.Max(float64(UnderMin), float64(width+UnderExtra)))
}

// DashArray returns the (on, off) dash lengths adjusted for round line caps so
// the visible ink matches the nominal pattern.
func DashArray(style session.AnnotationStyle, width float32) (on, off float32) {
	on, off = DashOn, DashOff
	if style.Dash == session.DashDotted {
		on, off = DotOn, DotOff
	}
	on -= width
	if on < 0 {
		on = 0
	}
	return on, off + width
}

// Span returns the straight-line distance between a mark's endpoints.
func Span(pts [][2]float32) float32 {
	if len(pts) < 2 {
		return 0
	}
	first, last := pts[0], pts[len(pts)-1]
	return float32(math.Hypot(float64(last[0]-first[0]), float64(last[1]-first[1])))
}

// HeadLength returns the arrowhead length for a given endpoint span, or 0 when
// the mark is too short to carry a cap.
func HeadLength(span float32) float32 {
	if span < 4 {
		return 0
	}
	return float32(math.Min(float64(HeadMax), math.Max(float64(HeadMin), float64(span*HeadShare))))
}

// Direction returns the unit vector pointing from `from` toward `tip`.
func Direction(tip, from [2]float32) [2]float32 {
	dx, dy := tip[0]-from[0], tip[1]-from[1]
	length := float32(math.Hypot(float64(dx), float64(dy)))
	if length <= 0 {
		return [2]float32{}
	}
	return [2]float32{dx / length, dy / length}
}

// Retract moves p toward `toward` by d, clamped to 45% of the segment length so
// double-headed short marks never invert.
func Retract(p, toward [2]float32, d float32) [2]float32 {
	dx, dy := toward[0]-p[0], toward[1]-p[1]
	length := float32(math.Hypot(float64(dx), float64(dy)))
	if length <= 0 {
		return p
	}
	if d > length*0.45 {
		d = length * 0.45
	}
	return [2]float32{p[0] + dx/length*d, p[1] + dy/length*d}
}

// BodyPoints returns the retracted polyline points for a mark body so arrow
// caps meet the notch without the dark under-stroke poking past the tip.
func BodyPoints(pts [][2]float32, style session.AnnotationStyle, head float32) [][2]float32 {
	body := append([][2]float32(nil), pts...)
	if head <= 0 || len(body) < 2 {
		return body
	}
	notch := head * HeadNotch
	if style.StartCap == session.CapArrow {
		body[0] = Retract(body[0], body[1], notch)
	}
	if style.EndCap == session.CapArrow {
		body[len(body)-1] = Retract(body[len(body)-1], body[len(body)-2], notch)
	}
	return body
}

// ArrowHeadVertices returns the 4 closed-polygon vertices (tip, left barb,
// notch, right barb) of a filled arrowhead anchored at tip pointing along dir.
func ArrowHeadVertices(tip, dir [2]float32, head float32) [4][2]float32 {
	angle := math.Atan2(float64(dir[1]), float64(dir[0]))
	cos, sin := math.Cos(angle), math.Sin(angle)
	left, right := angle-HeadSpread, angle+HeadSpread
	notch := float64(head * HeadNotch)
	return [4][2]float32{
		tip,
		{
			tip[0] - float32(float64(head)*math.Cos(left)),
			tip[1] - float32(float64(head)*math.Sin(left)),
		},
		{
			tip[0] - float32(cos*notch),
			tip[1] - float32(sin*notch),
		},
		{
			tip[0] - float32(float64(head)*math.Cos(right)),
			tip[1] - float32(float64(head)*math.Sin(right)),
		},
	}
}

// BarCapSegment returns the two endpoints of a perpendicular bar cap at tip.
func BarCapSegment(tip, dir [2]float32) (a, b [2]float32) {
	px, py := -dir[1], dir[0]
	half := BarLength / 2
	return [2]float32{tip[0] - px*half, tip[1] - py*half},
		[2]float32{tip[0] + px*half, tip[1] + py*half}
}
