package minimap

// agentMargin is the least NCC lead the winning agent needs over the runner-up
// before the detector commits the label. Broadcast portraits are 11-13 px, so
// two visually close agents (the real VOD confused Yoru with Omen) often differ
// by a couple of NCC points; naming the apparent winner there is a coin flip
// that then outvotes the right label for the rest of the track. Refusing the
// label hands the decision to the tracker's temporal majority instead.
const agentMargin = 0.05

// agentScore is one template's best correlation at a marker.
type agentScore struct {
	slug  string
	score float64
}

// decideAgent returns the best-scoring slug and its score. The slug is empty
// when no template matched or when the winner's lead is below margin, which is
// how an ambiguous frame stays unlabelled rather than guessing.
func decideAgent(scores []agentScore, margin float64) (string, float64) {
	best := -1.0
	second := -1.0
	bestSlug := ""
	for _, s := range scores {
		switch {
		case s.score > best:
			second = best
			best = s.score
			bestSlug = s.slug
		case s.score > second:
			second = s.score
		}
	}
	if bestSlug == "" || best < 0 {
		return "", best
	}
	if second >= 0 && best-second < margin {
		return "", best
	}
	return bestSlug, best
}

// agentScoreMap exposes every valid per-template score on the candidate so a
// later roster check can re-match a label the line-up proves impossible without
// re-running the frame.
func agentScoreMap(scores []agentScore) map[string]float64 {
	out := make(map[string]float64, len(scores))
	for _, s := range scores {
		if s.score >= 0 {
			out[s.slug] = s.score
		}
	}
	return out
}
