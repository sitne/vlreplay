package scouting

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/tactical"
)

const (
	defaultBoardRenderSize = 1024
	boardMaxWorldCm        = 1_000_000.0
	boardMinAutoSpanCm     = 1000.0
)

// BoardRenderOptions configures RenderStratBoardPNG.
type BoardRenderOptions struct {
	// Size is the output width and height in pixels (square). Defaults to 1024.
	Size int

	// MapImage is an optional official minimap PNG background. When nil, the
	// renderer draws a dark War Room slate (#0b0f17) background with a subtle grid.
	MapImage image.Image

	// WorldToUV maps VALORANT world coordinates (cm) to normalized [0,1]x[0,1]
	// minimap UV coordinates. When nil, the renderer auto-fits all step geometry.
	WorldToUV func(x, y float64) (u, v float64)

	// CmToPx converts world-cm radii (e.g. DefaultSmokeRadiusCm = 450) to output
	// pixels. When <= 0, it is derived from WorldToUV or auto-fit bounds.
	CmToPx float64

	// AgentIcons maps agent identifiers or names to portrait images composited
	// inside circular clipped AGT-colored agent rings.
	AgentIcons map[string]image.Image

	// FlaggedTokenIDs marks token IDs that require human review; each flagged
	// token receives an amber dashed warning halo.
	FlaggedTokenIDs map[string]bool

	// FlipVertical mirrors the board vertically (useful for attacker/defender orientation).
	FlipVertical bool

	// Rotate90 rotates the board clockwise in 90-degree increments (0, 1, 2, 3).
	Rotate90 int
}

