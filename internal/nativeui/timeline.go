package nativeui

// The replay screen's timeline: the round outcome tiles and the one scrub bar
// of the round they show — its phase bands, kill and spike markers, its two
// end labels and the playhead with the current time beside it. It is the
// native form of the WebView's TimelineBar.tsx (src/components/TimelineBar.tsx);
// the numbers behind it live in timeline_model.go.
//
// The dock deliberately holds exactly one time control: the tile row says
// where in the match, the scrub says where in the round. The thin
// whole-replay bar and the separate elapsed read-out that used to sit beside
// them are gone — both repeated the playhead and left the pointer guessing
// which bar it could drag.

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
)

// Timeline row sizes. React's tile row is 38 px and its scrub lane 44 px; the
// native rows are a little shorter so the map keeps its room at 960×600, and
// shorter again under 560 px of window height (timelineCompact).
const (
	timelineTilesHeight  = 38
	timelineTilesCompact = 32
	timelineScrubHeight  = 46
	timelineScrubCompact = 40
	// timelineScrubTolerance is the hover distance, in fractions of the bar,
	// within which a hover preview names an event (React's 0.015).
	timelineScrubTolerance = 0.015
	// timelineTooltipMaxWidth caps the width of the hover preview pill.
	timelineTooltipMaxWidth = 280
	seekStepFineMs          = 500.0
	// timelineStartLabel labels the scrub bar's left end: the round's own
	// zero. The right end carries the round's length, which the bundle
	// decides, so that one is formatted rather than written down.
	timelineStartLabel = "0:00"
)

// Timeline icons, from src/components/Icons.tsx. They are drawn in a 24-unit
// square through Painter.Transform. The paths are built from lines and circles
// rather than the WebView's SVG path data: the SVG parser does not reliably
// keep implicit linetos and cusps, which turned the pliers and the burst into
// blobs, and these shapes have to read at 11 px.
var (
	iconEliminationRing  = (&ui.Path{}).Circle(12, 12, 6.8)
	iconEliminationCross = linePair(4.2, 4.2, 19.8, 19.8, 19.8, 4.2, 4.2, 19.8)
	iconDetonateBurst    = starPath(12, 12, 10, 5.2, 8)
	iconPliersJawLeft    = linePath(7, 3.8, 11.2, 9.4)
	iconPliersJawRight   = linePath(17, 3.8, 12.8, 9.4)
	iconPliersHandleL    = linePath(11.2, 9.4, 7.6, 20)
	iconPliersHandleR    = linePath(12.8, 9.4, 16.4, 20)
	iconTimeoutRing      = (&ui.Path{}).Circle(12, 12, 8.2)
	iconTimeoutHands     = (&ui.Path{}).MoveTo(12, 7).LineTo(12, 12).LineTo(15.6, 14.3)
	// The side switch's two round arrows, as straight exchange arrows: at the
	// 11 px the marker draws, the arrows read and the arcs do not.
	iconSideSwitchTop     = linePath(6, 8, 17.5, 8)
	iconSideSwitchTopTip  = linePath(6, 8, 9.5, 4.8)
	iconSideSwitchTopTip2 = linePath(6, 8, 9.5, 11.2)
	iconSideSwitchBot     = linePath(6.5, 16, 18, 16)
	iconSideSwitchBotTip  = linePath(18, 16, 14.5, 12.8)
	iconSideSwitchBot2    = linePath(18, 16, 14.5, 19.2)
	// The spike's hexagonal plates: a hexagon ring, which is the spike's own
	// silhouette at the marker's 11 px.
	iconSpikePlates = hexRingPath(12, 12, 10, 6.2)
)

// linePath is a path of one segment, for strokes.
func linePath(x0, y0, x1, y1 float32) *ui.Path {
	return (&ui.Path{}).MoveTo(x0, y0).LineTo(x1, y1)
}

// linePair is two segments in one path, for one stroke.
func linePair(x0, y0, x1, y1, x2, y2, x3, y3 float32) *ui.Path {
	return (&ui.Path{}).MoveTo(x0, y0).LineTo(x1, y1).MoveTo(x2, y2).LineTo(x3, y3)
}

// starPath is a star of points around (cx, cy), from the outer radius to the
// inner one, closed: the detonate burst.
func starPath(cx, cy, outer, inner float32, points int) *ui.Path {
	path := &ui.Path{}
	step := math.Pi / float32(points)
	angle := float32(-math.Pi / 2)
	for i := 0; i < points*2; i++ {
		radius := outer
		if i%2 == 1 {
			radius = inner
		}
		x := cx + radius*float32(math.Cos(float64(angle)))
		y := cy + radius*float32(math.Sin(float64(angle)))
		if i == 0 {
			path.MoveTo(x, y)
		} else {
			path.LineTo(x, y)
		}
		angle += step
	}
	return path.Close()
}

