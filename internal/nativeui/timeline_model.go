package nativeui

// This file is the timeline's data model: the current round's phase geometry,
// the round outcome tiles, the kill and spike markers, and the hover preview
// text. It is a direct port of the geometry and labels of the React
// TimelineBar (src/components/TimelineBar.tsx:151-172, 437-560, 782-1036), kept
// free of widgets so the numbers can be tested without a window.
//
// One deliberate difference from the React code: the round a kill belongs to is
// matched by the bundle's round index alone. React filters by
// `k.round === curRoundIdx || k.round === curRound.index`, which mixes the
// round's place in the array with its own `index` field and can drop or
// duplicate markers when the two disagree (docs/native-parity-audit.md §7).

import (
	"math"
	"strconv"

	"github.com/sitne/vlreplay/internal/replay"
)

// roundBarGeometry is the current round's scrub bar in percentages of the
// round, computed exactly as TimelineBar.tsx:151-172 does:
//
//	rStart = resetMs, rEnd = endMs, rDur = max(1, rEnd-rStart)
//	clampPct(ms) = clamp(0, 100, (ms-rStart)/rDur*100)
//
// A nil *Pct means the round has no such moment, as React's null does.
type roundBarGeometry struct {
	startMs float64
	endMs   float64
	durMs   float64

	// buyEndMs is the buy end clamped into the round; buyPct its position.
	buyEndMs float64
	buyPct   float64
	hasBuy   bool

	plantPct     *float64
	defusePct    *float64
	explodePct   *float64
	postRoundPct *float64

	// liveEndPct is where the live band ends: buyPct, at least, and the plant
	// (or post-round start, or the end of the bar) beyond it.
	liveEndPct float64
	// plantZoneEndPct is the end of the planted zone: the last of the plant,
	// and the earliest of the defuse, explode and post-round moments.
	plantZoneEndPct *float64
	// postStartPct is where the post-round zone starts, when the round has one.
	postStartPct *float64
}

// newRoundBarGeometry computes a round's scrub bar geometry. A nil round, or
// one with no length, still yields a usable geometry (every percentage 0) so
// the bar draws rather than divides by zero.
func newRoundBarGeometry(round *replay.Round) roundBarGeometry {
	if round == nil {
		return roundBarGeometry{durMs: 1}
	}
	start := float64(round.ResetMs)
	end := float64(round.EndMs)
	g := roundBarGeometry{startMs: start, endMs: end, durMs: math.Max(1, end-start)}
	g.buyEndMs = clampF(float64(round.BuyEndMs), start, math.Max(start, end))
	g.buyPct = g.clampPct(g.buyEndMs)
	g.hasBuy = float64(round.BuyEndMs) > start+1000 && float64(round.BuyEndMs) < end-1000
	g.plantPct = optionalPct(round.PlantMs, g)
	g.defusePct = optionalPct(round.DefuseMs, g)
	g.explodePct = optionalPct(round.ExplodeMs, g)
	if round.PostRoundMs != nil && float64(*round.PostRoundMs) > g.buyEndMs+500 &&
		float64(*round.PostRoundMs) < end-500 {
		pct := g.clampPct(float64(*round.PostRoundMs))
		g.postRoundPct = &pct
	}
	// liveEndPct = max(buyPct, plantPct ?? postRoundPct ?? 100)
	liveEnd := float64(100)
	switch {
	case g.plantPct != nil:
		liveEnd = *g.plantPct
	case g.postRoundPct != nil:
		liveEnd = *g.postRoundPct
	}
	g.liveEndPct = math.Max(g.buyPct, liveEnd)
	if g.plantPct != nil {
		// plantZoneEndPct = max(plantPct, min(postRoundPct ?? 100,
		// defusePct ?? 100, explodePct ?? 100))
		zoneEnd := math.Min(100, valueOr(g.defusePct, 100))
		zoneEnd = math.Min(zoneEnd, valueOr(g.explodePct, 100))
		zoneEnd = math.Min(zoneEnd, valueOr(g.postRoundPct, 100))
		pct := math.Max(*g.plantPct, zoneEnd)
		g.plantZoneEndPct = &pct
	}
	switch {
	case g.postRoundPct != nil:
		g.postStartPct = g.postRoundPct
	case g.plantZoneEndPct != nil && *g.plantZoneEndPct < 99.5:
		g.postStartPct = g.plantZoneEndPct
	}
	return g
}

