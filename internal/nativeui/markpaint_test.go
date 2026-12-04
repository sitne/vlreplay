package nativeui

// Tests for the unified mark painter (markpaint.go): the fixed dash patterns
// really leave gaps, the four caps paint at the ends the style names, and a v1
// mark — a pen or an arrow whose Style is nil — still draws the shape it always
// had. The painter's output is measured on a rendered frame, not on its
// arguments, so a change to the dash or cap geometry has to show up in pixels.

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
)

// markTestColor is the colour the painter tests draw in.
var markTestColor = parseColor("#facc15", ui.Hex(colorGold))

// markTestLine is a horizontal line across the test frame, at y=120 from x=40
// to x=200; the caps tests aim their marks' ends at (markTestTipX, markTestLineY).
const (
	markTestLineY = 120
	markTestTipX  = 200
)

func markTestLine() [][2]float32 {
	return [][2]float32{{40, markTestLineY}, {markTestTipX, markTestLineY}}
}

// renderMark renders one mark at the pen's default width into a 300×240 frame,
// on the dark background renderPaint fills.
func renderMark(t *testing.T, pts [][2]float32, style session.AnnotationStyle) *image.RGBA {
	t.Helper()
	return renderPaint(t, 300, 240, func(pt *ui.Painter, _ ui.Rect) {
		paintMarkDIPs(pt, pts, markTestColor, markPenWidth, style, ui.Color{})
	})
}

// markStyle is a style with the given dash and end cap, and no start cap.
func markStyle(dash, endCap string) session.AnnotationStyle {
	return session.AnnotationStyle{Dash: dash, StartCap: session.CapNone, EndCap: endCap}
}

// paintedIn counts the pixels of r that differ from the frame's background (the
// solid colour renderPaint fills, which is the frame's top-left pixel).
func paintedIn(img *image.RGBA, r image.Rectangle) int {
	b := img.Bounds()
	bg := img.RGBAAt(b.Min.X, b.Min.Y)
	r = r.Intersect(b)
	count := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if img.RGBAAt(x, y) != bg {
				count++
			}
		}
	}
	return count
}

// paintedRows is how many pixels tall the mark is in the column at x, between
// y0 and y1.
func paintedRows(img *image.RGBA, x, y0, y1 int) int {
	return paintedIn(img, image.Rect(x, y0, x+1, y1))
}

// gapRuns counts the runs of unpainted columns between painted ones, across the
// row band [y0, y1) and the columns [x0, x1) — the holes a dash pattern leaves.
func gapRuns(img *image.RGBA, x0, x1, y0, y1 int) int {
	painted := func(x int) bool { return paintedIn(img, image.Rect(x, y0, x+1, y1)) > 0 }
	runs, inGap, seen := 0, false, false
	for x := x0; x < x1; x++ {
		switch {
		case painted(x):
			seen = true
			inGap = false
		case seen && !inGap:
			runs++
			inGap = true
		}
	}
	return runs
}

