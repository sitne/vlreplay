package nativeui

// Map hover targets, ported from src/app/hoverTargets.ts (HOV-2, HOV-4) and the
// tooltip card of src/components/MapStage.tsx (HoverTip): the pointer resolves
// the closest entity — abilities first (only when the layer is shown), then
// doors, then players — each with its own screen-space distance budget, and the
// floating card names it. Hover is resolved over the prepared frame visual
// (visual.go), so it costs a loop over a handful of abilities and doors per
// pointer move, never a bundle sample.

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
)

// mapHoverKind is the entity kind the tooltip names, as buildHoverTarget
// resolves it.
type mapHoverKind uint8

const (
	hoverNone mapHoverKind = iota
	hoverAbility
	hoverDoor
	hoverPlayer
)

// doorHitMaxPx is how close the pointer must be to a door line or switch before
// it counts as hovering the door, as DOOR_HIT_MAX_PX in hoverTargets.ts.
const doorHitMaxPx = 16

// mapHoverTarget is the entity under the pointer and the card it shows: the
// native form of HoverTooltip in src/app/hoverTargets.ts. accent is a hex colour
// the card's stripe and border use.
type mapHoverTarget struct {
	kind      mapHoverKind
	abilityID string
	doorID    string
	slot      int
	title     string
	subtitle  string
	accent    string
	// iconKey is the ability badge art key whose bitmap the card shows; a door
	// card draws its glyph instead and a player card its agent icon.
	iconKey string
	// x and y are the pointer's canvas position when the target was resolved.
	x, y float32
}

// abilityBadgeRadius is the badge radius in screen pixels, as
// abilityBadgeRadius in src/lib/renderer.ts: a base that follows the map square,
// scaled by the 設定 アイコン拡大 ability scale and clamped so a zoomed or tiny
// map never loses the badge.
func abilityBadgeRadius(mapSize, scale float64) float64 {
	base := math.Max(11.5, math.Min(20, mapSize*0.018))
	if !finite(scale) || scale <= 0 {
		scale = 1
	}
	return math.Max(7, math.Min(34, base*scale))
}

// playerHitRadius is the player icon's hover/hit radius, as playerHitRadius in
// src/lib/renderer.ts. The native hover resolver uses it for the pointer budget;
// the icon ring's own hit radius (interaction.go hitTestPlayer) keeps its
// slightly different native sizing.
func playerHitRadius(mapSize, scale float64) float64 {
	base := math.Max(10.5, math.Min(18, mapSize*0.019))
	if !finite(scale) || scale <= 0 {
		scale = 1
	}
	return math.Max(8, math.Min(32, base*scale))
}

// abilityBadgeRadius is the radius this session draws ability badges at: the
// map's own badge radius scaled by the session's ability scale.
func (p *replaySession) abilityBadgeRadius(vp mapViewport) float64 {
	return abilityBadgeRadius(vp.size, p.abilityScale())
}

// playerIconScale is the player icon multiplier this session draws at: the
// プレイヤーアイコン setting, or 1 for a session built without one.
func (p *replaySession) playerIconScale() float64 {
	if p.iconScale <= 0 || !finite(p.iconScale) {
		return 1
	}
	return p.iconScale
}

// hoverTargetAt resolves the entity under a map-local pointer position,
// preferring the closest hit: abilities (only when the layer is shown), then
// doors, then players, exactly like buildHoverTarget in hoverTargets.ts. It
// returns the zero target on empty map.
func (p *replaySession) hoverTargetAt(localX, localY float32) mapHoverTarget {
	if p.mapAsset == nil || p.visual == nil || p.mapBounds.W <= 1 || p.mapBounds.H <= 1 {
		return mapHoverTarget{}
	}
	vp := newMapViewportZoom(p.mapBounds, p.zoom, p.panX, p.panY)
	px := float64(p.mapBounds.X) + float64(localX)
	py := float64(p.mapBounds.Y) + float64(localY)

	bestDist := math.Inf(1)
	var found mapHoverTarget
	// Abilities are only hoverable when アビリティ表示 is on: their badges and
	// shapes are not on the map otherwise.
	if p.showAbilities() {
		budget := math.Max(18, p.abilityBadgeRadius(vp)+6)
		if hit, dist, ok := p.hitTestAbilities(vp, px, py, budget); ok {
			bestDist, found = dist, hit
		}
	}
	if p.showAbilities() {
		start := math.Min(bestDist, doorHitMaxPx)
		if hit, dist, ok := p.hitTestDoors(vp, px, py, start); ok {
			bestDist, found = dist, hit
		}
	}
	playerLimit := math.Max(18, playerHitRadius(vp.size, p.playerIconScale())+6)
	if found.kind != hoverNone {
		playerLimit = math.Min(bestDist, playerLimit)
	}
	if hit, dist, ok := p.hitTestPlayers(vp, px, py); ok && dist < playerLimit {
		found = hit
	}
	if found.kind == hoverNone {
		return mapHoverTarget{}
	}
	found.x, found.y = float32(px), float32(py)
	return found
}

