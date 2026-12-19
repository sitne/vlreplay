package nativeui

// Startup boot gate (docs/native-parity-audit.md BOOT-1, BOOT-5; the WebView
// counterpart is src/app/useBoot.ts with src/components/BootScreen.tsx).
//
// The app used to have no gate at all: New loaded the metadata and the library
// synchronously before the window existed, so a slow or failing store showed an
// empty library for however long the load took. That synchronous load is still
// what New does — the tests and the startup flags depend on an App whose items
// are there when New returns — but the desktop Run path now opens the window on
// a loading state and re-runs the same two loads off the UI thread, then swaps
// the boot panel for the library (or the replay named by -replay /
// RestoreLastReplay) once the load lands. A failure shows the boot panel's
// message and a 再試行 button that re-runs metadata + library together (BOOT-5);
// the library screen's own 再読込 keeps re-listing only.
//
// The boot state lives on App: a test constructing an App directly gets
// bootPhaseReady, exactly as before, and the async gate only starts when Run
// calls prepareBoot. That keeps the ~300 existing tests synchronous.

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/library"
)

// Boot panel text.
const (
	bootAppName      = "vlreplay"
	bootLoadingTitle = "ライブラリを読み込み中…"
	bootLoadingHint  = "初回起動時は少し時間がかかることがあります"
	bootFailedTitle  = "ライブラリを読み込めませんでした"
	bootFailedHint   = "ライブラリの保存先にアクセスできるか確認してください"
	bootRetryLabel   = "再試行"
	bootRetryKey     = "boot-retry"
	bootPanelWidth   = 460
)

// bootPhase is the startup gate's state.
type bootPhase int

const (
	// bootReady is the normal, loaded state: the library screen (or the replay
	// the startup flags asked for) shows. New sets it synchronously.
	bootReady bootPhase = iota
	// bootLoading shows the boot panel's spinner while metadata and the library
	// load in the background.
	bootLoading
	// bootFailed shows the boot panel's failure message and 再試行.
	bootFailed
)

// bootRequest is the startup intent applied once the boot load succeeds: the
// replay -replay asked for, and/or the last replay to restore. seekMs is applied
// to whatever replay opens, after its load finishes.
type bootRequest struct {
	replayID string
	seekMs   int64
	restore  bool
}

// bootData is what the boot load fetches: the asset metadata and the replay
// library. They are loaded independently — a metadata failure is not fatal
// (BOOT-8: the library still browses without map art), while a library failure
// fails the boot gate — and the value carries plain data so the goroutine that
// loads it touches no App state.
type bootData struct {
	meta    *assets.Metadata
	metaErr error
	items   []library.ReplaySummary
	listErr error
}

// bootState is the app's boot gate.
type bootState struct {
	phase bootPhase
	err   string
	// running reports the background load is in flight (a retry while one runs
	// is ignored).
	running bool
	// seq guards a stale load result after a retry: only the result of the
	// newest sequence number is applied.
	seq uint64
	// req is the startup intent, applied once when the boot turns ready.
	req bootRequest
}

// loadBootData loads the boot's two inputs, synchronously. New calls it directly
// to keep its synchronous contract; startBootLoad calls the same function from a
// background goroutine. The app's caches and the service are read-only here.
func (a *App) loadBootData() bootData {
	var data bootData
	meta, err := a.assets.GetMetadata()
	// The desktop-only eager sync is gated on a window being attached, which
	// SetWindow writes from the UI thread: read it through the lock (isInteractive)
	// rather than the bare field, since loadBootData runs on a background
	// goroutine when the boot gate re-runs it (RACE-1).
	if a.isInteractive() && (err != nil || !metaHasLocalMapArt(meta)) {
		syncCtx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		_, _ = a.assets.SyncFromValorantAPI(syncCtx)
		cancel()
		meta, err = a.assets.Reload()
	}
	if err != nil {
		data.metaErr = err
	} else {
		data.meta = meta
	}
	if items, err := a.api.listReplays(); err != nil {
		data.listErr = err
	} else {
		data.items = items
	}
	return data
}

// applyBootData installs a boot load's result on the UI thread and reports
// whether it failed outright. It is what New's synchronous baseline and the
// window's async retry share, so both report the same Japanese messages.
func (a *App) applyBootData(data bootData) error {
	if data.metaErr != nil {
		a.errMsg = "アセットの読み込みに失敗しました: " + data.metaErr.Error()
		// The app still browses without the metadata (BOOT-8); the toast tells
		// the user why the map art and agent icons are missing.
		a.notifyWarning("アセットの読み込みに失敗しました", data.metaErr.Error())
	} else if data.meta != nil {
		a.setMeta(data.meta)
	}
	if data.listErr != nil {
		a.errMsg = "ライブラリの読み込みに失敗しました: " + data.listErr.Error()
		a.notifyError("ライブラリの読み込みに失敗しました", data.listErr.Error())
		return data.listErr
	}
	a.items = data.items
	a.errMsg = ""
	if len(a.items) == 0 {
		a.selected = -1
		return nil
	}
	if a.selected < 0 || a.selected >= len(a.items) {
		a.selected = 0
	}
	return nil
}

// prepareBoot starts the desktop startup gate: it records the startup request,
// shows the loading panel and begins the asynchronous metadata + library load.
// Run calls it once, after New's synchronous baseline, so the window has a real
// loading state to paint and a retry to fall back on. Tests may call it too.
func (a *App) prepareBoot(req bootRequest) {
	a.boot.req = req
	a.pendingSeekMs = req.seekMs
	a.startBootLoad()
}

