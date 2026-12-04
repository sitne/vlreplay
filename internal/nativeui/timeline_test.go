package nativeui

// Interaction and pixel tests for the native replay timeline: the round
// outcome tiles, the current-round scrub bar (phase bands, kill and spike
// markers, pills), the drag scrubbing that pauses and resumes playback, the
// hover preview and the slider's keyboard and accessibility behaviour. The
// numbers behind them are tested in timeline_model_test.go.

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
)

// openTimelineReplay opens the first vlrr replay of the library in a tester of
// the given window size, paused at round 0's reset, and returns the app, the
// tester and the session.
func openTimelineReplay(t *testing.T, width, height int) (*App, *ui.Tester, *replaySession) {
	t.Helper()
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, width, height)
	tt.Frame()
	if a.rep == nil || a.rep.bundle == nil || len(a.rep.bundle.Rounds) == 0 {
		t.Fatal("the opened replay has no rounds")
	}
	return a, tt, a.rep
}

// timelineSeekRound seeks to a round's reset plus offsetMs and renders it.
func timelineSeekRound(t *testing.T, tt *ui.Tester, p *replaySession, index int, offsetMs float64) {
	t.Helper()
	if index < 0 || index >= len(p.bundle.Rounds) {
		t.Fatalf("round index %d out of range", index)
	}
	p.clock.pause(tt.Now())
	p.clock.seek(float64(p.bundle.Rounds[index].ResetMs)+offsetMs, tt.Now())
	p.prepare(p.clock.T())
	tt.Frame()
	if p.roundIndex != index {
		t.Fatalf("seek put the playhead in round %d, want %d", p.roundIndex, index)
	}
}

// timelineTrackCenter is the window point at the middle of the round scrub
// bar's track, where a press always scrubs (the marker lanes are above and
// below the track).
func timelineTrackCenter(p *replaySession, frac float64) (float32, float32) {
	b := p.roundBarBounds
	track := roundBarTrack(b)
	return b.X + float32(clamp01(frac))*b.W, track.Y + track.H/2
}

// timelineRoundWithMarkers finds and seeks to a round whose markers include the
// wanted kind, and returns the marker it found.
func timelineRoundWithMarkers(t *testing.T, tt *ui.Tester, p *replaySession,
	kind timelineMarkerKind) (timelineMarker, roundBarGeometry) {
	t.Helper()
	for index := range p.bundle.Rounds {
		timelineSeekRound(t, tt, p, index, float64(p.bundle.Rounds[index].EndMs-
			p.bundle.Rounds[index].ResetMs)/2)
		g := newRoundBarGeometry(p.currentRound())
		labels := roundPlayerLabels(p.bundle, p.frameNames())
		for _, marker := range roundBarMarkers(p.bundle, p.roundIndex, g, labels) {
			if marker.kind == kind {
				return marker, g
			}
		}
	}
	t.Fatalf("no round has a marker of kind %v", kind)
	return timelineMarker{}, roundBarGeometry{}
}

// TestTimelineRoundTilesSeekToReset clicks round tiles and checks each seeks to
// its round's reset and becomes the current round.
func TestTimelineRoundTilesSeekToReset(t *testing.T) {
	_, tt, p := openTimelineReplay(t, 1280, 860)
	if len(p.bundle.Rounds) < 3 {
		t.Skip("the replay has fewer than three rounds")
	}
	timelineSeekRound(t, tt, p, 0, 0)
	for _, index := range []int{2, 5, 0} {
		if index >= len(p.bundle.Rounds) {
			continue
		}
		label := roundTileAriaLabel(p.bundle.Rounds[index].RoundNumber + 1)
		if err := tt.Click(label); err != nil {
			t.Fatalf("click the tile for round %d (%q): %v", index+1, label, err)
		}
		tt.Frame()
		if got, want := p.clock.T(), float64(p.bundle.Rounds[index].ResetMs); got != want {
			t.Errorf("tile %d seeked to %v ms, want its reset %v", index+1, got, want)
		}
		if p.roundIndex != index {
			t.Errorf("after tile %d the current round is %d, want %d", index+1, p.roundIndex, index)
		}
	}
}