// RenderStratBoardPNG renders a single step of a tactical.StratBoard to a
// high-resolution PNG byte slice using only the Go standard library.
func RenderStratBoardPNG(board *tactical.StratBoard, stepIdx int, opts BoardRenderOptions) ([]byte, error) {
	if board == nil {
		return nil, fmt.Errorf("strat board is nil")
	}
	if stepIdx < 0 || stepIdx >= len(board.Steps) {
		return nil, fmt.Errorf("step index %d out of range (0..%d)", stepIdx, len(board.Steps)-1)
	}

	size := opts.Size
	if size <= 0 {
		size = defaultBoardRenderSize
	}
	rot := ((opts.Rotate90 % 4) + 4) % 4
	step := board.Steps[stepIdx]

	proj, cmToPx := buildBoardProjector(step, size, opts.WorldToUV, opts.CmToPx, opts.FlipVertical, rot)
	scaleUnit := float64(size) / 1024.0
	if scaleUnit < 0.35 {
		scaleUnit = 0.35
	}

	canvas := image.NewRGBA(image.Rect(0, 0, size, size))

	// Layer 1: Map background (official minimap or War Room dark slate + grid).
	if opts.MapImage != nil {
		drawMapBackground(canvas, opts.MapImage, opts.FlipVertical, rot)
	} else {
		drawWarRoomBackground(canvas)
	}

	// Layer 2: Translucent smoke / molly / scan circles (ShapeCircle) with colored borders.
	for _, tok := range step.Tokens {
		if !isBoardCircleToken(tok) {
			continue
		}
		if !isFiniteCoord(tok.X) || !isFiniteCoord(tok.Y) {
			continue
		}
		if !tok.RangeVisible() && tok.RadiusCm <= 0 {
			continue
		}
		cx, cy := proj(tok.X, tok.Y)
		radiusCm := tok.RadiusCm
		if radiusCm <= 0 {
			switch tok.Kind {
			case tactical.TokenSmoke:
				radiusCm = tactical.DefaultSmokeRadiusCm
			case tactical.TokenMolly:
				radiusCm = tactical.DefaultMollyRadiusCm
			default:
				radiusCm = 350.0
			}
		}
		rPx := math.Max(radiusCm*cmToPx, float64(size)*0.012)
		col := resolveBoardTokenColor(tok)

		fillAlpha := uint8(62)
		if tok.Kind == tactical.TokenSmoke {
			fillAlpha = 70
		}
		drawAACircleFill(canvas, cx, cy, rPx, withAlpha(col, fillAlpha))
		drawAACircleRing(canvas, cx, cy, rPx, 2.6*scaleUnit, withAlpha(col, 220))
		drawAACircleFill(canvas, cx, cy, 4.0*scaleUnit, withAlpha(col, 215))
		drawAACircleRing(canvas, cx, cy, 4.0*scaleUnit, 1.2*scaleUnit, color.NRGBA{R: 0x0b, G: 0x0f, B: 0x17, A: 210})
	}

	// Layer 3: 2-point walls (ShapeWall), directional cones (ShapeCone), and point abilities.
	for _, tok := range step.Tokens {
		if !isFiniteCoord(tok.X) || !isFiniteCoord(tok.Y) {
			continue
		}
		switch {
		case isBoardWallToken(tok):
			drawBoardWall(canvas, tok, proj, scaleUnit)
		case isBoardConeToken(tok):
			drawBoardCone(canvas, tok, proj, scaleUnit)
		case isBoardPointUtilityToken(tok):
			drawBoardPointUtility(canvas, tok, proj, scaleUnit)
		}
	}

	// Layer 4: Movement arrows & tactical annotations.
	for _, ann := range step.Annotations {
		drawBoardAnnotation(canvas, ann, proj, scaleUnit)
	}

	// Layer 5: Agent tokens (AGT-colored ring + team ring + clipped icon or initials).
	iconLookup := buildNormalizedIconMap(opts.AgentIcons)
	agentRadius := math.Max(11.0, float64(size)*0.021)
	for _, tok := range step.Tokens {
		if tok.Kind != tactical.TokenAgent {
			continue
		}
		if !isFiniteCoord(tok.X) || !isFiniteCoord(tok.Y) {
			continue
		}
		drawBoardAgent(canvas, tok, proj, agentRadius, scaleUnit, iconLookup)
	}

	// Layer 6: Spike diamond.
	spikeRadius := math.Max(10.0, float64(size)*0.017)
	for _, tok := range step.Tokens {
		if tok.Kind != tactical.TokenSpike {
			continue
		}
		if !isFiniteCoord(tok.X) || !isFiniteCoord(tok.Y) {
			continue
		}
		cx, cy := proj(tok.X, tok.Y)
		col := resolveBoardTokenColor(tok)
		drawAADiamond(canvas, cx, cy, spikeRadius+2.4*scaleUnit, color.NRGBA{R: 0x0b, G: 0x0f, B: 0x17, A: 235})
		drawAADiamond(canvas, cx, cy, spikeRadius, withAlpha(col, 245))
		drawAADiamond(canvas, cx, cy, spikeRadius*0.42, color.NRGBA{R: 0xfd, G: 0xe0, B: 0x47, A: 245})
	}

	// Layer 7: Warning halos for flagged tokens needing human review.
	if len(opts.FlaggedTokenIDs) > 0 {
		for _, tok := range step.Tokens {
			if !opts.FlaggedTokenIDs[tok.ID] {
				continue
			}
			if !isFiniteCoord(tok.X) || !isFiniteCoord(tok.Y) {
				continue
			}
			drawFlaggedHalo(canvas, tok, proj, cmToPx, agentRadius, spikeRadius, scaleUnit)
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, canvas); err != nil {
		return nil, fmt.Errorf("encode strat board PNG: %w", err)
	}
	return buf.Bytes(), nil
}

func isFiniteCoord(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= boardMaxWorldCm
}

func isBoardWallToken(tok tactical.BoardToken) bool {
	return tok.Shape == tactical.ShapeWall || tok.Kind == tactical.TokenWall
}

func isBoardConeToken(tok tactical.BoardToken) bool {
	return tok.Shape == tactical.ShapeCone || tok.Kind == tactical.TokenCone
}

func isBoardCircleToken(tok tactical.BoardToken) bool {
	if tok.Kind == tactical.TokenAgent || tok.Kind == tactical.TokenSpike || isBoardWallToken(tok) || isBoardConeToken(tok) {
		return false
	}
	return tok.Shape == tactical.ShapeCircle || tok.Kind == tactical.TokenSmoke || tok.Kind == tactical.TokenMolly
}

func isBoardPointUtilityToken(tok tactical.BoardToken) bool {
	if tok.Kind == tactical.TokenAgent || tok.Kind == tactical.TokenSpike || isBoardCircleToken(tok) || isBoardWallToken(tok) || isBoardConeToken(tok) {
		return false
	}
	return tok.Kind == tactical.TokenFlash || tok.Kind == tactical.TokenAbility || tok.Shape == tactical.ShapePoint
}

// buildBoardProjector returns a world-cm -> canvas-px projector and cm-to-px scale factor.
func buildBoardProjector(
	step tactical.StratStep,
	size int,
	worldToUV func(x, y float64) (u, v float64),
	explicitCmToPx float64,
	flipVertical bool,
	rot90 int,
) (func(x, y float64) (float64, float64), float64) {
	fSize := float64(size)

	if worldToUV != nil {
		proj := func(wx, wy float64) (float64, float64) {
			u, v := worldToUV(wx, wy)
			tu, tv := applyOrientationUV(u, v, flipVertical, rot90)
			return tu * fSize, tv * fSize
		}
		cmToPx := explicitCmToPx
		if cmToPx <= 0 {
			u0, v0 := worldToUV(0, 0)
			ux, vx := worldToUV(1000, 0)
			uy, vy := worldToUV(0, 1000)
			dx := math.Hypot(ux-u0, vx-v0) * fSize / 1000.0
			dy := math.Hypot(uy-u0, vy-v0) * fSize / 1000.0
			switch {
			case dx > 0 && dy > 0:
				cmToPx = (dx + dy) * 0.5
			case dx > 0:
				cmToPx = dx
			case dy > 0:
				cmToPx = dy
			default:
				cmToPx = fSize / 15000.0
			}
		}
		return proj, cmToPx
	}

	// Auto-fit bounds across all step tokens and annotations.
	minX, maxX := math.Inf(1), math.Inf(-1)
	minY, maxY := math.Inf(1), math.Inf(-1)
	hasAny := false
	include := func(x, y float64) {
		if !isFiniteCoord(x) || !isFiniteCoord(y) {
			return
		}
		hasAny = true
		if x < minX {
			minX = x
		}
		if x > maxX {
			maxX = x
		}
		if y < minY {
			minY = y
		}
		if y > maxY {
			maxY = y
		}
	}

	for _, tok := range step.Tokens {
		include(tok.X, tok.Y)
		if tok.IsTwoPoint() && isFiniteCoord(tok.EndX) && isFiniteCoord(tok.EndY) {
			include(tok.EndX, tok.EndY)
		}
		if isBoardCircleToken(tok) && tok.RadiusCm > 0 {
			include(tok.X-tok.RadiusCm, tok.Y-tok.RadiusCm)
			include(tok.X+tok.RadiusCm, tok.Y+tok.RadiusCm)
		}
	}
	for _, ann := range step.Annotations {
		for _, pt := range ann.Points {
			include(pt[0], pt[1])
		}
	}

	if !hasAny {
		minX, maxX = -5000, 5000
		minY, maxY = -5000, 5000
	}

	spanX := maxX - minX
	spanY := maxY - minY
	if spanX < boardMinAutoSpanCm {
		mid := (minX + maxX) * 0.5
		minX, maxX = mid-boardMinAutoSpanCm*0.5, mid+boardMinAutoSpanCm*0.5
		spanX = boardMinAutoSpanCm
	}
	if spanY < boardMinAutoSpanCm {
		mid := (minY + maxY) * 0.5
		minY, maxY = mid-boardMinAutoSpanCm*0.5, mid+boardMinAutoSpanCm*0.5
		spanY = boardMinAutoSpanCm
	}

	maxSpan := math.Max(spanX, spanY)
	// Leave 12% margin on each side (76% usable inner box).
	const marginFrac = 0.12
	usableFrac := 1.0 - 2.0*marginFrac
	uvPerCm := usableFrac / maxSpan
	midX := (minX + maxX) * 0.5
	midY := (minY + maxY) * 0.5

	proj := func(wx, wy float64) (float64, float64) {
		u := 0.5 + (wx-midX)*uvPerCm
		v := 0.5 - (wy-midY)*uvPerCm
		tu, tv := applyOrientationUV(u, v, flipVertical, rot90)
		return tu * fSize, tv * fSize
	}

	cmToPx := explicitCmToPx
	if cmToPx <= 0 {
		cmToPx = uvPerCm * fSize
	}
	return proj, cmToPx
}

func applyOrientationUV(u, v float64, flipVertical bool, rot90 int) (float64, float64) {
	if flipVertical {
		v = 1.0 - v
	}
	switch rot90 {
	case 1:
		return 1.0 - v, u
	case 2:
		return 1.0 - u, 1.0 - v
	case 3:
		return v, 1.0 - u
	default:
		return u, v
	}
}

func inverseOrientationUV(u, v float64, flipVertical bool, rot90 int) (float64, float64) {
	switch rot90 {
	case 1:
		u, v = v, 1.0-u
	case 2:
		u, v = 1.0-u, 1.0-v
	case 3:
		u, v = 1.0-v, u
	}
	if flipVertical {
		v = 1.0 - v
	}
	return u, v
}

func drawWarRoomBackground(dst *image.RGBA) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	bg := color.RGBA{R: 0x0b, G: 0x0f, B: 0x17, A: 0xff}
	minor := color.RGBA{R: 0x14, G: 0x1c, B: 0x2b, A: 0xff}
	major := color.RGBA{R: 0x1e, G: 0x29, B: 0x3b, A: 0xff}

	// Fill base slate.
	for y := 0; y < h; y++ {
		off := dst.PixOffset(0, y)
		for x := 0; x < w; x++ {
			dst.Pix[off+0] = bg.R
			dst.Pix[off+1] = bg.G
			dst.Pix[off+2] = bg.B
			dst.Pix[off+3] = bg.A
			off += 4
		}
	}

	// Subtle 16x16 grid with major lines every 4th division.
	const divisions = 16
	for i := 1; i < divisions; i++ {
		col := minor
		if i%4 == 0 {
			col = major
		}
		gx := int(math.Round(float64(i) * float64(w) / divisions))
		if gx >= 0 && gx < w {
			for y := 0; y < h; y++ {
				dst.SetRGBA(gx, y, col)
			}
		}
		gy := int(math.Round(float64(i) * float64(h) / divisions))
		if gy >= 0 && gy < h {
			for x := 0; x < w; x++ {
				dst.SetRGBA(x, gy, col)
			}
		}
	}
}