// retryBoot re-runs the boot load after a failure, keeping the startup request
// so a retried -replay still opens. The boot panel's 再試行 calls it.
func (a *App) retryBoot() {
	if a.boot.running {
		return
	}
	a.startBootLoad()
}

// startBootLoad begins one metadata + library load off the UI thread and applies
// its result at the start of a later frame through the app's background plumbing
// (picker_state.go). The loading phase is set synchronously so the frame that
// started the retry paints the spinner.
func (a *App) startBootLoad() {
	a.boot.seq++
	seq := a.boot.seq
	a.boot.phase = bootLoading
	a.boot.err = ""
	a.boot.running = true
	loader := a.bootLoader
	if loader == nil {
		loader = a.loadBootData
	}
	a.runAsync(func() {
		data := loader()
		a.deferToUI(func() { a.applyBootResult(seq, data) })
	})
}

// applyBootResult installs a background load's result and moves the gate to
// ready, or to failed with a message the panel shows.
func (a *App) applyBootResult(seq uint64, data bootData) {
	if seq != a.boot.seq || a.boot.phase != bootLoading {
		return
	}
	a.boot.running = false
	if err := a.applyBootData(data); err != nil {
		a.boot.phase = bootFailed
		a.boot.err = err.Error()
		return
	}
	a.boot.phase = bootReady
	a.boot.err = ""
	a.applyBootStartup()
}

// applyBootStartup opens the replay the startup flags asked for, now that the
// library is loaded. The open goes through pendingOpen so it takes the normal
// path: the loading overlay in the desktop app, the inline load without a
// window, and openFailed's toast + picker when -replay names a replay the
// library does not hold (BOOT-3).
func (a *App) applyBootStartup() {
	req := a.boot.req
	a.boot.req = bootRequest{}
	switch {
	case strings.TrimSpace(req.replayID) != "":
		a.pendingOpen = strings.TrimSpace(req.replayID)
	case req.restore:
		if id := a.bootRestoreReplayID(); id != "" {
			a.pendingOpen = id
		}
	}
}

// bootRestoreReplayID is the replay or saved board RestoreLastReplay would
// reopen while it still exists. It is used instead of calling RestoreLastReplay
// so the startup open can go through the asynchronous path once the window
// exists; a saved board opens directly through openReplayAsync's board branch.
func (a *App) bootRestoreReplayID() string {
	if a.rep != nil || a.lastScreen != screenReplay {
		return ""
	}
	id := strings.TrimSpace(a.lastReplayID)
	if id == "" || (a.summary(id) == nil && a.savedStratBoard(id) == nil) {
		return ""
	}
	return id
}

// applyBootSeek applies the -t startup seek once the replay it belongs to has
// loaded. An async open needs more than one frame, so this waits for a.rep; when
// the startup open failed instead (the library screen with no open in flight),
// the request is dropped so a replay opened later is not seeked unexpectedly.
func (a *App) applyBootSeek() {
	if a.pendingSeekMs <= 0 {
		return
	}
	switch {
	case a.rep != nil:
		ms := a.pendingSeekMs
		a.pendingSeekMs = 0
		a.SeekTo(float64(ms))
	case a.boot.phase == bootReady && !a.opening.active && a.screen == screenLibrary:
		// The startup open has failed or there was nothing to open, now that
		// the boot gate has finished: drop the seek so a replay opened later is
		// not seeked unexpectedly. Before ready, the first frames are painted
		// with no open in flight yet, and that is not a failure.
		a.pendingSeekMs = 0
	}
}

// bootView is the startup gate's full-window panel: the app's mark, a spinner
// and the loading line while metadata + library load, or the failure message and
// 再試行 when the load failed. It is built instead of the screen and dialogs, so
// the app never shows an empty library (or a "no replay" state) while it is
// still looking.
func (a *App) bootView(c *ui.Context) {
	t := a.theme
	width := float32(bootPanelWidth)
	if w, _ := c.Size(); w < width+64 {
		width = w - 40
		if width < 240 {
			width = 240
		}
	}
	ui.Column(c).Fill().Center().Children(func() {
		ui.Column(c).Width(width).AlignItems(ui.Center).Gap(spaceS).
			Padding(24, 28).Radius(14).Background(ui.Hex(colorBGPanel)).
			Border(1, decorativeBorder(0.18)).Children(func() {
			ui.Text(c, bootAppName).FontSize(fontSizeDisplay).Bold().TextColor(t.Accent)
			if a.boot.phase == bootLoading {
				ui.Spinner(c).Label(bootLoadingTitle)
				ui.Text(c, bootLoadingTitle).FontSize(fontSizeTitle).Bold().TextColor(t.Text)
				ui.Text(c, bootLoadingHint).FontSize(fontSizeSmall).TextColor(t.TextMuted)
				return
			}
			ui.Text(c, bootFailedTitle).FontSize(fontSizeTitle).Bold().TextColor(t.Danger)
			if msg := strings.TrimSpace(a.boot.err); msg != "" {
				ui.Text(c, msg).FontSize(fontSizeMeta).TextColor(t.TextMuted).
					MaxWidth(width - 40)
			}
			if ui.Button(c.Key(bootRetryKey), bootRetryLabel).Clicked() {
				a.retryBoot()
				c.Invalidate()
			}
			ui.Text(c, bootFailedHint).FontSize(fontSizeSmall).TextColor(t.TextMuted)
		})
	})
}
