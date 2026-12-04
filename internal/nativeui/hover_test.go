package nativeui

// Tests for the map's hover targets (HOV-2, HOV-4): the ability/door/player
// distance budgets and nearest-target resolution ported from
// src/app/hoverTargets.ts, and the tooltip text each entity produces.

import (
	"image"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
)

// hoverTestSession is a session over the synthetic map with nothing on it: a
// test adds the abilities, doors and players it wants the pointer to find.
func hoverTestSession(width, height float32) *replaySession {
	return &replaySession{
		mapAsset:  testMapAsset(),
		visual:    &frameVisual{},
		mapBounds: ui.Rect{X: 0, Y: 0, W: width, H: height},
		zoom:      1,
		hoverSlot: focusNone,
		tool:      toolPan,
	}
}

// hoverViewport is the session's map viewport.
func hoverViewport(p *replaySession) mapViewport {
	return newMapViewportZoom(p.mapBounds, p.zoom, p.panX, p.panY)
}

// hoverLocalPoint converts a canvas point to the map-local pointer position
// mapInput delivers.
func hoverLocalPoint(p *replaySession, canvasX, canvasY float64) (float32, float32) {
	return float32(canvasX - float64(p.mapBounds.X)), float32(canvasY - float64(p.mapBounds.Y))
}

// hoverWorldCanvas maps a world position to canvas pixels.
func hoverWorldCanvas(t *testing.T, p *replaySession, worldX, worldY float64) (float32, float32) {
	t.Helper()
	vp := hoverViewport(p)
	x, y := vp.worldToCanvas(p.mapAsset, p.rotation, worldX, worldY)
	if !finite(x) || !finite(y) {
		t.Fatalf("world (%v, %v) has no canvas position", worldX, worldY)
	}
	return float32(x), float32(y)
}

// hoverAtCanvas moves the session's pointer to a canvas position and returns the
// resolved target.
func hoverAtCanvas(p *replaySession, canvasX, canvasY float64) mapHoverTarget {
	localX, localY := hoverLocalPoint(p, canvasX, canvasY)
	p.hoverAt(localX, localY)
	return p.hover
}

// hoverWorldAt moves the pointer to a world position and returns the target.
func hoverWorldAt(t *testing.T, p *replaySession, worldX, worldY float64) mapHoverTarget {
	t.Helper()
	x, y := hoverWorldCanvas(t, p, worldX, worldY)
	return hoverAtCanvas(p, float64(x), float64(y))
}

// worldAtCanvas maps a canvas point back to world coordinates, for tests that
// place a target a given number of pixels from the pointer.
func worldAtCanvas(t *testing.T, p *replaySession, canvasX, canvasY float64) (float64, float64) {
	t.Helper()
	vp := hoverViewport(p)
	world, ok := vp.canvasToWorld(p.mapAsset, p.rotation, canvasX, canvasY)
	if !ok {
		t.Fatalf("canvas (%v, %v) has no world position", canvasX, canvasY)
	}
	return world[0], world[1]
}

