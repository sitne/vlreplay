package nativeui

// The shortcut tests: the keys the help dialog documents — 2 s and 5 s seeks,
// round stepping, player focus slots, clearing the round's drawings, rotating the
// map and ズーム・パン・回転をリセット, the Ctrl/Cmd+O import hook and ? — plus the Escape ordering
// that closes one layer at a time, and the tool/colour selection the app state
// remembers.

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
)

// TestSeekShortcutsTwoAndFiveSeconds checks ←/→ seek two seconds and Shift+←/→
// five.
func TestSeekShortcutsTwoAndFiveSeconds(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	base := 20_000.0
	p.clock.seek(base, h.tt.Now())
	h.tt.Frame()

	h.tt.Key(0, ui.KeyRight)
	h.tt.Frame()
	if got := p.clock.T(); math.Abs(got-(base+seekStepMs)) > 2 {
		t.Fatalf("→ seeked to %v, want %v", got, base+seekStepMs)
	}
	h.tt.Key(ui.Shift, ui.KeyRight)
	h.tt.Frame()
	if got := p.clock.T(); math.Abs(got-(base+seekStepMs+seekStepCoarseMs)) > 2 {
		t.Fatalf("Shift+→ seeked to %v, want %v", got, base+seekStepMs+seekStepCoarseMs)
	}
	h.tt.Key(0, ui.KeyLeft)
	h.tt.Frame()
	if got := p.clock.T(); math.Abs(got-(base+seekStepCoarseMs)) > 2 {
		t.Fatalf("← seeked to %v, want %v", got, base+seekStepCoarseMs)
	}
	h.tt.Key(ui.Shift, ui.KeyLeft)
	h.tt.Frame()
	if got := p.clock.T(); math.Abs(got-base) > 2 {
		t.Fatalf("Shift+← seeked to %v, want back to %v", got, base)
	}
}

// TestBracketShortcutsStepRounds checks [ and ] seek to the previous and next
// round's reset.
func TestBracketShortcutsStepRounds(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	if len(p.bundle.Rounds) < 2 {
		t.Skip("the replay has a single round")
	}
	p.clock.seek(float64(p.bundle.Rounds[0].ResetMs), h.tt.Now())
	h.tt.Frame()
	if p.roundIndex != 0 {
		t.Fatalf("roundIndex = %d at the first round's reset", p.roundIndex)
	}
	h.tt.Key(0, ui.KeyBracketRight)
	h.tt.Frame()
	if p.roundIndex != 1 {
		t.Fatalf("roundIndex = %d after ], want the next round", p.roundIndex)
	}
	if got, want := p.clock.T(), float64(p.bundle.Rounds[1].ResetMs); math.Abs(got-want) > 2 {
		t.Fatalf("time after ] = %v, want the round reset %v", got, want)
	}
	h.tt.Key(0, ui.KeyBracketLeft)
	h.tt.Frame()
	if p.roundIndex != 0 {
		t.Fatalf("roundIndex = %d after [, want the previous round", p.roundIndex)
	}
}

// TestFocusSlotShortcuts checks 1–0 focus the ten player slots and pressing the
// same digit again clears the focus.
func TestFocusSlotShortcuts(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	h.tt.Key(0, ui.Key1)
	h.tt.Frame()
	if p.focusedSlot != 0 {
		t.Fatalf("focusedSlot = %d after 1, want 0", p.focusedSlot)
	}
	h.tt.Key(0, ui.Key1)
	h.tt.Frame()
	if p.focusedSlot != focusNone {
		t.Fatalf("focusedSlot = %d after pressing 1 again, want none", p.focusedSlot)
	}
	h.tt.Key(0, ui.Key0)
	h.tt.Frame()
	if p.focusedSlot != 9 {
		t.Fatalf("focusedSlot = %d after 0, want slot 9", p.focusedSlot)
	}
	h.tt.Key(0, ui.Key5)
	h.tt.Frame()
	if p.focusedSlot != 4 {
		t.Fatalf("focusedSlot = %d after 5, want slot 4", p.focusedSlot)
	}
}

// TestClearDrawingsShortcut checks Shift+C clears the round's drawings — the
// ruler mark included — and persists the removal.
func TestClearDrawingsShortcut(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	p.annotations = []session.TacticalAnnotation{{
		ID: "ann-test", Kind: "pen", Color: "#facc15",
		Points: [][2]float64{{0, 0}, {120, 80}},
	}}
	addRulerMark(p, [2]float64{0, 0}, [2]float64{300, 0})
	h.tt.Frame()
	if !p.hasDrawings() {
		t.Fatal("the round's drawings are not set up")
	}
	h.tt.Key(ui.Shift, ui.KeyC)
	h.tt.Frame()
	h.tt.Frame()
	if p.hasDrawings() {
		t.Fatalf("Shift+C left drawings: %+v", p.annotations)
	}
	data, err := h.app.sessions.Get(h.item.ID)
	if err != nil {
		t.Fatalf("read session: %v", err)
	}
	if _, ok := data.Drawings[p.roundKey()]; ok {
		t.Errorf("Shift+C left the round's drawings in the session: %+v", data.Drawings)
	}
}

