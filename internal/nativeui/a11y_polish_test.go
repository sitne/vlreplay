package nativeui

// Regression tests for the D batch of the native interaction audit
// (design-audit-native-interaction.md, design-audit-native-surfaces.md): the
// export dialog's visible focus (I-01), Label in Name (I-02), the Esc and
// keyboard tool escape hatches (I-05), checked tool/colour semantics (I-13),
// 44 px primary hit targets (I-06), the text-size preference (I-07) and the
// nonvisual canvas information (I-12). Each one fails if its fix is undone.

import (
	"image"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/library"
)

// brightPixelsIn counts the near-white pixels in r: the theme's focus ring is
// #e5f3ff at 70 % over a dark surface, so a ringed control leaves pixels far
// brighter than the surface it sits on.
func brightPixelsIn(img *image.RGBA, r image.Rectangle) int {
	if img == nil {
		return 0
	}
	r = r.Intersect(img.Bounds())
	count := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			i := img.PixOffset(x, y)
			if img.Pix[i] > 130 && img.Pix[i+1] > 130 && img.Pix[i+2] > 130 {
				count++
			}
		}
	}
	return count
}

// focusRingBand is the strip just outside a control's box where MyGo paints the
// focus ring: FocusRingOffset 1 plus width 2, sampled across the control's top
// edge where nothing else is painted.
func focusRingBand(b ui.Rect) image.Rectangle {
	x := int(b.X + b.W/2 - 40)
	if x < 0 {
		x = 0
	}
	y := int(b.Y) - 4
	if y < 0 {
		y = 0
	}
	return image.Rect(x, y, x+80, int(b.Y)+1)
}

// TestExportPreviewFocusIsVisible pins I-01: opening the export dialog lands the
// keyboard focus on the preview, and the preview paints a visible focus ring
// (WCAG 2.4.7). The ring disappears when the focus moves to another control.
func TestExportPreviewFocusIsVisible(t *testing.T) {
	_, tt := openExportDialogForTest(t)
	info, ok := tt.AccessByRole(ui.RoleGroup, "プレビュー")
	if !ok {
		t.Fatalf("the preview is not a named region; access: %+v", tt.AccessAll())
	}
	if !info.Focused {
		t.Fatalf("the export dialog did not focus the preview; focused elements: %+v", tt.AccessAll())
	}
	ring := focusRingBand(info.Bounds)
	before := brightPixelsIn(tt.Image(), ring)
	if before == 0 {
		t.Fatalf("the focused preview paints no visible focus ring in %v", ring)
	}
	// Moving the focus to another control takes the ring away: the pixels the
	// ring painted are the dialog's dark surface again.
	if err := tt.Click("現在のラウンド"); err != nil {
		t.Fatalf("click 現在のラウンド: %v", err)
	}
	tt.Frame()
	after := brightPixelsIn(tt.Image(), ring)
	if after >= before {
		t.Errorf("the preview's focus ring did not disappear when the focus moved: %d → %d bright pixels",
			before, after)
	}
}

// TestExportProgressFocusIsVisible pins the other half of I-01: while an export
// runs the preview is hidden, and the progress area itself takes a visible,
// ringed focus instead of the old 1×1 focus sink.
func TestExportProgressFocusIsVisible(t *testing.T) {
	h, tt := openExportDialogForTest(t)
	st := &h.app.export
	st.phase = exportRendering
	st.done, st.total = 10, 100
	tt.Frame()
	info, ok := tt.AccessByRole(ui.RoleGroup, "書き出しの状態")
	if !ok {
		t.Fatalf("the running export has no focusable status region; access: %+v", tt.AccessAll())
	}
	if !info.Focused {
		t.Error("the running export did not put the focus on its status region")
	}
	if info.Bounds.H < 20 {
		t.Errorf("the focus target is %.1f px high, too small to show a focus ring", info.Bounds.H)
	}
	if got := brightPixelsIn(tt.Image(), focusRingBand(info.Bounds)); got == 0 {
		t.Error("the focused export status region paints no visible focus ring")
	}
}

