package tactical

import (
	"math"
	"testing"

	"github.com/sitne/vlreplay/internal/session"
)

func TestMarkPaintForDefaultsAndClamping(t *testing.T) {
	v1Arrow := &session.TacticalAnnotation{Kind: KindArrow}
	mp := MarkPaintFor(v1Arrow)
	if mp.Width != ArrowWidth {
		t.Fatalf("v1 arrow width = %v, want %v", mp.Width, ArrowWidth)
	}
	if mp.Style.EndCap != session.CapArrow || mp.Style.Dash != session.DashSolid {
		t.Fatalf("v1 arrow style = %+v, want solid + end arrow", mp.Style)
	}

	v2Custom := &session.TacticalAnnotation{
		Kind:  KindPen,
		Width: 4.5,
		Style: &session.AnnotationStyle{Dash: session.DashDashed, StartCap: session.CapDot, EndCap: session.CapBar},
	}
	mp2 := MarkPaintFor(v2Custom)
	if mp2.Width != 4.5 || mp2.Style.Dash != session.DashDashed || mp2.Style.StartCap != session.CapDot || mp2.Style.EndCap != session.CapBar {
		t.Fatalf("v2 custom paint = %+v", mp2)
	}
}

func TestDashArrayAndGeometry(t *testing.T) {
	on, off := DashArray(session.AnnotationStyle{Dash: session.DashDashed}, 2.6)
	if math.Abs(float64(on-5.4)) > 1e-4 || math.Abs(float64(off-8.6)) > 1e-4 {
		t.Fatalf("dashed (2.6) = (%v, %v), want (5.4, 8.6)", on, off)
	}
	dotOn, dotOff := DashArray(session.AnnotationStyle{Dash: session.DashDotted}, 2.6)
	if dotOn != 0 || math.Abs(float64(dotOff-6.6)) > 1e-4 {
		t.Fatalf("dotted (2.6) = (%v, %v), want (0, 6.6)", dotOn, dotOff)
	}

	pts := [][2]float32{{0, 0}, {100, 0}}
	head := HeadLength(Span(pts))
	if head != HeadMax {
		t.Fatalf("head(100) = %v, want %v", head, HeadMax)
	}
	body := BodyPoints(pts, session.AnnotationStyle{StartCap: session.CapArrow, EndCap: session.CapArrow}, head)
	if !(body[0][0] > 0 && body[1][0] < 100) {
		t.Fatalf("retracted body = %+v, want both ends retracted inward", body)
	}
	verts := ArrowHeadVertices([2]float32{100, 0}, [2]float32{1, 0}, head)
	if verts[0] != ([2]float32{100, 0}) || !(verts[2][0] < 100 && verts[2][0] > verts[1][0]) {
		t.Fatalf("unexpected arrow vertices = %+v", verts)
	}
	a, b := BarCapSegment([2]float32{100, 0}, [2]float32{1, 0})
	if math.Abs(float64(a[1]-(-BarLength/2))) > 1e-4 || math.Abs(float64(b[1]-(BarLength/2))) > 1e-4 {
		t.Fatalf("bar cap = (%+v, %+v)", a, b)
	}
}
