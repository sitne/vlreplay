package vodanalyze

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/replay"
)

// ConsolidateMatchRoster merges the track fragments of one whole match onto ten
// players across the halftime side flip and round death gaps, bounds the roster,
// remaps stray observations, and rebalances labels. Zero means no halftime.
func ConsolidateMatchRoster(analysis *Analysis, halfStartMs int64, fps float64, teamA, teamB []string, teamAFirstHalfSide string) {
	if analysis == nil || len(analysis.Frames) == 0 {
		return
	}
	fps = normalizeFPS(fps)
	space := newRosterSpace(analysis.MapAsset, analysis.MapName)
	slotFrames := rosterSlotFrames(fps)
	tracks, trackByKey := collectMatchRosterTracks(analysis.Frames, slotFrames, halfStartMs)
	if len(tracks) == 0 {
		return
	}
	players := mergeRosterTracks(tracks, len(analysis.Frames)+1, fps, space)
	uniqueMatchRosterReps(players)
	agentOf := make(map[*rosterPlayer]string, len(players))
	for _, player := range players {
		agentOf[player] = matchRosterPlayerAgent(player, trackByKey)
	}
	// Prefer the VLR line-up per side when choosing the last roster slot.
	universeOf := make(map[string][]string, 2)
	if side := normalizeRosterSide(teamAFirstHalfSide); side != "" {
		for _, player := range players {
			if _, ok := universeOf[player.role]; ok {
				continue
			}
			if universe := uniqueAgents(matchRosterBucketAgents(player.role, halfStartMs, teamA, teamB, side)); len(universe) > 0 {
				universeOf[player.role] = universe
			}
		}
	}
	kept := selectMatchRosterPlayers(players, replay.RosterSize, agentOf, universeOf)
	if len(kept) == 0 {
		return
	}
	keptByTeam := make(map[string][]*rosterPlayer, 2)
	keptByTeamAgent := make(map[string]*rosterPlayer, len(kept))
	playerOf := make(map[string]*rosterPlayer, len(tracks))
	for _, player := range kept {
		keptByTeam[player.role] = append(keptByTeam[player.role], player)
		for _, id := range player.members {
			playerOf[player.role+rosterIDAgentSeparator+id] = player
		}
		if agent := agentOf[player]; agent != "" {
			key := player.role + rosterIDAgentSeparator + agent
			if prior := keptByTeamAgent[key]; prior == nil || player.order < prior.order {
				keptByTeamAgent[key] = player
			}
		}
	}

	out := make([]Frame, len(analysis.Frames))
	history := make(map[string][]rosterPoint, len(kept))
	for i, frame := range analysis.Frames {
		agents := make([]TrackedAgent, 0, len(frame.Agents))
		emitted := make(map[string]bool, len(frame.Agents))
		for _, agent := range frame.Agents {
			key := matchRosterKey(agent, frame.TMs, halfStartMs)
			player := playerOf[key]
			if player == nil || emitted[player.rep] {
				continue
			}
			emitted[player.rep] = true
			agent.ID = player.rep
			agents = append(agents, agent)
			history[player.rep] = append(history[player.rep], rosterPoint{
				frame: i, x: agent.X, y: agent.Y, agent: agent.Agent,
			})
		}
		out[i] = Frame{TMs: frame.TMs, Agents: agents}
	}

	ids := make(map[string]struct{}, len(tracks))
	for _, track := range tracks {
		ids[track.id] = struct{}{}
	}
	stats := RosterStats{TrackIDs: len(ids), KeptPlayers: len(kept)}
	gate := rosterRemapGate(fps, space.uvPerCm)
	for i, frame := range analysis.Frames {
		emitted := make(map[string]int, len(out[i].Agents))
		for idx, agent := range out[i].Agents {
			emitted[agent.ID] = idx
		}
		for _, agent := range frame.Agents {
			team := matchRosterTeam(agent.Role, frame.TMs, halfStartMs)
			if playerOf[team+rosterIDAgentSeparator+strings.TrimSpace(agent.ID)] != nil {
				continue
			}
			var (
				player *rosterPlayer
				point  rosterPoint
			)
			if slug := strings.TrimSpace(agent.Agent); slug != "" {
				candidate := keptByTeamAgent[team+rosterIDAgentSeparator+slug]
				if candidate != nil {
					if _, seen := emitted[candidate.rep]; !seen {
						player, point = candidate, rosterPoint{agent: slug}
					}
				}
			}
			if player == nil {
				var ok bool
				player, point, ok = nearestRosterPlayer(keptByTeam[team], history, i, agent, gate, false)
				if !ok {
					stats.DroppedObservations++
					continue
				}
			}
			stats.RemappedObservations++
			if idx, seen := emitted[player.rep]; seen {
				if agent.Score > out[i].Agents[idx].Score {
					out[i].Agents[idx].X = agent.X
					out[i].Agents[idx].Y = agent.Y
					out[i].Agents[idx].Score = agent.Score
				}
				continue
			}
			out[i].Agents = append(out[i].Agents, TrackedAgent{
				ID:       player.rep,
				Agent:    point.agent,
				Role:     agent.Role,
				X:        agent.X,
				Y:        agent.Y,
				Score:    agent.Score,
				ViewDX:   agent.ViewDX,
				ViewDY:   agent.ViewDY,
				ViewConf: agent.ViewConf,
			})
			emitted[player.rep] = len(out[i].Agents) - 1
		}
	}
	analysis.Frames = out
	mergeConsolidatedProfiles(analysis, kept)

	analysis.Warnings = append(analysis.Warnings, rebalanceConsolidatedRoster(analysis, halfStartMs, teamA, teamB, teamAFirstHalfSide)...)
	if stats.RemappedObservations > 0 || stats.DroppedObservations > 0 {
		analysis.RosterStats = &stats
		analysis.Warnings = append(analysis.Warnings, fmt.Sprintf(
			"the match roster consolidation kept %d players from %d track IDs: remapped %d observations by agent or nearest same-team player; dropped %d observations with no kept same-team player within the remap gate",
			stats.KeptPlayers, stats.TrackIDs, stats.RemappedObservations, stats.DroppedObservations))
	}
}

