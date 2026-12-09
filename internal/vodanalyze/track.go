package vodanalyze

import (
	"fmt"
	"math"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/minimap"
	"github.com/sitne/vlreplay/internal/replay"
)

const (
	// gateReferenceFPS calibrates an explicit MaxDistanceFraction override:
	// the fraction is measured at 2 fps, so a lower sampling rate widens it by
	// the same factor the frame interval grew.
	gateReferenceFPS = 2.0
	// reacquireGateFactor widens same-agent reacquire beyond the gate; 2x the
	// gate still refuses a marker that jumped across the minimap.
	reacquireGateFactor = 2.0
	// viewConfidenceFloor is the smallest view-cone confidence that prices a pair.
	viewConfidenceFloor = 0.15
	// agentMismatchPenaltyFraction and roleMismatchPenaltyFraction price a
	// label disagreement, as a fraction of the gate: distance stays the only
	// hard condition.
	agentMismatchPenaltyFraction = 0.5
	roleMismatchPenaltyFraction  = 0.5
	// Appearance and heading adjustments, as fractions of the gate.
	appearanceBonusFraction    = 0.20
	appearanceMismatchFraction = 0.25
	headingPenaltyFraction     = 0.15
	// velocityAlpha smooths the speed estimate; a gap past velocityResetSec or
	// a jump past velocityResetGate clears it.
	velocityAlpha     = 0.45
	velocityResetSec  = 2.5
	velocityResetGate = 2.0
	// maxVelocityLookaheadSec caps extrapolation so a 4-5 s occlusion cannot fling the prediction off the map.
	maxVelocityLookaheadSec = 1.0
	// mobilityReacquireFactor is the wider radius of an agent that can cross
	// ground between samples with a movement ability.
	mobilityReacquireFactor = 4.0
	// recycleGateFactor bounds how far a retired ID is reused for a different
	// agent, as a multiple of the association gate.
	recycleGateFactor = 4.0
)

// track is one live association target. Positions stay in frame pixels; the
// JSON output converts them to normalised map coordinates.
type track struct {
	id       string
	num      int
	agent    string
	role     string
	px       float64
	py       float64
	vx       float64
	vy       float64
	viewDX   float64
	viewDY   float64
	viewConf float64
	score    float64
	last     int
	lastTMs  int64
	// agentVotes and roleVotes are the label evidence seen on this track. The
	// most-seen label wins, so one misread frame cannot rename a player, while
	// a genuinely different label (an agent flipped by both teams' picks, or a
	// role that changes at the side switch) takes over once it is the majority.
	agentVotes map[string]int
	roleVotes  map[string]int
	profiles   agentProfiles
}

// retiredTrack is an ID whose live track expired. A recent retirement is
// reusable with any label; an older one only for the same agent, which is what
// lets a player who was dead or occluded for a while keep its ID instead of
// spending the budget on a new one.
type retiredTrack struct {
	id    string
	num   int
	agent string
	role  string
	px    float64
	py    float64
	at    int
}

// tracker associates minimap candidates across frames.
//
// IDs are a finite resource: a noisy detector emits weak peaks on wall edges,
// so the tracker reuses retired IDs, recycles at the budget, and counts what it cannot place.
type tracker struct {
	maxAge      int
	maxDistance float64
	fps         float64
	uvPerCm     float64
	knifeRunCm  float64
	marginCm    float64
	maxIDs      int
	nextID      int
	tracks      []*track
	retired     []retiredTrack
	profiles    agentProfiles
	dropped     int
}

func newTracker(opts TrackingOptions, fps float64, mapAsset *assets.MapAsset) *tracker {
	maxIDs := opts.MaxIDs
	if maxIDs <= 0 {
		maxIDs = DefaultMaxIDs
	}
	fps = normalizeFPS(fps)
	maxAge := opts.MaxAge
	if maxAge <= 0 {
		maxAge = defaultMaxAgeFrames(fps)
	}
	spec := replay.DefaultMobilitySpec()
	return &tracker{
		maxAge:      maxAge,
		maxDistance: opts.MaxDistanceFraction,
		fps:         fps,
		uvPerCm:     uvPerCmForMap(mapAsset),
		knifeRunCm:  spec.BaseSpeedCmPerSec.KnifeRun,
		marginCm:    spec.TrackerMarginCm,
		maxIDs:      maxIDs,
		profiles:    newAgentProfiles(),
	}
}

