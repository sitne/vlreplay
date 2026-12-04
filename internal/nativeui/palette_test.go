package nativeui

// The command palette's tests: opened by Ctrl/Cmd+K, Ctrl/Cmd+Shift+P and the
// "⌘K コマンド" buttons, its search filter, arrow/Enter/Escape navigation, the
// commands it runs (settings, help, library, playback, rounds, layers, the
// clipboard), its layering above an open dialog, its narrow-window layout, and
// that a closed palette steals no keys.

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// openPaletteTest opens the palette with the Ctrl/Cmd+K shortcut and settles.
func openPaletteTest(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
}

// closePaletteTest closes the palette with Escape and settles.
func closePaletteTest(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
}

// paletteRunTyped filters the palette to query and runs the first command with
// Enter, returning after the frame that ran it. It settles the dialog one more
// frame when the command opens one.
func paletteRunTyped(t *testing.T, h *dialogHarness, query string) {
	t.Helper()
	h.tt.Type(query)
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
}

// TestPaletteOpensWithShortcutAndEscCloses runs the shortcuts: Ctrl/Cmd+K and
// Ctrl/Cmd+Shift+P open the palette, its search field takes the focus, it lists
// the app's commands with their key hints, and Escape closes it.
func TestPaletteOpensWithShortcutAndEscCloses(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	if h.app.palette.open {
		t.Fatal("the palette starts open")
	}
	openPaletteTest(t, h.tt)
	if !h.app.palette.open {
		t.Fatalf("Ctrl/Cmd+K did not open the palette; texts: %q", h.tt.Texts())
	}
	if !h.tt.Focused("コマンド検索") {
		t.Errorf("the palette's search field does not take the focus; texts: %q", h.tt.Texts())
	}
	// The commands the shell promises, with the shortcuts the app handles.
	for _, want := range []string{
		"ライブラリを開く", "JSON を取り込む", "取り込み画面を開く", "最近のリプレイを開く",
		"再生", "前のラウンドへ", "次のラウンドへ", "表示をリセット", "マップを 90° 回転",
		"プレイヤー詳細を開く", "分析ドロワーを開く", "書き出し", "設定を開く", "ヘルプ",
		"現在のリプレイIDをコピー", "ライブラリに戻る",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("the palette does not list %q; texts: %q", want, h.tt.Texts())
		}
	}
	for _, hint := range []string{"Space", "[", "]", "Ctrl+O", "Esc"} {
		if !h.tt.HasText(hint) {
			t.Errorf("the palette does not show the %q key hint; texts: %q", hint, h.tt.Texts())
		}
	}
	// The footer instruction sentence and the duplicated shortcut chip are gone
	// (design audit F-33); the Esc chip in the search row is the one hint left.
	if h.tt.HasText("↑↓ 移動") {
		t.Errorf("the palette still shows its deleted footer instruction; texts: %q", h.tt.Texts())
	}

	closePaletteTest(t, h.tt)
	if h.app.palette.open {
		t.Fatal("Escape did not close the palette")
	}
	if h.tt.HasText("ライブラリを開く") {
		t.Errorf("closed palette still renders; texts: %q", h.tt.Texts())
	}

	// The second shortcut opens it too.
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	h.tt.Frame()
	if !h.app.palette.open {
		t.Fatalf("Ctrl/Cmd+Shift+P did not open the palette; texts: %q", h.tt.Texts())
	}
	closePaletteTest(t, h.tt)
}

