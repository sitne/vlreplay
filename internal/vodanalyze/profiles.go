package vodanalyze

// Template-score evidence for callers that merge analyses.
//
// The detector reports the winning template per frame and discards the scores
// of the others, so a frame cannot say why one agent name beat another. The
// tracker keeps the best score every template reached on each track, and that
// table is the only evidence that can turn a duplicated agent name into the
// template the marker actually matched better. Analyze bounds and relabels one
// window on its own; a caller that merges windows has to relabel the merged
// roster, so the table travels with the Analysis.

// AgentProfiles keeps, for every track ID, the best score each agent template
// reached on that track.
type AgentProfiles map[string]map[string]float64

// RebalanceLabels applies the impossible-line-up repair to frames a caller
// merged from several analyses. It is the same one-pass rule Analyze applies
// inside one window: an agent is picked at most once per side, an occurrence
// that duplicates a label already in use is re-matched against the templates
// that side has not used, and it is renamed only when one of them scored higher
// than the label it carries. The returned warnings name every reassignment and
// every duplicate the evidence could not justify.
func RebalanceLabels(frames []Frame, profiles AgentProfiles) []string {
	warnings, _ := rebalanceAgentLabels(frames, agentProfiles(profiles))
	return warnings
}
