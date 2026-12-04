package nativeui

// Tests for the keyboard player inspection (HOV-6 / KEY-14) and the map
// region's accessibility (A11Y-3), plus the A11Y-2 label/role sweep over the
// controls this package owns: F and Shift+F cycle the alive players in slot
// order, focus each and show their tooltip card, announcing the change for
// screen readers; the map canvas is a named, focusable region listing its keys;
// and the icon-only buttons, the drawer toggle and the HUD rows carry labels,
// roles and pressed/selected semantics.
//
// They drive a real replay through the shared dialog harness (so the frame's
// players are real) and skip when the local library is empty.

import (
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/library"
)

// freshInspectionHarness opens a replay mid-round, draws a frame and drops the
// open announcement, so a test sees only the inspection announcements it makes.
func freshInspectionHarness(t *testing.T) *dialogHarness {
	t.Helper()
	h := newDialogHarness(t, 1280, 800)
	h.tt.Frame()
	h.tt.Announcements()
	return h
}

// aliveInspectionSlots is the harness's alive players in slot order. When the
// mid-round frame has fewer than want of them, it seeks to the round's buy
// phase, where every player is alive, and skips only if that is not enough.
func aliveInspectionSlots(t *testing.T, h *dialogHarness, want int) []int {
	t.Helper()
	p := h.app.rep
	slots := p.inspectableSlots()
	if len(slots) >= want {
		return slots
	}
	if p.bundle != nil && len(p.bundle.Rounds) > 0 {
		round := p.bundle.Rounds[0]
		p.clock.seek(float64(round.ResetMs)+500, h.tt.Now())
		h.tt.Frame()
		slots = p.inspectableSlots()
	}
	if len(slots) < want {
		t.Skipf("the frame has %d alive players, want at least %d", len(slots), want)
	}
	return slots
}

// TestFKeyCyclesAlivePlayers checks F: the first press inspects the first alive
// player in slot order, focusing them and showing their tooltip card, and each
// further press walks the alive players and wraps at the end. Every step is
// announced with the card's text.
func TestFKeyCyclesAlivePlayers(t *testing.T) {
	h := freshInspectionHarness(t)
	p := h.app.rep
	alive := aliveInspectionSlots(t, h, 2)

	h.tt.Key(0, ui.KeyF)
	h.tt.Frame()
	if !p.inspectActive || p.inspectSlot != alive[0] {
		t.Fatalf("after F: inspectActive=%v slot=%d, want the first alive slot %d",
			p.inspectActive, p.inspectSlot, alive[0])
	}
	if p.focusedSlot != alive[0] {
		t.Errorf("focusedSlot = %d after F, want the inspected slot %d", p.focusedSlot, alive[0])
	}
	pv := &p.visual.players[alive[0]]
	if p.hover.kind != hoverPlayer || p.hover.slot != alive[0] {
		t.Errorf("the hover card = %+v, want the player card for slot %d", p.hover, alive[0])
	}
	if got, want := p.hover.title, pv.label; got != want {
		t.Errorf("the card names %q, want %q", got, want)
	}
	// The card is anchored at the player's canvas position.
	if p.mapAsset != nil && p.mapBounds.W > 1 {
		vp := newMapViewportZoom(p.mapBounds, p.zoom, p.panX, p.panY)
		x, y := vp.worldToCanvas(p.mapAsset, p.rotation, pv.x, pv.y)
		if math.Abs(float64(p.hoverX)-x) > 1 || math.Abs(float64(p.hoverY)-y) > 1 {
			t.Errorf("the card is at (%v, %v), want the player's canvas point (%v, %v)",
				p.hoverX, p.hoverY, x, y)
		}
	}
	// The change is announced once, with the card's text.
	got := h.tt.Announcements()
	if n := countAnnouncement(got, pv.label+"。"); n != 1 {
		t.Errorf("the inspection announcement %q was read %d times, want 1; announcements: %q",
			pv.label+"。", n, got)
	}
	if n := countAnnouncement(got, playerHpSummary(pv)); n != 1 {
		t.Errorf("the announcement does not say the player's summary %q; announcements: %q",
			playerHpSummary(pv), got)
	}

	// Repeated presses walk the alive players in slot order and wrap.
	for i := 1; i <= len(alive); i++ {
		h.tt.Key(0, ui.KeyF)
		h.tt.Frame()
		want := alive[i%len(alive)]
		if p.inspectSlot != want {
			t.Fatalf("F number %d inspected slot %d, want %d", i+1, p.inspectSlot, want)
		}
		if p.focusedSlot != want {
			t.Fatalf("F number %d left the focus on slot %d, want %d", i+1, p.focusedSlot, want)
		}
		if p.hover.kind != hoverPlayer || p.hover.slot != want {
			t.Fatalf("F number %d left the card on %+v, want slot %d", i+1, p.hover, want)
		}
	}
}

