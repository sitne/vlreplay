package rounds

import (
	"errors"
	"fmt"
	"sort"
)

// Vote window bounds. Three samples rejects a single-frame misread while keeping
// boundary detection close to the change; five smooths more but confirms later.
const (
	// MinVoteWindow is the smallest supported vote window.
	MinVoteWindow = 3
	// MaxVoteWindow is the largest supported vote window.
	MaxVoteWindow = 5
	// DefaultVoteWindow is used when Options.VoteWindow is zero.
	DefaultVoteWindow = 3
)

// Winner values stored in Round.Winner.
const (
	// WinnerAtk means the attacker score increased.
	WinnerAtk = "atk"
	// WinnerDef means the defender score increased.
	WinnerDef = "def"
)

// StartKind identifies the evidence a round's start boundary was placed on.
// Only StartBuy means StartMs is a buy-phase start; the other kinds are
// already live play, so a consumer must not add a buy-phase duration to them.
type StartKind int

// Round start evidence, ordered from weakest to strongest. When two candidates
// share a timestamp the strongest evidence is kept.
const (
	// StartStream is the video-start fallback.
	StartStream StartKind = iota
	// StartScore is a boundary inferred from a score change.
	StartScore
	// StartLive is a live-clock reset, such as the 1:40 barrier drop.
	StartLive
	// StartBuy is a confirmed buy-phase start: a BuyPhase rising edge or a buy-clock reset.
	StartBuy
)

// Errors callers can match with errors.Is.
var (
	// ErrVoteWindow reports an Options.VoteWindow outside the supported range.
	ErrVoteWindow = errors.New("rounds: vote window must be between 3 and 5")
	// ErrObservationOrder reports an observation earlier than the previous one
	// (observations stay in non-decreasing time order).
	ErrObservationOrder = errors.New("rounds: observations must be in non-decreasing time order")
)

// Observation is one HUD sample. A nil pointer means the field was not read at
// that timestamp, never a zero value. ScoreAtk and ScoreDef are set together;
// RoundTimer is the countdown in seconds, and BuyPhase is the phase flag
// itself. TMs is the frame time in milliseconds and must not decrease. HP is
// not part of the input because it cannot place round boundaries.
type Observation struct {
	TMs        int64
	RoundTimer *int
	ScoreAtk   *int
	ScoreDef   *int
	BuyPhase   bool
}

// Options configure a Segmenter.
type Options struct {
	// VoteWindow is the number of observed samples a value is voted over. Zero
	// means DefaultVoteWindow. Values outside [MinVoteWindow, MaxVoteWindow]
	// are rejected by New.
	VoteWindow int
}

// Round is one estimated round segment.
//
// StartMs and EndMs are contiguous milliseconds on the observation timeline:
// EndMs is the next round's StartMs, or the last observation time. Winner and
// ScoreAtk/ScoreDef are the score after the round completed; without an
// observed result Winner is empty and the score is the last known score.
//
// Number is the completed round number (ScoreAtk+ScoreDef), or one past the
// previous round without a result. Confidence is a heuristic in [0,1], not a
// calibrated probability.
type Round struct {
	Number     int       `json:"number"`
	StartMs    int64     `json:"startMs"`
	EndMs      int64     `json:"endMs"`
	Winner     string    `json:"winner"`
	ScoreAtk   int       `json:"scoreAtk"`
	ScoreDef   int       `json:"scoreDef"`
	Confidence float64   `json:"confidence"`
	StartKind  StartKind `json:"startKind"`
	// BuyEndMs is the observed barrier drop after a StartBuy start; 0 means the
	// buy window was not measured.
	BuyEndMs int64 `json:"buyEndMs"`
	// Result is the authoritative win type ("elim", "defuse", "detonate",
	// "time"), when one was supplied by VLR alignment.
	Result string `json:"result,omitempty"`
}

// Segmenter accumulates HUD observations and estimates round segments. It is
// not safe for concurrent use. Segments may be called at any time: each call
// recomputes from the observations added so far, so a streaming caller can
// inspect partial output and call again after the stream ends.
type Segmenter struct {
	voteWindow int
	samples    []sample
	lastTMs    int64
	haveLast   bool
}

// sample is the internal, value-copied form of Observation. Copying the values
// here keeps a caller from changing an observation through its pointers after
// Observe returned.
type sample struct {
	tMs      int64
	timer    int
	hasTimer bool
	atk      int
	def      int
	hasScore bool
	buy      bool
}

