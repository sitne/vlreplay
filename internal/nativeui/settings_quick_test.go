package nativeui

// Tests for the display settings surface after the design audit's B batch:
// the six WebView layers are pressed-face icon toggles in the timeline dock
// (F-01), the 設定 sheet is non-modal so the map stays live (F-15), and it keeps
// the icon-size presets (TML-17). The old quick-toggle row and its ●/○ legend
// are deleted — one control per layer.

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

// layerToggleAccess returns the accessibility info of the dock's layer toggle
// named label, or fails.
func layerToggleAccess(t *testing.T, tt *ui.Tester, label string) ui.AccessInfo {
	t.Helper()
	info, ok := tt.AccessByRole(ui.RoleToggleButton, label)
	if !ok {
		t.Fatalf("the dock has no layer toggle named %q; access: %+v", label, tt.AccessAll())
	}
	return info
}

// TestLayerToggleLivesInDock pins F-01: the six WebView layers are one
// pressed-face icon toggle each in the replay timeline dock, the pressed face
// follows the setting, and the settings sheet does not edit them a second time.
func TestLayerToggleLivesInDock(t *testing.T) {
	h := newDialogHarness(t, 1280, 900)
	h.tt.Frame()
	layers := h.app.displayLayers()
	if len(layers) != 6 {
		t.Fatalf("the dock hosts %d layer toggles, want six", len(layers))
	}
	for _, layer := range layers {
		info := layerToggleAccess(t, h.tt, layer.label)
		if info.Checked != *layer.value {
			t.Errorf("the %q toggle's pressed state = %v, want %v", layer.label, info.Checked, *layer.value)
		}
		// One control per layer: no second copy in the settings sheet.
		if got := countText(h.tt, layer.label); got != 1 {
			t.Errorf("the layer %q appears %d times on screen, want the dock's single toggle",
				layer.label, got)
		}
	}
	// Flipping a toggle reaches the app state, the open replay and the state
	// file, as the old settings checkboxes did.
	if err := h.tt.Click("視界コーン"); err != nil {
		t.Fatalf("click the dock's 視界コーン toggle: %v", err)
	}
	drainSettingsFrame(h)
	if h.app.settings.layers.showVision {
		t.Fatal("the dock's 視界コーン toggle did not turn the layer off")
	}
	if !h.app.rep.display.hideVision {
		t.Error("the layer change did not reach the open replay's display")
	}
	if doc := readNativeState(t, h.paths); doc.Layers.ShowVision {
		t.Error("native_state.json still has showVision on")
	}
	if info := layerToggleAccess(t, h.tt, "視界コーン"); info.Checked {
		t.Error("the 視界コーン toggle is still pressed after turning the layer off")
	}
	// The sheet has no duplicate of the six: only the app's two native layers
	// and the icon scales remain there.
	if err := h.tt.Click(settingsButtonName); err != nil {
		t.Fatalf("open the settings sheet: %v", err)
	}
	h.tt.Frame()
	for _, duplicated := range []string{"視界コーン", "壁遮蔽", "トレーサー", "移動トレイル", "コールアウト表示"} {
		if got := countText(h.tt, duplicated); got != 1 {
			t.Errorf("with the sheet open, %q appears %d times, want only the dock's toggle",
				duplicated, got)
		}
	}
	if !h.tt.HasText("キルフィード表示") || !h.tt.HasText("アイコン拡大") {
		t.Errorf("the sheet lost its own sections; texts: %q", h.tt.Texts())
	}
}

