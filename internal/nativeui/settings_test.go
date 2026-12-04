package nativeui

// The display settings dialog's tests: opening it from both screens, the layer
// toggles and their effect on the renderer (pixel assertions for the map layers,
// a text assertion for the kill feed), the icon scales and their clamping, the
// 既定に戻す button, the session mirror and the native_state.json persistence —
// including a corrupt file falling back to the defaults.

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

// TestSettingsDialogOpensFromReplayAndLibrary checks the ⚙ buttons open the
// non-modal settings sheet with the native app's own layers and the icon-scale
// section (the six WebView layers live in the timeline dock now, F-01), and that
// Escape closes it.
func TestSettingsDialogOpensFromReplayAndLibrary(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	if h.app.settingsPane.open {
		t.Fatal("the settings dialog starts open")
	}
	if err := h.tt.Click(settingsButtonName); err != nil {
		t.Fatalf("click ⚙ in the replay top bar: %v", err)
	}
	h.tt.Frame()
	if !h.app.settingsPane.open {
		t.Fatalf("the ⚙ button did not open the settings dialog; texts: %q", h.tt.Texts())
	}
	for _, want := range []string{
		"表示設定", "表示レイヤー",
		"キルフィード表示", "HP表示",
		"アイコン拡大", "プレイヤーアイコン", "アビリティアイコン",
		"既定に戻す", "閉じる",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("settings dialog does not show %q; texts: %q", want, h.tt.Texts())
		}
	}
	// The six WebView layers are not duplicated here: the dock owns them. The
	// dock's icon buttons carry the same names, so each appears exactly once.
	for _, name := range []string{"視界コーン", "壁遮蔽", "トレーサー", "移動トレイル", "コールアウト表示"} {
		if got := countText(h.tt, name); got != 1 {
			t.Errorf("the layer %q appears %d times, want once (the dock's toggle); texts: %q",
				name, got, h.tt.Texts())
		}
	}
	if count := countText(h.tt, "未対応"); count != 0 {
		t.Errorf("settings dialog still marks %d rows 未対応, want every layer toggle to work", count)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.settingsPane.open {
		t.Fatal("Escape did not close the settings dialog")
	}
	if h.app.screen != screenReplay {
		t.Errorf("closing the settings dialog left the replay screen (screen = %v)", h.app.screen)
	}

	// The library header has the same button.
	lib, _ := newLibraryApp(t)
	ltt := ui.NewTester(lib.View, 1100, 780)
	if err := ltt.Click("⚙"); err != nil {
		t.Fatalf("click ⚙ in the library header: %v", err)
	}
	ltt.Frame()
	if !lib.settingsPane.open {
		t.Fatalf("the library ⚙ button did not open the settings dialog; texts: %q", ltt.Texts())
	}
	if err := ltt.Click("閉じる"); err != nil {
		t.Fatalf("click 閉じる: %v", err)
	}
	ltt.Frame()
	if lib.settingsPane.open {
		t.Fatal("閉じる did not close the library settings dialog")
	}
}

// countText counts the texts of the last frame that contain s.
func countText(tt *ui.Tester, s string) int {
	count := 0
	for _, text := range tt.Texts() {
		if text == s {
			count++
		}
	}
	return count
}

