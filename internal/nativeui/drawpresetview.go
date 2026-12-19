package nativeui

// The palette/preset popover: the panel the rail's colour swatch opens.
//
// The rail carries one swatch — the current stroke colour — and the whole
// palette feature lives behind it. Switching palettes, adding a colour,
// applying a saved line, and saving the current line all live here. The panel is
// deliberately short: a palette's colours in one wrapped row, one hex field with
// a live preview, and a scrolling list of presets (four built-ins and the
// user's own).

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/tactical"
)

// drawPresetState is the popover's transient state: whether it is open, the two
// fields being typed, the last validation line, the colour-removal mode and the
// preset list's scroll position. It lives on App so it survives a frame and
// MyGo's second build pass, as the job tray's state does.
type drawPresetState struct {
	open          bool
	hex           string
	name          string
	err           string
	editingColors bool
	customColor   ui.Color
	customOpen    bool
	scroll        ui.ScrollState
}

// reset closes the popover and forgets everything that was typed in it.
func (s *drawPresetState) reset() { *s = drawPresetState{} }

const (
	// drawPresetPopoverWidth is the popover's width: a hex field and a preset's
	// summary fit on one line, and the panel stays narrower than the drawer.
	drawPresetPopoverWidth = 348
	// drawPresetListHeight is the room the preset list scrolls in, so a user
	// with all 24 presets does not get a panel taller than the window.
	drawPresetListHeight = 148
)

// drawPresetPanel is the popover's content.
func (a *App) drawPresetPanel(c *ui.Context, p *replaySession) {
	ui.Column(c).Width(drawPresetPopoverWidth).Gap(spaceS).Children(func() {
		ui.Text(c, "パレットとプリセット").FontSize(fontSizeBody).Bold().
			TextColor(ui.Hex(colorText)).Role(ui.RoleHeading).Level(2)
		a.drawPaletteSection(c, p)
		dividerLine(c)
		a.drawPresetSection(c, p)
	})
}

// drawPaletteSection is the palette half: the palette chooser, the colour row
// (which becomes the colour-removal row while 色を削除 is on), and the hex field
// that adds a colour.
func (a *App) drawPaletteSection(c *ui.Context, p *replaySession) {
	active := a.activePalette()
	dialogSectionTitle(c, "パレット")
	ui.Row(c).FillWidth().Wrap().Gap(spaceXS).AlignItems(ui.Center).
		Role(ui.RoleRadioGroup).Label("パレット").Children(func() {
		for _, pal := range a.settings.palettes {
			on := pal.ID == active.ID
			button := ui.Button(c.Key("palette-"+pal.ID), pal.Name).
				FontSize(fontSizeMeta).Padding(2, spaceS).
				Role(ui.RoleRadio).Checked(on).
				Tooltip(fmt.Sprintf("%s (%d 色)", pal.Name, len(pal.Colors)))
			if on {
				button.Background(ui.Hex(colorAccent).Alpha(0.22)).
					Border(1, ui.Hex(colorAccent)).
					TextColor(ui.Hex(colorAccentStrong))
			}
			if button.Clicked() {
				a.setActivePalette(pal.ID)
				a.annotPresets.editingColors = false
				a.annotPresets.err = ""
				c.Invalidate()
			}
		}
		a.drawPaletteActions(c)
	})

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(spaceXS).Children(func() {
		ui.Textf(c, "色 %d/%d", len(active.Colors), maxPaletteColors).
			FontSize(fontSizeSmall).TextColor(ui.Hex(colorTextMuted)).Grow(1)
		label := "色を削除"
		if a.annotPresets.editingColors {
			label = "削除を終える"
		}
		if ui.Button(c.Key("palette-color-edit"), label).
			FontSize(fontSizeSmall).Padding(1, spaceS).
			Tooltip("パレットの色を削除する").Clicked() {
			a.annotPresets.editingColors = !a.annotPresets.editingColors
			a.annotPresets.err = ""
			c.Invalidate()
		}
	})

	ui.Row(c).FillWidth().Wrap().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
		for _, color := range active.Colors {
			if a.annotPresets.editingColors {
				a.drawRemoveColorChip(c, color, len(active.Colors))
			} else {
				a.drawPaletteColorChip(c, p, color)
			}
		}
	})

	ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
		drawColorPickerButton(c, "palette-color", &a.annotPresets.customColor,
			&a.annotPresets.customOpen, "カラーピッカーで描画色を選ぶ",
			func(hex string) { a.applyCustomDrawColor(p, hex) })
		input := ui.TextInput(c.Key("palette-hex"), &a.annotPresets.hex).
			Grow(1).MaxLength(7).
			Label("追加する色").Placeholder("#rrggbb").
			Tooltip("追加する色を 6 桁の hex で入力 (# は省略可)")
		add := ui.Button(c.Key("palette-add-color"), "追加").
			FontSize(fontSizeMeta).Padding(2, spaceS).
			Tooltip("入力した色をパレットに追加し、描画色にする")
		if add.Clicked() || input.Submitted() {
			a.addColorFromField(p)
			c.Invalidate()
		}
	})
	if a.annotPresets.err != "" {
		statusErrorLine(c, a.annotPresets.err)
	}
}