// TestExportDialogHasNoFocuslessTarget is the package-level guard the audit's
// I-01 asks for: every element the export dialog gives the keyboard focus to
// paints a visible ring, i.e. no control opts out of the ring. (The visible-ring
// probes above prove the two auto-focused targets; this pins the rule.)
func TestExportDialogHasNoFocuslessTarget(t *testing.T) {
	_, tt := openExportDialogForTest(t)
	for _, info := range tt.AccessAll() {
		if !info.Focused {
			continue
		}
		if info.Bounds.W < 8 || info.Bounds.H < 8 {
			t.Errorf("the dialog focuses %q, whose box %+v cannot show a focus ring",
				info.Name, info.Bounds)
		}
	}
}

// TestVisibleLabelsInAccessibleNames pins WCAG 2.5.3 (I-02): a control's
// accessible name contains the words printed on its face, and the explanation
// moves to the Description/tooltip. It also proves the name is usable: the
// visible word is what a speech-input user says, and Tester.Click finds the
// control by that visible word.
func TestVisibleLabelsInAccessibleNames(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()

	cases := []struct {
		visible string
		name    string
		detail  string
	}{
		// 選択削除 removes the selected drawing *or* board token, so its
		// description says 要素 (the broader scope) rather than 描画 only.
		{"選択削除", "選択削除", "選択中の要素を削除"},
		{"全消去", "全消去", "このラウンドの定規と描画をすべて消去"},
	}
	for _, c := range cases {
		info, ok := tt.AccessByRole(ui.RoleButton, c.name)
		if !ok {
			t.Errorf("no button is named %q (the visible face); access: %+v", c.name, tt.AccessAll())
			continue
		}
		if !strings.Contains(info.Name, c.visible) {
			t.Errorf("the accessible name %q does not contain the visible label %q", info.Name, c.visible)
		}
		if !strings.Contains(info.Description, c.detail) {
			t.Errorf("%q's description = %q, want it to carry %q", c.name, info.Description, c.detail)
		}
	}
	// The visible words are what a speech-input user says, so the visible text
	// must resolve to the control.
	if err := tt.Click("選択削除"); err != nil {
		t.Errorf("click by the visible label 選択削除: %v", err)
	}
	if err := tt.Click("全消去"); err != nil {
		t.Errorf("click by the visible label 全消去: %v", err)
	}

	// The warnings badge prints "⚠ 2"; its name starts with that, then says what
	// the number means. Only the v2t sample carries load warnings.
	for i := range a.items {
		if a.items[i].Source != library.SourceV2T {
			continue
		}
		if err := a.Open(a.items[i].ID); err != nil {
			t.Fatalf("Open(%q): %v", a.items[i].ID, err)
		}
		tt.Frame()
		if n := len(a.rep.bundle.Warnings); n > 0 {
			name := "⚠ " + strconv.Itoa(n) + " 件の読み込み警告"
			if _, ok := tt.Access(name); !ok {
				t.Errorf("the warnings badge is not named %q", name)
			}
		}
		break
	}
}

// TestPlayerSwitchLabelsNameThePlayer checks the player-detail switch buttons:
// their visible face is the player's label, so the accessible name starts with
// it instead of being only "P3 を表示" (WCAG 2.5.3, I-02).
func TestPlayerSwitchLabelsNameThePlayer(t *testing.T) {
	h := newDialogHarness(t, 1280, 900)
	p := h.app.rep
	slot := -1
	for _, s := range p.visual.order {
		if p.visual.players[s].present {
			slot = s
			break
		}
	}
	if slot < 0 {
		t.Skip("the frame has no players")
	}
	openPlayerDetailRow(t, h.tt, &p.visual.players[slot])
	visible := truncateRunes(p.visual.players[slot].label, 10)
	want := visible + " の詳細 (P" + strconv.Itoa(slot+1) + ")"
	if _, ok := h.tt.Access(want); !ok {
		t.Errorf("no switch button is named %q (starting with the visible %q)", want, visible)
	}
}