// TestTimelineRoundTileTooltips checks a tile's hover title is the WebView's
// "ラウンド n · <result>" text, including the side-switch suffix where the
// sides change.
func TestTimelineRoundTileTooltips(t *testing.T) {
	_, tt, p := openTimelineReplay(t, 1280, 860)
	// The first round whose tile has a side-switch suffix, if any, plus round 1.
	index := 0
	for i := 1; i < len(p.bundle.Rounds); i++ {
		if roundSwitchOf(p.bundle, i).halfSwitch {
			index = i
			break
		}
	}
	timelineSeekRound(t, tt, p, index, 0)
	label := roundTileAriaLabel(p.bundle.Rounds[index].RoundNumber + 1)
	tile, ok := tt.Find(label)
	if !ok {
		t.Fatalf("tile %q is not laid out", label)
	}
	tt.Move(tile.X+tile.W/2, tile.Y+tile.H/2)
	tt.Advance(1500 * time.Millisecond)
	tt.Frame()
	want := roundTileTitle(p.bundle, index)
	if !tt.HasText(want) {
		t.Errorf("tile %d does not show its title %q; texts: %q", index+1, want, tt.Texts())
	}
	if want := roundOutcomeOf(&p.bundle.Rounds[index]).winLabel; !tt.HasText(want) {
		t.Errorf("tile title does not name the winner %q; texts: %q", want, tt.Texts())
	}
	if sw := roundSwitchOf(p.bundle, index); sw.halfSwitch && !tt.HasText("攻守交代") {
		t.Errorf("half-switch round's title does not mention 攻守交代; texts: %q", tt.Texts())
	}
}

// TestTimelineRoundNavDisabledAtEnds checks 前のラウンド and 次のラウンド are disabled at the
// first and last rounds, as the WebView's round stepper is.
func TestTimelineRoundNavDisabledAtEnds(t *testing.T) {
	_, tt, p := openTimelineReplay(t, 1280, 860)
	timelineSeekRound(t, tt, p, 0, 0)
	if info, ok := tt.Access("前のラウンド"); !ok || !info.Disabled {
		t.Errorf("前のラウンド at the first round is not disabled: %+v (found %v)", info, ok)
	}
	if info, ok := tt.Access("次のラウンド"); !ok || info.Disabled {
		t.Errorf("次のラウンド at the first round is disabled: %+v (found %v)", info, ok)
	}
	if err := tt.Click("次のラウンド"); err != nil {
		t.Fatalf("click 次のラウンド: %v", err)
	}
	tt.Frame()
	if p.roundIndex != 1 {
		t.Fatalf("次のラウンド went to round %d, want 1", p.roundIndex)
	}
	if info, ok := tt.Access("前のラウンド"); !ok || info.Disabled {
		t.Errorf("前のラウンド in round 2 is disabled: %+v (found %v)", info, ok)
	}
	last := len(p.bundle.Rounds) - 1
	timelineSeekRound(t, tt, p, last, 0)
	if info, ok := tt.Access("次のラウンド"); !ok || !info.Disabled {
		t.Errorf("次のラウンド at the last round is not disabled: %+v (found %v)", info, ok)
	}
}

// TestTimelineScrubBarClickSeeks clicks the current round's scrub bar and
// checks it seeks to the round-local position under the pointer.
func TestTimelineScrubBarClickSeeks(t *testing.T) {
	_, tt, p := openTimelineReplay(t, 1280, 860)
	index := 2
	if len(p.bundle.Rounds) <= index {
		index = 0
	}
	timelineSeekRound(t, tt, p, index, 5000)
	if b := p.roundBarBounds; b.W <= 100 {
		t.Fatalf("scrub bar bounds = %+v, want a laid-out bar", b)
	}
	g := newRoundBarGeometry(p.currentRound())
	for _, frac := range []float64{0.25, 0.75} {
		x, y := timelineTrackCenter(p, frac)
		tt.ClickAt(x, y)
		tt.Frame()
		want := g.startMs + frac*g.durMs
		if got := p.clock.T(); math.Abs(got-want) > g.durMs*0.02 {
			t.Errorf("clicking the bar at %.0f%% went to %v ms, want about %v", frac*100, got, want)
		}
	}
}

