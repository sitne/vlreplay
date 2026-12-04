package nativeui

// The player detail dialog: every field the WebView's PlayerInspector shows for
// the focused player — the agent icon, the display and agent names, the side, the
// hp/shield/overheal bar, the weapon and its magazine, money, ult points, K/D/A,
// the ability charges, the live status effects, the spike and, for a dead player,
// where and when they fell — plus the inline custom display-name editor and a
// team switch row for the other nine players.
//
// It is opened by double-clicking a HUD row (or Enter on the focused row), by
// double-clicking a player icon on the map, and by the プレイヤー button in the
// replay top bar (which opens the last focused player, or the first alive one).
// The content is
// rebuilt every frame from the prepared frame visual, so it tracks the playhead
// without pausing; the custom names live in SessionData.CustomNames, keyed by the
// player subject, and the HUD, the map tooltip and the kill feed read them
// through the session's merged name map (see replaySession.refreshNames).

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

// playerDetailState is the player dialog's state: whether it is open, the slot it
// shows, the custom-name draft and the subject the draft belongs to (changing
// players reloads the draft), its scroll position and the last save notice.
type playerDetailState struct {
	open   bool
	slot   int
	notice string

	nameDraft string
	subject   string
	scroll    ui.ScrollState
}

// playerKey identifies a widget of the player dialog and of the HUD's 詳細
// buttons, so each slot's controls have their own element identity.
type playerKey struct {
	slot   int
	action string
}

// SetPlayerDetailOpen opens the player detail dialog for the last focused player
// (or the first alive one) and closes it when open is false. It is exported so a
// startup flag or the desktop integration can open it without a click.
func (a *App) SetPlayerDetailOpen(open bool) {
	if !open {
		a.player.open = false
		return
	}
	if a.rep == nil {
		return
	}
	if a.rep.visual == nil {
		// The startup flag runs before the first frame has prepared the player
		// visuals; resolve the default player after prepare (resolvePlayerDetail).
		a.player.open = true
		a.player.slot = focusNone
		a.player.subject = "\x00"
		a.player.notice = ""
		return
	}
	a.openPlayerDetail(focusNone)
}

// resolvePlayerDetail gives a dialog opened before the first frame (a startup
// flag) its default player once the frame's visuals exist.
func (a *App) resolvePlayerDetail() {
	if !a.player.open || a.rep == nil || a.rep.visual == nil {
		return
	}
	if a.player.slot >= 0 && a.player.slot < len(a.rep.visual.players) && a.rep.visual.players[a.player.slot].present {
		return
	}
	slot := a.defaultPlayerDetailSlot(a.rep)
	if slot < 0 {
		return
	}
	a.player.slot = slot
	a.player.subject = "\x00"
	a.lastPlayerSlot = slot
}

// openPlayerDetail opens the player dialog on slot, or on the dialog's default
// player for slot < 0 (the last focused one, else the first alive one). Opening it
// lowers the other dialogs, since only one shows at a time.
func (a *App) openPlayerDetail(slot int) {
	p := a.rep
	if p == nil || p.visual == nil {
		return
	}
	if slot < 0 || slot >= len(p.visual.players) || !p.visual.players[slot].present {
		slot = a.defaultPlayerDetailSlot(p)
	}
	if slot < 0 {
		return
	}
	if !a.player.open {
		a.player.scroll = ui.ScrollState{}
	}
	a.player.open = true
	a.player.slot = slot
	a.player.notice = ""
	// Load the draft for the new player on the next build.
	a.player.subject = "\x00"
	a.lastPlayerSlot = slot
	a.help.open = false
	a.settingsPane.open = false
	a.picker.open = false
	a.pickerDismissed()
}

// defaultPlayerDetailSlot is the player the dialog shows when no slot was given:
// the last one focused, else the first alive player, else the first one present.
func (a *App) defaultPlayerDetailSlot(p *replaySession) int {
	if p == nil || p.visual == nil {
		return -1
	}
	if slot := a.lastPlayerSlot; slot >= 0 && slot < len(p.visual.players) && p.visual.players[slot].present {
		return slot
	}
	for _, slot := range p.visual.order {
		if p.visual.players[slot].alive {
			return slot
		}
	}
	if len(p.visual.order) > 0 {
		return p.visual.order[0]
	}
	return -1
}

