package nativeui

// The help dialog: a keyboard and mouse cheat sheet, the native counterpart of
// src/components/ShortcutsHelp.tsx. It lists exactly the shortcuts this build
// really handles — the playback keys, the drawing tools with the pan tool's
// selection and Delete/Backspace deletion, the map gestures and the display
// shortcuts added for parity.
//
// Opened by the ？ buttons in the replay top bar and the library header, and by
// the F1 or ? key; Escape, the 閉じる button and F1 or ? again close it.

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// shortcutRow is one line of the cheat sheet: the keys and what they do.
type shortcutRow struct {
	keys  string
	label string
}

// shortcutGroup is one section of the cheat sheet, in the WebView's grouping and
// order (再生・シーク / ツール・描画 / 表示・画面).
type shortcutGroup struct {
	title string
	rows  []shortcutRow
}

// helpGroups is the cheat sheet's content, grouped as src/components/ShortcutsHelp.tsx
// groups it, limited to the behaviours the native app implements.
func helpGroups() []shortcutGroup {
	return []shortcutGroup{
		{
			title: "再生・シーク",
			rows: []shortcutRow{
				{keys: "Space", label: "再生 / 一時停止（タイムラインにフォーカスがあっても有効）"},
				{keys: "← / →", label: "2秒戻す / 進める"},
				{keys: "Shift + ← / →", label: "5秒戻す / 進める"},
				{keys: "Home / End", label: "ラウンドの先頭 / 末尾（タイムラインにフォーカス時）"},
				{keys: "PageUp / PageDown", label: "前のラウンド / 次のラウンド"},
				{keys: "[ / ]", label: "前のラウンド / 次のラウンド"},
				{keys: "1 – 0", label: "選手をフォーカス（もう一度で解除）"},
				{keys: "F / Shift + F", label: "生存選手を順に検査（前/次、フォーカスとカード表示）"},
				{keys: "タイムラインのホイール", label: "タイムライン上でシーク"},
			},
		},
		{
			title: "ツール・描画",
			rows: []shortcutRow{
				{keys: "V", label: "選択・移動（描画をクリックで選択、ドラッグで移動、空クリックで解除）"},
				{keys: "M", label: "定規（ドラッグで距離を測定）"},
				{keys: "D", label: "フリーハンド描画（もう 1 回押すと選択モードに戻る）"},
				{keys: "A", label: "直線（ドラッグで始点と終点を結ぶ）"},
				{keys: "E", label: "消しゴム（もう 1 回押すと選択モードに戻る）"},
				{keys: "S", label: "直線 ↔ フリーハンド切替"},
				{keys: "G", label: "距離・移動時間表示 ON / OFF"},
				{keys: "Delete / Backspace", label: "選択中の描画を削除"},
				{keys: "X", label: "選択中の描画を削除"},
				{keys: "同じツールキーを 2 回", label: "移動ツールに戻る"},
				{keys: "Q / W", label: "前のステップ / 次のステップ（戦術ボード）"},
				{keys: "1 – 9", label: "パレット色切替（戦術ボード）"},
				{keys: "Shift + C", label: "すべての描画と定規を消去"},
				{keys: "Ctrl / Cmd + Z", label: "元に戻す"},
				{keys: "Ctrl / Cmd + Y", label: "やり直す"},
				{keys: "Ctrl / Cmd + Shift + Z", label: "やり直す"},
				{keys: "R", label: "マップを 90° 回転（表示をリセットで戻る）"},
			},
		},
		{
			title: "表示・画面",
			rows: []shortcutRow{
				// One row for the one action: both chords open the palette.
				{keys: "Ctrl / Cmd + K", label: "コマンドパレットを開く（Ctrl / Cmd + Shift + P でも開く）"},
				{keys: "Ctrl / Cmd + O", label: "リプレイ JSON を開く"},
				{keys: "Ctrl / Cmd + F / /", label: "検索ボックスにフォーカス"},
				{keys: "F1 / ?", label: "このヘルプを開く / 閉じる"},
				{keys: "F11", label: "フルスクリーン切替"},
				{keys: "Alt + ←", label: "ライブラリに戻る"},
				{keys: "Ctrl / Cmd + =", label: "ズームイン"},
				{keys: "Ctrl / Cmd + -", label: "ズームアウト"},
				{keys: "Ctrl / Cmd + 0", label: "ズームをリセット"},
				{keys: "ホイール", label: "カーソル位置を中心にズーム"},
				{keys: "ドラッグ", label: "マップをパン"},
				{keys: "右 / 中ドラッグ", label: "マップをパン（右ドラッグ / 中ドラッグ）"},
				{keys: "右クリック", label: "コンテキストメニュー"},
				{keys: "ダブルクリック", label: "表示をリセット"},
				{keys: "Esc", label: "描画ツール → 選択 → ドロワー → リプレイ → ライブラリの順に解除"},
			},
		},
	}
}

