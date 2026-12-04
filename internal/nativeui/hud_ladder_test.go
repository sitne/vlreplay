package nativeui

// Tests for RESP-3's size-driven ladder in the player inspector (HUD) on the
// app's one responsive scale (960 / 1100 / 1280, F-28): the deleted column
// legend (F-13) stays gone at every width, the per-row 詳細 words are gone (F-14)
// while the row's accessible name and tooltip carry the whole summary, and below
// 1100 DIPs a row keeps the player's name, HP and K/D/A read-outs while its agent
// name, weapon name, ult points and money give way. A carried spike is the badge
// on the agent tile, not a SPIKE word (F-40).
//
// The HUD no longer auto-collapses below a breakpoint: the panel stays present at
// the 960×600 floor, and only the user's own collapse folds it into the rail.

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// hudNarrowTester renders the team panel in a window width px wide with the
// inspector held open (the manual collapse is a different test).
func hudNarrowTester(a *App, p *replaySession, width, height int) *ui.Tester {
	a.settings.hudCollapsed = false
	return ui.NewTester(func(c *ui.Context) {
		c.SetTheme(a.theme)
		a.teamPanel(c, p)
	}, width, height)
}

// TestHUDLabelLadder checks the ladder's three steps on the inspector: at every
// width the deleted column legend and the 詳細 words stay gone; the rows keep
// everything at 1600/1280, keep everything but the dock read-out at 1200, and at
// 960 keep names, HP, K/D/A and the ammo while dropping the agent name, weapon
// name, ult and money. The panel itself is present at 960 (F-28).
func TestHUDLabelLadder(t *testing.T) {
	t.Run("full", func(t *testing.T) {
		a := hudTestApp(t)
		p := hudTestSession()
		tt := hudPanelTester(a, p, 1600, 900)
		tt.Frame()
		if _, ok := tt.Find("K/D/A   ULT   所持金"); ok {
			t.Errorf("the full-width panel still shows the deleted column legend")
		}
		for _, want := range []string{"Alpha", "Sova", "Vandal", "(25)", "HP 100+50", "2/1/4", "U3", "$800"} {
			if _, ok := tt.Find(want); !ok {
				t.Errorf("the full-width row does not lay out %q", want)
			}
		}
		if _, ok := tt.Find("詳細"); ok {
			t.Errorf("the row still prints the deleted 詳細 word; texts: %q", tt.Texts())
		}
		if _, ok := tt.Find("SPIKE"); ok {
			t.Errorf("the row still prints the SPIKE word beside the spike badge; texts: %q", tt.Texts())
		}
	})

	t.Run("mid", func(t *testing.T) {
		a := hudTestApp(t)
		p := hudTestSession()
		tt := hudPanelTester(a, p, 1200, 900)
		tt.Frame()
		if _, ok := tt.Find("K/D/A   ULT   所持金"); ok {
			t.Errorf("the 1200 px panel still shows the deleted column legend")
		}
		// 1200 is the mid rung: the rows keep every read-out, only the dock's
		// whole-replay time gives way.
		for _, want := range []string{"Alpha", "Sova", "Vandal", "(25)", "HP 100+50", "2/1/4", "U3", "$800"} {
			if _, ok := tt.Find(want); !ok {
				t.Errorf("the 1200 px row does not lay out %q", want)
			}
		}
	})

	t.Run("narrow", func(t *testing.T) {
		a := hudTestApp(t)
		p := hudTestSession()
		tt := hudNarrowTester(a, p, 960, 900)
		tt.Frame()
		for _, want := range []string{"Alpha", "HP 100+50", "2/1/4", "(25)"} {
			if _, ok := tt.Find(want); !ok {
				t.Errorf("the narrow row lost %q; texts: %q", want, tt.Texts())
			}
		}
		for _, gone := range []string{"Sova", "Vandal", "U3", "$800", "K/D/A   ULT   所持金", "SPIKE", "詳細"} {
			if _, ok := tt.Find(gone); ok {
				t.Errorf("the narrow row still lays out %q", gone)
			}
		}
		// What the ladder hides stays discoverable: the row's accessible name
		// and tooltip carry the whole summary.
		rowName := "P1 Alpha（DEF · Sova）HP 100+50 · Vandal · 2/1/4 · U3 · $800"
		info, ok := tt.Access(rowName)
		if !ok {
			t.Fatalf("the narrow row has no accessible name; access: %+v", tt.AccessAll())
		}
		if info.Description != rowName {
			t.Errorf("the narrow row's tooltip = %q, want the full summary", info.Description)
		}
	})
}

// TestHUDNarrowLayoutKeepsThePanelUsable checks the narrow panel still lays its
// rows out inside the fixed 304 px column, so the ladder degrades labels rather
// than breaking the layout, and that the scoreboard is present at the 960 floor
// (F-28: it is no longer auto-collapsed).
func TestHUDNarrowLayoutKeepsThePanelUsable(t *testing.T) {
	a := hudTestApp(t)
	p := hudTestSession()
	tt := hudNarrowTester(a, p, 960, 900)
	tt.Frame()
	for _, label := range []string{"Alpha", "HP 100+50"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Errorf("the narrow panel does not lay out %q", label)
			continue
		}
		if r.X < -1 || r.X+r.W > teamPanelWidth+1 {
			t.Errorf("%q at %+v leaves the %d px panel", label, r, teamPanelWidth)
		}
	}
	if img := tt.Image(); img == nil {
		t.Fatal("the narrow panel rendered no frame")
	}
}
