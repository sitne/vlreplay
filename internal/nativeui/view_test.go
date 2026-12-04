package nativeui

import (
	"image"
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/library"
)

// testPaths resolves the sibling v2t/vlrr workspaces like the app does, but with
// a throwaway data directory: a test never reads or writes the user's sessions,
// titles or native app state (which would otherwise carry an open drawer or a
// selected drawing tool from one test — or one test run — into the next).
func testPaths(t *testing.T) config.Paths {
	t.Helper()
	paths := config.Resolve("")
	paths.DataDir = t.TempDir()
	return paths
}

// newTestApp builds the real app over the sibling v2t/vlrr workspaces that
// config.Resolve finds, skipping when no replays are checked out.
func newTestApp(t *testing.T) *App {
	t.Helper()
	a := New(testPaths(t))
	if len(a.items) == 0 {
		t.Skip("no replays in the local library")
	}
	return a
}

// firstVLRR returns the first vlrr replay of the library, skipping when the
// local library has none.
func firstVLRR(t *testing.T, a *App) library.ReplaySummary {
	t.Helper()
	for _, item := range a.items {
		if item.Source == library.SourceVLRR {
			return item
		}
	}
	t.Skip("no vlrr replays in the local library")
	return library.ReplaySummary{}
}

func TestLibraryViewShowsTheList(t *testing.T) {
	a, _ := portableCorpusApp(t)
	tt := ui.NewTester(a.View, 1100, 780)
	for _, want := range []string{shellAppName, "再読込", listTitle(a.items[0])} {
		if !tt.HasText(want) {
			t.Errorf("library screen does not show %q; texts: %q", want, tt.Texts())
		}
	}
	if a.screen != screenLibrary {
		t.Fatalf("screen = %v, want the library", a.screen)
	}
}

// TestClickRowOpensVLRRReplay clicks the library row of a real vlrr replay and
// checks the replay screen opens it.
func TestClickRowOpensVLRRReplay(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	tt := ui.NewTester(a.View, 1100, 780)
	if err := tt.Click(listTitle(item)); err != nil {
		t.Fatalf("click %q: %v", listTitle(item), err)
	}
	tt.Frame() // apply the deferred screen switch
	if a.screen != screenReplay {
		t.Fatalf("screen = %v after clicking the row, want the replay", a.screen)
	}
	if a.rep == nil || a.rep.bundle == nil {
		t.Fatalf("replay session = %+v, want a loaded vlrr bundle", a.rep)
	}
	if a.rep.id != item.ID {
		t.Errorf("opened %q, want %q", a.rep.id, item.ID)
	}
	for _, want := range []string{"DEF", "ATK", "再生", "5秒戻る", "5秒進む"} {
		if !tt.HasText(want) {
			t.Errorf("replay screen does not show %q; texts: %q", want, tt.Texts())
		}
	}
}

// TestLibraryRowIsTheOnlyOpenTarget checks design audit F-52: the bottom 開く
// button, the per-row 開く › word and the "click a row" hint are gone, so the
// row itself (click, double-click or Enter) is the way in — and the row still
// carries its title as its accessible name.
func TestLibraryRowIsTheOnlyOpenTarget(t *testing.T) {
	a, _ := portableCorpusApp(t)
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	for _, gone := range []string{"開く ›", "行をクリック", "ダブルクリック / Enter"} {
		if tt.HasText(gone) {
			t.Errorf("the library still paints the deleted %q; texts: %q", gone, tt.Texts())
		}
	}
	if countText(tt, "開く") != 0 {
		t.Errorf("the library still paints the bottom 開く button; texts: %q", tt.Texts())
	}
	rowTitle := listTitle(a.items[0])
	foundRow := false
	for _, info := range tt.AccessAll() {
		if info.Name == rowTitle && (info.Role == ui.RoleListItem || info.Role == ui.RoleRow) {
			foundRow = true
			break
		}
	}
	if !foundRow {
		t.Errorf("the library row named %q is missing from the access tree", rowTitle)
	}
}

// TestV2TReplayOpensNatively checks a v2t VOD replay loads through the Go data
// layer (JSON adapter, pose tracks, WebP map art) and draws on the replay
// screen like a vlrr one.
func TestV2TReplayOpensNatively(t *testing.T) {
	a := newTestApp(t)
	var v2t *library.ReplaySummary
	for i := range a.items {
		if a.items[i].Source == library.SourceV2T {
			v2t = &a.items[i]
			break
		}
	}
	if v2t == nil {
		t.Skip("no v2t replays in the local library")
	}
	if err := a.Open(v2t.ID); err != nil {
		t.Fatalf("Open(%q): %v", v2t.ID, err)
	}
	if a.screen != screenReplay || a.rep == nil {
		t.Fatal("v2t replay did not switch to the replay screen")
	}
	if a.rep.message != "" {
		t.Fatalf("v2t replay shows message %q, want none", a.rep.message)
	}
	if a.rep.bundle == nil || len(a.rep.bundle.Rounds) == 0 {
		t.Fatalf("bundle rounds = %+v", a.rep.bundle)
	}
	if a.rep.mapAsset == nil {
		t.Fatal("v2t replay has no map asset")
	}
	if a.rep.bitmap == nil {
		t.Fatal("v2t map art (WebP) did not decode")
	}
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	if a.rep.poses == nil || len(a.rep.poses) < 10 {
		t.Fatalf("poses = %v", a.rep.poses)
	}
	if st := a.rep.bundle.FrameStateAt(int64(a.rep.clock.T())); st == nil {
		t.Fatal("FrameStateAt returned nil")
	}
	if !tt.HasText("1 / ") {
		t.Errorf("replay screen does not show the round label; texts: %q", tt.Texts())
	}
	if !tt.HasText("ATK") {
		t.Errorf("replay screen does not show the score; texts: %q", tt.Texts())
	}
}

