package minimap

import (
	"errors"
	"image"
	"math"
)

// AlignmentStatus reports the outcome of one AlignmentTracker.Evaluate step.
type AlignmentStatus int

const (
	// AlignOK reports that the current minimap transform is valid (or the
	// frame was skipped between periodic checks).
	AlignOK AlignmentStatus = iota
	// AlignDrifted reports that the current transform scored below
	// RealignThreshold and local search did not recover a high-confidence
	// alignment, but the frame has not yet triggered non-live rejection.
	AlignDrifted
	// AlignRealigned reports that local search found and adopted a higher-
	// scoring transform meeting RealignThreshold.
	AlignRealigned
	// AlignNonLive reports that the frame does not contain a live minimap
	// (e.g., replay, player-cam, timeout, or blank transition).
	AlignNonLive
)

// String returns a short human-readable label for the alignment status.
func (s AlignmentStatus) String() string {
	switch s {
	case AlignOK:
		return "ok"
	case AlignDrifted:
		return "drifted"
	case AlignRealigned:
		return "realigned"
	case AlignNonLive:
		return "non_live"
	default:
		return "unknown"
	}
}

// AlignmentTrackerConfig configures periodic drift checks, local re-alignment,
// and non-live frame rejection. Zero or negative fields use their defaults.
type AlignmentTrackerConfig struct {
	// CheckIntervalFrames is the number of frames between periodic NCC checks.
	// Default: 15.
	CheckIntervalFrames int
	// MinLiveScore is the minimum NCC score considered a live minimap frame.
	// Default: 0.35.
	MinLiveScore float64
	// RealignThreshold is the NCC score below which a local re-alignment search
	// is triggered, and the minimum score required to adopt a realigned
	// transform. Default: 0.45.
	RealignThreshold float64
	// MaxConsecutiveLow is the number of consecutive check frames scoring below
	// MinLiveScore before marking a frame AlignNonLive. Default: 3.
	MaxConsecutiveLow int
	// LocalSearchPadPx is the +/- pixel radius around the current (X0, Y0)
	// searched during local re-alignment. Default: 24.
	LocalSearchPadPx int
	// LocalSizePadPx is the +/- pixel radius around the current Size searched
	// during local re-alignment. Default: 16.
	LocalSizePadPx int
}

const (
	defaultCheckIntervalFrames = 15
	defaultMinLiveScore        = 0.35
	defaultRealignThreshold    = 0.45
	defaultMaxConsecutiveLow   = 3
	defaultLocalSearchPadPx    = 24
	defaultLocalSizePadPx      = 16
	immediateNonLiveFactor     = 0.6
)

func (c AlignmentTrackerConfig) normalized() AlignmentTrackerConfig {
	if c.CheckIntervalFrames <= 0 {
		c.CheckIntervalFrames = defaultCheckIntervalFrames
	}
	if c.MinLiveScore <= 0 {
		c.MinLiveScore = defaultMinLiveScore
	}
	if c.RealignThreshold <= 0 {
		c.RealignThreshold = defaultRealignThreshold
	}
	if c.MaxConsecutiveLow <= 0 {
		c.MaxConsecutiveLow = defaultMaxConsecutiveLow
	}
	if c.LocalSearchPadPx <= 0 {
		c.LocalSearchPadPx = defaultLocalSearchPadPx
	}
	if c.LocalSizePadPx <= 0 {
		c.LocalSizePadPx = defaultLocalSizePadPx
	}
	return c
}

// AlignmentTracker monitors minimap alignment across video frames, performs
// bounded local re-alignment when drift occurs, and rejects non-live frames
// such as replays, player-cams, and timeouts.
type AlignmentTracker struct {
	rotations      []*floatImage
	curTmpl        *nccTemplate
	current        Transform
	opts           AlignOptions
	cfg            AlignmentTrackerConfig
	frameCount     int
	consecutiveLow int

	// Telemetry counters updated on every check frame.
	RealignCount  int
	NonLiveFrames int
	LastScore     float64
}

// NewAlignmentTracker constructs an AlignmentTracker from a square reference
// map image, an initial minimap Transform, alignment options, and tracker
// configuration.
func NewAlignmentTracker(mapImg image.Image, initial Transform, opts AlignOptions, cfg AlignmentTrackerConfig) (*AlignmentTracker, error) {
	if mapImg == nil || mapImg.Bounds().Empty() {
		return nil, errors.New("minimap: map image is empty")
	}
	if mapImg.Bounds().Dx() != mapImg.Bounds().Dy() {
		return nil, errors.New("minimap: map image must be square")
	}
	tr, err := mustPositiveTransform(initial)
	if err != nil {
		return nil, err
	}

	mapEdges := buildMapEdgeTemplate(mapImg)
	preSize := minInt(768, maxInt(mapEdges.w, mapEdges.h))
	rotations := make([]*floatImage, 4)
	for k := 0; k < 4; k++ {
		rot := rotateFloatCW(mapEdges, k)
		if rot.w > preSize {
			rot = resizeArea(rot, preSize, preSize)
		}
		rotations[k] = rot
	}

	curTmpl := newNCCTemplate(resizeArea(rotations[tr.RotK], tr.Size, tr.Size))
	return &AlignmentTracker{
		rotations: rotations,
		curTmpl:   curTmpl,
		current:   tr,
		opts:      opts,
		cfg:       cfg.normalized(),
		LastScore: tr.Score,
	}, nil
}

