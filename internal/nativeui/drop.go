package nativeui

// Drag-and-drop import (docs/native-parity-audit.md PICK-19).
//
// Files dragged from Explorer or Finder onto the window import through the same
// replay service paths the picker's JSON and .vrf sections use: replay JSON is
// read and passed to ImportReplayText, .vrf files are read, size-checked and
// passed to ImportVRF, which queues an ingest job whose progress the app already
// polls (picker_jobs.go). The WebView counterpart is
// src/app/useGlobalDropImport.ts with src/components/ReplayPickerModal.tsx's drop
// zone.
//
// MyGo's file-drop API (ui/drop.go) is element-based: a view asks
// Element.DroppedFiles for the files dropped on it since the last frame, and
// Element.FileDragOver while files of another app are over it. The window's
// content root (Context.Root) is the whole window and the ancestor of both the
// screen and the overlay layer the dialogs and popovers build into, so asking
// it there makes the whole window a drop zone — even over an open dialog — gives
// the drag-over hint without a native-only event, and works in ui.NewTester
// (Tester.DropFiles) as well as in the real window. Window.OnFileDrop (run.go)
// is kept as a fallback for a native drop the view did not take;
// queueDroppedFiles dedupes the two paths so a file can never be imported twice.
//
// A drop is collected during the semantic build pass and applied by
// applyPending's applyDrop at the start of the next frame, like every other
// input-driven change. The import itself runs off the UI thread through runAsync
// and its result is applied by deferToUI; drop.importing guards a second drop
// while that work is in flight (and a repeated drop of the same paths within the
// dedupe window is ignored outright).

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
)

// Drop hint and result text.
const (
	// dropHintTitle is the full-window overlay's line while files hover the
	// window; the WebView's MapStage drop strip says the same.
	dropHintTitle = "JSON / .vrf をドロップして取り込み"
	// dropHintDetail names the accepted formats only: what a multi-file drop
	// does is discovered after the drop, not explained while files hover.
	dropHintDetail = "対応形式: .json / .vrf"
	// dropUnsupportedDetail is the error's detail when no dropped file had an
	// accepted extension.
	dropUnsupportedDetail = "対応形式は .json / .vrf です"
)

// The two extensions a drop accepts.
const (
	dropKindJSON = "json"
	dropKindVRF  = "vrf"
)

const (
	// dropDedupeWindow is how long the same dropped path set is ignored after it
	// was queued, so the view's DroppedFiles and a Window.OnFileDrop fallback for
	// one OS drop cannot import its files twice.
	dropDedupeWindow = 1500 * time.Millisecond
)

// dropState is the window-wide drop handling's state.
type dropState struct {
	// over reports files of another app are hovering the window, which shows
	// dropHint. It is refreshed from the root element every frame.
	over bool
	// pending is the dropped path list waiting for the next frame's applyDrop.
	pending []string
	// importing reports a drop's sequential import is in flight; a second drop
	// then warns instead of racing the first through the service.
	importing bool
	// lastPaths and lastAt dedupe the same drop reported by both the view's
	// DroppedFiles and Window.OnFileDrop.
	lastPaths string
	lastAt    time.Time
}

// pollDrop reads the window-wide drop target for this frame: the drag-over state
// that shows dropHint and the files dropped since the last frame, which are
// queued for applyDrop. target is the window's content root (c.Root in View),
// the one element every screen, dialog and popover descends from, so a drop
// anywhere in the window reaches it whatever is open. It runs during View's
// build, before the screen is built, so the hint is part of the same frame.
func (a *App) pollDrop(target ui.Element, c *ui.Context) {
	over := target.FileDragOver()
	files := target.DroppedFiles()
	if over != a.drop.over {
		a.drop.over = over
		c.Invalidate()
	}
	if len(files) == 0 {
		return
	}
	// The drop ends the drag: hide the hint in this very frame.
	if a.drop.over {
		a.drop.over = false
		c.Invalidate()
	}
	a.queueDroppedFiles(files)
	c.Invalidate()
}

