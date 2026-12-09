package nativeui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
)

// teamPanelWidth is the width of the native HUD panel beside the map. It is
// fixed so the map keeps a stable square on resize, and scrolls when the
// window is too short for ten player rows.
const teamPanelWidth = 304

// killFeedWidth is the width of the kill feed at the map's top right: room for
// two 22 px portraits, the two clamped names and a weapon icon, within the
// WebView feed's 320 px cap.
const killFeedWidth = 340

// The player inspector rail's collapse and row art sizes, from
// src/components/PlayerInspector.tsx: a 28 px collapsed rail, a 26 px agent
// tile, an 11 px weapon/ability icon and 4 px charge dots. hudRowStripeHeight is
// the team stripe's height; the row grows past it when the player has effects
// or ability charges.
const (
	hudRailWidth          = 28
	hudAgentIconSize      = 26
	hudWeaponIconHeight   = 10
	hudWeaponIconMaxWidth = 26
	hudChargeIconSize     = 11
	hudChargeDotSize      = 4
	hudRowStripeHeight    = 40
)

// teamPanel is the native HUD: the WebView's player inspector rail. Both teams
// list defenders first, each player as a row with their agent icon, name,
// hp/shield bar and numbers, weapon icon + magazine ammo, kills/deaths/assists,
// ult points, money and the hover/focus ⓘ detail hint — plus the frame's
// status-effect chips and ability charges, and the carried spike badge (PLR-1).
// The rows use the same palette as the WebView's inspector, and the panel folds
// to a 28 px rail only when the user asks it to (PLR-2): the responsive scale
// never hides the scoreboard on its own (F-28).
func (a *App) teamPanel(c *ui.Context, p *replaySession) {
	if p != nil && p.stratBoard != nil {
		a.stratPalettePanel(c, p)
		return
	}
	if a.settings.hudCollapsed {
		a.hudRail(c)
		return
	}
	t := a.theme
	// The rows follow the same size-driven ladder as the top bar (RESP-3, one
	// 960 / 1100 / 1280 scale): the per-row secondary details give way before
	// the names and HP do, and the panel itself stays present at every width.
	ladder := topBarLadder(c)
	ui.Column(c).Width(teamPanelWidth).FillHeight().Padding(spaceS).Gap(spaceS).
		Background(ui.Hex(colorBGPanel)).Radius(8).Children(func() {
		a.hudPanelHeader(c)
		if p.visual == nil || len(p.visual.order) == 0 {
			ui.Text(c, "プレイヤー情報がありません").FontSize(fontSizeSmall).TextColor(t.TextMuted)
			if p.bundle != nil {
				ui.Text(c, "このリプレイにはプレイヤーの状態がありません").FontSize(fontSizeSmall).TextColor(t.TextMuted)
			}
			return
		}
		ui.Scroll(c).Grow(1).Scrollbars(true).Children(func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				a.teamSection(c, p, teamDefender, "DEF", defenderColor, ladder)
				a.teamSection(c, p, teamAttacker, "ATK", attackerColor, ladder)
			})
		})
	})
}

// hudPanelHeader is the expanded inspector's title row: プレイヤー詳細 and the
// button that folds the panel into the narrow rail.
func (a *App) hudPanelHeader(c *ui.Context) {
	t := a.theme
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(spaceS).Children(func() {
		ui.Text(c, "プレイヤー詳細").FontSize(fontSizeSmall).Bold().TextColor(t.Text)
		ui.Spacer(c)
		collapse := ui.Button(c.Key("hud-collapse"), "").Size(hitSize, hitSize).Padding(0).
			Label("プレイヤー詳細を折りたたむ").
			Tooltip("プレイヤー詳細を 28px のレールに折りたたむ（レールをクリックすると再表示）")
		collapse.Children(func() {
			ui.Icon(c, uiIconChevronLeft).Size(16, 16).TextColor(ui.Hex(colorTextMuted))
		})
		if collapse.Clicked() {
			a.setHUDCollapsed(true)
			c.Invalidate()
		}
	})
}

// setHUDCollapsed collapses or expands the inspector and persists the choice in
// the native app state, as the WebView remembers its manual inspector toggle.
func (a *App) setHUDCollapsed(collapsed bool) {
	a.settings.hudCollapsed = collapsed
	a.saveNativeState()
}

