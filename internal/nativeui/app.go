// Package nativeui is the native-UI front end of vlreplay: MyGo ui package views
// that browse the replay library and play a replay's map and players.
//
// It reads replays through internal/library (the same store the WebView app
// uses) and samples the per-frame state through internal/replay's
// FrameStateAt, which both vlrr and v2t replays feed. The map draws the agent
// icons with their hp bars, the round's deaths, the spike, the abilities,
// ground volumes and doors, the callout region names and site letters, and the
// WebView renderer's four occlusion layers — vision cones with the
// minimap-alpha wall mask and closed-door blockers (vision.go), movement trails
// and shot tracers (layers.go); native widgets around it show the team HUD, the
// round timeline and the tactical drawing tools, and the kill feed (hud.go,
// killfeed.go) with the killers' and victims' agent killfeed portraits, the
// weapon/ability/spike/fall icon of each kill and both names. The round
// timeline (timeline.go) is the WebView's TimelineBar ported: a row of round
// outcome tiles, the current round's scrub bar with its buy/live/planted/post
// phase bands and clickable kill and spike markers, and — a native extra kept
// for long-match orientation — a thin whole-replay overview row. The drawings
// (pen, arrow, ruler, eraser) live in world coordinates and are persisted per
// round through internal/session, in the same RoundDrawing shape the WebView
// app's drawingsByRound uses; the pan tool selects an existing stroke, arrow or
// ruler to move or delete it, as the WebView's pan tool does. The coaching drawer
// shows the replay's analytics, hypotheses/notes and slides from the same
// companions the WebView's CoachingDrawer reads (see drawer.go).
//
// The replay screen also exports MP4 video natively (export.go): the 書き出し
// dialog's settings drive an offscreen renderer that paints each frame with
// ui.Render and streams JPEG frames to the same internal/videoexport manager
// the WebView app's browser→Go export uses.
//
// The unified replay library picker (picker.go) is the WebView app's
// ReplayPickerModal.tsx in native form: a dialog with the searchable, sortable
// ライブラリ list (row click / ✎ rename / ⧉ copy ID / 🗑 delete) and the 取り込み tab's
// VLR.gg / VOD, .vrf, JSON and ingest-job paths. It is driven by the same
// internal/service.ReplayService the WebView bindings use, so both front ends
// list, import, rename and delete through one implementation.
//
// Three more dialogs complete the WebView parity: the player detail panel
// (playerdetail.go) with the frame's live player state, the custom display-name
// editor and the team switch row; the keyboard help (help.go), which lists the
// shortcuts this build really handles; and the display settings (settings.go)
// with every layer toggle — including the four the WebView renderer draws with
// the wall mask — and the icon scales.
// The app state those dialogs and the screen produce — the last replay, the
// drawer, the toolbar selection and the display preferences — is persisted in
// native_state.json under the data directory (appstate.go), which a startup
// RestoreLastReplay reads back.
//
// Feedback: asynchronous outcomes — an ingest job finishing or failing, an
// import's result, a rename/delete/copy, an export's finish/failure/cancel, a
// replay that cannot be opened, a persistence failure — raise typed toasts
// (toast.go) that View hands to MyGo once per frame and paints above every
// screen and dialog. Opening a replay from the library or the picker runs the
// heavy load off the UI thread behind a modal "リプレイを読み込み中…" overlay
// (openasync.go), so the window keeps rendering and a load can be cancelled
// without freezing it. The desktop window path also gates startup behind a boot
// panel (boot.go): Run re-runs the metadata + library load asynchronously and
// shows a loading panel, a failure message and 再試行 instead of an empty
// library, while New keeps its synchronous contract for tests and headless
// callers.
package nativeui

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/service"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/tactical"
	"github.com/sitne/vlreplay/internal/videoexport"
	_ "golang.org/x/image/webp"
)

// screen is the top-level view the app shows.
type screen int

const (
	screenLibrary screen = iota
	screenReplay
)

const (
	// seekStepMs is the seek step of the ← and → keys: two seconds, the step the
	// WebView's shortcuts use.
	seekStepMs = 2000.0
	// seekStepCoarseMs is the step of Shift+←/→ and of the −5s/+5s buttons.
	seekStepCoarseMs = 5000.0
)

