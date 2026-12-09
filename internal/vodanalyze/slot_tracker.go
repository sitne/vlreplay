package vodanalyze

import (
	"fmt"
	"math"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/minimap"
	"github.com/sitne/vlreplay/internal/replay"
)

const (
	fixedSlotRoleAttack           = "attack"
	fixedSlotRoleDefense          = "defense"
	fixedSlotMinWhiteRing         = 0.10
	fixedSlotForbiddenCost        = 1e9
	fixedSlotPadCost              = 1e5
	fixedSlotAgentWeight          = 900.0
	fixedSlotDistanceWeight       = 700.0
	fixedSlotWhiteFallbackPenalty = 120.0
	fixedSlotRoleMismatchPenalty  = 350.0
	fixedSlotLabelMismatchPenalty = 200.0
)

type fixedSlot struct {
	id      string
	agent   string
	role    string
	px      float64
	py      float64
	last    int
	lastTMs int64
	seen    bool
}

type fixedSlotTracker struct {
	slots    []*fixedSlot
	fps      float64
	mapAsset *assets.MapAsset
	mapSlug  string
	spec     replay.MobilitySpec
	profiles agentProfiles
}

type frameUpdater interface {
	updateAt(frame int, tMs int64, candidates []minimap.Candidate, transform minimap.Transform) []TrackedAgent
}

func newFixedSlotTracker(attack, defense []string, fps float64, mapAsset *assets.MapAsset, mapSlug string) *fixedSlotTracker {
	attack = fixedSlotAgents(attack)
	defense = fixedSlotAgents(defense)
	if len(attack) != replay.TeamSize || len(defense) != replay.TeamSize {
		return nil
	}
	t := &fixedSlotTracker{
		fps:      normalizeFPS(fps),
		mapAsset: mapAsset,
		mapSlug:  strings.TrimSpace(mapSlug),
		spec:     replay.DefaultMobilitySpec(),
		profiles: newAgentProfiles(),
	}
	for i, agent := range attack {
		t.slots = append(t.slots, &fixedSlot{
			id:    fmt.Sprintf("atk_%d", i),
			agent: agent,
			role:  fixedSlotRoleAttack,
			last:  -1,
		})
	}
	for i, agent := range defense {
		t.slots = append(t.slots, &fixedSlot{
			id:    fmt.Sprintf("def_%d", i),
			agent: agent,
			role:  fixedSlotRoleDefense,
			last:  -1,
		})
	}
	return t
}

func fixedSlotAgents(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, agent := range in {
		agent = strings.ToLower(strings.TrimSpace(agent))
		if agent == "" || seen[agent] {
			continue
		}
		seen[agent] = true
		out = append(out, agent)
	}
	return out
}

func (t *fixedSlotTracker) updateAt(frame int, tMs int64, candidates []minimap.Candidate, transform minimap.Transform) []TrackedAgent {
	if t == nil || len(t.slots) == 0 {
		return nil
	}
	if len(candidates) == 0 {
		return []TrackedAgent{}
	}
	transform = transform.Normalized()
	n := len(t.slots)
	if len(candidates) > n {
		n = len(candidates)
	}
	cost := make([][]float64, n)
	for i := range cost {
		cost[i] = make([]float64, n)
		for j := range cost[i] {
			cost[i][j] = fixedSlotPadCost
		}
	}
	for i, slot := range t.slots {
		for j, candidate := range candidates {
			pair, ok := t.pairCost(slot, candidate, frame, tMs, transform)
			if !ok {
				pair = fixedSlotForbiddenCost
			}
			cost[i][j] = pair
		}
	}
	matched := make([]minimap.Candidate, len(t.slots))
	assigned := make([]bool, len(t.slots))
	for row, col := range solveHungarian(cost) {
		if row >= len(t.slots) || col >= len(candidates) {
			continue
		}
		if cost[row][col] >= fixedSlotPadCost {
			continue
		}
		matched[row] = candidates[col]
		assigned[row] = true
	}
	out := make([]TrackedAgent, 0, len(t.slots))
	for i, slot := range t.slots {
		if !assigned[i] {
			continue
		}
		candidate := matched[i]
		u, v := transform.FrameToNorm(candidate.PX, candidate.PY)
		slot.px, slot.py = candidate.PX, candidate.PY
		slot.last = frame
		if tMs > 0 {
			slot.lastTMs = tMs
		}
		slot.seen = true
		t.profiles.observe(slot.id, candidate.AgentScores)
		score := candidate.AgentScore
		if affinity, ok := candidate.AgentScores[slot.agent]; ok && isFiniteScore(affinity) {
			score = affinity
		}
		vdx, vdy := frameDirToNormDir(candidate.ViewDX, candidate.ViewDY, transform.RotK)
		role, roleKnown := fixedSlotRole(candidate.Role)
		spectated := candidate.WhiteRingScore >= fixedSlotMinWhiteRing &&
			candidate.WhiteRingScore >= candidate.RingScore
		if !roleKnown || spectated {
			role = slot.role
		}
		out = append(out, TrackedAgent{
			ID:       slot.id,
			Agent:    slot.agent,
			Role:     role,
			X:        roundCoord(u),
			Y:        roundCoord(v),
			Score:    roundScore(score),
			ViewDX:   roundCoord(vdx),
			ViewDY:   roundCoord(vdy),
			ViewConf: roundScore(candidate.ViewConf),
		})
	}
	return out
}

