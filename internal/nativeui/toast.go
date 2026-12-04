package nativeui

// Toast notifications: the native UI's counterpart of the WebView app's
// Toast.tsx and its ToastHost (docs/native-parity-audit.md NTF-1, NTF-2).
//
// A call site raises a typed notice where the event happens — a finished or
// failed ingest job (picker_jobs.go), an import's result or a started parse
// (picker_import.go), a rename/delete/copy (picker.go), an export's finish,
// failure or cancel (export.go), a replay that could not be opened or a stale
// deep link (openasync.go), and the persistence failures of the session, the
// app state and the library reload (drawing.go, appstate.go, app.go). A notice
// is queued, not shown: View calls flushToasts once per frame, and that hands
// the queue to MyGo's toast manager (c.AddToast). Because View builds the toast
// viewport after the screen and every dialog, a toast raised while the picker,
// the export or the settings dialog is open still shows above it, and Escape
// (which closes the topmost dialog) never dismisses a toast: MyGo only closes
// one on its own clock, and the viewport's cards are pass-through so a toast
// resting over a control never swallows a click.
//
// MyGo shows at most three toasts at a time (ui/toast.go's toastLimit), so the
// app does not try to show more: a frame hands it at most maxPendingToasts.
//
// Dedupe and coalescing: a notice whose key was already raised within
// toastDedupeWindow is dropped, and its toast id is derived from that key, so an
// identical notice that comes back later updates the toast that is up instead of
// stacking another one. notifyOnce's notices go further: their key is announced
// once and then stays quiet until clearNotifyOnce drops it, which is how a
// session-save or app-state-save failure that repeats on every change surfaces
// once rather than on every frame, and how a job poll running four times a
// second cannot repeat a failure four times a second.

import (
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
)

// The toast notice kinds, as ui.Toast.Type names them for the viewport's look.
const (
	toastSuccess = "success"
	toastError   = "error"
	toastWarning = "warning"
	toastInfo    = "info"
)

const (
	// maxPendingToasts caps what one frame flushes: MyGo shows three at once,
	// so a longer queue would only delay the newest notices.
	maxPendingToasts = 3
	// toastDedupeWindow is how long the same notice is ignored. The job poll
	// runs at most four times a second and the state savers run per change, so
	// a couple of seconds is enough to coalesce a repeated failure without
	// hiding a genuinely new one.
	toastDedupeWindow = 3 * time.Second
	// toastErrorTimeout is how long an error toast shows: longer than MyGo's
	// four second default, because an error is what the user has to read.
	toastErrorTimeout = 6 * time.Second
	// toastRecentLimit prunes the dedupe table once it grows past this many
	// keys, so a long session's notices cannot grow it without bound.
	toastRecentLimit = 64
)

// pendingToast is one notice waiting for the next frame.
type pendingToast struct {
	id          string
	kind        string
	title       string
	description string
	timeout     time.Duration
}

// toastState is the app's notice queue and its dedupe bookkeeping.
//
// The mutex makes notify* safe from any goroutine, though in practice every call
// site already runs on the UI thread (a frame's applyBackground, a deferred
// result, an input callback or New): it is cheap insurance for a future call
// site inside runAsync's work.
type toastState struct {
	mu      sync.Mutex
	pending []pendingToast
	// recent remembers when each ordinary notice key was last raised.
	recent map[string]time.Time
	// announced holds the keys notifyOnce has raised and not been cleared from.
	announced map[string]bool
}

// notifySuccess queues a success toast.
func (a *App) notifySuccess(title, description string) {
	a.enqueueToast(toastSuccess, "", title, description, false)
}

// notifyError queues an error toast. Errors stay up longer than the other kinds.
func (a *App) notifyError(title, description string) {
	a.enqueueToast(toastError, "", title, description, false)
}

// notifyWarning queues a warning toast.
func (a *App) notifyWarning(title, description string) {
	a.enqueueToast(toastWarning, "", title, description, false)
}

// notifyInfo queues an informational toast.
func (a *App) notifyInfo(title, description string) {
	a.enqueueToast(toastInfo, "", title, description, false)
}

// notifyOnce queues a notice keyed by key, unless that key has already been
// announced and not cleared; a repeated call is dropped. It is what a failure
// that would otherwise repeat (a state save on every change, a job poll four
// times a second) uses to surface once.
func (a *App) notifyOnce(kind, key, title, description string) {
	a.enqueueToast(kind, key, title, description, true)
}

// clearNotifyOnce lets a notifyOnce key be announced again: a saver calls it
// when the operation that failed succeeds.
func (a *App) clearNotifyOnce(key string) {
	if key == "" {
		return
	}
	q := &a.toasts
	q.mu.Lock()
	delete(q.announced, key)
	q.mu.Unlock()
}

