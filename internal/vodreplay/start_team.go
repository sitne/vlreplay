package vodreplay

import (
	"sort"

	"github.com/sitne/vlreplay/internal/rounds"
)

// Sides swap at halftime and on every overtime round, so a frame's marker role
// names the side its player started round one on only after undoing the swap of
// the round that contains the frame.
type roundSideWindow struct {
	startMs int64
	endMs   int64
	swapped bool
}

func roundSideWindows(input []rounds.Round) []roundSideWindow {
	ordered := make([]rounds.Round, len(input))
	copy(ordered, input)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].StartMs < ordered[j].StartMs })
	out := make([]roundSideWindow, 0, len(ordered))
	for i, rd := range ordered {
		number := rd.Number
		if number <= 0 {
			number = i + 1
		}
		out = append(out, roundSideWindow{
			startMs: rd.StartMs,
			endMs:   rd.EndMs,
			swapped: rounds.SideSwappedForRound(number),
		})
	}
	return out
}

func startTeamSideAt(role string, tMs int64, windows []roundSideWindow) string {
	side := startTeamOf(role)
	if side == "" || len(windows) == 0 {
		return side
	}
	swapped := windows[0].swapped
	for i := range windows {
		if tMs < windows[i].startMs {
			break
		}
		swapped = windows[i].swapped
		if tMs <= windows[i].endMs {
			break
		}
	}
	if swapped {
		return oppositeStartTeam(side)
	}
	return side
}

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
