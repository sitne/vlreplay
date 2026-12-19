package solver

import "math"

const impossibleCost = 1e9

type indexedObs struct {
	origIdx int
	obs     Observation
}

type slotTracker struct {
	hasPrev  bool
	lastTMs  int64
	lastPos  Vec2
	lastVel  Vec2
	hasView  bool
	lastView float64
}

func hungarian(cost [][]float64) []int {
	nRows := len(cost)
	if nRows == 0 {
		return nil
	}
	nCols := len(cost[0])
	if nCols == 0 {
		out := make([]int, nRows)
		for i := range out {
			out[i] = -1
		}
		return out
	}
	n := max(nRows, nCols)
	a := make([][]float64, n)
	for i := 0; i < n; i++ {
		a[i] = make([]float64, n)
		for j := 0; j < n; j++ {
			if i < nRows && j < nCols {
				a[i][j] = cost[i][j]
			}
		}
	}
	const inf = 1e18
	u, v := make([]float64, n+1), make([]float64, n+1)
	p, way := make([]int, n+1), make([]int, n+1)
	for i := 1; i <= n; i++ {
		p[0] = i
		j0 := 0
		minv := make([]float64, n+1)
		used := make([]bool, n+1)
		for j := 1; j <= n; j++ {
			minv[j] = inf
		}
		for {
			used[j0] = true
			i0, delta, j1 := p[j0], inf, 0
			for j := 1; j <= n; j++ {
				if !used[j] {
					if cur := a[i0-1][j-1] - u[i0] - v[j]; cur < minv[j] {
						minv[j], way[j] = cur, j0
					}
					if minv[j] < delta {
						delta, j1 = minv[j], j
					}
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
	match := make([]int, nRows)
	for i := range match {
		match[i] = -1
	}
	for j := 1; j <= nCols; j++ {
		if p[j] >= 1 && p[j] <= nRows {
			match[p[j]-1] = j - 1
		}
	}
	return match
}

func assignObservations(sorted []indexedObs, input RoundInput, cfg Config, maxSpeed float64) ([NumSlots][]indexedObs, []AssignmentRecord, Diagnostics) {
	var perSlot [NumSlots][]indexedObs
	var records []AssignmentRecord
	var diag Diagnostics
	diag.TotalObservations = len(sorted)
	var trackers [NumSlots]slotTracker

	for i := 0; i < len(sorted); {
		tMs := sorted[i].obs.TMs
		j := i + 1
		for j < len(sorted) && sorted[j].obs.TMs == tMs {
			j++
		}
		group := sorted[i:j]
		i = j
		specSlot, specConf := nearestSpectatedHint(input.SpectatedHints, tMs)
		nObs := len(group)
		nCols := NumSlots + nObs
		cost := make([][]float64, nObs)
		for r, io := range group {
			row := make([]float64, nCols)
			allMasked := true
			for slot := 0; slot < NumSlots; slot++ {
				if isDeadAt(input.DeathIntervals, slot, tMs, cfg.DeathMaskMarginMs) {
					row[slot] = impossibleCost
					continue
				}
				allMasked = false
				row[slot] = computePairCost(io.obs, slot, trackers[slot], input, cfg, specSlot, specConf, maxSpeed)
			}
			if allMasked {
				diag.MaskedByDeath++
			}
			for d := NumSlots; d < nCols; d++ {
				row[d] = cfg.UnassignedCost
			}
			cost[r] = row
		}
		match := hungarian(cost)
		for r, io := range group {
			col, slot, c := match[r], -1, cfg.UnassignedCost
			if col >= 0 && col < NumSlots && cost[r][col] < impossibleCost/2 {
				slot, c = col, cost[r][col]
			}
			if slot == -1 {
				if bestProbSlot := argmaxSlotProb(io.obs.SlotProb); bestProbSlot >= 0 && isDeadAt(input.DeathIntervals, bestProbSlot, tMs, cfg.DeathMaskMarginMs) {
					diag.MaskedByDeath++
				}
			} else {
				perSlot[slot] = append(perSlot[slot], io)
				diag.AssignedObservations++
				if io.obs.Ring == RingWhite && specSlot == slot {
					diag.WhiteRingBindings++
				}
				updateTracker(&trackers[slot], io.obs, maxSpeed)
			}
			records = append(records, AssignmentRecord{TMs: tMs, ObsIndex: io.origIdx, Slot: slot, Cost: c})
		}
	}
	return perSlot, records, diag
}

func computePairCost(obs Observation, slot int, tr slotTracker, input RoundInput, cfg Config, specSlot int, specConf float64, maxSpeed float64) float64 {
	c := 0.0
	probSum := 0.0
	for s := 0; s < NumSlots; s++ {
		if obs.SlotProb[s] > 0 {
			probSum += obs.SlotProb[s]
		}
	}
	if probSum > 0 {
		p := obs.SlotProb[slot] / probSum
		if p < 1e-6 {
			p = 1e-6
		}
		c += cfg.SlotProbWeight * (-math.Log(p))
	}
	if tr.hasPrev {
		if dt := float64(obs.TMs-tr.lastTMs) / 1000.0; dt > 0 {
			effDt := math.Min(dt, 1.0)
			pred := Vec2{X: tr.lastPos.X + tr.lastVel.X*effDt, Y: tr.lastPos.Y + tr.lastVel.Y*effDt}
			dPred, dLast := dist(obs.Pos, pred), dist(obs.Pos, tr.lastPos)
			c += cfg.VelocityWeight * (dPred / 100.0)
			if speed := dLast / dt; speed > maxSpeed*1.35 && dLast > cfg.TeleportDistCm {
				c += 50.0 + (speed-maxSpeed)/100.0
			}
		}
	} else {
		// Prefer continuing an active track over spawning a fresh slot when an
		// observation lacks a strong slot probability or spawn prior.
		if probSum == 0 {
			c += 6.0
		}
		if sh, ok := nearestSpawnHint(input.SpawnHints, slot, obs.TMs); ok {
			c += cfg.SpawnHintBonus * (dist(obs.Pos, sh.Pos) / 300.0) * clamp(sh.Confidence, 0.2, 1.0)
		}
	}
	if tr.hasPrev && tr.hasView && obs.HasView {
		dt := float64(obs.TMs-tr.lastTMs) / 1000.0
		c += (cfg.ViewAngleWeight / (1.0 + math.Max(0, dt))) * (math.Abs(angleDiff(obs.ViewAngleRad, tr.lastView)) / math.Pi)
	}
	if specSlot >= 0 {
		switch obs.Ring {
		case RingWhite:
			if slot == specSlot {
				c -= cfg.WhiteRingPriorBonus * specConf
			} else {
				c += cfg.WhiteRingMismatchPenalty * specConf
			}
		case RingTeam:
			if slot == specSlot {
				c += cfg.WhiteRingMismatchPenalty * 0.25 * specConf
			}
		}
	}
	for _, ad := range input.AbilityDrops {
		if ad.Slot == slot && obs.TMs >= ad.StartMs && obs.TMs <= ad.EndMs && dist(obs.Pos, ad.Pos) <= math.Max(ad.RadiusCm, 1.0) {
			c -= cfg.AbilityDropBonus
			break
		}
	}
	for _, sp := range input.SpikeObs {
		if sp.CarrierSlot == slot {
			dt := obs.TMs - sp.TMs
			if dt < 0 {
				dt = -dt
			}
			if dt <= 250 && dist(obs.Pos, sp.Pos) <= 300.0 {
				c -= cfg.SpikeCarrierBonus * clamp(sp.Confidence, 0.2, 1.0)
				break
			}
		}
	}
	return c
}

func updateTracker(tr *slotTracker, obs Observation, maxSpeed float64) {
	if tr.hasPrev && obs.TMs > tr.lastTMs {
		dt := float64(obs.TMs-tr.lastTMs) / 1000.0
		vx, vy := (obs.Pos.X-tr.lastPos.X)/dt, (obs.Pos.Y-tr.lastPos.Y)/dt
		if spd := math.Hypot(vx, vy); spd > maxSpeed && spd > 0 {
			vx, vy = vx*(maxSpeed/spd), vy*(maxSpeed/spd)
		}
		const alpha = 0.65
		tr.lastVel = Vec2{X: alpha*vx + (1-alpha)*tr.lastVel.X, Y: alpha*vy + (1-alpha)*tr.lastVel.Y}
	}
	tr.hasPrev, tr.lastTMs, tr.lastPos = true, obs.TMs, obs.Pos
	if obs.HasView {
		tr.hasView, tr.lastView = true, obs.ViewAngleRad
	}
}

func nearestSpectatedHint(hints []SpectatedHint, tMs int64) (int, float64) {
	bestDist, bestSlot, bestConf := int64(501), -1, 0.0
	for _, h := range hints {
		if h.Slot < 0 || h.Slot >= NumSlots {
			continue
		}
		d := h.TMs - tMs
		if d < 0 {
			d = -d
		}
		if d < bestDist {
			bestDist, bestSlot = d, h.Slot
			conf := h.Confidence
			if conf <= 0 {
				conf = 1.0
			}
			bestConf = clamp(conf, 0.0, 1.0)
		}
	}
	return bestSlot, bestConf
}

func nearestSpawnHint(hints []SpawnHint, slot int, tMs int64) (SpawnHint, bool) {
	bestDist, found := int64(1501), false
	var best SpawnHint
	for _, h := range hints {
		if h.Slot != slot {
			continue
		}
		d := h.TMs - tMs
		if d < 0 {
			d = -d
		}
		if d < bestDist {
			bestDist, best, found = d, h, true
		}
	}
	return best, found
}

func argmaxSlotProb(probs [NumSlots]float64) int {
	bestSlot, bestVal := -1, 0.0
	for s := 0; s < NumSlots; s++ {
		if probs[s] > bestVal {
			bestVal, bestSlot = probs[s], s
		}
	}
	return bestSlot
}