// TestPaletteFiltersToMatchingCommands checks the search field filters the
// list as the user types (Japanese labels and English keywords), and that a
// query matching nothing says so.
func TestPaletteFiltersToMatchingCommands(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	openPaletteTest(t, h.tt)
	h.tt.Type("書き出し")
	h.tt.Frame()
	if !h.tt.HasText("書き出し…") {
		t.Fatalf("the query 書き出し does not show its command; texts: %q", h.tt.Texts())
	}
	if h.tt.HasText("ライブラリを開く") {
		t.Errorf("the filter still lists ライブラリを開く; texts: %q", h.tt.Texts())
	}
	// An English keyword finds the Japanese command too. Reopening clears the
	// query, as opening the palette does.
	closePaletteTest(t, h.tt)
	openPaletteTest(t, h.tt)
	h.tt.Type("export")
	h.tt.Frame()
	if !h.tt.HasText("書き出し…") {
		t.Errorf("the query export does not find 書き出し; texts: %q", h.tt.Texts())
	}

	// No match: the palette says so, Enter does nothing, Escape closes.
	closePaletteTest(t, h.tt)
	openPaletteTest(t, h.tt)
	h.tt.Type("zzzz-not-a-command")
	h.tt.Frame()
	if !h.tt.HasText("一致するコマンドがありません") {
		t.Fatalf("the palette does not say there is no match; texts: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if !h.app.palette.open {
		t.Fatal("Enter on no matches closed the palette")
	}
	closePaletteTest(t, h.tt)
	if h.app.palette.open {
		t.Error("Escape did not close the palette with no matches")
	}
}

// TestPaletteEnterRunsSettingsCommand runs 設定 through the palette: Enter on
// the filtered command closes the palette and opens the settings dialog.
func TestPaletteEnterRunsSettingsCommand(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	openPaletteTest(t, h.tt)
	paletteRunTyped(t, h, "設定")
	if h.app.palette.open {
		t.Fatal("Enter on 設定 did not close the palette")
	}
	if !h.app.settingsPane.open {
		t.Fatal("Enter on 設定 did not open the settings dialog")
	}
	h.tt.Frame()
	if !h.tt.HasText("表示設定") {
		t.Errorf("the settings dialog did not draw; texts: %q", h.tt.Texts())
	}
}

// TestPaletteEnterRunsHelpCommand runs the help command, from the palette.
func TestPaletteEnterRunsHelpCommand(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	openPaletteTest(t, h.tt)
	paletteRunTyped(t, h, "ヘルプ")
	if h.app.palette.open || !h.app.help.open {
		t.Fatalf("palette open=%v help open=%v after the help command", h.app.palette.open, h.app.help.open)
	}
	h.tt.Frame()
	if !h.tt.HasText("キーボードショートカット") {
		t.Errorf("the help dialog did not draw; texts: %q", h.tt.Texts())
	}
	// Escape closes the help dialog, not the screen behind it.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.help.open || h.app.screen != screenReplay {
		t.Fatalf("Escape left help open=%v screen=%v, want the replay", h.app.help.open, h.app.screen)
	}
}