// App is the native app's state: the library list, and the open replay.
//
// Its fields are plain Go values read by View, which MyGo may run twice per
// frame. View advances the playback clock from the frame's time (which gives
// the same answer for the same frame) and otherwise only reads the state;
// input-driven changes are deferred to the next frame's applyPending so a
// frame never builds half of one screen and half of another.
type App struct {
	paths            config.Paths
	sessions         *session.Store
	boards           *tactical.BoardStore
	stratPicker      stratPickerState
	stratRosterMeta  *assets.Metadata
	stratRosterCache map[string][]assets.AgentAsset
	assets           *assets.Store
	meta             *assets.Metadata
	theme            *ui.Theme

	// svc is the replay service the picker drives: listing, opening, renaming,
	// deleting, importing JSON/.vrf and the ingest jobs all come from it, so
	// the native UI shares the WebView app's behaviour and stores. api is the
	// same surface as function fields so tests can fake the operations that
	// need a v2t server, a vlrr install or a real .vrf file.
	svc *service.ReplayService
	api pickerAPI

	artCache
	webBridge  webBridge
	appVersion string
	update     updateState
	fileIO     fileIOState
	reloading  bool

	// exports is the video-export manager the replay screen's 書き出し dialog
	// drives. It is the same manager the picker's replay service was built
	// with (and the one that cleans up stale files in New), so the native
	// export and the WebView export share one exports directory and one live
	// ffmpeg session. exportAPI is the same surface as an interface, so the
	// dialog's tests can fake ffmpeg availability and the encoder.
	exports   *videoexport.Manager
	exportAPI exportBackend

	// saveDialog and openPath are mygo.Dialog.Save and mygo.Shell.OpenPath;
	// tests replace them because both need a running mygo application. They
	// are only called from the export worker or the deferred UI work.
	saveDialog func(mygo.SaveDialogOptions) (string, error)
	openPath   func(string) error

	// exitApp ends the process. It is os.Exit in production; the update
	// handoff uses it to quit after the installer is up, and a test replaces it
	// so the success/failure behaviour of that handoff is observable without
	// killing the test binary (updater_test.go).
	exitApp func(int)

	// exportMu is the app-level export lock: the export worker samples the
	// bundle's frame state (and the pose/movement caches behind it) under it,
	// and prepare takes it around the same call on the UI thread. Playback is
	// paused while an export runs (see replayView), so in practice the worker
	// is the only one that needs the lock; it is what keeps the pipeline
	// race-free even if another path samples a new frame mid-export.
	exportMu sync.Mutex
	export   exportState

	// paintGate serializes this app's MyGo rendering with the export worker's
	// offscreen rendering; paintGateHeld says View holds it between frames. See
	// enterFrame for why a whole frame, not just the view callback, is covered.
	paintGate     sync.Mutex
	paintGateHeld bool

	// copyText is mygo.Clipboard.WriteText, and openFileDialog is
	// mygo.Dialog.Open; tests replace both because the clipboard and the file
	// dialog need a running mygo application.
	copyText       func(string)
	openFileDialog func(mygo.OpenDialogOptions) ([]string, error)

	// Background work plumbing (see picker_state.go): runBackground starts work
	// off the UI thread (nil means "go fn()"), bgPending counts it so the frame
	// loop stays alive, bgMu guards win, interactive and the queued results, and
	// bg holds the closures applyBackground runs at the start of a frame.
	// interactive says a window is attached: a replay open from a UI path then
	// runs asynchronously behind the loading overlay (openasync.go), while a
	// startup or headless open with no window loads inline as before.
	runBackground func(func())
	bgPending     atomic.Int64
	bgMu          sync.Mutex
	win           *mygo.Window
	interactive   bool
	bg            []func()

	// opening is the replay open the loading overlay shows progress for
	// (openasync.go), and toasts is the notice queue View hands to MyGo once per
	// frame (toast.go).
	opening openingState
	toasts  toastState

	// boot is the desktop startup gate (boot.go): ready for a freshly built App,
	// loading/failed only while Run's asynchronous metadata + library load runs.
	// bootLoader is the load the goroutine runs, replaceable by tests.
	boot       bootState
	bootLoader func() bootData
	// pendingSeekMs is the -t startup seek waiting for the replay it belongs to
	// to finish loading (boot.go's applyBootSeek).
	pendingSeekMs int64

	// drop is the window-wide drag-and-drop import state (drop.go).
	drop dropState
	// jobsTray is the library header's ingest job tray state (picker_jobs.go).
	jobsTray jobsTrayState
	// annotPresets is the drawing toolbar's palette/preset popover state
	// (drawpresetview.go): the open flag, the two fields being typed, the
	// validation line and the colour-removal mode.
	annotPresets drawPresetState

	// shell is the desktop shell's state: the custom title bar, the app icon,
	// the native window title and the live announcements (shell.go,
	// shell_a11y.go). palette is the command palette's state (palette.go).
	shell   shellState
	palette paletteState

	screen screen

	items         []library.ReplaySummary
	list          ui.ListState
	selected      int
	errMsg        string
	pendingReload bool
	pendingOpen   string
	pendingClose  bool

	jobPollState

	// picker is the unified replay library dialog's state (open, tab, search,
	// sort, import forms, per-tab scroll), kept on App so it survives frames
	// and closing/reopening.
	picker pickerState
	// titleRenameFromTopBar marks a deferred rename the replay top bar's inline
	// editor asked for (HUD-2): it applies through the picker's own
	// pickerApplyOps, and this flag drops the picker dialog's inline notice and
	// error line afterwards while the dialog is closed.
	titleRenameFromTopBar bool

	rep *replaySession

	// drawer is the replay screen's coaching drawer: open state, the selected
	// tab, the text being typed, per-tab scrolling and the decoded slide
	// bitmaps. It lives here rather than in replaySession so the open flag
	// survives opening another replay and a startup flag can open it.
	drawer drawerState

	// share is the read-only board sharing room (share.go): nil until the
	// 共有 pill starts it, and then the loopback server and URL a spectator
	// follows.
	share shareState

	// settings is the persisted display state — the layer toggles, the icon
	// scales and the tactical toolbar's selection — which the 設定 dialog edits
	// and a restart restores; settingsPane, help and player are the three
	// transient dialogs' state (settings.go, help.go, playerdetail.go).
	settings displaySettings
	dialogSet

	// lastScreen, lastReplayID and stateErr are the app-state persistence's
	// (appstate.go): the screen and replay to restore at startup, and the last
	// load/save problem the settings dialog shows. lastPlayerSlot remembers the
	// player the HUD or the map focused last, which the プレイヤー button opens.
	lastScreen     screen
	lastReplayID   string
	lastPlayerSlot int
	stateErr       string

	// importJSON is the Ctrl/Cmd+O action. It is pickJSONFiles in the app; tests
	// replace it to observe the shortcut without a native file dialog.
	importJSON func(*ui.Context)
}

