package vodreplay

// Start-team inference across the half-time side swap.
//
// The marker role is the side a player is on now, so the second half names the
// opposite side. The bundle's startTeam means the side the player started round
// one on, which only the first half can name; a player first seen after the swap
// is named by inverting the role they already show.

import (
	"math"

	"github.com/sitne/vlreplay/internal/rounds"
)

// startTeamCutoffMs returns the first frame of the second half, or math.MaxInt64
// when no second half is known. Zero is a real boundary for a range that begins
// at the half.
func startTeamCutoffMs(input []rounds.Round) int64 {
	if halfStartMs, ok := rounds.HalftimeStartMs(input); ok {
		return halfStartMs
	}
	if len(input) > 0 && input[0].Number > rounds.HalftimeRound {
		// The range begins after the half, so every observation is post-swap.
		return math.MinInt64
	}
	return math.MaxInt64
}

// oppositeStartTeam flips the side a post-swap marker role reports.
func oppositeStartTeam(team string) string {
	switch team {
	case "attacker":
		return "defender"
	case "defender":
		return "attacker"
	default:
		return ""
	}
}
