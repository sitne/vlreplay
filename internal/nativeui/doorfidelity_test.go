package nativeui

// Tests for the door fidelity passes (MAP-6, MAP-7): the shutter, rotating and
// breakable door kinds, the HP bar of a damaged closed door, the gold hover
// highlight, and the switch buttons with their press pulses, cooldown arc, LED
// and press attribution pill.

import (
	"image"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
)

// doorTestSession is a session over the synthetic map with no doors, for the
// door-painter tests.
func doorTestSession(size float32) *replaySession {
	return abilityFxSession(size)
}

// doorCanvas returns a door's canvas geometry in the test session.
func doorCanvas(t *testing.T, p *replaySession, door *doorVisual) doorGeometry {
	t.Helper()
	vp := newMapViewport(p.mapBounds)
	ax, ay := vp.worldToCanvas(p.mapAsset, p.rotation, door.x1, door.y1)
	bx, by := vp.worldToCanvas(p.mapAsset, p.rotation, door.x2, door.y2)
	barW := float32(math.Max(4.4, math.Min(7.5, vp.size*0.0068)))
	g := newDoorGeometry(float32(ax), float32(ay), float32(bx), float32(by), barW)
	if g.length < 2 {
		t.Fatalf("door geometry has no length: %+v", g)
	}
	return g
}

// doorPaint renders the session's door pass at a square size.
func doorPaint(t *testing.T, p *replaySession, size int) *image.RGBA {
	t.Helper()
	return renderPaint(t, size, size, func(pt *ui.Painter, r ui.Rect) {
		drawDoors(p, pt, newMapViewport(p.mapBounds))
	})
}

// shutterDoor is a horizontal (on this map) closed shutter across the centre.
func shutterDoor() doorVisual {
	return doorVisual{
		x1: 0, y1: -600, x2: 0, y2: 600, id: "d1", name: "A Door",
		kind: replay.DoorKindShutter, state: replay.DoorStateClosed,
		hp: 45, maxHp: 100, hasHP: true,
	}
}

// TestDoorShutterHPBarAndHover checks a damaged closed shutter draws the HP bar
// beside its bar (MAP-6), a full-hp door draws none, and hovering turns the bar
// and jambs gold.
func TestDoorShutterHPBarAndHover(t *testing.T) {
	p := doorTestSession(400)
	p.visual.doors = []doorVisual{shutterDoor()}
	img := doorPaint(t, p, 400)
	g := doorCanvas(t, p, &p.visual.doors[0])

	// The closed shutter's bar is amber at 45 % hp.
	if got := countNearColor(img, imgAround(g.mx, g.my, 10),
		ui.Hex(colorDoorRotating), 40); got == 0 {
		t.Error("the closed shutter painted no amber bar")
	}
	// The HP bar sits 11 px off the door's normal at the midpoint.
	hpRect := image.Rect(int(g.mx)-13, int(g.my)-14, int(g.mx)+13, int(g.my)-8)
	if got := paintedPixelsIn(img, hpRect); got == 0 {
		t.Errorf("the damaged door painted no HP bar at %v", hpRect)
	}
	if got := countNearColor(img, hpRect, ui.Hex(colorDoorRotating), 60); got == 0 {
		t.Error("the HP bar painted no fill in its damage colour")
	}

	// A door at full hp has no HP bar.
	p.visual.doors[0].hp = 100
	full := doorPaint(t, p, 400)
	if got := paintedPixelsIn(full, hpRect); got != 0 {
		t.Errorf("a full-hp door painted %d pixels of HP bar", got)
	}

	// Hovering highlights the door gold (jamb caps and bar).
	p.hoverDoorID = "d1"
	hover := doorPaint(t, p, 400)
	if got := countNearColor(hover, imgAround(g.mx, g.my, 12),
		ui.Hex(colorDoorHover), 40); got == 0 {
		t.Error("the hovered door painted no gold highlight")
	}
	if frameDiff(full, hover) == 0 {
		t.Error("hovering the door did not change the frame")
	}
}

