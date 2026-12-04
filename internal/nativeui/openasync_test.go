package nativeui

// Tests for the non-blocking replay open and its loading overlay
// (docs/native-parity-audit.md BOOT-4): the UI paths start the heavy load on the
// app's background plumbing, the window keeps building the frame it is on behind
// a modal "リプレイを読み込み中…" overlay, the result is adopted exactly once and
// only on the UI thread, a double open is ignored, a superseded or cancelled
// open's result is dropped, a failure goes back to the library with a toast, and
// the synchronous Open keeps working where a test or a startup flag calls it.
//
// The tests replace App.runBackground with a capture runner, so the "background"
// load runs when the test says so instead of on a goroutine: that makes the
// frame with the overlay and the frame that adopts the result separately
// observable without any sleep.

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/library"
)

// captureRunner queues the work runAsync asks a background thread to do, so a
// test decides when it runs. It is the asynchronous counterpart of the
// pickerHarness's synchronous runBackground.
type captureRunner struct {
	work []func()
}

// run is the App.runBackground hook.
func (r *captureRunner) run(fn func()) { r.work = append(r.work, fn) }

// runAll runs the queued work in the order it was queued, as the background
// goroutines would have finished, and forgets it.
func (r *captureRunner) runAll() {
	work := r.work
	r.work = nil
	for _, fn := range work {
		fn()
	}
}

// newInteractiveHarness builds the temp-library app with the asynchronous open
// path switched on: a window is attached in the desktop app (SetWindow) and the
// background work is captured rather than run.
func newInteractiveHarness(t *testing.T) (*pickerHarness, *captureRunner) {
	t.Helper()
	h := newPickerHarness(t)
	runner := &captureRunner{}
	h.app.runBackground = runner.run
	h.app.interactive = true
	return h, runner
}

// TestLoadingOverlayWhileReplayOpens clicks a library row and checks the frame
// that handles the click shows the loading overlay while the load is only
// queued: the library screen still renders, nothing is adopted, and the overlay
// names the replay. Running the captured load and drawing one more frame adopts
// the replay and lowers the overlay.
func TestLoadingOverlayWhileReplayOpens(t *testing.T) {
	h, runner := newInteractiveHarness(t)
	tt := ui.NewTester(h.app.View, 1100, 780)
	item := h.findItem(pickerTestLotus)
	if err := tt.Click(listTitle(item)); err != nil {
		t.Fatalf("click the library row %q: %v", listTitle(item), err)
	}
	if len(runner.work) != 1 {
		t.Fatalf("%d background loads were started, want 1", len(runner.work))
	}
	if !h.app.opening.active {
		t.Fatal("the app is not in the opening state after a row click")
	}
	if h.app.opening.id != item.ID {
		t.Errorf("opening id = %q, want %q", h.app.opening.id, item.ID)
	}
	for _, want := range []string{openingTitle, openingHint, listTitle(item)} {
		if !tt.HasText(want) {
			t.Errorf("the loading overlay does not show %q; texts: %q", want, tt.Texts())
		}
	}
	// The window keeps rendering the library screen behind the overlay, and the
	// replay was not adopted before the background work ran.
	if !tt.HasText("再読込") {
		t.Errorf("the library screen is not rendered behind the overlay; texts: %q", tt.Texts())
	}
	if tt.Image() == nil {
		t.Fatal("the tester has no frame while the replay loads")
	}
	maybeCapturePicker(t, "loading-overlay-1100x780.png", tt.Image())
	if h.app.screen != screenLibrary || h.app.rep != nil {
		t.Fatalf("screen = %v, replay = %+v while the load is only queued", h.app.screen, h.app.rep)
	}

	runner.runAll()
	tt.Frame()
	if h.app.screen != screenReplay || h.app.rep == nil || h.app.rep.id != item.ID {
		t.Fatalf("screen = %v, replay = %+v after the load; want %q", h.app.screen, h.app.rep, item.ID)
	}
	if h.app.opening.active {
		t.Error("the opening state survived the adoption")
	}
	if tt.HasText(openingTitle) {
		t.Errorf("the loading overlay is still up; texts: %q", tt.Texts())
	}
	if !tt.HasText("DEF") || !tt.HasText("ATK") {
		t.Errorf("the replay screen is not rendered; texts: %q", tt.Texts())
	}
}

