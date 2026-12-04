package nativeui

// Focus and modality tests for the shell (NTF-4 / A11Y-1): the dialogs take
// the keyboard when they open (their close button is AutoFocus), give it back
// to the control that opened them when they close, and keep Tab inside while
// they show; the command palette focuses its search field, and a shortcut-opened
// palette returns the focus to where it was.

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestHelpDialogTakesAndRestoresFocus opens the help dialog from its icon-only
// top bar button: the close button has the focus, and Escape gives it back to
// that button.
func TestHelpDialogTakesAndRestoresFocus(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	h.tt.Frame()
	if err := h.tt.Click(helpButtonName); err != nil {
		t.Fatalf("click %s: %v", helpButtonName, err)
	}
	h.tt.Frame()
	if !h.app.help.open {
		t.Fatalf("the %s button did not open the help dialog; texts: %q", helpButtonName, h.tt.Texts())
	}
	if !h.tt.Focused("閉じる") {
		t.Errorf("the help dialog's close button does not take the focus; texts: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.help.open {
		t.Fatal("Escape did not close the help dialog")
	}
	if !h.tt.Focused(helpButtonName) {
		t.Errorf("the focus did not return to the %s button; texts: %q", helpButtonName, h.tt.Texts())
	}
}

// TestSettingsAndPlayerDialogsTakeAndRestoreFocus checks the same focus
// contract for the 設定 and プレイヤー dialogs, opened by their top bar buttons.
func TestSettingsAndPlayerDialogsTakeAndRestoreFocus(t *testing.T) {
	cases := []struct {
		name   string
		open   func(*dialogHarness)
		isOpen func(*dialogHarness) bool
	}{
		{
			name: "設定",
			open: func(h *dialogHarness) {
				if err := h.tt.Click(settingsButtonName); err != nil {
					h.t.Fatalf("click %s: %v", settingsButtonName, err)
				}
			},
			isOpen: func(h *dialogHarness) bool { return h.app.settingsPane.open },
		},
		{
			name: "プレイヤー",
			open: func(h *dialogHarness) {
				if err := h.tt.Click("プレイヤー"); err != nil {
					h.t.Fatalf("click プレイヤー: %v", err)
				}
			},
			isOpen: func(h *dialogHarness) bool { return h.app.player.open },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newDialogHarness(t, 1100, 780)
			h.tt.Frame()
			tc.open(h)
			h.tt.Frame()
			if !tc.isOpen(h) {
				t.Fatalf("clicking %q did not open its dialog; texts: %q", tc.name, h.tt.Texts())
			}
			if !h.tt.Focused("閉じる") {
				t.Errorf("%q's dialog does not focus its close button; texts: %q", tc.name, h.tt.Texts())
			}
			h.tt.Key(0, ui.KeyEscape)
			h.tt.Frame()
			if tc.isOpen(h) {
				t.Fatalf("Escape did not close the dialog opened by %q", tc.name)
			}
			if h.tt.Focused("閉じる") {
				t.Errorf("%q's dialog still has the focus after closing", tc.name)
			}
		})
	}
}

// TestPaletteSearchFieldTakesAndRestoresFocus opens the palette with the
// keyboard from a focused toolbar button: the search field takes the focus,
// and Escape gives it back to the button that had it.
func TestPaletteSearchFieldTakesAndRestoresFocus(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	h.tt.Frame()
	if err := h.tt.Click("ズーム・パン・回転をリセット"); err != nil {
		t.Fatalf("click ズーム・パン・回転をリセット: %v", err)
	}
	h.tt.Frame()
	if !h.tt.Focused("ズーム・パン・回転をリセット") {
		t.Fatalf("the toolbar button did not take the focus; texts: %q", h.tt.Texts())
	}
	openPaletteTest(t, h.tt)
	if !h.tt.Focused("コマンド検索") {
		t.Fatalf("the palette's search field does not take the focus; texts: %q", h.tt.Texts())
	}
	closePaletteTest(t, h.tt)
	if h.app.palette.open {
		t.Fatal("Escape did not close the palette")
	}
	if !h.tt.Focused("ズーム・パン・回転をリセット") {
		t.Errorf("the focus did not return to the toolbar button; texts: %q", h.tt.Texts())
	}
}

// TestModalKeepsTheFocusInside tabs around the picker modal: every Tab lands on
// a control of the dialog (MyGo's modal makes the window behind it inert), never
// on a control of the screen behind it. (The settings surface is a non-modal
// sheet now — F-15 — so the picker is the modal under test.)
func TestModalKeepsTheFocusInside(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	h.tt.Frame()
	if err := h.tt.Click("リプレイを開く…"); err != nil {
		t.Fatalf("open the picker: %v", err)
	}
	h.tt.Frame()
	if !h.app.picker.open {
		t.Fatal("the picker did not open")
	}
	seen := map[string]bool{}
	dialogControls := []string{
		"閉じる", "リプレイを検索", "再読込", "名前を変更", "IDをコピー", "削除",
	}
	for i := 0; i < 14; i++ {
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		for _, behind := range []string{helpButtonName, paletteButtonName, "分析", "プレイヤー", "リプレイを開く…"} {
			if h.tt.Focused(behind) {
				t.Fatalf("Tab %d escaped the dialog to %q; texts: %q", i+1, behind, h.tt.Texts())
			}
		}
		for _, name := range dialogControls {
			if h.tt.Focused(name) {
				seen[name] = true
			}
		}
	}
	if len(seen) < 2 {
		t.Errorf("Tab reached only %d of the picker's controls: %v", len(seen), seen)
	}
	if !h.app.picker.open {
		t.Error("tabbing closed the picker")
	}
}