// hexRingPath is a regular hexagon ring: the outer hexagon and the inner one,
// filled with the even-odd rule to leave the hole.
func hexRingPath(cx, cy, outer, inner float32) *ui.Path {
	path := &ui.Path{}
	for i := 0; i < 6; i++ {
		angle := float32(-math.Pi/2) + float32(i)*math.Pi/3
		x := cx + outer*float32(math.Cos(float64(angle)))
		y := cy + outer*float32(math.Sin(float64(angle)))
		if i == 0 {
			path.MoveTo(x, y)
		} else {
			path.LineTo(x, y)
		}
	}
	path.Close()
	for i := 0; i < 6; i++ {
		angle := float32(-math.Pi/2) + float32(i)*math.Pi/3
		x := cx + inner*float32(math.Cos(float64(angle)))
		y := cy + inner*float32(math.Sin(float64(angle)))
		if i == 0 {
			path.MoveTo(x, y)
		} else {
			path.LineTo(x, y)
		}
	}
	return path.Close()
}

// roundTileKey identifies a round tile's element across frames, so its hover
// state and its place in the focus order survive rebuilds.
type roundTileKey struct{ index int }

// timelineCompact reports whether the window is short enough for the compact
// timeline rows.
func timelineCompact(c *ui.Context) bool {
	_, h := c.Size()
	return h < 560
}

// currentRound is the round the playhead is in, or nil when the replay has no
// rounds (a bundle that failed to parse).
func (p *replaySession) currentRound() *replay.Round {
	if p.bundle == nil || p.roundIndex < 0 || p.roundIndex >= len(p.bundle.Rounds) {
		return nil
	}
	return &p.bundle.Rounds[p.roundIndex]
}

// barGeometry is the current round's scrub bar geometry.
func (p *replaySession) barGeometry() roundBarGeometry {
	return newRoundBarGeometry(p.currentRound())
}

// seekTo moves the playhead to tMs and prepares the frame it shows. The play
// state is kept, as the WebView's onSeek does: the bar's own press handling
// pauses around a drag when it needs to.
func (p *replaySession) seekTo(tMs float64, now time.Time, c *ui.Context) {
	p.clock.seek(tMs, now)
	p.prepare(p.clock.T())
	c.Invalidate()
}

// roundTiles is the row of round outcome tiles above the scrub bar: the
// WebView TimelineBar's vlr.gg-style round rail (TimelineBar.tsx:431-589).
// Each tile shows the round's number over its win-side coloured result badge,
// with an OT or half-switch marker where the sides change and the current
// round highlighted; the row scrolls sideways when the match is long, and
// clicking a tile seeks to that round's reset.
func (a *App) roundTiles(c *ui.Context, p *replaySession, now time.Time) {
	if p.bundle == nil || len(p.bundle.Rounds) == 0 {
		return
	}
	height := float32(timelineTilesHeight)
	compact := timelineCompact(c)
	if compact {
		height = timelineTilesCompact
	}
	row := ui.Row(c).FillWidth().Height(height).AlignItems(ui.Center).Gap(8)
	row.Draw(func(pt *ui.Painter, r ui.Rect) { p.tileRowBounds = r })
	row.Children(func() {
		ui.ScrollHorizontal(c).Grow(1).Children(func() {
			ui.Row(c).Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				for index := range p.bundle.Rounds {
					a.roundTile(c, p, index, height, compact, now)
				}
			})
		})
		if p.barGeometry().hasBuy {
			buyPhaseLegend(c, ui.Hex(colorBuyPhase))
		}
		// The six display-layer toggles live in the dock the layers change
		// (F-01): pressed-face icon buttons with their names in Label/tooltip.
		// They share the tile row rather than taking a row of their own, so the
		// map keeps its height at the 960×600 floor.
		verticalRule(c)
		ui.Text(c, "表示").FontSize(fontSizeMeta).Bold().
			TextColor(ui.Hex(colorTextMuted)).
			Tooltip("地図に重ねる表示レイヤー（視界・トレーサー・コールアウトなど）")
		size, iconSize := float32(28), float32(16)
		if compact {
			size, iconSize = 24, 14
		}
		a.displayLayerToggles(c, size, iconSize)
	})
}

