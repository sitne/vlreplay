package nativeui

// The P3 parity tests: the map backdrop wash and ring (MAP-1), the site-letter
// centroid fallback (MAP-4), middle/right/Alt pan (VIEW-3), the map cursor
// feedback (VIEW-8), the empty-map double-click reset (VIEW-9), the deleted map
// badge and zoom read-out (design audit F-02/F-08), the hidden slides tab
// (DRS-8) and the focus-shortcut double-fire regression (KEY-17).

import (
	"image"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
)

// rgbAt returns a frame pixel's 8-bit channels.
func rgbAt(img *image.RGBA, x, y int) [3]int {
	r32, g32, b32, _ := img.RGBAAt(x, y).RGBA()
	return [3]int{int(r32 >> 8), int(g32 >> 8), int(b32 >> 8)}
}

// colorNear reports whether every channel of a pixel is within tolerance of c.
func colorNear(pixel [3]int, c ui.Color, tolerance int) bool {
	return absInt(pixel[0]-int(c.R)) <= tolerance &&
		absInt(pixel[1]-int(c.G)) <= tolerance &&
		absInt(pixel[2]-int(c.B)) <= tolerance
}

// colorDistance is the sum of the channel differences between two pixels.
func colorDistance(a, b [3]int) int {
	return absInt(a[0]-b[0]) + absInt(a[1]-b[1]) + absInt(a[2]-b[2])
}

// warmPixelsNear counts the pixels around (cx, cy) that lean gold: red above
// green above blue, as the A/B/C site letters and the gold drawing palette do.
func warmPixelsNear(img *image.RGBA, cx, cy, radius int) int {
	bounds := img.Bounds()
	count := 0
	for y := cy - radius; y <= cy+radius; y++ {
		for x := cx - radius; x <= cx+radius; x++ {
			if !image.Pt(x, y).In(bounds) {
				continue
			}
			pixel := rgbAt(img, x, y)
			if pixel[0] > pixel[1]+8 && pixel[1] > pixel[2]+8 {
				count++
			}
		}
	}
	return count
}

// TestCanvasPaintsNoMapBadge checks the design audit's F-02: the canvas no
// longer paints the map/round badge in its top-left corner. The map image and the
// dock already name the map and the round, so a session that knows both must
// paint exactly what a session that knows neither does.
func TestCanvasPaintsNoMapBadge(t *testing.T) {
	named := &replaySession{mapName: "Lotus", roundNumber: 1, roundCount: 12}
	unnamed := &replaySession{}
	a := &App{}
	withNames := renderPaint(t, 800, 600, func(pt *ui.Painter, r ui.Rect) {
		a.drawMapFrame(named, pt, r)
	})
	without := renderPaint(t, 800, 600, func(pt *ui.Painter, r ui.Rect) {
		a.drawMapFrame(unnamed, pt, r)
	})
	if string(withNames.Pix) != string(without.Pix) {
		t.Error("a session with a map name and a round still paints something the unnamed one does not (the deleted HUD-12 badge)")
	}
}

// TestMapBackdropWashAndRing checks MAP-1: the canvas backdrop's centre is the
// slate wash color, its far corner fades to the app background, and the faint
// ring around the map square is painted on top of it.
func TestMapBackdropWashAndRing(t *testing.T) {
	const size = 1000
	wash := renderPaint(t, size, size, func(pt *ui.Painter, r ui.Rect) {
		drawMapBackdrop(pt, r)
	})
	centre := rgbAt(wash, size/2, size/2)
	if !colorNear(centre, ui.Hex(colorMapWash), 2) {
		t.Errorf("backdrop centre = %v, want %v", centre, ui.Hex(colorMapWash))
	}
	corner := rgbAt(wash, 2, 2)
	if !colorNear(corner, ui.Hex(colorBGDeep), 2) {
		t.Errorf("backdrop corner = %v, want the app background %v", corner, ui.Hex(colorBGDeep))
	}
	mid := rgbAt(wash, size/2+250, size/2)
	if colorDistance(mid, centre) == 0 || colorDistance(mid, corner) == 0 {
		t.Errorf("backdrop at 250 px from the centre = %v: want a blend between the wash and the background", mid)
	}

	// The ring is the faint circle 0.51 map-sizes out from the canvas centre.
	// The circle is thin and antialiased, so a small window around it is
	// compared with a point just inside it: the ring's seat is the only thing
	// there that differs much from the smooth wash.
	p := &replaySession{}
	a := &App{}
	frame := renderPaint(t, size, size, func(pt *ui.Painter, r ui.Rect) {
		a.drawMapFrame(p, pt, r)
	})
	vp := newMapViewport(ui.Rect{W: size, H: size})
	ringX := int(vp.centerX + vp.size*0.51)
	ringY := int(vp.centerY)
	reference := rgbAt(frame, ringX-8, ringY)
	ringFound := false
	for dy := -1; dy <= 1 && !ringFound; dy++ {
		for dx := -2; dx <= 2; dx++ {
			if colorDistance(rgbAt(frame, ringX+dx, ringY+dy), reference) > 10 {
				ringFound = true
				break
			}
		}
	}
	if !ringFound {
		t.Errorf("no ring pixel around (%d, %d); reference %v", ringX, ringY, reference)
	}
}

