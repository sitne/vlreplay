package nativeui

// UI tests for the palette/preset popover (drawpresetview.go): applying a
// preset to the look of the next mark, switching the active palette under the
// toolbar's swatch row, managing custom palettes and user presets, and the
// toolbar's height staying one row.

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
)

// TestPresetApplySwitchesColorAndStyle is requirement (d): applying a preset
// switches the stroke colour and the style state the next mark is drawn with,
// selects the preset's kind of tool, and the built-ins cover the four looks the
// rail relies on.
func TestPresetApplySwitchesColorAndStyle(t *testing.T) {
	h := newPortableDialogHarness(t, 1100, 780)
	a, tt := h.app, h.tt
	p := a.rep

	openDrawPresetPopover(t, tt, a)
	if err := tt.Click("プリセットを適用: 破線"); err != nil {
		t.Fatalf("apply 破線: %v", err)
	}
	tt.Frame()
	if p.drawColor != "#38bdf8" {
		t.Errorf("draw colour = %q after applying 破線, want #38bdf8", p.drawColor)
	}
	if p.drawStyle == nil || p.drawStyle.Dash != session.DashDashed || p.drawStyle.EndCap != session.CapNone {
		t.Errorf("style after applying 破線 = %+v, want a dashed line with no cap", p.drawStyle)
	}
	if p.drawWidth != 0 {
		t.Errorf("width after applying 破線 = %v, want the renderer default", p.drawWidth)
	}
	if p.tool != toolArrow {
		t.Errorf("tool after applying 破線 = %v, want the straight tool", p.tool)
	}
	if p.drawPreset != presetDashedID {
		t.Errorf("applied preset = %q, want %q", p.drawPreset, presetDashedID)
	}
	if a.settings.tool != toolArrow || a.settings.drawColor != "#38bdf8" {
		t.Errorf("persisted tool/colour = %v/%q, want arrow/#38bdf8", a.settings.tool, a.settings.drawColor)
	}
	if a.annotPresets.open {
		t.Error("the popover stayed open after applying a preset")
	}

	// 強調 is the heavier arrow: the straight kind, width 4.5 (heavier than default ArrowWidth 2.8), an end arrowhead.
	openDrawPresetPopover(t, tt, a)
	if err := tt.Click("プリセットを適用: 強調"); err != nil {
		t.Fatalf("apply 強調: %v", err)
	}
	tt.Frame()
	if p.tool != toolArrow {
		t.Errorf("tool after applying 強調 = %v, want the straight tool", p.tool)
	}
	if p.drawStyle == nil || p.drawStyle.EndCap != session.CapArrow {
		t.Errorf("style after applying 強調 = %+v, want an end arrowhead", p.drawStyle)
	}
	if p.drawWidth != 4.5 {
		t.Errorf("width after applying 強調 = %v, want 4.5", p.drawWidth)
	}
	if p.drawColor != "#ef4444" || p.drawPreset != presetEmphasisID {
		t.Errorf("colour/preset after applying 強調 = %q/%q, want #ef4444/%q",
			p.drawColor, p.drawPreset, presetEmphasisID)
	}

	// 直線 is the same straight kind without a head: the arrowhead is a cap,
	// not the tool's fixed look.
	openDrawPresetPopover(t, tt, a)
	if err := tt.Click("プリセットを適用: 直線"); err != nil {
		t.Fatalf("apply 直線: %v", err)
	}
	tt.Frame()
	if p.drawStyle == nil || p.drawStyle.EndCap != session.CapNone {
		t.Errorf("style after applying 直線 = %+v, want no cap", p.drawStyle)
	}

	// Choosing another drawing tool drops the preset's look: the new tool starts
	// from its own default rather than inheriting a saved style for another kind.
	if err := tt.Click("フリー"); err != nil {
		t.Fatalf("click フリー: %v", err)
	}
	tt.Frame()
	if p.drawStyle == nil || p.drawWidth != 3 {
		t.Errorf("the フリー tool should preserve unified line style: style=%+v width=%v",
			p.drawStyle, p.drawWidth)
	}
}