// drawPaletteActions is the ＋ that makes a copy of the active palette and, for
// a custom palette, the delete action that hands the rail back to the built-in.
func (a *App) drawPaletteActions(c *ui.Context) {
	add := ui.Button(c.Key("palette-add"), "").
		Size(hitSize, hitSize).Padding(0).
		Label("新しいパレット").
		Tooltip("今のパレットを複製して新しいパレットを作る")
	add.Children(func() {
		ui.Icon(c, uiIconPlus).Size(14, 14)
	})
	if add.Clicked() {
		if msg := a.addPalette(); msg != "" {
			a.annotPresets.err = msg
		} else {
			a.annotPresets.err = ""
			a.annotPresets.editingColors = false
		}
		c.Invalidate()
	}
	if !a.activePaletteCustom() {
		return
	}
	del := ui.Button(c.Key("palette-delete"), "").
		Size(hitSize, hitSize).Padding(0).
		Label("このパレットを削除").
		Tooltip("このパレットを削除する")
	del.Children(func() {
		ui.Icon(c, uiIconTrash).Size(14, 14).TextColor(ui.Hex(colorDanger))
	})
	if del.Clicked() {
		if a.deleteActivePalette() {
			a.annotPresets.editingColors = false
			a.annotPresets.err = ""
		}
		c.Invalidate()
	}
}

// drawPaletteColorChip is one colour of the active palette in the popover: a
// toggle that selects it for drawing. It is the way the colours past the rail's
// eighth are reachable. Its name says it is a palette entry (パレットの色), not
// the rail's own chip, so the two controls never read alike.
func (a *App) drawPaletteColorChip(c *ui.Context, p *replaySession, color string) {
	label := drawColorName(color)
	active := p != nil && p.drawColor == color
	button := ui.Button(c.Key("palette-color-"+color), "").
		Size(hitSize, hitSize).Padding(0).
		Role(ui.RoleToggleButton).
		Checked(active).
		Label("パレットの色: " + label).
		Tooltip("描画色にする: " + label + " (" + color + ")")
	button.Children(func() {
		box := ui.Box(c).Size(20, 20).Radius(4).
			Background(ui.Hex(color)).
			Border(1, controlBorder())
		if active {
			box.Border(2, ui.Hex(colorText))
		}
	})
	if button.Clicked() && p != nil {
		a.selectDrawColor(p, color)
		c.Invalidate()
	}
}

