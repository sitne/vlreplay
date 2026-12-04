package nativeui

// The desktop shell: the custom title bar of the native window, the app icon
// it shows, the native window title that follows the open replay, and the
// frame-time sync that keeps all three coherent (shell_a11y.go has the
// announcements those transitions make).
//
// The window is created with mygo.WindowOptions.TitleBarStyle =
// mygo.TitleBarHidden (run.go), which keeps the OS caption buttons but lets
// the native UI draw the bar under them. MyGo's docs/ui/windows.md describes
// the contract this file implements:
//
//	With TitleBarStyle: mygo.TitleBarHidden, the view draws the title bar
//	under the window controls, as a page does with the --mygo-titlebar-* CSS
//	variables: c.TitleBar() returns the room the controls take, zero in full
//	screen, and DragWindow makes elements drag the window, which
//	double-clicking them zooms or minimizes as a title bar would.
//
//	bar.Bottom is where the controls end, from the top edge: the bottom of
//	the traffic lights on macOS ... and bar.Height on Linux and Windows.
//
// So: the bar is as tall as the room the controls need (at least 36 px), its
// content is padded clear of them by bar.Left / bar.Right, the empty part of
// the row is the drag handle, and the double click is left to MyGo's own
// title-bar handling (mygo.Window.TitleBarDoubleClicked: zoom on macOS as
// AppleActionOnDoubleClick says, maximize/unmaximize on Windows), which the
// view must not take with ui.Element.WindowDoubleClicked. shellState's
// doubleClicked hook exists only so a test without a window can observe the
// double click.

import (
	"os"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/config"
)

const (
	// shellTitleBarHeight is the height of the title bar the view draws; it is
	// mygo.WindowOptions.TitleBarHeight on Windows and Linux, where the caption
	// buttons fill it, and the minimum on macOS, whose TitleBar may be taller.
	shellTitleBarHeight = 36
	// shellTitleBarPadX keeps the bar's content this far from the room the
	// caption buttons take (and from the window edges).
	shellTitleBarPadX = 12
	// shellIconSize is the app icon's edge in the bar.
	shellIconSize = 16
	// shellAppName is the product name the bar and the native window title
	// show; the window's own title is "<replay> — vlreplay" while one is open.
	shellAppName = "vlreplay"
	// shellStateKey is the MyGo state key the window's position, size and
	// maximized flag are saved under (docs/native-ui.md); it is product
	// prefixed so a legacy app's window state is never restored as ours.
	shellStateKey = "vlreplay-main"
	// shellLibraryTitle is the bar's title on the library screen. It is not
	// just ライブラリ: the library header's own button carries that word, and
	// the title bar comes first in the window, so an exact match for the
	// button's name would land on the bar's non-interactive title instead.
	shellLibraryTitle = "リプレイライブラリ"
	// shellBootTitle is the bar's title while the startup gate loads.
	shellBootTitle = "起動中…"
	// shellBootFailedTitle is the bar's title when the startup load failed.
	shellBootFailedTitle = "起動に失敗"
)

// shellState is the desktop shell's state: the icon decoded once, the last
// native title given to the window, the replay the previous frame saw open (so
// a transition announces once), and the hooks tests use in place of a window.
type shellState struct {
	// icon is the decoded app icon (resources/icon.png), nil when the build
	// has no resource next to it, as a bare `go test` in a package directory;
	// the bar then draws its monogram. iconOnce guards the read.
	icon     *ui.Bitmap
	iconOnce bool

	// openReplayID is the replay the last shell sync saw open: a change
	// announces the open (or the return to the library) once.
	openReplayID string

	// nativeTitle is the title last given to the window; setTitle gives it
	// (Window.SetTitle in the app, a recorder in tests), so a frame that does
	// not change the title does not call the OS again.
	nativeTitle string
	setTitle    func(string)

	// doubleClicked is the title bar's double-click hook. The app leaves it
	// nil, so a double click on the drag handle stays MyGo's own title-bar
	// double click; a test installs one to see the click without a window.
	doubleClicked func()

	// announce is the live-region queue the frame flushes (shell_a11y.go).
	announce announceState
}