// matchRosterTeam returns the canonical team bucket of one observation. team0
// was the first-half attack side, team1 the first-half defense side.
func matchRosterTeam(role string, tMs, halfStartMs int64) string {
	side := "atk"
	if isDefenseRole(role) {
		side = "def"
	}
	if halfStartMs <= 0 || halfStartMs >= math.MaxInt64 {
		return side
	}
	if side == "atk" {
		if tMs < halfStartMs {
			return "team0"
		}
		return "team1"
	}
	if tMs < halfStartMs {
		return "team1"
	}
	return "team0"
}

func matchRosterKey(agent TrackedAgent, tMs, halfStartMs int64) string {
	return matchRosterTeam(agent.Role, tMs, halfStartMs) + rosterIDAgentSeparator + strings.TrimSpace(agent.ID)
}

func collectMatchRosterTracks(frames []Frame, slotFrames int, halfStartMs int64) ([]*rosterTrack, map[string]*rosterTrack) {
	byKey := make(map[string]*rosterTrack, 16)
	tracks := make([]*rosterTrack, 0, 16)
	for fi, frame := range frames {
		for _, agent := range frame.Agents {
			id := strings.TrimSpace(agent.ID)
			if id == "" {
				continue
			}
			team := matchRosterTeam(agent.Role, frame.TMs, halfStartMs)
			key := team + rosterIDAgentSeparator + id
			track := byKey[key]
			if track == nil {
				track = &rosterTrack{
					id:         id,
					role:       team,
					first:      fi,
					order:      len(tracks),
					agentVotes: make(map[string]int, 2),
					slots:      make(map[int]struct{}, 4),
				}
				byKey[key] = track
				tracks = append(tracks, track)
			}
			if slug := strings.TrimSpace(agent.Agent); slug != "" {
				track.agentVotes[slug]++
				track.agent = majorityLabel(track.agentVotes, track.agent)
			}
			track.frames++
			track.score += agent.Score
			track.last = fi
			if track.frames == 1 {
				track.firstPos = [2]float64{agent.X, agent.Y}
			}
			track.lastPos = [2]float64{agent.X, agent.Y}
			track.slots[fi/slotFrames] = struct{}{}
		}
	}
	return tracks, byKey
}