func drawMapBackground(dst *image.RGBA, src image.Image, flipVertical bool, rot90 int) {
	drawWarRoomBackground(dst)
	if src == nil {
		return
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return
	}
	db := dst.Bounds()
	dw, dh := db.Dx(), db.Dy()

	// Convert source once to NRGBA for fast bilinear lookup.
	nrgba := imageToNRGBA(src)

	for dy := 0; dy < dh; dy++ {
		dv := (float64(dy) + 0.5) / float64(dh)
		for dx := 0; dx < dw; dx++ {
			du := (float64(dx) + 0.5) / float64(dw)
			su, sv := inverseOrientationUV(du, dv, flipVertical, rot90)
			if su < 0 || su > 1 || sv < 0 || sv > 1 {
				continue
			}
			c := sampleBilinearNRGBA(nrgba, su*float64(sw)-0.5, sv*float64(sh)-0.5)
			if c.A == 0 {
				continue
			}
			blendPixel(dst, dx, dy, c, 1.0)
		}
	}
}

func drawBoardWall(canvas *image.RGBA, tok tactical.BoardToken, proj func(float64, float64) (float64, float64), scaleUnit float64) {
	x1, y1 := proj(tok.X, tok.Y)
	x2, y2 := x1+28*scaleUnit, y1
	if isFiniteCoord(tok.EndX) && isFiniteCoord(tok.EndY) {
		ex, ey := proj(tok.EndX, tok.EndY)
		if math.Hypot(ex-x1, ey-y1) >= 2.0 {
			x2, y2 = ex, ey
		}
	}
	col := resolveBoardTokenColor(tok)

	// Soft outer glow, thick rounded wall body, and bright core.
	drawAACapsule(canvas, x1, y1, x2, y2, 7.5*scaleUnit, withAlpha(col, 64))
	drawAACapsule(canvas, x1, y1, x2, y2, 3.8*scaleUnit, withAlpha(col, 235))
	drawAACapsule(canvas, x1, y1, x2, y2, 1.4*scaleUnit, color.NRGBA{R: 0xf8, G: 0xfa, B: 0xfc, A: 190})
	// Crisp endpoint caps.
	drawAACircleFill(canvas, x1, y1, 4.5*scaleUnit, withAlpha(col, 245))
	drawAACircleFill(canvas, x2, y2, 4.5*scaleUnit, withAlpha(col, 245))
}

func drawBoardCone(canvas *image.RGBA, tok tactical.BoardToken, proj func(float64, float64) (float64, float64), scaleUnit float64) {
	x1, y1 := proj(tok.X, tok.Y)
	x2, y2 := x1+72*scaleUnit, y1
	if isFiniteCoord(tok.EndX) && isFiniteCoord(tok.EndY) {
		ex, ey := proj(tok.EndX, tok.EndY)
		if math.Hypot(ex-x1, ey-y1) >= 4.0 {
			x2, y2 = ex, ey
		}
	}
	dx, dy := x2-x1, y2-y1
	length := math.Hypot(dx, dy)
	angle := math.Atan2(dy, dx)
	const halfAngle = 24.0 * math.Pi / 180.0

	col := resolveBoardTokenColor(tok)
	drawAAConeFill(canvas, x1, y1, length, angle, halfAngle, withAlpha(col, 68))

	// Side rays and outer arc border.
	leftX := x1 + length*math.Cos(angle-halfAngle)
	leftY := y1 + length*math.Sin(angle-halfAngle)
	rightX := x1 + length*math.Cos(angle+halfAngle)
	rightY := y1 + length*math.Sin(angle+halfAngle)
	borderCol := withAlpha(col, 215)
	drawAACapsule(canvas, x1, y1, leftX, leftY, 1.3*scaleUnit, borderCol)
	drawAACapsule(canvas, x1, y1, rightX, rightY, 1.3*scaleUnit, borderCol)
	drawAAArcStroke(canvas, x1, y1, length, angle-halfAngle, angle+halfAngle, 1.4*scaleUnit, borderCol)
	drawAACircleFill(canvas, x1, y1, 4.2*scaleUnit, withAlpha(col, 235))
}

