package nativeui

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
)

// The tactical drawing layer's view: the annotations, ruler marks and
// in-progress stroke painted over the map in world coordinates through the
// current viewport. The tools that make them live in the screen's left rail
// (toolrail.go).

// drawDrawErrorLine puts the session-save failure under the map: it is
// persistent and readable, a 12 px status line with a warning icon rather than
// a colour-only fragment in the toolbar row it used to sit in (F-48).
func drawDrawErrorLine(c *ui.Context, p *replaySession) {
	if p.saveErr != "" {
		statusErrorLine(c, p.saveErr)
	}
}

// drawTacticalLayer paints the round's drawings over the map: pen strokes and
// arrows first, then the ruler marks and their distance labels, and the
// in-progress stroke on top — the layer order the single-measurement ruler
// always had. Every point goes through worldToCanvas with the current viewport,
// so the drawings stay pinned to the map while the replay plays, zooms and pans.
// It draws after the player icons, so a stroke is never hidden under them. The
// pan tool's selection (and the eraser's hover) is highlighted as the WebView's
// renderer highlights it. It takes a *replaySession rather than the App so the
// offscreen export renderer can reuse it.
//
// The 定規 display layer hides the ruler marks (and a ruler being dragged)
// without touching their data: they stay in the round, in the undo history and
// in the session file.
func drawTacticalLayer(p *replaySession, pt *ui.Painter, vp mapViewport) {
	if p.mapAsset == nil || vp.size <= 1 {
		return
	}
	for i := range p.annotations {
		ann := &p.annotations[i]
		if ann.Kind == annotationKindRuler {
			continue
		}
		hit := p.eraseHover.kind == drawHitAnnotation && p.eraseHover.id == ann.ID
		selected := p.selected.kind == drawHitAnnotation && p.selected.id == ann.ID
		drawAnnotation(p, pt, vp, ann, hit, selected)
	}
	if p.draft != nil && p.draft.Kind != annotationKindRuler {
		drawAnnotation(p, pt, vp, p.draft, false, false)
	}
	if !p.showRuler() {
		return
	}
	for i := range p.annotations {
		ann := &p.annotations[i]
		if ann.Kind != annotationKindRuler {
			continue
		}
		hit := p.eraseHover.kind == drawHitAnnotation && p.eraseHover.id == ann.ID
		selected := p.selected.kind == drawHitAnnotation && p.selected.id == ann.ID
		drawRulerMark(p, pt, vp, ann, hit, selected)
	}
	if p.draft != nil && p.draft.Kind == annotationKindRuler {
		drawRulerMark(p, pt, vp, p.draft, false, false)
	}
}

// selectionHaloColor is the colour of a selected drawing's halo.
var selectionHaloColor = ui.Hex(colorSelection)

// drawAnnotation paints one mark — a freehand pen stroke, a straight arrow, or a
// v2 mark with a dashed body or caps — through the unified mark painter
// (markpaint.go), in its own colour. The pan tool's selection and the eraser's
// hover are the same mark painted with a halo, as the WebView highlights them. A
// v1 mark (one with no style) draws exactly as it always has: a mark of kind
// "arrow" is the straight line between its ends with an arrowhead, and a pen is
// a solid freehand line with no caps.
func drawAnnotation(p *replaySession, pt *ui.Painter, vp mapViewport, ann *session.TacticalAnnotation, eraseHover, selected bool) {
	points := worldPointsToCanvas(p, vp, ann.Points)
	if len(points) < 2 {
		return
	}
	if ann.Kind == annotationKindArrow {
		// The v1 straight hint: an "arrow" mark is the line between its ends,
		// whatever intermediate points a hand-written file carries.
		points = [][2]float32{points[0], points[len(points)-1]}
	}
	color := parseColor(ann.Color, ui.Hex(colorGold))
	var halo ui.Color
	switch {
	case eraseHover:
		color = ui.Hex(colorSpikePlanted)
		halo = ui.Hex(colorSpikePlanted).Alpha(0.88)
	case selected:
		halo = selectionHaloColor.Alpha(0.68)
	}
	paint := markPaintFor(ann)
	paintMarkDIPs(pt, points, color, paint.width, paint.style, halo)
	if ann.Label != "" && p.showRuler() {
		var mx, my float32
		if len(points) == 2 {
			mx = (points[0][0] + points[1][0]) / 2
			my = (points[0][1] + points[1][1]) / 2
		} else {
			mid := points[len(points)/2]
			mx, my = mid[0], mid[1]
		}
		drawRulerLabel(pt, p.mapBounds, mx, my, ann.Label, color)
	}
	if selected && !eraseHover && ann.Kind != annotationKindArrow {
		// The stroke's ends get the selection's dots, as the WebView draws them.
		for _, endpoint := range [][2]float32{points[0], points[len(points)-1]} {
			fillCircle(pt, endpoint[0], endpoint[1], 4.2, selectionHaloColor)
			strokeCircle(pt, endpoint[0], endpoint[1], 4.2, 1.5, ui.Hex(colorBGDeep))
		}
	}
}

