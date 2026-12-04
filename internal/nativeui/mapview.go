package nativeui

import (
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/viewer"
)

// mapUV is a point in the minimap image's normalized coordinates (0..1).
type mapUV struct{ u, v float64 }

func worldToRawUV(worldX, worldY float64, m *assets.MapAsset) mapUV {
	p := viewer.WorldToRawUV(worldX, worldY, m)
	return mapUV{u: p.U, v: p.V}
}

func rotateUV(p mapUV, rotation int) mapUV {
	r := viewer.RotateUV(viewer.UV{U: p.u, V: p.v}, rotation)
	return mapUV{u: r.U, v: r.V}
}

func unrotateUV(p mapUV, rotation int) mapUV {
	r := viewer.UnrotateUV(viewer.UV{U: p.u, V: p.v}, rotation)
	return mapUV{u: r.U, v: r.V}
}

func rawUVToWorld(raw mapUV, m *assets.MapAsset) ([2]float64, bool) {
	return viewer.RawUVToWorld(viewer.UV{U: raw.u, V: raw.v}, m)
}

func rotateUVVec(du, dv float64, rotation int) (float64, float64) {
	return viewer.RotateUVVec(du, dv, rotation)
}

// mapViewport wraps viewer.Viewport with MyGo ui.Rect helpers.
type mapViewport struct {
	originX, originY float64
	size             float64
	centerX, centerY float64
}

func (v mapViewport) core() viewer.Viewport {
	return viewer.Viewport{
		OriginX: v.originX,
		OriginY: v.originY,
		Size:    v.size,
		CenterX: v.centerX,
		CenterY: v.centerY,
	}
}

func newMapViewport(r ui.Rect) mapViewport {
	return newMapViewportZoom(r, 1, 0, 0)
}

func newMapViewportZoom(r ui.Rect, zoom, panX, panY float64) mapViewport {
	vp := viewer.NewViewport(float64(r.X), float64(r.Y), float64(r.W), float64(r.H), zoom, panX, panY)
	return mapViewport{
		originX: vp.OriginX,
		originY: vp.OriginY,
		size:    vp.Size,
		centerX: vp.CenterX,
		centerY: vp.CenterY,
	}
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

func (v mapViewport) rect() ui.Rect {
	return ui.Rect{
		X: float32(v.originX),
		Y: float32(v.originY),
		W: float32(v.size),
		H: float32(v.size),
	}
}

func (v mapViewport) worldToCanvas(m *assets.MapAsset, rotation int, worldX, worldY float64) (x, y float64) {
	return v.core().WorldToCanvas(m, rotation, worldX, worldY)
}

func (v mapViewport) canvasToWorld(m *assets.MapAsset, rotation int, x, y float64) ([2]float64, bool) {
	return v.core().CanvasToWorld(m, rotation, x, y)
}

func yawToCanvasAngle(m *assets.MapAsset, rotation int, yawDeg float64) float64 {
	return viewer.YawToCanvasAngle(m, rotation, yawDeg)
}

func mapScale(m *assets.MapAsset) float64 {
	return viewer.MapScale(m)
}

func cmToUvRadius(radiusCm float64, m *assets.MapAsset) float64 {
	return viewer.CmToUVRadius(radiusCm, m)
}

func canonicalRotation(m *assets.MapAsset) int {
	return viewer.CanonicalRotation(m)
}