func drawBoardPointUtility(canvas *image.RGBA, tok tactical.BoardToken, proj func(float64, float64) (float64, float64), scaleUnit float64) {
	cx, cy := proj(tok.X, tok.Y)
	col := resolveBoardTokenColor(tok)
	r := 8.5 * scaleUnit
	drawAACircleFill(canvas, cx, cy, r+3.5*scaleUnit, withAlpha(col, 55))
	drawAACircleFill(canvas, cx, cy, r, withAlpha(col, 225))
	drawAACircleRing(canvas, cx, cy, r, 1.6*scaleUnit, color.NRGBA{R: 0x0b, G: 0x0f, B: 0x17, A: 220})
	drawAACircleFill(canvas, cx, cy, r*0.35, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 220})
}

func drawBoardAnnotation(canvas *image.RGBA, ann session.TacticalAnnotation, proj func(float64, float64) (float64, float64), scaleUnit float64) {
	if len(ann.Points) < 2 {
		return
	}
	pts := make([][2]float64, 0, len(ann.Points))
	for _, p := range ann.Points {
		if !isFiniteCoord(p[0]) || !isFiniteCoord(p[1]) {
			continue
		}
		px, py := proj(p[0], p[1])
		pts = append(pts, [2]float64{px, py})
	}
	if len(pts) < 2 {
		return
	}

	col, ok := parseHexColor(ann.Color)
	if !ok {
		col = color.NRGBA{R: 0x38, G: 0xbd, B: 0xf8, A: 0xff}
	}
	col.A = 235

	width := ann.Width
	if width <= 0 {
		width = 2.6
	}
	halfW := math.Max(1.2, width*0.65*scaleUnit)

	dash := session.DashSolid
	startCap := session.CapNone
	endCap := session.CapNone
	if ann.Style != nil {
		if ann.Style.Dash != "" {
			dash = ann.Style.Dash
		}
		if ann.Style.StartCap != "" {
			startCap = ann.Style.StartCap
		}
		if ann.Style.EndCap != "" {
			endCap = ann.Style.EndCap
		}
	} else if ann.Kind == "arrow" {
		endCap = session.CapArrow
	}

	// Shorten shaft slightly at arrow cap ends so the arrowhead tip stays razor sharp.
	drawPts := make([][2]float64, len(pts))
	copy(drawPts, pts)
	arrowLen := math.Max(11.0*scaleUnit, halfW*5.5)
	arrowHalfW := arrowLen * 0.45

	if endCap == session.CapArrow {
		n := len(drawPts)
		dx := drawPts[n-1][0] - drawPts[n-2][0]
		dy := drawPts[n-1][1] - drawPts[n-2][1]
		segL := math.Hypot(dx, dy)
		if segL > arrowLen*0.7 {
			trim := arrowLen * 0.65 / segL
			drawPts[n-1][0] -= dx * trim
			drawPts[n-1][1] -= dy * trim
		}
	}
	if startCap == session.CapArrow {
		dx := drawPts[0][0] - drawPts[1][0]
		dy := drawPts[0][1] - drawPts[1][1]
		segL := math.Hypot(dx, dy)
		if segL > arrowLen*0.7 {
			trim := arrowLen * 0.65 / segL
			drawPts[0][0] -= dx * trim
			drawPts[0][1] -= dy * trim
		}
	}

	// Draw dark subtle casing behind line for legibility over bright minimap areas.
	casing := color.NRGBA{R: 0x0b, G: 0x0f, B: 0x17, A: 140}
	drawStyledPolyline(canvas, drawPts, halfW+1.2*scaleUnit, dash, scaleUnit, casing)
	drawStyledPolyline(canvas, drawPts, halfW, dash, scaleUnit, col)

	// Draw start and end caps.
	if startCap != session.CapNone {
		drawLineCap(canvas, pts[1], pts[0], startCap, halfW, arrowLen, arrowHalfW, col)
	}
	if endCap != session.CapNone {
		n := len(pts)
		drawLineCap(canvas, pts[n-2], pts[n-1], endCap, halfW, arrowLen, arrowHalfW, col)
	}
}

func drawStyledPolyline(canvas *image.RGBA, pts [][2]float64, halfW float64, dash string, scaleUnit float64, col color.NRGBA) {
	if dash == session.DashSolid || dash == "" {
		for i := 0; i < len(pts)-1; i++ {
			drawAACapsule(canvas, pts[i][0], pts[i][1], pts[i+1][0], pts[i+1][1], halfW, col)
		}
		return
	}

	dashLen := 12.0 * scaleUnit
	gapLen := 8.0 * scaleUnit
	if dash == session.DashDotted {
		dashLen = 2.0 * scaleUnit
		gapLen = 7.5 * scaleUnit
	}
	period := dashLen + gapLen
	acc := 0.0

	for i := 0; i < len(pts)-1; i++ {
		x1, y1 := pts[i][0], pts[i][1]
		x2, y2 := pts[i+1][0], pts[i+1][1]
		segLen := math.Hypot(x2-x1, y2-y1)
		if segLen < 1e-6 {
			continue
		}
		ux, uy := (x2-x1)/segLen, (y2-y1)/segLen
		pos := 0.0
		for pos < segLen {
			phase := math.Mod(acc, period)
			if phase < dashLen {
				rem := math.Min(dashLen-phase, segLen-pos)
				sx, sy := x1+ux*pos, y1+uy*pos
				ex, ey := x1+ux*(pos+rem), y1+uy*(pos+rem)
				drawAACapsule(canvas, sx, sy, ex, ey, halfW, col)
				pos += rem
				acc += rem
			} else {
				rem := math.Min(period-phase, segLen-pos)
				pos += rem
				acc += rem
			}
		}
	}
}

func drawLineCap(canvas *image.RGBA, prev, tip [2]float64, capKind string, halfW, arrowLen, arrowHalfW float64, col color.NRGBA) {
	dx, dy := tip[0]-prev[0], tip[1]-prev[1]
	segL := math.Hypot(dx, dy)
	if segL < 1e-6 {
		return
	}
	ux, uy := dx/segL, dy/segL
	px, py := -uy, ux

	switch capKind {
	case session.CapArrow:
		baseX := tip[0] - ux*arrowLen
		baseY := tip[1] - uy*arrowLen
		p1x, p1y := baseX+px*arrowHalfW, baseY+py*arrowHalfW
		p2x, p2y := baseX-px*arrowHalfW, baseY-py*arrowHalfW
		drawAATriangle(canvas, tip[0], tip[1], p1x, p1y, p2x, p2y, col)
	case session.CapDot:
		drawAACircleFill(canvas, tip[0], tip[1], halfW*2.2, col)
	case session.CapBar:
		barHalf := halfW * 3.0
		drawAACapsule(canvas, tip[0]-px*barHalf, tip[1]-py*barHalf, tip[0]+px*barHalf, tip[1]+py*barHalf, halfW*0.95, col)
	}
}

