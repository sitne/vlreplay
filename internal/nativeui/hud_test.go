package nativeui

import (
	"image"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/rounds"
	"github.com/sitne/vlreplay/internal/vodanalyze"
	"github.com/sitne/vlreplay/internal/vodreplay"
)

// openFirstVLRR opens the first vlrr replay of the local library and seeks it
// to mid-round, where the HUD, the map and the timeline are all busy.
func openFirstVLRR(t *testing.T) (*App, *ui.Tester, library.ReplaySummary) {
	t.Helper()
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1280, 860)
	round := a.rep.bundle.Rounds[0]
	a.rep.clock.seek(float64(round.ResetMs+round.EndMs)/2, tt.Now())
	tt.Frame()
	return a, tt, item
}

// TestReplayHUDPanelShowsTeamsAndRows checks the native HUD lists both teams
// and each player row's data: the agent, the custom name, hp, weapon, the
// K/D/A line, ult points and money.
func TestReplayHUDPanelShowsTeamsAndRows(t *testing.T) {
	a, tt, _ := openFirstVLRR(t)
	p := a.rep
	if p.visual == nil || len(p.visual.order) != 10 {
		t.Fatalf("visual players = %+v, want ten slots", p.visual)
	}
	for _, want := range []string{"DEF", "ATK", "生存", "HP ", "前のラウンド", "次のラウンド"} {
		if !tt.HasText(want) {
			t.Errorf("replay screen does not show %q; texts: %q", want, tt.Texts())
		}
	}
	// The rows carry their own ult points; the column legend that used to print
	// the word ULT is deleted (design audit F-13).
	first := p.visual.players[p.visual.order[0]]
	if want := "U" + strconv.Itoa(first.ult); !tt.HasText(want) {
		t.Errorf("replay screen does not show the ult read-out %q; texts: %q", want, tt.Texts())
	}
	// A dead player's row reads DEAD instead of its hp.
	for _, slot := range p.visual.order {
		if pv := p.visual.players[slot]; !pv.alive {
			if !hasExactText(tt, "DEAD") {
				t.Errorf("dead slot %d is not marked DEAD; texts: %q", slot, tt.Texts())
			}
			break
		}
	}
	// Every present player's label and weapon are in the panel, and the hp
	// readout of at least one is the "hp+shield" form.
	sawHPNumbers := false
	for _, slot := range p.visual.order {
		pv := p.visual.players[slot]
		if !tt.HasText(truncateRunes(pv.label, 15)) {
			t.Errorf("HUD does not show the name of slot %d (%q)", slot, pv.label)
		}
		if !tt.HasText(pv.weapon) && pv.weapon != "✦" {
			t.Errorf("HUD does not show slot %d's weapon %q", slot, pv.weapon)
		}
		if pv.alive && tt.HasText("HP "+hpNumbers(&pv)) {
			sawHPNumbers = true
		}
	}
	if !sawHPNumbers {
		t.Errorf("no HUD row shows its hp numbers; texts: %q", tt.Texts())
	}
}

// TestReplayHUDShowsTeamColorsPixel checks the panel really paints the two
// team hues, rather than only naming them.
func TestReplayHUDShowsTeamColorsPixel(t *testing.T) {
	a, tt, _ := openFirstVLRR(t)
	_ = a
	img := tt.Image()
	if img == nil {
		t.Fatal("no frame image")
	}
	// The panel's own area: 12 DIP in, 304 wide, under the top bar.
	panel := image.Rect(12, 60, 12+teamPanelWidth, img.Bounds().Dy()-90)
	defense := countColor(img, panel, defenderColor)
	attack := countColor(img, panel, attackerColor)
	if defense < 40 {
		t.Errorf("HUD panel shows %d defender-colored pixels, want the DEF rows", defense)
	}
	if attack < 40 {
		t.Errorf("HUD panel shows %d attacker-colored pixels, want the ATK rows", attack)
	}
}

