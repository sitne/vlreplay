package replay

import "strings"

// LocalizeSwingDescription translates the two English swing templates the v2t
// analytics producer emits — "{killer} eliminated {victim}" and "Spike
// planted" — into Japanese, porting localizeSwingDescription in
// src/lib/analyticsText.ts. Translating at the view layer keeps the stored
// analytics unchanged for other tools.
//
// Player names may contain spaces and parentheses, so the split is anchored on
// the literal template words instead of whitespace. Anything that does not
// match a known template is returned trimmed and otherwise untouched.
func LocalizeSwingDescription(description string) string {
	text := strings.TrimSpace(description)
	if text == "" {
		return ""
	}
	if text == "Spike planted" {
		return "スパイク設置"
	}
	// The template's first group is greedy in the JavaScript original, so the
	// last " eliminated " that leaves a non-empty victim wins.
	const separator = " eliminated "
	if i := strings.LastIndex(text, separator); i > 0 {
		killer := strings.TrimSpace(text[:i])
		victim := strings.TrimSpace(text[i+len(separator):])
		if killer != "" && victim != "" {
			return killer + " が " + victim + " を倒した"
		}
	}
	return text
}

// FormationMeta is the subset of Classification that FormatFormationLegend
// reads, mirroring FormationMeta in src/lib/analyticsText.ts. The raw
// formations are carried for callers that already have them; the legend itself
// only uses the lane order and the shape tags.
type FormationMeta struct {
	AtkFormation   string
	DefFormation   string
	FormationLanes string
	AtkShape       string
	DefShape       string
}

// DefaultFormationLanes is the lane order documented when the producer did not
// record its own: v2t's default A・Mid・B.
const DefaultFormationLanes = "A・Mid・B"

// FormatFormationLegend explains the raw "5-0-0 vs 2-1-2" formation summary,
// porting formatFormationLegend in src/lib/analyticsText.ts.
//
// Lane order comes from the producer (formationLanes, e.g. "A-Mid-B"); when
// absent, DefaultFormationLanes is documented instead. ATK/DEF shape tags are
// appended only when the producer recorded a real value.
func FormatFormationLegend(meta FormationMeta) string {
	lanes := strings.TrimSpace(meta.FormationLanes)
	laneOrder := DefaultFormationLanes
	if lanes != "" {
		laneOrder = strings.ReplaceAll(lanes, "-", "・")
	}
	return "隊形 = レーン別人数（" + laneOrder + " の順）" +
		shapeSuffix("攻め形", meta.AtkShape) +
		shapeSuffix("守り形", meta.DefShape)
}

// shapeSuffix renders " · <label>: <value>" for a recorded shape tag, skipping
// blank and "unknown" values like shapeSuffix in analyticsText.ts.
func shapeSuffix(label, value string) string {
	text := strings.TrimSpace(value)
	if text == "" || strings.EqualFold(text, "unknown") {
		return ""
	}
	return " · " + label + ": " + text
}

// LocalizedSwing is one key swing ready to render in the coaching drawer: its
// timestamp, the attacker win-probability change and the Japanese text.
type LocalizedSwing struct {
	// T is the swing's timestamp in round-local milliseconds, as the analytics
	// companion stores it; add Extras.RoundTimeOffsets for the global timeline.
	T int64
	// DeltaWinProb is the attacker win-probability change; positive means the
	// play helped the attackers.
	DeltaWinProb float64
	// Text is KeySwing.Description passed through LocalizeSwingDescription.
	Text string
}

// LocalizedSwings returns the key swings of the given 1-based analytics round
// number with their descriptions localized, in producer order. It returns nil
// when the round or the analytics companion is missing, matching the drawer's
// empty "no analytics attached" state.
func (e *Extras) LocalizedSwings(roundNum int) []LocalizedSwing {
	round := e.AnalyticsRound(roundNum)
	if round == nil {
		return nil
	}
	swings := make([]LocalizedSwing, 0, len(round.KeySwings))
	for _, swing := range round.KeySwings {
		swings = append(swings, LocalizedSwing{
			T:            swing.T,
			DeltaWinProb: swing.DeltaWinProb,
			Text:         LocalizeSwingDescription(swing.Description),
		})
	}
	return swings
}