// TestLoadingOverlayIgnoresADoubleOpen checks the sequence guard's first rule: a
// second request for the replay already loading starts no second load.
func TestLoadingOverlayIgnoresADoubleOpen(t *testing.T) {
	h, runner := newInteractiveHarness(t)
	item := h.findItem(pickerTestLotus)
	h.app.openReplayAsync(item.ID)
	h.app.openReplayAsync(item.ID)
	if len(runner.work) != 1 {
		t.Fatalf("%d background loads for a double open, want 1", len(runner.work))
	}
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if !tt.HasText(openingTitle) {
		t.Errorf("the loading overlay is missing; texts: %q", tt.Texts())
	}
	runner.runAll()
	tt.Frame()
	if h.app.rep == nil || h.app.rep.id != item.ID {
		t.Fatalf("replay = %+v after the load, want %q", h.app.rep, item.ID)
	}
}

// TestLoadingOverlaySupersedesAnEarlierOpen checks the sequence guard's second
// rule: asking for another replay while one loads takes over, and the older
// load's result is dropped when it arrives.
func TestLoadingOverlaySupersedesAnEarlierOpen(t *testing.T) {
	h, runner := newInteractiveHarness(t)
	first := h.findItem(pickerTestHaven)
	second := h.findItem(pickerTestLotus)
	h.app.openReplayAsync(first.ID)
	h.app.openReplayAsync(second.ID)
	if len(runner.work) != 2 {
		t.Fatalf("%d background loads for two opens, want 2", len(runner.work))
	}
	if got := h.app.opening.id; got != second.ID {
		t.Errorf("opening id = %q, want the superseding %q", got, second.ID)
	}
	runner.runAll()
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if h.app.rep == nil || h.app.rep.id != second.ID {
		t.Fatalf("replay = %+v, want the superseding %q", h.app.rep, second.ID)
	}
}

// TestOpeningResultAppliesOnce checks a load's result is adopted exactly once: a
// duplicate delivery (the same deferred closure run twice, as a retried wake or a
// second window wake could) is dropped by the sequence guard instead of
// rebuilding the session under the user.
func TestOpeningResultAppliesOnce(t *testing.T) {
	h, runner := newInteractiveHarness(t)
	item := h.findItem(pickerTestLotus)
	h.app.openReplayAsync(item.ID)
	if len(runner.work) != 1 {
		t.Fatalf("%d background loads, want 1", len(runner.work))
	}
	work := runner.work[0]
	runner.work = nil
	work()
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if h.app.rep == nil || h.app.rep.id != item.ID {
		t.Fatalf("replay = %+v after the load, want %q", h.app.rep, item.ID)
	}
	adopted := h.app.rep
	// The same result again: the app must not rebuild the open session.
	work()
	tt.Frame()
	if h.app.rep != adopted {
		t.Error("a duplicated load result was adopted a second time")
	}
	if !h.app.opening.active == false {
		t.Error("the opening state came back after a duplicated result")
	}
}

// TestOpenLoadsOffTheUIThread runs a genuinely blocking loader on a real
// goroutine (the production path: no runBackground hook) and checks the window
// keeps building frames — the loading overlay and the library screen — while it
// is blocked, then adopts the replay once the loader is released.
func TestOpenLoadsOffTheUIThread(t *testing.T) {
	h := newPickerHarness(t)
	h.app.interactive = true
	realLoad := h.app.api.loadReplay
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	started := make(chan struct{}, 1)
	h.app.api.loadReplay = func(id string) (*library.LoadedReplay, error) {
		started <- struct{}{}
		<-release
		return realLoad(id)
	}
	done := make(chan struct{})
	h.app.runBackground = func(fn func()) {
		go func() {
			defer close(done)
			fn()
		}()
	}
	item := h.findItem(pickerTestLotus)
	tt := ui.NewTester(h.app.View, 1100, 780)
	h.app.openReplayAsync(item.ID)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the background loader did not start")
	}
	// The loader is blocked on another goroutine, and the UI thread still
	// builds a frame: the overlay over the library screen.
	tt.Frame()
	if !tt.HasText(openingTitle) {
		t.Errorf("the loading overlay is missing while the loader blocks; texts: %q", tt.Texts())
	}
	if !tt.HasText("再読込") {
		t.Errorf("the library screen is not rendered while the loader blocks; texts: %q", tt.Texts())
	}
	if h.app.rep != nil {
		t.Fatalf("replay = %+v before the loader finished", h.app.rep)
	}
	unblock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the background loader did not finish")
	}
	// The result is applied at the start of the next frame.
	deadline := time.Now().Add(5 * time.Second)
	for {
		tt.Frame()
		if h.app.rep != nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if h.app.rep == nil || h.app.rep.id != item.ID {
		t.Fatalf("replay = %+v after the blocked load finished, want %q", h.app.rep, item.ID)
	}
}

