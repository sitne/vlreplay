package nativeui

// Tests for the video export's frame math, its offscreen renderer and the
// export dialog. They need no ffmpeg and no real replay: the renderer paints a
// synthetic map, two synthetic players and a synthetic kill, and the dialog
// tests run over the picker harness's temp library.

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/videoexport"
)

// exportTestFrameSize is the renderer test's frame size: 1280×720, the smallest
// size the manager accepts.
var exportTestFrameSize = [2]int{1280, 720}

// exportTestVisual builds a frame with a defender at the world origin (the map
// centre) and an attacker at (2000, 2000) (the lower right quadrant after the
// 90° rotation), plus one kill for the kill feed.
func exportTestVisual() *frameVisual {
	v := &frameVisual{}
	v.players[0] = playerVisual{
		present: true, slot: 0, team: teamDefender,
		agentName: "Omen", agentUUID: "agent-defender", label: "Defender",
		hp: 100, shield: 50, alive: true, weapon: "Vandal",
		x: 0, y: 0, yaw: 90, poseValid: true,
	}
	v.players[1] = playerVisual{
		present: true, slot: 1, team: teamAttacker,
		agentName: "Jett", agentUUID: "agent-attacker", label: "Attacker",
		hp: 40, shield: 0, alive: true, weapon: "Operator",
		x: 2000, y: 2000, yaw: 270, poseValid: true,
	}
	v.order = []int{0, 1}
	v.feed = []feedRow{{
		killerName: "Defender", victimName: "Attacker",
		killerTeam: teamDefender, victimTeam: teamAttacker,
		weapon: "Vandal", headshot: true, tMs: 12_000,
	}}
	return v
}

// exportTestFullVisual builds a frame with all ten players: five defenders on
// slots 0-4 and five attackers on slots 5-9, so the burned-in HUD draws both
// full card rows. One defender carries the spike.
func exportTestFullVisual() *frameVisual {
	v := &frameVisual{}
	agents := []struct{ name, uuid, weapon string }{
		{"Omen", "agent-0", "Vandal"}, {"Jett", "agent-1", "Operator"},
		{"Sage", "agent-2", "Phantom"}, {"Sova", "agent-3", "Classic"},
		{"Brimstone", "agent-4", "Odin"}, {"Raze", "agent-5", "Vandal"},
		{"Cypher", "agent-6", "Ghost"}, {"Reyna", "agent-7", "Spectre"},
		{"Killjoy", "agent-8", "Judge"}, {"Viper", "agent-9", "Bulldog"},
	}
	for slot := 0; slot < 10; slot++ {
		team := teamDefender
		if slot >= 5 {
			team = teamAttacker
		}
		agent := agents[slot]
		v.players[slot] = playerVisual{
			present: true, slot: slot, team: team,
			agentName: agent.name, agentUUID: agent.uuid,
			label: "P" + strconv.Itoa(slot+1), subject: "subject-" + strconv.Itoa(slot),
			hp: 100 - slot*3, shield: 50 - slot*4, alive: slot != 3,
			weapon: agent.weapon, hasSpike: slot == 0,
			x: float64(slot-5) * 1500, y: float64(slot) * 700, yaw: float64(slot * 36),
		}
		v.order = append(v.order, slot)
	}
	v.feed = []feedRow{{
		killerName: "P1", victimName: "P6",
		killerTeam: teamDefender, victimTeam: teamAttacker,
		weapon: "Vandal", headshot: true, tMs: 12_000,
	}}
	return v
}

// exportTestSnapshot builds a snapshot over the synthetic map and the two
// synthetic players. include* choose the overlay parts; the caller passes the
// frame to renderExportFrame so each test can also vary the per-frame data.
func exportTestSnapshot(t *testing.T, opts exportSettings) *exportSnapshot {
	t.Helper()
	icon := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range icon.Pix {
		icon.Pix[i] = 0x70
	}
	icons := map[string]*ui.Bitmap{
		"agent-defender": ui.NewBitmap(icon),
		"agent-attacker": ui.NewBitmap(icon),
	}
	for slot := 0; slot < 10; slot++ {
		icons["agent-"+strconv.Itoa(slot)] = ui.NewBitmap(icon)
	}
	scene := &replaySession{
		id:          "export-test",
		title:       "テストリプレイ",
		mapName:     "テスト",
		mapAsset:    testMapAsset(),
		rotation:    90,
		icons:       icons,
		iconScale:   exportIconScale(opts.width, opts.height),
		zoom:        1,
		focusedSlot: focusNone,
		hoverSlot:   focusNone,
	}
	snap := &exportSnapshot{
		settings:     opts,
		width:        opts.width,
		height:       opts.height,
		fps:          opts.fps,
		quality:      opts.quality,
		filenameHint: "テストリプレイ R1",
		title:        "テストリプレイ",
		mapName:      "テスト",
		span:         exportSpan{startMs: 0, endMs: 30_000, ok: true},
		scene:        scene,
		theme:        newTheme(),
		// A small synthetic kill feed art cache: the player cards resolve their
		// weapon pictures through it, and a snapshot with no art falls back to
		// the weapon names.
		feedArt: newKillFeedArt(),
	}
	if opts.includeDrawings {
		ann := session.TacticalAnnotation{
			ID:    "ann-test",
			Kind:  annotationKindPen,
			Color: colorGold,
			Points: [][2]float64{
				{-3000, -3000},
				{3000, 3000},
			},
		}
		snap.drawings = map[int]exportDrawing{
			0: {annotations: []session.TacticalAnnotation{ann}},
		}
	}
	return snap
}

