package vodanalyze

// Roster assembly: turn the tracker's IDs into the ten players a replay bundle
// can hold. An ID is not a player: a marker that steps past the gate, or is lost
// longer than MaxAge, starts a second ID, and vodreplay allocates one bundle slot
// per ID.
//
// The game rule makes the merge safe: each team picks a given agent at most
// once, so two non-overlapping tracks with the same role and agent are one
// player. Overlapping tracks are two players, and a track without an agent name
// carries no identity.
//
// A merged-away ID still carries real positions, so its observations are
// remapped onto the nearest kept player of the same role within the spatial
// gate, however far apart in time the two were seen. RosterStats reports what
// could not be placed.

import (
	"math"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

const (
	// rosterMergeGapSeconds is the longest silent gap between two same-role,
	// same-agent tracks that still count as one player.
	rosterMergeGapSeconds = float64(replay.DefaultBuyPhaseMs) / 1000
	// rosterRoundSlotSeconds approximates one round cycle: the buy phase plus
	// the live round, so coverage separates a whole-match player from a few
	// dense rounds.
	rosterRoundSlotSeconds = float64(replay.DefaultBuyPhaseMs+replay.DefaultRoundMs) / 1000
	// rosterIDAgentSeparator keeps the role and agent halves of a merge key
	// apart. Agent slugs cannot contain a NUL byte.
	rosterIDAgentSeparator = "\x00"
	// rosterTeleportGapSeconds is the window treated as one live round: a
	// same-agent jump across the map inside it is two mislabeled players, not
	// one player teleporting, unless the agent names a mobility ability.
	rosterTeleportGapSeconds = 4.0
)

// rosterSpace is the map scale and identity context for physical checks. A
// zero asset keeps the fallback scale and skips map links.
type rosterSpace struct {
	asset   *assets.MapAsset
	mapSlug string
	uvPerCm float64
}

func newRosterSpace(asset *assets.MapAsset, mapSlug string) rosterSpace {
	return rosterSpace{asset: asset, mapSlug: mapSlug, uvPerCm: uvPerCmForMap(asset)}
}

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
	// firstPos and lastPos are the track's first and last marker positions in
	// normalized map coordinates, the endpoints the teleport check compares.
	firstPos [2]float64
	lastPos  [2]float64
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
	lastPos [2]float64
	members []string
	slots   map[int]struct{}
}

// trimRoster merges the track IDs that can only be the same player, keeps the
// attack and defense players with the widest coverage, and remaps the
// observations of the players that are not kept onto the nearest kept player of
// the same role. Evidence is covered round slots times observed frames, then
// summed score, then creation order, so the selection is deterministic.
func trimRoster(frames []Frame, maxRoster int, fps float64) ([]Frame, RosterStats) {
	return trimRosterOn(frames, maxRoster, fps, newRosterSpace(nil, ""))
}

