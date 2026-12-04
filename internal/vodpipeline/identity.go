package vodpipeline

// Cross-window track identity.
//
// Every window runs its own tracker, so one player gets a fresh a1..aN ID in
// each window and the same ID string names different players in the next. The
// frames of one player must be renamed to one ID before the roster bound runs. A
// track joins a cluster of an earlier window when the later track starts after
// the earlier one ends and the boundary positions are within the tracker gate.
// The role is not a condition: the marker colour is the side the player is on
// now, so both teams flip it at the half and requiring it would split a player.
// The agent label is evidence, not a condition, because each window labels
// independently; agreeing labels discount the distance, disagreeing ones add.
// The distance is evidence only with an observation inside each boundary window:
// a death next to the edge leaves none there, so the label alone can join then.

import (
	"fmt"
	"math"
	"strings"

	"github.com/sitne/vlreplay/internal/vodanalyze"
)

// clusterAgentBonusFraction is how much of the gate a matching agent label buys.
const clusterAgentBonusFraction = 0.2

// clusterAgentMismatchFraction prices a known, different label below the gate.
const clusterAgentMismatchFraction = 0.5

// boundaryWindowSeconds is how close to a window edge an observation places the
// player at that edge; boundaryTailMs is the same in the analysis clock.
const (
	boundaryWindowSeconds = 30.0
	boundaryTailMs        = int64(boundaryWindowSeconds * 1000)
)

// windowTrackID keys a track ID by the window whose tracker issued it: every
// tracker restarts at a1.
type windowTrackID struct {
	window int
	id     string
}

// windowTrack is one window-local track with the boundary evidence compared.
type windowTrack struct {
	key     windowTrackID
	order   int
	agent   string
	firstMs int64
	lastMs  int64
	firstX  float64
	firstY  float64
	lastX   float64
	lastY   float64
	// firstFresh and lastFresh are false when the first observation is more than
	// boundaryWindowSeconds into the window, or the last that far before its end.
	firstFresh bool
	lastFresh  bool
	agentVotes map[string]int
}

// windowTrackCluster is the set of window-local tracks joined into one player,
// with the boundary position and majority label of its latest window.
type windowTrackCluster struct {
	rep        string
	agent      string
	agentVotes map[string]int
	order      int
	lastWindow int
	lastMs     int64
	lastX      float64
	lastY      float64
	lastFresh  bool
	members    []windowTrackID
}

// unifyWindowTracks renames merged window frames to one track ID per player and
// returns the rename so a caller can carry per-track evidence across it. merged
// must hold the parts concatenated in order: a frame's window is not recoverable.
func unifyWindowTracks(parts []windowAnalysis, merged *vodanalyze.Analysis, rangeStart float64) map[windowTrackID]string {
	if merged == nil || len(parts) < 2 {
		return nil
	}
	tracks := collectWindowTracks(parts, rangeStart)
	if len(tracks) == 0 {
		return nil
	}
	clusters := clusterWindowTracks(tracks, windowTrackGate(parts))
	remap := windowTrackRepresentatives(clusters)

	frameIndex := 0
	for _, part := range parts {
		for range part.analysis.Frames {
			if frameIndex >= len(merged.Frames) {
				return remap
			}
			agents := merged.Frames[frameIndex].Agents
			if len(agents) > 0 {
				copied := make([]vodanalyze.TrackedAgent, len(agents))
				for i, agent := range agents {
					if rep, ok := remap[windowTrackID{window: part.window.index, id: strings.TrimSpace(agent.ID)}]; ok {
						agent.ID = rep
					}
					copied[i] = agent
				}
				merged.Frames[frameIndex].Agents = copied
			}
			frameIndex++
		}
	}
	return remap
}

// collectWindowTracks folds every window's frames back into one summary per
// (window, ID), in first-observation order.
func collectWindowTracks(parts []windowAnalysis, rangeStart float64) []*windowTrack {
	tracks := make([]*windowTrack, 0, len(parts)*vodanalyze.DefaultMaxRoster)
	byKey := make(map[windowTrackID]*windowTrack, cap(tracks))
	for _, part := range parts {
		start := part.window.offsetMs(rangeStart)
		end := int64(math.Round((part.window.endSec - rangeStart) * 1000))
		for _, frame := range part.analysis.Frames {
			tMs := frame.TMs + start
			for _, agent := range frame.Agents {
				id := strings.TrimSpace(agent.ID)
				if id == "" {
					continue
				}
				key := windowTrackID{window: part.window.index, id: id}
				track := byKey[key]
				if track == nil {
					track = &windowTrack{
						key:        key,
						order:      len(tracks),
						firstMs:    tMs,
						lastMs:     tMs,
						firstX:     agent.X,
						firstY:     agent.Y,
						firstFresh: tMs <= start+boundaryTailMs,
						agentVotes: make(map[string]int, 2),
					}
					byKey[key] = track
					tracks = append(tracks, track)
				}
				track.lastMs = tMs
				track.lastX, track.lastY = agent.X, agent.Y
				track.lastFresh = tMs >= end-boundaryTailMs
				if slug := strings.TrimSpace(agent.Agent); slug != "" {
					track.agentVotes[slug]++
					track.agent = majorityRosterLabel(track.agentVotes, track.agent)
				}
			}
		}
	}
	return tracks
}

