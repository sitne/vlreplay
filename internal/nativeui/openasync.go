package nativeui

// Opening a replay without freezing the window (docs/native-parity-audit.md
// BOOT-4, and BOOT-3's deep link to a replay that is not there).
//
// Open is the synchronous API: tests, the startup flags and other programmatic
// callers run the whole load where they call it. The UI paths — a library row,
// Enter or 開く, a picker row or job, and the -replay deep link — go through
// openReplayAsync instead. The heavy part of a load runs on a background
// goroutine started by runAsync (picker_state.go's plumbing): the replay
// service's payload read and parse (svc.LoadReplay), the bundle build
// (replay.Load), the per-replay session read and the companions' parse. Only the
// UI-specific work stays on the UI thread, in adoptOpenedReplay: the minimap and
// wall-mask bitmap decode, the app's icon caches, and the adoption of the
// session and the replay screen. The goroutine never touches App state — it gets
// plain values (the id and a copy of the library entry) and returns a
// loadedReplay, which applyBackground applies on the UI thread.
//
// While it runs the app shows a modal loading overlay — "リプレイを読み込み中…",
// a spinner and the replay's title — built over whatever screen it is on, so the
// window keeps rendering and the user sees what is happening. Escape, or a click
// on the dimmed backdrop, cancels the overlay: the load itself cannot be stopped
// mid-file safely, so its result is dropped when it arrives and the app stays
// where it was. openingState.seq is the sequence guard that makes that safe:
// every request takes a new number, and a result is adopted only when its number
// is still the active one, so a superseded or cancelled load can never take the
// screen. Asking for the replay that is already loading is ignored outright.
//
// A startup open (Run's -replay flag, RestoreLastReplay) happens before the
// window exists. There is no frame loop to keep responsive and nothing to show
// an overlay on then, so openReplayAsync runs such a load inline exactly as Open
// does; the same is true of a headless caller. In the desktop app a window is
// attached by Run before the first frame (SetWindow), which is what turns the
// asynchronous path on.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/session"
)

// Opening-overlay layout and text.
const (
	openingOverlayMinWidth = 240
	openingOverlayMaxWidth = 360
	openingTitle           = "リプレイを読み込み中…"
	openingHint            = "Esc でキャンセル"
)

// openingState is the replay load the UI is showing progress for.
type openingState struct {
	// active reports a load is in flight and its overlay should show.
	active bool
	// seq is the current request's number. A background result is adopted only
	// when its number is still this one; cancelling and superseding bump it.
	seq uint64
	// id and title are what the overlay names: the replay's library title when
	// the list has it, else its id.
	id    string
	title string
	stage string
	// open is the overlay modal's own open flag: ui.Modal clears it on Escape
	// or a click on the dimmed backdrop, which cancelOpening turns into a
	// cancelled load.
	open bool
}

// loadedReplay is everything a background goroutine can build for a replay open;
// adoptOpenedReplay applies it on the UI thread.
type loadedReplay struct {
	id      string
	loaded  *library.LoadedReplay
	summary *library.ReplaySummary
	// bundle is the parsed replay, or bundleErr what stopped it; a payload the
	// replay loader cannot parse still opens with an explanation (replay.go).
	bundle    *replay.Bundle
	bundleErr error
	// sess is the per-replay session (drawings, custom names, hypotheses) and
	// sessErr what stopped reading it; a corrupt session file must not keep the
	// replay from opening.
	sess    session.SessionData
	sessErr string
	// extras are the optional coaching companions and extrasErr a load that
	// failed outright; a malformed companion only leaves extras nil for that
	// one and is reported by the drawer.
	extras    *replay.Extras
	extrasErr string
}

// isInteractive reports whether a window is attached, so an open from a UI path
// can be made asynchronous. SetWindow keeps it in step with the window.
func (a *App) isInteractive() bool {
	a.bgMu.Lock()
	defer a.bgMu.Unlock()
	return a.interactive
}

// metaSnapshot returns the asset metadata a background load should use. The
// metadata is swapped on the UI thread after a sync or a boot load, and opens
// read it on a background goroutine, so both sides go through bgMu (the same
// lock isInteractive uses; the field used to be read bare).
func (a *App) metaSnapshot() *assets.Metadata {
	a.bgMu.Lock()
	defer a.bgMu.Unlock()
	return a.meta
}

// setMeta installs new asset metadata on the UI thread, under the lock the
// background reads take.
func (a *App) setMeta(meta *assets.Metadata) {
	a.bgMu.Lock()
	a.meta = meta
	a.bgMu.Unlock()
}

