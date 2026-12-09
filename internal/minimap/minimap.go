// Package minimap finds the player markers drawn on a VALORANT minimap and
// estimates the direction each player is facing.
//
// The package is the Go home of v2t's classical minimap recogniser. It is
// deliberately split behind the Detector interface: the current
// ClassicalDetector reproduces v2t's template/HSV pipeline, and a learned
// detector (YOLO/ONNX) can later implement the same interface without touching
// the VOD analysis pipeline.
//
// Detection runs on a caller-supplied image and ROI, in frame coordinates, so
// the package owns no video decoding or asset downloading.
package minimap

import (
	"errors"
	"fmt"
	"image"
)

// Marker roles used by Candidate.Role. They match v2t's spelling.
const (
	RoleAttack  = "atk"
	RoleDefense = "def"
)

// Candidate is one detected player marker on the minimap, in full-frame
// coordinates. It mirrors v2t's DetectionCandidate, collapsed to the single
// best agent because the Go port detects a fixed line-up.
type Candidate struct {
	// PX and PY are the marker centre in full-frame pixels.
	PX float64
	PY float64
	// Role is RoleAttack or RoleDefense.
	Role string
	// RingScore is the team-coloured donut score at the marker centre.
	RingScore float64
	// WhiteRingScore is the white (spectated-player) donut score.
	WhiteRingScore float64
	// AgentScore is the best face NCC score at the marker centre.
	AgentScore float64
	// Agent is the best-matching agent slug, or "" when none was confirmed.
	Agent string
	// AgentScores is every template's best NCC on this marker, for re-matching.
	AgentScores map[string]float64
	// ViewDX and ViewDY form the unit view direction in frame coordinates.
	ViewDX float64
	ViewDY float64
	// ViewConf is the view-cone confidence in [0, 1].
	ViewConf float64
}

// Detector finds minimap player markers in one frame.
//
// frame is the full frame and roi is the minimap region in the same
// coordinate space. Implementations must not retain frame after Detect
// returns.
type Detector interface {
	Detect(frame image.Image, roi image.Rectangle) ([]Candidate, error)
}

// Errors returned by the package. They are sentinels so a caller can tell a
// configuration mistake from an empty frame.
var (
	// ErrEmptyFrame reports a nil or zero-sized frame.
	ErrEmptyFrame = errors.New("minimap: frame is empty")
	// ErrInvalidROI reports a ROI that does not intersect the frame.
	ErrInvalidROI = errors.New("minimap: ROI does not intersect the frame")
	// ErrInvalidTransform reports a minimap transform with a non-positive size.
	ErrInvalidTransform = errors.New("minimap: minimap size must be positive")
	// ErrMissingAgentIcon reports a requested agent without an icon.
	ErrMissingAgentIcon = errors.New("minimap: agent icon not found")
	// ErrBackgroundMismatch reports a background image that does not cover the
	// detection ROI.
	ErrBackgroundMismatch = errors.New("minimap: background does not cover the ROI")
)

// Transform is the axis-aligned minimap slot: an integer 90-degree clockwise
// rotation, a uniform square size, and the top-left position in the frame.
// It is the Go counterpart of v2t's MinimapTransform, minus the map calibration
// that only the world-coordinate layer needs.
type Transform struct {
	// RotK is the clockwise rotation in quarter turns, always 0..3.
	RotK int
	// X0 and Y0 are the top-left of the minimap square in frame pixels.
	X0 int
	Y0 int
	// Size is the minimap square edge length in pixels.
	Size int
	// Score is the NCC score of the alignment that produced the transform.
	Score float64
}

// Normalized returns the transform with RotK in 0..3. The zero value is
// Rotation 0.
func (t Transform) Normalized() Transform {
	t.RotK = ((t.RotK % 4) + 4) % 4
	return t
}

// Valid reports whether the transform describes a square with a positive size.
func (t Transform) Valid() bool { return t.Size > 0 }

// Rect returns the minimap square as an image.Rectangle.
func (t Transform) Rect() image.Rectangle {
	return image.Rect(t.X0, t.Y0, t.X0+t.Size, t.Y0+t.Size)
}

// ROI returns the minimap square expanded by pad on every side.
func (t Transform) ROI(pad int) image.Rectangle {
	if pad < 0 {
		pad = 0
	}
	return image.Rect(t.X0-pad, t.Y0-pad, t.X0+t.Size+pad, t.Y0+t.Size+pad)
}

// NormToFrame maps official normalized map coordinates (u, v) to frame
// pixels, applying the transform's clockwise rotation.
func (t Transform) NormToFrame(u, v float64) (float64, float64) {
	ru, rv := RotateNormQuarterTurns(u, v, t.RotK)
	return float64(t.X0) + ru*float64(t.Size), float64(t.Y0) + rv*float64(t.Size)
}

// FrameToNorm maps frame pixels to official normalized map coordinates.
func (t Transform) FrameToNorm(px, py float64) (float64, float64) {
	u := (px - float64(t.X0)) / float64(t.Size)
	v := (py - float64(t.Y0)) / float64(t.Size)
	return RotateNormQuarterTurns(u, v, (4-(t.RotK%4))%4)
}

// RotateNormQuarterTurns rotates normalized coordinates clockwise by turns quarter turns.
func RotateNormQuarterTurns(x, y float64, turns int) (float64, float64) {
	switch ((turns % 4) + 4) % 4 {
	case 1:
		return 1 - y, x
	case 2:
		return 1 - x, 1 - y
	case 3:
		return y, 1 - x
	default:
		return x, y
	}
}

// checkROI clamps roi to frame and reports whether it is usable. It mirrors
// the clamping v2t does around the minimap slot.
func checkROI(frame image.Image, roi image.Rectangle) (image.Rectangle, error) {
	if frame == nil || frame.Bounds().Empty() {
		return image.Rectangle{}, ErrEmptyFrame
	}
	clamped := roi.Intersect(frame.Bounds())
	if clamped.Empty() {
		return image.Rectangle{}, ErrInvalidROI
	}
	return clamped, nil
}

// clampInt bounds v to [lo, hi].
func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// mustPositiveTransform validates a transform for the detector constructor.
func mustPositiveTransform(t Transform) (Transform, error) {
	t = t.Normalized()
	if t.Size <= 0 {
		return Transform{}, fmt.Errorf("%w: size %d", ErrInvalidTransform, t.Size)
	}
	return t, nil
}