// drawRemoveColorChip is one colour of the active palette while the colour row
// is in its removal mode: the chip plus a ✕, deleting the colour from the
// palette. The palette always keeps at least one colour.
func (a *App) drawRemoveColorChip(c *ui.Context, color string, total int) {
	label := drawColorName(color)
	button := ui.Button(c.Key("palette-remove-"+color), "").
		Size(hitSize, hitSize).Padding(0).
		Label("色を削除: " + label).
		Tooltip("パレットから削除: " + label)
	if total <= 1 {
		button = button.Disabled(true).Tooltip("最後の色は削除できません")
	}
	button.Children(func() {
		box := ui.Box(c).Size(20, 20).Radius(4).
			Background(ui.Hex(color)).
			Border(1, ui.Hex(colorDanger))
		box.Children(func() {
			ui.Icon(c, uiIconClose).Size(12, 12).TextColor(ui.Hex(colorDanger))
		})
	})
	if total > 1 && button.Clicked() {
		if a.removePaletteColor(color) {
			a.annotPresets.err = ""
			c.Invalidate()
		}
	}
}

// addColorFromField validates the hex field, adds its colour to the active
// palette, selects it for drawing and clears the field. The reason a colour was
// rejected stays in the popover's error line.
func (a *App) addColorFromField(p *replaySession) {
	color, ok := normalizeHexColor(a.annotPresets.hex)
	if !ok {
		a.annotPresets.err = "色は 6 桁の hex（例: #38bdf8）で入力してください"
		return
	}
	if msg := a.addPaletteColor(color); msg != "" {
		a.annotPresets.err = msg
		return
	}
	if p != nil {
		a.selectDrawColor(p, color)
	}
	a.annotPresets.hex = ""
	a.annotPresets.err = ""
}

// uiColorHex is the #rrggbb form of a native picker colour, which has no alpha
// channel in the palette model.
func uiColorHex(c ui.Color) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

// drawColorPickerButton is the one visual colour-picking affordance: a
// labelled swatch that opens the native HSV picker in its own popover. The
// picker's drag changes only move *color; onCommit runs once when the popover
// closes with the final #rrggbb, so live dragging never pollutes a palette or
// the undo history.
func drawColorPickerButton(c *ui.Context, key string, color *ui.Color, open *bool, label string, onCommit func(string)) {
	btn := ui.Button(c.Key(key+"-open"), "").Height(hitSize).Padding(2, spaceS).
		Label(label).Tooltip("視覚的に色を選ぶ（閉じると適用）")
	btn.Children(func() {
		ui.Row(c).Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(18, 18).Radius(4).
				Background(*color).Border(1, controlBorder())
			ui.Text(c, "色を選ぶ").FontSize(fontSizeMeta).TextColor(ui.Hex(colorText))
		})
	})
	if btn.Clicked() {
		*open = !*open
		c.Invalidate()
	}
	if !*open {
		return
	}
	pop := ui.Popover(c, btn, open, func() {
		ui.Column(c).Width(260).Gap(spaceS).Children(func() {
			picker := ui.ColorPicker(c.Key(key+"-picker"), color)
			if picker.Changed() {
				c.Invalidate()
			}
			ui.Text(c, "閉じるとこの色を適用").FontSize(fontSizeMeta).
				TextColor(ui.Hex(colorTextMuted))
		})
	})
	if pop.Dismissed() {
		if onCommit != nil {
			onCommit(uiColorHex(*color))
		}
		c.Invalidate()
	}
}

// closePaletteColorPicker commits a colour chosen in the palette's visual
// picker when the parent palette popover closes directly, before the picker's
// own dismiss handler could run. It is a no-op when the picker is closed.
func (a *App) closePaletteColorPicker(p *replaySession) {
	if !a.annotPresets.customOpen {
		return
	}
	a.annotPresets.customOpen = false
	a.applyCustomDrawColor(p, uiColorHex(a.annotPresets.customColor))
}

// applyCustomDrawColor makes a colour chosen in the visual picker the stroke
// colour and adds it to the active palette when there is room. A palette that
// is full or already holds the colour still lets the user draw with it.
func (a *App) applyCustomDrawColor(p *replaySession, raw string) {
	color, ok := normalizeHexColor(raw)
	if !ok {
		return
	}
	_ = a.addPaletteColor(color)
	if p != nil {
		a.selectDrawColor(p, color)
	}
}

