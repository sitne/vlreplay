package scouting

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"sort"

	"github.com/sitne/vlreplay/internal/replay"
)

// Renderer note: this is a deliberately minimal, dependency-free renderer. It
// draws a schematic top-down plot of replay positions on a plain background.
// It does NOT draw map artwork, walls, callouts, formations, agent or weapon
// icons; nothing in this package should claim otherwise.

const (
	diagramWidth  = 640
	diagramHeight = 640
	// diagramNodeRadius is the player marker radius in pixels.
	diagramNodeRadius = 14
)

var (
	diagramBackground = color.RGBA{R: 0x11, G: 0x18, B: 0x27, A: 0xff}
	diagramGrid       = color.RGBA{R: 0x1f, G: 0x2a, B: 0x3d, A: 0xff}
	diagramAttacker   = color.RGBA{R: 0xef, G: 0x44, B: 0x44, A: 0xff}
	diagramDefender   = color.RGBA{R: 0x14, G: 0xb8, B: 0xa6, A: 0xff}
	diagramUnknown    = color.RGBA{R: 0xa3, G: 0xa3, B: 0xa3, A: 0xff}
	diagramDead       = color.RGBA{R: 0x6b, G: 0x72, B: 0x80, A: 0xff}
	diagramKnock      = color.RGBA{R: 0x0b, G: 0x0f, B: 0x17, A: 0xff}
	diagramSpike      = color.RGBA{R: 0xfa, G: 0xcc, B: 0x15, A: 0xff}
)

// DiagramPoint is one player position in VALORANT world centimetres.
type DiagramPoint struct {
	Slot      int     `json:"slot"`
	AgentName string  `json:"agentName,omitempty"`
	Team      string  `json:"team,omitempty"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	Alive     bool    `json:"alive"`
	Hp        int     `json:"hp,omitempty"`
	Weapon    string  `json:"weapon,omitempty"`
}

// DiagramSpike is the spike position drawn on the plot.
type DiagramSpike struct {
	Status string  `json:"status"`
	Site   string  `json:"site,omitempty"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
}

// DiagramResult is a rendered schematic with its metadata.
type DiagramResult struct {
	ReplayID    string         `json:"replayId"`
	RoundNumber int            `json:"roundNumber"`
	AtSec       float64        `json:"atSec"`
	TMs         int64          `json:"tMs"`
	Width       int            `json:"width"`
	Height      int            `json:"height"`
	Points      []DiagramPoint `json:"points"`
	Spike       *DiagramSpike  `json:"spike,omitempty"`
	// Note states exactly what the image contains, so a caller cannot mistake
	// it for a map render.
	Note string `json:"note"`
	// PNG is the encoded image; it is not part of the JSON metadata.
	PNG []byte `json:"-"`
}

// diagramMaxWorldCm bounds the coordinates the schematic accepts. VALORANT
// maps stay well inside a kilometre of the origin; anything beyond this is a
// corrupt pose, and letting it through used to make the grid loop (which steps
// by accumulating a float) run effectively forever.
const diagramMaxWorldCm = 1_000_000

// diagramMaxGridLines bounds the grid loops independently of the coordinates,
// so no input can make the renderer take an unbounded number of steps.
const diagramMaxGridLines = 400

// diagramCoord reports whether v is a usable world coordinate.
func diagramCoord(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= diagramMaxWorldCm
}

