package nativeui

// Tests for the responsive layout work on the app's one scale, 960 / 1100 / 1280
// (F-28): 960×600 is the shipped floor and the only small window the tests use
// (the old 720×480 frames are unreachable), the player inspector stays present
// at that floor, and the map, timeline and drawer do not overlap.

import (
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

// minMapHeightAt960 is the map-height floor the 960×600 layout checks enforce.
// 250 px is the audit's target for the shipped Windows build, where UI-1 was
// measured (the button used to leave the map 233 px). The native desktop ships
// Windows-only; on Linux and macOS the Pango/CoreText font fallbacks (CI has
// fonts-noto-cjk, not the Windows UI fonts) make the same top bar about one row
// taller, so those hosts only guard against gross breakage. The Windows CI job
// runs this test with the real 250 px floor.
func minMapHeightAt960() float32 {
	if runtime.GOOS == "windows" {
		return 250
	}
	return 150
}

// hudResponsiveTester renders just the team panel in a window of the given
// size, so resizing really round-trips through Context.Size.
func hudResponsiveTester(a *App, p *replaySession, width, height int) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) {
		c.SetTheme(a.theme)
		a.teamPanel(c, p)
	}, width, height)
}

// TestHUDStaysVisibleAtMinimumWidth pins F-28: the player inspector no longer
// auto-collapses at a breakpoint, so the scoreboard is present at the 960 floor;
// only the user's own collapse folds it into the rail, and that choice is saved.
func TestHUDStaysVisibleAtMinimumWidth(t *testing.T) {
	a := hudTestApp(t)
	p := hudTestSession()
	tt := hudResponsiveTester(a, p, 1280, 780)
	tt.Frame()
	if !tt.HasText("Alpha") || !tt.HasText("プレイヤー詳細") {
		t.Fatalf("the wide window's panel is not expanded; texts: %q", tt.Texts())
	}
	if a.settings.hudCollapsed {
		t.Fatal("a wide window collapsed the inspector")
	}

	// Narrowing to the shipped floor keeps every row visible.
	tt.SetSize(960, 780)
	tt.Frame()
	if a.settings.hudCollapsed {
		t.Error("the 960 floor auto-collapsed the inspector")
	}
	if !tt.HasText("Alpha") || !tt.HasText("HP 100+50") {
		t.Errorf("the panel lost its rows at 960; texts: %q", tt.Texts())
	}

	// Only the user's toggle folds it, and the flag persists.
	a.setHUDCollapsed(true)
	tt.Frame()
	if !tt.HasText("詳") {
		t.Errorf("the collapsed rail has no 詳細 tab; texts: %q", tt.Texts())
	}
	if doc := readNativeState(t, a.paths); !doc.HUDCollapsed {
		t.Error("the collapsed flag was not saved to native_state.json")
	}
	glyph, ok := tt.Find("詳")
	if !ok {
		t.Fatalf("the vertical 詳細 tab is not laid out; texts: %q", tt.Texts())
	}
	tt.ClickAt(glyph.X+glyph.W/2, glyph.Y+glyph.H/2)
	tt.Frame()
	if a.settings.hudCollapsed {
		t.Fatal("clicking the rail did not expand the inspector")
	}
	if !tt.HasText("Alpha") {
		t.Errorf("the expanded panel does not show its rows again; texts: %q", tt.Texts())
	}
}

// TestReplayLayoutAtSmallWindow checks the map stays usable and the timeline,
// controls and drawer never overlap it at the shipped 960×600 floor. The player
// inspector stays beside the map (F-28), so the layout check is at the real
// minimum rather than the unreachable 720×480 frame. It uses the portable
// corpus, so the check also runs in CI (where the sibling replay workspaces are
// absent) and a 960×600 map-height regression (UI-1) can never ship unnoticed.
func TestReplayLayoutAtSmallWindow(t *testing.T) {
	a, _ := portableCorpusApp(t)
	item := portableVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	const w, h = 960, 600
	tt := ui.NewTester(a.View, w, h)
	tt.Frame()
	if a.settings.hudCollapsed {
		t.Errorf("%dx%d: the player inspector was auto-collapsed", w, h)
	}
	b := p.mapBounds
	// The map keeps a usable area even in the shortest window.
	if b.W < 300 || b.H < minMapHeightAt960() {
		t.Errorf("%dx%d: map bounds %+v are too small (want at least 300x%v)",
			w, h, b, minMapHeightAt960())
	}
	if b.X < 0 || b.Y < 0 || b.X+b.W > w+1 || b.Y+b.H > h+1 {
		t.Errorf("%dx%d: map bounds %+v leave the window", w, h, b)
	}

	// The timeline rows sit under the map, never on it, and stay inside the
	// window.
	rows := []struct {
		name string
		rect ui.Rect
	}{
		{"tile row", p.tileRowBounds},
		{"scrub bar", p.roundBarBounds},
	}
	for _, row := range rows {
		if row.rect.W <= 0 || row.rect.H <= 0 {
			t.Errorf("%dx%d: %s is not laid out: %+v", w, h, row.name, row.rect)
			continue
		}
		if row.rect.Y < b.Y+b.H-1 {
			t.Errorf("%dx%d: %s at %+v overlaps the map's bottom %v",
				w, h, row.name, row.rect, b.Y+b.H)
		}
		if row.rect.X < -1 || row.rect.X+row.rect.W > w+1 ||
			row.rect.Y+row.rect.H > h+1 {
			t.Errorf("%dx%d: %s at %+v leaves the window", w, h, row.name, row.rect)
		}
	}
	// The transport controls are still there, now as icon buttons named by
	// their accessible labels (F-06).
	for _, want := range []string{"再生", "5秒戻る", "5秒進む"} {
		if _, ok := tt.Access(want); !ok {
			t.Errorf("%dx%d: the controls have no %q control; texts: %q",
				w, h, want, tt.Texts())
		}
	}

	// The drawer floats over the map at this width instead of shrinking it,
	// and its panel stays inside the map box (never over the timeline).
	before := p.mapBounds
	a.SetDrawerOpen(true)
	tt.Frame()
	if !a.drawer.open {
		t.Fatalf("%dx%d: SetDrawerOpen(true) did not open the drawer", w, h)
	}
	if p.mapBounds.W < before.W-2 || p.mapBounds.H < before.H-2 {
		t.Errorf("%dx%d: the overlay drawer shrank the map from %v to %v",
			w, h, before, p.mapBounds)
	}
	tab, ok := tt.Find("仮説・メモ")
	if !ok {
		t.Errorf("%dx%d: the overlay drawer's tabs are not laid out; texts: %q",
			w, h, tt.Texts())
	} else {
		if tab.X < p.mapBounds.X || tab.X+tab.W > p.mapBounds.X+p.mapBounds.W+1 ||
			tab.Y < p.mapBounds.Y || tab.Y+tab.H > p.mapBounds.Y+p.mapBounds.H+1 {
			t.Errorf("%dx%d: the drawer tab %+v is outside the map box %+v",
				w, h, tab, p.mapBounds)
		}
		if tab.Y+tab.H > p.roundBarBounds.Y {
			t.Errorf("%dx%d: the drawer tab %+v overlaps the timeline at %+v",
				w, h, tab, p.roundBarBounds)
		}
	}
	a.SetDrawerOpen(false)
	tt.Frame()
}