// shellBarHeight is the title bar's height for the room the window controls
// take: at least shellTitleBarHeight, taller where the desktop's own title bar
// is (a macOS window with a tall toolbar).
func shellBarHeight(bar ui.TitleBar) float32 {
	h := float32(shellTitleBarHeight)
	if bar.Height > h {
		h = bar.Height
	}
	return h
}

// paletteButtonName is the accessible name of the title bar's palette entry.
// The button is icon-only (F-11): the single, always-present chrome entry shows
// a search glyph, and the shortcut sequence lives in its tooltip and in
// KeyShortcuts instead of on the face.
const paletteButtonName = "コマンドパレット"

// paletteButtonTooltip explains the button and every key that opens it.
func paletteButtonTooltip() string {
	return "コマンドパレットを開く（⌘K / Ctrl+K、Ctrl+Shift+P）"
}

// shellTitle is the text the title bar shows after the product name: the open
// replay's display title (the same custom > library > "map · ラウンド n/N"
// ladder the replay top bar shows, HUD-1), or the screen's name, or the startup
// gate's state.
func (a *App) shellTitle() string {
	switch {
	case a.boot.phase == bootLoading:
		return shellBootTitle
	case a.boot.phase == bootFailed:
		return shellBootFailedTitle
	case a.screen == screenReplay && a.rep != nil:
		if title := strings.TrimSpace(a.replayTitleText(a.rep)); title != "" {
			return title
		}
		return a.rep.id
	default:
		return shellLibraryTitle
	}
}

// versionLabel is the app version in the title bar's tooltip ("v0.3.4"), or ""
// when the build carries none. The version belongs in the about/tooltip rather
// than in the library's primary toolbar row, where it competed with the actions
// (F-54).
func (a *App) versionLabel() string {
	version := strings.TrimSpace(a.appVersion)
	if version == "" {
		return ""
	}
	return "v" + strings.TrimPrefix(version, "v")
}

// titleBarTooltip is the title bar text's tooltip: the full, untruncated
// window title, plus the app version when the build carries one.
func (a *App) titleBarTooltip() string {
	tooltip := a.nativeWindowTitle()
	if version := a.versionLabel(); version != "" {
		tooltip += " · " + version
	}
	return tooltip
}

// nativeWindowTitle is the title the OS window carries, for the taskbar, the
// window switcher and assistive technology: the replay's title while one is
// open, the app and screen otherwise.
func (a *App) nativeWindowTitle() string {
	if a.boot.phase != bootReady {
		return shellAppName + " — " + a.shellTitle()
	}
	if a.screen == screenReplay && a.rep != nil {
		return a.shellTitle() + " — " + shellAppName
	}
	return shellAppName + " — " + shellLibraryTitle
}

// setNativeWindowTitle gives the attached window its title, if it has one. A
// test replaces shell.setTitle with a recorder instead.
func (a *App) setNativeWindowTitle(title string) {
	if w := a.windowHandle(); w != nil {
		w.SetTitle(title)
	}
}

// syncWindowTitle gives the window its native title when it changed. It runs
// once per frame from applyShell, not from the view itself, because it is a
// side effect outside the frame's build.
func (a *App) syncWindowTitle() {
	title := a.nativeWindowTitle()
	if title == a.shell.nativeTitle {
		return
	}
	a.shell.nativeTitle = title
	if a.shell.setTitle != nil {
		a.shell.setTitle(title)
	}
}

// applyShell runs the shell's per-frame state sync, before the frame is built:
// the native window title follows the open replay, and a replay opened or
// closed since the last frame is announced to screen readers once. The queued
// announcements are read out by flushAnnouncements when the frame is built.
func (a *App) applyShell() {
	a.syncWindowTitle()
	id := a.currentReplayID()
	if id == a.shell.openReplayID {
		return
	}
	previous := a.shell.openReplayID
	a.shell.openReplayID = id
	switch {
	case id != "":
		a.announceReplayOpened()
	case previous != "":
		a.announce("ライブラリに戻りました")
	}
}

