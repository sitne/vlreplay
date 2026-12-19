package nativeui

// Tests for the P2 map-fidelity rows (MAP-25, MAP-27, MAP-28, DRAW-4): the
// player HP arc around the icon ring that replaces the bar under it, the
// ruler's combat-time label and fixed semantic colours, the dynamic metric
// scale bar, and the 選択削除 toolbar button with its accessibility labels.

import (
	"image"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
)

// sameRGB reports whether c paints s, ignoring the alpha channel.
func sameRGB(c ui.Color, hex string) bool {
	want := ui.Hex(hex)
	return c.R == want.R && c.G == want.G && c.B == want.B
}

// arcPlayer builds a living player visual for the hp-arc tests.
func arcPlayer(hp, shield, overheal int) *playerVisual {
	return &playerVisual{
		present: true, slot: 0, team: teamDefender,
		alive: true, poseValid: true, hp: hp, shield: shield, overheal: overheal,
		agentName: "Jett",
	}
}

// arcSession is an open session over the synthetic map carrying one player at
// the map's centre, so drawPlayerIcons paints it in a square canvas.
func arcSession(pv *playerVisual) *replaySession {
	p := &replaySession{
		mapAsset:    testMapAsset(),
		rotation:    0,
		iconScale:   1,
		hoverSlot:   focusNone,
		focusedSlot: focusNone,
	}
	p.visual = &frameVisual{}
	p.visual.players[0] = *pv
	p.visual.order = []int{0}
	return p
}

// TestHPArcSegments checks the arc geometry: which segments exist for a hp /
// shield / overheal tuple, their start and sweep angles, their radii and the
// hp colour's red threshold.
func TestHPArcSegments(t *testing.T) {
	const r = float32(10)
	cases := []struct {
		name     string
		hp       int
		shield   int
		overheal int
		alive    bool
		want     []struct {
			radius   float32
			startDeg float32
			sweepDeg float32
			hex      string
		}
	}{
		{
			// Full health has no hp arc, exactly as the WebView skips it, and no
			// shield or overheal means no ring at all.
			name: "full health", hp: 100, alive: true, want: nil,
		},
		{
			name: "dead", hp: 20, shield: 50, alive: false, want: nil,
		},
		{
			name: "empty", hp: 0, alive: true, want: nil,
		},
		{
			name: "one hp of damage", hp: 99, alive: true,
			want: []struct {
				radius   float32
				startDeg float32
				sweepDeg float32
				hex      string
			}{{12.5, -90, 356.4, colorBarHP}},
		},
		{
			// The 30 hp threshold is inclusive and turns the arc red.
			name: "low health", hp: 30, alive: true,
			want: []struct {
				radius   float32
				startDeg float32
				sweepDeg float32
				hex      string
			}{{12.5, -90, 108, colorHPLow}},
		},
		{
			name: "above the low threshold", hp: 31, alive: true,
			want: []struct {
				radius   float32
				startDeg float32
				sweepDeg float32
				hex      string
			}{{12.5, -90, 111.6, colorBarHP}},
		},
		{
			// Half health and half a shield: hp fills half the inner ring, the
			// shield a quarter of the outer one.
			name: "health and shield", hp: 50, shield: 25, alive: true,
			want: []struct {
				radius   float32
				startDeg float32
				sweepDeg float32
				hex      string
			}{
				{12.5, -90, 180, colorBarHP},
				{17, -90, 90, colorBarShield},
			},
		},
		{
			// Shield and overheal share the outer ring and follow each other.
			name: "shield and overheal", hp: 100, shield: 50, overheal: 25, alive: true,
			want: []struct {
				radius   float32
				startDeg float32
				sweepDeg float32
				hex      string
			}{
				{17, -90, 180, colorBarShield},
				{17, 90, 90, colorBarOverheal},
			},
		},
		{
			name: "overheal only", hp: 100, overheal: 50, alive: true,
			want: []struct {
				radius   float32
				startDeg float32
				sweepDeg float32
				hex      string
			}{{17, -90, 180, colorBarOverheal}},
		},
		{
			// Values outside the game's ranges clamp instead of overdrawing.
			name: "clamped extremes", hp: 150, shield: 90, overheal: -10, alive: true,
			want: []struct {
				radius   float32
				startDeg float32
				sweepDeg float32
				hex      string
			}{{17, -90, 180, colorBarShield}},
		},
	}
	for _, tc := range cases {
		pv := arcPlayer(tc.hp, tc.shield, tc.overheal)
		pv.alive = tc.alive
		got := hpArcSegments(r, pv)
		if len(got) != len(tc.want) {
			t.Errorf("%s: %d arcs, want %d: %+v", tc.name, len(got), len(tc.want), got)
			continue
		}
		for i, want := range tc.want {
			arc := got[i]
			if !closeEnough(arc.radius, want.radius) {
				t.Errorf("%s: arc %d radius = %v, want %v", tc.name, i, arc.radius, want.radius)
			}
			if !closeEnough(arc.startDeg, want.startDeg) {
				t.Errorf("%s: arc %d start = %v, want %v", tc.name, i, arc.startDeg, want.startDeg)
			}
			if !closeEnough(arc.sweepDeg, want.sweepDeg) {
				t.Errorf("%s: arc %d sweep = %v, want %v", tc.name, i, arc.sweepDeg, want.sweepDeg)
			}
			if !sameRGB(arc.color, want.hex) {
				t.Errorf("%s: arc %d colour = %+v, want %s", tc.name, i, arc.color, want.hex)
			}
		}
	}
}

