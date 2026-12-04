package nativeui

// TestNoStandingNarration is the design-audit PR-A regression test (surface
// audit §5, "delete the narration"): the strings the audit deleted must stay off
// the screens they were deleted from, while the controls that carry the same
// meaning keep their accessible names.
//
// The deleted items covered here:
//
//	F-01  the settings quick-toggle row, its ●/○ state and legend
//	F-02  the canvas map/round badge and the subtitle's map/round restatement
//	F-03  the standing 14-pair hotkey wall and the map tooltip's copy of it
//	F-08  the 1.0x zoom read-out on the paint rail
//	F-10  the rotation read-out beside ↻ 90°
//	F-11  the second Ctrl+K palette button in the screen headers
//	F-13  the fake K/D/A ULT 所持金 column header
//	F-21  the implementation-detail hints (native_state.json, IconScales, 100ms)
//	F-22  the seven screen-explaining paragraphs/subtitles
//	F-23  the duplicate picker count read-out
//	F-29  the export estimate's restated fps/resolution/codec
//	F-30  the raw ffmpeg path line
//	F-31  the export progress's frame/round/stage read-outs
//	F-33  the palette's footer instruction sentence and shortcut chip
//	F-34  the palette command names' parentheticals
//	F-40  the SPIKE word beside the tile badge
//	F-46  the boot panel's English tagline and self-referential failure hint
//	F-47  the drop overlay's import-sequencing explanation
//	F-49  the duplicate Ctrl+K help rows
//	F-52  the library's 開く button, per-row 開く › word and click hint

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// renderedTextContains reports whether a painted text contains s.
func renderedTextContains(tt *ui.Tester, s string) bool {
	for _, text := range tt.Texts() {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

// countAccessName counts the accessibility nodes of role r whose name is s.
func countAccessName(tt *ui.Tester, r ui.Role, s string) int {
	count := 0
	for _, info := range tt.AccessAll() {
		if info.Role == r && info.Name == s {
			count++
		}
	}
	return count
}

// TestNoStandingNarration walks the app's screens and asserts the deleted
// narration is gone.
func TestNoStandingNarration(t *testing.T) {
	h := newPortableDialogHarness(t, 1280, 900)
	tt := h.tt
	a := h.app
	tt.Frame()

	t.Run("replay", func(t *testing.T) {
		// F-03: the hotkey wall and the map tooltip's duplicate of it.
		for _, gone := range []string{
			"Shift+← → 5秒", "1-0 選手フォーカス", "選手検査", "V/M/D/A/E", "Ctrl+O JSON", "前後ラウンド",
		} {
			if renderedTextContains(tt, gone) {
				t.Errorf("the replay screen still paints the deleted hotkey narration %q; texts: %q", gone, tt.Texts())
			}
		}
		if info, ok := tt.Access("リプレイマップ"); !ok {
			t.Error("the map region lost its accessible name")
		} else if strings.Contains(info.Description, "前後ラウンド") || strings.Contains(info.Description, "Shift+←") {
			t.Errorf("the map tooltip still carries the deleted shortcut wall: %q", info.Description)
		}

		// F-08/F-10: the object already shows the zoom and the rotation.
		if renderedTextContains(tt, fmt.Sprintf("%.1fx", a.rep.zoom)) {
			t.Errorf("the paint rail still paints the zoom read-out")
		}
		if renderedTextContains(tt, fmt.Sprintf("回転 %d°", a.rep.rotation)) {
			t.Errorf("the top bar still paints the rotation read-out")
		}

		// F-13/F-40: the fake column header and the SPIKE word.
		if renderedTextContains(tt, "K/D/A") {
			t.Errorf("the HUD still paints the fake K/D/A column header")
		}
		if countText(tt, "SPIKE") != 0 {
			t.Errorf("the HUD still prints the SPIKE word beside the spike badge")
		}

		// F-02: no map/round badge text and no map/round subtitle.
		if renderedTextContains(tt, " · R") {
			t.Errorf("a map · round badge label is still on screen; texts: %q", tt.Texts())
		}
		if renderedTextContains(tt, fmt.Sprintf("%d ラウンド", len(a.rep.bundle.Rounds))) {
			t.Errorf("the subtitle still restates the round count")
		}

		// F-11: one palette entry, the title bar's. Its face is icon-only, so
		// the check is on the accessible name, not on painted text.
		if got := countAccessName(tt, ui.RoleButton, paletteButtonName); got != 1 {
			t.Errorf("the app exposes %d palette buttons, want the title bar's single one (%q)", got, paletteButtonName)
		}
	})

	t.Run("export dialog", func(t *testing.T) {
		a.exportAPI = &fakeExportBackend{caps: fakeCaps(true), dirPath: t.TempDir()}
		a.SetExportOpen(true)
		tt.Frame()
		if !a.export.open {
			t.Fatalf("the export dialog did not open")
		}
		for _, gone := range []string{
			"リプレイのマップ画面を H.264 の MP4 に書き出します",
			"ffmpeg: ",    // F-30: the raw executable path line
			"MP4 (H.264)", // F-29: the restated codec
			"30 fps ·",    // F-29: the restated frame rate
			"書き出し中…",      // F-31: the deleted progress heading (idle dialog)
		} {
			if renderedTextContains(tt, gone) {
				t.Errorf("the export dialog still paints %q; texts: %q", gone, tt.Texts())
			}
		}
		if !tt.HasText("音声なし") {
			t.Errorf("the export dialog lost the non-obvious 音声なし fact; texts: %q", tt.Texts())
		}
		if !renderedTextContains(tt, "約 ") || !renderedTextContains(tt, "フレーム") {
			t.Errorf("the export estimate lost its duration/frame count; texts: %q", tt.Texts())
		}
		a.SetExportOpen(false)
		tt.Frame()
	})

	t.Run("settings", func(t *testing.T) {
		a.SetSettingsOpen(true)
		tt.Frame()
		if !a.settingsPane.open {
			t.Fatalf("the settings dialog did not open")
		}
		for _, gone := range []string{
			"クイック切替", "● 視界", "● が表示中", "○ が非表示",
			"native_state.json", "IconScales", "100ms 間隔", "転移・欠落",
			"変更あり", "プリセット",
			"レイヤーの表示と地図アイコンの大きさを設定します",
			"タイムラインドックのクイック切替",
		} {
			if renderedTextContains(tt, gone) {
				t.Errorf("the settings dialog still paints %q; texts: %q", gone, tt.Texts())
			}
		}
		if !tt.HasText("表示レイヤー") || !tt.HasText("キルフィード表示") {
			t.Errorf("the settings sheet lost its native layer toggles; texts: %q", tt.Texts())
		}
		// F-01: the six WebView layers are not edited a second time here — the
		// timeline dock owns them, and each icon toggle's name appears once.
		for _, name := range []string{"視界コーン", "壁遮蔽", "トレーサー", "移動トレイル", "コールアウト表示"} {
			if got := countText(tt, name); got != 1 {
				t.Errorf("the layer %q appears %d times, want once (the dock's toggle); texts: %q",
					name, got, tt.Texts())
			}
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
	})

	t.Run("picker", func(t *testing.T) {
		a.SetPickerOpen(true, "library")
		tt.Frame()
		if !a.picker.open {
			t.Fatalf("the picker did not open")
		}
		if renderedTextContains(tt, "解析済みリプレイの再生と") {
			t.Errorf("the picker still paints its explanatory subtitle; texts: %q", tt.Texts())
		}
		if renderedTextContains(tt, fmt.Sprintf("%d / %d 件", len(a.pickerVisibleItems()), len(a.items))) {
			t.Errorf("the picker still paints the duplicate count read-out; texts: %q", tt.Texts())
		}
		// With a query the result count appears once, in the search row.
		a.picker.search = "a"
		tt.Frame()
		if want := fmt.Sprintf("%d 件", len(a.pickerVisibleItems())); !renderedTextContains(tt, want) {
			t.Errorf("the picker does not show the search result count %q; texts: %q", want, tt.Texts())
		}
		a.picker.search = ""
		a.SetPickerOpen(false, "library")
		tt.Frame()
	})

	t.Run("palette", func(t *testing.T) {
		a.SetPaletteOpen(true)
		tt.Frame()
		for _, gone := range []string{
			"↑↓ 移動", "（MP4）", "（レイヤー", "（キーボード", "（ズーム",
		} {
			if renderedTextContains(tt, gone) {
				t.Errorf("the palette still paints %q; texts: %q", gone, tt.Texts())
			}
		}
		for _, want := range []string{"設定を開く", "ヘルプを開く", "表示をリセット", "書き出し…"} {
			if !renderedTextContains(tt, want) {
				t.Errorf("the palette does not list the plain command %q; texts: %q", want, tt.Texts())
			}
		}
		a.SetPaletteOpen(false)
		tt.Frame()
	})

	t.Run("help", func(t *testing.T) {
		a.SetHelpOpen(true)
		tt.Frame()
		if renderedTextContains(tt, "マップ上でカーソルを合わせると") {
			t.Errorf("the help dialog still paints its subtitle; texts: %q", tt.Texts())
		}
		if got := countText(tt, "Ctrl / Cmd + K"); got != 1 {
			t.Errorf("the help dialog has %d Ctrl/Cmd+K rows, want one merged row", got)
		}
		if got := countText(tt, "Ctrl / Cmd + Shift + P"); got != 0 {
			t.Errorf("the help dialog still has a separate Ctrl/Cmd+Shift+P row")
		}
		a.SetHelpOpen(false)
		tt.Frame()
	})

	t.Run("player detail", func(t *testing.T) {
		a.openPlayerDetail(focusNone)
		tt.Frame()
		if renderedTextContains(tt, "再生位置の状態を表示します") {
			t.Errorf("the player dialog still paints its subtitle; texts: %q", tt.Texts())
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
	})

	t.Run("warnings", func(t *testing.T) {
		a.rep.bundle.Warnings = []string{"テスト警告"}
		a.warningsOpen = true
		tt.Frame()
		if renderedTextContains(tt, "読み込み時に見つかった問題です") {
			t.Errorf("the warnings dialog still paints its subtitle; texts: %q", tt.Texts())
		}
		if !tt.HasText("リプレイの警告") || !tt.HasText("テスト警告") {
			t.Errorf("the warnings dialog lost its title or list; texts: %q", tt.Texts())
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		a.rep.bundle.Warnings = nil
	})

	t.Run("library", func(t *testing.T) {
		a.pendingClose = true
		tt.Frame()
		for _, gone := range []string{"リプレイを選ぶと", "行をクリック", "開く ›"} {
			if renderedTextContains(tt, gone) {
				t.Errorf("the library still paints %q; texts: %q", gone, tt.Texts())
			}
		}
		if countText(tt, "開く") != 0 {
			t.Errorf("the library still paints the bottom 開く button; texts: %q", tt.Texts())
		}
		if !tt.HasText("再読込") {
			t.Errorf("the library lost its toolbar; texts: %q", tt.Texts())
		}
	})

	t.Run("drop", func(t *testing.T) {
		dropApp := newPickerHarness(t)
		over := true
		dtt := ui.NewTester(func(c *ui.Context) {
			dropApp.app.drop.over = over
			dropApp.app.dropHint(c)
		}, 1100, 780)
		dtt.Frame()
		if renderedTextContains(dtt, "順番に取り込みます") {
			t.Errorf("the drop overlay still explains the import sequence; texts: %q", dtt.Texts())
		}
		if !dtt.HasText(".json / .vrf") {
			t.Errorf("the drop overlay does not name the accepted formats; texts: %q", dtt.Texts())
		}
	})

	t.Run("boot", func(t *testing.T) {
		// Loading: no English tagline. The load is held so the loading panel is
		// what the first frame paints.
		bootApp := newPickerHarness(t)
		bootApp.app.runBackground = func(func()) {}
		bootApp.app.bootLoader = func() bootData { return bootData{items: bootApp.app.items} }
		bootApp.app.prepareBoot(bootRequest{})
		btt := ui.NewTester(bootApp.app.View, 1100, 780)
		btt.Frame()
		if !btt.HasText(bootLoadingTitle) {
			t.Fatalf("the boot loading panel did not build; texts: %q", btt.Texts())
		}
		if renderedTextContains(btt, "VALORANT 2D Tactical Replay") {
			t.Errorf("the boot panel still paints the English tagline; texts: %q", btt.Texts())
		}

		// Failure: the copy names an actionable cause, not the app's own state.
		failing := newPickerHarness(t)
		failing.app.bootLoader = func() bootData {
			return bootData{listErr: fmt.Errorf("store unreadable")}
		}
		failing.app.prepareBoot(bootRequest{})
		ftt := ui.NewTester(failing.app.View, 1100, 780)
		ftt.Frame()
		ftt.Frame()
		if ftt.HasText("アプリ本体が起動しているか確認してください") {
			t.Errorf("the boot failure panel still paints the self-referential hint; texts: %q", ftt.Texts())
		}
		if !ftt.HasText(bootFailedHint) {
			t.Errorf("the boot failure panel does not show the actionable hint %q; texts: %q",
				bootFailedHint, ftt.Texts())
		}
	})
}