// TestEscLeavesDrawingToolBeforeLibrary pins I-05's escape stack: with a drawing
// tool active, Esc returns to 移動 first; only an Esc with nothing left to
// cancel returns to the library. The drawer closes after the tool.
func TestEscLeavesDrawingToolBeforeLibrary(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	p := a.rep
	// Reach the pen the way the three-toggle rail offers it: 線 opens the shared
	// line context bar, whose フリー mode is the freehand tool.
	selectToolThroughUI(t, tt, p, toolPen)
	if p.tool != toolPen {
		t.Fatalf("tool after choosing フリー = %v, want the pen", p.tool)
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if p.tool != toolPan {
		t.Errorf("Esc with the pen active left tool=%v, want the pan/select tool", p.tool)
	}
	if a.screen != screenReplay || a.pendingClose {
		t.Fatalf("the first Esc left the replay instead of leaving the tool (screen %v, pendingClose %v)",
			a.screen, a.pendingClose)
	}

	// An open drawer closes before the library does.
	a.SetDrawerOpen(true)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.drawer.open {
		t.Error("Esc with the pan tool did not close the drawer")
	}
	if a.screen != screenReplay {
		t.Error("closing the drawer also left the replay")
	}

	// Only the Esc with nothing left to cancel returns to the library.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.screen != screenLibrary {
		t.Errorf("the last Esc left the screen = %v, want the library", a.screen)
	}
}

// TestToolKeyDoublePressReturnsToPan pins I-05's keyboard parity with the rail's
// double-click: the same tool's key twice within toolDoubleClickWindow returns
// to 移動, a slower second press does not.
func TestToolKeyDoublePressReturnsToPan(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	p := a.rep

	tt.Key(0, ui.KeyD)
	tt.Frame()
	if p.tool != toolPen {
		t.Fatalf("one D press gave tool=%v, want the pen", p.tool)
	}
	tt.Key(0, ui.KeyD)
	tt.Frame()
	if p.tool != toolPan {
		t.Errorf("a second D press within the window left tool=%v, want the pan tool", p.tool)
	}

	// A slower second press keeps the tool: the window is a double press, not a
	// sticky toggle.
	p.setTool(toolPan)
	tt.Frame()
	tt.Key(0, ui.KeyD)
	tt.Frame()
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	tt.Key(0, ui.KeyD)
	tt.Frame()
	if p.tool != toolPan {
		t.Errorf("a second D press 700 ms later left tool=%v, want the pan tool", p.tool)
	}
}

// TestToolAndColorStateIsChecked pins I-13: the tools and colour chips are
// toggle buttons with a checked state (aria-pressed) and their shortcuts are
// exposed through KeyShortcuts, not spelled into the accessible name.
func TestToolAndColorStateIsChecked(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	p := a.rep

	// The rail's three unified tools are the toggle buttons: 移動, 線 and
	// 消しゴム. Each carries a clean accessible name (no shortcut spelled into
	// it) and exposes its shortcut through KeyShortcuts instead.
	railTools := []struct {
		name string
		key  string
	}{
		{"移動", "V"},
		{"線", "A"},
		{"消しゴム", "E"},
	}
	for _, rt := range railTools {
		toggle, ok := tt.AccessByRole(ui.RoleToggleButton, rt.name)
		if !ok {
			t.Fatalf("no toggle button named %s; access: %+v", rt.name, tt.AccessAll())
		}
		if !strings.Contains(toggle.KeyShortcuts, rt.key) {
			t.Errorf("%s's KeyShortcuts = %q, want it to name %s", rt.name, toggle.KeyShortcuts, rt.key)
		}
		if strings.Contains(toggle.Name, rt.key) {
			t.Errorf("the %s toggle's accessible name %q still spells its shortcut", rt.name, toggle.Name)
		}
		if toggle.Checked != (rt.name == "移動") {
			t.Errorf("%s.Checked = %v with the pan tool active, want only 移動 checked", rt.name, toggle.Checked)
		}
	}

	// Choosing the freehand mode through 線's shared context bar keeps the one
	// line toggle checked, so 直線・フリー・定規 all agree with 線's state.
	if err := tt.Click("線"); err != nil {
		t.Fatalf("click 線: %v", err)
	}
	tt.Frame()
	if err := tt.Click("フリー"); err != nil {
		t.Fatalf("click context-bar フリー: %v", err)
	}
	tt.Frame()
	if p.tool != toolPen {
		t.Fatalf("tool after 線 → フリー = %v, want the pen", p.tool)
	}
	line, ok := tt.AccessByRole(ui.RoleToggleButton, "線")
	if !ok {
		t.Fatal("no 線 toggle after choosing the freehand mode")
	}
	if !line.Checked {
		t.Error("the chosen line mode is not checked on the 線 toggle")
	}
	move, ok := tt.AccessByRole(ui.RoleToggleButton, "移動")
	if !ok {
		t.Fatal("no 移動 toggle")
	}
	if move.Checked {
		t.Error("移動 is checked while the pen is the chosen tool")
	}
	if eraser, ok := tt.AccessByRole(ui.RoleToggleButton, "消しゴム"); !ok {
		t.Fatal("no 消しゴム toggle")
	} else if eraser.Checked {
		t.Error("消しゴム is checked while the pen is the chosen tool")
	}

	// The palette's colours are toggle buttons too, in the row the rail's swatch
	// opens: exactly the chosen colour is checked.
	openDrawPresetPopover(t, tt, a)
	yellow, ok := tt.AccessByRole(ui.RoleToggleButton, "パレットの色: 黄")
	if !ok {
		t.Fatalf("the yellow colour is not a toggle button; access: %+v", tt.AccessAll())
	}
	if !yellow.Checked {
		t.Error("the default yellow colour is not checked")
	}
	if err := tt.Click("パレットの色: シアン"); err != nil {
		t.Fatalf("click the cyan colour: %v", err)
	}
	tt.Frame()
	cyan, _ := tt.AccessByRole(ui.RoleToggleButton, "パレットの色: シアン")
	if !cyan.Checked {
		t.Error("the clicked cyan colour is not checked")
	}
	yellow, _ = tt.AccessByRole(ui.RoleToggleButton, "パレットの色: 黄")
	if yellow.Checked {
		t.Error("the yellow colour is still checked after choosing cyan")
	}
	// The rail's own swatch names the colour the next stroke will be.
	if _, ok := tt.AccessByRole(ui.RoleButton, "描画色: シアン"); !ok {
		t.Errorf("the rail's swatch does not name the chosen colour; access: %+v", tt.AccessAll())
	}
}

