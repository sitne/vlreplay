package vodreplay

import (
	"math"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

const minViewConfidence = 0.15

const (
	maxInterpolatedGapMs int64 = 5000
)

type resolvedTrackPoint struct {
	trackPoint
	worldX    float64
	worldY    float64
	snapBreak bool
	ruleTag   string
}

func resolveRoundTrajectories(round replay.Round, tracks [][]trackPoint, cfg buildConfig) [][]resolvedTrackPoint {
	numPlayers := len(tracks)
	winStart := round.ResetMs - cfg.maxGap
	winEnd := round.EndMs + cfg.maxGap
	frameStep := cfg.frameStep
	if frameStep <= 0 {
		frameStep = DefaultFrameStepMs
	}
	maxGapMs := cfg.maxGap
	if maxGapMs <= 0 {
		maxGapMs = DefaultMaxSampleGapMs
	}

	windowed := make([][]trackPoint, numPlayers)
	for slot := 0; slot < numPlayers; slot++ {
		tr := tracks[slot]
		lo := sort.Search(len(tr), func(k int) bool { return tr[k].tMs >= winStart })
		hi := sort.Search(len(tr), func(k int) bool { return tr[k].tMs > winEnd })
		if lo < hi {
			cp := make([]trackPoint, hi-lo)
			copy(cp, tr[lo:hi])
			windowed[slot] = cp
		}
	}

	spec := replay.DefaultMobilitySpec()
	mapSlug := mapSlugFromAsset(cfg.mapAsset)
	teamSpeedBuff := teamSpeedBuffByStartTeam(cfg.players)

	repairTeamTrackSwaps(windowed, cfg.players, cfg.mapAsset, mapSlug, spec, teamSpeedBuff, frameStep)

	resolved := make([][]resolvedTrackPoint, numPlayers)
	for slot := 0; slot < numPlayers; slot++ {
		agentName := playerAgentKey(cfg.players, slot)
		allowBuff := false
		if slot < len(cfg.players) {
			allowBuff = teamSpeedBuff[cfg.players[slot].StartTeam]
		}
		pts := lintSlotTrajectory(windowed[slot], round.ResetMs, round.BuyEndMs, agentName, mapSlug, cfg.mapAsset, spec, allowBuff, frameStep, maxGapMs, cfg.ultGate(round.Index, slot))
		resolved[slot] = smoothResolvedTrack(pts)
	}
	return resolved
}

func mapSlugFromAsset(m *assets.MapAsset) string {
	if m == nil {
		return ""
	}
	if strings.TrimSpace(m.DisplayName) != "" {
		return strings.ToLower(strings.TrimSpace(m.DisplayName))
	}
	return strings.ToLower(strings.TrimSpace(m.MapURL))
}

func playerAgentKey(players []replay.Player, slot int) string {
	if slot < 0 || slot >= len(players) {
		return ""
	}
	if s := strings.TrimSpace(players[slot].AgentName); s != "" {
		return s
	}
	return strings.TrimSpace(players[slot].DeveloperName)
}

func teamSpeedBuffByStartTeam(players []replay.Player) map[string]bool {
	byTeam := make(map[string][]string, 2)
	for i := range players {
		team := players[i].StartTeam
		byTeam[team] = append(byTeam[team], playerAgentKey(players, i))
	}
	out := make(map[string]bool, len(byTeam))
	for team, agents := range byTeam {
		out[team] = replay.TeamHasSpeedBuffAgent(agents)
	}
	return out
}

func repairTeamTrackSwaps(
	windowed [][]trackPoint,
	players []replay.Player,
	mapAsset *assets.MapAsset,
	mapSlug string,
	spec replay.MobilitySpec,
	teamSpeedBuff map[string]bool,
	frameStep int64,
) {
	if mapAsset == nil || len(windowed) < 2 {
		return
	}
	crossTimeMs := frameStep
	crossDistCm := spec.BaseSpeedCmPerSec.KnifeRun*float64(crossTimeMs)/1000.0 + spec.TrackerMarginCm
	const swapMargin = 320.0
	for a := 0; a < len(windowed); a++ {
		if len(windowed[a]) < 3 {
			continue
		}
		for b := a + 1; b < len(windowed); b++ {
			if len(windowed[b]) < 3 {
				continue
			}
			if a < len(players) && b < len(players) && players[a].StartTeam != "" && players[b].StartTeam != "" &&
				players[a].StartTeam != players[b].StartTeam {
				continue
			}
			agentA := playerAgentKey(players, a)
			agentB := playerAgentKey(players, b)
			buff := false
			if a < len(players) {
				buff = teamSpeedBuff[players[a].StartTeam]
			}
			ia, ib := 1, 1
			for ia < len(windowed[a])-1 && ib < len(windowed[b])-1 {
				pa := windowed[a][ia]
				pb := windowed[b][ib]
				if pa.tMs < pb.tMs-crossTimeMs {
					ia++
					continue
				}
				if pb.tMs < pa.tMs-crossTimeMs {
					ib++
					continue
				}
				ax, ay, okA := normToWorld(pa.u, pa.v, mapAsset)
				bx, by, okB := normToWorld(pb.u, pb.v, mapAsset)
				if !okA || !okB || math.Hypot(ax-bx, ay-by) > crossDistCm {
					if pa.tMs <= pb.tMs {
						ia++
					} else {
						ib++
					}
					continue
				}
				prevA, nextA := windowed[a][ia-1], windowed[a][ia+1]
				prevB, nextB := windowed[b][ib-1], windowed[b][ib+1]
				if nextA.tMs-pa.tMs > 2000 || nextB.tMs-pb.tMs > 2000 {
					ia++
					ib++
					continue
				}
				keepCost := transitionNLL(prevA, pa, nextA, agentA, mapSlug, mapAsset, spec, buff) +
					transitionNLL(prevB, pb, nextB, agentB, mapSlug, mapAsset, spec, buff)
				swapCost := transitionNLL(prevA, pa, nextB, agentA, mapSlug, mapAsset, spec, buff) +
					transitionNLL(prevB, pb, nextA, agentB, mapSlug, mapAsset, spec, buff)
				if swapCost+swapMargin < keepCost && swapCost < keepCost*0.65 {
					tailA := append([]trackPoint(nil), windowed[a][ia+1:]...)
					tailB := append([]trackPoint(nil), windowed[b][ib+1:]...)
					windowed[a] = append(windowed[a][:ia+1], tailB...)
					windowed[b] = append(windowed[b][:ib+1], tailA...)
				}
				ia++
				ib++
			}
		}
	}
}

func transitionNLL(
	prev, cur, next trackPoint,
	agentName, mapSlug string,
	mapAsset *assets.MapAsset,
	spec replay.MobilitySpec,
	allowBuff bool,
) float64 {
	px, py, ok0 := normToWorld(prev.u, prev.v, mapAsset)
	cx, cy, ok1 := normToWorld(cur.u, cur.v, mapAsset)
	nx, ny, ok2 := normToWorld(next.u, next.v, mapAsset)
	if !ok0 || !ok1 || !ok2 {
		return 1e6
	}
	dtPrev := float64(cur.tMs-prev.tMs) / 1000.0
	dtNext := next.tMs - cur.tMs
	if dtNext <= 0 {
		return 1e6
	}
	res := replay.CheckPhysicalMoveEnvelope(spec, replay.MoveCheckInput{
		AgentName: agentName,
		MapSlug:   mapSlug,
		FromCm:    [2]float64{cx, cy},
		ToCm:      [2]float64{nx, ny},
		DtMs:      dtNext,
	}, allowBuff)

	cost := 0.0
	if !res.Plausible {
		cost += 10000.0 + (res.DistanceCm - res.MaxAllowCm)
	} else if res.IsTeleport {
		cost += 1500.0
	}

	predX, predY := cx, cy
	if dtPrev >= 0.05 && dtPrev <= 1.5 {
		vx := (cx - px) / dtPrev
		vy := (cy - py) / dtPrev
		speed := math.Hypot(vx, vy)
		maxV := replay.AgentMaxNormalSpeedCmPerSec(spec, agentName, allowBuff)
		if speed > maxV && speed > 0 {
			scale := maxV / speed
			vx *= scale
			vy *= scale
		}
		dtNextSec := math.Min(1.2, float64(dtNext)/1000.0)
		predX += vx * dtNextSec
		predY += vy * dtNextSec
	}
	cost += math.Hypot(nx-predX, ny-predY)

	if cur.viewConf >= minViewConfidence && next.viewConf >= minViewConfidence {
		cLen := math.Hypot(cur.viewDX, cur.viewDY)
		nLen := math.Hypot(next.viewDX, next.viewDY)
		if cLen > 0 && nLen > 0 {
			cosD := (cur.viewDX*next.viewDX + cur.viewDY*next.viewDY) / (cLen * nLen)
			if cosD < -1 {
				cosD = -1
			} else if cosD > 1 {
				cosD = 1
			}
			cost += 120.0 * (1.0 - cosD)
		}
	}
	return cost
}

func lintSlotTrajectory(
	points []trackPoint,
	roundResetMs, roundBuyEndMs int64,
	agentName, mapSlug string,
	mapAsset *assets.MapAsset,
	spec replay.MobilitySpec,
	allowBuff bool,
	frameStep int64,
	maxGapMs int64,
	ult ...*ultTeleportGate,
) []resolvedTrackPoint {
	if len(points) == 0 || mapAsset == nil {
		return nil
	}
	proj := make([]resolvedTrackPoint, 0, len(points))
	for _, p := range points {
		wx, wy, ok := normToWorld(p.u, p.v, mapAsset)
		if !ok {
			continue
		}
		proj = append(proj, resolvedTrackPoint{
			trackPoint: p,
			worldX:     wx,
			worldY:     wy,
			ruleTag:    "base",
		})
	}
	if len(proj) == 0 {
		return nil
	}

	out := make([]resolvedTrackPoint, 0, len(proj))
	out = append(out, proj[0])
	lastAbilityAt := make(map[string]int64, 4)
	usedPerRound := make(map[string]int, 4)

	for i := 1; i < len(proj); i++ {
		prev := out[len(out)-1]
		cur := proj[i]
		dtMs := cur.tMs - prev.tMs
		if dtMs <= 0 {
			continue
		}
		if prev.tMs < roundResetMs && cur.tMs >= roundResetMs {
			out = out[:0]
			usedPerRound = make(map[string]int, 4)
			lastAbilityAt = make(map[string]int64, 4)
			cur.snapBreak = false
			cur.ruleTag = "respawn"
			out = append(out, cur)
			continue
		}
		res := replay.CheckPhysicalMoveEnvelope(spec, replay.MoveCheckInput{
			AgentName: agentName,
			MapSlug:   mapSlug,
			FromCm:    [2]float64{prev.worldX, prev.worldY},
			ToCm:      [2]float64{cur.worldX, cur.worldY},
			DtMs:      dtMs,
		}, allowBuff)

		maxSpeed := replay.AgentMaxNormalSpeedCmPerSec(spec, agentName, allowBuff)
		normalReach := maxSpeed*float64(dtMs)/1000.0 + spec.TrackerMarginCm

		if res.Plausible && res.Reason == "base" {
			if res.DistanceCm > normalReach {
				continue
			}
			cur.ruleTag = "base"
			out = append(out, cur)
			continue
		}

		if isRoundStartRelocation(cur.tMs, roundResetMs, roundBuyEndMs, res, spec) {
			if isBounceBackSpike(proj, i, prev, spec, agentName, allowBuff, maxGapMs, frameStep) {
				continue
			}
			out = out[:0]
			cur.snapBreak = true
			cur.ruleTag = "gap"
			out = append(out, cur)
			continue
		}

		if res.Plausible {
			ultWindow := -1
			gateByUlt := false
			if len(ult) > 0 && ult[0] != nil && isGlobalTeleportAbility(spec, res.AbilityID) {
				ultWindow = ult[0].match(cur.tMs)
				if ultWindow < 0 {
					continue
				}
				gateByUlt = true
			}
			if !gateByUlt {
				if res.MaxPerRound > 0 && usedPerRound[res.AbilityID] >= res.MaxPerRound {
					continue
				}
				if res.CooldownMs > 0 {
					if last, ok := lastAbilityAt[res.AbilityID]; ok && cur.tMs-last < res.CooldownMs {
						continue
					}
				}
			}
			if res.IsTeleport || res.DistanceCm > 1000 {
				if isBounceBackSpike(proj, i, prev, spec, agentName, allowBuff, maxGapMs, frameStep) {
					continue
				}
				if res.IsTeleport && i+1 < len(proj) {
					need := 2
					if i+2 >= len(proj) {
						need = 1
					}
					if !isSettledAtDestination(proj, i, need, spec, agentName, allowBuff) {
						continue
					}
				}
			}
			cur.snapBreak = res.IsTeleport
			cur.ruleTag = res.Reason
			if res.IsTeleport {
				instant := replay.CheckPhysicalMoveEnvelope(spec, replay.MoveCheckInput{
					AgentName: agentName,
					MapSlug:   mapSlug,
					FromCm:    [2]float64{prev.worldX, prev.worldY},
					ToCm:      [2]float64{cur.worldX, cur.worldY},
					DtMs:      frameStep,
				}, allowBuff)
				if !instant.Plausible {
					cur.ruleTag = "gap"
				}
			}
			if gateByUlt {
				ult[0].claim(ultWindow)
			}
			if res.AbilityID != "" {
				lastAbilityAt[res.AbilityID] = cur.tMs
				usedPerRound[res.AbilityID]++
			}
			out = append(out, cur)
			continue
		}

		if res.DistanceCm > normalReach {
			continue
		}
		if isBounceBackSpike(proj, i, prev, spec, agentName, allowBuff, maxGapMs, frameStep) {
			continue
		}
		if !isSettledAtDestination(proj, i, 2, spec, agentName, allowBuff) {
			continue
		}
		cur.snapBreak = true
		cur.ruleTag = "gap"
		out = append(out, cur)
	}
	if len(out) > 0 && out[len(out)-1].tMs < roundResetMs {
		return nil
	}
	return out
}

func roundStartRelocationEndMs(roundResetMs, roundBuyEndMs int64) int64 {
	end := roundResetMs + 2000
	if roundBuyEndMs > end {
		end = roundBuyEndMs
	}
	return end
}

func isRoundStartRelocation(
	tMs, roundResetMs, roundBuyEndMs int64,
	res replay.MoveCheckResult,
	spec replay.MobilitySpec,
) bool {
	if tMs < roundResetMs || tMs >= roundStartRelocationEndMs(roundResetMs, roundBuyEndMs) {
		return false
	}
	if res.Reason == "base" || strings.HasPrefix(res.Reason, "map-link:") {
		return false
	}
	return !res.Plausible || isGlobalTeleportAbility(spec, res.AbilityID)
}

func isGlobalTeleportAbility(spec replay.MobilitySpec, abilityID string) bool {
	if abilityID == "" {
		return false
	}
	found := false
	for _, am := range spec.Agents {
		for _, ab := range am.Abilities {
			if ab.ID != abilityID {
				continue
			}
			if !ab.Global || !ab.Teleport {
				return false
			}
			found = true
		}
	}
	return found
}

func isBounceBackSpike(
	proj []resolvedTrackPoint,
	idx int,
	prev resolvedTrackPoint,
	spec replay.MobilitySpec,
	agentName string,
	allowBuff bool,
	maxGapMs, frameStep int64,
) bool {
	cur := proj[idx]
	if maxGapMs <= 0 {
		maxGapMs = DefaultMaxSampleGapMs
	}
	if frameStep <= 0 {
		frameStep = DefaultFrameStepMs
	}
	lookaheadMs := maxGapMs + frameStep
	if lookaheadMs < 1800 {
		lookaheadMs = 1800
	}
	maxSpeed := replay.AgentMaxNormalSpeedCmPerSec(spec, agentName, allowBuff)
	for look := 1; idx+look < len(proj); look++ {
		nxt := proj[idx+look]
		dtFromCur := nxt.tMs - cur.tMs
		if dtFromCur <= 0 {
			continue
		}
		if dtFromCur > lookaheadMs {
			break
		}
		dtSincePrev := nxt.tMs - prev.tMs
		distToPrev := math.Hypot(nxt.worldX-prev.worldX, nxt.worldY-prev.worldY)
		distFromCur := math.Hypot(nxt.worldX-cur.worldX, nxt.worldY-cur.worldY)
		normalReachFromPrev := maxSpeed*math.Max(0.05, float64(dtSincePrev)/1000.0) + spec.TrackerMarginCm
		if distToPrev <= normalReachFromPrev && distFromCur > 800 {
			return true
		}
	}
	return false
}

func isSettledAtDestination(
	proj []resolvedTrackPoint,
	idx, need int,
	spec replay.MobilitySpec,
	agentName string,
	allowBuff bool,
) bool {
	cur := proj[idx]
	maxSpeed := replay.AgentMaxNormalSpeedCmPerSec(spec, agentName, allowBuff)
	sustained := 0
	for look := 1; look <= 4 && idx+look < len(proj); look++ {
		nxt := proj[idx+look]
		dtMs := nxt.tMs - cur.tMs
		if dtMs <= 0 || dtMs > 3500 {
			break
		}
		allow := maxSpeed*(float64(dtMs)/1000.0) + spec.TrackerMarginCm + 250
		if math.Hypot(nxt.worldX-cur.worldX, nxt.worldY-cur.worldY) <= allow {
			sustained++
			if sustained >= need {
				return true
			}
		}
	}
	return false
}

func smoothResolvedTrack(pts []resolvedTrackPoint) []resolvedTrackPoint {
	if len(pts) < 3 {
		return pts
	}
	out := make([]resolvedTrackPoint, len(pts))
	copy(out, pts)
	for i := 1; i < len(pts)-1; i++ {
		a, b, c := pts[i-1], pts[i], pts[i+1]
		if b.snapBreak || c.snapBreak {
			continue
		}
		if b.tMs-a.tMs > 1100 || c.tMs-b.tMs > 1100 {
			continue
		}
		if math.Hypot(b.worldX-a.worldX, b.worldY-a.worldY) < 850 &&
			math.Hypot(c.worldX-b.worldX, c.worldY-b.worldY) < 850 {
			out[i].u = 0.2*a.u + 0.6*b.u + 0.2*c.u
			out[i].v = 0.2*a.v + 0.6*b.v + 0.2*c.v
			out[i].worldX = 0.2*a.worldX + 0.6*b.worldX + 0.2*c.worldX
			out[i].worldY = 0.2*a.worldY + 0.6*b.worldY + 0.2*c.worldY
		}
	}
	return out
}

func sampleResolvedTrackAt(points []resolvedTrackPoint, tMs, maxGapMs int64, walk walkEnvelope) (float64, float64, bool) {
	n := len(points)
	if n == 0 {
		return 0, 0, false
	}
	if maxGapMs < 0 {
		maxGapMs = 0
	}
	i := sort.Search(n, func(k int) bool { return points[k].tMs > tMs })
	switch {
	case i == 0:
		first := points[0]
		if absI64(first.tMs-tMs) > maxGapMs {
			return 0, 0, false
		}
		return first.worldX, first.worldY, true
	case i == n:
		last := points[n-1]
		if absI64(last.tMs-tMs) > maxGapMs {
			return last.worldX, last.worldY, false
		}
		return last.worldX, last.worldY, true
	}

	lo, hi := points[i-1], points[i]
	if tMs == lo.tMs {
		return lo.worldX, lo.worldY, true
	}
	if tMs == hi.tMs {
		return hi.worldX, hi.worldY, true
	}
	gap := hi.tMs - lo.tMs
	if hi.snapBreak || gap > maxInterpolatedGapMs || gap <= 0 ||
		math.Hypot(hi.worldX-lo.worldX, hi.worldY-lo.worldY) > walk.reachCm(gap) {
		return lo.worldX, lo.worldY, false
	}
	alpha := float64(tMs-lo.tMs) / float64(gap)
	if walk.nav != nil && walk.mapAsset != nil &&
		!walk.nav.lineClearUV(lo.u, lo.v, hi.u, hi.v) {
		if path := walk.nav.PathUV(lo.u, lo.v, hi.u, hi.v); len(path) > 0 {
			u, v := walk.nav.SamplePath(path, alpha)
			if x, y, ok := normToWorld(u, v, walk.mapAsset); ok {
				return x, y, true
			}
		}
	}
	return lo.worldX + (hi.worldX-lo.worldX)*alpha, lo.worldY + (hi.worldY-lo.worldY)*alpha, true
}

func sampleResolvedYawAt(points []resolvedTrackPoint, tMs, maxGapMs int64, m *assets.MapAsset) (float64, bool) {
	if len(points) == 0 {
		return 0, false
	}
	i := sort.Search(len(points), func(k int) bool { return points[k].tMs >= tMs })
	best := -1
	bestDt := maxGapMs + 1
	for _, idx := range []int{i - 1, i} {
		if idx < 0 || idx >= len(points) {
			continue
		}
		if points[idx].viewConf < minViewConfidence || (points[idx].viewDX == 0 && points[idx].viewDY == 0) {
			continue
		}
		dt := absI64(points[idx].tMs - tMs)
		if dt < bestDt {
			bestDt = dt
			best = idx
		}
	}
	if best < 0 {
		return 0, false
	}
	return rawUVVecToYawDeg(points[best].viewDX, points[best].viewDY, m)
}
