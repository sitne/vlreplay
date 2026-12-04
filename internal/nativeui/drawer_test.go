package nativeui

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/session"
)

// The coaching drawer tests: the three tabs against a real v2t replay with
// analytics and slides, hypothesis/note CRUD persisted through the session
// store, the 分析 toggle, SetDrawerOpen, the narrow-window overlay layout and
// slide image decoding/seeking.

// referenceV2T is the replay the milestone names for the drawer: it carries
// analytics, timing and 23 slides in the local v2t library.
const referenceV2T = "94dbf607c284"

// drawerTestApp builds the real app over the local library but with a throwaway
// data directory, so the persistence tests never touch the user's session files
// or app state.
func drawerTestApp(t *testing.T) (*App, *session.Store) {
	t.Helper()
	a := New(testPaths(t))
	if len(a.items) == 0 {
		t.Skip("no replays in the local library")
	}
	store := session.NewStore(t.TempDir())
	a.sessions = store
	return a, store
}

// v2tWithAnalytics finds a v2t replay that carries analytics, preferring the
// milestone's reference replay, and skips when the local library has none.
func v2tWithAnalytics(t *testing.T, a *App) library.ReplaySummary {
	t.Helper()
	var fallback *library.ReplaySummary
	for i := range a.items {
		item := &a.items[i]
		if item.Source != library.SourceV2T {
			continue
		}
		if item.ID == referenceV2T {
			return *item
		}
		if fallback == nil && item.HasAnalytics {
			fallback = item
		}
	}
	if fallback != nil {
		return *fallback
	}
	t.Skip("no v2t replay with analytics in the local library")
	return library.ReplaySummary{}
}

// v2tWithSlides finds a v2t replay that carries a slide manifest, preferring
// the milestone's reference replay.
func v2tWithSlides(t *testing.T, a *App) library.ReplaySummary {
	t.Helper()
	var fallback *library.ReplaySummary
	for i := range a.items {
		item := &a.items[i]
		if item.Source != library.SourceV2T || !item.HasSlides {
			continue
		}
		if item.ID == referenceV2T {
			return *item
		}
		if fallback == nil {
			fallback = item
		}
	}
	if fallback != nil {
		return *fallback
	}
	t.Skip("no v2t replay with slides in the local library")
	return library.ReplaySummary{}
}

// openDrawerTest opens item, shows the drawer and returns a tester over it.
func openDrawerTest(t *testing.T, a *App, item library.ReplaySummary, width, height int) (*ui.Tester, *replaySession) {
	t.Helper()
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	a.SetDrawerOpen(true)
	tt := ui.NewTester(a.View, width, height)
	tt.Frame()
	return tt, a.rep
}