// TestDoorKindsPaint checks the three door kinds and their states draw their own
// shapes: the rotating door's sweep track and pivot, a destroyed door's stubs
// and its red dashed line, and the sliding shutter's moving blue panel.
func TestDoorKindsPaint(t *testing.T) {
	// Rotating door: the dashed sweep track and its pivot pin.
	p := doorTestSession(400)
	p.visual.doors = []doorVisual{{
		x1: 0, y1: -600, x2: 0, y2: 600, id: "rot", name: "Rotating",
		kind: replay.DoorKindRotating, state: replay.DoorStateRotating, progress: 0.4,
	}}
	img := doorPaint(t, p, 400)
	g := doorCanvas(t, p, &p.visual.doors[0])
	if got := paintedPixels(img); got == 0 {
		t.Fatal("the rotating door painted nothing")
	}
	// The gold sweep track is the only gold-ish paint in this frame.
	if got := countPixelsWhere(img, img.Bounds(), func(r, g, b uint8) bool {
		return r > 80 && g > 70 && b < 60
	}); got == 0 {
		t.Error("the rotating door painted no sweep track")
	}
	// The pivot's dark fill at the door's midpoint.
	if px := img.RGBAAt(int(g.mx), int(g.my)); px.R > 30 || px.G > 40 || px.B > 60 {
		t.Errorf("the rotating door's pivot = %v, want its dark fill", px)
	}
	// A closed rotating door draws its panel without the sweep arc/track glow.
	p.visual.doors[0].state = replay.DoorStateClosed
	closed := doorPaint(t, p, 400)
	if frameDiff(img, closed) == 0 {
		t.Error("the rotating and closed states painted identically")
	}

	// Destroyed breakable door: the red dashed line and the slate stubs.
	p = doorTestSession(400)
	p.visual.doors = []doorVisual{{
		x1: 0, y1: -600, x2: 0, y2: 600, id: "brk", name: "Breakable",
		kind: replay.DoorKindBreakable, state: replay.DoorStateDestroyed,
	}}
	img = doorPaint(t, p, 400)
	g = doorCanvas(t, p, &p.visual.doors[0])
	if got := countPixelsWhere(img, img.Bounds(), func(r, g, b uint8) bool {
		// The red line is rgba(239,68,68) at 42 %, blended over the dark map.
		return r > 70 && g < 90 && b < 90 && int(r) > int(g)+30
	}); got == 0 {
		t.Error("the destroyed door painted no red dashed line")
	}
	stub := image.Rect(int(g.x1)-4, int(g.y1)-4, int(g.x1)+4, int(g.y1)+4)
	if got := countNearColor(img, stub, ui.Hex("#64748b"), 30); got == 0 {
		t.Errorf("the destroyed door painted no jamb stub at %v", stub)
	}

	// Opening shutter: the moving blue panel slides from the other end than a
	// closing one.
	p = doorTestSession(400)
	p.visual.doors = []doorVisual{{
		x1: 0, y1: -600, x2: 0, y2: 600, id: "slide", name: "Sliding",
		kind: replay.DoorKindShutter, state: replay.DoorStateOpening, progress: 0.25,
	}}
	opening := doorPaint(t, p, 400)
	if got := countNearColor(opening, img.Bounds(), ui.Hex(colorDoorMoving), 20); got == 0 {
		t.Error("the opening shutter painted no moving blue panel")
	}
	p.visual.doors[0].state = replay.DoorStateClosing
	if frameDiff(opening, doorPaint(t, p, 400)) == 0 {
		t.Error("the opening and closing shutters painted identically")
	}
}

