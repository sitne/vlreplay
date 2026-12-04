package nativeui

// The wall mask and the vision-cone ray caster: a port of src/lib/visibility.ts
// (buildWallMask, castRayToWall, computeVisionConeRawUv and
// computeVisionConeUv). The mask is the minimap art's alpha cutout scaled to a
// square grid; a ray walks the grid in one-pixel steps until it reaches a wall
// pixel (or leaves the map), and closed doors that block vision are clamped
// against the same ray as segments. Everything in this file works in the map's
// raw UV orientation (worldToRawUV), which is the orientation of the mask and of
// the asset image; the caller rotates the cone into the display orientation, as
// computeVisionConeUv does.

import (
	"image"
	"math"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
	xdraw "golang.org/x/image/draw"
)

const (
	// wallMaskSize is the mask's side in pixels, as MASK_SIZE in visibility.ts.
	wallMaskSize = 512
	// wallSolidAlpha is the alpha below which a minimap pixel is void, as the
	// TS `solid[i] = alpha < 85` rule.
	wallSolidAlpha = 85
	// wallMaskMinSolid is how many void pixels a map image must have before the
	// mask is used. A fully opaque image (no alpha cutout at all) disables the
	// mask, exactly as buildWallMask returning null does.
	wallMaskMinSolid = wallMaskSize

	// visionRayCount, visionFOVRad and visionRangeUV are the WebView cone's
	// 34 rays, 96 degree field of view and 0.175 UV range.
	visionRayCount = 34
	visionFOVRad   = 96 * math.Pi / 180
	visionRangeUV  = 0.175
)

// wallMask is the minimap's movable-space mask: solid[i] == 1 marks a wall or
// void pixel that blocks vision, 0 a walkable floor pixel. It is immutable after
// buildWallMask returns it, so the App's cache and an export snapshot may share
// one.
type wallMask struct {
	size  int
	solid []uint8
}

// buildWallMask turns a minimap image into the 512×512 vision mask, as
// buildWallMask in src/lib/visibility.ts does: scale the image to a square, mark
// every pixel whose alpha is below 85 as a wall, and return nil when the image
// has no alpha cutout (fewer than 512 void pixels), which a fully opaque map art
// does. A nil image yields nil.
func buildWallMask(img image.Image) *wallMask {
	if img == nil {
		return nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, wallMaskSize, wallMaskSize))
	// The canvas drawImage smoothing is a bilinear filter; ApproxBiLinear is
	// the same idea and is cheap enough for a once-per-map build.
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, img.Bounds(), xdraw.Src, nil)
	solid := make([]uint8, wallMaskSize*wallMaskSize)
	voidPixels := 0
	for i := range solid {
		if dst.Pix[i*4+3] < wallSolidAlpha {
			solid[i] = 1
			voidPixels++
		}
	}
	if voidPixels < wallMaskMinSolid {
		return nil
	}
	return &wallMask{size: wallMaskSize, solid: solid}
}

// uvSegment is one blocker line in raw UV space: the two endpoints of a closed
// door that blocks vision, as visibility.ts's UvSegment [u1, v1, u2, v2] is.
type uvSegment struct {
	u1, v1, u2, v2 float64
}

// raySegmentIntersectDist returns the distance along the ray (ox, oy) +
// t*(dx, dy) at which it crosses the segment (x1, y1)-(x2, y2), or false when
// the crossing is behind the origin, beyond maxDist or off the segment, as
// raySegmentIntersectDist in visibility.ts computes it.
func raySegmentIntersectDist(ox, oy, dx, dy, x1, y1, x2, y2, maxDist float64) (float64, bool) {
	sx := x2 - x1
	sy := y2 - y1
	denom := dx*sy - dy*sx
	if math.Abs(denom) < 1e-8 {
		return 0, false
	}
	qx := x1 - ox
	qy := y1 - oy
	t := (qx*sy - qy*sx) / denom
	if t <= 0.0005 || t >= maxDist {
		return 0, false
	}
	u := (qx*dy - qy*dx) / denom
	if u < 0 || u > 1 {
		return 0, false
	}
	return t, true
}

