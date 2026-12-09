package watchparty

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/scouting"
)

// WatchPartyRef links a playbook pattern (or round) to a synced coach/analyst commentary segment.
type WatchPartyRef struct {
	RoundNum            int     `json:"round_num"`
	Streamer            string  `json:"streamer"`
	Language            string  `json:"language"`
	Topic               string  `json:"topic"`
	TacticalProb        float64 `json:"tactical_prob"`
	IsExtendedBreakdown bool    `json:"is_extended_breakdown,omitempty"`
	DeepLinkURL         string  `json:"deep_link_url"`
}

// EnrichedPlaybook wraps a canonical scouting.Playbook (v1) without breaking its strict schema,
// attaching Decision 1 tactical tag aggregations and synced watch-party commentary references.
type EnrichedPlaybook struct {
	Base               *scouting.Playbook         `json:"base"`
	AttackStyleCounts  map[string]int             `json:"attack_style_counts,omitempty"`
	DefenseStyleCounts map[string]int             `json:"defense_style_counts,omitempty"`
	PatternRefs        map[string][]WatchPartyRef `json:"pattern_refs,omitempty"` // keyed by PlaybookPattern.Name
	TopHighlights      []WatchPartyRef            `json:"top_highlights,omitempty"`
}

// EnrichPlaybook merges Decision 1 round tags and synced watch-party commentary into a scouting.Playbook.
func EnrichPlaybook(pb *scouting.Playbook, roundIdx *RoundIndex, tracks []*TrackIndex) *EnrichedPlaybook {
	ep := &EnrichedPlaybook{
		Base:               pb,
		AttackStyleCounts:  map[string]int{},
		DefenseStyleCounts: map[string]int{},
		PatternRefs:        map[string][]WatchPartyRef{},
	}

	if roundIdx != nil {
		for _, r := range roundIdx.Rounds {
			if r.AttackStyle != "" {
				ep.AttackStyleCounts[r.AttackStyle]++
			}
			if r.DefenseStyle != "" {
				ep.DefenseStyleCounts[r.DefenseStyle]++
			}
		}
	}

	// Index synced watch-party segments by round number.
	byRound := map[int][]WatchPartyRef{}
	var allRefs []WatchPartyRef
	for _, t := range tracks {
		for _, s := range t.Segments {
			if s.DowntimeProb >= 0.65 || s.Topic == "downtime" {
				continue
			}
			ref := WatchPartyRef{
				RoundNum:            s.RoundNum,
				Streamer:            t.Streamer,
				Language:            t.Language,
				Topic:               s.Topic,
				TacticalProb:        s.TacticalProb,
				IsExtendedBreakdown: s.IsExtendedBreakdown,
				DeepLinkURL:         s.DeepLinkURL,
			}
			allRefs = append(allRefs, ref)
			if s.RoundNum > 0 {
				byRound[s.RoundNum] = append(byRound[s.RoundNum], ref)
			}
		}
	}

	if pb != nil {
		for _, pat := range pb.Patterns {
			var refs []WatchPartyRef
			for _, rn := range pat.Rounds {
				refs = append(refs, byRound[rn]...)
			}
			sort.Slice(refs, func(i, j int) bool {
				if refs[i].IsExtendedBreakdown != refs[j].IsExtendedBreakdown {
					return refs[i].IsExtendedBreakdown
				}
				return refs[i].TacticalProb > refs[j].TacticalProb
			})
			if len(refs) > 5 {
				refs = refs[:5]
			}
			if len(refs) > 0 {
				ep.PatternRefs[pat.Name] = refs
			}
		}
	}

	sort.Slice(allRefs, func(i, j int) bool {
		if allRefs[i].IsExtendedBreakdown != allRefs[j].IsExtendedBreakdown {
			return allRefs[i].IsExtendedBreakdown
		}
		return allRefs[i].TacticalProb > allRefs[j].TacticalProb
	})
	if len(allRefs) > 8 {
		allRefs = allRefs[:8]
	}
	ep.TopHighlights = allRefs
	return ep
}

// RenderEnrichedPlaybookMarkdown renders the canonical scouting playbook Markdown plus
// Decision 1 tactical tag aggregations and synced watch-party commentary links.
func RenderEnrichedPlaybookMarkdown(ep *EnrichedPlaybook) string {
	if ep == nil || ep.Base == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(scouting.RenderPlaybookMarkdown(ep.Base), "\n"))
	b.WriteString("\n\n")

	if len(ep.AttackStyleCounts) > 0 || len(ep.DefenseStyleCounts) > 0 {
		b.WriteString("## AI Tactical Tag Summary (Decision 1)\n\n")
		if len(ep.AttackStyleCounts) > 0 {
			b.WriteString("- **Attack Styles**: ")
			b.WriteString(formatCountMap(ep.AttackStyleCounts))
			b.WriteString("\n")
		}
		if len(ep.DefenseStyleCounts) > 0 {
			b.WriteString("- **Defense Styles**: ")
			b.WriteString(formatCountMap(ep.DefenseStyleCounts))
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	if len(ep.PatternRefs) > 0 {
		b.WriteString("## Watch Party Commentary by Pattern\n\n")
		for _, pat := range ep.Base.Patterns {
			refs := ep.PatternRefs[pat.Name]
			if len(refs) == 0 {
				continue
			}
			fmt.Fprintf(&b, "### %s (%s)\n", pat.Name, pat.Side)
			for _, ref := range refs {
				badge := ""
				if ref.IsExtendedBreakdown {
					badge = " [Pause Breakdown]"
				}
				fmt.Fprintf(&b, "- R%d — [%s (%s)](%s) `%s` (tact=%.2f)%s\n",
					ref.RoundNum, ref.Streamer, ref.Language, ref.DeepLinkURL, ref.Topic, ref.TacticalProb, badge)
			}
			b.WriteString("\n")
		}
	}

	if len(ep.TopHighlights) > 0 {
		b.WriteString("## Top Watch Party Highlights\n\n")
		for _, ref := range ep.TopHighlights {
			rLabel := "VOD"
			if ref.RoundNum > 0 {
				rLabel = fmt.Sprintf("R%d", ref.RoundNum)
			}
			badge := ""
			if ref.IsExtendedBreakdown {
				badge = " [Pause Breakdown]"
			}
			fmt.Fprintf(&b, "- %s — [%s (%s)](%s) `%s` (tact=%.2f)%s\n",
				rLabel, ref.Streamer, ref.Language, ref.DeepLinkURL, ref.Topic, ref.TacticalProb, badge)
		}
	}

	return b.String()
}

func formatCountMap(m map[string]int) string {
	type kv struct {
		k string
		v int
	}
	var list []kv
	for k, v := range m {
		list = append(list, kv{k, v})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].v != list[j].v {
			return list[i].v > list[j].v
		}
		return list[i].k < list[j].k
	})
	parts := make([]string, len(list))
	for i, it := range list {
		parts[i] = fmt.Sprintf("`%s` (%d)", it.k, it.v)
	}
	return strings.Join(parts, ", ")
}