// TestHoverAbilityShapes checks each ability shape's hit test: a circle through
// its position, a wall and a polyline through their segments, and a wave through
// its rotated width segment rather than its centre.
func TestHoverAbilityShapes(t *testing.T) {
	// A placed circle (smoke) is hit through its position, within the badge
	// radius' pointer budget and not outside it.
	p := hoverTestSession(400, 400)
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-smoke",
		name: "Dark Cover", category: replay.CategorySmoke, team: teamDefender,
		x: 0, y: 0, radiusCm: 400, color: "#38bdf8", iconKey: "icon:smoke",
	}}
	cx, cy := hoverWorldCanvas(t, p, 0, 0)
	if got := hoverAtCanvas(p, float64(cx), float64(cy)); got.kind != hoverAbility || got.abilityID != "ab-smoke" {
		t.Fatalf("hover at the smoke's centre = %+v, want the ability", got)
	}
	vp := hoverViewport(p)
	budget := math.Max(18, abilityBadgeRadius(vp.size, p.abilityScale())+6)
	if got := hoverAtCanvas(p, float64(cx)+budget-1, float64(cy)); got.kind != hoverAbility {
		t.Errorf("pointer %v px from the smoke (budget %v) did not hit it", budget-1, budget)
	}
	if got := hoverAtCanvas(p, float64(cx)+budget+1, float64(cy)); got.kind == hoverAbility {
		t.Errorf("pointer %v px from the smoke (budget %v) still hit it", budget+1, budget)
	}

	// A wall is hit through its segment, so a point far from its ends but on the
	// line is inside the budget while the same offset off the line is not.
	wall := hoverTestSession(400, 400)
	wall.visual.abilities = []abilityVisual{{
		kind: abilityKindWall, shape: replay.ShapeWall, id: "ab-wall", name: "Toxic Screen",
		category: replay.CategoryWall, team: teamDefender, color: "#38bdf8",
		points: [][2]float64{{-2000, 0}, {2000, 0}},
	}}
	ax, ay := hoverWorldCanvas(t, wall, -2000, 0)
	bx, by := hoverWorldCanvas(t, wall, 2000, 0)
	midX, midY := float64(ax+bx)/2, float64(ay+by)/2
	if got := hoverAtCanvas(wall, midX+3, midY); got.kind != hoverAbility || got.abilityID != "ab-wall" {
		t.Errorf("hover 3 px from the wall's midpoint = %+v, want the wall", got)
	}
	if got := hoverAtCanvas(wall, midX+25, midY); got.kind == hoverAbility {
		t.Errorf("hover 25 px from the wall's midpoint still hit it")
	}

	// A polyline is hit through its segments as well.
	poly := hoverTestSession(400, 400)
	poly.visual.abilities = []abilityVisual{{
		kind: abilityKindPolyline, shape: replay.ShapePolyline, id: "ab-wire", name: "Trapwire",
		category: replay.CategoryTrap, team: teamAttacker, color: "#ff4655",
		points: [][2]float64{{-1000, -1000}, {1000, 1000}},
	}}
	px0, py0 := hoverWorldCanvas(t, poly, -500, -500)
	if got := hoverAtCanvas(poly, float64(px0)+3, float64(py0)); got.kind != hoverAbility || got.abilityID != "ab-wire" {
		t.Errorf("hover 3 px from the polyline = %+v, want the polyline", got)
	}

	// A wave is hit along its front line, far from its centre: the width
	// segment, not the position, is what the pointer tests.
	wave := hoverTestSession(400, 400)
	wave.visual.abilities = []abilityVisual{{
		kind: abilityKindWave, shape: replay.ShapeWave, id: "ab-wave", name: "Reckoning",
		category: replay.CategoryUlt, team: teamAttacker, color: "#ff4655",
		x: 0, y: 0, yaw: 0, hasYaw: true, widthCm: 4000, wakeCm: 400,
	}}
	wx, wy := hoverWorldCanvas(t, wave, 0, 0)
	wvp := hoverViewport(wave)
	half := cmToUvRadius(4000*0.5, wave.mapAsset) * wvp.size
	// The yaw-0 front is horizontal on this map, so move along the front and
	// just off it; the wave's centre is ~half the width away.
	got := hoverAtCanvas(wave, float64(wx)+half*0.8, float64(wy)+4)
	if got.kind != hoverAbility || got.abilityID != "ab-wave" {
		t.Errorf("hover on the wave's front at 80%% of its half width = %+v, want the wave", got)
	}
	if dist := wave.abilityHitDistance(&wave.visual.abilities[0], wvp, float64(wx)+half*0.8, float64(wy)+4); math.Abs(dist-4) > 1.5 {
		t.Errorf("wave hit distance = %v, want about 4 px", dist)
	}
}

