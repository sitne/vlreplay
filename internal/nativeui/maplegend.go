package nativeui

import (
	"github.com/egoist/mygo/ui"
)

// mapLegendPiece is one run of text in the map legend. Keeping the runs as
// data (rather than one painted string) lets the team words wear the same
// colours as the player rings and vision fans they explain, and lets the
// legend shrink to just the orientation and death hints on narrow maps.
type mapLegendPiece struct {
	text  string
	kind  string
	color ui.Color
}

// mapLegendPieces returns the legend runs for the map's current layer state.
// The legend is painted over the canvas, not an interactive control: it
// exists so a first-time viewer can read "fan = vision, DEF green / ATK red"
// without opening a tooltip or a settings dialog.
func mapLegendPieces(showVision bool) []mapLegendPiece {
	muted := ui.Hex(colorText).Alpha(0.92)
	dim := ui.Hex(colorTextMuted).Alpha(0.65)
	pieces := []mapLegendPiece{
		{text: "向き＝三角", kind: "hint", color: muted},
		{text: " ・ ", kind: "hint", color: dim},
		{text: "デス＝×", kind: "hint", color: muted},
	}
	if !showVision {
		return pieces
	}
	// "扇" (fan) names the shape rather than calling it an "area", which was
	// the exact confusion the old solid fills caused.
	pieces = append(pieces,
		mapLegendPiece{text: " ・ ", kind: "hint", color: dim},
		mapLegendPiece{text: "視界＝扇（", kind: "hint", color: muted},
		mapLegendPiece{text: "DEF", kind: "defender", color: ui.Hex(colorDefender)},
		mapLegendPiece{text: "＝緑", kind: "hint", color: muted},
		mapLegendPiece{text: " / ", kind: "hint", color: dim},
		mapLegendPiece{text: "ATK", kind: "attacker", color: ui.Hex(colorAttacker)},
		mapLegendPiece{text: "＝赤", kind: "hint", color: muted},
		mapLegendPiece{text: "）", kind: "hint", color: muted},
	)
	return pieces
}

// compactMapLegendPieces is the shorter key for narrow canvas: the same
// meaning, without the full-width punctuation, so the legend stays on screen
// when the split is squeezed instead of disappearing exactly when it helps.
func compactMapLegendPieces(showVision bool) []mapLegendPiece {
	muted := ui.Hex(colorText).Alpha(0.92)
	dim := ui.Hex(colorTextMuted).Alpha(0.65)
	pieces := []mapLegendPiece{
		{text: "向き＝三角", kind: "hint", color: muted},
		{text: " ・ ", kind: "hint", color: dim},
		{text: "×＝デス", kind: "hint", color: muted},
	}
	if showVision {
		pieces = append(pieces,
			mapLegendPiece{text: " ・ ", kind: "hint", color: dim},
			mapLegendPiece{text: "扇＝視界 ", kind: "hint", color: muted},
			mapLegendPiece{text: "DEF", kind: "defender", color: ui.Hex(colorDefender)},
			mapLegendPiece{text: " ", kind: "hint", color: dim},
			mapLegendPiece{text: "ATK", kind: "attacker", color: ui.Hex(colorAttacker)},
		)
	}
	return pieces
}

// mapLegendText is the plain-text form of the legend, used by tests and as
// the accessible description for the legend's map region.
func mapLegendText(showVision bool) string {
	text := ""
	for _, piece := range mapLegendPieces(showVision) {
		text += piece.text
	}
	return text
}

// drawMapLegend paints the always-visible key at the canvas's top-left, above
// the map furniture. It stays inside the canvas clip and never takes input.
func drawMapLegend(p *replaySession, pt *ui.Painter, r ui.Rect) {
	// The legend explains the replay's live layer (direction, death, vision).
	// A tactical board has no live players to explain, so keep the map clean
	// there; tiny canvases too small to hold a short key omit it.
	if p == nil || p.mapAsset == nil || p.visual == nil || p.stratBoard != nil ||
		r.W < 220 || r.H < 150 {
		return
	}
	compact := r.W < 620 || r.H < 430
	fontSize := float32(12)
	padX, pillH := float32(10), float32(28)
	pieces := mapLegendPieces(p.showVision())
	if compact {
		fontSize, padX, pillH = 10.5, 8, 24
		pieces = compactMapLegendPieces(p.showVision())
	}
	total := float32(0)
	for _, piece := range pieces {
		total += labelWidth(piece.text, fontSize)
	}
	pill := ui.Rect{X: r.X + 14, Y: r.Y + 12, W: total + padX*2, H: pillH}
	pt.Fill(pill, ui.Hex(colorBGDeep).Alpha(0.82), 4)
	pt.Stroke(pill, ui.Hex(colorTextMuted).Alpha(0.34), 4, 1)
	x := pill.X + padX
	y := pill.Y + (pillH-fontSize)/2 - 1.5
	for _, piece := range pieces {
		pt.Text(x, y, piece.text, fontSize, piece.color)
		x += labelWidth(piece.text, fontSize)
	}
}
