package vodanalyze

import (
	"fmt"
	"math"
	"sort"

	"github.com/sitne/vlreplay/internal/minimap"
)

const (
	// gateReferenceFPS is the sampling rate the association gate is calibrated
	// at. A marker's plausible displacement between two samples is proportional
	// to the time between them, so the pixel gate has to scale with 1/fps. At
	// the production VOD rate of 1 fps the unscaled DefaultMaxDistanceFraction
	// gate is about 21 px on a 413 px minimap, while a walking player covers
	// roughly 40 px in one second: the gate rejected the same marker on every
	// step and split one player into a chain of IDs. Scaling the gate by
	// gateReferenceFPS/fps widens it to about 41 px at 1 fps.
	gateReferenceFPS = 2.0
	// reacquireGateFactor widens the same-agent reacquire radius beyond the
	// association gate. A candidate that misses the gate by a small margin is
	// much more likely to be the same player between two sparse samples than a
	// new player, and within one role an agent is unique per team, so the wider
	// radius cannot merge two different players. The factor is deliberately
	// small: 2x the gate still refuses a marker that jumped across the minimap.
	reacquireGateFactor = 2.0
	// agentMismatchPenaltyFraction and roleMismatchPenaltyFraction price a
	// label disagreement into the association cost, as a fraction of the gate.
	// The distance gate stays the only hard condition: a marker one template
	// misread or a ring read as the other team still continues its track, while
	// a same-label candidate at a comparable distance wins the assignment.
	agentMismatchPenaltyFraction = 0.5
	roleMismatchPenaltyFraction  = 0.5
)

// track is one live association target. Positions stay in frame pixels; the
// JSON output converts them to normalised map coordinates.
type track struct {
	id    string
	num   int
	agent string
	role  string
	px    float64
	py    float64
	score float64
	last  int
	// agentVotes and roleVotes are the label evidence seen on this track. The
	// most-seen label wins, so one misread frame cannot rename a player, while
	// a genuinely different label (an agent flipped by both teams' picks, or a
	// role that changes at the side switch) takes over once it is the majority.
	agentVotes map[string]int
	roleVotes  map[string]int
	profiles   agentProfiles
}

// retiredTrack is an ID whose live track expired. It stays reusable for
// maxAge frames so a marker that was lost and found again keeps its ID
// instead of consuming a new one.
type retiredTrack struct {
	id    string
	num   int
	agent string
	role  string
	at    int
}

// match is one candidate-to-track assignment inside the gate. Cost is the
// distance plus the label-mismatch penalties; it ranks the globally shortest
// assignments.
type match struct {
	track     int
	candidate int
	cost      float64
}

// tracker associates minimap candidates across frames.
//
// IDs are a finite resource: the detector can emit a weak peak on every wall
// edge, and a ten-minute analysis of a noisy broadcast would otherwise issue
// thousands of IDs and overflow the replay bundle's roster. The tracker
// therefore reuses a retired ID of the same role, stops creating IDs at
// maxIDs, and finally drops (and counts) candidates it cannot place.
type tracker struct {
	maxAge      int
	maxDistance float64
	fps         float64
	maxIDs      int
	nextID      int
	tracks      []*track
	retired     []retiredTrack
	profiles    agentProfiles
	dropped     int
}

func newTracker(opts TrackingOptions, fps float64) *tracker {
	maxIDs := opts.MaxIDs
	if maxIDs <= 0 {
		maxIDs = DefaultMaxIDs
	}
	return &tracker{
		maxAge:      opts.MaxAge,
		maxDistance: opts.MaxDistanceFraction,
		fps:         normalizeFPS(fps),
		maxIDs:      maxIDs,
		profiles:    newAgentProfiles(),
	}
}

// gate returns the association radius in frame pixels for transform. The
// fraction is measured at gateReferenceFPS, so a lower sampling rate widens the
// gate by the same factor the frame interval grew.
func (t *tracker) gate(transform minimap.Transform) float64 {
	fps := t.fps
	if math.IsNaN(fps) || math.IsInf(fps, 0) || fps <= 0 {
		fps = DefaultFPS
	}
	return t.maxDistance * float64(transform.Size) * (gateReferenceFPS / fps)
}

// move assigns the candidate position to the track at index ti and records the
// candidate's labels in the track's identity vote.
func (t *tracker) move(ti int, c minimap.Candidate, frame int) {
	tr := t.tracks[ti]
	tr.px, tr.py = c.PX, c.PY
	tr.score = c.AgentScore
	tr.last = frame
	tr.vote(c)
}

// newTrack starts a track at the candidate's position and labels.
func newTrack(id string, num int, c minimap.Candidate, frame int, profiles agentProfiles) *track {
	tr := &track{id: id, num: num, px: c.PX, py: c.PY, score: c.AgentScore, last: frame, profiles: profiles}
	tr.vote(c)
	return tr
}