// helpState is the help dialog's state: whether it is open, the body's scroll
// position and whether the press that opened it must not immediately close it
// again (the ? toggle runs in the same frame the dialog is first built).
type helpState struct {
	open bool
	// skipToggle is set when the dialog opens, so the ? key press that opened it
	// is not also read as the close toggle in the same frame.
	skipToggle bool
	scroll     ui.ScrollState
}

// SetHelpOpen opens or closes the help dialog. It is exported so the desktop
// integration (or a startup flag) can open it without a click, as SetPickerOpen
// does; opening it lowers the other panels, since only one dialog shows at a
// time.
func (a *App) SetHelpOpen(open bool) {
	if open {
		a.settingsPane.open = false
		a.player.open = false
		a.picker.open = false
		a.pickerDismissed()
		if !a.help.open {
			a.help.skipToggle = true
		}
	}
	a.help.open = open
}

// toggleHelp flips the help dialog, for the ? shortcut and the buttons.
func (a *App) toggleHelp(c *ui.Context) {
	a.SetHelpOpen(!a.help.open)
	c.Invalidate()
}

// helpModal builds the ヘルプ dialog: the three groups, each a section of key
// rows, inside the shared scrollable dialog body.
func (a *App) helpModal(c *ui.Context) {
	if !a.help.open {
		return
	}
	appModal(c, &a.help.open, func() {
		w, h := c.Size()
		panelW, bodyH := dialogSize(w, h, helpMaxWidth)
		ui.Column(c).Width(panelW).Gap(8).Children(func() {
			a.dialogHeader(c, "help-close", "キーボードショートカット", "",
				func() { a.help.open = false })
			dialogBody(c, bodyH, &a.help.scroll, func() {
				for _, group := range helpGroups() {
					a.helpGroup(c, group)
				}
			})
		})
		// F1 and ? toggle the dialog closed, as the help text says. The press
		// that opened it is skipped once: it is read again by this same frame's build.
		if a.help.skipToggle {
			a.help.skipToggle = false
		} else if c.Shortcut(0, ui.KeyF1) || c.Shortcut(ui.Shift, ui.KeySlash) {
			a.help.open = false
			c.Invalidate()
		}
	})
}

// helpGroup builds one section of the cheat sheet: its heading and its key rows.
func (a *App) helpGroup(c *ui.Context, group shortcutGroup) {
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		ui.Text(c, group.title).FontSize(fontSizeSmall).Bold().TextColor(ui.Hex(colorTextMuted)).
			Padding(2, 0)
		for _, row := range group.rows {
			a.helpRow(c, row)
		}
	})
}

// helpRow is one keys-and-description line: the keys on a dark key cap, then
// what they do.
func (a *App) helpRow(c *ui.Context, row shortcutRow) {
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
		keys := ui.Text(c, row.keys).FontSize(fontSizeSmall).Bold().TextColor(ui.Hex(colorText)).
			Padding(2, spaceS).Radius(4).Background(ui.Hex(colorBGCard)).
			Border(1, decorativeBorder(0.18))
		// The key cap keeps a stable width so the descriptions line up, but a
		// long chord still takes the room it needs.
		keys.Width(float32(math.Max(96, math.Min(190, float64(len([]rune(row.keys)))*7.4+16))))
		ui.Text(c, row.label).FontSize(fontSizeSmall).TextColor(ui.Hex(colorText))
		ui.Spacer(c)
	})
}