// New builds an app over the resolved paths and loads the replay library.
//
// It also builds the replay service the picker (and the library list's title
// overrides) go through: the same library/assets/session stores the replay
// screen already uses, plus the ingest manager that talks to the local v2t
// server and vlrr, and the video-export manager whose stale files are cleaned
// up here exactly once per process.
//
// The metadata and library loads stay synchronous, before the window exists, so
// a fresh App always has its items the moment New returns (the tests and the
// startup flags depend on it). The desktop Run path adds the boot gate on top
// (boot.go): it opens the window on a loading panel and re-runs the same two
// loads asynchronously with a failure panel and 再試行, while an App built by a
// test starts ready.
func New(paths config.Paths) *App {
	a := &App{
		paths:             paths,
		sessions:          session.NewStore(paths.DataDir),
		assets:            assets.NewStore(paths),
		theme:             newTheme(),
		icons:             map[string]*ui.Bitmap{},
		iconMisses:        map[string]bool{},
		abilityIcons:      map[string]*ui.Bitmap{},
		abilityIconMisses: map[string]bool{},
		feedArt:           newKillFeedArt(),
		wallMasks:         map[string]*wallMask{},
		wallMaskMisses:    map[string]bool{},
		selected:          -1,
		lastPlayerSlot:    focusNone,
		jobsSeen:          map[string]string{},
		jobFailuresSeen:   map[string]bool{},
		settings:          defaultDisplaySettings(),
		copyText:          mygo.Clipboard.WriteText,
		openFileDialog:    mygo.Dialog.Open,
		saveDialog:        mygo.Dialog.Save,
		openPath:          mygo.Shell.OpenPath,
		exitApp:           os.Exit,
	}
	// The app state (screen, last replay, drawer, toolbar selection, display
	// settings) is read before the library loads, so Reload and a later
	// RestoreLastReplay see the restored preferences.
	a.loadNativeState()
	a.importJSON = a.pickJSONFiles
	// The 取り込み tab's VOD analysis form starts at the pipeline's default
	// sampling rate; clearing the field means the same default (0 in the job
	// request).
	a.picker.vodAnalyzeFPS = defaultVODAnalyzeFPS
	// The shell's window title is Window.SetTitle on the attached window; a
	// test replaces it with a recorder (shell.go).
	a.shell.setTitle = a.setNativeWindowTitle

	exportsDir := filepath.Join(dataDirOf(paths), "exports")
	exports := videoexport.NewManager(exportsDir)
	exports.CleanupStale()
	a.exports = exports
	a.exportAPI = exports
	a.resetExportDefaults()
	a.svc = service.NewReplayService(
		paths,
		library.NewStore(paths),
		a.assets,
		a.sessions,
		ingest.NewManager(paths),
		exports,
		"native",
		"dev",
		nil,
		nil,
	)
	a.api = newPickerAPI(a.svc)
	a.bootLoader = a.loadBootData

	// The synchronous baseline: metadata and the library are loaded before the
	// first frame, so every test and startup flag sees a loaded App when New
	// returns. Run's prepareBoot re-runs the same load behind the boot panel.
	_ = a.applyBootData(a.loadBootData())
	a.boot.phase = bootReady
	a.resetDrawerForReplay()
	return a
}

// dataDirOf is the app's persistent data directory, falling back to a temp
// directory so a path-less configuration never writes into the process working
// directory (as internal/service does for the title store).
func dataDirOf(paths config.Paths) string {
	if dir := strings.TrimSpace(paths.DataDir); dir != "" {
		return dir
	}
	return filepath.Join(os.TempDir(), "vlreplay")
}

// Reload re-reads the replay library through the replay service, so the user's
// custom titles are applied to the list the picker and the library screen show.
// A success is deliberately not toasted — a reload follows nearly every ingest
// and a toast for each would be noise; a failure is, because the 再読込 may have
// been pressed where the library screen's own message line is not visible.
// reloadAsync refreshes the replay library off the UI thread so slow disks or
// NAS/SMB shares never freeze the window.
func (a *App) reloadAsync() {
	if a.reloading {
		return
	}
	a.reloading = true
	a.runAsync(func() {
		items, err := a.api.listReplays()
		a.deferToUI(func() {
			a.reloading = false
			a.applyReloadResult(items, err)
		})
	})
}

func (a *App) applyReloadResult(items []library.ReplaySummary, err error) {
	if err != nil {
		a.errMsg = "ライブラリの読み込みに失敗しました: " + err.Error()
		a.notifyError("ライブラリの読み込みに失敗しました", err.Error())
		return
	}
	a.items = items
	a.errMsg = ""
	if len(items) == 0 {
		a.selected = -1
	} else if a.selected < 0 || a.selected >= len(items) {
		a.selected = 0
	}
}

func (a *App) Reload() {
	items, err := a.api.listReplays()
	if err != nil {
		a.errMsg = "ライブラリの読み込みに失敗しました: " + err.Error()
		a.notifyError("ライブラリの読み込みに失敗しました", err.Error())
		return
	}
	a.items = items
	a.errMsg = ""
	if len(items) == 0 {
		a.selected = -1
		return
	}
	if a.selected < 0 || a.selected >= len(items) {
		a.selected = 0
	}
}

// Open loads replay id and switches to the replay screen, synchronously. It
// returns an error only when the payload cannot be read at all; a payload the
// replay loader cannot parse opens with an explanation instead (see replay.go).
//
// The UI paths open through openReplayAsync (openasync.go), which runs the same
// load in the background behind a loading overlay. Open stays for tests, the
// startup flags and programmatic callers, and it supersedes an open that may
// still be in flight so a deferred result cannot take the screen back.
func (a *App) Open(id string) error {
	a.cancelOpening()
	data, err := a.loadOpenedReplay(id, a.summaryCopy(id))
	if err != nil {
		return err
	}
	a.adoptOpenedReplay(data)
	return nil
}

