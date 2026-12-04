package nativeui

// The offscreen export renderer: it paints one export frame with the same map
// painters the interactive screen uses (draw.go, drawingview.go) plus the
// export-only HUD overlay. ui.Render draws headless, so the worker may call it
// off the UI thread; the snapshot it paints carries its own bitmaps, theme and
// drawings (see export.go).
//
// The overlay is the port of renderExportCompositeFrame in
// src/lib/exportRenderer.ts (EXP-11): a HUD band across the top with the ten
// player cards and the scoreboard (round, clock, spike site, phase word, the
// DEF/ATK scores with the user's team names swapped by the round's attacker
// side), the spike plant/defuse progress bar under it, the kill feed with its
// portraits at the map's top right, and the bottom-left title/round/speed pill
// (EXP-5). Everything it paints comes from the snapshot: the frame's visual
// state, the round's drawings and the snapshot's own bitmaps (agent icons, feed
// portraits and weapon cells), so the worker never touches interactive state.

import (
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// exportOverlayScale is the frame's pixel scale relative to 1280×720, which the
// HUD overlay's sizes are designed for: a 1920×1080 frame paints it 1.5× larger.
func exportOverlayScale(width int) float32 {
	s := float32(width) / 1280
	if s < 0.75 {
		s = 0.75
	}
	return s
}

// exportHUDBandHeight is React's hudH: the top HUD band is 66 px at 1280×720,
// rounded, and scales with the frame width.
func exportHUDBandHeight(k float32) float32 {
	return float32(math.Round(float64(66 * k)))
}

// exportMapBounds is the map canvas' box: React fits the map to the frame
// height minus the HUD band, so the burned-in band never covers the map. When
// the HUD is off the map keeps the whole frame.
func exportMapBounds(includeHUD bool, k float32, r ui.Rect) ui.Rect {
	if !includeHUD {
		return r
	}
	band := exportHUDBandHeight(k)
	return ui.Rect{X: r.X, Y: r.Y + band, W: r.W, H: r.H - band}
}

// renderExportFrame paints one export frame and returns it as an RGBA image of
// exactly the snapshot's size. It runs off the UI thread: everything it reads is
// the snapshot (which the UI thread captured and no longer touches) and the
// frame's own visual state.
func renderExportFrame(s *exportSnapshot, f *exportFrame) *image.RGBA {
	// The scene is the snapshot's own, reused frame to frame: only the per-frame
	// visual state and the round's drawings change.
	s.scene.visual = f.visual
	s.scene.annotations = f.annotations
	theme := s.theme
	return ui.Render(func(c *ui.Context) {
		c.SetTheme(theme)
		ui.Box(c).Fill().Children(func() {
			ui.Box(c).Fill().Draw(func(pt *ui.Painter, r ui.Rect) {
				paintExportFrame(s, f, pt, r)
			})
		})
	}, s.width, s.height, 1)
}

// paintExportPreview paints the dialog's live preview: the very frame
// renderExportFrame would export, drawn with the dialog's own painter at the
// preview box's size (EXP-2). The box is the frame's whole canvas, so the
// burned-in HUD keeps its proportions and the map keeps its aspect; only a
// translation is needed to put the frame's origin at the box's corner. It runs
// on the UI thread, where the preview's snapshot may share the screen's bitmaps.
func paintExportPreview(s *exportSnapshot, f *exportFrame, pt *ui.Painter, box ui.Rect) {
	if s == nil || f == nil || s.scene == nil || box.W < 2 || box.H < 2 {
		return
	}
	s.scene.visual = f.visual
	s.scene.annotations = f.annotations
	frame := ui.Rect{W: box.W, H: box.H}
	pt.Transform(ui.Translation(box.X, box.Y), 0, 0, func() {
		paintExportFrame(s, f, pt, frame)
	})
}

// paintExportFrame paints the replay screen's map area — dark background, fitted
// and rotated minimap, callout region names and site letters, ground volumes,
// doors, abilities, the spike marker, the round's death marks and the player
// icons with their hp bars — then the tactical drawings when enabled and the
// export HUD overlay.
func paintExportFrame(s *exportSnapshot, f *exportFrame, pt *ui.Painter, r ui.Rect) {
	scene := s.scene
	k := exportOverlayScale(s.width)
	// The map is fitted to the region below the HUD band when the band is on,
	// as renderExportCompositeFrame fits it to height - hudH; with the HUD off
	// it keeps the whole frame (the preview/old layout).
	scene.mapBounds = exportMapBounds(s.settings.includeHUD, k, r)
	// The replay screen's background: the WebView renderer's --bg-deep.
	pt.Fill(r, ui.Hex(colorBGDeep), 0)

	// The fitted minimap square, exactly as the replay screen lays it out.
	vp := newMapViewportZoom(scene.mapBounds, 1, 0, 0)
	ring := (&ui.Path{}).Circle(float32(vp.centerX), float32(vp.centerY), float32(vp.size*0.51))
	pt.StrokePath(ring, 1.25, ui.Hex(colorBorderDecorative).Alpha(0.16))

	switch {
	case scene.mapAsset == nil:
		// No map metadata: the overlay still identifies the replay.
	case scene.bitmap != nil:
		pt.Transform(ui.Rotation(float32(scene.rotation)), float32(vp.centerX), float32(vp.centerY), func() {
			pt.Image(scene.bitmap, vp.rect(), ui.FillBox)
		})
	default:
		pt.Fill(vp.rect(), ui.Hex(colorBGCard), 8)
	}

	drawCalloutSites(scene, pt, vp)
	if scene.mapAsset != nil && scene.visual != nil {
		drawGroundVolumes(scene, pt, vp)
		drawDoors(scene, pt, vp)
		drawAbilities(scene, pt, vp)
		// The ported WebView layers, in renderer.ts's order: cones, trails and
		// tracers above the abilities and under the spike and the icons.
		drawVisionCones(scene, pt, vp)
		drawMovementTrails(scene, pt, vp)
		drawShotTracers(scene, pt, vp)
		drawSpikeMarker(scene, pt, vp)
		drawDeathMarks(scene, pt, vp)
		drawPlayerIcons(scene, pt, vp)
	}
	// The tactical drawings sit above the icons, as on the replay screen.
	if s.settings.includeDrawings {
		drawTacticalLayer(scene, pt, vp)
	}
	drawScaleBar(scene, pt, vp, scene.mapBounds)
	if s.settings.includeKillFeed {
		paintExportKillFeed(s, f, pt, r)
	}
	if s.settings.includeHUD {
		paintExportHUD(s, f, pt, r)
	}
}

// exportCardAlign is which edge of a player card its agent icon sits on:
// defenders are left-aligned on the left of the band, attackers right-aligned
// on the right, as React's drawPlayerCard align argument.
type exportCardAlign int

const (
	exportCardLeft exportCardAlign = iota
	exportCardRight
)

// exportHUDGeometry is the top band's layout, measured exactly as
// renderExportCompositeFrame measures it: a 214 px scoreboard in the middle,
// five player cards on each side of it.
type exportHUDGeometry struct {
	k           float32
	bandH       float32
	pad         float32
	gapC        float32
	scoreboardW float32
	cardY       float32
	cardH       float32
	cardW       float32
	cardGap     float32
	halfW       float32
	rightStart  float32
}

// newExportHUDGeometry measures the HUD band for a frame width.
func newExportHUDGeometry(width int) exportHUDGeometry {
	k := exportOverlayScale(width)
	bandH := exportHUDBandHeight(k)
	pad := 8 * k
	gapC := 8 * k
	scoreboardW := 214 * k
	cardH := bandH - pad*1.5
	cardY := pad * 0.75
	halfW := (float32(width) - scoreboardW - 2*pad - 2*gapC) / 2
	cardGap := 4 * k
	cardW := (halfW - 4*cardGap) / 5
	return exportHUDGeometry{
		k:           k,
		bandH:       bandH,
		pad:         pad,
		gapC:        gapC,
		scoreboardW: scoreboardW,
		cardY:       cardY,
		cardH:       cardH,
		cardW:       cardW,
		cardGap:     cardGap,
		halfW:       halfW,
		rightStart:  pad + halfW + gapC + scoreboardW + gapC,
	}
}

// playerCard returns card i's box on the left or right side.
func (g exportHUDGeometry) playerCard(i int, align exportCardAlign) ui.Rect {
	x := g.pad + float32(i)*(g.cardW+g.cardGap)
	if align == exportCardRight {
		x = g.rightStart + float32(i)*(g.cardW+g.cardGap)
	}
	return ui.Rect{X: x, Y: g.cardY, W: g.cardW, H: g.cardH}
}

// scoreboard is the scoreboard's box between the two card rows.
func (g exportHUDGeometry) scoreboard() ui.Rect {
	return ui.Rect{X: g.pad + g.halfW + g.gapC, Y: g.cardY, W: g.scoreboardW, H: g.cardH}
}

// paintExportHUD paints the export overlay: the HUD band with the player cards
// and the scoreboard (EXP-11/EXP-9), the spike plant/defuse progress bar, and
// the bottom-left title/round/speed pill.
func paintExportHUD(s *exportSnapshot, f *exportFrame, pt *ui.Painter, r ui.Rect) {
	g := newExportHUDGeometry(s.width)
	// A dark band across the top, so the cards and score read over any map.
	pt.Fill(ui.Rect{X: 0, Y: 0, W: r.W, H: g.bandH}, ui.Hex(colorBGDeep).Alpha(0.97), 0)
	pt.Fill(ui.Rect{X: 0, Y: g.bandH - 1, W: r.W, H: 1}, ui.Hex(colorBorderDecorative).Alpha(0.2), 0)

	if f.visual != nil && g.cardW > 4*g.k {
		for i, slot := range f.visual.slotsOfTeam(teamDefender) {
			if i >= 5 {
				break
			}
			paintExportPlayerCard(s, f, pt, slot, g.playerCard(i, exportCardLeft), exportCardLeft, g.k)
		}
		for i, slot := range f.visual.slotsOfTeam(teamAttacker) {
			if i >= 5 {
				break
			}
			paintExportPlayerCard(s, f, pt, slot, g.playerCard(i, exportCardRight), exportCardRight, g.k)
		}
	}
	paintExportScoreboard(s, f, pt, g.scoreboard(), g.k)
	paintExportSpikeProgress(s, f, pt, r, g.k)
	paintExportPill(s, f, pt, r, g.k)
}

// exportScoreboardNames resolves the two names the scoreboard prints. The
// bundle's score columns hold the scores of the teams that started the match on
// defence and on attack, so the name beside state.scoreDefender is the
// defending side's: when the start-defence team is attacking this round
// (round.attackerStartTeam != "attacker"), the two names swap, exactly as
// React's drawScoreboard swaps them (EXP-9).
func exportScoreboardNames(s *exportSnapshot, f *exportFrame) (def, atk string) {
	if s != nil {
		def = strings.TrimSpace(s.settings.defName)
		atk = strings.TrimSpace(s.settings.atkName)
	}
	if f == nil || f.attackerStart != teamAttacker {
		def, atk = atk, def
	}
	if def == "" {
		def = "DEF"
	}
	if atk == "" {
		atk = "ATK"
	}
	return def, atk
}

// paintExportScoreboard paints the center scoreboard: the DEF/ATK scores in
// their team colours with the team names under them, the round number, the
// phase clock (with the spike glyph and plant site while the spike ticks) and
// the phase word — ROUND's counterpart of drawScoreboard in exportRenderer.ts.
func paintExportScoreboard(s *exportSnapshot, f *exportFrame, pt *ui.Painter, box ui.Rect, k float32) {
	if box.W <= 8*k || box.H <= 0 {
		return
	}
	pt.Fill(box, ui.Hex("#111a26"), 8*k)
	pt.Stroke(box, ui.Hex(colorBorderDecorative).Alpha(0.24), 8*k, 1)

	sideW := box.W * 0.31
	defName, atkName := exportScoreboardNames(s, f)
	drawSide := func(cx float32, score int, name string, scoreColor, nameColor ui.Color) {
		scoreSize := 24 * k
		scoreText := strconv.Itoa(score)
		pt.Text(cx-exportTextWidth(scoreText, scoreSize)/2, box.Y+box.H*0.56-scoreSize/2,
			scoreText, scoreSize, scoreColor)
		nameSize := 9.5 * k
		label := exportFitText(name, sideW-6*k, nameSize)
		pt.Text(cx-exportTextWidth(label, nameSize)/2, box.Y+box.H*0.84-nameSize/2,
			label, nameSize, nameColor)
	}
	drawSide(box.X+sideW/2+2*k, f.defScore, defName,
		ui.Hex(colorDefender), ui.Hex("#5eead4"))
	drawSide(box.X+box.W-sideW/2-2*k, f.atkScore, atkName,
		ui.Hex(colorAttacker), ui.Hex("#fda4af"))

	cx := box.X + box.W/2
	roundText := "ROUND " + strconv.Itoa(f.roundNumber)
	pt.Text(cx-exportTextWidth(roundText, 10*k)/2, box.Y+box.H*0.27-5*k,
		roundText, 10*k, ui.Hex(colorSlate))

	clock := f.clockText
	if clock == "" {
		clock = "--:--"
	}
	planted := f.spikePlanted()
	if planted {
		// The spike glyph, the clock and the plant site, as React lays them out
		// in one row.
		clockSize := 21 * k
		tw := exportTextWidth(clock, clockSize)
		iconR := 7 * k
		site := f.spikeSite()
		siteW := float32(0)
		siteSize := 11 * k
		if site != "" {
			siteW = exportTextWidth(site, siteSize) + 4*k
		}
		total := iconR*2 + 4*k + tw + siteW
		sx := cx - total/2
		drawSpikeGlyph(pt, sx+iconR, box.Y+box.H*0.56-7*k, iconR, ui.Hex(colorText), ui.Hex(colorBGDeep))
		sx += iconR*2 + 4*k
		pt.Text(sx, box.Y+box.H*0.56-clockSize/2, clock, clockSize, ui.Hex("#fca5a5"))
		if site != "" {
			pt.Text(sx+tw+4*k, box.Y+box.H*0.56-siteSize/2, site, siteSize, ui.Hex(colorSpikePlanted))
		}
	} else {
		clockSize := 21 * k
		pt.Text(cx-exportTextWidth(clock, clockSize)/2, box.Y+box.H*0.56-clockSize/2,
			clock, clockSize, ui.Hex(colorText))
	}

	phase, phaseColor := exportScoreboardPhase(f)
	phaseSize := 9 * k
	pt.Text(cx-exportTextWidth(phase, phaseSize)/2, box.Y+box.H*0.86-phaseSize/2,
		phase, phaseSize, phaseColor)
}

// exportScoreboardPhase is the scoreboard's phase word and colour, copying the
// phase pick of renderExportCompositeFrame's drawScoreboard.
func exportScoreboardPhase(f *exportFrame) (word string, color ui.Color) {
	planted := f.spikePlanted()
	switch {
	case f.roundPhase == "buy":
		return "BUY PHASE", ui.Hex(colorSpikeDefused)
	case planted:
		return "SPIKE PLANTED", ui.Hex(colorDanger)
	case f.visual != nil && f.visual.spike.status == "defused":
		return "DEFUSED", ui.Hex(colorSlate)
	case f.visual != nil && f.visual.spike.status == "exploded":
		return "DETONATED", ui.Hex(colorSlate)
	default:
		return "IN ROUND", ui.Hex(colorSlate)
	}
}

// spikeSite is the frame's plant site, or "" when the spike is not planted.
func (f *exportFrame) spikeSite() string {
	if f.visual == nil || !f.spikePlanted() {
		return ""
	}
	return f.visual.spike.site
}

// spikePlanted reports whether the frame's spike is ticking, for the overlay's
// planted marker.
func (f *exportFrame) spikePlanted() bool {
	return f.visual != nil && f.visual.spike.status == "planted"
}

// exportCardWeapon is the weapon picture a player card shows beside the hp: a
// decoded gun or ability icon, the spike glyph, the 落下 fall glyph, or the
// weapon's name when the snapshot has no art for it.
type exportCardWeapon struct {
	cell          feedCell
	label         string
	width, height float32
}

// exportCardWeaponFor resolves a card's weapon picture at the frame's scale,
// capped to maxW as React caps the card's weapon draw.
func exportCardWeaponFor(s *exportSnapshot, f *exportFrame, slot int, k, maxW float32) exportCardWeapon {
	weapon := ""
	if slot >= 0 && slot < len(f.weapons) {
		weapon = f.weapons[slot]
	}
	agentUUID := ""
	label := ""
	if f.visual != nil && slot >= 0 && slot < len(f.visual.players) {
		pv := &f.visual.players[slot]
		agentUUID = pv.agentUUID
		label = pv.weapon
	}
	if weapon == "" {
		weapon = label
	}
	cell := s.feedArt.equipFor(weapon, agentUUID)
	switch cell.kind {
	case feedCellImage:
		if cell.bitmap != nil {
			w, h := feedEquipBoxSize(cell.bitmap, cell.isAbility)
			if h > 0 {
				height := 11 * k
				if cell.isAbility {
					height = 13 * k
				}
				width := height * w / h
				if width > maxW {
					width = maxW
					height = height * maxW / (height * w / h)
					if height > 13*k {
						height = 13 * k
					}
				}
				return exportCardWeapon{cell: cell, width: width, height: height}
			}
		}
	case feedCellSpike:
		return exportCardWeapon{cell: cell, width: 13 * k, height: 13 * k}
	case feedCellFall:
		return exportCardWeapon{cell: cell, width: 42 * k, height: 16 * k}
	}
	// No art: the weapon's name, as React's text fallback.
	if label == "" {
		label = weaponLabel(weapon)
	}
	if label == "" {
		return exportCardWeapon{}
	}
	size := 9 * k
	text := exportFitText(label, maxW, size)
	return exportCardWeapon{label: text, width: exportTextWidth(text, size), height: size + 4*k}
}

// paintExportPlayerCard paints one burned-in player card, ported from
// drawPlayerCard in src/lib/exportRenderer.ts: the rounded dark card with its
// team accent strip, the agent icon (a bitmap the snapshot owns, dimmed for a
// dead player), the spike badge when the player carries it, the hp total (or
// DEAD), the weapon picture, the shield and hp bars and the name.
func paintExportPlayerCard(s *exportSnapshot, f *exportFrame, pt *ui.Painter, slot int, box ui.Rect, align exportCardAlign, k float32) {
	if f.visual == nil || slot < 0 || slot >= len(f.visual.players) {
		return
	}
	pv := &f.visual.players[slot]
	if !pv.present || box.W <= 8*k || box.H <= 6*k {
		return
	}
	alive := pv.alive
	accent := teamColor(pv.team)
	pad := 4 * k
	radius := 6 * k
	cardFill := ui.Hex(colorBGDeep).Alpha(0.92)
	cardStroke := ui.Hex(colorBorderDecorative).Alpha(0.22)
	if !alive {
		cardFill = ui.Hex(colorBGDeep).Alpha(0.55)
		cardStroke = ui.Hex(colorBorderDecorative).Alpha(0.1)
	}
	pt.Fill(box, cardFill, radius)
	pt.Stroke(box, cardStroke, radius, 1)
	strip := ui.Rect{X: box.X + 4*k, Y: box.Y + box.H - 3*k, W: box.W - 8*k, H: 2 * k}
	if alive {
		pt.Fill(strip, accent, 1)
	} else {
		pt.Fill(strip, ui.Hex(colorSlate).Alpha(0.3), 1)
	}

	// The agent icon: a rounded square at the card's outer edge.
	iconSize := box.H - 2*pad - 3*k
	if maxIcon := 30 * k; iconSize > maxIcon {
		iconSize = maxIcon
	}
	if iconSize < 4*k {
		iconSize = 4 * k
	}
	iconX := box.X + pad
	if align == exportCardRight {
		iconX = box.X + box.W - pad - iconSize
	}
	iconY := box.Y + (box.H-3*k-iconSize)/2
	tile := ui.Rect{X: iconX, Y: iconY, W: iconSize, H: iconSize}
	pt.Fill(tile, ui.Hex(colorBGHover), 4*k)
	if bm := s.scene.icons[pv.agentUUID]; bm != nil {
		pt.Clip(tile, 4*k, func() { pt.Image(bm, tile, ui.FillBox) })
		if !alive {
			// React grayscales a dead player's icon; the native painter has no
			// filter, so a dark wash reads as the same dimmed state.
			pt.Fill(tile, ui.Hex(colorBGDeep).Alpha(0.6), 4*k)
		}
	} else if initials := agentInitials(pv.agentName); initials != "" {
		size := 10 * k
		pt.Text(tile.X+(iconSize-exportTextWidth(initials, size))/2, tile.Y+(iconSize-size)/2,
			initials, size, ui.Hex(colorText))
	}
	if pv.hasSpike {
		br := 7 * k
		bx := iconX + iconSize - k
		if align == exportCardLeft {
			bx = iconX + k
		}
		by := iconY + k
		pt.FillPath((&ui.Path{}).Circle(bx, by, br), ui.Hex(colorBGDeep))
		pt.StrokePath((&ui.Path{}).Circle(bx, by, br), 1, ui.Hex(colorText).Alpha(0.45))
		drawSpikeGlyph(pt, bx, by, br*0.78, ui.Hex(colorText), ui.Hex(colorBGDeep))
	}
	if !alive {
		// The dead-state strike: a diagonal stroke across the card.
		strike := (&ui.Path{}).MoveTo(box.X+6*k, box.Y+box.H-7*k)
		strike.LineTo(box.X+box.W-6*k, box.Y+7*k)
		pt.StrokePath(strike, 1.5*k, ui.Hex(colorDanger).Alpha(0.55))
	}

	gap := 5 * k
	var tx0, tx1 float32
	if align == exportCardLeft {
		tx0 = iconX + iconSize + gap
		tx1 = box.X + box.W - pad
	} else {
		tx0 = box.X + pad
		tx1 = iconX - gap
	}
	tw := tx1 - tx0
	if tw < 10*k {
		tw = 10 * k
	}
	row1Y := box.Y + box.H*0.27

	totalHp := pv.hp + pv.shield + pv.overheal
	if totalHp > hudHPMax {
		totalHp = hudHPMax
	}
	hpText := strconv.Itoa(totalHp)
	hpColor := ui.Hex(colorBarHP)
	if !alive {
		hpText = "DEAD"
		hpColor = ui.Hex(colorSlate)
	} else if pv.hp <= 25 {
		hpColor = ui.Hex("#fca5a5")
	}
	hpSize := 12 * k
	hpW := exportTextWidth(hpText, hpSize)
	hpX := tx0
	if align == exportCardRight {
		hpX = tx1 - hpW
	}
	pt.Text(hpX, row1Y-hpSize/2, hpText, hpSize, hpColor)

	// The weapon picture sits on the far side of the hp number.
	weaponMaxW := tw - hpW - 6*k
	if weaponMaxW < 8*k {
		weaponMaxW = 8 * k
	}
	weapon := exportCardWeaponFor(s, f, slot, k, weaponMaxW)
	if weapon.width > 0 && weapon.height > 0 {
		wx := tx1 - weapon.width
		if align == exportCardRight {
			wx = tx0
		}
		cellBox := ui.Rect{X: wx, Y: row1Y - weapon.height/2, W: weapon.width, H: weapon.height}
		if weapon.label != "" {
			pt.Text(cellBox.X, cellBox.Y+(weapon.height-9*k)/2, weapon.label, 9*k, ui.Hex(colorSlate))
		} else {
			paintFeedEquipCell(pt, cellBox, weapon.cell, k)
		}
	}

	// The shield and hp bars, filling from the card's outer edge.
	barY := box.Y + box.H*0.5
	shieldPct := pv.shield + pv.overheal
	if shieldPct < 0 {
		shieldPct = 0
	}
	if shieldPct > 50 {
		shieldPct = 50
	}
	if shieldPct > 0 {
		shieldColor := ui.Hex(colorBarShield)
		if pv.overheal > 0 {
			shieldColor = ui.Hex(colorBarOverheal)
		}
		exportFillBar(pt, tx0, tx1, barY, 2*k, float32(shieldPct)/50, shieldColor, align == exportCardLeft)
	}
	hpPct := pv.hp
	if hpPct < 0 {
		hpPct = 0
	}
	if hpPct > 100 {
		hpPct = 100
	}
	healthColor := ui.Hex(colorBarHP)
	if pv.hp <= 25 {
		healthColor = ui.Hex("#ef4444")
	}
	exportFillBar(pt, tx0, tx1, barY+3*k, 3.5*k, float32(hpPct)/100, healthColor, align == exportCardLeft)

	// The name (the session's custom name when set, else the agent name).
	nameSize := 10 * k
	name := exportFitText(pv.label, tw, nameSize)
	nameX := tx0
	if align == exportCardRight {
		nameX = tx1 - exportTextWidth(name, nameSize)
	}
	pt.Text(nameX, box.Y+box.H*0.8-nameSize/2, name, nameSize, ui.Hex(colorSlate))
}

// exportFillBar paints one of a player card's bars: the dark track, then the
// coloured part from the left (or the right, for a right-aligned card) as
// drawPlayerCard's fillBar does.
func exportFillBar(pt *ui.Painter, x0, x1, y, h, frac float32, c ui.Color, left bool) {
	w := x1 - x0
	if w <= 0 || h <= 0 {
		return
	}
	pt.Fill(ui.Rect{X: x0, Y: y, W: w, H: h}, ui.Hex(colorBGDeep).Alpha(0.9), 0)
	fw := w * float32(clamp01(float64(frac)))
	if fw <= 0 {
		return
	}
	if left {
		pt.Fill(ui.Rect{X: x0, Y: y, W: fw, H: h}, c, 0)
		return
	}
	pt.Fill(ui.Rect{X: x1 - fw, Y: y, W: fw, H: h}, c, 0)
}

// exportSpikeProgressBounds is the centered plant/defuse progress box React
// draws at the top of the map region: 210×34 px at 1280×720, under the band.
func exportSpikeProgressBounds(width int, r ui.Rect) ui.Rect {
	k := exportOverlayScale(width)
	bw := 210 * k
	bh := 34 * k
	return ui.Rect{X: (r.W - bw) / 2, Y: exportHUDBandHeight(k) + 10*k, W: bw, H: bh}
}

// paintExportSpikeProgress paints the centered plant/defuse progress bar React
// draws inside the map region while the spike is being planted or defused: the
// actor's name, the action and the percent, over a filled track.
func paintExportSpikeProgress(s *exportSnapshot, f *exportFrame, pt *ui.Painter, r ui.Rect, k float32) {
	prog := f.spikeProgress
	if prog == nil || (prog.kind != "plant" && prog.kind != "defuse") {
		return
	}
	actor := ""
	if f.visual != nil && prog.slot >= 0 && prog.slot < len(f.visual.players) {
		actor = f.visual.players[prog.slot].label
	}
	box := exportSpikeProgressBounds(int(r.W), r)
	bw, bh := box.W, box.H
	color := ui.Hex(colorWarn)
	word := "PLANTING"
	if prog.kind == "defuse" {
		color = ui.Hex(colorSpikeDefused)
		word = "DEFUSING"
	}
	pt.Fill(box, ui.Hex(colorBGDeep).Alpha(0.94), 6*k)
	pt.Stroke(box, color, 6*k, 1)
	text := fmt.Sprintf("%s %s %d%%", strings.TrimSpace(actor), word,
		int(math.Round(clamp01(prog.progress)*100)))
	textSize := 11 * k
	pt.Text(box.X+(bw-exportTextWidth(text, textSize))/2, box.Y+7*k, text, textSize, ui.Hex(colorText))
	track := ui.Rect{X: box.X + 10*k, Y: box.Y + bh - 10*k, W: bw - 20*k, H: 4 * k}
	pt.Fill(track, ui.Hex(colorBGHover), 2*k)
	pt.Fill(ui.Rect{X: track.X, Y: track.Y, W: track.W * float32(clamp01(prog.progress)), H: track.H},
		color, 2*k)
}

// paintExportPill paints the bottom-left info pill: the title, the map name,
// the round and — as React's ExportMeta.speedLabel does — the export speed
// (EXP-5), so a 2× clip says so on screen.
func paintExportPill(s *exportSnapshot, f *exportFrame, pt *ui.Painter, r ui.Rect, k float32) {
	pill := exportPillText(s, f)
	if pill == "" || r.W <= 0 {
		return
	}
	textSize := 11 * k
	pw := exportTextWidth(pill, textSize) + 20*k
	if maxW := r.W * 0.6; pw > maxW {
		pw = maxW
	}
	ph := 24 * k
	box := ui.Rect{X: 12 * k, Y: r.H - ph - 12*k, W: pw, H: ph}
	pt.Fill(box, ui.Hex(colorBGDeep).Alpha(0.82), 6*k)
	pt.Stroke(box, ui.Hex(colorBorderDecorative).Alpha(0.24), 6*k, 1)
	label := exportFitText(pill, pw-20*k, textSize)
	pt.Text(box.X+10*k, box.Y+(ph-textSize)/2, label, textSize, ui.Hex("#e2e8f0"))
}

// exportPillText is the bottom-left pill's text: the replay title and the map
// name (when the title does not already carry it), the round and the burned-in
// speed label.
func exportPillText(s *exportSnapshot, f *exportFrame) string {
	var parts []string
	title := strings.TrimSpace(s.title)
	mapName := strings.TrimSpace(s.mapName)
	if title != "" {
		parts = append(parts, truncateRunes(title, 48))
	}
	if mapName != "" && mapName != title && !strings.Contains(title, mapName) {
		parts = append(parts, mapName)
	}
	if len(parts) == 0 {
		parts = append(parts, "replay")
	}
	parts = append(parts, "R"+strconv.Itoa(f.roundNumber))
	if speed := exportSpeedLabel(s.settings.speed); speed != "" {
		parts = append(parts, speed)
	}
	return strings.Join(parts, " · ")
}

// paintExportKillFeed paints the frame's recent kills at the overlay's top
// right, newest first, each on a dark pill: the killer's killfeed portrait (or
// the spike tile), the killer name in the team colour, the weapon's icon — a
// gun's kill-stream art, an ability icon, the spike glyph or the 落下 fall label
// — the WB/headshot marks, an arrow, the victim's name and the victim's mirrored
// portrait. It is the same row the interactive feed builds in hud.go; a weapon
// whose art the snapshot lacks falls back to its name, so a row is never blank.
func paintExportKillFeed(s *exportSnapshot, f *exportFrame, pt *ui.Painter, r ui.Rect) {
	if f.visual == nil || len(f.visual.feed) == 0 {
		return
	}
	k := exportOverlayScale(s.width)
	const maxRows = 5
	rows := f.visual.feed
	if len(rows) > maxRows {
		rows = rows[:maxRows]
	}
	rowH := feedRowHeight * k
	rowGap := 5 * k
	pad := 8 * k
	gap := 5 * k
	nameSize := 14 * k
	y := 96 * k // below the score band
	for i := range rows {
		row := &rows[i]
		killerCell := s.feedArt.killerCell(row)
		victimPortrait := s.feedArt.portraitFor(row.victimAgentUUID)
		equip := s.feedArt.equipFor(row.weaponName(), row.killerAgentUUID)

		killerColor := ui.Hex(colorGold)
		if row.killerTeam != "" {
			killerColor = teamColor(row.killerTeam)
		}
		victimColor := ui.Hex(colorText)
		if row.victimTeam != "" {
			victimColor = teamColor(row.victimTeam)
		}

		// Measure every piece before drawing, so the pill fits its row: the
		// portraits, the clamped names, the weapon cell (or its name), the
		// marks and the arrow.
		killerTile := float32(0)
		if killerCell.kind == feedCellImage || killerCell.kind == feedCellSpike {
			killerTile = feedPortraitSize * k
		}
		victimTile := float32(0)
		if victimPortrait != nil {
			victimTile = feedPortraitSize * k
		}
		killerName := truncateRunes(row.killerName, 14)
		killerNameW := exportTextWidth(killerName, nameSize)
		victimName := truncateRunes(row.victimName, 14)
		victimNameW := exportTextWidth(victimName, nameSize)
		weaponLabel := ""
		weaponW := feedCellWidth(equip) * k
		weaponH := feedWeaponIconHeight * k
		switch equip.kind {
		case feedCellNone:
			weaponLabel = row.weaponName()
			if weaponLabel == "" {
				weaponLabel = "✦"
			}
			weaponLabel = truncateRunes(weaponLabel, 14)
			weaponW = exportTextWidth(weaponLabel, 11*k)
		case feedCellImage:
			if _, h := feedEquipBoxSize(equip.bitmap, equip.isAbility); h > 0 {
				weaponH = h * k
			}
		case feedCellFall:
			weaponH = (feedFallFontSize + 6) * k
		}
		wbW := float32(0)
		if row.wallbang {
			wbW = exportTextWidth("WB", 9*k)
		}
		hsW := float32(0)
		if row.headshot {
			hsW = exportTextWidth("⌖", 11*k)
		}
		arrowW := exportTextWidth("→", 12*k)

		pieces := 1 // the two names and the arrow are always drawn
		width := 2*pad + killerNameW + arrowW + victimNameW
		add := func(w float32) {
			if w <= 0 {
				return
			}
			width += w
			pieces++
		}
		add(killerTile)
		add(weaponW)
		add(wbW)
		add(hsW)
		add(victimTile)
		width += gap * float32(pieces-1)

		box := ui.Rect{X: r.W - 20*k - width, Y: y, W: width, H: rowH}
		if box.X < 4*k {
			box.X = 4 * k
		}
		pt.Fill(box, ui.Hex(colorBGDeep).Alpha(0.8), 5*k)
		pt.Stroke(box, ui.Hex(colorBorderDecorative).Alpha(0.2), 5*k, 1)

		x := box.X + pad
		advance := func(w float32) {
			x += w + gap
		}
		if killerTile > 0 {
			tile := ui.Rect{X: x, Y: box.Y + (rowH-killerTile)/2, W: killerTile, H: killerTile}
			switch killerCell.kind {
			case feedCellImage:
				paintFeedPortrait(pt, tile, killerCell.bitmap, killerColor, false, k)
			case feedCellSpike:
				paintFeedSpikeTile(pt, tile, k)
			}
			advance(killerTile)
		}
		pt.Text(x, box.Y+(rowH-nameSize)/2, killerName, nameSize, killerColor)
		advance(killerNameW)
		if equip.kind == feedCellNone {
			pt.Text(x, box.Y+(rowH-11*k)/2, weaponLabel, 11*k, ui.Hex(colorTextMuted))
		} else {
			cell := ui.Rect{X: x, Y: box.Y + (rowH-weaponH)/2, W: weaponW, H: weaponH}
			paintFeedEquipCell(pt, cell, equip, k)
		}
		advance(weaponW)
		if wbW > 0 {
			pt.Text(x, box.Y+(rowH-9*k)/2, "WB", 9*k, ui.Hex(colorTextMuted))
			advance(wbW)
		}
		if hsW > 0 {
			pt.Text(x, box.Y+(rowH-11*k)/2, "⌖", 11*k, ui.Hex(colorDanger))
			advance(hsW)
		}
		pt.Text(x, box.Y+(rowH-12*k)/2, "→", 12*k, ui.Hex(colorTextMuted))
		advance(arrowW)
		pt.Text(x, box.Y+(rowH-nameSize)/2, victimName, nameSize, victimColor)
		advance(victimNameW)
		if victimTile > 0 {
			tile := ui.Rect{X: x, Y: box.Y + (rowH-victimTile)/2, W: victimTile, H: victimTile}
			paintFeedPortrait(pt, tile, victimPortrait, victimColor, true, k)
		}
		y += rowH + rowGap
	}
}

// exportFitText shortens a label with an ellipsis until it fits maxW at size,
// React's fitText for the cards and the pill. A half-pixel of slack keeps a
// rounded box width (a width computed as "text + padding" and then subtracting
// the padding again) from clipping the label's last character.
func exportFitText(s string, maxW, size float32) string {
	if maxW <= 4 || size <= 0 {
		return ""
	}
	if exportTextWidth(s, size) <= maxW+0.5 {
		return s
	}
	runes := []rune(s)
	for len(runes) > 1 && exportTextWidth(string(runes)+"…", size) > maxW {
		runes = runes[:len(runes)-1]
	}
	return string(runes) + "…"
}

// exportTextWidth estimates a painted line's width. The painter has no public
// text measurement, and the overlay only needs widths for right alignment and
// pill backgrounds; this is the map labels' own estimate (draw.go's labelWidth:
// 0.62 em for ASCII, 1 em for wide runes).
func exportTextWidth(s string, size float32) float32 {
	return labelWidth(s, size)
}