// selectMatchRosterPlayers keeps at most replay.TeamSize players per team, one
// unique agent each; universeOf is the known VLR line-up, unlabelled fill last.
func selectMatchRosterPlayers(players []*rosterPlayer, maxRoster int, agentOf map[*rosterPlayer]string, universeOf map[string][]string) []*rosterPlayer {
	if maxRoster <= 0 || len(players) == 0 {
		return nil
	}
	byTeam := make(map[string][]*rosterPlayer, 2)
	for _, player := range players {
		byTeam[player.role] = append(byTeam[player.role], player)
	}
	teams := make([]string, 0, len(byTeam))
	for team := range byTeam {
		teams = append(teams, team)
	}
	sort.Strings(teams)
	for _, team := range teams {
		rankMatchRosterPlayers(byTeam[team])
	}
	caps := [2]int{(maxRoster + 1) / 2, maxRoster / 2}
	for i := range caps {
		if caps[i] > replay.TeamSize {
			caps[i] = replay.TeamSize
		}
	}
	kept := make([]*rosterPlayer, 0, maxRoster)
	for i, team := range teams {
		limit := caps[min(i, len(caps)-1)]
		kept = append(kept, selectTeamMatchRosterPlayers(byTeam[team], limit, agentOf, universeOf[team])...)
	}
	if len(kept) > maxRoster {
		kept = kept[:maxRoster]
	}
	return kept
}

// selectTeamMatchRosterPlayers takes the best candidate per agent, then fills
// leftover slots with unlabelled candidates. A known VLR line-up is preferred
// over off-list labels, and all labelled tracks precede unlabelled ones.
func selectTeamMatchRosterPlayers(ranked []*rosterPlayer, limit int, agentOf map[*rosterPlayer]string, universe []string) []*rosterPlayer {
	if limit <= 0 {
		return nil
	}
	inUniverse := make(map[string]bool, len(universe))
	for _, slug := range uniqueAgents(universe) {
		inUniverse[slug] = true
	}
	selected := make([]*rosterPlayer, 0, limit)
	taken := make(map[string]bool, limit)
	deferred := make([]*rosterPlayer, 0, len(ranked))
	offList := make([]*rosterPlayer, 0, len(ranked))
	for _, player := range ranked {
		agent := strings.TrimSpace(agentOf[player])
		if agent == "" {
			deferred = append(deferred, player)
			continue
		}
		if len(inUniverse) > 0 && !inUniverse[agent] {
			offList = append(offList, player)
			continue
		}
		if taken[agent] {
			continue
		}
		taken[agent] = true
		selected = append(selected, player)
		if len(selected) == limit {
			return selected
		}
	}
	for _, player := range offList {
		agent := strings.TrimSpace(agentOf[player])
		if taken[agent] {
			continue
		}
		taken[agent] = true
		selected = append(selected, player)
		if len(selected) == limit {
			return selected
		}
	}
	for _, player := range deferred {
		selected = append(selected, player)
		if len(selected) == limit {
			break
		}
	}
	return selected
}

// rankMatchRosterPlayers orders one team's players by whole-match evidence.
func rankMatchRosterPlayers(players []*rosterPlayer) {
	sort.SliceStable(players, func(i, j int) bool {
		a, b := players[i], players[j]
		if ea, eb := a.evidence(), b.evidence(); ea != eb {
			return ea > eb
		}
		if a.frames != b.frames {
			return a.frames > b.frames
		}
		if a.score != b.score {
			return a.score > b.score
		}
		if a.order != b.order {
			return a.order < b.order
		}
		return a.rep < b.rep
	})
}

// uniqueMatchRosterReps keeps output IDs unique when the tracker reused one ID
// on both sides of the match.
func uniqueMatchRosterReps(players []*rosterPlayer) {
	used := make(map[string]bool, len(players))
	for _, player := range players {
		base := strings.TrimSpace(player.rep)
		if base == "" {
			continue
		}
		rep := base
		for n := 2; used[rep]; n++ {
			rep = fmt.Sprintf("%s#%d", base, n)
		}
		player.rep = rep
		used[rep] = true
	}
}

// matchRosterPlayerAgent returns the majority agent of one merged player.
func matchRosterPlayerAgent(player *rosterPlayer, tracks map[string]*rosterTrack) string {
	for _, id := range player.members {
		if track := tracks[player.role+rosterIDAgentSeparator+id]; track != nil {
			return track.agent
		}
	}
	return ""
}

