// Package webcanvas holds the headless, pure geometry and type-size decisions
// of the Web viewer's canvas renderer (cmd/wasm).
//
// The renderer itself lives in a js/wasm build, so nothing in cmd/wasm can be
// tested on the host. Keeping the parts that decide how large a label is, how
// a death marker encodes the team without colour, and where a label is clamped
// so it never leaves the canvas here lets ordinary Go tests pin them.
package webcanvas

import (
	"fmt"
	"math"
)

const (
	// MinTextPx is the canvas type floor. It is the same 12 px the DOM layer
	// uses (styles/index.css's --fs-12): the audit's rule is that no visible
	// text is smaller than 12 px, and painted canvas text is no exception.
	MinTextPx = 12.0

	// NameBasePx and RulerBasePx are the comfortable sizes at the reference
	// map square, scaled by Labels; both stay at or above 13 px.
	NameBasePx  = 13.0
	RulerBasePx = 13.0

	// CanvasFontFamily mirrors --font-ui in styles/index.css. Canvas text has no
	// webfont, so it names the same platform UI stack; the old "Inter" family
	// was never delivered and silently fell back (W-23).
	CanvasFontFamily = "'Segoe UI', 'Yu Gothic UI', system-ui, sans-serif"

	// referenceMapSize is the map square (CSS px) the base sizes are tuned for.
	referenceMapSize = 560.0
	// maxTextScale keeps labels from growing without bound on large stages.
	maxTextScale = 1.25
	// minIconRadius, maxIconRadius bound the player disc so a 12 px agent
	// initial still fits inside it.
	minIconRadius = 14.0
	maxIconRadius = 24.0
)

// LabelSizes are the paint sizes, in CSS px, of one canvas frame's text and
// player discs at the given map square (mapSize is the rendered map's short
// side in CSS px, as computeViewport produces it).
type LabelSizes struct {
	Name       float64 // player name
	HP         float64 // player HP/shield readout beside the name
	Ruler      float64 // ruler measurement label
	Spike      float64 // spike status label
	ScaleBar   float64 // metric scale-bar label
	Callout    float64 // map region name
	SiteLetter float64 // A/B/C site letter
	IconRadius float64 // player disc radius
}

// Labels returns the sizes for mapSize. Text grows with the stage up to 1.25x
// and never drops below MinTextPx, so a 768/600 px stage keeps readable labels
// while a full-screen stage gets larger ones.
func Labels(mapSize float64) LabelSizes {
	scale := 1.0
	if mapSize > 0 {
		scale = math.Max(1, math.Min(maxTextScale, mapSize/referenceMapSize))
	}
	size := func(base float64) float64 {
		return math.Max(MinTextPx, base*scale)
	}
	icon := minIconRadius
	if mapSize > 0 {
		icon = math.Max(minIconRadius, math.Min(maxIconRadius, mapSize*0.024))
	}
	return LabelSizes{
		Name:       size(NameBasePx),
		HP:         size(12),
		Ruler:      size(RulerBasePx),
		Spike:      size(12),
		ScaleBar:   size(12),
		Callout:    size(12),
		SiteLetter: math.Max(18, math.Min(28, mapSize*0.03)),
		IconRadius: icon,
	}
}

// Font returns a canvas font shorthand for the given weight and CSS px size.
// Sizes below the floor are raised rather than trusted, so a caller cannot
// regress the type floor by passing a small number.
func Font(weight int, px float64) string {
	if weight < 100 || weight > 900 {
		weight = 600
	}
	if !finite(px) || px < MinTextPx {
		px = MinTextPx
	}
	return fmt.Sprintf("%d %.1fpx %s", weight, px, CanvasFontFamily)
}

// HPText is the canvas HP readout: current HP, plus shield when the player has
// any ("100+50"), the same shape the HUD card uses. The number is the cue; the
// arc's colour is only redundant.
func HPText(hp, shield int) string {
	if shield > 0 {
		return fmt.Sprintf("%d+%d", hp, shield)
	}
	return fmt.Sprintf("%d", hp)
}

// MarkerShape names the outline a round-death marker paints around its cross.
// The team is encoded as a shape so the marker does not rely on the team hue
// alone (W-09); defender is a circle, attacker a triangle, unknown a diamond.
func MarkerShape(team string) string {
	switch team {
	case "defender":
		return "circle"
	case "attacker":
		return "triangle"
	default:
		return "diamond"
	}
}

// SpikeLabel is the text painted beside the spike marker: the in-flight action
// wins over the planted state, and a dropped/carried spike has no label.
func SpikeLabel(status, progressKind string) string {
	switch progressKind {
	case "plant":
		return "設置中"
	case "defuse":
		return "解除中"
	}
	if status == "planted" {
		return "SPIKE"
	}
	return ""
}

// ClampTextCenter keeps a horizontally centred label inside [margin,
// canvasWidth-margin]. A label wider than the canvas is centred instead of
// being pushed out of bounds, so nothing is clipped at a 600 px stage.
func ClampTextCenter(center, textWidth, canvasWidth, margin float64) float64 {
	if !finite(center) {
		return canvasWidth / 2
	}
	if canvasWidth <= 0 {
		return center
	}
	if margin < 0 {
		margin = 0
	}
	if textWidth+2*margin >= canvasWidth {
		return canvasWidth / 2
	}
	lo := margin + textWidth/2
	hi := canvasWidth - margin - textWidth/2
	if hi < lo {
		return canvasWidth / 2
	}
	return math.Max(lo, math.Min(hi, center))
}

// ClampTextTop keeps a label's top edge inside [margin, canvasHeight-margin]
// along the vertical axis.
func ClampTextTop(top, lineHeight, canvasHeight, margin float64) float64 {
	if !finite(top) {
		return 0
	}
	if canvasHeight <= 0 {
		return top
	}
	if margin < 0 {
		margin = 0
	}
	lo := margin
	hi := canvasHeight - margin - lineHeight
	if hi < lo {
		return lo
	}
	return math.Max(lo, math.Min(hi, top))
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
