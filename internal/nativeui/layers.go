package nativeui

// The four WebView renderer layers the native map now paints: vision cones
// (renderer §5), movement trails (§6), shot tracers (§7) and the wall mask they
// are occluded by (src/lib/visibility.ts). The layer geometry is built once per
// prepared frame — in prepare for the screen and in exportSnapshot.frameAt for
// the video export — so a Draw callback only paints values, never samples the
// replay; the painters here are shared by both render paths.
//
// Deviations from the WebView renderer, all deliberate:
//   - The cone fill is the WebView's radial gradient (team colour at 0.34/0.36
//     alpha at the player, 0.03 at the cone's edge) approximated with MyGo's
//     linear path gradient along the cone's facing axis, from the start alpha at
//     the origin to the end alpha at the far edge: the endpoints match the TS
//     gradient on the centre ray, while the side rays (which project shorter on
//     that axis) stay slightly brighter than the TS radial fade. A concentric
//     six-band fill was the first implementation and painted the same picture,
//     but cost ~9 ms a frame for ten cones in MyGo's software renderer — the
//     single gradient fill is what keeps the map at 60 fps.
//   - The cone is kept in raw UV space and rotated by the painter (the WebView
//     pre-rotates it), so turning the map with R costs no rebuild.
//   - Trails are resampled every 100 ms from the pose source instead of walking
//     the WebView's own samples (v2t snapshots / vlrr movement frames), and are
//     split on jumps above 800 cm in |dx|+|dy| — the vlrr split radius; v2t
//     splits at 900, a difference the 100 ms resampling hides. A teleport still
//     splits because its pose snaps across the jump.
//   - A trail also splits on an invalid pose sample (before the round's first
//     movement frame, or a pose gap), as the vlrr sampler splits on its
//     not-alive flag.

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

const (
	// trailWindowMs is how much movement the WebView trails show, trailSampleMs
	// the resampling step and trailJumpCm the |dx|+|dy| jump that splits a
	// polyline.
	trailWindowMs = 6000.0
	trailSampleMs = 100.0
	trailJumpCm   = 800.0

	// tracerFadeMs and tracerLengthCm are renderer §7's 260 ms fade and the
	// 2600 cm the tracer runs when the shot carries a direction but no target.
	tracerFadeMs   = 260.0
	tracerLengthCm = 2600.0
)

// visionCone is one player's vision cone in raw UV space: points[0] is the
// player and the rest are the 34 ray endpoints. It is kept raw so the painter
// can rotate it with the map (see rotateUV), which is also what lets a map
// rotation reuse the prepared frame.
type visionCone struct {
	team   string
	points []mapUV
}

// trailLine is one continuous piece of a player's movement trail: world points
// for one player (the team picks its colour), split on jumps and gaps.
type trailLine struct {
	team   string
	points [][2]float64
}

// frameLayers is the geometry of the map layers that need more than the frame
// state (the pose source for trails, the map art and wall mask for cones).
// buildFrameVisual fills the frame-only layers (shots); prepare and the export
// renderer add these.
type frameLayers struct {
	cones  []visionCone
	trails []trailLine
}

// buildFrameLayers computes the cone and trail geometry of one frame. mapAsset
// is the map whose art the cones relate to, display is the layer visibility,
// roundResetMs and samplePose are the trail window's lower bound and the pose
// sampler (normally Bundle.PoseAt for the round). A nil sampler or a disabled
// toggle skips that layer, so a frame with both layers off allocates nothing.
// The cones stay in raw UV space (the painter rotates them), which is why the
// map's rotation is not an input.
func buildFrameLayers(frame *replay.FrameState, mapAsset *assets.MapAsset,
	display renderDisplay, mask *wallMask, roundResetMs int64,
	samplePose func(float64) []replay.Pose) frameLayers {
	var layers frameLayers
	if frame == nil || mapAsset == nil {
		return layers
	}
	if !display.hideVision {
		coneMask := mask
		var blockers []uvSegment
		if display.ignoreWalls {
			// 壁遮蔽 off: the cones ignore the minimap and the doors entirely,
			// as renderer.ts passes null when wallOcclusion is off.
			coneMask = nil
		} else {
			blockers = closedDoorSegments(frame.ActiveDoors, mapAsset)
		}
		layers.cones = buildVisionCones(frame, mapAsset, coneMask, blockers)
	}
	if !display.hideTrails && samplePose != nil {
		layers.trails = buildTrailLines(frame, roundResetMs, samplePose)
	}
	return layers
}