// hudRail is the collapsed inspector: the WebView's 28 px rail with a vertical
// 詳細 tab (the two glyphs stacked, as the CSS writing-mode lays them out).
// Clicking anywhere on the rail expands the panel again; it is a button to
// assistive technology, named by its Label. Only the user's own collapse gets
// here — the responsive scale no longer folds the panel automatically (F-28).
func (a *App) hudRail(c *ui.Context) {
	t := a.theme
	rail := ui.Column(c).Width(hudRailWidth).FillHeight().Padding(2, 0).Gap(spaceXS).
		AlignItems(ui.Center)
	background := ui.Hex(colorBGPanel)
	if rail.Hovered() {
		background = ui.Hex(colorBGCard)
	}
	rail.Background(background).Radius(8).
		Role(ui.RoleButton).
		Label("プレイヤー詳細を開く").
		Tooltip("プレイヤー詳細を開く（折りたたみを解除）").Children(func() {
		ui.Spacer(c)
		ui.Icon(c, uiIconChevronRight).Size(14, 14).TextColor(ui.Hex(colorGold))
		ui.Text(c, "詳").FontSize(fontSizeMeta).Bold().TextColor(t.TextMuted)
		ui.Text(c, "細").FontSize(fontSizeMeta).Bold().TextColor(t.TextMuted)
		ui.Spacer(c)
	})
	if rail.Clicked() {
		a.setHUDCollapsed(false)
		c.Invalidate()
	}
}

// teamSection is one team's header and player rows. The rows carry their own
// K/D/A, ult and money read-outs; the old column legend above them is gone.
func (a *App) teamSection(c *ui.Context, p *replaySession, team, title string, color ui.Color, ladder labelLadder) {
	t := a.theme
	slots := p.visual.slotsOfTeam(team)
	alive := 0
	for _, slot := range slots {
		if p.visual.players[slot].alive {
			alive++
		}
	}
	ui.Column(c).FillWidth().Gap(spaceXS).Role(ui.RoleGroup).Label(title + " チーム").Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(spaceS).Children(func() {
			ui.Box(c).Width(3).Height(12).Background(color).Radius(1.5)
			ui.Text(c, title).FontSize(fontSizeSmall).Bold().TextColor(color)
			ui.Textf(c, "%d 生存", alive).FontSize(fontSizeMeta).TextColor(t.TextMuted)
			ui.Spacer(c)
		})
		if len(slots) == 0 {
			ui.Text(c, "データなし").FontSize(fontSizeSmall).TextColor(t.TextMuted)
			return
		}
		for _, slot := range slots {
			a.playerRow(c, p, slot, ladder)
		}
	})
}