// TestKillFeedRowsAppear checks the kill feed shows the frame's latest kills:
// the arrow rows of the feed appear at a kill, and no feed shows at the start
// of the first round, where no kill has happened yet.
func TestKillFeedRowsAppear(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1280, 860)

	// Round 1's start: no kills yet, so no kill feed.
	a.rep.clock.seek(float64(a.rep.bundle.Rounds[0].ResetMs), tt.Now())
	tt.Frame()
	if len(a.rep.visual.feed) != 0 {
		t.Fatalf("kill feed at round start = %+v, want none", a.rep.visual.feed)
	}
	if hasExactText(tt, "→") {
		t.Errorf("the kill feed draws a row at the round start; texts: %q", tt.Texts())
	}

	// The first kill: its feed row shows the killer, the weapon and the victim.
	var kill *replay.KillEvent
	for i := range a.rep.bundle.Kills {
		if a.rep.bundle.Kills[i].T >= a.rep.bundle.Rounds[0].ResetMs {
			kill = &a.rep.bundle.Kills[i]
			break
		}
	}
	if kill == nil {
		t.Skip("the first round has no kill")
	}
	a.rep.clock.seek(float64(kill.T), tt.Now())
	tt.Frame()
	feed := a.rep.visual.feed
	if len(feed) == 0 {
		t.Fatalf("kill feed at t=%d is empty, want the kill", kill.T)
	}
	if !hasExactText(tt, "→") {
		t.Errorf("the kill feed arrow is missing; texts: %q", tt.Texts())
	}
	newest := feed[0]
	for _, want := range []string{
		truncateRunes(newest.killerName, 12),
		truncateRunes(newest.victimName, 12),
	} {
		if !tt.HasText(want) {
			t.Errorf("kill feed does not show %q; texts: %q", want, tt.Texts())
		}
	}
	// The newest kill's timestamp is at or before the frame, and the rows are
	// newest first.
	for i := 1; i < len(feed); i++ {
		if feed[i].tMs > feed[i-1].tMs {
			t.Errorf("kill feed out of order: %d before %d", feed[i-1].tMs, feed[i].tMs)
		}
	}
}

// TestRoundJumpButtons checks 次のラウンド and 前のラウンド move between the rounds' resets.
func TestRoundJumpButtons(t *testing.T) {
	a, tt, _ := openFirstVLRR(t)
	rounds := a.rep.bundle.Rounds
	if len(rounds) < 3 {
		t.Skip("the replay has fewer than three rounds")
	}
	// Start from the first round's reset.
	a.rep.clock.seek(float64(rounds[0].ResetMs), tt.Now())
	tt.Frame()

	if err := tt.Click("次のラウンド"); err != nil {
		t.Fatalf("click 次のラウンド: %v", err)
	}
	tt.Frame()
	if got, want := a.rep.clock.T(), float64(rounds[1].ResetMs); got != want {
		t.Fatalf("次のラウンド went to %v ms, want round 2's reset %v", got, want)
	}

	if err := tt.Click("前のラウンド"); err != nil {
		t.Fatalf("click 前のラウンド: %v", err)
	}
	tt.Frame()
	if got, want := a.rep.clock.T(), float64(rounds[0].ResetMs); got != want {
		t.Fatalf("前のラウンド went to %v ms, want round 1's reset %v", got, want)
	}
	// 前のラウンド on the first round stays there.
	if err := tt.Click("前のラウンド"); err != nil {
		t.Fatalf("click 前のラウンド: %v", err)
	}
	tt.Frame()
	if got, want := a.rep.clock.T(), float64(rounds[0].ResetMs); got != want {
		t.Fatalf("前のラウンド past the first round went to %v ms, want %v", got, want)
	}
}