// roundTile is one round's tile plus the OT/half-switch marker before it.
//
// A tile is a pointer target and a button to assistive technology, but not a
// tab stop: a long match would put its twenty-something tiles ahead of the
// scrub bar in the focus order, and the scrub bar's Home/End/←/→ and the
// [ / ] round keys already reach every round from the keyboard.
func (a *App) roundTile(c *ui.Context, p *replaySession, index int, height float32,
	compact bool, now time.Time) {
	bundle := p.bundle
	round := &bundle.Rounds[index]
	outcome := roundOutcomeOf(round)
	sw := roundSwitchOf(bundle, index)
	number := round.RoundNumber + 1
	active := index == p.roundIndex

	group := ui.Row(c.Key(roundTileKey{index})).Gap(spaceXS).AlignItems(ui.Center)
	group.Children(func() {
		switch {
		case sw.otStart:
			ui.Text(c, "OT").FontSize(fontSizeMeta).Bold().Padding(2, 0).
				TextColor(ui.Hex(colorAccentStrong))
		case sw.halfSwitch:
			mark := ui.Box(c).Width(13).Height(20).Tooltip("攻守交代 (ハーフタイム)")
			mark.Draw(func(pt *ui.Painter, r ui.Rect) {
				drawSideSwitchIcon(pt, r.X+1, r.Y+3, 11,
					ui.Hex(colorTextMuted).Alpha(0.9))
			})
		}
		badgeSize := float32(18)
		gap := float32(0)
		if compact {
			badgeSize, gap = 16, 1
		}
		tile := ui.Column(c).Width(26).Height(height-2).Radius(5).Padding(1, 2).
			Gap(gap).AlignItems(ui.Center).Cursor(ui.CursorPointer).
			Role(ui.RoleButton).Label(roundTileAriaLabel(number)).
			Tooltip(roundTileTitle(bundle, index))
		if active {
			tile = tile.Background(ui.Hex(colorAccentStrong).Alpha(0.14)).
				Border(1.5, ui.Hex(colorAccentStrong))
		} else {
			tile = tile.Background(ui.Hex(colorBGCard).Alpha(0.55)).
				Border(1, ui.Hex(colorTextMuted).Alpha(0.12))
		}
		tile.Children(func() {
			numberColor := ui.Hex(colorTextMuted)
			bold := false
			if active {
				numberColor = ui.Hex(colorAccentStrong)
				bold = true
			}
			// The tile's number is metadata, not a smaller tier: it uses the
			// same 11 px floor as every other read-out (F-25).
			label := ui.Text(c, strconv.Itoa(number)).FontSize(fontSizeMeta).TextColor(numberColor)
			if bold {
				label = label.Bold()
			}
			badge := ui.Box(c).Width(badgeSize).Height(badgeSize).Radius(4).
				Background(ui.Hex(outcome.winColorHex()).Alpha(outcome.winAlpha()))
			badge.Draw(func(pt *ui.Painter, r ui.Rect) {
				drawRoundOutcomeIcon(pt, r, outcome.kind)
			})
		})
		if tile.Clicked() {
			p.seekTo(float64(round.ResetMs), now, c)
		}
	})
}

// buyPhaseLegend is the small hatched swatch and label the tile row ends with
// (TimelineBar.tsx:563-588), shown while the current round has a buy phase.
func buyPhaseLegend(c *ui.Context, color ui.Color) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		swatch := ui.Box(c).Width(12).Height(7).Radius(2)
		swatch.Draw(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(r, color.Alpha(0.10), 2)
			pt.Stroke(r, color.Alpha(0.45), 2, 1)
			pt.Clip(r, 2, func() {
				drawDiagonalHatch(pt, r, color.Alpha(0.5), 3, 1.2)
			})
		})
		ui.Text(c, "購入フェーズ").FontSize(fontSizeMeta).TextColor(ui.Hex(colorTextMuted)).NoWrap().
			Tooltip("購入フェーズ（バリア解除まで）")
	})
}

// timelineScrub is the dock's one scrub bar: the round's start (0:00) labels
// its left end and the round's length its right end, so both readings frame
// the very bar the pointer drags. It draws the phase bands from
// TimelineBar.tsx:673-780, the buy/post boundary ticks, the clickable kill,
// plant, defuse and explode markers, the playhead with the round-local clock
// beside it, and the hover/scrub preview. It is the only bar on the screen.
func (a *App) timelineScrub(c *ui.Context, p *replaySession, now time.Time) {
	round := p.currentRound()
	if round == nil {
		return
	}
	g := newRoundBarGeometry(round)
	height := float32(timelineScrubHeight)
	if timelineCompact(c) {
		height = timelineScrubCompact
	}
	ui.Row(c).FillWidth().Height(height).AlignItems(ui.Center).Gap(spaceS).Children(func() {
		roundEndLabel(c, timelineStartLabel, "ラウンド開始 (0:00)")
		a.roundScrubBar(c, p, now, round, g, height)
		roundEndLabel(c, roundLengthLabel(g), "ラウンドの長さ")
	})
}

// roundEndLabel is one of the scrub bar's two end labels. They sit in the
// muted metadata tier so the bar's playhead and its amber clock stay the
// brightest thing on the row.
func roundEndLabel(c *ui.Context, text, tooltip string) {
	ui.Text(c, text).FontSize(fontSizeMeta).TextColor(ui.Hex(colorTextMuted)).
		NoWrap().Tooltip(tooltip)
}

// roundLengthLabel is the scrub bar's right-end label: the round's length as
// the bundle times it, from the reset to the round's end (post-round included).
func roundLengthLabel(g roundBarGeometry) string {
	return formatDuration(int64(math.Round(g.durMs)))
}