// playerRow is one player's HUD row, as PlayerInspector.tsx composes an
// inspector row: the agent tile (with the carried spike badge), the name and
// agent, the hp/shield bar and numbers, the weapon icon with its magazine ammo,
// K/D/A · ULT · money, the status-effect chips and the ability-charge icons with
// their charge dots. Hovering highlights the row and clicking it focuses the
// player on the map; double-clicking it (or Enter while the row has the keyboard
// focus) opens the player detail dialog, and a ⓘ hint appears on hover/focus
// instead of the ten 詳細 words the panel used to print (F-14).
//
// The row is a row to assistive technology, named by the player and their
// state and selected while the player is the focused one (A11Y-2); the same
// summary is its tooltip, so the details the narrow ladder hides (RESP-3) are
// still one hover away. It is deliberately not a leaf role: its own accessible
// name and the row's ⓘ hint stay in the accessibility tree.
func (a *App) playerRow(c *ui.Context, p *replaySession, slot int, ladder labelLadder) {
	t := a.theme
	pv := &p.visual.players[slot]
	focused := p.focusedSlot == slot

	row := ui.Row(c).FillWidth().Gap(spaceXS).Padding(spaceXS, spaceS).Radius(4).AlignItems(ui.Center).
		Role(ui.RoleRow).AccessSelected(focused).
		Focusable().
		KeyShortcuts(0, ui.KeyEnter).
		Label(playerRowLabel(pv)).
		Tooltip(playerRowLabel(pv))
	hovered := row.Hovered()
	background := ui.Transparent
	switch {
	case focused:
		background = ui.Hex(colorBGHover)
	case hovered:
		background = ui.Hex(colorBGCard)
	}

	team := teamColor(pv.team)
	nameColor := team
	if !pv.alive {
		nameColor = t.TextMuted
	}

	// Every bitmap the row paints is resolved from a cache (the app's agent
	// icon map and the kill feed's equippable art), so a playing replay never
	// decodes an image per frame.
	agentIcon := a.hudAgentIconBitmap(pv.agentUUID)
	equip := a.hudEquipCell(pv)

	row.Background(background)
	if focused {
		// A focusable row is a control, so its boundary carries the 3:1 control
		// token (F-26); the roving selection stays readable as a face.
		row.Border(1, controlBorder())
	}
	row.Children(func() {
		ui.Box(c).Width(3).Height(hudRowStripeHeight).Background(team.Alpha(0.9)).Radius(1.5)
		ui.Box(c).Width(hudAgentIconSize).Height(hudAgentIconSize).
			Draw(func(pt *ui.Painter, r ui.Rect) {
				paintHUDAgentTile(pt, r, agentIcon, agentInitials(pv.agentName),
					teamRingColor(pv.team), !pv.alive, pv.hasSpike)
			})
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			a.hudRowNameLine(c, pv, nameColor, ladder)
			ui.Box(c).FillWidth().Height(4).Radius(1).Draw(func(pt *ui.Painter, r ui.Rect) {
				drawRowHPBar(pt, r, pv)
			})
			a.hudRowWeaponLine(c, pv, equip, ladder, hovered || focused)
			a.hudRowStatsLine(c, pv, ladder)
			a.hudRowEffects(c, pv)
			a.hudRowCharges(c, pv)
		})
	})

	row.ContextMenu(func(m *ui.Menu) {
		if m.Item("プレイヤー詳細を開く").Chosen() {
			a.openPlayerDetail(slot)
			c.Invalidate()
		}
		if m.Item("フォーカス切替").Chosen() {
			if p.focusedSlot == slot {
				p.pendingFocus = focusNone
			} else {
				p.pendingFocus = slot
			}
			a.armInspection(p, p.pendingFocus)
			c.Invalidate()
		}
		if m.Item("名前を変更").Chosen() {
			a.openPlayerDetail(slot)
			c.Invalidate()
		}
	})

	if row.DoubleClicked() {
		// The row's direct gesture opens the detail dialog (F-14): one
		// mechanism instead of ten repeated 詳細 chips. A double click also
		// focuses the player first, as a single click would.
		p.pendingFocus = slot
		a.armInspection(p, slot)
		a.openPlayerDetail(slot)
		c.Invalidate()
		return
	}
	if row.Focused() && row.Shortcut(0, ui.KeyEnter) {
		// The keyboard route to the same dialog, from the focused row; the top
		// bar's プレイヤー button stays the always-available entry.
		a.openPlayerDetail(slot)
		c.Invalidate()
		return
	}
	if row.Clicked() {
		if focused {
			p.pendingFocus = focusNone
		} else {
			p.pendingFocus = slot
		}
		// A row click also arms the keyboard inspection on the player it
		// focused (or disarms it), so F continues from there.
		a.armInspection(p, p.pendingFocus)
		c.Invalidate()
	}
}

// playerRowLabel is a HUD row's name for assistive technology and its tooltip:
// the player, their team and agent, their HP, K/D/A, ult and money, as one line
// like the WebView inspector row's summary. It is what keeps a row's details
// discoverable when the narrow ladder hides them visually (RESP-3).
func playerRowLabel(pv *playerVisual) string {
	team := "DEF"
	if pv.team == teamAttacker {
		team = "ATK"
	}
	label := fmt.Sprintf("P%d %s（%s", pv.slot+1, pv.label, team)
	if pv.agentName != "" && pv.agentName != pv.label {
		label += " · " + pv.agentName
	}
	label += "）"
	if pv.alive {
		label += "HP " + hpNumbers(pv)
	} else {
		label += "脱落"
	}
	if pv.weapon != "" {
		label += " · " + pv.weapon
	}
	label += fmt.Sprintf(" · %d/%d/%d · U%d · %s",
		pv.kills, pv.deaths, pv.assists, pv.ult, formatMoney(pv.money))
	return label
}

// hudRowNameLine is a row's first line: the display name, the agent name when it
// differs, and the fallen-player mark for a dead player, as the WebView inspector
// row shows them. The English word DEAD is gone (F-39): a struck-through player
// disc carries the state, with 脱落 as its accessible name. A carried spike is
// already the badge painted on the agent tile, so it is not printed as a word
// here. The ladder hides the agent name below 1100 DIPs, keeping the player's own
// name (RESP-3); the row's Label still carries it.
func (a *App) hudRowNameLine(c *ui.Context, pv *playerVisual, nameColor ui.Color, ladder labelLadder) {
	t := a.theme
	ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
		ui.Text(c, truncateRunes(pv.label, 13)).FontSize(fontSizeMeta).Bold().TextColor(nameColor).
			SingleLine().Ellipsis("…").MaxWidth(120)
		if ladder != labelNarrow && pv.agentName != "" && pv.agentName != pv.label {
			ui.Text(c, truncateRunes(pv.agentName, 9)).FontSize(fontSizeMeta).TextColor(t.TextMuted).
				SingleLine().Ellipsis("…").MaxWidth(64)
		}
		ui.Spacer(c)
		if !pv.alive {
			ui.Icon(c, uiIconDead).Size(13, 13).TextColor(t.Danger).
				Role(ui.RoleImage).Label("脱落")
		}
	})
}

