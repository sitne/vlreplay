package nativeui

// The drawing tool rail: the tactical tools, the drawing history, the round's
// destructive actions, the current stroke colour and the view's zoom read-out
// live in one vertical column at the replay screen's left edge.
//
// It replaces the horizontal strip that used to sit above the map, where the
// tools, the swatch row, undo/redo, the destructive words and the palette
// trigger shared a single row that wrapped at narrow windows. A rail costs the
// map 44 px of width and gives it back the strip's full height, and it puts the
// things a drawing app keeps in a rail in one column, in the order they are
// used: the tools, then history, then what destroys marks, then the colour, then
// the view state.
//
// The rail folds to 28 px — the width the player inspector's rail folds to — and
// the map takes the difference. Which state the rail is in is the user's choice
// and is persisted in native_state.json, so a restart comes back folded (or
// open) exactly as it was left.

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

const (
	// toolRailWidth is the open rail: exactly the 44 px primary hit target
	// (controlHitSize, I-06), so each control is a full-width 44×44 square with
	// no inset to give away.
	toolRailWidth = 44
	// toolRailCollapsedWidth is the folded rail: one 28 px expand arrow, as the
	// player inspector folds to a 28 px rail (PLR-2).
	toolRailCollapsedWidth = 28
	// toolRailIconSize is the painted glyph. The hit target is 44 px and the
	// face is 26 px, so the rail reads as a column of icons rather than a
	// column of buttons (I-06).
	toolRailIconSize = 26
	// toolRailSwatchSize is the current-colour tile, the size the old swatch
	// row's chips were.
	toolRailSwatchSize = 26
	// toolRailFoldSize is the fold/expand arrow: the collapsed rail's whole
	// width, so it fits that column exactly.
	toolRailFoldSize = toolRailCollapsedWidth
	// toolRailDividerHeight is the band a group divider is centred in, so the
	// rule sits between two groups without touching either.
	toolRailDividerHeight = 9
)

// toolRail is the drawing rail. It is the replay screen's first column, so it
// spans the whole content height: at the 960×600 floor that is 576 DIPs of
// column, which holds every control the rail carries at the 44 px hit size.
//
// Assistive technology sees the WebView rail's labelled toolbar (作戦ツールバー),
// and every control keeps the accessible name and tooltip it had on the strip:
// the tools are toggle buttons whose KeyShortcuts name V/M/D/A/E (I-13), the
// destructive actions name their scope, and the fold control says which way it
// folds.
func (a *App) toolRail(c *ui.Context, p *replaySession) {
	collapsed := a.settings.toolRailCollapsed
	width := float32(toolRailWidth)
	if collapsed {
		width = toolRailCollapsedWidth
	}
	rail := ui.Column(c).Width(width).FillHeight().
		Padding(spaceXS, 0).Gap(0).
		Background(ui.Hex(colorBGPanel)).
		Radius(8).
		AlignItems(ui.Center).
		Role(ui.RoleToolbar).Label("作戦ツールバー")
	rail.Children(func() {
		if collapsed {
			a.toolRailFold(c, true)
			return
		}
		// Captions are a comfort label, not a control: keep them on normal
		// windows, but give the 960×600 floor back the 42 px they would cost
		// so the zoom and fold controls at the bottom never get pushed out.
		_, contentH := c.Size()
		showCaptions := contentH >= 720
		lineCaption := "線"
		switch p.tool {
		case toolArrow:
			lineCaption = "直線"
		case toolPen:
			lineCaption = "フリー"
		case toolRuler:
			lineCaption = "定規"
		}
		ui.Text(c, "ツール").FontSize(fontSizeMeta).Bold().
			TextColor(ui.Hex(colorTextMuted)).Tooltip("作戦ツールバー")
		a.toolRailToolButton(c, p, tacticalTools[0])
		if showCaptions {
			toolRailCaption(c, "移動", p.tool == toolPan)
		}
		a.toolRailUnifiedLineButton(c, p)
		if showCaptions {
			toolRailCaption(c, lineCaption, p.tool == toolArrow || p.tool == toolPen || p.tool == toolRuler)
		}
		a.toolRailToolButton(c, p, tacticalTools[4])
		if showCaptions {
			toolRailCaption(c, "消しゴム", p.tool == toolEraser)
		}
		toolRailDivider(c)
		a.toolRailHistory(c, p)
		a.toolRailDestructive(c, p)
		toolRailDivider(c)
		a.toolRailColor(c, p)
		ui.Spacer(c)
		// The view state is pinned below the tools: the zoom read-out and the
		// control that resets it belong together, and neither moves when a
		// group above them changes.
		a.toolRailView(c, p)
		a.toolRailFold(c, false)
	})
}

