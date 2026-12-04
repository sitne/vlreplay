package tactical

import (
	"math"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/session"
)

func TestDistToSegment(t *testing.T) {
	if got := DistToSegment(5, 3, 0, 0, 10, 0); math.Abs(got-3) > 1e-6 {
		t.Fatalf("perpendicular distance = %v, want 3", got)
	}
	if got := DistToSegment(-3, 4, 0, 0, 10, 0); math.Abs(got-5) > 1e-6 {
		t.Fatalf("endpoint distance = %v, want 5", got)
	}
	if got := DistToSegment(3, 4, 0, 0, 0, 0); math.Abs(got-5) > 1e-6 {
		t.Fatalf("degenerate segment distance = %v, want 5", got)
	}
}

func TestHitTestDrawingsPriorityAndArrowTip(t *testing.T) {
	identity := func(x, y float64) (float64, float64) { return x, y }
	anns := []session.TacticalAnnotation{
		{ID: "first", Kind: KindPen, Points: [][2]float64{{0, 0}, {100, 0}}},
		{ID: "second", Kind: KindArrow, Points: [][2]float64{{0, 0}, {100, 0}}},
	}
	ruler := &session.RulerMeasurement{Start: [2]float64{0, 50}, End: [2]float64{100, 50}}

	// Overlapping strokes: most recent annotation wins.
	hit := HitTestDrawings(anns, ruler, identity, 50, 2, DrawToleranceDIP)
	if hit.Kind != HitAnnotation || hit.ID != "second" || hit.Index != 1 {
		t.Fatalf("hit = %+v, want second (index 1)", hit)
	}

	// Arrow tip gets +8 DIP tolerance.
	tipHit := HitTestDrawings(anns, ruler, identity, 115, 0, DrawToleranceDIP)
	if tipHit.Kind != HitAnnotation || tipHit.ID != "second" {
		t.Fatalf("tip hit = %+v, want second", tipHit)
	}

	// Ruler hit when no annotation matches.
	rHit := HitTestDrawings(anns, ruler, identity, 50, 52, DrawToleranceDIP)
	if rHit.Kind != HitRuler {
		t.Fatalf("ruler hit = %+v, want HitRuler", rHit)
	}

	// Miss returns invalid HitResult.
	miss := HitTestDrawings(anns, ruler, identity, 50, 200, DrawToleranceDIP)
	if miss.Valid() {
		t.Fatalf("miss = %+v, want invalid", miss)
	}
}

func TestSimplifyFreehandAndCap(t *testing.T) {
	identity := func(x, y float64) (float64, float64) { return x, y }
	// Collinear points with a tiny 0.5 DIP wobble collapse to 2 endpoints.
	line := [][2]float64{{0, 0}, {25, 0.5}, {50, -0.4}, {75, 0.3}, {100, 0}}
	got := SimplifyFreehand(line, identity, FreeSimplifyToleranceDIP, FreeMaxPoints)
	if len(got) != 2 {
		t.Fatalf("collinear simplified len = %d, want 2: %+v", len(got), got)
	}

	// Sharp corner outside tolerance is preserved.
	corner := [][2]float64{{0, 0}, {50, 0}, {50, 40}, {100, 40}}
	gotCorner := SimplifyFreehand(corner, identity, FreeSimplifyToleranceDIP, FreeMaxPoints)
	if len(gotCorner) != 4 {
		t.Fatalf("corner simplified len = %d, want 4", len(gotCorner))
	}

	// CapPoints preserves endpoints and respects max.
	many := make([][2]float64, 100)
	for i := range many {
		many[i] = [2]float64{float64(i), 0}
	}
	capped := CapPoints(many, 10)
	if len(capped) != 10 || capped[0] != many[0] || capped[9] != many[99] {
		t.Fatalf("capped = len %d endpoints (%v, %v)", len(capped), capped[0], capped[len(capped)-1])
	}
}

func TestRulerLabel(t *testing.T) {
	r := &session.RulerMeasurement{Start: [2]float64{0, 0}, End: [2]float64{1000, 0}}
	got := RulerLabel(r)
	if !strings.HasPrefix(got, "10.0 m") || !strings.Contains(got, "近接武器") || !strings.Contains(got, "ライフル") {
		t.Fatalf("RulerLabel = %q", got)
	}
	if zero := RulerLabel(nil); !strings.HasPrefix(zero, "0.0 m") {
		t.Fatalf("RulerLabel(nil) = %q", zero)
	}
}