// TestShiftFKeyCyclesBackwards checks Shift+F starts at the last alive player and
// walks backward through the slots.
func TestShiftFKeyCyclesBackwards(t *testing.T) {
	h := freshInspectionHarness(t)
	p := h.app.rep
	alive := aliveInspectionSlots(t, h, 2)

	h.tt.Key(ui.Shift, ui.KeyF)
	h.tt.Frame()
	if p.inspectSlot != alive[len(alive)-1] {
		t.Fatalf("Shift+F inspected slot %d, want the last alive slot %d", p.inspectSlot, alive[len(alive)-1])
	}
	h.tt.Key(ui.Shift, ui.KeyF)
	h.tt.Frame()
	if want := alive[len(alive)-2]; p.inspectSlot != want {
		t.Errorf("a second Shift+F inspected slot %d, want %d", p.inspectSlot, want)
	}
}

// TestFKeySkipsDeadPlayers checks a dead player is stepped over: marking the next
// alive player dead makes F jump to the one after, and a player who dies while
// inspected restarts the cycle at the first alive player, as the audit specifies.
func TestFKeySkipsDeadPlayers(t *testing.T) {
	h := freshInspectionHarness(t)
	p := h.app.rep
	alive := aliveInspectionSlots(t, h, 3)

	h.tt.Key(0, ui.KeyF)
	h.tt.Frame()
	if p.inspectSlot != alive[0] {
		t.Fatalf("the first F inspected slot %d, want %d", p.inspectSlot, alive[0])
	}
	// The player F would reach next dies: the cycle steps over them.
	p.visual.players[alive[1]].alive = false
	h.tt.Key(0, ui.KeyF)
	h.tt.Frame()
	if p.inspectSlot != alive[2] {
		t.Fatalf("F inspected slot %d, want the next alive slot %d (skipping the dead %d)",
			p.inspectSlot, alive[2], alive[1])
	}
	// The inspected player dies: the next F starts over at the first alive one.
	p.visual.players[alive[2]].alive = false
	h.tt.Key(0, ui.KeyF)
	h.tt.Frame()
	if p.inspectSlot != alive[0] {
		t.Errorf("after the inspected player died, F inspected slot %d, want the first alive %d",
			p.inspectSlot, alive[0])
	}
}

// TestFKeyWithoutAlivePlayers checks F does nothing when everyone is down: no
// inspection, no panic, no announcement.
func TestFKeyWithoutAlivePlayers(t *testing.T) {
	h := freshInspectionHarness(t)
	p := h.app.rep
	for slot := range p.visual.players {
		p.visual.players[slot].alive = false
	}
	h.tt.Key(0, ui.KeyF)
	h.tt.Frame()
	if p.inspectActive {
		t.Error("F armed an inspection with no alive players")
	}
	if got := h.tt.Announcements(); len(got) != 0 {
		t.Errorf("F with no alive players announced %q", got)
	}
}

