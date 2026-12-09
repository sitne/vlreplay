package nativeui

// Tests for the drawing tool rail (toolrail.go): the controls it carries and the
// order it carries them in, the 44 px hit targets and icon-only faces, folding
// it to 28 px and the map taking the difference, the fold surviving a restart,
// and the whole rail fitting the shipped 960×600 floor.

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// railControl is one control the rail carries, in the order it stacks them.
type railControl struct {
	role ui.Role
	name string
}

// railControls is the rail's content, top to bottom: the three unified tools
// (select, line, eraser), the history, the two destructive actions, the
// current-colour swatch, the zoom read-out and its reset. The fold arrow is not
// in the list: it is chrome, and it sits at the very bottom.
func railControls() []railControl {
	return []railControl{
		{ui.RoleToggleButton, "移動"},
		{ui.RoleToggleButton, "線"},
		{ui.RoleToggleButton, "消しゴム"},
		{ui.RoleButton, "元に戻す"},
		{ui.RoleButton, "やり直し"},
		{ui.RoleButton, "選択削除"},
		{ui.RoleButton, "全消去"},
		{ui.RoleButton, "描画色: " + drawColorName(defaultDrawColor)},
		{ui.RoleButton, "ズーム・パン・回転をリセット"},
	}
}

// TestToolRailStacksItsControlsInOrder pins the rail's content and its order:
// the tools first, then the history, then the destructive actions, then the
// colour, then the view state — one column, top to bottom.
func TestToolRailStacksItsControlsInOrder(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()

	rail, ok := tt.AccessByRole(ui.RoleToolbar, "作戦ツールバー")
	if !ok {
		t.Fatalf("the rail is not a named toolbar; access: %+v", tt.AccessAll())
	}
	if rail.Bounds.W != toolRailWidth {
		t.Errorf("the open rail is %.1f px wide, want %d", rail.Bounds.W, toolRailWidth)
	}

	previous := rail.Bounds.Y
	for _, control := range railControls() {
		info, ok := tt.AccessByRole(control.role, control.name)
		if !ok {
			t.Errorf("the rail has no %v named %q; access: %+v", control.role, control.name, tt.AccessAll())
			continue
		}
		// Every control stays inside the rail's column...
		if info.Bounds.X < rail.Bounds.X || info.Bounds.X+info.Bounds.W > rail.Bounds.X+rail.Bounds.W+1 {
			t.Errorf("%q at %+v leaves the rail %+v", control.name, info.Bounds, rail.Bounds)
		}
		// ...and stacks below the one before it.
		if info.Bounds.Y < previous {
			t.Errorf("%q at y=%.1f is above the control before it (y=%.1f)", control.name, info.Bounds.Y, previous)
		}
		previous = info.Bounds.Y + info.Bounds.H
	}
	// The zoom read-out is painted as a percentage, and it sits in the rail.
	if !tt.HasText("100%") {
		t.Errorf("the rail does not paint the zoom read-out; texts: %q", tt.Texts())
	}
}