// TestHPArcScalesWithIconRadius checks the arcs sit at a fixed offset outside
// the icon ring, so the map scale, the アイコン拡大 setting and the crouch
// shrink all move them with the icon.
func TestHPArcScalesWithIconRadius(t *testing.T) {
	pv := arcPlayer(50, 25, 0)
	for _, r := range []float32{7, 12.5, 20} {
		arcs := hpArcSegments(r, pv)
		if len(arcs) != 2 {
			t.Fatalf("radius %v: %d arcs, want 2", r, len(arcs))
		}
		if !closeEnough(arcs[0].radius, r+hpArcOffset) {
			t.Errorf("radius %v: hp arc at %v, want %v", r, arcs[0].radius, r+hpArcOffset)
		}
		if !closeEnough(arcs[1].radius, r+hpArcOuterOffset) {
			t.Errorf("radius %v: shield arc at %v, want %v", r, arcs[1].radius, r+hpArcOuterOffset)
		}
	}

	// The icon radius itself scales with the map square and the icon setting.
	p := &replaySession{iconScale: 1}
	small := p.iconRadius(newMapViewport(ui.Rect{W: 300, H: 300}))
	large := p.iconRadius(newMapViewport(ui.Rect{W: 900, H: 900}))
	if large <= small {
		t.Fatalf("icon radius did not grow with the map: %v -> %v", small, large)
	}
	p.iconScale = 1.4
	scaled := p.iconRadius(newMapViewport(ui.Rect{W: 300, H: 300}))
	if got := float64(scaled / small); math.Abs(got-1.4) > 0.01 {
		t.Errorf("icon scale 1.4 drew radius %v from %v", scaled, small)
	}
}