// roundScrubBar is the current round's scrub bar: the phase bands, the buy/post
// boundary ticks, the kill, plant, defuse and explode markers, the current
// time beside the playhead and the hover/scrub preview. Clicking or dragging
// it pauses playback while the pointer is down and resumes it on release, as
// React's scrubbing does.
func (a *App) roundScrubBar(c *ui.Context, p *replaySession, now time.Time,
	round *replay.Round, g roundBarGeometry, height float32) {
	labels := roundPlayerLabels(p.bundle, p.frameNames())
	markers := roundBarMarkers(p.bundle, p.roundIndex, g, labels)
	events := roundHoverEvents(p.bundle, p.roundIndex, g, labels)

	bar := ui.Box(c.Key("round-scrub")).Grow(1).Height(height).
		Cursor(ui.CursorPointer).Focusable().
		Role(ui.RoleSlider).Label("ラウンド再生タイムライン").
		Range(g.startMs, g.endMs, p.tMs).
		Value(p.roundAriaValueText(round)).
		// The kill/plant/defuse markers are painted onto the track and hit-tested,
		// not elements; their round summary is the slider's Description so the
		// round's events reach a screen reader (I-12).
		Description(roundMarkerDescription(markers)).
		Step(seekStepMs)
	bar.Draw(func(pt *ui.Painter, r ui.Rect) {
		p.roundBarBounds = r
		drawRoundScrubBar(p, pt, r, round, g, markers)
	})
	bar.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputScroll {
			return false
		}
		target, ok := p.timelineWheelTarget(ev, g)
		if !ok {
			return false
		}
		if target == p.tMs {
			return true
		}
		p.seekTo(target, now, c)
		return true
	})

	w := p.roundBarBounds.W
	h := p.roundBarBounds.H
	trackLocalTop := roundBarTrack(p.roundBarBounds).Y - p.roundBarBounds.Y
	trackLocalH := roundBarTrack(p.roundBarBounds).H
	playing := p.clock.isPlaying()

	// The pointer's position on the bar. While the press is held, the pointer
	// position still tracks moves outside the bar (as React's pointer capture
	// does), so a drag past either end clamps to that end.
	x, y, over := bar.PointerPosition()
	frac := -1.0
	if w > 1 && (over || bar.Pressed()) {
		frac = clamp01(float64(x / w))
	}
	// Which marker lane the pointer is in: above the track for kills, below it
	// for the spike and the pills, and neither on the track itself, where a
	// press scrubs.
	lane := markerLaneNone
	if h > 1 {
		switch {
		case y < trackLocalTop-2:
			lane = markerLaneTop
		case y > trackLocalTop+trackLocalH+1:
			lane = markerLaneBottom
		}
	}
	markerAt := func() (timelineMarker, bool) {
		if lane == markerLaneNone {
			return timelineMarker{}, false
		}
		return hitTimelineMarker(markers, float64(x), float64(w), lane)
	}

	switch {
	case bar.Pressed() && !p.scrubActive:
		// A press starts a scrub: pause until the pointer lets go, unless it
		// landed on a marker, which is a seek of its own and keeps playing.
		p.scrubActive = true
		if marker, ok := markerAt(); ok {
			p.scrubMarker = true
			p.scrubHoverFrac = marker.frac
			p.seekTo(marker.tMs, now, c)
			break
		}
		p.scrubMarker = false
		p.scrubWasPlaying = playing
		if playing {
			p.clock.pause(now)
		}
		if frac >= 0 {
			p.scrubHoverFrac = frac
			p.seekTo(g.msAtFrac(frac), now, c)
		}
	case bar.Pressed() && p.scrubActive:
		if !p.scrubMarker && frac >= 0 {
			p.scrubHoverFrac = frac
			p.seekTo(g.msAtFrac(frac), now, c)
		}
	case p.scrubActive:
		// The press ended: resume what the press interrupted.
		p.finishScrub(&p.clock, now)
		c.Invalidate()
	}

	if !p.scrubActive {
		// A click that began and ended since the last frame still seeks.
		if over && bar.Clicked() {
			if marker, ok := markerAt(); ok {
				p.seekTo(marker.tMs, now, c)
			} else if frac >= 0 {
				p.seekTo(g.msAtFrac(frac), now, c)
			}
		}
		if over {
			p.scrubHoverFrac = frac
		} else {
			p.scrubHoverFrac = -1
		}
	}

	// The hover/scrub preview: the phase, its clock, the round-local elapsed
	// time and the nearest event, as React's preview pill reads.
	previewMs := p.tMs
	if !p.scrubActive && over {
		previewMs = g.msAtFrac(frac)
	}
	previewFrac := p.scrubHoverFrac
	if p.scrubActive {
		previewMs = p.tMs
		previewFrac = g.fracOf(p.tMs)
	}
	if previewFrac >= 0 && (over || p.scrubActive) {
		p.scrubTip = roundHoverTooltip(round, g, events, previewMs)
	} else {
		p.scrubTip = ""
	}

	// The preview pill is a real element (so assistive technology and tests
	// can read it), absolutely placed over the bar's top lane.
	bar.Children(func() {
		if p.scrubTip == "" || w <= 1 {
			return
		}
		textWidth, _ := c.MeasureText(0, ui.Span{Text: p.scrubTip, Size: 10, Weight: 700})
		if textWidth <= 0 {
			textWidth = float32(len([]rune(p.scrubTip))) * 6
		}
		if textWidth > timelineTooltipMaxWidth {
			textWidth = timelineTooltipMaxWidth
		}
		pillW := textWidth + 12
		left := float32(previewFrac)*w - pillW/2
		if left < 2 {
			left = 2
		}
		if maxLeft := w - pillW - 2; left > maxLeft {
			left = maxLeft
		}
		pill := ui.Box(c).Absolute().Left(left).Top(1).Width(pillW).Height(20).
			Radius(4).Background(ui.Hex(colorBGDeep).Alpha(0.97)).
			Border(1, ui.Hex(colorTextMuted).Alpha(0.3)).Padding(2, spaceS)
		pill.Children(func() {
			ui.Text(c, p.scrubTip).FontSize(fontSizeMeta).Bold().
				TextColor(ui.Hex(colorText)).NoWrap()
		})
	})

	// The bar takes Home/End and ←/→ while it has the keyboard focus, as
	// React's slider does; the window's own ←/→ shortcuts cover the bar
	// while something else has the focus, so the two never both act. The steps
	// are the screen's: 2 seconds, or 5 with Shift (React's slider uses 1 s),
	// so a key press moves as far wherever the focus is; Home and End clamp to
	// the round's own bounds, as React's do.
	//
	// Space and Enter reach a focused element as its activation first (MyGo's
	// engine clicks a focused clickable element with them), so the bar claims
	// them: Space keeps toggling playback as it does everywhere on the screen,
	// and Enter does nothing rather than seeking to wherever the pointer last
	// was, which a click on the bar would do.
	switch {
	case bar.Shortcut(0, ui.KeySpace):
		if !c.ShortcutRepeated() {
			p.clock.toggle(now)
			c.Invalidate()
		}
	case bar.Shortcut(0, ui.KeyEnter):
	case bar.Shortcut(0, ui.KeyHome):
		p.seekTo(g.startMs, now, c)
	case bar.Shortcut(0, ui.KeyEnd):
		p.seekTo(g.endMs, now, c)
	case bar.Shortcut(ui.Shift, ui.KeyLeft):
		p.seekTo(math.Max(g.startMs, p.tMs-seekStepCoarseMs), now, c)
	case bar.Shortcut(ui.Shift, ui.KeyRight):
		p.seekTo(math.Min(g.endMs, p.tMs+seekStepCoarseMs), now, c)
	case bar.Shortcut(0, ui.KeyLeft):
		p.seekTo(math.Max(g.startMs, p.tMs-seekStepMs), now, c)
	case bar.Shortcut(0, ui.KeyRight):
		p.seekTo(math.Min(g.endMs, p.tMs+seekStepMs), now, c)
	}
}