// TestRotateShortcutAndViewReset checks R turns the map a quarter turn on top of
// its canonical rotation, four turns return it, and ズーム・パン・回転をリセット restores the
// canonical orientation.
func TestRotateShortcutAndViewReset(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	canonical := p.canonicalRotation
	h.tt.Key(0, ui.KeyR)
	h.tt.Frame()
	if want := (canonical + 90) % 360; p.rotation != want {
		t.Fatalf("rotation = %d after R, want %d", p.rotation, want)
	}
	for i := 0; i < 3; i++ {
		h.tt.Key(0, ui.KeyR)
		h.tt.Frame()
	}
	if p.rotation != canonical {
		t.Fatalf("rotation after four R presses = %d, want the canonical %d", p.rotation, canonical)
	}
	h.tt.Key(0, ui.KeyR)
	h.tt.Frame()
	if p.rotation == canonical {
		t.Fatal("R did not turn the map")
	}
	if err := h.tt.Click("ズーム・パン・回転をリセット"); err != nil {
		t.Fatalf("click ズーム・パン・回転をリセット: %v", err)
	}
	h.tt.Frame()
	if p.rotation != canonical {
		t.Errorf("ズーム・パン・回転をリセット left rotation %d, want the canonical %d", p.rotation, canonical)
	}
	if p.userRotation != 0 {
		t.Errorf("ズーム・パン・回転をリセット left the user rotation %d", p.userRotation)
	}
}

// TestImportJSONShortcutHook checks Ctrl/Cmd+O reaches the import action (which
// the app points at the picker's JSON file import, and a test replaces).
func TestImportJSONShortcutHook(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	calls := 0
	h.app.importJSON = func(*ui.Context) { calls++ }
	h.tt.Key(ui.Cmd, ui.KeyO)
	h.tt.Frame()
	if calls != 1 {
		t.Fatalf("Ctrl/Cmd+O called the import action %d times, want once", calls)
	}
	// Shown on the library screen too.
	h.tt.Click("← ライブラリ")
	h.tt.Frame()
	h.tt.Key(ui.Cmd, ui.KeyO)
	h.tt.Frame()
	if calls != 2 {
		t.Fatalf("Ctrl/Cmd+O on the library screen called the import action %d times, want twice", calls)
	}
}

// TestQuestionKeyOnLibraryScreen checks ? opens the help from the library screen
// and closes it again.
func TestQuestionKeyOnLibraryScreen(t *testing.T) {
	a, _ := newLibraryApp(t)
	tt := ui.NewTester(a.View, 1100, 780)
	if a.screen != screenLibrary {
		t.Fatalf("a fresh app starts on screen %v, want the library", a.screen)
	}
	tt.Key(ui.Shift, ui.KeySlash)
	tt.Frame()
	if !a.help.open {
		t.Fatalf("? did not open the help on the library screen; texts: %q", tt.Texts())
	}
	if !tt.HasText("再生・シーク") {
		t.Errorf("the library help dialog has no groups; texts: %q", tt.Texts())
	}
	tt.Key(ui.Shift, ui.KeySlash)
	tt.Frame()
	if a.help.open {
		t.Error("? did not close the library help dialog")
	}
}

// TestEscapeClosesOneLayerAtATime walks the layer stack with Escape: the help
// dialog, then the coaching drawer, then the replay screen itself, leaving the
// library.
func TestEscapeClosesOneLayerAtATime(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	if err := h.tt.Click("分析"); err != nil {
		t.Fatalf("click 分析: %v", err)
	}
	h.tt.Frame()
	if !h.app.drawer.open {
		t.Fatal("分析 did not open the drawer")
	}
	h.tt.Key(ui.Shift, ui.KeySlash)
	h.tt.Frame()
	if !h.app.help.open {
		t.Fatal("? did not open the help dialog")
	}

	// 1: the help dialog closes, the drawer and the replay stay.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.help.open {
		t.Fatal("the first Escape did not close the help dialog")
	}
	if !h.app.drawer.open {
		t.Fatal("the first Escape also closed the drawer")
	}
	if h.app.screen != screenReplay {
		t.Fatalf("the first Escape changed the screen to %v", h.app.screen)
	}

	// 2: the drawer closes, the replay stays.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.drawer.open {
		t.Fatal("the second Escape did not close the drawer")
	}
	if h.app.screen != screenReplay {
		t.Fatalf("the second Escape changed the screen to %v", h.app.screen)
	}

	// 3: the replay closes, the library shows.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.screen != screenLibrary || h.app.rep != nil {
		t.Fatalf("the third Escape left screen %v with replay %+v, want the library", h.app.screen, h.app.rep)
	}
	if !h.tt.HasText("再読込") {
		t.Errorf("the library screen did not come back; texts: %q", h.tt.Texts())
	}
}