// TestTimelineScrubPausesAndResumes checks a press on the bar pauses playback,
// dragging follows the pointer and the release resumes what was playing.
func TestTimelineScrubPausesAndResumes(t *testing.T) {
	_, tt, p := openTimelineReplay(t, 1280, 860)
	index := 1
	if len(p.bundle.Rounds) <= index {
		index = 0
	}
	timelineSeekRound(t, tt, p, index, 5000)
	g := newRoundBarGeometry(p.currentRound())

	// While paused, a drag moves the playhead and leaves it paused.
	startX, y := timelineTrackCenter(p, 0.3)
	endX, _ := timelineTrackCenter(p, 0.6)
	tt.Press(startX, y)
	tt.Frame()
	if p.clock.isPlaying() {
		t.Fatal("pressing the paused bar started playback")
	}
	if p.scrubActive != true {
		t.Fatal("the bar does not report a scrub in progress")
	}
	if want := g.startMs + 0.3*g.durMs; math.Abs(p.clock.T()-want) > g.durMs*0.02 {
		t.Errorf("press at 30%% = %v ms, want about %v", p.clock.T(), want)
	}
	tt.Move(endX, y)
	tt.Frame()
	if want := g.startMs + 0.6*g.durMs; math.Abs(p.clock.T()-want) > g.durMs*0.02 {
		t.Errorf("drag to 60%% = %v ms, want about %v", p.clock.T(), want)
	}
	tt.Release(endX, y)
	tt.Frame()
	if p.scrubActive {
		t.Error("the scrub stays active after the release")
	}
	if p.clock.isPlaying() {
		t.Error("releasing a paused drag started playback")
	}

	// While playing, the press pauses and the release resumes.
	timelineSeekRound(t, tt, p, index, 5000)
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if !p.clock.isPlaying() {
		t.Fatal("Space did not start playback")
	}
	x, y := timelineTrackCenter(p, 0.45)
	tt.Press(x, y)
	tt.Frame()
	if p.clock.isPlaying() {
		t.Error("pressing the bar while playing did not pause")
	}
	tt.Move(x+40, y)
	tt.Frame()
	tt.Release(x+40, y)
	tt.Frame()
	if !p.clock.isPlaying() {
		t.Error("releasing the bar did not resume playback")
	}
	// The seek that the drag made stays: playback resumes from there.
	if math.Abs(p.clock.T()-(g.startMs+0.45*g.durMs)) > g.durMs*0.1 {
		t.Errorf("resumed playback at %v ms, want the dragged position near %v",
			p.clock.T(), g.startMs+0.45*g.durMs)
	}
}

// TestTimelineKillMarkerClickSeek checks a kill's × marker is clickable and
// seeks to the kill, and that hovering it names the kill.
func TestTimelineKillMarkerClickSeek(t *testing.T) {
	_, tt, p := openTimelineReplay(t, 1280, 860)
	marker, _ := timelineRoundWithMarkers(t, tt, p, markerKill)
	track := roundBarTrack(p.roundBarBounds)
	x := p.roundBarBounds.X + float32(marker.frac)*p.roundBarBounds.W
	y := track.Y - 8
	// The hover preview names the kill.
	tt.Move(x, y)
	tt.Frame()
	if p.scrubTip == "" || !containsAll(p.scrubTip, []string{"キル: ", "→"}) {
		t.Fatalf("hovering a kill marker reads %q, want the kill note", p.scrubTip)
	}
	if !tt.HasText(p.scrubTip) {
		t.Errorf("the hover preview %q is not drawn as text", p.scrubTip)
	}
	// And pressing it seeks to the kill without moving the round.
	tt.ClickAt(x, y)
	tt.Frame()
	if got := p.clock.T(); math.Abs(got-marker.tMs) > 1 {
		t.Errorf("clicking the kill marker went to %v ms, want the kill at %v", got, marker.tMs)
	}
}

// TestTimelineSpikeMarkersClickSeek checks the plant and defuse markers seek to
// their moments, and the kill/plant labels carry their round-local clocks.
func TestTimelineSpikeMarkersClickSeek(t *testing.T) {
	_, tt, p := openTimelineReplay(t, 1280, 860)
	plant, _ := timelineRoundWithMarkers(t, tt, p, markerPlant)
	track := roundBarTrack(p.roundBarBounds)
	x := p.roundBarBounds.X + float32(plant.frac)*p.roundBarBounds.W
	y := track.Y + track.H + 9
	if p.roundBarBounds.Y+y-track.Y > p.roundBarBounds.Y+p.roundBarBounds.H {
		t.Fatalf("plant marker lane point %v is outside the bar %+v", y, p.roundBarBounds)
	}
	tt.ClickAt(x, y)
	tt.Frame()
	if got := p.clock.T(); math.Abs(got-plant.tMs) > 1 {
		t.Errorf("clicking the plant marker went to %v ms, want %v", got, plant.tMs)
	}
	if !containsAll(plant.label, []string{"スパイク設置", "("}) {
		t.Errorf("plant marker title = %q, want a round-local time", plant.label)
	}

	// A round with a defuse marker, if the replay has one.
	for index := range p.bundle.Rounds {
		round := &p.bundle.Rounds[index]
		if round.DefuseMs == nil {
			continue
		}
		timelineSeekRound(t, tt, p, index, float64(*round.DefuseMs-round.ResetMs))
		g := newRoundBarGeometry(p.currentRound())
		labels := roundPlayerLabels(p.bundle, p.frameNames())
		var defuse timelineMarker
		for _, marker := range roundBarMarkers(p.bundle, p.roundIndex, g, labels) {
			if marker.kind == markerDefuse {
				defuse = marker
			}
		}
		if defuse.label == "" {
			continue
		}
		track = roundBarTrack(p.roundBarBounds)
		x = p.roundBarBounds.X + float32(defuse.frac)*p.roundBarBounds.W
		tt.ClickAt(x, track.Y+track.H+9)
		tt.Frame()
		if got := p.clock.T(); math.Abs(got-defuse.tMs) > 1 {
			t.Errorf("clicking the defuse marker went to %v ms, want %v", got, defuse.tMs)
		}
		return
	}
	t.Log("the replay has no defuse timing in any round")
}

