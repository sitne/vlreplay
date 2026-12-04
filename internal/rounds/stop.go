package rounds

// End-of-game detection.
//
// A clip range taken from VLR's next-map hint ends at the next map's start, so
// it carries the analyst desk that follows the map. The desk has no score
// result, but the HUD can still produce timer and buy-phase edges, and those
// edges become rounds that never happened. The checks here find the point where
// the match really ended so a caller can trim the observations, the analyzed
// frames and the bundle to it.
//
// Three signals are used, from the most to the least direct:
//
//   - The score that decides the map. A confirmed score increase that puts a
//     side at RegulationWinScore ends the match at that round. Once both sides
//     reached OvertimeEntryScore the target is OvertimeWinScore instead, so a
//     long overtime map is not cut at the regulation score.
//   - The HUD going away. The post-match screen drops the timer and the score;
//     a run of HUDOutageFrames observations without either ends the match at the
//     last frame that was readable.
//   - The score stopping. After the last confirmed increase, rounds that keep
//     arriving with the same score are the desk, not a match. The Guard counts
//     the buy-phase rising edges that follow the increase and stops at the first
//     one once StalledRounds of them arrived, so the rest of the desk is never
//     read; the same check runs again on the estimated rounds, which also sees
//     boundaries the buy phase did not produce.
//
// None of these is calibrated: they are broadcast heuristics. Each decision
// reports its reason so a caller can tell the user where the range was cut
// instead of shortening the analysis silently.

import "fmt"

// Stop reasons. They are the values Result.StopReason carries.
const (
	// StopReasonScore means a decided score ended the analysis.
	StopReasonScore = "score"
	// StopReasonHUDMissing means a run of unreadable HUD frames ended it.
	StopReasonHUDMissing = "hud-missing"
	// StopReasonStalled means the score stopped moving while rounds kept
	// arriving.
	StopReasonStalled = "stalled"
)

// End-of-game thresholds.
const (
	// RegulationWinScore is the score a side needs to win in regulation.
	RegulationWinScore = 13
	// OvertimeEntryScore is the score both sides must reach before overtime
	// starts.
	OvertimeEntryScore = 12
	// OvertimeWinScore is the score a side needs to win in overtime.
	OvertimeWinScore = 25
	// DefaultHUDOutageFrames is the consecutive unreadable-observation run that
	// ends the analysis. At the pipeline's default 2 FPS that is 15 seconds.
	DefaultHUDOutageFrames = 30
	// DefaultStalledRounds is how many rounds may arrive without a score change
	// after the last change before the trailing rounds are treated as the desk.
	DefaultStalledRounds = 3
)

// StopOptions configures the end-of-game checks. Its zero value selects every
// default.
type StopOptions struct {
	// VoteWindow is the window the score is confirmed with. Zero selects
	// DefaultVoteWindow; the bounds of Options.VoteWindow apply.
	VoteWindow int
	// HUDOutageFrames is the consecutive unreadable run that ends the analysis.
	// Zero selects DefaultHUDOutageFrames; a negative value disables the check.
	HUDOutageFrames int
	// StalledRounds is the trailing round count that ends the analysis when it
	// carries no score change. Zero selects DefaultStalledRounds; a negative
	// value disables the check.
	StalledRounds int
}

// Stop is one end-of-game decision on the observation timeline.
type Stop struct {
	// TMs is the last timestamp that belongs to the match.
	TMs int64
	// Reason is one of the StopReason values.
	Reason string
}

// Guard watches a HUD stream for the end of the match while the frames are
// still being read. It is not safe for concurrent use; feed it the same
// observations, in order, that a Segmenter receives.
type Guard struct {
	hudOutageFrames int
	stalledRounds   int
	scoreVoter      *voter[scorePair]
	buyVoter        *voter[bool]
	accepted        scorePair
	haveAccepted    bool
	haveChange      bool
	haveReadable    bool
	lastReadableMs  int64
	outage          int
	firstMs         int64
	haveFirst       bool
	startsSince     int
	firstStartMs    int64
	stop            Stop
	stopped         bool
}

// NewGuard returns a Guard with the requested thresholds.
func NewGuard(options StopOptions) (*Guard, error) {
	window := options.VoteWindow
	if window == 0 {
		window = DefaultVoteWindow
	}
	if window < MinVoteWindow || window > MaxVoteWindow {
		return nil, fmt.Errorf("%w: got %d", ErrVoteWindow, window)
	}
	return &Guard{
		hudOutageFrames: normalizeHUDOutage(options.HUDOutageFrames),
		stalledRounds:   normalizeStalledRounds(options.StalledRounds),
		scoreVoter:      newVoter[scorePair](window),
		buyVoter:        newVoter[bool](window),
	}, nil
}

// Observe feeds one observation. The Guard stops changing after its first
// decision, so the earliest end wins.
func (g *Guard) Observe(observation Observation) {
	if g == nil || g.stopped {
		return
	}
	if !g.haveFirst {
		g.firstMs = observation.TMs
		g.haveFirst = true
	}
	g.observeHUD(observation)
	if g.stopped {
		return
	}
	g.observeScore(observation)
	if g.stopped {
		return
	}
	g.observeBuy(observation)
}