// TestV2TReplayBuildsPlayerSlots checks the roster maps onto the ten slots.
func TestV2TReplayBuildsPlayerSlots(t *testing.T) {
	a := newTestApp(t)
	var v2t *library.ReplaySummary
	for i := range a.items {
		if a.items[i].Source == library.SourceV2T {
			v2t = &a.items[i]
			break
		}
	}
	if v2t == nil {
		t.Skip("no v2t replays in the local library")
	}
	if err := a.Open(v2t.ID); err != nil {
		t.Fatalf("Open(%q): %v", v2t.ID, err)
	}
	seen := 0
	for slot := 0; slot < len(a.rep.playerAt); slot++ {
		if a.rep.playerAt[slot] != nil {
			seen++
		}
	}
	if seen != 10 {
		t.Fatalf("playerAt slots = %d, want 10", seen)
	}
}

// TestPlaybackKeyboard exercises Space, ←/→ and Escape on the replay screen.
func TestPlaybackKeyboard(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1100, 780)
	if a.rep.clock.isPlaying() {
		t.Fatal("a freshly opened replay should be paused")
	}

	tt.Key(0, ui.KeySpace)
	if !a.rep.clock.isPlaying() {
		t.Fatal("Space did not start playback")
	}
	if !tt.HasText("一時停止") {
		t.Errorf("play button does not read 一時停止; texts: %q", tt.Texts())
	}
	// While playing, the window asks for animation frames and the position
	// follows the wall clock: two seconds of frames move the replay two
	// seconds on.
	paused := snapshot(tt.Image())
	tt.Advance(2 * time.Second)
	if got := a.rep.clock.T(); got < 1850 || got > 2150 {
		t.Errorf("playback advanced to %v ms after two seconds, want about 2000", got)
	}
	if paused != nil && string(paused) == string(snapshot(tt.Image())) {
		t.Error("the frame did not change while playing")
	}

	before := a.rep.clock.T()
	tt.Key(0, ui.KeyRight)
	after := a.rep.clock.T()
	if after < before+seekStepMs-1 {
		t.Errorf("→ moved %v ms, want about %v", after-before, seekStepMs)
	}
	tt.Key(0, ui.KeyLeft)
	if got := a.rep.clock.T(); got < before-1 || got > before+1 {
		t.Errorf("← moved to %v, want back to %v", got, before)
	}

	tt.Key(0, ui.KeySpace)
	if a.rep.clock.isPlaying() {
		t.Fatal("Space did not pause playback")
	}
	if !tt.HasText("再生") {
		t.Errorf("play button does not read 再生; texts: %q", tt.Texts())
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.screen != screenLibrary {
		t.Fatalf("screen = %v after Escape, want the library", a.screen)
	}
	if !tt.HasText("再読込") {
		t.Errorf("library screen did not return; texts: %q", tt.Texts())
	}
}

// TestReplayScreenDrawsTheMap checks the canvas draws the minimap and the
// player dots, and that seeking to another time changes what it draws.
//
// A capture path in V2T_NATIVE_CAPTURE writes the frame there as a PNG, for a
// human to look at: the test itself only checks the pixels are not blank.
func TestReplayScreenDrawsTheMap(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	if a.rep.bitmap == nil {
		t.Fatalf("no minimap bitmap decoded for %q (map %q)", item.ID, a.rep.mapName)
	}
	tt := ui.NewTester(a.View, 1100, 780)
	// The middle of the first round should have players on the map.
	round := a.rep.bundle.Rounds[0]
	mid := float64(round.ResetMs+round.EndMs) / 2
	a.rep.clock.seek(mid, tt.Now())
	tt.Frame()

	frame := tt.Image()
	if frame == nil {
		t.Fatal("tester has no frame image")
	}
	if colors := distinctColors(frame); colors < 32 {
		t.Errorf("map canvas shows only %d colors, want a drawn map", colors)
	}
	first := snapshot(frame)
	if path := os.Getenv("V2T_NATIVE_CAPTURE"); path != "" {
		writePNG(t, path, frame)
	}

	// Seeking to a later part of the replay redraws the players somewhere else.
	a.rep.clock.seek(mid+30_000, tt.Now())
	tt.Frame()
	second := snapshot(tt.Image())
	if string(first) == string(second) {
		t.Error("the map frame is identical 30 seconds later, want moved player dots")
	}
}