// TestHoverNearestWins checks the closest entity wins across kinds: abilities
// only when shown, then doors within 16 px, then players within their budget,
// exactly as buildHoverTarget resolves them.
func TestHoverNearestWins(t *testing.T) {
	p := hoverTestSession(400, 400)
	// A smoke at the map centre.
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-smoke",
		name: "Dark Cover", category: replay.CategorySmoke, team: teamDefender,
		x: 0, y: 0, radiusCm: 400, color: "#38bdf8", iconKey: "icon:smoke",
	}}
	// A door line 24 px to the right of the smoke, and a player 12 px from the
	// door line's lower end.
	d1x, d1y := worldAtCanvas(t, p, 224, 200)
	d2x, d2y := worldAtCanvas(t, p, 224, 320)
	p.visual.doors = []doorVisual{{
		x1: d1x, y1: d1y, x2: d2x, y2: d2y, id: "door-1", name: "シャッター",
		state: replay.DoorStateClosed, hasHP: true, hp: 100, maxHp: 100,
	}}
	playerX, playerY := worldAtCanvas(t, p, 212, 280)
	p.visual.players[0] = playerVisual{
		present: true, slot: 0, team: teamAttacker, alive: true, poseValid: true,
		x: playerX, y: playerY, label: "TenZ", agentName: "Omen", hp: 100, weapon: "Vandal",
	}

	// At the smoke's centre the ability wins.
	if got := hoverWorldAt(t, p, 0, 0); got.kind != hoverAbility {
		t.Errorf("hover at the smoke = %+v, want the ability", got)
	}
	// On the door line, away from the smoke, the door wins.
	if got := hoverAtCanvas(p, 224, 250); got.kind != hoverDoor || got.doorID != "door-1" {
		t.Errorf("hover on the door line = %+v, want the door", got)
	}
	// Right next to the player, the player wins over the 10 px-away door.
	if got := hoverAtCanvas(p, 214, 280); got.kind != hoverPlayer || got.slot != 0 {
		t.Errorf("hover 2 px from the player = %+v, want the player", got)
	}
	// On the door with the player 12 px away, the door is closer.
	if got := hoverAtCanvas(p, 224, 280); got.kind != hoverDoor {
		t.Errorf("hover on the door with the player 12 px away = %+v, want the door", got)
	}
	// The ability is 14 px away and the door 10 px: the door is closer.
	if got := hoverAtCanvas(p, 214, 200); got.kind != hoverDoor {
		t.Errorf("hover with the door closer than the ability = %+v, want the door", got)
	}
}

// TestHoverDistanceBudgets checks the three pointer budgets: the ability badge
// radius plus 6 (never under 18), the door's 16 px line, and the player icon's
// radius plus 6 (never under 18).
func TestHoverDistanceBudgets(t *testing.T) {
	// The ability budget grows with the 設定 アイコン拡大 scale: a pointer 20 px
	// from the centre misses at 100% and hits at 180%.
	p := hoverTestSession(400, 400)
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-smoke",
		name: "Dark Cover", category: replay.CategorySmoke, x: 0, y: 0, radiusCm: 400,
		color: "#38bdf8",
	}}
	cx, cy := hoverWorldCanvas(t, p, 0, 0)
	if got := hoverAtCanvas(p, float64(cx)+20, float64(cy)); got.kind == hoverAbility {
		t.Errorf("a pointer 20 px from the badge hit it at scale 1")
	}
	p.display.abilityScale = 1.8
	if got := hoverAtCanvas(p, float64(cx)+20, float64(cy)); got.kind != hoverAbility {
		t.Errorf("a pointer 20 px from the badge missed it at scale 1.8")
	}

	// A door is hoverable only within 16 px of its line.
	door := hoverTestSession(400, 400)
	dx1, dy1 := worldAtCanvas(t, door, 150, 200)
	dx2, dy2 := worldAtCanvas(t, door, 250, 200)
	door.visual.doors = []doorVisual{{
		x1: dx1, y1: dy1, x2: dx2, y2: dy2, id: "door-1", name: "ドア",
		state: replay.DoorStateClosed,
	}}
	if got := hoverAtCanvas(door, 200, 215); got.kind != hoverDoor {
		t.Errorf("a pointer 15 px from the door line missed it")
	}
	if got := hoverAtCanvas(door, 200, 217); got.kind == hoverDoor {
		t.Errorf("a pointer 17 px from the door line still hit it")
	}

	// A player is hoverable within their icon's radius plus 6, never under 18.
	player := hoverTestSession(400, 400)
	playerX, playerY := worldAtCanvas(t, player, 200, 200)
	player.visual.players[0] = playerVisual{
		present: true, slot: 0, team: teamDefender, alive: true, poseValid: true,
		x: playerX, y: playerY, label: "TenZ", hp: 100,
	}
	budget := math.Max(18, playerHitRadius(hoverViewport(player).size, player.playerIconScale())+6)
	if got := hoverAtCanvas(player, 200+budget-1, 200); got.kind != hoverPlayer {
		t.Errorf("a pointer %v px from the player missed them (budget %v)", budget-1, budget)
	}
	if got := hoverAtCanvas(player, 200+budget+1, 200); got.kind == hoverPlayer {
		t.Errorf("a pointer %v px from the player still hit them (budget %v)", budget+1, budget)
	}
}