// TestKeyboardInspectionCardSurvivesThePointer checks the card F shows is not
// wiped by the pointer being away from the map: the frame keeps showing it, and
// a map rotation moves its anchor with the player.
func TestKeyboardInspectionCardSurvivesThePointer(t *testing.T) {
	h := freshInspectionHarness(t)
	p := h.app.rep
	alive := aliveInspectionSlots(t, h, 1)

	h.tt.Key(0, ui.KeyF)
	h.tt.Frame()
	if p.hover.kind != hoverPlayer || p.hover.slot != alive[0] {
		t.Fatalf("the card is not on the inspected player: %+v", p.hover)
	}
	// The pointer is nowhere near the map, yet the card stays up.
	h.tt.Move(2, 2)
	h.tt.Frame()
	h.tt.Frame()
	if p.hover.kind != hoverPlayer || p.hover.slot != alive[0] {
		t.Fatalf("the pointer leaving the map cleared the keyboard card: %+v", p.hover)
	}
	// Rotating the map moves the card's anchor with the player.
	beforeX, beforeY := p.hoverX, p.hoverY
	h.tt.Key(0, ui.KeyR)
	h.tt.Frame()
	pv := &p.visual.players[alive[0]]
	vp := newMapViewportZoom(p.mapBounds, p.zoom, p.panX, p.panY)
	x, y := vp.worldToCanvas(p.mapAsset, p.rotation, pv.x, pv.y)
	if math.Abs(float64(p.hoverX)-x) > 1 || math.Abs(float64(p.hoverY)-y) > 1 {
		t.Errorf("the card is at (%v, %v) after rotating, want the player's point (%v, %v)",
			p.hoverX, p.hoverY, x, y)
	}
	if p.rotation != p.canonicalRotation {
		t.Logf("card moved from (%v, %v) to (%v, %v) with rotation %d",
			beforeX, beforeY, p.hoverX, p.hoverY, p.rotation)
	}
}

// TestFKeyDoesNothingOnTheLibraryScreen checks F and Shift+F are replay-screen
// keys: on the library screen they neither change the screen nor inspect (and
// never announce) a player.
func TestFKeyDoesNothingOnTheLibraryScreen(t *testing.T) {
	a, _ := newLibraryApp(t)
	tt := ui.NewTester(a.View, 1280, 780)
	tt.Frame()
	tt.Announcements()

	tt.Key(0, ui.KeyF)
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyF)
	tt.Frame()
	if a.screen != screenLibrary || a.rep != nil {
		t.Fatalf("F on the library screen left screen %v with replay %+v", a.screen, a.rep)
	}
	if got := tt.Announcements(); len(got) != 0 {
		t.Errorf("F on the library screen announced %q", got)
	}
}

// TestMapRegionIsNamedFocusableRegion checks A11Y-3: the map canvas is a region
// with a Japanese name, a keyboard tab stop, and its keys listed as
// aria-keyshortcuts — including the F / Shift+F inspection keys. The standing
// shortcut wall the description used to duplicate is deleted (design audit F-03),
// so the description is the short hint and the keys name the rest.
func TestMapRegionIsNamedFocusableRegion(t *testing.T) {
	h := newDialogHarness(t, 1280, 800)
	info, ok := h.tt.AccessByRole(ui.RoleRegion, "リプレイマップ")
	if !ok {
		t.Fatalf("the map is not a region named リプレイマップ; access: %+v", h.tt.AccessAll())
	}
	if !info.Focusable {
		t.Error("the map region does not take the keyboard focus")
	}
	for _, want := range []string{"Space", "F", "Shift+F"} {
		if !strings.Contains(info.KeyShortcuts, want) {
			t.Errorf("the map region's aria-keyshortcuts %q does not list %q", info.KeyShortcuts, want)
		}
	}
	if strings.Contains(info.Description, "前後ラウンド") || strings.Contains(info.Description, "Shift+←") {
		t.Errorf("the map region's description still carries the deleted shortcut wall: %q", info.Description)
	}
	// The description names what the region does without hovering: its keys.
	// While a target is hovered it becomes that target's card text (I-12), so
	// the standing hint is only required with nothing hovered.
	for _, want := range []string{"Space", "Esc", "F"} {
		if !strings.Contains(info.Description, want) {
			t.Errorf("the map region's hint = %q, want it to name %q", info.Description, want)
		}
	}

	// Clicking the map focuses the region, as a tab stop does.
	b := h.app.rep.mapBounds
	h.tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
	h.tt.Frame()
	if !h.tt.Focused("リプレイマップ") {
		t.Errorf("clicking the map did not focus the region; texts: %q", h.tt.Texts())
	}
}