// buildVisionCones casts one cone per living player with a valid pose, as
// renderer §5 does: origin from worldToRawUV, raw angle from the yaw, the fixed
// 96 degree / 0.175 UV fan, occluded by mask and blockerSegments.
func buildVisionCones(frame *replay.FrameState, m *assets.MapAsset, mask *wallMask,
	blockerSegments []uvSegment) []visionCone {
	var cones []visionCone
	for i := range frame.Players {
		ps := &frame.Players[i]
		if !ps.Alive || !ps.Pose.Valid {
			continue
		}
		if !finite(ps.Pose.X) || !finite(ps.Pose.Y) || !finite(ps.Pose.Yaw) {
			continue
		}
		origin := worldToRawUV(ps.Pose.X, ps.Pose.Y, m)
		rawAngle := yawDegToRawUVAngle(m, ps.Pose.Yaw)
		pts := computeVisionConeRawUV(origin.u, origin.v, rawAngle, visionFOVRad,
			visionRangeUV, mask, visionRayCount, blockerSegments)
		if len(pts) < 3 {
			continue
		}
		cones = append(cones, visionCone{team: ps.Team, points: pts})
	}
	return cones
}

// buildTrailLines samples the last six seconds of each living player's pose and
// builds the movement polylines renderer §6 draws. The window starts at the
// round's reset (max(round.resetMs, tMs-6000), as the WebView clamps it) and is
// sampled every 100 ms, including the current time. A sample that is missing
// (the pose is invalid) ends the current polyline, and a jump above 800 cm
// starts a new one, exactly as the WebView's trail samplers split.
func buildTrailLines(frame *replay.FrameState, roundResetMs int64,
	samplePose func(float64) []replay.Pose) []trailLine {
	if frame == nil || samplePose == nil {
		return nil
	}
	endMs := float64(frame.TMs)
	startMs := endMs - trailWindowMs
	if reset := float64(roundResetMs); startMs < reset {
		startMs = reset
	}
	if endMs <= startMs {
		return nil
	}

	var alive [10]bool
	var team [10]string
	tracked := false
	for i := range frame.Players {
		ps := &frame.Players[i]
		slot := ps.Player.Slot
		if slot < 0 || slot >= len(alive) || !ps.Alive {
			continue
		}
		alive[slot] = true
		team[slot] = ps.Team
		tracked = true
	}
	if !tracked {
		return nil
	}

	type run struct {
		team string
		pts  [][2]float64
	}
	runs := make([]run, len(alive))
	lines := make([]trailLine, 0, len(alive))
	flush := func(slot int) {
		r := &runs[slot]
		if len(r.pts) >= 2 {
			lines = append(lines, trailLine{team: r.team, points: r.pts})
		}
		r.pts = nil
	}
	sample := func(tMs float64) {
		poses := samplePose(tMs)
		for slot := 0; slot < len(alive); slot++ {
			if !alive[slot] {
				continue
			}
			if slot >= len(poses) {
				flush(slot)
				continue
			}
			pose := &poses[slot]
			if !pose.Valid || !finite(pose.X) || !finite(pose.Y) {
				flush(slot)
				continue
			}
			r := &runs[slot]
			if len(r.pts) > 0 {
				last := r.pts[len(r.pts)-1]
				if math.Abs(pose.X-last[0])+math.Abs(pose.Y-last[1]) > trailJumpCm {
					flush(slot)
				}
			}
			if r.team == "" {
				r.team = team[slot]
			}
			if r.pts == nil {
				r.pts = make([][2]float64, 0, 1+int(trailWindowMs/trailSampleMs))
			}
			r.pts = append(r.pts, [2]float64{pose.X, pose.Y})
		}
	}

	for t := startMs; t < endMs; t += trailSampleMs {
		sample(t)
	}
	sample(endMs)
	for slot := range runs {
		flush(slot)
	}
	return lines
}

// tracerAlpha is renderer §7's fade: 1 at the shot, linearly down to 0 over
// tracerFadeMs (260 ms), never negative.
func tracerAlpha(ageMs float64) float64 {
	if !finite(ageMs) {
		return 0
	}
	return clamp01(1 - ageMs/tracerFadeMs)
}

// coneAlphaRange is a team's cone gradient endpoints, from TEAM_COLORS in
// renderer.ts.
func coneAlphaRange(team string) (start, end float64) {
	if team == teamAttacker {
		return 0.11, 0.012
	}
	return 0.10, 0.012
}

// trailColor is a team's trail stroke colour (TEAM_COLORS[team].trail): the
// team hue at 35% alpha.
func trailColor(team string) ui.Color {
	return teamColor(team).Alpha(0.35)
}

