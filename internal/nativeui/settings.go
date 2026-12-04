package nativeui

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
)

const (
	playerIconScaleMin  = 0.7
	playerIconScaleMax  = 1.5
	abilityIconScaleMin = 0.6
	abilityIconScaleMax = 1.8

	iconScaleStep = 0.05
)

type displaySettings struct {
	layers     layerPrefs
	iconScales session.IconScales

	hudCollapsed bool

	toolRailCollapsed bool

	tool      tacticalTool
	drawColor string

	palettes      []annotationPalette
	activePalette string
	presets       []annotationPreset
	// textScale is the 文字サイズ preference; the OS text scale reaches it only through effectiveTextScale.
	textScale float32
}

type settingsPaneState struct {
	open         bool
	scroll       ui.ScrollState
	focusPending bool
}

const settingsSheetWidth = 380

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

type layerPrefs struct {
	showVision    bool
	wallOcclusion bool
	showAbilities bool
	showTracers   bool
	showTrails    bool
	showCallouts  bool
	showKillFeed  bool
	showHPBars    bool

	showRuler bool
}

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

// renderDisplay is the layer visibility the renderer honours; its zero value draws every layer at scale 1.
type renderDisplay struct {
	hideCallouts  bool
	hideAbilities bool
	hideHPBars    bool

	hideVision  bool
	ignoreWalls bool
	hideTracers bool
	hideTrails  bool

	hideRuler bool
	// abilityScale multiplies the drawn ability geometry; 0 means 1.
	abilityScale float64
}

func (d renderDisplay) visionUsesWalls() bool {
	return !d.hideVision && !d.ignoreWalls
}

// LOS ability fields are clipped by the same mask, so the mask is needed even with the cones hidden.
func (d renderDisplay) abilitiesUseWalls() bool {
	return !d.hideAbilities && !d.ignoreWalls
}

func defaultIconScales() session.IconScales {
	return session.IconScales{Player: 1, Ability: 1}
}

func clampPlayerIconScale(scale float64) float64 {
	if !finite(scale) || scale <= 0 {
		return 1
	}
	return clampFloat(scale, playerIconScaleMin, playerIconScaleMax)
}

func clampAbilityIconScale(scale float64) float64 {
	if !finite(scale) || scale <= 0 {
		return 1
	}
	return clampFloat(scale, abilityIconScaleMin, abilityIconScaleMax)
}

func clampIconScales(scales session.IconScales) session.IconScales {
	return session.IconScales{
		Player:  clampPlayerIconScale(scales.Player),
		Ability: clampAbilityIconScale(scales.Ability),
	}
}

func (a *App) playerIconScale() float64 {
	return clampPlayerIconScale(a.settings.iconScales.Player)
}

func (a *App) abilityIconScale() float64 {
	return clampAbilityIconScale(a.settings.iconScales.Ability)
}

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
		p.wallMask = a.wallMaskFor(p.mapAsset)
	}
}

func (a *App) applyDisplayToOpenReplay() {
	a.applyDisplayPrefs(a.rep)
}

func (a *App) persistDisplayToSession() {
	p := a.rep
	if p == nil || a.sessions == nil {
		return
	}
	p.sess.IconScales = a.settings.iconScales
	a.saveSession(p)
}

func (a *App) displaySettingsChanged() {
	a.applyDisplayToOpenReplay()
	a.saveNativeState()
}

func (a *App) setPlayerIconScale(scale float64) {
	a.settings.iconScales.Player = clampPlayerIconScale(scale)
	a.applyDisplayToOpenReplay()
	a.saveNativeState()
	a.persistDisplayToSession()
}

func (a *App) setAbilityIconScale(scale float64) {
	a.settings.iconScales.Ability = clampAbilityIconScale(scale)
	a.applyDisplayToOpenReplay()
	a.saveNativeState()
	a.persistDisplayToSession()
}

func (a *App) resetDisplaySettings() {
	a.settings.layers = defaultLayerPrefs()
	a.settings.iconScales = defaultIconScales()
	a.settings.hudCollapsed = false
	a.settings.toolRailCollapsed = false
	a.settings.textScale = 1
	a.displaySettingsChanged()
	a.persistDisplayToSession()
}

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

func (a *App) toggleSettings(c *ui.Context) {
	if a.settingsPane.open {
		a.settingsPane.open = false
	} else {
		a.SetSettingsOpen(true)
	}
	c.Invalidate()
}

func (a *App) settingsSheet(c *ui.Context) {
	if !a.settingsPane.open {
		return
	}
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
					statusErrorLine(c, a.stateErr)
				}
			})
		})
	})
}

type displayLayer struct {
	label string
	hint  string
	icon  *ui.SVG
	value *bool
}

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

func clampTextScale(scale float32) float32 {
	if !finite(float64(scale)) || scale < 1 {
		return 1
	}
	if scale > textScaleMax {
		return textScaleMax
	}
	return scale
}

func (a *App) setTextScale(scale float32) {
	a.settings.textScale = clampTextScale(scale)
	a.saveNativeState()
}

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