// TestPresetStylesTheCommittedMark is the seam's regression test: the style a
// preset installs must reach the mark a drag commits, not just the rail's state.
// Applying 破線 (a dashed straight line) and drawing with the 直線 tool commits a
// dashed mark; switching to フリー draws the freehand tool's own solid, uncapped
// default again.
func TestPresetStylesTheCommittedMark(t *testing.T) {
	h := newPortableDialogHarness(t, 1100, 780)
	a, tt := h.app, h.tt
	p := a.rep
	if p.mapAsset == nil {
		p.mapAsset = testMapAsset()
	}

	openDrawPresetPopover(t, tt, a)
	if err := tt.Click("プリセットを適用: 破線"); err != nil {
		t.Fatalf("apply 破線: %v", err)
	}
	tt.Frame()
	if p.tool != toolArrow {
		t.Fatalf("tool after applying 破線 = %v, want the straight tool", p.tool)
	}

	r := p.mapBounds
	cx, cy := r.X+r.W*0.4, r.Y+r.H*0.45
	tt.Press(cx-80, cy-50)
	tt.Move(cx, cy)
	tt.Move(cx+80, cy+50)
	tt.Release(cx+80, cy+50)
	tt.Frame()
	if len(p.annotations) != 1 {
		t.Fatalf("%d annotations after drawing with 破線, want 1: %+v", len(p.annotations), p.annotations)
	}
	mark := p.annotations[0]
	if mark.Style == nil || mark.Style.Dash != session.DashDashed {
		t.Errorf("committed mark style = %+v, want the 破線 preset's dashed style", mark.Style)
	}
	if mark.Kind != annotationKindArrow {
		t.Errorf("committed mark kind = %q, want the straight kind", mark.Kind)
	}
	if mark.PresetID != presetDashedID {
		t.Errorf("committed mark preset = %q, want %q", mark.PresetID, presetDashedID)
	}
	if mark.Width != 0 {
		t.Errorf("committed mark width = %v, want the preset's default", mark.Width)
	}

	// Switching the drawing tool returns to that tool's default look: the
	// freehand mark must not inherit the preset's dash.
	if err := tt.Click("フリー"); err != nil {
		t.Fatalf("click フリー: %v", err)
	}
	tt.Frame()
	tt.Press(cx-70, cy+30)
	tt.Move(cx-10, cy+30)
	tt.Move(cx+50, cy+30)
	tt.Release(cx+50, cy+30)
	tt.Frame()
	if len(p.annotations) != 2 {
		t.Fatalf("%d annotations after drawing with フリー, want 2", len(p.annotations))
	}
	free := p.annotations[1]
	if free.Style == nil || free.Style.Dash != session.DashDashed {
		t.Errorf("freehand mark style = %+v, want preserved dashed style", free.Style)
	}
}