// TestToolAndColorSelectionPersist clicks the pen tool and the red colour, then
// checks a second app opens the replay with the same selection.
func TestToolAndColorSelectionPersist(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	// The tactical palette's 赤, the colour this test picks.
	wantRed := "#ef4444"
	if err := h.tt.Click("フリー"); err != nil {
		t.Fatalf("click フリー D: %v", err)
	}
	h.tt.Frame()
	if p.tool != toolPen {
		t.Fatalf("tool = %v after clicking フリー D, want the pen", p.tool)
	}
	// The rail keeps one swatch; the colours live in the row it opens.
	openDrawPresetPopover(t, h.tt, h.app)
	if err := h.tt.Click("パレットの色: 赤"); err != nil {
		t.Fatalf("click 赤: %v", err)
	}
	h.tt.Frame()
	if p.drawColor != wantRed {
		t.Fatalf("draw colour = %q after clicking 赤, want %q", p.drawColor, wantRed)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	doc := readNativeState(t, h.paths)
	if doc.Tool != "pen" || doc.DrawColor != wantRed {
		t.Errorf("native_state.json tool/colour = %q/%q, want pen/%q", doc.Tool, doc.DrawColor, wantRed)
	}

	a2 := New(h.paths)
	if a2.settings.tool != toolPen || a2.settings.drawColor != wantRed {
		t.Errorf("a new app's tool/colour = %v/%q, want pen/%q", a2.settings.tool, a2.settings.drawColor, wantRed)
	}
	if err := a2.Open(h.item.ID); err != nil {
		t.Fatalf("reopen the replay: %v", err)
	}
	if a2.rep.tool != toolPen || a2.rep.drawColor != wantRed {
		t.Errorf("the reopened replay's tool/colour = %v/%q, want pen/%q",
			a2.rep.tool, a2.rep.drawColor, wantRed)
	}
}

// TestDrawerAndScreenStatePersist checks the drawer's open flag and the screen
// come back from the state file.
func TestDrawerAndScreenStatePersist(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	h.app.SetDrawerOpen(true)
	doc := readNativeState(t, h.paths)
	if doc.Screen != "replay" || doc.LastReplayID != h.item.ID || !doc.DrawerOpen {
		t.Fatalf("native_state.json = %+v, want the replay screen with the drawer open", doc)
	}
	a2 := New(h.paths)
	if !a2.drawer.open {
		t.Error("a new app does not restore the open drawer")
	}
	if a2.lastScreen != screenReplay || a2.lastReplayID != h.item.ID {
		t.Errorf("new app last screen/replay = %v/%q", a2.lastScreen, a2.lastReplayID)
	}
}

// TestRestoreLastReplay reopens the last replay at startup, and stays on the
// library when the last screen was the library.
func TestRestoreLastReplay(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	// Return to the library, as closing the replay does.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.screen != screenLibrary {
		t.Fatalf("screen = %v after Escape, want the library", h.app.screen)
	}
	doc := readNativeState(t, h.paths)
	if doc.Screen != "library" {
		t.Fatalf("native_state.json screen = %q after closing the replay, want library", doc.Screen)
	}
	a2 := New(h.paths)
	if a2.screen != screenLibrary {
		t.Fatalf("a new app starts on screen %v, want the library", a2.screen)
	}
	a2.RestoreLastReplay()
	if a2.screen != screenLibrary || a2.rep != nil {
		t.Errorf("RestoreLastReplay reopened %+v after the replay was closed", a2.rep)
	}

	// Open another replay, then a restart restores it.
	item := firstVLRR(t, a2)
	if err := a2.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	a3 := New(h.paths)
	if a3.screen != screenLibrary {
		t.Fatalf("a new app starts on the replay screen without RestoreLastReplay")
	}
	a3.RestoreLastReplay()
	if a3.screen != screenReplay || a3.rep == nil {
		t.Fatalf("RestoreLastReplay left screen %v with replay %+v, want the last replay", a3.screen, a3.rep)
	}
	if a3.rep.id != item.ID {
		t.Errorf("RestoreLastReplay opened %q, want %q", a3.rep.id, item.ID)
	}
	tt := ui.NewTester(a3.View, 1100, 780)
	tt.Frame()
	if !tt.HasText("DEF") {
		t.Errorf("the restored replay screen is not rendering; texts: %q", tt.Texts())
	}
}

// TestDrawnFrameTracksThePlayhead checks the map frame the HUD reads changes with
// the playhead while paused, which the live player dialog relies on.
func TestDrawnFrameTracksThePlayhead(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	before := h.tt.Image()
	later := p.clock.T() + 15_000
	p.clock.seek(later, h.tt.Now())
	h.tt.Frame()
	h.tt.Frame()
	if diff := frameDiff(before, h.tt.Image()); diff <= 0 {
		t.Error("the frame did not change after seeking 15 s")
	}
}