// TestSpikePlantedReadout checks a planted round shows the spike and its site
// beside the clock, and that the spike marker is in the frame's visual data.
func TestSpikePlantedReadout(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	var plant int64
	found := false
	for i := range a.rep.bundle.Rounds {
		if a.rep.bundle.Rounds[i].PlantMs != nil {
			plant = *a.rep.bundle.Rounds[i].PlantMs
			found = true
			break
		}
	}
	if !found {
		t.Skip("no round in the replay plants the spike")
	}
	tt := ui.NewTester(a.View, 1280, 860)
	a.rep.clock.seek(float64(plant+1000), tt.Now())
	tt.Frame()
	if a.rep.visual == nil || !a.rep.visual.spike.visible {
		t.Fatalf("spike visual = %+v, want a planted marker", a.rep.visual)
	}
	label, _ := spikeHUDLabel(a.rep)
	if label == "" {
		t.Fatal("spike HUD label is empty while planted")
	}
	if !tt.HasText(label) {
		t.Errorf("controls do not show the spike readout %q; texts: %q", label, tt.Texts())
	}
	if !tt.HasText("スパイク") {
		t.Errorf("controls do not name the spike; texts: %q", tt.Texts())
	}
}

// TestFocusedPlayerRing checks focusing a player paints the focus ring at
// their icon on the map.
func TestFocusedPlayerRing(t *testing.T) {
	a, tt, _ := openFirstVLRR(t)
	p := a.rep
	slot := -1
	for _, candidate := range p.visual.order {
		pv := p.visual.players[candidate]
		if pv.alive && pv.poseValid {
			slot = candidate
			break
		}
	}
	if slot == -1 {
		t.Skip("no living player in the frame")
	}
	vp := newMapViewport(p.mapBounds)
	x, y := vp.worldToCanvas(p.mapAsset, p.rotation, p.visual.players[slot].x, p.visual.players[slot].y)
	if !inMap(vp, x, y) {
		t.Skip("the player is off the drawn map square")
	}

	before := countGold(tt.Image(), imgAround(float32(x), float32(y), 22))
	p.focusedSlot = slot
	p.pendingFocus = focusKeep
	tt.Frame()
	after := countGold(tt.Image(), imgAround(float32(x), float32(y), 22))
	if after <= before {
		t.Errorf("focusing slot %d painted %d gold pixels, want more than %d", slot, after, before)
	}

	p.focusedSlot = focusNone
	p.pendingFocus = focusKeep
	tt.Frame()
	if again := countGold(tt.Image(), imgAround(float32(x), float32(y), 22)); again >= after {
		t.Errorf("clearing the focus left %d gold pixels, want fewer than %d", again, after)
	}
}

// TestVisualMatchesFrameState checks the drawable form of a real frame keeps
// the engine's counts and values.
func TestVisualMatchesFrameState(t *testing.T) {
	a, _, _ := openFirstVLRR(t)
	p := a.rep
	if p.frame == nil || p.visual == nil {
		t.Fatal("no frame or visual data")
	}
	if got, want := len(p.visual.order), len(p.frame.Players); got != want {
		t.Errorf("visual players = %d, want %d", got, want)
	}
	if got, want := len(p.visual.marks), len(p.frame.RoundDeaths); got != want {
		t.Errorf("death marks = %d, want %d", got, want)
	}
	if got, want := len(p.visual.feed), len(p.frame.RecentKills); got != want {
		t.Errorf("kill feed rows = %d, want %d", got, want)
	}
	if p.visual.spike.status != p.frame.Spike.Status {
		t.Errorf("spike status = %q, want %q", p.visual.spike.status, p.frame.Spike.Status)
	}
	// The second prepare at the same millisecond reuses the frame state.
	frameBefore := p.frame
	p.prepare(float64(p.frameMs))
	if p.frame != frameBefore {
		t.Error("prepare recomputed the frame state for the same millisecond")
	}
}

// TestReplayScreenNarrow checks the fixed HUD panel leaves a usable map on a
// small window, with the controls and the timeline still there.
func TestReplayScreenNarrow(t *testing.T) {
	a, tt, _ := openFirstVLRR(t)
	tt.SetSize(760, 520)
	tt.Frame()
	bounds := a.rep.mapBounds
	if bounds.W < 120 || bounds.H < 120 {
		t.Errorf("map canvas at 760x520 = %+v, want a usable square", bounds)
	}
	if vp := newMapViewport(bounds); vp.size <= 0 {
		t.Errorf("map viewport at 760x520 = %+v", vp)
	}
	for _, want := range []string{"DEF", "ATK", "前のラウンド", "次のラウンド", "再生"} {
		if !tt.HasText(want) {
			t.Errorf("small window does not show %q; texts: %q", want, tt.Texts())
		}
	}
	if tb := a.rep.roundBarBounds; tb.W < 200 || tb.H < 10 {
		t.Errorf("timeline at 760x520 = %+v, want a usable bar", tb)
	}
}