// hitTestAbilities returns the closest ability within startDist pixels of the
// pointer and its distance: a wall or polyline through its segments, a wave
// through its rotated width segment, every other shape through its position.
func (p *replaySession) hitTestAbilities(vp mapViewport, px, py, startDist float64) (mapHoverTarget, float64, bool) {
	best := startDist
	var found mapHoverTarget
	for i := range p.visual.abilities {
		ab := &p.visual.abilities[i]
		dist := p.abilityHitDistance(ab, vp, px, py)
		if !(dist < best) {
			continue
		}
		best = dist
		found = p.abilityHoverTarget(ab)
	}
	return found, best, found.kind != hoverNone
}

// abilityHitDistance is the pointer's distance to an ability in screen pixels,
// as hitTestAbilities in hoverTargets.ts measures it. An ability with nothing
// to measure against (no points, no position) has an infinite distance.
func (p *replaySession) abilityHitDistance(ab *abilityVisual, vp mapViewport, px, py float64) float64 {
	switch ab.kind {
	case abilityKindWall, abilityKindPolyline:
		if len(ab.points) >= 2 {
			best := math.Inf(1)
			prevX, prevY := 0.0, 0.0
			have := false
			for _, pt := range ab.points {
				x, y := vp.worldToCanvas(p.mapAsset, p.rotation, pt[0], pt[1])
				if !finite(x) || !finite(y) {
					continue
				}
				if have {
					if d := distToSegment(px, py, prevX, prevY, x, y); d < best {
						best = d
					}
				}
				prevX, prevY, have = x, y, true
			}
			return best
		}
	case abilityKindWave:
		cx, cy := vp.worldToCanvas(p.mapAsset, p.rotation, ab.x, ab.y)
		if finite(cx) && finite(cy) {
			ang := yawToCanvasAngle(p.mapAsset, p.rotation, ab.yaw)
			half := math.Max(8, cmToUvRadius(ab.widthCm*0.5, p.mapAsset)*vp.size)
			// The front is perpendicular to the direction of travel, as the
			// rotated width segment hoverTargets.ts hit-tests.
			sin, cos := math.Sin(ang), math.Cos(ang)
			return distToSegment(px, py,
				cx+sin*half, cy-cos*half,
				cx-sin*half, cy+cos*half)
		}
	}
	cx, cy := vp.worldToCanvas(p.mapAsset, p.rotation, ab.x, ab.y)
	if !finite(cx) || !finite(cy) {
		return math.Inf(1)
	}
	return math.Hypot(px-cx, py-cy)
}

// abilityHoverTarget builds an ability's tooltip: its name, and the owner (or
// DEF/ATK), radius and remaining lifetime as hoverTargets.ts formats them.
func (p *replaySession) abilityHoverTarget(ab *abilityVisual) mapHoverTarget {
	var parts []string
	switch {
	case ab.ownerLabel != "":
		parts = append(parts, ab.ownerLabel)
	case ab.team == teamDefender:
		parts = append(parts, "DEF")
	case ab.team == teamAttacker:
		parts = append(parts, "ATK")
	}
	if radius := formatRadiusMeters(ab.radiusCm); radius != "" {
		parts = append(parts, "半径 "+radius)
	}
	if ab.hasClose && !ab.closeIsRoundEnd {
		remaining := math.Max(0, float64(ab.closeMs-p.visual.tMs)/1000)
		parts = append(parts, "残 "+strconv.FormatFloat(remaining, 'f', 1, 64)+"s")
	}
	subtitle := strings.Join(parts, " · ")
	if subtitle == "" {
		subtitle = ab.category
	}
	accent := ab.color
	switch ab.team {
	case teamDefender:
		accent = colorDefender
	case teamAttacker:
		accent = colorAttacker
	}
	return mapHoverTarget{
		kind:      hoverAbility,
		abilityID: ab.id,
		title:     ab.name,
		subtitle:  subtitle,
		accent:    accent,
		iconKey:   ab.iconKey,
	}
}