// View builds the window's UI. It runs on the UI thread and may run twice per
// frame, so it must not have side effects beyond deferring actions.
func (a *App) View(c *ui.Context) {
	a.enterFrame()
	// The app paints its own text, so the OS text-size setting does not reach
	// it through the theme alone: install the effective scale (the stored
	// 文字サイズ preference, raised to the desktop's own text size when that is
	// larger) into the type scale before anything is built (I-07).
	a.applyTextScale(a.effectiveTextScale(c.Preferences()))
	c.SetTheme(a.theme)
	a.globalKeys(c)
	a.applyPending()
	// The shell's own sync runs after the pending screen changes: the native
	// window title follows the open replay, and a replay that opened or closed
	// is announced to screen readers once (shell.go, shell_a11y.go).
	a.applyShell()
	a.pumpJobs(c)
	a.pumpExport(c)
	// The notices this frame's background results raised go to MyGo before the
	// layer stack is built, so they show in this very frame (toast.go).
	a.flushToasts(c)
	a.flushAnnouncements(c)
	// One full-size box owns the screen; the title bar is its first row, and
	// the picker and the other dialogs are overlays built in the same pass, so
	// their absolute backdrop covers the window without the root layout paying
	// for its width. The window's content root (c.Root) is the window-wide drop
	// target (drop.go): it is the ancestor of the title bar, the screen and the
	// overlay layer the dialogs and popovers build into, so a drop anywhere in
	// the window, even over an open dialog, reaches it.
	root := ui.Box(c).Fill()
	a.pollDrop(c.Root(), c)
	root.Children(func() {
		// The desktop chrome: the custom title bar and its hairline. It is
		// built over the startup gate too, so the window is never drawn under
		// the OS caption buttons without the bar that gives them their room.
		a.shellChrome(c)
		ui.Box(c).Grow(1).Children(func() {
			if a.boot.phase != bootReady {
				// The startup gate replaces the screen and every dialog until
				// the metadata + library load lands (boot.go).
				a.bootView(c)
				return
			}
			if a.screen == screenReplay && a.rep != nil {
				a.replayView(c)
			} else {
				a.libraryView(c)
			}
			// The settings sheet is non-modal (F-15): it floats over the right
			// edge of the screen, the map behind it stays live, and a dialog
			// opened later layers over it as usual.
			a.settingsSheet(c)
			a.pickerModal(c)
			a.stratBoardModal(c)
			a.exportModal(c)
			// The help and player dialogs are built last among the full-window
			// dialogs, so they layer over the screen's own modals (only one of
			// the three is ever open).
			a.helpModal(c)
			a.playerDetailModal(c)
			a.warningsModal(c)
			// The command palette is built after every dialog, so it layers
			// above whichever is open: its modal is the topmost one, Escape
			// closes it before the dialog below, and closing it gives the
			// focus back where it was (palette.go).
			a.paletteModal(c)
			// The opening overlay covers every dialog: an open in flight is the
			// app's foreground work.
			a.openingOverlay(c)
		})
	})
	// The drop hint is an overlay, so it covers the screen and every dialog while
	// files hover; the toast host is built after it and stays on top.
	a.dropHint(c)
	// The toast host is built last of all, so it paints above the screen and
	// every dialog and overlay (SHELL-7).
	a.toastViewport(c)
}

// globalKeys handles the shortcuts that work on either screen: Ctrl/Cmd+K and
// Ctrl/Cmd+Shift+P open the command palette, ? toggles the keyboard help and
// Ctrl/Cmd+O imports a replay JSON (through the picker's own file-dialog import
// path, which opens the replay when the import succeeded).
//
// While a dialog shows, the shortcuts built outside it wait (MyGo's modals make
// the screen behind them inert), and the dialog owns Escape and its own keys:
// the help dialog closes on ? from its own content, and the palette owns its
// search field's keys (palette.go).
func (a *App) globalKeys(c *ui.Context) {
	// The palette needs the loaded app behind it; the startup gate owns the
	// window until then.
	if a.boot.phase == bootReady && !a.palette.open {
		if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyP) || c.Shortcut(ui.Cmd, ui.KeyK) {
			a.openPalette(c)
		}
	}
	// Escape closes the non-modal settings sheet first: it is not a modal, so
	// nothing else owns the key while it is open, and the screen's own Escape
	// (clear selection / close drawer / leave the replay) must wait until the
	// sheet is gone.
	if a.settingsPane.open && c.Shortcut(0, ui.KeyEscape) {
		a.settingsPane.open = false
		c.Invalidate()
		return
	}
	if c.Shortcut(ui.Shift, ui.KeySlash) || c.Shortcut(0, ui.KeySlash) {
		a.toggleHelp(c)
	}
	if c.Shortcut(ui.Cmd, ui.KeyO) && !c.ShortcutRepeated() {
		if a.importJSON != nil {
			a.importJSON(c)
		}
		c.Invalidate()
	}
}

// enterFrame takes the app's MyGo paint gate for this frame.
//
// MyGo runs a frame's build, layout and paint in one call (ui/runtime.go's
// runFrame: the view builds, then layoutTree and paint follow before present),
// and the Windows text backend keeps process-wide state that two concurrent
// layouts write (internal/text's layoutObjects in the mygo module), as does
// ui.Bitmap while it makes its size levels. The video-export worker renders
// frames with ui.Render on its own goroutine, so it must not overlap a UI
// frame: taking the gate when a frame begins and releasing it when the next
// begins covers exactly one frame's layout and paint, which is the only way to
// cover MyGo's paint pass from here. While an export runs, pumpExport asks for
// an animation frame every frame, so the gate keeps cycling and the worker
// renders between frames; a UI frame may wait up to one exported frame
// (~15 ms at 1080p) for the worker, which is the price of the two engines
// sharing one process's text and bitmap state.
func (a *App) enterFrame() {
	if a.paintGateHeld {
		a.paintGate.Unlock()
	}
	a.paintGate.Lock()
	a.paintGateHeld = true
}

// beginExportPaint locks the paint gate for the export worker's offscreen
// render, so it never overlaps a UI frame's layout/paint (see enterFrame). It is
// not reentrant: the worker always renders on its own goroutine.
func (a *App) beginExportPaint() { a.paintGate.Lock() }