// New returns a Segmenter with the requested vote window.
func New(options Options) (*Segmenter, error) {
	window := options.VoteWindow
	if window == 0 {
		window = DefaultVoteWindow
	}
	if window < MinVoteWindow || window > MaxVoteWindow {
		return nil, fmt.Errorf("%w: got %d", ErrVoteWindow, window)
	}
	return &Segmenter{voteWindow: window}, nil
}

// Observe appends one HUD observation. Observations must arrive in
// non-decreasing TMs order; an out-of-order observation is rejected and does
// not change the Segmenter.
func (s *Segmenter) Observe(observation Observation) error {
	if s.haveLast && observation.TMs < s.lastTMs {
		return fmt.Errorf("%w: %d after %d", ErrObservationOrder, observation.TMs, s.lastTMs)
	}
	current := sample{tMs: observation.TMs, buy: observation.BuyPhase}
	if observation.RoundTimer != nil {
		current.timer = *observation.RoundTimer
		current.hasTimer = true
	}
	if observation.ScoreAtk != nil && observation.ScoreDef != nil {
		current.atk = *observation.ScoreAtk
		current.def = *observation.ScoreDef
		current.hasScore = true
	}
	s.samples = append(s.samples, current)
	s.lastTMs = observation.TMs
	s.haveLast = true
	return nil
}

// Segments returns the estimated rounds. It returns nil when the observation
// stream is empty or contains no usable HUD value.
func (s *Segmenter) Segments() []Round {
	if s == nil || len(s.samples) == 0 {
		return nil
	}
	return s.segment()
}

// Estimate is New followed by Observe for each observation and Segments. It is
// the batch entry point; use a Segmenter when the stream is consumed
// incrementally.
func Estimate(observations []Observation, options Options) ([]Round, error) {
	segmenter, err := New(options)
	if err != nil {
		return nil, err
	}
	for _, observation := range observations {
		if err := segmenter.Observe(observation); err != nil {
			return nil, err
		}
	}
	return segmenter.Segments(), nil
}

// scorePair is the pair of cumulative scores sampled from the HUD. Voting the
// pair rather than each side separately prevents a half-observed scoreboard
// from producing a score that never existed.
type scorePair struct {
	atk int
	def int
}

// scoreEvent is one confirmed increase of the cumulative score.
type scoreEvent struct {
	tMs        int64
	atk        int
	def        int
	winner     string
	confidence float64
}

// boundary is one start candidate: when it happened and what evidence put it
// there.
type boundary struct {
	tMs  int64
	kind StartKind
}

func (k StartKind) confidence() float64 {
	switch k {
	case StartBuy:
		return confidenceBuyStart
	case StartLive:
		return confidenceTimerStart
	case StartScore:
		return confidenceScoreStart
	default:
		return confidenceStreamStart
	}
}

func (k StartKind) priority() int {
	switch k {
	case StartBuy:
		return 4
	case StartLive:
		return 3
	case StartScore:
		return 2
	default:
		return 1
	}
}

// Confidence weights. They are heuristic strengths rather than probabilities.
const (
	confidenceBuyStart    = 1.0
	confidenceTimerStart  = 0.8
	confidenceScoreStart  = 0.5
	confidenceStreamStart = 0.4

	confidenceScoreSingle    = 1.0
	confidenceScoreJump      = 0.7
	confidenceScoreBothSides = 0.5
	confidenceNoScore        = 0.3

	// phantomPrefixMs bounds a no-result run before the first score.
	phantomPrefixMs = 30_000

	// liveClockMinValue separates a live-clock reset from a buy-clock reset.
	liveClockMinValue = 35

	// maxRoundSpanMs bounds one round: 30 s buy + 100 s live + 45 s spike.
	maxRoundSpanMs = 165_000

	// minSplitOffsetMs keeps a split candidate away from the span edges.
	minSplitOffsetMs = 30_000

	// buyWindowMs bounds the barrier drop that can end a buy phase.
	buyWindowMs = 45_000
)