// TestPlayerIconPaintsHpArcNotBar checks the painted icon: the ring carries the
// arc on the side its sweep covers, the low hp arc is red, the shield arc is
// blue on the outer ring, and the band under the icon where the old bar sat is
// empty.
func TestPlayerIconPaintsHpArcNotBar(t *testing.T) {
	const size = 300
	paintIcon := func(p *replaySession) *image.RGBA {
		return renderPaint(t, size, size, func(pt *ui.Painter, r ui.Rect) {
			drawPlayerIcons(p, pt, newMapViewport(r))
		})
	}
	cx, cy := float32(size/2), float32(size/2)
	r := (&replaySession{iconScale: 1}).iconRadius(newMapViewport(ui.Rect{W: size, H: size}))
	if !closeEnough(r, 7) {
		t.Fatalf("test icon radius = %v, want 7", r)
	}

	// Half health: the arc covers the ring's right half (top to bottom
	// clockwise) in white, and the left half carries no white.
	half := paintIcon(arcSession(arcPlayer(50, 0, 0)))
	if got := countNearColor(half, imgAround(cx+r+hpArcOffset, cy, 3),
		ui.Hex(colorBarHP), 16); got == 0 {
		t.Errorf("no white hp arc on the ring's right side at radius %v", r+hpArcOffset)
	}
	if got := countNearColor(half, imgAround(cx-(r+hpArcOffset), cy, 3),
		ui.Hex(colorBarHP), 16); got != 0 {
		t.Errorf("the hp arc painted %d white pixels on the ring's left side", got)
	}
	// Where the bar used to sit, under the icon, nothing is painted now (the
	// hp arc's bottom end stops at the ring, 2.5 DIP off it).
	underIcon := image.Rect(int(cx)-20, int(cy+r)+9, int(cx)+20, int(cy+r)+15)
	if got := paintedPixelsIn(half, underIcon); got != 0 {
		t.Errorf("the icon painted %d pixels where the old hp bar was", got)
	}

	// Low health turns the arc red.
	low := paintIcon(arcSession(arcPlayer(25, 0, 0)))
	if got := countNearColor(low, imgAround(cx+r+hpArcOffset, cy, 4),
		ui.Hex(colorHPLow), 12); got == 0 {
		t.Error("the 25 hp arc is not red")
	}

	// Full health with a full shield: no white hp arc at all, and the shield
	// arc in the HUD's blue on the outer ring.
	full := paintIcon(arcSession(arcPlayer(100, 50, 0)))
	if got := countNearColor(full, imgAround(cx+r+hpArcOffset, cy, 3),
		ui.Hex(colorBarHP), 16); got != 0 {
		t.Errorf("a full-health player painted %d hp arc pixels", got)
	}
	if got := countNearColor(full, imgAround(cx+r+hpArcOuterOffset, cy, 3),
		ui.Hex(colorBarShield), 16); got == 0 {
		t.Error("the full shield painted no blue arc on the outer ring")
	}
}

// TestRulerStyleFixedColours checks the ruler overlay's semantic palette: cyan
// while idle, gold while the pan tool has it selected and red under the eraser,
// independent of the current draw colour.
func TestRulerStyleFixedColours(t *testing.T) {
	normal := rulerStyleFor(false, false)
	if !sameRGB(normal.line, colorSelection) || !sameRGB(normal.dot, colorSelection) {
		t.Errorf("idle ruler colours = %+v/%+v, want %s", normal.line, normal.dot, colorSelection)
	}
	if !closeEnough(normal.dotRadius, 4) || normal.haloWidth <= 0 {
		t.Errorf("idle ruler dot radius = %v, want 4", normal.dotRadius)
	}
	if got := normal.halo.A; got != 0 {
		t.Errorf("the idle ruler has a halo with alpha %d, want none", got)
	}

	selected := rulerStyleFor(false, true)
	if !sameRGB(selected.line, colorGold) || !sameRGB(selected.labelBorder, colorGold) {
		t.Errorf("selected ruler colours = %+v, want %s", selected.line, colorGold)
	}
	if !closeEnough(selected.dotRadius, 5) {
		t.Errorf("selected ruler dot radius = %v, want 5", selected.dotRadius)
	}
	if got, want := float64(selected.halo.A), 0.55*255; math.Abs(got-want) > 1 {
		t.Errorf("selected ruler halo alpha = %v, want %v", got, want)
	}

	erased := rulerStyleFor(true, false)
	if !sameRGB(erased.line, colorSpikePlanted) {
		t.Errorf("erase-hover ruler line = %+v, want %s", erased.line, colorSpikePlanted)
	}
	if got, want := float64(erased.line.A), 0.82*255; math.Abs(got-want) > 1 {
		t.Errorf("erase-hover ruler alpha = %v, want the WebView's 82 %%", got)
	}
	if erasedB := rulerStyleFor(true, true); !sameRGB(erasedB.line, colorSpikePlanted) {
		t.Errorf("erase hover over a selection did not win: %+v", erasedB.line)
	}
}

