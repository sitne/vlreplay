package nativeui

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/tactical"
)

func seedStratTestAgents(a *App) {
	if a.meta == nil {
		a.meta = &assets.Metadata{
			MapsByUrl:    map[string]assets.MapAsset{},
			AgentsByUuid: map[string]assets.AgentAsset{},
			AgentsByDev:  map[string]assets.AgentAsset{},
		}
	}
	if a.meta.AgentsByUuid == nil {
		a.meta.AgentsByUuid = map[string]assets.AgentAsset{}
	}
	sampleAgents := []assets.AgentAsset{
		{
			UUID: "ag-jett", DisplayName: "Jett", Role: "Duelist", RoleColor: "#ff5b6e",
			Abilities: map[string]assets.AbilityAsset{
				"Grenade":  {Slot: "Grenade", DisplayName: "Cloudburst"},
				"Ability1": {Slot: "Ability1", DisplayName: "Updraft"},
				"Ability2": {Slot: "Ability2", DisplayName: "Tailwind"},
				"Ultimate": {Slot: "Ultimate", DisplayName: "Blade Storm"},
			},
		},
		{
			UUID: "ag-omen", DisplayName: "Omen", Role: "Controller", RoleColor: "#a78bfa",
			Abilities: map[string]assets.AbilityAsset{
				"Grenade":  {Slot: "Grenade", DisplayName: "Shrouded Step"},
				"Ability1": {Slot: "Ability1", DisplayName: "Paranoia"},
				"Ability2": {Slot: "Ability2", DisplayName: "Dark Cover"},
				"Ultimate": {Slot: "Ultimate", DisplayName: "From the Shadows"},
			},
		},
		{
			UUID: "ag-viper", DisplayName: "Viper", Role: "Controller", RoleColor: "#a78bfa",
			Abilities: map[string]assets.AbilityAsset{
				"Grenade":  {Slot: "Grenade", DisplayName: "Snake Bite"},
				"Ability1": {Slot: "Ability1", DisplayName: "Poison Cloud"},
				"Ability2": {Slot: "Ability2", DisplayName: "Toxic Screen"},
				"Ultimate": {Slot: "Ultimate", DisplayName: "Viper's Pit"},
			},
		},
		{
			UUID: "ag-skye", DisplayName: "Skye", Role: "Initiator", RoleColor: "#6be29b",
			Abilities: map[string]assets.AbilityAsset{
				"Grenade":  {Slot: "Grenade", DisplayName: "Regrowth"},
				"Ability1": {Slot: "Ability1", DisplayName: "Trailblazer"},
				"Ability2": {Slot: "Ability2", DisplayName: "Guiding Light"},
				"Ultimate": {Slot: "Ultimate", DisplayName: "Seekers"},
			},
		},
		{
			UUID: "ag-kj", DisplayName: "Killjoy", Role: "Sentinel", RoleColor: "#5cc8ff",
			Abilities: map[string]assets.AbilityAsset{
				"Grenade":  {Slot: "Grenade", DisplayName: "Nanoswarm"},
				"Ability1": {Slot: "Ability1", DisplayName: "Alarmbot"},
				"Ability2": {Slot: "Ability2", DisplayName: "Turret"},
				"Ultimate": {Slot: "Ultimate", DisplayName: "Lockdown"},
			},
		},
	}
	for _, ag := range sampleAgents {
		a.meta.AgentsByUuid[ag.UUID] = ag
	}
}