func (s *Segmenter) segment() []Round {
	if len(s.samples) == 0 || !hasSignal(s.samples) {
		return nil
	}
	firstMs := s.samples[0].tMs
	lastMs := s.samples[len(s.samples)-1].tMs

	timerVoter := newVoter[int](s.voteWindow)
	scoreVoter := newVoter[scorePair](s.voteWindow)
	buyVoter := newVoter[bool](s.voteWindow)

	var (
		timerStarts     []boundary
		lastTimer       int
		haveTimer       bool
		buyStarts       []boundary
		buyRiseSeen     bool
		events          []scoreEvent
		accepted        scorePair
		haveAccepted    bool
		initialAccepted scorePair
		haveInitial     bool
	)
	for _, current := range s.samples {
		if current.hasTimer {
			update := timerVoter.add(current.tMs, current.timer)
			if update.Confirmed {
				// A timer reset is an increase. A decrease is the normal
				// countdown; the reset value says which clock restarted.
				if haveTimer && update.Value-lastTimer >= 12 && update.Value >= 20 {
					kind := StartLive
					if update.Value <= liveClockMinValue {
						kind = StartBuy
					}
					timerStarts = append(timerStarts, boundary{tMs: update.AtMs, kind: kind})
				}
				lastTimer = update.Value
				haveTimer = true
			}
		}
		if current.hasScore {
			update := scoreVoter.add(current.tMs, scorePair{atk: current.atk, def: current.def})
			if update.Confirmed {
				switch {
				case update.Initial:
					accepted = update.Value
					haveAccepted = true
					if !haveInitial {
						initialAccepted = update.Value
						haveInitial = true
					}
				case update.Changed:
					if !haveAccepted {
						accepted = update.Value
						haveAccepted = true
						continue
					}
					event, ok := scoreEventFrom(update, accepted)
					if ok {
						events = append(events, event)
						accepted = update.Value
					}
				}
			}
		}
		update := buyVoter.add(current.tMs, current.buy)
		if update.Confirmed && update.Value && (update.Initial || update.Changed) {
			if update.Changed || (update.Initial && update.AtMs > firstMs) {
				buyRiseSeen = true
			}
			buyStarts = append(buyStarts, boundary{tMs: update.AtMs, kind: StartBuy})
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].tMs < events[j].tMs })

	boundaries := chooseBoundaries(timerStarts, buyStarts, buyRiseSeen, events, firstMs, lastMs)
	if len(boundaries) == 0 {
		return nil
	}
	liveStarts := make([]boundary, 0, len(timerStarts))
	for _, start := range timerStarts {
		if start.kind == StartLive {
			liveStarts = append(liveStarts, start)
		}
	}
	return buildRounds(boundaries, events, liveStarts, s.samples, lastMs, initialAccepted, haveInitial)
}

// hasSignal reports whether any observation carried a usable HUD value; a
// timestamp alone cannot start or split a round.
func hasSignal(samples []sample) bool {
	for _, current := range samples {
		if current.hasTimer || current.hasScore || current.buy {
			return true
		}
	}
	return false
}

// scoreEventFrom turns one confirmed score change into an event. A decrease is
// rejected: a lower pair is an OCR or ordering error, not a round result.
func scoreEventFrom(update voteUpdate[scorePair], accepted scorePair) (scoreEvent, bool) {
	deltaAtk := update.Value.atk - accepted.atk
	deltaDef := update.Value.def - accepted.def
	if deltaAtk < 0 || deltaDef < 0 || deltaAtk+deltaDef == 0 {
		return scoreEvent{}, false
	}

	event := scoreEvent{
		tMs:        update.AtMs,
		atk:        update.Value.atk,
		def:        update.Value.def,
		confidence: confidenceScoreJump,
	}
	switch {
	case deltaAtk > 0 && deltaDef == 0:
		event.winner = WinnerAtk
		if deltaAtk == 1 {
			event.confidence = confidenceScoreSingle
		}
	case deltaDef > 0 && deltaAtk == 0:
		event.winner = WinnerDef
		if deltaDef == 1 {
			event.confidence = confidenceScoreSingle
		}
	default:
		// Both sides moved: the delta spans more than one round, or one side
		// was misread. The boundary is still real, but the winner is unknown.
		event.confidence = confidenceScoreBothSides
	}
	return event, true
}

