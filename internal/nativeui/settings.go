package nativeui

// Display settings: the app-wide layer toggles and icon scales, and the 設定
// dialog that edits them. The WebView counterpart is src/app/useDisplayPrefs.ts
// (its layer keys and defaults) and the icon-size popover in
// src/components/TimelineBar.tsx.
//
// The native renderer honours every WebView layer now: callout region names and
// site letters, abilities/ground volumes/doors, the kill feed (with its agent
// portraits and weapon icons), the icons' HP bars, and the four layers it used
// to mark 未対応 — vision cones, wall occlusion, shot tracers and movement trails
// (layers.go and vision.go). The four defaults are the WebView's: showVision,
// wallOcclusion and showTracers on, showTrails off.
//
// The values live in App.settings, are persisted in native_state.json (see
// appstate.go) and mirrored into the open replay's SessionData.IconScales, as
// the WebView writes its icon scales into the replay session.

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
)

// Icon scale ranges and defaults, from useDisplayPrefs.ts: the player icons
// scale 0.7–1.5 and the ability icons 0.6–1.8, both 1 by default.
const (
	playerIconScaleMin  = 0.7
	playerIconScaleMax  = 1.5
	abilityIconScaleMin = 0.6
	abilityIconScaleMax = 1.8
	// iconScaleStep is the sliders' step, so the percentage read-out lands on
	// round values (95%, 100%, 105%, ...).
	iconScaleStep = 0.05
)

// displaySettings is the app-wide display state the 設定 dialog edits.
type displaySettings struct {
	layers     layerPrefs
	iconScales session.IconScales
	// hudCollapsed folds the player inspector into its 28 px 詳細 rail, as the
	// WebView's manual inspector toggle does (PLR-2). It is a layout choice, so
	// 既定に戻す expands the panel again. The responsive scale never sets it:
	// the scoreboard stays visible at every supported width (F-28).
	hudCollapsed bool
	// toolRailCollapsed folds the drawing tool rail into its 28 px column and
	// hands the map the 16 px difference (toolrail.go). Like hudCollapsed it is
	// a layout choice the user makes and 既定に戻す undoes, and it never changes
	// by itself with the window's size.
	toolRailCollapsed bool
	// tool and drawColor are the tactical toolbar's last selection, restored
	// when a replay opens (the WebView keeps the tool in its drawing state; the
	// native app keeps it here so a restart starts with the same tool).
	tool      tacticalTool
	drawColor string
	// palettes, activePalette and presets are the drawing layer's colour
	// palettes and line presets (drawpresets.go). They are app-wide, not per
	// replay: one review's palette is the next one's.
	palettes      []annotationPalette
	activePalette string
	presets       []annotationPreset
	// textScale is the app's 文字サイズ preference (1, 1.25 or 1.5). The app
	// paints its own text, so the OS text-size setting does not scale it; this
	// preference does, and applyTextScale also raises it to the desktop's own
	// ui.Preferences.TextScale when that is larger (I-07).
	textScale float32
}

// settingsPaneState is the 表示設定 sheet's state: whether it is open, the body's
// scroll position and whether the next build should move the keyboard into it.
type settingsPaneState struct {
	open         bool
	scroll       ui.ScrollState
	focusPending bool
}

// settingsSheetWidth is the width of the non-modal settings sheet. It leaves the
// map the rest of the window: the sheet floats over the right edge instead of
// taking the map's width, and it does not dim or inert what is behind it
// (F-15 — the old ui.Modal dimmed the very map the settings change live).
const settingsSheetWidth = 380

// defaultDisplaySettings is the state a fresh install starts from.
func defaultDisplaySettings() displaySettings {
	return displaySettings{
		layers:        defaultLayerPrefs(),
		iconScales:    defaultIconScales(),
		tool:          toolPan,
		drawColor:     defaultDrawColor,
		palettes:      builtinPalettes(),
		activePalette: paletteTacticalID,
		textScale:     1,
	}
}

// layerPrefs is the display layer toggles. The six WebView keys have its
// defaults (showVision, wallOcclusion, showAbilities and showCallouts on,
// showTracers on and showTrails off); showKillFeed, showHPBars and showRuler are
// the native app's own and default on.
type layerPrefs struct {
	showVision    bool
	wallOcclusion bool
	showAbilities bool
	showTracers   bool
	showTrails    bool
	showCallouts  bool
	showKillFeed  bool
	showHPBars    bool
	// showRuler is the 定規 display layer: whether the round's distance
	// measurements are drawn. It is on by default, so an existing drawing looks
	// exactly as it did before the ruler became a mark.
	showRuler bool
}