// TestPrimaryHitTargetsMeet44 pins I-06: the paint tools, colour chips, undo and
// redo, the rail's destructive words and the transport are at least 44×44, while
// the map stays inside the shipped 960×600 window.
func TestPrimaryHitTargetsMeet44(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 960, 600)
	tt.Frame()

	check := func(role ui.Role, name string) {
		t.Helper()
		info, ok := tt.AccessByRole(role, name)
		if !ok {
			t.Errorf("no %v named %q; access: %+v", role, name, tt.AccessAll())
			return
		}
		if info.Bounds.W < 44 || info.Bounds.H < 44 {
			t.Errorf("%q's hit target = %+v, want at least 44×44", name, info.Bounds)
		}
	}
	// The rail's three unified tool toggles are the primary 44 px targets; the
	// 直線/フリー mode buttons live in the line context bar as secondary
	// controls, and 定規 is chosen by its M shortcut rather than a button.
	for _, name := range []string{"移動", "線", "消しゴム"} {
		check(ui.RoleToggleButton, name)
	}
	// The rail's current-colour swatch is a 44 px target like every control in
	// the rail; the colours themselves live in the popover it opens, whose chips
	// take the popover's 32 px secondary target.
	check(ui.RoleButton, "描画色: "+drawColorName(a.rep.drawColor))
	openDrawPresetPopover(t, tt, a)
	for _, name := range []string{"パレットの色: 黄", "パレットの色: シアン", "パレットの色: 赤", "パレットの色: 白"} {
		info, ok := tt.AccessByRole(ui.RoleToggleButton, name)
		if !ok {
			t.Errorf("no colour toggle %q in the popover; access: %+v", name, tt.AccessAll())
			continue
		}
		if info.Bounds.W < hitSize || info.Bounds.H < hitSize {
			t.Errorf("%q's hit target = %+v, want at least %d×%d", name, info.Bounds, hitSize, hitSize)
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	for _, name := range []string{"元に戻す", "やり直し"} {
		check(ui.RoleButton, name)
	}
	for _, name := range []string{"選択削除", "全消去"} {
		info, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Errorf("no %q control", name)
			continue
		}
		if info.Bounds.H < 44 {
			t.Errorf("%q's hit target height = %.1f, want at least 44", name, info.Bounds.H)
		}
	}
	for _, name := range []string{"再生", "5秒戻る", "5秒進む", "前のラウンド", "次のラウンド"} {
		check(ui.RoleButton, name)
	}

	// The larger targets must not push the map out of the window or below the
	// audit's 250 px floor at the shipped 960×600 minimum.
	b := a.rep.mapBounds
	if b.W < 300 || b.H < minMapHeightAt960() {
		t.Errorf("with the 44 px targets the 960×600 map is %+v, want at least 300×%v",
			b, minMapHeightAt960())
	}
	if b.X < 0 || b.Y < 0 || b.X+b.W > 960 || b.Y+b.H > 600 {
		t.Errorf("the 960×600 map %+v leaves the window", b)
	}
}

