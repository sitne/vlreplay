package nativeui

// The ability fidelity passes that need more than the frame state alone: the
// flight trails of projectiles and point utilities (MAP-15/16), the residual
// flight path of a finished projectile (MAP-17) and a point utility's own
// vision cone (MAP-16), all ported from renderer.ts's ability passes
// (drawAbilityFlightTrail, drawResidualFlightPath and drawAbilityVisionCone).
//
// The trail geometry is prepared with the frame visual (visual.go) and only
// painted here; the visibility cone is the one pass that needs the map's wall
// mask and the frame's closed doors, so it is cast lazily once per prepared
// frame and kept in raw UV space (like the player cones and the LOS fields), so
// turning the map or repainting a paused frame costs no rays.
//
// Deviations from the WebView renderer, all documented at their painters:
//   - The vision cone's radial gradient is MyGo's linear path gradient along
//     the middle ray, the same approximation the player cones use (layers.go);
//     a radial fill of an arbitrary path is not available to the painter.
//   - The point utility's cone is gated by 視界表示 and ignored by 壁遮蔽 the
//     same way the player cones are, because both read one wall mask.

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
)

const (
	// abilityConeMaxRangeUv caps a point utility's cone at renderer.ts's
	// `Math.min(0.24, cmToUvRadius(rangeCm, mapAsset))`.
	abilityConeMaxRangeUv = 0.24
	// abilityTrailMoveCm is the per-sample distance the flight trail counts as
	// movement (the idle fade's clock), and abilityTrailMinLengthCm the whole
	// path length below which no trail is drawn: renderer.ts's 15 and 40.
	abilityTrailMoveCm      = 15.0
	abilityTrailMinLengthCm = 40.0
	// abilityTrailIdleFadeMs and abilityTrailIdleStopMs are the non-drone
	// trail's idle window: full alpha up to 1 s, fading to nothing at 2.2 s.
	abilityTrailIdleFadeMs = 1000.0
	abilityTrailIdleStopMs = 2200.0
	// abilityResidualFadeMs is how long a finished projectile's residual path
	// stays visible (renderer.ts's 2.4 s; hovering keeps it).
	abilityResidualFadeMs = 2400.0
)

// abilityHasVisionCone reports whether an ability draws its own vision cone:
// the bundle carried meta.visionRangeCm and meta.visionFovDeg, and the
// ability has a position and a yaw to aim the fan with.
func abilityHasVisionCone(ab *abilityVisual) bool {
	if ab == nil || !ab.hasPos || !ab.hasYaw {
		return false
	}
	return ab.visionRangeCm > 0 && ab.visionFovDeg > 0 &&
		finite(ab.visionRangeCm) && finite(ab.visionFovDeg)
}

// ensureAbilityCones casts the vision fan of every point utility that has one,
// once per prepared frame, as renderer.ts's point-utility pass calls
// computeVisionConeUv. The fan needs the wall mask and the frame's closed
// doors, which the frame visual's builder does not receive, so it is built at
// paint time on whichever goroutine owns the session (the UI thread for the
// screen, the export worker for its snapshot). 壁遮蔽 off means the fan sees
// no walls and no doors, exactly as renderer.ts passes a null mask.
func (p *replaySession) ensureAbilityCones() {
	if p == nil || p.visual == nil || p.mapAsset == nil {
		return
	}
	v := p.visual
	mask := p.wallMask
	if p.display.ignoreWalls {
		mask = nil
	}
	if v.abilityConesBuilt && v.abilityConesMask == mask {
		return
	}
	v.abilityConesBuilt, v.abilityConesMask = true, mask
	if len(v.abilities) == 0 {
		v.abilityCones = nil
		return
	}
	var blockers []uvSegment
	if !p.display.ignoreWalls {
		blockers = closedVisionDoorSegments(v.doors, p.mapAsset)
	}
	v.abilityCones = make([][]mapUV, len(v.abilities))
	for i := range v.abilities {
		av := &v.abilities[i]
		if !abilityHasVisionCone(av) {
			continue
		}
		origin := worldToRawUV(av.x, av.y, p.mapAsset)
		rawAngle := yawDegToRawUVAngle(p.mapAsset, av.yaw)
		rangeUv := math.Min(abilityConeMaxRangeUv, cmToUvRadius(av.visionRangeCm, p.mapAsset))
		if rangeUv <= 0 {
			continue
		}
		fovRad := av.visionFovDeg * math.Pi / 180
		v.abilityCones[i] = computeVisionConeRawUV(origin.u, origin.v, rawAngle,
			fovRad, rangeUv, mask, visionRayCount, blockers)
	}
}

