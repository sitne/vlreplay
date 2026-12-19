package solver

import "math"

type vec4 [4]float64
type mat4 [4][4]float64

type smoothedNode struct {
	tMs          int64
	obsIndex     int
	pos          Vec2
	vel          Vec2
	hasView      bool
	viewAngleRad float64
	quality      float64
}

func eye4() mat4 {
	return mat4{{1, 0, 0, 0}, {0, 1, 0, 0}, {0, 0, 1, 0}, {0, 0, 0, 1}}
}
func transitionF(dt float64) mat4 {
	return mat4{{1, 0, dt, 0}, {0, 1, 0, dt}, {0, 0, 1, 0}, {0, 0, 0, 1}}
}
func add44(a, b mat4) mat4 {
	var c mat4
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			c[i][j] = a[i][j] + b[i][j]
		}
	}
	return c
}
func sub44(a, b mat4) mat4 {
	var c mat4
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			c[i][j] = a[i][j] - b[i][j]
		}
	}
	return c
}
func mul44(a, b mat4) mat4 {
	var c mat4
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			for k := 0; k < 4; k++ {
				c[i][j] += a[i][k] * b[k][j]
			}
		}
	}
	return c
}
func transpose4(a mat4) mat4 {
	var c mat4
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			c[i][j] = a[j][i]
		}
	}
	return c
}
func mul4v(a mat4, v vec4) vec4 {
	var out vec4
	for i := 0; i < 4; i++ {
		out[i] = a[i][0]*v[0] + a[i][1]*v[1] + a[i][2]*v[2] + a[i][3]*v[3]
	}
	return out
}
func add4v(a, b vec4) vec4 { return vec4{a[0] + b[0], a[1] + b[1], a[2] + b[2], a[3] + b[3]} }
func sub4v(a, b vec4) vec4 { return vec4{a[0] - b[0], a[1] - b[1], a[2] - b[2], a[3] - b[3]} }

func inv44(a mat4) (mat4, bool) {
	var aug [4][8]float64
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			aug[i][j] = a[i][j]
		}
		aug[i][i] += 1e-9
		aug[i][4+i] = 1.0
	}
	for col := 0; col < 4; col++ {
		pivot, maxAbs := col, math.Abs(aug[col][col])
		for r := col + 1; r < 4; r++ {
			if v := math.Abs(aug[r][col]); v > maxAbs {
				maxAbs, pivot = v, r
			}
		}
		if maxAbs < 1e-12 || math.IsNaN(maxAbs) || math.IsInf(maxAbs, 0) {
			return mat4{}, false
		}
		if pivot != col {
			aug[col], aug[pivot] = aug[pivot], aug[col]
		}
		div := aug[col][col]
		for j := 0; j < 8; j++ {
			aug[col][j] /= div
		}
		for r := 0; r < 4; r++ {
			if r == col {
				continue
			}
			factor := aug[r][col]
			for j := 0; j < 8; j++ {
				aug[r][j] -= factor * aug[col][j]
			}
		}
	}
	var inv mat4
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			inv[i][j] = aug[i][4+j]
		}
	}
	return inv, true
}

func deathOccursBetween(deaths []DeathInterval, slot int, t0, t1, marginMs int64) bool {
	for _, d := range deaths {
		if d.Slot != slot {
			continue
		}
		start := d.StartMs - marginMs
		if d.EndMs < d.StartMs {
			if t1 >= start {
				return true
			}
			continue
		}
		if start <= t1 && d.EndMs+marginMs >= t0 {
			return true
		}
	}
	return false
}

func splitIntoSegments(obs []indexedObs, slot int, deaths []DeathInterval, cfg Config, maxSpeed float64) ([][]indexedObs, int) {
	if len(obs) == 0 {
		return nil, 0
	}
	var segments [][]indexedObs
	breaks := 0
	cur := []indexedObs{obs[0]}
	for i := 1; i < len(obs); i++ {
		prev, curr := obs[i-1].obs, obs[i].obs
		dtMs := curr.TMs - prev.TMs
		dtSec := float64(dtMs) / 1000.0
		d := dist(prev.Pos, curr.Pos)
		if dtMs > cfg.MaxGapInterpolateMs ||
			deathOccursBetween(deaths, slot, prev.TMs, curr.TMs, cfg.DeathMaskMarginMs) ||
			(dtSec > 0 && d > maxSpeed*dtSec+cfg.TeleportDistCm) ||
			(dtSec <= 0 && d > cfg.TeleportDistCm) {
			segments = append(segments, cur)
			cur = []indexedObs{obs[i]}
			breaks++
		} else {
			cur = append(cur, obs[i])
		}
	}
	segments = append(segments, cur)
	return segments, breaks
}

