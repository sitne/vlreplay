package nativeui

// The picker's shared state, the replay-service surface it uses and the
// background-work plumbing the native app needs because the replay service is
// synchronous while some of its operations (the VLR.gg HTTP call, a .vrf parse,
// a 256 MB file upload, a native file dialog) may take seconds.
//
// Threading model: App state (a.picker, a.jobs, a.items) is only ever touched
// on the UI thread — inside View, i.e. the frame's build pass — so a frame never
// sees half an update. Slow work runs in a goroutine started by runAsync; its
// result is queued with deferToUI and applied at the start of the next frame by
// applyBackground, which applyPending calls first. While work is pending the
// frame calls AnimationFrame so the UI keeps rebuilding even with no input, and
// when the integrator wires the desktop window, SetWindow lets a finished
// goroutine wake the UI thread through Window.Update. Tests replace
// runBackground with a synchronous runner, so every test is deterministic.

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/service"
)

// The picker's two tabs, in the WebView picker's order.
const (
	pickerTabLibrary = iota
	pickerTabImport
	pickerTabCount
)

// Picker layout and timing constants.
const (
	// pickerMaxWidth is the widest the dialog grows on a big window; the
	// modal itself caps at the window width minus its own margins.
	pickerMaxWidth = 960
	// pickerMinBodyHeight keeps the scroll area usable in a very short
	// window; the modal clips past its maximum height rather than overflowing.
	pickerMinBodyHeight = 150
	// pickerChromeHeight is the room the modal's own padding and the dialog
	// header (title, subtitle, tabs, gaps) take from the content height.
	pickerChromeHeight = 200
	// jobPollInterval is the shortest time between two ListIngestJobs polls:
	// at most four polls a second, as the milestone asks.
	jobPollInterval = 250 * time.Millisecond
	// pickerVRFPageSize is how many local .vrf rows show before すべて表示.
	pickerVRFPageSize = 20
	// pickerJobPageSize is how many ingest jobs the picker lists. The poll
	// tracks every job the manager holds (so a completion outside this window
	// still refreshes the library); only the list is bounded.
	pickerJobPageSize = 20
)

// Job statuses as internal/ingest spells them.
const (
	ingestStatusQueued    = "queued"
	ingestStatusRunning   = "running"
	ingestStatusCompleted = "completed"
	ingestStatusFailed    = "failed"
)

// pickerSortField orders the library rows: one key of the sort select, with the
// direction carried by the separate ↑/↓ toggle (F-24). It mirrors
// src/lib/replayList.ts's LibrarySort keys without the two-buttons-per-key
// encoding: 更新日時 / 名前 / マップ / ラウンド数 × ascending|descending.
type pickerSortField int

const (
	pickerSortFieldUpdated pickerSortField = iota
	pickerSortFieldTitle
	pickerSortFieldMap
	pickerSortFieldRounds
)

// pickerSortFieldLabels are the sort select's four keys, in the WebView
// toolbar's order.
var pickerSortFieldLabels = [...]string{
	"更新日時",
	"名前",
	"マップ",
	"ラウンド数",
}

// defaultDescending is the direction a field starts with: newest first and most
// rounds first, names and maps ascending — the WebView's default order.
func (f pickerSortField) defaultDescending() bool {
	return f == pickerSortFieldUpdated || f == pickerSortFieldRounds
}

// vrfSortField orders the local .vrf rows of the import tab: updated time or
// filename, with the same separate direction toggle (F-24). It is the import
// tab's counterpart of pickerSortField, using replayList.ts's sortVrfs
// comparators: equal rows tie-break on filename (and source/size for the name
// key), so they never shuffle between frames.
type vrfSortField int

const (
	vrfSortFieldUpdated vrfSortField = iota
	vrfSortFieldName
)

// vrfSortFieldLabels are the local .vrf sort select's two keys. The first entry
// is the default, as replayList.ts's DEFAULT_VRF_SORT. The WebView's third
// option is サイズ順; PICK-22 asked for newest / oldest / name, so the size
// order is replaced by the direction toggle on 更新日時.
var vrfSortFieldLabels = [...]string{
	"更新日時",
	"名前",
}

// defaultDescending is the direction a .vrf field starts with: newest first,
// filenames ascending.
func (f vrfSortField) defaultDescending() bool {
	return f == vrfSortFieldUpdated
}

// pickerRename is a rename the UI asked for, applied at the start of the next
// frame so the frame that handled the click never shows both titles.
type pickerRename struct {
	id    string
	title string
}