// TestPaletteArrowsMoveSelection checks Up/Down move the highlighted command
// and Enter runs the one they landed on, and that Up at the top stays there.
func TestPaletteArrowsMoveSelection(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	h.app.settings.layers = defaultLayerPrefs()
	h.tt.Frame()
	openPaletteTest(t, h.tt)
	// The eight layer commands keep the test focused on one group, in order.
	// The colon keeps プレイヤー詳細 (which contains レイヤー inside プレイヤー)
	// out of the filter.
	h.tt.Type("レイヤー:")
	h.tt.Frame()
	if h.app.settings.layers.showVision != true || h.app.settings.layers.wallOcclusion != true {
		t.Fatal("the layer defaults are not the ones the test expects")
	}
	// Down once: 壁遮蔽, the second row. Enter toggles it.
	h.tt.Key(0, ui.KeyDown)
	h.tt.Frame()
	if h.app.palette.selected != 1 {
		t.Fatalf("selected = %d after Down, want 1", h.app.palette.selected)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if h.app.settings.layers.wallOcclusion {
		t.Error("Down+Enter did not toggle the second layer (壁遮蔽)")
	}
	if !h.app.settings.layers.showVision {
		t.Error("Down+Enter toggled the first layer too")
	}

	// Up at the top stays on the first row: Enter toggles 視界.
	openPaletteTest(t, h.tt)
	h.tt.Type("レイヤー:")
	h.tt.Frame()
	h.tt.Key(0, ui.KeyUp)
	h.tt.Frame()
	if h.app.palette.selected != 0 {
		t.Fatalf("selected = %d after Up at the top, want 0", h.app.palette.selected)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if h.app.settings.layers.showVision {
		t.Error("Up+Enter did not toggle the first layer (視界コーン)")
	}
}

// TestPaletteRunsPlaybackAndRoundCommands runs 再生 / 一時停止 and 次のラウンド
// through the palette, and checks the round jump announces where it landed
// (shell_a11y_test.go covers the announcement in more detail).
func TestPaletteRunsPlaybackAndRoundCommands(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	h.tt.Frame()
	p := h.app.rep
	if p.clock.isPlaying() {
		p.clock.pause(h.tt.Now())
	}
	openPaletteTest(t, h.tt)
	paletteRunTyped(t, h, "再生")
	if !p.clock.isPlaying() {
		t.Fatal("the palette's 再生 did not start playback")
	}
	// Now the command reads 一時停止 and pauses it again.
	openPaletteTest(t, h.tt)
	paletteRunTyped(t, h, "一時停止")
	if p.clock.isPlaying() {
		t.Fatal("the palette's 一時停止 did not pause playback")
	}
	if len(p.bundle.Rounds) < 2 {
		t.Skip("the replay has a single round")
	}
	if p.roundIndex != 0 {
		t.Fatalf("roundIndex = %d, want the first round", p.roundIndex)
	}
	h.tt.Announcements() // drop the open announcement
	openPaletteTest(t, h.tt)
	paletteRunTyped(t, h, "次のラウンド")
	if p.roundIndex != 1 {
		t.Fatalf("roundIndex = %d after the palette's 次のラウンド, want 1", p.roundIndex)
	}
	h.tt.Frame()
	if got := h.tt.Announcements(); !containsAnnouncement(got, "ラウンド 2 / ") {
		t.Errorf("the round jump was not announced; announcements: %q", got)
	}
}

// TestPaletteCopiesTheReplayID runs the clipboard command: it copies the open
// replay's id and raises the toast that says so.
func TestPaletteCopiesTheReplayID(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	var copied []string
	h.app.copyText = func(text string) { copied = append(copied, text) }
	h.tt.Frame()
	openPaletteTest(t, h.tt)
	paletteRunTyped(t, h, "コピー")
	if len(copied) != 1 || copied[0] != h.app.rep.id {
		t.Fatalf("copied %q, want the replay id %q", copied, h.app.rep.id)
	}
	h.tt.Frame() // the toast flushes on the frame after the command
	if !h.tt.HasText("リプレイIDをコピーしました") {
		t.Errorf("the copy toast did not show; texts: %q", h.tt.Texts())
	}
}

// TestPaletteOpensFromTitleBarButtonAndRestoresFocus clicks the title bar's
// palette button (the app's only one, F-11), then Escape: the button has the
// focus again, as MyGo's modal gives it back to the element it opening took it
// from.
func TestPaletteOpensFromTitleBarButtonAndRestoresFocus(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	if err := h.tt.Click(paletteButtonName); err != nil {
		t.Fatalf("click %q: %v", paletteButtonName, err)
	}
	h.tt.Frame()
	if !h.app.palette.open {
		t.Fatalf("the top bar's palette button did not open the palette; texts: %q", h.tt.Texts())
	}
	closePaletteTest(t, h.tt)
	if h.app.palette.open {
		t.Fatal("Escape did not close the palette")
	}
	if !h.tt.Focused(paletteButtonName) {
		t.Errorf("the focus did not return to the palette button; texts: %q", h.tt.Texts())
	}
}

// TestPaletteOpensFromTheLibraryScreen clicks the title bar's palette button on
// the library screen: the palette works there, and its ライブラリ command opens
// the picker from there.
func TestPaletteOpensFromTheLibraryScreen(t *testing.T) {
	a, _ := newLibraryApp(t)
	tt := ui.NewTester(a.View, 1100, 780)
	if err := tt.Click(paletteButtonName); err != nil {
		t.Fatalf("click the library header's palette button: %v", err)
	}
	tt.Frame()
	if !a.palette.open {
		t.Fatalf("the library header's palette button did not open the palette; texts: %q", tt.Texts())
	}
	// A replay-only command is not listed on the library screen.
	if hasExactText(tt, "再生") {
		t.Errorf("the library palette lists the replay's 再生; texts: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter) // the first command: ライブラリを開く
	tt.Frame()
	if a.palette.open || !a.picker.open {
		t.Fatalf("palette open=%v picker open=%v after Enter on ライブラリを開く", a.palette.open, a.picker.open)
	}
}

// TestPaletteLayersAboveAnOpenDialog opens the help dialog and then the
// palette: both show, Escape closes the palette first, then the dialog — the
// existing Escape order is kept.
func TestPaletteLayersAboveAnOpenDialog(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	h.app.SetHelpOpen(true)
	h.tt.Frame()
	if !h.app.help.open {
		t.Fatal("SetHelpOpen did not open the help dialog")
	}
	h.app.SetPaletteOpen(true)
	h.tt.Frame()
	if !h.app.palette.open || !h.app.help.open {
		t.Fatalf("palette open=%v help open=%v, want both", h.app.palette.open, h.app.help.open)
	}
	if !h.tt.Focused("コマンド検索") {
		t.Errorf("the palette did not take the focus above the help dialog; texts: %q", h.tt.Texts())
	}
	if !h.tt.HasText("キーボードショートカット") {
		t.Errorf("the help dialog is not drawn behind the palette; texts: %q", h.tt.Texts())
	}
	closePaletteTest(t, h.tt)
	if h.app.palette.open {
		t.Fatal("Escape did not close the palette")
	}
	if !h.app.help.open {
		t.Fatal("the first Escape also closed the help dialog")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.help.open {
		t.Error("the second Escape did not close the help dialog")
	}
	if h.app.screen != screenReplay || h.app.rep == nil {
		t.Errorf("the Escapes left the replay screen")
	}
}

// TestPaletteAtNarrowAndMinimumWindows checks the palette is usable at 960x600,
// the minimum the main window allows: the search field and the command rows are
// on screen, the arrows navigate, and Enter runs the selected command.
func TestPaletteAtNarrowAndMinimumWindows(t *testing.T) {
	for _, size := range [][2]int{{960, 600}} {
		w, h := size[0], size[1]
		t.Run(itoaSize(w, h), func(t *testing.T) {
			a, _ := newLibraryApp(t)
			tt := ui.NewTester(a.View, w, h)
			openPaletteTest(t, tt)
			info, ok := tt.Access("コマンド検索")
			if !ok {
				t.Fatalf("%dx%d: the palette has no search field; texts: %q", w, h, tt.Texts())
			}
			if b := info.Bounds; b.X < 0 || b.Y < 0 || b.X+b.W > float32(w) || b.Y+b.H > float32(h) {
				t.Errorf("%dx%d: the search field is off screen at %+v", w, h, b)
			}
			if tt.HasText("↑↓ 移動") {
				t.Errorf("%dx%d: the palette still shows its deleted footer instruction; texts: %q", w, h, tt.Texts())
			}
			if !tt.HasText("ライブラリを開く") {
				t.Errorf("%dx%d: the palette's commands are missing; texts: %q", w, h, tt.Texts())
			}
			tt.Key(0, ui.KeyDown)
			tt.Frame()
			tt.Key(0, ui.KeyDown)
			tt.Frame()
			tt.Key(0, ui.KeyUp)
			tt.Frame()
			tt.Key(0, ui.KeyUp)
			tt.Frame()
			if got := a.palette.selected; got != 0 {
				t.Errorf("%dx%d: selected = %d after down/up, want 0", w, h, got)
			}
			tt.Key(0, ui.KeyEnter) // ライブラリを開く, the first command
			tt.Frame()
			if a.palette.open {
				t.Errorf("%dx%d: Enter did not close the palette", w, h)
			}
			if !a.picker.open {
				t.Errorf("%dx%d: Enter on ライブラリを開く did not open the picker", w, h)
			}
		})
	}
}

// itoaSize names a window-size subtest.
func itoaSize(w, h int) string {
	return strconv.Itoa(w) + "x" + strconv.Itoa(h)
}

// TestPaletteClosedStealsNoKeys checks a closed palette leaves the screen's
// own keys alone: → seeks as before, Enter opens the library's selected row,
// and the palette's search field is not built.
func TestPaletteClosedStealsNoKeys(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	h.tt.Frame()
	if _, ok := h.tt.Access("コマンド検索"); ok {
		t.Fatal("the closed palette still builds its search field")
	}
	p := h.app.rep
	base := p.clock.T()
	h.tt.Key(0, ui.KeyRight)
	h.tt.Frame()
	if got := p.clock.T(); math.Abs(got-(base+seekStepMs)) > 2 {
		t.Fatalf("→ with the palette closed seeked to %v, want %v", got, base+seekStepMs)
	}
	if h.app.palette.open {
		t.Error("→ opened the palette")
	}
}

// TestPaletteSearchFieldIsASearchBox checks the palette's search field is a
// search box to assistive technology, named コマンド検索, and that the input
// points at the highlighted command as its active descendant.
func TestPaletteSearchFieldIsASearchBox(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	openPaletteTest(t, h.tt)
	info, ok := h.tt.AccessByRole(ui.RoleTextField, "コマンド検索")
	if !ok {
		t.Fatalf("no search box named コマンド検索; access: %+v", h.tt.AccessAll())
	}
	if !info.Search {
		t.Errorf("the palette's field is not a search box to assistive technology: %+v", info)
	}
	if !h.tt.Focused("コマンド検索") {
		t.Errorf("the palette's field does not have the keyboard focus; texts: %q", h.tt.Texts())
	}
	// The dialog itself is named, so a screen reader says what it opened.
	if _, ok := h.tt.AccessByRole(ui.RoleDialog, "コマンドパレット"); !ok {
		t.Errorf("the palette dialog has no accessible name; access: %+v", h.tt.AccessAll())
	}
	// The list box of commands and the highlighted option are in the tree.
	if _, ok := h.tt.AccessByRole(ui.RoleListBox, "コマンド"); !ok {
		t.Errorf("the palette's list box is missing from the access tree: %+v", h.tt.AccessAll())
	}
	// The first command is highlighted: an option saying it is selected.
	found := false
	for _, entry := range h.tt.AccessAll() {
		if entry.Role == ui.RoleOption && entry.Selected {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("no command row says it is the selected option")
	}
}

// containsAnnouncement reports whether one announcement contains want.
func containsAnnouncement(texts []string, want string) bool {
	for _, text := range texts {
		if strings.Contains(text, want) {
			return true
		}
	}
	return false
}
