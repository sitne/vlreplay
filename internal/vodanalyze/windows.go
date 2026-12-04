package vodanalyze

// Roster helpers for callers that stitch several Analyze windows.
//
// Analyze bounds a window's roster unless Options.MaxRoster is negative, which a
// merging caller sets so the identity pass sees every track. TrimRoster applies
// the bound once, on the merged frames; RebalanceLabels repairs the labels. The
// cross-window identity check uses the normalised radius below.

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
