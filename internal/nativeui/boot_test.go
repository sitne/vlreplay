package nativeui

// Tests for the desktop startup boot gate (docs/native-parity-audit.md BOOT-1,
// BOOT-5): New stays synchronous and ready, the window path shows the loading
// panel while metadata + library load, a failure shows the message and 再試行
// re-runs both loads, a successful boot opens the -replay / RestoreLastReplay
// replay after it turns ready, and a -replay id the library does not hold opens
// the picker with a toast.
//
// The tests build the real App over a throwaway library (newPickerHarness) so the
// boot load, the replay open and the picker are the production ones. Background
// work is either the harness's synchronous runner (deterministic, one frame
// later) or a manual queue standing in for a slow store.

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"
)

// runBootFrames settles the frames a deferred boot result and the replay open it
// schedules need (applyBackground, then the deferred open, then the open's UI
// adoption).
func runBootFrames(tt *ui.Tester) {
	tt.Frame()
	tt.Frame()
	tt.Frame()
}

// TestNewIsSynchronousAndReady checks the contract the rest of the suite (and
// headless callers) depends on: New returns an App whose boot gate is already
// ready and whose library is loaded, and View never shows the boot panel for it.
func TestNewIsSynchronousAndReady(t *testing.T) {
	h := newPickerHarness(t)
	if h.app.boot.phase != bootReady {
		t.Fatalf("New's boot phase = %v, want ready", h.app.boot.phase)
	}
	if len(h.app.items) != 3 {
		t.Fatalf("New returned %d library items, want 3", len(h.app.items))
	}
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if tt.HasText(bootLoadingTitle) || tt.HasText(bootFailedTitle) {
		t.Errorf("the boot panel shows for a New-built app; texts: %q", tt.Texts())
	}
	if !tt.HasText(listTitle(h.findItem(pickerTestLotus))) {
		t.Errorf("the library screen is not built after New; texts: %q", tt.Texts())
	}
}

// TestBootLoadingPanelThenReady holds the boot load in a manual queue (a slow
// store), checks the loading panel covers the screen, then runs the load and
// checks the gate turns ready and the library appears.
func TestBootLoadingPanelThenReady(t *testing.T) {
	h := newPickerHarness(t)
	var queue []func()
	h.app.runBackground = func(fn func()) { queue = append(queue, fn) }
	h.app.bootLoader = func() bootData { return bootData{items: h.app.items} }
	h.app.prepareBoot(bootRequest{})
	if h.app.boot.phase != bootLoading {
		t.Fatalf("prepareBoot left phase %v, want loading", h.app.boot.phase)
	}
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if !tt.HasText(bootLoadingTitle) {
		t.Fatalf("the loading panel is not shown; texts: %q", tt.Texts())
	}
	if tt.HasText("VALORANT 2D Tactical Replay") {
		t.Errorf("the boot panel still shows the deleted English tagline; texts: %q", tt.Texts())
	}
	maybeCapturePicker(t, "boot-loading-1100x780.png", tt.Image())
	if tt.HasText("再読込") {
		t.Errorf("the library screen is built while boot is loading; texts: %q", tt.Texts())
	}
	if len(queue) != 1 {
		t.Fatalf("boot queued %d background loads, want 1", len(queue))
	}
	queue[0]()
	queue = nil
	runBootFrames(tt)
	if h.app.boot.phase != bootReady {
		t.Fatalf("phase = %v after the boot load, want ready (err %q)", h.app.boot.phase, h.app.boot.err)
	}
	if tt.HasText(bootLoadingTitle) {
		t.Errorf("the loading panel stayed after boot turned ready; texts: %q", tt.Texts())
	}
	if !tt.HasText(listTitle(h.findItem(pickerTestLotus))) {
		t.Errorf("the library is not shown after the boot load; texts: %q", tt.Texts())
	}
}