// TestMarkDashPatternLeavesGaps draws one line solid, dashed and dotted, and
// checks the dash patterns are holes in the paint rather than a weight change:
// fewer painted pixels than the solid line, a real run of empty columns between
// dashes, and the dotted pattern's shorter pieces painting fewer still.
func TestMarkDashPatternLeavesGaps(t *testing.T) {
	solid := renderMark(t, markTestLine(), markStyle(session.DashSolid, session.CapNone))
	dashed := renderMark(t, markTestLine(), markStyle(session.DashDashed, session.CapNone))
	dotted := renderMark(t, markTestLine(), markStyle(session.DashDotted, session.CapNone))

	solidPixels := paintedPixels(solid)
	if solidPixels < 100 {
		t.Fatalf("the solid line painted %d pixels, want a visible line", solidPixels)
	}
	if dashedPixels := paintedPixels(dashed); dashedPixels >= solidPixels {
		t.Errorf("the dashed line painted %d pixels, want fewer than the solid line's %d",
			dashedPixels, solidPixels)
	} else if dottedPixels := paintedPixels(dotted); dottedPixels >= dashedPixels {
		t.Errorf("the dotted line painted %d pixels, want fewer than the dashed line's %d",
			dottedPixels, dashedPixels)
	}

	// The line runs from x=40 to x=200; scan inside its caps so the line's own
	// ends are not mistaken for gaps.
	const x0, x1, y0, y1 = 45, 196, markTestLineY - 20, markTestLineY + 20
	if gaps := gapRuns(solid, x0, x1, y0, y1); gaps != 0 {
		t.Errorf("the solid line left %d gaps in its paint", gaps)
	}
	// The 8 on / 6 off pattern over 160 DIP is about eleven dashes.
	if gaps := gapRuns(dashed, x0, x1, y0, y1); gaps < 8 {
		t.Errorf("the dashed line left %d gaps, want the 8/6 pattern's", gaps)
	}
	// Every gap is a whole stretch of empty columns, not one antialiased pixel.
	if widest := widestGap(dashed, x0, x1, y0, y1); widest < 3 {
		t.Errorf("the dashed line's widest gap is %d px, want the 6 DIP gap", widest)
	}
}

// widestGap is the longest run of unpainted columns between painted ones in the
// row band [y0, y1).
func widestGap(img *image.RGBA, x0, x1, y0, y1 int) int {
	painted := func(x int) bool { return paintedIn(img, image.Rect(x, y0, x+1, y1)) > 0 }
	widest, run, seen := 0, 0, false
	for x := x0; x < x1; x++ {
		switch {
		case painted(x):
			seen, run = true, 0
		case seen:
			run++
			if run > widest {
				widest = run
			}
		}
	}
	return widest
}

// TestMarkCapsPaintAtTheEnds checks each cap against the end of a horizontal
// line: no cap paints nothing off the line's own width and nothing past the tip;
// an arrow fills the line's extension behind the tip with its head; a dot puts a
// disc at the tip; and a bar a tick across the line.
func TestMarkCapsPaintAtTheEnds(t *testing.T) {
	// The band beside the line, from 5 DIP off its axis to 12 DIP, over the
	// last 15 DIP before the tip: only a cap paints there, and it is where the
	// arrow's barbs and the bar's ends are.
	sideBand := []image.Rectangle{
		image.Rect(markTestTipX-15, markTestLineY-12, markTestTipX+1, markTestLineY-5),
		image.Rect(markTestTipX-15, markTestLineY+5, markTestTipX+1, markTestLineY+12),
	}
	// Past the tip. The body's round cap reaches 1.3 DIP past it and the dark
	// under-stroke 2.25, so the band starts clear of both.
	pastTip := image.Rect(markTestTipX+3, markTestLineY-20, markTestTipX+25, markTestLineY+20)

	render := func(endCap string) *image.RGBA {
		return renderMark(t, markTestLine(), markStyle(session.DashSolid, endCap))
	}
	none, arrow := render(session.CapNone), render(session.CapArrow)
	dot, bar := render(session.CapDot), render(session.CapBar)

	sidePixels := func(img *image.RGBA) int {
		return paintedIn(img, sideBand[0]) + paintedIn(img, sideBand[1])
	}

	if got := sidePixels(none); got != 0 {
		t.Errorf("a line with no end cap painted %d pixels beside it", got)
	}
	if got := paintedIn(none, pastTip); got != 0 {
		t.Errorf("a line with no end cap painted %d pixels past its end", got)
	}
	if got := sidePixels(arrow); got < 10 {
		t.Errorf("the arrow cap painted %d pixels beside the line, want its head", got)
	}
	if got := paintedIn(arrow, pastTip); got != 0 {
		t.Errorf("the arrow cap painted %d pixels past its tip: the v1 head's point is the endpoint", got)
	}
	// The head is wider than the shaft: at 10 DIP behind the tip the mark is
	// the head's base, not the line's width.
	if got := paintedRows(arrow, markTestTipX-10, 100, 140); got < paintedRows(none, markTestTipX-10, 100, 140)+4 {
		t.Errorf("the mark is %d px tall 10 DIP behind the tip, want the head", got)
	}

	// The dot: a disc at the tip, in the mark's colour, taller than the line.
	dotBox := image.Rect(markTestTipX-6, markTestLineY-6, markTestTipX+7, markTestLineY+7)
	if got := countNearColor(dot, dotBox, markTestColor, 40); got < 20 {
		t.Errorf("the dot cap painted %d colour pixels at the tip, want the 3.5 DIP disc", got)
	}
	if got := countNearColor(none, dotBox, markTestColor, 40); got >= 20 {
		t.Errorf("a line with no end cap painted %d colour pixels at the tip, want a thin line", got)
	}
	if got := paintedRows(dot, markTestTipX, markTestLineY-10, markTestLineY+10); got < 6 {
		t.Errorf("the dot is %d px tall, want a disc about 7 px across", got)
	}

	// The bar: a tick across the line, its ends beyond the line's own width.
	barBand := image.Rect(markTestTipX-2, markTestLineY-5, markTestTipX+3, markTestLineY-3)
	if got := paintedIn(bar, barBand); got == 0 {
		t.Error("the bar cap does not reach across the line")
	}
	if got := paintedIn(none, barBand); got != 0 {
		t.Errorf("a line with no end cap painted %d pixels off its axis", got)
	}
	if got := paintedRows(bar, markTestTipX, markTestLineY-10, markTestLineY+10); got < 10 {
		t.Errorf("the bar is %d px tall, want a 10 DIP tick", got)
	}
}