// drawVisionCones paints the prepared cones as the WebView's team-colour
// gradient: MyGo's linear path gradient along the cone's facing axis, from the
// team's start alpha at the player to its end alpha at the far edge (see the
// file comment for the approximation). The cones are rotated here rather than in
// the geometry, so a map rotation needs no rebuild. They sit above the map and
// the abilities but under the player icons, exactly as renderer §5's layer
// order.
func drawVisionCones(p *replaySession, pt *ui.Painter, vp mapViewport) {
	if !p.showVision() || p.visual == nil || p.mapAsset == nil {
		return
	}
	for i := range p.visual.cones {
		cone := &p.visual.cones[i]
		if len(cone.points) < 3 {
			continue
		}
		origin := rotateUV(cone.points[0], p.rotation)
		ox := float32(vp.originX + origin.u*vp.size)
		oy := float32(vp.originY + origin.v*vp.size)
		path := (&ui.Path{}).MoveTo(ox, oy)
		for _, point := range cone.points[1:] {
			uv := rotateUV(point, p.rotation)
			path.LineTo(float32(vp.originX+uv.u*vp.size), float32(vp.originY+uv.v*vp.size))
		}
		path.Close()
		// The gradient runs from the player outwards along the middle ray's
		// direction. ui.LinearGradient's angle is clockwise from upwards, while
		// canvas angles run from +x, hence atan2(dx, -dy).
		middle := rotateUV(cone.points[1+visionRayCount/2], p.rotation)
		dx := middle.u - origin.u
		dy := middle.v - origin.v
		if math.Hypot(dx, dy) < 1e-9 {
			continue
		}
		angle := math.Atan2(dx, -dy) * 180 / math.Pi
		start, end := coneAlphaRange(cone.team)
		col := teamColor(cone.team)
		pt.FillPathGradient(path, ui.LinearGradient{
			Angle: float32(angle),
			From:  col.Alpha(float32(start)),
			To:    col.Alpha(float32(end)),
		})
		// A thin team-coloured edge makes the fan read as "where this player
		// is looking" rather than as a coloured zone or ability area.
		pt.StrokePath(path, 1.15, col.Alpha(0.46))
	}
}

// drawMovementTrails paints the prepared movement polylines as renderer §6
// does: a 2 DIP stroke in the team trail colour, one path per uninterrupted
// piece. The world points go through the same projection as the icons.
func drawMovementTrails(p *replaySession, pt *ui.Painter, vp mapViewport) {
	if !p.showTrails() || p.visual == nil || p.mapAsset == nil {
		return
	}
	for i := range p.visual.trails {
		line := &p.visual.trails[i]
		if len(line.points) < 2 {
			continue
		}
		points := worldPointsToCanvas(p, vp, line.points)
		if len(points) < 2 {
			continue
		}
		path := (&ui.Path{}).MoveTo(points[0][0], points[0][1])
		for _, point := range points[1:] {
			path.LineTo(point[0], point[1])
		}
		pt.StrokePath(path, 2, trailColor(line.team))
	}
}

// drawShotTracers paints renderer §7's shot tracers: a 1.8 DIP yellow line from
// the shot's origin to its target, or 2600 cm along its direction, fading over
// 260 ms, with a small red dot at a real target. A tracer older than the fade is
// skipped entirely, as the TS `alpha <= 0` check does.
func drawShotTracers(p *replaySession, pt *ui.Painter, vp mapViewport) {
	if !p.showTracers() || p.visual == nil || p.mapAsset == nil {
		return
	}
	tMs := float64(p.visual.tMs)
	for i := range p.visual.shots {
		shot := &p.visual.shots[i]
		age := tMs - float64(shot.tMs)
		alpha := tracerAlpha(age)
		if alpha <= 0 {
			continue
		}
		ox, oy := vp.worldToCanvas(p.mapAsset, p.rotation, shot.originX, shot.originY)
		if !finite(ox) || !finite(oy) {
			continue
		}
		targetX, targetY := shot.originX, shot.originY
		switch {
		case shot.hasTarget:
			targetX, targetY = shot.targetX, shot.targetY
		case shot.hasDir:
			targetX += shot.dirX * tracerLengthCm
			targetY += shot.dirY * tracerLengthCm
		default:
			continue
		}
		tx, ty := vp.worldToCanvas(p.mapAsset, p.rotation, targetX, targetY)
		if !finite(tx) || !finite(ty) {
			continue
		}
		ox32, oy32 := float32(ox), float32(oy)
		tx32, ty32 := float32(tx), float32(ty)
		pt.Line(ox32, oy32, tx32, ty32, 1.8, ui.Hex(colorTracer).Alpha(float32(alpha*0.85)))
		if shot.hasTarget {
			fillCircle(pt, tx32, ty32, 3.2, ui.Hex(colorDanger).Alpha(float32(alpha)))
		}
	}
}