// TestBootFailureAndRetry fails the boot load, checks the failure panel with the
// error and 再試行, then retries and checks the retry re-ran the whole load
// (metadata + library) and the gate turned ready.
func TestBootFailureAndRetry(t *testing.T) {
	h := newPickerHarness(t)
	calls := 0
	h.app.bootLoader = func() bootData {
		calls++
		if calls == 1 {
			return bootData{listErr: errors.New("ライブラリストアを開けません")}
		}
		return bootData{items: h.app.items}
	}
	h.app.prepareBoot(bootRequest{})
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	tt.Frame()
	if h.app.boot.phase != bootFailed {
		t.Fatalf("phase = %v after the failed boot load, want failed", h.app.boot.phase)
	}
	for _, want := range []string{bootFailedTitle, bootFailedHint, "ライブラリストアを開けません", "再試行"} {
		if !tt.HasText(want) {
			t.Errorf("the failure panel does not show %q; texts: %q", want, tt.Texts())
		}
	}
	// F-46: the copy names an actionable cause instead of telling the user to
	// check that this very app is running.
	if tt.HasText("アプリ本体が起動しているか確認してください") {
		t.Errorf("the boot panel still shows the deleted failure hint; texts: %q", tt.Texts())
	}
	maybeCapturePicker(t, "boot-failed-1100x780.png", tt.Image())
	if h.app.boot.err == "" {
		t.Error("the boot failure panel has no error detail")
	}
	if err := tt.Click("再試行"); err != nil {
		t.Fatalf("click 再試行: %v", err)
	}
	runBootFrames(tt)
	if calls != 2 {
		t.Fatalf("再試行 ran %d boot loads in total, want 2", calls)
	}
	if h.app.boot.phase != bootReady {
		t.Fatalf("phase = %v after the retry, want ready", h.app.boot.phase)
	}
	if tt.HasText(bootFailedTitle) {
		t.Errorf("the failure panel stayed after the retry; texts: %q", tt.Texts())
	}
	if !tt.HasText(listTitle(h.findItem(pickerTestLotus))) {
		t.Errorf("the library is not shown after the retry; texts: %q", tt.Texts())
	}
}

// TestBootStartupReplayOpensAfterReady passes -replay and -t through the boot
// request and checks the replay opens only once the boot is ready, and that the
// seek is applied after its load.
func TestBootStartupReplayOpensAfterReady(t *testing.T) {
	h := newPickerHarness(t)
	h.app.prepareBoot(bootRequest{replayID: pickerTestLotus, seekMs: 30_000})
	tt := ui.NewTester(h.app.View, 1100, 780)
	runBootFrames(tt)
	if h.app.rep == nil {
		t.Fatalf("no replay opened after the boot; texts: %q", tt.Texts())
	}
	if h.app.rep.id != pickerTestLotus {
		t.Fatalf("opened %q after the boot, want %q", h.app.rep.id, pickerTestLotus)
	}
	if h.app.screen != screenReplay {
		t.Errorf("screen = %v after the startup replay opened, want the replay", h.app.screen)
	}
	if h.app.pendingSeekMs != 0 {
		t.Errorf("the -t seek is still pending after the open: %d", h.app.pendingSeekMs)
	}
	if got := h.app.rep.tMs; got != 30_000 {
		t.Errorf("playhead = %v after -t 30000, want 30000", got)
	}
}

// TestBootMissingReplayOpensPicker checks the BOOT-3 behaviour through the boot
// gate: a -replay id the library does not hold reports the failure with a toast
// and opens the picker on the library tab instead of an empty replay screen.
func TestBootMissingReplayOpensPicker(t *testing.T) {
	h := newPickerHarness(t)
	h.app.prepareBoot(bootRequest{replayID: "deleted-replay"})
	tt := ui.NewTester(h.app.View, 1100, 780)
	runBootFrames(tt)
	if h.app.rep != nil {
		t.Fatalf("a missing -replay opened %+v", h.app.rep)
	}
	if !h.app.picker.open || h.app.picker.tab != pickerTabLibrary {
		t.Fatalf("picker after the missing -replay: open=%v tab=%d, want the library tab",
			h.app.picker.open, h.app.picker.tab)
	}
	if h.app.errMsg == "" {
		t.Error("the missing -replay left no error message for the library screen")
	}
	if !tt.HasText("指定されたリプレイが見つかりません") {
		t.Errorf("the missing-replay toast is not shown; texts: %q", tt.Texts())
	}
	if h.app.boot.req != (bootRequest{}) {
		t.Errorf("the startup request was not consumed: %+v", h.app.boot.req)
	}
}

// TestBootRestoresLastReplay checks RestoreLastReplay's behaviour goes through
// the boot gate too: with no -replay, the last replay the app was showing opens
// after the boot turns ready, and a closed replay does not.
func TestBootRestoresLastReplay(t *testing.T) {
	h := newPickerHarness(t)
	h.app.lastScreen = screenReplay
	h.app.lastReplayID = pickerTestLotus
	h.app.prepareBoot(bootRequest{restore: true})
	tt := ui.NewTester(h.app.View, 1100, 780)
	runBootFrames(tt)
	if h.app.rep == nil || h.app.rep.id != pickerTestLotus {
		t.Fatalf("restore after boot opened %+v, want %q", h.app.rep, pickerTestLotus)
	}

	// The last screen was the library: nothing reopens.
	h2 := newPickerHarness(t)
	h2.app.lastScreen = screenLibrary
	h2.app.lastReplayID = pickerTestLotus
	h2.app.prepareBoot(bootRequest{restore: true})
	tt2 := ui.NewTester(h2.app.View, 1100, 780)
	runBootFrames(tt2)
	if h2.app.rep != nil {
		t.Errorf("restore after boot reopened %+v with the last screen the library", h2.app.rep)
	}
}