// TestV1MarksKeepTheirLook checks a v1 mark — one whose Style is nil, as every
// drawing saved before the v2 model is — draws the shape it always had: a
// straight arrow with its head, and a freehand pen as a plain solid line. The
// painter must fill the model's defaults itself, since the drawing layer's own
// marks are built by tests, fixtures and the in-memory draft.
func TestV1MarksKeepTheirLook(t *testing.T) {
	pen := session.TacticalAnnotation{
		ID: "pen", Kind: annotationKindPen, Color: "#facc15",
		Points: [][2]float64{{0, 0}, {1, 1}},
	}
	arrow := session.TacticalAnnotation{
		ID: "arrow", Kind: annotationKindArrow, Color: "#38bdf8",
		Points: [][2]float64{{0, 0}, {1, 1}},
	}
	if got := markPaintFor(&pen); got.style != (session.AnnotationStyle{
		Dash: session.DashSolid, StartCap: session.CapNone, EndCap: session.CapNone,
	}) {
		t.Errorf("a v1 pen's style = %+v, want a solid uncapped line", got.style)
	}
	if got := markPaintFor(&pen); got.width != markPenWidth {
		t.Errorf("a v1 pen's width = %v, want the v1 pen's %v", got.width, markPenWidth)
	}
	if got := markPaintFor(&arrow); got.style.EndCap != session.CapArrow {
		t.Errorf("a v1 arrow's end cap = %q, want its arrowhead", got.style.EndCap)
	}
	if got := markPaintFor(&arrow); got.width != markArrowWidth {
		t.Errorf("a v1 arrow's width = %v, want the v1 arrow's %v", got.width, markArrowWidth)
	}

	// Rendering a v1 arrow is rendering its explicit v2 style: the nil style
	// changes nothing on screen.
	paint := markPaintFor(&arrow)
	v1 := renderMark(t, markTestLine(), paint.style)
	explicit := renderMark(t, markTestLine(), markStyle(session.DashSolid, session.CapArrow))
	if diff := frameDiff(v1, explicit); diff != 0 {
		t.Errorf("the v1 arrow and its explicit v2 style differ in %d pixels", diff)
	}

	// And it still has its head: the mark is much taller just behind the tip
	// than the shaft, which is what a v1 user sees.
	if got := paintedRows(v1, markTestTipX-10, 100, 140); got < 9 {
		t.Errorf("the v1 arrow is %d px tall behind its tip, want the arrowhead", got)
	}

	// A v1 pen through the drawing layer is a solid line, unaffected by a style
	// it does not have.
	_, p := drawingTestSession(t)
	p.annotations = []session.TacticalAnnotation{{
		ID: "pen", Kind: annotationKindPen, Color: "#facc15",
		Points: [][2]float64{{-3000, 0}, {-1500, 800}, {-1000, 0}},
	}}
	p.selected = drawHit{}
	p.eraseHover = drawHit{}
	const size = 240
	img := renderPaint(t, size, size, func(pt *ui.Painter, r ui.Rect) {
		drawTacticalLayer(p, pt, newMapViewport(r))
	})
	if got := paintedPixels(img); got < 50 {
		t.Errorf("the v1 pen painted %d pixels, want a visible stroke", got)
	}
	// The stroke is drawn in the mark's colour down its whole length: its
	// middle point is in the mark's own gold.
	vp := newMapViewport(ui.Rect{W: size, H: size})
	midX, midY := vp.worldToCanvas(p.mapAsset, p.rotation, -1500, 800)
	if got := countNearColor(img, image.Rect(int(midX)-3, int(midY)-3, int(midX)+4, int(midY)+4),
		ui.Hex("#facc15"), 40); got == 0 {
		t.Error("the v1 pen is not painted in its own colour at its middle point")
	}
}