func drawBoardAgent(
	canvas *image.RGBA,
	tok tactical.BoardToken,
	proj func(float64, float64) (float64, float64),
	radius float64,
	scaleUnit float64,
	iconLookup map[string]image.Image,
) {
	cx, cy := proj(tok.X, tok.Y)

	// Team outer ring color.
	teamCol := color.NRGBA{R: 0x94, G: 0xa3, B: 0xb8, A: 0xff}
	switch strings.ToLower(strings.TrimSpace(tok.Team)) {
	case "attacker", "attack":
		teamCol = color.NRGBA{R: 0xef, G: 0x44, B: 0x44, A: 0xff}
	case "defender", "defense":
		teamCol = color.NRGBA{R: 0x14, G: 0xb8, B: 0xa6, A: 0xff}
	}

	// AGT per-agent color.
	agentColorHex := ""
	if tok.AgentID != "" {
		agentColorHex = tactical.AgentColor(tok.AgentID)
	}
	if tok.Label != "" && (agentColorHex == "" || tok.AgentID == "") {
		agentColorHex = tactical.AgentColor(tok.Label)
	}
	agtCol, ok := parseHexColor(agentColorHex)
	if !ok {
		agtCol = resolveBoardTokenColor(tok)
	}
	if tok.Color != "" {
		if explicit, ok := parseHexColor(tok.Color); ok {
			agtCol = explicit
		}
	}

	darkSlate := color.NRGBA{R: 0x0b, G: 0x0f, B: 0x17, A: 0xff}
	innerBg := color.NRGBA{R: 0x11, G: 0x18, B: 0x27, A: 0xff}

	// 1. Subtle drop shadow + dark knockout ring.
	drawAACircleFill(canvas, cx, cy+1.5*scaleUnit, radius+4.5*scaleUnit, color.NRGBA{R: 0, G: 0, B: 0, A: 95})
	drawAACircleFill(canvas, cx, cy, radius+3.4*scaleUnit, darkSlate)

	// 2. Outer team ring.
	drawAACircleRing(canvas, cx, cy, radius+1.8*scaleUnit, 2.6*scaleUnit, teamCol)

	// 3. Inner fill + clipped agent icon or crisp initials.
	innerR := math.Max(6.0, radius-3.0*scaleUnit)
	drawAACircleFill(canvas, cx, cy, innerR, innerBg)

	if icon := findAgentIcon(tok, iconLookup); icon != nil {
		drawClippedImageCircle(canvas, icon, cx, cy, innerR)
	} else {
		initials := agentInitials(tok)
		drawBitmapTextCentered(canvas, cx, cy, initials, math.Max(1.0, math.Round(1.8*scaleUnit)), color.NRGBA{R: 0xf8, G: 0xfa, B: 0xfc, A: 0xff})
	}

	// 4. Crisp AGT-colored inner accent ring.
	drawAACircleRing(canvas, cx, cy, innerR+1.2*scaleUnit, 2.8*scaleUnit, agtCol)
}

func drawFlaggedHalo(
	canvas *image.RGBA,
	tok tactical.BoardToken,
	proj func(float64, float64) (float64, float64),
	cmToPx float64,
	agentRadius float64,
	spikeRadius float64,
	scaleUnit float64,
) {
	cx, cy := proj(tok.X, tok.Y)
	if tok.IsTwoPoint() && isFiniteCoord(tok.EndX) && isFiniteCoord(tok.EndY) {
		ex, ey := proj(tok.EndX, tok.EndY)
		cx = (cx + ex) * 0.5
		cy = (cy + ey) * 0.5
	}

	var haloR float64
	switch {
	case tok.Kind == tactical.TokenAgent:
		haloR = agentRadius + 9.5*scaleUnit
	case tok.Kind == tactical.TokenSpike:
		haloR = spikeRadius + 9.0*scaleUnit
	case isBoardCircleToken(tok):
		rCm := tok.RadiusCm
		if rCm <= 0 {
			rCm = tactical.DefaultSmokeRadiusCm
		}
		haloR = math.Max(rCm*cmToPx, float64(canvas.Bounds().Dx())*0.012) + 7.0*scaleUnit
	default:
		haloR = 19.0 * scaleUnit
	}

	amberGlow := color.NRGBA{R: 0xf5, G: 0x9e, B: 0x0b, A: 72}
	amberBright := color.NRGBA{R: 0xfb, G: 0xbf, B: 0x24, A: 245}

	drawAACircleRing(canvas, cx, cy, haloR, 6.5*scaleUnit, amberGlow)
	drawAADashedRing(canvas, cx, cy, haloR, 2.8*scaleUnit, 14, 0.58, amberBright)
}

func resolveBoardTokenColor(tok tactical.BoardToken) color.NRGBA {
	if tok.Color != "" {
		if c, ok := parseHexColor(tok.Color); ok {
			return c
		}
	}
	if tok.AgentID != "" {
		if c, ok := parseHexColor(tactical.AgentColor(tok.AgentID)); ok {
			return c
		}
	}
	if tok.Kind == tactical.TokenAgent && tok.Label != "" {
		if c, ok := parseHexColor(tactical.AgentColor(tok.Label)); ok {
			return c
		}
	}
	if c, ok := parseHexColor(tactical.DefaultTokenColor(tok.Kind, tok.Team)); ok {
		return c
	}
	return color.NRGBA{R: 0x94, G: 0xa3, B: 0xb8, A: 0xff}
}

