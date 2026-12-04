package scouting

import (
	"fmt"
	"math"
	"sort"

	"github.com/sitne/vlreplay/internal/replay"
)

// MaxInspectWindowSec bounds the time window a single inspect call may read.
// The old implementation accepted any window, which with a whole-round
// FrameState produced unbounded output.
const MaxInspectWindowSec = 300.0

// InspectResult holds a focused slice of a single round for deep LLM
// inspection. Kills and Abilities are always arrays (never null), and the
// sampled frame is a compact projection instead of a whole replay.FrameState.
type InspectResult struct {
	ReplayID    string             `json:"replayId"`
	RoundNumber int                `json:"roundNumber"`
	FromSec     float64            `json:"fromSec"`
	ToSec       float64            `json:"toSec"`
	Kills       []replay.KillEvent `json:"kills"`
	Abilities   []InspectedAbility `json:"abilities"`
	SampleFrame *FrameSummary      `json:"sampleFrame,omitempty"`
	// Truncated is true when Limit dropped entries. OmittedKills and
	// OmittedAbilities say how many.
	Truncated        bool `json:"truncated"`
	OmittedKills     int  `json:"omittedKills,omitempty"`
	OmittedAbilities int  `json:"omittedAbilities,omitempty"`
}

type InspectedAbility struct {
	DelaySec  float64 `json:"delaySec"`
	Name      string  `json:"name"`
	Category  string  `json:"category"`
	AgentName string  `json:"agentName,omitempty"`
	Slot      *int    `json:"slot,omitempty"`
	Team      string  `json:"team,omitempty"`
}

// FrameSummary is a compact, bounded projection of replay.FrameState: the
// phase, clock, score, spike state and ten players at one moment. It
// deliberately omits active abilities, doors, shots, kills and the embedded
// Round object the full FrameState carries.
type FrameSummary struct {
	TMs           int64         `json:"tMs"`
	RoundNumber   int           `json:"roundNumber"`
	RoundPhase    string        `json:"roundPhase"`
	ClockText     string        `json:"clockText"`
	ScoreDefender int           `json:"scoreDefender"`
	ScoreAttacker int           `json:"scoreAttacker"`
	Players       []FramePlayer `json:"players"`
	Spike         FrameSpike    `json:"spike"`
}

// FramePlayer is one player's drawable state at the sampled moment.
type FramePlayer struct {
	Slot      int     `json:"slot"`
	AgentName string  `json:"agentName,omitempty"`
	Team      string  `json:"team,omitempty"`
	Hp        int     `json:"hp"`
	Shield    int     `json:"shield"`
	Alive     bool    `json:"alive"`
	Weapon    string  `json:"weapon,omitempty"`
	X         float64 `json:"x,omitempty"`
	Y         float64 `json:"y,omitempty"`
	PoseValid bool    `json:"poseValid"`
	HasSpike  bool    `json:"hasSpike,omitempty"`
	UltPoints int     `json:"ultPoints,omitempty"`
	// AbilityCharges is the number of ability-charge trackers the state holds
	// for this player, not the charges themselves (the full state is omitted).
	AbilityCharges int `json:"abilityChargeCount,omitempty"`
}

// FrameSpike is the spike's state at the sampled moment.
type FrameSpike struct {
	Status           string    `json:"status"`
	Site             string    `json:"site,omitempty"`
	CarrierSlot      *int      `json:"carrierSlot,omitempty"`
	Pos              []float64 `json:"pos,omitempty"`
	TimeRemainingSec *float64  `json:"timeRemainingSec,omitempty"`
}

// InspectOptions controls InspectRoundWithOptions.
type InspectOptions struct {
	FromSec float64
	ToSec   float64
	// MaxWindowSec bounds ToSec-FromSec; zero means MaxInspectWindowSec.
	MaxWindowSec float64
	// Limit caps the number of kills and abilities each; zero means no cap.
	Limit int
	// IncludeSampleFrame adds the compact frame snapshot.
	IncludeSampleFrame bool
}

// InspectRound dumps kills, abilities and a compact sampled frame for 1-based
// roundNum. It is the CLI-compatible entry point.
func InspectRound(b *replay.Bundle, roundNum int, fromSec, toSec float64) (*InspectResult, error) {
	return InspectRoundWithOptions(b, roundNum, InspectOptions{
		FromSec:            fromSec,
		ToSec:              toSec,
		IncludeSampleFrame: true,
	})
}