// TestPaletteSwitchChangesSwatches is requirement (e): switching the active
// palette swaps the popover's colour row for that palette's colours, and its
// chips select and persist a colour like the original four did. The rail keeps
// one swatch — the current colour — whichever palette is active.
func TestPaletteSwitchChangesSwatches(t *testing.T) {
	h := newPortableDialogHarness(t, 1100, 780)
	a, tt := h.app, h.tt
	if _, ok := tt.AccessByRole(ui.RoleButton, "描画色: 黄"); !ok {
		t.Fatalf("the rail's swatch does not name the default colour; texts: %q", tt.Texts())
	}

	openDrawPresetPopover(t, tt, a)
	if err := tt.Click("チーム"); err != nil {
		t.Fatalf("switch to チーム: %v", err)
	}
	tt.Frame()
	if a.settings.activePalette != paletteTeamID {
		t.Errorf("active palette = %q, want %q", a.settings.activePalette, paletteTeamID)
	}
	for _, name := range []string{"パレットの色: 黄", "パレットの色: シアン", "パレットの色: 赤", "パレットの色: 白"} {
		if _, ok := tt.AccessByRole(ui.RoleToggleButton, name); ok {
			t.Errorf("the popover still shows the tactical %q after switching palettes", name)
		}
	}
	for _, name := range []string{"パレットの色: ミント", "パレットの色: レッド", "パレットの色: アンバー", "パレットの色: オフホワイト"} {
		if _, ok := tt.AccessByRole(ui.RoleToggleButton, name); !ok {
			t.Errorf("the popover is missing the team %q colour; texts: %q", name, tt.Texts())
		}
	}

	// Pick a colour from the new palette's row.
	if err := tt.Click("パレットの色: ミント"); err != nil {
		t.Fatalf("click the team ミント colour: %v", err)
	}
	tt.Frame()
	if a.rep.drawColor != "#1de9b6" {
		t.Errorf("draw colour = %q after clicking ミント, want #1de9b6", a.rep.drawColor)
	}
	if a.settings.drawColor != "#1de9b6" {
		t.Errorf("persisted draw colour = %q, want #1de9b6", a.settings.drawColor)
	}
	// The rail's one swatch follows the selection.
	if _, ok := tt.AccessByRole(ui.RoleButton, "描画色: ミント"); !ok {
		t.Errorf("the rail's swatch did not follow the chosen colour; access: %+v", tt.AccessAll())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// The palette choice and the colour survive a restart.
	a2 := New(h.paths)
	if a2.settings.activePalette != paletteTeamID || a2.settings.drawColor != "#1de9b6" {
		t.Errorf("after a restart palette/colour = %q/%q, want %q/#1de9b6",
			a2.settings.activePalette, a2.settings.drawColor, paletteTeamID)
	}
}

// TestCustomPaletteAddAndDelete covers the custom palette lifecycle: ＋ copies
// the active palette under a new name, delete hands the rail back to the
// built-in, and only a custom palette offers the delete.
func TestCustomPaletteAddAndDelete(t *testing.T) {
	h := newPortableDialogHarness(t, 1100, 780)
	a, tt := h.app, h.tt
	base := len(a.settings.palettes)
	tactical := paletteByID(t, a, paletteTacticalID)

	openDrawPresetPopover(t, tt, a)
	if _, ok := tt.Access("このパレットを削除"); ok {
		t.Fatal("a built-in palette offers a delete")
	}
	if err := tt.Click("新しいパレット"); err != nil {
		t.Fatalf("click 新しいパレット: %v", err)
	}
	tt.Frame()
	if got := len(a.settings.palettes); got != base+1 {
		t.Fatalf("app holds %d palettes after adding one, want %d", got, base+1)
	}
	custom := a.activePalette()
	if custom.IsBuiltin() {
		t.Fatalf("the new palette is a built-in: %+v", custom)
	}
	if custom.Name != "カスタム 1" {
		t.Errorf("the new palette is named %q, want カスタム 1", custom.Name)
	}
	if len(custom.Colors) != len(tactical.Colors) {
		t.Errorf("the new palette copies %d colours, want the active palette's %d",
			len(custom.Colors), len(tactical.Colors))
	}
	if _, ok := tt.Access("このパレットを削除"); !ok {
		t.Fatalf("the custom palette offers no delete; texts: %q", tt.Texts())
	}

	if err := tt.Click("このパレットを削除"); err != nil {
		t.Fatalf("delete the custom palette: %v", err)
	}
	tt.Frame()
	if a.settings.activePalette != paletteTacticalID {
		t.Errorf("active palette after deleting the custom one = %q, want %q",
			a.settings.activePalette, paletteTacticalID)
	}
	if got := len(a.settings.palettes); got != base {
		t.Errorf("app holds %d palettes after deleting the custom one, want %d", got, base)
	}
	if _, ok := tt.Access("このパレットを削除"); ok {
		t.Error("the built-in palette offers a delete after the custom one went")
	}
}

// TestPresetSaveAndDelete covers the user preset lifecycle: a saved look is
// listed, applying it marks it as the current one, and deleting it removes only
// the preset — the built-ins stay and cannot be deleted.
func TestPresetSaveAndDelete(t *testing.T) {
	h := newPortableDialogHarness(t, 1100, 780)
	a, tt := h.app, h.tt

	openDrawPresetPopover(t, tt, a)
	typeIntoDrawPresetField(t, tt, "プリセット名", "消す線")
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click 保存: %v", err)
	}
	tt.Frame()
	saved := presetByName(t, a, "消す線")
	if _, ok := tt.Access("プリセットを削除: 消す線"); !ok {
		t.Fatalf("the saved preset has no delete control; texts: %q", tt.Texts())
	}
	if _, ok := tt.Access("プリセットを削除: 矢印"); ok {
		t.Error("a built-in preset offers a delete")
	}
	if err := tt.Click("プリセットを適用: 消す線"); err != nil {
		t.Fatalf("apply the saved preset: %v", err)
	}
	tt.Frame()
	if a.rep.drawPreset != saved.ID {
		t.Fatalf("applied preset = %q, want the saved one %q", a.rep.drawPreset, saved.ID)
	}

	// Deleting the applied preset keeps its look but forgets its identity, and
	// the other presets are untouched.
	openDrawPresetPopover(t, tt, a)
	if err := tt.Click("プリセットを削除: 消す線"); err != nil {
		t.Fatalf("delete the saved preset: %v", err)
	}
	tt.Frame()
	for _, preset := range a.allPresets() {
		if preset.Name == "消す線" {
			t.Fatalf("the deleted preset is still listed: %+v", preset)
		}
	}
	if a.rep.drawPreset != "" {
		t.Errorf("the deleted preset is still the applied one: %q", a.rep.drawPreset)
	}
	if len(a.allPresets()) != len(builtinPresets()) {
		t.Errorf("app holds %d presets, want only the %d built-ins", len(a.allPresets()), len(builtinPresets()))
	}
}