// defaultLayerPrefs is useDisplayPrefs' initial state, plus the native layer
// toggles.
func defaultLayerPrefs() layerPrefs {
	return layerPrefs{
		showVision:    true,
		wallOcclusion: true,
		showAbilities: true,
		showTracers:   true,
		showTrails:    false,
		showCallouts:  true,
		showKillFeed:  true,
		showHPBars:    true,
		showRuler:     true,
	}
}

// toNativeState converts the toggles into the persisted shape.
func (l layerPrefs) toNativeState() nativeLayerState {
	return nativeLayerState{
		ShowVision:    l.showVision,
		WallOcclusion: l.wallOcclusion,
		ShowAbilities: l.showAbilities,
		ShowTracers:   l.showTracers,
		ShowTrails:    l.showTrails,
		ShowCallouts:  l.showCallouts,
		ShowKillFeed:  l.showKillFeed,
		ShowHPBars:    l.showHPBars,
		ShowRuler:     l.showRuler,
	}
}

// layerPrefsFromNativeState converts a loaded document's toggles back.
func layerPrefsFromNativeState(s nativeLayerState) layerPrefs {
	return layerPrefs{
		showVision:    s.ShowVision,
		wallOcclusion: s.WallOcclusion,
		showAbilities: s.ShowAbilities,
		showTracers:   s.ShowTracers,
		showTrails:    s.ShowTrails,
		showCallouts:  s.ShowCallouts,
		showKillFeed:  s.ShowKillFeed,
		showHPBars:    s.ShowHPBars,
		showRuler:     s.ShowRuler,
	}
}

// renderDisplay is the layer visibility and ability scale the map renderer
// honours, carried by the replay session (so the offscreen export renderer reads
// the same values). Its zero value draws every layer at scale 1, which is what a
// hand-built session — and an export snapshot taken before any setting changed —
// expects.
type renderDisplay struct {
	hideCallouts  bool
	hideAbilities bool
	hideHPBars    bool
	// hideVision, hideTracers and hideTrails hide the ported WebView layers,
	// and ignoreWalls turns 壁遮蔽 off, so the cones ignore the wall mask and
	// the closed doors.
	hideVision  bool
	ignoreWalls bool
	hideTracers bool
	hideTrails  bool
	// hideRuler hides the round's ruler marks (the 定規 display layer). They
	// keep their data and their undo steps; only the painting and the hit test
	// skip them.
	hideRuler bool
	// abilityScale multiplies the drawn ability geometry; 0 means 1.
	abilityScale float64
}

// visionUsesWalls reports whether the display needs the map's wall mask: cones
// are shown and 壁遮蔽 is on.
func (d renderDisplay) visionUsesWalls() bool {
	return !d.hideVision && !d.ignoreWalls
}

// abilitiesUseWalls reports whether the display needs the map's wall mask for the
// LOS-occluded ability fields (MAP-13): abilities are shown and 壁遮蔽 is on. The
// mask must be loaded even when the vision cones are hidden, because a LOS field
// is clipped by the same mask.
func (d renderDisplay) abilitiesUseWalls() bool {
	return !d.hideAbilities && !d.ignoreWalls
}

// defaultIconScales is the 100% icon size, as in useDisplayPrefs.
func defaultIconScales() session.IconScales {
	return session.IconScales{Player: 1, Ability: 1}
}

// clampPlayerIconScale clamps a player icon scale into 0.7–1.5, mapping a
// missing (zero) or non-finite value to 1.
func clampPlayerIconScale(scale float64) float64 {
	if !finite(scale) || scale <= 0 {
		return 1
	}
	return clampFloat(scale, playerIconScaleMin, playerIconScaleMax)
}

// clampAbilityIconScale clamps an ability icon scale into 0.6–1.8, mapping a
// missing (zero) or non-finite value to 1.
func clampAbilityIconScale(scale float64) float64 {
	if !finite(scale) || scale <= 0 {
		return 1
	}
	return clampFloat(scale, abilityIconScaleMin, abilityIconScaleMax)
}

// clampIconScales clamps both scales.
func clampIconScales(scales session.IconScales) session.IconScales {
	return session.IconScales{
		Player:  clampPlayerIconScale(scales.Player),
		Ability: clampAbilityIconScale(scales.Ability),
	}
}