// abilityConePoints returns an ability's prepared raw-UV vision fan, or nil
// when it draws none. It builds the frame's cones on first use.
func (p *replaySession) abilityConePoints(index int, ab *abilityVisual) []mapUV {
	if !abilityHasVisionCone(ab) {
		return nil
	}
	p.ensureAbilityCones()
	if p.visual == nil || index < 0 || index >= len(p.visual.abilityCones) {
		return nil
	}
	return p.visual.abilityCones[index]
}

// drawAbilityVisionCone paints a point utility's wall-occluded vision fan
// (MAP-16) as renderer.ts's drawAbilityVisionCone does: a team-coloured
// gradient from the ability outwards and a dashed outline. The fan is kept in
// raw UV space, so the painter rotates it with the map. Emphasized (hovered or
// owner-focused) draws the brighter 0.34 start alpha.
//
// Deviation: the TS pass fills a radial gradient; MyGo can only fill an
// arbitrary path with a linear gradient, so this runs the gradient along the
// fan's middle ray, from the start alpha at the origin to 0.02 at the far edge
// — the same approximation the player cones use (layers.go's file comment).
func (p *replaySession) drawAbilityVisionCone(pt *ui.Painter, vp mapViewport, index int,
	ab *abilityVisual, emphasized bool) {
	points := p.abilityConePoints(index, ab)
	if len(points) < 3 {
		return
	}
	origin := rotateUV(points[0], p.rotation)
	ox := float32(vp.originX + origin.u*vp.size)
	oy := float32(vp.originY + origin.v*vp.size)
	path := (&ui.Path{}).MoveTo(ox, oy)
	for _, point := range points[1:] {
		uv := rotateUV(point, p.rotation)
		path.LineTo(float32(vp.originX+uv.u*vp.size), float32(vp.originY+uv.v*vp.size))
	}
	path.Close()
	if len(points) < 1+visionRayCount/2+1 {
		return
	}
	middle := rotateUV(points[1+visionRayCount/2], p.rotation)
	dx, dy := middle.u-origin.u, middle.v-origin.v
	if math.Hypot(dx, dy) < 1e-9 {
		return
	}
	angle := math.Atan2(dx, -dy) * 180 / math.Pi
	startAlpha := float32(0.24)
	if emphasized {
		startAlpha = 0.34
	}
	col := abilityBadgeRing(ab.team, parseColor(ab.color, teamColor(ab.team)))
	pt.FillPathGradient(path, ui.LinearGradient{
		Angle: float32(angle),
		From:  col.Alpha(startAlpha),
		To:    col.Alpha(0.02),
	})
	pt.StrokePath(path.Dash(0, 4, 4), 1, col.Alpha(0.48))
}

