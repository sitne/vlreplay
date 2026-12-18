package minimap

import (
	"errors"
	"fmt"
	"image"
	"math"
	"strings"
)

// UtilityKind classifies non-player minimap utility and marker detections.
type UtilityKind string

const (
	UtilitySmoke       UtilityKind = "smoke"
	UtilityWall        UtilityKind = "wall"
	UtilityScan        UtilityKind = "scan"
	UtilityDeployable  UtilityKind = "deployable"
	UtilityPossessable UtilityKind = "possessable"
	UtilityIcon        UtilityKind = "icon"
	UtilityDeathX      UtilityKind = "death_x"
)

// UtilityCandidate is one detected minimap utility or non-player marker in
// full-frame pixel coordinates and official normalised map coordinates.
type UtilityCandidate struct {
	// PX and PY are the detection centre in full-frame pixels.
	PX float64
	PY float64
	// W and H are the bounding box dimensions in full-frame pixels.
	W float64
	H float64
	// U and V are the detection centre in normalised [0, 1] map coordinates.
	U float64
	V float64
	// Slug is the normalized ONNX class slug (e.g. "smoke_atk", "icon_sova_recon").
	Slug string
	// Kind is the high-level utility category.
	Kind UtilityKind
	// Team is RoleAttack ("atk"), RoleDefense ("def"), or "" when unknown.
	Team string
	// AgentHint is the inferred agent slug when encoded in the class name, or "".
	AgentHint string
	// Conf is the detector confidence score.
	Conf float64
}

// UtilityDetector finds non-player utility markers on a minimap frame.
type UtilityDetector interface {
	DetectUtilities(frame image.Image, roi image.Rectangle) ([]UtilityCandidate, error)
}

var (
	_ UtilityDetector = (*ONNXDetector)(nil)
	_ Detector        = (*DualONNXDetector)(nil)
	_ UtilityDetector = (*DualONNXDetector)(nil)
)

// ClassifyUtilitySlug maps a normalized v2 or v3/v34 ONNX class slug to its
// UtilityKind, optional team ("atk" or "def"), and optional agent hint.
// Player agent slugs, spike slugs, and unknown labels return ok=false.
func ClassifyUtilitySlug(slug string) (kind UtilityKind, team string, agentHint string, ok bool) {
	s := normalizeONNXSlug(slug)
	if s == "" || isSpikeSlug(s) || s == onnxPlayerDotSlug {
		return "", "", "", false
	}

	switch s {
	case "smoke_atk":
		return UtilitySmoke, RoleAttack, "", true
	case "smoke_def":
		return UtilitySmoke, RoleDefense, "", true
	case "wall_line":
		return UtilityWall, "", "", true
	case "deployable_turret", "deployable_gadget":
		return UtilityDeployable, "", "", true
	case "zone_scan":
		return UtilityScan, "", "", true
	case "summon_drone":
		return UtilityPossessable, "", "", true
	case "death_x":
		return UtilityDeathX, "", "", true
	}

	switch {
	case strings.HasPrefix(s, "smoke_"):
		rest, t := stripUtilityTeamSuffix(strings.TrimPrefix(s, "smoke_"))
		return UtilitySmoke, t, extractUtilityAgentHint(rest, false), true
	case strings.HasPrefix(s, "wall_"):
		_, t := stripUtilityTeamSuffix(strings.TrimPrefix(s, "wall_"))
		return UtilityWall, t, "", true
	case strings.HasPrefix(s, "deployable_"):
		_, t := stripUtilityTeamSuffix(strings.TrimPrefix(s, "deployable_"))
		return UtilityDeployable, t, "", true
	case strings.HasPrefix(s, "possessable_"):
		rest, t := stripUtilityTeamSuffix(strings.TrimPrefix(s, "possessable_"))
		return UtilityPossessable, t, extractUtilityAgentHint(rest, true), true
	case strings.HasPrefix(s, "icon_"):
		rest, t := stripUtilityTeamSuffix(strings.TrimPrefix(s, "icon_"))
		return UtilityIcon, t, extractUtilityAgentHint(rest, true), true
	default:
		return "", "", "", false
	}
}