// RenderDiagramPNG renders a schematic PNG for the given points. It draws a
// dark background, a one-metre grid, one circle per player (red for attackers,
// teal for defenders, grey for dead/unknown), the slot number inside each
// circle and an optional spike marker.
func RenderDiagramPNG(points []DiagramPoint, spike *DiagramSpike) ([]byte, error) {
	usable := make([]DiagramPoint, 0, len(points))
	for _, p := range points {
		if !diagramCoord(p.X) || !diagramCoord(p.Y) {
			continue
		}
		usable = append(usable, p)
	}
	points = usable
	if spike != nil && (!diagramCoord(spike.X) || !diagramCoord(spike.Y)) {
		spike = nil
	}
	if len(points) == 0 && spike == nil {
		return nil, fmt.Errorf("no positions to render")
	}
	minX, maxX := math.Inf(1), math.Inf(-1)
	minY, maxY := math.Inf(1), math.Inf(-1)
	include := func(x, y float64) {
		minX = math.Min(minX, x)
		maxX = math.Max(maxX, x)
		minY = math.Min(minY, y)
		maxY = math.Max(maxY, y)
	}
	for _, p := range points {
		include(p.X, p.Y)
	}
	if spike != nil {
		include(spike.X, spike.Y)
	}
	// A tiny bounding box would make the scale meaningless; enforce a minimum
	// span and centre the content in it.
	const minSpan = 1000.0
	spanX, spanY := maxX-minX, maxY-minY
	if spanX < minSpan {
		mid := (minX + maxX) / 2
		minX, maxX = mid-minSpan/2, mid+minSpan/2
		spanX = minSpan
	}
	if spanY < minSpan {
		mid := (minY + maxY) / 2
		minY, maxY = mid-minSpan/2, mid+minSpan/2
		spanY = minSpan
	}
	// Preserve aspect ratio and leave 12% padding.
	scale := math.Min(float64(diagramWidth-2*diagramNodeRadius*2)/spanX, float64(diagramHeight-2*diagramNodeRadius*2)/spanY)
	padX := (float64(diagramWidth) - spanX*scale) / 2
	padY := (float64(diagramHeight) - spanY*scale) / 2
	toPixel := func(x, y float64) (int, int) {
		px := padX + (x-minX)*scale
		py := float64(diagramHeight) - (padY + (y-minY)*scale)
		return int(math.Round(px)), int(math.Round(py))
	}

	img := image.NewRGBA(image.Rect(0, 0, diagramWidth, diagramHeight))
	for y := 0; y < diagramHeight; y++ {
		for x := 0; x < diagramWidth; x++ {
			img.SetRGBA(x, y, diagramBackground)
		}
	}
	// One-metre grid derived from the world scale.
	gridStep := 1000.0
	if scale*gridStep < 24 {
		gridStep = 2000
	}
	if spanX/gridStep > diagramMaxGridLines {
		gridStep = spanX / diagramMaxGridLines
	}
	for i, n := 0, int(math.Floor(spanX/gridStep))+1; i < n; i++ {
		gx := math.Ceil(minX/gridStep)*gridStep + float64(i)*gridStep
		px, _ := toPixel(gx, 0)
		for y := 0; y < diagramHeight; y++ {
			img.SetRGBA(px, y, diagramGrid)
		}
	}
	if spanY/gridStep > diagramMaxGridLines {
		gridStep = spanY / diagramMaxGridLines
	}
	for i, n := 0, int(math.Floor(spanY/gridStep))+1; i < n; i++ {
		gy := math.Ceil(minY/gridStep)*gridStep + float64(i)*gridStep
		_, py := toPixel(0, gy)
		for x := 0; x < diagramWidth; x++ {
			img.SetRGBA(x, py, diagramGrid)
		}
	}

	if spike != nil {
		sx, sy := toPixel(spike.X, spike.Y)
		drawDiamond(img, sx, sy, diagramNodeRadius+2, diagramSpike)
	}
	sort.Slice(points, func(i, j int) bool { return points[i].Slot < points[j].Slot })
	for _, p := range points {
		px, py := toPixel(p.X, p.Y)
		fill := diagramUnknown
		switch {
		case !p.Alive:
			fill = diagramDead
		case p.Team == "attacker":
			fill = diagramAttacker
		case p.Team == "defender":
			fill = diagramDefender
		}
		drawDisc(img, px, py, diagramNodeRadius, fill, diagramKnock)
		drawDigit(img, px, py, p.Slot)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encode diagram PNG: %w", err)
	}
	return buf.Bytes(), nil
}

