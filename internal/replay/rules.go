package replay

// Game-rule clock timings.
//
// PhaseAt used to hardcode VALORANT 13.10's two clock rules: a 45 second spike
// countdown after a plant and a 100 second live round after the buy phase. Both
// are duplicated in src/lib/stateAtTime.ts and both can be read off the bundle
// instead:
//
//   - a round that exploded carries the spike countdown as explodeMs-plantMs;
//   - a round that ended without a plant carries at most the live round clock
//     as postRoundMs-buyEndMs (the spike timer can extend a planted round past
//     the round clock, so planted rounds are not evidence).
//
// The derivation is deliberately conservative. Observed values are noisy by a
// game tick (a real vlrr corpus has 44997..45006 ms for the spike and up to
// 99988 ms for a plant-free round), so a derived rule replaces a default only
// when the data clearly disagrees with it, and the value is rounded to
// whole seconds, which is the granularity game rules actually have. Every real
// bundle therefore keeps today's numbers, while a bundle produced after a rule
// change (a 50 second spike, a 120 second round) follows its own data instead
// of counting down to the wrong second.
//
// A shorter round clock cannot be proven from a round that ended early, so a
// bundle claiming no long rounds keeps the built-in default.

import (
	"math"
	"sort"
)

// Clock rules the package falls back to when a bundle's timings do not prove a
// different one. They mirror the constants in src/lib/stateAtTime.ts
// (45 seconds for the spike, 100 seconds for the live round).
const (
	// DefaultSpikeMs is the spike countdown after a plant.
	DefaultSpikeMs int64 = 45_000
	// DefaultRoundMs is the live round countdown after the buy phase ends.
	DefaultRoundMs int64 = 100_000
)

// Canonical VALORANT match constants shared by replay and HUD stages.
const (
	TeamSize          = 5
	RosterSize        = 10
	DefaultBuyPhaseMs = 30_000
	DefaultDefuseMs   = 7_000
	DefaultReviveHp   = 100
)

// Plausibility windows for a derived clock rule. Anything outside them is
// treated as corrupt data rather than a rule change, so a bundle cannot make
// the HUD count down from an absurd value.
const (
	minSpikeMs = 10_000
	maxSpikeMs = 120_000
	minRoundMs = 30_000
	maxRoundMs = 600_000
)

// ruleNoiseMs is the measurement slack the derivation tolerates before it
// believes a bundle disagrees with the default: the spike countdown must be
// spread over no more than one second, and a plant-free round must outlast the
// default round clock by more than ruleSlackMs. Both absorb event timestamps
// that land a tick late and producers that place buyEndMs slightly early.
const (
	spikeSpreadMs = 1_000
	ruleSlackMs   = 3_000
)

// GameRules are the clock durations, in milliseconds, that PhaseAt counts
// down. They come from the bundle's own round timings where those are
// conclusive and from the built-in defaults otherwise.
type GameRules struct {
	// SpikeMs is the spike countdown after a plant.
	SpikeMs int64
	// RoundMs is the live round countdown after the buy phase ends.
	RoundMs int64
}

// Rules returns the game-rule clocks this bundle resolves to: the derived ones
// recorded at load, or the built-in defaults for a bundle built by hand.
func (b *Bundle) Rules() GameRules {
	if b == nil {
		return GameRules{SpikeMs: DefaultSpikeMs, RoundMs: DefaultRoundMs}
	}
	rules := b.rules
	if rules.SpikeMs <= 0 {
		rules.SpikeMs = DefaultSpikeMs
	}
	if rules.RoundMs <= 0 {
		rules.RoundMs = DefaultRoundMs
	}
	return rules
}

// SpikeTimerMs returns the spike countdown PhaseAt counts down for this round:
// the bundle's derived rule, or DefaultSpikeMs for a round built by hand.
func (r *Round) SpikeTimerMs() int64 {
	if r != nil && r.spikeTimerMs > 0 {
		return r.spikeTimerMs
	}
	return DefaultSpikeMs
}