// Stopped returns the recorded decision, or false while the match may still be
// running.
func (g *Guard) Stopped() (Stop, bool) {
	if g == nil {
		return Stop{}, false
	}
	return g.stop, g.stopped
}

// observeHUD ends the match at the last readable frame once the HUD has been
// unreadable for the configured run. A range that never showed a readable HUD
// is not ended this way: there is no last match frame to keep.
func (g *Guard) observeHUD(observation Observation) {
	if observation.RoundTimer != nil || observation.ScoreAtk != nil || observation.ScoreDef != nil {
		g.outage = 0
		g.lastReadableMs = observation.TMs
		g.haveReadable = true
		return
	}
	g.outage++
	if g.hudOutageFrames <= 0 || !g.haveReadable || g.outage < g.hudOutageFrames {
		return
	}
	g.stop = Stop{TMs: g.lastReadableMs, Reason: StopReasonHUDMissing}
	g.stopped = true
}

// observeScore ends the match on the confirmed score increase that decides the
// map. It votes the pair the same way segment does, so one misread cannot
// decide the map.
func (g *Guard) observeScore(observation Observation) {
	if observation.ScoreAtk == nil || observation.ScoreDef == nil {
		return
	}
	update := g.scoreVoter.add(observation.TMs, scorePair{
		atk: *observation.ScoreAtk,
		def: *observation.ScoreDef,
	})
	if !update.Confirmed {
		return
	}
	switch {
	case update.Initial:
		g.accepted = update.Value
		g.haveAccepted = true
	case update.Changed:
		if !g.haveAccepted {
			g.accepted = update.Value
			g.haveAccepted = true
			return
		}
		event, ok := scoreEventFrom(update, g.accepted)
		if !ok {
			return
		}
		g.haveChange = true
		g.startsSince = 0
		if scoreDecidesMap(event, g.accepted) {
			g.stop = Stop{TMs: update.AtMs, Reason: StopReasonScore}
			g.stopped = true
			return
		}
		g.accepted = update.Value
	}
}

// observeBuy counts the buy-phase rising edges since the last confirmed score
// increase and ends the analysis at the first one once the configured run
// arrived. The edge is what makes the round after a scored one: a run of them
// without a score increase is the desk, and the first edge is the end of the last
// round that belongs to the match.
func (g *Guard) observeBuy(observation Observation) {
	update := g.buyVoter.add(observation.TMs, observation.BuyPhase)
	if !update.Confirmed || !update.Value || g.stalledRounds <= 0 || !g.haveChange {
		return
	}
	if !update.Changed && !(update.Initial && update.AtMs > g.firstMs) {
		return
	}
	g.startsSince++
	if g.startsSince == 1 {
		g.firstStartMs = update.AtMs
	}
	if g.startsSince < g.stalledRounds {
		return
	}
	g.stop = Stop{TMs: g.firstStartMs, Reason: StopReasonStalled}
	g.stopped = true
}

// scoreDecidesMap reports whether event gives either side the score its current
// phase needs. previous is the accepted score before the increase, which is what
// decides whether the map is already in overtime.
func scoreDecidesMap(event scoreEvent, previous scorePair) bool {
	target := RegulationWinScore
	if previous.atk >= OvertimeEntryScore && previous.def >= OvertimeEntryScore {
		target = OvertimeWinScore
	}
	return event.atk >= target || event.def >= target
}

// EndOfGame returns the first end-of-game point the run must honor. early is the
// Guard's decision, which already ended the frame stream. When it exists it is
// compared with the post-hoc score stall: the desk can keep the HUD readable, so
// the stall can point at an earlier end than a later HUD outage.
func EndOfGame(early *Stop, estimated []Round, options StopOptions) (Stop, bool) {
	var (
		stop  Stop
		found bool
	)
	if early != nil {
		stop, found = *early, true
	}
	if stalled, ok := stalledStop(estimated, normalizeStalledRounds(options.StalledRounds)); ok {
		if !found || stalled.TMs < stop.TMs {
			stop, found = stalled, true
		}
	}
	return stop, found
}

// stalledStop ends the match at the end of the last round whose score moved once
// at least limit rounds follow it with no further change. A range with no
// observed score movement has no reference point and is left alone.
func stalledStop(estimated []Round, limit int) (Stop, bool) {
	if limit <= 0 || len(estimated) == 0 {
		return Stop{}, false
	}
	lastChange := -1
	var previous scorePair
	for i := range estimated {
		current := scorePair{atk: estimated[i].ScoreAtk, def: estimated[i].ScoreDef}
		// The first round has no earlier round to compare with: its score is
		// the accepted score at the start of the range, not a result.
		if i > 0 && current != previous {
			lastChange = i
		}
		previous = current
	}
	if lastChange < 0 || len(estimated)-1-lastChange < limit {
		return Stop{}, false
	}
	return Stop{TMs: estimated[lastChange].EndMs, Reason: StopReasonStalled}, true
}

// normalizeHUDOutage keeps a zero value on the default and lets a negative value
// disable the check.
func normalizeHUDOutage(frames int) int {
	if frames == 0 {
		return DefaultHUDOutageFrames
	}
	return frames
}

// normalizeStalledRounds keeps a zero value on the default and lets a negative
// value disable the check.
func normalizeStalledRounds(limit int) int {
	if limit == 0 {
		return DefaultStalledRounds
	}
	return limit
}