// TestTimelineHoverPreview checks the hover preview names the phase and the
// nearest event, as the WebView's preview pill does.
func TestTimelineHoverPreview(t *testing.T) {
	_, tt, p := openTimelineReplay(t, 1280, 860)
	marker, g := timelineRoundWithMarkers(t, tt, p, markerPlant)
	// Hover exactly on the plant marker so the nearest event is the plant.
	x := p.roundBarBounds.X + float32(g.fracOf(marker.tMs))*p.roundBarBounds.W
	track := roundBarTrack(p.roundBarBounds)
	tt.Move(x, track.Y+track.H/2)
	tt.Frame()
	tip := p.scrubTip
	if !containsAll(tip, []string{"経過", "スパイク設置"}) {
		t.Fatalf("hover preview near the plant = %q, want the plant note", tip)
	}
	if _, ok := tt.Find(tip); !ok {
		t.Errorf("the preview pill %q is not laid out as text", tip)
	}
	// Away from every event the note goes, but the phase stays.
	x = p.roundBarBounds.X + float32(g.fracOf(g.startMs+g.durMs*0.5))*p.roundBarBounds.W
	tt.Move(x, track.Y+track.H/2)
	tt.Frame()
	if containsAll(p.scrubTip, []string{"スパイク設置"}) {
		t.Errorf("the preview at the middle of the round still names the plant: %q", p.scrubTip)
	}
	// Leaving the bar clears the preview.
	tt.Move(p.roundBarBounds.X-40, track.Y)
	tt.Frame()
	if p.scrubTip != "" {
		t.Errorf("the preview stays after the pointer left the bar: %q", p.scrubTip)
	}
}