// exportTestFrame is the per-frame data the renderer tests paint.
func exportTestFrame() *exportFrame {
	return &exportFrame{
		tMs:           12_000,
		roundIndex:    0,
		roundNumber:   3,
		roundCount:    12,
		phaseLabel:    "ライブ",
		roundPhase:    "live",
		attackerStart: teamAttacker,
		clockText:     "1:12",
		defScore:      7,
		atkScore:      5,
		weapons:       [10]string{0: "Vandal", 1: "Operator"},
		visual:        exportTestVisual(),
		annotations:   nil,
	}
}

// exportTestFullFrame is exportTestFrame with all ten players, for the burned-in
// HUD cards.
func exportTestFullFrame() *exportFrame {
	f := exportTestFrame()
	f.visual = exportTestFullVisual()
	for slot := 0; slot < 10; slot++ {
		f.weapons[slot] = f.visual.players[slot].weapon
	}
	return f
}

// exportTestFrameWithDrawings is exportTestFrame with the round's drawings.
func exportTestFrameWithDrawings(snap *exportSnapshot) *exportFrame {
	f := exportTestFrame()
	if d, ok := snap.drawings[0]; ok {
		f.annotations = d.annotations
	}
	return f
}

// TestExportDrawingsPerRound checks the snapshot's drawings are keyed per round:
// every persisted round's marks — a v1 ruler slot among them — are copied, and
// the showing round's live (possibly unsaved) state wins over its stored copy,
// so a whole-replay export paints each round's own drawings.
func TestExportDrawingsPerRound(t *testing.T) {
	p := &replaySession{drawRound: 2, roundIndex: 2}
	p.sess = session.SessionData{Drawings: map[string]session.RoundDrawing{
		"0": {Annotations: exportTestStroke("ann-r0", colorGold)},
		"1": {Ruler: &session.RulerMeasurement{Start: [2]float64{0, 0}, End: [2]float64{100, 100}}},
		"2": {Annotations: exportTestStroke("ann-stale", colorGold)},
	}}
	p.annotations = exportTestStroke("ann-live", colorAccent)
	a := &App{}
	got := a.exportDrawings(p)
	if len(got) != 3 {
		t.Fatalf("drawings rounds = %d, want 3", len(got))
	}
	if d := got[0]; len(d.annotations) != 1 || d.annotations[0].ID != "ann-r0" {
		t.Errorf("round 0 drawings = %+v, want its stored stroke", d)
	}
	if d := got[1]; len(d.annotations) != 1 || d.annotations[0].Kind != annotationKindRuler {
		t.Errorf("round 1 drawings = %+v, want its ruler slot as a ruler mark", d)
	}
	if d := got[2]; len(d.annotations) != 1 || d.annotations[0].ID != "ann-live" {
		t.Errorf("round 2 drawings = %+v, want the live stroke over the stored one", d)
	}
	// The copy is independent of the live session.
	got[2].annotations[0].Points[0][0] = 12345
	if p.annotations[0].Points[0][0] == 12345 {
		t.Error("the snapshot's drawings alias the live session's points")
	}
}