// withExportPaint runs paint between the export paint gate's begin and end. The
// gate is released even when paint panics: enterFrame locks the same gate on
// the UI thread, so a renderer panic that skipped endExportPaint would block
// every later frame forever instead of failing the export.
func (a *App) withExportPaint(paint func()) {
	a.beginExportPaint()
	defer a.endExportPaint()
	paint()
}

// endExportPaint releases the paint gate after one offscreen render.
func (a *App) endExportPaint() { a.paintGate.Unlock() }

// applyPending runs the state changes input callbacks asked for, at the start
// of a frame so the frame that handled the input never builds half of one
// screen and half of another. Background work's results run first — a finished
// import may set pendingReload and pendingOpen for this very frame — and the
// drawing layer's session save runs before the replay that owns it can be
// closed.
func (a *App) applyPending() {
	a.applyBackground()
	a.pickerApplyOps()
	// A rename the replay top bar's inline editor asked for applied through
	// pickerApplyOps too; the picker's inline success line and error belong to
	// its dialog, so they are dropped while that dialog is closed.
	if a.titleRenameFromTopBar {
		a.titleRenameFromTopBar = false
		if !a.picker.open {
			a.picker.notice, a.picker.err = "", ""
		}
	}
	a.applyExportStart()
	// A drop collected by the previous frame's build starts its sequential
	// import now (drop.go); it waits for the boot gate to finish first.
	a.applyDrop()
	if a.rep != nil && a.rep.pendingSave {
		a.rep.pendingSave = false
		if a.rep.stratBoard != nil {
			a.saveStratBoard(a.rep)
		} else {
			a.saveSession(a.rep)
		}
	}
	if a.pendingReload {
		a.pendingReload = false
		if a.isInteractive() {
			a.reloadAsync()
		} else {
			a.Reload()
		}
	}
	if a.pendingClose {
		a.pendingClose = false
		if a.rep != nil {
			a.lastReplayID = a.rep.id
		}
		a.rep = nil
		a.screen = screenLibrary
		a.player.open = false
		// The palette popover belongs to the replay screen's toolbar; it must
		// not reopen over the library.
		a.annotPresets.reset()
		a.recordReplayClosed()
		a.Reload()
	}
	if a.pendingOpen != "" {
		id := a.pendingOpen
		a.pendingOpen = ""
		// Opening a replay leaves the library screen; its header's job tray
		// popover must not reopen when the user comes back.
		a.jobsTray.open = false
		a.annotPresets.reset()
		// The UI paths' open: the heavy load runs in the background behind the
		// loading overlay when a window is attached, and inline before one
		// exists (openasync.go). A failure reports itself and returns to the
		// library screen there.
		a.openReplayAsync(id)
	}
	// The -t startup seek waits for the replay the boot gate opened (boot.go).
	a.applyBootSeek()
	if a.rep != nil && a.rep.pendingFocus != focusKeep {
		a.rep.focusedSlot = a.rep.pendingFocus
		if a.rep.focusedSlot >= 0 {
			// The プレイヤー button in the top bar opens the last player focused
			// this way, before it falls back to the first alive one.
			a.lastPlayerSlot = a.rep.focusedSlot
		}
		a.rep.pendingFocus = focusKeep
	}
	if a.rep != nil && a.rep.pendingDetail {
		a.rep.pendingDetail = false
		a.openPlayerDetail(a.rep.pendingDetailSlot)
	}
}

// focusKeep is the pendingFocus value that asks for no focus change; focusNone
// clears the focus.
const (
	focusKeep = -2
	focusNone = -1
)