// TestVisionLayerTogglesWorkAndPersist checks the four WebView layers' defaults
// (視界コーン, 壁遮蔽 and トレーサー on, 移動トレイル off), that the 設定 dialog's
// checkboxes flip them and reach the open replay's renderer, and that
// native_state.json keeps them across a restart.
func TestVisionLayerTogglesWorkAndPersist(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	if got := h.app.settings.layers; got != defaultLayerPrefs() {
		t.Fatalf("default layers = %+v, want the WebView defaults %+v", got, defaultLayerPrefs())
	}
	defaults := h.app.settings.layers
	if !defaults.showVision || !defaults.wallOcclusion || !defaults.showTracers || defaults.showTrails {
		t.Fatalf("WebView layer defaults = %+v, want vision/walls/tracers on and trails off", defaults)
	}
	// The six WebView layers are dock toggles on the replay screen (F-01), one
	// pressed-face icon per layer; the settings sheet no longer edits them.
	h.tt.Frame()
	rows := []struct {
		label string
		want  bool
		read  func(*App) bool
	}{
		{"視界コーン", false, func(a *App) bool { return a.settings.layers.showVision }},
		{"壁遮蔽", false, func(a *App) bool { return a.settings.layers.wallOcclusion }},
		{"トレーサー", false, func(a *App) bool { return a.settings.layers.showTracers }},
		{"移動トレイル", true, func(a *App) bool { return a.settings.layers.showTrails }},
	}
	for _, row := range rows {
		if err := h.tt.Click(row.label); err != nil {
			t.Fatalf("click the dock's %s toggle: %v", row.label, err)
		}
		h.tt.Frame()
		if got := row.read(h.app); got != row.want {
			t.Errorf("%s = %v after the click, want %v", row.label, got, row.want)
		}
	}
	p := h.app.rep
	if !p.display.hideVision || !p.display.ignoreWalls || !p.display.hideTracers || p.display.hideTrails {
		t.Errorf("the open replay's display = %+v, want vision/walls/tracers hidden and trails shown", p.display)
	}
	if !p.showTrails() {
		t.Error("turning 移動トレイル on did not reach the open replay")
	}

	// The state file has the flipped layers, and a restart restores them.
	doc := readNativeState(t, h.paths)
	if doc.Layers.ShowVision || doc.Layers.WallOcclusion || doc.Layers.ShowTracers || !doc.Layers.ShowTrails {
		t.Errorf("native_state.json layers = %+v, want vision/walls/tracers off and trails on", doc.Layers)
	}
	a2 := New(h.paths)
	restored := a2.settings.layers
	if restored.showVision || restored.wallOcclusion || restored.showTracers || !restored.showTrails {
		t.Errorf("restored layers = %+v, want vision/walls/tracers off and trails on", restored)
	}
}

// TestLayerTogglesHideMapLayers renders the map painters directly and checks each
// implemented toggle removes its layer's pixels: the callout letters, the ability
// geometry and the icons' HP bars.
func TestLayerTogglesHideMapLayers(t *testing.T) {
	p := &replaySession{
		mapAsset: &assets.MapAsset{
			DisplayName:  "テスト",
			XMultiplier:  8e-5,
			YMultiplier:  -8e-5,
			XScalarToAdd: 0.5,
			YScalarToAdd: 0.5,
			Callouts: []assets.MapCallout{
				{RegionName: "Site", SuperRegionName: "A", X: 0, Y: 0},
			},
		},
		rotation: 0,
		visual: &frameVisual{
			abilities: []abilityVisual{{
				kind:     abilityKindCircle,
				x:        0,
				y:        0,
				radiusCm: 800,
				team:     teamDefender,
				color:    "#38bdf8",
			}},
		},
	}
	p.visual.players[0] = playerVisual{
		present: true, slot: 0, team: teamDefender, alive: true, poseValid: true,
		x: 0, y: 0, hp: 100, shield: 50, agentName: "Jett",
	}
	p.visual.order = []int{0}

	paintCallouts := func(pt *ui.Painter, r ui.Rect) {
		drawCalloutSites(p, pt, newMapViewport(r))
	}
	paintAbilities := func(pt *ui.Painter, r ui.Rect) {
		drawAbilities(p, pt, newMapViewport(r))
	}
	paintIcons := func(pt *ui.Painter, r ui.Rect) {
		drawPlayerIcons(p, pt, newMapViewport(r))
	}

	// Callouts: the site letter paints pixels, and hiding the layer paints none.
	shown := renderPaint(t, 360, 360, paintCallouts)
	if got := paintedPixels(shown); got == 0 {
		t.Fatal("the callout site letter painted no pixels with callouts on")
	}
	p.display.hideCallouts = true
	if got := paintedPixels(renderPaint(t, 360, 360, paintCallouts)); got != 0 {
		t.Errorf("callouts off still painted %d pixels", got)
	}
	p.display.hideCallouts = false

	// Abilities: the circle paints pixels; hiding the layer paints none, and the
	// ability scale makes the same circle bigger.
	p.display = renderDisplay{}
	base := renderPaint(t, 360, 360, paintAbilities)
	basePixels := paintedPixels(base)
	if basePixels == 0 {
		t.Fatal("the ability circle painted no pixels with abilities on")
	}
	p.display.hideAbilities = true
	if got := paintedPixels(renderPaint(t, 360, 360, paintAbilities)); got != 0 {
		t.Errorf("abilities off still painted %d pixels", got)
	}
	p.display = renderDisplay{abilityScale: 2}
	if scaled := paintedPixels(renderPaint(t, 360, 360, paintAbilities)); scaled <= basePixels {
		t.Errorf("ability scale 2 painted %d pixels, want more than scale 1's %d", scaled, basePixels)
	}
	p.display = renderDisplay{}

	// HP bars: turning them off changes the pixels under the icon (the bar
	// disappears) while the icon itself stays.
	withBars := renderPaint(t, 360, 360, paintIcons)
	p.display.hideHPBars = true
	withoutBars := renderPaint(t, 360, 360, paintIcons)
	if diff := frameDiff(withBars, withoutBars); diff <= 0 {
		t.Errorf("hiding the HP bars changed %d pixels, want the bars gone", diff)
	}
	if paintedPixels(withoutBars) == 0 {
		t.Error("hiding the HP bars also removed the player icon")
	}
}