// playerIconScale is the player icon radius multiplier the app draws at.
func (a *App) playerIconScale() float64 {
	return clampPlayerIconScale(a.settings.iconScales.Player)
}

// abilityIconScale is the ability geometry multiplier the app draws at.
func (a *App) abilityIconScale() float64 {
	return clampAbilityIconScale(a.settings.iconScales.Ability)
}

// applyDisplayPrefs copies the app-wide display settings into the open replay
// session, which the renderer reads: the map icon scale, the ability scale and
// which layers are hidden, plus the map's wall mask when the cones need it. It
// runs each replay frame (and when a setting changes), so the map behind the
// dialog follows a toggle immediately. A layer change also invalidates the
// prepared frame, because the cones and trails are built with it (the map
// image, the icons and the other layers are painted from the display flags
// directly).
func (a *App) applyDisplayPrefs(p *replaySession) {
	if p == nil {
		return
	}
	p.iconScale = a.playerIconScale()
	display := renderDisplay{
		hideCallouts:  !a.settings.layers.showCallouts,
		hideAbilities: !a.settings.layers.showAbilities,
		hideHPBars:    !a.settings.layers.showHPBars,
		hideVision:    !a.settings.layers.showVision,
		ignoreWalls:   !a.settings.layers.wallOcclusion,
		hideTracers:   !a.settings.layers.showTracers,
		hideTrails:    !a.settings.layers.showTrails,
		hideRuler:     !a.settings.layers.showRuler,
		abilityScale:  a.abilityIconScale(),
	}
	if p.display != display {
		p.display = display
		p.invalidateFrame()
	}
	if display.visionUsesWalls() || display.abilitiesUseWalls() {
		// The mask is decoded once per map and cached by the App; until it is
		// there the cones and the LOS fields simply reach their full range
		// (nil mask).
		p.wallMask = a.wallMaskFor(p.mapAsset)
	}
}

// applyDisplayToOpenReplay applies the settings to the open replay, if any.
func (a *App) applyDisplayToOpenReplay() {
	a.applyDisplayPrefs(a.rep)
}

// persistDisplayToSession mirrors the icon scales into the open replay's
// session, as the WebView's autosave does, and saves it.
func (a *App) persistDisplayToSession() {
	p := a.rep
	if p == nil || a.sessions == nil {
		return
	}
	p.sess.IconScales = a.settings.iconScales
	a.saveSession(p)
}

// displaySettingsChanged persists a layer toggle and applies it to the open
// replay.
func (a *App) displaySettingsChanged() {
	a.applyDisplayToOpenReplay()
	a.saveNativeState()
}

// setPlayerIconScale applies and persists the player icon scale (clamped into
// 0.7–1.5), mirroring it into the open replay's session.
func (a *App) setPlayerIconScale(scale float64) {
	a.settings.iconScales.Player = clampPlayerIconScale(scale)
	a.applyDisplayToOpenReplay()
	a.saveNativeState()
	a.persistDisplayToSession()
}

// setAbilityIconScale applies and persists the ability icon scale (clamped into
// 0.6–1.8), mirroring it into the open replay's session.
func (a *App) setAbilityIconScale(scale float64) {
	a.settings.iconScales.Ability = clampAbilityIconScale(scale)
	a.applyDisplayToOpenReplay()
	a.saveNativeState()
	a.persistDisplayToSession()
}

// resetDisplaySettings restores the default layers, the 100% icon scales, the
// expanded inspector and the expanded tool rail, the 設定 dialog's 既定に戻す.
func (a *App) resetDisplaySettings() {
	a.settings.layers = defaultLayerPrefs()
	a.settings.iconScales = defaultIconScales()
	a.settings.hudCollapsed = false
	a.settings.toolRailCollapsed = false
	a.settings.textScale = 1
	a.displaySettingsChanged()
	a.persistDisplayToSession()
}

// SetSettingsOpen opens or closes the 表示設定 sheet. It is exported so the
// desktop integration (or a startup flag) can open it without a click, as
// SetPickerOpen does; opening it lowers the other dialogs, since only one panel
// shows at a time.
func (a *App) SetSettingsOpen(open bool) {
	if open {
		a.help.open = false
		a.player.open = false
		a.picker.open = false
		a.pickerDismissed()
		if !a.settingsPane.open {
			a.settingsPane.focusPending = true
		}
	}
	a.settingsPane.open = open
}