// abilityFlightTrail returns the drawn flight trail of one ability at tMs, as
// renderer.ts's drawAbilityFlightTrail builds it: the spawn point (inside the
// window), the tracks inside the window and the ability's current position,
// then the total-distance floor and the non-drone idle fade. points are world
// positions; alpha is the trail's own opacity; ok is false when nothing is
// drawn.
func abilityFlightTrail(ab *abilityVisual, tMs int64) (points [][2]float64, alpha float64, ok bool) {
	if ab == nil {
		return nil, 0, false
	}
	isDrone := ab.category == replay.CategoryDrone
	window := abilityTrailWindowMs(ab.category)

	type sample struct {
		t    int64
		x, y float64
	}
	samples := make([]sample, 0, len(ab.tracks)+2)
	if ab.hasSpawnPos && float64(tMs-ab.spawnMs) <= window {
		samples = append(samples, sample{t: ab.spawnMs, x: ab.spawnPos[0], y: ab.spawnPos[1]})
	}
	for _, track := range ab.tracks {
		if track.t > tMs || float64(tMs-track.t) > window {
			continue
		}
		samples = append(samples, sample{t: track.t, x: track.x, y: track.y})
	}
	if ab.hasPos {
		samples = append(samples, sample{t: tMs, x: ab.x, y: ab.y})
	}
	if len(samples) < 2 {
		return nil, 0, false
	}
	total := 0.0
	lastMove := samples[0].t
	points = make([][2]float64, len(samples))
	for i := range samples {
		points[i] = [2]float64{samples[i].x, samples[i].y}
		if i == 0 {
			continue
		}
		step := math.Hypot(samples[i].x-samples[i-1].x, samples[i].y-samples[i-1].y)
		total += step
		if step >= abilityTrailMoveCm {
			lastMove = samples[i].t
		}
	}
	if total < abilityTrailMinLengthCm {
		return nil, 0, false
	}
	alpha = 1
	if !isDrone {
		idle := float64(tMs - lastMove)
		if idle > abilityTrailIdleStopMs {
			return nil, 0, false
		}
		if idle > abilityTrailIdleFadeMs {
			alpha = 1 - (idle-abilityTrailIdleFadeMs)/(abilityTrailIdleStopMs-abilityTrailIdleFadeMs)
		}
	}
	return points, alpha, true
}

// drawAbilityFlightTrail paints a projectile's or point utility's flight trail
// (MAP-15/16) as renderer.ts draws it: a dark casing, then the team-coloured
// line (solid for a drone, dashed for the rest) fading with the idle window,
// and the spawn dot. A hovered ability draws it gold (renderer.ts passes only
// isHovered to this pass).
func (p *replaySession) drawAbilityFlightTrail(pt *ui.Painter, vp mapViewport,
	ab *abilityVisual, hovered bool) {
	points, alpha, ok := abilityFlightTrail(ab, p.visual.tMs)
	if !ok {
		return
	}
	canvas := worldPointsToCanvas(p, vp, points)
	if len(canvas) < 2 {
		return
	}
	isDrone := ab.category == replay.CategoryDrone
	col := abilityBadgeRing(ab.team, parseColor(ab.color, teamColor(ab.team)))
	if hovered {
		col = ui.Hex(colorGold)
	}
	path := (&ui.Path{}).MoveTo(canvas[0][0], canvas[0][1])
	for _, point := range canvas[1:] {
		path.LineTo(point[0], point[1])
	}
	darkAlpha, darkWidth := float32(0.68), float32(3.8)
	lineWidth, dotRadius := float32(2.1), float32(2.6)
	if isDrone {
		darkAlpha, darkWidth = 0.72, 4.4
		lineWidth, dotRadius = 2.3, 3.0
	}
	pt.StrokePath(path, darkWidth, ui.Hex(colorAbilityBadge).Alpha(darkAlpha*float32(alpha)))
	if isDrone {
		pt.StrokePath(path, lineWidth, col.Alpha(float32(alpha)))
	} else {
		pt.StrokePath(path.Dash(0, 6, 4), lineWidth, col.Alpha(float32(alpha)))
	}
	origin := (&ui.Path{}).Circle(canvas[0][0], canvas[0][1], dotRadius)
	pt.FillPath(origin, col.Alpha(float32(alpha)))
	pt.StrokePath(origin, 1, ui.Hex(colorBGDeep).Alpha(float32(alpha)))
}

