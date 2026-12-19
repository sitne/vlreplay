package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestDrawingToolDoubleClickReturnsToPan pins the Valoplant-style escape hatch:
// a second click on a drawing tool returns the rail to its default pan/select
// tool, while a single click still selects the tool. Since the five tools were
// unified into the three rail toggles 移動 / 線 / 消しゴム (#49), the drawing
// toggles are 線 (which hosts 直線・フリー・定規) and 消しゴム.
func TestDrawingToolDoubleClickReturnsToPan(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	p := a.rep

	for _, label := range []string{"線", "消しゴム"} {
		p.setTool(toolPan)
		tt.Frame()
		info, ok := tt.AccessByRole(ui.RoleToggleButton, label)
		if !ok {
			t.Fatalf("no toggle button %q in the accessibility tree", label)
		}
		x, y := info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2
		// Two clicks without a frame between them are one double click. The
		// first click selects the tool, then the double-click handler resets
		// the rail to its default.
		tt.ClickAt(x, y)
		tt.ClickAt(x, y)
		tt.Frame()
		if p.tool != toolPan {
			t.Fatalf("double click %q left tool=%v, want pan", label, p.tool)
		}
	}

	// A single click on 線 still selects a drawing tool; its shared context bar
	// then switches within the line family to the freehand mode.
	p.setTool(toolPan)
	tt.Frame()
	if err := tt.Click("線"); err != nil {
		t.Fatalf("single click 線: %v", err)
	}
	tt.Frame()
	if p.tool != toolArrow && p.tool != toolPen && p.tool != toolRuler {
		t.Fatalf("single click on 線 left tool=%v, want a line tool", p.tool)
	}
	if err := tt.Click("フリー"); err != nil {
		t.Fatalf("single click context-bar フリー: %v", err)
	}
	tt.Frame()
	if p.tool != toolPen {
		t.Fatalf("choosing フリー left tool=%v, want pen", p.tool)
	}
}

// TestDrawingToolbarIsIconFirst keeps the rail's controls icon-first: the three
// unified tools 移動 / 線 / 消しゴム are icon buttons, each with a clean
// accessible name and a tooltip. The short captions painted under the icons are
// decoration, not extra controls, so the accessibility tree still exposes one
// toggle per tool. The colour swatch likewise speaks for itself and keeps an
// accessible name for every palette colour in its popover.
func TestDrawingToolbarIsIconFirst(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()

	for _, label := range []string{"移動", "線", "消しゴム"} {
		if _, ok := tt.AccessByRole(ui.RoleToggleButton, label); !ok {
			t.Errorf("the %q tool has no accessible name", label)
		}
	}
	// The rail carries one swatch, the current colour, and every colour of the
	// active palette is a toggle inside the popover it opens.
	if _, ok := tt.AccessByRole(ui.RoleButton, "描画色: "+drawColorName(a.rep.drawColor)); !ok {
		t.Errorf("the current-colour swatch has no accessible name; access: %+v", tt.AccessAll())
	}
	openDrawPresetPopover(t, tt, a)
	for _, swatch := range drawColors {
		if _, ok := tt.AccessByRole(ui.RoleToggleButton, "パレットの色: "+swatch.label); !ok {
			t.Errorf("the %q colour has no toggle in the palette row", swatch.label)
		}
	}
}