// toolRailCaption paints the plain-language name under a rail icon. It is a
// paint-only 14px band, not a control: the 44×44 button above keeps its
// accessible name and hit target, while a first-time viewer can read "移動 /
// 線 / 消しゴム" without hovering. The active tool's caption wears the same accent
// as its button so the label and selected state agree.
func toolRailCaption(c *ui.Context, text string, active bool) {
	width := float32(toolRailWidth - spaceXS*2)
	color := ui.Hex(colorTextMuted)
	if active {
		color = ui.Hex(colorAccentStrong)
	}
	ui.Box(c).Width(width).Height(14).Shrink(0).Draw(func(pt *ui.Painter, r ui.Rect) {
		size := float32(11)
		if len([]rune(text)) >= 4 {
			size = 9
		}
		tw := labelWidth(text, size)
		pt.Text(r.X+(r.W-tw)/2, r.Y+(r.H-size)/2-1, text, size, color)
	})
}

// toolRailToolButton is one drawing tool: an icon-only toggle button whose name
// is the clean tool name (the shortcut lives in KeyShortcuts and the tooltip,
// never in the name, I-13). The chosen tool wears the War Room amber face — the
// brand accent's border and a tinted fill — so the rail's one selected state
// looks the same as the dock's selected layers.
func (a *App) toolRailToolButton(c *ui.Context, p *replaySession, spec toolSpec) {
	active := p.tool == spec.tool
	button := ui.Button(c.Key(spec.key), "").
		Size(controlHitSize, controlHitSize).
		Padding(0).
		Role(ui.RoleToggleButton).
		Checked(active).
		KeyShortcuts(0, toolKey(spec.tool)).
		TextColor(ui.Hex(colorTextMuted))
	button.Children(func() {
		ui.Icon(c, drawToolIcons[spec.tool]).Size(toolRailIconSize, toolRailIconSize)
	})
	if active {
		button.Background(ui.Hex(colorAccent).Alpha(0.22)).
			Border(1, ui.Hex(colorAccent)).
			TextColor(ui.Hex(colorAccentStrong))
	}
	button.Tooltip(spec.title).Label(spec.label)
	if button.Clicked() {
		a.clickTool(p, spec.tool)
		c.Invalidate()
	}
}

// toolRailDivider separates the rail's groups with the same faint rule the
// strip used; it is decorative, so it carries the decorative token rather than
// the control border (F-26).
func toolRailDivider(c *ui.Context) {
	ui.Row(c).FillWidth().Height(toolRailDividerHeight).
		Justify(ui.Center).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Width(20).Height(1).Background(decorativeBorder(0.22))
	})
}

// toolRailHistory is undo and redo: the two most universal icons in software
// (F-07). A disabled one keeps its geometry, gains the neutral face and names
// the reason in its tooltip (F-27).
func (a *App) toolRailHistory(c *ui.Context, p *replaySession) {
	undo := ui.Button(c.Key("draw-undo"), "").
		Size(controlHitSize, controlHitSize).Padding(0).
		TextColor(ui.Hex(colorTextMuted)).
		Label("元に戻す")
	undo.Children(func() { ui.Icon(c, uiIconUndo).Size(toolRailIconSize, toolRailIconSize) })
	undo = disabledControl(undo, !p.canUndo(), "元に戻す (Ctrl+Z)", "戻せる操作がありません")
	if undo.Clicked() {
		if p.undoDrawing() {
			c.Invalidate()
		}
	}
	redo := ui.Button(c.Key("draw-redo"), "").
		Size(controlHitSize, controlHitSize).Padding(0).
		TextColor(ui.Hex(colorTextMuted)).
		Label("やり直し")
	redo.Children(func() { ui.Icon(c, uiIconRedo).Size(toolRailIconSize, toolRailIconSize) })
	redo = disabledControl(redo, !p.canRedo(), "やり直し (Ctrl+Y / Ctrl+Shift+Z)", "やり直せる操作がありません")
	if redo.Clicked() {
		if p.redoDrawing() {
			c.Invalidate()
		}
	}
}

