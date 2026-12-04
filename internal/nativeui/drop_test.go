package nativeui

// Tests for the window-wide drag-and-drop import (docs/native-parity-audit.md
// PICK-19): a fake OS drop through the tester (Tester.DropFiles), the JSON and
// .vrf import paths, multi-file ordering, the unsupported-file error, the drop
// hint overlay, the native Window.OnFileDrop fallback handler and the guard
// against importing the same drop twice.
//
// The tests build the real App over a throwaway library (newPickerHarness) and
// drive the real View through ui.NewTester, so the root element really takes the
// drop (ui/drop.go) and the results go through the replay service. Background
// work runs synchronously (runBackground), so every step is deterministic; the
// import result still lands through deferToUI, i.e. on a later frame.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
)

// writeDropTestFile writes data to name in a temp directory and returns its
// path, as a file dragged from Explorer would have.
func writeDropTestFile(t *testing.T, name, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// dropTestJSONFile writes a minimal v2t replay JSON named name and returns its
// path.
func dropTestJSONFile(t *testing.T, name, mapName string) string {
	t.Helper()
	return writeDropTestFile(t, name, v2tReplayJSON(mapName, "Dropped", 4, 60_000))
}

// newDropTester builds the library screen's tester and settles its first frame.
func newDropTester(h *pickerHarness) *ui.Tester {
	h.t.Helper()
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	return tt
}

// dropAndSettle drops paths on the window and settles the frames the deferred
// import needs: the drop frame queues it, the next frame starts it, and two more
// frames apply its result and the deferred open/reload.
func dropAndSettle(t *testing.T, tt *ui.Tester, paths ...string) bool {
	t.Helper()
	taken := tt.DropFiles(550, 390, paths...)
	for i := 0; i < 4; i++ {
		tt.Frame()
	}
	return taken
}

// libraryIDs is the set of the library's replay ids, for finding the replay a
// drop imported.
func libraryIDs(a *App) map[string]bool {
	ids := make(map[string]bool, len(a.items))
	for i := range a.items {
		ids[a.items[i].ID] = true
	}
	return ids
}

// TestDropJSONImportsAndOpensReplay drops one replay JSON on the window: the
// root element takes it, the service imports it, the library refreshes, a
// success toast shows and the imported replay opens (the single-JSON contract).
func TestDropJSONImportsAndOpensReplay(t *testing.T) {
	h := newPickerHarness(t)
	path := dropTestJSONFile(t, "dropped-lotus.json", "lotus")
	before := libraryIDs(h.app)
	tt := newDropTester(h)

	if !dropAndSettle(t, tt, path) {
		t.Fatalf("the window did not take the dropped file; texts: %q", tt.Texts())
	}
	var imported string
	for id := range libraryIDs(h.app) {
		if !before[id] {
			imported = id
			break
		}
	}
	if imported == "" {
		t.Fatalf("the dropped JSON is not in the library (%v); texts: %q", h.app.itemIDs(), tt.Texts())
	}
	if h.app.rep == nil || h.app.rep.id != imported {
		t.Fatalf("replay = %+v after the drop, want the imported %q", h.app.rep, imported)
	}
	if h.app.screen != screenReplay {
		t.Errorf("screen = %v after the single JSON drop, want the replay", h.app.screen)
	}
	if got := countRenderedTexts(tt, "JSON を取り込みました"); got != 1 {
		t.Errorf("the import success toast renders %d times, want 1; texts: %q", got, tt.Texts())
	}
	if h.app.drop.importing || len(h.app.drop.pending) > 0 {
		t.Errorf("drop state after the import = %+v, want idle", h.app.drop)
	}
}

// TestDropVRFQueuesIngestJob drops a .vrf: it uploads through the picker's .vrf
// path and the job shows up in the library's ingest plumbing with a notice.
func TestDropVRFQueuesIngestJob(t *testing.T) {
	h := newPickerHarness(t)
	path := writeDropTestFile(t, "match.vrf", "fake vrf bytes")
	var calls int
	var uploadedName string
	h.app.api.importVRF = func(filename, contentBase64 string) (*ingest.IngestJob, error) {
		calls++
		uploadedName = filename
		if contentBase64 == "" {
			t.Error("the .vrf content was not uploaded base64-encoded")
		}
		return &ingest.IngestJob{
			JobID: "vrf_dropped", Kind: "vrf", Status: ingestStatusQueued,
			Progress: 0.01, Title: "Dropped VRF", Message: "登録しました",
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		}, nil
	}
	tt := newDropTester(h)

	if !dropAndSettle(t, tt, path) {
		t.Fatalf("the window did not take the dropped .vrf; texts: %q", tt.Texts())
	}
	if calls != 1 || uploadedName != "match.vrf" {
		t.Fatalf("importVRF called %d times with %q, want once with match.vrf", calls, uploadedName)
	}
	if len(h.app.jobs) != 1 || h.app.jobs[0].JobID != "vrf_dropped" {
		t.Fatalf("jobs = %+v after the .vrf drop, want the queued job", h.app.jobs)
	}
	if h.app.rep != nil {
		t.Errorf("a .vrf drop opened a replay (%+v); it should stay on the library", h.app.rep)
	}
	if !tt.HasText("取り込み中 1件") {
		t.Errorf("the active .vrf job is not in the library's job tray; texts: %q", tt.Texts())
	}
	if got := countRenderedTexts(tt, ".vrf の解析を開始しました"); got != 1 {
		t.Errorf("the .vrf notice renders %d times, want 1; texts: %q", got, tt.Texts())
	}
}

// TestDropMultipleFilesImportsSequentially drops two JSON files: they import in
// drop order, the multi-file path does not open a replay, and the summary toast
// says how many landed.
func TestDropMultipleFilesImportsSequentially(t *testing.T) {
	h := newPickerHarness(t)
	first := dropTestJSONFile(t, "first-drop.json", "ascent")
	second := dropTestJSONFile(t, "second-drop.json", "haven")
	var order []string
	orig := h.app.api.importText
	h.app.api.importText = func(filename, rawJSON string) (library.ReplaySummary, error) {
		order = append(order, filename)
		return orig(filename, rawJSON)
	}
	tt := newDropTester(h)

	before := len(h.app.items)
	if !dropAndSettle(t, tt, first, second) {
		t.Fatalf("the window did not take the dropped files; texts: %q", tt.Texts())
	}
	if len(order) != 2 || order[0] != "first-drop.json" || order[1] != "second-drop.json" {
		t.Fatalf("import order = %v, want first-drop.json then second-drop.json", order)
	}
	if got := len(h.app.items); got != before+2 {
		t.Errorf("library has %d replays after the two-file drop, want %d", got, before+2)
	}
	if h.app.rep != nil {
		t.Errorf("a multi-file drop opened a replay (%+v); it should stay on the library", h.app.rep)
	}
	if h.app.screen != screenLibrary {
		t.Errorf("screen = %v after a multi-file drop, want the library", h.app.screen)
	}
	if !tt.HasText("2件のファイルを取り込みました") {
		t.Errorf("the multi-file summary toast is missing; texts: %q", tt.Texts())
	}
}

// TestDropUnsupportedShowsError drops a file the app does not import: an error
// toast names the accepted formats and nothing is imported.
func TestDropUnsupportedShowsError(t *testing.T) {
	h := newPickerHarness(t)
	path := writeDropTestFile(t, "notes.txt", "not a replay")
	tt := newDropTester(h)
	before := len(h.app.items)

	if !dropAndSettle(t, tt, path) {
		t.Fatalf("the window did not take the dropped file; texts: %q", tt.Texts())
	}
	if got := len(h.app.items); got != before {
		t.Errorf("library has %d replays after the unsupported drop, want %d", got, before)
	}
	if !tt.HasText("取り込めないファイルです") {
		t.Errorf("the unsupported-file error toast is missing; texts: %q", tt.Texts())
	}
	if !tt.HasText("対応形式は .json / .vrf です") {
		t.Errorf("the error does not name the accepted formats; texts: %q", tt.Texts())
	}
	if h.app.drop.importing {
		t.Error("an all-unsupported drop left the import guard set")
	}
}

// TestDropHintVisibleAndHidden renders the drop hint with the drag-over state
// on and off: the full-window overlay shows the accepted formats, above an open
// dialog too, and goes away when the files leave.
func TestDropHintVisibleAndHidden(t *testing.T) {
	h := newPickerHarness(t)
	over := true
	dialogOpen := true
	tt := ui.NewTester(func(c *ui.Context) {
		h.app.drop.over = over
		if over {
			// A dialog behind the hint, as the picker would be: the hint lives
			// in the overlay layer, so it must still cover it.
			ui.Modal(c, &dialogOpen, func() {
				ui.Text(c, "背景のダイアログ").FontSize(14).Padding(20)
			})
		}
		h.app.dropHint(c)
	}, 1100, 780)
	tt.Frame()
	if !tt.HasText(dropHintTitle) {
		t.Fatalf("the drop hint is missing while files hover; texts: %q", tt.Texts())
	}
	if !tt.HasText("背景のダイアログ") {
		t.Fatalf("the test dialog behind the hint did not build; texts: %q", tt.Texts())
	}
	if !tt.HasText(dropHintDetail) {
		t.Errorf("the drop hint detail is missing; texts: %q", tt.Texts())
	}
	// F-47: the overlay names the accepted formats only; how a multi-file drop
	// is sequenced is not explained while the files hover.
	if tt.HasText("順番に取り込みます") {
		t.Errorf("the drop hint still explains the import sequence; texts: %q", tt.Texts())
	}
	if !tt.HasText(".json / .vrf") {
		t.Errorf("the drop hint does not name the accepted formats; texts: %q", tt.Texts())
	}
	maybeCapturePicker(t, "drop-hint-1100x780.png", tt.Image())
	over = false
	tt.Frame()
	if tt.HasText(dropHintTitle) {
		t.Errorf("the drop hint stayed after the files left; texts: %q", tt.Texts())
	}
}

// TestDropHintHidesAfterDrop checks the real View's drag-over state goes away
// once a drag ends (a drop with no files ends it too), so the hint cannot stay
// stuck over the window.
func TestDropHintHidesAfterDrop(t *testing.T) {
	h := newPickerHarness(t)
	tt := newDropTester(h)
	if h.app.drop.over {
		t.Fatal("the drag-over hint state is set before any drag")
	}
	if tt.DropFiles(550, 390) {
		t.Error("the window took a drop with no files in it")
	}
	if h.app.drop.over {
		t.Error("the drag-over hint state survived the end of the drag")
	}
	if len(h.app.drop.pending) != 0 {
		t.Errorf("an empty drop queued files: %v", h.app.drop.pending)
	}
}

// TestDropNativeFallbackImports calls the Window.OnFileDrop handler the run.go
// window registers: a drop the view did not take still imports through the same
// code path.
func TestDropNativeFallbackImports(t *testing.T) {
	h := newPickerHarness(t)
	path := dropTestJSONFile(t, "native-drop.json", "split")
	before := len(h.app.items)
	tt := newDropTester(h)

	h.app.acceptNativeDrop([]string{path})
	for i := 0; i < 4; i++ {
		tt.Frame()
	}
	if got := len(h.app.items); got != before+1 {
		t.Fatalf("library has %d replays after the native drop, want %d", got, before+1)
	}
	if !tt.HasText("JSON を取り込みました") {
		t.Errorf("the native drop's success toast is missing; texts: %q", tt.Texts())
	}
}

// TestDropNoDoubleImport drops the same file twice and reports it once through
// both the view and the native fallback: the import runs exactly once, and a
// different drop while one is in flight is refused with a notice instead of
// racing it.
func TestDropNoDoubleImport(t *testing.T) {
	h := newPickerHarness(t)
	path := dropTestJSONFile(t, "once.json", "bind")
	var calls int
	orig := h.app.api.importText
	h.app.api.importText = func(filename, rawJSON string) (library.ReplaySummary, error) {
		calls++
		return orig(filename, rawJSON)
	}
	tt := newDropTester(h)

	if !tt.DropFiles(550, 390, path) {
		t.Fatalf("the window did not take the dropped file; texts: %q", tt.Texts())
	}
	// Before the deferred import has started, report the same drop the way the
	// native fallback would: it is the same path set inside the dedupe window.
	h.app.acceptNativeDrop([]string{path})
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	if calls != 1 {
		t.Fatalf("importText ran %d times for one drop, want 1", calls)
	}

	// A drop while an import is in flight does not start a second one.
	h.app.drop.importing = true
	h.app.acceptNativeDrop([]string{path})
	other := dropTestJSONFile(t, "other.json", "lotus")
	h.app.acceptNativeDrop([]string{other})
	tt.Frame()
	if len(h.app.drop.pending) != 0 {
		t.Errorf("a drop during an in-flight import was queued: %v", h.app.drop.pending)
	}
	if !tt.HasText("取り込み処理中です") {
		t.Errorf("the in-flight drop warning is missing; texts: %q", tt.Texts())
	}
	h.app.drop.importing = false
}

// TestDropWhilePickerOpen drops a replay JSON over an open dialog: the window's
// content root is an ancestor of the overlay layer the dialogs build into, so
// the whole window stays a drop zone even while the picker covers it.
func TestDropWhilePickerOpen(t *testing.T) {
	h := newPickerHarness(t)
	path := dropTestJSONFile(t, "on-dialog.json", "split")
	before := len(h.app.items)
	tt := h.openPicker("ライブラリ")
	if !tt.DropFiles(550, 390, path) {
		t.Fatalf("the window did not take a drop over the picker; texts: %q", tt.Texts())
	}
	for i := 0; i < 4; i++ {
		tt.Frame()
	}
	if got := len(h.app.items); got != before+1 {
		t.Fatalf("library has %d replays after the drop over the picker, want %d", got, before+1)
	}
	if h.app.picker.open {
		t.Error("the single JSON drop over the picker left the dialog open")
	}
}

// TestDropVRFErrorReportsFailure checks a .vrf the service rejects reports the
// per-file failure toast and does not leave the import guard set.
func TestDropVRFErrorReportsFailure(t *testing.T) {
	h := newPickerHarness(t)
	path := writeDropTestFile(t, "broken.vrf", "broken")
	h.app.api.importVRF = func(filename, contentBase64 string) (*ingest.IngestJob, error) {
		return nil, errors.New("vlrr が見つかりません")
	}
	tt := newDropTester(h)

	dropAndSettle(t, tt, path)
	if !tt.HasText("1件のファイルを取り込めませんでした") {
		t.Errorf("the .vrf failure toast is missing; texts: %q", tt.Texts())
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "vlrr が見つかりません") {
		t.Errorf("the .vrf failure detail is missing; texts: %q", tt.Texts())
	}
	if h.app.drop.importing {
		t.Error("a failed .vrf drop left the import guard set")
	}
}