// TestReplayTopBarKeepsMapHeightAtMinimumWindow pins UI-1: the replay top bar
// wraps, and the wide-only ブラウザ版を開く button used to add one more row at the
// 960×600 minimum window, taking the map from 275 px to 233 px — below the
// 250 px the map needs. The button is now built on the wide ladder only, and
// the command palette carries the same action at every width.
func TestReplayTopBarKeepsMapHeightAtMinimumWindow(t *testing.T) {
	a, _ := portableCorpusApp(t)
	item := portableVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}

	narrow := ui.NewTester(a.View, 960, 600)
	narrow.Frame()
	if h, floor := a.rep.mapBounds.H, minMapHeightAt960(); h < floor {
		t.Errorf("960x600: the map is only %v px high (want at least %v); "+
			"the top bar wrapped onto an extra row", h, floor)
	} else {
		t.Logf("960x600: map %+v", a.rep.mapBounds)
	}
	if narrow.HasText("ブラウザ版を開く") {
		t.Errorf("960x600: the top bar still shows the wide-only ブラウザ版を開く button; texts: %q",
			narrow.Texts())
	}
	// The action the narrow ladder drops is still reachable through the command
	// palette.
	if !hasPaletteAction(a, "open-web-ui") {
		t.Error("the command palette does not offer the ブラウザ版を開く action the narrow ladder relies on")
	}

	// A wide window has room for the button: it is back, as a visible
	// affordance rather than only a command.
	wide := ui.NewTester(a.View, 1440, 900)
	wide.Frame()
	if !wide.HasText("ブラウザ版を開く") {
		t.Errorf("1440x900: the wide window does not show the ブラウザ版を開く button; texts: %q",
			wide.Texts())
	}
}

// hasPaletteAction reports whether the command palette lists the action id in
// the app's current state.
func hasPaletteAction(a *App, id string) bool {
	for _, action := range a.paletteActions() {
		if action.id == id {
			return true
		}
	}
	return false
}

// TestLibraryToolbarAtSmallWindow guards the library header's extra buttons:
// アプリ更新を確認 / ゲームデータ更新 / 再読込 wrap, and the wide-only ブラウザ版を開く button used to add
// another row. At 960×600 the wrapping toolbar must still leave the replay list
// usable, with the first row laid out inside the window; the browser-viewer
// action moves to the
// command palette there and returns on a wide window.
func TestLibraryToolbarAtSmallWindow(t *testing.T) {
	a, _ := portableCorpusApp(t)
	rowTitle := listTitle(a.items[0])
	const w, h = 960, 600
	tt := ui.NewTester(a.View, w, h)
	tt.Frame()
	row, ok := tt.Find(rowTitle)
	if !ok {
		t.Errorf("%dx%d: the library list's first row is not laid out; texts: %q",
			w, h, tt.Texts())
	} else {
		if row.W <= 0 || row.H <= 0 || row.X < 0 || row.Y < 0 ||
			row.X+row.W > w+1 || row.Y+row.H > h+1 {
			t.Errorf("%dx%d: the library list's first row at %+v is not a usable area", w, h, row)
		}
	}
	if !tt.HasText("再読込") {
		t.Errorf("%dx%d: the toolbar lost 再読込; texts: %q", w, h, tt.Texts())
	}
	if tt.HasText("ブラウザ版を開く") {
		t.Errorf("%dx%d: the toolbar still shows the wide-only ブラウザ版を開く button; texts: %q",
			w, h, tt.Texts())
	}
	if !hasPaletteAction(a, "open-web-ui") {
		t.Error("the command palette does not offer the ブラウザ版を開く action the narrow header relies on")
	}

	wide := ui.NewTester(a.View, 1440, 900)
	wide.Frame()
	if !wide.HasText("ブラウザ版を開く") {
		t.Errorf("1440x900: the wide library header does not show the ブラウザ版を開く button; texts: %q",
			wide.Texts())
	}
}
