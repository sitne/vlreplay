package replay

import (
	"fmt"
	"math"
)

// Phase is a round's phase at a moment, as ReplayFrameState.roundPhase in
// src/lib/stateAtTime.ts has it.
type Phase string

const (
	PhaseBuy     Phase = "buy"
	PhaseLive    Phase = "live"
	PhasePlanted Phase = "planted"
	PhasePost    Phase = "post"
)

// PhaseInfo is the phase and countdown a HUD shows for a moment of a round.
type PhaseInfo struct {
	Phase Phase
	// Clock is the countdown as "m:ss": the buy timer, the spike timer once
	// planted (45 seconds unless the bundle's data says otherwise), 0:00 after
	// the round, else the round clock (1:40 unless the bundle's data says
	// otherwise).
	Clock string
	// RemainingSec is the seconds left, where the phase has a countdown.
	RemainingSec float64
}

// Label returns the short Japanese phase name the native HUD shows.
func (p Phase) Label() string {
	switch p {
	case PhaseBuy:
		return "購入"
	case PhasePlanted:
		return "設置"
	case PhasePost:
		return "ポスト"
	default:
		return "ライブ"
	}
}

// FindRoundIndexAtTime returns the index of the round that contains tMs, or 0
// while tMs is before the first round, as findRoundIndexAtTime in
// src/lib/stateAtTime.ts does.
func FindRoundIndexAtTime(rounds []Round, tMs float64) int {
	if len(rounds) == 0 {
		return 0
	}
	if tMs < float64(rounds[0].ResetMs) {
		return 0
	}
	lo, hi, ans := 0, len(rounds)-1, 0
	for lo <= hi {
		mid := (lo + hi) / 2
		if float64(rounds[mid].ResetMs) <= tMs {
			ans = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return ans
}

// FormatClock formats seconds as "m:ss", rounding up as stateAtTime's
// formatClock does, so 0:59.2 shows 1:00.
func FormatClock(secFloat float64) string {
	s := int(math.Ceil(math.Max(0, secFloat)))
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// PhaseAt returns the round's phase and clock at tMs, copying the phase logic
// of computeFrameState in src/lib/stateAtTime.ts: the buy timer runs to
// buyEnd, the spike counts down once planted (unless defused or exploded), the
// post-round shows 0:00, and the rest is the round clock counting down from the
// end of the buy phase.
//
// The two game-rule durations — the spike countdown and the live round clock —
// come from Round.SpikeTimerMs and Round.RoundTimerMs, which a loaded bundle
// resolves from its own round timings (rules.go). For a Round built by hand,
// and for every real bundle whose timings agree with the defaults, they are the
// TypeScript constants: 45 seconds for the spike and 100 seconds (1:40) for the
// round.
func (r *Round) PhaseAt(tMs float64) PhaseInfo {
	if tMs < float64(r.BuyEndMs) {
		buyRemMs := math.Max(0, float64(r.BuyEndMs)-tMs)
		if r.ResetMs < r.BuyEndMs {
			buyRemMs = math.Min(float64(r.BuyEndMs-r.ResetMs), buyRemMs)
		}
		sec := buyRemMs / 1000
		return PhaseInfo{Phase: PhaseBuy, Clock: FormatClock(sec), RemainingSec: sec}
	}
	// A round with a real post-round window (the producer puts postRoundMs
	// before the round's end) is over once that window opens, and that has to be
	// decided before the spike countdown: a planted round whose producer carried
	// no defuse or explode time used to keep counting the spike down through the
	// post phase instead of showing it. A bucket whose postRoundMs is not before
	// its end (the v2t adapter sets it equal to the document's length) has no
	// real post phase, so the spike keeps counting there.
	if hasPostPhase(r) && tMs >= float64(*r.PostRoundMs) {
		return PhaseInfo{Phase: PhasePost, Clock: "0:00"}
	}
	if plantedAt(r, tMs) {
		rem := math.Max(0, r.spikeSeconds()-(tMs-float64(*r.PlantMs))/1000)
		return PhaseInfo{Phase: PhasePlanted, Clock: FormatClock(rem), RemainingSec: rem}
	}
	if (r.PostRoundMs != nil && tMs >= float64(*r.PostRoundMs)) || tMs >= float64(r.EndMs) {
		return PhaseInfo{Phase: PhasePost, Clock: "0:00"}
	}
	sec := math.Max(0, r.roundSeconds()-(tMs-float64(r.BuyEndMs))/1000)
	return PhaseInfo{Phase: PhaseLive, Clock: FormatClock(sec), RemainingSec: sec}
}

// spikeSeconds is the spike countdown in seconds: the bundle's derived rule, or
// the 45 second default for a hand-built Round.
func (r *Round) spikeSeconds() float64 { return float64(r.SpikeTimerMs()) / 1000 }

// roundSeconds is the live round clock in seconds: the bundle's derived rule,
// or the 100 second default for a hand-built Round.
func (r *Round) roundSeconds() float64 { return float64(r.RoundTimerMs()) / 1000 }

// hasPostPhase reports whether the round has a post-round window of its own: a
// postRoundMs strictly before the round's end. The v2t adapter sets postRoundMs
// to the document's length, which is not a post phase, so the spike countdown
// has to keep running there.
func hasPostPhase(r *Round) bool {
	return r.PostRoundMs != nil && *r.PostRoundMs < r.EndMs
}

// plantedAt reports whether the spike is ticking: planted, and neither
// defused nor exploded yet.
func plantedAt(r *Round, tMs float64) bool {
	if r.PlantMs == nil || tMs < float64(*r.PlantMs) {
		return false
	}
	if r.DefuseMs != nil && tMs >= float64(*r.DefuseMs) {
		return false
	}
	if r.ExplodeMs != nil && tMs >= float64(*r.ExplodeMs) {
		return false
	}
	return true
}

// RoundAt returns the round that contains tMs, or nil when the bundle has no
// rounds.
func (b *Bundle) RoundAt(tMs float64) *Round {
	if b == nil || len(b.Rounds) == 0 {
		return nil
	}
	return &b.Rounds[FindRoundIndexAtTime(b.Rounds, tMs)]
}

// ScoreAt returns the score of the teams that started round 1 on defence and
// on attack, as the HUD shows it. It copies computeFrameState's score logic:
// the round's own score fields count only once the round ended, so the frame
// never shows the result before it happens, and the previous round's fields
// count while a round is live.
func (b *Bundle) ScoreAt(roundIndex int, tMs float64) (defender, attacker int) {
	if b == nil || roundIndex < 0 || roundIndex >= len(b.Rounds) {
		return 0, 0
	}
	round := &b.Rounds[roundIndex]
	var baseDef, baseAtk int
	roundEnded := (round.PostRoundMs != nil && tMs >= float64(*round.PostRoundMs)) || tMs >= float64(round.EndMs)
	switch {
	case roundEnded:
		baseDef, baseAtk = round.ScoreDefenderStart, round.ScoreAttackerStart
	case roundIndex > 0:
		prev := &b.Rounds[roundIndex-1]
		baseDef, baseAtk = prev.ScoreDefenderStart, prev.ScoreAttackerStart
	}
	if round.AttackerStartTeam == "attacker" {
		return baseDef, baseAtk
	}
	return baseAtk, baseDef
}

// PlayerOnAttack reports whether a player, by their startTeam and the round's
// attackerStartTeam, plays attack in that round, as stateAtTime's roleOf does.
func PlayerOnAttack(p *Player, round *Round) bool {
	if p == nil || round == nil {
		return false
	}
	return p.StartTeam == round.AttackerStartTeam
}

// TotalDuration returns the replay's duration in milliseconds, falling back to
// the last round's end when the bundle does not say.
func (b *Bundle) TotalDuration() float64 {
	if b == nil {
		return 0
	}
	if b.DurationMs > 0 {
		return float64(b.DurationMs)
	}
	if n := len(b.Rounds); n > 0 {
		return float64(b.Rounds[n-1].EndMs)
	}
	return 0
}