// vote records one observation's labels and moves the track to the majority
// label. An empty agent means "no label was confirmed" rather than a name, so
// it is never counted and the track keeps the last name it had.
func (tr *track) vote(c minimap.Candidate) {
	if c.Role != "" {
		if tr.roleVotes == nil {
			tr.roleVotes = make(map[string]int, 2)
		}
		tr.roleVotes[c.Role]++
		tr.role = majorityLabel(tr.roleVotes, tr.role)
	}
	if c.Agent != "" {
		if tr.agentVotes == nil {
			tr.agentVotes = make(map[string]int, 2)
		}
		tr.agentVotes[c.Agent]++
		tr.agent = majorityLabel(tr.agentVotes, tr.agent)
	}
	tr.profiles.observe(tr.id, c.AgentScores)
}

// majorityLabel returns the most-observed label. A tie keeps the current label,
// and a tie between two other labels is broken lexicographically, so the choice
// never depends on map iteration order.
func majorityLabel(votes map[string]int, current string) string {
	best := current
	bestCount := votes[current]
	for label, count := range votes {
		if label == current {
			continue
		}
		if count > bestCount {
			best, bestCount = label, count
			continue
		}
		if count == bestCount && best != current && label < best {
			best = label
		}
	}
	return best
}

// update consumes one frame's candidates and returns the tracks observed in
// that frame. A track is emitted only on frames where it was detected; it stays
// alive for maxAge missed frames so a short occlusion keeps the same ID.
//
// Association is proximity-first: the only hard condition is the distance gate.
// A label mismatch adds a penalty to the assignment cost, so a candidate of the
// other team or a misread agent continues the nearby track instead of starting
// a new ID. The track then updates its labels by majority, which is what keeps
// a one-frame misread from renaming the player.
func (t *tracker) update(frame int, candidates []minimap.Candidate, transform minimap.Transform) []TrackedAgent {
	transform = transform.Normalized()
	gate := t.gate(transform)
	agentPenalty := gate * agentMismatchPenaltyFraction
	rolePenalty := gate * roleMismatchPenaltyFraction

	// Collect every in-gate pair first, then take the globally cheapest
	// matches. Greedy per-candidate matching would let a nearby candidate steal
	// a track from a slightly farther but better-labelled one.
	var matches []match
	for ti, tr := range t.tracks {
		if frame-tr.last > t.maxAge {
			continue
		}
		for ci, c := range candidates {
			distance := math.Hypot(c.PX-tr.px, c.PY-tr.py)
			if distance > gate {
				continue
			}
			cost := distance
			if c.Agent != "" && tr.agent != "" && c.Agent != tr.agent {
				cost += agentPenalty
			}
			if c.Role != "" && tr.role != "" && c.Role != tr.role {
				cost += rolePenalty
			}
			matches = append(matches, match{track: ti, candidate: ci, cost: cost})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].cost != matches[j].cost {
			return matches[i].cost < matches[j].cost
		}
		if matches[i].track != matches[j].track {
			return matches[i].track < matches[j].track
		}
		return matches[i].candidate < matches[j].candidate
	})

	usedTrack := make([]bool, len(t.tracks))
	usedCandidate := make([]bool, len(candidates))
	emitted := make(map[int]bool, len(t.tracks))
	for _, m := range matches {
		if usedTrack[m.track] || usedCandidate[m.candidate] {
			continue
		}
		usedTrack[m.track] = true
		usedCandidate[m.candidate] = true
		t.move(m.track, candidates[m.candidate], frame)
		emitted[m.track] = true
	}

	// Every unmatched candidate is placed by, in order of preference: a live
	// same-role same-agent track within the wider reacquire radius, a retired
	// same-role ID, a new ID, or an existing same-role track that is close
	// enough once the ID budget is spent. Candidate order keeps the result
	// deterministic for equal detectors.
	//
	// The reacquire step is what stops one marker from becoming two IDs: a
	// candidate just outside the gate is still the same player when the agent
	// matches, and creating a new ID there would split the player for the rest
	// of the analysis because the old ID stays alive for MaxAge frames.
	reacquireRadius := gate * reacquireGateFactor
	for ci, c := range candidates {
		if usedCandidate[ci] {
			continue
		}
		usedCandidate[ci] = true
		if ti, ok := t.reacquire(frame, c, emitted, reacquireRadius); ok {
			t.move(ti, c, frame)
			emitted[ti] = true
			continue
		}
		if ri, ok := t.takeRetired(frame, c); ok {
			r := t.retired[ri]
			t.retired = append(t.retired[:ri], t.retired[ri+1:]...)
			t.tracks = append(t.tracks, newTrack(r.id, r.num, c, frame, t.profiles))
			emitted[len(t.tracks)-1] = true
			continue
		}
		if t.nextID < t.maxIDs {
			t.nextID++
			t.tracks = append(t.tracks, newTrack(fmt.Sprintf("a%d", t.nextID), t.nextID, c, frame, t.profiles))
			emitted[len(t.tracks)-1] = true
			continue
		}
		// The ID budget is spent: prefer a plausible existing ID of the same
		// role over losing the detection entirely, and count what cannot be
		// placed.
		if ti, ok := t.assignToExisting(frame, c, emitted, reacquireRadius); ok {
			t.move(ti, c, frame)
			emitted[ti] = true
			continue
		}
		t.dropped++
	}

	out := make([]TrackedAgent, 0, len(t.tracks))
	for i, tr := range t.tracks {
		if !emitted[i] {
			continue
		}
		x, y := transform.FrameToNorm(tr.px, tr.py)
		out = append(out, TrackedAgent{
			ID:    tr.id,
			Agent: tr.agent,
			Role:  tr.role,
			X:     roundCoord(x),
			Y:     roundCoord(y),
			Score: roundScore(tr.score),
		})
	}

	// Retire tracks that missed more than maxAge frames. New and matched
	// tracks have last == frame, so they survive. The retired ID stays
	// reusable for another maxAge frames.
	kept := t.tracks[:0]
	for _, tr := range t.tracks {
		if frame-tr.last <= t.maxAge {
			kept = append(kept, tr)
			continue
		}
		t.retired = append(t.retired, retiredTrack{
			id:    tr.id,
			num:   tr.num,
			agent: tr.agent,
			role:  tr.role,
			at:    frame,
		})
	}
	t.tracks = kept
	t.expireRetired(frame)
	return out
}