// queueDroppedFiles dedupes and queues paths and drops them at the start of the
// next frame. It is safe from the UI thread only (View and Window.OnFileDrop both
// run there). A duplicate of the last queued drop inside dropDedupeWindow is
// ignored, which is what keeps the taskbar/window fallback from importing a file
// twice.
func (a *App) queueDroppedFiles(paths []string) {
	files := cleanDropPaths(paths)
	if len(files) == 0 {
		return
	}
	sig := strings.Join(files, "\x1f")
	now := time.Now()
	if sig == a.drop.lastPaths && now.Sub(a.drop.lastAt) < dropDedupeWindow {
		return
	}
	if a.drop.importing {
		a.notifyWarning("取り込み処理中です", "完了してから、もう一度ドロップしてください")
		return
	}
	if len(a.drop.pending) > 0 {
		// A drop is already waiting for its frame; keep the first one.
		return
	}
	a.drop.lastPaths, a.drop.lastAt = sig, now
	a.drop.pending = files
}

// cleanDropPaths trims and dedupes a drop's path list, preserving its order.
func cleanDropPaths(paths []string) []string {
	out := make([]string, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		out = append(out, path)
	}
	return out
}

// applyDrop starts the import queued by the previous frame's drop. It waits for
// the boot gate, because the boot load replaces the library list and an import
// started before it finishes would be wiped from the screen (the import's own
// pendingReload still refreshes it afterwards, but ordering is clearer this way).
func (a *App) applyDrop() {
	if len(a.drop.pending) == 0 || a.boot.phase != bootReady {
		return
	}
	paths := a.drop.pending
	a.drop.pending = nil
	a.startDropImport(paths)
}

// dropFileKind classifies a dropped path by extension; "" means unsupported.
func dropFileKind(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		return dropKindJSON
	case ".vrf":
		return dropKindVRF
	default:
		return ""
	}
}

// dropImportResult is what a drop's sequential import produced, applied on the
// UI thread by finishDropImport.
type dropImportResult struct {
	// imported are the replay JSON files the service accepted.
	imported []library.ReplaySummary
	// jobs are the .vrf ingest jobs the service queued.
	jobs []*ingest.IngestJob
	// failures are one "name: reason" line per file that could not be imported.
	failures []string
	// unsupported are the dropped files whose extension the app does not take.
	unsupported []string
}

// startDropImport imports a dropped file list sequentially: JSON files are read
// and imported, .vrf files are read and queue an ingest job each. The work runs
// off the UI thread; the .vrf jobs are upserted as they start so the job
// indicator and the tray show progress immediately.
func (a *App) startDropImport(paths []string) {
	a.drop.importing = true
	jsonCount, vrfCount, unsupported := 0, 0, make([]string, 0)
	for _, path := range paths {
		switch dropFileKind(path) {
		case dropKindJSON:
			jsonCount++
		case dropKindVRF:
			vrfCount++
		default:
			unsupported = append(unsupported, filepath.Base(path))
		}
	}
	if jsonCount+vrfCount == 0 {
		a.drop.importing = false
		a.notifyError("取り込めないファイルです", dropUnsupportedDetail+": "+strings.Join(unsupported, ", "))
		return
	}
	if len(paths) > 1 {
		a.notifyInfo("取り込み中", fmt.Sprintf("%d件のファイルを順番に取り込みます", len(paths)))
	}
	// A single successful JSON drop opens the imported replay, as the picker's
	// JSON dialog does; every other outcome stays on the picker/library and the
	// library refresh shows the new rows.
	singleJSON := len(paths) == 1 && jsonCount == 1
	totalSupported := jsonCount + vrfCount
	a.fileIO = fileIOState{
		active:     true,
		filename:   filepath.Base(paths[0]),
		stage:      "accessing",
		totalBytes: -1,
		index:      1,
		totalFiles: totalSupported,
	}
	a.runAsync(func() {
		result := dropImportResult{unsupported: unsupported}
		idx := 0
		for _, path := range paths {
			name := filepath.Base(path)
			kind := dropFileKind(path)
			if kind == "" {
				continue
			}
			idx++
			onProg := func(stage string, readBytes, totalBytes int64) {
				a.setFileIOProgress(name, stage, readBytes, totalBytes, idx, totalSupported)
			}
			switch kind {
			case dropKindJSON:
				summary, err := a.importJSONPathWithProgress(path, onProg)
				if err != nil {
					result.failures = append(result.failures, err.Error())
					continue
				}
				result.imported = append(result.imported, summary)
			case dropKindVRF:
				job, err := a.importVRFPathWithProgress(path, onProg)
				if err != nil {
					result.failures = append(result.failures, err.Error())
					continue
				}
				result.jobs = append(result.jobs, job)
				a.deferToUI(func() {
					a.upsertJob(job)
					a.picker.notice = fmt.Sprintf(".vrf の解析を開始しました: %s", name)
					a.notifyInfo(".vrf の解析を開始しました: "+name, "")
				})
			}
		}
		a.deferToUI(func() { a.finishDropImport(result, singleJSON) })
	})
}