func (p *replaySession) timelineWheelTarget(ev ui.InputEvent, g roundBarGeometry) (float64, bool) {
	amount := float64(ev.DX) - float64(ev.DY)
	if amount == 0 {
		return 0, false
	}
	step := seekStepMs
	if ev.Mods&ui.Shift != 0 {
		step = seekStepFineMs
	}
	notches := math.Abs(amount) / 120
	if !ev.Precise && notches < 1 {
		notches = 1
	}
	delta := step * notches
	if amount < 0 {
		delta = -delta
	}
	return clampF(p.tMs+delta, g.startMs, g.endMs), true
}

// finishScrub ends a drag: a press that paused playback resumes it.
func (p *replaySession) finishScrub(clock *playbackClock, now time.Time) {
	resume := p.scrubWasPlaying && !p.scrubMarker
	p.scrubActive, p.scrubMarker, p.scrubWasPlaying = false, false, false
	if resume {
		clock.play(now)
	}
}

// roundAriaValueText is the slider's aria-valuetext: the round, its phase and
// the round-local elapsed time, as TimelineBar.tsx:605 writes it.
func (p *replaySession) roundAriaValueText(round *replay.Round) string {
	if round == nil {
		return ""
	}
	elapsed := clampF(p.tMs-float64(round.ResetMs), 0, math.Max(1, float64(round.EndMs-round.ResetMs)))
	return "ラウンド " + strconv.Itoa(round.RoundNumber+1) + " " +
		roundPhaseShortLabel(p.phase.Phase) + " " + formatDuration(int64(elapsed))
}

// --- Painting ---

// roundMarkerDescription summarises the round's painted event markers for the
// scrub bar's accessible Description (I-12): the kill count and the spike's
// plant/defuse/explode moments, in the same words the hover preview uses. The
// markers themselves are pixels on the track, so this is their only nonvisual
// form.
func roundMarkerDescription(markers []timelineMarker) string {
	kills := 0
	var parts []string
	for _, marker := range markers {
		switch marker.kind {
		case markerKill:
			kills++
		case markerPlant, markerDefuse, markerExplode:
			parts = append(parts, marker.label)
		}
	}
	if kills > 0 {
		parts = append([]string{"キル " + strconv.Itoa(kills) + " 件"}, parts...)
	}
	if len(parts) == 0 {
		return "このラウンドのイベントはありません"
	}
	return "このラウンド: " + strings.Join(parts, " · ")
}

