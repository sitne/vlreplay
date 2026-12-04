package nativeui

// The desktop shell's tests: the custom title bar (its title text, the app
// icon, the room it keeps for the OS caption buttons, the drag handle's double
// click), the native window title that follows the open replay, and the window
// options Run creates for the shell.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// newShellHarness builds the app with a real vlrr replay open and a tester,
// without drawing a frame, so a test can install the shell's hooks before the
// first one (newDialogHarness draws a frame in seekMidRound). It uses the
// portable corpus, so the shell tests run in CI without the sibling workspaces.
func newShellHarness(t *testing.T, width, height int) *dialogHarness {
	t.Helper()
	a, paths := portableCorpusApp(t)
	item := portableVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, width, height)
	return &dialogHarness{t: t, app: a, paths: paths, item: item, tt: tt}
}

// TestShellTitleBarShowsReplayTitleAndTheLibraryTitle checks the bar's title
// text is the open replay's, and that closing the replay resets it: the bar
// draws the title in the window's first 36 px, above the screen's own top bar,
// so a Find of the title returns the bar's copy first.
func TestShellTitleBarShowsReplayTitleAndTheLibraryTitle(t *testing.T) {
	h := newShellHarness(t, 1100, 780)
	title := h.app.rep.title
	h.tt.Frame()
	if !h.tt.HasText(title) {
		t.Fatalf("the title bar does not show the replay title %q; texts: %q", title, h.tt.Texts())
	}
	box, ok := h.tt.Find(title)
	if !ok {
		t.Fatalf("no text %q in the title bar; texts: %q", title, h.tt.Texts())
	}
	if centerY := box.Y + box.H/2; centerY > shellTitleBarHeight {
		t.Errorf("the replay title %q is at y=%v, below the %d px title bar", title, centerY, shellTitleBarHeight)
	}
	if h.app.shellTitle() != title {
		t.Errorf("shellTitle() = %q, want the replay title %q", h.app.shellTitle(), title)
	}
	if got, want := h.app.shell.nativeTitle, title+" — "+shellAppName; got != want {
		t.Errorf("native window title = %q, want %q", got, want)
	}

	// Escape returns to the library: the bar shows its title again and the
	// window title resets.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.rep != nil || h.app.screen != screenLibrary {
		t.Fatalf("Escape left screen %v with replay %+v, want the library", h.app.screen, h.app.rep)
	}
	if got := h.app.shellTitle(); got != shellLibraryTitle {
		t.Errorf("shellTitle() after closing = %q, want %q", got, shellLibraryTitle)
	}
	if got, want := h.app.shell.nativeTitle, shellAppName+" — "+shellLibraryTitle; got != want {
		t.Errorf("native window title after closing = %q, want %q", got, want)
	}
	box, ok = h.tt.Find(shellLibraryTitle)
	if !ok {
		t.Fatalf("the title bar does not show %q; texts: %q", shellLibraryTitle, h.tt.Texts())
	}
	if centerY := box.Y + box.H/2; centerY > shellTitleBarHeight {
		t.Errorf("the library title is at y=%v, below the %d px title bar", centerY, shellTitleBarHeight)
	}
}

// TestShellTitleBarGivesTheWindowItsTitle checks the native window title is
// pushed to the window (through the shell's setter hook) when a replay opens
// and when it closes, and only when it changes.
func TestShellTitleBarGivesTheWindowItsTitle(t *testing.T) {
	h := newShellHarness(t, 1100, 780)
	var titles []string
	h.app.shell.setTitle = func(title string) { titles = append(titles, title) }
	h.app.shell.nativeTitle = "" // force the first sync to report the title
	h.tt.Frame()
	if len(titles) != 1 {
		t.Fatalf("window title setters called %d times on the first frame: %v", len(titles), titles)
	}
	if want := h.app.rep.title + " — " + shellAppName; titles[0] != want {
		t.Errorf("window title = %q, want %q", titles[0], want)
	}
	// No change, no setter: a paused replay does not touch the OS again.
	h.tt.Frame()
	if len(titles) != 1 {
		t.Errorf("window title setter called again without a change: %v", titles)
	}
	// Closing the replay resets the title.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if len(titles) != 2 {
		t.Fatalf("window title setter calls after closing = %d, want 2: %v", len(titles), titles)
	}
	if want := shellAppName + " — " + shellLibraryTitle; titles[1] != want {
		t.Errorf("window title after closing = %q, want %q", titles[1], want)
	}
}