// chooseBoundaries combines the start signals with the score events. Buy
// rising edges, when observed, are the primary start signal and timer resets
// are ignored because the timer also restarts at the barrier drop. Otherwise
// timer resets are used. Extra score events inside a span become fallback
// boundaries with lower confidence.
func chooseBoundaries(timerStarts, buyStarts []boundary, buyRiseSeen bool, events []scoreEvent, firstMs, lastMs int64) []boundary {
	var primary []boundary
	if buyRiseSeen {
		primary = append(primary, buyStarts...)
	} else {
		filtered := make([]boundary, 0, len(timerStarts))
		lastT := firstMs
		for _, ts := range timerStarts {
			if ts.tMs-lastT < 21_000 && !hasScoreEventBetween(events, lastT, ts.tMs) {
				continue
			}
			filtered = append(filtered, ts)
			lastT = ts.tMs
		}
		primary = append(primary, filtered...)
		// An initial buy-phase reading is not a rising edge, but it is evidence
		// that the stream starts in a buy phase: keep it on the stream start.
		for _, start := range buyStarts {
			if start.tMs == firstMs {
				primary = append(primary, start)
			}
		}
	}
	primary = append(primary, boundary{tMs: firstMs, kind: StartStream})
	primary = normalizeBoundaries(primary)

	result := make([]boundary, 0, len(primary))
	eventIndex := 0
	for i, start := range primary {
		end := lastMs
		if i+1 < len(primary) {
			end = primary[i+1].tMs
		}
		for eventIndex < len(events) && events[eventIndex].tMs <= start.tMs {
			eventIndex++
		}
		spanBegin := eventIndex
		for eventIndex < len(events) && events[eventIndex].tMs <= end {
			eventIndex++
		}
		result = append(result, start)
		span := events[spanBegin:eventIndex]
		if len(span) > 1 {
			for _, event := range span[:len(span)-1] {
				if event.tMs > start.tMs && event.tMs < end {
					result = append(result, boundary{tMs: event.tMs, kind: StartScore})
				}
			}
		} else if end-start.tMs > maxRoundSpanMs {
			// A span longer than one round still splits on an interior start
			// candidate, even when no buy edge was observed.
			lastSplit := start.tMs
			for _, candidate := range splitCandidates(timerStarts, buyStarts) {
				if candidate.tMs-lastSplit < minSplitOffsetMs {
					continue
				}
				if end-candidate.tMs < minSplitOffsetMs {
					continue
				}
				result = append(result, candidate)
				lastSplit = candidate.tMs
			}
		}
	}
	return normalizeBoundaries(result)
}

// splitCandidates returns the timer and buy starts in time order.
func splitCandidates(timerStarts, buyStarts []boundary) []boundary {
	candidates := make([]boundary, 0, len(timerStarts)+len(buyStarts))
	candidates = append(candidates, timerStarts...)
	candidates = append(candidates, buyStarts...)
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].tMs < candidates[j].tMs })
	return candidates
}

func hasScoreEventBetween(events []scoreEvent, startMs, endMs int64) bool {
	for _, ev := range events {
		if ev.tMs > startMs && ev.tMs <= endMs {
			return true
		}
	}
	return false
}

// normalizeBoundaries keeps the strongest evidence at each timestamp.
func normalizeBoundaries(boundaries []boundary) []boundary {
	sort.SliceStable(boundaries, func(i, j int) bool {
		if boundaries[i].tMs != boundaries[j].tMs {
			return boundaries[i].tMs < boundaries[j].tMs
		}
		return boundaries[i].kind.priority() > boundaries[j].kind.priority()
	})
	merged := make([]boundary, 0, len(boundaries))
	for _, current := range boundaries {
		if len(merged) > 0 && merged[len(merged)-1].tMs == current.tMs {
			continue
		}
		merged = append(merged, current)
	}
	return merged
}

type roundSpan struct {
	startMs    int64
	endMs      int64
	startKind  StartKind
	winner     string
	scoreAtk   int
	scoreDef   int
	confidence float64
	hasResult  bool
}