// TestLoadingOverlayEscapeCancels checks Escape on the overlay cancels the open:
// the overlay goes away, the app stays on the library screen, and the result of
// the load still in flight is dropped instead of replacing the screen later.
func TestLoadingOverlayEscapeCancels(t *testing.T) {
	h, runner := newInteractiveHarness(t)
	tt := ui.NewTester(h.app.View, 1100, 780)
	item := h.findItem(pickerTestLotus)
	if err := tt.Click(listTitle(item)); err != nil {
		t.Fatalf("click the library row: %v", err)
	}
	if !tt.HasText(openingTitle) {
		t.Fatalf("the loading overlay is missing; texts: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if h.app.opening.active {
		t.Fatal("Escape did not cancel the opening state")
	}
	if tt.HasText(openingTitle) {
		t.Errorf("the loading overlay survived Escape; texts: %q", tt.Texts())
	}
	runner.runAll()
	tt.Frame()
	if h.app.rep != nil || h.app.screen != screenLibrary {
		t.Fatalf("a cancelled open adopted its result: screen = %v, replay = %+v", h.app.screen, h.app.rep)
	}
	if tt.HasText("リプレイを開けませんでした") {
		t.Errorf("a cancelled open reported a failure; texts: %q", tt.Texts())
	}
	if !tt.HasText("再読込") {
		t.Errorf("the library screen did not stay; texts: %q", tt.Texts())
	}
}

// TestLoadingOverlayFailureReturnsToLibrary checks a load that fails behind the
// overlay: the app returns to the library screen with the error in its line and
// as a toast, and the overlay is gone.
func TestLoadingOverlayFailureReturnsToLibrary(t *testing.T) {
	h, runner := newInteractiveHarness(t)
	h.app.api.loadReplay = func(id string) (*library.LoadedReplay, error) {
		return nil, errors.New("バンドルが破損しています")
	}
	item := h.findItem(pickerTestLotus)
	h.app.openReplayAsync(item.ID)
	if len(runner.work) != 1 {
		t.Fatalf("%d background loads, want 1", len(runner.work))
	}
	runner.runAll()
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if h.app.screen != screenLibrary || h.app.rep != nil {
		t.Fatalf("screen = %v, replay = %+v after a failed load", h.app.screen, h.app.rep)
	}
	if h.app.errMsg == "" {
		t.Error("the failure is not in the library screen's message line")
	}
	for _, want := range []string{"リプレイを開けませんでした", "バンドルが破損しています"} {
		if !tt.HasText(want) {
			t.Errorf("the failure toast does not show %q; texts: %q", want, tt.Texts())
		}
	}
	if tt.HasText(openingTitle) {
		t.Errorf("the loading overlay survived a failed load; texts: %q", tt.Texts())
	}
}

// TestOpenStaysSynchronous checks App.Open is unchanged for tests, startup flags
// and other programmatic callers: it adopts the replay before it returns, even
// with the interactive path available, and starts no background load. A direct
// open also supersedes one in flight, so the stale result cannot take the screen.
func TestOpenStaysSynchronous(t *testing.T) {
	h, runner := newInteractiveHarness(t)
	item := h.findItem(pickerTestLotus)
	if err := h.app.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	if h.app.screen != screenReplay || h.app.rep == nil || h.app.rep.id != item.ID {
		t.Fatalf("screen = %v, replay = %+v after a synchronous Open", h.app.screen, h.app.rep)
	}
	if h.app.opening.active {
		t.Error("a synchronous Open left the opening state up")
	}
	if len(runner.work) != 0 {
		t.Errorf("a synchronous Open started %d background loads, want 0", len(runner.work))
	}

	// A direct open while an asynchronous one is in flight cancels it.
	other := h.findItem(pickerTestHaven)
	h.app.openReplayAsync(other.ID)
	if len(runner.work) != 1 {
		t.Fatalf("%d background loads after openReplayAsync, want 1", len(runner.work))
	}
	if err := h.app.Open(item.ID); err != nil {
		t.Fatalf("Open(%q) while opening another: %v", item.ID, err)
	}
	runner.runAll()
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if h.app.rep == nil || h.app.rep.id != item.ID {
		t.Fatalf("replay = %+v, the superseded load replaced the direct open", h.app.rep)
	}
}

// TestLoadingOverlayAndToastFitNarrowWindows checks the overlay and a toast are
// laid out inside the window at the shipped 960×600 floor.
func TestLoadingOverlayAndToastFitNarrowWindows(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h int
	}{
		{"960x600", 960, 600},
	} {
		t.Run(size.name, func(t *testing.T) {
			h, runner := newInteractiveHarness(t)
			item := h.findItem(pickerTestLotus)
			tt := ui.NewTester(h.app.View, size.w, size.h)
			h.app.notifyInfo("狭い画面の通知", "それでも読めること")
			h.app.openReplayAsync(item.ID)
			tt.Frame()
			for _, label := range []string{openingTitle, openingHint, "狭い画面の通知", "それでも読めること"} {
				r, ok := tt.Find(label)
				if !ok {
					t.Errorf("%s: %q is not laid out; texts: %q", size.name, label, tt.Texts())
					continue
				}
				if r.X < -1 || r.Y < -1 || r.X+r.W > float32(size.w)+1 || r.Y+r.H > float32(size.h)+1 {
					t.Errorf("%s: %q is off screen at %+v", size.name, label, r)
				}
			}
			maybeCapturePicker(t, "loading-overlay-"+size.name+".png", tt.Image())
			runner.runAll()
			tt.Frame()
			if h.app.rep == nil || h.app.rep.id != item.ID {
				t.Fatalf("%s: replay = %+v after the load", size.name, h.app.rep)
			}
		})
	}
}