// roundBarTrack is the scrub bar's track box within its own row: where the
// phase bands are painted, and what the pointer's marker lanes are measured
// from.
func roundBarTrack(r ui.Rect) ui.Rect {
	h := r.H
	trackH := h * 0.2
	if trackH < 8 {
		trackH = 8
	}
	if trackH > 12 {
		trackH = 12
	}
	trackY := r.Y + h*0.38
	if trackY+trackH > r.Y+h-6 {
		trackY = r.Y + h - 6 - trackH
	}
	return ui.Rect{X: r.X, Y: trackY, W: r.W, H: trackH}
}

// drawRoundScrubBar paints one round's scrub bar: the track, its unplayed and
// played phase bands, the buy-end and post-round ticks, the markers, the hover
// line and the playhead.
func drawRoundScrubBar(p *replaySession, pt *ui.Painter, r ui.Rect, round *replay.Round,
	g roundBarGeometry, markers []timelineMarker) {
	if round == nil || r.W <= 4 || r.H <= 4 {
		return
	}
	h := r.H
	track := roundBarTrack(r)
	trackY := track.Y
	trackH := track.H
	xOf := func(pct float64) float32 {
		return r.X + float32(clampF(pct, 0, 100)/100)*r.W
	}
	band := func(fromPct, toPct float64) ui.Rect {
		x0 := xOf(fromPct)
		x1 := xOf(toPct)
		return ui.Rect{X: x0, Y: trackY, W: float32(clampF(float64(x1-x0), 0, float64(r.W))), H: trackH}
	}

	// The empty track.
	pt.Fill(track, ui.Hex(colorBGHover), trackH/2)

	pct := g.clampPct(p.tMs)

	// The unplayed bands first, then the played ones over them, as React's
	// layered divs do. Everything stays inside the track's rounded ends.
	pt.Clip(track, trackH/2, func() {
		if g.hasBuy && g.buyPct > 0 {
			buy := band(0, g.buyPct)
			pt.Fill(buy, ui.Hex(colorBuyPhase).Alpha(0.10), 0)
			drawDiagonalHatch(pt, buy, ui.Hex(colorBuyPhase).Alpha(0.24), 4, 1.6)
		}
		if g.plantPct != nil && g.plantZoneEndPct != nil && *g.plantZoneEndPct > *g.plantPct {
			pt.Fill(band(*g.plantPct, *g.plantZoneEndPct),
				ui.Hex(colorPlantZone).Alpha(0.24), 0)
		}
		if g.postStartPct != nil && *g.postStartPct < 100 {
			pt.Fill(band(*g.postStartPct, 100), ui.Hex(colorPostZone).Alpha(0.14), 0)
		}

		// Played: the buy phase solid blue, the live phase the ice of elapsed
		// time, the planted phase the danger gradient and the post phase the
		// muted fill, up to the playhead. Amber is the playhead's own colour
		// and the pointer's, never a band's, so the bar cannot be mistaken for
		// a second progress read-out.
		if pct > 0 && g.buyPct > 0 {
			pt.Fill(band(0, math.Min(pct, g.buyPct)), ui.Hex(colorBuyPhase).Alpha(0.72), 0)
		}
		if pct > g.buyPct && g.liveEndPct > g.buyPct {
			pt.Fill(band(g.buyPct, math.Min(pct, g.liveEndPct)),
				ui.Hex(colorAccentStrong).Alpha(0.62), 0)
		}
		if g.plantPct != nil && g.plantZoneEndPct != nil &&
			pct > *g.plantPct && *g.plantZoneEndPct > *g.plantPct {
			pt.FillGradient(band(*g.plantPct, math.Min(pct, *g.plantZoneEndPct)), ui.LinearGradient{
				From: ui.Hex(colorDanger), To: ui.Hex(colorSpikePlanted), Angle: 90,
			}, 0)
		}
		if g.postStartPct != nil && pct > *g.postStartPct {
			pt.Fill(band(*g.postStartPct, pct), ui.Hex(colorPostZone).Alpha(0.55), 0)
		}
	})
	pt.Stroke(track, ui.Hex(colorBorderDecorative).Alpha(0.14), trackH/2, 1)

	// The crisp boundary ticks: the buy end (2 px white with a dark outline)
	// and the post-round start, as TimelineBar.tsx:782-814 paints them.
	if g.hasBuy {
		x := xOf(g.buyPct)
		pt.Line(x, trackY-4, x, trackY+trackH+4, 3.5, ui.Hex(colorMarkerDark).Alpha(0.9))
		pt.Line(x, trackY-4, x, trackY+trackH+4, 2, ui.Hex(colorText))
	}
	if g.postRoundPct != nil {
		x := xOf(*g.postRoundPct)
		pt.Line(x, trackY-2, x, trackY+trackH+2, 1.5, ui.Hex(colorText).Alpha(0.65))
	}

	// The markers: kills above the track, the spike below it.
	for _, marker := range markers {
		x := r.X + float32(clamp01(marker.frac))*r.W
		color := ui.Hex(marker.colorHex)
		switch marker.kind {
		case markerKill:
			cy := trackY - 10
			pt.Line(x, cy+4, x, trackY, 1.5, color.Alpha(0.75))
			drawKillCross(pt, x, cy, 4, color)
		case markerPlant:
			pt.Line(x, trackY+trackH+1, x, r.Y+h-16, 1.5, ui.Hex(colorSpikePlanted).Alpha(0.85))
			drawSpikeTimelineMarker(pt, x, r.Y+h-11, 11)
		case markerDefuse:
			pt.Line(x, trackY+trackH+1, x, r.Y+h-16, 1.5, color.Alpha(0.85))
			drawPliersMarker(pt, x, r.Y+h-11, 11, color)
		case markerExplode:
			pt.Line(x, trackY+trackH+1, x, r.Y+h-16, 1.5, ui.Hex(colorSpikeExploded).Alpha(0.85))
			drawScaledFill(pt, iconDetonateBurst, x-5.5, r.Y+h-16.5, 11, 24,
				ui.Hex(colorSpikeExploded))
		}
	}

	// The hover/scrub line: the pointer's own colour on the bar, amber like the
	// playhead, and never confused with the phase bands between them.
	if p.scrubHoverFrac >= 0 {
		x := r.X + float32(clamp01(p.scrubHoverFrac))*r.W
		pt.Line(x, r.Y+3, x, trackY+trackH+2, 1, ui.Hex(colorAccent).Alpha(0.55))
	}

	// The playhead thumb over the track, amber against every band.
	positionX := xOf(pct)
	thumbY := trackY + trackH/2
	radius := float32(5)
	if p.scrubActive {
		radius = 6
	}
	fillCircle(pt, positionX, thumbY, radius+1.5, ui.Hex(colorMarkerDark))
	fillCircle(pt, positionX, thumbY, radius, ui.Hex(colorAccent))

	// The current time, beside the playhead: the screen's one time read-out,
	// and the only number the user has to follow while the replay plays. The
	// hover preview pill carries the same clock (and more) while the pointer is
	// on the bar, so this one steps aside then rather than repeat it.
	if p.scrubTip == "" {
		drawPlayheadClock(pt, r, g, p.tMs, positionX, thumbY)
	}
}