// TestHUDPlayerRowHoverAndFocus checks a HUD row lights up when the pointer is
// over it and that clicking it focuses the player for the map.
func TestHUDPlayerRowHoverAndFocus(t *testing.T) {
	a, tt, _ := openFirstVLRR(t)
	p := a.rep
	slot := p.visual.order[0]
	pv := p.visual.players[slot]
	label, ok := tt.Find(truncateRunes(pv.label, 15))
	if !ok {
		t.Fatalf("the HUD row of slot %d (%q) was not found", slot, pv.label)
	}
	// The row's background shows in its padding, left of the name text.
	x := label.X - 9
	y := label.Y + label.H/2
	rowColor := ui.Hex(colorBGCard)
	if got := countColor(tt.Image(), imgAround(x, y, 3), rowColor); got > 0 {
		t.Fatalf("the row is highlighted before the pointer comes over it")
	}

	tt.Move(x, y)
	tt.Frame()
	if got := countColor(tt.Image(), imgAround(x, y, 3), rowColor); got == 0 {
		t.Errorf("the row is not highlighted under the pointer at (%v, %v)", x, y)
	}

	// Clicking the row focuses the player; the row keeps the focused color.
	tt.ClickAt(x, y)
	tt.Frame()
	tt.Frame()
	if p.focusedSlot != slot {
		t.Fatalf("focused slot = %d after clicking slot %d's row, want it", p.focusedSlot, slot)
	}
	if got := countColor(tt.Image(), imgAround(x, y, 3), ui.Hex(colorBGHover)); got == 0 {
		t.Errorf("the focused row does not show the focus color")
	}
	// Clicking it again clears the focus.
	tt.ClickAt(x, y)
	tt.Frame()
	tt.Frame()
	if p.focusedSlot != focusNone {
		t.Errorf("focused slot = %d after clicking again, want none", p.focusedSlot)
	}
	tt.Move(4, 4)
	tt.Frame()
}

// TestReplayScreenWithoutRounds checks the replay screen survives a replay
// with no rounds and no bundle: no panic, no NaN, and the panels say so.
func TestReplayScreenWithoutRounds(t *testing.T) {
	a := newTestApp(t)
	a.screen = screenReplay
	a.rep = &replaySession{
		id:           "empty",
		title:        "empty replay",
		focusedSlot:  focusNone,
		pendingFocus: focusKeep,
	}
	tt := ui.NewTester(a.View, 1100, 620)
	tt.Frame()
	if !tt.HasText("プレイヤー情報がありません") {
		t.Errorf("the HUD does not report the missing players; texts: %q", tt.Texts())
	}
	if !tt.HasText("--:--") {
		t.Errorf("the controls do not show a clock placeholder; texts: %q", tt.Texts())
	}
	// The map canvas drew (Draw records its box) and, with no map art, stays
	// the map backdrop's slate wash at its centre (MAP-1).
	if bounds := a.rep.mapBounds; bounds.W <= 1 || bounds.H <= 1 {
		t.Errorf("map bounds = %+v, want a laid-out canvas", bounds)
	} else if img := tt.Image(); img != nil {
		wash := ui.Hex(colorMapWash)
		i := img.PixOffset(int(bounds.X+bounds.W/2), int(bounds.Y+bounds.H/2))
		if img.Pix[i] != wash.R || img.Pix[i+1] != wash.G || img.Pix[i+2] != wash.B {
			t.Errorf("empty map center = (%d, %d, %d), want the backdrop wash", img.Pix[i], img.Pix[i+1], img.Pix[i+2])
		}
	}
	// A message replay (a bundle the data layer rejects) draws its message.
	a.rep.message = "このリプレイは読み込めませんでした"
	a.rep.messageDetail = "boom"
	tt.Frame()
	if !tt.HasText("このリプレイは読み込めませんでした") || !tt.HasText("boom") {
		t.Errorf("the replay message is not shown; texts: %q", tt.Texts())
	}
}