// optionalPct maps an optional round moment to its percentage, or nil.
func optionalPct(ms *int64, g roundBarGeometry) *float64 {
	if ms == nil {
		return nil
	}
	pct := g.clampPct(float64(*ms))
	return &pct
}

// valueOr returns *p, or fallback when p is nil.
func valueOr(p *float64, fallback float64) float64 {
	if p == nil {
		return fallback
	}
	return *p
}

// clampPct maps a replay time to the round bar's 0-100 position, clamping
// outside the round as React's clampPct does.
func (g roundBarGeometry) clampPct(ms float64) float64 {
	if g.durMs <= 0 {
		return 0
	}
	return clampF((ms-g.startMs)/g.durMs*100, 0, 100)
}

// fracOf is clampPct over 100, the 0-1 position the hit tests use.
func (g roundBarGeometry) fracOf(ms float64) float64 { return g.clampPct(ms) / 100 }

// msAtFrac maps a 0-1 position back to a replay time inside the round.
func (g roundBarGeometry) msAtFrac(frac float64) float64 {
	return g.startMs + clamp01(frac)*g.durMs
}

// --- Round outcome tiles (TimelineBar.tsx:437-560) ---

// roundOutcomeKind is the result icon a round's tile shows.
type roundOutcomeKind int

const (
	roundOutcomeNone roundOutcomeKind = iota
	roundOutcomeDefuse
	roundOutcomeDetonate
	roundOutcomeTimeExpired
	roundOutcomeElimination
)

// roundOutcome is a round's side and result as the tile row shows them.
type roundOutcome struct {
	// winningSide is the round's winningSide field, "" when it has none.
	winningSide string
	// winLabel is 守備勝利, 攻め勝利 or 未決.
	winLabel string
	kind     roundOutcomeKind
	// reasonLabel is スパイク解除, スパイク爆破, 時間切れ防衛, 殲滅決着 or 未決.
	reasonLabel string
}

// roundOutcomeOf reads a round's outcome, in the precedence TimelineBar.tsx's
// tile uses: a defuse timing or "defuse" result wins, then a detonate/explode,
// then "time_expired", then any round with a winning side is an elimination.
func roundOutcomeOf(round *replay.Round) roundOutcome {
	if round == nil {
		return roundOutcome{winLabel: "未決", kind: roundOutcomeNone, reasonLabel: "未決"}
	}
	o := roundOutcome{}
	if round.WinningSide != nil {
		o.winningSide = *round.WinningSide
	}
	switch o.winningSide {
	case teamDefender:
		o.winLabel = "守備勝利"
	case teamAttacker:
		o.winLabel = "攻め勝利"
	default:
		o.winLabel = "未決"
	}
	result := ""
	if round.Result != nil {
		result = *round.Result
	}
	switch {
	case result == "defuse" || round.DefuseMs != nil:
		o.kind = roundOutcomeDefuse
	case result == "detonate" || round.ExplodeMs != nil:
		o.kind = roundOutcomeDetonate
	case result == "time_expired":
		o.kind = roundOutcomeTimeExpired
	case o.winningSide != "":
		o.kind = roundOutcomeElimination
	}
	switch o.kind {
	case roundOutcomeDefuse:
		o.reasonLabel = "スパイク解除"
	case roundOutcomeDetonate:
		o.reasonLabel = "スパイク爆破"
	case roundOutcomeTimeExpired:
		o.reasonLabel = "時間切れ防衛"
	case roundOutcomeElimination:
		o.reasonLabel = "殲滅決着"
	default:
		o.reasonLabel = "未決"
	}
	return o
}

// winColorHex is the tile's win-side colour, as TimelineBar.tsx:439-444 paints
// it: the darker teal for a defender win, the darker red for an attacker win,
// and a slate tint for a round with no winner.
func (o roundOutcome) winColorHex() string {
	switch o.winningSide {
	case teamDefender:
		return colorWinDefender
	case teamAttacker:
		return colorWinAttacker
	default:
		return colorWinUnknown
	}
}

// winAlpha is how solid the win-side fill is: the WebView gives a decided round
// a solid colour and a winnerless one a 45 % slate tint.
func (o roundOutcome) winAlpha() float32 {
	if o.winningSide == "" {
		return 0.45
	}
	return 1
}