// toolRailDestructive is 選択削除 and 全消去: the two actions that remove marks.
// They are icon-only here because the rail is 44 px wide — the words that a
// speech-input user says are the accessible names, and each control's tooltip
// names the scope it destroys. 選択削除 is enabled only while the pan tool holds
// a drawing, as the WebView's Delete button is.
func (a *App) toolRailDestructive(c *ui.Context, p *replaySession) {
	deleteBtn := ui.Button(c.Key("draw-delete"), "").
		Size(controlHitSize, controlHitSize).Padding(0).
		Label("選択削除")
	deleteBtn.Children(func() {
		ui.Icon(c, uiIconTrash).Size(toolRailIconSize, toolRailIconSize)
	})
	hasSel := p.selected.valid() || p.hasSelectedStratTokens()
	deleteBtn = disabledControl(deleteBtn, !hasSel,
		"選択中の要素を削除 (Delete / Backspace)", "選択中の要素がありません")
	if hasSel {
		deleteBtn.TextColor(ui.Hex(colorDanger))
	}
	if deleteBtn.Clicked() {
		if p.deleteSelected() || p.deleteSelectedStratToken() {
			if p.stratBoard != nil {
				a.saveStratBoard(p)
			}
			c.Invalidate()
		}
	}
	clear := ui.Button(c.Key("draw-clear"), "").
		Size(controlHitSize, controlHitSize).Padding(0).
		Label("全消去")
	clear.Children(func() {
		ui.Icon(c, drawClearAllIcon).Size(toolRailIconSize, toolRailIconSize)
	})
	clear = disabledControl(clear, !p.hasDrawings(),
		"このラウンドの定規と描画をすべて消去 (Shift+C)", "このラウンドに描画がありません")
	if p.hasDrawings() {
		clear.TextColor(ui.Hex(colorDanger))
	}
	if clear.Clicked() {
		if p.clearDrawings() {
			c.Invalidate()
		}
	}
}

// toolRailColor is the current stroke colour as one swatch: its face is the
// colour itself, its accessible name says which colour that is, and clicking it
// opens the palette and line-preset popover (drawpresetview.go) — the one
// surface where a palette is switched, a colour is added and a saved line is
// applied. Moving the whole swatch row into that popover is what makes the rail
// a rail: eight 44 px chips stacked vertically would not fit any window.
func (a *App) toolRailColor(c *ui.Context, p *replaySession) {
	color := defaultDrawColor
	if p != nil && p.drawColor != "" {
		color = p.drawColor
	}
	label := drawColorName(color)
	open := a.annotPresets.open
	button := ui.Button(c.Key("draw-color"), "").
		Size(controlHitSize, controlHitSize).
		Padding(0).
		Background(ui.Transparent).
		Border(0, ui.Transparent).
		Label("描画色: " + label).
		Tooltip("描画色: " + label + " (" + color + ") — クリックでパレットと線のプリセットを開く")
	button.Children(func() {
		box := ui.Box(c).Size(toolRailSwatchSize, toolRailSwatchSize).Radius(4).
			Background(ui.Hex(color)).
			Border(1, controlBorder())
		switch {
		case open:
			box.Border(2, ui.Hex(colorAccent))
		case button.Hovered():
			box.Border(2, controlBorder())
		}
	})
	if button.Clicked() {
		if a.annotPresets.open {
			a.closePaletteColorPicker(p)
		}
		a.annotPresets.open = !a.annotPresets.open
		a.annotPresets.customOpen = false
		if a.annotPresets.open {
			a.annotPresets.err = ""
			a.annotPresets.customColor = ui.Hex(color)
		}
		c.Invalidate()
	}
	if !a.annotPresets.open {
		return
	}
	pop := ui.Popover(c, button, &a.annotPresets.open, func() {
		a.drawPresetPanel(c, p)
	})
	if pop.Dismissed() {
		a.annotPresets.editingColors = false
		a.closePaletteColorPicker(p)
		c.Invalidate()
	}
}

// formatZoomPercent is the rail's zoom read-out: the current zoom as the
// percentage a user says out loud ("100%", "240%"), not a multiplier. The
// value is exact, so it is rounded to whole percent rather than shown to one
// decimal.
func formatZoomPercent(zoom float64) string {
	if !finite(zoom) || zoom <= 0 {
		zoom = 1
	}
	return fmt.Sprintf("%.0f%%", zoom*100)
}