// TestDoorSwitchesPaint checks the switch buttons: the LED, the pressed ring and
// press pulses, the attribution pill for 2.8 s, and the rotating door's
// cooldown arc.
func TestDoorSwitchesPaint(t *testing.T) {
	p := doorTestSession(400)
	p.visual.doors = []doorVisual{{
		x1: 0, y1: -600, x2: 0, y2: 600, id: "d1", name: "A Door",
		kind: replay.DoorKindBreakable, state: replay.DoorStateClosed,
		hp: 100, maxHp: 100, hasHP: true,
		switches: []doorSwitchVisual{{label: "A switch", id: "sw1", x: 0, y: 1200}},
	}}
	sx, sy := abilityFxCanvas(t, p, 0, 1200)
	idle := doorPaint(t, p, 400)
	if got := countNearColor(idle, imgAround(sx, sy, 4), ui.Hex(colorSwitchLED), 30); got == 0 {
		t.Error("an idle switch painted no green LED")
	}

	// A recent press: the ring turns the pressing team's colour, and the pill
	// names the actor and the action.
	p.visual.doors[0].hasPress = true
	p.visual.doors[0].press = doorPressVisual{
		switchID: "sw1", team: teamDefender, action: "close",
		actorLabel: "Alpha", ageMs: 200, durationMs: 8000,
	}
	pressed := doorPaint(t, p, 400)
	if got := countNearColor(pressed, imgAround(sx, sy, 8), ui.Hex(colorDefender), 40); got == 0 {
		t.Error("the pressed switch painted no defender-coloured ring")
	}
	pillRegion := image.Rect(int(sx)+6, int(sy)-9, int(sx)+60, int(sy)+9)
	if got := paintedPixelsIn(pressed, pillRegion); got == 0 {
		t.Errorf("the pressed switch painted no attribution pill at %v", pillRegion)
	}

	// The pill is gone after its 2.8 s window (the press ring stays for 3.5 s).
	p.visual.doors[0].press.ageMs = 3200
	late := doorPaint(t, p, 400)
	if paintedPixelsIn(late, pillRegion) >= paintedPixelsIn(pressed, pillRegion) {
		t.Error("the attribution pill did not disappear after its 2.8 s window")
	}

	// A rotating door's switch shows its remaining cooldown as an amber arc.
	p = doorTestSession(400)
	p.visual.doors = []doorVisual{{
		x1: 0, y1: -600, x2: 0, y2: 600, id: "rot", name: "Rotating",
		kind: replay.DoorKindRotating, state: replay.DoorStateRotating, progress: 0.4,
		switches: []doorSwitchVisual{{label: "R switch", id: "sw2", x: 0, y: 1200}},
		hasPress: true,
		press:    doorPressVisual{switchID: "sw2", team: teamAttacker, action: "rotate", ageMs: 700, durationMs: 8000},
	}}
	noCooldown := doorPaint(t, p, 400)
	p.visual.doors[0].switchOnCooldown = true
	p.visual.doors[0].hasCooldown = true
	p.visual.doors[0].cooldownRemainingSec = 3.5
	if frameDiff(noCooldown, doorPaint(t, p, 400)) == 0 {
		t.Error("the rotating switch's cooldown arc painted nothing")
	}
}

// TestDoorPressPillText checks the pill's wording: the action verb from the
// bundle's own action name, prefixed by the actor when it names one.
func TestDoorPressPillText(t *testing.T) {
	cases := []struct {
		press doorPressVisual
		want  string
	}{
		{doorPressVisual{action: "close"}, "閉鎖"},
		{doorPressVisual{action: "open"}, "開放"},
		{doorPressVisual{action: "rotate"}, "回転"},
		{doorPressVisual{action: ""}, "回転"},
		{doorPressVisual{action: "close", actorLabel: "Alpha"}, "Alpha 閉鎖"},
	}
	for _, tc := range cases {
		press := tc.press
		if got := doorPressPillText(&press); got != tc.want {
			t.Errorf("doorPressPillText(%+v) = %q, want %q", tc.press, got, tc.want)
		}
	}
}

// TestSwitchPressColor checks the press colour's team mapping and its gold
// fallback for an unattributed press.
func TestSwitchPressColor(t *testing.T) {
	cases := []struct {
		name string
		door doorVisual
		want ui.Color
	}{
		{"defender", doorVisual{hasPress: true, press: doorPressVisual{team: teamDefender}}, ui.Hex(colorDefender)},
		{"attacker", doorVisual{hasPress: true, press: doorPressVisual{team: teamAttacker}}, ui.Hex(colorAttacker)},
		{"unattributed", doorVisual{hasPress: true}, ui.Hex(colorGold)},
		{"no press", doorVisual{}, ui.Hex(colorGold)},
	}
	for _, tc := range cases {
		door := tc.door
		if got := switchPressColor(&door); got != tc.want {
			t.Errorf("%s press colour = %v, want %v", tc.name, got, tc.want)
		}
	}
}