// hudRowWeaponLine is a row's weapon line: the weapon's icon, its name, the
// magazine ammo in parentheses and — while the row is hovered or keyboard
// focused — a 16 px ⓘ hint that the row opens the player detail dialog (F-14).
// Below 1100 DIPs the name gives way; the icon and the ammo stay, and the row's
// Label names the weapon (RESP-3).
func (a *App) hudRowWeaponLine(c *ui.Context, pv *playerVisual, equip feedCell, ladder labelLadder, showDetail bool) {
	t := a.theme
	ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
		if width, height := hudWeaponIconSize(equip); width > 0 && height > 0 {
			ui.Box(c).Width(width).Height(height).Draw(func(pt *ui.Painter, r ui.Rect) {
				paintHUDWeaponIcon(pt, r, equip)
			})
		}
		if ladder != labelNarrow {
			ui.Text(c, pv.weapon).FontSize(fontSizeMeta).TextColor(t.TextMuted).
				SingleLine().Ellipsis("…").MaxWidth(104)
		}
		if pv.hasMagAmmo {
			ui.Textf(c, "(%d)", pv.magAmmo).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		}
		ui.Spacer(c)
		// The ⓘ is a hint, not a second control: the row itself opens the
		// dialog on double click or Enter, and the hint carries the same
		// accessible name the deleted 詳細 button had (F-14, I-26).
		if showDetail {
			ui.Icon(c, uiIconInfo).Size(16, 16).TextColor(ui.Hex(colorTextMuted)).
				Role(ui.RoleImage).
				Label(fmt.Sprintf("P%d の詳細", pv.slot+1)).
				Tooltip(fmt.Sprintf("P%d の詳細を開く (ダブルクリック / Enter)", pv.slot+1))
		}
	})
}

// hudRowStatsLine is a row's HP / K/D/A / ULT / money line, as the native HUD
// has always shown it: HP with its shield and overheal, the K/D/A record, the
// ult points and the money. The ult and money read-outs are the row's secondary
// details: below 1100 DIPs the HP and K/D/A stay and they give way (RESP-3).
func (a *App) hudRowStatsLine(c *ui.Context, pv *playerVisual, ladder labelLadder) {
	t := a.theme
	ui.Row(c).FillWidth().Gap(spaceS).AlignItems(ui.Center).Children(func() {
		if pv.alive {
			hpColor := ui.Hex(colorBarHP)
			if pv.hp <= 25 {
				hpColor = ui.Hex(colorDanger)
			}
			ui.Textf(c, "HP %s", hpNumbers(pv)).FontSize(fontSizeMeta).TextColor(hpColor)
			ui.Textf(c, "%d/%d/%d", pv.kills, pv.deaths, pv.assists).
				FontSize(fontSizeMeta).TextColor(t.TextMuted)
			if ladder != labelNarrow {
				ui.Textf(c, "U%d", pv.ult).FontSize(fontSizeMeta).TextColor(t.TextMuted)
			}
			ui.Spacer(c)
			if ladder == labelNarrow {
				return
			}
			ui.Text(c, formatMoney(pv.money)).FontSize(fontSizeMeta).TextColor(t.TextMuted)
			return
		}
		ui.Textf(c, "%d/%d/%d", pv.kills, pv.deaths, pv.assists).
			FontSize(fontSizeMeta).TextColor(t.TextMuted)
		ui.Spacer(c)
		if ladder == labelNarrow {
			return
		}
		ui.Textf(c, "U%d", pv.ult).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		ui.Text(c, formatMoney(pv.money)).FontSize(fontSizeMeta).TextColor(t.TextMuted)
	})
}

