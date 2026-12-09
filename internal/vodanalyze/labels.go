package vodanalyze

// Label repair for the per-frame agent names.
//
// The detector now refuses to name an agent when two templates are too close,
// which is the right answer for one frame but leaves holes in a track's label.
// The tracker already votes on the labels it sees; these helpers close the two
// gaps the tracker cannot close on its own:
//
//   - a track's first frames are emitted before its first confident label
//     exists, so they need the majority vote applied backwards;
//   - selection can leave a role with an impossible line-up (three markers
//     named Omen), and the score profile every candidate carries lets the
//     roster re-match the weakest occurrence against the unused templates
//     without touching the video again.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/minimap"
	"github.com/sitne/vlreplay/internal/replay"
)

// agentProfiles keeps, for every track ID, the best score each agent template
// reached anywhere on that track. It outlives the live track so a player that
// merged or retired can still be re-labelled after the roster is selected.
type agentProfiles map[string]map[string]float64

// newAgentProfiles allocates an empty profile table.
func newAgentProfiles() agentProfiles { return make(agentProfiles) }

// observe folds one candidate's per-template scores into the track's profile.
func (p agentProfiles) observe(id string, scores map[string]float64) {
	if p == nil || id == "" || len(scores) == 0 {
		return
	}
	best := p[id]
	if best == nil {
		best = make(map[string]float64, len(scores))
		p[id] = best
	}
	for slug, score := range scores {
		if score < 0 {
			continue
		}
		if score > best[slug] {
			best[slug] = score
		}
	}
}

// score is the template's best match on the track, or 0 when it never ran.
func (p agentProfiles) score(id, slug string) float64 {
	return p[id][slug]
}

// backfillAgentLabels fills every empty per-frame agent with the majority label
// its track was observed with. Empty observations are not votes, so a frame
// that the margin check refused cannot dilute the majority that a clearer part
// of the same track established.
func backfillAgentLabels(frames []Frame) int {
	votes := make(map[string]map[string]int, 16)
	for _, frame := range frames {
		for _, agent := range frame.Agents {
			if agent.ID == "" || agent.Agent == "" {
				continue
			}
			v := votes[agent.ID]
			if v == nil {
				v = make(map[string]int, 2)
				votes[agent.ID] = v
			}
			v[agent.Agent]++
		}
	}
	filled := 0
	for i := range frames {
		for j := range frames[i].Agents {
			agent := &frames[i].Agents[j]
			if agent.Agent != "" || agent.ID == "" {
				continue
			}
			if label := majorityLabel(votes[agent.ID], ""); label != "" {
				agent.Agent = label
				filled++
			}
		}
	}
	return filled
}

// rosterIdentity summarizes one selected player for the label check: the role
// and agent the frame list reports, how much evidence supports it, and its
// first-seen order.
type rosterIdentity struct {
	id         string
	role       string
	agent      string
	frames     int
	score      float64
	order      int
	roleVotes  map[string]int
	agentVotes map[string]int
}

// rebalanceAgentLabels repairs an impossible line-up after roster selection: a
// team picks an agent at most once, so two players of one role cannot both be
// Omen. Each extra occurrence is re-matched against the templates no player in
// that role uses yet, and is reassigned only when one of them scores higher than
// the impossible label; otherwise the duplicate is left in place and reported.
// One pass only: a reassignment consumes the unused template, so a second pass
// could not improve on it.
func rebalanceAgentLabels(frames []Frame, profiles agentProfiles) ([]string, int) {
	return rebalanceAgentLabelsWithUniverse(frames, profiles, nil, nil)
}

