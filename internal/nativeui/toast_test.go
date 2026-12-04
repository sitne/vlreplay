package nativeui

// Tests for the app's toast notifications (docs/native-parity-audit.md NTF-1,
// NTF-2): the queue's dedupe/coalescing and its three-notice cap, the rendering
// of each kind, and the call sites the milestone asks for — job completion and
// failure, import results, a started .vrf parse, rename/delete/copy, export
// finish/failure/cancel, a failed library reload, a failed replay open and the
// persistence failures.
//
// The rendering assertions use a real App over a throwaway library
// (newPickerHarness) and a ui.Tester, so the toast path through View, MyGo's
// toast manager and the app's viewport is the production one.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
)

// countRenderedTexts counts the rendered labels that start with want, so a test
// can promise a notice showed exactly once (or that MyGo's three-notice limit
// held). A prefix keeps a notice's own detail suffix countable while excluding
// the library screen's asset error, which merely contains a notice's words.
func countRenderedTexts(tt *ui.Tester, want string) int {
	n := 0
	for _, text := range tt.Texts() {
		if strings.HasPrefix(text, want) {
			n++
		}
	}
	return n
}

// queuedToasts returns the notices waiting for the next frame.
func queuedToasts(a *App) []pendingToast {
	a.toasts.mu.Lock()
	defer a.toasts.mu.Unlock()
	return append([]pendingToast(nil), a.toasts.pending...)
}

// TestToastQueueDedupesCoalescesAndCaps checks the queue itself: an identical
// notice inside the dedupe window is dropped, notifyOnce's key holds until it is
// cleared, and no more than three notices wait for one frame (MyGo shows three).
func TestToastQueueDedupesCoalescesAndCaps(t *testing.T) {
	a := &App{theme: newTheme()}

	a.notifyError("同じ失敗", "詳細")
	a.notifyError("同じ失敗", "詳細")
	if got := len(queuedToasts(a)); got != 1 {
		t.Fatalf("the same error queued %d notices, want 1", got)
	}
	if got := queuedToasts(a)[0].kind; got != toastError {
		t.Errorf("notice kind = %q, want %q", got, toastError)
	}
	if got := queuedToasts(a)[0].timeout; got != toastErrorTimeout {
		t.Errorf("an error's timeout = %v, want %v", got, toastErrorTimeout)
	}

	// Once-keyed notices: the second is dropped until the key is cleared.
	a = &App{theme: newTheme()}
	a.notifyOnce(toastError, "state-save", "一度だけ", "")
	a.notifyOnce(toastError, "state-save", "一度だけ", "")
	if got := len(queuedToasts(a)); got != 1 {
		t.Fatalf("a notifyOnce key queued %d notices, want 1", got)
	}
	a.clearNotifyOnce("state-save")
	a.notifyOnce(toastError, "state-save", "一度だけ", "")
	if got := len(queuedToasts(a)); got != 2 {
		t.Fatalf("after clearNotifyOnce the key queued %d notices in total, want 2", got)
	}

	// The queue keeps the newest three, the ones MyGo can show.
	a = &App{theme: newTheme()}
	for i := 0; i < 5; i++ {
		a.notifyInfo(fmt.Sprintf("通知%d", i), "")
	}
	pending := queuedToasts(a)
	if len(pending) != maxPendingToasts {
		t.Fatalf("queue holds %d notices, want %d", len(pending), maxPendingToasts)
	}
	for i, want := range []string{"通知2", "通知3", "通知4"} {
		if pending[i].title != want {
			t.Errorf("queue[%d] = %q, want %q", i, pending[i].title, want)
		}
	}
}