// roundSwitch describes the OT or half-switch marker a tile row shows before a
// round, as TimelineBar.tsx:467-473 decides it: the first round of overtime is
// roundNumber 24 (0-based), and a side switch is a round whose
// attackerStartTeam differs from the previous one's.
type roundSwitch struct {
	otStart    bool
	halfSwitch bool
	// text is the tile title's suffix: " (OT)", " (攻守交代)" or "".
	text string
}

// roundSwitchOf reads the OT/half-switch state of round index of bundle.
func roundSwitchOf(bundle *replay.Bundle, index int) roundSwitch {
	if bundle == nil || index <= 0 || index >= len(bundle.Rounds) {
		return roundSwitch{}
	}
	round := &bundle.Rounds[index]
	prev := &bundle.Rounds[index-1]
	sw := roundSwitch{}
	if round.RoundNumber == 24 {
		sw.otStart = true
		sw.text = " (OT)"
	} else if round.RoundNumber < 24 {
		changed := prev.AttackerStartTeam != "" && round.AttackerStartTeam != "" &&
			prev.AttackerStartTeam != round.AttackerStartTeam
		if !changed && (prev.AttackerStartTeam == "" || round.AttackerStartTeam == "") {
			// A bundle that does not carry attackerStartTeam still says when the
			// sides switched.
			changed = round.SideSwitch
		}
		if changed {
			sw.halfSwitch = true
			sw.text = " (攻守交代)"
		}
	}
	if round.RoundNumber >= 24 && !sw.otStart && sw.text == "" {
		sw.text = " (OT)"
	}
	return sw
}

// roundTileTitle is a round tile's hover title, as TimelineBar.tsx:509 writes
// it: "ラウンド 3 (攻守交代) · 守備勝利 (スパイク解除)".
func roundTileTitle(bundle *replay.Bundle, index int) string {
	if bundle == nil || index < 0 || index >= len(bundle.Rounds) {
		return ""
	}
	round := &bundle.Rounds[index]
	return "ラウンド " + strconv.Itoa(round.RoundNumber+1) +
		roundSwitchOf(bundle, index).text + " · " +
		roundOutcomeOf(round).winLabel + " (" + roundOutcomeOf(round).reasonLabel + ")"
}

// roundTileAriaLabel is a round tile's accessible name, as
// TimelineBar.tsx:507 sets it: "ラウンド 3 へ移動".
func roundTileAriaLabel(roundNumber int) string {
	return "ラウンド " + strconv.Itoa(roundNumber) + " へ移動"
}

// --- Team colours for markers ---

// roundPlayerTeamHex is a player's side colour in a round: the killer's team
// for a kill marker, the accent for the spike's own kills (no killer), as
// TimelineBar.tsx:823-828 picks it.
func roundPlayerTeamHex(bundle *replay.Bundle, round *replay.Round, slot *int) string {
	if bundle == nil || slot == nil || round == nil {
		return colorAccentStrong
	}
	for i := range bundle.Players {
		player := &bundle.Players[i]
		if player.Slot != *slot {
			continue
		}
		if replay.PlayerOnAttack(player, round) {
			return colorAttacker
		}
		return colorDefender
	}
	return colorAccentStrong
}

// --- Kill markers (TimelineBar.tsx:816-864) ---

// roundKillMarker is one kill of the current round, positioned on the bar.
type roundKillMarker struct {
	tMs int64
	// frac is the marker's 0-1 position inside the round.
	frac float64
	// killerSlot is nil for a kill the spike got.
	killerSlot  *int
	victimSlot  int
	killerLabel string
	victimLabel string
	// colorHex is the killer's team colour, or the accent for a spike kill.
	colorHex string
}

// roundKillMarkers collects the current round's kills. The match is by the
// bundle's round index alone (see the file comment about the React filter).
func roundKillMarkers(bundle *replay.Bundle, roundIndex int, g roundBarGeometry, labels [10]string) []roundKillMarker {
	if bundle == nil || roundIndex < 0 || roundIndex >= len(bundle.Rounds) {
		return nil
	}
	round := &bundle.Rounds[roundIndex]
	var out []roundKillMarker
	for i := range bundle.Kills {
		k := &bundle.Kills[i]
		if k.Round != roundIndex {
			continue
		}
		km := roundKillMarker{
			tMs:         k.T,
			frac:        g.fracOf(float64(k.T)),
			killerSlot:  k.KillerSlot,
			victimSlot:  k.VictimSlot,
			killerLabel: playerLabelAt(labels, k.KillerSlot),
			victimLabel: playerLabelAt(labels, &k.VictimSlot),
			colorHex:    roundPlayerTeamHex(bundle, round, k.KillerSlot),
		}
		out = append(out, km)
	}
	return out
}