// TestTimelineKeyboardKeyboard checks the focused scrub bar takes Home, End and
// the arrow keys, and that the window's global arrows do not fire as well.
func TestTimelineKeyboard(t *testing.T) {
	_, tt, p := openTimelineReplay(t, 1280, 860)
	index := 1
	if len(p.bundle.Rounds) <= index {
		index = 0
	}
	timelineSeekRound(t, tt, p, index, 20000)
	g := newRoundBarGeometry(p.currentRound())

	// A click focuses the bar (and seeks; Home below resets that).
	x, y := timelineTrackCenter(p, 0.5)
	tt.ClickAt(x, y)
	tt.Frame()
	if !tt.Focused("ラウンド再生タイムライン") {
		t.Fatalf("clicking the bar did not focus it; focusables: %q", tt.Texts())
	}
	// Space still toggles playback while the bar has the focus: a focused
	// clickable element would otherwise take Space as its own activation.
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if !p.clock.isPlaying() {
		t.Fatal("Space did not start playback while the bar was focused")
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if p.clock.isPlaying() {
		t.Fatal("Space did not pause playback while the bar was focused")
	}
	// Enter on the focused bar is no seek.
	before := p.clock.T()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if p.clock.T() != before {
		t.Errorf("Enter on the focused bar moved the playhead to %v, want %v",
			p.clock.T(), before)
	}

	tt.Key(0, ui.KeyHome)
	tt.Frame()
	if got := p.clock.T(); got != g.startMs {
		t.Errorf("Home went to %v ms, want the round start %v", got, g.startMs)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if got := p.clock.T(); math.Abs(got-(g.startMs+seekStepMs)) > 1 {
		t.Errorf("→ went to %v ms, want %v (one step, not two)",
			got, g.startMs+seekStepMs)
	}
	tt.Key(ui.Shift, ui.KeyRight)
	tt.Frame()
	if want := g.startMs + seekStepMs + seekStepCoarseMs; math.Abs(p.clock.T()-want) > 1 {
		t.Errorf("Shift+→ went to %v ms, want %v", p.clock.T(), want)
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if want := g.startMs + seekStepCoarseMs; math.Abs(p.clock.T()-want) > 1 {
		t.Errorf("← went to %v ms, want %v", p.clock.T(), want)
	}
	tt.Key(0, ui.KeyHome)
	tt.Frame()
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if got := p.clock.T(); got != g.startMs {
		t.Errorf("← at the round start went to %v ms, want it to clamp at %v", got, g.startMs)
	}
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	if got := p.clock.T(); math.Abs(got-g.endMs) > 1 {
		t.Errorf("End went to %v ms, want the round end %v", got, g.endMs)
	}
}

// TestTimelineSliderAccessibility checks the scrub bar looks like a slider to
// assistive technology: its role, name, range, value and step.
func TestTimelineSliderAccessibility(t *testing.T) {
	_, tt, p := openTimelineReplay(t, 1280, 860)
	index := 1
	if len(p.bundle.Rounds) <= index {
		index = 0
	}
	timelineSeekRound(t, tt, p, index, 30000)
	g := newRoundBarGeometry(p.currentRound())
	info, ok := tt.Access("ラウンド再生タイムライン")
	if !ok {
		t.Fatalf("the scrub bar is not in the accessibility tree: %+v", tt.AccessAll())
	}
	if info.Role != ui.RoleSlider {
		t.Errorf("scrub bar role = %v, want a slider", info.Role)
	}
	if !info.Focusable {
		t.Error("scrub bar is not focusable")
	}
	if info.Min != g.startMs || info.Max != g.endMs {
		t.Errorf("scrub bar range = %v..%v, want %v..%v", info.Min, info.Max, g.startMs, g.endMs)
	}
	if math.Abs(info.Now-p.tMs) > 1 {
		t.Errorf("scrub bar value = %v, want the playhead %v", info.Now, p.tMs)
	}
	if info.Step != seekStepMs {
		t.Errorf("scrub bar step = %v, want %v", info.Step, seekStepMs)
	}
	for _, want := range []string{"ラウンド ", roundPhaseShortLabel(p.phase.Phase)} {
		if !containsAll(info.Value, []string{want}) {
			t.Errorf("scrub bar value text = %q, want %q", info.Value, want)
		}
	}
}

// TestTimelinePhaseBandsPixel checks the scrub bar paints its phase bands: a
// buy phase reads blue, a live round reads light, and a planted round red.
func TestTimelinePhaseBandsPixel(t *testing.T) {
	_, tt, p := openTimelineReplay(t, 1280, 860)
	// Find a round with a buy phase that runs into a plant.
	index := -1
	for i := range p.bundle.Rounds {
		round := &p.bundle.Rounds[i]
		if round.PlantMs != nil && round.BuyEndMs > round.ResetMs+1000 &&
			round.BuyEndMs < round.EndMs-1000 {
			index = i
			break
		}
	}
	if index < 0 {
		t.Skip("the replay has no round with a buy phase and a plant")
	}
	round := &p.bundle.Rounds[index]
	g := newRoundBarGeometry(round)
	countBandHues := func() (blue, light, red int) {
		track := roundBarTrack(p.roundBarBounds)
		img := tt.Image()
		if img == nil {
			t.Fatal("no frame image")
		}
		region := image.Rect(int(track.X), int(track.Y),
			int(track.X+track.W), int(track.Y+track.H)).Intersect(img.Bounds())
		for y := region.Min.Y; y < region.Max.Y; y++ {
			for x := region.Min.X; x < region.Max.X; x++ {
				i := img.PixOffset(x, y)
				r, g, b := int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])
				switch {
				case b > r+30 && b > g+20:
					blue++
				case r > 140 && g > 130 && b > 140:
					light++
				case r > g+50 && r > b+60:
					red++
				}
			}
		}
		return
	}
	// In the buy phase the played part is blue.
	timelineSeekRound(t, tt, p, index, 20000)
	blue, _, _ := countBandHues()
	if blue < 20 {
		t.Errorf("the buy phase's bar shows %d blue pixels, want the buy band", blue)
	}
	// Mid-round the live band is the accent's light gradient.
	timelineSeekRound(t, tt, p, index, g.durMs*0.5)
	_, light, _ := countBandHues()
	if light < 20 {
		t.Errorf("the live round's bar shows %d light pixels, want the live band", light)
	}
	// Once planted, the planted band is red.
	plantOffset := float64(*round.PlantMs-round.ResetMs) + 5000
	timelineSeekRound(t, tt, p, index, plantOffset)
	_, _, red := countBandHues()
	if red < 20 {
		t.Errorf("the planted round's bar shows %d red pixels, want the planted band", red)
	}
}

// TestTimelineOneScrubBar checks the dock's single time control: the round's
// start and its length label the two ends of the one bar, the current time is
// painted beside the playhead, and the accent stays with the playhead and the
// pointer instead of colouring a band (the overlap this change removed).
func TestTimelineOneScrubBar(t *testing.T) {
	_, tt, p := openTimelineReplay(t, 1280, 860)
	index := 1
	if len(p.bundle.Rounds) <= index {
		index = 0
	}
	// A moment with the round's own clock running, so the transport clock can
	// never be mistaken for the bar's 0:00.
	timelineSeekRound(t, tt, p, index, 20000)
	g := newRoundBarGeometry(p.currentRound())
	bar := p.roundBarBounds
	if bar.W <= 100 || bar.H <= 10 {
		t.Fatalf("scrub bar bounds = %+v, want a laid-out bar", bar)
	}

	// 0:00 labels the bar's left end and the round's length its right end: the
	// pair frames the one bar, rather than sitting inside it.
	start, ok := tt.Find(timelineStartLabel)
	if !ok {
		t.Fatalf("the scrub bar has no %s end label; texts: %q", timelineStartLabel, tt.Texts())
	}
	if start.X+start.W > bar.X+1 {
		t.Errorf("the %s label at %+v is not left of the bar %+v", timelineStartLabel, start, bar)
	}
	if start.Y < bar.Y-1 || start.Y+start.H > bar.Y+bar.H+1 {
		t.Errorf("the %s label at %+v is not on the bar's row %+v", timelineStartLabel, start, bar)
	}
	length := roundLengthLabel(g)
	end, ok := tt.Find(length)
	if !ok {
		t.Fatalf("the scrub bar has no %q end label; texts: %q", length, tt.Texts())
	}
	if end.X < bar.X+bar.W-1 {
		t.Errorf("the %q label at %+v is not right of the bar %+v", length, end, bar)
	}

	// The current time is painted beside the playhead, and it is the only
	// accent on the track: a band never takes the playhead's colour.
	frame := tt.Image()
	if frame == nil {
		t.Fatal("no frame image")
	}
	track := roundBarTrack(bar)
	thumbX := bar.X + float32(g.fracOf(p.tMs))*bar.W
	isAmber := func(r, g, b int) bool { return r > 180 && g > 110 && g < 220 && b < 120 }
	pillLane := image.Rect(int(thumbX), int(track.Y-3),
		int(thumbX+52), int(track.Y+track.H+3))
	if got := countColorIf(frame, pillLane, isAmber); got < 5 {
		t.Errorf("the playhead's clock shows %d accent pixels beside the thumb, want the time pill", got)
	}
	// Left of the playhead's pill the track is bands only.
	leftOfPill := image.Rect(int(track.X), int(track.Y),
		int(thumbX-36), int(track.Y+track.H)).Intersect(frame.Bounds())
	if got := countColorIf(frame, leftOfPill, isAmber); got > 0 {
		t.Errorf("the played bands show %d accent pixels, want the accent on the playhead and the pointer only", got)
	}
}

func countColorIf(img *image.RGBA, r image.Rectangle, match func(r, g, b int) bool) int {
	if img == nil {
		return 0
	}
	r = r.Intersect(img.Bounds())
	count := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			i := img.PixOffset(x, y)
			if match(int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])) {
				count++
			}
		}
	}
	return count
}

