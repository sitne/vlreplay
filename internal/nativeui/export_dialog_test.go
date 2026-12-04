package nativeui

// Dialog tests for the React-parity export controls: the 購入フェーズ radios
// (EXP-4), the 再生速度 radios (EXP-5), the team-name inputs (EXP-9), the
// 範囲指定 range (EXP-3), the drawings checkbox visibility (EXP-10) and the
// progress read-out's round/ETA line (EXP-12).

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// openExportDialogForTest opens the export dialog on the harness replay and
// returns the tester with a built first frame. The window is tall so every
// section (the settings and the progress/result body) is on screen without
// scrolling, which is what the clicks need.
func openExportDialogForTest(t *testing.T) (*pickerHarness, *ui.Tester) {
	t.Helper()
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	h.app.SetExportOpen(true)
	tt := ui.NewTester(h.app.View, 1100, 1100)
	tt.Frame()
	return h, tt
}

// TestExportDialogTimelineControls checks the 購入フェーズ and 再生速度 radios
// change the dialog state and reach the snapshot.
func TestExportDialogTimelineControls(t *testing.T) {
	h, tt := openExportDialogForTest(t)
	st := &h.app.export

	if err := tt.Click("3倍速で早送り"); err != nil {
		t.Fatalf("click 3倍速で早送り: %v", err)
	}
	tt.Frame()
	if st.buyMode != exportBuyFast3x {
		t.Errorf("buy mode after 3倍速で早送り = %v, want fast3x", st.buyMode)
	}
	if err := tt.Click("通常通り含める"); err != nil {
		t.Fatalf("click 通常通り含める: %v", err)
	}
	tt.Frame()
	if st.buyMode != exportBuyNormal {
		t.Errorf("buy mode after 通常通り含める = %v, want normal", st.buyMode)
	}
	if err := tt.Click("開始2秒前から（推奨）"); err != nil {
		t.Fatalf("click 開始2秒前から（推奨）: %v", err)
	}
	tt.Frame()
	if st.buyMode != exportBuySkip2s {
		t.Errorf("buy mode after 開始2秒前から（推奨） = %v, want skip2s", st.buyMode)
	}

	for _, speed := range []float64{1, 1.5, 2} {
		if err := tt.Click(exportSpeedLabelForClick(speed)); err != nil {
			t.Fatalf("click speed %v: %v", speed, err)
		}
		tt.Frame()
		if !exportSpeedEquals(st.speed, speed) {
			t.Errorf("speed after clicking its radio = %v, want %v", st.speed, speed)
		}
	}

	// The settings the snapshot captures carry the timeline choices, and the
	// timeline builder's frame count follows them.
	st.buyMode = exportBuySkip2s
	st.speed = 1
	snap, err := h.app.buildExportSnapshot(h.app.rep, st.currentSettings())
	if err != nil {
		t.Fatalf("buildExportSnapshot: %v", err)
	}
	if snap.settings.buyMode != exportBuySkip2s || snap.settings.speed != 1 {
		t.Errorf("snapshot timeline settings = %v/%v, want skip2s/1",
			snap.settings.buyMode, snap.settings.speed)
	}
	if got, want := len(snap.frames), len(exportTimeline(h.app.rep.bundle, snap.span, snap.settings)); got != want {
		t.Errorf("snapshot frames = %d, want the builder's %d", got, want)
	}
}

// exportSpeedLabelForClick is the button label of a speed choice, as the dialog
// renders it ("1x", "1.5x", "2x").
func exportSpeedLabelForClick(speed float64) string {
	return strconv.FormatFloat(speed, 'g', -1, 64) + "x"
}

// TestExportDialogTeamNames checks the DEF/ATK team-name inputs (EXP-9): typing
// changes the dialog state, the snapshot carries the names, and the filename
// hint is prefixed with them as React's download name is.
func TestExportDialogTeamNames(t *testing.T) {
	h, tt := openExportDialogForTest(t)
	st := &h.app.export

	typeName := func(placeholder, name string) {
		t.Helper()
		info, ok := tt.Access(placeholder)
		if !ok {
			t.Fatalf("%q input is missing; texts: %q", placeholder, tt.Texts())
		}
		tt.ClickAt(info.Bounds.X+12, info.Bounds.Y+info.Bounds.H/2)
		tt.Frame()
		tt.Type(name)
		tt.Frame()
	}
	typeName("DEF開始チーム名", "OZE")
	typeName("ATK開始チーム名", "CGA")
	if st.defName != "OZE" || st.atkName != "CGA" {
		t.Fatalf("team names = %q/%q, want OZE/CGA", st.defName, st.atkName)
	}

	snap, err := h.app.buildExportSnapshot(h.app.rep, st.currentSettings())
	if err != nil {
		t.Fatalf("buildExportSnapshot: %v", err)
	}
	if snap.settings.defName != "OZE" || snap.settings.atkName != "CGA" {
		t.Errorf("snapshot team names = %q/%q, want OZE/CGA",
			snap.settings.defName, snap.settings.atkName)
	}
	if !strings.Contains(snap.filenameHint, "OZE vs CGA") {
		t.Errorf("filename hint = %q, want the team label", snap.filenameHint)
	}

	// A burned frame's scoreboard carries the names: the HUD's names resolve
	// from the snapshot and swap when the start-defence team attacks.
	frame := snap.frameAt(len(snap.frames) / 2)
	if frame.attackerStart == teamAttacker {
		if def, atk := exportScoreboardNames(snap, frame); def != "OZE" || atk != "CGA" {
			t.Errorf("scoreboard names = %q/%q, want OZE/CGA", def, atk)
		}
	}
}