// toggleSettings opens the settings sheet, or closes it when it is already open,
// so the ⚙ button is the sheet's toggle as a non-modal surface needs.
func (a *App) toggleSettings(c *ui.Context) {
	if a.settingsPane.open {
		a.settingsPane.open = false
	} else {
		a.SetSettingsOpen(true)
	}
	c.Invalidate()
}

// settingsSheet builds the 表示設定 panel as a non-modal right sheet (F-15): the
// map behind it stays visible and manipulable, which is what the live layer
// feedback needs, and the sheet closes on its ✕, Escape or the ⚙ toggle. Its
// controls take their own presses; the map outside the sheet keeps working.
func (a *App) settingsSheet(c *ui.Context) {
	if !a.settingsPane.open {
		return
	}
	// One panel at a time: a modal opened over the sheet owns the surface (and
	// makes the window behind it inert), so the sheet waits until it closes.
	if a.help.open || a.picker.open || a.player.open || a.export.open || a.palette.open || a.warningsOpen {
		return
	}
	w, h := c.Size()
	width := float32(settingsSheetWidth)
	if maxWidth := float32(w) - 24; maxWidth < width {
		width = maxWidth
	}
	if width < 240 {
		width = float32(w) - 12
	}
	// The sheet starts below the top bar, so the bar's own ⚙ toggle and the
	// view controls stay reachable while the sheet is open.
	const sheetTop = 56
	height := float32(h) - sheetTop - 12
	if height < 200 {
		height = float32(h) - sheetTop - 4
	}
	panel := ui.Column(c).Absolute().Right(12).Top(sheetTop).Width(width).Height(height).
		Padding(spaceS).Gap(spaceS).Radius(10).
		Background(ui.Hex(colorBGPanel)).
		Border(1, decorativeBorder(0.18)).
		Role(ui.RoleGroup).Label("表示設定")
	panel.Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "表示設定").FontSize(fontSizeTitle).Bold().TextColor(a.theme.Text).
				Role(ui.RoleHeading).Level(1)
			ui.Spacer(c)
			// One close affordance (F-35): ✕ icon with Label("閉じる") and Esc.
			// Opening the sheet moves the keyboard into it; the rest of the
			// time the focus stays wherever the user put it, because the screen
			// behind keeps working.
			autoFocus := a.settingsPane.focusPending
			a.settingsPane.focusPending = false
			closeButton(c, "settings-close", "設定を閉じる (Esc)", autoFocus, func() {
				a.settingsPane.open = false
			})
		})
		body := ui.Scroll(c).Grow(1)
		body.TrackScroll(&a.settingsPane.scroll)
		body.Children(func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				a.settingsLayersSection(c)
				dividerLine(c)
				a.settingsTextScaleSection(c)
				dividerLine(c)
				a.settingsIconScaleSection(c)
				dividerLine(c)
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					if ui.Button(c.Key("settings-reset"), "既定に戻す").
						Tooltip("レイヤー表示とアイコンサイズを初期値に戻す").Clicked() {
						a.resetDisplaySettings()
						c.Invalidate()
					}
					ui.Spacer(c)
				})
				if a.stateErr != "" {
					// A state-save failure is the most important thing on this
					// sheet: a persistent 12 px line with a status role and an
					// icon, never a 9 px colour-only fragment (F-48).
					statusErrorLine(c, a.stateErr)
				}
			})
		})
	})
}

// displayLayer is one of the six display layers the timeline dock hosts as an
// icon toggle (F-01). The six are the WebView's quick-row layers, which the
// settings dialog used to edit a second time; the dock is now their one home.
type displayLayer struct {
	label string
	hint  string
	icon  *ui.SVG
	value *bool
}