// TestKeysStillWorkWhileTheMapRegionIsFocused checks the region's focus does not
// take the screen's keys: with the map focused, Space toggles playback, ←/→ seek,
// R turns the map and F inspects a player — the keys the region advertises.
func TestKeysStillWorkWhileTheMapRegionIsFocused(t *testing.T) {
	h := freshInspectionHarness(t)
	p := h.app.rep
	b := p.mapBounds
	h.tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
	h.tt.Frame()
	if !h.tt.Focused("リプレイマップ") {
		t.Fatalf("clicking the map did not focus the region; texts: %q", h.tt.Texts())
	}

	h.tt.Key(0, ui.KeySpace)
	h.tt.Frame()
	if !p.clock.isPlaying() {
		t.Error("Space did not start playback with the map region focused")
	}
	h.tt.Key(0, ui.KeySpace)
	h.tt.Frame()
	if p.clock.isPlaying() {
		t.Error("Space did not pause playback with the map region focused")
	}

	before := p.clock.T()
	h.tt.Key(0, ui.KeyRight)
	h.tt.Frame()
	if got := p.clock.T(); got <= before {
		t.Errorf("→ did not seek with the map region focused (%.0f -> %.0f)", before, got)
	}

	rotation := p.rotation
	h.tt.Key(0, ui.KeyR)
	h.tt.Frame()
	if p.rotation == rotation {
		t.Error("R did not turn the map with the map region focused")
	}

	alive := p.inspectableSlots()
	if len(alive) == 0 {
		t.Skip("no alive players to inspect")
	}
	h.tt.Key(0, ui.KeyF)
	h.tt.Frame()
	if !p.inspectActive || p.inspectSlot != alive[0] {
		t.Errorf("F did not inspect a player with the map region focused: active=%v slot=%d",
			p.inspectActive, p.inspectSlot)
	}
}