// TestExportDialogCustomRange checks the 範囲指定 choice (EXP-3) switches the
// range mode, shows the round number inputs, and that stepping them changes the
// exported span.
func TestExportDialogCustomRange(t *testing.T) {
	h := newExportHarness(t)
	// Add a three-round replay so the custom range has something to move over.
	writeV2TMatch(t, filepath.Join(h.paths.V2TLibraryDir, "matches"),
		"export-three", "lotus", 3, 2000, "Munchkin", time.Now())
	h.app.Reload()
	if err := h.app.Open("export-three"); err != nil {
		t.Fatalf("Open(export-three): %v", err)
	}
	h.app.SetExportOpen(true)
	tt := ui.NewTester(h.app.View, 1100, 1100)
	tt.Frame()
	st := &h.app.export

	if err := tt.Click("範囲指定"); err != nil {
		t.Fatalf("click 範囲指定: %v", err)
	}
	tt.Frame()
	if st.rangeMode != exportRangeCustom {
		t.Fatalf("range mode after 範囲指定 = %v, want custom", st.rangeMode)
	}
	// The inputs start at the first and last round.
	if st.fromRound != 1 || st.toRound != 3 {
		t.Fatalf("custom range = %v〜%v, want 1〜3", st.fromRound, st.toRound)
	}
	span := exportSpanAtMode(h.app.rep.bundle, h.app.rep.clock.T(), st.currentSettings())
	if span.firstRound != 0 || span.lastRound != 2 {
		t.Fatalf("custom span rounds = %d-%d, want 0-2", span.firstRound, span.lastRound)
	}

	// Step the start round up with the number input's Increase button.
	var increases []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == "Increase" {
			increases = append(increases, info)
		}
	}
	if len(increases) < 2 {
		t.Fatalf("the custom range's steppers are missing (found %d Increase buttons)", len(increases))
	}
	tt.ClickAt(increases[0].Bounds.X+increases[0].Bounds.W/2, increases[0].Bounds.Y+increases[0].Bounds.H/2)
	tt.Frame()
	if st.fromRound != 2 {
		t.Fatalf("start round after Increase = %v, want 2", st.fromRound)
	}
	span = exportSpanAtMode(h.app.rep.bundle, h.app.rep.clock.T(), st.currentSettings())
	if span.firstRound != 1 || span.lastRound != 2 {
		t.Fatalf("custom span after stepping = %d-%d, want 1-2", span.firstRound, span.lastRound)
	}

	// Switching back to 現在のラウンド clears the mode again.
	if err := tt.Click("現在のラウンド"); err != nil {
		t.Fatalf("click 現在のラウンド: %v", err)
	}
	tt.Frame()
	if st.rangeMode != exportRangeCurrent {
		t.Errorf("range mode after 現在のラウンド = %v, want current", st.rangeMode)
	}
}

// TestExportDrawingsCheckboxVisibility checks EXP-10: the 注釈 checkbox only
// shows when the export would burn a drawing, and its state reaches the
// snapshot.
func TestExportDrawingsCheckboxVisibility(t *testing.T) {
	h, tt := openExportDialogForTest(t)
	st := &h.app.export
	if tt.HasText("注釈（ドローイング）を含める") {
		t.Fatalf("the drawings checkbox shows with no drawings; texts: %q", tt.Texts())
	}
	// Give the session a stroke: the checkbox appears.
	h.app.rep.drawRound = 0
	h.app.rep.roundIndex = 0
	h.app.rep.annotations = exportTestStroke("ann-hud", colorGold)
	tt.Frame()
	if !tt.HasText("注釈（ドローイング）を含める") {
		t.Fatalf("the drawings checkbox is missing with a drawing; texts: %q", tt.Texts())
	}
	if !st.includeDrawings {
		t.Fatalf("includeDrawings = false, want the default on")
	}
	if err := tt.Click("注釈（ドローイング）を含める"); err != nil {
		t.Fatalf("click 注釈（ドローイング）を含める: %v", err)
	}
	tt.Frame()
	if st.includeDrawings {
		t.Error("the drawings checkbox did not clear includeDrawings")
	}
	snap, err := h.app.buildExportSnapshot(h.app.rep, st.currentSettings())
	if err != nil {
		t.Fatalf("buildExportSnapshot: %v", err)
	}
	if len(snap.drawings) != 0 {
		t.Errorf("snapshot drawings = %d, want none with the option off", len(snap.drawings))
	}
}

// TestExportProgressShowsPercentAndETA checks the collapsed progress read-out of
// design audit F-31: the bar's percentage and the ETA, with the deleted frame,
// round and stage read-outs staying gone.
func TestExportProgressShowsPercentAndETA(t *testing.T) {
	h, tt := openExportDialogForTest(t)
	st := &h.app.export
	st.phase = exportRendering
	st.done, st.total = 10, 100
	st.current = 1000
	st.started = time.Now().Add(-2 * time.Second)
	st.events = make(chan exportEvent, 4)
	tt.Frame()
	if !tt.HasText("10%") {
		t.Errorf("the progress read-out has no percentage; texts: %q", tt.Texts())
	}
	if !tt.HasText("残り約") {
		t.Errorf("the progress read-out has no ETA; texts: %q", tt.Texts())
	}
	// The deleted frame counter, round and elapsed-time read-outs stay gone. The
	// replay behind the dialog is not counted: its own dock keeps the round and
	// its round row keeps the elapsed time.
	for _, text := range tt.Texts() {
		if strings.Contains(text, "10 / 100") || strings.HasPrefix(text, "1 / 1 · ") ||
			strings.Contains(text, "エンコードを仕上げています") {
			t.Errorf("the progress read-out still shows the deleted detail %q", text)
		}
	}
}
