package nativeui

// The help dialog's tests: opened by the ? shortcut and by the ？ buttons on both
// screens, the three shortcut groups and the pan tool's selection rows, and
// closed by Escape, the 閉じる button and ? again.

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// helpDialogTexts are the strings the help dialog must show: the title, the three
// WebView groups, and a sample of each group's rows, including the Delete /
// Backspace row the native app now implements.
var helpDialogTexts = []string{
	"キーボードショートカット",
	"再生・シーク",
	"ツール・描画",
	"表示・画面",
	"Space", "再生 / 一時停止",
	"← / →", "2秒戻す / 進める",
	"Shift + ← / →", "5秒戻す / 進める",
	"[ / ]", "前のラウンド / 次のラウンド",
	"1 – 0", "選手をフォーカス",
	"Delete / Backspace", "選択中の描画を削除",
	"Shift + C", "すべての描画と定規を消去",
	"同じツールキーを 2 回", "移動ツールに戻る",
	"Ctrl / Cmd + Z", "元に戻す",
	"Ctrl / Cmd + Shift + Z", "やり直す",
	"R", "マップを 90° 回転",
	"Ctrl / Cmd + K", "コマンドパレットを開く（Ctrl / Cmd + Shift + P でも開く）",
	"Ctrl / Cmd + O", "リプレイ JSON を開く",
	"ホイール", "Esc", "描画ツール → 選択 → ドロワー", "?", "このヘルプを開く / 閉じる",
	"閉じる",
}

// TestHelpOpensWithQuestionKeyAndClosesToggle runs the ? shortcut: it opens the
// dialog, a second ? closes it, and Escape closes it too.
func TestHelpOpensWithQuestionKeyAndClosesToggle(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	if h.app.help.open {
		t.Fatal("the help dialog starts open")
	}
	h.tt.Key(ui.Shift, ui.KeySlash)
	h.tt.Frame()
	if !h.app.help.open {
		t.Fatalf("? did not open the help dialog; texts: %q", h.tt.Texts())
	}
	for _, want := range helpDialogTexts {
		if !h.tt.HasText(want) {
			t.Errorf("help dialog does not show %q; texts: %q", want, h.tt.Texts())
		}
	}
	if h.app.screen != screenReplay || h.app.rep == nil {
		t.Error("opening the help dialog left the replay screen")
	}

	// ? toggles it closed again.
	h.tt.Key(ui.Shift, ui.KeySlash)
	h.tt.Frame()
	if h.app.help.open {
		t.Fatalf("? did not close the help dialog; texts: %q", h.tt.Texts())
	}
	if h.tt.HasText("キーボードショートカット") {
		t.Errorf("closed help dialog still renders; texts: %q", h.tt.Texts())
	}

	// Escape closes it as well.
	h.tt.Key(ui.Shift, ui.KeySlash)
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.help.open {
		t.Fatal("Escape did not close the help dialog")
	}
	if h.app.screen != screenReplay {
		t.Fatalf("Escape in the help dialog changed the screen to %v, want the replay", h.app.screen)
	}

	// And the 閉じる button.
	h.tt.Key(ui.Shift, ui.KeySlash)
	h.tt.Frame()
	if err := h.tt.Click("閉じる"); err != nil {
		t.Fatalf("click 閉じる: %v", err)
	}
	h.tt.Frame()
	if h.app.help.open {
		t.Fatal("閉じる did not close the help dialog")
	}
}

// TestHelpOpensFromButtons checks the help buttons on the replay top bar and on
// the library header open the same dialog. The replay bar's is the icon-only
// ショートカット一覧を開く control of the UI-chrome pass; the library header's
// still paints its ？ (library.go).
func TestHelpOpensFromButtons(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	if err := h.tt.Click(helpButtonName); err != nil {
		t.Fatalf("click %s in the replay top bar: %v", helpButtonName, err)
	}
	h.tt.Frame()
	if !h.app.help.open {
		t.Fatalf("the %s button did not open the help dialog; texts: %q", helpButtonName, h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.help.open {
		t.Fatal("Escape did not close the help dialog opened by the button")
	}

	// The library screen's header has the same button, still as the ？ glyph.
	// A fresh app starts on the library screen.
	lib, _ := newLibraryApp(t)
	ltt := ui.NewTester(lib.View, 1100, 780)
	if err := ltt.Click("？"); err != nil {
		t.Fatalf("click ？ in the library header: %v", err)
	}
	ltt.Frame()
	if !lib.help.open {
		t.Fatalf("the library ？ button did not open the help dialog; texts: %q", ltt.Texts())
	}
	if !ltt.HasText("再生・シーク") || !ltt.HasText("ツール・描画") {
		t.Errorf("library help dialog is missing its groups; texts: %q", ltt.Texts())
	}
	ltt.Key(0, ui.KeyEscape)
	ltt.Frame()
	if lib.help.open {
		t.Fatal("Escape did not close the library help dialog")
	}
}

// TestHelpListsOnlyNativeShortcuts checks the cheat sheet claims no shortcut the
// native app does not implement: Delete/Backspace is a real row now (not 未対応),
// the pan row describes selecting and moving a drawing, and the drawing keys the
// toolbar shows are all listed.
func TestHelpListsOnlyNativeShortcuts(t *testing.T) {
	h := newDialogHarness(t, 1200, 860)
	h.app.SetHelpOpen(true)
	h.tt.Frame()
	if !h.app.help.open {
		t.Fatal("SetHelpOpen(true) did not open the help dialog")
	}
	// The Delete/Backspace row is a supported shortcut, not a 未対応 line.
	if !h.tt.HasText("選択中の描画を削除") {
		t.Errorf("the Delete/Backspace row is missing; texts: %q", h.tt.Texts())
	}
	if count := countText(h.tt, "未対応"); count != 0 {
		t.Errorf("the help dialog still marks %d rows 未対応, want every shortcut implemented", count)
	}
	// The pan tool's row says it selects, moves and deselects drawings.
	if !h.tt.HasText("描画をクリックで選択") {
		t.Errorf("the pan row does not describe selecting a drawing; texts: %q", h.tt.Texts())
	}
	// The shortcuts it lists are the ones the app really implements: the drawing
	// keys the toolbar shows and the playback keys the controls row names.
	for _, key := range []string{"V", "M", "D", "A", "E"} {
		if !hasExactText(h.tt, key) {
			t.Errorf("the help dialog does not list the %s key", key)
		}
	}
	// F-49: the two palette chords are one row, not two rows for one action.
	if got := countText(h.tt, "Ctrl / Cmd + Shift + P"); got != 0 {
		t.Errorf("the help dialog still has a separate Ctrl/Cmd+Shift+P row (%d); texts: %q",
			got, h.tt.Texts())
	}
	if got := countText(h.tt, "Ctrl / Cmd + K"); got != 1 {
		t.Errorf("the help dialog has %d Ctrl/Cmd+K rows, want one", got)
	}
}
