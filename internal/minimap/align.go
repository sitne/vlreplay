package minimap

import (
	"errors"
	"fmt"
	"image"
	"math"
)

// ErrAlign reports that no rotation/size/offset candidate produced a usable
// minimap correlation.
var ErrAlign = errors.New("minimap: could not align the minimap")

const (
	// referenceAlignHeight is the frame height the default search ROI and size
	// bounds were measured at.
	referenceAlignHeight = 1080.0
	defaultAlignSizeMin  = 260
	defaultAlignSizeMax  = 450
)

// defaultAlignSearchROI is v2t's search window at the 1080p reference height:
// the minimap lives in the upper left of a broadcast frame. Other heights
// scale it with the frame.
var defaultAlignSearchROI = image.Rect(0, 20, 520, 480)

// AlignOptions scopes AlignMinimap. The zero value selects v2t's defaults.
type AlignOptions struct {
	// SearchROI is the region that can contain the minimap, in frame
	// coordinates. Empty selects the 1080p default scaled to the frame height.
	SearchROI image.Rectangle
	// SizeMin and SizeMax bound the candidate minimap edge in pixels. Zero
	// selects 260 and 450 scaled to the frame height.
	SizeMin int
	SizeMax int
	// CoarseFactor is the downsample factor of the initial size/rotation
	// search. Zero selects 8.
	CoarseFactor int
}

type alignOptions struct {
	searchROI image.Rectangle
	sizeMin   int
	sizeMax   int
	coarse    int
}

func (o AlignOptions) normalized(frameHeight int) alignOptions {
	out := alignOptions{
		searchROI: o.SearchROI,
		sizeMin:   o.SizeMin,
		sizeMax:   o.SizeMax,
		coarse:    o.CoarseFactor,
	}
	scale := 1.0
	if frameHeight > 0 {
		scale = float64(frameHeight) / referenceAlignHeight
	}
	scaled := func(v int) int {
		if scale == 1 {
			return v
		}
		return int(math.Round(float64(v) * scale))
	}
	if out.searchROI.Empty() {
		r := defaultAlignSearchROI
		out.searchROI = image.Rect(scaled(r.Min.X), scaled(r.Min.Y), scaled(r.Max.X), scaled(r.Max.Y))
	}
	if out.sizeMin <= 0 {
		out.sizeMin = scaled(defaultAlignSizeMin)
	}
	if out.sizeMax <= 0 {
		out.sizeMax = scaled(defaultAlignSizeMax)
	}
	if out.coarse <= 0 {
		out.coarse = 8
	}
	return out
}

// nccTemplate is a float template with the sums TM_CCOEFF_NORMED needs.
type nccTemplate struct {
	w, h int
	px   []float32
	mean float64
	norm float64
}

func newNCCTemplate(im *floatImage) *nccTemplate {
	t := &nccTemplate{w: im.w, h: im.h, px: im.px}
	n := float64(im.w * im.h)
	var sum, sumSq float64
	for _, v := range im.px {
		f := float64(v)
		sum += f
		sumSq += f * f
	}
	t.mean = sum / n
	t.norm = sumSq - sum*sum/n
	return t
}

// imageIntegral holds the summed-area tables of an image and its square so a
// window's mean and variance are O(1). Only the template cross-correlation is
// still proportional to the template area.
type imageIntegral struct {
	im      *floatImage
	sum, sq []float64
}

func newImageIntegral(im *floatImage) *imageIntegral {
	iw := im.w + 1
	ii := &imageIntegral{
		im:  im,
		sum: make([]float64, iw*(im.h+1)),
		sq:  make([]float64, iw*(im.h+1)),
	}
	for y := 0; y < im.h; y++ {
		var rowSum, rowSq float64
		for x := 0; x < im.w; x++ {
			v := float64(im.px[y*im.w+x])
			rowSum += v
			rowSq += v * v
			ii.sum[(y+1)*iw+(x+1)] = ii.sum[y*iw+(x+1)] + rowSum
			ii.sq[(y+1)*iw+(x+1)] = ii.sq[y*iw+(x+1)] + rowSq
		}
	}
	return ii
}

