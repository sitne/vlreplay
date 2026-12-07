package vodanalyze

// Roster assembly: turn the tracker's IDs into the ten players a replay bundle
// can hold.
//
// The tracker gives every marker a short ID, but an ID is not a player: a sparse
// sample that steps past the association gate, or a track lost for longer than
// MaxAge, starts a second ID for the same marker. vodreplay allocates one bundle
// slot per ID, so handing those IDs on draws one player twice and pushes real
// players out of the five-attack, five-defense roster.
//
// What makes the merge safe is the game rule, not the pixels: each team picks a
// given agent at most once, so two non-overlapping tracks with the same role and
// agent are the same player. Overlapping tracks cannot be one player, and a track
// without an agent name carries no identity at all, so it is never merged.
//
// Merging is not enough: deleting the extras removes real positions, so their
// observations are remapped onto the nearest kept player of the same role within
// the spatial gate, however far apart in time the two were seen. A round boundary
// leaves no history inside any short window, and dropping there is what shrank a
// full roster to five markers per frame. RosterStats reports what could not be
// placed, and selection follows that coverage, not raw detection count.

import (
	"math"
	"sort"
	"strings"
)

const (
	// rosterMergeGapSeconds is the longest silent gap between two same-role,
	// same-agent tracks that still counts as one player: a fragment rejoining
	// after a few seconds is the same player after a detection gap. Past a round
	// boundary, two different players misread as the same agent would be joined.
	rosterMergeGapSeconds = 15.0
	// rosterMergeGapMinFrames keeps the window three samples wide at any rate.
	rosterMergeGapMinFrames = 3
	// rosterRoundSlotSeconds approximates one round cycle. vodanalyze stops
	// before round segmentation, so coverage is counted in slots of this width;
	// the count separates a whole-match player from a few dense rounds.
	rosterRoundSlotSeconds = 120.0
	// rosterIDAgentSeparator keeps the role and agent halves of a merge key
	// apart. Agent slugs cannot contain a NUL byte.
	rosterIDAgentSeparator = "\x00"
)

// rosterTrack summarizes one track ID and the evidence the roster ranking uses.
type rosterTrack struct {
	id     string
	role   string
	agent  string
	frames int
	score  float64
	first  int
	last   int
	order  int
	// roleVotes and agentVotes are the labels the tracker reported for the ID
	// over its lifetime. The roster uses the majority, not the first frame,
	// because the tracker's identity vote can correct a misread first label.
	roleVotes  map[string]int
	agentVotes map[string]int
	// slots are the round slots the ID was observed in; a player's coverage is
	// the union over its members, so one dense round cannot outweigh the match.
	slots map[int]struct{}
}

// rosterPlayer is one player after the merge: a cluster of track IDs that the
// game rules say must be the same player, represented by its earliest ID.
type rosterPlayer struct {
	role    string
	rep     string
	order   int
	last    int
	frames  int
	score   float64
	members []string
	slots   map[int]struct{}
}

// trimRoster merges the track IDs that can only be the same player, keeps the
// attack and defense players with the widest coverage, and remaps the
// observations of the players that are not kept onto the nearest kept player of
// the same role.
//
// The remap keeps a label-confused marker in the analysis: an ID the tracker
// split still carries real positions, and dropping them is how a ten-player
// round shrank to five positions per frame. An observation is remapped when a
// kept player of its role was seen close enough in space, whenever that was;
// everything else is dropped and counted in the returned RosterStats.
//
// Evidence is covered round slots times observed frames, then summed score, then
// creation order, so the selection is deterministic.
func trimRoster(frames []Frame, maxRoster int, fps float64) ([]Frame, RosterStats) {
	return trimRosterWith(frames, maxRoster, fps, false, 0)
}

