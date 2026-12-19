package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
)

// TestLineModeButtonsUseTheirOwnDefaults pins the fix for the context bar's
// mode buttons: from a fresh pan state, 線→フリー must produce freehand marks
// without an end cap, and 線→直線 must produce straight marks with an arrow
// head. Carrying the previous tool's implicit default made both wrong.
func TestLineModeButtonsUseTheirOwnDefaults(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()

	if err := tt.Click("線"); err != nil {
		t.Fatalf("click 線: %v", err)
	}
	tt.Frame()
	if err := tt.Click("フリー"); err != nil {
		t.Fatalf("click フリー: %v", err)
	}
	tt.Frame()
	if p.tool != toolPen {
		t.Fatalf("tool after 線→フリー = %v, want pen", p.tool)
	}
	if st, _ := p.currentMarkStyle(toolPen); st.EndCap != session.CapNone {
		t.Fatalf("fresh フリー inherited an end cap: %+v", st)
	}

	if err := tt.Click("直線"); err != nil {
		t.Fatalf("click 直線: %v", err)
	}
	tt.Frame()
	if p.tool != toolArrow {
		t.Fatalf("tool after 直線 = %v, want arrow", p.tool)
	}
	if st, _ := p.currentMarkStyle(toolArrow); st.EndCap != session.CapArrow {
		t.Fatalf("fresh 直線 lost its arrow head: %+v", st)
	}

	// An explicit preset look is still carried when only the mode changes.
	explicit := session.AnnotationStyle{Dash: session.DashDashed, StartCap: session.CapNone, EndCap: session.CapArrow}
	p.drawStyle = &explicit
	p.drawWidth = 5
	if err := tt.Click("フリー"); err != nil {
		t.Fatalf("click フリー with explicit style: %v", err)
	}
	tt.Frame()
	if st, w := p.currentMarkStyle(toolPen); st.Dash != session.DashDashed || w != 5 {
		t.Fatalf("explicit style was lost on mode switch: %+v w=%v", st, w)
	}
}

// TestRulerIsReachableFromTheLineContextBar keeps the mouse path to the ruler
// alive: it used to be reachable only through the M key.
func TestRulerIsReachableFromTheLineContextBar(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	if err := tt.Click("線"); err != nil {
		t.Fatalf("click 線: %v", err)
	}
	tt.Frame()
	if err := tt.Click("定規"); err != nil {
		t.Fatalf("click context-bar 定規: %v", err)
	}
	tt.Frame()
	if p.tool != toolRuler {
		t.Fatalf("tool after clicking 定規 = %v, want ruler", p.tool)
	}
}