// TestMapAnimationsHonourReduceMotion checks A11Y-4: the canvas's pulse phases
// pass through when motion is allowed and hold still when the desktop asks for
// less motion.
func TestMapAnimationsHonourReduceMotion(t *testing.T) {
	phase := func(reduceMotion bool, value float64) float64 {
		t.Helper()
		got := -1.0
		tt := ui.NewTesterWith(func(c *ui.Context) {
			ui.Box(c).Fill().Draw(func(pt *ui.Painter, r ui.Rect) {
				got = motionPhase(pt, value)
			})
		}, 20, 20, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: reduceMotion}})
		tt.Frame()
		return got
	}
	if got := phase(false, 0.25); got != 0.25 {
		t.Errorf("motionPhase(0.25) with motion = %v, want 0.25", got)
	}
	if got := phase(true, 0.25); got != 0.5 {
		t.Errorf("motionPhase(0.25) with reduced motion = %v, want a held 0.5", got)
	}
	if got := phase(true, 0.9); got != 0.5 {
		t.Errorf("motionPhase(0.9) with reduced motion = %v, want a held 0.5", got)
	}
}

// TestCalloutSiteLettersFromCentroid checks MAP-4: a map with no callout named
// "Site" still gets its A/B/C letters, at the centroid of the site's callouts;
// a map with a "Site" callout draws the letter there instead, and only the A, B
// and C super-regions make letters.
func TestCalloutSiteLettersFromCentroid(t *testing.T) {
	// Two A callouts on the same U coordinate: the centroid sits between them.
	centroidSession := calloutTestSession(
		assets.MapCallout{RegionName: "Main", SuperRegionName: "A", X: 0, Y: 0},
		assets.MapCallout{RegionName: "Tree", SuperRegionName: "A", X: 2000, Y: 0},
	)
	vp := newMapViewport(ui.Rect{W: 800, H: 800})
	sites := calloutSites(centroidSession, vp)
	if len(sites) != 1 || sites[0].letter != "A" {
		t.Fatalf("calloutSites(no Site callout) = %+v, want one A", sites)
	}
	wantX, wantY := vp.worldToCanvas(centroidSession.mapAsset, 0, 1000, 0)
	if math.Abs(sites[0].x-wantX) > 0.01 || math.Abs(sites[0].y-wantY) > 0.01 {
		t.Errorf("A site = (%v, %v), want the centroid (%v, %v)", sites[0].x, sites[0].y, wantX, wantY)
	}
	// The letter is painted gold at that centroid.
	img := calloutPaint(t, centroidSession, 800, 800)
	if got := warmPixelsNear(img, int(wantX), int(wantY), 24); got == 0 {
		t.Errorf("no gold A letter pixels around the centroid (%v, %v)", wantX, wantY)
	}

	// A callout named "Site" wins over the centroid, as the WebView's sitePt
	// does.
	siteSession := calloutTestSession(
		assets.MapCallout{RegionName: "Site", SuperRegionName: "A", X: 0, Y: 0},
		assets.MapCallout{RegionName: "Main", SuperRegionName: "A", X: 2000, Y: 0},
	)
	sitePoints := calloutSites(siteSession, vp)
	if len(sitePoints) != 1 {
		t.Fatalf("calloutSites(Site callout) = %+v, want one letter", sitePoints)
	}
	siteX, siteY := vp.worldToCanvas(siteSession.mapAsset, 0, 0, 0)
	if math.Abs(sitePoints[0].x-siteX) > 0.01 || math.Abs(sitePoints[0].y-siteY) > 0.01 {
		t.Errorf("A site = (%v, %v), want the Site callout (%v, %v)", sitePoints[0].x, sitePoints[0].y, siteX, siteY)
	}

	// Only A, B and C are site letters; a D super-region makes none, and each
	// of the three buckets gets its own letter.
	mixed := calloutTestSession(
		assets.MapCallout{RegionName: "Site", SuperRegionName: "A", X: 0, Y: 0},
		assets.MapCallout{RegionName: "Site", SuperRegionName: "B", X: 3000, Y: 0},
		assets.MapCallout{RegionName: "Site", SuperRegionName: "C", X: -3000, Y: 0},
		assets.MapCallout{RegionName: "Other", SuperRegionName: "D", X: 1000, Y: 1000},
	)
	letters := calloutSites(mixed, vp)
	if len(letters) != 3 || letters[0].letter != "A" || letters[1].letter != "B" || letters[2].letter != "C" {
		t.Errorf("calloutSites(A/B/C plus D) = %+v, want A, B and C only", letters)
	}
	if got := calloutSites(calloutTestSession(), vp); len(got) != 0 {
		t.Errorf("calloutSites(no callouts) = %+v, want none", got)
	}
}