// ncc evaluates one fully-contained template position.
func (ii *imageIntegral) ncc(t *nccTemplate, x, y int) float64 {
	tw, th := t.w, t.h
	if x < 0 || y < 0 || x+tw > ii.im.w || y+th > ii.im.h {
		return -1
	}
	if t.norm <= 1e-12 {
		// OpenCV returns 1.0 for a constant template.
		return 1
	}
	n := float64(tw * th)
	iw := ii.im.w + 1
	sumI := ii.sum[(y+th)*iw+(x+tw)] - ii.sum[y*iw+(x+tw)] - ii.sum[(y+th)*iw+x] + ii.sum[y*iw+x]
	sumI2 := ii.sq[(y+th)*iw+(x+tw)] - ii.sq[y*iw+(x+tw)] - ii.sq[(y+th)*iw+x] + ii.sq[y*iw+x]
	var cross float64
	for ty := 0; ty < th; ty++ {
		row := (y + ty) * ii.im.w
		trow := ty * tw
		for tx := 0; tx < tw; tx++ {
			cross += float64(ii.im.px[row+x+tx]) * float64(t.px[trow+tx])
		}
	}
	num := cross - t.mean*sumI
	den := t.norm * (sumI2 - sumI*sumI/n)
	if den <= 1e-12 {
		return 0
	}
	return num / math.Sqrt(den)
}

// bestNCCScan evaluates every fully-contained template position.
func bestNCCScan(ii *imageIntegral, t *nccTemplate) (int, int, float64) {
	bestX, bestY := 0, 0
	best := -2.0
	if t.w > ii.im.w || t.h > ii.im.h {
		return bestX, bestY, best
	}
	for y := 0; y+t.h <= ii.im.h; y++ {
		for x := 0; x+t.w <= ii.im.w; x++ {
			score := ii.ncc(t, x, y)
			if score > best {
				best = score
				bestX, bestY = x, y
			}
		}
	}
	return bestX, bestY, best
}

// AlignMinimap finds the minimap's 90-degree rotation, size and top-left
// position by correlating edge maps of mapImage and the frame. It mirrors
// v2t's align_minimap, searching rotation and size on a coarse pyramid and
// refining position and size at half and full resolution. Score is the
// full-resolution NCC of the winning candidate.
func AlignMinimap(frame, mapImage image.Image, opts AlignOptions) (Transform, error) {
	if frame == nil || frame.Bounds().Empty() {
		return Transform{}, ErrEmptyFrame
	}
	if mapImage == nil || mapImage.Bounds().Empty() {
		return Transform{}, errors.New("minimap: map image is empty")
	}
	if mapImage.Bounds().Dx() != mapImage.Bounds().Dy() {
		return Transform{}, errors.New("minimap: map image must be square")
	}
	o := opts.normalized(frame.Bounds().Dy())
	search := o.searchROI.Intersect(frame.Bounds())
	if search.Empty() {
		return Transform{}, ErrInvalidROI
	}
	if search.Dx() < 16 || search.Dy() < 16 {
		return Transform{}, fmt.Errorf("minimap: search ROI %v is too small", search)
	}

	frameCrop := rgbFromImageRegion(frame, search)
	frameEdges := gaussianBlur3(sobelMagnitude(frameCrop.gray01()))
	mapEdges := buildMapEdgeTemplate(mapImage)

	maxSize := minInt(o.sizeMax, frameCrop.w-2, frameCrop.h-2)
	if maxSize < o.sizeMin {
		return Transform{}, fmt.Errorf("minimap: no candidate size fits search ROI %v", search)
	}

	// Keep a high-resolution copy per rotation so the per-size resizes do not
	// repeatedly walk the full-resolution map texture.
	preSize := minInt(768, maxInt(mapEdges.w, mapEdges.h))
	rotations := make([]*floatImage, 4)
	for k := 0; k < 4; k++ {
		rot := rotateFloatCW(mapEdges, k)
		if rot.w > preSize {
			rot = resizeArea(rot, preSize, preSize)
		}
		rotations[k] = rot
	}

	// Stage 1: coarse rotation/size/position search.
	factor := o.coarse
	cropW := maxInt(1, frameCrop.w/factor)
	cropH := maxInt(1, frameCrop.h/factor)
	coarseCrop := resizeArea(frameEdges, cropW, cropH)
	coarseIntegral := newImageIntegral(coarseCrop)
	coarseMin := maxInt(8, int(math.Ceil(float64(o.sizeMin)/float64(factor))))
	coarseMax := maxInt(coarseMin, maxSize/factor)

	bestScore := -2.0
	bestRot := 0
	bestSize := o.sizeMin
	bestX, bestY := 0, 0
	for k := 0; k < 4; k++ {
		for cs := coarseMin; cs <= coarseMax; cs += 2 {
			tmpl := newNCCTemplate(resizeArea(rotations[k], cs, cs))
			x, y, score := bestNCCScan(coarseIntegral, tmpl)
			if score > bestScore {
				bestScore = score
				bestRot = k
				bestSize = cs * factor
				bestX = x * factor
				bestY = y * factor
			}
		}
	}
	if bestScore <= -2 {
		return Transform{}, ErrAlign
	}

	// Stage 2: refine at half resolution around the coarse result.
	halfW := maxInt(1, frameCrop.w/2)
	halfH := maxInt(1, frameCrop.h/2)
	halfCrop := resizeArea(frameEdges, halfW, halfH)
	halfIntegral := newImageIntegral(halfCrop)
	predX := bestX / 2
	predY := bestY / 2
	loSize := maxInt(o.sizeMin, bestSize-factor)
	hiSize := minInt(maxSize, bestSize+factor)
	win := factor/2 + 1
	bestHalfX, bestHalfY := predX, predY
	bestHalfSize := bestSize
	bestHalfScore := -2.0
	for size := loSize; size <= hiSize; size += 2 {
		hs := maxInt(2, int(math.RoundToEven(float64(size)/2)))
		tmpl := newNCCTemplate(resizeArea(rotations[bestRot], hs, hs))
		for dy := -win; dy <= win; dy++ {
			y := predY + dy
			if y < 0 || y+hs > halfH {
				continue
			}
			for dx := -win; dx <= win; dx++ {
				x := predX + dx
				if x < 0 || x+hs > halfW {
					continue
				}
				score := halfIntegral.ncc(tmpl, x, y)
				if score > bestHalfScore {
					bestHalfScore = score
					bestHalfX, bestHalfY, bestHalfSize = x, y, size
				}
			}
		}
	}
	if bestHalfScore <= -2 {
		bestHalfX, bestHalfY, bestHalfSize = predX, predY, bestSize
	}

	// Stage 3: pixel-level refinement at full resolution.
	fullIntegral := newImageIntegral(frameEdges)
	baseX := bestHalfX * 2
	baseY := bestHalfY * 2
	loSize = maxInt(o.sizeMin, bestHalfSize-2)
	hiSize = minInt(maxSize, bestHalfSize+2)
	bestFullX, bestFullY, bestFullSize, bestFullScore := baseX, baseY, bestHalfSize, -2.0
	for size := loSize; size <= hiSize; size++ {
		tmpl := newNCCTemplate(resizeArea(rotations[bestRot], size, size))
		for dy := -2; dy <= 2; dy++ {
			y := baseY + dy
			if y < 0 || y+size > frameCrop.h {
				continue
			}
			for dx := -2; dx <= 2; dx++ {
				x := baseX + dx
				if x < 0 || x+size > frameCrop.w {
					continue
				}
				score := fullIntegral.ncc(tmpl, x, y)
				if score > bestFullScore {
					bestFullScore = score
					bestFullX, bestFullY, bestFullSize = x, y, size
				}
			}
		}
	}
	if bestFullScore <= -2 {
		return Transform{}, ErrAlign
	}
	return Transform{
		RotK:  bestRot,
		X0:    search.Min.X + bestFullX,
		Y0:    search.Min.Y + bestFullY,
		Size:  bestFullSize,
		Score: bestFullScore,
	}, nil
}