// hudRowEffects is a row's status-effect chips (blind, vulnerable, ...), as
// PlayerInspector.tsx's pi-effect pills: at most three, in the warning color.
func (a *App) hudRowEffects(c *ui.Context, pv *playerVisual) {
	if len(pv.effectLabels) == 0 {
		return
	}
	ui.Row(c).FillWidth().Gap(spaceXS).Children(func() {
		for i := range pv.effectLabels {
			if i >= 3 {
				break
			}
			ui.Box(c).Padding(0, 4).Radius(3).
				Border(1, ui.Hex(colorWarn).Alpha(0.45)).
				Background(ui.Hex(colorWarn).Alpha(0.2)).Children(func() {
				ui.Text(c, truncateRunes(pv.effectLabels[i], 8)).
					FontSize(fontSizeMeta).TextColor(ui.Hex(colorWarn))
			})
		}
	})
}

// hudRowCharges is a row's ability-charge line: up to four charge icons with
// their charge dots, as PlayerInspector.tsx draws the inspector's ability
// charges (a 0-charge ability stays visible, dimmed, with one faint dot).
func (a *App) hudRowCharges(c *ui.Context, pv *playerVisual) {
	if len(pv.charges) == 0 {
		return
	}
	ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
		for i := range pv.charges {
			if i >= 4 {
				break
			}
			a.hudChargeChip(c, pv, &pv.charges[i])
		}
	})
}

// hudChargeChip is one ability charge: its icon (or the first two letters of its
// id when the art is missing) and up to three charge dots.
func (a *App) hudChargeChip(c *ui.Context, pv *playerVisual, charge *replay.AbilityCharge) {
	if charge == nil {
		return
	}
	t := a.theme
	icon := a.hudChargeIcon(pv.agentUUID, charge.ID)
	empty := charge.Charges <= 0
	ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
		if icon != nil {
			ui.Box(c).Width(hudChargeIconSize).Height(hudChargeIconSize).
				Draw(func(pt *ui.Painter, r ui.Rect) {
					pt.Image(icon, r, ui.Contain)
					if empty {
						pt.Fill(r, ui.Hex(colorBGDeep).Alpha(0.6), 0)
					}
				})
		} else {
			ui.Text(c, truncateRunes(strings.ToUpper(strings.TrimSpace(charge.ID)), 2)).
				FontSize(fontSizeMeta).TextColor(t.TextMuted)
		}
		dots := charge.Charges
		if dots < 1 {
			dots = 1
		}
		if dots > 3 {
			dots = 3
		}
		for d := 0; d < dots; d++ {
			dotColor := ui.Hex(colorText)
			if empty {
				dotColor = ui.Hex(colorTextMuted).Alpha(0.45)
			}
			ui.Box(c).Width(hudChargeDotSize).Height(hudChargeDotSize).
				Radius(hudChargeDotSize / 2).Background(dotColor)
		}
	})
}

// hudAgentIconBitmap returns the decoded agent icon the row's tile paints,
// through the app's agent-icon cache (one decode per agent, a remembered miss),
// initialising the cache maps a hand-built App in a test may lack.
func (a *App) hudAgentIconBitmap(agentUUID string) *ui.Bitmap {
	if a.icons == nil {
		a.icons = map[string]*ui.Bitmap{}
	}
	if a.iconMisses == nil {
		a.iconMisses = map[string]bool{}
	}
	return a.agentIcon(agentUUID)
}

// hudEquipCell resolves a player's weapon (or ability) icon through the kill
// feed's cached equippable art, so the HUD shares one decode per weapon with the
// feed and never reads an image per frame.
func (a *App) hudEquipCell(pv *playerVisual) feedCell {
	if pv == nil || strings.TrimSpace(pv.weaponRaw) == "" {
		return feedCell{}
	}
	art := a.killFeedArtCache()
	a.ensureFeedEquip(art, pv.weaponRaw, pv.agentUUID)
	return art.equipFor(pv.weaponRaw, pv.agentUUID)
}

// hudChargeIcon decodes an ability charge's icon once, through the same ability
// badge cache the map's ability art uses (abilityart.go). The charge id is
// matched against the agent's kit by name, as PlayerInspector.tsx matches a
// charge to its ability metadata.
func (a *App) hudChargeIcon(agentUUID, chargeID string) *ui.Bitmap {
	chargeID = strings.TrimSpace(chargeID)
	if a.meta == nil || agentUUID == "" || chargeID == "" {
		return nil
	}
	agent, ok := a.meta.AgentsByUuid[agentUUID]
	if !ok {
		return nil
	}
	path, ok := abilityIconPath(agent, chargeID)
	if !ok || strings.TrimSpace(path) == "" {
		return nil
	}
	if a.abilityIcons == nil {
		a.abilityIcons = map[string]*ui.Bitmap{}
	}
	if a.abilityIconMisses == nil {
		a.abilityIconMisses = map[string]bool{}
	}
	key := abilityArtKey(path, agentUUID, "", chargeID)
	a.ensureAbilityBitmap(a.abilityIcons, a.abilityIconMisses, key,
		path, agentUUID, "", chargeID)
	return abilityIconFrom(a.abilityIcons, key)
}