// playerLabelAt is a slot's display label: "スパイク" for the spike's own kills,
// the custom or agent name for a known player, and "#<slot+1>" for an unknown
// one, as TimelineBar.tsx's playerLabel does.
func playerLabelAt(labels [10]string, slot *int) string {
	if slot == nil {
		return "スパイク"
	}
	if *slot < 0 || *slot >= len(labels) {
		return "#" + strconv.Itoa(*slot+1)
	}
	if label := labels[*slot]; label != "" {
		return label
	}
	return "#" + strconv.Itoa(*slot+1)
}

// roundPlayerLabels resolves the ten slots' display names the way the map's
// icons and the kill feed do: the replay's custom names over the agent name,
// then the developer name, then "P<slot+1>".
func roundPlayerLabels(bundle *replay.Bundle, names map[string]string) [10]string {
	var labels [10]string
	if bundle == nil {
		return labels
	}
	for i := range bundle.Players {
		player := &bundle.Players[i]
		if player.Slot < 0 || player.Slot >= len(labels) {
			continue
		}
		label := names[player.Subject]
		if label == "" {
			label = player.AgentName
		}
		if label == "" {
			label = player.DeveloperName
		}
		if label == "" {
			label = "P" + strconv.Itoa(player.Slot+1)
		}
		labels[player.Slot] = label
	}
	return labels
}

// killMarkerTitle is a kill marker's title/hover note:
// "キル: killer → victim (1:23)", the round-local clock in m:ss.
func killMarkerTitle(k roundKillMarker, g roundBarGeometry) string {
	return "キル: " + k.killerLabel + " → " + k.victimLabel +
		" (" + formatDuration(int64(math.Round(float64(k.tMs)-g.startMs))) + ")"
}

// --- Bar markers: kills, plant, defuse, explode ---

// timelineMarkerKind is what a clickable marker on the scrub bar is.
type timelineMarkerKind int

const (
	markerKill timelineMarkerKind = iota
	markerPlant
	markerDefuse
	markerExplode
)

// timelineMarkerLane is which of the bar's lanes a marker sits in: kills above
// the track, the spike below it. A press on the track itself is a scrub, not a
// marker, as React's markers leave the track free too (markerLaneNone).
type timelineMarkerLane int

const (
	markerLaneTop timelineMarkerLane = iota
	markerLaneBottom
	markerLaneNone
)

// timelineMarker is one clickable marker on the scrub bar, positioned in the
// round's 0-1 space.
type timelineMarker struct {
	kind     timelineMarkerKind
	lane     timelineMarkerLane
	tMs      float64
	frac     float64
	colorHex string
	// label is the marker's title: what hovering it reads, and what the bar's
	// hover preview shows near it.
	label string
	// hitRadiusPx is how near the marker's own time position a press counts as
	// pressing it.
	hitRadiusPx float32
}

// markerHitRadiusPx is a marker's pointer target radius: React widens its 9 px
// glyphs to a 24×24 target.
const markerHitRadiusPx = 10