func stripUtilityTeamSuffix(rest string) (trimmed string, team string) {
	switch {
	case rest == RoleAttack:
		return "", RoleAttack
	case rest == RoleDefense:
		return "", RoleDefense
	case strings.HasSuffix(rest, "_"+RoleAttack):
		return strings.TrimSuffix(rest, "_"+RoleAttack), RoleAttack
	case strings.HasSuffix(rest, "_"+RoleDefense):
		return strings.TrimSuffix(rest, "_"+RoleDefense), RoleDefense
	default:
		return rest, ""
	}
}

func extractUtilityAgentHint(rest string, requireAbilityToken bool) string {
	if rest == "" {
		return ""
	}
	parts := strings.Split(rest, "_")
	if requireAbilityToken && len(parts) < 2 {
		return ""
	}
	candidate := parts[0]
	switch candidate {
	case "", RoleAttack, RoleDefense, "generic", "unknown", "neutral", "line", "turret", "gadget", "drone", "scan":
		return ""
	}
	return candidate
}

// DecodeYOLOUtilities decodes utility detections from a raw YOLO ONNX output
// tensor, filtering to classes recognised by ClassifyUtilitySlug and applying
// confidence thresholding and non-maximum suppression.
func DecodeYOLOUtilities(output []float32, dims []int64, classes []onnxClass, confThreshold, iouThreshold float64) ([]yoloDetection, error) {
	if len(classes) == 0 {
		return nil, fmt.Errorf("minimap: no classes for YOLO output")
	}
	channels, n, transposed, err := onnxOutputLayout(dims, len(classes), len(output))
	if err != nil {
		return nil, err
	}
	if n <= 0 {
		return nil, nil
	}
	if !(confThreshold > 0) || math.IsNaN(confThreshold) || math.IsInf(confThreshold, 0) {
		confThreshold = onnxDefaultConf
	}
	if !(iouThreshold > 0) || math.IsNaN(iouThreshold) || math.IsInf(iouThreshold, 0) {
		iouThreshold = onnxDefaultIoU
	}
	if iouThreshold > 1 {
		iouThreshold = 1
	}

	at := func(c, i int) float64 {
		if transposed {
			return float64(output[i*channels+c])
		}
		return float64(output[c*n+i])
	}

	var dets []yoloDetection
	for i := 0; i < n; i++ {
		best := 0
		bestProb := at(4, i)
		for c := 1; c < len(classes); c++ {
			if p := at(4+c, i); p > bestProb {
				best, bestProb = c, p
			}
		}
		if math.IsNaN(bestProb) || bestProb < confThreshold {
			continue
		}
		slug := normalizeONNXSlug(classes[best].Slug)
		if _, _, _, ok := ClassifyUtilitySlug(slug); !ok {
			continue
		}
		dets = append(dets, yoloDetection{
			cx:    at(0, i),
			cy:    at(1, i),
			w:     at(2, i),
			h:     at(3, i),
			conf:  bestProb,
			class: best,
			slug:  slug,
		})
	}
	return nmsYOLO(dets, iouThreshold), nil
}

func (d *ONNXDetector) hasUtilityClasses() bool {
	for _, cls := range d.classes {
		if _, _, _, ok := ClassifyUtilitySlug(cls.Slug); ok {
			return true
		}
	}
	return false
}

