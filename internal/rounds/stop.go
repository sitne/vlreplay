package rounds

// End-of-game detection.
// A VLR clip range can run into the analyst desk that follows the map, whose
// timer and buy edges become rounds that never happened. Three broadcast
// signals find where the match really ended:
//   - A confirmed score increase that reaches the win target (13, or a win by
//     two in unbounded overtime) ends the match at that round.
//   - An unreadable HUD ends it at the last readable frame, but only after a run
//     a timeout cannot explain: 90 seconds, or a short run once the score decided.
//   - A score that stops moving while buy edges keep arriving is the desk; the
//     Guard and EndOfGame cut at the first trailing round once enough score
//     changes and wall time passed.
// None of these is calibrated: they are broadcast heuristics, each reporting
// its reason so a caller can tell the user where and why the range was cut.

import (
	"fmt"
	"math"
)

// Stop reasons. They are the values Result.StopReason carries.
const (
	// StopReasonScore means a decided score ended the analysis.
	StopReasonScore = "score"
	// StopReasonHUDMissing means a run of unreadable HUD frames ended it.
	StopReasonHUDMissing = "hud-missing"
	// StopReasonStalled means the score stopped moving while rounds kept arriving.
	StopReasonStalled = "stalled"
)

// End-of-game thresholds.
const (
	// RegulationWinScore is the score a side needs to win in regulation.
	RegulationWinScore = 13
	// OvertimeEntryScore is the score both sides must reach before overtime
	// starts.
	OvertimeEntryScore = 12
	// WinByScore is the margin that ends regulation and overtime.
	WinByScore = 2
	// DefaultHUDOutageSeconds is how long the HUD must stay unreadable before
	// the outage ends the analysis: a tactical timeout lasts about 30 seconds,
	// so 90 seconds of silence cannot be one.
	DefaultHUDOutageSeconds = 90.0
	// DefaultHUDOutageFrames is DefaultHUDOutageSeconds at the 1 fps floor.
	DefaultHUDOutageFrames = 90
	// DefaultDecidedHUDOutageFrames ends a match whose score already reached
	// its win target; no timeout can follow.
	DefaultDecidedHUDOutageFrames = 30
	// DefaultStalledRounds is how many rounds may arrive without a score change
	// before the trailing rounds are treated as the desk.
	DefaultStalledRounds = 3
	// DefaultStalledMinSeconds covers the longest round plus a pause and
	// intermission; a shorter run can be ordinary play with the score unread.
	DefaultStalledMinSeconds = 240.0
	// DefaultStalledMinChanges keeps the opening rounds' few score changes from
	// looking like the post-match desk.
	DefaultStalledMinChanges = 3
)

// maxHUDOutageFrames stops an absurd rate from overflowing the product.
const maxHUDOutageFrames = 1 << 20

