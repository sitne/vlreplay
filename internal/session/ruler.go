package session

// The distance ruler as a mark. The ruler used to live in its own field
// (RoundDrawing.Ruler) with its own geometry, hit test and clear path; it is now
// a TacticalAnnotation of kind "ruler" whose two Points are its endpoints and
// whose Label is the read-out saved beside them, so one model, one hit test and
// one set of clear/undo paths cover every drawing on the board.
//
// The label is stored rather than recomputed because it is part of what the
// coach wrote down: a measurement saved as "12.4 m" still reads 12.4 m after a
// reload, even if the format later gains a digit.

import (
	"fmt"
	"math"

	"github.com/sitne/vlreplay/internal/theme"
)

const (
	// RulerMarkKind is the annotation kind of a distance measurement. The kind
	// is also the v1 straight/free hint, so an older reader that only knows
	// "pen" and "arrow" draws the measurement's line instead of nothing.
	RulerMarkKind = "ruler"

	// RulerMarkColor is the colour a ruler mark is saved with: the shared
	// tactical-selection cyan the ruler is drawn in idle (theme.Selection), so
	// the model and the painter cannot drift apart. The painter still recolours
	// a selected or eraser-hovered ruler, as it always has.
	RulerMarkColor = theme.Selection

	// LegacyRulerMarkID is the ID the v1 ruler slot migrates to. It is fixed
	// rather than generated so re-reading a file cannot produce a second mark
	// for the same measurement.
	LegacyRulerMarkID = "ruler-legacy"

	// RulerMeleeMPS and RulerRifleMPS are the travel speeds the read-out divides
	// the measured distance by (MAP-27), in metres per second.
	RulerMeleeMPS    = 6.73
	RulerPistolMPS   = 5.73
	RulerRifleMPS    = 5.4
	RulerOperatorMPS = 5.13
	RulerWalkMPS     = 3.75
	RulerNeonMPS     = 9.11
)

type RulerWeapon struct {
	ID    string
	Label string
	MPS   float64
}

var RulerWeapons = []RulerWeapon{
	{ID: "both", Label: "近接/ライフル", MPS: 0},
	{ID: "melee", Label: "ナイフ", MPS: RulerMeleeMPS},
	{ID: "pistol", Label: "ピストル/SMG", MPS: RulerPistolMPS},
	{ID: "rifle", Label: "ライフル", MPS: RulerRifleMPS},
	{ID: "operator", Label: "オペレーター", MPS: RulerOperatorMPS},
	{ID: "walk", Label: "歩き", MPS: RulerWalkMPS},
	{ID: "neon", Label: "ネオン走", MPS: RulerNeonMPS},
}

func RulerLabelForWeapon(start, end [2]float64, weaponID string) string {
	if weaponID == "" || weaponID == "both" {
		return RulerLabel(start, end)
	}
	meters := RulerLengthCm(start, end) / 100
	if math.IsNaN(meters) || math.IsInf(meters, 0) || meters < 0 {
		meters = 0
	}
	for _, w := range RulerWeapons {
		if w.ID == weaponID && w.MPS > 0 {
			return fmt.Sprintf("%.1f m  (%s %.1fs)", meters, w.Label, meters/w.MPS)
		}
	}
	return RulerLabel(start, end)
}

// RulerLengthCm returns the Euclidean distance between two world points in
// centimetres, the session's unit.
func RulerLengthCm(start, end [2]float64) float64 {
	return math.Hypot(end[0]-start[0], end[1]-start[1])
}

// RulerLabel formats a measurement's read-out: the distance in metres to one
// decimal, followed by the melee and rifle travel times over it, as the WebView's
// ruler overlay writes it (e.g. "12.3 m  (近接武器 1.8s / ライフル 2.3s)"). A
// missing or non-finite measurement clamps to zero rather than rendering NaN.
func RulerLabel(start, end [2]float64) string {
	meters := RulerLengthCm(start, end) / 100
	if math.IsNaN(meters) || math.IsInf(meters, 0) || meters < 0 {
		meters = 0
	}
	return fmt.Sprintf("%.1f m  (近接武器 %.1fs / ライフル %.1fs)",
		meters, meters/RulerMeleeMPS, meters/RulerRifleMPS)
}

// NewRulerMark builds the ruler mark for two world endpoints: the shape the ruler
// tool saves, and the shape a v1 measurement migrates to. Its style is the plain
// one (a solid line with no caps — the ruler's dashes and dots are the painter's
// fixed look, not a user parameter), and its label is the measurement's read-out.
//
// The ID is left to the caller, which knows whether this is a new measurement (a
// generated ID) or a migration (LegacyRulerMarkID).
func NewRulerMark(start, end [2]float64) TacticalAnnotation {
	return TacticalAnnotation{
		Kind:   RulerMarkKind,
		Color:  RulerMarkColor,
		Points: [][2]float64{start, end},
		V:      AnnotationVersion,
		Style:  &AnnotationStyle{Dash: DashSolid, StartCap: CapNone, EndCap: CapNone},
		Label:  RulerLabel(start, end),
	}
}

// RulerMarkEnds returns a ruler mark's endpoints, or ok=false when the mark is
// not a two-point measurement.
func RulerMarkEnds(a *TacticalAnnotation) (start, end [2]float64, ok bool) {
	if a == nil || a.Kind != RulerMarkKind || len(a.Points) < 2 {
		return [2]float64{}, [2]float64{}, false
	}
	return a.Points[0], a.Points[len(a.Points)-1], true
}

// isRulerMark reports whether a mark is a distance measurement.
func isRulerMark(a *TacticalAnnotation) bool {
	return a != nil && a.Kind == RulerMarkKind
}

// hasRulerMark reports whether a round already holds a measurement.
func hasRulerMark(annotations []TacticalAnnotation) bool {
	for i := range annotations {
		if isRulerMark(&annotations[i]) {
			return true
		}
	}
	return false
}

func RulerPolylineLengthCm(pts [][2]float64) float64 {
	if len(pts) < 2 {
		return 0
	}
	total := 0.0
	for i := 1; i < len(pts); i++ {
		total += math.Hypot(pts[i][0]-pts[i-1][0], pts[i][1]-pts[i-1][1])
	}
	return total
}

func RulerLabelForPoints(pts [][2]float64, weaponID string) string {
	if len(pts) <= 2 {
		if len(pts) < 2 {
			return ""
		}
		return RulerLabelForWeapon(pts[0], pts[1], weaponID)
	}
	meters := RulerPolylineLengthCm(pts) / 100
	if math.IsNaN(meters) || math.IsInf(meters, 0) || meters < 0 {
		meters = 0
	}
	if weaponID == "" || weaponID == "both" {
		return fmt.Sprintf("%.1f m  (近接武器 %.1fs / ライフル %.1fs)",
			meters, meters/RulerMeleeMPS, meters/RulerRifleMPS)
	}
	for _, w := range RulerWeapons {
		if w.ID == weaponID && w.MPS > 0 {
			return fmt.Sprintf("%.1f m  (%s %.1fs)", meters, w.Label, meters/w.MPS)
		}
	}
	return fmt.Sprintf("%.1f m  (近接武器 %.1fs / ライフル %.1fs)",
		meters, meters/RulerMeleeMPS, meters/RulerRifleMPS)
}
