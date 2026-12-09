package nativeui

import (
	"log"
	"os"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/config"
)

// LaunchOptions are the desktop startup hooks: mostly for smoke tests and
// screenshot automation, mirroring the WebView frontend's URL parameters.
type LaunchOptions struct {
	// ReplayID opens this replay at startup (instead of restoring the last one).
	AppVersion string
	VRFPath    string
	ReplayID   string
	// SeekMs seeks the open replay's playhead to this global time.
	SeekMs int64
	// Drawer opens the coaching drawer.
	Drawer bool
	// PickerTab opens the integrated library with "library" or "import".
	PickerTab string
	// Export opens the video export dialog.
	Export bool
	// Help opens the shortcut help.
	Help bool
	// Settings opens the display settings.
	Settings bool
	// Detail opens the player detail dialog.
	Detail bool
	// Palette opens the command palette at startup (for screenshots and
	// automation).
	Palette bool
}

// Run launches the native desktop app: a MyGo window whose content is built by
// View, with no WebView or browser engine. It is the default target of the
// `vlreplay` binary; `--web` serves the embedded Go/WASM viewer in a browser
// instead (internal/web), not the old React frontend.
func Run(paths config.Paths, opts LaunchOptions) error {
	mygo.App.SetName("vlreplay")
	app := New(paths)
	app.appVersion = opts.AppVersion
	if app.svc != nil && strings.TrimSpace(opts.AppVersion) != "" {
		app.svc.SetVersion(opts.AppVersion)
	}
	defer app.shutdown()

	// Startup gate (BOOT-1/BOOT-5): the desktop window opens on a loading panel
	// while the metadata and library loads re-run off the UI thread, and the
	// -replay / RestoreLastReplay and -t flags are applied once it turns ready.
	// An App built by a test keeps New's synchronous loaded state.
	app.prepareBoot(bootRequest{
		replayID: opts.ReplayID,
		seekMs:   opts.SeekMs,
		restore:  opts.ReplayID == "",
	})
	if opts.Drawer {
		app.SetDrawerOpen(true)
	}
	if opts.Export {
		app.SetExportOpen(true)
	}
	if opts.Help {
		app.SetHelpOpen(true)
	}
	if opts.Settings {
		app.SetSettingsOpen(true)
	}
	if opts.Detail {
		app.SetPlayerDetailOpen(true)
	}
	if opts.PickerTab != "" {
		app.SetPickerOpen(true, opts.PickerTab)
	}
	if opts.Palette {
		app.SetPaletteOpen(true)
	}

	openMainWindow := func() {
		win := mygo.NewWindow(mainWindowOptions(app))
		// The caption buttons the OS draws over the dark content get the dark
		// glyphs: light glyphs on a light system appearance would be lost on
		// this always-dark app.
		win.SetWindowButtonsTheme(mygo.ThemeDark)
		// Plain go build (no MyGo resource step) still gets the app icon from the
		// resources next to the executable; the packaged build embeds it too.
		if iconPath := config.ResourcePath("icon.png"); iconPath != "" {
			if icon, err := os.ReadFile(iconPath); err == nil {
				if err := win.SetIcon(icon); err != nil {
					log.Printf("set window icon: %v", err)
				}
			}
		}
		app.SetWindow(win)
		app.toggleFullScreen = win.ToggleFullScreen
		app.isFullScreen = win.IsFullScreen
		app.requestClose = func() {
			app.forceClose = true
			win.Close()
		}
		win.OnClose(func(ev *mygo.CloseEvent) {
			if app.forceClose || !app.hasActiveWorkForClose() {
				return
			}
			ev.PreventDefault()
			app.closeConfirmOpen = true
			win.Invalidate()
		})
		// A native drop the view's window-wide target did not take still imports
		// through the same handler (drop.go).
		app.attachFileDrop(win)
		app.checkAppUpdate(false)
		if opts.VRFPath != "" {
			app.queueDroppedFiles([]string{opts.VRFPath})
		}
	}

	mygo.App.WhenReady(func() {
		// The app is a fixed dark theme; keep the native chrome (dialogs and
		// caption buttons) in the dark appearance too.
		mygo.Theme.SetSource(mygo.ThemeDark)
		if runtime.GOOS == "darwin" {
			mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
				{Role: mygo.RoleAppMenu},
				{Role: mygo.RoleEditMenu},
				{Role: mygo.RoleWindowMenu},
			}))
		}
		openMainWindow()
	})
	if runtime.GOOS == "darwin" {
		mygo.App.OnWindowAllClosed(func() {})
	}
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows {
			openMainWindow()
		}
	})

	return mygo.App.Run()
}

// mainWindowOptions is the main window's MyGo configuration. It is a function
// rather than a literal inside openMainWindow so a test can assert the window
// the desktop shell needs is the one Run creates (shell_test.go):
//
//   - TitleBarStyle: mygo.TitleBarHidden keeps the OS caption buttons (the
//     traffic lights on macOS, minimize/maximize/close on the right on
//     Windows) drawn over the content while the native UI draws its own 36 px
//     title bar under them (shell.go). c.TitleBar() tells the view the room
//     they take, so the bar's content stays clear of them.
//   - HideWindowButtons stays false: the system's controls keep working. The
//     view never fakes close/minimize/maximize, so there is nothing to hide.
//   - Frameless stays false: a framed window keeps the shadow, the rounded
//     corners and the resizing edges, including the top one on Windows.
//
// The window is created without a native menu: the app's commands live in the
// window itself, and an OS menu would be the default, ugly chrome. macOS keeps
// its application/edit/window roles (Run installs them when the app is ready).
func mainWindowOptions(app *App) mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:           shellAppName,
		Width:           1440,
		Height:          900,
		TitleBarStyle:   mygo.TitleBarHidden,
		TitleBarHeight:  shellTitleBarHeight,
		StateKey:        shellStateKey,
		MinWidth:        960,
		MinHeight:       600,
		BackgroundColor: "#08060f",
		Content:         ui.View(app.View),
	}
}

// shutdown releases background resources owned by the app (the export
// manager's ffmpeg sessions) when the window loop ends.
func (a *App) shutdown() {
	if a.exports != nil {
		a.exports.Shutdown()
	}
}
