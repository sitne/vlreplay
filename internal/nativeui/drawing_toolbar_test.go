package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestDrawingToolDoubleClickReturnsToPan pins the Valoplant-style escape hatch:
// a second click on a drawing tool (pen, ruler, arrow, eraser) returns the rail
// to its default pan/select tool, while a single click still selects the tool.
func TestDrawingToolDoubleClickReturnsToPan(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	p := a.rep

	for _, spec := range tacticalTools {
		if spec.tool == toolPan {
			continue
		}
		p.setTool(toolPan)
		tt.Frame()
		info, ok := tt.AccessByRole(ui.RoleToggleButton, spec.label)
		if !ok {
			t.Fatalf("no toggle button %q in the accessibility tree", spec.label)
		}
		x, y := info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2
		// Two clicks without a frame between them are one double click. The
		// first click selects the tool, then the double-click handler resets
		// the rail to its default.
		tt.ClickAt(x, y)
		tt.ClickAt(x, y)
		tt.Frame()
		if p.tool != toolPan {
			t.Fatalf("double click %q left tool=%v, want pan", spec.label, p.tool)
		}
	}

	// A single click still selects a drawing tool.
	p.setTool(toolPan)
	tt.Frame()
	if err := tt.Click("フリー"); err != nil {
		t.Fatalf("single click フリー: %v", err)
	}
	tt.Frame()
	if p.tool != toolPen {
		t.Fatalf("single click left tool=%v, want pen", p.tool)
	}
}

// TestDrawingToolbarIsIconFirst keeps the color names and tool names out of the
// painted rail faces: the color swatch speaks for itself and the tool is an
// icon, while both keep an accessible name and tooltip. (Tester.Texts includes
// accessible labels, so this checks the accessibility tree rather than trying
// to distinguish painted text from a label.)
func TestDrawingToolbarIsIconFirst(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()

	for _, spec := range tacticalTools {
		if _, ok := tt.AccessByRole(ui.RoleToggleButton, spec.label); !ok {
			t.Errorf("the %q tool has no accessible name", spec.label)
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