// drawPresetSection is the preset half: the save row (a name and one verb) over
// the list of built-in and saved looks.
func (a *App) drawPresetSection(c *ui.Context, p *replaySession) {
	dialogSectionTitle(c, "線のプリセット")
	ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
		input := ui.TextInput(c.Key("preset-name"), &a.annotPresets.name).
			Grow(1).MaxLength(maxPresetNameRunes).
			Label("プリセット名").
			Placeholder("プリセット名 (任意)").
			Tooltip("空のまま保存すると プリセット N になります")
		save := ui.Button(c.Key("preset-save"), "保存").
			FontSize(fontSizeMeta).Padding(2, spaceS).
			Tooltip("今の線の種類・破線・幅・色をプリセットとして保存")
		if save.Clicked() || input.Submitted() {
			if _, msg := a.saveCurrentPreset(p, a.annotPresets.name); msg != "" {
				a.annotPresets.err = msg
			} else {
				a.annotPresets.name = ""
				a.annotPresets.err = ""
			}
			c.Invalidate()
		}
	})
	list := ui.Scroll(c).FillWidth().MaxHeight(drawPresetListHeight)
	list.TrackScroll(&a.annotPresets.scroll)
	list.Children(func() {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			for _, preset := range a.allPresets() {
				a.drawPresetRow(c, p, preset)
			}
		})
	})
}

// drawPresetRow is one preset: the whole row applies it, and a user preset
// carries its own delete action on the right. The four built-ins have no delete:
// they are the baseline the rail always offers.
func (a *App) drawPresetRow(c *ui.Context, p *replaySession, preset annotationPreset) {
	applied := p != nil && p.drawPreset == preset.ID
	ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
		apply := ui.Button(c.Key("preset-apply-"+preset.ID), "").
			Grow(1).MinHeight(hitSize).Padding(2, spaceS).
			Label("プリセットを適用: " + preset.Name).
			Tooltip(preset.Name + " — " + presetSummary(preset))
		if applied {
			apply.Background(ui.Hex(colorAccent).Alpha(0.22)).
				Border(1, ui.Hex(colorAccent))
		}
		apply.Children(func() {
			ui.Text(c, preset.Name).FontSize(fontSizeMeta).Bold().
				TextColor(ui.Hex(colorText)).Width(64).SingleLine()
			preview := preset
			ui.Box(c).Grow(1).Height(22).Draw(func(pt *ui.Painter, r ui.Rect) {
				if r.W < 20 || r.H < 4 {
					return
				}
				midY := r.Y + r.H/2
				pad := float32(6)
				pts := [][2]float32{{r.X + pad, midY}, {r.X + r.W - pad, midY}}
				style := preview.Style
				paint := markPaintFor(&session.TacticalAnnotation{
					Kind:  preview.Kind,
					Width: preview.Width,
					Style: &style,
				})
				paintMarkDIPs(pt, pts, ui.Hex(preview.Color), paint.width, paint.style, ui.Color{})
			})
		})
		if apply.Clicked() {
			a.applyAnnotationPreset(p, preset)
			a.annotPresets.open = false
			c.Invalidate()
		}
		if preset.IsBuiltin() {
			return
		}
		del := ui.Button(c.Key("preset-delete-"+preset.ID), "").
			Size(hitSize, hitSize).Padding(0).
			Label("プリセットを削除: " + preset.Name).
			Tooltip("プリセットを削除")
		del.Children(func() {
			ui.Icon(c, uiIconTrash).Size(14, 14)
		})
		if del.Clicked() {
			a.deletePreset(p, preset.ID)
			a.annotPresets.err = ""
			c.Invalidate()
		}
	})
}

func (p *replaySession) activeLineStyle() (session.AnnotationStyle, float64) {
	if p == nil {
		return kindDefaultStyle(annotationKindArrow), 3
	}
	if p.selected.valid() {
		for i := range p.annotations {
			if p.annotations[i].ID == p.selected.id {
				var st session.AnnotationStyle
				if p.annotations[i].Style != nil {
					st = *p.annotations[i].Style
				} else {
					st = kindDefaultStyle(p.annotations[i].Kind)
				}
				w := p.annotations[i].Width
				if w <= 0 {
					w = 3
				}
				return st, w
			}
		}
	}
	tool := p.tool
	if tool != toolPen && tool != toolArrow {
		tool = toolArrow
	}
	st, w := p.currentMarkStyle(tool)
	if w <= 0 {
		w = 3
	}
	return st, w
}