// takeRetired returns the index of the retired ID that should be reused for c.
// Same-agent IDs are preferred, then the most recently retired one, so a lost
// marker keeps its identity when it comes back.
func (t *tracker) takeRetired(frame int, c minimap.Candidate) (int, bool) {
	best := -1
	for i, r := range t.retired {
		if frame-r.at > t.maxAge || r.role != c.Role {
			continue
		}
		if best < 0 {
			best = i
			continue
		}
		cur := t.retired[best]
		same, curSame := r.agent == c.Agent, cur.agent == c.Agent
		switch {
		case same != curSame:
			if same {
				best = i
			}
		case r.at > cur.at:
			best = i
		case r.at == cur.at && r.num < cur.num:
			best = i
		}
	}
	return best, best >= 0
}

// reacquire returns the live track of the same role that most plausibly owns
// the candidate within radius, or -1. Only tracks that have not emitted a
// position this frame are eligible, because one marker cannot belong to two
// IDs. A known agent must match; an empty one is unknown, not a disagreement,
// so a frame the margin check refused can still continue its player's track.
func (t *tracker) reacquire(frame int, c minimap.Candidate, emitted map[int]bool, radius float64) (int, bool) {
	best := -1
	bestDist := math.Inf(1)
	for ti, tr := range t.tracks {
		if frame-tr.last > t.maxAge {
			continue
		}
		if emitted[ti] || tr.role != c.Role {
			continue
		}
		if c.Agent != "" && tr.agent != "" && tr.agent != c.Agent {
			continue
		}
		dist := math.Hypot(c.PX-tr.px, c.PY-tr.py)
		if dist <= radius && dist < bestDist {
			best, bestDist = ti, dist
		}
	}
	return best, best >= 0
}

// assignToExisting picks the live track of c's role that most plausibly owns the
// candidate: a same-agent track first, then the nearest one, and only within
// radius. That radius is what keeps the last-resort assignment from stapling a
// marker onto whichever track of its role happens to be left.
func (t *tracker) assignToExisting(frame int, c minimap.Candidate, emitted map[int]bool, radius float64) (int, bool) {
	best := -1
	bestDist := math.Inf(1)
	bestSame := false
	for ti, tr := range t.tracks {
		if emitted[ti] || tr.role != c.Role || frame-tr.last > t.maxAge {
			continue
		}
		dist := math.Hypot(c.PX-tr.px, c.PY-tr.py)
		if dist > radius {
			continue
		}
		same := tr.agent == c.Agent
		switch {
		case best < 0:
			best, bestDist, bestSame = ti, dist, same
		case same != bestSame:
			if same {
				best, bestDist, bestSame = ti, dist, same
			}
		case dist < bestDist:
			best, bestDist = ti, dist
		}
	}
	return best, best >= 0
}

// expireRetired drops IDs that have been reusable for longer than maxAge
// frames. Expired IDs are never reissued: nextID only grows, so an ID stays
// unique for the whole analysis.
func (t *tracker) expireRetired(frame int) {
	kept := t.retired[:0]
	for _, r := range t.retired {
		if frame-r.at <= t.maxAge {
			kept = append(kept, r)
		}
	}
	t.retired = kept
}