// DetectUtilities extracts non-player utility detections from frame within roi
// without modifying player or spike detection state.
func (d *ONNXDetector) DetectUtilities(frame image.Image, roi image.Rectangle) ([]UtilityCandidate, error) {
	if d == nil || d.session == nil {
		return nil, errONNXClosed
	}
	clamped, err := checkROI(frame, roi)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	closed := d.closed
	d.mu.Unlock()
	if closed {
		return nil, errONNXClosed
	}
	if !d.hasUtilityClasses() {
		return nil, nil
	}

	tensor, scale, padX, padY, err := preprocessYOLO640(frame, clamped)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil, errONNXClosed
	}
	output, dims, err := d.session.Run(tensor, []int64{1, 3, onnxInputSize, onnxInputSize})
	d.mu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("minimap: ONNX utility run: %w", err)
	}

	dets, err := DecodeYOLOUtilities(output, dims, d.classes, d.conf, d.iou)
	if err != nil {
		return nil, err
	}
	if len(dets) == 0 {
		return nil, nil
	}

	w, h := clamped.Dx(), clamped.Dy()
	_, playable := d.playableMasksCached(clamped, w, h)
	out := make([]UtilityCandidate, 0, len(dets))
	for _, det := range dets {
		px, py, ok := onnxFramePoint(det.cx, det.cy, clamped, scale, padX, padY)
		if !ok {
			continue
		}
		cx := clampInt(int(math.Round((det.cx-padX)/scale)), 0, w-1)
		cy := clampInt(int(math.Round((det.cy-padY)/scale)), 0, h-1)
		if !playable[cy*w+cx] {
			continue
		}
		kind, team, agentHint, ok := ClassifyUtilitySlug(det.slug)
		if !ok {
			continue
		}
		u, v := d.transform.FrameToNorm(px, py)
		out = append(out, UtilityCandidate{
			PX:        px,
			PY:        py,
			W:         det.w / scale,
			H:         det.h / scale,
			U:         u,
			V:         v,
			Slug:      det.slug,
			Kind:      kind,
			Team:      team,
			AgentHint: agentHint,
			Conf:      det.conf,
		})
	}
	return out, nil
}

// DualONNXDetector wraps a primary player ONNXDetector and an optional
// secondary utility ONNXDetector.
//
// Detect always delegates to the primary detector. DetectUtilities delegates to
// the secondary detector when configured, and falls back to the primary
// detector when secondary is nil.
type DualONNXDetector struct {
	primary   *ONNXDetector
	secondary *ONNXDetector
}

// NewDualONNXDetector constructs a DualONNXDetector from a required primary
// player detector and an optional secondary utility detector.
func NewDualONNXDetector(primary, secondary *ONNXDetector) (*DualONNXDetector, error) {
	if primary == nil {
		return nil, fmt.Errorf("minimap: primary ONNX detector is nil")
	}
	return &DualONNXDetector{
		primary:   primary,
		secondary: secondary,
	}, nil
}

// Primary returns the wrapped primary player detector.
func (d *DualONNXDetector) Primary() *ONNXDetector {
	if d == nil {
		return nil
	}
	return d.primary
}

// Secondary returns the wrapped secondary utility detector, or nil if unset.
func (d *DualONNXDetector) Secondary() *ONNXDetector {
	if d == nil {
		return nil
	}
	return d.secondary
}

// Detect runs player detection on the primary detector.
func (d *DualONNXDetector) Detect(frame image.Image, roi image.Rectangle) ([]Candidate, error) {
	if d == nil || d.primary == nil {
		return nil, errONNXClosed
	}
	return d.primary.Detect(frame, roi)
}

// DetectUtilities runs utility detection on the secondary detector when
// present, otherwise falling back to the primary detector.
func (d *DualONNXDetector) DetectUtilities(frame image.Image, roi image.Rectangle) ([]UtilityCandidate, error) {
	if d == nil {
		return nil, errONNXClosed
	}
	if d.secondary != nil {
		return d.secondary.DetectUtilities(frame, roi)
	}
	if d.primary != nil {
		return d.primary.DetectUtilities(frame, roi)
	}
	return nil, errONNXClosed
}

// LastSpike returns the last spike detection recorded by the primary detector.
func (d *DualONNXDetector) LastSpike() (px, py, conf float64, ok bool) {
	if d == nil || d.primary == nil {
		return 0, 0, 0, false
	}
	return d.primary.LastSpike()
}

// Close closes both the primary and secondary detectors.
func (d *DualONNXDetector) Close() error {
	if d == nil {
		return nil
	}
	var errPrimary, errSecondary error
	if d.primary != nil {
		errPrimary = d.primary.Close()
	}
	if d.secondary != nil && d.secondary != d.primary {
		errSecondary = d.secondary.Close()
	}
	return errors.Join(errPrimary, errSecondary)
}