// playerDetailSlot is the slot the dialog can show now, or -1 when the frame has
// no players (an unreadable replay, or a frame whose roster is empty).
func (a *App) playerDetailSlot(p *replaySession) int {
	if p == nil || p.visual == nil {
		return focusNone
	}
	if a.player.slot < 0 || a.player.slot >= len(p.visual.players) || !p.visual.players[a.player.slot].present {
		return a.defaultPlayerDetailSlot(p)
	}
	return a.player.slot
}

// playerDetailModal builds the プレイヤー詳細 dialog while it is open.
func (a *App) playerDetailModal(c *ui.Context) {
	if !a.player.open {
		return
	}
	p := a.rep
	if p == nil {
		a.player.open = false
		return
	}
	appModal(c, &a.player.open, func() {
		w, h := c.Size()
		panelW, bodyH := dialogSize(w, h, playerMaxWidth)
		ui.Column(c).Width(panelW).Gap(8).Children(func() {
			a.dialogHeader(c, "player-close", "プレイヤー詳細", "",
				func() { a.player.open = false })
			dialogBody(c, bodyH, &a.player.scroll, func() {
				slot := a.playerDetailSlot(p)
				if slot < 0 {
					ui.Text(c, "プレイヤー情報がありません").FontSize(fontSizeMeta).TextColor(ui.Hex(colorTextMuted))
					return
				}
				a.playerDetailBody(c, p, slot)
			})
		})
	})
}

// playerDetailBody builds the dialog's content for one player.
func (a *App) playerDetailBody(c *ui.Context, p *replaySession, slot int) {
	pv := &p.visual.players[slot]
	a.playerLoadDraft(p, pv)
	a.playerIdentity(c, pv)
	a.playerNameEditor(c, p, pv)
	if a.player.notice != "" {
		ui.Text(c, a.player.notice).FontSize(fontSizeSmall).TextColor(ui.Hex(colorDefender)).FillWidth()
	}
	dividerLine(c)
	a.playerStats(c, p, pv)
	dividerLine(c)
	a.playerAbilities(c, pv)
	a.playerEffects(c, pv)
	dividerLine(c)
	a.playerTeamSwitch(c, p, slot)
}

// playerLoadDraft reloads the custom-name draft when the dialog switches player:
// the draft starts as the player's saved custom name, empty when there is none.
func (a *App) playerLoadDraft(p *replaySession, pv *playerVisual) {
	subject := strings.TrimSpace(pv.subject)
	if a.player.subject == subject {
		return
	}
	a.player.subject = subject
	a.player.nameDraft = ""
	if subject == "" {
		return
	}
	a.player.nameDraft = strings.TrimSpace(p.sess.CustomNames[subject])
}

// playerIdentity is the identity card: the agent icon in the team color, the
// display name and the agent name, the side and whether the player is alive.
func (a *App) playerIdentity(c *ui.Context, pv *playerVisual) {
	t := a.theme
	team := teamColor(pv.team)
	teamLabel, teamColorValue := "DEF", defenderColor
	if pv.team == teamAttacker {
		teamLabel, teamColorValue = "ATK", attackerColor
	}
	ui.Row(c).FillWidth().Gap(spaceS).AlignItems(ui.Center).Children(func() {
		if bm := a.agentIcon(pv.agentUUID); bm != nil {
			ui.Image(c, bm).Width(42).Height(42).Fit(ui.Cover).Radius(6).
				Background(ui.Hex(colorBGDeep))
		} else {
			ui.Box(c).Width(42).Height(42).Radius(6).Background(ui.Hex(colorBGCard)).
				Border(1, team.Alpha(0.5)).Children(func() {
				ui.Text(c, agentInitials(pv.agentName)).FontSize(fontSizeTitle).Bold().
					TextColor(ui.Hex(colorText))
			})
		}
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Text(c, pv.label).FontSize(fontSizeTitle).Bold().
				TextColor(boolColor(pv.alive, team, t.TextMuted))
			ui.Text(c, "エージェント: "+dashIfEmpty(pv.agentName)).FontSize(fontSizeMeta).
				TextColor(t.TextMuted)
			ui.Row(c).Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				ui.Text(c, teamLabel).FontSize(fontSizeMeta).Bold().TextColor(teamColorValue)
				if pv.alive {
					ui.Text(c, "生存").FontSize(fontSizeMeta).Bold().TextColor(ui.Hex(colorDefender))
				} else {
					ui.Text(c, "脱落").FontSize(fontSizeMeta).Bold().TextColor(t.Danger)
				}
				if pv.hasSpike {
					ui.Text(c, "SPIKE 所持").FontSize(fontSizeMeta).Bold().TextColor(ui.Hex(colorGold))
				}
			})
		})
	})
}