// gate returns the association radius in frame pixels for transform: the ground
// a knife-running player covers in one sample plus the tracker margin. An
// explicit MaxDistanceFraction override keeps its 2 fps reference calibration.
func (t *tracker) gate(transform minimap.Transform) float64 {
	fps := normalizeFPS(t.fps)
	if t.maxDistance > 0 {
		return t.maxDistance * float64(transform.Size) * (gateReferenceFPS / fps)
	}
	return (t.knifeRunCm/fps + t.marginCm) * t.uvPerCm * float64(transform.Size)
}

// envelope is the ground a knife-running player can legally cover in dtSec
// plus the tracker margin, in frame pixels: the physical bound reacquire may widen to.
func (t *tracker) envelope(dtSec float64, size int) float64 {
	if t.maxDistance > 0 || size <= 0 {
		return 0
	}
	if dtSec < 0 {
		dtSec = 0
	}
	return (t.knifeRunCm*dtSec + t.marginCm) * t.uvPerCm * float64(size)
}

// move assigns the candidate position to the track at index ti and records the
// candidate's labels in the track's identity vote.
func (t *tracker) move(ti int, c minimap.Candidate, frame int, tMs int64, gate float64) {
	tr := t.tracks[ti]
	tr.observeMotion(c, frame, tMs, gate, t.fps)
	tr.px, tr.py = c.PX, c.PY
	tr.viewDX, tr.viewDY, tr.viewConf = c.ViewDX, c.ViewDY, c.ViewConf
	tr.score = c.AgentScore
	tr.last = frame
	if tMs > 0 {
		tr.lastTMs = tMs
	}
	tr.vote(c)
}

// silentSeconds is the time since the track's last observation; media timestamps win over the frame clock.
func (tr *track) silentSeconds(frame int, fps float64, tMs int64) float64 {
	switch {
	case tMs > 0 && tr.lastTMs > 0:
		return math.Max(0, float64(tMs-tr.lastTMs)/1000)
	case frame > tr.last:
		return float64(frame-tr.last) / normalizeFPS(fps)
	}
	return 0
}

// observeMotion updates the speed estimate from the step to c. A gap or jump
// too large to be walking clears it, so a teleport cannot skew prediction.
func (tr *track) observeMotion(c minimap.Candidate, frame int, tMs int64, gate, fps float64) {
	dt := tr.silentSeconds(frame, fps, tMs)
	dx, dy := c.PX-tr.px, c.PY-tr.py
	if dt > velocityResetSec || math.Hypot(dx, dy) > velocityResetGate*gate {
		tr.vx, tr.vy = 0, 0
		return
	}
	if dt <= 0 {
		return
	}
	vx, vy := dx/dt, dy/dt
	if tr.vx == 0 && tr.vy == 0 {
		tr.vx, tr.vy = vx, vy
		return
	}
	tr.vx += velocityAlpha * (vx - tr.vx)
	tr.vy += velocityAlpha * (vy - tr.vy)
}

// predict extrapolates the track to frame or tMs, at most maxVelocityLookaheadSec ahead.
func (tr *track) predict(frame int, fps float64, tMs int64) (float64, float64) {
	dt := math.Max(0, math.Min(tr.silentSeconds(frame, fps, tMs), maxVelocityLookaheadSec))
	return tr.px + tr.vx*dt, tr.py + tr.vy*dt
}