// TestToastRendersEachKind checks a success, error, warning and info notice all
// show their title and description through the app's viewport, once each.
func TestToastRendersEachKind(t *testing.T) {
	h := newPickerHarness(t)
	tt := ui.NewTester(h.app.View, 1100, 780)

	h.app.notifySuccess("成功しました", "成功の説明")
	h.app.notifyError("失敗しました", "失敗の説明")
	tt.Frame()
	for _, want := range []string{"成功しました", "成功の説明", "失敗しました", "失敗の説明"} {
		if got := countRenderedTexts(tt, want); got != 1 {
			t.Errorf("the notice %q renders %d times, want 1; texts: %q", want, got, tt.Texts())
		}
	}
	maybeCapturePicker(t, "toasts-1100x780.png", tt.Image())
	// Their kinds have different durations: five seconds on the clock retires
	// the success (four seconds), while the error (six) stays.
	tt.Advance(5 * time.Second)
	tt.Frame()
	if tt.HasText("成功しました") {
		t.Errorf("the success notice outlived its four seconds; texts: %q", tt.Texts())
	}
	if !tt.HasText("失敗しました") {
		t.Errorf("the error notice is gone after five seconds; texts: %q", tt.Texts())
	}

	h2 := newPickerHarness(t)
	tt2 := ui.NewTester(h2.app.View, 1100, 780)
	h2.app.notifyWarning("警告です", "")
	h2.app.notifyInfo("お知らせです", "")
	tt2.Frame()
	for _, want := range []string{"警告です", "お知らせです"} {
		if !tt2.HasText(want) {
			t.Errorf("the notice %q is not rendered; texts: %q", want, tt2.Texts())
		}
	}
}

// TestToastShowsOverAnOpenDialog checks flushToasts runs and the viewport paints
// while a modal dialog is open, which is where an asynchronous result (a job
// finishing while the user reads the import tab) has to be visible.
func TestToastShowsOverAnOpenDialog(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.openPicker("ライブラリ")
	h.app.notifyInfo("ダイアログ上の通知", "取り込みの結果です")
	tt.Frame()
	if !h.app.picker.open {
		t.Fatal("the picker closed")
	}
	for _, want := range []string{"ダイアログ上の通知", "取り込みの結果です"} {
		if !tt.HasText(want) {
			t.Errorf("the notice %q is not rendered over the dialog; texts: %q", want, tt.Texts())
		}
	}
}

// TestToastShowsAtMostThree checks MyGo's three-at-a-time limit through the app:
// the newest three of a burst show, and the older ones never do.
func TestToastShowsAtMostThree(t *testing.T) {
	h := newPickerHarness(t)
	tt := ui.NewTester(h.app.View, 1100, 780)
	for i := 0; i < 5; i++ {
		h.app.notifyInfo(fmt.Sprintf("一斉通知%d", i), "")
	}
	tt.Frame()
	if got := countRenderedTexts(tt, "一斉通知"); got != 3 {
		t.Fatalf("%d notices show, want MyGo's 3; texts: %q", got, tt.Texts())
	}
	for _, hidden := range []string{"一斉通知0", "一斉通知1"} {
		if tt.HasText(hidden) {
			t.Errorf("the oldest notice %q shows past the limit", hidden)
		}
	}
	if !tt.HasText("一斉通知4") {
		t.Errorf("the newest notice is missing; texts: %q", tt.Texts())
	}
}