func (t *fixedSlotTracker) pairCost(slot *fixedSlot, candidate minimap.Candidate, frame int, tMs int64, transform minimap.Transform) (float64, bool) {
	candidateRole, roleKnown := fixedSlotRole(candidate.Role)
	spectated := candidate.WhiteRingScore >= fixedSlotMinWhiteRing &&
		candidate.WhiteRingScore >= candidate.RingScore
	cost := fixedSlotAgentWeight * (1 - t.affinity(slot, candidate))
	switch {
	case !roleKnown:
		cost += fixedSlotWhiteFallbackPenalty
	case !spectated && candidateRole != slot.role:
		cost += fixedSlotRoleMismatchPenalty
	}
	if candidate.Agent != "" && candidate.Agent != slot.agent {
		cost += fixedSlotLabelMismatchPenalty
	}
	if !slot.seen {
		return cost, true
	}
	su, sv := transform.FrameToNorm(slot.px, slot.py)
	cu, cv := transform.FrameToNorm(candidate.PX, candidate.PY)
	from, okFrom := rosterWorldPoint([2]float64{su, sv}, t.mapAsset)
	to, okTo := rosterWorldPoint([2]float64{cu, cv}, t.mapAsset)
	if !okFrom || !okTo {
		return 0, false
	}
	check := replay.CheckPhysicalMoveEnvelope(t.spec, replay.MoveCheckInput{
		AgentName: slot.agent,
		MapSlug:   t.mapSlug,
		FromCm:    from,
		ToCm:      to,
		DtMs:      t.silentMs(slot, frame, tMs),
	}, false)
	if !check.Plausible {
		return 0, false
	}
	reach := check.MaxAllowCm
	if !isFiniteScore(reach) || reach <= 0 {
		reach = check.DistanceCm
	}
	if reach > 0 && isFiniteScore(reach) {
		cost += fixedSlotDistanceWeight * math.Min(1, check.DistanceCm/reach)
	}
	return cost, true
}

func (t *fixedSlotTracker) affinity(slot *fixedSlot, candidate minimap.Candidate) float64 {
	if score, ok := candidate.AgentScores[slot.agent]; ok && isFiniteScore(score) {
		return clampUnit(score)
	}
	if candidate.Agent == slot.agent && isFiniteScore(candidate.AgentScore) {
		return clampUnit(candidate.AgentScore)
	}
	return 0
}

func (t *fixedSlotTracker) silentMs(slot *fixedSlot, frame int, tMs int64) int64 {
	var dtMs int64
	switch {
	case tMs > 0 && slot.lastTMs > 0:
		dtMs = tMs - slot.lastTMs
	case slot.last >= 0 && frame > slot.last:
		dtMs = int64(math.Round(float64(frame-slot.last) * 1000 / t.fps))
	}
	if dtMs < 1 {
		return 1
	}
	return dtMs
}

func fixedSlotRole(role string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "atk", "attack", "attacker":
		return fixedSlotRoleAttack, true
	case "def", "defense", "defence", "defender":
		return fixedSlotRoleDefense, true
	default:
		return "", false
	}
}

func clampUnit(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func isFiniteScore(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