// enqueueToast appends one notice to the queue, deduping it first.
func (a *App) enqueueToast(kind, key, title, description string, once bool) {
	title = strings.TrimSpace(title)
	description = strings.TrimSpace(description)
	if title == "" && description == "" {
		return
	}
	key = strings.TrimSpace(key)
	if key == "" {
		key = kind + "\x1f" + title + "\x1f" + description
	}
	now := time.Now()
	q := &a.toasts
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.recent == nil {
		q.recent = map[string]time.Time{}
	}
	if q.announced == nil {
		q.announced = map[string]bool{}
	}
	if once {
		if q.announced[key] {
			return
		}
		q.announced[key] = true
	} else if last, ok := q.recent[key]; ok && now.Sub(last) < toastDedupeWindow {
		return
	}
	q.recent[key] = now
	if len(q.recent) > toastRecentLimit {
		q.pruneRecentLocked(now)
	}
	notice := pendingToast{
		id:          "toast:" + key,
		kind:        kind,
		title:       title,
		description: description,
		timeout:     toastTimeoutFor(kind),
	}
	if len(q.pending) >= maxPendingToasts {
		// Keep the newest: the oldest queued notice is the one to lose.
		q.pending = q.pending[1:]
	}
	q.pending = append(q.pending, notice)
}

// pruneRecentLocked forgets the dedupe entries that are past their window,
// falling back to forgetting the older half when every entry is fresh (a burst
// of distinct notices).
func (q *toastState) pruneRecentLocked(now time.Time) {
	for key, at := range q.recent {
		if now.Sub(at) >= toastDedupeWindow {
			delete(q.recent, key)
		}
	}
	if len(q.recent) <= toastRecentLimit {
		return
	}
	drop := len(q.recent) - toastRecentLimit/2
	for key := range q.recent {
		if drop <= 0 {
			break
		}
		delete(q.recent, key)
		drop--
	}
}

// toastTimeoutFor is how long a notice of kind shows; 0 means MyGo's default of
// four seconds.
func toastTimeoutFor(kind string) time.Duration {
	if kind == toastError {
		return toastErrorTimeout
	}
	return 0
}

// flushToasts hands the queued notices to MyGo, once per frame pass. A second
// build pass of the same frame finds the queue empty.
func (a *App) flushToasts(c *ui.Context) {
	q := &a.toasts
	q.mu.Lock()
	pending := q.pending
	q.pending = nil
	q.mu.Unlock()
	for _, notice := range pending {
		c.AddToast(ui.Toast{
			ID:          notice.id,
			Title:       notice.title,
			Description: notice.description,
			Type:        notice.kind,
			Timeout:     notice.timeout,
		})
	}
}

// toastViewport draws the app's toasts, in place of MyGo's default look: a dark
// card whose border carries the notice's kind, in the bottom right corner as the
// WebView's ToastHost places them. View calls it after the screen and the
// dialogs, so the toasts paint above every layer (SHELL-7's toast host).
//
// The cards are pass-through: a toast is information, and the dense rows at the
// bottom of the replay screen (the playback controls) or of a dialog must stay
// clickable while one shows. The cost is that resting on a toast does not stop
// its clock; MyGo still closes it on time and announces it to screen readers.
func (a *App) toastViewport(c *ui.Context) {
	ui.ToastViewportBase(c, func(viewport ui.Element, toasts []ui.Toast) {
		viewport.Padding(spaceM).AlignItems(ui.End).Gap(spaceXS)
		for _, notice := range toasts {
			accent := toastKindColor(notice.Type)
			parts := ui.ToastBase(c, notice)
			parts.Root.PassThrough().Row().Gap(8).AlignItems(ui.Start).
				Padding(8, 10).Radius(6).MaxWidth(380).
				Background(ui.Hex(colorBGCard)).
				Border(1, accent.Alpha(0.55)).
				Children(func() {
					ui.Column(c).Gap(2).Shrink(1).Children(func() {
						ui.Text(c, notice.Title).FontSize(fontSizeMeta).Bold().
							TextColor(ui.Hex(colorText)).SingleLine()
						if desc := strings.TrimSpace(notice.Description); desc != "" {
							ui.Text(c, desc).FontSize(fontSizeSmall).
								TextColor(ui.Hex(colorTextMuted)).SingleLine()
						}
					})
				})
		}
	})
}

// toastKindColor is the accent of a notice kind: the app's team teal for
// success, its attacker red for an error, its warning amber and its lavender
// accent for plain information.
func toastKindColor(kind string) ui.Color {
	switch kind {
	case toastSuccess:
		return ui.Hex(colorDefender)
	case toastError:
		return ui.Hex(colorAttacker)
	case toastWarning:
		return ui.Hex(colorWarn)
	default:
		return ui.Hex(colorAccent)
	}
}
