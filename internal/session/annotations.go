package session

import "math"

// The drawing model, version 2.
//
// A mark stores two things separately: the geometry the user drew (Points) and
// the parameters it is drawn with (Style, Width, Color). Version 1 stored only
// the geometry plus a kind that hard-coded the whole look ("pen" = freehand,
// "arrow" = straight line with an arrowhead), so a dashed line or a line with no
// cap had no representation at all. Version 2 is additive: the v1 Kind stays as
// the straight/free hint ("arrow" for a two-point line, "pen" for freehand,
// "ruler" for a measurement), so an older reader still draws something, while
// Style carries the parameters a newer reader renders.
//
// The model is mirrored by the Web viewer (internal/web/static/app.js). Keep the
// two in step: the shared fixtures in testdata/annotations are the contract.
//
// The ruler is a mark of kind "ruler" (ruler.go): its two Points are the
// measurement's endpoints and its Label is the saved read-out.

// Dash styles a line body may take. Dash length and gap are deliberately not
// user parameters: fixed patterns keep a shared or co-edited drawing readable,
// and every extra knob multiplies the states a merge has to reason about.
const (
	DashSolid  = "solid"
	DashDashed = "dashed"
	DashDotted = "dotted"
)

// Caps a line end may take (the Google Slides / PowerPoint connector set).
const (
	CapNone  = "none"
	CapArrow = "arrow"
	CapDot   = "dot"
	CapBar   = "bar"
)

// AnnotationStyle is how a mark is drawn. Empty fields mean the kind's default,
// filled by NormalizeAnnotation.
type AnnotationStyle struct {
	Dash     string `json:"dash,omitempty"`
	StartCap string `json:"start,omitempty"`
	EndCap   string `json:"end,omitempty"`
}

// AnnotationVersion is the current drawing model version.
const AnnotationVersion = 2

// annotationMaxWidth and annotationMinWidth bound the stroke width a mark may
// ask for; a corrupt or future value is clamped rather than trusted.
const (
	annotationMinWidth = 0.5
	annotationMaxWidth = 8.0
)

// NormalizeAnnotation fills a mark's v2 fields from its v1 shape and defaults,
// and clamps values a hand-written or future file could carry. It is idempotent.
//
// It runs on every read (normalizeSession), so a v1 file is drawn with the v2
// parameters without being rewritten first, and the next save writes v2.
func NormalizeAnnotation(a *TacticalAnnotation) {
	if a == nil {
		return
	}
	// The v1 kinds are the straight/free hint; keep drawing them.
	if a.Kind == "" {
		a.Kind = "pen"
	}
	if a.V < AnnotationVersion {
		a.V = AnnotationVersion
	}
	if a.Style == nil {
		a.Style = &AnnotationStyle{}
	}
	if a.Style.Dash == "" || !validDash(a.Style.Dash) {
		a.Style.Dash = DashSolid
	}
	if a.Style.StartCap == "" || !validCap(a.Style.StartCap) {
		a.Style.StartCap = CapNone
	}
	if a.Style.EndCap == "" || !validCap(a.Style.EndCap) {
		// A v1 arrow keeps its arrowhead; everything else had no cap.
		if a.Kind == "arrow" {
			a.Style.EndCap = CapArrow
		} else {
			a.Style.EndCap = CapNone
		}
	}
	if !finitePositive(a.Width) {
		a.Width = 0 // 0 means "the renderer's default width"
	} else {
		a.Width = math.Min(annotationMaxWidth, math.Max(annotationMinWidth, a.Width))
	}
	// The label is a ruler's read-out; a stray one on another kind is dropped,
	// and a ruler that arrived without one (a hand-written file) gets it from
	// its own endpoints.
	if a.Kind == RulerMarkKind {
		if a.Label == "" && len(a.Points) >= 2 {
			a.Label = RulerLabel(a.Points[0], a.Points[len(a.Points)-1])
		}
	} else {
		a.Label = ""
	}
}

// NormalizeDrawing normalizes every mark of one round and migrates the v1 ruler
// slot: a measurement read from RoundDrawing.Ruler becomes a ruler mark in
// Annotations, so the mark list is the one home for every drawing on the board.
//
// The migration is idempotent — the field is cleared once it has been carried
// over, and a round that already holds a measurement is left alone — so reading
// the same round twice never produces two rulers.
func NormalizeDrawing(d *RoundDrawing) {
	if d == nil {
		return
	}
	if d.Ruler != nil {
		if !hasRulerMark(d.Annotations) {
			// The migrated ruler sorts first: the v1 hit test reached the ruler
			// only after every annotation, and a mark's position is its hit
			// priority (the most recent mark wins).
			d.Annotations = append([]TacticalAnnotation{legacyRulerMark(*d.Ruler)}, d.Annotations...)
		}
		d.Ruler = nil
	}
	for i := range d.Annotations {
		NormalizeAnnotation(&d.Annotations[i])
	}
}

// legacyRulerMark is the mark a v1 RoundDrawing.Ruler measurement migrates to.
func legacyRulerMark(r RulerMeasurement) TacticalAnnotation {
	mark := NewRulerMark(r.Start, r.End)
	mark.ID = LegacyRulerMarkID
	return mark
}

func validDash(v string) bool {
	switch v {
	case DashSolid, DashDashed, DashDotted:
		return true
	}
	return false
}

func validCap(v string) bool {
	switch v {
	case CapNone, CapArrow, CapDot, CapBar:
		return true
	}
	return false
}

func finitePositive(v float64) bool {
	return v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0)
}