// trimRosterOn runs the roster bound with the map scale and slug physical
// identity checks need.
func trimRosterOn(frames []Frame, maxRoster int, fps float64, space rosterSpace) ([]Frame, RosterStats) {
	if maxRoster <= 0 || len(frames) == 0 {
		return frames, RosterStats{}
	}
	slotFrames := rosterSlotFrames(fps)
	tracks := collectRosterTracks(frames, slotFrames)
	if len(tracks) == 0 {
		return frames, RosterStats{}
	}
	players := mergeRosterTracks(tracks, rosterMergeGapFrames(fps), normalizeFPS(fps), space)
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
	gate := rosterRemapGate(fps, space.uvPerCm)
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
			player, point, ok := nearestRosterPlayer(kept, history, i, agent, gate, true)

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
// coordinates: one sample of knife-run ground plus the tracker margin.
func rosterRemapGate(fps, uvPerCm float64) float64 {
	spec := replay.DefaultMobilitySpec()
	return (spec.BaseSpeedCmPerSec.KnifeRun/normalizeFPS(fps) + spec.TrackerMarginCm) * uvPerCm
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
// follows the analysis clock.
func rosterMergeGapFrames(fps float64) int {
	return int(math.Round(rosterMergeGapSeconds * normalizeFPS(fps)))
}

// rosterSlotFrames converts rosterRoundSlotSeconds into frames, so coverage
// counts time rather than samples.
func rosterSlotFrames(fps float64) int {
	return int(math.Round(rosterRoundSlotSeconds * normalizeFPS(fps)))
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
			if tr.frames == 1 {
				tr.firstPos = [2]float64{agent.X, agent.Y}
			}
			tr.lastPos = [2]float64{agent.X, agent.Y}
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
// cluster becomes its representative. Inside one live round a same-agent jump
// across the map is not a merge: two mislabeled non-mobility players would fuse
// into a teleport, so those tracks stay separate.
func mergeRosterTracks(tracks []*rosterTrack, gap int, fps float64, space rosterSpace) []*rosterPlayer {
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
	spec := replay.DefaultMobilitySpec()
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
				if isRosterTeleport(spec, tr, player, fps, space) {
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
			target.lastPos = tr.lastPos
			target.members = append(target.members, tr.id)
			for slot := range tr.slots {
				target.slots[slot] = struct{}{}
			}
		}
	}
	return players
}

// isRosterTeleport reports whether rejoining tr after player would move a
// non-mobility agent beyond the world-cm envelope inside one live round.
func isRosterTeleport(spec replay.MobilitySpec, tr *rosterTrack, player *rosterPlayer, fps float64, space rosterSpace) bool {
	gapFrames := float64(tr.first-player.last) / normalizeFPS(fps)
	if gapFrames > rosterTeleportGapSeconds {
		return false
	}
	if replay.AgentHasMobility(spec, tr.agent) {
		return false
	}
	dtMs := int64(math.Round(gapFrames * 1000))
	if dtMs < 1 {
		dtMs = 1
	}
	from, ok := rosterWorldPoint(player.lastPos, space.asset)
	if !ok {
		return false
	}
	to, ok := rosterWorldPoint(tr.firstPos, space.asset)
	if !ok {
		return false
	}
	check := replay.CheckPhysicalMoveEnvelope(spec, replay.MoveCheckInput{
		AgentName: tr.agent,
		MapSlug:   space.mapSlug,
		FromCm:    from,
		ToCm:      to,
		DtMs:      dtMs,
	}, false)
	return !check.Plausible
}

// rosterWorldPoint converts normalised map coordinates to world centimetres,
// the inverse of viewer.WorldToRawUV.
func rosterWorldPoint(pos [2]float64, mapAsset *assets.MapAsset) ([2]float64, bool) {
	if math.IsNaN(pos[0]) || math.IsNaN(pos[1]) || math.IsInf(pos[0], 0) || math.IsInf(pos[1], 0) {
		return [2]float64{}, false
	}
	if mapAsset == nil {
		return [2]float64{pos[0] / fallbackUVPerCm, pos[1] / fallbackUVPerCm}, true
	}
	xm, ym := mapAsset.XMultiplier, mapAsset.YMultiplier
	if xm == 0 || math.IsNaN(xm) || math.IsInf(xm, 0) {
		xm = fallbackUVPerCm
	}
	if ym == 0 || math.IsNaN(ym) || math.IsInf(ym, 0) {
		ym = -fallbackUVPerCm
	}
	worldX := (pos[1] - mapAsset.YScalarToAdd) / ym
	worldY := (pos[0] - mapAsset.XScalarToAdd) / xm
	if math.IsNaN(worldX) || math.IsInf(worldX, 0) || math.IsNaN(worldY) || math.IsInf(worldY, 0) {
		return [2]float64{}, false
	}
	return [2]float64{worldX, worldY}, true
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
		lastPos: tr.lastPos,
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