// hudWeaponIconSize is the box a row's weapon cell draws in: a small square for
// an ability icon or the spike glyph, and a 10 px-high strip as wide as the gun
// icon's aspect ratio (capped), like the inspector's object-fit: contain.
func hudWeaponIconSize(cell feedCell) (width, height float32) {
	switch cell.kind {
	case feedCellImage:
		if cell.bitmap == nil {
			return 0, 0
		}
		if cell.isAbility {
			return hudChargeIconSize, hudChargeIconSize
		}
		w, h := cell.bitmap.Size()
		if w <= 0 || h <= 0 {
			return 0, 0
		}
		height = hudWeaponIconHeight
		width = height * float32(w) / float32(h)
		if width > hudWeaponIconMaxWidth {
			width = hudWeaponIconMaxWidth
		}
		return width, height
	case feedCellSpike:
		return hudChargeIconSize, hudChargeIconSize
	}
	return 0, 0
}

// paintHUDWeaponIcon paints a row's weapon cell: the gun or ability icon as
// object-fit: contain, or the spike glyph.
func paintHUDWeaponIcon(pt *ui.Painter, r ui.Rect, cell feedCell) {
	switch cell.kind {
	case feedCellImage:
		if cell.bitmap != nil {
			pt.Image(cell.bitmap, r, ui.Contain)
		}
	case feedCellSpike:
		drawSpikeGlyph(pt, r.X+r.W/2, r.Y+r.H/2, r.W*0.45,
			ui.Hex(colorBarHP), ui.Hex(colorBGDeep))
	}
}

// paintHUDAgentTile paints a row's agent tile: the dark rounded tile, the clipped
// agent icon (or the agent's initials when its art is missing), a team-colored
// edge, the carried spike badge pinned to the top-left corner and, for a fallen
// player, the dimming wash the WebView row's opacity gives.
func paintHUDAgentTile(pt *ui.Painter, r ui.Rect, bm *ui.Bitmap, initials string,
	ring ui.Color, dead, hasSpike bool) {
	const radius = float32(4)
	pt.Fill(r, ui.Hex(colorBGHover), radius)
	if bm != nil {
		pt.Clip(r, radius, func() {
			pt.Image(bm, r, ui.FillBox)
		})
	} else if initials != "" {
		size := max(float32(9), min(float32(13), r.H*0.5))
		pt.Text(r.X+(r.W-labelWidth(initials, size))/2, r.Y+(r.H-size)/2,
			initials, size, ui.Hex(colorText))
	}
	pt.Stroke(r, ring.Alpha(0.75), radius, 1)
	if dead {
		pt.Fill(r, ui.Hex(colorBGDeep).Alpha(0.45), radius)
	}
	if hasSpike {
		// The carried spike, as PlayerInspector.tsx pins its 14 px badge to the
		// tile's top-left corner.
		sx, sy := r.X+1.5, r.Y+1.5
		srad := float32(6.5)
		fillCircle(pt, sx, sy, srad, ui.Hex(colorBGDeep).Alpha(0.95))
		strokeCircle(pt, sx, sy, srad, 1, ui.Hex(colorText).Alpha(0.45))
		drawSpikeGlyph(pt, sx, sy, srad*0.58, ui.Hex(colorText), ui.Hex(colorBGDeep))
	}
}

// drawRowHPBar paints a HUD row's hp/shield/overheal bar: white hp (red when
// low), blue shield and magenta overheal, in the theme's bar tokens.
func drawRowHPBar(pt *ui.Painter, r ui.Rect, pv *playerVisual) {
	if r.W <= 1 || r.H <= 0 {
		return
	}
	pt.Fill(r, ui.Hex(colorBGDeep).Alpha(0.8), 1)
	if !pv.alive {
		return
	}
	health, shields, bonus := hpBarSegments(pv.hp, pv.shield, pv.overheal)
	hpColor := ui.Hex(colorBarHP)
	if pv.hp <= 25 {
		hpColor = ui.Hex(colorDanger)
	}
	x := r.X
	segment := func(frac float32, c ui.Color) {
		if frac <= 0 {
			return
		}
		width := r.W * frac
		pt.Fill(ui.Rect{X: x, Y: r.Y, W: width, H: r.H}, c, 0.5)
		x += width
	}
	segment(health, hpColor)
	segment(shields, ui.Hex(colorBarShield))
	segment(bonus, ui.Hex(colorBarOverheal))
}