// TestTimelineRoundTilesPixel checks the tile row paints the win-side colours,
// the current round's highlight, and a badge for every round.
func TestTimelineRoundTilesPixel(t *testing.T) {
	_, tt, p := openTimelineReplay(t, 1280, 860)
	timelineSeekRound(t, tt, p, 0, 0)
	row := p.tileRowBounds
	if row.W <= 100 || row.H <= 10 {
		t.Fatalf("tile row bounds = %+v, want a laid-out row", row)
	}
	img := tt.Image()
	if img == nil {
		t.Fatal("no frame image")
	}
	region := image.Rect(int(row.X), int(row.Y), int(row.X+row.W), int(row.Y+row.H))
	defender := countNearColor(img, region, ui.Hex(colorWinDefender), 30)
	attacker := countNearColor(img, region, ui.Hex(colorWinAttacker), 30)
	if defender == 0 {
		t.Errorf("the tile row shows no defender-win badges")
	}
	if attacker == 0 {
		t.Errorf("the tile row shows no attacker-win badges")
	}
	// The current round's tile is highlighted with the accent, and moving to
	// another round moves the highlight.
	first := roundTileAriaLabel(p.bundle.Rounds[0].RoundNumber + 1)
	tile, ok := tt.Find(first)
	if !ok {
		t.Fatalf("round 1's tile %q is not laid out", first)
	}
	highlight := countNearColor(img, imgRect(tile), ui.Hex(colorAccentStrong), 24)
	if highlight == 0 {
		t.Errorf("the current round's tile is not highlighted")
	}
	if len(p.bundle.Rounds) > 1 {
		timelineSeekRound(t, tt, p, 1, 0)
		img = tt.Image()
		nextLabel := roundTileAriaLabel(p.bundle.Rounds[1].RoundNumber + 1)
		next, ok := tt.Find(nextLabel)
		if !ok {
			t.Fatalf("round 2's tile %q is not laid out", nextLabel)
		}
		if got := countNearColor(img, imgRect(next), ui.Hex(colorAccentStrong), 24); got == 0 {
			t.Error("the highlight did not move to the next round's tile")
		}
	}
}