// TestRenderExportFrameSizeAndPlayers checks renderExportFrame returns an image
// of exactly the requested size, that it is not a blank frame, and that each
// player's team color is painted at the map position the viewport projects them
// to.
func TestRenderExportFrameSizeAndPlayers(t *testing.T) {
	opts := exportSettings{
		width: exportTestFrameSize[0], height: exportTestFrameSize[1], fps: 30,
		includeHUD: true, includeKillFeed: true,
	}
	snap := exportTestSnapshot(t, opts)
	frame := exportTestFrame()
	img := renderExportFrame(snap, frame)
	if img == nil {
		t.Fatal("renderExportFrame returned nil")
	}
	if got := img.Bounds().Dx(); got != opts.width {
		t.Errorf("frame width = %d, want %d", got, opts.width)
	}
	if got := img.Bounds().Dy(); got != opts.height {
		t.Errorf("frame height = %d, want %d", got, opts.height)
	}
	if got := countDistinctColors(img, 4); got < 8 {
		t.Errorf("frame has %d distinct colors, want a painted map with players and an overlay", got)
	}

	// Where the map viewport puts each player: the same projection the replay
	// screen uses, over the map region below the burned-in HUD band.
	k := exportOverlayScale(opts.width)
	mapBounds := exportMapBounds(opts.includeHUD, k, ui.Rect{W: float32(opts.width), H: float32(opts.height)})
	vp := newMapViewportZoom(mapBounds, 1, 0, 0)
	for _, tc := range []struct {
		name   string
		pv     playerVisual
		color  ui.Color
		radius int
	}{
		{"defender", frame.visual.players[0], ui.Hex(colorDefender), int(snap.scene.iconRadius(vp)) + 3},
		{"attacker", frame.visual.players[1], ui.Hex(colorAttacker), int(snap.scene.iconRadius(vp)) + 3},
	} {
		x, y := vp.worldToCanvas(snap.scene.mapAsset, snap.scene.rotation, tc.pv.x, tc.pv.y)
		if got := countColor(img, imgAround(float32(x), float32(y), tc.radius), tc.color); got == 0 {
			t.Errorf("%s: no team color pixels around (%v, %v)", tc.name, x, y)
		}
	}
}

// TestRenderExportFrameCustomSize checks the square and 1080p sizes too: the
// frame is exactly the requested size at every allowed resolution.
func TestRenderExportFrameCustomSize(t *testing.T) {
	for _, size := range [][2]int{{1920, 1080}, {1080, 1080}} {
		snap := exportTestSnapshot(t, exportSettings{width: size[0], height: size[1], fps: 30})
		img := renderExportFrame(snap, exportTestFrame())
		if img.Bounds().Dx() != size[0] || img.Bounds().Dy() != size[1] {
			t.Errorf("%dx%d export rendered %v", size[0], size[1], img.Bounds())
		}
	}
}

// TestRenderExportFrameDrawingsOption checks the tactical drawings are painted
// only when the 注釈 option is on.
func TestRenderExportFrameDrawingsOption(t *testing.T) {
	on := exportTestSnapshot(t, exportSettings{
		width: exportTestFrameSize[0], height: exportTestFrameSize[1], fps: 30,
		includeDrawings: true,
	})
	off := exportTestSnapshot(t, exportSettings{
		width: exportTestFrameSize[0], height: exportTestFrameSize[1], fps: 30,
		includeDrawings: false,
	})
	full := image.Rect(0, 0, exportTestFrameSize[0], exportTestFrameSize[1])
	goldOn := countColor(renderExportFrame(on, exportTestFrameWithDrawings(on)), full, ui.Hex(colorGold))
	goldOff := countColor(renderExportFrame(off, exportTestFrameWithDrawings(off)), full, ui.Hex(colorGold))
	if goldOn <= goldOff {
		t.Errorf("gold stroke pixels with drawings = %d, without = %d, want the stroke painted", goldOn, goldOff)
	}
	if goldOff != 0 {
		t.Errorf("drawings disabled but %d gold pixels painted", goldOff)
	}
}

// TestRenderExportFrameHUDAndKillFeedOptions checks the HUD overlay and the kill
// feed are painted only when their options are on, by comparing pixels.
func TestRenderExportFrameHUDAndKillFeedOptions(t *testing.T) {
	base := exportSettings{width: exportTestFrameSize[0], height: exportTestFrameSize[1], fps: 30}
	withHUD := base
	withHUD.includeHUD = true
	noHUD := base
	imgHUD := renderExportFrame(exportTestSnapshot(t, withHUD), exportTestFrame())
	imgNoHUD := renderExportFrame(exportTestSnapshot(t, noHUD), exportTestFrame())
	if diff := countDifferentPixels(imgHUD, imgNoHUD); diff < 500 {
		t.Errorf("HUD on vs off differ in %d pixels, want the score/clock overlay painted", diff)
	}

	withFeed := base
	withFeed.includeKillFeed = true
	noFeed := base
	imgFeed := renderExportFrame(exportTestSnapshot(t, withFeed), exportTestFrame())
	imgNoFeed := renderExportFrame(exportTestSnapshot(t, noFeed), exportTestFrame())
	if diff := countDifferentPixels(imgFeed, imgNoFeed); diff == 0 {
		t.Error("kill feed on vs off render identically, want the feed rows painted")
	}

	// A frame without kills paints no kill feed even when the option is on.
	empty := exportTestFrame()
	empty.visual = &frameVisual{}
	imgEmptyFeed := renderExportFrame(exportTestSnapshot(t, withFeed), empty)
	imgEmptyNoFeed := renderExportFrame(exportTestSnapshot(t, noFeed), empty)
	if diff := countDifferentPixels(imgEmptyFeed, imgEmptyNoFeed); diff != 0 {
		t.Errorf("a frame without kills drew %d kill-feed pixels", diff)
	}
}