// TestHoverAbilitiesHidden checks that アビリティ表示 off removes ability hits
// (and door hits, whose lines the same toggle hides) while players stay
// hoverable.
func TestHoverAbilitiesHidden(t *testing.T) {
	p := hoverTestSession(400, 400)
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-smoke",
		name: "Dark Cover", category: replay.CategorySmoke, x: 0, y: 0, radiusCm: 400,
		color: "#38bdf8",
	}}
	cx, cy := hoverWorldCanvas(t, p, 0, 0)
	if got := hoverAtCanvas(p, float64(cx), float64(cy)); got.kind != hoverAbility {
		t.Fatalf("the smoke is not hoverable with アビリティ表示 on: %+v", got)
	}
	p.hoverAt(0, 0)
	p.visual.doors = []doorVisual{{
		state: replay.DoorStateClosed, id: "door-1", name: "ドア",
	}}
	p.display.hideAbilities = true
	if got := hoverAtCanvas(p, float64(cx), float64(cy)); got.kind != hoverNone {
		t.Errorf("the smoke is still hoverable with アビリティ表示 off: %+v", got)
	}
	p.visual.players[0] = playerVisual{
		present: true, slot: 0, alive: true, poseValid: true, label: "TenZ", hp: 100,
	}
	if got := hoverWorldAt(t, p, 0, 0); got.kind != hoverPlayer {
		t.Errorf("a player is not hoverable with アビリティ表示 off: %+v", got)
	}
}

// TestHoveredAbilityPointerState checks hoverAt records the hovered ability id
// for the gold highlight and clearHover forgets it.
func TestHoveredAbilityPointerState(t *testing.T) {
	p := hoverTestSession(400, 400)
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-1", name: "Dark Cover",
		category: replay.CategorySmoke, x: 0, y: 0, radiusCm: 400, color: "#38bdf8",
	}}
	cx, cy := hoverWorldCanvas(t, p, 0, 0)
	hoverAtCanvas(p, float64(cx), float64(cy))
	if p.hoverAbilityID != "ab-1" || p.hoverDoorID != "" {
		t.Errorf("hoverAbilityID/hoverDoorID = %q/%q, want ab-1 and empty", p.hoverAbilityID, p.hoverDoorID)
	}
	p.clearHover()
	if p.hoverAbilityID != "" || p.hover.kind != hoverNone || p.hoverSlot != focusNone {
		t.Errorf("clearHover left hover=%+v ability=%q slot=%d", p.hover, p.hoverAbilityID, p.hoverSlot)
	}
}