// drawPlayheadClock paints the round-local time in a capsule beside the
// playhead: to the right of the thumb, or to its left near the bar's right end,
// so the label never leaves the bar.
func drawPlayheadClock(pt *ui.Painter, r ui.Rect, g roundBarGeometry,
	tMs float64, thumbX, thumbY float32) {
	if r.W < 80 {
		return
	}
	label := formatDuration(int64(math.Round(clampF(tMs-g.startMs, 0, g.durMs))))
	textWidth, _ := pt.MeasureText(0, ui.Span{Text: label, Size: 9, Weight: 700})
	if textWidth <= 0 {
		textWidth = float32(len([]rune(label))) * 5
	}
	const pillH = float32(15)
	pillW := textWidth + 8
	left := thumbX + 8
	if left+pillW > r.X+r.W-1 {
		left = thumbX - 8 - pillW
	}
	if left < r.X+1 {
		left = r.X + 1
	}
	pill := ui.Rect{X: left, Y: thumbY - pillH/2, W: pillW, H: pillH}
	pt.Fill(pill, ui.Hex(colorBGDeep).Alpha(0.92), 3)
	pt.Stroke(pill, ui.Hex(colorAccent).Alpha(0.7), 3, 1)
	pt.Text(pill.X+4, pill.Y+3, label, 9, ui.Hex(colorAccent))
}

// drawRoundOutcomeIcon paints a round tile's result glyph inside its badge,
// using shapes from the WebView's Icons.tsx.
func drawRoundOutcomeIcon(pt *ui.Painter, r ui.Rect, kind roundOutcomeKind) {
	if kind == roundOutcomeNone || r.W <= 4 {
		return
	}
	size := r.W * 0.66
	x := r.X + (r.W-size)/2
	y := r.Y + (r.H-size)/2
	color := ui.Hex(colorText)
	switch kind {
	case roundOutcomeDefuse:
		drawPliers(pt, x, y, size, color)
	case roundOutcomeDetonate:
		drawScaledFill(pt, iconDetonateBurst, x, y, size, 24, color)
	case roundOutcomeTimeExpired:
		drawScaledStroke(pt, iconTimeoutRing, x, y, size, 24, 2.4, color)
		drawScaledStroke(pt, iconTimeoutHands, x, y, size, 24, 2.4, color)
	case roundOutcomeElimination:
		drawScaledStroke(pt, iconEliminationRing, x, y, size, 24, 2.4, color)
		drawScaledStroke(pt, iconEliminationCross, x, y, size, 24, 2.6, color)
	}
}