// TestToastOverTheLoadingOverlay checks a notice raised while the overlay is up
// is rendered above it: the overlay is the last dialog built, and the toast
// viewport is built after it.
func TestToastOverTheLoadingOverlay(t *testing.T) {
	h, runner := newInteractiveHarness(t)
	item := h.findItem(pickerTestLotus)
	h.app.openReplayAsync(item.ID)
	h.app.notifyInfo("読み込み中の通知", "")
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if !tt.HasText(openingTitle) {
		t.Fatalf("the loading overlay is missing; texts: %q", tt.Texts())
	}
	if !tt.HasText("読み込み中の通知") {
		t.Errorf("the notice is not rendered over the overlay; texts: %q", tt.Texts())
	}
	runner.runAll()
	tt.Frame()
}

// TestOpenPanicSettlesTheOverlay checks that a panic inside a background open
// still takes the loading overlay down and returns to the library: runAsync
// recovers the panic, but the overlay only clears through finishOpening.
func TestOpenPanicSettlesTheOverlay(t *testing.T) {
	h := newPickerHarness(t)
	h.app.interactive = true
	h.app.api.loadReplay = func(string) (*library.LoadedReplay, error) {
		panic("loader exploded")
	}

	h.app.openReplayAsync(pickerTestLotus)
	if !h.app.opening.active {
		t.Fatal("the open did not raise the loading overlay")
	}

	h.app.applyPending()

	if h.app.opening.active || h.app.opening.open {
		t.Fatalf("the loading overlay survived the panic: %+v", h.app.opening)
	}
	if h.app.screen != screenLibrary {
		t.Errorf("screen = %v after a panicking open, want the library", h.app.screen)
	}
	if h.app.rep != nil {
		t.Error("a panicking open installed a replay session")
	}
}