// TestDrawerAnalyticsShowsRoundData checks the 戦術分析 tab against the real
// v2t analytics: the round summary, the formation legend, the localized key
// swings with their round-local time and win-probability change, the playbook
// rows, the click-to-seek of a swing, and that moving to another round swaps
// the round shown.
func TestDrawerAnalyticsShowsRoundData(t *testing.T) {
	a, _ := drawerTestApp(t)
	item := v2tWithAnalytics(t, a)
	tt, p := openDrawerTest(t, a, item, 1280, 860)
	if p.extras == nil || p.extras.Analytics == nil {
		t.Fatalf("replay %q carries no analytics extras", item.ID)
	}
	round1 := p.extras.AnalyticsRound(1)
	if round1 == nil || round1.Classification == nil {
		t.Skipf("replay %q has no analytics for round 1", item.ID)
	}
	if len(round1.KeySwings) == 0 {
		t.Skipf("replay %q has no key swings for round 1", item.ID)
	}

	// Round 1, one minute in.
	p.clock.seek(float64(p.bundle.Rounds[0].ResetMs)+60_000, tt.Now())
	tt.Frame()
	if err := tt.Click("戦術分析"); err != nil {
		t.Fatalf("click 戦術分析: %v", err)
	}
	tt.Frame()

	class := round1.Classification
	wantTexts := []string{
		"ラウンド 1 サマリー",
		"エコ:",
		"攻め(ATK) Team A",
		"守り(DEF) Team B",
		"攻め形 " + class.AtkFormation + " vs 守り形 " + class.DefFormation + " · 目標 " + class.TargetSite,
		replay.FormatFormationLegend(replay.FormationMeta{
			AtkFormation:   class.AtkFormation,
			DefFormation:   class.DefFormation,
			FormationLanes: class.FormationLanes,
			AtkShape:       class.AtkShape,
			DefShape:       class.DefShape,
		}),
		"状態サマリー",
		"主要スイングイベント",
		"プレイブック概要",
	}
	if want := class.StateText; want != "" {
		firstLine := want
		for i, r := range want {
			if r == '\n' {
				firstLine = want[:i]
				break
			}
		}
		wantTexts = append(wantTexts, firstLine)
	}
	for _, want := range wantTexts {
		if !tt.HasText(want) {
			t.Errorf("戦術分析 does not show %q; texts: %q", want, tt.Texts())
		}
	}

	// The first swing: its localized description, round-local time and delta.
	swing := round1.KeySwings[0]
	localized := replay.LocalizeSwingDescription(swing.Description)
	if !tt.HasText(localized) {
		t.Errorf("戦術分析 does not show the localized swing %q; texts: %q", localized, tt.Texts())
	}
	wantTime := formatDrawerClock(swing.T)
	if !tt.HasText(wantTime) {
		t.Errorf("戦術分析 does not show the swing time %q; texts: %q", wantTime, tt.Texts())
	}
	wantDelta := formatDrawerDelta(swing.DeltaWinProb)
	if !tt.HasText(wantDelta) {
		t.Errorf("戦術分析 does not show the swing delta %q; texts: %q", wantDelta, tt.Texts())
	}
	// The delta has a sign and the drawer colors it: formatDrawerDelta keeps
	// the WebView's +14%/-13% shape.
	if swing.DeltaWinProb != 0 && wantDelta[0] != '+' && wantDelta[0] != '-' {
		t.Errorf("swing delta %q has no sign", wantDelta)
	}

	// Clicking the swing seeks to its round + round-local time.
	if err := tt.Click(wantTime); err != nil {
		t.Fatalf("click swing time %q: %v", wantTime, err)
	}
	tt.Frame()
	reset1, ok := p.roundResetMs(1)
	if !ok {
		t.Fatal("no round 1 reset")
	}
	if want := float64(reset1 + swing.T); math.Abs(p.clock.T()-want) > 50 {
		t.Errorf("clock after clicking the swing = %v, want about %v", p.clock.T(), want)
	}

	// Another round shows its own analytics.
	if len(p.bundle.Rounds) < 2 {
		t.Skip("replay has a single round")
	}
	round2 := p.extras.AnalyticsRound(2)
	if round2 == nil || round2.Classification == nil {
		t.Skip("analytics has no round 2")
	}
	p.clock.seek(float64(p.bundle.Rounds[1].ResetMs)+1_000, tt.Now())
	tt.Frame()
	if !tt.HasText("ラウンド 2 サマリー") {
		t.Errorf("戦術分析 did not change to round 2; texts: %q", tt.Texts())
	}
	if tt.HasText("ラウンド 1 サマリー") {
		t.Errorf("戦術分析 still shows round 1 after changing rounds")
	}
	class2 := round2.Classification
	wantFormation2 := "攻め形 " + class2.AtkFormation + " vs 守り形 " + class2.DefFormation
	if !tt.HasText(wantFormation2) {
		t.Errorf("戦術分析 does not show round 2's formation %q; texts: %q",
			wantFormation2, tt.Texts())
	}

	// Companion warnings show as a small muted line, not as a failure.
	p.extras.Warnings = append(p.extras.Warnings, "timing: テスト警告")
	tt.Frame()
	if !tt.HasText("timing: テスト警告") {
		t.Errorf("戦術分析 does not show the companion warning; texts: %q", tt.Texts())
	}

	// In a narrow window the tab's content is taller than the panel, and each
	// tab keeps its own scroll position.
	narrow := ui.NewTester(a.View, 1100, 700)
	narrow.Frame()
	if got := a.drawer.tab; got != drawerTabAnalytics {
		t.Fatalf("the narrow frame lost the analytics tab (tab = %d)", got)
	}
	if label, ok := narrow.Find("ラウンド 2 サマリー"); ok {
		narrow.Wheel(label.X+label.W/2, label.Y+label.H/2, 0, 240)
		// A wheel notch glides to its place, so let the clock run a moment.
		narrow.Advance(500 * time.Millisecond)
		narrow.Frame()
		if a.drawer.scroll[drawerTabAnalytics].Y <= 0 {
			t.Errorf("the analytics tab did not scroll (Y = %v)",
				a.drawer.scroll[drawerTabAnalytics].Y)
		}
	}
}