// pickerState is the picker's own state. It lives on App, so it survives
// frames, MyGo's second build pass and closing/reopening the dialog.
//
// Persistence choice (documented for the milestone): the tab, the search
// query, the source filter and the sort survive closing and reopening the
// dialog — reopening it while comparing replays keeps the user's place. The
// import tab's local .vrf search and sort do too, for the same reason. Only
// the transient bits (the rename draft, the delete confirmation, per-operation
// errors and the copy/delete notice) reset when the dialog closes. The WebView
// also persists the two sorts across app restarts (localStorage); the native
// app keeps them for the session only, because it has no settings store of its
// own for them yet.
type pickerState struct {
	open bool
	tab  int

	// Library tab.
	search          string
	filter          library.ReplaySource // "" shows every source
	sortField       pickerSortField
	sortDesc        bool
	sortText        string
	sortInit        bool
	renamingID      string
	renameDraft     string
	confirmDeleteID string
	err             string
	notice          string
	pendingRename   *pickerRename
	pendingDelete   string

	// Import tab: VLR.gg match inspection (path a).
	vlrURL         string
	vlrBusy        bool
	vlrExtractBusy bool
	vlrErr         string
	vlr            *ingest.VLRInspectResult
	vlrMap         int
	vodURL         string
	vlrStartTime   string
	vlrEndTime     string
	vlrRangeHint   string

	// Import tab: local VOD analysis through internal/vodpipeline (path e).
	// vodAnalyzeMap holds a mapChoice key ("" until the user picks one): the
	// pipeline cannot calibrate a bundle without a map, so the form refuses to
	// submit while it is empty.
	vodAnalyzeURL   string
	vodAnalyzeStart string
	vodAnalyzeEnd   string
	vodAnalyzeFPS   string
	vodAnalyzeMap   string
	vodAnalyzeTitle string
	vodAnalyzeJobID string
	vodAnalyzeBusy  bool
	vodCancelBusy   bool
	vodAnalyzeErr   string

	// Import tab: .vrf files (path c) and the discovered local list, with the
	// WebView import tab's own search field and sort order.
	vrfErr          string
	vrfScanning     bool
	vrfScanPending  bool
	vrfUploading    bool
	vrfExpanded     bool
	vrfQuery        string
	vrfSortField    vrfSortField
	vrfSortDesc     bool
	vrfSortText     string
	vrfSortInit     bool
	vrfs            []ingest.LocalVRFItem
	startVRFBusyKey string

	// Import tab: RIB.GG replay-data URL.
	ribURL  string
	ribBusy bool
	ribErr  string

	// Import tab: JSON files (path d).
	jsonErr string

	// One scroll position per tab, so switching tabs does not move the other.
	scroll [pickerTabCount]ui.ScrollState
}

// pickerAPI is the replay-service surface the picker uses, as function fields
// so tests can substitute deterministic fakes for the operations that would
// otherwise need a v2t server, a vlrr install or a real .vrf file. Production
// always points at the *service.ReplayService built in New.
type pickerAPI struct {
	listReplays  func() ([]library.ReplaySummary, error)
	loadReplay   func(id string) (*library.LoadedReplay, error)
	setTitle     func(id, title string) (service.ReplayTitleResult, error)
	deleteReplay func(id string) (service.DeleteReplayResult, error)
	importText   func(filename, rawJSON string) (library.ReplaySummary, error)
	importVRF    func(filename, contentBase64 string) (*ingest.IngestJob, error)
	listVRFs     func() ([]ingest.LocalVRFItem, error)
	startVRF     func(vrfKey string) (*ingest.IngestJob, error)
	inspectVLR   func(vlrURL string) (*ingest.VLRInspectResult, error)
	importRIB    func(ctx context.Context, rawURL string) (library.ReplaySummary, error)
	startVOD     func(req ingest.StartVODJobRequest) (*ingest.IngestJob, error)
	cancelVOD    func(jobID string) error
	listJobs     func() ([]ingest.IngestJob, error)
}

// newPickerAPI binds the picker to the replay service.
func newPickerAPI(s *service.ReplayService) pickerAPI {
	return pickerAPI{
		listReplays:  s.ListReplays,
		loadReplay:   s.LoadReplay,
		setTitle:     s.SetReplayTitle,
		deleteReplay: s.DeleteReplay,
		importText:   s.ImportReplayText,
		importVRF:    s.ImportVRF,
		listVRFs:     s.ListLocalVRFs,
		startVRF:     s.StartLocalVRF,
		inspectVLR:   s.InspectVLR,
		importRIB:    s.ImportRIBURL,
		startVOD:     s.StartVODJob,
		cancelVOD:    s.CancelVODJob,
		listJobs:     s.ListIngestJobs,
	}
}