func rtsSmoothSegment(seg []indexedObs, cfg Config, maxSpeed float64) []smoothedNode {
	m := len(seg)
	if m == 0 {
		return nil
	}
	if m == 1 {
		o := seg[0].obs
		return []smoothedNode{{tMs: o.TMs, obsIndex: seg[0].origIdx, pos: o.Pos, hasView: o.HasView, viewAngleRad: o.ViewAngleRad, quality: effectiveQuality(o.Quality)}}
	}
	xPred, PPred := make([]vec4, m), make([]mat4, m)
	xUpd, PUpd := make([]vec4, m), make([]mat4, m)
	o0 := seg[0].obs
	r0 := (cfg.MeasNoisePosCm * cfg.MeasNoisePosCm) / effectiveQuality(o0.Quality)
	xUpd[0] = vec4{o0.Pos.X, o0.Pos.Y, 0, 0}
	PUpd[0] = mat4{{r0, 0, 0, 0}, {0, r0, 0, 0}, {0, 0, maxSpeed * maxSpeed, 0}, {0, 0, 0, maxSpeed * maxSpeed}}
	xPred[0], PPred[0] = xUpd[0], PUpd[0]

	for k := 1; k < m; k++ {
		dt := math.Max(1e-4, float64(seg[k].obs.TMs-seg[k-1].obs.TMs)/1000.0)
		F, FT := transitionF(dt), transpose4(transitionF(dt))
		qPos := cfg.ProcessNoisePosCm * cfg.ProcessNoisePosCm * dt
		qVel := cfg.ProcessNoiseVelCm * cfg.ProcessNoiseVelCm * dt
		Q := mat4{{qPos, 0, 0, 0}, {0, qPos, 0, 0}, {0, 0, qVel, 0}, {0, 0, 0, qVel}}
		xp := mul4v(F, xUpd[k-1])
		Pp := add44(mul44(mul44(F, PUpd[k-1]), FT), Q)
		xPred[k], PPred[k] = xp, Pp
		ok := seg[k].obs
		rk := (cfg.MeasNoisePosCm * cfg.MeasNoisePosCm) / effectiveQuality(ok.Quality)
		s00, s01, s10, s11 := Pp[0][0]+rk, Pp[0][1], Pp[1][0], Pp[1][1]+rk
		det := s00*s11 - s01*s10
		if math.Abs(det) < 1e-12 {
			xUpd[k], PUpd[k] = xp, Pp
			continue
		}
		is00, is01, is10, is11 := s11/det, -s01/det, -s10/det, s00/det
		var K [4][2]float64
		for i := 0; i < 4; i++ {
			K[i][0] = Pp[i][0]*is00 + Pp[i][1]*is10
			K[i][1] = Pp[i][0]*is01 + Pp[i][1]*is11
		}
		ix, iy := ok.Pos.X-xp[0], ok.Pos.Y-xp[1]
		var xu vec4
		for i := 0; i < 4; i++ {
			xu[i] = xp[i] + K[i][0]*ix + K[i][1]*iy
		}
		IKH := eye4()
		for i := 0; i < 4; i++ {
			IKH[i][0] -= K[i][0]
			IKH[i][1] -= K[i][1]
		}
		xUpd[k], PUpd[k] = xu, mul44(IKH, Pp)
	}

	xSmooth, PSmooth := make([]vec4, m), make([]mat4, m)
	xSmooth[m-1], PSmooth[m-1] = xUpd[m-1], PUpd[m-1]
	for k := m - 2; k >= 0; k-- {
		dt := math.Max(1e-4, float64(seg[k+1].obs.TMs-seg[k].obs.TMs)/1000.0)
		FT := transpose4(transitionF(dt))
		invP, ok := inv44(PPred[k+1])
		if !ok {
			xSmooth[k], PSmooth[k] = xUpd[k], PUpd[k]
			continue
		}
		G := mul44(mul44(PUpd[k], FT), invP)
		xSmooth[k] = add4v(xUpd[k], mul4v(G, sub4v(xSmooth[k+1], xPred[k+1])))
		PSmooth[k] = add44(PUpd[k], mul44(mul44(G, sub44(PSmooth[k+1], PPred[k+1])), transpose4(G)))
	}

	out := make([]smoothedNode, m)
	for k := 0; k < m; k++ {
		o := seg[k].obs
		px, py, vx, vy := xSmooth[k][0], xSmooth[k][1], xSmooth[k][2], xSmooth[k][3]
		if k > 0 {
			if dt := float64(o.TMs-seg[k-1].obs.TMs) / 1000.0; dt > 0 {
				prev := out[k-1].pos
				dx, dy := px-prev.X, py-prev.Y
				if d := math.Hypot(dx, dy); d > maxSpeed*dt && d > 0 {
					sc := (maxSpeed * dt) / d
					px, py = prev.X+dx*sc, prev.Y+dy*sc
					vx, vy = (px-prev.X)/dt, (py-prev.Y)/dt
				}
			}
		}
		if spd := math.Hypot(vx, vy); spd > maxSpeed && spd > 0 {
			vx, vy = vx*(maxSpeed/spd), vy*(maxSpeed/spd)
		}
		out[k] = smoothedNode{tMs: o.TMs, obsIndex: seg[k].origIdx, pos: Vec2{X: px, Y: py}, vel: Vec2{X: vx, Y: vy}, hasView: o.HasView, viewAngleRad: o.ViewAngleRad, quality: effectiveQuality(o.Quality)}
	}
	return out
}