// trimRosterWith runs the roster bound; merged selects the half-aware ranking.
func trimRosterWith(frames []Frame, maxRoster int, fps float64, merged bool, halfStartMs int64) ([]Frame, RosterStats) {
	if maxRoster <= 0 || len(frames) == 0 {
		return frames, RosterStats{}
	}
	slotFrames := rosterSlotFrames(fps)
	tracks := collectRosterTracks(frames, slotFrames)
	if len(tracks) == 0 {
		return frames, RosterStats{}
	}
	players := mergeRosterTracks(tracks, rosterMergeGapFrames(fps))
	var kept []*rosterPlayer
	if merged {
		kept = selectMergedRosterPlayers(players, maxRoster, mergedRosterCoverage(frames, players, slotFrames, halfStartMs))
	} else {
		kept = selectRosterPlayers(players, maxRoster)
	}

	// Map every surviving ID to the player that represents it.
	playerOf := make(map[string]*rosterPlayer, len(tracks))
	for _, player := range kept {
		for _, id := range player.members {
			playerOf[id] = player
		}
	}
	droppedIDs := len(tracks) - len(playerOf)

	// First pass: keep the selected players' observations, rename merged IDs to
	// their representative, and record where each kept player was seen.
	out := make([]Frame, len(frames))
	history := make(map[string][]rosterPoint, len(kept))
	for i, frame := range frames {
		agents := make([]TrackedAgent, 0, len(frame.Agents))
		emitted := make(map[string]bool, len(frame.Agents))
		for _, agent := range frame.Agents {
			player, ok := playerOf[strings.TrimSpace(agent.ID)]
			if !ok || emitted[player.rep] {
				// A player seen through two IDs in one frame is still one
				// marker: keep the first position.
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
	if droppedIDs == 0 {
		return out, RosterStats{}
	}

	// Second pass: attribute an unselected ID's observations to the nearest
	// kept player inside the spatial gate; the rest is dropped.
	gate := rosterRemapGate(fps)
	stats := RosterStats{TrackIDs: len(tracks), KeptPlayers: len(kept)}
	for i, frame := range frames {
		emitted := make(map[string]int, len(out[i].Agents))
		for idx, agent := range out[i].Agents {
			emitted[agent.ID] = idx
		}
		for _, agent := range frame.Agents {
			if _, keep := playerOf[strings.TrimSpace(agent.ID)]; keep {
				continue
			}
			player, point, ok := nearestRosterPlayer(kept, history, i, agent, gate, !merged)

			if !ok {
				stats.DroppedObservations++
				continue
			}
			stats.RemappedObservations++
			if idx, seen := emitted[player.rep]; seen {
				// Keep the more confident detection instead of emitting twice.
				if agent.Score > out[i].Agents[idx].Score {
					out[i].Agents[idx].X = agent.X
					out[i].Agents[idx].Y = agent.Y
					out[i].Agents[idx].Score = agent.Score
				}
				continue
			}
			role := player.role
			if agent.Role != "" {
				role = agent.Role
			}
			out[i].Agents = append(out[i].Agents, TrackedAgent{
				ID:       player.rep,
				Agent:    point.agent,
				Role:     role,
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
	return out, stats
}

// rosterPoint is one kept player's observed position in one frame: the reference
// the remap compares an unselected observation against, so the attribution
// survives a frame in which the kept player was not detected.
type rosterPoint struct {
	frame int
	x, y  float64
	agent string
}

// rosterRemapGate returns the spatial attribution radius in normalised minimap
// coordinates: the tracker's gate fraction at the 2 fps reference rate, widened
// by 2/fps when the analysis samples less often.
func rosterRemapGate(fps float64) float64 {
	return DefaultMaxDistanceFraction * (gateReferenceFPS / normalizeFPS(fps))
}

// nearestRosterPlayer finds the kept player whose recorded position is nearest
// in space, optionally restricted to the observation's role. There is
// deliberately no time limit: the kept player's history can end at the previous
// round boundary, and the spatial gate alone decides identity. Ties go to the
// nearer player in time and then to the earlier-created player, so map iteration
// order never decides.
func nearestRosterPlayer(
	kept []*rosterPlayer,
	history map[string][]rosterPoint,
	frame int,
	agent TrackedAgent,
	gate float64,
	sameRole bool,
) (*rosterPlayer, rosterPoint, bool) {
	var (
		best      *rosterPlayer
		bestPoint rosterPoint
		bestDist  = math.Inf(1)
		bestGap   int
	)
	for _, player := range kept {
		if sameRole && player.role != agent.Role {
			continue
		}
		point, ok := nearestRosterPoint(history[player.rep], frame)
		if !ok {
			continue
		}
		dist := math.Hypot(agent.X-point.x, agent.Y-point.y)
		if dist > gate {
			continue
		}
		at := absInt(point.frame - frame)
		switch {
		case best == nil:
		case dist < bestDist:
		case dist == bestDist && at < bestGap:
		case dist == bestDist && at == bestGap && player.order < best.order:
		default:
			continue
		}
		best, bestPoint, bestDist, bestGap = player, point, dist, at
	}
	return best, bestPoint, best != nil
}

// nearestRosterPoint returns the recorded position nearest in time to frame.
func nearestRosterPoint(points []rosterPoint, frame int) (rosterPoint, bool) {
	if len(points) == 0 {
		return rosterPoint{}, false
	}
	i := sort.Search(len(points), func(i int) bool { return points[i].frame >= frame })
	best := -1
	for _, idx := range [...]int{i - 1, i} {
		if idx < 0 || idx >= len(points) {
			continue
		}
		if best < 0 || absInt(points[idx].frame-frame) < absInt(points[best].frame-frame) {
			best = idx
		}
	}
	return points[best], true
}

// absInt is the absolute value of an int.
func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// rosterMergeGapFrames converts rosterMergeGapSeconds into frames, so the window
// follows the analysis clock, and keeps it at least rosterMergeGapMinFrames.
func rosterMergeGapFrames(fps float64) int {
	gap := int(math.Round(rosterMergeGapSeconds * normalizeFPS(fps)))
	if gap < rosterMergeGapMinFrames {
		gap = rosterMergeGapMinFrames
	}
	return gap
}

// rosterSlotFrames converts rosterRoundSlotSeconds into frames, so coverage
// counts time rather than samples.
func rosterSlotFrames(fps float64) int {
	frames := int(math.Round(rosterRoundSlotSeconds * normalizeFPS(fps)))
	if frames < 1 {
		frames = 1
	}
	return frames
}

// collectRosterTracks summarizes every ID of the analysis in first-seen order.
func collectRosterTracks(frames []Frame, slotFrames int) []*rosterTrack {
	byID := make(map[string]*rosterTrack, 16)
	tracks := make([]*rosterTrack, 0, 16)
	for fi, frame := range frames {
		for _, agent := range frame.Agents {
			id := strings.TrimSpace(agent.ID)
			if id == "" {
				continue
			}
			tr, ok := byID[id]
			if !ok {
				tr = &rosterTrack{
					id:         id,
					first:      fi,
					order:      len(tracks),
					roleVotes:  make(map[string]int, 2),
					agentVotes: make(map[string]int, 2),
					slots:      make(map[int]struct{}, 4),
				}
				byID[id] = tr
				tracks = append(tracks, tr)
			}
			if agent.Role != "" {
				tr.roleVotes[agent.Role]++
				tr.role = majorityLabel(tr.roleVotes, tr.role)
			}
			if slug := strings.TrimSpace(agent.Agent); slug != "" {
				tr.agentVotes[slug]++
				tr.agent = majorityLabel(tr.agentVotes, tr.agent)
			}
			tr.frames++
			tr.score += agent.Score
			tr.last = fi
			tr.slots[fi/slotFrames] = struct{}{}
		}
	}
	return tracks
}

// mergeRosterTracks clusters the tracks that can only be one player. Tracks are
// grouped by role and agent (an empty agent has no identity and is its own
// player), ordered by first frame, and each joins the most recently ended
// compatible cluster of its group: one whose last frame is before the track
// starts, with at most gap silent frames between them. The earliest ID of a
// cluster becomes its representative.
func mergeRosterTracks(tracks []*rosterTrack, gap int) []*rosterPlayer {
	players := make([]*rosterPlayer, 0, len(tracks))
	groups := make(map[string][]*rosterTrack, len(tracks))
	groupOrder := make([]string, 0, len(tracks))
	for _, tr := range tracks {
		agent := strings.TrimSpace(tr.agent)
		if agent == "" {
			players = append(players, newRosterPlayer(tr))
			continue
		}
		key := tr.role + rosterIDAgentSeparator + agent
		if _, ok := groups[key]; !ok {
			groupOrder = append(groupOrder, key)
		}
		groups[key] = append(groups[key], tr)
	}

	for _, key := range groupOrder {
		group := groups[key]
		sort.SliceStable(group, func(i, j int) bool {
			if group[i].first != group[j].first {
				return group[i].first < group[j].first
			}
			return group[i].order < group[j].order
		})
		// Players this group has produced so far, in creation order.
		groupPlayers := make([]*rosterPlayer, 0, len(group))
		for _, tr := range group {
			var target *rosterPlayer
			for _, player := range groupPlayers {
				// Overlapping spans are two players, not one track that broke.
				if tr.first <= player.last {
					continue
				}
				if tr.first-player.last-1 > gap {
					continue
				}
				// Attach to the nearest preceding player; ties go to the
				// player created first, so the result does not depend on map
				// iteration order.
				if target == nil || player.last > target.last ||
					(player.last == target.last && player.order < target.order) {
					target = player
				}
			}
			if target == nil {
				player := newRosterPlayer(tr)
				groupPlayers = append(groupPlayers, player)
				players = append(players, player)
				continue
			}
			target.frames += tr.frames
			target.score += tr.score
			target.last = tr.last
			target.members = append(target.members, tr.id)
			for slot := range tr.slots {
				target.slots[slot] = struct{}{}
			}
		}
	}
	return players
}

// newRosterPlayer starts a player from one track.
func newRosterPlayer(tr *rosterTrack) *rosterPlayer {
	slots := make(map[int]struct{}, len(tr.slots))
	for slot := range tr.slots {
		slots[slot] = struct{}{}
	}
	return &rosterPlayer{
		role:    tr.role,
		rep:     tr.id,
		order:   tr.order,
		last:    tr.last,
		frames:  tr.frames,
		score:   tr.score,
		members: []string{tr.id},
		slots:   slots,
	}
}

// evidence is the selection score: covered round slots times observed frames,
// so one dense round cannot outrank presence across the map.
func (p *rosterPlayer) evidence() int64 {
	return int64(len(p.slots)) * int64(p.frames)
}

// selectRosterPlayers keeps the players with the strongest evidence, at most
// half the bound each. An odd bound gives the extra slot to attack, as the
// tracker and the bundle format already do.
func selectRosterPlayers(players []*rosterPlayer, maxRoster int) []*rosterPlayer {
	attackCap := (maxRoster + 1) / 2
	defenseCap := maxRoster / 2
	var attack, defense []*rosterPlayer
	for _, player := range players {
		if isDefenseRole(player.role) {
			defense = append(defense, player)
		} else {
			attack = append(attack, player)
		}
	}
	rank := func(items []*rosterPlayer) {
		sort.SliceStable(items, func(i, j int) bool {
			a, b := items[i], items[j]
			if ea, eb := a.evidence(), b.evidence(); ea != eb {
				return ea > eb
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
	rank(attack)
	rank(defense)

	kept := make([]*rosterPlayer, 0, attackCap+defenseCap)
	if len(attack) > attackCap {
		attack = attack[:attackCap]
	}
	kept = append(kept, attack...)
	if len(defense) > defenseCap {
		defense = defense[:defenseCap]
	}
	kept = append(kept, defense...)
	return kept
}