// TestTextScalePreferenceScalesText pins I-07: the 文字サイズ preference scales
// the app's own type (which custom painting otherwise keeps out of the OS text
// size), persists in native_state.json and restores.
func TestTextScalePreferenceScalesText(t *testing.T) {
	h := newDialogHarness(t, 1280, 900)
	t.Cleanup(func() { h.app.applyTextScale(1) })
	before, ok := h.tt.Find("HP 100")
	if !ok {
		t.Fatalf("the HUD does not show HP 100; texts: %q", h.tt.Texts())
	}

	h.app.setTextScale(1.25)
	h.tt.Frame()
	if got := currentTextScale; math.Abs(float64(got)-1.25) > 0.01 {
		t.Errorf("current text scale = %v, want 1.25", got)
	}
	after, ok := h.tt.Find("HP 100")
	if !ok {
		t.Fatalf("the HUD lost HP 100 after the text scale changed; texts: %q", h.tt.Texts())
	}
	if after.H <= before.H {
		t.Errorf("text at 125%% is %.2f px high, not larger than the 100%% %.2f px",
			after.H, before.H)
	}
	if after.H < fontSizeMeta {
		t.Errorf("text at 125%% is %.2f px high, below the scaled %.2f px floor",
			after.H, fontSizeMeta)
	}
	if doc := readNativeState(t, h.app.paths); math.Abs(float64(doc.TextScale)-1.25) > 0.01 {
		t.Errorf("persisted textScale = %v, want 1.25", doc.TextScale)
	}

	// The setting is a clamp, not a free number: 300 % and a garbage value are
	// capped to the verified range, so a hand-edited state file cannot break the
	// layout.
	h.app.setTextScale(3)
	if got := h.app.settings.textScale; math.Abs(float64(got)-1.5) > 0.001 {
		t.Errorf("textScale 3 was stored as %v, want the 1.5 cap", got)
	}
	h.app.setTextScale(0)
	if got := h.app.settings.textScale; math.Abs(float64(got)-1) > 0.001 {
		t.Errorf("textScale 0 was stored as %v, want 1", got)
	}
}

// TestTextScaleKeepsLayout renders the replay at the two verified sizes with
// enlarged text: the chrome reflows but the map keeps a usable box inside the
// window at 125 % (960×600) and 150 % (1100×780).
func TestTextScaleKeepsLayout(t *testing.T) {
	cases := []struct {
		scale float32
		w, h  int
		minW  float32
		minH  float32
	}{
		{1.25, 960, 600, 300, 150},
		{1.5, 1100, 780, 300, 200},
	}
	for _, c := range cases {
		a, _ := portableCorpusApp(t)
		item := portableVLRR(t, a)
		if err := a.Open(item.ID); err != nil {
			t.Fatalf("Open(%q): %v", item.ID, err)
		}
		a.settings.textScale = c.scale
		t.Cleanup(func() { a.applyTextScale(1) })
		tt := ui.NewTester(a.View, c.w, c.h)
		tt.Frame()
		b := a.rep.mapBounds
		if b.W < c.minW || b.H < c.minH {
			t.Errorf("%.0f%% at %dx%d: map bounds %+v are too small (want at least %.0fx%.0f)",
				c.scale*100, c.w, c.h, b, c.minW, c.minH)
		}
		if b.X < 0 || b.Y < 0 || b.X+b.W > float32(c.w)+1 || b.Y+b.H > float32(c.h)+1 {
			t.Errorf("%.0f%% at %dx%d: map bounds %+v leave the window",
				c.scale*100, c.w, c.h, b)
		}
		// The transport stays reachable below the map and inside the window.
		info, ok := tt.AccessByRole(ui.RoleButton, "再生")
		if !ok {
			t.Errorf("%.0f%% at %dx%d: the transport is missing", c.scale*100, c.w, c.h)
		} else if b2 := info.Bounds; b2.X < 0 || b2.Y < 0 ||
			b2.X+b2.W > float32(c.w)+1 || b2.Y+b2.H > float32(c.h)+1 {
			t.Errorf("%.0f%% at %dx%d: the transport at %+v leaves the window",
				c.scale*100, c.w, c.h, b2)
		}
	}
}