func (a *App) applyLineStyleEdit(p *replaySession, mutate func(*session.AnnotationStyle, *float64)) {
	if p == nil {
		return
	}
	st, w := p.activeLineStyle()
	mutate(&st, &w)
	if p.selected.valid() {
		for i := range p.annotations {
			if p.annotations[i].ID == p.selected.id {
				p.pushUndo()
				stCopy := st
				p.annotations[i].Style = &stCopy
				p.annotations[i].Width = w
				p.commitDrawing()
				return
			}
		}
	}
	stCopy := st
	p.drawStyle = &stCopy
	p.drawWidth = w
	p.drawPreset = ""
}

func (a *App) drawLineStyleRow(c *ui.Context, p *replaySession, keyPrefix string, st session.AnnotationStyle, w float64) {
	capChoices := []struct{ id, lbl, tip string }{
		{session.CapNone, "—", "なし"},
		{session.CapArrow, "▸", "矢印"},
		{session.CapDot, "●", "丸"},
		{session.CapBar, "|", "棒"},
	}
	dashChoices := []struct{ id, lbl, tip string }{
		{session.DashSolid, "━━", "実線"},
		{session.DashDashed, "- -", "破線"},
		{session.DashDotted, "···", "点線"},
	}
	widthChoices := []struct {
		w   float64
		lbl string
	}{
		{2, "細"},
		{3, "中"},
		{5, "太"},
	}

	isRuler := p.tool == toolRuler
	if p.tool == toolArrow || p.tool == toolPen || isRuler {
		ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
			for _, mode := range []struct {
				free bool
				lbl  string
			}{
				{false, "直線"},
				{true, "フリー"},
			} {
				on := (isRuler && p.rulerFreehand == mode.free) || (!isRuler && (p.tool == toolPen) == mode.free)
				btn := ui.Button(c.Key(keyPrefix+"mode-"+mode.lbl), mode.lbl).Height(22).Padding(0, 7)
				if on {
					btn.Background(ui.Hex(colorAccent).Alpha(0.22)).
						Border(1, ui.Hex(colorAccent)).TextColor(ui.Hex(colorAccentStrong))
				}
				if btn.Clicked() {
					if isRuler {
						p.rulerFreehand = mode.free
					} else {
						target := toolArrow
						if mode.free {
							target = toolPen
						}
						// Preserve an explicit style or a style copied from a
						// selected line. With no explicit style the new tool
						// must use its own default: freehand has no end cap,
						// straight has an arrowhead. Carrying the previous
						// tool's implicit default here made freehand strokes
						// grow arrows and straight lines lose them.
						preserve := p.drawStyle != nil || p.selected.valid()
						curSt, curW := p.activeLineStyle()
						a.setAndPersistTool(p, target)
						if preserve {
							stCopy := curSt
							p.drawStyle = &stCopy
							p.drawWidth = curW
						} else {
							p.clearMarkStyle()
						}
					}
					c.Invalidate()
				}
			}
			// Ruler was previously reachable only through the M key. Give it
			// the same visible mode button as straight/free so a mouse user
			// can choose it from the line context bar.
			ruler := ui.Button(c.Key(keyPrefix+"mode-定規"), "定規").Height(22).Padding(0, 7).
				Tooltip("距離計測定規 (M)")
			if isRuler {
				ruler.Background(ui.Hex(colorAccent).Alpha(0.22)).
					Border(1, ui.Hex(colorAccent)).TextColor(ui.Hex(colorAccentStrong))
			}
			if ruler.Clicked() && !isRuler {
				a.setAndPersistTool(p, toolRuler)
				c.Invalidate()
			}
		})
	}

	if !isRuler {
		ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "始点").FontSize(fontSizeSmall).TextColor(ui.Hex(colorTextMuted))
			for _, ch := range capChoices {
				ch := ch
				lbl := ch.lbl
				if ch.id == session.CapArrow {
					lbl = "◂"
				}
				on := st.StartCap == ch.id
				btn := ui.Button(c.Key(keyPrefix+"sc-"+ch.id), lbl).Height(22).Padding(0, 6).Tooltip("始点: " + ch.tip)
				if on {
					btn.Background(ui.Hex(colorAccent).Alpha(0.22)).
						Border(1, ui.Hex(colorAccent)).TextColor(ui.Hex(colorAccentStrong))
				}
				if btn.Clicked() {
					a.applyLineStyleEdit(p, func(s *session.AnnotationStyle, _ *float64) { s.StartCap = ch.id })
					c.Invalidate()
				}
			}
		})

		ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "線").FontSize(fontSizeSmall).TextColor(ui.Hex(colorTextMuted))
			for _, ch := range dashChoices {
				ch := ch
				on := st.Dash == ch.id || (st.Dash == "" && ch.id == session.DashSolid)
				btn := ui.Button(c.Key(keyPrefix+"ds-"+ch.id), ch.lbl).Height(22).Padding(0, 6).Tooltip("線種: " + ch.tip)
				if on {
					btn.Background(ui.Hex(colorAccent).Alpha(0.22)).
						Border(1, ui.Hex(colorAccent)).TextColor(ui.Hex(colorAccentStrong))
				}
				if btn.Clicked() {
					a.applyLineStyleEdit(p, func(s *session.AnnotationStyle, _ *float64) { s.Dash = ch.id })
					c.Invalidate()
				}
			}
		})

		ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "終点").FontSize(fontSizeSmall).TextColor(ui.Hex(colorTextMuted))
			for _, ch := range capChoices {
				ch := ch
				on := st.EndCap == ch.id
				btn := ui.Button(c.Key(keyPrefix+"ec-"+ch.id), ch.lbl).Height(22).Padding(0, 6).Tooltip("終点: " + ch.tip)
				if on {
					btn.Background(ui.Hex(colorAccent).Alpha(0.22)).
						Border(1, ui.Hex(colorAccent)).TextColor(ui.Hex(colorAccentStrong))
				}
				if btn.Clicked() {
					a.applyLineStyleEdit(p, func(s *session.AnnotationStyle, _ *float64) { s.EndCap = ch.id })
					c.Invalidate()
				}
			}
		})

		ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
			for _, wc := range widthChoices {
				wc := wc
				on := w == wc.w
				btn := ui.Button(c.Key(keyPrefix+"w-"+wc.lbl), wc.lbl).Height(22).Padding(0, 6).Tooltip("太さ: " + wc.lbl)
				if on {
					btn.Background(ui.Hex(colorAccent).Alpha(0.22)).
						Border(1, ui.Hex(colorAccent)).TextColor(ui.Hex(colorAccentStrong))
				}
				if btn.Clicked() {
					a.applyLineStyleEdit(p, func(_ *session.AnnotationStyle, wp *float64) { *wp = wc.w })
					c.Invalidate()
				}
			}
		})
	}

	distOn := isRuler || p.lineShowDist
	if p.selected.valid() {
		for i := range p.annotations {
			if p.annotations[i].ID == p.selected.id {
				distOn = p.annotations[i].Label != ""
				break
			}
		}
	}
	distBtn := ui.Button(c.Key(keyPrefix+"dist"), "距離").Height(22).Padding(0, 8).
		Tooltip("線に距離・移動時間を表示 (定規統合)")
	if distOn {
		distBtn.Background(ui.Hex(colorSelection).Alpha(0.22)).
			Border(1, ui.Hex(colorSelection)).TextColor(ui.Hex(colorSelection))
	}
	if distBtn.Clicked() {
		if p.selected.valid() {
			for i := range p.annotations {
				if p.annotations[i].ID == p.selected.id {
					p.pushUndo()
					if p.annotations[i].Label != "" {
						p.annotations[i].Label = ""
					} else {
						p.annotations[i].Label = session.RulerLabelForPoints(p.annotations[i].Points, p.rulerWeapon)
					}
					p.commitDrawing()
					break
				}
			}
		} else if isRuler {
			p.lineShowDist = false
			target := toolArrow
			if p.rulerFreehand {
				target = toolPen
			}
			a.setAndPersistTool(p, target)
		} else {
			p.lineShowDist = !p.lineShowDist
		}
		c.Invalidate()
	}

	if distOn && len(session.RulerWeapons) > 0 {
		curW := p.rulerWeapon
		if curW == "" {
			curW = "both"
		}
		curIdx := 0
		for i, rw := range session.RulerWeapons {
			if rw.ID == curW {
				curIdx = i
				break
			}
		}
		curLabel := session.RulerWeapons[curIdx].Label
		btn := ui.Button(c.Key(keyPrefix+"rw-cycle"), curLabel+" ▾").Height(22).Padding(0, 8).
			Tooltip("クリックで移動速度プリセットを切替（近接/ライフル・ナイフ・ピストル/SMG・ライフル・オペレーター・歩き・ネオン走）").
			Background(ui.Hex(colorSelection).Alpha(0.16)).
			Border(1, ui.Hex(colorSelection).Alpha(0.7)).TextColor(ui.Hex(colorSelection))
		if btn.Clicked() {
			next := session.RulerWeapons[(curIdx+1)%len(session.RulerWeapons)]
			p.rulerWeapon = next.ID
			if p.selected.valid() {
				for i := range p.annotations {
					if p.annotations[i].ID == p.selected.id && p.annotations[i].Label != "" {
						p.pushUndo()
						p.annotations[i].Label = session.RulerLabelForPoints(p.annotations[i].Points, p.rulerWeapon)
						p.commitDrawing()
						break
					}
				}
			}
			c.Invalidate()
		}
	}
}