// TestSettingsSheetIsModal pins the sheet's modal contract: the map behind it
// is inert, a click on the backdrop dismisses the sheet, and Escape closes it.
func TestSettingsSheetIsModal(t *testing.T) {
	h := newDialogHarness(t, 1280, 900)
	h.tt.Frame()
	if err := h.tt.Click(settingsButtonName); err != nil {
		t.Fatalf("click ⚙: %v", err)
	}
	h.tt.Frame()
	if !h.app.settingsPane.open {
		t.Fatalf("the settings sheet did not open; texts: %q", h.tt.Texts())
	}
	b := h.app.rep.mapBounds
	h.tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
	h.tt.Frame()
	if h.tt.Focused("リプレイマップ") {
		t.Errorf("clicking the map with the settings sheet open focused it; texts: %q",
			h.tt.Texts())
	}
	if !h.app.settingsPane.open {
		t.Fatal("clicking the map panel closed the settings sheet")
	}
	if err := h.tt.Click("HP表示"); err != nil {
		t.Fatalf("click HP表示 in the open sheet: %v", err)
	}
	h.tt.Frame()
	if h.app.settings.layers.showHPBars {
		t.Error("the sheet's HP表示 checkbox did not toggle")
	}
	h.tt.ClickAt(10, 890)
	h.tt.Frame()
	if h.app.settingsPane.open {
		t.Fatal("clicking the backdrop did not close the settings sheet")
	}
	if h.app.screen != screenReplay {
		t.Errorf("closing the sheet left the replay screen (screen = %v)", h.app.screen)
	}

	h.tt.Click(settingsButtonName)
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.settingsPane.open {
		t.Fatal("Escape did not close the settings sheet")
	}
	if h.app.screen != screenReplay {
		t.Errorf("closing the sheet with Escape left the replay screen (screen = %v)", h.app.screen)
	}
}

// TestTransportIconsKeepStableGeometry pins F-06: the transport faces are icon
// buttons whose words live in the Label/tooltip, play/pause keeps one fixed
// rectangle across the clock state, and the seek buttons still move the clock.
func TestTransportIconsKeepStableGeometry(t *testing.T) {
	h := newDialogHarness(t, 1280, 900)
	p := h.app.rep
	p.clock.seek(10_000, h.tt.Now())
	h.tt.Frame()

	play, ok := h.tt.Access("再生")
	if !ok {
		t.Fatalf("the transport has no 再生 control; access: %+v", h.tt.AccessAll())
	}
	for _, name := range []string{"前のラウンド", "次のラウンド", "5秒戻る", "5秒進む"} {
		if _, ok := h.tt.Access(name); !ok {
			t.Errorf("the transport has no %q control", name)
		}
	}
	// The old words are not painted on the faces.
	for _, gone := range []string{"−5s", "+5s", "前R", "次R"} {
		if got := countText(h.tt, gone); got != 0 {
			t.Errorf("the transport still paints %q %d times; texts: %q", gone, got, h.tt.Texts())
		}
	}

	// Play/pause keeps the same rectangle: the state is the glyph, not a
	// different word with a different width.
	before := play.Bounds
	h.tt.ClickAt(before.X+before.W/2, before.Y+before.H/2)
	h.tt.Frame()
	pause, ok := h.tt.Access("一時停止")
	if !ok {
		t.Fatalf("the playing transport has no 一時停止 control; access: %+v", h.tt.AccessAll())
	}
	if pause.Bounds != before {
		t.Errorf("play/pause geometry changed with the clock state: %+v -> %+v", before, pause.Bounds)
	}
	h.tt.ClickAt(pause.Bounds.X+pause.Bounds.W/2, pause.Bounds.Y+pause.Bounds.H/2)
	h.tt.Frame()

	// The ±5 s buttons seek the clock by five seconds.
	start := p.clock.T()
	if err := h.tt.Click("5秒進む"); err != nil {
		t.Fatalf("click 5秒進む: %v", err)
	}
	h.tt.Frame()
	if got := p.clock.T(); got < start+4000 {
		t.Errorf("5秒進む moved the clock from %.0f to %.0f, want about +5000", start, got)
	}
	after := p.clock.T()
	if err := h.tt.Click("5秒戻る"); err != nil {
		t.Fatalf("click 5秒戻る: %v", err)
	}
	h.tt.Frame()
	if got := p.clock.T(); got > after-4000 {
		t.Errorf("5秒戻る moved the clock from %.0f to %.0f, want about -5000", after, got)
	}
}

// openSettingsDialog opens the 設定 dialog on a dialog harness and returns the
// frame it rendered.
func openSettingsDialog(t *testing.T, h *dialogHarness) {
	t.Helper()
	if err := h.tt.Click(settingsButtonName); err != nil {
		t.Fatalf("click ⚙: %v", err)
	}
	h.tt.Frame()
	if !h.app.settingsPane.open {
		t.Fatalf("the settings dialog did not open; texts: %q", h.tt.Texts())
	}
}

