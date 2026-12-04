package vodpipeline

// Cross-window track identity.
//
// Every window runs its own tracker, so one player gets a fresh a1..aN ID in
// each window and the same ID string names different players from one window to
// the next. Concatenating the per-window frames would therefore give one bundle
// slot per name, mix one player's positions with another's, and (when the
// per-window roster kept different IDs) overflow vodreplay's ten slots. The
// frames of one player must be renamed to a single representative before the
// roster bound runs.
//
// Two window-local tracks can only be that player when the game rules allow it:
// same role, the agent labels agree or one is unknown, the later track starts in
// a later window instead of overlapping, and the player's last position in the
// earlier window is within the tracker gate of its first position in the later
// one. The earliest ID of a cluster is its representative; a representative
// string another cluster already took gets a numeric suffix so every player
// keeps a unique bundle subject.

import (
	"fmt"
	"math"
	"strings"

	"github.com/sitne/vlreplay/internal/vodanalyze"
)

// windowTrackID keys a track ID by the window whose tracker issued it. The
// window is part of the identity because each tracker restarts at a1.
type windowTrackID struct {
	window int
	id     string
}

// windowTrack is one window-local track plus the global-clock evidence the
// cross-window identity check compares.
type windowTrack struct {
	key          windowTrackID
	order        int
	role         string
	agent        string
	firstMs      int64
	lastMs       int64
	firstX       float64
	firstY       float64
	lastX        float64
	lastY        float64
	observations int
	roleVotes    map[string]int
	agentVotes   map[string]int
}

// windowTrackCluster is the set of window-local tracks that must be one player:
// same role and agent (or an unknown label), successive windows, and a boundary
// position inside the gate.
type windowTrackCluster struct {
	rep        string
	role       string
	agent      string
	order      int
	lastWindow int
	lastMs     int64
	lastX      float64
	lastY      float64
	members    []windowTrackID
}

// unifyWindowTracks renames merged window frames to one track ID per player.
// merged must hold the parts concatenated in order by mergeWindowAnalyses; the
// caller passes parts separately because the window a frame came from is not
// recoverable from the merged timeline alone.
func unifyWindowTracks(parts []windowAnalysis, merged *vodanalyze.Analysis, rangeStart float64) {
	if merged == nil || len(parts) < 2 {
		return
	}
	tracks := collectWindowTracks(parts, rangeStart)
	if len(tracks) == 0 {
		return
	}
	clusters := clusterWindowTracks(tracks, windowTrackGate(parts))
	remap := windowTrackRepresentatives(clusters)

	frameIndex := 0
	for _, part := range parts {
		for range part.analysis.Frames {
			if frameIndex >= len(merged.Frames) {
				return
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
}

// collectWindowTracks folds every window's frames back into one summary per
// (window, ID), in first-observation order.
func collectWindowTracks(parts []windowAnalysis, rangeStart float64) []*windowTrack {
	tracks := make([]*windowTrack, 0, len(parts)*vodanalyze.DefaultMaxRoster)
	byKey := make(map[windowTrackID]*windowTrack, cap(tracks))
	for _, part := range parts {
		offset := part.window.offsetMs(rangeStart)
		for _, frame := range part.analysis.Frames {
			tMs := frame.TMs + offset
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
						roleVotes:  make(map[string]int, 2),
						agentVotes: make(map[string]int, 2),
					}
					byKey[key] = track
					tracks = append(tracks, track)
				}
				track.lastMs = tMs
				track.lastX, track.lastY = agent.X, agent.Y
				track.observations++
				if role := strings.TrimSpace(agent.Role); role != "" {
					track.roleVotes[role]++
					track.role = majorityRosterLabel(track.roleVotes, track.role)
				}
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
// a tie and breaking a tie between other labels lexicographically, so the
// identity check never depends on map iteration order.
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

// clusterWindowTracks joins tracks that the game rules and the boundary
// position prove to be the same player, and leaves everything else as its own
// player. A track only joins a cluster whose last member is in an earlier
// window: overlapping tracks inside one window are two players, and the
// per-window roster already merges non-overlapping fragments there.
func clusterWindowTracks(tracks []*windowTrack, gate float64) []*windowTrackCluster {
	clusters := make([]*windowTrackCluster, 0, len(tracks))
	for _, track := range tracks {
		var (
			best     *windowTrackCluster
			bestDist = math.Inf(1)
		)
		for _, cluster := range clusters {
			if cluster.role != track.role {
				continue
			}
			if track.key.window <= cluster.lastWindow {
				continue
			}
			if track.firstMs <= cluster.lastMs {
				continue
			}
			if cluster.agent != "" && track.agent != "" && cluster.agent != track.agent {
				continue
			}
			dist := math.Hypot(track.firstX-cluster.lastX, track.firstY-cluster.lastY)
			if dist > gate {
				continue
			}
			better := best == nil
			if !better {
				switch {
				case dist < bestDist:
					better = true
				case dist == bestDist && cluster.lastMs > best.lastMs:
					better = true
				case dist == bestDist && cluster.lastMs == best.lastMs && cluster.order < best.order:
					better = true
				}
			}
			if better {
				best, bestDist = cluster, dist
			}
		}
		if best == nil {
			clusters = append(clusters, &windowTrackCluster{
				rep:        track.key.id,
				role:       track.role,
				agent:      track.agent,
				order:      track.order,
				lastWindow: track.key.window,
				lastMs:     track.lastMs,
				lastX:      track.lastX,
				lastY:      track.lastY,
				members:    []windowTrackID{track.key},
			})
			continue
		}
		best.members = append(best.members, track.key)
		best.lastWindow = track.key.window
		best.lastMs = track.lastMs
		best.lastX, best.lastY = track.lastX, track.lastY
		if best.agent == "" {
			best.agent = track.agent
		}
	}
	return clusters
}

// windowTrackRepresentatives resolves every window-local ID to its cluster's
// representative. Clusters are visited in first-seen order, so the earliest
// appearance keeps the plain ID; a later player that happens to have started at
// the same string gets a suffix instead of sharing a bundle slot.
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

// freeTrackID returns a unique subject for a representative string another
// cluster already took.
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

// applyMergedRoster bounds the merged windows once. A per-window bound keeps ten
// representatives in every window, and a player whose representative differs
// between windows is handed to vodreplay as two players, which is what overflowed
// the ten-slot bundle.
func applyMergedRoster(analysis *vodanalyze.Analysis, deferRoster bool) {
	if !deferRoster || analysis == nil || len(analysis.Frames) == 0 {
		return
	}
	frames, stats := vodanalyze.TrimRoster(analysis.Frames, vodanalyze.DefaultMaxRoster, analysis.FPS)
	analysis.Frames = frames
	if stats.RemappedObservations == 0 && stats.DroppedObservations == 0 {
		return
	}
	analysis.RosterStats = &stats
	analysis.Warnings = append(analysis.Warnings, fmt.Sprintf(
		"the roster bound kept %d players from %d track IDs: remapped %d observations to the nearest kept same-role player; dropped %d observations with no kept player within the remap gate",
		stats.KeptPlayers, stats.TrackIDs, stats.RemappedObservations, stats.DroppedObservations))
}
