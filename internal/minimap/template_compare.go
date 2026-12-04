package minimap

import (
	"fmt"
	"image"
	"math"
)

// newTemplateScales prepares the same portrait at the primary inner size and
// at that size ±2 px. The broadcast does not render the marker at exactly
// 13*scale pixels, and a half-pixel scale error costs more correlation on the
// correct icon than a genuinely different icon picks up, so the label decision
// keeps the best score over these windows instead of trusting one size.
func newTemplateScales(src image.Image, iconSize, innerSize int, cropFraction float64) ([]*template, error) {
	sizes := [3]int{innerSize - 2, innerSize, innerSize + 2}
	scales := make([]*template, 0, len(sizes))
	primary := -1
	for _, size := range sizes {
		if size < 7 || size > iconSize {
			continue
		}
		tmpl, err := newTemplate(src, iconSize, size, cropFraction)
		if err != nil {
			return nil, err
		}
		if size == innerSize {
			primary = len(scales)
		}
		scales = append(scales, tmpl)
	}
	if primary < 0 {
		return nil, fmt.Errorf("minimap: no template scale for inner size %d", innerSize)
	}
	// Callers use scales[0] as the dense-map template, so the primary size has
	// to be first whatever the size filter above dropped.
	if primary != 0 {
		scales[0], scales[primary] = scales[primary], scales[0]
	}
	return scales, nil
}

// invertedRGBNCC is how negative an RGB correlation has to be before the luma
// rescue treats it as inverted contrast rather than as "not this icon". Wall
// texture and background tiles correlate weakly and negatively with any
// portrait; only a near-mirror match is a portrait with the colours flipped.
const invertedRGBNCC = -0.6

// nccAt computes OpenCV TM_CCOEFF_NORMED between the template and the frame
// window centred at (cx, cy), averaged over the three channels. It returns -1
// when the window is not fully inside the frame, matching the border fill in
// v2t's _dense_face_ncc.
func nccAt(img *rgbImage, t *template, cx, cy int) float64 {
	x0 := cx - t.half
	y0 := cy - t.half
	x1 := x0 + t.size
	y1 := y0 + t.size
	if x0 < 0 || y0 < 0 || x1 > img.w || y1 > img.h {
		return -1
	}
	planes := [3][]uint8{img.r, img.g, img.b}
	total := 0.0
	for c := 0; c < 3; c++ {
		if t.norm[c] <= 1e-12 {
			// cv2.TM_CCOEFF_NORMED reports 1.0 for a zero-variance
			// template, whatever the window contains. Keep that quirk so
			// the per-channel average matches the Python detector.
			total += 1
			continue
		}
		var sumI, sumI2, cross float64
		tp := t.px[c]
		src := planes[c]
		ti := 0
		for y := y0; y < y1; y++ {
			row := y * img.w
			for x := x0; x < x1; x++ {
				iv := float64(src[row+x])
				tv := float64(tp[ti])
				sumI += iv
				sumI2 += iv * iv
				cross += iv * tv
				ti++
			}
		}
		n := float64(t.size * t.size)
		num := cross - t.mean[c]*sumI
		den := t.norm[c] * (sumI2 - sumI*sumI/n)
		if den <= 1e-12 {
			continue
		}
		total += num / math.Sqrt(den)
	}
	total /= 3
	if total < invertedRGBNCC {
		// The dark spectate palette can flip the contrast between an agent
		// card and its minimap portrait. Signed RGB NCC then reads a correct
		// match as strongly negative while an unrelated icon wins with a
		// near-zero score; |luma NCC| recovers the structure in that case.
		if lum := math.Abs(lumaNCCAt(img, t, x0, y0)); lum > total {
			total = lum
		}
	}
	return total
}

// lumaNCCAt is nccAt on the BT.601 luma plane. It is only called for windows
// already known to be inside the frame.
func lumaNCCAt(img *rgbImage, t *template, x0, y0 int) float64 {
	var sumI, sumI2, cross float64
	ti := 0
	for y := y0; y < y0+t.size; y++ {
		row := y * img.w
		for x := x0; x < x0+t.size; x++ {
			i := row + x
			iv := 0.299*float64(img.r[i]) + 0.587*float64(img.g[i]) + 0.114*float64(img.b[i])
			sumI += iv
			sumI2 += iv * iv
			cross += iv * float64(t.luma[ti])
			ti++
		}
	}
	n := float64(t.size * t.size)
	num := cross - t.lumaMean*sumI
	den := t.lumaNorm * (sumI2 - sumI*sumI/n)
	if den <= 1e-12 {
		return 0
	}
	return num / math.Sqrt(den)
}

// faceScoreAt returns the best NCC of any template scale over the 3x3
// neighbourhood of (x, y). It fills the dense-map holes in fm with the primary
// scale on demand; the other scales are only evaluated here, where a label is
// being chosen, because scoring them over the whole ROI would triple the dense
// map's cost for no gain in finding the peak.
func faceScoreAt(fm *floatImage, scales []*template, img *rgbImage, x, y int) float64 {
	if len(scales) == 0 {
		return -1
	}
	primary := scales[0]
	best := -math.MaxFloat64
	for yy := y - 1; yy <= y+1; yy++ {
		if yy < 0 || yy >= fm.h {
			continue
		}
		for xx := x - 1; xx <= x+1; xx++ {
			if xx < 0 || xx >= fm.w {
				continue
			}
			i := yy*fm.w + xx
			v := fm.px[i]
			if math.IsNaN(float64(v)) {
				v = float32(nccAt(img, primary, xx, yy))
				fm.px[i] = v
			}
			if float64(v) > best {
				best = float64(v)
			}
		}
	}
	for _, tmpl := range scales[1:] {
		for yy := y - 1; yy <= y+1; yy++ {
			if yy < 0 || yy >= fm.h {
				continue
			}
			for xx := x - 1; xx <= x+1; xx++ {
				if xx < 0 || xx >= fm.w {
					continue
				}
				if v := nccAt(img, tmpl, xx, yy); v > best {
					best = v
				}
			}
		}
	}
	if best == -math.MaxFloat64 {
		return -1
	}
	return best
}