// TestHoverDoorSwitchAndTooltip checks a switch names the door and that the
// tooltip carries the state, the HP and the last operator, as hoverTargets.ts
// composes them.
func TestHoverDoorSwitchAndTooltip(t *testing.T) {
	p := hoverTestSession(400, 400)
	d1x, d1y := worldAtCanvas(t, p, 150, 300)
	d2x, d2y := worldAtCanvas(t, p, 250, 300)
	swX, swY := worldAtCanvas(t, p, 200, 290)
	p.visual.doors = []doorVisual{{
		x1: d1x, y1: d1y, x2: d2x, y2: d2y,
		id: "door-1", name: "A シャッター", kind: replay.DoorKindShutter,
		state: replay.DoorStateClosing, progress: 0.42,
		hasHP: true, hp: 63, maxHp: 100,
		switches:      []doorSwitchVisual{{label: "A スイッチ", x: swX, y: swY}},
		hasLastAction: true, lastActionSlot: 3, lastActionTeam: teamAttacker,
		actorLabel: "TenZ", accent: colorAttacker,
	}}
	// The line names the door...
	got := hoverAtCanvas(p, 200, 303)
	if got.kind != hoverDoor || got.doorID != "door-1" {
		t.Fatalf("hover on the door line = %+v, want the door", got)
	}
	if got.title != "A シャッター" {
		t.Errorf("door tooltip title = %q, want its name", got.title)
	}
	for _, want := range []string{"閉鎖中 (42%)", "HP 63/100", "TenZ が操作"} {
		if !strings.Contains(got.subtitle, want) {
			t.Errorf("door tooltip subtitle = %q, want it to contain %q", got.subtitle, want)
		}
	}
	if got.accent != colorAttacker {
		t.Errorf("door tooltip accent = %q, want the acting team's colour %q", got.accent, colorAttacker)
	}
	// ...and the switch names itself when the pointer is on it.
	if got := hoverAtCanvas(p, 200, 290); got.title != "A スイッチ" {
		t.Errorf("door tooltip title on a switch = %q, want the switch label", got.title)
	}
}

// TestDoorStateLabels checks every state label the door tooltip can show,
// including a rotating door's countdown and a destroyed door's result.
func TestDoorStateLabels(t *testing.T) {
	cases := []struct {
		name  string
		door  doorVisual
		want  string
		hp    string
		actor string
	}{
		{name: "closed", door: doorVisual{state: replay.DoorStateClosed, hasHP: true, hp: 40, maxHp: 100},
			want: "閉鎖中", hp: "HP 40/100"},
		{name: "open", door: doorVisual{state: replay.DoorStateOpen}, want: "開放中"},
		{name: "closing", door: doorVisual{state: replay.DoorStateClosing, progress: 0.427},
			want: "閉鎖中 (43%)"},
		{name: "opening", door: doorVisual{state: replay.DoorStateOpening, progress: 0.18},
			want: "開放中 (18%)"},
		{name: "rotating", door: doorVisual{state: replay.DoorStateRotating, hasCooldown: true,
			cooldownRemainingSec: 2.34}, want: "回転中 (残 2.3s)"},
		{name: "rotating-no-cooldown", door: doorVisual{state: replay.DoorStateRotating}, want: "回転中"},
		{name: "destroyed", door: doorVisual{state: replay.DoorStateDestroyed, hasHP: true,
			hp: 0, maxHp: 100, hasLastAction: true, actorLabel: "TenZ"}, want: "破壊済み",
			actor: "TenZ が破壊"},
	}
	for _, tc := range cases {
		if got := doorStateLabel(&tc.door); got != tc.want {
			t.Errorf("%s: doorStateLabel = %q, want %q", tc.name, got, tc.want)
		}
		if got := doorHPPart(&tc.door); got != tc.hp {
			t.Errorf("%s: doorHPPart = %q, want %q", tc.name, got, tc.hp)
		}
		if got := doorActorPart(&tc.door); tc.actor != "" && got != tc.actor {
			t.Errorf("%s: doorActorPart = %q, want %q", tc.name, got, tc.actor)
		}
	}
}