// displayLayers is the dock's six layer toggles, in the dock's reading order:
// vision and walls, then abilities, tracers, trails and callouts. The words live
// in the Label and tooltip, never on the button face (the WebView quick row's
// ●/○ chips and their legend are gone).
func (a *App) displayLayers() []displayLayer {
	return []displayLayer{
		{"視界コーン", "選手の向きに 96° / 約 17.5m の視界をマップに表示", uiIconLayerVision, &a.settings.layers.showVision},
		{"壁遮蔽", "視界コーンを壁画像と閉じたドアで遮る（オフで壁を無視）", uiIconLayerWall, &a.settings.layers.wallOcclusion},
		{"アビリティ / 地面効果 / ドア表示", "アビリティ・地面効果・ドアをマップに表示", uiIconLayerAbility, &a.settings.layers.showAbilities},
		{"トレーサー", "発砲から 260ms でフェードする弾道を表示", uiIconLayerTracers, &a.settings.layers.showTracers},
		{"移動トレイル", "直近 6 秒の移動軌跡を表示", uiIconLayerTrails, &a.settings.layers.showTrails},
		{"コールアウト表示", "サイト文字と地名（コールアウト）をマップに表示", uiIconLayerCallouts, &a.settings.layers.showCallouts},
	}
}

// displayLayerToggles is the timeline dock's group of six pressed-face layer
// toggles (F-01): one control per layer, in the dock the layers affect, with the
// state on the button's selected face instead of a ●/○ glyph. A change applies
// to the open replay and saves as it is made, as the settings checkboxes did.
func (a *App) displayLayerToggles(c *ui.Context, size, iconSize float32) {
	ui.Row(c).Gap(spaceXS).AlignItems(ui.Center).
		Role(ui.RoleGroup).Label("表示レイヤー").Children(func() {
		for _, layer := range a.displayLayers() {
			active := *layer.value
			button := ui.Button(c.Key("layer-"+layer.label), "").
				Size(size, size).
				Padding(0).
				Role(ui.RoleToggleButton).
				Checked(active).
				TextColor(ui.Hex(colorTextMuted)).
				Label(layer.label).
				Tooltip(layer.hint)
			if active {
				// The pressed face is the state: accent face, accent glyph.
				button.Background(ui.Hex(colorAccent).Alpha(0.22)).
					Border(1, ui.Hex(colorAccent)).
					TextColor(ui.Hex(colorAccentStrong))
			}
			button.Children(func() {
				ui.Icon(c, layer.icon).Size(iconSize, iconSize)
			})
			if button.Clicked() {
				*layer.value = !*layer.value
				a.displaySettingsChanged()
				c.Invalidate()
			}
		}
	})
}

// clampTextScale clamps a text-size factor into 1..textScaleMax, mapping a
// missing (zero) or non-finite value to 1.
func clampTextScale(scale float32) float32 {
	if !finite(float64(scale)) || scale < 1 {
		return 1
	}
	if scale > textScaleMax {
		return textScaleMax
	}
	return scale
}

// setTextScale applies and persists the 文字サイズ preference. The type scale is
// installed at the next frame by applyTextScale, so the whole screen — the top
// bar, the rail, the dock and every dialog — reflows together.
func (a *App) setTextScale(scale float32) {
	a.settings.textScale = clampTextScale(scale)
	a.saveNativeState()
}

// settingsTextScaleSection is the 文字サイズ section of the sheet: three preset
// buttons (100/125/150 %) as pressed-face choices with their percentage as the
// visible word, so the choice needs no read-out.
func (a *App) settingsTextScaleSection(c *ui.Context) {
	dialogSectionTitle(c, "文字サイズ")
	active := clampTextScale(a.settings.textScale)
	ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "文字サイズ").FontSize(fontSizeMeta).TextColor(ui.Hex(colorText)).Width(150)
		for _, preset := range textScalePresets {
			percent := int(math.Round(float64(preset) * 100))
			on := math.Abs(float64(active-preset)) < 0.01
			var button ui.Element
			if on {
				button = ui.PrimaryButton(c.Key(fmt.Sprintf("text-scale-%d", percent)),
					fmt.Sprintf("%d%%", percent))
			} else {
				button = ui.Button(c.Key(fmt.Sprintf("text-scale-%d", percent)),
					fmt.Sprintf("%d%%", percent))
			}
			button.FontSize(fontSizeMeta).Padding(2, spaceS).
				Role(ui.RoleRadio).Checked(on).
				Tooltip(fmt.Sprintf("文字を %d%% の大きさで表示します", percent))
			if button.Clicked() {
				a.setTextScale(preset)
				c.Invalidate()
			}
		}
		ui.Spacer(c)
	})
	dialogHint(c, "OS のテキストサイズが大きい場合はその値も反映されます（最大 150%）。")
}