// formatRadiusMeters formats an ability radius for the tooltip: empty at or
// below 150 cm (the WebView hides small radii), else whole metres when the
// metres are whole and one decimal otherwise.
func formatRadiusMeters(cm float64) string {
	if !finite(cm) || cm <= 150 {
		return ""
	}
	m := cm / 100
	if m == math.Trunc(m) {
		return strconv.Itoa(int(m)) + "m"
	}
	return strconv.FormatFloat(m, 'f', 1, 64) + "m"
}

// hitTestDoors returns the closest door within startDist pixels of the pointer:
// its line first, then a switch whose centre is as close as the line (the
// switch names the door in the tooltip), as hitTestDoors in hoverTargets.ts.
func (p *replaySession) hitTestDoors(vp mapViewport, px, py, startDist float64) (mapHoverTarget, float64, bool) {
	best := math.Min(startDist, doorHitMaxPx)
	var found mapHoverTarget
	for i := range p.visual.doors {
		door := &p.visual.doors[i]
		ax, ay := vp.worldToCanvas(p.mapAsset, p.rotation, door.x1, door.y1)
		bx, by := vp.worldToCanvas(p.mapAsset, p.rotation, door.x2, door.y2)
		if !finite(ax) || !finite(ay) || !finite(bx) || !finite(by) {
			continue
		}
		hitDist := distToSegment(px, py, ax, ay, bx, by)
		title := doorTitle(door)
		for j := range door.switches {
			sw := &door.switches[j]
			sx, sy := vp.worldToCanvas(p.mapAsset, p.rotation, sw.x, sw.y)
			if !finite(sx) || !finite(sy) {
				continue
			}
			if sd := math.Hypot(px-sx, py-sy); sd <= hitDist+2 {
				hitDist = sd
				if sw.label != "" {
					title = sw.label
				}
			}
		}
		if hitDist < best {
			best = hitDist
			found = doorHoverTarget(door, title)
		}
	}
	return found, best, found.kind != hoverNone
}

// doorTitle is a door's tooltip title: its own name, or a generic label for a
// door the bundle did not name.
func doorTitle(door *doorVisual) string {
	if name := strings.TrimSpace(door.name); name != "" {
		return name
	}
	return "ドア"
}

// doorHoverTarget builds a door's tooltip from its state, hp and last actor, as
// hoverTargets.ts composes it.
func doorHoverTarget(door *doorVisual, title string) mapHoverTarget {
	parts := []string{doorStateLabel(door)}
	if hp := doorHPPart(door); hp != "" {
		parts = append(parts, hp)
	}
	if actor := doorActorPart(door); actor != "" {
		parts = append(parts, actor)
	}
	return mapHoverTarget{
		kind:     hoverDoor,
		doorID:   door.id,
		title:    title,
		subtitle: strings.Join(parts, " · "),
		accent:   door.accent,
	}
}

// doorStateLabel is the tooltip's state word, with the progress percentage of
// a moving door and a rotating door's remaining cooldown.
func doorStateLabel(door *doorVisual) string {
	switch door.state {
	case replay.DoorStateOpen:
		return "開放中"
	case replay.DoorStateClosing:
		return fmt.Sprintf("閉鎖中 (%d%%)", int(math.Round(door.progress*100)))
	case replay.DoorStateOpening:
		return fmt.Sprintf("開放中 (%d%%)", int(math.Round(door.progress*100)))
	case replay.DoorStateRotating:
		if door.hasCooldown {
			return "回転中 (残 " + strconv.FormatFloat(door.cooldownRemainingSec, 'f', 1, 64) + "s)"
		}
		return "回転中"
	case replay.DoorStateDestroyed:
		return "破壊済み"
	}
	return "閉鎖中"
}

// doorHPPart is the tooltip's HP read-out: the current and maximum hp of a
// closed or moving door, rounded as the WebView rounds them.
func doorHPPart(door *doorVisual) string {
	if !door.hasHP || door.state == replay.DoorStateDestroyed {
		return ""
	}
	return fmt.Sprintf("HP %d/%d", int(math.Round(door.hp)), int(math.Round(door.maxHp)))
}

// doorActorPart is the tooltip's last-operator line: who destroyed the door, or
// who last operated it.
func doorActorPart(door *doorVisual) string {
	if !door.hasLastAction || door.actorLabel == "" {
		return ""
	}
	if door.state == replay.DoorStateDestroyed {
		return door.actorLabel + " が破壊"
	}
	return door.actorLabel + " が操作"
}

