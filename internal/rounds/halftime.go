package rounds

// HalftimeRound is the first round of the second half in regulation.
const HalftimeRound = 13

// HalftimeStartMs returns where the second half starts on the observation clock:
// the start of the first round whose Number is HalftimeRound. Number is the map
// score carried into the round, so the split survives a range that starts in
// the middle of the map. The marker role is the side a player is on now; only
// the first half names the side they started on, so both roster stages need this
// same boundary.
func HalftimeStartMs(input []Round) (int64, bool) {
	for _, round := range input {
		if round.Number == HalftimeRound {
			return round.StartMs, true
		}
	}
	return 0, false
}