// TestExportDialogOpenAndDefaults checks the 書き出し button opens the dialog
// with React's defaults (current round, skip2s buy phase, 2× speed, 720p,
// 30 fps, light quality), the full set of controls, and that 閉じる closes it.
func TestExportDialogOpenAndDefaults(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if err := tt.Click("書き出し"); err != nil {
		t.Fatalf("click 書き出し: %v", err)
	}
	tt.Frame()
	if !h.app.export.open {
		t.Fatalf("書き出し did not open the export dialog; texts: %q", tt.Texts())
	}
	for _, want := range []string{
		"動画書き出し", "範囲", "現在のラウンド", "全体", "範囲指定",
		"購入フェーズ", "開始2秒前から（推奨）", "3倍速で早送り", "通常通り含める",
		"再生速度", "1x", "1.5x", "2x",
		"解像度", "720p (1280×720)", "1080p (1920×1080)", "1080×1080 (1:1)",
		"FPS", "30 fps", "24 fps", "品質", "軽量", "標準", "高画質",
		"チーム名（任意・攻守交代に自動追従）", "スコア/時計を焼き込む", "キルフィードを焼き込む",
		"書き出しを開始",
	} {
		if !tt.HasText(want) {
			t.Errorf("export dialog does not show %q; texts: %q", want, tt.Texts())
		}
	}
	st := &h.app.export
	if st.rangeMode != exportRangeCurrent {
		t.Errorf("default range = %v, want the current round", st.rangeMode)
	}
	if st.buyMode != exportBuySkip2s {
		t.Errorf("default buy mode = %v, want skip2s", st.buyMode)
	}
	if st.speed != exportDefaultSpeed {
		t.Errorf("default speed = %v, want %v", st.speed, exportDefaultSpeed)
	}
	if st.sizeIndex() != 0 || st.qualityIndex() != 0 {
		t.Errorf("default size/quality = %d/%d, want 720p/discord", st.sizeIndex(), st.qualityIndex())
	}
	if st.fps != exportFPSChoices[0] {
		t.Errorf("default fps = %d, want %d", st.fps, exportFPSChoices[0])
	}
	if !st.includeDrawings || !st.includeHUD || !st.includeKillFeed {
		t.Errorf("overlay options default off: drawings=%v hud=%v feed=%v",
			st.includeDrawings, st.includeHUD, st.includeKillFeed)
	}
	// The 範囲指定 inputs start at the first and last round.
	if st.fromRound != 1 || st.toRound != 1 {
		t.Errorf("default custom range = %v〜%v, want 1〜1 (one round)", st.fromRound, st.toRound)
	}
	// EXP-10: the harness replay has no drawings, so the checkbox is hidden.
	if tt.HasText("注釈（ドローイング）を含める") {
		t.Errorf("the drawings checkbox shows with no drawings to burn; texts: %q", tt.Texts())
	}

	// Both FPS choices are ones the manager encodes (EXP-8): no permanently
	// disabled control is shown.
	if h.app.export.caps.Available {
		for _, fps := range exportFPSChoices {
			info, ok := tt.Access(fmt.Sprintf("%d fps", fps))
			if !ok {
				t.Errorf("%d fps choice is missing; texts: %q", fps, tt.Texts())
				continue
			}
			if info.Disabled && exportFPSSupported(h.app.export.caps, fps) {
				t.Errorf("%d fps choice is disabled although the encoder supports it", fps)
			}
		}
	}

	if err := tt.Click("閉じる"); err != nil {
		t.Fatalf("click 閉じる: %v", err)
	}
	tt.Frame()
	if h.app.export.open {
		t.Error("閉じる did not close the export dialog")
	}
}

// TestSetExportOpen checks the exported hook the integrator/startup flag can use.
func TestSetExportOpen(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	h.app.SetExportOpen(true)
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if !h.app.export.open || !tt.HasText("動画書き出し") {
		t.Fatalf("SetExportOpen(true) did not show the dialog; texts: %q", tt.Texts())
	}
	h.app.SetExportOpen(false)
	tt.Frame()
	if h.app.export.open || tt.HasText("動画書き出し") {
		t.Error("SetExportOpen(false) did not close the dialog")
	}
}