// StopOptions configures the end-of-game checks. Its zero value selects every
// default.
type StopOptions struct {
	// VoteWindow is the window the score is confirmed with. Zero selects
	// DefaultVoteWindow; the bounds of Options.VoteWindow apply.
	VoteWindow int
	// HUDOutageFrames is the consecutive unreadable run that ends the analysis.
	// Zero selects the fps-proportional default; a negative value disables the
	// check.
	HUDOutageFrames int
	// FPS makes the default outage follow the clock instead of the sample
	// count; zero keeps the 1 fps default, and a slower extraction only
	// lengthens the window in seconds.
	FPS float64
	// StalledRounds is the trailing round count that ends the analysis when it
	// carries no score change. Zero selects DefaultStalledRounds; a negative
	// value disables the check.
	StalledRounds int
	// StalledMinSeconds is the minimum wall time from the last score change to
	// the last trailing buy edge; zero selects the default and negative disables.
	StalledMinSeconds float64
	// StalledMinChanges is the confirmed score increases needed before a stall;
	// zero selects the default and negative disables the guard.
	StalledMinChanges int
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
	hudOutageFrames        int
	hudOutageDecidedFrames int
	hudOutageFloorMs       int64
	stalledRounds          int
	stalledMinMs           int64
	stalledMinChanges      int
	scoreVoter             *voter[scorePair]
	buyVoter               *voter[bool]
	accepted               scorePair
	haveAccepted           bool
	scoreDecided           bool
	haveChange             bool
	changes                int
	lastChangeMs           int64
	haveReadable           bool
	lastReadableMs         int64
	outage                 int
	firstMs                int64
	haveFirst              bool
	startsSince            int
	firstStartMs           int64
	stop                   Stop
	stopped                bool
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
	outage := normalizeHUDOutage(options.HUDOutageFrames, options.FPS)
	decided := DefaultDecidedHUDOutageFrames
	switch {
	case outage < 0:
		decided = -1
	case outage > 0 && outage < decided:
		decided = outage
	}
	// A rate above the real one would make the frame threshold shorter than the
	// timeout, so the calculated default also requires the wall time.
	var floorMs int64
	if options.HUDOutageFrames == 0 && outage > 0 {
		floorMs = int64(DefaultHUDOutageSeconds * 1000)
	}
	return &Guard{
		hudOutageFrames:        outage,
		hudOutageDecidedFrames: decided,
		hudOutageFloorMs:       floorMs,
		stalledRounds:          normalizeStalledRounds(options.StalledRounds),
		stalledMinMs:           normalizeStalledMinSeconds(options.StalledMinSeconds),
		stalledMinChanges:      normalizeStalledMinChanges(options.StalledMinChanges),
		scoreVoter:             newVoter[scorePair](window),
		buyVoter:               newVoter[bool](window),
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
// unreadable for the configured run; before the score decides the map only the
// long run may stop, because a timeout looks the same.
func (g *Guard) observeHUD(observation Observation) {
	if observation.RoundTimer != nil || observation.ScoreAtk != nil || observation.ScoreDef != nil {
		g.outage = 0
		g.lastReadableMs = observation.TMs
		g.haveReadable = true
		return
	}
	g.outage++
	limit := g.hudOutageFrames
	if g.scoreDecided && g.hudOutageDecidedFrames > 0 && g.hudOutageDecidedFrames < limit {
		limit = g.hudOutageDecidedFrames
	}
	if limit <= 0 || !g.haveReadable || g.outage < limit {
		return
	}
	if !g.scoreDecided && g.hudOutageFloorMs > 0 && observation.TMs-g.lastReadableMs < g.hudOutageFloorMs {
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
		g.adoptScore(update.Value)
	case update.Changed:
		if !g.haveAccepted {
			g.adoptScore(update.Value)
			return
		}
		event, ok := scoreEventFrom(update, g.accepted)
		if !ok {
			return
		}
		g.haveChange = true
		g.changes++
		g.lastChangeMs = update.AtMs
		g.startsSince = 0
		if scoreDecidesMap(event) {
			g.stop = Stop{TMs: update.AtMs, Reason: StopReasonScore}
			g.stopped = true
			return
		}
		g.adoptScore(update.Value)
	}
}

// adoptScore records the confirmed pair and whether it already reached the win
// target, which is what lets a short HUD outage end the match.
func (g *Guard) adoptScore(score scorePair) {
	g.accepted = score
	g.haveAccepted = true
	g.scoreDecided = scoreWinsMap(score)
}

// observeBuy counts the buy-phase rising edges since the last confirmed score
// increase and ends the analysis at the first one once the configured run
// arrived. A run of them without a score increase is the desk, and the first
// edge is the end of the last round that belongs to the match.
func (g *Guard) observeBuy(observation Observation) {
	update := g.buyVoter.add(observation.TMs, observation.BuyPhase)
	if !update.Confirmed || !update.Value || g.stalledRounds <= 0 || !g.haveChange {
		return
	}
	if g.stalledMinChanges > 0 && g.changes < g.stalledMinChanges {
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
	// The same frame count is not the desk until the clock rules out one round
	// plus an intermission or tech pause.
	if g.stalledMinMs > 0 && update.AtMs-g.lastChangeMs < g.stalledMinMs {
		return
	}
	g.stop = Stop{TMs: g.firstStartMs, Reason: StopReasonStalled}
	g.stopped = true
}

// scoreWinsMap reports whether score ends the map: first to 13 by two, or win-by-two in OT.
func scoreWinsMap(score scorePair) bool {
	high, low := score.atk, score.def
	if low > high {
		high, low = low, high
	}
	if high-low < WinByScore {
		return false
	}
	if score.atk >= OvertimeEntryScore && score.def >= OvertimeEntryScore {
		return high >= OvertimeEntryScore+WinByScore
	}
	return high >= RegulationWinScore
}

// scoreDecidesMap reports whether event gives either side a match-winning score.
func scoreDecidesMap(event scoreEvent) bool {
	return scoreWinsMap(scorePair{atk: event.atk, def: event.def})
}

// EndOfGame returns the first end-of-game point the run must honor.
func EndOfGame(early *Stop, estimated []Round, options StopOptions) (Stop, bool) {
	var (
		stop  Stop
		found bool
	)
	if early != nil {
		stop, found = *early, true
	}
	if stalled, ok := stalledStop(estimated,
		normalizeStalledRounds(options.StalledRounds),
		normalizeStalledMinSeconds(options.StalledMinSeconds),
		normalizeStalledMinChanges(options.StalledMinChanges)); ok {
		if !found || stalled.TMs < stop.TMs {
			stop, found = stalled, true
		}
	}
	return stop, found
}

// stalledStop ends the match at the end of the last round whose score moved once
// at least limit rounds follow it without a change; the guards rule out one round plus a pause.
func stalledStop(estimated []Round, limit int, minMs int64, minChanges int) (Stop, bool) {
	if limit <= 0 || len(estimated) == 0 {
		return Stop{}, false
	}
	lastChange := -1
	changes := 0
	var previous scorePair
	for i := range estimated {
		current := scorePair{atk: estimated[i].ScoreAtk, def: estimated[i].ScoreDef}
		// The first round has no earlier round to compare with: its score is
		// the accepted score at the start of the range, not a result.
		if i > 0 && current != previous {
			lastChange = i
			changes++
		}
		previous = current
	}
	if lastChange < 0 || len(estimated)-1-lastChange < limit {
		return Stop{}, false
	}
	if minChanges > 0 && changes < minChanges {
		return Stop{}, false
	}
	if minMs > 0 && estimated[len(estimated)-1].EndMs-estimated[lastChange].EndMs < minMs {
		return Stop{}, false
	}
	return Stop{TMs: estimated[lastChange].EndMs, Reason: StopReasonStalled}, true
}

// normalizeHUDOutage keeps a zero value on the clock default at the reported
// rate and lets a negative value disable the check.
func normalizeHUDOutage(frames int, fps float64) int {
	if frames != 0 {
		return frames
	}
	if fps <= 0 || math.IsNaN(fps) || math.IsInf(fps, 0) {
		return DefaultHUDOutageFrames
	}
	scaled := math.Ceil(DefaultHUDOutageSeconds * fps)
	if scaled > maxHUDOutageFrames {
		return maxHUDOutageFrames
	}
	return int(scaled)
}

// normalizeStalledRounds keeps a zero value on the default; a negative disables it.
func normalizeStalledRounds(limit int) int {
	if limit == 0 {
		return DefaultStalledRounds
	}
	return limit
}

func normalizeStalledMinSeconds(seconds float64) int64 {
	if seconds < 0 {
		return 0
	}
	if seconds == 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		seconds = DefaultStalledMinSeconds
	}
	return int64(seconds * 1000)
}

func normalizeStalledMinChanges(changes int) int {
	if changes == 0 {
		return DefaultStalledMinChanges
	}
	return changes
}