// TestShellTitleBarShowsTheAppIcon checks the bar carries the app's icon (the
// decoded resources/icon.png, or the drawn monogram when a bare `go test` has
// no resource beside it), named for assistive technology.
func TestShellTitleBarShowsTheAppIcon(t *testing.T) {
	h := newShellHarness(t, 1100, 780)
	h.tt.Frame()
	icon, ok := h.tt.AccessByRole(ui.RoleImage, shellAppName+" アイコン")
	if !ok {
		t.Fatalf("the title bar has no app icon; access: %+v", h.tt.AccessAll())
	}
	if icon.Bounds.W <= 0 || icon.Bounds.H <= 0 {
		t.Errorf("the app icon has no visible box: %+v", icon.Bounds)
	}
	if icon.Bounds.Y+icon.Bounds.H > shellTitleBarHeight {
		t.Errorf("the app icon is at %+v, outside the title bar", icon.Bounds)
	}
}

// TestShellTitleBarKeepsClearOfTheWindowControls checks the bar's content is
// laid out inside the room the OS caption buttons leave: c.TitleBar's insets
// (right on Windows and Linux, left for the macOS traffic lights) become the
// bar's padding, so no control of the app hides under the system's buttons.
func TestShellTitleBarKeepsClearOfTheWindowControls(t *testing.T) {
	const width, height = 1100, 780
	h := newShellHarness(t, width, height)
	// The room Windows reports: 138 DIPs of caption buttons on the right, a
	// 36 px title bar.
	h.tt.SetTitleBar(ui.TitleBar{Height: shellTitleBarHeight, Right: 138, Bottom: shellTitleBarHeight})
	h.tt.Frame()
	button, ok := h.tt.Find(paletteButtonName)
	if !ok {
		t.Fatalf("the title bar has no palette button; texts: %q", h.tt.Texts())
	}
	if right := button.X + button.W; right > width-138 {
		t.Errorf("the palette button ends at x=%v, under the OS caption buttons (they start at %v)", right, width-138)
	}
	brand, ok := h.tt.Find(shellAppName)
	if !ok {
		t.Fatalf("the title bar has no product name; texts: %q", h.tt.Texts())
	}
	if brand.Y+brand.H > shellTitleBarHeight {
		t.Errorf("the title bar content is at %+v, below the bar", brand)
	}

	// The macOS room: traffic lights on the left.
	h.tt.SetTitleBar(ui.TitleBar{Height: shellTitleBarHeight, Left: 78, Bottom: shellTitleBarHeight})
	h.tt.Frame()
	brand, ok = h.tt.Find(shellAppName)
	if !ok {
		t.Fatalf("the title bar has no product name after the left inset; texts: %q", h.tt.Texts())
	}
	if brand.X < 78 {
		t.Errorf("the title bar content starts at x=%v, under the traffic lights", brand.X)
	}
}

// TestShellTitleBarDragRegionDoubleClick checks the bar's empty area is the
// window's drag handle whose double click reaches the shell's hook (in the app
// the hook is nil and MyGo's own title-bar double click zooms/maximizes the
// window). A single press only moves the window: it must not count as a
// double click.
func TestShellTitleBarDragRegionDoubleClick(t *testing.T) {
	h := newShellHarness(t, 1100, 780)
	doubles := 0
	h.app.shell.doubleClicked = func() { doubles++ }
	h.tt.Frame()
	// A point in the bar that is not a button: over the title text's empty
	// stretch, which is part of the drag handle (text is not interactive).
	h.tt.ClickAt(700, shellTitleBarHeight/2)
	h.tt.Frame()
	if doubles != 0 {
		t.Fatalf("a single press on the title bar counted as a double click")
	}
	if h.app.screen != screenReplay {
		t.Fatalf("a press on the title bar changed the screen to %v", h.app.screen)
	}
	h.tt.ClickAt(700, shellTitleBarHeight/2)
	h.tt.Frame()
	if doubles != 1 {
		t.Fatalf("the title bar's double click reached the view %d times, want 1", doubles)
	}
	if h.app.screen != screenReplay || h.app.rep == nil {
		t.Errorf("the double click left the replay screen")
	}
}

// TestShellTitleBarHeight checks the bar is 36 px tall, and as tall as the
// desktop's own title bar when that one is taller (a macOS window with a tall
// toolbar reports a taller TitleBar).
func TestShellTitleBarHeight(t *testing.T) {
	if got := shellBarHeight(ui.TitleBar{}); got != shellTitleBarHeight {
		t.Errorf("shellBarHeight(no room) = %v, want %d", got, shellTitleBarHeight)
	}
	if got := shellBarHeight(ui.TitleBar{Height: 52}); got != 52 {
		t.Errorf("shellBarHeight(52) = %v, want 52", got)
	}
}