// TestEveryVLRRReplayOpens opens every vlrr replay in the local library and
// checks the map metadata, minimap art and players resolve, so one unusual
// map cannot quietly render a blank canvas.
func TestEveryVLRRReplayOpens(t *testing.T) {
	a := newTestApp(t)
	opened := 0
	for _, item := range a.items {
		if item.Source != library.SourceVLRR {
			continue
		}
		opened++
		if err := a.Open(item.ID); err != nil {
			t.Fatalf("Open(%q): %v", item.ID, err)
		}
		p := a.rep
		if p == nil || p.bundle == nil {
			t.Fatalf("%q: no bundle", item.ID)
		}
		if p.message != "" {
			t.Fatalf("%q: unexpected message %q", item.ID, p.message)
		}
		if len(p.bundle.Players) != 10 {
			t.Errorf("%q: %d players, want 10", item.ID, len(p.bundle.Players))
		}
		if p.mapAsset == nil {
			t.Errorf("%q: no map metadata for mapUrl %q (map %q)", item.ID, p.bundle.MapURL, p.mapName)
			continue
		}
		if p.bitmap == nil {
			t.Errorf("%q: no minimap art for %q", item.ID, p.mapAsset.DisplayName)
		}
		switch p.rotation {
		case 0, 90, 180, 270:
		default:
			t.Errorf("%q: rotation %d is not a right angle", item.ID, p.rotation)
		}
		// The first round's poses at its midpoint must not blow up.
		round := p.bundle.Rounds[0]
		p.prepare(float64(round.ResetMs+round.EndMs) / 2)
		if len(p.poses) != 10 {
			t.Errorf("%q: %d poses, want 10", item.ID, len(p.poses))
		}
	}
	if opened == 0 {
		t.Skip("no vlrr replays in the local library")
	}
	t.Logf("opened %d vlrr replays", opened)
}

// TestSwitchBackAndOpenAnotherReplay walks library -> replay -> library ->
// another replay, as the milestone asks.
func TestSwitchBackAndOpenAnotherReplay(t *testing.T) {
	a := newTestApp(t)
	var first, second library.ReplaySummary
	for _, item := range a.items {
		if item.Source != library.SourceVLRR {
			continue
		}
		if first.ID == "" {
			first = item
			continue
		}
		if listTitle(item) != listTitle(first) {
			second = item
			break
		}
	}
	if second.ID == "" {
		t.Skip("the local library has fewer than two vlrr replays with distinct titles")
	}
	tt := ui.NewTester(a.View, 1100, 780)
	if err := tt.Click(listTitle(first)); err != nil {
		t.Fatalf("click %q: %v", listTitle(first), err)
	}
	tt.Frame()
	if a.rep == nil || a.rep.id != first.ID {
		t.Fatalf("first replay = %+v, want %q", a.rep, first.ID)
	}
	if err := tt.Click("ライブラリに戻る"); err != nil {
		t.Fatalf("click the back button: %v", err)
	}
	tt.Frame()
	if a.screen != screenLibrary {
		t.Fatalf("screen = %v after the back button, want the library", a.screen)
	}
	if err := tt.Click(listTitle(second)); err != nil {
		t.Fatalf("click %q: %v", listTitle(second), err)
	}
	tt.Frame()
	if a.rep == nil || a.rep.id != second.ID {
		t.Fatalf("second replay = %+v, want %q", a.rep, second.ID)
	}
	if a.rep.bundle == nil {
		t.Fatal("the second replay has no bundle")
	}
}

// TestReplayScreenResizes checks the map canvas follows the window rect it is
// given rather than a size captured at open.
func TestReplayScreenResizes(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1100, 780)
	wide := snapshot(tt.Image())
	tt.SetSize(760, 520)
	tt.Frame()
	narrow := tt.Image()
	if narrow == nil || narrow.Bounds().Dx() != 760 || narrow.Bounds().Dy() != 520 {
		t.Fatalf("frame after resize = %v, want 760x520", bounds(narrow))
	}
	if colors := distinctColors(narrow); colors < 32 {
		t.Errorf("map canvas after resize shows only %d colors, want a drawn map", colors)
	}
	if string(wide) == string(snapshot(narrow)) {
		t.Error("the frame did not change when the window was resized")
	}
}

func bounds(img *image.RGBA) image.Rectangle {
	if img == nil {
		return image.Rectangle{}
	}
	return img.Bounds()
}

func distinctColors(img *image.RGBA) int {
	seen := make(map[[3]uint8]struct{})
	for y := 0; y < img.Bounds().Dy(); y += 2 {
		for x := 0; x < img.Bounds().Dx(); x += 2 {
			i := img.PixOffset(x, y)
			key := [3]uint8{img.Pix[i], img.Pix[i+1], img.Pix[i+2]}
			seen[key] = struct{}{}
			if len(seen) > 64 {
				return len(seen)
			}
		}
	}
	return len(seen)
}

func snapshot(img *image.RGBA) []byte {
	if img == nil {
		return nil
	}
	return append([]byte(nil), img.Pix...)
}

func writePNG(t *testing.T, path string, img *image.RGBA) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create capture %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode capture %s: %v", path, err)
	}
	t.Logf("wrote %s", path)
}