// finishDropImport applies a drop's import result: it reports the outcome with a
// toast (and the library screen's message line when the picker is closed),
// refreshes the library, asks for a job poll when .vrf jobs started, and opens
// the single successfully imported JSON replay.
func (a *App) finishDropImport(result dropImportResult, singleJSON bool) {
	a.drop.importing = false
	a.fileIO.active = false
	if len(result.jobs) > 0 {
		// Poll at once so the queued .vrf jobs' progress follows.
		a.jobsAt = time.Time{}
		a.jobsForce = true
	}
	failures := append([]string(nil), result.failures...)
	if len(result.unsupported) > 0 {
		failures = append(failures, dropUnsupportedDetail+": "+strings.Join(result.unsupported, ", "))
	}
	if len(failures) > 0 {
		detail := strings.Join(failures, " / ")
		a.notifyError(fmt.Sprintf("%d件のファイルを取り込めませんでした", len(failures)), detail)
		if !a.picker.open {
			// The toast is transient; keep the failure readable on the screen
			// the user is on, as the JSON dialog's drop-in path does.
			a.errMsg = fmt.Sprintf("%d件のファイルを取り込めませんでした: %s", len(failures), detail)
		}
	}
	if len(result.imported) == 0 && len(result.jobs) == 0 {
		return
	}
	a.pendingReload = true
	if singleJSON && len(failures) == 0 && len(result.imported) == 1 {
		item := result.imported[0]
		a.picker.open = false
		a.pickerDismissed()
		a.pendingOpen = item.ID
		a.notifySuccess("JSON を取り込みました", listTitle(item))
		return
	}
	if n := len(result.imported); n > 0 {
		a.notifySuccess(fmt.Sprintf("%d件のファイルを取り込みました", n), "")
	}
}

// acceptNativeDrop handles a Window.OnFileDrop event: the fallback for a native
// drop the view's root drop target did not take. Window.OnFileDrop runs on the
// UI thread, and queueDroppedFiles dedupes it against the view's own report.
func (a *App) acceptNativeDrop(paths []string) {
	a.queueDroppedFiles(paths)
}

// attachFileDrop registers the window's file-drop fallback. The view's root drop
// target normally takes every dropped file (window-wide), so this only fires for
// a drop MyGo's ui layer did not accept (for example before the first frame, or
// while a native page owns the pointer).
func (a *App) attachFileDrop(win *mygo.Window) {
	if win == nil {
		return
	}
	win.OnFileDrop(func(e *mygo.FileDropEvent) {
		if e == nil {
			return
		}
		a.acceptNativeDrop(e.Paths)
	})
}

// dropHint is the full-window overlay while files hover: a dimmed wash and a
// centered card naming the accepted formats. It is built into MyGo's overlay
// layer — above the screen, the dialogs and the popovers — and is pass-through,
// so a drag never blocks the pointer's own handling.
func (a *App) dropHint(c *ui.Context) {
	if !a.drop.over {
		return
	}
	t := a.theme
	ui.Overlay(c, func() {
		ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(8, 6, 15, 0.62)).PassThrough().
			Center().Children(func() {
			ui.Column(c).AlignItems(ui.Center).Gap(spaceXS).Padding(spaceL).Radius(12).
				MaxWidth(560).Background(ui.Hex(colorBGPanel)).
				Border(2, ui.Hex(colorAccent).Alpha(0.85)).
				Children(func() {
					ui.Text(c, dropHintTitle).FontSize(fontSizeHeading).Bold().TextColor(t.Text)
					ui.Text(c, dropHintDetail).FontSize(fontSizeMeta).TextColor(t.TextMuted)
				})
		})
	})
}