// boolColor returns c when on, else fallback.
func boolColor(on bool, c, fallback ui.Color) ui.Color {
	if on {
		return c
	}
	return fallback
}

// playerNameEditor is the inline custom display-name editor: a text field that
// commits on Enter or blur and cancels on Escape, exactly like the replay
// title editor (F-17), storing into SessionData.CustomNames (an empty name
// deletes the entry, so the HUD falls back to the agent name). The old 保存 and
// リセット buttons and their two-sentence hint are gone: the ✕ in the field's
// trailing slot is the one clear action, and the keyboard rules live in the
// field's tooltip.
func (a *App) playerNameEditor(c *ui.Context, p *replaySession, pv *playerVisual) {
	subject := strings.TrimSpace(pv.subject)
	if subject == "" {
		dialogHint(c, "この選手には識別子がないため、表示名を編集できません。")
		return
	}
	ui.Text(c, "表示名 (カスタム名)").FontSize(fontSizeSmall).Bold().TextColor(ui.Hex(colorAccent))
	ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
		input := ui.TextInput(c, &a.player.nameDraft).Grow(1).MaxLength(40).
			Label("表示名").Placeholder(pv.label).
			Tooltip("Enter またはフォーカスを外すと保存 / Esc で取消（空にするとエージェント名に戻ります）")
		// The field's Escape cancels the edit, ahead of the dialog's own Escape:
		// the focused input's shortcut is routed before the modal's overlay key.
		switch {
		case input.Shortcut(0, ui.KeyEscape):
			a.player.nameDraft = strings.TrimSpace(p.sess.CustomNames[subject])
			c.Invalidate()
		case input.Submitted():
			a.commitPlayerCustomName(p, subject)
			c.Invalidate()
		case input.FocusLeft():
			a.commitPlayerCustomName(p, subject)
			c.Invalidate()
		}
		clear := ui.Button(c.Key(playerKey{pv.slot, "name-clear"}), "").Size(hitSize, hitSize).Padding(0).
			Label("カスタム名を消してエージェント名に戻す").
			Tooltip("カスタム名を消してエージェント名に戻す")
		clear.Children(func() {
			ui.Icon(c, uiIconClose).Size(14, 14).TextColor(ui.Hex(colorTextMuted))
		})
		if clear.Clicked() {
			a.player.nameDraft = ""
			a.setPlayerCustomName(p, subject, "")
			c.Invalidate()
		}
	})
}

// commitPlayerCustomName saves the current draft, as the title editor's commit
// does on Enter and blur; an unchanged draft writes nothing.
func (a *App) commitPlayerCustomName(p *replaySession, subject string) {
	if p == nil || subject == "" {
		return
	}
	name := strings.TrimSpace(a.player.nameDraft)
	if name == strings.TrimSpace(p.sess.CustomNames[subject]) {
		return
	}
	a.setPlayerCustomName(p, subject, name)
}