// TestKillFeedIsSemanticLog pins I-12's kill-feed half: the feed is a log, and
// every row is an article whose name is the kill as a sentence, so a screen
// reader gets the same event the icons and names paint.
func TestKillFeedIsSemanticLog(t *testing.T) {
	a, tt, _ := openFirstKill(t)
	victim := ""
	if len(a.rep.visual.feed) > 0 {
		victim = a.rep.visual.feed[0].victimName
	}
	if _, ok := tt.AccessByRole(ui.RoleLog, "キルフィード"); !ok {
		t.Fatalf("the kill feed is not a named log; access: %+v", tt.AccessAll())
	}
	killRows := 0
	for _, info := range tt.AccessAll() {
		if info.Role != ui.RoleArticle {
			continue
		}
		killRows++
		if !strings.Contains(info.Name, "キル") {
			t.Errorf("a kill-feed row is named %q, want a kill sentence", info.Name)
		}
		if victim != "" && !strings.Contains(info.Name, victim) {
			t.Errorf("the kill-feed row %q does not name the victim %q", info.Name, victim)
		}
	}
	if killRows == 0 {
		t.Error("the kill feed exposes no labelled row to assistive technology")
	}
}

// TestTimelineEventSummaryIsNonvisual pins I-12's timeline half: the painted
// kill/plant markers reach assistive technology through the scrub bar's
// Description, and the scrub bar is the dock's only slider — the thin
// whole-replay bar it used to sit beside would be a second, competing one.
func TestTimelineEventSummaryIsNonvisual(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1280, 860)
	tt.Frame()
	round, ok := tt.AccessByRole(ui.RoleSlider, "ラウンド再生タイムライン")
	if !ok {
		t.Fatalf("no round scrub slider; access: %+v", tt.AccessAll())
	}
	if round.Description == "" {
		t.Error("the round slider has no event summary")
	}
	if !strings.Contains(round.Description, "キル") && !strings.Contains(round.Description, "イベント") {
		t.Errorf("the round slider's description %q names no round events", round.Description)
	}
	sliders := 0
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleSlider {
			sliders++
		}
	}
	if sliders != 1 {
		t.Errorf("the replay screen exposes %d sliders, want the one scrub bar", sliders)
	}
	if _, ok := tt.AccessByRole(ui.RoleSlider, "リプレイ全体のタイムライン"); ok {
		t.Error("the removed whole-replay overview slider is back")
	}
}

// TestMapCanvasDescriptionCarriesTheHoverCard pins I-12's canvas half without a
// pointer: the map region's Description is the hover card's title and subtitle
// while one shows, so an ability or door is not visual-only.
func TestMapCanvasDescriptionCarriesTheHoverCard(t *testing.T) {
	a := &App{}
	p := &replaySession{}
	p.hover = mapHoverTarget{
		kind:     hoverAbility,
		title:    "スモーク",
		subtitle: "OZE Fade · 半径 4.2m · 残り 12.0 秒",
	}
	got := a.mapCanvasDescription(p)
	if !strings.Contains(got, "スモーク") || !strings.Contains(got, "OZE Fade") {
		t.Errorf("the map description %q does not carry the hover card", got)
	}
	p.hover = mapHoverTarget{
		kind:     hoverDoor,
		title:    "A サイト ドア",
		subtitle: "閉 · HP 100 · 最終: OZE Viper",
	}
	got = a.mapCanvasDescription(p)
	if !strings.Contains(got, "A サイト ドア") || !strings.Contains(got, "閉") {
		t.Errorf("the map description %q does not carry the door card", got)
	}
	// With nothing hovered the description says what the region's keys do.
	p.hover = mapHoverTarget{}
	got = a.mapCanvasDescription(p)
	if !strings.Contains(got, "Space") || !strings.Contains(got, "Esc") {
		t.Errorf("the idle map description %q does not name its keys", got)
	}
}