// toolRailView is the bottom group: the zoom read-out over the control that
// resets the view. 表示リセット resets zoom, pan and rotation together, and it
// sits here rather than in the top bar because it is the rail that now carries
// the number it resets — one control, in the group it belongs to (F-09, as
// revised by the rail).
func (a *App) toolRailView(c *ui.Context, p *replaySession) {
	percent := formatZoomPercent(p.zoom)
	ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(0).Children(func() {
		ui.Text(c, percent).FontSize(fontSizeMeta).Bold().
			TextColor(ui.Hex(colorTextMuted)).SingleLine().
			Tooltip("現在のズーム率: " + percent)
		button := ui.Button(c.Key("reset-view"), "").
			Size(controlHitSize, controlHitSize).Padding(0).
			Label("ズーム・パン・回転をリセット").
			KeyShortcuts(ui.Cmd, ui.Key0).
			Tooltip("表示リセット — ズーム・パン・回転を戻す (Ctrl+0・現在 " + percent + ")")
		button.Children(func() {
			ui.Icon(c, uiIconResetView).Size(toolRailIconSize, toolRailIconSize)
		})
		if button.Clicked() {
			p.resetView()
			c.Invalidate()
		}
	})
}

// toolRailFold is the control that folds the rail to 28 px and opens it again.
// Folded, it is the rail's only control: the strip's icons do not fit a 28 px
// column at the 44 px hit target, so the folded rail keeps the one arrow that
// brings everything back rather than offering targets that are too small to
// hit (I-06).
func (a *App) toolRailFold(c *ui.Context, collapsed bool) {
	label := "ツールレールを畳む"
	tip := "ツールレールを畳む（28 px になり、その分マップが広がります）"
	icon := uiIconChevronLeft
	if collapsed {
		label = "ツールレールを開く"
		tip = "ツールレールを開く（44 px に戻します）"
		icon = uiIconChevronRight
	}
	button := ui.Button(c.Key("tool-rail-fold"), "").
		Size(toolRailFoldSize, toolRailFoldSize).Padding(0).
		Label(label).Tooltip(tip)
	button.Children(func() {
		ui.Icon(c, icon).Size(14, 14).TextColor(ui.Hex(colorTextMuted))
	})
	if button.Clicked() {
		a.settings.toolRailCollapsed = !collapsed
		a.saveNativeState()
		c.Invalidate()
	}
}

func (a *App) toolRailUnifiedLineButton(c *ui.Context, p *replaySession) {
	active := p.tool == toolArrow || p.tool == toolPen || p.tool == toolRuler
	icon := drawToolIcons[toolArrow]
	switch p.tool {
	case toolPen:
		icon = drawToolIcons[toolPen]
	case toolRuler:
		icon = drawToolIcons[toolRuler]
	default:
		if p.lastDrawTool == toolPen || p.lastDrawTool == toolRuler {
			icon = drawToolIcons[p.lastDrawTool]
		}
	}
	button := ui.Button(c.Key("tool-line"), "").
		Size(controlHitSize, controlHitSize).
		Padding(0).
		Role(ui.RoleToggleButton).
		Checked(active).
		KeyShortcuts(0, ui.KeyA).
		KeyShortcuts(0, ui.KeyD).
		KeyShortcuts(0, ui.KeyM).
		TextColor(ui.Hex(colorTextMuted))
	button.Children(func() {
		ui.Icon(c, icon).Size(toolRailIconSize, toolRailIconSize)
	})
	if active {
		button.Background(ui.Hex(colorAccent).Alpha(0.22)).
			Border(1, ui.Hex(colorAccent)).
			TextColor(ui.Hex(colorAccentStrong))
	}
	button.Tooltip("線引くモード (D) · S で直線↔フリー切替 · G で距離表示 · もう一度 D で選択に戻る").Label("線")
	if button.Clicked() {
		if active {
			a.clickTool(p, toolPan)
		} else {
			target := p.lastDrawTool
			if target != toolArrow && target != toolPen && target != toolRuler {
				target = toolArrow
			}
			a.clickTool(p, target)
		}
		c.Invalidate()
	}
}