// castRayToWall finds where a raw-UV ray stops: at the first wall pixel of the
// mask in one-pixel steps, at the map's edge, at a blocker segment, or at
// rangeUv when nothing blocks it. It is castRayToWall in visibility.ts,
// including its "a ray that starts inside a wall keeps going until it has left
// the wall (or ten steps have passed)" rule.
func castRayToWall(originU, originV, angleRad, rangeUv float64, mask *wallMask, blockers []uvSegment) mapUV {
	ca := math.Cos(angleRad)
	sa := math.Sin(angleRad)
	hitDist := rangeUv

	if mask != nil && mask.size > 0 && len(mask.solid) >= mask.size*mask.size {
		size := mask.size
		stepUv := 1.0 / float64(size)
		maxSteps := int(math.Ceil(rangeUv / stepUv))
		ox := int(math.Floor(originU * float64(size)))
		oy := int(math.Floor(originV * float64(size)))
		startedSolid := true
		if ox >= 0 && ox < size && oy >= 0 && oy < size {
			startedSolid = mask.solid[oy*size+ox] == 1
		}
		clearedInitialWall := !startedSolid
		for s := 2; s <= maxSteps; s++ {
			dist := float64(s) * stepUv
			u := originU + ca*dist
			v := originV + sa*dist
			px := int(u * float64(size))
			py := int(v * float64(size))
			if px < 0 || px >= size || py < 0 || py >= size {
				hitDist = dist
				break
			}
			isWall := mask.solid[py*size+px] == 1
			if !clearedInitialWall {
				if !isWall {
					clearedInitialWall = true
				} else if s > 10 {
					hitDist = math.Min(rangeUv, dist)
					break
				}
				continue
			}
			if isWall {
				hitDist = dist
				break
			}
		}
	}

	for _, seg := range blockers {
		if d, ok := raySegmentIntersectDist(originU, originV, ca, sa,
			seg.u1, seg.v1, seg.u2, seg.v2, hitDist); ok && d < hitDist {
			hitDist = d
		}
	}

	return mapUV{u: originU + ca*hitDist, v: originV + sa*hitDist}
}

// computeVisionConeRawUV casts the fan of rays of one cone in raw UV space, as
// computeVisionConeRawUv in visibility.ts does: the first point is the origin,
// then rayCount points from angle-fov/2 to angle+fov/2.
func computeVisionConeRawUV(originU, originV, rawAngleRad, fovRad, rangeUv float64,
	mask *wallMask, rayCount int, blockers []uvSegment) []mapUV {
	if rayCount < 1 {
		rayCount = 1
	}
	pts := make([]mapUV, 0, rayCount+1)
	pts = append(pts, mapUV{u: originU, v: originV})
	halfFov := fovRad * 0.5
	startAngle := rawAngleRad - halfFov
	stepAngle := fovRad / math.Max(1, float64(rayCount-1))
	for i := 0; i < rayCount; i++ {
		pts = append(pts, castRayToWall(originU, originV, startAngle+float64(i)*stepAngle,
			rangeUv, mask, blockers))
	}
	return pts
}

// computeVisionConeUV is the ray fan rotated into the display orientation, as
// computeVisionConeUv in visibility.ts does. The native map keeps a cone in raw
// UV and rotates it when painting (see drawVisionCones), so the R key needs no
// rebuild; this function is the tested port of the TS shape and the form the
// tests compare against.
func computeVisionConeUV(origin mapUV, rawAngleRad float64, rotation int, mask *wallMask,
	rangeUv, fovRad float64, blockers []uvSegment) []mapUV {
	pts := computeVisionConeRawUV(origin.u, origin.v, rawAngleRad, fovRad, rangeUv,
		mask, visionRayCount, blockers)
	if rotation == 0 {
		return pts
	}
	for i := range pts {
		pts[i] = rotateUV(pts[i], rotation)
	}
	return pts
}

// yawDegToRawUVAngle turns a world yaw into the raw-UV direction of the facing,
// as yawDegToRawUvAngle in src/lib/coords.ts does: the world direction
// (cos yaw, sin yaw) goes through the map's x/y multipliers into UV and the
// result's atan2 is the ray angle.
func yawDegToRawUVAngle(m *assets.MapAsset, yawDeg float64) float64 {
	if m == nil {
		return 0
	}
	rad := yawDeg * math.Pi / 180
	du := math.Sin(rad) * m.XMultiplier
	dv := math.Cos(rad) * m.YMultiplier
	return math.Atan2(dv, du)
}

// closedDoorSegments collects the raw-UV segments of a frame's doors that block
// vision, as the WebView renderer's closedDoorSegments does for
// options.wallOcclusion: every door whose BlocksVision flag is set and whose
// jamb points are finite.
func closedDoorSegments(doors []replay.LiveDoorState, m *assets.MapAsset) []uvSegment {
	if len(doors) == 0 || m == nil {
		return nil
	}
	segs := make([]uvSegment, 0, len(doors))
	for i := range doors {
		door := &doors[i]
		if !door.BlocksVision || len(door.P1) < 2 || len(door.P2) < 2 {
			continue
		}
		if !finite(door.P1[0]) || !finite(door.P1[1]) ||
			!finite(door.P2[0]) || !finite(door.P2[1]) {
			continue
		}
		u1 := worldToRawUV(door.P1[0], door.P1[1], m)
		u2 := worldToRawUV(door.P2[0], door.P2[1], m)
		segs = append(segs, uvSegment{u1: u1.u, v1: u1.v, u2: u2.u, v2: u2.v})
	}
	return segs
}