// unitMapSession is a laid-out map canvas over a synthetic map, for the input
// tests that drive mapInput without a whole replay.
func unitMapSession() *replaySession {
	p := calloutTestSession()
	p.mapBounds = ui.Rect{W: 800, H: 600}
	p.pendingFocus = focusKeep
	return p
}

// TestMapPanWithMiddleRightAndAltLeft checks VIEW-3: the middle and right mouse
// buttons and Alt+left start a pan drag with any drawing tool, the primary
// button still pans with the pan tool and draws with a drawing tool, and the
// pan drag's release does not count as a click (so it cannot focus or reset).
func TestMapPanWithMiddleRightAndAltLeft(t *testing.T) {
	with := func(kind ui.InputKind, button int, mods ui.Modifiers, x, y float32) ui.InputEvent {
		return ui.InputEvent{Kind: kind, Button: button, Mods: mods, X: x, Y: y, Clicks: 1}
	}
	for _, tc := range []struct {
		name   string
		button int
		mods   ui.Modifiers
		tool   tacticalTool
	}{
		{name: "middle button", button: 2},
		{name: "right button", button: 1},
		{name: "alt + left button", button: 0, mods: ui.Alt},
		{name: "middle button with a drawing tool", button: 2, tool: toolPen},
		{name: "alt + left with the eraser", button: 0, mods: ui.Alt, tool: toolEraser},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := unitMapSession()
			p.tool = tc.tool
			if !p.mapInput(with(ui.InputPointerDown, tc.button, tc.mods, 100, 80)) {
				t.Fatalf("the %s press was not taken", tc.name)
			}
			if !p.mapInput(with(ui.InputPointerMove, tc.button, tc.mods, 120, 90)) {
				t.Fatalf("the %s move was not taken", tc.name)
			}
			if p.panX != 20 || p.panY != 10 {
				t.Fatalf("pan after the %s drag = (%v, %v), want (20, 10)", tc.name, p.panX, p.panY)
			}
			if !p.mapInput(with(ui.InputPointerUp, tc.button, tc.mods, 120, 90)) {
				t.Fatalf("the %s release was not taken", tc.name)
			}
			if p.dragging {
				t.Errorf("the %s release left the pan drag active", tc.name)
			}
			if p.pendingFocus != focusKeep {
				t.Errorf("the %s drag's release changed the focus to %d", tc.name, p.pendingFocus)
			}
		})
	}

	// The primary button keeps its meaning with the pan tool: a drag pans, and
	// no tool draws during it.
	p := unitMapSession()
	if !p.mapInput(with(ui.InputPointerDown, 0, 0, 100, 80)) {
		t.Fatal("the primary press was not taken by the pan tool")
	}
	if !p.dragging || p.drawActive {
		t.Fatalf("the primary press with the pan tool set dragging=%v drawActive=%v", p.dragging, p.drawActive)
	}
	if !p.mapInput(with(ui.InputPointerMove, 0, 0, 135, 80)) {
		t.Fatal("the primary pan move was not taken")
	}
	if p.panX != 35 {
		t.Errorf("panX after the primary pan drag = %v, want 35", p.panX)
	}
	p.mapInput(with(ui.InputPointerUp, 0, 0, 135, 80))

	// With a drawing tool the primary button still drags a stroke.
	draw := unitMapSession()
	draw.tool = toolPen
	draw.drawColor = defaultDrawColor
	if !draw.mapInput(with(ui.InputPointerDown, 0, 0, 100, 80)) {
		t.Fatal("the primary press with the pen was not taken")
	}
	if !draw.drawActive {
		t.Fatal("the primary press with the pen did not start a drawing")
	}
	if !draw.mapInput(with(ui.InputPointerMove, 0, 0, 200, 80)) {
		t.Fatal("the primary move with the pen was not taken")
	}
	if !draw.mapInput(with(ui.InputPointerUp, 0, 0, 200, 80)) {
		t.Fatal("the primary release with the pen was not taken")
	}
	if len(draw.annotations) != 1 || draw.drawActive || draw.draft != nil {
		t.Errorf("pen drag left annotations=%d drawActive=%v draft=%v, want one committed stroke",
			len(draw.annotations), draw.drawActive, draw.draft)
	}
}

