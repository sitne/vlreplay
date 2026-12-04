package vodanalyze

// Roster helpers for callers that stitch several Analyze windows.
//
// Analyze bounds every window's roster on its own, so a caller that merges
// windows only has to unify the track IDs and re-apply the bound when the merged
// roster still holds more than ten players. TrimRoster and RebalanceLabels do
// that; the cross-window identity check uses the normalised radius below.

// TrimRoster applies the roster bound to frames a caller merged from several
// analyses.
func TrimRoster(frames []Frame, maxRoster int, fps float64) ([]Frame, RosterStats) {
	return trimRoster(frames, maxRoster, fps)
}

// TrackGate is the normalised association radius at fps: the tracker measures
// marker displacement against it and the roster remap attributes observations
// with it.
func TrackGate(fps float64) float64 {
	return rosterRemapGate(fps)
}