// TestDraftStyleFollowsTheTool checks the in-progress draft is built as a v2
// mark: the arrow tool asks for an arrowhead, the pen for no cap, both solid and
// both at the renderer's default width (Width 0).
func TestDraftStyleFollowsTheTool(t *testing.T) {
	_, p := drawingTestSession(t)
	p.roundIndex = 0
	p.adoptRound(0)

	start := func(tool tacticalTool) *session.TacticalAnnotation {
		t.Helper()
		p.setTool(tool)
		if !p.beginDraw(10, 10) {
			t.Fatalf("beginDraw with the %v tool was not taken", tool)
		}
		if p.draft == nil {
			t.Fatalf("the %v tool started no draft", tool)
		}
		if p.draft.V != session.AnnotationVersion {
			t.Errorf("the %v draft's version = %d, want %d", tool, p.draft.V, session.AnnotationVersion)
		}
		if p.draft.Width != 0 {
			t.Errorf("the %v draft's width = %v, want 0 (the renderer's default)", tool, p.draft.Width)
		}
		if p.draft.Style == nil {
			t.Fatalf("the %v draft has no style", tool)
		}
		return p.draft
	}

	arrow := start(toolArrow)
	if *arrow.Style != (session.AnnotationStyle{
		Dash: session.DashSolid, StartCap: session.CapNone, EndCap: session.CapArrow,
	}) {
		t.Errorf("the arrow draft's style = %+v, want a solid line with an arrowhead", *arrow.Style)
	}
	pen := start(toolPen)
	if *pen.Style != (session.AnnotationStyle{
		Dash: session.DashSolid, StartCap: session.CapNone, EndCap: session.CapNone,
	}) {
		t.Errorf("the pen draft's style = %+v, want a solid uncapped line", *pen.Style)
	}

	// A committed drag keeps the draft's style on the annotation it saves.
	p.setTool(toolArrow)
	fromX, fromY := canvasOf(p, -2500, -2500)
	toX, toY := canvasOf(p, 2500, 2500)
	drag(p, fromX, fromY, toX, toY)
	if len(p.annotations) != 1 {
		t.Fatalf("%d annotations after an arrow drag, want 1", len(p.annotations))
	}
	saved := p.annotations[0]
	if saved.Style == nil || saved.Style.EndCap != session.CapArrow || saved.Width != 0 {
		t.Fatalf("the committed arrow = %+v, want its v2 style kept", saved)
	}
}