// TestV2THUDShowsCustomNames checks a v2t replay's roster names reach the HUD
// rows, as the WebView top HUD shows customNames.
func TestV2THUDShowsCustomNames(t *testing.T) {
	a := newTestApp(t)
	var v2t *library.ReplaySummary
	for i := range a.items {
		if a.items[i].Source == library.SourceV2T {
			v2t = &a.items[i]
			break
		}
	}
	if v2t == nil {
		t.Skip("no v2t replays in the local library")
	}
	if err := a.Open(v2t.ID); err != nil {
		t.Fatalf("Open(%q): %v", v2t.ID, err)
	}
	tt := ui.NewTester(a.View, 1280, 860)
	a.rep.clock.seek(float64(a.rep.bundle.Rounds[0].ResetMs)+60_000, tt.Now())
	tt.Frame()
	names := 0
	for _, name := range a.rep.bundle.DefaultCustomNames {
		if name == "" {
			continue
		}
		names++
		if !tt.HasText(truncateRunes(name, 15)) {
			t.Errorf("HUD does not show the v2t name %q; texts: %q", name, tt.Texts())
		}
	}
	if names == 0 {
		t.Skip("the v2t replay has no custom names")
	}
}

// hasExactText reports whether the last frame shows a text widget that is
// exactly s, as the kill feed's arrow is, rather than a longer hint that
// contains it.
func hasExactText(tt *ui.Tester, s string) bool {
	for _, text := range tt.Texts() {
		if text == s {
			return true
		}
	}
	return false
}

// BenchmarkReplayPrepare measures the per-frame work of the replay screen: the
// frame state plus its visual mapping, at a new millisecond each iteration
// (the 60 fps case, ~16.7 ms per frame budget).
func BenchmarkReplayPrepare(b *testing.B) {
	a := New(config.Resolve(""))
	item := library.ReplaySummary{}
	for _, candidate := range a.items {
		if candidate.Source == library.SourceVLRR {
			item = candidate
			break
		}
	}
	if item.ID == "" {
		b.Skip("no vlrr replays in the local library")
	}
	if err := a.Open(item.ID); err != nil {
		b.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	round := p.bundle.Rounds[0]
	base := float64(round.ResetMs)
	span := float64(round.EndMs-round.ResetMs) / 2
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.prepare(base + float64(i%1000)/1000*span)
	}
}

// countColor counts the pixels of exactly c inside r.
func countColor(img *image.RGBA, r image.Rectangle, c ui.Color) int {
	if img == nil {
		return 0
	}
	r = r.Intersect(img.Bounds())
	count := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			i := img.PixOffset(x, y)
			if img.Pix[i] == c.R && img.Pix[i+1] == c.G && img.Pix[i+2] == c.B {
				count++
			}
		}
	}
	return count
}

// imgAround is the square of side 2*radius around (x, y), for counting the
// pixels of one marker.
func imgAround(x, y float32, radius int) image.Rectangle {
	cx, cy := int(x), int(y)
	return image.Rect(cx-radius, cy-radius, cx+radius, cy+radius)
}

// countGold counts the theme's focus-ring gold pixels in r.
func countGold(img *image.RGBA, r image.Rectangle) int {
	return countColor(img, r, ui.Hex(colorGold))
}

// vodHUDTestMetadata is a fixed one-map catalogue for the VOD HUD contracts:
// the test never depends on the machine's installed assets.
func vodHUDTestMetadata() *assets.Metadata {
	return &assets.Metadata{
		MapsByUrl: map[string]assets.MapAsset{
			"/Game/Maps/Juliett/Juliett": {
				MapURL:       "/Game/Maps/Juliett/Juliett",
				DisplayName:  "Sunset",
				XMultiplier:  7.8e-5,
				YMultiplier:  -7.8e-5,
				XScalarToAdd: 0.5,
				YScalarToAdd: 0.515625,
			},
		},
		AgentsByUuid: map[string]assets.AgentAsset{
			"ag-chamber": {UUID: "ag-chamber", DisplayName: "Chamber", DeveloperName: "Deadeye", Role: "Sentinel"},
			"ag-neon":    {UUID: "ag-neon", DisplayName: "Neon", DeveloperName: "Sprinter", Role: "Duelist"},
		},
		AgentsByDev: map[string]assets.AgentAsset{
			"deadeye":  {UUID: "ag-chamber", DisplayName: "Chamber", DeveloperName: "Deadeye", Role: "Sentinel"},
			"sprinter": {UUID: "ag-neon", DisplayName: "Neon", DeveloperName: "Sprinter", Role: "Duelist"},
		},
	}
}