// TestExportDialogFfmpegUnavailable checks the dialog reports a missing ffmpeg
// and disables the 書き出し button, with fake capabilities.
func TestExportDialogFfmpegUnavailable(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	h.app.exportAPI = &fakeExportBackend{caps: fakeCaps(false)}
	h.app.SetExportOpen(true)
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if !tt.HasText("ffmpeg が見つかりません。PATH に追加してから再起動してください。") {
		t.Errorf("the dialog does not report the missing ffmpeg; texts: %q", tt.Texts())
	}
	info, ok := tt.Access("書き出しを開始")
	if !ok || !info.Disabled {
		t.Errorf("書き出しを開始 = %+v (found %v), want it disabled without ffmpeg", info, ok)
	}
	// Clicking it does nothing: the phase stays idle and no session starts.
	if err := tt.Click("書き出しを開始"); err == nil {
		tt.Frame()
	}
	if h.app.export.phase != exportIdle || h.app.export.pendingStart {
		t.Errorf("phase after clicking a disabled start = %v (pending %v), want idle",
			h.app.export.phase, h.app.export.pendingStart)
	}
}

// TestExportCancelSignal checks the キャンセル button sets the worker's cancel
// signal, and the worker's cancelled event returns the dialog to idle.
func TestExportCancelSignal(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	st := &h.app.export
	h.app.SetExportOpen(true)
	st.phase = exportRendering
	st.done, st.total = 10, 100
	st.exportID = "0123456789abcdef"
	st.events = make(chan exportEvent, 4)
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if err := tt.Click("キャンセル"); err != nil {
		t.Fatalf("click キャンセル: %v", err)
	}
	tt.Frame()
	if !st.cancel.Load() {
		t.Error("キャンセル did not set the cancel signal")
	}
	// The worker reports back; the next frame applies it and the dialog idles.
	st.events <- exportEvent{kind: exportEventCancelled}
	tt.Frame()
	if st.phase != exportIdle {
		t.Errorf("phase after the cancelled event = %v, want idle", st.phase)
	}
	if st.events != nil {
		t.Error("the event channel was not released after the cancelled event")
	}
}

// TestExportProgressToDoneWithFakeBackend runs a whole export through the UI with
// a fake encoder, checking the progress events reach the dialog and the finished
// result (name, path, size) is shown.
func TestExportProgressToDoneWithFakeBackend(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	backend := &fakeExportBackend{caps: fakeCaps(true), dirPath: t.TempDir()}
	h.app.exportAPI = backend
	h.app.SetExportOpen(true)
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if err := tt.Click("書き出しを開始"); err != nil {
		t.Fatalf("click 書き出しを開始: %v", err)
	}
	tt.Frame() // applyPending starts the worker goroutine
	// The worker renders 60 frames of 1280×720 while the UI keeps polling its
	// progress; the export is done when the finished event arrives.
	deadline := time.Now().Add(120 * time.Second)
	for h.app.export.phase != exportDone && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(2 * time.Millisecond)
	}
	st := &h.app.export
	if st.phase != exportDone {
		t.Fatalf("phase = %v after the export, want done (err %q)", st.phase, st.errMsg)
	}
	if backend.started == nil {
		t.Fatal("the backend's Start was never called")
	}
	if got, want := backend.started.width, 1280; got != want {
		t.Errorf("started width = %d, want %d", got, want)
	}
	if got, want := backend.started.height, 720; got != want {
		t.Errorf("started height = %d, want %d", got, want)
	}
	if got, want := backend.started.fps, 30; got != want {
		t.Errorf("started fps = %d, want %d", got, want)
	}
	if got, want := backend.started.quality, "discord"; got != want {
		t.Errorf("started quality = %q, want %q", got, want)
	}
	if backend.framesWritten != st.total {
		t.Errorf("frames written = %d, want the whole range %d", backend.framesWritten, st.total)
	}
	if st.frames != st.total {
		t.Errorf("finished frames = %d, want %d", st.frames, st.total)
	}
	if !st.started.IsZero() && st.done != st.total {
		t.Errorf("progress done/total = %d/%d, want %d/%d", st.done, st.total, st.total, st.total)
	}
	if !strings.HasSuffix(st.name, "R1.mp4") {
		t.Errorf("finished name = %q, want the manager's download name ending in R1.mp4", st.name)
	}
	if st.path == "" {
		t.Error("finished export has no path")
	}
	if st.sizeBytes <= 0 {
		t.Errorf("finished size = %d, want > 0", st.sizeBytes)
	}
	for _, want := range []string{"書き出し完了", "名前を付けて保存", "書き出しフォルダを開く", "新しい書き出し"} {
		if !tt.HasText(want) {
			t.Errorf("done view does not show %q; texts: %q", want, tt.Texts())
		}
	}
	// The export ran React's timeline: the dialog's defaults (skip2s, 2×) over
	// the replay's 2 s round, so the frame count matches the builder's.
	settings := st.currentSettings()
	span := exportSpanAtMode(h.app.rep.bundle, h.app.rep.clock.T(), settings)
	wantFrames := len(exportTimeline(h.app.rep.bundle, span, settings))
	if wantFrames == 0 {
		t.Fatal("the dialog's defaults produced no frames")
	}
	if st.total != wantFrames {
		t.Errorf("total frames = %d, want %d (the dialog's timeline)", st.total, wantFrames)
	}
}

