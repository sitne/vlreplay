package rounds

import "strings"

type VLRRoundTruth struct {
	Number     int
	WinnerSide string
	Outcome    string
}

func AlignWithVLR(estimated []Round, truth []VLRRoundTruth) []Round {
	if len(estimated) == 0 || len(truth) == 0 {
		return estimated
	}
	byNumber := make(map[int]VLRRoundTruth, len(truth))
	for _, item := range truth {
		if item.Number > 0 {
			byNumber[item.Number] = item
		}
	}
	if len(byNumber) == 0 {
		return estimated
	}
	offset := vlrAlignmentOffset(estimated, byNumber)
	aligned := make([]Round, len(estimated))
	copy(aligned, estimated)
	for index := range aligned {
		current := &aligned[index]
		number := current.Number + offset
		if current.Number <= 0 {
			if total := current.ScoreAtk + current.ScoreDef; total > 0 {
				number = total
			}
		}
		item, ok := byNumber[number]
		if !ok {
			continue
		}
		current.Number = item.Number
		if winner := vlrWinnerFromSide(item.WinnerSide); winner != "" {
			current.Winner = winner
		}
		if item.Outcome != "" {
			current.Result = item.Outcome
		}
	}
	return aligned
}

func vlrAlignmentOffset(estimated []Round, byNumber map[int]VLRRoundTruth) int {
	counts := make(map[int]int, len(estimated))
	for _, current := range estimated {
		total := current.ScoreAtk + current.ScoreDef
		if total <= 0 {
			continue
		}
		if _, ok := byNumber[total]; !ok {
			continue
		}
		counts[total-current.Number]++
	}
	best, bestCount := 0, 0
	for offset, count := range counts {
		if count > bestCount || (count == bestCount && vlrAbs(offset) < vlrAbs(best)) {
			best, bestCount = offset, count
		}
	}
	return best
}

func vlrWinnerFromSide(side string) string {
	switch strings.ToLower(strings.TrimSpace(side)) {
	case "attacker", "atk", "t":
		return WinnerAtk
	case "defender", "def", "ct":
		return WinnerDef
	}
	return ""
}

func vlrAbs(value int) int {
	if value < 0 {
		return -value
	}
	return value
}