func (a *App) mapFloatingContextOverlay(c *ui.Context, p *replaySession) {
	if p == nil {
		return
	}
	selIDs := p.selectedStratTokenIDs()
	hasTokens := p.stratBoard != nil && len(selIDs) > 0
	isLine := p.tool == toolArrow || p.tool == toolPen || p.tool == toolRuler
	hasSelectedLine := p.selected.valid()
	if !hasTokens && !isLine && !hasSelectedLine {
		return
	}

	ui.Row(c).Absolute().Left(12).Right(12).Bottom(12).Justify(ui.Center).Children(func() {
		borderCol := ui.Hex(colorBorderDecorative)
		if hasTokens {
			borderCol = ui.Hex(colorSelection).Alpha(0.55)
		}
		ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).
			Padding(5, 10).Radius(8).
			Background(ui.Hex(colorBGPanel).Alpha(0.94)).
			Border(1, borderCol).Children(func() {
			if hasTokens {
				a.drawFloatingTokenInspector(c, p, selIDs)
				return
			}
			st, w := p.activeLineStyle()
			a.drawLineStyleRow(c, p, "ctx-", st, w)
		})
	})
}

func (a *App) drawFloatingTokenInspector(c *ui.Context, p *replaySession, selIDs []string) {
	step := p.currentStratStep()
	if step == nil {
		return
	}
	primary := step.FindToken(p.selectedTokenID)
	if len(selIDs) > 1 {
		ui.Textf(c, "%d件", len(selIDs)).FontSize(fontSizeMeta).Bold().TextColor(ui.Hex(colorSelection))
	}
	if primary != nil && (primary.Shape == tactical.ShapeCircle || primary.Shape == tactical.ShapeCone ||
		primary.Kind == tactical.TokenSmoke || primary.Kind == tactical.TokenMolly || primary.Kind == tactical.TokenCone) {
		vis := primary.RangeVisible()
		rLbl := "範囲"
		btn := ui.Button(c.Key("tok-range"), rLbl).Height(22).Padding(0, 7).
			Tooltip("スキル範囲円の表示 / アイコンのみ表示を切替")
		if vis {
			btn.Background(ui.Hex(colorAccent).Alpha(0.22)).
				Border(1, ui.Hex(colorAccent)).TextColor(ui.Hex(colorAccentStrong))
		}
		if btn.Clicked() {
			p.pushUndo()
			for _, id := range selIDs {
				step.SetTokenShowRange(id, !vis)
			}
			a.saveStratBoard(p)
			c.Invalidate()
		}
	}
	if primary != nil && primary.Kind == tactical.TokenAgent {
		curTeam := "ATK"
		nextTeam := "defender"
		if primary.Team == "defender" {
			curTeam = "DEF"
			nextTeam = "attacker"
		}
		if ui.Button(c.Key("tok-team"), curTeam+"切替").Height(22).Padding(0, 7).Clicked() {
			p.pushUndo()
			for _, id := range selIDs {
				step.SetTokenTeam(id, nextTeam)
			}
			a.saveStratBoard(p)
			c.Invalidate()
		}
	}
	if len(selIDs) == 1 && primary != nil {
		for _, zop := range []struct {
			k, lbl, tip string
			fn          func(string) bool
		}{
			{"z-top", "最前面", "最前面へ移動", step.BringTokenToFront},
			{"z-up", "▲", "1つ前面へ", step.MoveTokenForward},
			{"z-dn", "▼", "1つ背面へ", step.MoveTokenBackward},
			{"z-bot", "最背面", "最背面へ移動", step.SendTokenToBack},
		} {
			if ui.Button(c.Key(zop.k), zop.lbl).Height(22).Padding(0, 6).Tooltip(zop.tip).Clicked() {
				snap := p.snapshot()
				if zop.fn(primary.ID) {
					p.pushUndoWith(snap)
					a.saveStratBoard(p)
					c.Invalidate()
				}
			}
		}
	}
	// Colour choices are visual: a fixed twelve-colour palette plus a native
	// colour well (visual picker), so nobody has to guess a colour from hex.
	for _, hex := range tactical.TokenColorChoices() {
		hex := hex
		sw := ui.Button(c.Key("tok-col-"+hex), "").Width(22).Height(22).Padding(0, 0).
			Label("選択駒の色: " + drawColorName(hex)).
			Tooltip("色を変更: " + drawColorName(hex) + " (" + hex + ")")
		sw.Draw(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(r, ui.Hex(hex), 5)
			if primary != nil && strings.EqualFold(primary.Color, hex) {
				pt.Stroke(r, ui.Hex(colorText), 5, 2)
			}
		})
		if sw.Clicked() {
			if a.setSelectedStratTokenColor(p, hex) {
				p.tokenColorPick = ui.Hex(hex)
				c.Invalidate()
			}
		}
	}
	pickerFor := ""
	if primary != nil {
		pickerFor = primary.ID
	}
	if p.tokenColorPickFor != pickerFor {
		p.tokenColorPickFor = pickerFor
		p.tokenColorPickOpen = false
		if primary != nil {
			p.tokenColorPick = ui.Hex(primary.Color)
		} else {
			p.tokenColorPick = ui.Hex(colorAccent)
		}
	}
	drawColorPickerButton(c, "tok-color", &p.tokenColorPick, &p.tokenColorPickOpen,
		"カラーピッカーで選択駒の色を選ぶ",
		func(hex string) {
			if a.setSelectedStratTokenColor(p, hex) {
				p.tokenColorPick = ui.Hex(hex)
			}
		})
	if ui.Button(c.Key("tok-dup"), "複製").Height(22).Padding(0, 7).Tooltip("選択駒を複製 (Ctrl+D)").Clicked() {
		if p.duplicateSelectedStratTokens() {
			a.saveStratBoard(p)
			c.Invalidate()
		}
	}
	if ui.Button(c.Key("tok-del"), "削除").Height(22).Padding(0, 7).Label("選択駒を削除").Tooltip("選択中の駒を削除 (Delete)").Clicked() {
		p.deleteSelectedStratToken()
		a.saveStratBoard(p)
		c.Invalidate()
	}
}