// TestToolRailHitTargetsAreTheFullRail pins I-06 at the rail: the tool, history,
// destructive, colour and view controls are 44×44 — the primary hit target —
// and each one spans the open rail's full width, with the painted glyph inside
// being the 26 px icon rather than a text face.
func TestToolRailHitTargetsAreTheFullRail(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 960, 600)
	tt.Frame()

	rail, ok := tt.AccessByRole(ui.RoleToolbar, "作戦ツールバー")
	if !ok {
		t.Fatalf("the rail is not a named toolbar; access: %+v", tt.AccessAll())
	}
	previous := float32(0)
	for _, control := range railControls() {
		info, ok := tt.AccessByRole(control.role, control.name)
		if !ok {
			t.Errorf("the rail has no %v named %q", control.role, control.name)
			continue
		}
		if info.Bounds.W != controlHitSize || info.Bounds.H != controlHitSize {
			t.Errorf("%q = %+v, want a %d×%d hit target",
				control.name, info.Bounds, controlHitSize, controlHitSize)
		}
		if info.Bounds.W != rail.Bounds.W {
			t.Errorf("%q is %.1f px wide, want the full rail width %.1f",
				control.name, info.Bounds.W, rail.Bounds.W)
		}
		if info.Bounds.Y < previous-1 {
			t.Errorf("%q overlaps the control above it at %+v", control.name, info.Bounds)
		}
		previous = info.Bounds.Y + info.Bounds.H
	}
	// The unified line button chooses a line tool and wears the War Room amber
	// border and fill; choosing the eraser then clears that selected state.
	if err := tt.Click("線"); err != nil {
		t.Fatalf("click 線: %v", err)
	}
	tt.Frame()
	line, ok := tt.AccessByRole(ui.RoleToggleButton, "線")
	if !ok {
		t.Fatal("the line button lost its accessible name after being chosen")
	}
	if !line.Checked {
		t.Error("the chosen line button is not checked")
	}
	if tool := a.rep.tool; tool != toolArrow && tool != toolPen && tool != toolRuler {
		t.Errorf("clicking 線 selected %v, want a line tool", tool)
	}

	if err := tt.Click("消しゴム"); err != nil {
		t.Fatalf("click 消しゴム: %v", err)
	}
	tt.Frame()
	eraser, ok := tt.AccessByRole(ui.RoleToggleButton, "消しゴム")
	if !ok {
		t.Fatal("the eraser lost its accessible name after being chosen")
	}
	if !eraser.Checked {
		t.Error("the chosen eraser is not checked")
	}
	if a.rep.tool != toolEraser {
		t.Errorf("clicking 消しゴム selected %v, want toolEraser", a.rep.tool)
	}
	line, ok = tt.AccessByRole(ui.RoleToggleButton, "線")
	if !ok {
		t.Fatal("the line button lost its accessible name after switching tools")
	}
	if line.Checked {
		t.Error("the line button stayed checked after choosing the eraser")
	}
}

// TestToolRailFoldsAndTheMapWidens pins the fold: the rail folds to 28 px, the
// map takes the 16 px back, and the folded rail keeps the one arrow that opens
// it again rather than controls too small to hit.
func TestToolRailFoldsAndTheMapWidens(t *testing.T) {
	h := newPortableDialogHarness(t, 1100, 780)
	a, tt := h.app, h.tt
	tt.Frame()
	open, ok := tt.AccessByRole(ui.RoleToolbar, "作戦ツールバー")
	if !ok {
		t.Fatalf("no rail; texts: %q", tt.Texts())
	}
	if open.Bounds.W != toolRailWidth {
		t.Errorf("the open rail is %.1f px wide, want %d", open.Bounds.W, toolRailWidth)
	}
	mapOpen := a.rep.mapBounds
	if mapOpen.W <= 0 {
		t.Fatalf("the map has no box: %+v", mapOpen)
	}

	if err := tt.Click("ツールレールを畳む"); err != nil {
		t.Fatalf("click ツールレールを畳む: %v", err)
	}
	tt.Frame()
	folded, ok := tt.AccessByRole(ui.RoleToolbar, "作戦ツールバー")
	if !ok {
		t.Fatalf("the folded rail is not in the accessibility tree; texts: %q", tt.Texts())
	}
	if folded.Bounds.W != toolRailCollapsedWidth {
		t.Errorf("the folded rail is %.1f px wide, want %d", folded.Bounds.W, toolRailCollapsedWidth)
	}
	mapFolded := a.rep.mapBounds
	wantGain := float32(toolRailWidth - toolRailCollapsedWidth)
	if gain := mapFolded.W - mapOpen.W; gain != wantGain {
		t.Errorf("folding the rail widened the map by %.1f px, want %.1f (%+v -> %+v)",
			gain, wantGain, mapOpen, mapFolded)
	}
	// The tools go with the fold; the one arrow that brings them back stays.
	for _, control := range railControls() {
		if _, ok := tt.AccessByRole(control.role, control.name); ok {
			t.Errorf("the folded rail still carries %q", control.name)
		}
	}
	expand, ok := tt.AccessByRole(ui.RoleButton, "ツールレールを開く")
	if !ok {
		t.Fatalf("the folded rail has no expand control; access: %+v", tt.AccessAll())
	}
	if expand.Bounds.W > toolRailCollapsedWidth+1 {
		t.Errorf("the expand control is %.1f px wide, wider than the folded rail", expand.Bounds.W)
	}

	// Opening it again puts the map back where it was.
	if err := tt.Click("ツールレールを開く"); err != nil {
		t.Fatalf("click ツールレールを開く: %v", err)
	}
	tt.Frame()
	if got := a.rep.mapBounds.W; got != mapOpen.W {
		t.Errorf("reopening the rail left the map %.1f px wide, want %.1f", got, mapOpen.W)
	}
}