// RoundTimerMs returns the live round clock PhaseAt counts down for this
// round: the bundle's derived rule, or DefaultRoundMs for a round built by
// hand.
func (r *Round) RoundTimerMs() int64 {
	if r != nil && r.roundTimerMs > 0 {
		return r.roundTimerMs
	}
	return DefaultRoundMs
}

// resolveRules derives the game-rule clocks from the bundle's round timings,
// records them on the bundle and stamps every round with them so PhaseAt can
// read them without the bundle. It is O(rounds log rounds) and runs once per
// load, from normalize.
func (b *Bundle) resolveRules() {
	rules := GameRules{SpikeMs: DefaultSpikeMs, RoundMs: DefaultRoundMs}
	if spikeMs, ok := deriveSpikeMs(b.Rounds); ok {
		rules.SpikeMs = spikeMs
	}
	if roundMs, ok := deriveRoundMs(b.Rounds); ok {
		rules.RoundMs = roundMs
	}
	b.rules = rules
	for i := range b.Rounds {
		b.Rounds[i].spikeTimerMs = rules.SpikeMs
		b.Rounds[i].roundTimerMs = rules.RoundMs
	}
}

// deriveSpikeMs returns the spike countdown the bundle's exploded rounds agree
// on. One observation is enough; several must agree within spikeSpreadMs, so a
// single corrupt round cannot move the rule. The median is rounded to whole
// seconds, which is why a real corpus' 44997..45006 ms readings resolve to the
// built-in 45 s exactly.
func deriveSpikeMs(rounds []Round) (int64, bool) {
	values := make([]int64, 0, len(rounds))
	for i := range rounds {
		round := &rounds[i]
		if round.PlantMs == nil || round.ExplodeMs == nil {
			continue
		}
		if duration := *round.ExplodeMs - *round.PlantMs; duration > 0 {
			values = append(values, duration)
		}
	}
	if len(values) == 0 {
		return 0, false
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	if values[len(values)-1]-values[0] > spikeSpreadMs {
		return 0, false
	}
	median := values[len(values)/2]
	if median < minSpikeMs || median > maxSpikeMs {
		return 0, false
	}
	return roundToWholeMs(median, 1_000), true
}

// deriveRoundMs returns the live round clock the bundle's plant-free rounds
// prove. Such a round can only have ended by elimination or by the round clock
// running out, so its lived span is a lower bound on the clock; the longest one
// wins. A span that does not outlast the default by ruleSlackMs proves nothing
// (early eliminations are normal and producers place buyEndMs a little early),
// so the default stands. The derived value is rounded up to the next second: a
// round that lived 119.9 s means the clock is at least 120 s.
func deriveRoundMs(rounds []Round) (int64, bool) {
	var longest int64
	observed := false
	for i := range rounds {
		round := &rounds[i]
		if round.PlantMs != nil {
			// The spike timer replaces the round clock after a plant, so a
			// planted round may legitimately outlive the round clock.
			continue
		}
		stop := round.EndMs
		if round.PostRoundMs != nil && *round.PostRoundMs >= round.BuyEndMs && *round.PostRoundMs <= round.EndMs {
			stop = *round.PostRoundMs
		}
		if span := stop - round.BuyEndMs; span > longest {
			longest = span
		}
		observed = true
	}
	if !observed || longest <= DefaultRoundMs+ruleSlackMs {
		return 0, false
	}
	if longest > maxRoundMs {
		return 0, false
	}
	return roundUpToWholeMs(longest, 1_000), true
}

// roundToWholeMs rounds ms to the nearest multiple of step.
func roundToWholeMs(ms, step int64) int64 {
	return int64(math.Round(float64(ms)/float64(step))) * step
}

// roundUpToWholeMs rounds ms up to the next multiple of step.
func roundUpToWholeMs(ms, step int64) int64 {
	return ((ms + step - 1) / step) * step
}