// setPlayerCustomName stores (or with an empty name removes) a player's custom
// display name, saves the replay session and refreshes the frame's labels.
func (a *App) setPlayerCustomName(p *replaySession, subject, name string) {
	if p == nil || subject == "" {
		return
	}
	name = strings.TrimSpace(name)
	if name == "" {
		delete(p.sess.CustomNames, subject)
	} else {
		if p.sess.CustomNames == nil {
			p.sess.CustomNames = map[string]string{}
		}
		p.sess.CustomNames[subject] = name
	}
	p.refreshNames()
	p.invalidateFrame()
	a.saveSession(p)
	if name == "" {
		a.player.notice = "表示名をリセットしました"
	} else {
		a.player.notice = "表示名を保存しました"
	}
}

// playerStats is the read-out grid: hp/shield/overheal with their bar, the weapon
// and magazine, money, ult points, K/D/A, the spike and — for a dead player — the
// death time and position.
func (a *App) playerStats(c *ui.Context, p *replaySession, pv *playerVisual) {
	ui.Text(c, "ステータス").FontSize(fontSizeSmall).Bold().TextColor(ui.Hex(colorAccent))
	ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
		if pv.alive {
			hpColor := ui.Hex(colorBarHP)
			if pv.hp <= 25 {
				hpColor = ui.Hex(colorDanger)
			}
			ui.Textf(c, "HP %s", hpNumbers(pv)).FontSize(fontSizeSmall).Bold().TextColor(hpColor)
		} else {
			ui.Text(c, "脱落").FontSize(fontSizeSmall).Bold().TextColor(ui.Hex(colorDanger))
		}
		ui.Spacer(c)
		ui.Text(c, "K/D/A "+fmt.Sprintf("%d/%d/%d", pv.kills, pv.deaths, pv.assists)).
			FontSize(fontSizeMeta).TextColor(ui.Hex(colorTextMuted))
	})
	ui.Box(c).FillWidth().Height(10).Radius(3).Draw(func(pt *ui.Painter, r ui.Rect) {
		drawRowHPBar(pt, r, pv)
	})
	a.playerStatRow(c, "武器", weaponDetailLabel(pv))
	a.playerStatRow(c, "所持金", formatMoney(pv.money))
	a.playerStatRow(c, "ULT ポイント", fmt.Sprintf("%d", pv.ult))
	a.playerStatRow(c, "スパイク", spikeDetailLabel(pv))
	if !pv.alive {
		a.playerStatRow(c, "死亡時刻", deathTimeLabel(p, pv))
		a.playerStatRow(c, "死亡位置", deathPosLabel(pv))
	}
}

// weaponDetailLabel is the weapon line: its name and, when the bundle reports a
// magazine, the rounds left in it.
func weaponDetailLabel(pv *playerVisual) string {
	weapon := strings.TrimSpace(pv.weapon)
	if weapon == "" {
		weapon = "—"
	}
	if pv.hasMagAmmo {
		return fmt.Sprintf("%s（マガジン %d 発）", weapon, pv.magAmmo)
	}
	return weapon
}

// spikeDetailLabel is whether the player carries the spike.
func spikeDetailLabel(pv *playerVisual) string {
	if pv.hasSpike {
		return "所持"
	}
	return "—"
}

// deathTimeLabel is when a dead player fell, as the round's own clock.
func deathTimeLabel(p *replaySession, pv *playerVisual) string {
	if !pv.hasDeathMs {
		return "—"
	}
	return fmt.Sprintf("R%d · %s", p.roundNumber, p.deathClock(pv.deathMs))
}

// deathPosLabel is where a dead player fell, in the replay's world coordinates.
func deathPosLabel(pv *playerVisual) string {
	if !pv.hasDeath {
		return "—"
	}
	return fmt.Sprintf("X %.0f / Y %.0f (ワールド座標 cm)", pv.deathX, pv.deathY)
}

// playerStatRow is one label/value line of the stats grid.
func (a *App) playerStatRow(c *ui.Context, label, value string) {
	ui.Row(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, label).FontSize(fontSizeMeta).TextColor(ui.Hex(colorTextMuted)).Width(92)
		ui.Text(c, value).FontSize(fontSizeMeta).TextColor(ui.Hex(colorText)).Grow(1)
	})
}