// TestExportSaveCopiesFile checks 名前を付けて保存 copies the export through the
// fake save dialog and shows the destination.
func TestExportSaveCopiesFile(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	h.app.runBackground = func(fn func()) { fn() }
	st := &h.app.export
	src := h.t.TempDir() + "/export.mp4"
	if err := os.WriteFile(src, []byte("mp4-bytes"), 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}
	dst := h.t.TempDir() + "/saved.mp4"
	var asked mygo.SaveDialogOptions
	h.app.saveDialog = func(opts mygo.SaveDialogOptions) (string, error) {
		asked = opts
		return dst, nil
	}
	h.app.SetExportOpen(true)
	st.phase = exportDone
	st.name = "テストリプレイ R1.mp4"
	st.path = src
	st.sizeBytes = 9
	st.frames = 30
	tt := ui.NewTester(h.app.View, 1100, 1100)
	tt.Frame()
	if err := tt.Click("名前を付けて保存"); err != nil {
		t.Fatalf("click 名前を付けて保存: %v", err)
	}
	tt.Frame()
	if asked.Title == "" || asked.DefaultPath == "" {
		t.Errorf("save dialog options = %+v, want a title and a default path", asked)
	}
	if st.saveErr != "" {
		t.Fatalf("save error: %s", st.saveErr)
	}
	if st.savedTo != dst {
		t.Errorf("savedTo = %q, want %q", st.savedTo, dst)
	}
	if info, err := os.Stat(dst); err != nil || info.Size() != 9 {
		t.Errorf("saved file: %v size %v, want 9 bytes", err, info)
	}
}

// TestExportReturnsToIdleAfterNewExport checks 新しい書き出し clears the result
// and shows the start button again.
func TestExportReturnsToIdleAfterNewExport(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	st := &h.app.export
	h.app.SetExportOpen(true)
	st.phase = exportDone
	st.name, st.path, st.sizeBytes, st.frames = "x.mp4", "/tmp/x.mp4", 10, 30
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if err := tt.Click("新しい書き出し"); err != nil {
		t.Fatalf("click 新しい書き出し: %v", err)
	}
	tt.Frame()
	if st.phase != exportIdle || st.name != "" {
		t.Errorf("after 新しい書き出し: phase %v name %q, want idle and no result", st.phase, st.name)
	}
	if !tt.HasText("書き出しを開始") {
		t.Errorf("start button is gone after 新しい書き出し; texts: %q", tt.Texts())
	}
}

// TestExportCloseCancelsWhileBusy checks EXP-16: closing the dialog (Escape, a
// click outside or 閉じる) during an export cancels it instead of leaving the
// export running with no way to stop it.
func TestExportCloseCancelsWhileBusy(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	st := &h.app.export
	h.app.SetExportOpen(true)
	st.phase = exportRendering
	st.done, st.total = 3, 30
	st.events = make(chan exportEvent, 4)
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	// 閉じる stays enabled while busy and cancels.
	if info, ok := tt.Access("閉じる"); !ok || info.Disabled {
		t.Errorf("閉じる = %+v (found %v), want it enabled while exporting", info, ok)
	}
	if err := tt.Click("閉じる"); err != nil {
		t.Fatalf("click 閉じる: %v", err)
	}
	tt.Frame()
	if st.open {
		t.Error("閉じる did not close the exporting dialog")
	}
	if !st.cancel.Load() {
		t.Error("closing the dialog did not cancel the running export")
	}
	// The worker reports the cancellation; the dialog returns to idle.
	st.events <- exportEvent{kind: exportEventCancelled}
	tt.Frame()
	if st.phase != exportIdle {
		t.Errorf("phase after the cancelled event = %v, want idle", st.phase)
	}

	// SetExportOpen(false) — what the integrator or a click outside does —
	// cancels a running export the same way.
	h.app.SetExportOpen(true)
	st.phase = exportRendering
	st.cancel.Store(false)
	st.events = make(chan exportEvent, 4)
	h.app.SetExportOpen(false)
	if st.open {
		t.Error("SetExportOpen(false) left the exporting dialog open")
	}
	if !st.cancel.Load() {
		t.Error("SetExportOpen(false) did not cancel the running export")
	}
	st.events <- exportEvent{kind: exportEventCancelled}
	tt.Frame()
	if st.phase != exportIdle {
		t.Errorf("phase after the cancelled event = %v, want idle", st.phase)
	}
}