// TestMapCursorFeedback checks VIEW-8: the map's pointer shape follows the tool
// and the pan drag, both as the pure helper says and through the engine's
// cursor over a real replay.
func TestMapCursorFeedback(t *testing.T) {
	p := &replaySession{}
	for _, tc := range []struct {
		name     string
		tool     tacticalTool
		dragging bool
		want     ui.Cursor
	}{
		{"pan", toolPan, false, ui.CursorGrab},
		{"panning", toolPan, true, ui.CursorGrabbing},
		{"eraser", toolEraser, false, ui.CursorCell},
		{"pen", toolPen, false, ui.CursorCrosshair},
		{"ruler", toolRuler, false, ui.CursorCrosshair},
		{"arrow", toolArrow, false, ui.CursorCrosshair},
	} {
		p.tool, p.dragging = tc.tool, tc.dragging
		if got := mapCursor(p); got != tc.want {
			t.Errorf("mapCursor(tool=%v dragging=%v) = %v, want %v", tc.tool, tc.dragging, got, tc.want)
		}
	}

	h := newDialogHarness(t, 1100, 780)
	b := h.app.rep.mapBounds
	x, y := b.X+b.W/2, b.Y+b.H/2
	h.tt.Move(x, y)
	h.tt.Frame()
	if got := h.tt.Cursor(); got != ui.CursorGrab {
		t.Errorf("cursor over the pan tool's map = %v, want grab", got)
	}
	// Pressing starts a pan drag, and the canvas's rebuilt cursor is the
	// grabbing hand; the pointer is still down while the frame builds.
	h.tt.Press(x, y)
	h.tt.Frame()
	if got := h.tt.Cursor(); got != ui.CursorGrabbing {
		t.Errorf("cursor during a pan drag = %v, want grabbing", got)
	}
	h.tt.Release(x, y)
	h.tt.Frame()

	h.app.selectTool(h.app.rep, toolEraser)
	h.tt.Frame()
	h.tt.Move(x, y)
	h.tt.Frame()
	if got := h.tt.Cursor(); got != ui.CursorCell {
		t.Errorf("cursor over the eraser's map = %v, want cell", got)
	}
	h.app.selectTool(h.app.rep, toolPen)
	h.tt.Frame()
	h.tt.Move(x, y)
	h.tt.Frame()
	if got := h.tt.Cursor(); got != ui.CursorCrosshair {
		t.Errorf("cursor over the pen's map = %v, want crosshair", got)
	}
}