// pickerKey identifies a picker widget inside the dialog, so repeated row
// actions never collide: every list row repeats the same action names.
type pickerKey struct {
	id     string
	action string
}

// currentReplayID is the replay the replay screen currently shows, or "" on the
// library screen. The picker's 表示中 badge reads it.
func (a *App) currentReplayID() string {
	if a.rep == nil {
		return ""
	}
	return a.rep.id
}

// SetWindow attaches the desktop window. cmd calls it once the window exists,
// so a goroutine that finishes a native dialog or an upload can wake the UI
// thread with Window.Update. It is optional: without a window the app keeps
// asking for frames while work is pending instead, and a replay open from a UI
// path loads inline rather than behind the loading overlay (openasync.go).
func (a *App) SetWindow(w *mygo.Window) {
	a.bgMu.Lock()
	a.win = w
	a.interactive = w != nil
	a.bgMu.Unlock()
}

// SetPickerOpen opens or closes the unified replay library picker, choosing tab
// "import" for the import tab and anything else for the library tab. It is
// exported so a startup flag (or the desktop integration) can open the picker
// without a click, as SetDrawerOpen does for the coaching drawer. Opening it
// lowers the help, settings and player-detail dialogs: only one dialog shows at
// a time.
func (a *App) SetPickerOpen(open bool, tab string) {
	a.picker.tab = pickerTabLibrary
	if tab == "import" {
		a.picker.tab = pickerTabImport
		a.picker.vrfScanPending = true
	}
	if open {
		a.help.open = false
		a.settingsPane.open = false
		a.player.open = false
		// The library header's job tray popover sits under the dialog; close it
		// so only one popover/dialog is ever showing.
		a.jobsTray.open = false
	}
	a.picker.open = open
	if !open {
		a.pickerDismissed()
	}
}

// openPicker opens the picker on tab and asks for a frame.
func (a *App) openPicker(c *ui.Context, tab int) {
	if tab < 0 || tab >= pickerTabCount {
		tab = pickerTabLibrary
	}
	a.help.open = false
	a.settingsPane.open = false
	a.player.open = false
	a.jobsTray.open = false
	a.picker.open = true
	a.picker.tab = tab
	if tab == pickerTabImport {
		a.picker.vrfScanPending = true
	}
	c.Invalidate()
}

// dismissPicker closes the picker, resetting its transient state.
func (a *App) dismissPicker(c *ui.Context) {
	a.picker.open = false
	a.pickerDismissed()
	c.Invalidate()
}

// pickerDismissed resets what only makes sense while the dialog is open. The
// tab, search, filter and sort stay (see pickerState's persistence note).
func (a *App) pickerDismissed() {
	p := &a.picker
	p.renamingID, p.renameDraft = "", ""
	p.confirmDeleteID = ""
	p.err, p.notice = "", ""
	p.vlrErr, p.vodAnalyzeErr, p.vrfErr, p.jsonErr = "", "", "", ""
	p.vodAnalyzeErr = ""
	p.vrfScanPending = false
}

// runAsync runs work off the UI thread. It keeps the frame loop alive until the
// result has been applied: the goroutine posts it with deferToUI, and
// applyBackground runs it on the UI thread at the start of a later frame.
func (a *App) runAsync(work func()) {
	a.bgPending.Add(1)
	run := a.runBackground
	if run == nil {
		run = func(fn func()) { go fn() }
	}
	run(func() {
		defer func() {
			if r := recover(); r != nil {
				// A panic in background work must not take the UI down: show
				// it as the picker's error instead.
				a.deferToUI(func() {
					a.picker.err = fmt.Sprintf("処理中にエラーが発生しました: %v", r)
				})
			}
			a.bgPending.Add(-1)
		}()
		work()
	})
}

// deferToUI queues fn for the next frame's applyBackground. It is safe from any
// goroutine and wakes the desktop window when one is attached.
func (a *App) deferToUI(fn func()) {
	a.bgMu.Lock()
	a.bg = append(a.bg, fn)
	w := a.win
	a.bgMu.Unlock()
	if w != nil {
		w.Update(func() {})
	}
}

// applyBackground runs the results background work queued, on the UI thread.
func (a *App) applyBackground() {
	a.bgMu.Lock()
	fns := a.bg
	a.bg = nil
	a.bgMu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// windowHandle returns the attached window, or nil, for a native dialog that
// would rather be attached to it.
func (a *App) windowHandle() *mygo.Window {
	a.bgMu.Lock()
	defer a.bgMu.Unlock()
	return a.win
}