func parseHexColor(s string) (color.NRGBA, bool) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "#"))
	switch len(s) {
	case 3:
		r, err1 := strconv.ParseUint(s[0:1]+s[0:1], 16, 8)
		g, err2 := strconv.ParseUint(s[1:2]+s[1:2], 16, 8)
		b, err3 := strconv.ParseUint(s[2:3]+s[2:3], 16, 8)
		if err1 != nil || err2 != nil || err3 != nil {
			return color.NRGBA{}, false
		}
		return color.NRGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: 0xff}, true
	case 6:
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return color.NRGBA{}, false
		}
		return color.NRGBA{
			R: uint8((v >> 16) & 0xff),
			G: uint8((v >> 8) & 0xff),
			B: uint8(v & 0xff),
			A: 0xff,
		}, true
	case 8:
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return color.NRGBA{}, false
		}
		return color.NRGBA{
			R: uint8((v >> 24) & 0xff),
			G: uint8((v >> 16) & 0xff),
			B: uint8((v >> 8) & 0xff),
			A: uint8(v & 0xff),
		}, true
	default:
		return color.NRGBA{}, false
	}
}

func withAlpha(c color.NRGBA, a uint8) color.NRGBA {
	c.A = a
	return c
}

func normalizeKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func buildNormalizedIconMap(icons map[string]image.Image) map[string]image.Image {
	if len(icons) == 0 {
		return nil
	}
	out := make(map[string]image.Image, len(icons)*2)
	for k, img := range icons {
		if img == nil {
			continue
		}
		out[k] = img
		if nk := normalizeKey(k); nk != "" {
			if _, exists := out[nk]; !exists {
				out[nk] = img
			}
		}
	}
	return out
}

func findAgentIcon(tok tactical.BoardToken, lookup map[string]image.Image) image.Image {
	if len(lookup) == 0 {
		return nil
	}
	for _, key := range []string{tok.AgentID, normalizeKey(tok.AgentID), tok.Label, normalizeKey(tok.Label)} {
		if key == "" {
			continue
		}
		if img, ok := lookup[key]; ok && img != nil {
			return img
		}
	}
	return nil
}

func agentInitials(tok tactical.BoardToken) string {
	src := strings.TrimSpace(tok.Label)
	if src == "" {
		src = strings.TrimSpace(tok.AgentID)
	}
	if src == "" {
		return "AG"
	}
	var letters []rune
	for _, r := range strings.ToUpper(src) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			letters = append(letters, r)
			if len(letters) == 2 {
				break
			}
		}
	}
	if len(letters) == 0 {
		return "?"
	}
	return string(letters)
}

// --- Pure Go Anti-Aliased Rasterization Primitives ---

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func blendPixel(dst *image.RGBA, x, y int, c color.NRGBA, cov float64) {
	if cov <= 0 || c.A == 0 {
		return
	}
	b := dst.Bounds()
	if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
		return
	}
	sa := (float64(c.A) / 255.0) * clamp01(cov)
	if sa <= 0 {
		return
	}
	off := dst.PixOffset(x, y)
	if sa >= 0.999 {
		dst.Pix[off+0] = c.R
		dst.Pix[off+1] = c.G
		dst.Pix[off+2] = c.B
		dst.Pix[off+3] = 0xff
		return
	}
	inv := 1.0 - sa
	dst.Pix[off+0] = uint8(math.Round(float64(c.R)*sa + float64(dst.Pix[off+0])*inv))
	dst.Pix[off+1] = uint8(math.Round(float64(c.G)*sa + float64(dst.Pix[off+1])*inv))
	dst.Pix[off+2] = uint8(math.Round(float64(c.B)*sa + float64(dst.Pix[off+2])*inv))
	dst.Pix[off+3] = 0xff
}

func drawAACircleFill(dst *image.RGBA, cx, cy, r float64, c color.NRGBA) {
	if r <= 0 {
		return
	}
	b := dst.Bounds()
	x0 := maxInt(b.Min.X, int(math.Floor(cx-r-1.5)))
	x1 := minInt(b.Max.X-1, int(math.Ceil(cx+r+1.5)))
	y0 := maxInt(b.Min.Y, int(math.Floor(cy-r-1.5)))
	y1 := minInt(b.Max.Y-1, int(math.Ceil(cy+r+1.5)))

	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Hypot(dx, dy)
			cov := clamp01(r + 0.5 - d)
			if cov > 0 {
				blendPixel(dst, x, y, c, cov)
			}
		}
	}
}

func drawAACircleRing(dst *image.RGBA, cx, cy, r, thickness float64, c color.NRGBA) {
	if r <= 0 || thickness <= 0 {
		return
	}
	halfT := thickness * 0.5
	outer := r + halfT
	b := dst.Bounds()
	x0 := maxInt(b.Min.X, int(math.Floor(cx-outer-1.5)))
	x1 := minInt(b.Max.X-1, int(math.Ceil(cx+outer+1.5)))
	y0 := maxInt(b.Min.Y, int(math.Floor(cy-outer-1.5)))
	y1 := minInt(b.Max.Y-1, int(math.Ceil(cy+outer+1.5)))

	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Hypot(dx, dy)
			dist := math.Abs(d - r)
			cov := clamp01(halfT + 0.5 - dist)
			if cov > 0 {
				blendPixel(dst, x, y, c, cov)
			}
		}
	}
}

func drawAADashedRing(dst *image.RGBA, cx, cy, r, thickness float64, dashes int, duty float64, c color.NRGBA) {
	if r <= 0 || thickness <= 0 || dashes <= 0 {
		return
	}
	halfT := thickness * 0.5
	outer := r + halfT
	b := dst.Bounds()
	x0 := maxInt(b.Min.X, int(math.Floor(cx-outer-1.5)))
	x1 := minInt(b.Max.X-1, int(math.Ceil(cx+outer+1.5)))
	y0 := maxInt(b.Min.Y, int(math.Floor(cy-outer-1.5)))
	y1 := minInt(b.Max.Y-1, int(math.Ceil(cy+outer+1.5)))

	segAngle := (2.0 * math.Pi) / float64(dashes)
	dashAngle := segAngle * duty
	// Angular feather width corresponding to ~1px along the circumference.
	angFeather := 1.0 / math.Max(r, 1.0)

	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Hypot(dx, dy)
			radialCov := clamp01(halfT + 0.5 - math.Abs(d-r))
			if radialCov <= 0 {
				continue
			}
			ang := math.Atan2(dy, dx)
			if ang < 0 {
				ang += 2.0 * math.Pi
			}
			phase := math.Mod(ang, segAngle)
			angCov := 0.0
			if phase < dashAngle {
				// Smooth edges at start and end of each dash.
				cStart := clamp01(phase / angFeather)
				cEnd := clamp01((dashAngle - phase) / angFeather)
				angCov = math.Min(cStart, cEnd)
			}
			if angCov > 0 {
				blendPixel(dst, x, y, c, radialCov*angCov)
			}
		}
	}
}

