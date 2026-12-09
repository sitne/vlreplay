package rounds

// HalftimeRound is the first round of the second half.
const HalftimeRound = OvertimeEntryScore + 1

// SideSwappedForRound reports whether roundNumber is played on the sides
// opposite round one: R13-R24 after halftime, then every other overtime round.
func SideSwappedForRound(roundNumber int) bool {
	switch {
	case roundNumber < HalftimeRound:
		return false
	case roundNumber <= 2*OvertimeEntryScore:
		return true
	default:
		return (roundNumber-(2*OvertimeEntryScore+1))%2 == 1
	}
}

// HalftimeStartMs returns where the second half starts: the StartMs of the
// first round whose Number is HalftimeRound. Number is the carried map score,
// so the split survives a range that starts mid-map; only the first half names
// the side a player started on, so both roster stages need this boundary.
func HalftimeStartMs(input []Round) (int64, bool) {
	for _, round := range input {
		if round.Number == HalftimeRound {
			return round.StartMs, true
		}
	}
	return 0, false
}
