package nativeui

// The LOS-occluded ability fields (MAP-13): the native port of
// computeRadialLosUv in src/lib/visibility.ts and the WebView renderer's
// `inst.losOccluded && inst.radiusCm >= 400` pass.
//
// A LOS field is not a circle: it is the closed fan of 64 rays cast from the
// ability's centre until each reaches the minimap's wall alpha cutout (the same
// 512×512 mask the vision cones use, vision.go), a closed door that blocks
// vision, or the ability's own radius. The drawn polygon is therefore the
// area the ability can actually reach through walls, and the dashed circle
// around it is only the theoretical range — as the WebView draws them.
//
// The fan is kept in raw UV space and rotated when painted (see drawLOSField in
// draw.go), exactly like the vision cones, so turning the map with R costs no
// rebuild. It is built once per prepared frame, lazily at paint time because
// building it needs the map's wall mask and the frame's doors, which the frame
// visual's builder does not receive.
//
// The 壁遮蔽 (wallOcclusion) setting is honoured the way renderer.ts does: when
// it is off the fan is cast with no mask and no door blockers, so the same LOS
// field draws its unclipped 64-gon instead of the wall-clipped shape.

import (
	"math"

	"github.com/sitne/vlreplay/internal/assets"
)

const (
	// losRayCount is computeRadialLosUv's ray count.
	losRayCount = 64
	// losMinRayCount is the TS `Math.max(8, rayCount)` floor.
	losMinRayCount = 8
	// losMinRadiusCm is the WebView's `inst.radiusCm >= 400` gate: a smaller
	// circle is not a LOS field and keeps the plain circle pass.
	losMinRadiusCm = 400
	// losPulsePeriodMs is the pulse shape's ring animation cycle (:1695-1737
	// uses `(tMs - spawnMs) % 1400`).
	losPulsePeriodMs = 1400.0
)

// computeRadialLosUV casts the closed fan of rays that makes a LOS field, as
// computeRadialLosUv in src/lib/visibility.ts does: rayCount rays around the
// origin, each stopped by castRayToWall at the wall mask, a blocker segment or
// rangeUv. The result is in raw UV orientation; the caller rotates it for the
// display. A non-finite origin or range yields nil so a broken bundle can never
// paint a polygon of NaNs.
func computeRadialLosUV(originU, originV, rangeUv float64, mask *wallMask,
	blockers []uvSegment, rayCount int) []mapUV {
	if !finite(originU) || !finite(originV) || !finite(rangeUv) || rangeUv <= 0 {
		return nil
	}
	if rayCount < losMinRayCount {
		rayCount = losMinRayCount
	}
	step := 2 * math.Pi / float64(rayCount)
	pts := make([]mapUV, 0, rayCount)
	for i := 0; i < rayCount; i++ {
		pts = append(pts, castRayToWall(originU, originV, float64(i)*step,
			rangeUv, mask, blockers))
	}
	return pts
}

// losFieldActive reports whether an ability draws a LOS field: the bundle
// declared losOccluded and the radius is at least 400 cm, as renderer.ts gates
// the pass. The kind is checked by the painter (a wall or wave is never a
// field), so this is only the data-side test.
func losFieldActive(ab *abilityVisual) bool {
	if ab == nil || !ab.losOccluded || !finite(ab.radiusCm) {
		return false
	}
	return ab.radiusCm >= losMinRadiusCm
}

// closedVisionDoorSegments collects the raw-UV segments of the doors that block
// vision, from the frame visual's own doors, as renderer.ts builds
// closedDoorSegments from state.activeDoors. A door that does not block vision,
// or whose jambs are missing or not finite, is skipped.
func closedVisionDoorSegments(doors []doorVisual, m *assets.MapAsset) []uvSegment {
	if len(doors) == 0 || m == nil {
		return nil
	}
	segs := make([]uvSegment, 0, len(doors))
	for i := range doors {
		door := &doors[i]
		if !door.blocksVision {
			continue
		}
		if !finite(door.x1) || !finite(door.y1) || !finite(door.x2) || !finite(door.y2) {
			continue
		}
		u1 := worldToRawUV(door.x1, door.y1, m)
		u2 := worldToRawUV(door.x2, door.y2, m)
		segs = append(segs, uvSegment{u1: u1.u, v1: u1.v, u2: u2.u, v2: u2.v})
	}
	return segs
}

// ensureLOSFields builds the raw-UV LOS polygon of every ability of the
// prepared frame that draws one, once per frame visual. The mask and the door
// blockers honour 壁遮蔽: with it off the fan sees no walls. It runs at paint
// time on whichever goroutine owns the session (the UI thread for the screen,
// the export worker for its own snapshot), so the export worker only ever builds
// its own scene's polygons.
func (p *replaySession) ensureLOSFields() {
	if p == nil || p.visual == nil || p.mapAsset == nil {
		return
	}
	v := p.visual
	if v.losBuilt && v.losMask == p.wallMask {
		return
	}
	v.losBuilt = true
	v.losMask = p.wallMask
	if len(v.abilities) == 0 {
		v.losFields = nil
		return
	}
	mask := p.wallMask
	var blockers []uvSegment
	if p.display.ignoreWalls {
		// 壁遮蔽 off: the field ignores the minimap and the doors, as
		// renderer.ts passes a null mask when wallOcclusion is off.
		mask = nil
	} else {
		blockers = closedVisionDoorSegments(v.doors, p.mapAsset)
	}
	scale := p.abilityScale()
	v.losFields = make([][]mapUV, len(v.abilities))
	for i := range v.abilities {
		av := &v.abilities[i]
		if !losFieldActive(av) {
			continue
		}
		rangeUv := cmToUvRadius(av.radiusCm*scale, p.mapAsset)
		origin := worldToRawUV(av.x, av.y, p.mapAsset)
		v.losFields[i] = computeRadialLosUV(origin.u, origin.v, rangeUv,
			mask, blockers, losRayCount)
	}
}

// losFieldPoints returns an ability's prepared raw-UV LOS polygon, or nil when
// it draws none. It builds the frame's fields on first use.
func (p *replaySession) losFieldPoints(index int, ab *abilityVisual) []mapUV {
	if !losFieldActive(ab) {
		return nil
	}
	p.ensureLOSFields()
	if p.visual == nil || index < 0 || index >= len(p.visual.losFields) {
		return nil
	}
	return p.visual.losFields[index]
}