// rulerStyle is the ruler overlay's fixed semantic palette (MAP-27), painted as
// drawRuler in src/lib/renderer.ts paints it: cyan while the ruler is an idle
// measurement, gold while the pan tool has it selected, red while the eraser
// hovers it (faded to the WebView's 82 % globalAlpha). The draw colour
// recolours pen strokes and arrows only, never the ruler; a selected ruler mark
// is found by its ID like any other mark.
type rulerStyle struct {
	line, ring, halo, dot, labelBorder ui.Color
	dotRadius                          float32
	haloWidth                          float32
}

// rulerStyleFor picks the ruler's colours and dot sizes for its state.
func rulerStyleFor(eraseHover, selected bool) rulerStyle {
	st := rulerStyle{
		line:        ui.Hex(colorSelection),
		ring:        ui.Hex(colorSelection).Alpha(0.22),
		dot:         ui.Hex(colorSelection),
		dotRadius:   4,
		haloWidth:   7,
		labelBorder: ui.Hex(colorSelection),
	}
	if selected && !eraseHover {
		st.line = ui.Hex(colorGold)
		st.halo = ui.Hex(colorGold).Alpha(0.55)
		st.dot = ui.Hex(colorGold)
		st.dotRadius = 5
		st.labelBorder = ui.Hex(colorGold)
	}
	if eraseHover {
		// renderer.ts wraps the whole erase-hover ruler in globalAlpha 0.82.
		const fade = 0.82
		st.line = ui.Hex(colorSpikePlanted).Alpha(fade)
		st.ring = ui.Hex(colorSpikePlanted).Alpha(0.35 * fade)
		st.halo = ui.Hex(colorSpikePlanted).Alpha(0.72 * fade)
		st.dot = ui.Hex(colorSpikePlanted).Alpha(fade)
		st.dotRadius = 4
		st.labelBorder = ui.Hex(colorSpikePlanted).Alpha(fade)
	}
	return st
}

// drawRulerMark paints one distance measurement: the measurement vector as a
// dashed line in the WebView's fixed semantic colours (cyan when idle, gold when
// selected, red under the eraser), a dotted ring around its start at the measured
// radius, its endpoint dots, and the saved distance with the melee/rifle travel
// times on a small pill at the midpoint. The mark's own Color and Style are not
// used: the ruler's look is the fixed semantic overlay it always was, and the
// mark stores the idle cyan only so the model names the colour it is drawn in.
func drawRulerMark(p *replaySession, pt *ui.Painter, vp mapViewport, ann *session.TacticalAnnotation, eraseHover, selected bool) {
	if len(ann.Points) > 2 {
		pts := make([][2]float32, 0, len(ann.Points))
		for _, wp := range ann.Points {
			px, py := vp.worldToCanvas(p.mapAsset, p.rotation, wp[0], wp[1])
			if finite(px) && finite(py) {
				pts = append(pts, [2]float32{float32(px), float32(py)})
			}
		}
		if len(pts) < 2 {
			return
		}
		st := rulerStyleFor(eraseHover, selected)
		if eraseHover || selected {
			pt.StrokePolyline(pts, st.haloWidth, st.halo)
		}
		path := (&ui.Path{}).MoveTo(pts[0][0], pts[0][1])
		for i := 1; i < len(pts); i++ {
			path.LineTo(pts[i][0], pts[i][1])
		}
		pt.StrokePath(path.Dash(0, 6, 4), 2.2, st.line)
		for _, endpoint := range [][2]float32{pts[0], pts[len(pts)-1]} {
			fillCircle(pt, endpoint[0], endpoint[1], st.dotRadius, st.dot)
			strokeCircle(pt, endpoint[0], endpoint[1], st.dotRadius, 1.5, ui.Hex(colorBGDeep))
		}
		mid := pts[len(pts)/2]
		drawRulerLabel(pt, p.mapBounds, mid[0], mid[1], rulerMarkLabel(ann), st.labelBorder)
		return
	}
	start, end, ok := session.RulerMarkEnds(ann)
	if !ok {
		return
	}
	x1, y1 := vp.worldToCanvas(p.mapAsset, p.rotation, start[0], start[1])
	x2, y2 := vp.worldToCanvas(p.mapAsset, p.rotation, end[0], end[1])
	if !finite(x1) || !finite(y1) || !finite(x2) || !finite(y2) {
		return
	}
	ax, ay, bx, by := float32(x1), float32(y1), float32(x2), float32(y2)
	pixelLength := float64(math.Hypot(float64(bx-ax), float64(by-ay)))
	if pixelLength <= 2 {
		return
	}
	st := rulerStyleFor(eraseHover, selected)
	// The radius preview ring around the start point, as the WebView drawRuler
	// does: it shows the circle the measurement sweeps out.
	pt.StrokePath((&ui.Path{}).Circle(ax, ay, float32(pixelLength)).Dash(0, 4, 4),
		1.2, st.ring)
	if eraseHover || selected {
		pt.StrokePolyline([][2]float32{{ax, ay}, {bx, by}}, st.haloWidth, st.halo)
	}
	pt.StrokePath((&ui.Path{}).MoveTo(ax, ay).LineTo(bx, by).Dash(0, 6, 4), 2.2, st.line)
	for _, endpoint := range [][2]float32{{ax, ay}, {bx, by}} {
		fillCircle(pt, endpoint[0], endpoint[1], st.dotRadius, st.dot)
		strokeCircle(pt, endpoint[0], endpoint[1], st.dotRadius, 1.5, ui.Hex(colorBGDeep))
	}
	drawRulerLabel(pt, p.mapBounds, (ax+bx)/2, (ay+by)/2, rulerMarkLabel(ann), st.labelBorder)
}