// RenderRoundDiagram renders the schematic plot for one round at atSec seconds
// after the buy phase ends and returns the PNG plus the plot metadata.
func RenderRoundDiagram(b *replay.Bundle, roundNum int, atSec float64) (*DiagramResult, error) {
	if b == nil {
		return nil, fmt.Errorf("no replay bundle")
	}
	if roundNum < 1 || roundNum > len(b.Rounds) {
		return nil, fmt.Errorf("round %d out of range (1..%d)", roundNum, len(b.Rounds))
	}
	r := &b.Rounds[roundNum-1]
	tMs := r.BuyEndMs + int64(atSec*1000)
	if tMs < r.ResetMs {
		tMs = r.ResetMs
	}
	if tMs > r.EndMs {
		tMs = r.EndMs
	}
	frame := b.FrameStateAt(tMs)
	if frame == nil {
		return nil, fmt.Errorf("no frame state at %d ms", tMs)
	}
	points := make([]DiagramPoint, 0, len(frame.Players))
	for i := range frame.Players {
		ps := &frame.Players[i]
		if !ps.Pose.Valid {
			continue
		}
		points = append(points, DiagramPoint{
			Slot:      ps.Player.Slot,
			AgentName: ps.Player.AgentName,
			Team:      ps.Team,
			X:         ps.Pose.X,
			Y:         ps.Pose.Y,
			Alive:     ps.Alive,
			Hp:        ps.Hp,
			Weapon:    ps.Weapon,
		})
	}
	if len(points) == 0 {
		return nil, fmt.Errorf("no player position data for round %d (the replay has no readable movement files)", roundNum)
	}
	var spike *DiagramSpike
	if len(frame.Spike.Pos) >= 2 {
		spike = &DiagramSpike{Status: frame.Spike.Status, X: frame.Spike.Pos[0], Y: frame.Spike.Pos[1]}
		if frame.Spike.Site != nil {
			spike.Site = *frame.Spike.Site
		}
	}
	pngBytes, err := RenderDiagramPNG(points, spike)
	if err != nil {
		return nil, err
	}
	res := &DiagramResult{
		ReplayID:    b.ReplayID,
		RoundNumber: roundNum,
		AtSec:       atSec,
		TMs:         tMs,
		Width:       diagramWidth,
		Height:      diagramHeight,
		Points:      points,
		Spike:       spike,
		Note: "Schematic top-down position plot from replay movement data. " +
			"No map artwork, walls, callouts, formations or agent/weapon icons are drawn.",
		PNG: pngBytes,
	}
	return res, nil
}

// drawDisc fills a circle with fill and a one-pixel outline.
func drawDisc(img *image.RGBA, cx, cy, r int, fill, outline color.RGBA) {
	for y := cy - r; y <= cy+r; y++ {
		for x := cx - r; x <= cx+r; x++ {
			dx, dy := x-cx, y-cy
			d2 := dx*dx + dy*dy
			switch {
			case d2 <= (r-1)*(r-1):
				img.SetRGBA(x, y, fill)
			case d2 <= r*r:
				img.SetRGBA(x, y, outline)
			}
		}
	}
}

// drawDiamond fills a diamond marker.
func drawDiamond(img *image.RGBA, cx, cy, r int, fill color.RGBA) {
	for y := -r; y <= r; y++ {
		width := r - absInt(y)
		for x := -width; x <= width; x++ {
			img.SetRGBA(cx+x, cy+y, fill)
		}
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// digitGlyphs is a 3x5 bitmap font for the player slot numbers, bit 0 = left
// column, row 0 = top.
var digitGlyphs = [10][5]uint8{
	{0b111, 0b101, 0b101, 0b101, 0b111},
	{0b010, 0b110, 0b010, 0b010, 0b111},
	{0b111, 0b001, 0b111, 0b100, 0b111},
	{0b111, 0b001, 0b111, 0b001, 0b111},
	{0b101, 0b101, 0b111, 0b001, 0b001},
	{0b111, 0b100, 0b111, 0b001, 0b111},
	{0b111, 0b100, 0b111, 0b101, 0b111},
	{0b111, 0b001, 0b010, 0b010, 0b010},
	{0b111, 0b101, 0b111, 0b101, 0b111},
	{0b111, 0b101, 0b111, 0b001, 0b111},
}

// drawDigit centres a small white slot digit inside a player marker.
func drawDigit(img *image.RGBA, cx, cy, digit int) {
	if digit < 0 || digit > 9 {
		return
	}
	const scale = 2
	glyph := digitGlyphs[digit]
	originX := cx - (3*scale)/2
	originY := cy - (5*scale)/2
	white := color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	for row := 0; row < 5; row++ {
		for col := 0; col < 3; col++ {
			if glyph[row]&(1<<uint(col)) == 0 {
				continue
			}
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					img.SetRGBA(originX+col*scale+dx, originY+row*scale+dy, white)
				}
			}
		}
	}
}
