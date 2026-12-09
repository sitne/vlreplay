package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/ingest"
)

func TestDesktopErgonomicsF11TogglesFullScreen(t *testing.T) {
	a, _ := newLibraryApp(t)
	tt := ui.NewTester(a.View, 1100, 780)
	calls := 0
	a.toggleFullScreen = func() { calls++ }
	tt.Key(0, ui.KeyF11)
	tt.Frame()
	if calls != 1 {
		t.Fatalf("F11 toggled fullscreen %d times, want once", calls)
	}
	tt.Key(0, ui.KeyF11)
	tt.Frame()
	if calls != 2 {
		t.Fatalf("the second F11 toggled fullscreen %d times, want twice", calls)
	}
}

func TestDesktopErgonomicsActiveWorkForClose(t *testing.T) {
	a := New(testPaths(t))
	if a.hasActiveWorkForClose() {
		t.Fatal("a fresh app reports active work")
	}
	a.stateErr = "state"
	if !a.hasActiveWorkForClose() {
		t.Error("a state error does not guard the close")
	}
	a.stateErr = ""
	a.export.phase = exportRendering
	if !a.hasActiveWorkForClose() {
		t.Error("a running export does not guard the close")
	}
	a.export.phase = exportIdle
	a.jobs = []ingest.IngestJob{{Status: ingestStatusRunning}}
	if !a.hasActiveWorkForClose() {
		t.Error("a running job does not guard the close")
	}
	a.jobs = nil
	a.opening.active = true
	if !a.hasActiveWorkForClose() {
		t.Error("a replay load does not guard the close")
	}
	a.opening.active = false
	a.picker.vodAnalyzeBusy = true
	if !a.hasActiveWorkForClose() {
		t.Error("a VOD analysis does not guard the close")
	}
}

func TestDesktopErgonomicsCloseConfirmModal(t *testing.T) {
	a, _ := newLibraryApp(t)
	tt := ui.NewTester(a.View, 1100, 780)
	calls := 0
	a.requestClose = func() { calls++ }
	a.stateErr = "state"
	a.closeConfirmOpen = true
	tt.Frame()
	for _, want := range []string{"終了しますか？", "キャンセル", "終了する"} {
		if !tt.HasText(want) {
			t.Errorf("the close confirmation does not show %q; texts: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("キャンセル"); err != nil {
		t.Fatalf("click キャンセル: %v", err)
	}
	tt.Frame()
	if a.closeConfirmOpen || calls != 0 {
		t.Fatalf("キャンセル left open=%v calls=%d", a.closeConfirmOpen, calls)
	}

	a.closeConfirmOpen = true
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.closeConfirmOpen || calls != 0 {
		t.Fatalf("Escape left open=%v calls=%d", a.closeConfirmOpen, calls)
	}

	a.closeConfirmOpen = true
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if calls != 1 || a.closeConfirmOpen {
		t.Fatalf("Enter did not confirm the close: open=%v calls=%d", a.closeConfirmOpen, calls)
	}
}

func TestDesktopErgonomicsHelpAndSearchKeys(t *testing.T) {
	a, _ := newLibraryApp(t)
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()

	tt.Key(0, ui.KeyF1)
	tt.Frame()
	if !a.help.open {
		t.Fatal("F1 did not open the help")
	}
	tt.Key(0, ui.KeyF1)
	tt.Frame()
	if a.help.open {
		t.Fatal("F1 did not close the help")
	}

	tt.Key(ui.Shift, ui.KeySlash)
	tt.Frame()
	if !a.help.open {
		t.Fatal("? did not open the help")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.help.open {
		t.Fatal("Escape did not close the help")
	}

	tt.Key(0, ui.KeySlash)
	tt.Frame()
	if a.focusSearchRequested || a.help.open {
		t.Fatalf("/ left focusSearchRequested=%v help=%v", a.focusSearchRequested, a.help.open)
	}
	if !tt.Focused("リプレイを検索") {
		t.Fatal("/ did not focus the library search field")
	}

	tt.Key(0, ui.KeyTab)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if a.focusSearchRequested || a.help.open {
		t.Fatalf("Ctrl+F left focusSearchRequested=%v help=%v", a.focusSearchRequested, a.help.open)
	}
	if !tt.Focused("リプレイを検索") {
		t.Fatal("Ctrl+F did not focus the library search field")
	}
}

func TestDesktopErgonomicsCtrlOSkipsTextFocus(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	calls := 0
	h.app.importJSON = func(*ui.Context) { calls++ }
	openPaletteTest(t, h.tt)
	if !h.tt.Focused("コマンド検索") {
		t.Fatal("the palette search field did not take the focus")
	}
	h.tt.Key(ui.Cmd, ui.KeyO)
	h.tt.Frame()
	if calls != 0 {
		t.Fatalf("Ctrl+O fired %d times while a text field had the focus", calls)
	}
}

func TestDesktopErgonomicsSettingsModalClosesOnBackdropAndEscape(t *testing.T) {
	a, _ := newLibraryApp(t)
	tt := ui.NewTester(a.View, 1100, 780)
	if err := tt.Click(settingsButtonName); err != nil {
		t.Fatalf("click %s: %v", settingsButtonName, err)
	}
	tt.Frame()
	if !a.settingsPane.open {
		t.Fatal("the settings modal did not open")
	}
	tt.ClickAt(5, 5)
	tt.Frame()
	if a.settingsPane.open {
		t.Fatal("clicking the backdrop did not close the settings modal")
	}

	if err := tt.Click(settingsButtonName); err != nil {
		t.Fatalf("click %s again: %v", settingsButtonName, err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.settingsPane.open {
		t.Fatal("Escape did not close the settings modal")
	}
}