func drawAACapsule(dst *image.RGBA, x1, y1, x2, y2, halfW float64, c color.NRGBA) {
	if halfW <= 0 {
		return
	}
	b := dst.Bounds()
	pad := halfW + 1.5
	x0 := maxInt(b.Min.X, int(math.Floor(math.Min(x1, x2)-pad)))
	xm := minInt(b.Max.X-1, int(math.Ceil(math.Max(x1, x2)+pad)))
	y0 := maxInt(b.Min.Y, int(math.Floor(math.Min(y1, y2)-pad)))
	ym := minInt(b.Max.Y-1, int(math.Ceil(math.Max(y1, y2)+pad)))

	vx, vy := x2-x1, y2-y1
	lenSq := vx*vx + vy*vy

	for y := y0; y <= ym; y++ {
		py := float64(y) + 0.5
		for x := x0; x <= xm; x++ {
			px := float64(x) + 0.5
			var dist float64
			if lenSq < 1e-9 {
				dist = math.Hypot(px-x1, py-y1)
			} else {
				t := ((px-x1)*vx + (py-y1)*vy) / lenSq
				if t < 0 {
					t = 0
				} else if t > 1 {
					t = 1
				}
				projX := x1 + t*vx
				projY := y1 + t*vy
				dist = math.Hypot(px-projX, py-projY)
			}
			cov := clamp01(halfW + 0.5 - dist)
			if cov > 0 {
				blendPixel(dst, x, y, c, cov)
			}
		}
	}
}

func drawAAConeFill(dst *image.RGBA, cx, cy, length, centerAngle, halfAngle float64, c color.NRGBA) {
	if length <= 0 || halfAngle <= 0 {
		return
	}
	b := dst.Bounds()
	x0 := maxInt(b.Min.X, int(math.Floor(cx-length-1.5)))
	x1 := minInt(b.Max.X-1, int(math.Ceil(cx+length+1.5)))
	y0 := maxInt(b.Min.Y, int(math.Floor(cy-length-1.5)))
	y1 := minInt(b.Max.Y-1, int(math.Ceil(cy+length+1.5)))

	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Hypot(dx, dy)
			if d > length+1.5 {
				continue
			}
			radialCov := clamp01(length + 0.5 - d)
			if radialCov <= 0 {
				continue
			}
			angDiff := math.Abs(wrapAnglePi(math.Atan2(dy, dx) - centerAngle))
			// Convert angular margin to pixel distance at radius d for crisp AA edges.
			angDistPx := (halfAngle - angDiff) * math.Max(d, 1.0)
			angCov := clamp01(angDistPx + 0.5)
			if angCov > 0 {
				blendPixel(dst, x, y, c, radialCov*angCov)
			}
		}
	}
}

func drawAAArcStroke(dst *image.RGBA, cx, cy, r, aStart, aEnd, halfW float64, c color.NRGBA) {
	if r <= 0 || halfW <= 0 {
		return
	}
	center := (aStart + aEnd) * 0.5
	halfSpan := math.Abs(aEnd-aStart) * 0.5
	outer := r + halfW
	b := dst.Bounds()
	x0 := maxInt(b.Min.X, int(math.Floor(cx-outer-1.5)))
	x1 := minInt(b.Max.X-1, int(math.Ceil(cx+outer+1.5)))
	y0 := maxInt(b.Min.Y, int(math.Floor(cy-outer-1.5)))
	y1 := minInt(b.Max.Y-1, int(math.Ceil(cy+outer+1.5)))

	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Hypot(dx, dy)
			radCov := clamp01(halfW + 0.5 - math.Abs(d-r))
			if radCov <= 0 {
				continue
			}
			angDiff := math.Abs(wrapAnglePi(math.Atan2(dy, dx) - center))
			angDistPx := (halfSpan - angDiff) * math.Max(d, 1.0)
			angCov := clamp01(angDistPx + 0.5)
			if angCov > 0 {
				blendPixel(dst, x, y, c, radCov*angCov)
			}
		}
	}
}

func drawAADiamond(dst *image.RGBA, cx, cy, r float64, c color.NRGBA) {
	if r <= 0 {
		return
	}
	b := dst.Bounds()
	x0 := maxInt(b.Min.X, int(math.Floor(cx-r-1.5)))
	x1 := minInt(b.Max.X-1, int(math.Ceil(cx+r+1.5)))
	y0 := maxInt(b.Min.Y, int(math.Floor(cy-r-1.5)))
	y1 := minInt(b.Max.Y-1, int(math.Ceil(cy+r+1.5)))
	const invSqrt2 = math.Sqrt2 / 2.0

	for y := y0; y <= y1; y++ {
		dy := math.Abs(float64(y) + 0.5 - cy)
		for x := x0; x <= x1; x++ {
			dx := math.Abs(float64(x) + 0.5 - cx)
			// Signed perpendicular distance to the 45-degree diamond edges.
			sd := (dx + dy - r) * invSqrt2
			cov := clamp01(0.5 - sd)
			if cov > 0 {
				blendPixel(dst, x, y, c, cov)
			}
		}
	}
}

func drawAATriangle(dst *image.RGBA, x1, y1, x2, y2, x3, y3 float64, c color.NRGBA) {
	// Ensure consistent winding (counter-clockwise in screen coords).
	cross := (x2-x1)*(y3-y1) - (y2-y1)*(x3-x1)
	if math.Abs(cross) < 1e-6 {
		return
	}
	if cross < 0 {
		x2, x3 = x3, x2
		y2, y3 = y3, y2
	}

	b := dst.Bounds()
	minX := maxInt(b.Min.X, int(math.Floor(math.Min(x1, math.Min(x2, x3))-1.5)))
	maxX := minInt(b.Max.X-1, int(math.Ceil(math.Max(x1, math.Max(x2, x3))+1.5)))
	minY := maxInt(b.Min.Y, int(math.Floor(math.Min(y1, math.Min(y2, y3))-1.5)))
	maxY := minInt(b.Max.Y-1, int(math.Ceil(math.Max(y1, math.Max(y2, y3))+1.5)))

	e1x, e1y := x2-x1, y2-y1
	e2x, e2y := x3-x2, y3-y2
	e3x, e3y := x1-x3, y1-y3
	l1 := math.Max(math.Hypot(e1x, e1y), 1e-6)
	l2 := math.Max(math.Hypot(e2x, e2y), 1e-6)
	l3 := math.Max(math.Hypot(e3x, e3y), 1e-6)

	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			// Positive inside for CCW winding.
			d1 := (e1x*(py-y1) - e1y*(px-x1)) / l1
			d2 := (e2x*(py-y2) - e2y*(px-x2)) / l2
			d3 := (e3x*(py-y3) - e3y*(px-x3)) / l3
			minD := math.Min(d1, math.Min(d2, d3))
			cov := clamp01(minD + 0.5)
			if cov > 0 {
				blendPixel(dst, x, y, c, cov)
			}
		}
	}
}