// Current returns the tracker's active minimap Transform.
func (t *AlignmentTracker) Current() Transform {
	return t.current
}

// Evaluate checks whether frame still matches the tracked minimap transform.
//
// On non-check frames (unless forceCheck is true), Evaluate returns the
// current transform with AlignOK and the last measured score without running
// NCC. On check frames, it scores the current transform; if the score falls
// below RealignThreshold, it runs a bounded local search around the current
// transform and adopts any candidate reaching RealignThreshold. Frames that
// remain below MinLiveScore for MaxConsecutiveLow consecutive checks—or drop
// immediately below MinLiveScore*0.6—are reported as AlignNonLive.
func (t *AlignmentTracker) Evaluate(frame image.Image, forceCheck bool) (Transform, AlignmentStatus, float64, error) {
	if frame == nil || frame.Bounds().Empty() {
		return t.current, AlignNonLive, 0, ErrEmptyFrame
	}

	t.frameCount++
	if !forceCheck && t.frameCount%t.cfg.CheckIntervalFrames != 0 {
		return t.current, AlignOK, t.LastScore, nil
	}

	score := t.scoreCurrent(frame)
	if score >= t.cfg.RealignThreshold {
		t.consecutiveLow = 0
		t.current.Score = score
		t.LastScore = score
		return t.current, AlignOK, score, nil
	}

	cand, candScore := t.localSearch(frame)
	if cand.Valid() && candScore >= t.cfg.RealignThreshold {
		cand.Score = candScore
		if cand.Size != t.current.Size || cand.RotK != t.current.RotK {
			t.curTmpl = newNCCTemplate(resizeArea(t.rotations[cand.RotK], cand.Size, cand.Size))
		}
		t.current = cand
		t.consecutiveLow = 0
		t.RealignCount++
		t.LastScore = candScore
		return t.current, AlignRealigned, candScore, nil
	}

	bestScore := score
	if candScore > bestScore {
		bestScore = candScore
	}
	t.LastScore = bestScore

	if bestScore < t.cfg.MinLiveScore {
		t.consecutiveLow++
		if bestScore < t.cfg.MinLiveScore*immediateNonLiveFactor || t.consecutiveLow >= t.cfg.MaxConsecutiveLow {
			t.NonLiveFrames++
			return t.current, AlignNonLive, bestScore, nil
		}
		return t.current, AlignDrifted, bestScore, nil
	}

	t.consecutiveLow = 0
	return t.current, AlignDrifted, bestScore, nil
}

// scoreCurrent computes the edge-map NCC of t.current against frame.
func (t *AlignmentTracker) scoreCurrent(frame image.Image) float64 {
	bounds := frame.Bounds()
	rect := t.current.Rect()
	if !rect.In(bounds) {
		return -1
	}
	// Pad by 2px (clamped to frame) so Sobel + 3x3 Gaussian avoid border artifacts.
	cropRect := t.current.ROI(2).Intersect(bounds)
	frameCrop := rgbFromImageRegion(frame, cropRect)
	frameEdges := gaussianBlur3(sobelMagnitude(frameCrop.gray01()))
	ii := newImageIntegral(frameEdges)
	return ii.ncc(t.curTmpl, t.current.X0-cropRect.Min.X, t.current.Y0-cropRect.Min.Y)
}

