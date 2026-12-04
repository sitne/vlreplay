package tactical

import (
	"math"

	"github.com/sitne/vlreplay/internal/session"
)

// Shared interaction & simplification tolerances in canvas DIPs (1x screen px).
const (
	DrawToleranceDIP         = 11.0
	FreeSimplifyToleranceDIP = 2.0
	FreeMaxPoints            = 512

	// The ruler's travel speeds: the read-out divides the measured distance by
	// them. They live with the measurement (session/ruler.go), which saves the
	// label a v1 ruler migrates to; these aliases keep the Web/WASM reader's
	// names.
	RulerMeleeMPS = session.RulerMeleeMPS
	RulerRifleMPS = session.RulerRifleMPS
)

// HitKind identifies what a canvas hit test struck.
type HitKind int

const (
	HitNone HitKind = iota
	HitAnnotation
	HitRuler
)

// HitResult is the outcome of HitTestDrawings.
type HitResult struct {
	Kind  HitKind
	Index int    // slice index into annotations when Kind == HitAnnotation; -1 otherwise
	ID    string // annotation ID when Kind == HitAnnotation
}

// Valid reports whether the hit test struck an annotation or the ruler.
func (h HitResult) Valid() bool { return h.Kind != HitNone }

// DistToSegment returns the Euclidean distance from (px, py) to segment a→b.
func DistToSegment(px, py, ax, ay, bx, by float64) float64 {
	vx, vy := bx-ax, by-ay
	lengthSq := vx*vx + vy*vy
	if lengthSq <= 1e-6 {
		return math.Hypot(px-ax, py-ay)
	}
	t := ((px-ax)*vx + (py-ay)*vy) / lengthSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return math.Hypot(px-(ax+t*vx), py-(ay+t*vy))
}

// HitTestDrawings finds the annotation or ruler within tolerance DIPs of (x, y)
// in canvas space. The most recent annotation wins, straight arrows get an
// extra 8 DIP tip margin for their arrowhead, and the ruler is checked last.
//
// ruler is the v1 single-measurement slot, which the Web/WASM reader still
// passes; the native app passes nil because a ruler is an ordinary mark in
// annotations there (session/ruler.go).
func HitTestDrawings(
	annotations []session.TacticalAnnotation,
	ruler *session.RulerMeasurement,
	project func(wx, wy float64) (float64, float64),
	x, y, tolerance float64,
) HitResult {
	if project == nil {
		return HitResult{Index: -1}
	}
	for i := len(annotations) - 1; i >= 0; i-- {
		ann := &annotations[i]
		if len(ann.Points) < 2 {
			continue
		}
		if ann.Kind == KindArrow {
			ax, ay := project(ann.Points[0][0], ann.Points[0][1])
			bx, by := project(ann.Points[len(ann.Points)-1][0], ann.Points[len(ann.Points)-1][1])
			if DistToSegment(x, y, ax, ay, bx, by) <= tolerance ||
				math.Hypot(x-bx, y-by) <= tolerance+8 {
				return HitResult{Kind: HitAnnotation, Index: i, ID: ann.ID}
			}
			continue
		}
		for j := 0; j < len(ann.Points)-1; j++ {
			ax, ay := project(ann.Points[j][0], ann.Points[j][1])
			bx, by := project(ann.Points[j+1][0], ann.Points[j+1][1])
			if DistToSegment(x, y, ax, ay, bx, by) <= tolerance {
				return HitResult{Kind: HitAnnotation, Index: i, ID: ann.ID}
			}
		}
	}
	if ruler != nil {
		ax, ay := project(ruler.Start[0], ruler.Start[1])
		bx, by := project(ruler.End[0], ruler.End[1])
		if DistToSegment(x, y, ax, ay, bx, by) <= tolerance {
			return HitResult{Kind: HitRuler, Index: -1}
		}
	}
	return HitResult{Index: -1}
}

// SimplifyFreehand thins worldPoints using Douglas-Peucker in projected canvas
// DIPs (toleranceDIP) and caps the result to maxPoints while preserving the
// first and last endpoints.
func SimplifyFreehand(
	worldPoints [][2]float64,
	project func(wx, wy float64) (float64, float64),
	toleranceDIP float64,
	maxPoints int,
) [][2]float64 {
	if len(worldPoints) <= 2 || project == nil {
		return worldPoints
	}
	canvas := make([][2]float64, len(worldPoints))
	for i, w := range worldPoints {
		x, y := project(w[0], w[1])
		canvas[i] = [2]float64{x, y}
	}
	keep := make([]bool, len(worldPoints))
	keep[0], keep[len(worldPoints)-1] = true, true
	SimplifyDouglasPeucker(canvas, 0, len(worldPoints)-1, toleranceDIP, keep)
	thinned := make([][2]float64, 0, len(worldPoints))
	for i, w := range worldPoints {
		if keep[i] {
			thinned = append(thinned, w)
		}
	}
	return CapPoints(thinned, maxPoints)
}

// SimplifyDouglasPeucker marks points in first..last further than tolerance
// from the chord connecting first and last.
func SimplifyDouglasPeucker(points [][2]float64, first, last int, tolerance float64, keep []bool) {
	if last <= first+1 {
		return
	}
	furthest, index := 0.0, -1
	for i := first + 1; i < last; i++ {
		d := DistToSegment(points[i][0], points[i][1],
			points[first][0], points[first][1], points[last][0], points[last][1])
		if d > furthest {
			furthest, index = d, i
		}
	}
	if index < 0 || furthest <= tolerance {
		return
	}
	keep[index] = true
	SimplifyDouglasPeucker(points, first, index, tolerance, keep)
	SimplifyDouglasPeucker(points, index, last, tolerance, keep)
}

// CapPoints evenly subsamples points down to max while preserving endpoints.
func CapPoints(points [][2]float64, max int) [][2]float64 {
	if max < 2 || len(points) <= max {
		return points
	}
	out := make([][2]float64, max)
	step := float64(len(points)-1) / float64(max-1)
	for i := range out {
		out[i] = points[int(math.Round(float64(i)*step))]
	}
	out[0] = points[0]
	out[max-1] = points[len(points)-1]
	return out
}

// RulerLengthCm returns the ruler's Euclidean length in world centimetres.
//
// The measurement and its label are the model's (session/ruler.go) because a
// saved drawing carries the label; this and RulerLabel keep the Web/WASM
// reader's names for the same values.
func RulerLengthCm(r *session.RulerMeasurement) float64 {
	if r == nil {
		return 0
	}
	return session.RulerLengthCm(r.Start, r.End)
}

// RulerLabel formats the shared distance and melee/rifle travel-time label.
func RulerLabel(r *session.RulerMeasurement) string {
	if r == nil {
		return session.RulerLabel([2]float64{}, [2]float64{})
	}
	return session.RulerLabel(r.Start, r.End)
}