// shellIcon returns the decoded app icon, reading resources/icon.png once; nil
// when the build has no resource beside it, as under `go test` in the package
// directory, where the bar draws its monogram instead.
func (a *App) shellIcon() *ui.Bitmap {
	if a.shell.iconOnce {
		return a.shell.icon
	}
	a.shell.iconOnce = true
	path := config.ResourcePath("icon.png")
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if bm, err := ui.DecodeBitmap(raw); err == nil {
		a.shell.icon = bm
	}
	return a.shell.icon
}

// shellIconView builds the bar's app icon: the window's own icon bitmap when
// the build has one, else a drawn "v" mark on the accent, so the bar always
// carries the app's identity. Either is named for assistive technology.
func (a *App) shellIconView(c *ui.Context) {
	if bm := a.shellIcon(); bm != nil {
		ui.Image(c, bm).Size(shellIconSize, shellIconSize).Fit(ui.Contain).
			Radius(4).Role(ui.RoleImage).Label(shellAppName + " アイコン")
		return
	}
	ui.Box(c).Size(shellIconSize, shellIconSize).Radius(4).
		Background(ui.Hex(colorAccent)).Role(ui.RoleImage).
		Label(shellAppName + " アイコン").
		Draw(func(pt *ui.Painter, r ui.Rect) {
			// The monogram is the mark a packaged build's icon carries: a "v".
			var v ui.Path
			v.MoveTo(r.X+4.5, r.Y+5).LineTo(r.X+8, r.Y+11.5).LineTo(r.X+11.5, r.Y+5)
			pt.StrokePath(&v, 1.6, ui.Hex(colorBGDeep))
		})
}

// shellChrome builds the desktop chrome above the screen: the custom title bar
// and the hairline that parts it from the content. It is built for every screen
// and for the startup gate, so the window is never drawn under the caption
// buttons without the bar that gives them their room.
func (a *App) shellChrome(c *ui.Context) {
	a.shellTitleBar(c)
	ui.Box(c).FillWidth().Height(1).Background(ui.Hex(colorBorderDecorative).Alpha(0.10))
}

// shellTitleBar builds the title bar: the app icon, the product name, the open
// replay's title (or the screen's), and the command palette button, inside the
// room the OS caption buttons leave. The empty part of the row is the window's
// drag handle (ui.Element.DragWindow), and MyGo's own title-bar double click
// zooms or maximizes the window from it (see the file comment).
func (a *App) shellTitleBar(c *ui.Context) {
	t := a.theme
	bar := c.TitleBar()
	row := ui.Row(c).FillWidth().Height(shellBarHeight(bar)).
		Padding(0, bar.Right+shellTitleBarPadX, 0, bar.Left+shellTitleBarPadX).
		Gap(8).AlignItems(ui.Center).
		Background(ui.Hex(colorShellBar)).
		DragWindow().Role(ui.RoleBanner)
	row.Children(func() {
		a.shellIconView(c)
		ui.Text(c, shellAppName).FontSize(fontSizeSmall).Bold().TextColor(t.Accent)
		ui.Box(c).Width(1).Height(14).Background(ui.Hex(colorBorderDecorative).Alpha(0.22))
		ui.Text(c, a.shellTitle()).FontSize(fontSizeMeta).TextColor(t.TextMuted).
			SingleLine().Grow(1).Tooltip(a.titleBarTooltip())
		palette := ui.Button(c.Key("titlebar-palette"), "").
			Size(24, 20).
			Padding(0).
			TextColor(ui.Hex(colorTextMuted)).
			Label(paletteButtonName).
			KeyShortcuts(ui.Cmd, ui.KeyK).
			Tooltip(paletteButtonTooltip())
		palette.Children(func() {
			ui.Icon(c, uiIconPalette).Size(14, 14)
		})
		if palette.Clicked() {
			a.openPalette(c)
		}
	})
	// A test without a window sees the double click through the hook; the app
	// leaves it nil and MyGo's native handler does what the desktop's title bar
	// double click means. Single clicks are not taken: MyGo drags the window.
	if a.shell.doubleClicked != nil && row.WindowDoubleClicked() {
		a.shell.doubleClicked()
	}
}