// localSearch performs a bounded coarse-to-fine search around t.current within
// +/-LocalSearchPadPx in position and +/-LocalSizePadPx in size.
func (t *AlignmentTracker) localSearch(frame image.Image) (Transform, float64) {
	bounds := frame.Bounds()
	o := t.opts.normalized(bounds.Dy())

	padPos := t.cfg.LocalSearchPadPx
	padSize := t.cfg.LocalSizePadPx

	minAllowedSize := maxInt(16, minInt(o.sizeMin, t.current.Size))
	maxAllowedSize := maxInt(o.sizeMax, t.current.Size)
	loSize := maxInt(minAllowedSize, t.current.Size-padSize)
	hiSize := minInt(maxAllowedSize, t.current.Size+padSize)
	maxFit := minInt(bounds.Dx()-2, bounds.Dy()-2)
	if hiSize > maxFit {
		hiSize = maxFit
	}
	if loSize > hiSize {
		return Transform{}, -1
	}

	xLo := clampInt(t.current.X0-padPos, bounds.Min.X, bounds.Max.X-loSize)
	xHi := clampInt(t.current.X0+padPos, bounds.Min.X, bounds.Max.X-loSize)
	yLo := clampInt(t.current.Y0-padPos, bounds.Min.Y, bounds.Max.Y-loSize)
	yHi := clampInt(t.current.Y0+padPos, bounds.Min.Y, bounds.Max.Y-loSize)
	if xLo > xHi || yLo > yHi {
		return Transform{}, -1
	}

	cropRect := image.Rect(xLo-2, yLo-2, xHi+hiSize+2, yHi+hiSize+2).Intersect(bounds)
	if cropRect.Dx() < loSize || cropRect.Dy() < loSize {
		return Transform{}, -1
	}

	frameCrop := rgbFromImageRegion(frame, cropRect)
	frameEdges := gaussianBlur3(sobelMagnitude(frameCrop.gray01()))
	rot := t.rotations[t.current.RotK]

	// Determine starting pyramid level based on minimap size.
	var baseX, baseY, baseSize int
	if hiSize >= 120 {
		// Stage 1: quarter-resolution search across the full local window.
		qW := maxInt(1, frameEdges.w/4)
		qH := maxInt(1, frameEdges.h/4)
		qEdges := resizeArea(frameEdges, qW, qH)
		qII := newImageIntegral(qEdges)

		bestQX, bestQY, bestQSize, bestQScore := 0, 0, t.current.Size, -2.0
		lxMin := maxInt(0, (xLo-cropRect.Min.X)/4)
		lxMax := minInt(qW-1, (xHi-cropRect.Min.X+3)/4)
		lyMin := maxInt(0, (yLo-cropRect.Min.Y)/4)
		lyMax := minInt(qH-1, (yHi-cropRect.Min.Y+3)/4)

		for _, size := range steppedRange(loSize, hiSize, 4) {
			qs := maxInt(4, int(math.Round(float64(size)/4)))
			if qs > qW || qs > qH {
				continue
			}
			tmpl := newNCCTemplate(resizeArea(rot, qs, qs))
			yEnd := minInt(lyMax, qH-qs)
			xEnd := minInt(lxMax, qW-qs)
			for ly := lyMin; ly <= yEnd; ly++ {
				for lx := lxMin; lx <= xEnd; lx++ {
					s := qII.ncc(tmpl, lx, ly)
					if s > bestQScore {
						bestQScore = s
						bestQX, bestQY, bestQSize = lx, ly, size
					}
				}
			}
		}
		if bestQScore <= -2 {
			return Transform{}, -1
		}

		// Stage 2: half-resolution refinement around the quarter-res peak.
		hW := maxInt(1, frameEdges.w/2)
		hH := maxInt(1, frameEdges.h/2)
		hEdges := resizeArea(frameEdges, hW, hH)
		hII := newImageIntegral(hEdges)

		predHX := int(math.Round(float64(bestQX) * float64(hW) / float64(qW)))
		predHY := int(math.Round(float64(bestQY) * float64(hH) / float64(qH)))
		hLo := maxInt(loSize, bestQSize-4)
		hHi := minInt(hiSize, bestQSize+4)
		bestHX, bestHY, bestHSize, bestHScore := predHX, predHY, bestQSize, -2.0
		const win = 3
		for _, size := range steppedRange(hLo, hHi, 2) {
			hs := maxInt(4, int(math.Round(float64(size)/2)))
			if hs > hW || hs > hH {
				continue
			}
			tmpl := newNCCTemplate(resizeArea(rot, hs, hs))
			for dy := -win; dy <= win; dy++ {
				ly := predHY + dy
				if ly < 0 || ly+hs > hH {
					continue
				}
				for dx := -win; dx <= win; dx++ {
					lx := predHX + dx
					if lx < 0 || lx+hs > hW {
						continue
					}
					s := hII.ncc(tmpl, lx, ly)
					if s > bestHScore {
						bestHScore = s
						bestHX, bestHY, bestHSize = lx, ly, size
					}
				}
			}
		}
		if bestHScore <= -2 {
			bestHX, bestHY, bestHSize = predHX, predHY, bestQSize
		}
		baseX = int(math.Round(float64(bestHX) * float64(frameEdges.w) / float64(hW)))
		baseY = int(math.Round(float64(bestHY) * float64(frameEdges.h) / float64(hH)))
		baseSize = bestHSize
	} else if hiSize >= 48 {
		// Half-resolution stage only for medium-sized minimaps.
		hW := maxInt(1, frameEdges.w/2)
		hH := maxInt(1, frameEdges.h/2)
		hEdges := resizeArea(frameEdges, hW, hH)
		hII := newImageIntegral(hEdges)

		bestHX, bestHY, bestHSize, bestHScore := 0, 0, t.current.Size, -2.0
		lxMin := maxInt(0, (xLo-cropRect.Min.X)/2)
		lxMax := minInt(hW-1, (xHi-cropRect.Min.X+1)/2)
		lyMin := maxInt(0, (yLo-cropRect.Min.Y)/2)
		lyMax := minInt(hH-1, (yHi-cropRect.Min.Y+1)/2)
		for _, size := range steppedRange(loSize, hiSize, 2) {
			hs := maxInt(4, int(math.Round(float64(size)/2)))
			if hs > hW || hs > hH {
				continue
			}
			tmpl := newNCCTemplate(resizeArea(rot, hs, hs))
			yEnd := minInt(lyMax, hH-hs)
			xEnd := minInt(lxMax, hW-hs)
			for ly := lyMin; ly <= yEnd; ly++ {
				for lx := lxMin; lx <= xEnd; lx++ {
					s := hII.ncc(tmpl, lx, ly)
					if s > bestHScore {
						bestHScore = s
						bestHX, bestHY, bestHSize = lx, ly, size
					}
				}
			}
		}
		if bestHScore <= -2 {
			return Transform{}, -1
		}
		baseX = int(math.Round(float64(bestHX) * float64(frameEdges.w) / float64(hW)))
		baseY = int(math.Round(float64(bestHY) * float64(frameEdges.h) / float64(hH)))
		baseSize = bestHSize
	} else {
		// Direct full-resolution search for very small minimaps.
		fullII := newImageIntegral(frameEdges)
		bestX, bestY, bestSize, bestScore := 0, 0, t.current.Size, -2.0
		for size := loSize; size <= hiSize; size++ {
			tmpl := newNCCTemplate(resizeArea(rot, size, size))
			for fy := yLo; fy <= yHi; fy++ {
				ly := fy - cropRect.Min.Y
				if ly < 0 || ly+size > frameEdges.h {
					continue
				}
				for fx := xLo; fx <= xHi; fx++ {
					lx := fx - cropRect.Min.X
					if lx < 0 || lx+size > frameEdges.w {
						continue
					}
					s := fullII.ncc(tmpl, lx, ly)
					if s > bestScore {
						bestScore = s
						bestX, bestY, bestSize = fx, fy, size
					}
				}
			}
		}
		if bestScore <= -2 {
			return Transform{}, -1
		}
		return Transform{
			RotK:  t.current.RotK,
			X0:    bestX,
			Y0:    bestY,
			Size:  bestSize,
			Score: bestScore,
		}, bestScore
	}

	// Stage 3: pixel-level full-resolution refinement around the coarse peak.
	fullII := newImageIntegral(frameEdges)
	fLo := maxInt(loSize, baseSize-2)
	fHi := minInt(hiSize, baseSize+2)
	bestFX, bestFY, bestFSize, bestFScore := baseX, baseY, baseSize, -2.0
	for size := fLo; size <= fHi; size++ {
		tmpl := newNCCTemplate(resizeArea(rot, size, size))
		for dy := -2; dy <= 2; dy++ {
			ly := baseY + dy
			fy := cropRect.Min.Y + ly
			if ly < 0 || ly+size > frameEdges.h || fy < yLo || fy > yHi {
				continue
			}
			for dx := -2; dx <= 2; dx++ {
				lx := baseX + dx
				fx := cropRect.Min.X + lx
				if lx < 0 || lx+size > frameEdges.w || fx < xLo || fx > xHi {
					continue
				}
				s := fullII.ncc(tmpl, lx, ly)
				if s > bestFScore {
					bestFScore = s
					bestFX, bestFY, bestFSize = fx, fy, size
				}
			}
		}
	}
	if bestFScore <= -2 {
		return Transform{}, -1
	}
	return Transform{
		RotK:  t.current.RotK,
		X0:    bestFX,
		Y0:    bestFY,
		Size:  bestFSize,
		Score: bestFScore,
	}, bestFScore
}

// steppedRange returns [lo, hi] advancing by step, always including hi.
func steppedRange(lo, hi, step int) []int {
	if lo > hi {
		return nil
	}
	if step <= 0 {
		step = 1
	}
	out := make([]int, 0, (hi-lo)/step+2)
	for v := lo; v <= hi; v += step {
		out = append(out, v)
	}
	if len(out) == 0 || out[len(out)-1] != hi {
		out = append(out, hi)
	}
	return out
}