// replaySession is one open replay: its bundle, map art, playback clock and
// the frame prepared from the clock for the current view pass.
//
// Its drawingState (embedded, so p.tool and p.annotations read directly) holds
// the tactical drawing layer: the selected tool and colour, the showing round's
// marks (strokes, arrows and ruler measurements) in world coordinates, and the
// in-memory undo history.
type replaySession struct {
	drawingState

	id      string
	title   string
	mapName string
	source  library.ReplaySource

	// message is set when the replay loader cannot parse the payload; the
	// replay then opens with an explanation instead of a map.
	message       string
	messageDetail string

	bundle   *replay.Bundle
	mapAsset *assets.MapAsset
	// wallMask is the minimap-alpha mask the vision cones are occluded by, the
	// App's cached mask for this map (immutable, shared); nil when the map has
	// no alpha cutout or 壁遮蔽 is off, when the cones reach their full range.
	wallMask   *wallMask
	rotation   int
	bitmap     *ui.Bitmap
	durationMs float64
	clock      playbackClock
	// speedText is the playback speed selector's label ("1x", "2x", ...); the
	// clock's numeric rate is derived from it when the selection changes.
	speedText string

	// canonicalRotation is the map orientation that puts the defenders at the
	// top (mapview.go's canonicalRotation); userRotation is the extra quarter
	// turns the R key adds and 表示リセット clears. rotation is their sum, the
	// value every world transform and the map image itself use.
	canonicalRotation int
	userRotation      int

	// names is the merged name overrides the frame visual applies: the bundle's
	// DefaultCustomNames under the session's own CustomNames, which win. It is
	// rebuilt when the session loads and when a custom name is edited
	// (refreshNames); nil falls back to the bundle's map alone.
	names map[string]string

	// display is the layer visibility and ability scale the map renderer
	// honours (settings.go); applyDisplayPrefs fills it from the app's display
	// settings each replay frame.
	display renderDisplay

	// extras holds the replay's optional coaching companions (analytics,
	// timing and slides), loaded with the replay for the coaching drawer;
	// extrasErr is a companion load that failed outright. slidesRound and
	// slidesForRound cache the showing round's slides, so the drawer does not
	// filter the whole manifest every frame.
	extras         *replay.Extras
	extrasErr      string
	slidesRound    int
	slidesForRound []replay.SlideEntry

	// focusedSlot is the player the HUD highlights and the map rings, or
	// focusNone; pendingFocus is the change input asked for, applied at the
	// start of the next view pass. pendingDetail asks the next frame to open
	// the player detail dialog on pendingDetailSlot (a map double click).
	focusedSlot  int
	pendingFocus int

	// inspectSlot is the player the keyboard inspection (F / Shift+F) last
	// reached, and inspectActive says that inspection armed it: F cycles the
	// alive players in slot order from inspectSlot. Unlike the pointer's hover
	// it survives the pointer leaving the map, so the inspected player's
	// tooltip stays up until another target is named. Both fields are zero
	// values for a session no key has inspected yet (slot 0 is a real slot, so
	// the flag, not focusNone, is what says "nothing inspected").
	inspectSlot   int
	inspectActive bool

	// titleEditing and titleDraft are the replay top bar's inline title editor
	// (HUD-2): whether it is open and the draft it shows. A commit or a cancel
	// closes it; the draft is emptied either way, so reopening it starts from
	// the custom title in force.
	titleEditing bool
	titleDraft   string

	pendingDetail     bool
	pendingDetailSlot int

	// Viewport: the map's zoom/pan, the pointer over it, and the drag state.
	zoom, panX, panY float64
	zoomTarget       float64
	zoomAnchorX      float32
	zoomAnchorY      float32
	zoomAnimating    bool
	zoomLastTick     time.Time
	hoverSlot        int
	hoverX, hoverY   float32
	// hover is the entity the tooltip names, resolved closest-first from the
	// abilities, doors and players under the pointer (hover.go); hoverSlot stays
	// the player under the pointer, which the native hover ring marks.
	hover                mapHoverTarget
	hoverAbilityID       string
	hoverDoorID          string
	dragging             bool
	dragMoved            float32
	dragLastX, dragLastY float32

	// mapBounds is the map canvas' box, recorded by its Draw callback.
	mapBounds ui.Rect

	// Standalone tactical strat board state (nil for regular replays).
	stratBoard            *tactical.StratBoard
	stratStepIdx          int
	selectedTokenID       string
	draggingTokenID       string
	tokenDragMoved        bool
	stratTeam             string
	stratRoleFilter       string
	stratSelectedAgent    string
	stratArmed            *stratPlacement
	stratPlacing          bool
	stratPlaceStart       [2]float64
	stratPlaceEnd         [2]float64
	stratPaletteCollapsed bool
	stratPaletteScroll    ui.ScrollState
	stratStepEditing      bool
	stratStepDraft        string
	stratLastPNGPath      string

	// The round scrub bar's state (timeline.go): roundBarBounds, tileRowBounds
	// and dockBounds are where the rows were painted last frame,
	// scrubHoverFrac is the pointer's position on the scrub bar (negative when
	// it is away), scrubTip is the hover or scrub preview pill's text, and
	// scrubActive, scrubMarker and scrubWasPlaying track a drag in progress:
	// whether the press paused playback, whether it landed on a marker (a seek
	// of its own) and whether playback should resume when the press ends.
	roundBarBounds  ui.Rect
	tileRowBounds   ui.Rect
	dockBounds      ui.Rect
	scrubHoverFrac  float64
	scrubTip        string
	scrubActive     bool
	scrubMarker     bool
	scrubWasPlaying bool

	// Prepared per view pass from the clock by prepare.
	tMs         float64
	roundIndex  int
	roundNumber int
	roundCount  int
	phase       replay.PhaseInfo
	defScore    int
	atkScore    int
	poses       []replay.Pose
	playerAt    [10]*replay.Player

	// frame and visual are the engine's frame state and its drawable form,
	// cached for the millisecond they were computed for.
	frame    *replay.FrameState
	frameMs  int64
	frameSet bool
	visual   *frameVisual

	// icons is the app's decoded agent-icon cache (nil for a hand-built
	// session), which drawPlayerIcons reads by UUID; iconScale multiplies the
	// on-map icon radius (0 means 1). The interactive screen fills it from the 設定
	// dialog's プレイヤーアイコン scale each frame (applyDisplayPrefs); the
	// video-export snapshot gives its worker a session of its own with the same
	// fields, but with export-owned bitmaps and a larger scale so 1080p frames
	// stay readable.
	icons     map[string]*ui.Bitmap
	iconScale float64

	// abilityIcons is the decoded ability badge art the map painters read by
	// art key (abilityart.go). The interactive screen shares the App's cache;
	// the export snapshot builds its own map on the UI thread, so the worker
	// never paints a bitmap of the interactive cache.
	abilityIcons map[string]*ui.Bitmap

	// sampleMu is the app's export lock (App.exportMu): prepare samples the
	// bundle's frame state — and behind it the lazy pose/movement caches — under
	// it, and the export worker takes the same lock, so the two never sample at
	// once. nil for a session built by a test, where no export can run.
	sampleMu *sync.Mutex
}

// buildPlayers indexes the bundle's players by slot.
func (p *replaySession) buildPlayers() {
	if p.bundle == nil {
		return
	}
	for i := range p.bundle.Players {
		player := &p.bundle.Players[i]
		if player.Slot >= 0 && player.Slot < len(p.playerAt) {
			p.playerAt[player.Slot] = player
		}
	}
}

// refreshNames rebuilds the name overrides the frame visual applies: the
// bundle's DefaultCustomNames (v2t rosters name their players that way) under
// the open session's CustomNames, which the player detail's display-name editor
// writes. A blank custom name is skipped, so the agent name shows instead.
func (p *replaySession) refreshNames() {
	if p.bundle == nil || (len(p.bundle.DefaultCustomNames) == 0 && len(p.sess.CustomNames) == 0) {
		p.names = nil
		return
	}
	merged := make(map[string]string, len(p.bundle.DefaultCustomNames)+len(p.sess.CustomNames))
	for subject, name := range p.bundle.DefaultCustomNames {
		merged[subject] = name
	}
	for subject, name := range p.sess.CustomNames {
		if strings.TrimSpace(name) == "" {
			continue
		}
		merged[subject] = name
	}
	p.names = merged
}

