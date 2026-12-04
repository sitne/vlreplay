package viewer

import "github.com/sitne/vlreplay/internal/assets"

// Mode distinguishes a live/recorded replay session from a standalone tactical
// strat board (a blank map with no replay bundle).
type Mode int

const (
	ModeReplay Mode = iota
	ModeStratBoard
)

// Camera holds the map's pan, zoom, and rotation state independent of any GUI
// framework so both Native UI and Web UI (and strat boards) share identical
// zoom/pan/rotation semantics.
type Camera struct {
	Zoom              float64
	PanX, PanY        float64
	CanonicalRotation int
	UserRotation      int
}

// DefaultCamera initializes a camera at 100% zoom with the map's canonical orientation.
func DefaultCamera(m *assets.MapAsset) Camera {
	return Camera{
		Zoom:              1,
		CanonicalRotation: CanonicalRotation(m),
	}
}

// Rotation returns the effective displayed rotation in degrees (0, 90, 180, 270).
func (c Camera) Rotation() int {
	return ((c.CanonicalRotation+c.UserRotation)%360 + 360) % 360
}

// Rotate turns the map by delta quarter-turns (e.g. +1 for 90° clockwise).
func (c *Camera) Rotate(quarterTurns int) {
	c.UserRotation = ((c.UserRotation+quarterTurns*90)%360 + 360) % 360
}

// Reset restores zoom to 1x, pan to (0, 0), and user rotation to 0°.
func (c *Camera) Reset() {
	c.Zoom = 1
	c.PanX = 0
	c.PanY = 0
	c.UserRotation = 0
}

// Viewport computes the clamped square minimap Viewport inside (x, y, w, h).
func (c Camera) Viewport(x, y, w, h float64) Viewport {
	return NewViewport(x, y, w, h, c.Zoom, c.PanX, c.PanY)
}

// Board is the headless state shared by both replay viewing and standalone
// tactical strat boards: it owns the map asset, camera, display layers, and
// playback clock (unused in ModeStratBoard).
type Board struct {
	Mode   Mode
	Map    *assets.MapAsset
	Camera Camera
	Layers Layers
	Clock  Clock
}

// NewStratBoard creates a headless tactical strat board for a map with no
// replay bundle required.
func NewStratBoard(m *assets.MapAsset) *Board {
	return &Board{
		Mode:   ModeStratBoard,
		Map:    m,
		Camera: DefaultCamera(m),
		Layers: DefaultLayers(),
	}
}
