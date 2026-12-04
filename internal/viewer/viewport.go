package viewer

import (
	"math"

	"github.com/sitne/vlreplay/internal/assets"
)

// UV is a point in normalized minimap coordinates (0..1).
type UV struct {
	U, V float64
}

// WorldToRawUV converts a VALORANT world position (cm) to raw minimap UV.
func WorldToRawUV(worldX, worldY float64, m *assets.MapAsset) UV {
	if m == nil {
		return UV{U: 0.5, V: 0.5}
	}
	xm, ym := m.XMultiplier, m.YMultiplier
	if xm == 0 || math.IsNaN(xm) || math.IsInf(xm, 0) {
		xm = 8e-5
	}
	if ym == 0 || math.IsNaN(ym) || math.IsInf(ym, 0) {
		ym = -8e-5
	}
	return UV{
		U: worldY*xm + m.XScalarToAdd,
		V: worldX*ym + m.YScalarToAdd,
	}
}

// RotateUV rotates raw UV by a quarter-turn (0, 90, 180, 270 degrees).
func RotateUV(p UV, rotation int) UV {
	switch rotation {
	case 90:
		return UV{U: 1 - p.V, V: p.U}
	case 180:
		return UV{U: 1 - p.U, V: 1 - p.V}
	case 270:
		return UV{U: p.V, V: 1 - p.U}
	default:
		return p
	}
}

// UnrotateUV is the inverse of RotateUV.
func UnrotateUV(p UV, rotation int) UV {
	switch rotation {
	case 90:
		return UV{U: p.V, V: 1 - p.U}
	case 180:
		return UV{U: 1 - p.U, V: 1 - p.V}
	case 270:
		return UV{U: 1 - p.V, V: p.U}
	default:
		return p
	}
}

// RawUVToWorld converts raw minimap UV back into VALORANT world centimetres.
func RawUVToWorld(raw UV, m *assets.MapAsset) ([2]float64, bool) {
	if m == nil {
		return [2]float64{}, false
	}
	xm, ym := m.XMultiplier, m.YMultiplier
	if xm == 0 || math.IsNaN(xm) || math.IsInf(xm, 0) {
		xm = 8e-5
	}
	if ym == 0 || math.IsNaN(ym) || math.IsInf(ym, 0) {
		ym = -8e-5
	}
	x := (raw.V - m.YScalarToAdd) / ym
	y := (raw.U - m.XScalarToAdd) / xm
	if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
		return [2]float64{}, false
	}
	return [2]float64{x, y}, true
}

// RotateUVVec rotates a raw UV direction vector by rotation degrees.
func RotateUVVec(du, dv float64, rotation int) (float64, float64) {
	switch rotation {
	case 90:
		return -dv, du
	case 180:
		return -du, -dv
	case 270:
		return dv, -du
	default:
		return du, dv
	}
}

// Viewport is the laid-out square minimap region inside a canvas rectangle.
type Viewport struct {
	OriginX, OriginY float64
	Size             float64
	CenterX, CenterY float64
}

// NewViewport computes a clamped square minimap viewport inside (x, y, w, h)
// with the given zoom and pan offsets.
func NewViewport(x, y, w, h, zoom, panX, panY float64) Viewport {
	if zoom <= 0 {
		zoom = 1
	}
	baseSize := math.Min(w, h) * 0.88
	size := baseSize * zoom
	minVisible := math.Min(size*0.25, math.Min(w, h)*0.3)
	baseOX := (w - size) / 2
	baseOY := (h - size) / 2
	originX := x + clampFloat(baseOX+panX, -size+minVisible, w-minVisible)
	originY := y + clampFloat(baseOY+panY, -size+minVisible, h-minVisible)
	return Viewport{
		OriginX: originX,
		OriginY: originY,
		Size:    size,
		CenterX: originX + size/2,
		CenterY: originY + size/2,
	}
}

// WorldToCanvas maps a world position (cm) to canvas coordinates.
func (v Viewport) WorldToCanvas(m *assets.MapAsset, rotation int, worldX, worldY float64) (x, y float64) {
	uv := RotateUV(WorldToRawUV(worldX, worldY, m), rotation)
	return v.OriginX + uv.U*v.Size, v.OriginY + uv.V*v.Size
}

// CanvasToWorld maps a canvas point back to a world position (cm).
func (v Viewport) CanvasToWorld(m *assets.MapAsset, rotation int, x, y float64) ([2]float64, bool) {
	if m == nil || v.Size <= 1 {
		return [2]float64{}, false
	}
	u := (x - v.OriginX) / v.Size
	vv := (y - v.OriginY) / v.Size
	if math.IsNaN(u) || math.IsNaN(vv) || math.IsInf(u, 0) || math.IsInf(vv, 0) {
		return [2]float64{}, false
	}
	return RawUVToWorld(UnrotateUV(UV{U: u, V: vv}, rotation), m)
}

// YawToCanvasAngle returns the on-screen facing angle in radians for a world yaw.
func YawToCanvasAngle(m *assets.MapAsset, rotation int, yawDeg float64) float64 {
	rad := yawDeg * math.Pi / 180
	du, dv := RotateUVVec(math.Sin(rad)*m.XMultiplier, math.Cos(rad)*m.YMultiplier, rotation)
	return math.Atan2(dv, du)
}

// MapScale returns UV units per world centimetre.
func MapScale(m *assets.MapAsset) float64 {
	if m == nil {
		return 8e-5
	}
	scale := math.Abs(m.XMultiplier)
	if scale == 0 {
		scale = math.Abs(m.YMultiplier)
	}
	if scale == 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return 8e-5
	}
	return scale
}

// CmToUVRadius converts a radius in world centimetres to a fraction of the map side.
func CmToUVRadius(radiusCm float64, m *assets.MapAsset) float64 {
	if math.IsNaN(radiusCm) || math.IsInf(radiusCm, 0) {
		return 0
	}
	return radiusCm * MapScale(m)
}

// CanonicalRotation returns the quarter-turn rotation placing Defender Spawn
// toward the top and Attacker Spawn toward the bottom (fallback 90).
func CanonicalRotation(m *assets.MapAsset) int {
	const fallback = 90
	if m == nil || len(m.Callouts) == 0 {
		return fallback
	}
	def := spawnCallout(m, "Defender Side")
	atk := spawnCallout(m, "Attacker Side")
	if def == nil || atk == nil {
		return fallback
	}
	dRaw := WorldToRawUV(def.X, def.Y, m)
	aRaw := WorldToRawUV(atk.X, atk.Y, m)
	best, bestScore := fallback, math.Inf(-1)
	for _, rot := range []int{0, 90, 180, 270} {
		d := RotateUV(dRaw, rot)
		a := RotateUV(aRaw, rot)
		if score := a.V - d.V; score > bestScore {
			best, bestScore = rot, score
		}
	}
	return best
}

func spawnCallout(m *assets.MapAsset, side string) *assets.MapCallout {
	var first *assets.MapCallout
	for i := range m.Callouts {
		c := &m.Callouts[i]
		if c.SuperRegionName != side {
			continue
		}
		if c.RegionName == "Spawn" {
			return c
		}
		if first == nil {
			first = c
		}
	}
	return first
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