// drawResidualFlightPath paints a finished projectile's residual flight path
// (MAP-17), as renderer.ts's drawResidualFlightPath does: the meta.flightPath
// polyline, dashed in the ability's colour, from its end time for 2.4 s (a
// hover keeps it and brightens it).
func (p *replaySession) drawResidualFlightPath(pt *ui.Painter, vp mapViewport,
	ab *abilityVisual, hovered bool) {
	if ab == nil || !ab.hasFlight || len(ab.flightPath) < 2 {
		return
	}
	if p.visual.tMs < ab.flightEndMs {
		return
	}
	ageMs := float64(p.visual.tMs - ab.flightEndMs)
	if ageMs > abilityResidualFadeMs && !hovered {
		return
	}
	alpha := 0.68 - 0.52*math.Min(1, ageMs/abilityResidualFadeMs)
	if hovered {
		alpha = 0.95
	}
	canvas := worldPointsToCanvas(p, vp, ab.flightPath)
	if len(canvas) < 2 {
		return
	}
	col := abilityBadgeRing(ab.team, parseColor(ab.color, teamColor(ab.team)))
	if hovered {
		col = ui.Hex(colorGold)
	}
	path := (&ui.Path{}).MoveTo(canvas[0][0], canvas[0][1])
	for _, point := range canvas[1:] {
		path.LineTo(point[0], point[1])
	}
	pt.StrokePath(path, 3.8, ui.Hex(colorAbilityBadge).Alpha(float32(0.68*alpha)))
	pt.StrokePath(path.Dash(0, 5, 4), 2.0, col.Alpha(float32(alpha)))
	pt.FillPath((&ui.Path{}).Circle(canvas[0][0], canvas[0][1], 2.6), col.Alpha(float32(alpha)))
}

// drawAbilityArrowHead is the ability passes' arrowhead (renderer.ts's
// drawArrowHead): a filled triangle whose tip sits radius+6 from the centre and
// whose base is radius-1, aimed along angle. It is the projectile's and the
// steered point utility's facing mark, distinct from the player icon's arrow.
func drawAbilityArrowHead(pt *ui.Painter, cx, cy float32, angle float64, radius float32, c ui.Color) {
	if radius < 1 || !finite(float64(cx)) || !finite(float64(cy)) || !finite(angle) {
		return
	}
	const spread = 0.42
	tipDist := radius + 6
	baseDist := radius - 1
	path := (&ui.Path{})
	path.MoveTo(cx+float32(math.Cos(angle))*tipDist, cy+float32(math.Sin(angle))*tipDist)
	path.LineTo(cx+float32(math.Cos(angle-spread))*baseDist, cy+float32(math.Sin(angle-spread))*baseDist)
	path.LineTo(cx+float32(math.Cos(angle+spread))*baseDist, cy+float32(math.Sin(angle+spread))*baseDist)
	path.Close()
	pt.FillPath(path, c)
}

// abilityShowsYawArrow reports whether a point utility draws its yaw arrowhead
// (MAP-16): renderer.ts shows it for a drone, Spycam, turret or a bundle-steered
// ability.
func abilityShowsYawArrow(ab *abilityVisual) bool {
	if ab == nil || !ab.hasYaw {
		return false
	}
	switch ab.category {
	case replay.CategoryDrone, replay.CategoryTurret:
		return true
	}
	return ab.name == "Spycam" || ab.steered
}

// abilityProjectileFlying reports whether a projectile is still moving, which
// is when renderer.ts draws its yaw arrowhead: the last track is at most 100 ms
// old.
func abilityProjectileFlying(ab *abilityVisual, tMs int64) bool {
	if ab == nil || !ab.hasYaw || len(ab.tracks) == 0 {
		return false
	}
	return tMs <= ab.tracks[len(ab.tracks)-1].t+100
}