func TestStratBoardV2EndToEndAndVisualCapture(t *testing.T) {
	h := newPickerHarness(t)
	a := h.app
	seedStratTestAgents(a)

	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()

	// 1. Open Strat Board modal from Library toolbar.
	if err := tt.Click("戦術ボード"); err != nil {
		t.Fatalf("click 戦術ボード: %v", err)
	}
	tt.Frame()
	if !a.stratPicker.open {
		t.Fatal("strat board modal did not open")
	}

	// 2. Create a new Ascent board and open it.
	a.stratPicker.title = "Ascent A Execute"
	if err := tt.Click("Ascent"); err != nil {
		t.Fatalf("select Ascent: %v", err)
	}
	tt.Frame()
	if err := tt.Click("ボードを作成して開く"); err != nil {
		t.Fatalf("click ボードを作成して開く: %v", err)
	}
	tt.Frame()

	if a.screen != screenReplay || a.rep == nil || a.rep.stratBoard == nil {
		t.Fatalf("expected strat board screen, got screen=%v rep=%v", a.screen, a.rep)
	}
	p := a.rep
	boardID := p.stratBoard.ID

	// Dedicated Strat Board top bar must hide replay-only chrome and show strat controls.
	for _, want := range []string{"戦術", "180°反転", "コールアウト", "PNG保存", "ボード一覧"} {
		if !tt.HasText(want) {
			t.Errorf("strat board top bar missing %q", want)
		}
	}
	for _, unwanted := range []string{"書き出し", "分析"} {
		if tt.HasText(unwanted) {
			t.Errorf("strat board top bar should not show replay chrome %q", unwanted)
		}
	}

	baseMapH := p.mapBounds.H
	mb := p.mapBounds

	if err := tt.Click("エージェントを選択: Jett"); err != nil {
		t.Fatalf("click Jett in palette: %v", err)
	}
	tt.Frame()
	if p.stratArmed != nil || p.tool != toolPan {
		t.Fatalf("click-to-place must stay in Select mode, got tool=%v armed=%+v", p.tool, p.stratArmed)
	}
	if p.mapBounds.H != baseMapH {
		t.Fatalf("selecting token shifted map height: %.1f -> %.1f", baseMapH, p.mapBounds.H)
	}

	if err := tt.Click("エージェントを選択: Omen"); err != nil {
		t.Fatalf("click Omen in palette: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Omen Dark Cover"); err != nil {
		t.Fatalf("click Omen Dark Cover: %v", err)
	}
	tt.Frame()

	if err := tt.Click("エージェントを選択: Viper"); err != nil {
		t.Fatalf("click Viper in palette: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Viper Toxic Screen"); err != nil {
		t.Fatalf("click Viper Toxic Screen: %v", err)
	}
	tt.Frame()

	if err := tt.Click("エージェントを選択: Skye"); err != nil {
		t.Fatalf("click Skye in palette: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Skye Guiding Light"); err != nil {
		t.Fatalf("click Skye Guiding Light: %v", err)
	}
	tt.Frame()

	if err := tt.Click("ユーティリティを配置: スパイク"); err != nil {
		t.Fatalf("click quick spike: %v", err)
	}
	tt.Frame()

	step0 := p.currentStratStep()
	if step0 == nil || len(step0.Tokens) != 8 {
		t.Fatalf("tokens after click placement = %d, want 8", len(step0.Tokens))
	}
	if step0.Tokens[4].Shape != tactical.ShapeWall || step0.Tokens[6].Shape != tactical.ShapeCone {
		t.Fatalf("wall/cone shapes = %q / %q", step0.Tokens[4].Shape, step0.Tokens[6].Shape)
	}

	// 8. Draw a tactical arrow using the left tool rail (automatically disarms placement).
	if err := tt.Click("線"); err != nil {
		t.Fatalf("click 線 tool: %v", err)
	}
	tt.Frame()
	if p.stratArmed != nil {
		t.Fatal("selecting drawing tool should disarm strat placement")
	}
	drag(p, mb.X+mb.W*0.35, mb.Y+mb.H*0.62, mb.X+mb.W*0.56, mb.Y+mb.H*0.38)
	tt.Frame()
	if len(p.annotations) != 1 {
		t.Fatalf("annotations after drawing = %d, want 1", len(p.annotations))
	}

	// 9. Test 1-click 180° flip.
	rotBefore := p.rotation
	if err := tt.Click("180°反転"); err != nil {
		t.Fatalf("click 180°反転: %v", err)
	}
	tt.Frame()
	if p.rotation != (rotBefore+180)%360 {
		t.Fatalf("rotation after 180° flip = %d, want %d", p.rotation, (rotBefore+180)%360)
	}
	// Flip back for visual capture.
	if err := tt.Click("180°反転"); err != nil {
		t.Fatalf("click 180°反転 back: %v", err)
	}
	tt.Frame()

	// 10. Clone Step 1 into Step 2 (carries tokens + annotations forward).
	if err := tt.Click("＋ ステップ複製"); err != nil {
		t.Fatalf("click ＋ ステップ複製: %v", err)
	}
	tt.Frame()
	if len(p.stratBoard.Steps) != 2 || p.stratStepIdx != 1 {
		t.Fatalf("steps = %d idx = %d, want 2 / 1", len(p.stratBoard.Steps), p.stratStepIdx)
	}
	if len(p.stratBoard.Steps[1].Tokens) != 8 || len(p.stratBoard.Steps[1].Annotations) != 1 {
		t.Fatalf("cloned step 2 = %+v", p.stratBoard.Steps[1])
	}

	// 11. Export PNG and verify file was written.
	if err := tt.Click("PNG保存"); err != nil {
		t.Fatalf("click PNG保存: %v", err)
	}
	tt.Frame()
	if p.stratLastPNGPath == "" {
		t.Fatal("PNG保存 did not record stratLastPNGPath")
	}
	if st, err := os.Stat(p.stratLastPNGPath); err != nil || st.Size() < 1000 {
		t.Fatalf("exported PNG invalid: stat=%v err=%v", st, err)
	}

	maybeCapturePicker(t, "stratboard-v2-1100x780.png", tt.Image())

	// 12. Verify 960x600 minimum window layout fits cleanly.
	ttSmall := ui.NewTester(a.View, 960, 600)
	ttSmall.Frame()
	if p.mapBounds.W < 300 || p.mapBounds.H < 200 {
		t.Fatalf("map bounds at 960x600 too small: %+v", p.mapBounds)
	}
	maybeCapturePicker(t, "stratboard-v2-960x600.png", ttSmall.Image())

	// 13. Verify persistence on disk.
	loaded, err := a.stratBoardStore().Load(boardID)
	if err != nil {
		t.Fatalf("BoardStore.Load: %v", err)
	}
	if len(loaded.Steps) != 2 || len(loaded.Steps[1].Tokens) != 8 {
		t.Fatalf("persisted board mismatch: %+v", loaded)
	}
}

func TestStratBoardKeyboardShortcuts(t *testing.T) {
	h := newPickerHarness(t)
	a := h.app
	seedStratTestAgents(a)

	board, err := a.CreateAndOpenStratBoard("Shortcut Test", "ascent", tactical.SideAttack)
	if err != nil {
		t.Fatalf("CreateAndOpenStratBoard: %v", err)
	}
	p := a.rep
	if p == nil || p.stratBoard == nil || p.stratBoard.ID != board.ID {
		t.Fatalf("strat board did not open")
	}

	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()

	// Initial canonicalRotation must match rotation (no bogus 90° indicator on open).
	if p.canonicalRotation != p.rotation {
		t.Fatalf("canonicalRotation=%d != rotation=%d", p.canonicalRotation, p.rotation)
	}

	// Every tool hotkey defined by toolKey must work in strat board mode.
	for _, want := range []tacticalTool{toolPen, toolArrow, toolRuler, toolEraser, toolPan} {
		tt.Key(0, toolKey(want))
		tt.Frame()
		if p.tool != want {
			t.Fatalf("toolKey(%v)=%v: tool = %v, want %v", want, toolKey(want), p.tool, want)
		}
	}

	// Draw an arrow, then Ctrl+Z undoes and Ctrl+Shift+Z redoes.
	tt.Key(0, toolKey(toolArrow))
	tt.Frame()
	mb := p.mapBounds
	drag(p, mb.X+mb.W*0.35, mb.Y+mb.H*0.55, mb.X+mb.W*0.55, mb.Y+mb.H*0.40)
	tt.Frame()
	if len(p.annotations) != 1 {
		t.Fatalf("annotations = %d, want 1", len(p.annotations))
	}
	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if len(p.annotations) != 0 {
		t.Fatalf("after Ctrl+Z: annotations = %d, want 0", len(p.annotations))
	}
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyZ)
	tt.Frame()
	if len(p.annotations) != 1 {
		t.Fatalf("after Ctrl+Shift+Z: annotations = %d, want 1", len(p.annotations))
	}

	// Clone step and switch with [ and ].
	p.stratBoard.AddStep("Step 2", 0)
	tt.Key(0, ui.KeyBracketRight)
	tt.Frame()
	if p.stratStepIdx != 1 {
		t.Fatalf("after ]: step = %d, want 1", p.stratStepIdx)
	}
	tt.Key(0, ui.KeyBracketLeft)
	tt.Frame()
	if p.stratStepIdx != 0 {
		t.Fatalf("after [: step = %d, want 0", p.stratStepIdx)
	}

	// Esc disarms placement -> clears selected token -> never exits to library prematurely.
	tt.Key(0, toolKey(toolPan)) // back to pan
	tt.Frame()
	a.armStratPlacement(p, &stratPlacement{
		kind:     tactical.TokenSmoke,
		shape:    tactical.ShapeCircle,
		radiusCm: tactical.DefaultSmokeRadiusCm,
		label:    "煙",
	})
	tt.ClickAt(mb.X+mb.W*0.5, mb.Y+mb.H*0.5)
	tt.Frame()
	if p.selectedTokenID == "" || p.stratArmed == nil {
		t.Fatalf("expected smoke token selected and placement still armed")
	}
	tt.Key(0, ui.KeyEscape) // disarms placement
	tt.Frame()
	if p.stratArmed != nil || a.screen != screenReplay {
		t.Fatalf("first Esc should disarm placement and stay on strat board")
	}
	tt.Key(0, ui.KeyEscape) // clears selected token
	tt.Frame()
	if p.selectedTokenID != "" || a.screen != screenReplay {
		t.Fatalf("second Esc should clear selected token and stay on strat board")
	}
}

func TestStratBoardTactiValCoreFeatures(t *testing.T) {
	h := newPickerHarness(t)
	a := h.app
	seedStratTestAgents(a)
	board, err := a.CreateAndOpenStratBoard("TactiVal Core", "ascent", tactical.SideAttack)
	if err != nil {
		t.Fatalf("CreateAndOpenStratBoard: %v", err)
	}
	p := a.rep
	if p == nil || p.stratBoard.ID != board.ID {
		t.Fatalf("board not opened")
	}
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Frame()
	mb := p.mapBounds

	a.armStratPlacement(p, &stratPlacement{
		kind:  tactical.TokenAgent,
		shape: tactical.ShapePoint,
		team:  "attacker",
		label: "Jett",
	})
	tt.ClickAt(mb.X+mb.W*0.4, mb.Y+mb.H*0.4)
	tt.Frame()
	if p.stratArmed != nil {
		t.Fatalf("agent placement should auto-disarm after click")
	}
	if got := len(p.currentStratStep().Tokens); got != 1 {
		t.Fatalf("tokens = %d, want 1", got)
	}

	tt.Key(ui.Ctrl, ui.KeyZ)
	tt.Frame()
	if got := len(p.currentStratStep().Tokens); got != 0 {
		t.Fatalf("after Ctrl+Z: tokens = %d, want 0", got)
	}
	tt.Key(ui.Ctrl, ui.KeyY)
	tt.Frame()
	if got := len(p.currentStratStep().Tokens); got != 1 {
		t.Fatalf("after Ctrl+Y: tokens = %d, want 1", got)
	}

	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyD)
	tt.Frame()
	if got := len(p.currentStratStep().Tokens); got != 2 {
		t.Fatalf("after Ctrl+D: tokens = %d, want 2", got)
	}

	step := p.currentStratStep()
	smoke := step.AddToken(tactical.BoardToken{
		Kind:     tactical.TokenSmoke,
		Shape:    tactical.ShapeCircle,
		Label:    "煙",
		X:        100,
		Y:        200,
		RadiusCm: tactical.DefaultSmokeRadiusCm,
	})
	if !smoke.RangeVisible() {
		t.Fatalf("smoke should show range by default")
	}
	step.SetTokenShowRange(smoke.ID, false)
	if step.FindToken(smoke.ID).RangeVisible() {
		t.Fatalf("smoke range should be hidden after SetTokenShowRange(false)")
	}
	if !step.SendTokenToBack(smoke.ID) || step.Tokens[0].ID != smoke.ID {
		t.Fatalf("SendTokenToBack failed")
	}
	if !step.BringTokenToFront(smoke.ID) || step.Tokens[len(step.Tokens)-1].ID != smoke.ID {
		t.Fatalf("BringTokenToFront failed")
	}

	wall := step.AddToken(tactical.BoardToken{
		Kind:  tactical.TokenWall,
		Shape: tactical.ShapeWall,
		Label: "壁",
		X:     0,
		Y:     0,
		EndX:  1000,
		EndY:  0,
	})
	step.MoveTokenBy(wall.ID, 50, -30)
	gotWall := step.FindToken(wall.ID)
	if gotWall.X != 50 || gotWall.Y != -30 || gotWall.EndX != 1050 || gotWall.EndY != -30 {
		t.Fatalf("MoveTokenBy wall = %+v", gotWall)
	}
	step.MoveTokenEnd(wall.ID, 1200, 400)
	if gotWall.EndX != 1200 || gotWall.EndY != 400 {
		t.Fatalf("MoveTokenEnd wall = %+v", gotWall)
	}
}

func TestStratBoardShareSnapshotIncludesTokensAndNotes(t *testing.T) {
	h := newPickerHarness(t)
	a := h.app
	seedStratTestAgents(a)
	board, err := a.CreateAndOpenStratBoard("Share Strat", "ascent", tactical.SideAttack)
	if err != nil {
		t.Fatalf("CreateAndOpenStratBoard: %v", err)
	}
	p := a.rep
	p.currentStratStep().Notes = "A main split"
	p.currentStratStep().AddToken(tactical.BoardToken{
		Kind:     tactical.TokenSmoke,
		Shape:    tactical.ShapeCircle,
		Label:    "煙",
		X:        100,
		Y:        200,
		RadiusCm: tactical.DefaultSmokeRadiusCm,
	})
	snap := a.shareSnapshot(p)
	if snap.ReplayID != board.ID {
		t.Fatalf("ReplayID = %q, want %q", snap.ReplayID, board.ID)
	}
	if len(snap.Tokens["0"]) != 1 {
		t.Fatalf("Tokens[0] = %d, want 1", len(snap.Tokens["0"]))
	}
	if snap.StepNotes["0"] != "A main split" {
		t.Fatalf("StepNotes[0] = %q, want A main split", snap.StepNotes["0"])
	}
}

func TestStratBoardZeroLayoutJumpAndUnifiedDistance(t *testing.T) {
	h := newPickerHarness(t)
	a := h.app
	seedStratTestAgents(a)
	tt := ui.NewTester(a.View, 1280, 820)
	tt.Frame()
	if err := tt.Click("戦術ボード"); err != nil {
		t.Fatalf("click 戦術ボード: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Ascent"); err != nil {
		t.Fatalf("click Ascent: %v", err)
	}
	tt.Frame()
	if err := tt.Click("ボードを作成して開く"); err != nil {
		t.Fatalf("click ボードを作成して開く: %v", err)
	}
	tt.Frame()
	p := a.rep
	baseH := p.mapBounds.H
	if baseH < 300 {
		t.Fatalf("unexpected map height %.1f", baseH)
	}
	if err := tt.Click("エージェントを選択: Jett"); err != nil {
		t.Fatalf("click Jett: %v", err)
	}
	tt.Frame()
	if p.mapBounds.H != baseH {
		t.Fatalf("map height jumped on token select: %.1f -> %.1f", baseH, p.mapBounds.H)
	}
	if err := tt.Click("線"); err != nil {
		t.Fatalf("click 線: %v", err)
	}
	tt.Frame()
	if p.mapBounds.H != baseH {
		t.Fatalf("map height jumped on Line tool: %.1f -> %.1f", baseH, p.mapBounds.H)
	}
	if err := tt.Click("距離"); err != nil {
		t.Fatalf("click 距離 toggle: %v", err)
	}
	tt.Frame()
	if !p.lineShowDist {
		t.Fatal("expected lineShowDist to be enabled")
	}
	mb := p.mapBounds
	drag(p, mb.X+mb.W*0.30, mb.Y+mb.H*0.60, mb.X+mb.W*0.65, mb.Y+mb.H*0.35)
	tt.Frame()
	if len(p.annotations) != 1 || p.annotations[0].Label == "" {
		t.Fatalf("expected drawn line with distance label, got %+v", p.annotations)
	}
}

func TestLeftHandValoPlantToggleShortcuts(t *testing.T) {
	h := newPickerHarness(t)
	a := h.app
	seedStratTestAgents(a)
	tt := ui.NewTester(a.View, 1280, 820)
	tt.Frame()
	if err := tt.Click("戦術ボード"); err != nil {
		t.Fatalf("click 戦術ボード: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Ascent"); err != nil {
		t.Fatalf("click Ascent: %v", err)
	}
	tt.Frame()
	if err := tt.Click("ボードを作成して開く"); err != nil {
		t.Fatalf("click ボードを作成して開く: %v", err)
	}
	tt.Frame()
	p := a.rep

	tt.Key(0, ui.KeyD)
	tt.Frame()
	if p.tool != toolPen && p.tool != toolArrow {
		t.Fatalf("D should enter line mode, got %v", p.tool)
	}
	firstLineTool := p.tool
	tt.Key(0, ui.KeyS)
	tt.Frame()
	if p.tool == firstLineTool || (p.tool != toolPen && p.tool != toolArrow) {
		t.Fatalf("S should toggle straight/freehand, got %v (was %v)", p.tool, firstLineTool)
	}
	tt.Key(0, ui.KeyG)
	tt.Frame()
	if !p.lineShowDist {
		t.Fatal("G should toggle lineShowDist ON")
	}
	tt.Key(0, ui.KeyD)
	tt.Frame()
	if p.tool != toolPan {
		t.Fatalf("2nd D press should return to Select mode, got %v", p.tool)
	}
	tt.Key(0, ui.KeyE)
	tt.Frame()
	if p.tool != toolEraser {
		t.Fatalf("E should enter eraser, got %v", p.tool)
	}
	tt.Key(0, ui.KeyE)
	tt.Frame()
	if p.tool != toolPan {
		t.Fatalf("2nd E press should return to Select mode, got %v", p.tool)
	}
	if err := tt.Click("エージェントを選択: Jett"); err != nil {
		t.Fatalf("click Jett: %v", err)
	}
	tt.Frame()
	if len(p.currentStratStep().Tokens) != 1 {
		t.Fatalf("expected 1 token placed")
	}
	tt.Key(0, ui.KeyX)
	tt.Frame()
	if len(p.currentStratStep().Tokens) != 0 {
		t.Fatalf("X should delete selected token, got %d", len(p.currentStratStep().Tokens))
	}
}