// hitTestPlayers returns the closest living player with a pose, regardless of
// distance; the caller applies the pointer's player budget, as
// hitTestPlayers/buildHoverTarget do.
func (p *replaySession) hitTestPlayers(vp mapViewport, px, py float64) (mapHoverTarget, float64, bool) {
	bestDist := math.Inf(1)
	var found mapHoverTarget
	for slot := range p.visual.players {
		pv := &p.visual.players[slot]
		if !pv.present || !pv.poseValid || !pv.alive {
			continue
		}
		cx, cy := vp.worldToCanvas(p.mapAsset, p.rotation, pv.x, pv.y)
		if !finite(cx) || !finite(cy) {
			continue
		}
		dist := math.Hypot(px-cx, py-cy)
		if dist < bestDist {
			bestDist = dist
			found = playerHoverTarget(pv)
		}
	}
	return found, bestDist, found.kind != hoverNone
}

// playerHoverTarget builds a player's tooltip: the HUD name and the WebView's
// HP/weapon/money/ult summary line.
func playerHoverTarget(pv *playerVisual) mapHoverTarget {
	accent := colorDefender
	if pv.team == teamAttacker {
		accent = colorAttacker
	}
	return mapHoverTarget{
		kind:     hoverPlayer,
		slot:     pv.slot,
		title:    pv.label,
		subtitle: playerHpSummary(pv),
		accent:   accent,
	}
}

// playerHpSummary is the player tooltip's summary, as playerHpSummary in
// hoverTargets.ts: HP (with a shield bonus), weapon, money and ult points.
func playerHpSummary(pv *playerVisual) string {
	hp := fmt.Sprintf("HP %d", pv.hp)
	if pv.shield > 0 {
		hp += fmt.Sprintf("+%d", pv.shield)
	}
	return hp + " · " + pv.weapon + fmt.Sprintf(" · ¤%d · U%d", pv.money, pv.ult)
}

// drawHoverTooltip paints the floating entity card under the pointer: the icon
// (an ability's clipped image, a door glyph or the player's agent icon), the
// title and subtitle, on a dark card with an accent border and stripe, kept
// inside the map canvas, as MapStage.tsx's HoverTip does.
func (a *App) drawHoverTooltip(p *replaySession, pt *ui.Painter, vp mapViewport) {
	target := p.hover
	if p.mapAsset == nil || p.visual == nil || target.kind == hoverNone {
		return
	}
	if (target.kind == hoverAbility || target.kind == hoverDoor) && !p.showAbilities() {
		return
	}
	title := strings.TrimSpace(target.title)
	if title == "" {
		title = "?"
	}
	subtitle := target.subtitle
	accent := parseColor(target.accent, ui.Hex(colorAccent))

	const (
		padX, padY   float32 = 9, 6
		iconSize     float32 = 18
		iconGap      float32 = 7
		titleSize    float32 = 11.5
		subtitleSize float32 = 10
		lineGap      float32 = 1
		cardRadius   float32 = 7
		stripeWidth  float32 = 2.5
		edgeInset    float32 = 4
	)
	var icon *ui.Bitmap
	hasIcon := false
	switch target.kind {
	case hoverAbility:
		icon = abilityIconFrom(p.abilityIcons, target.iconKey)
		hasIcon = target.iconKey != "" || icon != nil
	case hoverDoor:
		hasIcon = true
	case hoverPlayer:
		if target.slot >= 0 && target.slot < len(p.visual.players) {
			pv := &p.visual.players[target.slot]
			icon = agentIconFrom(p.icons, pv.agentUUID)
			hasIcon = icon != nil
		}
	}
	textWidth := labelWidth(title, titleSize)
	if w := labelWidth(subtitle, subtitleSize); w > textWidth {
		textWidth = w
	}
	boxW := padX*2 + textWidth
	boxH := padY*2 + titleSize*1.25 + lineGap + subtitleSize*1.25
	iconSlot := float32(0)
	if hasIcon {
		iconSlot = iconSize + iconGap
		boxW += iconSlot
	}
	r := p.mapBounds
	if boxW > r.W-2*edgeInset {
		// A narrow canvas truncates the card's text rather than letting it paint
		// outside the map.
		boxW = r.W - 2*edgeInset
		maxText := boxW - padX*2 - iconSlot
		title = truncateToWidth(title, titleSize, maxText)
		subtitle = truncateToWidth(subtitle, subtitleSize, maxText)
	}
	if boxW <= 1 || boxH <= 1 {
		return
	}
	x := float64(p.hoverX) + 14
	// The card's top-left sits just above and right of the pointer, as
	// clampTipCoords places the WebView's card, and is kept inside the canvas.
	y := float64(p.hoverY) - 14
	minX, minY := float64(r.X)+float64(edgeInset), float64(r.Y)+float64(edgeInset)
	maxX := math.Max(minX, float64(r.X+r.W-edgeInset-boxW))
	maxY := math.Max(minY, float64(r.Y+r.H-edgeInset-boxH))
	box := ui.Rect{
		X: float32(clampFloat(x, minX, maxX)),
		Y: float32(clampFloat(y, minY, maxY)),
		W: boxW,
		H: boxH,
	}

	pt.Fill(box, ui.Hex(colorTooltipBG).Alpha(0.96), cardRadius)
	pt.Stroke(box, accent.Alpha(0.8), cardRadius, 1)
	// The accent stripe down the card's left edge, as the native player tooltip
	// had and the WebView's border accents.
	pt.Fill(ui.Rect{
		X: box.X + 2,
		Y: box.Y + 5,
		W: stripeWidth,
		H: box.H - 10,
	}, accent, 1)

	contentX := box.X + padX
	if hasIcon {
		iconBox := ui.Rect{
			X: contentX,
			Y: box.Y + (box.H-iconSize)/2,
			W: iconSize,
			H: iconSize,
		}
		switch {
		case target.kind == hoverDoor:
			drawDoorGlyph(pt, iconBox, accent)
		case icon != nil:
			pt.Image(icon, iconBox, ui.Contain)
		default:
			// A missing bitmap still holds the icon's slot: a dim dot in the
			// accent colour, like the badge's own fallback.
			fillCircle(pt, iconBox.X+iconBox.W/2, iconBox.Y+iconBox.H/2, iconBox.W*0.3, accent.Alpha(0.8))
		}
		contentX += iconSize + iconGap
	}
	pt.Text(contentX, box.Y+padY, title, titleSize, ui.Hex(colorTooltipTitle))
	pt.Text(contentX, box.Y+padY+titleSize*1.25+lineGap, subtitle, subtitleSize, ui.Hex(colorTooltipSub))
}