// TestMapRegionKeepsPointerInteraction checks making the canvas a focusable
// region did not break the pointer: the wheel still zooms around it, hovering
// still resolves the player under it, a click still focuses that player, a drag
// still pans the map, and a drawing tool still draws on it.
func TestMapRegionKeepsPointerInteraction(t *testing.T) {
	h := freshInspectionHarness(t)
	p := h.app.rep
	if p.mapAsset == nil || p.mapBounds.W <= 1 {
		t.Skip("the replay has no map to point at")
	}

	// The wheel zooms around the pointer.
	b := p.mapBounds
	cx, cy := b.X+b.W/2, b.Y+b.H/2
	h.tt.Scroll(cx, cy, 0, -120)
	h.tt.Frame()
	if p.zoom <= 1 {
		t.Fatalf("the wheel over the map did not zoom in: zoom = %v", p.zoom)
	}

	// Hovering a player icon resolves that player.
	slot := -1
	pv := playerVisual{}
	vp := newMapViewportZoom(p.mapBounds, p.zoom, p.panX, p.panY)
	for i := range p.visual.players {
		candidate := &p.visual.players[i]
		if !candidate.present || !candidate.alive || !candidate.poseValid {
			continue
		}
		x, y := vp.worldToCanvas(p.mapAsset, p.rotation, candidate.x, candidate.y)
		if x < float64(b.X)+2 || y < float64(b.Y)+2 ||
			x > float64(b.X+b.W)-2 || y > float64(b.Y+b.H)-2 {
			continue
		}
		slot, pv = i, *candidate
		h.tt.Move(float32(x), float32(y))
		h.tt.Frame()
		break
	}
	if slot < 0 {
		t.Skip("no alive player icon is inside the map canvas")
	}
	if p.hoverSlot != slot {
		t.Errorf("hovering player %d's icon left hoverSlot %d", slot, p.hoverSlot)
	}

	// Clicking the icon focuses the player.
	x, y := vp.worldToCanvas(p.mapAsset, p.rotation, pv.x, pv.y)
	h.tt.ClickAt(float32(x), float32(y))
	h.tt.Frame()
	if p.focusedSlot != slot && p.pendingFocus != slot {
		t.Errorf("clicking player %d's icon left focus %d / pending %d",
			slot, p.focusedSlot, p.pendingFocus)
	}

	// A drag pans the map.
	panX, panY := p.panX, p.panY
	h.tt.Press(cx, cy)
	h.tt.Move(cx+40, cy+30)
	h.tt.Release(cx+40, cy+30)
	h.tt.Frame()
	if p.panX == panX && p.panY == panY {
		t.Errorf("a drag on the map did not pan it (pan = %v, %v)", p.panX, p.panY)
	}

	// The pen tool still draws: a dragged stroke lands in the round's drawings.
	h.tt.Key(0, ui.KeyD)
	h.tt.Frame()
	before := len(p.annotations)
	h.tt.Press(b.X+b.W*0.3, b.Y+b.H*0.4)
	h.tt.Move(b.X+b.W*0.45, b.Y+b.H*0.5)
	h.tt.Release(b.X+b.W*0.45, b.Y+b.H*0.5)
	h.tt.Frame()
	if got := len(p.annotations); got <= before {
		t.Errorf("dragging with the pen added no drawing (annotations %d -> %d)", before, got)
	}
}

// TestIconOnlyControlsAreNamed checks the A11Y-2 sweep: the bar's icon-only
// buttons have accessible names, its row is a toolbar, and the library header's
// icon buttons are named too.
func TestIconOnlyControlsAreNamed(t *testing.T) {
	h := newDialogHarness(t, 1280, 800)
	h.tt.Frame()
	for _, name := range []string{
		"ショートカット一覧を開く",
		"表示設定を開く",
		"タイトルを変更",
		"マップを 90° 回転",
		"ライブラリに戻る",
		"ズーム・パン・回転をリセット",
		"リプレイを開く…",
	} {
		if _, ok := h.tt.Access(name); !ok {
			t.Errorf("the replay top bar has no control named %q; access: %+v", name, h.tt.AccessAll())
		}
	}
	// The palette is the title bar's icon-only entry (F-11).
	if _, ok := h.tt.Access(paletteButtonName); !ok {
		t.Errorf("the title bar has no control named %q; access: %+v", paletteButtonName, h.tt.AccessAll())
	}
	if _, ok := h.tt.AccessByRole(ui.RoleToolbar, "リプレイ操作"); !ok {
		t.Errorf("the replay top bar is not a named toolbar; access: %+v", h.tt.AccessAll())
	}
	if info, ok := h.tt.Access("ソース: " + mustSourceBadge(h.item.Source)); !ok {
		t.Errorf("the source badge is not named for assistive technology; badge = %q", mustSourceBadge(h.item.Source))
	} else if info.Description == "" {
		t.Error("the source badge has no description")
	}

	// The library header's ？ and ⚙ carry names as well.
	a, _ := newLibraryApp(t)
	ltt := ui.NewTester(a.View, 1280, 780)
	ltt.Frame()
	for _, name := range []string{"ショートカット一覧を開く", "表示設定を開く"} {
		if _, ok := ltt.Access(name); !ok {
			t.Errorf("the library header has no control named %q; access: %+v", name, ltt.AccessAll())
		}
	}
	if _, ok := ltt.Access("リプレイ一覧"); !ok {
		t.Errorf("the library list has no accessible name; access: %+v", ltt.AccessAll())
	}
}

// mustSourceBadge is sourceBadge's label, for test messages.
func mustSourceBadge(source library.ReplaySource) string {
	label, _ := sourceBadge(source)
	return label
}