// TestRulerMarkPaintsFixedColours checks the drawn overlay ignores the current
// draw colour: a red draw colour leaves the idle ruler cyan, the selected ruler
// gold and the eraser-hovered ruler red.
func TestRulerMarkPaintsFixedColours(t *testing.T) {
	_, p := selectableSession(t)
	ruler := rulerMarkOf(p)
	if ruler == nil {
		t.Fatal("the session has no ruler mark")
	}
	p.drawColor = "#ff4655" // a red draw colour must not recolour the ruler
	paint := func(pt *ui.Painter, r ui.Rect) {
		drawTacticalLayer(p, pt, newMapViewport(r))
	}

	p.selected = drawHit{}
	p.eraseHover = drawHit{}
	idle := renderPaint(t, 600, 600, paint)
	if got := countNearColor(idle, idle.Bounds(), ui.Hex(colorSelection), 8); got == 0 {
		t.Error("the idle ruler is not painted in the fixed cyan")
	}
	if got := countNearColor(idle, idle.Bounds(), ui.Hex(p.drawColor), 8); got != 0 {
		t.Errorf("the current draw colour painted %d ruler pixels", got)
	}

	p.selected = drawHit{kind: drawHitAnnotation, id: ruler.ID}
	selected := renderPaint(t, 600, 600, paint)
	if got := countNearColor(selected, selected.Bounds(), ui.Hex(colorGold), 8); got == 0 {
		t.Error("the selected ruler is not painted in the semantic gold")
	}

	p.selected = drawHit{}
	p.eraseHover = drawHit{kind: drawHitAnnotation, id: ruler.ID}
	erased := renderPaint(t, 600, 600, paint)
	if got := countNearColor(erased, erased.Bounds(), ui.Hex(colorSpikePlanted), 8); got == 0 {
		t.Error("the eraser-hovered ruler is not painted in red")
	}
}

// TestRulerWithoutDistancePaintsNothing checks a click-sized ruler draws no
// overlay, so a stray click never leaves a label on the map.
func TestRulerWithoutDistancePaintsNothing(t *testing.T) {
	_, p := selectableSession(t)
	p.annotations = nil
	p.selected = drawHit{}
	p.eraseHover = drawHit{}
	addRulerMark(p, [2]float64{0, 0}, [2]float64{0, 0})
	paint := func(pt *ui.Painter, r ui.Rect) {
		drawTacticalLayer(p, pt, newMapViewport(r))
	}
	if img := renderPaint(t, 360, 360, paint); paintedPixels(img) != 0 {
		t.Errorf("a zero-length ruler painted %d pixels", paintedPixels(img))
	}
}

// TestRulerLabelBoxFitsSmallMap checks the long combat-time label shrinks and
// clamps inside a narrow map canvas instead of overflowing it.
func TestRulerLabelBoxFitsSmallMap(t *testing.T) {
	label := session.RulerLabel([2]float64{0, 0}, [2]float64{1230, 0})
	bounds := ui.Rect{X: 0, Y: 40, W: 240, H: 200}
	box, fontSize := rulerLabelBox(bounds, 120, 140, label)
	if fontSize >= 11 {
		t.Errorf("the label kept %v px font on a 240 px map, want it shrunk", fontSize)
	}
	if box.W > bounds.W-8 {
		t.Errorf("label box width %v overflows the 240 px map (%v)", box.W, bounds.W-8)
	}
	if box.X < bounds.X+4 || box.X+box.W > bounds.X+bounds.W-4+0.01 {
		t.Errorf("label box %+v leaves the map %+v", box, bounds)
	}
	if box.Y < bounds.Y+4 || box.Y+box.H > bounds.Y+bounds.H-4+0.01 {
		t.Errorf("label box %+v leaves the map %+v vertically", box, bounds)
	}

	// A normally sized map keeps the readable font.
	if _, font := rulerLabelBox(ui.Rect{X: 0, Y: 0, W: 600, H: 600}, 300, 300, label); font != 11 {
		t.Errorf("a 600 px map drew the label at %v px, want 11", font)
	}
}