// TestTimelineKillMarkersPixel checks kill markers are painted in the killer's
// team colour above the track.
func TestTimelineKillMarkersPixel(t *testing.T) {
	_, tt, p := openTimelineReplay(t, 1280, 860)
	marker, _ := timelineRoundWithMarkers(t, tt, p, markerKill)
	track := roundBarTrack(p.roundBarBounds)
	img := tt.Image()
	lane := image.Rect(int(p.roundBarBounds.X), int(track.Y-16),
		int(p.roundBarBounds.X+p.roundBarBounds.W), int(track.Y)-1).Intersect(img.Bounds())
	teal := countNearColor(img, lane, ui.Hex(colorDefender), 60)
	red := countNearColor(img, lane, ui.Hex(colorAttacker), 60)
	if teal == 0 && red == 0 {
		t.Errorf("the kill marker lane shows neither team colour (marker %+v)", marker)
	}
	// A round with no kills at all shows no marker lane pixels.
	for index := range p.bundle.Rounds {
		hasKill := false
		for i := range p.bundle.Kills {
			if p.bundle.Kills[i].Round == index {
				hasKill = true
				break
			}
		}
		if hasKill {
			continue
		}
		timelineSeekRound(t, tt, p, index, 0)
		img = tt.Image()
		lane = image.Rect(int(p.roundBarBounds.X), int(track.Y-16),
			int(p.roundBarBounds.X+p.roundBarBounds.W), int(track.Y)-1).Intersect(img.Bounds())
		if got := countNearColor(img, lane, ui.Hex(colorDefender), 60) +
			countNearColor(img, lane, ui.Hex(colorAttacker), 60); got > 0 {
			t.Errorf("round %d has no kills but its marker lane shows %d team pixels", index+1, got)
			break
		}
		break
	}
}

// TestTimelineNarrowLayout checks the whole timeline keeps working at the
// shipped 960x600 floor: the rows fit, the controls are still there, and the
// layer toggles share the tile row without pushing the dock over the map.
func TestTimelineNarrowLayout(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 960, 600)
	tt.Frame()
	p := a.rep
	for _, size := range []struct{ w, h int }{{960, 600}} {
		tt.SetSize(size.w, size.h)
		tt.Frame()
		if b := p.roundBarBounds; b.W < 200 || b.H < 10 ||
			b.X < 0 || b.Y < 0 || b.X+b.W > float32(size.w)+1 || b.Y+b.H > float32(size.h)+1 {
			t.Errorf("%dx%d: scrub bar bounds %+v are not usable in the window",
				size.w, size.h, b)
		}
		if b := p.tileRowBounds; b.W < 100 || b.H < 10 {
			t.Errorf("%dx%d: tile row bounds %+v are not laid out", size.w, size.h, b)
		}
		// The dock's two time rows are the tiles and the scrub bar: the thin
		// overview bar and the separate elapsed read-out are gone, so the
		// whole dock is shorter than the 178.6 px it was (a 16 px drop is the
		// design target, and the map gets the difference).
		if b := p.dockBounds; b.H <= 0 || b.H > 170 {
			t.Errorf("%dx%d: the timeline dock is %v px high (%+v), want at most 170",
				size.w, size.h, b.H, b)
		}
		if p.roundBarBounds.H != float32(timelineScrubHeight) &&
			p.roundBarBounds.H != float32(timelineScrubCompact) {
			t.Errorf("%dx%d: scrub bar height %v is neither row size",
				size.w, size.h, p.roundBarBounds.H)
		}
		for _, want := range []string{"1 / ", "前のラウンド", "次のラウンド", "再生"} {
			if !tt.HasText(want) {
				t.Errorf("%dx%d: the controls do not show %q; texts: %q",
					size.w, size.h, want, tt.Texts())
			}
		}
		// The six display-layer toggles are in the tile row, inside the window.
		for _, name := range []string{"視界コーン", "壁遮蔽", "アビリティ / 地面効果 / ドア表示",
			"トレーサー", "移動トレイル", "コールアウト表示"} {
			info, ok := tt.AccessByRole(ui.RoleToggleButton, name)
			if !ok {
				t.Errorf("%dx%d: the dock has no %q layer toggle", size.w, size.h, name)
				continue
			}
			if b := info.Bounds; b.X < 0 || b.Y < 0 || b.X+b.W > float32(size.w)+1 ||
				b.Y+b.H > float32(size.h)+1 {
				t.Errorf("%dx%d: the %q layer toggle at %+v leaves the window",
					size.w, size.h, name, b)
			}
		}
	}
}