// TestExportDialogStaysUsableWhileBusy checks the running export keeps its
// progress read-out (the collapsed bar + percent form of design audit F-31) and
// キャンセル button, and the start button disabled.
func TestExportDialogStaysUsableWhileBusy(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	st := &h.app.export
	h.app.SetExportOpen(true)
	st.phase = exportRendering
	st.done, st.total = 3, 30
	st.events = make(chan exportEvent, 4)
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if !tt.HasText("キャンセル") {
		t.Errorf("the running export lost its キャンセル button; texts: %q", tt.Texts())
	}
	if !tt.HasText("10%") {
		t.Errorf("the running export lost its progress read-out; texts: %q", tt.Texts())
	}
	if tt.HasText("書き出し中…") {
		t.Errorf("the running export still shows the deleted progress heading; texts: %q", tt.Texts())
	}
	if info, ok := tt.Access("書き出しを開始"); !ok || !info.Disabled {
		t.Errorf("書き出しを開始 = %+v (found %v), want it disabled while exporting", info, ok)
	}
}

// fakeCaps is the dialog/pipeline tests' capability set: the real manager's
// sizes and qualities, with or without ffmpeg.
func fakeCaps(available bool) videoexport.Capabilities {
	return videoexport.Capabilities{
		Available:     available,
		FFmpegPath:    "/fake/ffmpeg",
		Sizes:         []videoexport.Size{{Width: 1080, Height: 1080}, {Width: 1280, Height: 720}, {Width: 1920, Height: 1080}},
		FPS:           []int{24, 30},
		Qualities:     []string{"discord", "balanced", "high"},
		MaxBatchBytes: videoexport.MaxBatchBytes,
	}
}

// fakeStarted is what the fake backend recorded from Start.
type fakeStarted struct {
	width, height, fps int
	quality, hint      string
}

// fakeExportBackend fakes internal/videoexport.Manager for the dialog and
// pipeline tests: it records the request, counts the frames it was handed (and
// checks each payload is a JPEG) and finishes with a synthetic result. The file
// it "publishes" exists, so the dialog's path checks work.
type fakeExportBackend struct {
	caps videoexport.Capabilities
	// dirPath is the fake exports directory the tests give it.
	dirPath string
	started *fakeStarted
	// framesWritten counts the frames written, and badPayload counts the writes
	// that were not JPEG data.
	framesWritten int
	badPayload    int
	// writeErr, when set, fails WriteFrames with it.
	writeErr error
	// finished, cancelled record the terminal call the worker made.
	finished  bool
	cancelled bool
	// path is the file Finish publishes.
	path string
	// onFinish runs inside Finish, before the MP4 is written, to simulate work
	// the UI can interrupt (a cancel arriving while ffmpeg finishes).
	onFinish func()
	// finishErr fails Finish with it.
	finishErr error
}

func (f *fakeExportBackend) Capabilities() videoexport.Capabilities { return f.caps }

func (f *fakeExportBackend) Start(width, height, fps int, quality, hint string) (*videoexport.StartResult, error) {
	f.started = &fakeStarted{width: width, height: height, fps: fps, quality: quality, hint: hint}
	return &videoexport.StartResult{
		ExportID:     "0123456789abcdef",
		DownloadName: hint + ".mp4",
		Width:        width,
		Height:       height,
		FPS:          fps,
	}, nil
}

func (f *fakeExportBackend) WriteFrames(id string, payload []byte, frameCount int) (*videoexport.FrameResult, error) {
	if f.writeErr != nil {
		return nil, f.writeErr
	}
	if len(payload) < 2 || payload[0] != 0xff || payload[1] != 0xd8 {
		f.badPayload++
	}
	f.framesWritten += frameCount
	return &videoexport.FrameResult{ExportID: id, FramesWritten: f.framesWritten}, nil
}