func buildRounds(boundaries []boundary, events []scoreEvent, liveStarts []boundary, samples []sample, lastMs int64, accepted scorePair, haveAccepted bool) []Round {
	// Drop a leading span with no round evidence: the pre-match prefix.
	if len(boundaries) > 1 {
		firstEnd := boundaries[1].tMs
		if !spanHasRoundEvidence(samples, events, boundaries[0].tMs, firstEnd) {
			boundaries = boundaries[1:]
		}
	}

	spans := make([]roundSpan, 0, len(boundaries))
	carryAtk, carryDef := 0, 0
	if haveAccepted {
		carryAtk, carryDef = accepted.atk, accepted.def
	}
	eventIndex := 0
	for i, start := range boundaries {
		end := lastMs
		if i+1 < len(boundaries) {
			end = boundaries[i+1].tMs
		}
		if end < start.tMs {
			end = start.tMs
		}
		// A boundary exactly at the last observation starts a round we never
		// saw; do not emit a zero-length phantom round for it.
		if end == start.tMs && i == len(boundaries)-1 && i > 0 {
			continue
		}

		for eventIndex < len(events) && events[eventIndex].tMs <= start.tMs {
			eventIndex++
		}
		resultIndex := -1
		for eventIndex < len(events) && events[eventIndex].tMs <= end {
			resultIndex = eventIndex
			eventIndex++
		}

		span := roundSpan{
			startMs:    start.tMs,
			endMs:      end,
			startKind:  start.kind,
			scoreAtk:   carryAtk,
			scoreDef:   carryDef,
			confidence: confidenceNoScore,
		}
		if resultIndex >= 0 {
			event := events[resultIndex]
			carryAtk, carryDef = event.atk, event.def
			span.winner = event.winner
			span.scoreAtk, span.scoreDef = carryAtk, carryDef
			span.confidence = event.confidence
			span.hasResult = true
		}
		if startConfidence := start.kind.confidence(); startConfidence < span.confidence {
			span.confidence = startConfidence
		}
		spans = append(spans, span)
	}

	if len(events) > 0 {
		spans = collapseUnscored(spans)
	}

	rounds := make([]Round, 0, len(spans))
	lastNumber := 0
	for _, span := range spans {
		number := span.scoreAtk + span.scoreDef + 1
		if span.hasResult {
			number = span.scoreAtk + span.scoreDef
		}
		if number <= lastNumber {
			number = lastNumber + 1
		}
		lastNumber = number
		rounds = append(rounds, Round{
			Number:     number,
			StartMs:    span.startMs,
			EndMs:      span.endMs,
			Winner:     span.winner,
			ScoreAtk:   span.scoreAtk,
			ScoreDef:   span.scoreDef,
			Confidence: span.confidence,
			StartKind:  span.startKind,
			BuyEndMs:   buyEndWithin(liveStarts, span.startKind, span.startMs, span.endMs),
		})
	}
	return rounds
}

// buyEndWithin returns the live reset that ended a StartBuy round's buy phase,
// or 0 when it was not measured.
func buyEndWithin(liveStarts []boundary, kind StartKind, startMs, endMs int64) int64 {
	if kind != StartBuy {
		return 0
	}
	limit := startMs + buyWindowMs
	for _, start := range liveStarts {
		if start.tMs < startMs {
			continue
		}
		if start.tMs > endMs || start.tMs > limit {
			return 0
		}
		return start.tMs
	}
	return 0
}

// collapseUnscored folds no-result spans into the scored round beside them.
func collapseUnscored(spans []roundSpan) []roundSpan {
	merged := make([]roundSpan, 0, len(spans))
	for i := 0; i < len(spans); {
		if spans[i].hasResult {
			merged = append(merged, spans[i])
			i++
			continue
		}
		j := i
		for j < len(spans) && !spans[j].hasResult {
			j++
		}
		prev := -1
		for k := len(merged) - 1; k >= 0; k-- {
			if merged[k].hasResult {
				prev = k
				break
			}
		}
		switch {
		case prev < 0 && j < len(spans) && spans[j].startMs-spans[i].startMs < phantomPrefixMs:
			spans[j].startMs = spans[i].startMs
		case prev < 0 || j == len(spans):
			merged = append(merged, spans[i:j]...)
		default:
			keep := spans[j].scoreAtk + spans[j].scoreDef - merged[prev].scoreAtk - merged[prev].scoreDef - 1
			if keep < 0 {
				keep = 0
			} else if keep > j-i {
				keep = j - i
			}
			drop := j - i - keep
			if drop > 0 {
				merged[prev].endMs = spans[i+drop].startMs
			}
			merged = append(merged, spans[i+drop:j]...)
		}
		i = j
	}
	return merged
}

// spanHasRoundEvidence reports a positive timer, buy flag or score result in [startMs, endMs).
func spanHasRoundEvidence(samples []sample, events []scoreEvent, startMs, endMs int64) bool {
	for _, current := range samples {
		if current.tMs < startMs {
			continue
		}
		if current.tMs >= endMs {
			break
		}
		if (current.hasTimer && current.timer > 0) || current.buy {
			return true
		}
	}
	for _, event := range events {
		if event.tMs > startMs && event.tMs <= endMs {
			return true
		}
	}
	return false
}
