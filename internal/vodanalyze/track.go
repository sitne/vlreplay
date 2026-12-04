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

// match is one candidate-to-track distance inside the gate.
type match struct {
	track     int
	candidate int
	distance  float64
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

// move assigns the candidate position to the track at index ti.
func (t *tracker) move(ti int, c minimap.Candidate, frame int) {
	tr := t.tracks[ti]
	tr.px, tr.py = c.PX, c.PY
	tr.score = c.AgentScore
	tr.last = frame
}

// update consumes one frame's candidates and returns the tracks observed in
// that frame. A track is emitted only on frames where it was detected; it stays
// alive for maxAge missed frames so a short occlusion keeps the same ID.
func (t *tracker) update(frame int, candidates []minimap.Candidate, transform minimap.Transform) []TrackedAgent {
	transform = transform.Normalized()
	gate := t.gate(transform)

	// Collect every in-gate pair first, then take the globally shortest
	// matches. Greedy per-candidate matching would let a nearby candidate steal
	// a track from a slightly farther but more plausible one.
	var matches []match
	for ti, tr := range t.tracks {
		if frame-tr.last > t.maxAge {
			continue
		}
		for ci, c := range candidates {
			if c.Agent != tr.agent || c.Role != tr.role {
				continue
			}
			distance := math.Hypot(c.PX-tr.px, c.PY-tr.py)
			if distance <= gate {
				matches = append(matches, match{track: ti, candidate: ci, distance: distance})
			}
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].distance != matches[j].distance {
			return matches[i].distance < matches[j].distance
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
	// same-role ID, a new ID, or an existing same-role track once the ID budget
	// is spent. Candidate order keeps the result deterministic for equal
	// detectors.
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
			t.tracks = append(t.tracks, &track{
				id:    r.id,
				num:   r.num,
				agent: c.Agent,
				role:  c.Role,
				px:    c.PX,
				py:    c.PY,
				score: c.AgentScore,
				last:  frame,
			})
			emitted[len(t.tracks)-1] = true
			continue
		}
		if t.nextID < t.maxIDs {
			t.nextID++
			t.tracks = append(t.tracks, &track{
				id:    fmt.Sprintf("a%d", t.nextID),
				num:   t.nextID,
				agent: c.Agent,
				role:  c.Role,
				px:    c.PX,
				py:    c.PY,
				score: c.AgentScore,
				last:  frame,
			})
			emitted[len(t.tracks)-1] = true
			continue
		}
		// The ID budget is spent: prefer a plausible existing ID of the same
		// role over losing the detection entirely, and count what cannot be
		// placed.
		if ti, ok := t.assignToExisting(c, emitted); ok {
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

// reacquire returns the live track of the same role and agent that most
// plausibly owns the candidate within radius, or -1. Only tracks that have not
// emitted a position this frame are eligible, because one marker cannot belong
// to two IDs.
//
// Unlike assignToExisting, the agent must match too: the goal is to recognise
// the same player after a sparse sample, not to find a slot for an extra
// detection.
func (t *tracker) reacquire(frame int, c minimap.Candidate, emitted map[int]bool, radius float64) (int, bool) {
	best := -1
	bestDist := math.Inf(1)
	for ti, tr := range t.tracks {
		if frame-tr.last > t.maxAge {
			continue
		}
		if emitted[ti] || tr.role != c.Role || tr.agent != c.Agent {
			continue
		}
		dist := math.Hypot(c.PX-tr.px, c.PY-tr.py)
		if dist <= radius && dist < bestDist {
			best, bestDist = ti, dist
		}
	}
	return best, best >= 0
}

// assignToExisting picks the live track of c's role that most plausibly owns
// the candidate: a same-agent track first, then the nearest one. Tracks that
// already emitted a position this frame are not candidates, because one
// marker cannot belong to two IDs.
func (t *tracker) assignToExisting(c minimap.Candidate, emitted map[int]bool) (int, bool) {
	best := -1
	bestDist := math.Inf(1)
	bestSame := false
	for ti, tr := range t.tracks {
		if emitted[ti] || tr.role != c.Role {
			continue
		}
		same := tr.agent == c.Agent
		dist := math.Hypot(c.PX-tr.px, c.PY-tr.py)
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
