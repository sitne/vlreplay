package vodanalyze

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// TrimMergedRoster applies the roster bound to merged frames that cross the
// half-time side swap. A negative halfStartMs splits the observed range at its
// midpoint.
func TrimMergedRoster(frames []Frame, maxRoster int, fps float64, halfStartMs int64) ([]Frame, RosterStats) {
	if halfStartMs < 0 {
		halfStartMs = framesMidpointMs(frames)
	}
	return trimRosterWith(frames, maxRoster, fps, true, halfStartMs)
}

func framesMidpointMs(frames []Frame) int64 {
	if len(frames) == 0 {
		return 0
	}
	first, last := frames[0].TMs, frames[len(frames)-1].TMs
	if last <= first {
		return first + 1
	}
	return first + (last-first)/2
}

type rosterHalfCoverage struct {
	first  map[int]struct{}
	second map[int]struct{}
}

func (c *rosterHalfCoverage) evidence() int64 {
	if c == nil {
		return 0
	}
	first, second := int64(len(c.first)), int64(len(c.second))
	return first + second + min(first, second)
}

func mergedRosterCoverage(frames []Frame, players []*rosterPlayer, slotFrames int, halfStartMs int64) map[string]*rosterHalfCoverage {
	playerOf := make(map[string]*rosterPlayer, len(players)*2)
	for _, player := range players {
		for _, id := range player.members {
			playerOf[id] = player
		}
	}
	coverage := make(map[string]*rosterHalfCoverage, len(players))
	for fi, frame := range frames {
		second := frame.TMs >= halfStartMs
		slot := fi / slotFrames
		for _, agent := range frame.Agents {
			player := playerOf[strings.TrimSpace(agent.ID)]
			if player == nil {
				continue
			}
			c := coverage[player.rep]
			if c == nil {
				c = &rosterHalfCoverage{
					first:  make(map[int]struct{}, 8),
					second: make(map[int]struct{}, 8),
				}
				coverage[player.rep] = c
			}
			if second {
				c.second[slot] = struct{}{}
			} else {
				c.first[slot] = struct{}{}
			}
		}
	}
	return coverage
}

func selectMergedRosterPlayers(players []*rosterPlayer, maxRoster int, coverage map[string]*rosterHalfCoverage) []*rosterPlayer {
	ranked := make([]*rosterPlayer, len(players))
	copy(ranked, players)
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
		ea, eb := coverage[a.rep].evidence(), coverage[b.rep].evidence()
		if ea != eb {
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
	if len(ranked) > maxRoster {
		ranked = ranked[:maxRoster]
	}
	return ranked
}

// ConsolidateMatchRoster merges the track fragments of one whole match onto ten
// players across the halftime side flip and round death gaps, bounds the roster,
// remaps stray observations, and rebalances labels per canonical team. A zero or
// MaxInt64 halfStartMs means the range has no halftime.
func ConsolidateMatchRoster(analysis *Analysis, halfStartMs int64, fps float64, teamA, teamB []string, teamAFirstHalfSide string) {
	if analysis == nil || len(analysis.Frames) == 0 {
		return
	}
	fps = normalizeFPS(fps)
	slotFrames := rosterSlotFrames(fps)
	tracks, trackByKey := collectMatchRosterTracks(analysis.Frames, slotFrames, halfStartMs)
	if len(tracks) == 0 {
		return
	}
	players := mergeRosterTracks(tracks, len(analysis.Frames)+1, fps)
	uniqueMatchRosterReps(players)
	kept := selectMatchRosterPlayers(players, DefaultMaxRoster)
	if len(kept) == 0 {
		return
	}

	agentOf := make(map[*rosterPlayer]string, len(players))
	for _, player := range players {
		agentOf[player] = matchRosterPlayerAgent(player, trackByKey)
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
	gate := rosterRemapGate(fps)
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

// selectMatchRosterPlayers keeps five players per canonical team when both
// teams are present, so neither half and neither team loses a player.
func selectMatchRosterPlayers(players []*rosterPlayer, maxRoster int) []*rosterPlayer {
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
	if len(teams) == 1 {
		list := byTeam[teams[0]]
		if len(list) > maxRoster {
			list = list[:maxRoster]
		}
		return append([]*rosterPlayer(nil), list...)
	}
	caps := [2]int{(maxRoster + 1) / 2, maxRoster / 2}
	kept := make([]*rosterPlayer, 0, maxRoster)
	for i, team := range teams {
		list := byTeam[team]
		limit := caps[min(i, len(caps)-1)]
		if len(list) > limit {
			list = list[:limit]
		}
		kept = append(kept, list...)
	}
	if len(kept) > maxRoster {
		kept = kept[:maxRoster]
	}
	return kept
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