// TestMainWindowOptionsKeepTheOSWindowControls checks the window Run creates
// for the shell: a hidden title bar with the system's caption buttons kept
// (HideWindowButtons false), a framed window (not Frameless), the 36 px room
// the view draws into, and no native menu.
func TestMainWindowOptionsKeepTheOSWindowControls(t *testing.T) {
	a, _ := portableCorpusApp(t)
	opts := mainWindowOptions(a)
	if opts.TitleBarStyle != mygo.TitleBarHidden {
		t.Errorf("TitleBarStyle = %q, want %q", opts.TitleBarStyle, mygo.TitleBarHidden)
	}
	if opts.HideWindowButtons {
		t.Error("HideWindowButtons is set: the system's caption buttons would be gone")
	}
	if opts.Frameless {
		t.Error("Frameless is set: the shell keeps the OS window frame and its resizing edges")
	}
	if opts.TitleBarHeight != shellTitleBarHeight {
		t.Errorf("TitleBarHeight = %d, want %d", opts.TitleBarHeight, shellTitleBarHeight)
	}
	if opts.Title != shellAppName || opts.Width <= 0 || opts.Height <= 0 || opts.MinWidth <= 0 || opts.MinHeight <= 0 {
		t.Errorf("window size/title = %q %dx%d min %dx%d", opts.Title, opts.Width, opts.Height, opts.MinWidth, opts.MinHeight)
	}
	if opts.StateKey != shellStateKey {
		t.Errorf("StateKey = %q, want %q", opts.StateKey, shellStateKey)
	}
}

// TestShellTitleBarAcrossScreens checks the title bar is drawn on the library
// screen and follows the app's state, and that its palette button opens the
// palette there too.
func TestShellTitleBarAcrossScreens(t *testing.T) {
	a, _ := portableCorpusApp(t)
	tt := ui.NewTester(a.View, 1100, 780)
	if !tt.HasText(shellLibraryTitle) {
		t.Fatalf("the library screen has no title bar title; texts: %q", tt.Texts())
	}
	box, ok := tt.Find(shellLibraryTitle)
	if !ok {
		t.Fatalf("no text %q; texts: %q", shellLibraryTitle, tt.Texts())
	}
	if centerY := box.Y + box.H/2; centerY > shellTitleBarHeight {
		t.Errorf("the library title is at y=%v, below the title bar", centerY)
	}
	if err := tt.Click(paletteButtonName); err != nil {
		t.Fatalf("click the title bar palette button: %v", err)
	}
	tt.Frame()
	if !a.palette.open {
		t.Fatalf("the library title bar's palette button did not open the palette; texts: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.palette.open {
		t.Error("Escape did not close the library palette")
	}
}

// TestShellCapture writes the shell's frames to the directory named by
// V2T_SHELL_CAPTURE, for a human to look at: the title bar over the library
// and the replay, and the palette over each, with the OS caption-button room
// simulated on Windows. It skips without the variable, so the suite stays
// quiet.
func TestShellCapture(t *testing.T) {
	dir := os.Getenv("V2T_SHELL_CAPTURE")
	if dir == "" {
		t.Skip("set V2T_SHELL_CAPTURE to write shell captures")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create capture dir: %v", err)
	}
	room := ui.TitleBar{Height: shellTitleBarHeight, Right: 138, Bottom: shellTitleBarHeight}

	lib, _ := newLibraryApp(t)
	ltt := ui.NewTester(lib.View, 1100, 780)
	ltt.SetTitleBar(room)
	ltt.Frame()
	writePNG(t, filepath.Join(dir, "shell-library-titlebar.png"), ltt.Image())
	ltt.Key(ui.Cmd, ui.KeyK)
	ltt.Frame()
	writePNG(t, filepath.Join(dir, "shell-palette-library.png"), ltt.Image())

	h := newDialogHarness(t, 1100, 780)
	h.tt.SetTitleBar(room)
	h.tt.Frame()
	writePNG(t, filepath.Join(dir, "shell-replay-titlebar.png"), h.tt.Image())
	openPaletteTest(t, h.tt)
	h.tt.Type("設定")
	h.tt.Frame()
	writePNG(t, filepath.Join(dir, "shell-palette-replay.png"), h.tt.Image())
}

// TestShellTitleBarEventKeepsTheLayoutUsable is a light guard that the bar's
// extra 36 px still leaves the replay screen laid out at the 960x600 minimum:
// the map, the timeline dock and the top bar's actions are all on screen.
func TestShellTitleBarKeepsTheLayoutUsable(t *testing.T) {
	h := newPortableDialogHarness(t, 960, 600)
	for _, want := range []string{"再生", "次のラウンド", "ズーム・パン・回転をリセット", helpButtonName, "書き出し"} {
		r, ok := h.tt.Find(want)
		if !ok {
			t.Fatalf("960x600: %q is not laid out; texts: %q", want, h.tt.Texts())
		}
		if r.Y < 0 || r.X < 0 || r.X+r.W > 960 || r.Y+r.H > 600 {
			t.Errorf("960x600: %q is off screen at %+v", want, r)
		}
	}
	// The title bar did not eat the playback read-outs.
	if !h.tt.HasText("ラウンド ") {
		t.Errorf("960x600: the round read-out is missing; texts: %q", h.tt.Texts())
	}
	if h.app.rep == nil || h.app.rep.title == "" {
		t.Error("the open replay has no title")
	}
}