func drawClippedImageCircle(dst *image.RGBA, src image.Image, cx, cy, r float64) {
	if src == nil || r <= 0 {
		return
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return
	}
	nrgba := imageToNRGBA(src)

	b := dst.Bounds()
	x0 := maxInt(b.Min.X, int(math.Floor(cx-r-1.0)))
	x1 := minInt(b.Max.X-1, int(math.Ceil(cx+r+1.0)))
	y0 := maxInt(b.Min.Y, int(math.Floor(cy-r-1.0)))
	y1 := minInt(b.Max.Y-1, int(math.Ceil(cy+r+1.0)))

	diam := r * 2.0
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		sv := ((dy + r) / diam) * float64(sh)
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Hypot(dx, dy)
			cov := clamp01(r + 0.5 - d)
			if cov <= 0 {
				continue
			}
			su := ((dx + r) / diam) * float64(sw)
			c := sampleBilinearNRGBA(nrgba, su-0.5, sv-0.5)
			if c.A > 0 {
				blendPixel(dst, x, y, c, cov)
			}
		}
	}
}

func imageToNRGBA(src image.Image) *image.NRGBA {
	if n, ok := src.(*image.NRGBA); ok && n.Bounds().Min == (image.Point{}) {
		return n
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			out.Set(x, y, src.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

func sampleBilinearNRGBA(src *image.NRGBA, fx, fy float64) color.NRGBA {
	w := src.Bounds().Dx()
	h := src.Bounds().Dy()
	if w <= 0 || h <= 0 {
		return color.NRGBA{}
	}
	if fx < 0 {
		fx = 0
	} else if fx > float64(w-1) {
		fx = float64(w - 1)
	}
	if fy < 0 {
		fy = 0
	} else if fy > float64(h-1) {
		fy = float64(h - 1)
	}

	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	x1 := minInt(x0+1, w-1)
	y1 := minInt(y0+1, h-1)
	tx := fx - float64(x0)
	ty := fy - float64(y0)

	c00 := src.NRGBAAt(x0, y0)
	c10 := src.NRGBAAt(x1, y0)
	c01 := src.NRGBAAt(x0, y1)
	c11 := src.NRGBAAt(x1, y1)

	w00 := (1 - tx) * (1 - ty)
	w10 := tx * (1 - ty)
	w01 := (1 - tx) * ty
	w11 := tx * ty

	a := float64(c00.A)*w00 + float64(c10.A)*w10 + float64(c01.A)*w01 + float64(c11.A)*w11
	if a < 0.5 {
		return color.NRGBA{}
	}
	// Premultiplied interpolation avoids dark fringes around transparent edges.
	r := (float64(c00.R)*float64(c00.A)*w00 + float64(c10.R)*float64(c10.A)*w10 + float64(c01.R)*float64(c01.A)*w01 + float64(c11.R)*float64(c11.A)*w11) / a
	g := (float64(c00.G)*float64(c00.A)*w00 + float64(c10.G)*float64(c10.A)*w10 + float64(c01.G)*float64(c01.A)*w01 + float64(c11.G)*float64(c11.A)*w11) / a
	b := (float64(c00.B)*float64(c00.A)*w00 + float64(c10.B)*float64(c10.A)*w10 + float64(c01.B)*float64(c01.A)*w01 + float64(c11.B)*float64(c11.A)*w11) / a

	return color.NRGBA{
		R: clampByte(r),
		G: clampByte(g),
		B: clampByte(b),
		A: clampByte(a),
	}
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

func wrapAnglePi(a float64) float64 {
	for a > math.Pi {
		a -= 2.0 * math.Pi
	}
	for a < -math.Pi {
		a += 2.0 * math.Pi
	}
	return a
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// --- Crisp 5x7 Bitmap Font for Agent Initials ---

// font5x7 stores 7 rows per rune, MSB (bit 4) on the left, LSB (bit 0) on the right.
var font5x7 = map[rune][7]uint8{
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x12, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x06, 0x08, 0x10, 0x1F},
	'3': {0x1E, 0x01, 0x01, 0x0E, 0x01, 0x01, 0x1E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x0E, 0x10, 0x1E, 0x11, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'?': {0x0E, 0x11, 0x01, 0x06, 0x04, 0x00, 0x04},
}

func drawBitmapTextCentered(dst *image.RGBA, cx, cy float64, text string, scale float64, c color.NRGBA) {
	runes := []rune(strings.ToUpper(text))
	if len(runes) == 0 {
		return
	}
	sc := int(math.Max(1, math.Round(scale)))
	glyphW := 5 * sc
	glyphH := 7 * sc
	gap := sc
	totalW := len(runes)*glyphW + (len(runes)-1)*gap
	startX := int(math.Round(cx)) - totalW/2
	startY := int(math.Round(cy)) - glyphH/2

	for i, r := range runes {
		r = unicode.ToUpper(r)
		glyph, ok := font5x7[r]
		if !ok {
			glyph = font5x7['?']
		}
		gx := startX + i*(glyphW+gap)
		for row := 0; row < 7; row++ {
			bits := glyph[row]
			for col := 0; col < 5; col++ {
				if bits&(1<<uint(4-col)) == 0 {
					continue
				}
				for dy := 0; dy < sc; dy++ {
					for dx := 0; dx < sc; dx++ {
						blendPixel(dst, gx+col*sc+dx, startY+row*sc+dy, c, 1.0)
					}
				}
			}
		}
	}
}
