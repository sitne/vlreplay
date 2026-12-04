package nativeui

// Tests for the drawing layer's colour palettes and line presets
// (drawpresets.go, drawpresetview.go): adding a colour and a preset through the
// rail's colour-switch popover and finding both again after a restart, the caps
// on the lists, hex validation, applying a preset to the look of the next mark,
// and switching the active palette under the popover's colour row.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
)

// openDrawPresetPopover clicks the rail's current-colour swatch and asserts the
// panel opened. The swatch is the only control the palette and preset feature
// puts in the rail (toolrail.go): its face is the current stroke colour, and its
// accessible name says which colour that is.
func openDrawPresetPopover(t *testing.T, tt *ui.Tester, a *App) {
	t.Helper()
	color := a.settings.drawColor
	if a.rep != nil {
		color = a.rep.drawColor
	}
	if err := tt.Click("描画色: " + drawColorName(color)); err != nil {
		t.Fatalf("click the palette/preset trigger: %v", err)
	}
	tt.Frame()
	if !a.annotPresets.open {
		t.Fatalf("the palette/preset popover did not open; texts: %q", tt.Texts())
	}
}

// typeIntoDrawPresetField clicks a popover text field by its accessible name and
// types text into it.
func typeIntoDrawPresetField(t *testing.T, tt *ui.Tester, label, text string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("focus %q: %v", label, err)
	}
	tt.Frame()
	tt.Type(text)
	tt.Frame()
}

// paletteByID finds one of an app's palettes.
func paletteByID(t *testing.T, a *App, id string) annotationPalette {
	t.Helper()
	for _, pal := range a.settings.palettes {
		if pal.ID == id {
			return pal
		}
	}
	t.Fatalf("no palette %q; palettes: %+v", id, a.settings.palettes)
	return annotationPalette{}
}

// paletteHasColor reports whether the palette holds color.
func paletteHasColor(pal annotationPalette, color string) bool {
	for _, have := range pal.Colors {
		if have == color {
			return true
		}
	}
	return false
}

// presetByName finds one of an app's presets (built-in or saved).
func presetByName(t *testing.T, a *App, name string) annotationPreset {
	t.Helper()
	for _, preset := range a.allPresets() {
		if preset.Name == name {
			return preset
		}
	}
	t.Fatalf("no preset %q; presets: %+v", name, a.allPresets())
	return annotationPreset{}
}

// TestPaletteColorAndPresetPersistAcrossRestart is requirement (a): a colour
// added through the popover's hex field and a preset saved from the current look
// are written to native_state.json and come back in a second app built over the
// same data directory, as a restart would.
func TestPaletteColorAndPresetPersistAcrossRestart(t *testing.T) {
	h := newPortableDialogHarness(t, 1100, 780)
	a, tt := h.app, h.tt
	const added = "#123abc"

	openDrawPresetPopover(t, tt, a)
	typeIntoDrawPresetField(t, tt, "追加する色", added)
	if err := tt.Click("追加"); err != nil {
		t.Fatalf("click 追加: %v", err)
	}
	tt.Frame()
	if got := paletteByID(t, a, paletteTacticalID); !paletteHasColor(got, added) {
		t.Fatalf("the タクティカル palette = %v after adding %q", got.Colors, added)
	}
	if a.rep.drawColor != added {
		t.Errorf("draw colour = %q after adding %q, want the new colour", a.rep.drawColor, added)
	}

	// Save the current look under a name.
	typeIntoDrawPresetField(t, tt, "プリセット名", "テスト線")
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click 保存: %v", err)
	}
	tt.Frame()
	saved := presetByName(t, a, "テスト線")
	if saved.Color != added || saved.Kind != annotationKindPen {
		t.Errorf("saved preset = %+v, want the pen look in %q", saved, added)
	}
	if a.annotPresets.name != "" {
		t.Errorf("the preset name field = %q after saving, want it cleared", a.annotPresets.name)
	}

	// The state file carries both, so a second app sees them.
	doc := readNativeState(t, h.paths)
	if doc.ActivePalette != paletteTacticalID {
		t.Errorf("persisted activePalette = %q, want %q", doc.ActivePalette, paletteTacticalID)
	}
	var fileTactical *annotationPalette
	for i := range doc.Palettes {
		if doc.Palettes[i].ID == paletteTacticalID {
			fileTactical = &doc.Palettes[i]
		}
	}
	if fileTactical == nil || !paletteHasColor(*fileTactical, added) {
		t.Errorf("native_state.json palettes = %+v, want %q in the タクティカル palette", doc.Palettes, added)
	}
	if len(doc.Presets) != 1 || doc.Presets[0].Name != "テスト線" || doc.Presets[0].Color != added {
		t.Errorf("native_state.json presets = %+v, want テスト線 in %q", doc.Presets, added)
	}

	a2 := New(h.paths)
	if got := paletteByID(t, a2, paletteTacticalID); !paletteHasColor(got, added) {
		t.Errorf("after a restart the タクティカル palette = %v, want %q", got.Colors, added)
	}
	restored := presetByName(t, a2, "テスト線")
	if restored.Color != added || restored.ID != saved.ID {
		t.Errorf("after a restart the preset = %+v, want %+v", restored, saved)
	}
	if a2.settings.activePalette != paletteTacticalID {
		t.Errorf("after a restart activePalette = %q, want %q", a2.settings.activePalette, paletteTacticalID)
	}
}