func (f *fakeExportBackend) Finish(id string) (*videoexport.FinishResult, error) {
	if f.finishErr != nil {
		return nil, f.finishErr
	}
	// onFinish runs while the real manager is waiting for ffmpeg, which is when
	// a cancel can arrive and has to be honoured.
	if f.onFinish != nil {
		f.onFinish()
	}
	f.finished = true
	if f.path == "" {
		f.path = filepath.Join(f.dir(), "0123456789abcdef.mp4")
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err == nil {
		_ = os.WriteFile(f.path, []byte("fake-mp4"), 0o644)
	}
	return &videoexport.FinishResult{
		ExportID:     id,
		DownloadName: f.name(),
		SizeBytes:    int64(len("fake-mp4")),
		Frames:       f.framesWritten,
	}, nil
}

func (f *fakeExportBackend) Cancel(id string) error {
	f.cancelled = true
	return nil
}

func (f *fakeExportBackend) DownloadPath(id string) (string, string, error) {
	if f.path == "" {
		f.path = filepath.Join(f.dir(), "0123456789abcdef.mp4")
	}
	return f.path, f.name(), nil
}

// name is the download name the fake manager reports, from the hint Start got.
func (f *fakeExportBackend) name() string {
	if f.started != nil && f.started.hint != "" {
		return f.started.hint + ".mp4"
	}
	return "replay.mp4"
}

func (f *fakeExportBackend) Dir() string { return f.dir() }

// dir is the fake exports directory, the temp dir the test gave it.
func (f *fakeExportBackend) dir() string {
	if f.dirPath != "" {
		return f.dirPath
	}
	return os.TempDir()
}

// countDistinctColors counts the distinct pixel colors in img, sampling every
// step-th pixel.
func countDistinctColors(img *image.RGBA, step int) int {
	if img == nil {
		return 0
	}
	seen := map[uint32]bool{}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			i := img.PixOffset(x, y)
			seen[uint32(img.Pix[i])<<16|uint32(img.Pix[i+1])<<8|uint32(img.Pix[i+2])] = true
		}
	}
	return len(seen)
}

// countDifferentPixels counts the pixels two same-sized images disagree on.
func countDifferentPixels(a, b *image.RGBA) int {
	if a == nil || b == nil {
		return 0
	}
	ra := a.Bounds()
	if ra != b.Bounds() {
		return 0
	}
	count := 0
	for y := ra.Min.Y; y < ra.Max.Y; y++ {
		for x := ra.Min.X; x < ra.Max.X; x++ {
			i := a.PixOffset(x, y)
			if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] {
				count++
			}
		}
	}
	return count
}

// TestExportRenderFrameSpeed logs how fast frames render, so the report can state
// the pipeline's measured speed. It is not an assertion test: the milestone only
// needs the export to stay cancellable.
func TestExportRenderFrameSpeed(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	snap := exportTestSnapshot(t, exportSettings{
		width: 1920, height: 1080, fps: 30, includeHUD: true, includeKillFeed: true,
	})
	frame := exportTestFrame()
	started := time.Now()
	const n = 10
	for i := 0; i < n; i++ {
		_ = renderExportFrame(snap, frame)
	}
	perFrame := time.Since(started) / n
	t.Logf("rendered %d frames of 1920x1080 in %v (%.1f ms/frame, %.1f frames/s)",
		n, time.Since(started), float64(perFrame.Microseconds())/1000, 1/perFrame.Seconds())
}

// TestReplaceExportFileNeverTruncatesTheDestination checks the save path's
// promise: the file the user already has is only ever replaced by renaming a
// fully written sibling over it, never by opening it for writing first.
func TestReplaceExportFileNeverTruncatesTheDestination(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "take.mp4")
	part := dst + ".part"
	if err := os.WriteFile(dst, []byte("previous export"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(part, []byte("new export"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := replaceExportFile(part, dst); err != nil {
		t.Fatalf("replaceExportFile: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new export" {
		t.Errorf("destination = %q, want the new export", got)
	}
	for _, leftover := range []string{part, dst + ".part2"} {
		if _, err := os.Stat(leftover); !os.IsNotExist(err) {
			t.Errorf("scratch file %s was left behind", leftover)
		}
	}
}

// TestReplaceExportFileKeepsTheDestinationOnFailure checks the failure side: when
// the target cannot be replaced (it is a directory here, which no rename can
// overwrite), the existing path survives and the error is reported.
func TestReplaceExportFileKeepsTheDestinationOnFailure(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "take.mp4")
	if err := os.Mkdir(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	part := filepath.Join(dir, "source.part")
	if err := os.WriteFile(part, []byte("new export"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := replaceExportFile(part, dst); err == nil {
		t.Fatal("replaceExportFile replaced a directory")
	}
	if _, err := os.Stat(filepath.Join(dst, "keep.txt")); err != nil {
		t.Errorf("the destination's contents were destroyed: %v", err)
	}
	if _, err := os.Stat(dst + ".part2"); !os.IsNotExist(err) {
		t.Errorf("a scratch file was left beside the destination")
	}
}