// newTrack starts a track at the candidate's position and labels.
func newTrack(id string, num int, c minimap.Candidate, frame int, tMs int64, profiles agentProfiles) *track {
	tr := &track{id: id, num: num, px: c.PX, py: c.PY, viewDX: c.ViewDX, viewDY: c.ViewDY, viewConf: c.ViewConf, score: c.AgentScore, last: frame, lastTMs: tMs, profiles: profiles}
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

// updateAt consumes one frame's candidates and returns the tracks observed in
// that frame. A track is emitted only on frames where it was detected; it stays
// alive for maxAge missed frames so a short occlusion keeps the same ID.
//
// Association is a global minimum-cost assignment: the distance gate is the
// only hard condition, and label, appearance, heading and prediction only rank.
func (t *tracker) updateAt(frame int, tMs int64, candidates []minimap.Candidate, transform minimap.Transform) []TrackedAgent {
	transform = transform.Normalized()
	gate := t.gate(transform)
	forbidden := gate * 100
	padCost := gate * 2.5

	active := make([]int, 0, len(t.tracks))
	for ti, tr := range t.tracks {
		if frame-tr.last <= t.maxAge {
			active = append(active, ti)
		}
	}
	emitted := make(map[int]bool, len(t.tracks))
	usedCandidate := make([]bool, len(candidates))
	if len(active) > 0 && len(candidates) > 0 {
		// A square matrix lets the solver leave a track or candidate unmatched
		// through a padCost dummy; a forbidden pair is never chosen over one.
		n := len(active)
		if len(candidates) > n {
			n = len(candidates)
		}
		cost := make([][]float64, n)
		for i := range cost {
			cost[i] = make([]float64, n)
			for j := range cost[i] {
				cost[i][j] = padCost
			}
		}
		for i, ti := range active {
			for j, c := range candidates {
				pair, ok := t.pairCost(t.tracks[ti], c, gate, frame, tMs)
				if !ok {
					pair = forbidden
				}
				cost[i][j] = pair
			}
		}
		for row, col := range solveHungarian(cost) {
			if row >= len(active) || col >= len(candidates) || cost[row][col] >= padCost {
				continue
			}
			usedCandidate[col] = true
			t.move(active[row], candidates[col], frame, tMs, gate)
			emitted[active[row]] = true
		}
	}

	// Every unmatched candidate is placed by, in order of preference: a live
	// same-role same-agent track within the reacquire radius, a retired ID of
	// the same role, a new ID, an expired ID recycled once the budget is spent,
	// or a nearby existing same-role track. Candidate order keeps it
	// deterministic.
	reacquireRadius := gate * reacquireGateFactor
	for ci, c := range candidates {
		if usedCandidate[ci] {
			continue
		}
		usedCandidate[ci] = true
		if ti, ok := t.reacquire(frame, tMs, c, emitted, gate, transform.Size); ok {
			t.move(ti, c, frame, tMs, gate)
			emitted[ti] = true
			continue
		}
		if ri, ok := t.takeRetired(frame, c, gate); ok {
			r := t.retired[ri]
			t.retired = append(t.retired[:ri], t.retired[ri+1:]...)
			t.tracks = append(t.tracks, newTrack(r.id, r.num, c, frame, tMs, t.profiles))
			emitted[len(t.tracks)-1] = true
			continue
		}
		if t.nextID < t.maxIDs {
			t.nextID++
			t.tracks = append(t.tracks, newTrack(fmt.Sprintf("a%d", t.nextID), t.nextID, c, frame, tMs, t.profiles))
			emitted[len(t.tracks)-1] = true
			continue
		}
		// The budget is spent: recycle a retired ID of the role before
		// stapling the marker onto a live track or losing it.
		if ri, ok := t.takeExpired(frame, c, gate); ok {
			r := t.retired[ri]
			t.retired = append(t.retired[:ri], t.retired[ri+1:]...)
			t.tracks = append(t.tracks, newTrack(r.id, r.num, c, frame, tMs, t.profiles))
			emitted[len(t.tracks)-1] = true
			continue
		}
		if ti, ok := t.assignToExisting(frame, c, emitted, reacquireRadius); ok {
			t.move(ti, c, frame, tMs, gate)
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
		vdx, vdy := frameDirToNormDir(tr.viewDX, tr.viewDY, transform.RotK)
		out = append(out, TrackedAgent{
			ID:       tr.id,
			Agent:    tr.agent,
			Role:     tr.role,
			X:        roundCoord(x),
			Y:        roundCoord(y),
			Score:    roundScore(tr.score),
			ViewDX:   roundCoord(vdx),
			ViewDY:   roundCoord(vdy),
			ViewConf: roundScore(tr.viewConf),
		})
	}

	// Retire tracks that missed more than maxAge frames. New and matched
	// tracks have last == frame, so they survive. A retired ID stays available:
	// a recent one for any label, an older one for its own agent.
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
			px:    tr.px,
			py:    tr.py,
			at:    frame,
		})
	}
	t.tracks = kept
	return out
}