// TestDrawingPaletteAndPresetLimits is requirement (b): additions past the caps
// are refused with a readable reason and the stored lists are clamped when a
// hand-edited file carries too much.
func TestDrawingPaletteAndPresetLimits(t *testing.T) {
	h := newPortableDialogHarness(t, 1100, 780)
	a := h.app

	// Colours: a palette holds at most maxPaletteColors.
	tactical := paletteByID(t, a, paletteTacticalID)
	for n := len(tactical.Colors); n < maxPaletteColors; n++ {
		if msg := a.addPaletteColor(fmt.Sprintf("#%06x", 0x101010+n)); msg != "" {
			t.Fatalf("adding colour %d: %q", n, msg)
		}
	}
	if got := len(paletteByID(t, a, paletteTacticalID).Colors); got != maxPaletteColors {
		t.Fatalf("palette holds %d colours, want the %d cap", got, maxPaletteColors)
	}
	if msg := a.addPaletteColor("#abcdef"); msg == "" {
		t.Error("a colour past the 12-colour cap was accepted")
	}

	// Palettes: at most maxPalettes including the built-ins.
	for len(a.settings.palettes) < maxPalettes {
		if msg := a.addPalette(); msg != "" {
			t.Fatalf("adding a palette: %q", msg)
		}
	}
	if got := len(a.settings.palettes); got != maxPalettes {
		t.Fatalf("app holds %d palettes, want the %d cap", got, maxPalettes)
	}
	if msg := a.addPalette(); msg == "" {
		t.Error("a palette past the 8-palette cap was accepted")
	}

	// Presets: at most maxPresets including the four built-ins.
	for len(a.allPresets()) < maxPresets {
		a.rep.drawColor = fmt.Sprintf("#%06x", 0x203040+len(a.allPresets()))
		if _, msg := a.saveCurrentPreset(a.rep, ""); msg != "" {
			t.Fatalf("saving preset %d: %q", len(a.allPresets()), msg)
		}
	}
	if got := len(a.allPresets()); got != maxPresets {
		t.Fatalf("app holds %d presets, want the %d cap", got, maxPresets)
	}
	if _, msg := a.saveCurrentPreset(a.rep, "one too many"); msg == "" {
		t.Error("a preset past the 24-preset cap was accepted")
	}

	// The caps are also clamps: a file that carries more than the UI can manage
	// is truncated on load, and a broken colour or style is dropped rather than
	// trusted.
	paths := testPaths(t)
	doc := defaultNativeState()
	for i := 0; i < 10; i++ {
		doc.Palettes = append(doc.Palettes, annotationPalette{
			ID:     fmt.Sprintf("custom-%d", i),
			Name:   fmt.Sprintf("カスタム %d", i),
			Colors: []string{"#123456", "#123456", "not-a-colour"},
		})
	}
	for i := 0; i < 40; i++ {
		doc.Presets = append(doc.Presets, annotationPreset{
			ID:    fmt.Sprintf("preset-%d", i),
			Name:  fmt.Sprintf("保存 %d", i),
			Kind:  annotationKindArrow,
			Style: session.AnnotationStyle{Dash: "wavy", StartCap: "spike", EndCap: "triangle"},
			Color: "#abcdef",
		})
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal the state: %v", err)
	}
	if err := os.WriteFile(filepath.Join(paths.DataDir, nativeStateFilename), raw, 0o644); err != nil {
		t.Fatalf("write the state: %v", err)
	}
	loaded := New(paths)
	if got := len(loaded.settings.palettes); got != maxPalettes {
		t.Errorf("a 13-palette file loaded %d palettes, want the %d clamp", got, maxPalettes)
	}
	for _, pal := range loaded.settings.palettes {
		if len(pal.Colors) > maxPaletteColors {
			t.Errorf("palette %q has %d colours, past the %d cap", pal.ID, len(pal.Colors), maxPaletteColors)
		}
		for _, color := range pal.Colors {
			if _, ok := normalizeHexColor(color); !ok {
				t.Errorf("palette %q kept the invalid colour %q", pal.ID, color)
			}
		}
	}
	if want := maxPresets - len(builtinPresets()); len(loaded.settings.presets) != want {
		t.Errorf("a 40-preset file loaded %d presets, want the %d clamp", len(loaded.settings.presets), want)
	}
	if got := loaded.settings.presets[0].Style; got.Dash != session.DashSolid || got.EndCap != session.CapArrow {
		t.Errorf("a stored preset's broken style loaded as %+v, want the model's defaults", got)
	}
}