func rebalanceAgentLabelsWithUniverse(frames []Frame, profiles agentProfiles, atkUniverse, defUniverse []string) ([]string, int) {
	if len(frames) == 0 || len(profiles) == 0 {
		return nil, 0
	}
	constrained := map[string][]string{}
	if len(atkUniverse) > 0 {
		u := uniqueAgents(atkUniverse)
		constrained["atk"] = u
		constrained["attack"] = u
		constrained["attacker"] = u
	}
	if len(defUniverse) > 0 {
		u := uniqueAgents(defUniverse)
		constrained["def"] = u
		constrained["defense"] = u
		constrained["defender"] = u
	}
	identities := collectRosterIdentities(frames)
	byRole := make(map[string][]*rosterIdentity, 2)
	roles := make([]string, 0, 2)
	for _, identity := range identities {
		if identity.role == "" {
			continue
		}
		if _, ok := byRole[identity.role]; !ok {
			roles = append(roles, identity.role)
		}
		byRole[identity.role] = append(byRole[identity.role], identity)
	}
	sort.Strings(roles)

	reassigned := make(map[string]string, len(identities))
	var warnings []string
	count := 0
	for _, role := range roles {
		roleIDs := byRole[role]
		universe := roleAgentUniverse(roleIDs, profiles)
		allowed := map[string]bool(nil)
		if spec := constrained[strings.ToLower(role)]; len(spec) > 0 {
			universe = spec
			allowed = make(map[string]bool, len(spec))
			for _, slug := range spec {
				allowed[slug] = true
			}
		}
		// A known five-agent universe leaves no room for a duplicate: the unused
		// template is the only legal label left, however weak its face score.
		strictUniverse := allowed != nil && len(universe) == replay.TeamSize

		used := make(map[string]bool, len(universe))
		byAgent := make(map[string][]*rosterIdentity, len(universe))
		var extras []*rosterIdentity
		for _, identity := range roleIDs {
			if identity.agent == "" {
				continue
			}
			if allowed != nil && !allowed[identity.agent] {
				extras = append(extras, identity)
				continue
			}
			byAgent[identity.agent] = append(byAgent[identity.agent], identity)
		}
		agents := make([]string, 0, len(byAgent))
		for agent := range byAgent {
			agents = append(agents, agent)
		}
		sort.Strings(agents)
		for _, agent := range agents {
			ids := byAgent[agent]
			// The occurrence that matches the agent's own template best keeps
			// the name: the duplicate is the one that actually looks like
			// something else, not necessarily the one with fewer frames.
			sort.SliceStable(ids, func(i, j int) bool {
				si := profiles.score(ids[i].id, agent)
				sj := profiles.score(ids[j].id, agent)
				if si != sj {
					return si > sj
				}
				return betterRosterIdentity(ids[i], ids[j])
			})
			used[agent] = true
			extras = append(extras, ids[1:]...)
		}
		if len(extras) == 0 {
			continue
		}
		// Re-match the extras in the order where an unused template most
		// clearly beats the current label; that is the occurrence most likely
		// to be the misread one, and the order is fixed before any template is
		// consumed.
		type candidate struct {
			identity *rosterIdentity
			slug     string
			score    float64
		}
		bestUnused := func(identity *rosterIdentity) candidate {
			best := candidate{identity: identity}
			for _, slug := range universe {
				if used[slug] {
					continue
				}
				score := profiles.score(identity.id, slug)
				if best.slug == "" || score > best.score {
					best.slug, best.score = slug, score
				}
			}
			return best
		}
		choices := make([]candidate, 0, len(extras))
		for _, identity := range extras {
			choices = append(choices, bestUnused(identity))
		}
		sort.SliceStable(choices, func(i, j int) bool {
			gi := choices[i].score - profiles.score(choices[i].identity.id, choices[i].identity.agent)
			gj := choices[j].score - profiles.score(choices[j].identity.id, choices[j].identity.agent)
			if gi != gj {
				return gi > gj
			}
			if choices[i].identity.frames != choices[j].identity.frames {
				return choices[i].identity.frames < choices[j].identity.frames
			}
			return choices[i].identity.order < choices[j].identity.order
		})

		for _, choice := range choices {
			identity := choice.identity
			alternative := bestUnused(identity)
			current := profiles.score(identity.id, identity.agent)
			outOfRoster := allowed != nil && !allowed[identity.agent]
			// The face-score floor cannot veto the only legal label in a known universe.
			if alternative.slug == "" || (!outOfRoster && !strictUniverse && alternative.score < minimap.MinFaceScore) {
				continue
			}
			warnings = append(warnings, fmt.Sprintf(
				"roster label %q on %s player %s was impossible; reassigned to %q after template re-match (%.2f > %.2f)",
				identity.agent, role, identity.id, alternative.slug, alternative.score, current))
			reassigned[identity.id] = alternative.slug
			used[alternative.slug] = true
			count++
		}

		// Report whatever the re-match could not justify changing.
		for _, agent := range agents {
			remaining := 0
			for _, identity := range byAgent[agent] {
				if reassigned[identity.id] == "" {
					remaining++
				}
			}
			if remaining > 1 {
				warnings = append(warnings, fmt.Sprintf(
					"roster labels %q on %d %s players; the unused templates did not justify a change",
					agent, remaining, role))
			}
		}
	}
	if len(reassigned) > 0 {
		for i := range frames {
			for j := range frames[i].Agents {
				if label, ok := reassigned[frames[i].Agents[j].ID]; ok {
					frames[i].Agents[j].Agent = label
				}
			}
		}
	}
	return warnings, count
}

// betterRosterIdentity ranks the occurrences of one impossible label: the one
// with the most evidence keeps the name, and ties fall back to creation order so
// the result is deterministic.
func betterRosterIdentity(a, b *rosterIdentity) bool {
	if a.frames != b.frames {
		return a.frames > b.frames
	}
	if a.score != b.score {
		return a.score > b.score
	}
	return a.order < b.order
}

// roleAgentUniverse is every template that produced a score for any player of
// the role: the candidates a re-match may choose from.
func roleAgentUniverse(ids []*rosterIdentity, profiles agentProfiles) []string {
	seen := make(map[string]bool, 8)
	for _, identity := range ids {
		for slug := range profiles[identity.id] {
			seen[slug] = true
		}
	}
	out := make([]string, 0, len(seen))
	for slug := range seen {
		out = append(out, slug)
	}
	sort.Strings(out)
	return out
}

// collectRosterIdentities folds the selected frames back into one record per
// player ID. Rebalancing is per player, not per frame, so one corrected label
// reaches every frame the player appears in.
func collectRosterIdentities(frames []Frame) []*rosterIdentity {
	byID := make(map[string]*rosterIdentity, 16)
	out := make([]*rosterIdentity, 0, 16)
	for _, frame := range frames {
		for _, agent := range frame.Agents {
			id := strings.TrimSpace(agent.ID)
			if id == "" {
				continue
			}
			identity := byID[id]
			if identity == nil {
				identity = &rosterIdentity{
					id:         id,
					order:      len(out),
					roleVotes:  make(map[string]int, 2),
					agentVotes: make(map[string]int, 2),
				}
				byID[id] = identity
				out = append(out, identity)
			}
			if agent.Role != "" {
				identity.roleVotes[agent.Role]++
			}
			if agent.Agent != "" {
				identity.agentVotes[agent.Agent]++
			}
			identity.frames++
			identity.score += agent.Score
		}
	}
	for _, identity := range out {
		identity.role = majorityLabel(identity.roleVotes, "")
		identity.agent = majorityLabel(identity.agentVotes, "")
	}
	return out
}