// roundBarMarkers builds the current round's clickable markers in paint order:
// the spike's plant/defuse/explode, then the kills. The buy phase's own edge is
// a boundary tick, not a marker: its two pills were the duplicate labels the
// bar now carries at its ends instead.
func roundBarMarkers(bundle *replay.Bundle, roundIndex int, g roundBarGeometry, labels [10]string) []timelineMarker {
	if bundle == nil || roundIndex < 0 || roundIndex >= len(bundle.Rounds) {
		return nil
	}
	round := &bundle.Rounds[roundIndex]
	var out []timelineMarker
	add := func(m timelineMarker) {
		m.hitRadiusPx = markerHitRadiusPx
		out = append(out, m)
	}
	if round.PlantMs != nil {
		ms := float64(*round.PlantMs)
		add(timelineMarker{
			kind: markerPlant, lane: markerLaneBottom, tMs: ms,
			frac: g.fracOf(ms), colorHex: colorSpikePlanted,
			label: "スパイク設置 (" + formatDuration(int64(ms-g.startMs)) + ")",
		})
	}
	if round.DefuseMs != nil {
		ms := float64(*round.DefuseMs)
		add(timelineMarker{
			kind: markerDefuse, lane: markerLaneBottom, tMs: ms,
			frac: g.fracOf(ms), colorHex: colorSpikeDefused,
			label: "スパイク解除 (" + formatDuration(int64(ms-g.startMs)) + ")",
		})
	}
	if round.ExplodeMs != nil {
		ms := float64(*round.ExplodeMs)
		add(timelineMarker{
			kind: markerExplode, lane: markerLaneBottom, tMs: ms,
			frac: g.fracOf(ms), colorHex: colorSpikeExploded,
			label: "スパイク爆破 (" + formatDuration(int64(ms-g.startMs)) + ")",
		})
	}
	for _, k := range roundKillMarkers(bundle, roundIndex, g, labels) {
		add(timelineMarker{
			kind: markerKill, lane: markerLaneTop, tMs: float64(k.tMs),
			frac: k.frac, colorHex: k.colorHex, label: killMarkerTitle(k, g),
		})
	}
	return out
}

// hitTimelineMarker returns the marker nearest the pointer x (in the bar's
// local pixels, width wide) in lane, within its own pointer radius.
func hitTimelineMarker(markers []timelineMarker, x, width float64, lane timelineMarkerLane) (timelineMarker, bool) {
	if lane == markerLaneNone || width <= 0 {
		return timelineMarker{}, false
	}
	best := -1
	bestDist := math.Inf(1)
	for i := range markers {
		if markers[i].lane != lane {
			continue
		}
		markerX := markers[i].frac * width
		d := math.Abs(x - markerX)
		radius := float64(markers[i].hitRadiusPx)
		if d <= radius && d < bestDist {
			bestDist, best = d, i
		}
	}
	if best < 0 {
		return timelineMarker{}, false
	}
	return markers[best], true
}

// --- Hover preview (TimelineBar.tsx:315-370, 622-671) ---

// timelineEventNote is one hoverable event of the current round.
type timelineEventNote struct {
	frac float64
	// label is the note the hover preview adds, as React's hover note reads:
	// "ラウンド開始 (1:40)", "ラウンド決着" or a kill's "killer → victim".
	label string
}

// roundHoverEvents lists the current round's hoverable events in the precedence
// Order TimelineBar.tsx:322-368 checks them: the buy end, the post-round start,
// the kills, then the plant, defuse and explode.
func roundHoverEvents(bundle *replay.Bundle, roundIndex int, g roundBarGeometry, labels [10]string) []timelineEventNote {
	if bundle == nil || roundIndex < 0 || roundIndex >= len(bundle.Rounds) {
		return nil
	}
	round := &bundle.Rounds[roundIndex]
	var out []timelineEventNote
	if g.hasBuy {
		out = append(out, timelineEventNote{frac: g.buyPct / 100, label: "ラウンド開始 (1:40)"})
	}
	if g.postRoundPct != nil {
		out = append(out, timelineEventNote{frac: *g.postRoundPct / 100, label: "ラウンド決着"})
	}
	for _, k := range roundKillMarkers(bundle, roundIndex, g, labels) {
		out = append(out, timelineEventNote{frac: k.frac, label: killMarkerTitle(k, g)})
	}
	if round.PlantMs != nil {
		ms := float64(*round.PlantMs)
		out = append(out, timelineEventNote{
			frac:  g.fracOf(ms),
			label: "スパイク設置 (" + formatDuration(int64(ms-g.startMs)) + ")",
		})
	}
	if round.DefuseMs != nil {
		ms := float64(*round.DefuseMs)
		out = append(out, timelineEventNote{
			frac:  g.fracOf(ms),
			label: "スパイク解除 (" + formatDuration(int64(ms-g.startMs)) + ")",
		})
	}
	if round.ExplodeMs != nil {
		ms := float64(*round.ExplodeMs)
		out = append(out, timelineEventNote{
			frac:  g.fracOf(ms),
			label: "スパイク爆破 (" + formatDuration(int64(ms-g.startMs)) + ")",
		})
	}
	return out
}