// TestDrawerHypothesesAndNotesPersist checks the 仮説・メモ tab end to end: a
// hypothesis added at the current round/time appears in the list and in the
// session store, clicking it cycles its status (persisted), deleting removes
// it (persisted), notes add/delete the same way, and the drawings, custom names
// and icon scales already in the session are preserved.
func TestDrawerHypothesesAndNotesPersist(t *testing.T) {
	a, store := drawerTestApp(t)
	item := firstVLRR(t, a)

	const title = "相手A前詰め傾向"
	const noteText = "スパイク設置が遅い"
	seed := session.SessionData{
		Drawings: map[string]session.RoundDrawing{
			"0": {
				Annotations: []session.TacticalAnnotation{{
					ID:     "ann-seed",
					Kind:   annotationKindPen,
					Color:  defaultDrawColor,
					Points: [][2]float64{{100, 200}, {300, 400}},
				}},
				Ruler: &session.RulerMeasurement{Start: [2]float64{0, 0}, End: [2]float64{500, 0}},
			},
		},
		CustomNames: map[string]string{"sub-1": "コーチ命名"},
		IconScales:  session.IconScales{Player: 1.25, Ability: 0.75},
	}
	if _, err := store.Save(item.ID, seed); err != nil {
		t.Fatalf("seed session: %v", err)
	}

	tt, p := openDrawerTest(t, a, item, 1280, 860)
	if p.roundNumber <= 0 {
		t.Fatalf("round number = %d at the replay start", p.roundNumber)
	}
	roundNum, tMs := p.roundNumber, int64(p.tMs)
	if !tt.HasText("仮説トラッカー") {
		t.Fatalf("drawer does not show 仮説トラッカー; texts: %q", tt.Texts())
	}
	if !tt.HasText("メモはまだありません。") {
		t.Errorf("empty notes state missing; texts: %q", tt.Texts())
	}

	// Add a hypothesis through the input + 追加, attached to the current time.
	a.drawer.hypothesisInput = title
	if err := tt.Click("追加"); err != nil {
		t.Fatalf("click 追加: %v", err)
	}
	tt.Frame()
	if !tt.HasText(title) {
		t.Errorf("hypothesis %q is not in the list; texts: %q", title, tt.Texts())
	}
	if !tt.HasText("未検証") {
		t.Errorf("new hypothesis does not show the 未検証 badge; texts: %q", tt.Texts())
	}
	tt.Frame() // let the deferred session save run
	data, err := store.Get(item.ID)
	if err != nil {
		t.Fatalf("read session: %v", err)
	}
	if len(data.Hypotheses) != 1 {
		t.Fatalf("stored hypotheses = %+v, want one", data.Hypotheses)
	}
	h := data.Hypotheses[0]
	if h.Title != title || h.Status != hypothesisStatusUnverified {
		t.Errorf("stored hypothesis = %+v, want %q unverified", h, title)
	}
	if h.RoundNum == nil || *h.RoundNum != roundNum {
		t.Errorf("stored hypothesis round = %v, want %d", h.RoundNum, roundNum)
	}
	if h.TimeMs == nil || *h.TimeMs != tMs {
		t.Errorf("stored hypothesis time = %v, want %d", h.TimeMs, tMs)
	}
	if got := tt.Texts(); !hasHypothesisRow(got, title, "未検証") {
		t.Errorf("hypothesis row not rendered as expected: %q", got)
	}

	// The status badge itself is the control (F-18): clicking it cycles the
	// status and persists it. The card's body no longer does anything.
	if err := tt.Click("状態: 未検証（クリックで変更）"); err != nil {
		t.Fatalf("click the hypothesis status badge: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("支持") {
		t.Errorf("cycled hypothesis does not show 支持; texts: %q", tt.Texts())
	}
	data, _ = store.Get(item.ID)
	if len(data.Hypotheses) != 1 || data.Hypotheses[0].Status != hypothesisStatusSupported {
		t.Fatalf("stored status after one cycle = %+v, want supported", data.Hypotheses)
	}
	if err := tt.Click("状態: 支持（クリックで変更）"); err != nil {
		t.Fatalf("click the supported status badge: %v", err)
	}
	tt.Frame()
	tt.Frame()
	data, _ = store.Get(item.ID)
	if len(data.Hypotheses) != 1 || data.Hypotheses[0].Status != hypothesisStatusRefuted {
		t.Fatalf("stored status after two cycles = %+v, want refuted", data.Hypotheses)
	}

	// A second app over the same store restores the drawer's hypothesis.
	a2 := New(testPaths(t))
	a2.sessions = store
	if err := a2.Open(item.ID); err != nil {
		t.Fatalf("reopen replay: %v", err)
	}
	a2.SetDrawerOpen(true)
	tt2 := ui.NewTester(a2.View, 1280, 860)
	tt2.Frame()
	if !tt2.HasText(title) || !tt2.HasText("棄却") {
		t.Errorf("reopened drawer does not restore the hypothesis (%q/棄却); texts: %q",
			title, tt2.Texts())
	}

	// Deleting the hypothesis asks first (F-19: the picker's rule in both
	// surfaces), then removes it from the list and the file.
	if err := tt.Click("仮説を削除"); err != nil {
		t.Fatalf("click the hypothesis delete control: %v", err)
	}
	tt.Frame()
	if !tt.HasText("削除しますか？") {
		t.Fatalf("the drawer does not confirm a hypothesis delete; texts: %q", tt.Texts())
	}
	if err := tt.Click("削除する"); err != nil {
		t.Fatalf("click 削除する: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if tt.HasText(title) {
		t.Errorf("deleted hypothesis is still shown; texts: %q", tt.Texts())
	}
	data, _ = store.Get(item.ID)
	if len(data.Hypotheses) != 0 {
		t.Errorf("stored hypotheses after delete = %+v, want none", data.Hypotheses)
	}

	// Add a note at the current round/time.
	a.drawer.noteInput = noteText
	if err := tt.Click("追加（メモ）"); err != nil {
		t.Fatalf("click 追加（メモ）: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText(noteText) {
		t.Errorf("note %q is not in the list; texts: %q", noteText, tt.Texts())
	}
	data, _ = store.Get(item.ID)
	if len(data.Annotations) != 1 {
		t.Fatalf("stored notes = %+v, want one", data.Annotations)
	}
	n := data.Annotations[0]
	if n.Text != noteText || n.RoundNum != roundNum || n.TimeMs != tMs {
		t.Errorf("stored note = %+v, want %q at R%d/%d", n, noteText, roundNum, tMs)
	}

	// The drawing and the other session fields survive every drawer save. The
	// seeded v1 ruler slot is saved as a ruler mark, not written back.
	if rd, ok := data.Drawings["0"]; !ok {
		t.Errorf("drawings were dropped by the drawer save: %+v", data.Drawings)
	} else if len(rd.Annotations) != 2 || rd.Annotations[1].ID != "ann-seed" ||
		rd.Annotations[0].Kind != annotationKindRuler || rd.Ruler != nil {
		t.Errorf("drawings changed by the drawer save: %+v", rd)
	}
	if data.CustomNames["sub-1"] != "コーチ命名" {
		t.Errorf("custom names were dropped: %+v", data.CustomNames)
	}
	if data.IconScales.Player != 1.25 || data.IconScales.Ability != 0.75 {
		t.Errorf("icon scales were dropped: %+v", data.IconScales)
	}

	// Delete the note: the same two-step confirmation as the picker's rows.
	if err := tt.Click("メモを削除"); err != nil {
		t.Fatalf("click note delete: %v", err)
	}
	tt.Frame()
	if err := tt.Click("削除する"); err != nil {
		t.Fatalf("click 削除する: %v", err)
	}
	tt.Frame()
	tt.Frame()
	data, _ = store.Get(item.ID)
	if len(data.Annotations) != 0 {
		t.Errorf("stored notes after delete = %+v, want none", data.Annotations)
	}
	if tt.HasText(noteText) {
		t.Errorf("deleted note is still shown; texts: %q", tt.Texts())
	}
}

// hasHypothesisRow reports whether texts holds both s and badge (a loose check
// that the row's badge was rendered in the same draw).
func hasHypothesisRow(texts []string, s, badge string) bool {
	foundText, foundBadge := false, false
	for _, text := range texts {
		if text == s {
			foundText = true
		}
		if text == badge {
			foundBadge = true
		}
	}
	return foundText && foundBadge
}

// TestDrawerSlidesLoadImageAndSeek checks the スライド tab against the real
// slide manifest: the current round's slides are listed, the selected slide's
// WebP is decoded into a bitmap, clicking another slide loads its bitmap, and
// このスライドへ移動 seeks to the slide's global time (round reset + tMs).
func TestDrawerSlidesLoadImageAndSeek(t *testing.T) {
	a, _ := drawerTestApp(t)
	item := v2tWithSlides(t, a)
	tt, p := openDrawerTest(t, a, item, 1280, 860)
	if p.extras == nil || len(p.extras.Slides) == 0 {
		t.Fatalf("replay %q carries no slides extras", item.ID)
	}
	if p.extras.SlidesDir == "" {
		t.Skip("slide images are not available on this machine")
	}
	p.clock.seek(float64(p.bundle.Rounds[0].ResetMs)+1_000, tt.Now())
	tt.Frame()
	if err := tt.Click("スライド"); err != nil {
		t.Fatalf("click スライド: %v", err)
	}
	tt.Frame()

	slides := p.roundSlides()
	if len(slides) == 0 {
		t.Skipf("replay %q has no slides for round 1", item.ID)
	}
	for _, slide := range slides {
		if !tt.HasText(drawerSlideTitle(slide)) {
			t.Errorf("スライド does not list %q; texts: %q", drawerSlideTitle(slide), tt.Texts())
		}
	}

	// The selected (first) slide decodes into a bitmap.
	firstPath, ok := slideImagePath(p.extras.SlidesDir, slides[0].File)
	if !ok {
		t.Fatalf("slide %q does not resolve inside %q", slides[0].File, p.extras.SlidesDir)
	}
	if bitmap := a.drawer.slideBitmaps[firstPath]; bitmap == nil {
		t.Fatalf("first slide %q did not decode", firstPath)
	} else if w, h := bitmap.Size(); w == 0 || h == 0 {
		t.Fatalf("first slide bitmap has size %dx%d", w, h)
	}

	if len(slides) < 2 {
		return
	}
	second := slides[1]
	if err := tt.Click(drawerSlideTitle(second)); err != nil {
		t.Fatalf("click slide %q: %v", drawerSlideTitle(second), err)
	}
	tt.Frame()
	if got := a.drawer.slideIndex; got != 1 {
		t.Errorf("selected slide index = %d after clicking the second slide, want 1", got)
	}
	secondPath, ok := slideImagePath(p.extras.SlidesDir, second.File)
	if !ok {
		t.Fatalf("slide %q does not resolve", second.File)
	}
	if a.drawer.slideBitmaps[secondPath] == nil {
		t.Fatalf("clicking slide %q did not load its bitmap", drawerSlideTitle(second))
	}

	// このスライドへ移動 seeks to round reset + tMs for the selected slide.
	if second.TMs == nil {
		t.Skip("the second slide has no timestamp")
	}
	if err := tt.Click("このスライドへ移動"); err != nil {
		t.Fatalf("click このスライドへ移動: %v", err)
	}
	tt.Frame()
	reset, ok := p.roundResetMs(second.Round)
	if !ok {
		t.Fatalf("no reset for slide round %d", second.Round)
	}
	want := float64(reset + *second.TMs)
	if got := p.clock.T(); math.Abs(got-want) > 1 {
		t.Errorf("clock after このスライドへ移動 = %v, want %v", got, want)
	}

	// Prev/next move the selection.
	if err := tt.Click("◀ 前"); err != nil {
		t.Fatalf("click ◀ 前: %v", err)
	}
	tt.Frame()
	if got := a.drawer.slideIndex; got != 0 {
		t.Errorf("slide index after 前 = %d, want 0", got)
	}
	if err := tt.Click("次 ▶"); err != nil {
		t.Fatalf("click 次 ▶: %v", err)
	}
	tt.Frame()
	if got := a.drawer.slideIndex; got != 1 {
		t.Errorf("slide index after 次 ▶ = %d, want 1", got)
	}
}

// TestDrawerToggleAndNarrowOverlay checks the 分析 toggle in the top bar,
// SetDrawerOpen, the close button, and that at 1100×700 the drawer floats over
// the map (the map keeps its width) instead of docking beside it.
func TestDrawerToggleAndNarrowOverlay(t *testing.T) {
	a, _ := drawerTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	if a.rep.extras == nil {
		t.Error("replay session has no Extras after Open")
	}
	tt := ui.NewTester(a.View, 1280, 860)
	tt.Frame()
	if a.drawer.open {
		t.Fatal("the drawer starts open")
	}
	if tt.HasText("仮説トラッカー") {
		t.Errorf("closed drawer still renders its body; texts: %q", tt.Texts())
	}
	if !tt.HasText("分析") {
		t.Fatalf("top bar has no 分析 toggle; texts: %q", tt.Texts())
	}

	// The toggle opens it.
	if err := tt.Click("分析"); err != nil {
		t.Fatalf("click 分析: %v", err)
	}
	tt.Frame()
	if !a.drawer.open {
		t.Fatal("分析 did not open the drawer")
	}
	if !tt.HasText("仮説トラッカー") || !tt.HasText("戦術分析") {
		t.Errorf("open drawer does not show its tabs/body; texts: %q", tt.Texts())
	}
	// The スライド tab is only there for a replay with a slide manifest (DRS-8);
	// a VLRR replay has none, so the drawer shows the other two tabs.
	slides := 0
	if a.rep.extras != nil {
		slides = len(a.rep.extras.Slides)
	}
	if got := tt.HasText("スライド"); got != (slides > 0) {
		t.Errorf("open drawer shows the スライド tab = %v for a manifest with %d slides; texts: %q",
			got, slides, tt.Texts())
	}
	dockedMap := a.rep.mapBounds.W
	if dockedMap <= 1 {
		t.Fatalf("map was not laid out; mapBounds = %+v", a.rep.mapBounds)
	}

	// The toggle closes it again; the map gets its width back.
	if err := tt.Click("分析"); err != nil {
		t.Fatalf("click 分析 to close: %v", err)
	}
	tt.Frame()
	if a.drawer.open {
		t.Fatal("分析 did not close the drawer")
	}
	if tt.HasText("仮説トラッカー") {
		t.Errorf("closed drawer still renders its body; texts: %q", tt.Texts())
	}
	closedMap := a.rep.mapBounds.W
	if closedMap <= dockedMap {
		t.Errorf("map width with the drawer docked = %v, closed = %v: docking should shrink the map",
			dockedMap, closedMap)
	}

	// The close button closes it and the replay stays open.
	a.SetDrawerOpen(true)
	tt.Frame()
	clickLabel(t, tt, "閉じる")
	tt.Frame()
	if a.drawer.open {
		t.Error("✕ did not close the drawer")
	}
	if a.screen != screenReplay {
		t.Errorf("closing the drawer left the replay screen (screen = %v)", a.screen)
	}

	// At 1100×700 the drawer overlays the map instead of shrinking it.
	a.SetDrawerOpen(true)
	narrow := ui.NewTester(a.View, 1100, 700)
	narrow.Frame()
	if !a.drawer.open {
		t.Fatal("SetDrawerOpen(true) did not open the drawer in the narrow window")
	}
	if !narrow.HasText("仮説トラッカー") {
		t.Errorf("narrow drawer does not render; texts: %q", narrow.Texts())
	}
	if got := a.rep.mapBounds.W; got < 250 {
		t.Errorf("narrow map width = %v: the overlay drawer should not shrink the map", got)
	}
	// The overlay panel is inside the map box with margins; its tab buttons
	// still work.
	if err := narrow.Click("戦術分析"); err != nil {
		t.Fatalf("click 戦術分析 in the narrow drawer: %v", err)
	}
	narrow.Frame()
	if got := a.drawer.tab; got != drawerTabAnalytics {
		t.Errorf("drawer tab = %d after clicking 戦術分析, want %d", got, drawerTabAnalytics)
	}
	if !narrow.HasText("主要スイングイベント") && !narrow.HasText("このリプレイには") {
		t.Errorf("narrow 戦術分析 tab shows neither swings nor the empty state; texts: %q",
			narrow.Texts())
	}
}

// TestDrawerRenderCapture writes drawer frames to the directory named by
// V2T_NATIVE_CAPTURE_DIR, for a human to look at, following the replay screen's
// capture test: the docked notes, analytics and slides tabs at 1280×860 and the
// overlay drawer at 1100×700. It skips without the variable.
func TestDrawerRenderCapture(t *testing.T) {
	dir := os.Getenv("V2T_NATIVE_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set V2T_NATIVE_CAPTURE_DIR to write capture frames")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create capture dir: %v", err)
	}
	a, _ := drawerTestApp(t)
	item := v2tWithAnalytics(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	a.SetDrawerOpen(true)
	p := a.rep
	write := func(name string, tt *ui.Tester) {
		tt.Frame()
		writeCapture(t, filepath.Join(dir, name+".png"), tt.Image())
	}
	wide := ui.NewTester(a.View, 1280, 860)
	if len(p.bundle.Rounds) > 0 {
		p.clock.seek(float64(p.bundle.Rounds[0].ResetMs)+60_000, wide.Now())
	}
	// A hypothesis and a note, so the capture shows the cards too.
	a.drawer.hypothesisInput = "相手A前詰め傾向"
	a.addHypothesis(p)
	a.drawer.noteInput = "スパイク設置が遅い"
	a.addNote(p)
	write("drawer-notes", wide)
	if err := wide.Click("戦術分析"); err == nil {
		write("drawer-analytics", wide)
	}
	if err := wide.Click("スライド"); err == nil {
		write("drawer-slides", wide)
	}
	narrow := ui.NewTester(a.View, 1100, 700)
	narrow.Frame()
	if err := narrow.Click("戦術分析"); err == nil {
		write("drawer-overlay-analytics", narrow)
	}
}

// TestDrawerTabStateSurvivesFrames checks the drawer's own state (tab, open
// flag, per-tab scroll and the typed text) is kept across frames instead of
// being rebuilt away.
func TestDrawerTabStateSurvivesFrames(t *testing.T) {
	a, _ := drawerTestApp(t)
	item := firstVLRR(t, a)
	tt, _ := openDrawerTest(t, a, item, 1280, 860)
	if err := tt.Click("戦術分析"); err != nil {
		t.Fatalf("click 戦術分析: %v", err)
	}
	tt.Frame()
	a.drawer.hypothesisInput = "入力途中の仮説"
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if !a.drawer.open {
		t.Error("the drawer closed itself across frames")
	}
	if a.drawer.tab != drawerTabAnalytics {
		t.Errorf("drawer tab = %d after frames, want %d", a.drawer.tab, drawerTabAnalytics)
	}
	if got := a.drawer.hypothesisInput; got != "入力途中の仮説" {
		t.Errorf("typed hypothesis text = %q after frames", got)
	}
	if !tt.HasText("戦術分析") {
		t.Errorf("the analytics tab vanished across frames; texts: %q", tt.Texts())
	}
}

// TestHypothesisStatusControlIsItsBadge pins F-18: the status badge is the
// control, the card body does nothing, and the three-state cycle is reachable
// with Role(Button) and a Label that names it. It also pins F-19's one delete
// rule: the drawer asks before removing a hypothesis, like the picker's rows.
func TestHypothesisStatusControlIsItsBadge(t *testing.T) {
	a, _ := drawerTestApp(t)
	item := firstVLRR(t, a)
	tt, p := openDrawerTest(t, a, item, 1280, 860)
	roundNum := p.roundNumber
	timeMs := int64(p.tMs)
	p.sess.Hypotheses = []session.Hypothesis{{
		ID: "hyp_badge", Title: "バッジ操作の仮説", Status: hypothesisStatusUnverified,
		RoundNum: &roundNum, TimeMs: &timeMs,
	}}
	tt.Frame()

	// Clicking the card's body changes nothing (the old hidden cycle is gone).
	if err := tt.Click("バッジ操作の仮説"); err != nil {
		t.Fatalf("click the hypothesis card: %v", err)
	}
	tt.Frame()
	if got := p.sess.Hypotheses[0].Status; got != hypothesisStatusUnverified {
		t.Fatalf("clicking the card changed the status to %q; the badge must be the control", got)
	}

	// The badge is a button named with its state and the cycle.
	if info, ok := tt.AccessByRole(ui.RoleButton, "状態: 未検証（クリックで変更）"); !ok {
		t.Fatalf("the status badge is not a named button; access: %+v", tt.AccessAll())
	} else if info.Description == "" {
		t.Error("the status badge has no tooltip explaining the cycle")
	}
	if err := tt.Click("状態: 未検証（クリックで変更）"); err != nil {
		t.Fatalf("click the status badge: %v", err)
	}
	tt.Frame()
	if got := p.sess.Hypotheses[0].Status; got != hypothesisStatusSupported {
		t.Errorf("status after one badge click = %q, want supported", got)
	}
	if err := tt.Click("状態: 支持（クリックで変更）"); err != nil {
		t.Fatalf("click the supported badge: %v", err)
	}
	tt.Frame()
	if got := p.sess.Hypotheses[0].Status; got != hypothesisStatusRefuted {
		t.Errorf("status after two badge clicks = %q, want refuted", got)
	}

	// One delete rule (F-19): the first click asks, 取消 backs out, 削除する
	// removes.
	if err := tt.Click("仮説を削除"); err != nil {
		t.Fatalf("click the hypothesis delete control: %v", err)
	}
	tt.Frame()
	if !tt.HasText("削除しますか？") || !tt.HasText("削除する") {
		t.Fatalf("the drawer does not confirm a hypothesis delete; texts: %q", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click 取消: %v", err)
	}
	tt.Frame()
	if len(p.sess.Hypotheses) != 1 {
		t.Fatalf("取消 removed the hypothesis: %+v", p.sess.Hypotheses)
	}
	if err := tt.Click("仮説を削除"); err != nil {
		t.Fatalf("click the hypothesis delete control again: %v", err)
	}
	tt.Frame()
	if err := tt.Click("削除する"); err != nil {
		t.Fatalf("click 削除する: %v", err)
	}
	tt.Frame()
	if len(p.sess.Hypotheses) != 0 {
		t.Errorf("the confirmed delete left %d hypotheses", len(p.sess.Hypotheses))
	}
}