// killFeedOverlay is the kill feed: the latest kills, newest first, stacked at
// the top right of the map area as native rows. Each row draws the killer's
// agent killfeed portrait (a spike tile for a spike kill), the killer's name,
// the killing weapon's icon — a gun's kill-stream art, the ability's icon, the
// spike glyph or the 落下 fall label — the headshot/wallbang marks, the victim's
// name and the victim's mirrored portrait, as KillFeed.tsx composes its rows.
// A weapon whose art is missing falls back to its name, so a row is never
// blank; the 設定 dialog's キルフィード表示 toggle hides the whole feed.
func (a *App) killFeedOverlay(c *ui.Context, p *replaySession) {
	if !a.settings.layers.showKillFeed {
		return
	}
	if p.visual == nil || len(p.visual.feed) == 0 {
		return
	}
	t := a.theme
	art := a.killFeedArtCache()
	// The feed is a log of kills, and every row is one sentence a screen reader
	// can read: killer, weapon and victim with the kill marks. The rows were
	// loose text before (I-12).
	ui.Column(c).Absolute().Right(10).Top(10).Width(killFeedWidth).Gap(spaceXS).
		AlignItems(ui.Stretch).
		Role(ui.RoleLog).Label("キルフィード").
		Children(func() {
			for i := range p.visual.feed {
				row := &p.visual.feed[i]
				// The row's portraits and weapon icon are decoded once and cached
				// (killfeed.go), so a playing replay re-reads no image per frame.
				a.ensureFeedRow(art, row)
				killerColor := ui.Hex(colorGold)
				if row.killerTeam != "" {
					killerColor = teamColor(row.killerTeam)
				}
				victimColor := t.Text
				if row.victimTeam != "" {
					victimColor = teamColor(row.victimTeam)
				}
				weapon := row.weaponName()
				equip := art.equipFor(weapon, row.killerAgentUUID)
				killerCell := art.killerCell(row)
				victimPortrait := art.portraitFor(row.victimAgentUUID)

				// The key keeps a row's element identity across frames, so the
				// log reads a new kill once rather than re-announcing every row
				// each frame.
				key := killFeedRowKey{tMs: row.tMs, victim: row.victimName}
				ui.Row(c.Key(key)).FillWidth().Gap(spaceXS).Padding(spaceXS, spaceS).Radius(4).
					Background(ui.Hex(colorBGDeep).Alpha(0.9)).
					Border(1, decorativeBorder(0.18)).
					Role(ui.RoleArticle).Label(killFeedRowLabel(row)).
					AlignItems(ui.Center).Children(func() {
					switch killerCell.kind {
					case feedCellImage:
						feedPortraitTile(c, killerCell.bitmap, killerColor, false)
					case feedCellSpike:
						feedSpikeTile(c)
					}
					ui.Text(c, truncateRunes(row.killerName, 12)).FontSize(fontSizeMeta).Bold().
						TextColor(killerColor).SingleLine().Ellipsis("…").MaxWidth(feedNameMaxWidth)
					feedEquipCellWidget(c, equip)
					if equip.kind == feedCellNone {
						// No icon: the weapon's own name keeps the row readable.
						name := weapon
						if name == "" {
							name = "✦"
						}
						ui.Text(c, truncateRunes(name, 14)).FontSize(fontSizeMeta).TextColor(t.TextMuted).
							SingleLine().Ellipsis("…").MaxWidth(feedWeaponLabelMaxW)
					}
					// The two kill marks are SVG icons with accessible names, not
					// the WB / ⌖ text glyphs whose weight depended on the font
					// (F-39).
					if row.wallbang {
						ui.Icon(c, uiIconWallbang).Size(13, 13).TextColor(t.TextMuted).
							Role(ui.RoleImage).Label("壁貫通").Tooltip("壁貫通キル")
					}
					if row.headshot {
						ui.Icon(c, uiIconHeadshot).Size(13, 13).TextColor(ui.Hex(colorDanger)).
							Role(ui.RoleImage).Label("ヘッドショット").Tooltip("ヘッドショット")
					}
					ui.Text(c, "→").FontSize(fontSizeMeta).TextColor(t.TextMuted)
					ui.Text(c, truncateRunes(row.victimName, 12)).FontSize(fontSizeMeta).Bold().
						TextColor(victimColor).SingleLine().Ellipsis("…").MaxWidth(feedNameMaxWidth)
					if victimPortrait != nil {
						feedPortraitTile(c, victimPortrait, victimColor, true)
					}
				})
			}
		})
}