// TestTimelineV2TRounds checks a v2t replay's round tiles and scrub bar use
// its own rounds, independent of the vlrr fixtures.
func TestTimelineV2TRounds(t *testing.T) {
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
	tt.Frame()
	p := a.rep
	if p.bundle == nil || len(p.bundle.Rounds) == 0 {
		t.Fatalf("v2t replay has no rounds: %+v", p.bundle)
	}
	// Every round has its tile.
	for index := range p.bundle.Rounds {
		label := roundTileAriaLabel(p.bundle.Rounds[index].RoundNumber + 1)
		if _, ok := tt.Find(label); !ok {
			t.Errorf("v2t round %d's tile %q is not laid out", index+1, label)
		}
	}
	// Clicking a later round's tile seeks to its reset.
	last := len(p.bundle.Rounds) - 1
	if err := tt.Click(roundTileAriaLabel(p.bundle.Rounds[last].RoundNumber + 1)); err != nil {
		t.Fatalf("click the last round's tile: %v", err)
	}
	tt.Frame()
	if got, want := p.clock.T(), float64(p.bundle.Rounds[last].ResetMs); got != want {
		t.Errorf("the last round's tile seeked to %v ms, want %v", got, want)
	}
	// And the scrub bar belongs to that round.
	g := newRoundBarGeometry(p.currentRound())
	if b := p.roundBarBounds; b.W <= 100 {
		t.Fatalf("v2t scrub bar bounds = %+v", b)
	}
	if info, ok := tt.Access("ラウンド再生タイムライン"); !ok ||
		info.Min != g.startMs || info.Max != g.endMs {
		t.Errorf("v2t scrub bar range = %+v (found %v), want %v..%v",
			info, ok, g.startMs, g.endMs)
	}
}

// containsAll reports whether s contains every want.
func containsAll(s string, want []string) bool {
	for _, w := range want {
		if !strings.Contains(s, w) {
			return false
		}
	}
	return true
}

// imgRect is an image rectangle from a UI rectangle.
func imgRect(r ui.Rect) image.Rectangle {
	return image.Rect(int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H))
}

// countNearColor counts the pixels of img inside r within tol per channel of c.
func countNearColor(img *image.RGBA, r image.Rectangle, c ui.Color, tol int) int {
	if img == nil {
		return 0
	}
	r = r.Intersect(img.Bounds())
	count := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			i := img.PixOffset(x, y)
			if absInt(int(img.Pix[i])-int(c.R)) <= tol &&
				absInt(int(img.Pix[i+1])-int(c.G)) <= tol &&
				absInt(int(img.Pix[i+2])-int(c.B)) <= tol {
				count++
			}
		}
	}
	return count
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// TestTimelineHelpers pins the small formatting helpers the timeline uses.
func TestTimelineHelpers(t *testing.T) {
	if got := roundPhaseShortLabel(replay.PhaseLive); got != "ラウンド中" {
		t.Errorf("live phase label = %q", got)
	}
	// The scrub bar's right-end label is the round's length, not its start.
	if got := roundLengthLabel(newRoundBarGeometry(&replay.Round{ResetMs: 0, EndMs: 100000})); got != "1:40" {
		t.Errorf("round length label = %q, want 1:40", got)
	}
	if got := roundLengthLabel(newRoundBarGeometry(&replay.Round{ResetMs: 47, EndMs: 147331})); got != "2:27" {
		t.Errorf("bundle-timed round length label = %q, want 2:27", got)
	}
}