// TestAbilityTooltipTexts checks the ability tooltip's owner, radius and
// remaining-lifetime formatting, including the round-end suppression.
func TestAbilityTooltipTexts(t *testing.T) {
	p := hoverTestSession(400, 400)
	p.visual.tMs = 9500
	p.visual.abilities = []abilityVisual{{
		kind: abilityKindCircle, shape: replay.ShapeCircle, id: "ab-1", name: "Dark Cover",
		category: replay.CategorySmoke, team: teamDefender, ownerLabel: "TenZ",
		radiusCm: 400, hasClose: true, closeMs: 12000,
	}}
	got := p.abilityHoverTarget(&p.visual.abilities[0])
	if got.title != "Dark Cover" {
		t.Errorf("ability title = %q, want its name", got.title)
	}
	if want := "TenZ · 半径 4m · 残 2.5s"; got.subtitle != want {
		t.Errorf("ability subtitle = %q, want %q", got.subtitle, want)
	}
	if got.accent != colorDefender {
		t.Errorf("ability accent = %q, want the defender colour", got.accent)
	}

	// A fractional radius keeps one decimal ("403.08 cm" is 4.0 m).
	p.visual.abilities[0].radiusCm = 403.08
	if got := p.abilityHoverTarget(&p.visual.abilities[0]); !strings.Contains(got.subtitle, "半径 4.0m") {
		t.Errorf("fractional radius subtitle = %q, want 半径 4.0m", got.subtitle)
	}
	// A radius at or below 150 cm is not shown.
	p.visual.abilities[0].radiusCm = 150
	if got := p.abilityHoverTarget(&p.visual.abilities[0]); strings.Contains(got.subtitle, "半径") {
		t.Errorf("150 cm radius subtitle = %q, want no radius", got.subtitle)
	}
	// The close time at the round end shows no countdown.
	p.visual.abilities[0].radiusCm = 400
	p.visual.abilities[0].closeIsRoundEnd = true
	if got := p.abilityHoverTarget(&p.visual.abilities[0]); strings.Contains(got.subtitle, "残") {
		t.Errorf("round-end subtitle = %q, want no countdown", got.subtitle)
	}
	// An ownerless attacker ability falls back to ATK, then the category.
	p.visual.abilities[0].ownerLabel = ""
	p.visual.abilities[0].team = teamAttacker
	p.visual.abilities[0].radiusCm = 0
	p.visual.abilities[0].hasClose = false
	if got := p.abilityHoverTarget(&p.visual.abilities[0]); got.subtitle != "ATK" {
		t.Errorf("ownerless attacker subtitle = %q, want ATK", got.subtitle)
	}
	p.visual.abilities[0].team = ""
	if got := p.abilityHoverTarget(&p.visual.abilities[0]); got.subtitle != replay.CategorySmoke {
		t.Errorf("bare ability subtitle = %q, want its category", got.subtitle)
	}
}

// TestPlayerTooltipSummary checks the player tooltip's HP/weapon/money/ult line
// matches the WebView's playerHpSummary.
func TestPlayerTooltipSummary(t *testing.T) {
	p := hoverTestSession(400, 400)
	playerX, playerY := worldAtCanvas(t, p, 200, 200)
	p.visual.players[0] = playerVisual{
		present: true, slot: 0, team: teamAttacker, alive: true, poseValid: true,
		x: playerX, y: playerY, label: "TenZ", agentName: "Omen",
		hp: 100, shield: 50, weapon: "Vandal", money: 800, ult: 3,
	}
	got := hoverWorldAt(t, p, playerX, playerY)
	if got.kind != hoverPlayer || got.slot != 0 {
		t.Fatalf("hover on the player = %+v, want the player", got)
	}
	if want := "HP 100+50 · Vandal · ¤800 · U3"; got.subtitle != want {
		t.Errorf("player subtitle = %q, want %q", got.subtitle, want)
	}
	if got.title != "TenZ" {
		t.Errorf("player title = %q, want the custom name", got.title)
	}
}

// TestFormatRadiusMeters checks the radius formatting's boundaries.
func TestFormatRadiusMeters(t *testing.T) {
	cases := []struct {
		cm   float64
		want string
	}{
		{0, ""},
		{150, ""},
		{151, "1.5m"},
		{200, "2m"},
		{400, "4m"},
		{403.08, "4.0m"},
		{1200, "12m"},
	}
	for _, tc := range cases {
		if got := formatRadiusMeters(tc.cm); got != tc.want {
			t.Errorf("formatRadiusMeters(%v) = %q, want %q", tc.cm, got, tc.want)
		}
	}
}