// TestToastIsNotDismissedByEscape checks an Escape that closes nothing on the
// library screen does not also close a toast: toasts are not part of the Esc
// layer order (the screen, then a dialog, then the map's own layers).
func TestToastIsNotDismissedByEscape(t *testing.T) {
	h := newPickerHarness(t)
	tt := ui.NewTester(h.app.View, 1100, 780)
	h.app.notifyInfo("Esc で消えないでください", "")
	tt.Frame()
	if !tt.HasText("Esc で消えないでください") {
		t.Fatalf("the notice did not show; texts: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !tt.HasText("Esc で消えないでください") {
		t.Errorf("Escape closed the toast; texts: %q", tt.Texts())
	}
}

// TestToastOnJobTransitions checks the ingest job call sites: a poll that moves a
// job to completed or failed raises one toast per transition, and the same
// snapshot polled again does not repeat it — the failure that would otherwise
// nag four times a second.
func TestToastOnJobTransitions(t *testing.T) {
	h := newPickerHarness(t)
	tt := ui.NewTester(h.app.View, 1100, 780)
	running := ingest.IngestJob{
		JobID:   "job-done",
		Kind:    "v2t",
		Status:  ingestStatusRunning,
		Title:   "VCT 決勝",
		Message: "処理中...",
	}
	h.installJobs(running)
	completed := running
	completed.Status = ingestStatusCompleted
	completed.Progress = 1
	completed.ReplayID = pickerTestLotus
	h.app.applyJobList([]ingest.IngestJob{completed})
	tt.Frame()
	if got := countRenderedTexts(tt, "取り込みが完了しました"); got != 1 {
		t.Fatalf("%d completion notices show, want 1; texts: %q", got, tt.Texts())
	}
	if !tt.HasText("VCT 決勝") {
		t.Errorf("the completion notice does not name the job; texts: %q", tt.Texts())
	}
	// The next poll reports the same status: no second notice.
	h.app.applyJobList([]ingest.IngestJob{completed})
	tt.Frame()
	if got := countRenderedTexts(tt, "取り込みが完了しました"); got != 1 {
		t.Errorf("%d completion notices after a repeated poll, want 1; texts: %q", got, tt.Texts())
	}

	// A failure is announced once with its detail.
	h.installJobs(ingest.IngestJob{
		JobID: "job-failed", Kind: "v2t", Status: ingestStatusRunning, Title: "VOD 抽出",
	})
	failed := ingest.IngestJob{
		JobID:  "job-failed",
		Kind:   "v2t",
		Status: ingestStatusFailed,
		Title:  "VOD 抽出",
		Error:  "VOD の取得に失敗しました",
	}
	h.app.applyJobList([]ingest.IngestJob{failed})
	tt.Frame()
	if got := countRenderedTexts(tt, "取り込みに失敗しました"); got != 1 {
		t.Fatalf("%d failure notices show, want 1; texts: %q", got, tt.Texts())
	}
	if !tt.HasText("VOD の取得に失敗しました") {
		t.Errorf("the failure notice does not carry the error; texts: %q", tt.Texts())
	}
	h.app.applyJobList([]ingest.IngestJob{failed})
	tt.Frame()
	if got := countRenderedTexts(tt, "取り込みに失敗しました"); got != 1 {
		t.Errorf("%d failure notices after a repeated poll, want 1; texts: %q", got, tt.Texts())
	}
}

// TestToastOnPickerActions checks the rename, delete and copy call sites render
// their Japanese notices.
func TestToastOnPickerActions(t *testing.T) {
	// Copy: the row's button.
	h := newPickerHarness(t)
	tt := h.filterTo("lotus")
	if err := tt.Click("IDをコピー"); err != nil {
		t.Fatalf("click IDをコピー: %v", err)
	}
	tt.Frame()
	if !tt.HasText("IDをコピーしました") {
		t.Errorf("the copy notice is missing; texts: %q", tt.Texts())
	}
	if !tt.HasText(pickerTestLotus) {
		t.Errorf("the copy notice does not name the replay; texts: %q", tt.Texts())
	}

	// Rename: the deferred operation applies at the start of a frame.
	h = newPickerHarness(t)
	tt = ui.NewTester(h.app.View, 1100, 780)
	h.app.picker.pendingRename = &pickerRename{id: pickerTestLotus, title: "大会リプレイ"}
	tt.Frame()
	if !tt.HasText("名前を変更しました") {
		t.Errorf("the rename notice is missing; texts: %q", tt.Texts())
	}
	if !tt.HasText("大会リプレイ") {
		t.Errorf("the rename notice does not name the new title; texts: %q", tt.Texts())
	}

	// Delete: the two-step confirmation's final click.
	h = newPickerHarness(t)
	tt = h.filterTo("lotus")
	if err := tt.Click("削除"); err != nil {
		t.Fatalf("click 削除: %v", err)
	}
	tt.Frame()
	if err := tt.Click("削除する"); err != nil {
		t.Fatalf("click 削除する: %v", err)
	}
	tt.Frame()
	if !tt.HasText("リプレイを削除しました") {
		t.Errorf("the delete notice is missing; texts: %q", tt.Texts())
	}
}

// TestToastOnImportResults checks the JSON import success and failure call sites
// and the .vrf upload's queued notice.
func TestToastOnImportResults(t *testing.T) {
	// A successful JSON import.
	h := newPickerHarness(t)
	h.height = 1400
	path := filepath.Join(t.TempDir(), "import-ok.json")
	if err := os.WriteFile(path, []byte(v2tReplayJSON("split", "Imported", 3, 40_000)), 0o644); err != nil {
		t.Fatalf("write import fixture: %v", err)
	}
	h.dialogPaths = []string{path}
	tt := h.openPicker("取り込み")
	if err := tt.Click("JSON ファイルを選択…"); err != nil {
		t.Fatalf("click JSON ファイルを選択…: %v", err)
	}
	tt.Frame()
	if !tt.HasText("1件の JSON を取り込みました") {
		t.Errorf("the import success notice is missing; texts: %q", tt.Texts())
	}

	// A failed JSON import.
	h = newPickerHarness(t)
	h.height = 1400
	badPath := filepath.Join(t.TempDir(), "import-bad.json")
	if err := os.WriteFile(badPath, []byte("not a replay"), 0o644); err != nil {
		t.Fatalf("write bad fixture: %v", err)
	}
	h.dialogPaths = []string{badPath}
	tt = h.openPicker("取り込み")
	if err := tt.Click("JSON ファイルを選択…"); err != nil {
		t.Fatalf("click JSON ファイルを選択…: %v", err)
	}
	tt.Frame()
	if !tt.HasText("1件の JSON を取り込めませんでした") {
		t.Errorf("the import failure notice is missing; texts: %q", tt.Texts())
	}

	// A queued .vrf upload.
	h = newPickerHarness(t)
	h.height = 1400
	vrfPath := filepath.Join(t.TempDir(), "upload.vrf")
	if err := os.WriteFile(vrfPath, []byte("pretend this is a replay"), 0o644); err != nil {
		t.Fatalf("write .vrf fixture: %v", err)
	}
	h.dialogPaths = []string{vrfPath}
	h.app.api.importVRF = func(filename, contentBase64 string) (*ingest.IngestJob, error) {
		return queuedJob("vrf-toast", "vrf"), nil
	}
	tt = h.openPicker("取り込み")
	if err := tt.Click(".vrf ファイルを選択…"); err != nil {
		t.Fatalf("click .vrf ファイルを選択…: %v", err)
	}
	tt.Frame()
	if !tt.HasText(".vrf の解析を開始しました: upload.vrf") {
		t.Errorf("the .vrf queued notice is missing; texts: %q", tt.Texts())
	}
}

// TestToastOnExportOutcomes checks the export call sites: a finished MP4, the
// encoder's failure and a cancelled run.
func TestToastOnExportOutcomes(t *testing.T) {
	h := newPickerHarness(t)
	tt := ui.NewTester(h.app.View, 1100, 780)

	h.app.applyExportEvent(exportEvent{
		kind: exportEventFinished, name: "lotus-ハイライト.mp4", path: "/tmp/lotus-ハイライト.mp4",
	})
	tt.Frame()
	if !tt.HasText("書き出しが完了しました: lotus-ハイライト.mp4") {
		t.Errorf("the export completion notice is missing; texts: %q", tt.Texts())
	}

	h.app.applyExportEvent(exportEvent{kind: exportEventFailed, err: "ffmpeg が失敗しました"})
	tt.Frame()
	if !tt.HasText("書き出しに失敗しました") || !tt.HasText("ffmpeg が失敗しました") {
		t.Errorf("the export failure notice is missing; texts: %q", tt.Texts())
	}

	h.app.applyExportEvent(exportEvent{kind: exportEventCancelled})
	tt.Frame()
	if !tt.HasText("書き出しをキャンセルしました") {
		t.Errorf("the export cancel notice is missing; texts: %q", tt.Texts())
	}
}

// TestToastOnReloadFailure checks a failed library reload is reported both
// inline and as a notice, since the 再読込 button may have been pressed on the
// replay screen's picker where the library line is not visible.
func TestToastOnReloadFailure(t *testing.T) {
	h := newPickerHarness(t)
	h.app.api.listReplays = func() ([]library.ReplaySummary, error) {
		return nil, errors.New("ライブラリの場所が読めません")
	}
	tt := ui.NewTester(h.app.View, 1100, 780)
	h.app.Reload()
	tt.Frame()
	if !tt.HasText("ライブラリの読み込みに失敗しました") {
		t.Errorf("the reload failure notice is missing; texts: %q", tt.Texts())
	}
	if !tt.HasText("ライブラリの場所が読めません") {
		t.Errorf("the reload failure notice does not carry the reason; texts: %q", tt.Texts())
	}
}

// TestToastOnOpenFailure checks a replay that cannot be read reports the failure
// as a notice and leaves the library screen showing.
func TestToastOnOpenFailure(t *testing.T) {
	h := newPickerHarness(t)
	h.app.api.loadReplay = func(id string) (*library.LoadedReplay, error) {
		return nil, errors.New("payload が壊れています")
	}
	tt := ui.NewTester(h.app.View, 1100, 780)
	// The UI path: openReplayAsync reports its own failure through openFailed.
	h.app.openReplayAsync(pickerTestLotus)
	tt.Frame()
	if !tt.HasText("リプレイを開けませんでした") || !tt.HasText("payload が壊れています") {
		t.Errorf("the open failure notice is missing; texts: %q", tt.Texts())
	}
	if h.app.screen != screenLibrary {
		t.Errorf("screen = %v after a failed open, want the library", h.app.screen)
	}
}

// TestToastOnMissingDeepLink checks BOOT-3: a replay id that is not in the
// library — the native counterpart of the WebView's stale deep link — warns and
// opens the picker on its library tab.
func TestToastOnMissingDeepLink(t *testing.T) {
	h := newPickerHarness(t)
	tt := ui.NewTester(h.app.View, 1100, 780)
	h.app.openReplayAsync("deleted-replay-id")
	tt.Frame()
	if !tt.HasText("指定されたリプレイが見つかりません") {
		t.Errorf("the missing-replay warning is missing; texts: %q", tt.Texts())
	}
	if !h.app.picker.open || h.app.picker.tab != pickerTabLibrary {
		t.Errorf("the picker did not open on the library tab (open=%v tab=%d)",
			h.app.picker.open, h.app.picker.tab)
	}
	if !tt.HasText("統合リプレイライブラリ") {
		t.Errorf("the picker is not rendered; texts: %q", tt.Texts())
	}
}

// TestToastOnPersistenceFailures makes the session file unreadable and
// unwritable and the app state unwritable, so every save fails: the open still
// succeeds (a broken session file must not keep a replay from opening), and the
// failures surface as notices — once each, not once per change.
func TestToastOnPersistenceFailures(t *testing.T) {
	h := newPickerHarness(t)
	// A session path that is a directory fails the read and the atomic rename
	// the write ends with.
	sessionsDir := filepath.Join(h.paths.DataDir, "sessions")
	if err := os.MkdirAll(sessionsDir, 0o755); err != nil {
		t.Fatalf("create sessions dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(sessionsDir, pickerTestLotus+".json"), 0o755); err != nil {
		t.Fatalf("create the blocked session path: %v", err)
	}
	// The app state under a path that cannot be a directory fails its save.
	blocked := filepath.Join(t.TempDir(), "data-is-a-file")
	if err := os.WriteFile(blocked, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("write the blocked data path: %v", err)
	}
	h.app.paths.DataDir = blocked
	if err := h.app.Open(pickerTestLotus); err != nil {
		t.Fatalf("Open: %v", err)
	}
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	for _, want := range []string{
		"セッションの読み込みに失敗しました", // the open's session read
		"設定を保存できませんでした",     // recordReplayOpened's app-state save
	} {
		if !tt.HasText(want) {
			t.Errorf("the persistence notice %q is missing; texts: %q", want, tt.Texts())
		}
	}
	// A second failed save must not raise a second toast: the keyed notice
	// stays quiet until a save succeeds.
	h.app.saveNativeState()
	tt.Frame()
	if got := countRenderedTexts(tt, "設定を保存できませんでした"); got != 1 {
		t.Errorf("%d app-state notices after a second failure, want 1; texts: %q", got, tt.Texts())
	}
	// The session write failure is its own notice.
	h.app.saveSession(h.app.rep)
	tt.Frame()
	if !tt.HasText("セッションの保存に失敗しました") {
		t.Errorf("the session save notice is missing; texts: %q", tt.Texts())
	}
}

// TestToastOnCorruptNativeState checks the startup state-read failure is
// reported once the window first draws, since New runs before the window exists.
func TestToastOnCorruptNativeState(t *testing.T) {
	paths := testPaths(t)
	if err := os.MkdirAll(paths.DataDir, 0o755); err != nil {
		t.Fatalf("create data dir: %v", err)
	}
	statePath := filepath.Join(paths.DataDir, nativeStateFilename)
	if err := os.WriteFile(statePath, []byte("{ this is not json"), 0o644); err != nil {
		t.Fatalf("write corrupt state: %v", err)
	}
	a := New(paths)
	tt := ui.NewTester(a.View, 1100, 780)
	if !tt.HasText("アプリ状態のファイルが壊れています") {
		t.Errorf("the corrupt-state notice is missing; texts: %q", tt.Texts())
	}
}