// TestKillFeedToggleHidesTheFeed checks the キルフィード表示 toggle through the
// dialog: the feed rows disappear from the frame and the setting is saved.
func TestKillFeedToggleHidesTheFeed(t *testing.T) {
	h := newDialogHarness(t, 1280, 860)
	p := h.app.rep
	var kill *replay.KillEvent
	for i := range p.bundle.Kills {
		if candidate := &p.bundle.Kills[i]; candidate.T > p.bundle.Rounds[0].ResetMs {
			kill = candidate
			break
		}
	}
	if kill == nil {
		t.Skip("the replay has no kill to show in a feed")
	}
	p.clock.seek(float64(kill.T)+100, h.tt.Now())
	h.tt.Frame()
	if len(p.visual.feed) == 0 {
		t.Skip("the frame has no kill feed row")
	}
	if !hasExactText(h.tt, "→") {
		t.Fatalf("the kill feed row is not drawn before the toggle; texts: %q", h.tt.Texts())
	}

	// Turn the layer off through the dialog.
	if err := h.tt.Click(settingsButtonName); err != nil {
		t.Fatalf("click ⚙: %v", err)
	}
	h.tt.Frame()
	if err := h.tt.Click("キルフィード表示"); err != nil {
		t.Fatalf("click キルフィード表示: %v", err)
	}
	h.tt.Frame()
	if h.app.settings.layers.showKillFeed {
		t.Fatal("キルフィード表示 did not turn the layer off")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.tt.HasText("キルフィード表示") {
		t.Fatalf("the settings dialog did not close; texts: %q", h.tt.Texts())
	}
	if len(p.visual.feed) == 0 {
		t.Fatal("turning the feed off dropped the frame's kill data")
	}
	if hasExactText(h.tt, "→") {
		t.Errorf("the kill feed is still drawn with キルフィード表示 off; texts: %q", h.tt.Texts())
	}
	if doc := readNativeState(t, h.paths); doc.Layers.ShowKillFeed {
		t.Error("native_state.json still has showKillFeed on")
	}

	// And back on.
	h.tt.Click(settingsButtonName)
	h.tt.Frame()
	h.tt.Click("キルフィード表示")
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if !hasExactText(h.tt, "→") {
		t.Errorf("the kill feed did not come back; texts: %q", h.tt.Texts())
	}
}

// TestIconScalesChangeRadiusClampAndPersist drives the icon scale setters the
// sliders call: they clamp into the WebView's ranges, change the map icon radius
// and the ability geometry scale, and persist to the session and the state file.
func TestIconScalesChangeRadiusClampAndPersist(t *testing.T) {
	h := newDialogHarness(t, 1280, 860)
	p := h.app.rep
	vp := p.viewport()
	base := float64(p.iconRadius(vp))
	if base <= 0 {
		t.Fatalf("base icon radius = %v", base)
	}
	before := h.tt.Image()

	h.app.setPlayerIconScale(1.4)
	if got := h.app.playerIconScale(); math.Abs(got-1.4) > 1e-9 {
		t.Fatalf("player icon scale = %v, want 1.4", got)
	}
	if got := float64(p.iconRadius(vp)) / base; math.Abs(got-1.4) > 0.01 {
		t.Errorf("icon radius = %v× the base after scale 1.4, want 1.4×", got)
	}
	h.tt.Frame()
	h.tt.Frame()
	if diff := frameDiff(before, h.tt.Image()); diff <= 0 {
		t.Error("the map frame did not change when the player icons grew")
	}

	// The ability scale reaches the renderer too.
	h.app.setAbilityIconScale(1.6)
	if got := p.abilityScale(); math.Abs(got-1.6) > 1e-9 {
		t.Errorf("session ability scale = %v, want 1.6", got)
	}

	// The session mirrors the scales, as the WebView's autosave does.
	data, err := h.app.sessions.Get(h.item.ID)
	if err != nil {
		t.Fatalf("read session: %v", err)
	}
	if math.Abs(data.IconScales.Player-1.4) > 1e-9 || math.Abs(data.IconScales.Ability-1.6) > 1e-9 {
		t.Errorf("session icon scales = %+v, want 1.4/1.6", data.IconScales)
	}

	// The state file has them, and a second app restores them.
	doc := readNativeState(t, h.paths)
	if math.Abs(doc.IconScales.Player-1.4) > 1e-9 || math.Abs(doc.IconScales.Ability-1.6) > 1e-9 {
		t.Errorf("native_state.json icon scales = %+v, want 1.4/1.6", doc.IconScales)
	}
	a2 := New(h.paths)
	if got := a2.playerIconScale(); math.Abs(got-1.4) > 1e-9 {
		t.Errorf("second app player icon scale = %v, want 1.4", got)
	}
	if got := a2.abilityIconScale(); math.Abs(got-1.6) > 1e-9 {
		t.Errorf("second app ability icon scale = %v, want 1.6", got)
	}

	// Out-of-range values are clamped into the WebView's ranges.
	h.app.setPlayerIconScale(0.1)
	if got := h.app.playerIconScale(); math.Abs(got-playerIconScaleMin) > 1e-9 {
		t.Errorf("player icon scale below the range = %v, want %v", got, playerIconScaleMin)
	}
	h.app.setPlayerIconScale(9)
	if got := h.app.playerIconScale(); math.Abs(got-playerIconScaleMax) > 1e-9 {
		t.Errorf("player icon scale above the range = %v, want %v", got, playerIconScaleMax)
	}
	h.app.setAbilityIconScale(0.01)
	if got := h.app.abilityIconScale(); math.Abs(got-abilityIconScaleMin) > 1e-9 {
		t.Errorf("ability icon scale below the range = %v, want %v", got, abilityIconScaleMin)
	}
	h.app.setAbilityIconScale(9)
	if got := h.app.abilityIconScale(); math.Abs(got-abilityIconScaleMax) > 1e-9 {
		t.Errorf("ability icon scale above the range = %v, want %v", got, abilityIconScaleMax)
	}
}

// TestSettingsResetRestoresDefaults clicks 既定に戻す and checks the app, the
// session and the state file all return to the defaults.
func TestSettingsResetRestoresDefaults(t *testing.T) {
	h := newDialogHarness(t, 1280, 860)
	h.app.setPlayerIconScale(1.45)
	h.app.setAbilityIconScale(0.65)
	h.app.settings.layers.showCallouts = false
	h.tt.Frame()

	if err := h.tt.Click(settingsButtonName); err != nil {
		t.Fatalf("click ⚙: %v", err)
	}
	h.tt.Frame()
	if err := h.tt.Click("既定に戻す"); err != nil {
		t.Fatalf("click 既定に戻す: %v", err)
	}
	h.tt.Frame()
	if got := h.app.settings.iconScales; got != defaultIconScales() {
		t.Errorf("icon scales after 既定に戻す = %+v, want the defaults", got)
	}
	if got := h.app.settings.layers; got != defaultLayerPrefs() {
		t.Errorf("layers after 既定に戻す = %+v, want the defaults", got)
	}
	drainSettingsFrame(h)
	doc := readNativeState(t, h.paths)
	if doc.IconScales != defaultIconScales() || doc.Layers != defaultLayerPrefs().toNativeState() {
		t.Errorf("native_state.json after 既定に戻す = %+v", doc)
	}
	data, err := h.app.sessions.Get(h.item.ID)
	if err != nil {
		t.Fatalf("read session: %v", err)
	}
	if data.IconScales != defaultIconScales() {
		t.Errorf("session icon scales after 既定に戻す = %+v, want the defaults", data.IconScales)
	}
}

// drainSettingsFrame runs a frame and rebuilds once more, so the deferred session
// save a settings change asked for is written before a test reads it.
func drainSettingsFrame(h *dialogHarness) {
	h.tt.Frame()
	h.tt.Frame()
}

// TestDisplaySettingsPersistAcrossRestart toggles a layer and sets the scale
// through the app, then builds a second app over the same data directory, as a
// restart would, and checks the settings are back.
func TestDisplaySettingsPersistAcrossRestart(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	if err := h.tt.Click("コールアウト表示"); err != nil {
		t.Fatalf("click the dock's コールアウト表示 toggle: %v", err)
	}
	h.tt.Frame()
	if h.app.settings.layers.showCallouts {
		t.Fatal("コールアウト表示 did not turn the layer off")
	}
	h.app.setPlayerIconScale(1.25)
	a2, _ := h.secondApp(1100, 780)
	if a2.stateErr != "" {
		t.Errorf("second app state error: %s", a2.stateErr)
	}
	if got := a2.settings.layers; got.showCallouts || got != defaultLayerPrefs().withCallouts(false) {
		t.Errorf("second app layers = %+v, want showCallouts off and the rest default", got)
	}
	if got := a2.playerIconScale(); math.Abs(got-1.25) > 1e-9 {
		t.Errorf("second app player icon scale = %v, want 1.25", got)
	}
}

// withCallouts returns the defaults with the callout layer set.
func (l layerPrefs) withCallouts(on bool) layerPrefs {
	l.showCallouts = on
	return l
}

// TestDialogsLayoutAtMinimumWindow checks the settings sheet, the help dialog and
// the player dialog keep their title and close button on screen at the shipped
// 960×600 floor (the old 720×480 frame is unreachable, F-28), with their bodies
// scrolling.
func TestDialogsLayoutAtMinimumWindow(t *testing.T) {
	h := newDialogHarness(t, 960, 600)
	if err := h.tt.Click(settingsButtonName); err != nil {
		t.Fatalf("960×600: click ⚙: %v", err)
	}
	h.tt.Frame()
	if !h.app.settingsPane.open {
		t.Fatal("960×600: the settings dialog did not open")
	}
	for _, want := range []string{"表示設定", "閉じる", "キルフィード表示"} {
		r, ok := h.tt.Find(want)
		if !ok {
			t.Errorf("960×600: %q is not laid out; texts: %q", want, h.tt.Texts())
			continue
		}
		if r.X < -1 || r.Y < -1 || r.X+r.W > 961 || r.Y+r.H > 601 {
			t.Errorf("960×600: %q is off screen at %+v", want, r)
		}
	}
	// The body scrolls to the sections below the fold.
	if anchor, ok := h.tt.Find("表示レイヤー"); ok {
		h.tt.Wheel(anchor.X+anchor.W/2, anchor.Y+anchor.H/2, 0, 400)
		h.tt.Advance(300 * time.Millisecond)
		h.tt.Frame()
	}
	if r, ok := h.tt.Find("プレイヤーアイコン"); !ok {
		t.Errorf("960×600: プレイヤーアイコン is not laid out even after scrolling; texts: %q", h.tt.Texts())
	} else if r.Y < 0 || r.Y+r.H > 601 {
		t.Errorf("960×600: プレイヤーアイコン is still off screen after scrolling: %+v", r)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.settingsPane.open {
		t.Fatal("960×600: Escape did not close the settings sheet")
	}

	// The help dialog.
	if err := h.tt.Click(helpButtonName); err != nil {
		t.Fatalf("960×600: click ？: %v", err)
	}
	h.tt.Frame()
	if !h.app.help.open {
		t.Fatal("960×600: the help dialog did not open")
	}
	for _, want := range []string{"キーボードショートカット", "閉じる", "再生・シーク"} {
		r, ok := h.tt.Find(want)
		if !ok {
			t.Errorf("960×600: %q is not laid out; texts: %q", want, h.tt.Texts())
			continue
		}
		if r.X < -1 || r.Y < -1 || r.X+r.W > 961 || r.Y+r.H > 601 {
			t.Errorf("960×600: %q is off screen at %+v", want, r)
		}
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()

	// The player dialog.
	if err := h.tt.Click("プレイヤー"); err != nil {
		t.Fatalf("960×600: click プレイヤー: %v", err)
	}
	h.tt.Frame()
	if !h.app.player.open {
		t.Fatal("960×600: the player dialog did not open")
	}
	for _, want := range []string{"プレイヤー詳細", "閉じる", "表示名 (カスタム名)"} {
		r, ok := h.tt.Find(want)
		if !ok {
			t.Errorf("960×600: %q is not laid out; texts: %q", want, h.tt.Texts())
			continue
		}
		if r.X < -1 || r.Y < -1 || r.X+r.W > 961 || r.Y+r.H > 601 {
			t.Errorf("960×600: %q is off screen at %+v", want, r)
		}
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.player.open {
		t.Error("960×600: Escape did not close the player dialog")
	}
}

// TestCorruptNativeStateFallsBackToDefaults writes a broken state file and
// checks a new app starts with the defaults and says why, rather than failing.
func TestCorruptNativeStateFallsBackToDefaults(t *testing.T) {
	paths := testPaths(t)
	if err := os.MkdirAll(paths.DataDir, 0o755); err != nil {
		t.Fatalf("create data dir: %v", err)
	}
	statePath := filepath.Join(paths.DataDir, nativeStateFilename)
	if err := os.WriteFile(statePath, []byte("{ this is not json"), 0o644); err != nil {
		t.Fatalf("write corrupt state: %v", err)
	}
	a := New(paths)
	if a.settings.iconScales != defaultIconScales() {
		t.Errorf("icon scales after a corrupt state file = %+v, want the defaults", a.settings.iconScales)
	}
	if a.settings.layers != defaultLayerPrefs() {
		t.Errorf("layers after a corrupt state file = %+v, want the defaults", a.settings.layers)
	}
	if a.settings.tool != toolPan || a.settings.drawColor != defaultDrawColor {
		t.Errorf("tool after a corrupt state file = %v/%q, want pan/colour", a.settings.tool, a.settings.drawColor)
	}
	if a.drawer.open {
		t.Error("the drawer is open after a corrupt state file")
	}
	if a.stateErr == "" {
		t.Error("a corrupt state file is not reported for the settings dialog")
	}
	// The app stays usable: the library screen is still what it shows.
	if a.lastScreen != screenLibrary {
		t.Errorf("screen after a corrupt state file = %v, want the library", a.lastScreen)
	}
}