// TestBootGateBlocksDropUntilReady drops a file while the boot is still loading:
// it is queued and imported once the library is ready, so the boot load cannot
// wipe the newly imported row.
func TestBootGateBlocksDropUntilReady(t *testing.T) {
	h := newPickerHarness(t)
	var queue []func()
	h.app.runBackground = func(fn func()) { queue = append(queue, fn) }
	h.app.bootLoader = func() bootData { return bootData{items: h.app.items} }
	h.app.prepareBoot(bootRequest{})
	path := dropTestJSONFile(t, "during-boot.json", "ascent")
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	before := len(h.app.items)
	tt.DropFiles(550, 390, path)
	tt.Frame()
	if len(h.app.drop.pending) == 0 {
		t.Fatalf("the drop during boot was not queued; texts: %q", tt.Texts())
	}
	if got := len(h.app.items); got != before {
		t.Errorf("the drop imported %d files while boot was loading", got-before)
	}
	// Finish the boot: the queued drop now imports. The boot load was queued
	// manually; the import that follows it uses the harness's synchronous runner.
	if len(queue) != 1 {
		t.Fatalf("boot queued %d background loads, want 1", len(queue))
	}
	h.app.runBackground = func(fn func()) { fn() }
	queue[0]()
	queue = nil
	for i := 0; i < 6; i++ {
		tt.Frame()
	}
	if len(h.app.drop.pending) != 0 {
		t.Errorf("the queued drop was not applied after the boot turned ready: %v", h.app.drop.pending)
	}
	if got := len(h.app.items); got != before+1 {
		t.Errorf("library has %d replays after the queued drop, want %d", got, before+1)
	}
}

// TestBootRetryWhileRunningIsIgnored checks a second 再試行 while a load is in
// flight does not start a second one (the frame that handled the click builds
// again, so the button can be pressed twice).
func TestBootRetryWhileRunningIsIgnored(t *testing.T) {
	h := newPickerHarness(t)
	var queue []func()
	h.app.runBackground = func(fn func()) { queue = append(queue, fn) }
	h.app.bootLoader = func() bootData { return bootData{items: h.app.items} }
	h.app.prepareBoot(bootRequest{})
	if !h.app.boot.running {
		t.Fatal("boot is not marked running after prepareBoot")
	}
	h.app.retryBoot()
	if len(queue) != 1 {
		t.Fatalf("retryBoot while running queued %d loads, want the first one only", len(queue))
	}
	// Let the first load finish.
	queue[0]()
	queue = nil
	tt := ui.NewTester(h.app.View, 1100, 780)
	runBootFrames(tt)
	if h.app.boot.phase != bootReady || h.app.boot.running {
		t.Errorf("boot state after the load = %+v, want ready and idle", h.app.boot)
	}
}

// TestStartupSeekSurvivesTheBootLoad frames the app the way the real window
// does: the boot load runs on a background goroutine, so the first frames are
// painted with no open in flight yet. The -t seek belongs to the replay the
// boot gate is about to open, so it must survive those frames and land after
// the open, not be dropped as a failed startup open.
func TestStartupSeekSurvivesTheBootLoad(t *testing.T) {
	h := newPickerHarness(t)
	var queued func()
	// Hold the boot load in flight, as runBackground does until the loader
	// returns.
	h.app.runBackground = func(fn func()) { queued = fn }
	h.app.prepareBoot(bootRequest{replayID: pickerTestLotus, seekMs: 30_000})

	// One frame while the boot panel is still up.
	h.app.applyPending()
	if h.app.pendingSeekMs != 30_000 {
		t.Fatalf("the -t seek was dropped during the boot load: %d", h.app.pendingSeekMs)
	}

	// Let the load finish, then the startup open and its seek apply.
	queued()
	for i := 0; i < 8; i++ {
		h.app.applyPending()
	}
	if h.app.pendingSeekMs != 0 {
		t.Errorf("the -t seek is still pending after the open: %d", h.app.pendingSeekMs)
	}
	if h.app.rep == nil {
		t.Fatalf("no replay opened after the boot; screen = %v", h.app.screen)
	}
	if got := h.app.rep.tMs; got != 30_000 {
		t.Errorf("playhead = %v after -t 30000, want 30000", got)
	}
}
