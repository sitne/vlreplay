package vodanalyze

// Roster assembly: turn the tracker's IDs into the ten players a replay bundle
// can hold.
//
// The tracker gives every marker a short ID, but an ID is not a player: a sparse
// sample that steps past the association gate, or a track lost for longer than
// MaxAge, starts a second ID for the same marker. vodreplay allocates one bundle
// slot per ID, so handing those IDs on draws one player twice (or as a ghost
// that is only present for part of the round) and pushes real players out of the
// five-attack, five-defense roster.
//
// What makes the merge safe is the game rule, not the pixels: each team picks a
// given agent at most once, so two non-overlapping tracks with the same role and
// agent are the same player. Two tracks whose frame spans overlap cannot be one
// player and stay separate, and a track without an agent name carries no
// identity at all, so it is never merged.
//
// Merging is not enough on its own: a noisy analysis can produce more players
// than the ten a bundle holds, and deleting the extras removes real positions
// from the frames. The trim therefore remaps those observations onto the nearest
// kept player of the same role when the player was close in space and time, and
// reports what could not be placed in RosterStats.

import (
	"math"
	"sort"
	"strings"
)

const (
	// rosterMergeGapSeconds is the longest silent gap between two same-role,
	// same-agent tracks that still counts as one player. The tracker retires an
	// ID after MaxAge missed frames (2.5 s at the default 2 fps), so a marker
	// coming back inside this window is the same player after a detection gap,
	// not a second one. The window is in seconds and scales with the analysis
	// rate.
	rosterMergeGapSeconds = 5.0
	// rosterIDAgentSeparator keeps the role and agent halves of a merge key
	// apart. Agent slugs cannot contain a NUL byte.
	rosterIDAgentSeparator = "\x00"
)

// rosterTrack summarizes one track ID: its frame span, its role and agent, and
// the evidence the roster ranking uses.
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
}

// rosterPlayer is one player after the merge: a cluster of track IDs that the
// game rules say must be the same player. rep is the earliest ID, which the
// analysis reports for every member.
type rosterPlayer struct {
	role    string
	rep     string
	order   int
	last    int
	frames  int
	score   float64
	members []string
}