// TestDrawerToggleIsAPressedToggleButton checks the 分析 button's
// aria-pressed-equivalent: it is a toggle button, not pressed while the drawer
// is closed and pressed while it shows.
func TestDrawerToggleIsAPressedToggleButton(t *testing.T) {
	h := newDialogHarness(t, 1280, 800)
	h.tt.Frame()
	info, ok := h.tt.Access("分析")
	if !ok {
		t.Fatalf("the drawer toggle has no accessible name; access: %+v", h.tt.AccessAll())
	}
	if info.Role != ui.RoleToggleButton {
		t.Errorf("the drawer toggle's role = %v, want a toggle button", info.Role)
	}
	if info.Checked {
		t.Error("the closed drawer's toggle reads pressed")
	}
	if err := h.tt.Click("分析"); err != nil {
		t.Fatalf("click 分析: %v", err)
	}
	h.tt.Frame()
	if !h.app.drawer.open {
		t.Fatal("分析 did not open the drawer")
	}
	info, ok = h.tt.Access("分析")
	if !ok {
		t.Fatal("the drawer toggle vanished when the drawer opened")
	}
	if !info.Checked {
		t.Error("the open drawer's toggle does not read pressed")
	}
}

// TestHUDRowAccessSemantics checks a HUD row's A11Y-2 semantics: it is a row
// named by the player and their state, selected while that player is the focused
// one, and its 詳細 button stays reachable in the accessibility tree (the row is
// not a leaf role).
func TestHUDRowAccessSemantics(t *testing.T) {
	a := hudTestApp(t)
	p := hudTestSession()
	p.focusedSlot = 0
	tt := hudPanelTester(a, p, 1280, 900)
	tt.Frame()

	rowName := "P1 Alpha（DEF · Sova）HP 100+50 · Vandal · 2/1/4 · U3 · $800"
	info, ok := tt.Access(rowName)
	if !ok {
		t.Fatalf("the HUD row has no accessible name; access: %+v", tt.AccessAll())
	}
	if info.Role != ui.RoleRow {
		t.Errorf("the HUD row's role = %v, want a row", info.Role)
	}
	if !info.Selected {
		t.Error("the focused player's HUD row does not read selected")
	}
	if _, ok := tt.Access("P1 の詳細"); !ok {
		t.Errorf("the row's 詳細 button is missing from the access tree; access: %+v", tt.AccessAll())
	}
	// The other, unfocused row is not selected.
	otherName := "P6 Bravo（ATK · Omen）脱落 · Ghost · 0/1/0 · U1 · $0"
	other, ok := tt.Access(otherName)
	if !ok {
		t.Fatalf("the second HUD row has no accessible name; access: %+v", tt.AccessAll())
	}
	if other.Selected {
		t.Error("an unfocused HUD row reads selected")
	}
}

// TestDialogControlsAreNamed checks the dialog sweep: the dialogs' close button
// documents Escape, and the dialog title is a level-1 heading.
func TestDialogControlsAreNamed(t *testing.T) {
	h := newDialogHarness(t, 1280, 800)
	if err := h.tt.Click(helpButtonName); err != nil {
		t.Fatalf("click %s: %v", helpButtonName, err)
	}
	h.tt.Frame()
	close, ok := h.tt.Access("閉じる")
	if !ok {
		t.Fatalf("the help dialog has no 閉じる button; access: %+v", h.tt.AccessAll())
	}
	if !strings.Contains(close.KeyShortcuts, "Escape") {
		t.Errorf("the close button's aria-keyshortcuts = %q, want Escape", close.KeyShortcuts)
	}
	title, ok := h.tt.Access("キーボードショートカット")
	if !ok {
		t.Fatalf("the help dialog has no title; access: %+v", h.tt.AccessAll())
	}
	if title.Role != ui.RoleHeading || title.Level != 1 {
		t.Errorf("the dialog title is role %v level %d, want a level-1 heading", title.Role, title.Level)
	}
}