// TestPalettePopoverDismisses pins the popover's two ways out and what they must
// not do: Escape closes the panel without reaching the replay screen's own
// Escape layers (the tool, the drawer, the way back to the library), and a press
// outside closes it without leaving a drawing on the map.
func TestPalettePopoverDismisses(t *testing.T) {
	h := newPortableDialogHarness(t, 1100, 780)
	a, tt := h.app, h.tt

	openDrawPresetPopover(t, tt, a)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.annotPresets.open {
		t.Fatal("Escape left the palette popover open")
	}
	if a.rep == nil || a.screen != screenReplay {
		t.Fatal("Escape on the popover left the replay screen")
	}

	openDrawPresetPopover(t, tt, a)
	r := a.rep.mapBounds
	tt.ClickAt(r.X+12, r.Y+100) // on the map, clear of the panel
	tt.Frame()
	if a.annotPresets.open {
		t.Fatal("a press outside left the palette popover open")
	}
	if got := len(a.rep.annotations); got != 0 {
		t.Errorf("a press outside the popover drew %d marks", got)
	}
}

// TestPalettePopoverKeepsTheRailHeight pins the layout constraint that the old
// one-row strip carried: adding colours to the palette and opening the popover
// change neither the rail's height nor the map's, at the default window and at
// the shipped 960×600 floor. The rail shows one swatch whatever the palette
// holds, and the popover is an overlay.
func TestPalettePopoverKeepsTheRailHeight(t *testing.T) {
	for _, size := range [][2]int{{1100, 780}, {960, 600}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			h := newPortableDialogHarness(t, size[0], size[1])
			a, tt := h.app, h.tt
			tt.Frame()
			before, ok := tt.AccessByRole(ui.RoleToolbar, "作戦ツールバー")
			if !ok {
				t.Fatalf("no toolbar; texts: %q", tt.Texts())
			}
			mapBefore := a.rep.mapBounds

			// Fill the active palette to its twelve-colour cap.
			for i := len(a.activePalette().Colors); i < maxPaletteColors; i++ {
				if msg := a.addPaletteColor(fmt.Sprintf("#%06x", 0x404040+i)); msg != "" {
					t.Fatalf("add colour %d: %q", i, msg)
				}
			}
			tt.Frame()
			if got := len(a.activePalette().Colors); got != maxPaletteColors {
				t.Fatalf("the palette holds %d colours, want %d", got, maxPaletteColors)
			}
			after, ok := tt.AccessByRole(ui.RoleToolbar, "作戦ツールバー")
			if !ok {
				t.Fatalf("the toolbar went missing; texts: %q", tt.Texts())
			}
			if after.Bounds.H != before.Bounds.H || after.Bounds.W != before.Bounds.W {
				t.Errorf("the rail grew from %+v to %+v with a full palette", before.Bounds, after.Bounds)
			}
			if got := a.rep.mapBounds; got != mapBefore {
				t.Errorf("a full palette moved the map from %+v to %+v", mapBefore, got)
			}
			// The rail keeps exactly one swatch, naming the current colour.
			if _, ok := tt.AccessByRole(ui.RoleButton, "描画色: "+drawColorName(a.rep.drawColor)); !ok {
				t.Errorf("the rail's swatch is missing; access: %+v", tt.AccessAll())
			}

			// The popover is an overlay: opening it must not reflow the rail or
			// the map either.
			openDrawPresetPopover(t, tt, a)
			maybeCapturePicker(t, fmt.Sprintf("draw-palette-popover-%dx%d.png", size[0], size[1]), tt.Image())
			opened, ok := tt.AccessByRole(ui.RoleToolbar, "作戦ツールバー")
			if !ok {
				t.Fatalf("the toolbar went missing with the popover open; texts: %q", tt.Texts())
			}
			if opened.Bounds.H != before.Bounds.H || opened.Bounds.W != before.Bounds.W {
				t.Errorf("the rail grew from %+v to %+v with the popover open", before.Bounds, opened.Bounds)
			}
			if got := a.rep.mapBounds; got.W != mapBefore.W || got.H != mapBefore.H {
				t.Errorf("the popover shrank the map from %+v to %+v", mapBefore, got)
			}
			// Every colour of the palette is a toggle in its row, at the
			// popover's 32 px secondary target (the rail's own controls carry the
			// 44 px primary one).
			for i, color := range a.activePalette().Colors {
				info, ok := tt.AccessByRole(ui.RoleToggleButton, "パレットの色: "+drawColorName(color))
				if !ok {
					t.Fatalf("the popover has no %dth colour chip; texts: %q", i, tt.Texts())
				}
				if info.Bounds.W < hitSize || info.Bounds.H < hitSize {
					t.Errorf("the %q chip = %+v, want at least %d×%d", color, info.Bounds, hitSize, hitSize)
				}
			}
		})
	}
}

// The palette's colour well opens the visual picker; choosing a colour there
// adds it to the active palette and makes it the drawing colour without a hex
// field.
func TestPaletteColorWellAddsVisualColor(t *testing.T) {
	h := newPortableDialogHarness(t, 1100, 780)
	a, tt := h.app, h.tt
	openDrawPresetPopover(t, tt, a)
	if err := tt.Click("カラーピッカーで描画色を選ぶ"); err != nil {
		t.Fatalf("click the palette colour well: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Green") {
		t.Fatalf("the visual colour picker did not open; texts: %q", tt.Texts())
	}
	if err := tt.Click("Green"); err != nil {
		t.Fatalf("choose Green in the visual picker: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.rep == nil || a.rep.drawColor != "#22c55e" {
		t.Fatalf("draw colour after choosing Green = %v, want #22c55e", a.rep)
	}
	if !paletteHasColor(paletteByID(t, a, paletteTacticalID), "#22c55e") {
		t.Errorf("the chosen colour was not added to the タクティカル palette: %v",
			paletteByID(t, a, paletteTacticalID).Colors)
	}
}