// trimRoster merges the track IDs that can only be the same player, keeps the
// most-evidenced attack and defense players, and remaps the observations of the
// players that are not kept onto the nearest kept player of the same role.
//
// The remap is what keeps a label-confused marker in the analysis: an ID that
// the tracker split or the detector only sometimes named still carries real
// positions, and dropping them wholesale is how a ten-player round shrank to
// five positions per frame. An observation is remapped only when the kept
// player was seen close enough in space and time; everything else is dropped
// and counted in the returned RosterStats.
//
// Evidence is the number of frames a player was observed, then its summed
// score, then creation order, so the selection is deterministic and favours
// players that are actually active instead of ones that flashed once.
func trimRoster(frames []Frame, maxRoster int, fps float64) ([]Frame, RosterStats) {
	if maxRoster <= 0 || len(frames) == 0 {
		return frames, RosterStats{}
	}
	tracks := collectRosterTracks(frames)
	if len(tracks) == 0 {
		return frames, RosterStats{}
	}
	players := mergeRosterTracks(tracks, rosterMergeGapFrames(fps))
	kept := selectRosterPlayers(players, maxRoster)

	// Map every surviving ID to the player that represents it.
	playerOf := make(map[string]*rosterPlayer, len(tracks))
	for _, player := range kept {
		for _, id := range player.members {
			playerOf[id] = player
		}
	}
	droppedIDs := len(tracks) - len(playerOf)

	// First pass: keep the selected players' observations, rename merged IDs to
	// their representative, and record where each kept player was seen so the
	// remap pass can find it in time as well as space.
	out := make([]Frame, len(frames))
	history := make(map[string][]rosterPoint, len(kept))
	for i, frame := range frames {
		agents := make([]TrackedAgent, 0, len(frame.Agents))
		emitted := make(map[string]bool, len(frame.Agents))
		for _, agent := range frame.Agents {
			player, ok := playerOf[strings.TrimSpace(agent.ID)]
			if !ok || emitted[player.rep] {
				// A merged player observed through two IDs in one frame is
				// still one marker: keep the first position, which is the
				// representative's own detection order.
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
	// kept same-role player, inside the tracker's gate in space and the merge
	// window in time. Only observations with no such player are dropped.
	gate := rosterRemapGate(fps)
	gap := rosterMergeGapFrames(fps)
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
			player, point, ok := nearestRosterPlayer(kept, history, i, agent, gate, gap)
			if !ok {
				stats.DroppedObservations++
				continue
			}
			stats.RemappedObservations++
			if idx, seen := emitted[player.rep]; seen {
				// The player already has a position this frame: keep the more
				// confident detection instead of emitting the ID twice.
				if agent.Score > out[i].Agents[idx].Score {
					out[i].Agents[idx].X = agent.X
					out[i].Agents[idx].Y = agent.Y
					out[i].Agents[idx].Score = agent.Score
				}
				continue
			}
			out[i].Agents = append(out[i].Agents, TrackedAgent{
				ID:    player.rep,
				Agent: point.agent,
				Role:  player.role,
				X:     agent.X,
				Y:     agent.Y,
				Score: agent.Score,
			})
			emitted[player.rep] = len(out[i].Agents) - 1
		}
	}
	return out, stats
}

// rosterPoint is one kept player's observed position in one frame. It is the
// reference the remap pass compares an unselected observation against, so the
// attribution can survive a frame in which the kept player was not detected.
type rosterPoint struct {
	frame int
	x, y  float64
	agent string
}

// rosterRemapGate returns the spatial attribution radius in normalised minimap
// coordinates. It mirrors the tracker's gate: the default fraction at the 2 fps
// reference rate, widened by 2/fps when the analysis samples less often.
func rosterRemapGate(fps float64) float64 {
	return DefaultMaxDistanceFraction * (gateReferenceFPS / normalizeFPS(fps))
}

// nearestRosterPlayer finds the kept player of the observation's role with a
// position close enough in space and time. Ties go to the spatially nearest
// player, then the nearest in time, then the earlier-created player, so the
// result never depends on map iteration order.
func nearestRosterPlayer(
	kept []*rosterPlayer,
	history map[string][]rosterPoint,
	frame int,
	agent TrackedAgent,
	gate float64,
	gap int,
) (*rosterPlayer, rosterPoint, bool) {
	var (
		best      *rosterPlayer
		bestPoint rosterPoint
		bestDist  = math.Inf(1)
		bestGap   = gap + 1
	)
	for _, player := range kept {
		if player.role != agent.Role {
			continue
		}
		point, ok := nearestRosterPoint(history[player.rep], frame, gap)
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

// nearestRosterPoint returns the recorded position nearest in time to frame,
// when it is no more than gap frames away.
func nearestRosterPoint(points []rosterPoint, frame, gap int) (rosterPoint, bool) {
	i := sort.Search(len(points), func(i int) bool { return points[i].frame >= frame })
	best := -1
	for _, idx := range [...]int{i - 1, i} {
		if idx < 0 || idx >= len(points) {
			continue
		}
		if absInt(points[idx].frame-frame) > gap {
			continue
		}
		if best < 0 || absInt(points[idx].frame-frame) < absInt(points[best].frame-frame) {
			best = idx
		}
	}
	if best < 0 {
		return rosterPoint{}, false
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

// rosterMergeGapFrames converts rosterMergeGapSeconds into frames. The merge
// window has to follow the analysis clock, because a gap is measured in frames
// but is meaningful in seconds.
func rosterMergeGapFrames(fps float64) int {
	fps = normalizeFPS(fps)
	gap := int(math.Round(rosterMergeGapSeconds * fps))
	if gap < 1 {
		gap = 1
	}
	return gap
}

// collectRosterTracks summarizes every ID of the analysis in first-seen order.
func collectRosterTracks(frames []Frame) []*rosterTrack {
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
		}
	}
	return tracks
}

// mergeRosterTracks clusters the tracks that can only be one player.
//
// Tracks are grouped by role and agent (an empty agent has no identity and is
// its own player), ordered by their first frame, and each track joins the most
// recently ended compatible cluster of its group: one whose last frame is before
// the track starts, with at most gap silent frames between them. The earliest ID
// of a cluster becomes its representative.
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
		}
	}
	return players
}

// newRosterPlayer starts a player from one track.
func newRosterPlayer(tr *rosterTrack) *rosterPlayer {
	return &rosterPlayer{
		role:    tr.role,
		rep:     tr.id,
		order:   tr.order,
		last:    tr.last,
		frames:  tr.frames,
		score:   tr.score,
		members: []string{tr.id},
	}
}

// selectRosterPlayers keeps the most-evidenced attack and defense players, at
// most half the bound each. An odd bound gives the extra slot to attack, as the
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