// TestHexColorValidation is requirement (c): only six hex digits are a colour.
// The parser rejects everything else, and the popover keeps the palette and the
// stroke colour unchanged while it says why.
func TestHexColorValidation(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"#38bdf8", "#38bdf8", true},
		{"38bdf8", "#38bdf8", true},
		{"  #38BDF8  ", "#38bdf8", true},
		{"#38bdf", "", false},
		{"#38bdf88", "", false},
		{"#38bdfg", "", false},
		{"red", "", false},
		{"", "", false},
		{"##38bdf8", "", false},
	}
	for _, tc := range cases {
		got, ok := normalizeHexColor(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("normalizeHexColor(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}

	h := newPortableDialogHarness(t, 1100, 780)
	a, tt := h.app, h.tt
	before := paletteByID(t, a, paletteTacticalID).Colors
	openDrawPresetPopover(t, tt, a)

	typeIntoDrawPresetField(t, tt, "追加する色", "#12")
	if err := tt.Click("追加"); err != nil {
		t.Fatalf("click 追加: %v", err)
	}
	tt.Frame()
	if got := paletteByID(t, a, paletteTacticalID).Colors; len(got) != len(before) {
		t.Errorf("an invalid hex changed the palette: %v -> %v", before, got)
	}
	if a.rep.drawColor == "#12" {
		t.Error("an invalid hex became the stroke colour")
	}
	if !tt.HasText("色は 6 桁の hex（例: #38bdf8）で入力してください") {
		t.Errorf("the invalid hex has no explanation; texts: %q", tt.Texts())
	}

	// A duplicate is refused too: the palette holds each colour once. (The field
	// keeps the rejected text so it can be corrected, so it is cleared first.)
	a.annotPresets.hex = ""
	tt.Frame()
	typeIntoDrawPresetField(t, tt, "追加する色", before[0])
	if err := tt.Click("追加"); err != nil {
		t.Fatalf("click 追加 for the duplicate: %v", err)
	}
	tt.Frame()
	if !tt.HasText("その色はすでにパレットにあります") {
		t.Errorf("the duplicate colour has no explanation; texts: %q", tt.Texts())
	}
}