// nearestTimelineEvent returns the event nearest frac within tolFrac. Ties go
// to the earlier event, as React's strictly-smaller distance keeps them.
func nearestTimelineEvent(events []timelineEventNote, frac, tolFrac float64) (timelineEventNote, bool) {
	best := -1
	bestDist := tolFrac
	for i := range events {
		if d := math.Abs(events[i].frac - frac); d < bestDist {
			bestDist, best = d, i
		}
	}
	if best < 0 {
		return timelineEventNote{}, false
	}
	return events[best], true
}

// roundPhaseShortLabel is a phase's short Japanese label, as the WebView's
// PHASE_SHORT has it (src/lib/terminology.ts); the engine's Phase.Label keeps
// the older HUD wording ("ライブ"), so the timeline names it here.
func roundPhaseShortLabel(phase replay.Phase) string {
	switch phase {
	case replay.PhaseBuy:
		return "購入"
	case replay.PhasePlanted:
		return "設置"
	case replay.PhasePost:
		return "ポスト"
	default:
		return "ラウンド中"
	}
}

// describeRoundTimelineTime names the phase and clock the hover preview shows
// at ms, following TimelineBar.tsx's describeTimeInRound (:70-101): unlike the
// engine's Round.PhaseAt, a planted spike stops being "planted" at the round's
// post-round moment, so a round that ended while the spike ticked reads as the
// post-round phase here. The clocks are the engine's real ones: the buy
// countdown, the 45 second spike timer and the 1:40 round clock.
func describeRoundTimelineTime(round *replay.Round, ms float64) (label, clock string) {
	if round == nil {
		return "", ""
	}
	if ms < float64(round.BuyEndMs) {
		buyRem := math.Max(0, float64(round.BuyEndMs)-ms)
		if round.ResetMs < round.BuyEndMs {
			buyRem = math.Min(float64(round.BuyEndMs-round.ResetMs), buyRem)
		}
		return "購入", replay.FormatClock(buyRem / 1000)
	}
	plantEnd := float64(round.EndMs)
	if round.PostRoundMs != nil {
		plantEnd = math.Min(plantEnd, float64(*round.PostRoundMs))
	}
	if round.DefuseMs != nil {
		plantEnd = math.Min(plantEnd, float64(*round.DefuseMs))
	}
	if round.ExplodeMs != nil {
		plantEnd = math.Min(plantEnd, float64(*round.ExplodeMs))
	}
	if round.PlantMs != nil && ms >= float64(*round.PlantMs) && ms < plantEnd {
		// The spike countdown is the bundle's derived rule, not the 45 s of a
		// patch this build happened to ship with (rules.go), so a HUD that
		// derives it and a hover that hard-codes it cannot disagree.
		rem := math.Max(0, float64(round.SpikeTimerMs())/1000-(ms-float64(*round.PlantMs))/1000)
		return "設置", replay.FormatClock(rem)
	}
	if (round.PostRoundMs != nil && ms >= float64(*round.PostRoundMs)) ||
		ms >= float64(round.EndMs) {
		return "ポスト", "0:00"
	}
	sec := math.Max(0, float64(round.RoundTimerMs())/1000-(ms-float64(round.BuyEndMs))/1000)
	return "ラウンド中", replay.FormatClock(sec)
}

// roundPhaseColorHex is a phase's chip and preview colour, from the WebView's
// phase palette: the accent for buy, the defender text tone for live, the
// danger tone for a planted spike and the muted tone after the round.
func roundPhaseColorHex(phase replay.Phase) string {
	switch phase {
	case replay.PhaseBuy:
		return colorAccent
	case replay.PhasePlanted:
		return colorDanger
	case replay.PhasePost:
		return colorTextMuted
	default:
		return colorDefenderBorder
	}
}

// roundHoverTooltip is the scrub bar's hover/scrub preview text:
// "ラウンド中 1:20 · 経過 0:35 · キル: A → B (0:35)", as the WebView's preview
// pill reads (TimelineBar.tsx:637-668).
func roundHoverTooltip(round *replay.Round, g roundBarGeometry, events []timelineEventNote, ms float64) string {
	if round == nil {
		return ""
	}
	label, clock := describeRoundTimelineTime(round, ms)
	text := label + " " + clock +
		" · 経過 " + formatDuration(int64(math.Round(clampF(ms-g.startMs, 0, g.durMs))))
	if len(events) == 0 {
		return text
	}
	if note, ok := nearestTimelineEvent(events, g.fracOf(ms), timelineScrubTolerance); ok {
		text += " · " + note.label
	}
	return text
}