// rulerMarkLabel is the read-out painted on a measurement: the label saved with
// the mark. A mark that arrived without one (a hand-written file that skipped
// normalization) falls back to the distance its endpoints give, so the ruler
// still reads out rather than painting an empty pill.
func rulerMarkLabel(ann *session.TacticalAnnotation) string {
	if ann.Label != "" {
		return ann.Label
	}
	start, end, ok := session.RulerMarkEnds(ann)
	if !ok {
		return ""
	}
	return session.RulerLabel(start, end)
}

// drawRulerLabel paints the distance label on a dark pill above the ruler's
// midpoint, outlined in the ruler's state colour and kept inside the map canvas
// so it stays readable near the edges.
func drawRulerLabel(pt *ui.Painter, bounds ui.Rect, cx, cy float32, label string, color ui.Color) {
	box, fontSize := rulerLabelBox(bounds, cx, cy, label)
	if box.W <= 0 {
		return
	}
	pt.Fill(box, ui.Hex(colorBGDeep).Alpha(0.94), 5)
	pt.Stroke(box, color, 5, 1.2)
	pt.Text(box.X+7, box.Y+(box.H-fontSize)/2, label, fontSize, ui.Hex(colorText))
}

// rulerLabelBox measures the ruler label's pill above the midpoint (cx, cy),
// and the font size it fits at. The combat-time label is much longer than the
// WebView's was, so a narrow map canvas shrinks the font until the pill fits
// and then clamps the pill inside the canvas.
func rulerLabelBox(bounds ui.Rect, cx, cy float32, label string) (ui.Rect, float32) {
	if len([]rune(label)) == 0 {
		return ui.Rect{}, 0
	}
	const boxHeight, minFontSize = float32(20), float32(8)
	fontSize := float32(11)
	width := func() float32 { return labelWidth(label, fontSize) + 14 }
	for fontSize > minFontSize && width() > bounds.W-8 {
		fontSize--
	}
	w := width()
	box := ui.Rect{X: cx - w/2, Y: cy - boxHeight - 6, W: w, H: boxHeight}
	if maxX := bounds.X + bounds.W - box.W - 4; maxX >= bounds.X+4 {
		box.X = float32(clampFloat(float64(box.X), float64(bounds.X)+4, float64(maxX)))
	} else {
		box.X = bounds.X + 4
	}
	if maxY := bounds.Y + bounds.H - box.H - 4; maxY >= bounds.Y+4 {
		box.Y = float32(clampFloat(float64(box.Y), float64(bounds.Y)+4, float64(maxY)))
	} else {
		box.Y = bounds.Y + 4
	}
	return box, fontSize
}
