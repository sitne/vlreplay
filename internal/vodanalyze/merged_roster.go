package vodanalyze

// Roster bound for merged analyses that cross the half-time side swap.
//
// The marker role is the side a player is on now, so both teams flip at the
// half. A per-side cap then sees one player on two sides and can drop half of a
// split roster, and a role-filtered remap cannot place the other half's
// observations. This bound keeps the ten strongest players across both halves
// and leaves the start side to the first-half vote.

import (
	"sort"
	"strings"
)

// TrimMergedRoster applies the roster bound to merged frames that cross the
// half-time side swap. halfStartMs is the first frame of the second half; a
// negative value splits the observed range at its midpoint.
func TrimMergedRoster(frames []Frame, maxRoster int, fps float64, halfStartMs int64) ([]Frame, RosterStats) {
	if halfStartMs < 0 {
		halfStartMs = framesMidpointMs(frames)
	}
	return trimRosterWith(frames, maxRoster, fps, true, halfStartMs)
}

// framesMidpointMs splits a range with no known half boundary in the middle of
// its observed clock.
func framesMidpointMs(frames []Frame) int64 {
	if len(frames) == 0 {
		return 0
	}
	first, last := frames[0].TMs, frames[len(frames)-1].TMs
	if last <= first {
		return first + 1
	}
	return first + (last-first)/2
}

// rosterHalfCoverage is one player's coverage on each side of the half
// boundary, in round slots.
type rosterHalfCoverage struct {
	first  map[int]struct{}
	second map[int]struct{}
}

// evidence adds the half each player spans, so a player tracked through both
// halves outranks an ID that only one half produced.
func (c *rosterHalfCoverage) evidence() int64 {
	if c == nil {
		return 0
	}
	first, second := int64(len(c.first)), int64(len(c.second))
	return first + second + min(first, second)
}

// mergedRosterCoverage counts each player's distinct round slots before and
// after halfStartMs, so one dense round weighs one slot per half.
func mergedRosterCoverage(frames []Frame, players []*rosterPlayer, slotFrames int, halfStartMs int64) map[string]*rosterHalfCoverage {
	playerOf := make(map[string]*rosterPlayer, len(players)*2)
	for _, player := range players {
		for _, id := range player.members {
			playerOf[id] = player
		}
	}
	coverage := make(map[string]*rosterHalfCoverage, len(players))
	for fi, frame := range frames {
		second := frame.TMs >= halfStartMs
		slot := fi / slotFrames
		for _, agent := range frame.Agents {
			player := playerOf[strings.TrimSpace(agent.ID)]
			if player == nil {
				continue
			}
			c := coverage[player.rep]
			if c == nil {
				c = &rosterHalfCoverage{
					first:  make(map[int]struct{}, 8),
					second: make(map[int]struct{}, 8),
				}
				coverage[player.rep] = c
			}
			if second {
				c.second[slot] = struct{}{}
			} else {
				c.first[slot] = struct{}{}
			}
		}
	}
	return coverage
}

// selectMergedRosterPlayers keeps the strongest maxRoster players without a
// per-side cap, because the cap is what dropped one half of a split roster.
func selectMergedRosterPlayers(players []*rosterPlayer, maxRoster int, coverage map[string]*rosterHalfCoverage) []*rosterPlayer {
	ranked := make([]*rosterPlayer, len(players))
	copy(ranked, players)
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
		ea, eb := coverage[a.rep].evidence(), coverage[b.rep].evidence()
		if ea != eb {
			return ea > eb
		}
		if a.frames != b.frames {
			return a.frames > b.frames
		}
		if a.score != b.score {
			return a.score > b.score
		}
		if a.order != b.order {
			return a.order < b.order
		}
		return a.rep < b.rep
	})
	if len(ranked) > maxRoster {
		ranked = ranked[:maxRoster]
	}
	return ranked
}
