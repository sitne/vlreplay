package nativeui

// selectToolThroughUI drives the replay screen's three-toggle tool rail the way
// a person does: 移動 and 消しゴム are the rail's own toggles, 直線 and フリー
// are the two modes of the shared line context bar that 線 reveals, and 定規 is
// chosen by its M shortcut (the rail has no separate ruler button since the
// five tools were unified into three, #49/#52). Tests that need a particular
// drawing tool use this instead of assuming a toggle named after every mode.

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func drawToolLabel(tool tacticalTool) string {
	for _, spec := range tacticalTools {
		if spec.tool == tool {
			return spec.label
		}
	}
	return "?"
}

func selectToolThroughUI(t *testing.T, tt *ui.Tester, p *replaySession, tool tacticalTool) {
	t.Helper()
	label := drawToolLabel(tool)
	switch tool {
	case toolPan:
		if err := tt.Click("移動"); err != nil {
			t.Fatalf("select %s: click 移動: %v", label, err)
		}
	case toolEraser:
		if err := tt.Click("消しゴム"); err != nil {
			t.Fatalf("select %s: click 消しゴム: %v", label, err)
		}
	case toolArrow, toolPen, toolRuler:
		// Any of the three line tools is reached from the rail's one 線 toggle;
		// its shared context bar then offers 直線 and フリー, while 定規 keeps
		// its own M shortcut.
		if p.tool != toolArrow && p.tool != toolPen && p.tool != toolRuler {
			if err := tt.Click("線"); err != nil {
				t.Fatalf("select %s: click 線: %v", label, err)
			}
			tt.Frame()
		}
		// On the ruler the context bar's 直線/フリー buttons only toggle the
		// ruler's own freehand mode (the tool stays 定規), so leave the ruler
		// through the target tool's shortcut first; the mode buttons then agree
		// with the tool that is already active.
		if p.tool == toolRuler && tool != toolRuler {
			tt.Key(0, toolKey(tool))
			tt.Frame()
		}
		switch tool {
		case toolRuler:
			if p.tool != toolRuler {
				tt.Key(0, ui.KeyM)
			}
		case toolArrow:
			if err := tt.Click("直線"); err != nil {
				t.Fatalf("select %s: click context-bar 直線: %v", label, err)
			}
		case toolPen:
			if err := tt.Click("フリー"); err != nil {
				t.Fatalf("select %s: click context-bar フリー: %v", label, err)
			}
		}
	default:
		t.Fatalf("selectToolThroughUI: unknown tool %v", tool)
	}
	tt.Frame()
	if p.tool != tool {
		t.Fatalf("select %s: tool = %v, want %v", label, p.tool, tool)
	}
}
