package vodpipeline

// Roster normalization for merged windows.
//
// Analyze bounds every window to its own ten-player roster before the window is
// merged, so each window's observations are attributed against the ten players
// that window actually saw. That local bound is the reference the remap needs:
// a window's own roster is the only evidence of who its markers are.
//
// Merging the windows then renames the window-local IDs to one ID per player.
// When that identity check joins every window's roster, the merged analysis
// already holds the same ten players and the bound below has nothing to change.
// When a player was not joined (a label disagreement, or a boundary position
// outside the identity gate), the merged roster is larger than ten, and the
// bound chooses again: the ten players covering the most of both halves are
// kept and the observations of the rest are remapped onto the nearest kept
// player. A per-side cap would drop half of a roster split by the swap.
//
// The agent labels are repaired once after that selection, because an impossible
// line-up (two players of one side with the same agent) is only visible on the
// final roster, and the repair consumes the unused templates one at a time.

import (
	"fmt"

	"github.com/sitne/vlreplay/internal/vodanalyze"
)

// finalizeMergedRoster bounds the merged windows and repairs the labels the
// selection left duplicated. It runs on the merged timeline because a player's
// coverage is the sum over every window, and the label repair runs once because
// it consumes an unused template per reassignment.
func finalizeMergedRoster(analysis *vodanalyze.Analysis, merged bool, halfStartMs int64) {
	if !merged || analysis == nil || len(analysis.Frames) == 0 {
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
// evidence. Only the IDs a bound kept are carried: every tracker ID has a
// profile, including the ones the per-window bound dropped, and a dropped ID can
// reuse the string of a representative in another window. A window-local ID the
// identity check did not rename keeps its own key.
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