// frameNames is the name map the prepared frame visual is built with: the merged
// overrides when there are any, else the bundle's own default names (which is
// what a hand-built session gets).
func (p *replaySession) frameNames() map[string]string {
	if p.names != nil {
		return p.names
	}
	if p.bundle != nil {
		return p.bundle.DefaultCustomNames
	}
	return nil
}

// invalidateFrame drops the prepared frame visual, so the next view pass rebuilds
// it even when the playhead stands still: a rename changes labels the HUD, the
// map tooltip and the kill feed read from the visual.
func (p *replaySession) invalidateFrame() { p.frameSet = false }

// rotateMap turns the map a quarter turn clockwise (or counter-clockwise for a
// negative delta) on top of its canonical orientation, as the R key does.
func (p *replaySession) rotateMap(delta int) {
	p.userRotation = ((p.userRotation+delta*90)%360 + 360) % 360
	p.rotation = (p.canonicalRotation + p.userRotation) % 360
	if p.rotation < 0 {
		p.rotation += 360
	}
}

// deathClock formats a death's global timestamp on the showing round's own clock.
func (p *replaySession) deathClock(ms int64) string {
	if p.bundle != nil && p.roundIndex >= 0 && p.roundIndex < len(p.bundle.Rounds) {
		return formatDrawerClock(ms - p.bundle.Rounds[p.roundIndex].ResetMs)
	}
	return formatDrawerClock(ms)
}

// prepare computes the round, score, phase, poses and the frame's visual data
// shown at tMs. The visual data is cached for the millisecond it was computed
// for, so a paused replay repainted by MyGo's second view pass, or by a
// repaint that does not move the clock, costs no frame-state work.
func (p *replaySession) prepare(tMs float64) {
	p.tMs = tMs
	if p.bundle == nil || len(p.bundle.Rounds) == 0 {
		p.frame = nil
		p.visual = nil
		p.frameSet = false
		return
	}
	ri := replay.FindRoundIndexAtTime(p.bundle.Rounds, tMs)
	p.roundIndex = ri
	// The drawings are per round, like the WebView's drawingsByRound: crossing
	// a round boundary swaps in that round's strokes and clears the undo
	// history.
	if p.drawRound != ri {
		p.adoptRound(ri)
	}
	round := &p.bundle.Rounds[ri]
	p.roundNumber = round.RoundNumber + 1
	p.roundCount = len(p.bundle.Rounds)
	p.phase = round.PhaseAt(tMs)
	p.defScore, p.atkScore = p.bundle.ScoreAt(ri, tMs)

	frameMs := int64(tMs)
	if p.frameSet && p.frameMs == frameMs && p.frame != nil {
		return
	}
	// The pose source is sampled under the same lock as the frame state: the
	// export worker samples both, and a bundle's lazy movement/pose caches are
	// not safe to read from two goroutines at once.
	var samplePose func(float64) []replay.Pose
	if !p.display.hideTrails {
		samplePose = func(t float64) []replay.Pose { return p.bundle.PoseAt(ri, t) }
	}
	if p.sampleMu != nil {
		p.sampleMu.Lock()
	}
	p.frame = p.bundle.FrameStateAt(frameMs)
	layers := buildFrameLayers(p.frame, p.mapAsset, p.display, p.wallMask,
		round.ResetMs, samplePose)
	if p.sampleMu != nil {
		p.sampleMu.Unlock()
	}
	p.frameMs = frameMs
	p.frameSet = true
	p.visual = buildFrameVisual(p.frame, p.frameNames())
	p.visual.cones = layers.cones
	p.visual.trails = layers.trails
	p.poses = posesOfFrame(p.frame)
}

// posesOfFrame is the frame's per-slot poses in the bundle's own Pose shape,
// which the older view code and the tests read. FrameStateAt already samples
// them, so this does not pose the bundle a second time.
func posesOfFrame(frame *replay.FrameState) []replay.Pose {
	poses := make([]replay.Pose, 10)
	if frame == nil {
		return poses
	}
	for i := range frame.Players {
		ps := &frame.Players[i]
		if ps.Player.Slot >= 0 && ps.Player.Slot < len(poses) {
			poses[ps.Player.Slot] = ps.Pose
		}
	}
	return poses
}

// summary finds the library entry for id, if the list has it.
func (a *App) summary(id string) *library.ReplaySummary {
	for i := range a.items {
		if a.items[i].ID == id {
			return &a.items[i]
		}
	}
	return nil
}

// bundleDir is the directory holding a replay's movement binaries: the vlrr
// bundle directory, or the folder of an imported vlrr JSON.
func (a *App) bundleDir(id string, source library.ReplaySource, summary *library.ReplaySummary) string {
	switch source {
	case library.SourceVLRR:
		if a.paths.DataDir != "" {
			cand := filepath.Join(a.paths.DataDir, "replays", id, "bundle")
			if info, err := os.Stat(cand); err == nil && info.IsDir() {
				return cand
			}
		}
		if a.paths.VLRRReplaysDir != "" {
			cand := filepath.Join(a.paths.VLRRReplaysDir, id, "bundle")
			if info, err := os.Stat(cand); err == nil && info.IsDir() {
				return cand
			}
		}
		if summary != nil && summary.Path != "" {
			return filepath.Dir(summary.Path)
		}
	case library.SourceImported:
		if summary != nil && summary.Path != "" {
			return filepath.Dir(summary.Path)
		}
	}
	return ""
}

// resolveMap finds the map metadata by URL, then by display name.
func (a *App) resolveMap(mapURL, mapName string) *assets.MapAsset {
	if a.meta == nil {
		return nil
	}
	if mapURL != "" {
		if m, ok := a.meta.MapsByUrl[mapURL]; ok {
			return &m
		}
	}
	norm := strings.ToLower(strings.TrimSpace(mapName))
	if norm == "" {
		return nil
	}
	for url, m := range a.meta.MapsByUrl {
		lowerURL := strings.ToLower(url)
		if strings.ToLower(m.DisplayName) == norm || lowerURL == norm || strings.HasSuffix(lowerURL, "/"+norm) {
			return &m
		}
	}
	return nil
}