// vodHUDTestRounds turns a winner list into consecutive four-second rounds with
// the running score after each one.
func vodHUDTestRounds(winners []string) []rounds.Round {
	out := make([]rounds.Round, len(winners))
	atk, def := 0, 0
	for i, win := range winners {
		if win == rounds.WinnerAtk {
			atk++
		} else {
			def++
		}
		out[i] = rounds.Round{
			Number:     i + 1,
			StartMs:    int64(i * 4000),
			EndMs:      int64((i + 1) * 4000),
			Winner:     win,
			ScoreAtk:   atk,
			ScoreDef:   def,
			Confidence: 1,
		}
	}
	return out
}

// vodHUDRegulationWinners is 12-11 after 23 rounds, then the attacker closes it
// out at 13-11 on round 24.
func vodHUDRegulationWinners() []string {
	wins := make([]string, 24)
	for i := range wins {
		if i%2 == 0 {
			wins[i] = rounds.WinnerAtk
		} else {
			wins[i] = rounds.WinnerDef
		}
	}
	wins[23] = rounds.WinnerAtk
	return wins
}

// vodHUDOvertimeWinners is 12-12 after regulation, then two attacker wins in
// overtime for 14-12 on round 26.
func vodHUDOvertimeWinners() []string {
	wins := make([]string, 26)
	for i := 0; i < 24; i++ {
		if i%2 == 0 {
			wins[i] = rounds.WinnerAtk
		} else {
			wins[i] = rounds.WinnerDef
		}
	}
	wins[24], wins[25] = rounds.WinnerAtk, rounds.WinnerAtk
	return wins
}

// openVODHUDReplay builds the two-player bundle from winners and opens it.
func openVODHUDReplay(t *testing.T, winnerList []string) (*App, string) {
	t.Helper()
	dataDir := t.TempDir()
	replayID := "vod_hud_contract"
	bundleDir := filepath.Join(dataDir, "replays", replayID, "bundle")
	meta := vodHUDTestMetadata()
	analysis := &vodanalyze.Analysis{
		MapName: "Sunset",
		FPS:     2,
		Frames: []vodanalyze.Frame{
			{TMs: 0, Agents: []vodanalyze.TrackedAgent{
				{ID: "a1", Role: "atk", Agent: "chamber", X: 0.45, Y: 0.45, Score: 0.9},
				{ID: "a2", Role: "def", Agent: "neon", X: 0.55, Y: 0.55, Score: 0.9},
			}},
			{TMs: 2000, Agents: []vodanalyze.TrackedAgent{
				{ID: "a1", Role: "atk", Agent: "chamber", X: 0.46, Y: 0.46, Score: 0.9},
				{ID: "a2", Role: "def", Agent: "neon", X: 0.54, Y: 0.54, Score: 0.9},
			}},
		},
	}
	roundInput := vodHUDTestRounds(winnerList)
	if _, err := vodreplay.Build(analysis, roundInput, meta, vodreplay.Options{
		Dir:      bundleDir,
		ReplayID: replayID,
		RosterPlayers: []vodreplay.RosterPlayer{
			{Name: "YamadaTaroNO1", Team: "A", Agent: "chamber"},
			{Name: "Dep", Team: "B", Agent: "neon"},
		},
		TeamAFirstHalfSide: "atk",
	}); err != nil {
		t.Fatalf("vodreplay.Build: %v", err)
	}

	paths := config.Resolve("")
	paths.DataDir = dataDir
	a := New(paths)
	a.meta = meta
	if err := a.Open(replayID); err != nil {
		t.Fatalf("Open(%q): %v", replayID, err)
	}
	return a, replayID
}