// settingsLayersSection is the display layers that live only in the settings
// sheet: the native app's own kill-feed, HP-arc and ruler toggles. The six
// WebView layers are hosted once, in the timeline dock (displayLayerToggles,
// F-01), so the sheet does not duplicate them.
func (a *App) settingsLayersSection(c *ui.Context) {
	dialogSectionTitle(c, "表示レイヤー")
	changed := false
	for _, row := range []struct {
		label string
		hint  string
		value *bool
	}{
		{"キルフィード表示", "マップ右上のキルフィード（エージェント・武器アイコン付き）を表示", &a.settings.layers.showKillFeed},
		{"HP表示", "選手アイコン周囲の HP アーク（シールド/オーバーヒールは外側）を表示", &a.settings.layers.showHPBars},
		{"定規表示", "距離計測定規の定規と距離ラベルを表示（オフでも測定値は保存されます）", &a.settings.layers.showRuler},
	} {
		if ui.Checkbox(c, row.value, row.label).Tooltip(row.hint).Changed() {
			changed = true
		}
	}
	if changed {
		a.displaySettingsChanged()
	}
}

// settingsIconScaleSection is the アイコン拡大 section: the two sliders with
// their percentage read-outs and the WebView popover's preset buttons (75/100/
// 135/160 % for abilities, 85/100/125 % for players).
func (a *App) settingsIconScaleSection(c *ui.Context) {
	dialogSectionTitle(c, "アイコン拡大")
	a.settingsIconScaleRow(c, "プレイヤーアイコン", playerIconScaleMin, playerIconScaleMax,
		&a.settings.iconScales.Player, a.setPlayerIconScale)
	a.settingsIconPresetRow(c, "プレイヤー", "player",
		[]float64{0.85, 1, 1.25}, &a.settings.iconScales.Player, a.setPlayerIconScale)
	a.settingsIconScaleRow(c, "アビリティアイコン", abilityIconScaleMin, abilityIconScaleMax,
		&a.settings.iconScales.Ability, a.setAbilityIconScale)
	a.settingsIconPresetRow(c, "アビリティ", "ability",
		[]float64{0.75, 1, 1.35, 1.6}, &a.settings.iconScales.Ability, a.setAbilityIconScale)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(spaceXS).Children(func() {
		ui.Spacer(c)
		if ui.Button(c.Key("icon-scales-reset"), "サイズをリセット").FontSize(fontSizeMeta).Padding(2, spaceS).
			Tooltip("プレイヤー・アビリティのアイコンサイズを 100% に戻す").Clicked() {
			a.setPlayerIconScale(1)
			a.setAbilityIconScale(1)
			c.Invalidate()
		}
	})
}

// settingsIconPresetRow is one icon-size preset row: the WebView popover's preset
// buttons, with the active preset on the pressed face (Selected) rather than a
// glyph in its text. The row needs no "プリセット" label of its own: it sits
// directly under the slider it presets, and the buttons name their own values
// (the F-50 duplicate heading is gone; the leading spacer keeps the buttons
// aligned with the slider above).
func (a *App) settingsIconPresetRow(c *ui.Context, label, keyPrefix string,
	presets []float64, value *float64, set func(float64)) {
	ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Width(150)
		for _, preset := range presets {
			percent := int(math.Round(preset * 100))
			active := math.Abs(*value-preset) < 0.02
			if ui.Button(c.Key(fmt.Sprintf("preset-%s-%d", keyPrefix, percent)),
				fmt.Sprintf("%d%%", percent)).
				FontSize(fontSizeMeta).Padding(2, spaceS).
				Role(ui.RoleToggleButton).
				Checked(active).
				Tooltip(fmt.Sprintf("%sアイコンを %d%% にします", label, percent)).
				Clicked() {
				set(preset)
				c.Invalidate()
			}
		}
		ui.Spacer(c)
	})
}

// settingsIconScaleRow is one labelled slider with its percentage.
func (a *App) settingsIconScaleRow(c *ui.Context, label string, lo, hi float64, value *float64, set func(float64)) {
	ui.Row(c).FillWidth().Gap(spaceS).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(fontSizeMeta).TextColor(ui.Hex(colorText)).Width(150)
		slider := ui.Slider(c, value, lo, hi).Step(iconScaleStep).Grow(1)
		if slider.Changed() {
			set(*value)
			c.Invalidate()
		}
		ui.Textf(c, "%d%%", int(math.Round(*value*100))).FontSize(fontSizeMeta).
			TextColor(ui.Hex(colorAccent)).Width(46)
	})
}