// buildMapEdgeTemplate mirrors v2t's build_map_edge_template: alpha silhouette
// plus wall luminance, Sobel gradient, then a light Gaussian.
func buildMapEdgeTemplate(mapImage image.Image) *floatImage {
	rgb := rgbFromImageRegion(mapImage, mapImage.Bounds())
	alpha := alpha01(mapImage)
	gray := rgb.gray01()
	composite := newFloatImage(gray.w, gray.h, 0)
	for i := range composite.px {
		a := alpha.px[i]
		composite.px[i] = gray.px[i]*a + 0.5*a
	}
	return gaussianBlur3(sobelMagnitude(composite))
}

// alpha01 returns the alpha channel in [0, 1].
func alpha01(img image.Image) *floatImage {
	b := img.Bounds()
	out := newFloatImage(b.Dx(), b.Dy(), 0)
	if src, ok := img.(*image.NRGBA); ok {
		for y := 0; y < out.h; y++ {
			for x := 0; x < out.w; x++ {
				out.px[y*out.w+x] = float32(src.Pix[src.PixOffset(b.Min.X+x, b.Min.Y+y)+3]) / 255
			}
		}
		return out
	}
	for y := 0; y < out.h; y++ {
		for x := 0; x < out.w; x++ {
			_, _, _, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			out.px[y*out.w+x] = float32(a) / 65535
		}
	}
	return out
}

func minInt(a ...int) int {
	m := a[0]
	for _, v := range a[1:] {
		if v < m {
			m = v
		}
	}
	return m
}

func maxInt(a ...int) int {
	m := a[0]
	for _, v := range a[1:] {
		if v > m {
			m = v
		}
	}
	return m
}