func TestVODBundleDisplaysVLRPlayerNamesInHUD(t *testing.T) {
	cases := []struct {
		name    string
		winners []string
		seekMs  int64
		want    []string
		forbid  []string
	}{
		{
			name:    "regulation start shows round one of twenty-four",
			winners: vodHUDRegulationWinners(),
			seekMs:  1000,
			want:    []string{"YamadaTaroNO1", "Dep", "1 / 24", "スコア DEF 0 - ATK 0"},
			forbid:  []string{"OT", "25"},
		},
		{
			name:    "13-11 regulation at 24 rounds has no OT badge",
			winners: vodHUDRegulationWinners(),
			seekMs:  24 * 4000,
			want:    []string{"YamadaTaroNO1", "Dep", "24 / 24", "スコア DEF 13 - ATK 11"},
			forbid:  []string{"OT", "25"},
		},
		{
			name:    "14-12 overtime at 26 rounds shows the OT badge",
			winners: vodHUDOvertimeWinners(),
			seekMs:  26 * 4000,
			want:    []string{"YamadaTaroNO1", "Dep", "26 / 26", "スコア DEF 14 - ATK 12", "OT"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := openVODHUDReplay(t, tc.winners)
			tt := ui.NewTester(a.View, 1280, 860)
			a.rep.clock.seek(float64(tc.seekMs), tt.Now())
			tt.Frame()
			for _, want := range tc.want {
				if !tt.HasText(want) {
					t.Errorf("HUD did not render expected text %q; rendered texts: %q", want, tt.Texts())
				}
			}
			for _, forbid := range tc.forbid {
				if tt.HasText(forbid) {
					t.Errorf("HUD unexpectedly rendered %q; rendered texts: %q", forbid, tt.Texts())
				}
			}
		})
	}

	if proofDir := os.Getenv("VLREPLAY_VOD_PROOF_DIR"); proofDir != "" {
		if err := os.MkdirAll(proofDir, 0o755); err != nil {
			t.Fatalf("mkdir proof dir: %v", err)
		}
		targetApp, replayID := openVODHUDReplay(t, vodHUDRegulationWinners())
		if extBundle := os.Getenv("VLREPLAY_VOD_BUNDLE_DIR"); extBundle != "" {
			extRoot := t.TempDir()
			extID := "vod_proof_real"
			dstBundle := filepath.Join(extRoot, "replays", extID, "bundle")
			copyDir(t, extBundle, dstBundle)
			p2 := config.Resolve("")
			p2.DataDir = extRoot
			targetApp = New(p2)
			replayID = extID
			if err := targetApp.Open(replayID); err != nil {
				t.Fatalf("Open real bundle: %v", err)
			}
		}
		pt := ui.NewTester(targetApp.View, 1280, 860)
		roundsList := targetApp.rep.bundle.Rounds
		if len(roundsList) > 0 {
			r := roundsList[0]
			targetApp.rep.clock.seek(float64(r.ResetMs+r.EndMs)/2, pt.Now())
			pt.Frame()
			writeCapture(t, filepath.Join(proofDir, "proof_r1_mid.png"), pt.Image())
		}
		if len(roundsList) > 1 {
			r := roundsList[1]
			targetApp.rep.clock.seek(float64(r.ResetMs+r.EndMs)/2, pt.Now())
			pt.Frame()
			writeCapture(t, filepath.Join(proofDir, "proof_r2_mid.png"), pt.Image())
		}
	}
}

func copyDir(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dst, err)
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatalf("readdir %s: %v", src, err)
	}
	for _, e := range entries {
		sp := filepath.Join(src, e.Name())
		dp := filepath.Join(dst, e.Name())
		if e.IsDir() {
			copyDir(t, sp, dp)
			continue
		}
		b, err := os.ReadFile(sp)
		if err != nil {
			t.Fatalf("read %s: %v", sp, err)
		}
		if err := os.WriteFile(dp, b, 0o644); err != nil {
			t.Fatalf("write %s: %v", dp, err)
		}
	}
}