// openReplayAsync opens id the way the UI paths do: through the loading overlay
// and a background load when a window is attached, or inline before one exists.
// A request for the replay already loading is ignored, so a double click cannot
// start the load twice.
func (a *App) openReplayAsync(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	if a.openSavedStratBoard(id) {
		return
	}
	if a.opening.active && a.opening.id == id {
		return
	}
	if !a.isInteractive() {
		// No window yet (a startup flag's open) or a headless caller: there is
		// no frame loop to keep responsive, so load inline as Open does.
		if err := a.Open(id); err != nil {
			a.openFailed(id, err)
		}
		return
	}
	seq := a.beginOpening(id)
	summary := a.summaryCopy(id)
	a.runAsync(func() {
		var (
			data *loadedReplay
			err  error
		)
		// A panic in the load must still settle the open: runAsync recovers it
		// for the picker's error line, but the loading overlay only comes down
		// through finishOpening, so without this the app sat on "読み込み中…"
		// with every interaction blocked.
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("リプレイの読み込み中にエラーが発生しました: %v", r)
			}
			a.deferToUI(func() { a.finishOpening(seq, data, err) })
		}()
		data, err = a.loadOpenedReplay(id, summary)
	})
}

// beginOpening puts the loading overlay up for id and returns the request's
// sequence number.
func (a *App) beginOpening(id string) uint64 {
	a.opening.seq++
	a.opening.active = true
	a.opening.open = true
	a.opening.id = id
	a.opening.title = a.openingTitle(id)
	a.opening.stage = "ファイルにアクセス中…"
	return a.opening.seq
}

// openingTitle names the replay in the overlay: the library's title for it when
// the list has it, else the id.
func (a *App) openingTitle(id string) string {
	if summary := a.summary(id); summary != nil {
		return listTitle(*summary)
	}
	return id
}

// cancelOpening lowers the loading overlay and drops the result of the load in
// flight. Escape and a click on the backdrop call it, and so does a direct Open,
// which must not later be overridden by a stale deferred result.
func (a *App) cancelOpening() {
	if !a.opening.active {
		return
	}
	a.opening.active = false
	a.opening.open = false
	a.opening.id = ""
	// The result still in flight carries the old number and is dropped.
	a.opening.seq++
}

// finishOpening applies a background load's result on the UI thread. A result
// whose request was cancelled or superseded is dropped, so double opens and a
// cancelled overlay can never take the screen.
func (a *App) finishOpening(seq uint64, data *loadedReplay, err error) {
	if !a.opening.active || a.opening.seq != seq {
		return
	}
	id := a.opening.id
	a.opening.active = false
	a.opening.open = false
	a.opening.id = ""
	if err != nil {
		a.openFailed(id, err)
		return
	}
	a.adoptOpenedReplay(data)
}

// openFailed reports a replay that could not be read and puts the app back on
// the library screen. The inline message line keeps the detail; the toast makes
// the failure visible on another screen. A replay id the library does not hold at
// all — a stale -replay flag, a deep link to a replay that has been deleted —
// also opens the picker, so the user can choose one that is there (BOOT-3).
func (a *App) openFailed(id string, err error) {
	msg := friendlyReplayError(err)
	a.errMsg = msg
	a.screen = screenLibrary
	a.resetWorkspace()
	a.rep = nil
	// Leaving the library screen for a failed open must not leave the old
	// replay/board named as the screen to restore on the next launch.
	a.recordReplayClosed()
	a.notifyError("リプレイを開けませんでした", msg)
	if a.summary(id) == nil {
		a.notifyWarning("指定されたリプレイが見つかりません", fmt.Sprintf("%q はライブラリにありません", id))
		a.SetPickerOpen(true, "library")
	}
}

// summaryCopy copies the library entry for id, so a background load reads a
// value of its own rather than the list the picker edits in place.
func (a *App) summaryCopy(id string) *library.ReplaySummary {
	summary := a.summary(id)
	if summary == nil {
		return nil
	}
	copied := *summary
	return &copied
}