// TestMapEmptyDoubleClickResetsView checks VIEW-9: a double click on empty map
// resets the fitted view, while a double click on a player still opens their
// detail dialog, and a double click with a drawing tool does not reset it.
func TestMapEmptyDoubleClickResetsView(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	b := p.mapBounds
	// Empty map at the canvas's bottom-left corner: outside the map square, so
	// no player is under it, and with no drawing there.
	emptyX, emptyY := b.X+8, b.Y+b.H-8

	p.zoom = 2.4
	p.panX, p.panY = 30, -20
	p.userRotation = 90
	p.rotation = p.canonicalRotation + 90
	h.tt.Frame()
	h.tt.ClickAt(emptyX, emptyY)
	h.tt.ClickAt(emptyX, emptyY)
	h.tt.Frame()
	if p.zoom != 1 || p.panX != 0 || p.panY != 0 || p.userRotation != 0 || p.rotation != p.canonicalRotation {
		t.Fatalf("empty-map double click left zoom=%v pan=(%v, %v) rotation=%d, want the reset view",
			p.zoom, p.panX, p.panY, p.rotation)
	}

	// A double click on a player still opens the detail dialog.
	slot, x, y := firstPlayerOnMap(t, p)
	h.tt.ClickAt(float32(x), float32(y))
	h.tt.ClickAt(float32(x), float32(y))
	h.tt.Frame()
	if !h.app.player.open || h.app.player.slot != slot {
		t.Fatalf("player double click opened player dialog=%v slot=%d, want open/%d",
			h.app.player.open, h.app.player.slot, slot)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()

	// With a drawing tool the double click draws (and discards) instead of
	// resetting the view, as the WebView's reset is the pan tool's.
	h.app.selectTool(p, toolPen)
	p.zoom = 1.8
	h.tt.Frame()
	h.tt.ClickAt(emptyX, emptyY)
	h.tt.ClickAt(emptyX, emptyY)
	h.tt.Frame()
	if p.zoom != 1.8 {
		t.Errorf("double click with the pen reset the zoom to %v, want 1.8", p.zoom)
	}
}

// TestToolRailZoomReadoutAndReset pins the rail's view block: it paints the
// current zoom as a percentage (the rail is where the number belongs now, F-08
// as revised by the rail design), the reset control's tooltip repeats the same
// value, and ズーム・パン・回転をリセット still resets zoom and pan.
func TestToolRailZoomReadoutAndReset(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	p.zoom = 1.4
	h.tt.Frame()
	if !h.tt.HasText("140%") {
		t.Errorf("the rail does not paint the zoom as a percentage at zoom 1.4; texts: %q", h.tt.Texts())
	}
	info, ok := h.tt.Access("ズーム・パン・回転をリセット")
	if !ok {
		t.Fatalf("the ズーム・パン・回転をリセット control is not in the access tree; access: %+v", h.tt.AccessAll())
	}
	if !strings.Contains(info.Description, "140%") {
		t.Errorf("the reset button's tooltip = %q, want the current zoom", info.Description)
	}
	if err := h.tt.Click("ズーム・パン・回転をリセット"); err != nil {
		t.Fatalf("click ズーム・パン・回転をリセット: %v", err)
	}
	h.tt.Frame()
	if p.zoom != 1 || p.panX != 0 || p.panY != 0 {
		t.Fatalf("ズーム・パン・回転をリセット left zoom=%v pan=(%v, %v)", p.zoom, p.panX, p.panY)
	}
	if !h.tt.HasText("100%") {
		t.Errorf("the rail does not paint 100%% after the reset; texts: %q", h.tt.Texts())
	}
}

// TestDrawerSlidesTabHiddenWithoutSlides checks DRS-8: the スライド tab only
// exists while the replay has a slide manifest, a tab left on it falls back to
// 仮説・メモ, and a replay with slides still shows the tab.
func TestDrawerSlidesTabHiddenWithoutSlides(t *testing.T) {
	a, _ := drawerTestApp(t)
	plain := firstVLRR(t, a)
	if err := a.Open(plain.ID); err != nil {
		t.Fatalf("Open(%q): %v", plain.ID, err)
	}
	hasSlides := a.rep.extras != nil && len(a.rep.extras.Slides) > 0
	if hasSlides {
		t.Skipf("the first VLRR replay carries slides; pick another for the empty case")
	}
	a.SetDrawerOpen(true)
	tt := ui.NewTester(a.View, 1280, 860)
	tt.Frame()
	if tt.HasText("スライド") {
		t.Errorf("a replay without slides still shows the スライド tab; texts: %q", tt.Texts())
	}
	if !tt.HasText("仮説・メモ") || !tt.HasText("戦術分析") {
		t.Errorf("the drawer lost its notes/analytics tabs; texts: %q", tt.Texts())
	}

	// A tab left on スライド by an earlier replay falls back to the notes, so
	// the drawer is not left on an unavailable tab.
	a.drawer.tab = drawerTabSlides
	tt.Frame()
	if a.drawer.tab != drawerTabNotes {
		t.Errorf("drawer tab = %d with the slides tab unavailable, want notes (%d)", a.drawer.tab, drawerTabNotes)
	}
	if !tt.HasText("仮説トラッカー") {
		t.Errorf("the fallback tab did not render the notes body; texts: %q", tt.Texts())
	}

	// A replay whose manifest carries slides does show the tab.
	withSlides := v2tWithSlides(t, a)
	if err := a.Open(withSlides.ID); err != nil {
		t.Fatalf("Open(%q): %v", withSlides.ID, err)
	}
	a.SetDrawerOpen(true)
	tt.Frame()
	if !tt.HasText("スライド") {
		t.Errorf("a replay with slides does not show the スライド tab; texts: %q", tt.Texts())
	}
	if err := tt.Click("スライド"); err != nil {
		t.Fatalf("click スライド: %v", err)
	}
	tt.Frame()
	if a.drawer.tab != drawerTabSlides {
		t.Errorf("drawer tab = %d after clicking スライド, want %d", a.drawer.tab, drawerTabSlides)
	}
}

// TestMapFocusShortcutsDoNotDoubleFire checks KEY-17: with the map region
// focused, one F / Shift+F / 1–0 press does one step and one focus toggle, not
// two, and Space over a focused 再生 button toggles playback once.
func TestMapFocusShortcutsDoNotDoubleFire(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	b := p.mapBounds
	// Clicking empty map gives the focusable map region the keyboard focus.
	h.tt.ClickAt(b.X+8, b.Y+b.H-8)
	h.tt.Frame()

	slot := -1
	for i := range p.visual.players {
		if i < len(playerSlotKeys) && p.visual.players[i].present {
			slot = i
			break
		}
	}
	if slot < 0 {
		t.Skip("the frame has no present player slot")
	}
	// One press focuses the slot; a second press clears it. A double-firing
	// press would already have cleared the focus after the first.
	h.tt.Key(0, playerSlotKeys[slot])
	h.tt.Frame()
	if p.focusedSlot != slot {
		t.Fatalf("focusedSlot = %d after one %d press, want %d", p.focusedSlot, slot+1, slot)
	}
	h.tt.Key(0, playerSlotKeys[slot])
	h.tt.Frame()
	if p.focusedSlot != focusNone {
		t.Fatalf("focusedSlot = %d after pressing %d again, want none", p.focusedSlot, slot+1)
	}

	// F makes exactly one step of the keyboard inspection.
	slots := p.inspectableSlots()
	if len(slots) >= 3 {
		h.app.armInspection(p, slots[0])
		h.tt.Key(0, ui.KeyF)
		h.tt.Frame()
		if p.inspectSlot != slots[1] {
			t.Errorf("inspectSlot = %d after one F from %d, want %d (double fire would reach %d)",
				p.inspectSlot, slots[0], slots[1], slots[2])
		}
		h.tt.Key(ui.Shift, ui.KeyF)
		h.tt.Frame()
		if p.inspectSlot != slots[0] {
			t.Errorf("inspectSlot = %d after one Shift+F from %d, want %d", p.inspectSlot, slots[1], slots[0])
		}
	}

	// Space over the focused 再生 button toggles playback exactly once.
	if err := h.tt.Click("再生"); err != nil {
		t.Fatalf("click 再生: %v", err)
	}
	h.tt.Frame()
	before := p.clock.isPlaying()
	h.tt.Key(0, ui.KeySpace)
	h.tt.Frame()
	if got := p.clock.isPlaying(); got == before {
		t.Errorf("Space over the focused 再生 button left playback at %v: it toggled twice", got)
	}
}