// pairCost prices one candidate against one track; ok is false outside the
// gate. Prediction is used only when it beats the raw distance.
func (t *tracker) pairCost(tr *track, c minimap.Candidate, gate float64, frame int, tMs int64) (float64, bool) {
	predX, predY := tr.predict(frame, t.fps, tMs)
	dist := math.Min(math.Hypot(c.PX-tr.px, c.PY-tr.py), math.Hypot(c.PX-predX, c.PY-predY))
	if dist > gate {
		return 0, false
	}
	cost := dist
	if c.Agent != "" && tr.agent != "" && c.Agent != tr.agent {
		cost += gate * agentMismatchPenaltyFraction
	}
	if c.Role != "" && tr.role != "" && c.Role != tr.role {
		cost += gate * roleMismatchPenaltyFraction
	}
	cost += appearanceCost(tr, c, gate)
	if c.ViewConf >= viewConfidenceFloor && tr.viewConf >= viewConfidenceFloor {
		if cos, ok := viewCos(tr.viewDX, tr.viewDY, c.ViewDX, c.ViewDY); ok {
			cost += gate * headingPenaltyFraction * (1 - cos) / 2
		}
	}
	return cost, true
}

// appearanceCost rewards a marker whose template scores put the track's agent
// on top and punishes one where another agent clearly outscores it.
func appearanceCost(tr *track, c minimap.Candidate, gate float64) float64 {
	if tr.agent == "" || len(c.AgentScores) == 0 {
		return 0
	}
	score := c.AgentScores[tr.agent]
	top, better := true, false
	for agent, other := range c.AgentScores {
		if agent == tr.agent {
			continue
		}
		if other > score {
			top = false
		}
		if other >= minimap.StrongFaceScore {
			better = true
		}
	}
	switch {
	case top && score >= minimap.StrongFaceScore:
		return -gate * appearanceBonusFraction
	case score < minimap.MinFaceScore && better:
		return gate * appearanceMismatchFraction
	}
	return 0
}

// viewCos returns the cosine between two view directions.
func viewCos(ax, ay, bx, by float64) (float64, bool) {
	an, bn := math.Hypot(ax, ay), math.Hypot(bx, by)
	if an == 0 || bn == 0 {
		return 0, false
	}
	return math.Max(-1, math.Min(1, (ax*bx+ay*by)/(an*bn))), true
}

// solveHungarian returns the minimum-cost column for each row of a square cost
// matrix, using the Kuhn-Munkres shortest augmenting path form.
func solveHungarian(cost [][]float64) []int {
	n := len(cost)
	assignment := make([]int, n)
	if n == 0 {
		return assignment
	}
	const inf = math.MaxFloat64 / 4
	u := make([]float64, n+1)
	v := make([]float64, n+1)
	p := make([]int, n+1)
	way := make([]int, n+1)
	for i := 1; i <= n; i++ {
		p[0] = i
		j0 := 0
		minv := make([]float64, n+1)
		used := make([]bool, n+1)
		for j := range minv {
			minv[j] = inf
		}
		for {
			used[j0] = true
			i0 := p[j0]
			delta := inf
			j1 := 0
			for j := 1; j <= n; j++ {
				if used[j] {
					continue
				}
				cur := cost[i0-1][j-1] - u[i0] - v[j]
				if cur < minv[j] {
					minv[j] = cur
					way[j] = j0
				}
				if minv[j] < delta {
					delta = minv[j]
					j1 = j
				}
			}
			for j := 0; j <= n; j++ {
				if used[j] {
					u[p[j]] += delta
					v[j] -= delta
				} else {
					minv[j] -= delta
				}
			}
			j0 = j1
			if p[j0] == 0 {
				break
			}
		}
		for {
			j1 := way[j0]
			p[j0] = p[j1]
			j0 = j1
			if j0 == 0 {
				break
			}
		}
	}
	for j := 1; j <= n; j++ {
		if p[j] != 0 {
			assignment[p[j]-1] = j - 1
		}
	}
	return assignment
}