// loadOpenedReplay does the part of an open that can run off the UI thread: the
// replay service's payload load, the bundle build, the session read and the
// companions' parse. It touches no App state beyond the read-only stores and
// caches New set up, and returns a value adoptOpenedReplay applies.
func (a *App) loadOpenedReplay(id string, summary *library.ReplaySummary) (*loadedReplay, error) {
	loaded, err := a.api.loadReplay(id)
	if err != nil {
		return nil, fmt.Errorf("リプレイ %q を読み込めません: %w", id, err)
	}
	data := &loadedReplay{id: id, loaded: loaded, summary: summary}
	// The replay's review session (per-round drawings plus the custom names,
	// hypotheses and notes saved beside them) is read with the replay, so the
	// drawing layer and the coaching drawer start where the user left off.
	data.sess, data.sessErr = a.sessionData(id)
	meta := a.metaSnapshot()
	if a.assets != nil && (meta == nil || !metaHasLocalMapArt(meta)) {
		if reloaded, rerr := a.assets.Reload(); rerr == nil && metaHasLocalMapArt(reloaded) {
			meta = reloaded
		} else if a.isInteractive() {
			// SetWindow writes interactive under bgMu from the UI thread; this
			// load runs on a background goroutine, so read it through the
			// accessor (RACE-1) and not the bare field.
			syncCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			_, _ = a.assets.SyncFromValorantAPI(syncCtx)
			cancel()
			if reloaded, rerr := a.assets.Reload(); rerr == nil {
				meta = reloaded
			}
		}
	}
	// The payload's own parse: the heaviest part of an open for a vlrr bundle
	// or a large v2t document.
	a.setOpeningStage("リプレイデータを解析中…")
	bundle, bundleErr := replay.Load(loaded, meta)
	if bundleErr != nil {
		data.bundleErr = bundleErr
	} else {
		bundle.SetDir(a.bundleDir(id, loaded.Source, summary))
		// Movement files are the one part of a bundle read lazily, so their
		// corruption only shows up when a round is played. Check the headers
		// now, beside the rest of the bundle validation, and keep the findings
		// in the bundle's warnings for the replay screen's ⚠ dialog.
		if movementWarnings := bundle.ValidateMovements(); len(movementWarnings) > 0 {
			bundle.Warnings = append(bundle.Warnings, movementWarnings...)
		}
		data.bundle = bundle
	}
	data.extras, data.extrasErr = a.loadReplayExtras(loaded, data.bundle)
	return data, nil
}

// adoptOpenedReplay installs a loaded replay as the app's session, on the UI
// thread. It is the UI half of an open: the map art and wall-mask bitmap decode,
// the app's icon caches, and switching the screen to the replay. A payload the
// loader could not parse keeps the explanation screen replay.go builds.
func (a *App) adoptOpenedReplay(data *loadedReplay) {
	a.resetWorkspace()
	if a.assets != nil && (a.meta == nil || !metaHasLocalMapArt(a.meta)) {
		if refreshed, err := a.assets.Reload(); err == nil && refreshed != nil {
			a.setMeta(refreshed)
		}
	}
	id := data.id
	loaded := data.loaded
	summary := data.summary
	sess := &replaySession{
		id:             id,
		source:         loaded.Source,
		focusedSlot:    focusNone,
		zoom:           1,
		hoverSlot:      focusNone,
		pendingFocus:   focusKeep,
		scrubHoverFrac: -1,
		speedText:      "1x",
		icons:          a.icons,
		abilityIcons:   a.abilityIcons,
		sampleMu:       &a.exportMu,
		drawRound:      -1,
		drawColor:      defaultDrawColor,
	}
	// The session read happened in the background; a corrupt one is reported
	// here, where the toast and the toolbar's notice live.
	sess.sess = data.sess
	sess.saveErr = data.sessErr
	if data.sessErr != "" {
		a.notifyWarning("セッションの読み込みに失敗しました", data.sessErr)
	}
	// A shared room follows whichever board is open (share.go), so this
	// session's drawing changes become ops in the room's log and a round
	// switch republishes the board's metadata.
	a.attachShare(sess)
	// The tactical toolbar starts on the tool and colour last chosen, and the
	// map renderer on the persisted display settings.
	sess.tool = a.settings.tool
	if color := strings.TrimSpace(a.settings.drawColor); color != "" {
		sess.drawColor = color
	}
	a.lastPlayerSlot = focusNone
	a.player.open = false
	a.resetDrawerForReplay()
	if summary != nil {
		sess.title = summary.Title
		if summary.CustomTitle != "" {
			sess.title = summary.CustomTitle
		}
		sess.mapName = summary.MapName
	}
	if loaded.Source == library.SourceV2T {
		sess.title = fallbackTitle(sess.title, id)
	}
	// The companions parse independently of the main payload, so the drawer can
	// still show them (or their warnings) beside an unparseable replay's
	// message.
	sess.extras, sess.extrasErr = data.extras, data.extrasErr
	if data.bundleErr != nil {
		sess.message = "このリプレイは読み込めませんでした"
		sess.messageDetail = friendlyReplayError(data.bundleErr)
		sess.title = fallbackTitle(sess.title, id)
		a.applyDisplayPrefs(sess)
		a.rep = sess
		a.screen = screenReplay
		a.workspace = workspaceState{}
		a.recordReplayOpened(id)
		a.publishShare(sess)
		return
	}
	bundle := data.bundle
	sess.bundle = bundle
	if n := len(bundle.Warnings); n > 0 {
		// The warning's own badge (⚠ n) in the top bar is the way in; the toast
		// says the count without telling the user where to click.
		a.notifyWarning("リプレイの警告", fmt.Sprintf("%d件の警告があります", n))
	}
	sess.refreshNames()
	sess.durationMs = bundle.TotalDuration()
	sess.clock.setDuration(sess.durationMs)
	sess.title = fallbackTitle(sess.title, id)
	sess.mapAsset = a.resolveMap(bundle.MapURL, sess.mapName)
	if sess.mapAsset != nil {
		if sess.mapName == "" {
			sess.mapName = sess.mapAsset.DisplayName
		}
		sess.canonicalRotation = canonicalRotation(sess.mapAsset)
		sess.rotation = sess.canonicalRotation
		sess.bitmap = a.loadMinimap(sess.mapAsset)
	}
	sess.buildPlayers()
	a.applyDisplayPrefs(sess)
	a.rep = sess
	a.screen = screenReplay
	a.beginWorkspaceForMatch(sess)
	a.recordReplayOpened(id)
	a.publishShare(sess)
}