// rebalanceConsolidatedRoster relabels one canonical team at a time with that
// team's agent universe, leaving each frame's observed role untouched.
func rebalanceConsolidatedRoster(analysis *Analysis, halfStartMs int64, teamA, teamB []string, firstHalfSide string) []string {
	profiles := agentProfiles(analysis.Profiles)
	if len(profiles) == 0 || len(analysis.Frames) == 0 {
		return nil
	}
	side := normalizeRosterSide(firstHalfSide)
	if side == "" || len(teamA) == 0 || len(teamB) == 0 {
		warnings, _ := rebalanceAgentLabelsWithUniverse(analysis.Frames, profiles, nil, nil)
		return warnings
	}
	seen := make(map[string]bool, 2)
	buckets := make([]string, 0, 2)
	for _, frame := range analysis.Frames {
		for _, agent := range frame.Agents {
			team := matchRosterTeam(agent.Role, frame.TMs, halfStartMs)
			if !seen[team] {
				seen[team] = true
				buckets = append(buckets, team)
			}
		}
	}
	sort.Strings(buckets)
	var warnings []string
	for _, bucket := range buckets {
		universe := matchRosterBucketAgents(bucket, halfStartMs, teamA, teamB, side)
		view := matchRosterBucketFrames(analysis.Frames, bucket, halfStartMs)
		bucketWarnings, _ := rebalanceAgentLabelsWithUniverse(view, profiles, universe, nil)
		warnings = append(warnings, bucketWarnings...)
		labels := make(map[string]string, 16)
		for _, frame := range view {
			for _, agent := range frame.Agents {
				labels[agent.ID] = agent.Agent
			}
		}
		for fi := range analysis.Frames {
			for ai := range analysis.Frames[fi].Agents {
				agent := &analysis.Frames[fi].Agents[ai]
				if matchRosterTeam(agent.Role, analysis.Frames[fi].TMs, halfStartMs) != bucket {
					continue
				}
				if label, ok := labels[agent.ID]; ok {
					agent.Agent = label
				}
			}
		}
	}
	return warnings
}

func normalizeRosterSide(side string) string {
	switch strings.ToLower(strings.TrimSpace(side)) {
	case "atk", "attack", "attacker":
		return "atk"
	case "def", "defense", "defence", "defender":
		return "def"
	}
	return ""
}

// matchRosterBucketAgents maps a canonical bucket to the team that occupies it.
func matchRosterBucketAgents(bucket string, halfStartMs int64, teamA, teamB []string, side string) []string {
	if len(teamA) == 0 || len(teamB) == 0 || (side != "atk" && side != "def") {
		return nil
	}
	firstAtk, firstDef := teamA, teamB
	atkTeam, defTeam := teamA, teamB
	if side == "def" {
		firstAtk, firstDef = teamB, teamA
		atkTeam, defTeam = teamB, teamA
	}
	if halfStartMs > 0 && halfStartMs < math.MaxInt64 {
		switch bucket {
		case "team0":
			return firstAtk
		case "team1":
			return firstDef
		}
		return nil
	}
	switch bucket {
	case "atk":
		return atkTeam
	case "def":
		return defTeam
	}
	return nil
}

// matchRosterBucketFrames copies one canonical team's observations under a
// single role, so the label check treats the whole team as one line-up.
func matchRosterBucketFrames(frames []Frame, bucket string, halfStartMs int64) []Frame {
	view := make([]Frame, len(frames))
	for i, frame := range frames {
		view[i].TMs = frame.TMs
		for _, agent := range frame.Agents {
			if matchRosterTeam(agent.Role, frame.TMs, halfStartMs) == bucket {
				agent.Role = "atk"
				view[i].Agents = append(view[i].Agents, agent)
			}
		}
	}
	return view
}

func mergeConsolidatedProfiles(analysis *Analysis, kept []*rosterPlayer) {
	if analysis == nil || len(analysis.Profiles) == 0 || len(kept) == 0 {
		return
	}
	merged := make(map[string]map[string]float64, len(kept))
	for _, player := range kept {
		dst := make(map[string]float64)
		for _, id := range player.members {
			for slug, score := range analysis.Profiles[id] {
				if score > dst[slug] {
					dst[slug] = score
				}
			}
		}
		if len(dst) > 0 {
			merged[player.rep] = dst
		}
	}
	for rep, scores := range merged {
		analysis.Profiles[rep] = scores
	}
}
