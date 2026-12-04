package vodanalyze

// Roster helpers for callers that stitch several Analyze windows.
//
// Analyze bounds one window's roster by default. A caller that merges windows
// has to unbind them (Options.MaxRoster < 0) and bound the merged frames once,
// because a per-window bound keeps ten representatives in every window for the
// same ten players. The cross-window identity check also needs the normalised
// radius the tracker and the remap already agree on.

// TrimRoster applies the roster bound to frames an analysis left unbounded.
func TrimRoster(frames []Frame, maxRoster int, fps float64) ([]Frame, RosterStats) {
	return trimRoster(frames, maxRoster, fps)
}

// TrackGate is the normalised association radius at fps: the tracker measures
// marker displacement against it and the roster remap attributes observations
// with it.
func TrackGate(fps float64) float64 {
	return rosterRemapGate(fps)
}