// majorityRosterLabel returns the most-voted label, keeping the current label on
// a tie and breaking other ties lexicographically, so map order never decides.
func majorityRosterLabel(votes map[string]int, current string) string {
	best := current
	bestCount := votes[current]
	for label, count := range votes {
		if label == current {
			continue
		}
		if count > bestCount {
			best, bestCount = label, count
			continue
		}
		if count == bestCount && best != current && label < best {
			best = label
		}
	}
	return best
}

// newWindowCluster starts a cluster from one track and its label.
func newWindowCluster(track *windowTrack) *windowTrackCluster {
	cluster := &windowTrackCluster{
		rep:        track.key.id,
		agent:      track.agent,
		agentVotes: make(map[string]int, 2),
		order:      track.order,
		lastWindow: track.key.window,
		lastMs:     track.lastMs,
		lastX:      track.lastX,
		lastY:      track.lastY,
		lastFresh:  track.lastFresh,
		members:    []windowTrackID{track.key},
	}
	cluster.voteAgent(track)
	return cluster
}

// voteAgent counts one window's label and adopts the majority, so a disagreement
// between windows changes the label without splitting the player.
func (c *windowTrackCluster) voteAgent(track *windowTrack) {
	if track.agent == "" {
		return
	}
	c.agentVotes[track.agent]++
	c.agent = majorityRosterLabel(c.agentVotes, c.agent)
}

// clusterWindowTracks joins tracks that the boundary evidence allows to be the
// same player, and leaves the rest as their own. A track only joins a cluster
// from an earlier window: overlapping tracks inside one window are two players.
func clusterWindowTracks(tracks []*windowTrack, gate float64) []*windowTrackCluster {
	clusters := make([]*windowTrackCluster, 0, len(tracks))
	agentBonus := gate * clusterAgentBonusFraction
	agentPenalty := gate * clusterAgentMismatchFraction
	for _, track := range tracks {
		var (
			best     *windowTrackCluster
			bestCost = math.Inf(1)
			bestGap  int64
		)
		for _, cluster := range clusters {
			if track.key.window <= cluster.lastWindow || track.firstMs <= cluster.lastMs {
				continue
			}
			// A position is boundary evidence only when observed inside the window
			// at the edge; without one the label decides, across the next window.
			placed := cluster.lastFresh && track.firstFresh
			dist := math.Hypot(track.firstX-cluster.lastX, track.firstY-cluster.lastY)
			if placed && dist > gate {
				continue
			}
			if !placed && (track.key.window != cluster.lastWindow+1 || cluster.agent == "" || track.agent != cluster.agent) {
				continue
			}
			// Inside the gate the label only moves the cost: labels are guesses.
			cost := dist
			if cluster.agent != "" && track.agent != "" {
				if cluster.agent == track.agent {
					cost -= agentBonus
				} else {
					cost += agentPenalty
				}
			}
			// Distance first, then the closer boundary, then creation order.
			gap := track.firstMs - cluster.lastMs
			better := false
			switch {
			case best == nil:
				better = true
			case cost < bestCost:
				better = true
			case cost == bestCost && gap < bestGap:
				better = true
			case cost == bestCost && gap == bestGap && cluster.order < best.order:
				better = true
			}
			if better {
				best, bestCost, bestGap = cluster, cost, gap
			}
		}
		if best == nil {
			clusters = append(clusters, newWindowCluster(track))
			continue
		}
		best.members = append(best.members, track.key)
		best.lastWindow = track.key.window
		best.lastMs = track.lastMs
		best.lastX, best.lastY = track.lastX, track.lastY
		best.lastFresh = track.lastFresh
		best.voteAgent(track)
	}
	return clusters
}

// windowTrackRepresentatives resolves every window-local ID to its cluster's
// representative: the earliest appearance keeps the plain ID, a later player
// starting at the same string gets a suffix instead of sharing a slot.
func windowTrackRepresentatives(clusters []*windowTrackCluster) map[windowTrackID]string {
	reserved := make(map[string]bool, len(clusters))
	for _, cluster := range clusters {
		reserved[cluster.rep] = true
	}
	used := make(map[string]bool, len(clusters))
	remap := make(map[windowTrackID]string, len(clusters))
	for _, cluster := range clusters {
		rep := cluster.rep
		if used[rep] {
			rep = freeTrackID(rep, used, reserved)
		}
		used[rep] = true
		for _, member := range cluster.members {
			remap[member] = rep
		}
	}
	return remap
}

// freeTrackID returns a unique subject for a string another cluster took.
func freeTrackID(base string, used, reserved map[string]bool) string {
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d", base, n)
		if !used[candidate] && !reserved[candidate] {
			return candidate
		}
	}
}

// windowTrackGate is the normalised boundary radius: the lowest window rate is
// used because a sparser window samples fewer positions and its gate is wider.
func windowTrackGate(parts []windowAnalysis) float64 {
	fps := 0.0
	for _, part := range parts {
		rate := part.analysis.FPS
		if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
			continue
		}
		if fps == 0 || rate < fps {
			fps = rate
		}
	}
	return vodanalyze.TrackGate(fps)
}