// killFeedRowKey is the element identity of one kill-feed row: the kill's
// timeline moment and its victim, which together name a row stably across
// frames (two kills at the same millisecond differ by victim).
type killFeedRowKey struct {
	tMs    int64
	victim string
}

// killFeedRowLabel is one kill feed row as a sentence for assistive technology:
// killer, weapon, victim and the kill marks, the same information the row's
// icons and names paint (I-12). It is a Label, never painted.
func killFeedRowLabel(row *feedRow) string {
	if row == nil {
		return ""
	}
	killer := strings.TrimSpace(row.killerName)
	victim := strings.TrimSpace(row.victimName)
	weapon := strings.TrimSpace(row.weaponName())
	if killer == "" {
		killer = "スパイク"
	}
	if victim == "" {
		victim = "不明な選手"
	}
	var label string
	if weapon == "" {
		label = fmt.Sprintf("%s が %s をキル", killer, victim)
	} else {
		label = fmt.Sprintf("%s が %s を %s でキル", killer, victim, weapon)
	}
	if row.headshot {
		label += "（ヘッドショット）"
	}
	if row.wallbang {
		label += "（壁貫通）"
	}
	return label
}

// feedPortraitTile adds a kill feed portrait to the row being built: the 22 px
// tile with its team border, its image decoded once by the art cache.
func feedPortraitTile(c *ui.Context, bm *ui.Bitmap, border ui.Color, flip bool) {
	if bm == nil {
		return
	}
	ui.Box(c).Width(feedPortraitSize).Height(feedPortraitSize).
		Draw(func(pt *ui.Painter, r ui.Rect) {
			paintFeedPortrait(pt, r, bm, border, flip, 1)
		})
}

// feedSpikeTile adds the spike glyph tile a spike kill shows instead of a
// killer portrait.
func feedSpikeTile(c *ui.Context) {
	ui.Box(c).Width(feedPortraitSize).Height(feedPortraitSize).
		Draw(func(pt *ui.Painter, r ui.Rect) {
			paintFeedSpikeTile(pt, r, 1)
		})
}

// feedEquipCellWidget adds a kill's weapon cell to the row being built: the gun
// or ability icon, the spike glyph or the 落下 fall label. A cell with no art
// adds nothing, and the row shows the weapon's name instead.
func feedEquipCellWidget(c *ui.Context, cell feedCell) {
	switch cell.kind {
	case feedCellImage:
		if cell.bitmap == nil {
			return
		}
		width, height := feedEquipBoxSize(cell.bitmap, cell.isAbility)
		if width <= 0 || height <= 0 {
			return
		}
		ui.Box(c).Width(width).Height(height).Draw(func(pt *ui.Painter, r ui.Rect) {
			paintFeedEquipCell(pt, r, cell, 1)
		})
	case feedCellSpike:
		ui.Box(c).Width(feedSpikeGlyphSize).Height(feedSpikeGlyphSize).
			Draw(func(pt *ui.Painter, r ui.Rect) {
				paintFeedEquipCell(pt, r, cell, 1)
			})
	case feedCellFall:
		ui.Box(c).Width(feedFallCellWidth).Height(feedFallFontSize + 6).
			Draw(func(pt *ui.Painter, r ui.Rect) {
				paintFeedEquipCell(pt, r, cell, 1)
			})
	}
}

// hpNumbers is the "100+50" hp/shield/overheal readout of the WebView HUD.
func hpNumbers(pv *playerVisual) string {
	var b strings.Builder
	b.WriteString(strconv.Itoa(pv.hp))
	if pv.shield > 0 {
		b.WriteByte('+')
		b.WriteString(strconv.Itoa(pv.shield))
	}
	if pv.overheal > 0 {
		b.WriteByte('+')
		b.WriteString(strconv.Itoa(pv.overheal))
	}
	return b.String()
}

// truncateRunes shortens a label to at most n runes, with an ellipsis.
func truncateRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	if n <= 1 {
		return string(runes[:n])
	}
	return string(runes[:n-1]) + "…"
}

// formatMoney is the HUD's money format.
func formatMoney(money int) string {
	return fmt.Sprintf("$%d", money)
}
