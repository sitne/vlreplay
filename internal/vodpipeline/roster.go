package vodpipeline

// Roster normalization for merged windows.
//
// A multi-window run keeps every track each window's tracker issued. A
// per-window bound deletes the fragments the cross-window identity pass needs: it
// keeps ten players and drops an observation of every other ID with no kept
// player close to it, and a long window's tracker issues far more than ten IDs,
// because a marker lost for MaxAge frames starts a new one.
//
// The bound therefore runs exactly once, on the merged timeline: the ten players
// covering the most of both halves are kept and the observations of the rest are
// remapped onto the nearest kept player. The remap is role-independent, because
// the role is the side a player is on now and both teams flip it at the half; a
// per-side cap would drop half of a roster split by the swap.
//
// The agent labels are repaired once after that selection, because an impossible
// line-up (two players of one side with the same agent) is only visible on the
// final roster, and the repair consumes the unused templates one at a time.

import (
	"fmt"

	"github.com/sitne/vlreplay/internal/vodanalyze"
)

// finalizeMergedRoster is the single roster bound of a windowed run: it bounds
// the merged windows and repairs the labels the selection left duplicated. It
// runs on the merged timeline because a player's coverage is the sum over every
// window, and the repair runs once because it consumes a template each time.
func finalizeMergedRoster(analysis *vodanalyze.Analysis, windowed bool, halfStartMs int64) {
	if !windowed || analysis == nil || len(analysis.Frames) == 0 {
		return
	}
	profiles := analysis.Profiles
	frames, stats := vodanalyze.TrimMergedRoster(analysis.Frames, vodanalyze.DefaultMaxRoster, analysis.FPS, halfStartMs)
	analysis.Frames = frames
	if warnings := vodanalyze.RebalanceLabels(analysis.Frames, profiles); len(warnings) > 0 {
		analysis.Warnings = append(analysis.Warnings, warnings...)
	}
	if stats.RemappedObservations == 0 && stats.DroppedObservations == 0 {
		return
	}
	analysis.RosterStats = &stats
	analysis.Warnings = append(analysis.Warnings, fmt.Sprintf(
		"the roster bound kept %d players from %d track IDs: remapped %d observations to the nearest kept player; dropped %d observations with no kept player within the remap gate",
		stats.KeptPlayers, stats.TrackIDs, stats.RemappedObservations, stats.DroppedObservations))
}

// mergeWindowProfiles re-keys the per-window template scores with the unified
// track IDs, so the merged label repair scores a player with every window's
// evidence. Only IDs the window's frames still carry are kept, so a dropped ID
// reusing another window's ID string cannot mix its scores in.
func mergeWindowProfiles(parts []windowAnalysis, remap map[windowTrackID]string) vodanalyze.AgentProfiles {
	if len(parts) == 0 {
		return nil
	}
	profiles := make(vodanalyze.AgentProfiles, len(parts)*vodanalyze.DefaultMaxRoster)
	for _, part := range parts {
		present := make(map[string]bool, vodanalyze.DefaultMaxRoster)
		for _, frame := range part.analysis.Frames {
			for _, agent := range frame.Agents {
				present[agent.ID] = true
			}
		}
		for id, scores := range part.analysis.Profiles {
			if !present[id] {
				continue
			}
			key, ok := remap[windowTrackID{window: part.window.index, id: id}]
			if !ok {
				key = id
			}
			merged := profiles[key]
			if merged == nil {
				merged = make(map[string]float64, len(scores))
				profiles[key] = merged
			}
			for slug, score := range scores {
				if score > merged[slug] {
					merged[slug] = score
				}
			}
		}
	}
	return profiles
}