// truncateToWidth shortens s with an ellipsis until its estimated painted width
// fits maxW, for a tooltip card clipped by a narrow map canvas.
func truncateToWidth(s string, size, maxW float32) string {
	if maxW <= 0 {
		return ""
	}
	if labelWidth(s, size) <= maxW {
		return s
	}
	runes := []rune(s)
	for n := len(runes) - 1; n > 0; n-- {
		candidate := string(runes[:n]) + "…"
		if labelWidth(candidate, size) <= maxW {
			return candidate
		}
	}
	return "…"
}

// drawDoorGlyph paints a small door in box: a rounded rectangular leaf with a
// handle, the door tooltip card's icon in place of the WebView's missing icon.
func drawDoorGlyph(pt *ui.Painter, box ui.Rect, c ui.Color) {
	if box.W < 6 || box.H < 6 {
		return
	}
	leaf := ui.Rect{
		X: box.X + box.W*0.18,
		Y: box.Y + box.H*0.06,
		W: box.W * 0.58,
		H: box.H * 0.88,
	}
	pt.Stroke(leaf, c, 1.5, 1.4)
	dot := float32(math.Max(2, float64(box.W)*0.1))
	pt.Fill(ui.Rect{
		X: leaf.X + leaf.W*0.68,
		Y: leaf.Y + leaf.H*0.5,
		W: dot,
		H: dot,
	}, c, 1)
}

// mapCanvasDescription is the replay map region's accessible description
// (I-12): the floating ability, door or player card the canvas paints is not an
// element, so its title and subtitle are exposed here while it shows, and the
// keyboard inspection's card after it. With nothing hovered the region says
// what its keys do, so a screen-reader user knows the region is operable. It is
// AT-only copy (Element.Description), never painted on the map.
func (a *App) mapCanvasDescription(p *replaySession) string {
	if p == nil {
		return ""
	}
	if p.hover.kind != hoverNone {
		title := strings.TrimSpace(p.hover.title)
		subtitle := strings.TrimSpace(p.hover.subtitle)
		if title != "" {
			if subtitle != "" {
				return "ホバー中: " + title + "。" + subtitle
			}
			return "ホバー中: " + title
		}
	}
	if p.inspectActive {
		if target, ok := p.inspectionTarget(p.inspectSlot); ok {
			return "検査中: " + strings.TrimSpace(target.title) + "。" + strings.TrimSpace(target.subtitle)
		}
	}
	legend := ""
	if p.stratBoard == nil && p.visual != nil {
		legend = "凡例: " + mapLegendText(p.showVision()) + "。"
	}
	return legend + "マップ。Space で再生/一時停止、←→ でシーク、F / Shift+F で選手を検査、Esc で戻る。"
}