// InspectRoundWithOptions is InspectRound with explicit bounds. Abilities are
// scoped to the requested round as well as the time window, so a window that
// runs past the round end cannot leak the next round's abilities.
func InspectRoundWithOptions(b *replay.Bundle, roundNum int, opts InspectOptions) (*InspectResult, error) {
	if b == nil {
		return nil, fmt.Errorf("no replay bundle")
	}
	if roundNum < 1 || roundNum > len(b.Rounds) {
		return nil, fmt.Errorf("round %d out of range (1..%d)", roundNum, len(b.Rounds))
	}
	maxWindow := opts.MaxWindowSec
	if maxWindow <= 0 {
		maxWindow = MaxInspectWindowSec
	}
	toSec := opts.ToSec
	if toSec <= opts.FromSec {
		toSec = opts.FromSec + 15.0
	}
	if toSec-opts.FromSec > maxWindow {
		return nil, fmt.Errorf("inspect window %.1fs exceeds the %.0fs maximum", toSec-opts.FromSec, maxWindow)
	}

	rIdx := roundNum - 1
	r := &b.Rounds[rIdx]
	tStart := r.BuyEndMs + int64(opts.FromSec*1000)
	tEnd := r.BuyEndMs + int64(toSec*1000)
	if tStart < r.ResetMs {
		tStart = r.ResetMs
	}
	if tEnd > r.EndMs {
		tEnd = r.EndMs
	}
	if tEnd < tStart {
		tEnd = tStart
	}

	playersBySlot := make(map[int]*replay.Player, len(b.Players))
	for i := range b.Players {
		playersBySlot[b.Players[i].Slot] = &b.Players[i]
	}

	kills := make([]replay.KillEvent, 0)
	for i := range b.Kills {
		k := &b.Kills[i]
		if k.Round != rIdx || k.T < tStart || k.T > tEnd {
			continue
		}
		kills = append(kills, *k)
	}
	sort.SliceStable(kills, func(i, j int) bool { return kills[i].T < kills[j].T })

	abilities := make([]InspectedAbility, 0)
	for i := range b.Abilities {
		ab := &b.Abilities[i]
		if ab.SpawnMs < tStart || ab.SpawnMs > tEnd {
			continue
		}
		// Scope by round as well as time: a time window alone can reach into
		// the next round when the caller asks for a long window.
		if replay.FindRoundIndexAtTime(b.Rounds, float64(ab.SpawnMs)) != rIdx {
			continue
		}
		item := InspectedAbility{
			DelaySec: math.Round(float64(ab.SpawnMs-r.BuyEndMs)/100.0) / 10.0,
			Name:     ab.Name,
			Category: ab.Category,
			Slot:     ab.Slot,
		}
		if ab.Team != nil {
			item.Team = *ab.Team
		}
		if ab.Slot != nil {
			if p := playersBySlot[*ab.Slot]; p != nil {
				item.AgentName = p.AgentName
			}
		}
		abilities = append(abilities, item)
	}
	sort.SliceStable(abilities, func(i, j int) bool { return abilities[i].DelaySec < abilities[j].DelaySec })

	res := &InspectResult{
		ReplayID:    b.ReplayID,
		RoundNumber: roundNum,
		FromSec:     opts.FromSec,
		ToSec:       toSec,
		Kills:       kills,
		Abilities:   abilities,
	}
	if opts.Limit > 0 {
		if len(res.Kills) > opts.Limit {
			res.OmittedKills = len(res.Kills) - opts.Limit
			res.Kills = res.Kills[:opts.Limit]
			res.Truncated = true
		}
		if len(res.Abilities) > opts.Limit {
			res.OmittedAbilities = len(res.Abilities) - opts.Limit
			res.Abilities = res.Abilities[:opts.Limit]
			res.Truncated = true
		}
	}
	if res.Kills == nil {
		res.Kills = []replay.KillEvent{}
	}
	if res.Abilities == nil {
		res.Abilities = []InspectedAbility{}
	}
	if opts.IncludeSampleFrame {
		sampleT := tStart
		if frame := b.FrameStateAt(sampleT); frame != nil {
			res.SampleFrame = summarizeFrame(frame, roundNum)
		}
	}
	return res, nil
}

// summarizeFrame projects a replay.FrameState into the bounded FrameSummary.
func summarizeFrame(frame *replay.FrameState, roundNum int) *FrameSummary {
	if frame == nil {
		return nil
	}
	if roundNum <= 0 {
		roundNum = frame.Round.RoundNumber + 1
	}
	out := &FrameSummary{
		TMs:           frame.TMs,
		RoundNumber:   roundNum,
		RoundPhase:    string(frame.RoundPhase),
		ClockText:     frame.ClockText,
		ScoreDefender: frame.ScoreDefender,
		ScoreAttacker: frame.ScoreAttacker,
		Players:       make([]FramePlayer, 0, len(frame.Players)),
		Spike: FrameSpike{
			Status:           frame.Spike.Status,
			CarrierSlot:      frame.Spike.CarrierSlot,
			TimeRemainingSec: frame.Spike.TimeRemainingSec,
		},
	}
	if frame.Spike.Site != nil {
		out.Spike.Site = *frame.Spike.Site
	}
	if pos := frame.Spike.Pos; len(pos) >= 2 {
		out.Spike.Pos = []float64{pos[0], pos[1]}
	}
	for i := range frame.Players {
		ps := &frame.Players[i]
		player := FramePlayer{
			Slot:           ps.Player.Slot,
			AgentName:      ps.Player.AgentName,
			Team:           ps.Team,
			Hp:             ps.Hp,
			Shield:         ps.Shield,
			Alive:          ps.Alive,
			Weapon:         ps.Weapon,
			X:              ps.Pose.X,
			Y:              ps.Pose.Y,
			PoseValid:      ps.Pose.Valid,
			HasSpike:       ps.HasSpike,
			UltPoints:      ps.UltPoints,
			AbilityCharges: len(ps.AbilityCharges),
		}
		out.Players = append(out.Players, player)
	}
	return out
}