// playerAbilities lists the player's ability charges: the ability's icon and
// ×n (F-16), resolved through the same hudChargeIcon the HUD one panel away
// uses, so the dialog no longer prints the producer's raw slugs when art exists.
// The slug stays as the fallback and in the accessible label/tooltip, so the
// information is never lost. A 0-charge ability stays visible, dimmed.
func (a *App) playerAbilities(c *ui.Context, pv *playerVisual) {
	ui.Text(c, "アビリティ残数").FontSize(fontSizeSmall).Bold().TextColor(ui.Hex(colorAccent))
	if len(pv.charges) == 0 {
		dialogHint(c, "なし")
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(spaceXS).Children(func() {
		for _, charge := range pv.charges {
			label := fmt.Sprintf("%s ×%d", charge.ID, charge.Charges)
			color := ui.Hex(colorText)
			if charge.Charges <= 0 {
				color = ui.Hex(colorTextMuted)
			}
			icon := a.hudChargeIcon(pv.agentUUID, charge.ID)
			chip := ui.Row(c).Gap(spaceXS).Padding(2, spaceS).Radius(3).AlignItems(ui.Center).
				Background(ui.Hex(colorBGCard)).
				Role(ui.RoleGroup).Label(label).Tooltip(charge.ID)
			chip.Children(func() {
				if icon != nil {
					ui.Box(c).Width(16).Height(16).
						Draw(func(pt *ui.Painter, r ui.Rect) {
							pt.Image(icon, r, ui.Contain)
							if charge.Charges <= 0 {
								pt.Fill(r, ui.Hex(colorBGDeep).Alpha(0.6), 0)
							}
						})
					ui.Textf(c, "×%d", charge.Charges).FontSize(fontSizeMeta).TextColor(color)
					return
				}
				ui.Text(c, label).FontSize(fontSizeMeta).TextColor(color)
			})
		}
	})
}

// playerEffects lists the player's active status effects by their labels.
func (a *App) playerEffects(c *ui.Context, pv *playerVisual) {
	ui.Text(c, "状態異常").FontSize(fontSizeSmall).Bold().TextColor(ui.Hex(colorAccent))
	if len(pv.effectLabels) == 0 {
		dialogHint(c, "なし")
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(spaceXS).Children(func() {
		for _, label := range pv.effectLabels {
			ui.Text(c, label).FontSize(fontSizeMeta).Padding(2, spaceS).Radius(3).
				Background(ui.Hex(colorWarn).Alpha(0.16)).TextColor(ui.Hex(colorWarn))
		}
	})
}

// playerTeamSwitch is the both-sides player switch: every player in the frame,
// grouped by team, as a button that shows their details instead.
func (a *App) playerTeamSwitch(c *ui.Context, p *replaySession, selected int) {
	ui.Text(c, "プレイヤーを切り替え").FontSize(fontSizeSmall).Bold().TextColor(ui.Hex(colorAccent))
	for _, side := range []struct {
		team  string
		title string
		color ui.Color
	}{
		{teamDefender, "守り (DEF)", defenderColor},
		{teamAttacker, "攻め (ATK)", attackerColor},
	} {
		slots := p.visual.slotsOfTeam(side.team)
		if len(slots) == 0 {
			continue
		}
		ui.Row(c).FillWidth().Gap(4).Wrap().AlignItems(ui.Center).Children(func() {
			ui.Text(c, side.title).FontSize(fontSizeMeta).Bold().TextColor(side.color).Width(72)
			for _, slot := range slots {
				pv := &p.visual.players[slot]
				label := truncateRunes(pv.label, 10)
				key := playerKey{slot, "switch"}
				var button ui.Element
				if slot == selected {
					button = ui.PrimaryButton(c.Key(key), label)
				} else {
					button = ui.Button(c.Key(key), label)
				}
				// The visible face is the player's label, so the accessible
				// name starts with it rather than being only "P3 を表示"
				// (WCAG 2.5.3, I-02).
				button.Label(fmt.Sprintf("%s の詳細 (P%d)", label, slot+1))
				if button.Tooltip("この選手の詳細を表示").Clicked() {
					a.openPlayerDetail(slot)
					c.Invalidate()
				}
			}
		})
	}
}