// loadReplayExtras parses a replay's optional coaching companions — analytics,
// timing and slides — for the coaching drawer. Only a caller bug fails
// LoadExtras: a malformed companion leaves that companion nil, keeps the rest
// and records a warning the drawer shows in its analytics tab, exactly as the
// WebView keeps showing a replay whose analytics JSON failed to parse.
func (a *App) loadReplayExtras(loaded *library.LoadedReplay, bundle *replay.Bundle) (*replay.Extras, string) {
	extras, err := replay.LoadExtras(loaded, bundle, a.paths)
	if err != nil {
		return nil, err.Error()
	}
	return extras, ""
}

// openingOverlay builds the modal loading overlay while a replay open is in
// flight: a dimmed window, a spinner and what is being loaded. It is built after
// the screen and the dialogs, so it covers them; the toasts (built last by View)
// still show above it. Escape or a click on the backdrop dismisses the modal,
// which cancels the open: its result is dropped when it arrives.
func (a *App) openingOverlay(c *ui.Context) {
	if !a.opening.active {
		return
	}
	t := a.theme
	title := a.opening.title
	modal := appModal(c, &a.opening.open, func() {
		ui.Column(c).AlignItems(ui.Center).Gap(spaceS).
			MinWidth(openingOverlayMinWidth).MaxWidth(openingOverlayMaxWidth).
			Children(func() {
				ui.Spinner(c).Label(openingTitle)
				ui.Text(c, openingTitle).FontSize(fontSizeTitle).Bold().TextColor(t.Text)
				if title != "" {
					ui.Text(c, title).FontSize(fontSizeMeta).TextColor(t.TextMuted).
						SingleLine().MaxWidth(openingOverlayMaxWidth)
				}
				if a.opening.stage != "" {
					ui.Text(c, a.opening.stage).FontSize(fontSizeMeta).TextColor(t.Accent)
				}
				ui.Text(c, openingHint).FontSize(fontSizeSmall).TextColor(t.TextMuted)
			})
	})
	if modal.Dismissed() {
		a.cancelOpening()
	}
}

// friendlyReplayError turns the data layer's typed load errors into the
// Japanese explanations the replay screen shows, keeping the technical detail
// after it so a user can still report what failed.
func friendlyReplayError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, replay.ErrUnsupportedBundleVersion):
		return "新しい形式のリプレイです（アプリの更新が必要です）: " + err.Error()
	case errors.Is(err, replay.ErrInvalidReplay):
		return "リプレイが壊れています: " + err.Error()
	default:
		return err.Error()
	}
}

func metaHasLocalMapArt(m *assets.Metadata) bool {
	if m == nil {
		return false
	}
	for _, ma := range m.MapsByUrl {
		if ma.DisplayIconPath != nil && strings.HasPrefix(*ma.DisplayIconPath, "/assets/") {
			return true
		}
	}
	return false
}

func (a *App) setOpeningStage(stage string) {
	a.deferToUI(func() {
		if a.opening.active {
			a.opening.stage = stage
		}
	})
}