// TestScaleBarLayoutCandidates checks the scale bar picks the largest metric
// step that fits the map canvas, and hides when the canvas or the zoom leaves
// no readable step.
func TestScaleBarLayoutCandidates(t *testing.T) {
	m := testMapAsset() // 8e-5 UV per world centimetre
	cases := []struct {
		name    string
		width   float32
		height  float32
		mapSize float64
		wantOK  bool
		wantM   int
		wantPx  float64
	}{
		{name: "fitted 700 map", width: 700, height: 700, mapSize: 616, wantOK: true, wantM: 20, wantPx: 98.56},
		{name: "fitted 400 map", width: 400, height: 400, mapSize: 352, wantOK: true, wantM: 30, wantPx: 84.48},
		{name: "small fitted map", width: 400, height: 400, mapSize: 100, wantOK: true, wantM: 50, wantPx: 40},
		{name: "zoom 2.5x", width: 700, height: 700, mapSize: 1540, wantOK: true, wantM: 10, wantPx: 123.2},
		{name: "too zoomed in", width: 700, height: 700, mapSize: 20000, wantOK: false},
		{name: "too zoomed out", width: 700, height: 700, mapSize: 40, wantOK: false},
		{name: "too narrow", width: 200, height: 700, mapSize: 616, wantOK: false},
		{name: "too short", width: 700, height: 100, mapSize: 616, wantOK: false},
	}
	for _, tc := range cases {
		bar, ok := scaleBarLayoutFor(tc.width, tc.height, m, tc.mapSize)
		if ok != tc.wantOK {
			t.Errorf("%s: ok = %v, want %v", tc.name, ok, tc.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if bar.meters != tc.wantM {
			t.Errorf("%s: %d m, want %d m", tc.name, bar.meters, tc.wantM)
		}
		if math.Abs(float64(bar.barPx)-tc.wantPx) > 0.01 {
			t.Errorf("%s: bar = %v px, want %v", tc.name, bar.barPx, tc.wantPx)
		}
		// The rule sits 16 px off the bottom-right corner, with the box around it.
		if !closeEnough(bar.x2, tc.width-16) || !closeEnough(bar.y, tc.height-16) {
			t.Errorf("%s: rule at (%v, %v), want (%v, %v)",
				tc.name, bar.x2, bar.y, tc.width-16, tc.height-16)
		}
		if !closeEnough(bar.x1, bar.x2-bar.barPx) {
			t.Errorf("%s: rule start %v, want %v", tc.name, bar.x1, bar.x2-bar.barPx)
		}
		if bar.box.X < 0 || bar.box.X+bar.box.W > tc.width+0.01 || bar.box.Y < 0 ||
			bar.box.Y+bar.box.H > tc.height+0.01 {
			t.Errorf("%s: box %+v leaves the canvas", tc.name, bar.box)
		}
	}
}

// TestScaleBarPaintsLabelAndRule checks the painted bar: the light rule and the
// distance label show in the bottom-right box, and the bar hides on a canvas
// too small or at a zoom where even 2 m is too long to read.
func TestScaleBarPaintsLabelAndRule(t *testing.T) {
	const size = 700
	p := &replaySession{mapAsset: testMapAsset()}
	canvas := ui.Rect{W: size, H: size}
	vp := newMapViewport(canvas)
	paint := func(pt *ui.Painter, r ui.Rect) {
		drawScaleBar(p, pt, vp, r)
	}
	img := renderPaint(t, size, size, paint)
	bar, ok := scaleBarLayoutFor(size, size, p.mapAsset, vp.size)
	if !ok {
		t.Fatal("the 700 px map has no scale bar")
	}
	// The horizontal rule runs from x1 to x2 at y.
	rule := image.Rect(int(bar.x1)+6, int(bar.y)-4, int(bar.x2)-6, int(bar.y)+3)
	if got := countNearColor(img, rule, ui.Hex(colorScaleBarLine), 20); got == 0 {
		t.Errorf("the scale bar painted no light rule in %v", rule)
	}
	// The distance label sits centred above the rule inside the box.
	labelCentre := float32((bar.x1 + bar.x2) / 2)
	label := image.Rect(int(labelCentre)-30, int(bar.y)-18, int(labelCentre)+30, int(bar.y)-2)
	if got := countNearColor(img, label, ui.Hex(colorBarHP), 12); got == 0 {
		t.Errorf("the scale bar painted no label in %v", label)
	}

	// A canvas below the WebView's 240x120 minimum paints nothing.
	if img := renderPaint(t, 200, 100, func(pt *ui.Painter, r ui.Rect) {
		drawScaleBar(p, pt, newMapViewport(r), r)
	}); paintedPixels(img) != 0 {
		t.Errorf("the scale bar painted %d pixels on a 200x100 canvas", paintedPixels(img))
	}

	// Zooming far in makes even the shortest candidate too long: the bar hides
	// instead of drawing a misleading rule.
	zoomedVP := newMapViewportZoom(canvas, 50, 0, 0)
	if img := renderPaint(t, size, size, func(pt *ui.Painter, r ui.Rect) {
		drawScaleBar(p, pt, zoomedVP, r)
	}); paintedPixels(img) != 0 {
		t.Errorf("the scale bar painted %d pixels at 50x zoom", paintedPixels(img))
	}
}

// TestTacticalToolbarAccessibility checks the toolbar and its controls are in
// the accessibility tree with descriptive names: the rail's 作戦ツールバー
// toolbar, the named tools and colours, and the delete-selected button, which
// reports itself disabled until a drawing is selected.
func TestTacticalToolbarAccessibility(t *testing.T) {
	a := newTestApp(t)
	a.sessions = session.NewStore(t.TempDir())
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()

	if _, ok := tt.AccessByRole(ui.RoleToolbar, "作戦ツールバー"); !ok {
		t.Fatalf("the tactical toolbar is not in the accessibility tree: %+v", tt.AccessAll())
	}
	for _, name := range []string{
		"移動",
		"線",
		"消しゴム",
		"描画色: 黄",
		"元に戻す",
		"やり直し",
		"選択削除",
		"全消去",
	} {
		if _, ok := tt.Access(name); !ok {
			t.Errorf("no control is labelled %q in the accessibility tree", name)
		}
	}
	// The line family's two modes appear in the shared context bar once the
	// rail's single 線 toggle is chosen; they are named controls too.
	if err := tt.Click("線"); err != nil {
		t.Fatalf("click 線: %v", err)
	}
	tt.Frame()
	if line, ok := tt.AccessByRole(ui.RoleToggleButton, "線"); !ok || !line.Checked {
		t.Errorf("線 is not a checked toggle after being chosen (found=%v)", ok)
	}
	for _, name := range []string{"直線", "フリー"} {
		if _, ok := tt.Access(name); !ok {
			t.Errorf("no context-bar control is labelled %q in the accessibility tree", name)
		}
	}
	// F-09's view reset lives under the zoom read-out it resets, in the drawing
	// rail's view block (toolrail.go); it resets zoom, pan and rotation together
	// with one description.
	if _, ok := tt.Access("ズーム・パン・回転をリセット"); !ok {
		t.Errorf("the rail has no ズーム・パン・回転をリセット control")
	}
	info, ok := tt.Access("選択削除")
	if !ok {
		t.Fatal("the delete-selected button is missing from the accessibility tree")
	}
	if !info.Disabled {
		t.Error("選択削除 is not disabled before anything is selected")
	}
}

// TestDeleteSelectedButton deletes the selected pen stroke and ruler through
// the toolbar's 選択削除 button, checks it is disabled while nothing is
// selected, and that each deletion is saved to the session.
func TestDeleteSelectedButton(t *testing.T) {
	a := newTestApp(t)
	a.sessions = session.NewStore(t.TempDir())
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	r := p.mapBounds
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	roundKey := p.roundKey()

	deleteButton := func() ui.AccessInfo {
		t.Helper()
		info, ok := tt.Access("選択削除")
		if !ok {
			t.Fatalf("the delete-selected button is missing; texts: %q", tt.Texts())
		}
		return info
	}

	// Draw a pen stroke and select it with the pan tool: the button enables.
	selectToolThroughUI(t, tt, p, toolPen)
	tt.Press(cx-60, cy-30)
	tt.Move(cx-10, cy)
	tt.Move(cx+40, cy+30)
	tt.Release(cx+40, cy+30)
	tt.Frame()
	if len(p.annotations) != 1 {
		t.Fatalf("%d annotations after the pen drag, want 1", len(p.annotations))
	}
	mid := p.annotations[0].Points[len(p.annotations[0].Points)/2]
	midX, midY := p.viewport().worldToCanvas(p.mapAsset, p.rotation, mid[0], mid[1])
	if err := tt.Click("移動"); err != nil {
		t.Fatalf("click 移動: %v", err)
	}
	tt.Frame()
	tt.ClickAt(float32(midX), float32(midY))
	tt.Frame()
	if p.selected.kind != drawHitAnnotation {
		t.Fatalf("selection after clicking the stroke = %+v, want the pen annotation", p.selected)
	}
	if deleteButton().Disabled {
		t.Fatal("選択削除 is still disabled while a stroke is selected")
	}

	// The button removes the selection and saves the empty round.
	if err := tt.Click("選択削除"); err != nil {
		t.Fatalf("click 選択削除: %v", err)
	}
	tt.Frame()
	if len(p.annotations) != 0 {
		t.Fatalf("%d annotations after 選択削除, want none", len(p.annotations))
	}
	if p.selected.valid() {
		t.Error("deleting the selected stroke kept the selection")
	}
	if deleteButton().Disabled == false {
		t.Error("選択削除 stayed enabled with nothing selected")
	}
	data, err := a.sessions.Get(item.ID)
	if err != nil {
		t.Fatalf("session Get(%q): %v", item.ID, err)
	}
	if got := len(data.Drawings[roundKey].Annotations); got != 0 {
		t.Errorf("persisted %d annotations after the delete, want 0", got)
	}

	// The same button deletes a selected ruler, which is a mark like the stroke.
	selectToolThroughUI(t, tt, p, toolRuler)
	tt.Press(cx-100, cy+40)
	tt.Move(cx, cy+70)
	tt.Move(cx+100, cy+100)
	tt.Release(cx+100, cy+100)
	tt.Frame()
	ruler := rulerMarkOf(p)
	if ruler == nil {
		t.Fatal("no ruler mark after the ruler drag")
	}
	rulerMidX, rulerMidY := p.viewport().worldToCanvas(p.mapAsset, p.rotation,
		(ruler.Points[0][0]+ruler.Points[1][0])/2, (ruler.Points[0][1]+ruler.Points[1][1])/2)
	if err := tt.Click("移動"); err != nil {
		t.Fatalf("click 移動: %v", err)
	}
	tt.Frame()
	tt.ClickAt(float32(rulerMidX), float32(rulerMidY))
	tt.Frame()
	if p.selected.kind != drawHitAnnotation || p.selected.id != ruler.ID {
		t.Fatalf("selection after clicking the ruler = %+v, want the ruler mark", p.selected)
	}
	if deleteButton().Disabled {
		t.Fatal("選択削除 is disabled while the ruler is selected")
	}
	if err := tt.Click("選択削除"); err != nil {
		t.Fatalf("click 選択削除 for the ruler: %v", err)
	}
	tt.Frame()
	if rulerMarkOf(p) != nil {
		t.Fatal("the ruler survived 選択削除")
	}
	data, err = a.sessions.Get(item.ID)
	if err != nil {
		t.Fatalf("session Get(%q) after deleting the ruler: %v", item.ID, err)
	}
	if got := len(data.Drawings[roundKey].Annotations); got != 0 {
		t.Errorf("the deleted ruler is still in the saved round: %+v", data.Drawings[roundKey])
	}
	if data.Drawings[roundKey].Ruler != nil {
		t.Error("the round was saved with the v1 ruler slot")
	}
}

// TestScaleBarAnchorsToCanvasOrigin is the regression test for the bar drifting
// inside the map when the canvas does not start at (0,0): the layout is
// measured from the origin, and the painter draws in absolute coordinates, so
// the placement has to be shifted by the rect's corner. With the player-detail
// sidebar open the map rect starts at roughly x=320, which used to pull the bar
// that far into the map.
func TestScaleBarAnchorsToCanvasOrigin(t *testing.T) {
	m := testMapAsset()
	bounds := ui.Rect{X: 320, Y: 44, W: 700, H: 700}
	measured, ok := scaleBarLayoutFor(bounds.W, bounds.H, m, 616)
	if !ok {
		t.Fatal("the 700 px map has no scale bar")
	}
	bar := scaleBarAt(measured, bounds)

	if !closeEnough(bar.x2, bounds.X+bounds.W-16) {
		t.Errorf("rule end x = %v, want %v", bar.x2, bounds.X+bounds.W-16)
	}
	if !closeEnough(bar.y, bounds.Y+bounds.H-16) {
		t.Errorf("rule y = %v, want %v", bar.y, bounds.Y+bounds.H-16)
	}
	if !closeEnough(bar.x1, bar.x2-bar.barPx) {
		t.Errorf("rule start x = %v, want %v", bar.x1, bar.x2-bar.barPx)
	}
	if bar.box.X < bounds.X || bar.box.Y < bounds.Y ||
		bar.box.X+bar.box.W > bounds.X+bounds.W+0.01 ||
		bar.box.Y+bar.box.H > bounds.Y+bounds.H+0.01 {
		t.Errorf("box %+v leaves the canvas %+v", bar.box, bounds)
	}
	if bar.box.X < bounds.X+300 {
		t.Errorf("box x = %v: the bar stayed at the canvas origin instead of the rect's corner", bar.box.X)
	}
}