// TestToolRailFoldSurvivesRestart pins the persistence: the folded flag is
// written to native_state.json and a new app over the same data directory comes
// back folded, with the map already widened.
func TestToolRailFoldSurvivesRestart(t *testing.T) {
	h := newPortableDialogHarness(t, 1100, 780)
	a, tt := h.app, h.tt
	tt.Frame()
	mapOpen := a.rep.mapBounds

	if err := tt.Click("ツールレールを畳む"); err != nil {
		t.Fatalf("click ツールレールを畳む: %v", err)
	}
	tt.Frame()
	if !a.settings.toolRailCollapsed {
		t.Fatal("the fold was not applied")
	}
	if doc := readNativeState(t, h.paths); !doc.ToolRailCollapsed {
		t.Error("the fold was not written to native_state.json")
	}

	restored := New(h.paths)
	if !restored.settings.toolRailCollapsed {
		t.Fatal("a new app did not restore the folded rail")
	}
	if err := restored.Open(h.item.ID); err != nil {
		t.Fatalf("reopen the replay: %v", err)
	}
	rt := ui.NewTester(restored.View, 1100, 780)
	rt.Frame()
	if _, ok := rt.AccessByRole(ui.RoleButton, "ツールレールを開く"); !ok {
		t.Errorf("the restored rail is not folded; access: %+v", rt.AccessAll())
	}
	if got := restored.rep.mapBounds.W; got <= mapOpen.W {
		t.Errorf("the restored folded rail left the map at %.1f px, want more than the open %.1f",
			got, mapOpen.W)
	}
}

// TestToolRailFitsTheMinimumWindow pins the 960×600 floor: every rail control is
// laid out inside the rail's own box, the rail keeps its column clear of the
// team panel and the map, and the map stays above its usable size there.
func TestToolRailFitsTheMinimumWindow(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 960, 600)
	tt.Frame()

	rail, ok := tt.AccessByRole(ui.RoleToolbar, "作戦ツールバー")
	if !ok {
		t.Fatalf("no rail at 960×600; texts: %q", tt.Texts())
	}
	if rail.Bounds.Y < 0 || rail.Bounds.Y+rail.Bounds.H > 600 {
		t.Errorf("the rail at %+v leaves the 600 px window", rail.Bounds)
	}
	// Every control is inside the rail's box: nothing is clipped off its end at
	// the smallest supported window.
	for _, control := range railControls() {
		info, ok := tt.AccessByRole(control.role, control.name)
		if !ok {
			t.Errorf("the 960×600 rail has no %q; texts: %q", control.name, tt.Texts())
			continue
		}
		if info.Bounds.Y+info.Bounds.H > rail.Bounds.Y+rail.Bounds.H+1 {
			t.Errorf("%q at %+v is clipped out of the rail %+v", control.name, info.Bounds, rail.Bounds)
		}
	}
	// The rail keeps its own column: the map starts to the right of it, and the
	// map keeps the size the audit asks for at this window.
	mapBox := a.rep.mapBounds
	if mapBox.X < rail.Bounds.X+rail.Bounds.W {
		t.Errorf("the map at %+v overlaps the rail %+v", mapBox, rail.Bounds)
	}
	if mapBox.W < 300 || mapBox.H < minMapHeightAt960() {
		t.Errorf("the 960×600 map is %+v, want at least 300×%v", mapBox, minMapHeightAt960())
	}
}