// loadMinimap decodes the map's display icon (a PNG in the vlrr asset cache)
// into a bitmap the painter draws.
func (a *App) loadMinimap(m *assets.MapAsset) *ui.Bitmap {
	if m == nil || m.DisplayIconPath == nil {
		return nil
	}
	return a.loadAssetBitmap(*m.DisplayIconPath)
}

// loadAssetBitmap decodes one asset image into a bitmap the painter draws.
// Images are PNG in the vlrr cache and WebP in the v2t one; the WebP decoder
// is registered by the x/image import, so image.Decode handles both.
func (a *App) loadAssetBitmap(assetPath string) *ui.Bitmap {
	rel := strings.TrimPrefix(assetPath, "/assets/")
	path, err := a.assets.ResolveImagePath(rel)
	if err != nil {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if bm, decErr := ui.DecodeBitmap(raw); decErr == nil {
		return bm
	}
	img, decErr := decodeImage(raw)
	if decErr != nil {
		return nil
	}
	return ui.NewBitmap(img)
}

// decodeImage decodes image bytes with the standard library's decoders plus the
// WebP one this package registers, the same fallback loadAssetBitmap uses for
// map and agent art. The vision wall mask needs the pixels, not a ui.Bitmap, so
// it decodes through here.
func decodeImage(raw []byte) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(raw))
	return img, err
}

// wallMaskFor returns the vision wall mask of a map, building and caching it
// once per map URL. A map with no art, unreadable art or no alpha cutout yields
// nil, exactly as buildWallMask null does in the WebView: the cones then ignore
// walls. The returned mask is immutable, so the export snapshot can share it.
func (a *App) wallMaskFor(m *assets.MapAsset) *wallMask {
	if m == nil {
		return nil
	}
	key := strings.TrimSpace(m.MapURL)
	if key == "" && m.DisplayIconPath != nil {
		key = strings.TrimSpace(*m.DisplayIconPath)
	}
	if a.wallMasks == nil {
		a.wallMasks = map[string]*wallMask{}
	}
	if a.wallMaskMisses == nil {
		a.wallMaskMisses = map[string]bool{}
	}
	if mask, ok := a.wallMasks[key]; ok {
		return mask
	}
	if a.wallMaskMisses[key] {
		return nil
	}
	mask := a.loadWallMask(m)
	if mask == nil {
		a.wallMaskMisses[key] = true
		return nil
	}
	a.wallMasks[key] = mask
	return mask
}

// loadWallMask decodes a map's display icon into its vision mask without
// caching it, so a miss is remembered once (see wallMaskFor). It loads the same
// MapAsset.DisplayIconPath image the map loader draws.
func (a *App) loadWallMask(m *assets.MapAsset) *wallMask {
	if a.assets == nil || m == nil || m.DisplayIconPath == nil {
		return nil
	}
	rel := strings.TrimPrefix(*m.DisplayIconPath, "/assets/")
	path, err := a.assets.ResolveImagePath(rel)
	if err != nil {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	img, err := decodeImage(raw)
	if err != nil {
		return nil
	}
	return buildWallMask(img)
}

// agentIconFrom returns the decoded icon bitmap of an agent in a snapshot's
// bitmap map, or nil. The map painter uses this rather than App.agentIcon, so
// the offscreen export renderer can carry its own bitmaps into its worker
// without touching the interactive cache (see export.go).
func agentIconFrom(icons map[string]*ui.Bitmap, agentUUID string) *ui.Bitmap {
	if agentUUID == "" || icons == nil {
		return nil
	}
	return icons[agentUUID]
}

// agentIconAssetPath resolves the icon asset path of an agent, or "" when the
// metadata has no art for it. Bundle-independent, so both the cached lookup and
// the export snapshot's fresh decode go through one place.
func (a *App) agentIconAssetPath(agentUUID string) string {
	if agentUUID == "" || a.meta == nil {
		return ""
	}
	agent, ok := a.meta.AgentsByUuid[agentUUID]
	if !ok || agent.IconPath == nil {
		return ""
	}
	return *agent.IconPath
}

// agentIcon returns the decoded icon of an agent, loading it once and caching
// the result (including a miss, so a missing asset is not re-read per frame).
func (a *App) agentIcon(agentUUID string) *ui.Bitmap {
	if agentUUID == "" || a.meta == nil {
		return nil
	}
	if bm, ok := a.icons[agentUUID]; ok {
		return bm
	}
	if a.iconMisses[agentUUID] {
		return nil
	}
	if a.agentIconAssetPath(agentUUID) == "" {
		a.iconMisses[agentUUID] = true
		return nil
	}
	bm := a.loadAgentIcon(agentUUID)
	if bm == nil {
		a.iconMisses[agentUUID] = true
		return nil
	}
	a.icons[agentUUID] = bm
	return bm
}

// loadAgentIcon decodes an agent's icon into a bitmap of its own, without
// caching it. The export snapshot preloads every player's icon this way, so the
// worker owns the bitmaps it paints (ui.Bitmap keeps per-renderer state, so the
// interactive cache's bitmaps must not be shared with another thread).
func (a *App) loadAgentIcon(agentUUID string) *ui.Bitmap {
	path := a.agentIconAssetPath(agentUUID)
	if path == "" {
		return nil
	}
	return a.loadAssetBitmap(path)
}

func fallbackTitle(title, id string) string {
	if strings.TrimSpace(title) != "" {
		return title
	}
	return id
}

// formatDuration formats milliseconds as "m:ss".
func formatDuration(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	sec := ms / 1000
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}