// takeRetired returns the index of the retired ID that should be reused for c.
// A recent retirement is eligible with any agent, because the marker was just
// lost and the role is all the association can trust; an older one only with the
// same agent. Same-agent IDs win, then the most recently retired.
func (t *tracker) takeRetired(frame int, c minimap.Candidate, gate float64) (int, bool) {
	best := -1
	for i, r := range t.retired {
		if r.role != c.Role {
			continue
		}
		same := c.Agent != "" && r.agent == c.Agent
		dt := frame - r.at
		if !same && dt > t.maxAge {
			continue
		}
		dist := math.Hypot(c.PX-r.px, c.PY-r.py)
		if !same && c.Agent != "" && r.agent != "" && c.Agent != r.agent && gate > 0 && dist > gate*recycleGateFactor {
			continue
		}
		if best < 0 {
			best = i
			continue
		}
		cur := t.retired[best]
		curSame := c.Agent != "" && cur.agent == c.Agent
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

// takeExpired returns the longest-retired ID of c's role that is near c or has
// the same agent, so a spent budget cannot recycle a distant player's identity.
// Only IDs retired past maxAge are candidates.
func (t *tracker) takeExpired(frame int, c minimap.Candidate, gate float64) (int, bool) {
	best := -1
	for i, r := range t.retired {
		if r.role != c.Role || frame-r.at <= t.maxAge {
			continue
		}
		same := c.Agent != "" && r.agent == c.Agent
		if !same && math.Hypot(c.PX-r.px, c.PY-r.py) > gate*recycleGateFactor {
			continue
		}
		if best < 0 {
			best = i
			continue
		}
		cur := t.retired[best]
		if r.at < cur.at || (r.at == cur.at && r.num < cur.num) {
			best = i
		}
	}
	return best, best >= 0
}

// reacquire returns the live track of the same role that most plausibly owns
// the candidate within radius, or -1. Only tracks that have not emitted a
// position this frame are eligible; the radius widens to the physical envelope
// after a long silence. A mobility or teleport agent may reacquire up to
// mobilityReacquireFactor times the gate, and others stay at reacquireGateFactor.
func (t *tracker) reacquire(frame int, tMs int64, c minimap.Candidate, emitted map[int]bool, gate float64, size int) (int, bool) {
	spec := replay.DefaultMobilitySpec()
	best := -1
	bestDist := math.Inf(1)
	for ti, tr := range t.tracks {
		if frame-tr.last > t.maxAge || emitted[ti] || tr.role != c.Role {
			continue
		}
		same := c.Agent != "" && tr.agent != "" && c.Agent == tr.agent
		score := 0.0
		if tr.agent != "" {
			score = c.AgentScores[tr.agent]
		}
		radius := gate * reacquireGateFactor
		if env := t.envelope(tr.silentSeconds(frame, t.fps, tMs), size); env > radius {
			radius = env
		}
		if replay.AgentHasMobility(spec, tr.agent) {
			if same || score >= minimap.StrongFaceScore {
				if mobility := gate * mobilityReacquireFactor; mobility > radius {
					radius = mobility
				}
			} else if c.Agent != "" && tr.agent != "" {
				continue
			}
		} else if c.Agent != "" && tr.agent != "" && tr.agent != c.Agent {
			continue
		}
		dist := math.Hypot(c.PX-tr.px, c.PY-tr.py)
		if dist > radius {
			continue
		}
		predX, predY := tr.predict(frame, t.fps, tMs)
		rank := math.Min(dist, math.Hypot(c.PX-predX, c.PY-predY))
		if rank < bestDist {
			best, bestDist = ti, rank
		}
	}
	return best, best >= 0
}

// assignToExisting picks the live track of c's role that most plausibly owns the
// candidate: a same-agent track first, then the nearest one, and only within
// radius. That radius keeps the last-resort assignment from stapling a marker
// onto whichever track of its role happens to be left.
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

func frameDirToNormDir(dx, dy float64, rotK int) (float64, float64) {
	if dx == 0 && dy == 0 {
		return 0, 0
	}
	switch ((rotK % 4) + 4) % 4 {
	case 1:
		return dy, -dx
	case 2:
		return -dx, -dy
	case 3:
		return -dy, dx
	default:
		return dx, dy
	}
}