// drawPliers paints the defuse icon: two open jaws and their handles around a
// dark pivot, at size px.
func drawPliers(pt *ui.Painter, x, y, size float32, color ui.Color) {
	drawScaledStroke(pt, iconPliersJawLeft, x, y, size, 24, 2.2, color)
	drawScaledStroke(pt, iconPliersJawRight, x, y, size, 24, 2.2, color)
	drawScaledStroke(pt, iconPliersHandleL, x, y, size, 24, 2.2, color)
	drawScaledStroke(pt, iconPliersHandleR, x, y, size, 24, 2.2, color)
	drawScaledFill(pt, (&ui.Path{}).Circle(12, 9.4, 1.5), x, y, size, 24,
		ui.Hex(colorMarkerDark))
}

// drawSideSwitchIcon paints the half-switch marker: two exchange arrows.
func drawSideSwitchIcon(pt *ui.Painter, x, y, size float32, color ui.Color) {
	for _, path := range []*ui.Path{
		iconSideSwitchTop, iconSideSwitchTopTip, iconSideSwitchTopTip2,
		iconSideSwitchBot, iconSideSwitchBotTip, iconSideSwitchBot2,
	} {
		drawScaledStroke(pt, path, x, y, size, 24, 2.2, color)
	}
}

// drawKillCross paints a kill marker's × with a dark outline under the team
// colour, as Icons.tsx's KillIconSvg does. Painter.Line draws only axis-aligned
// lines, so the diagonals go through StrokePolyline.
func drawKillCross(pt *ui.Painter, cx, cy, arm float32, color ui.Color) {
	dark := ui.Hex(colorMarkerDark)
	diagonals := [][2]float32{{cx - arm, cy - arm}, {cx + arm, cy + arm}}
	pt.StrokePolyline(diagonals, 4, dark)
	pt.StrokePolyline([][2]float32{{cx + arm, cy - arm}, {cx - arm, cy + arm}}, 4, dark)
	pt.StrokePolyline(diagonals, 2, color)
	pt.StrokePolyline([][2]float32{{cx + arm, cy - arm}, {cx - arm, cy + arm}}, 2, color)
}

// drawSpikeTimelineMarker paints the plant marker: the spike's hexagonal plates.
func drawSpikeTimelineMarker(pt *ui.Painter, cx, cy, size float32) {
	drawScaledFillRule(pt, iconSpikePlates, cx-size/2, cy-size/2, size, 24,
		ui.Hex(colorText), ui.EvenOdd)
}

// drawPliersMarker paints the defuse marker's pliers.
func drawPliersMarker(pt *ui.Painter, cx, cy, size float32, color ui.Color) {
	drawPliers(pt, cx-size/2, cy-size/2, size, color)
}

// drawDiagonalHatch fills r with 45° stripes, which marks the buy phase as
// unplayed, as the WebView's repeating-linear-gradient does. Painter.Line draws
// only axis-aligned lines, so each stripe is a two point polyline.
func drawDiagonalHatch(pt *ui.Painter, r ui.Rect, color ui.Color, gap, width float32) {
	if r.W <= 0 || r.H <= 0 || gap <= 0 {
		return
	}
	for x := r.X - r.H; x < r.X+r.W; x += gap {
		pt.StrokePolyline([][2]float32{{x, r.Y + r.H}, {x + r.H, r.Y}}, width, color)
	}
}

// drawScaledFill fills an icon path (its view box viewBox units square) into a
// size px square at (x, y).
func drawScaledFill(pt *ui.Painter, path *ui.Path, x, y, size, viewBox float32, color ui.Color) {
	if size <= 0 || viewBox <= 0 {
		return
	}
	s := size / viewBox
	pt.Transform(ui.Scaling(s, s).Then(ui.Translation(x, y)), 0, 0, func() {
		pt.FillPath(path, color)
	})
}

// drawScaledFillRule is drawScaledFill with an explicit fill rule, for the
// spike's ring.
func drawScaledFillRule(pt *ui.Painter, path *ui.Path, x, y, size, viewBox float32,
	color ui.Color, rule ui.FillRule) {
	if size <= 0 || viewBox <= 0 {
		return
	}
	s := size / viewBox
	pt.Transform(ui.Scaling(s, s).Then(ui.Translation(x, y)), 0, 0, func() {
		pt.FillPath(path.FillRule(rule), color)
	})
}

// drawScaledStroke strokes an icon path into a size px square at (x, y); width
// is in the icon's own units, so it scales with the glyph.
func drawScaledStroke(pt *ui.Painter, path *ui.Path, x, y, size, viewBox, width float32,
	color ui.Color) {
	if size <= 0 || viewBox <= 0 {
		return
	}
	s := size / viewBox
	pt.Transform(ui.Scaling(s, s).Then(ui.Translation(x, y)), 0, 0, func() {
		pt.StrokePath(path, width, color)
	})
}