// presetChecked reports whether one of the preset buttons named label is on its
// pressed face. The selection is the toggle button's checked state
// (aria-pressed), not a glyph in the button's text (the deleted F-50 "● 100%"
// form).
func presetChecked(tt *ui.Tester, label string) bool {
	for _, info := range tt.AccessAll() {
		if (info.Role == ui.RoleToggleButton || info.Role == ui.RoleButton) &&
			info.Name == label && info.Checked {
			return true
		}
	}
	return false
}

// TestSettingsIconSizePresets checks the preset buttons apply the WebView's
// player (85/100/125 %) and ability (75/100/135/160 %) scales, that the active
// preset is shown on the pressed face with no ● prefix or 変更あり marker, and
// that サイズをリセット clears both.
func TestSettingsIconSizePresets(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	openSettingsDialog(t, h)
	if h.tt.HasText("変更あり") {
		t.Errorf("the settings dialog still shows the deleted 変更あり marker; texts: %q", h.tt.Texts())
	}
	if h.tt.HasText("● 100%") {
		t.Errorf("a preset still carries the deleted ● prefix; texts: %q", h.tt.Texts())
	}
	if !presetChecked(h.tt, "100%") {
		t.Errorf("no preset is on its pressed face at the defaults; texts: %q", h.tt.Texts())
	}

	if err := h.tt.Click("135%"); err != nil {
		t.Fatalf("click the 135%% ability preset: %v", err)
	}
	h.tt.Frame()
	if got := h.app.abilityIconScale(); math.Abs(got-1.35) > 1e-9 {
		t.Errorf("ability icon scale after the 135%% preset = %v, want 1.35", got)
	}
	if got := h.app.rep.abilityScale(); math.Abs(got-1.35) > 1e-9 {
		t.Errorf("the open replay's ability scale = %v, want 1.35", got)
	}
	if h.tt.HasText("変更あり") || h.tt.HasText("● 135%") {
		t.Errorf("a deleted selected-state glyph came back; texts: %q", h.tt.Texts())
	}
	if !presetChecked(h.tt, "135%") {
		t.Errorf("the 135%% preset is not on its pressed face; texts: %q", h.tt.Texts())
	}

	if err := h.tt.Click("85%"); err != nil {
		t.Fatalf("click the 85%% player preset: %v", err)
	}
	h.tt.Frame()
	if got := h.app.playerIconScale(); math.Abs(got-0.85) > 1e-9 {
		t.Errorf("player icon scale after the 85%% preset = %v, want 0.85", got)
	}
	if err := h.tt.Click("160%"); err != nil {
		t.Fatalf("click the 160%% ability preset: %v", err)
	}
	h.tt.Frame()
	if got := h.app.abilityIconScale(); math.Abs(got-1.6) > 1e-9 {
		t.Errorf("ability icon scale after the 160%% preset = %v, want 1.6", got)
	}

	// The presets are persisted through the same path as the sliders.
	drainSettingsFrame(h)
	doc := readNativeState(t, h.paths)
	if math.Abs(doc.IconScales.Player-0.85) > 1e-9 || math.Abs(doc.IconScales.Ability-1.6) > 1e-9 {
		t.Errorf("native_state.json icon scales = %+v, want 0.85/1.6", doc.IconScales)
	}
	data, err := h.app.sessions.Get(h.item.ID)
	if err != nil {
		t.Fatalf("read session: %v", err)
	}
	if math.Abs(data.IconScales.Player-0.85) > 1e-9 || math.Abs(data.IconScales.Ability-1.6) > 1e-9 {
		t.Errorf("session icon scales = %+v, want 0.85/1.6", data.IconScales)
	}

	// サイズをリセット puts both back to 100 % and moves the pressed face back.
	if err := h.tt.Click("サイズをリセット"); err != nil {
		t.Fatalf("click サイズをリセット: %v", err)
	}
	h.tt.Frame()
	if got := h.app.settings.iconScales; got != defaultIconScales() {
		t.Errorf("icon scales after サイズをリセット = %+v, want the defaults", got)
	}
	if presetChecked(h.tt, "135%") || presetChecked(h.tt, "160%") ||
		presetChecked(h.tt, "85%") {
		t.Errorf("a preset is still on its pressed face after a reset; texts: %q", h.tt.Texts())
	}
	if !presetChecked(h.tt, "100%") {
		t.Errorf("no 100%% preset is on its pressed face after a reset; texts: %q", h.tt.Texts())
	}
}