// unobstructedAbilityBadge picks an ability badge in the prepared frame that is
// on the map square and clear of every player icon, so the hover ring it paints
// is visible. It returns nil when the frame has none.
func unobstructedAbilityBadge(p *replaySession) (*abilityVisual, float32, float32, bool) {
	if p.visual == nil {
		return nil, 0, 0, false
	}
	vp := hoverViewport(p)
	playerRadius := float64(p.iconRadius(vp))
	for i := range p.visual.abilities {
		av := &p.visual.abilities[i]
		if av.id == "" {
			continue
		}
		x, y, _, ok := p.abilityBadgeAnchor(vp, av)
		if !ok || !inMap(vp, float64(x), float64(y)) {
			continue
		}
		clear := true
		for slot := range p.visual.players {
			pv := &p.visual.players[slot]
			if !pv.present || !pv.poseValid || !pv.alive {
				continue
			}
			px, py := vp.worldToCanvas(p.mapAsset, p.rotation, pv.x, pv.y)
			if math.Hypot(float64(x)-px, float64(y)-py) < playerRadius+22 {
				clear = false
				break
			}
		}
		if clear {
			return av, x, y, true
		}
	}
	return nil, 0, 0, false
}

// TestRealReplayAbilityHover checks a real replay's ability badge is hoverable
// through the live view: the pointer picks the ability, the tooltip names it
// and the map paints the hover highlight and the floating card.
func TestRealReplayAbilityHover(t *testing.T) {
	a := newTestApp(t)
	p, _ := openReplayWithActiveAbility(t, a)
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	var target *abilityVisual
	var ax, ay float32
	found := false
	for ri := 0; ri < len(p.bundle.Rounds) && !found; ri++ {
		r := &p.bundle.Rounds[ri]
		span := r.EndMs - r.ResetMs
		if span <= 0 {
			continue
		}
		for _, frac := range []float64{0.5, 0.35, 0.65, 0.2, 0.8} {
			p.clock.seek(float64(r.ResetMs)+float64(span)*frac, tt.Now())
			tt.Frame()
			if target, ax, ay, found = unobstructedAbilityBadge(p); found {
				break
			}
		}
	}
	if !found {
		t.Skip("no unobstructed ability badge in this replay")
	}
	tt.Move(ax, ay)
	tt.Frame()
	if p.hover.kind != hoverAbility || p.hover.abilityID != target.id {
		t.Fatalf("hover at the ability badge = %+v, want ability %q", p.hover, target.id)
	}
	if target.name != "" && p.hover.title != target.name {
		t.Errorf("ability tooltip title = %q, want %q", p.hover.title, target.name)
	}
	if target.ownerLabel != "" && !strings.Contains(p.hover.subtitle, target.ownerLabel) {
		t.Errorf("ability tooltip subtitle = %q, want the owner %q", p.hover.subtitle, target.ownerLabel)
	}
	if target.radiusCm > 150 && !strings.Contains(p.hover.subtitle, "半径") {
		t.Errorf("ability tooltip subtitle = %q, want its radius", p.hover.subtitle)
	}
	withHover := tt.Image()
	if got := countGold(withHover, imgAround(ax, ay, 22)); got == 0 {
		t.Error("the hovered ability badge painted no gold highlight ring")
	}
	// The floating card paints beside the pointer: its near-white title text is
	// somewhere in the card's region.
	cardRegion := image.Rect(int(ax)+6, int(ay)-40, int(ax)+280, int(ay)+40)
	if got := countNearColor(withHover, cardRegion, ui.Hex(colorTooltipTitle), 70); got == 0 {
		t.Error("the ability tooltip card painted no title text beside the pointer")
	}
	// Moving off everything clears the target, the highlight and the card.
	tt.Move(p.mapBounds.X+3, p.mapBounds.Y+3)
	tt.Frame()
	if p.hover.kind != hoverNone {
		t.Fatalf("hover over empty map = %+v, want no target", p.hover)
	}
	if diff := frameDiff(withHover, tt.Image()); diff <= 0 {
		t.Error("leaving the ability hover did not change the map pixels")
	}
}
