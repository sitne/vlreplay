package minimap

import (
	"image"
	"image/color"
	"math"
)

// rgbImage is a tightly packed 8-bit RGB image in scanline order. The detector
// keeps its own planes instead of image.Image so HSV conversion, box filters
// and NCC do not pay interface or colour-model costs per pixel.
type rgbImage struct {
	w, h int
	r    []uint8
	g    []uint8
	b    []uint8
}

func newRGBImage(w, h int) *rgbImage {
	n := w * h
	return &rgbImage{w: w, h: h, r: make([]uint8, n), g: make([]uint8, n), b: make([]uint8, n)}
}

// rgbFromImageRegion copies region of img into straight (non-premultiplied)
// RGB planes. The region is clipped to the image bounds.
func rgbFromImageRegion(img image.Image, region image.Rectangle) *rgbImage {
	if img == nil {
		return newRGBImage(0, 0)
	}
	region = region.Intersect(img.Bounds())
	out := newRGBImage(region.Dx(), region.Dy())
	if out.w == 0 || out.h == 0 {
		return out
	}

	switch src := img.(type) {
	case *image.NRGBA:
		for y := 0; y < out.h; y++ {
			di := y * out.w
			for x := 0; x < out.w; x++ {
				si := src.PixOffset(region.Min.X+x, region.Min.Y+y)
				out.r[di+x] = src.Pix[si]
				out.g[di+x] = src.Pix[si+1]
				out.b[di+x] = src.Pix[si+2]
			}
		}
	case *image.RGBA:
		// image.RGBA is alpha-premultiplied; undo it so transparent icons
		// match the straight RGB v2t reads from its RGBA buffers.
		for y := 0; y < out.h; y++ {
			di := y * out.w
			for x := 0; x < out.w; x++ {
				si := src.PixOffset(region.Min.X+x, region.Min.Y+y)
				a := int(src.Pix[si+3])
				if a == 0 || a == 255 {
					out.r[di+x] = src.Pix[si]
					out.g[di+x] = src.Pix[si+1]
					out.b[di+x] = src.Pix[si+2]
					continue
				}
				out.r[di+x] = uint8((int(src.Pix[si]) * 255 / a))
				out.g[di+x] = uint8((int(src.Pix[si+1]) * 255 / a))
				out.b[di+x] = uint8((int(src.Pix[si+2]) * 255 / a))
			}
		}
	case *image.Gray:
		for y := 0; y < out.h; y++ {
			di := y * out.w
			for x := 0; x < out.w; x++ {
				v := src.Pix[src.PixOffset(region.Min.X+x, region.Min.Y+y)]
				out.r[di+x], out.g[di+x], out.b[di+x] = v, v, v
			}
		}
	case *image.YCbCr:
		for y := 0; y < out.h; y++ {
			di := y * out.w
			for x := 0; x < out.w; x++ {
				fx, fy := region.Min.X+x, region.Min.Y+y
				r, g, b := color.YCbCrToRGB(
					src.Y[src.YOffset(fx, fy)],
					src.Cb[src.COffset(fx, fy)],
					src.Cr[src.COffset(fx, fy)],
				)
				out.r[di+x], out.g[di+x], out.b[di+x] = r, g, b
			}
		}
	default:
		for y := 0; y < out.h; y++ {
			di := y * out.w
			for x := 0; x < out.w; x++ {
				c := color.NRGBAModel.Convert(img.At(region.Min.X+x, region.Min.Y+y)).(color.NRGBA)
				out.r[di+x], out.g[di+x], out.b[di+x] = c.R, c.G, c.B
			}
		}
	}
	return out
}

// crop returns a copy of the x0,y0,w,h window.
func (im *rgbImage) crop(x0, y0, w, h int) *rgbImage {
	out := newRGBImage(w, h)
	if w <= 0 || h <= 0 {
		return out
	}
	for y := 0; y < h; y++ {
		sy := y0 + y
		if sy < 0 || sy >= im.h {
			continue
		}
		copy(out.r[y*w:(y+1)*w], im.r[sy*im.w+x0:sy*im.w+x0+w])
		copy(out.g[y*w:(y+1)*w], im.g[sy*im.w+x0:sy*im.w+x0+w])
		copy(out.b[y*w:(y+1)*w], im.b[sy*im.w+x0:sy*im.w+x0+w])
	}
	return out
}

// hsv converts the image to OpenCV's 8-bit HSV encoding: H in 0..180, S and V
// in 0..255. A grayscale input therefore has S == 0 and never matches the
// red/teal ring masks.
func (im *rgbImage) hsv() (h, s, v []uint8) {
	n := im.w * im.h
	h = make([]uint8, n)
	s = make([]uint8, n)
	v = make([]uint8, n)
	for i := 0; i < n; i++ {
		r := int(im.r[i])
		g := int(im.g[i])
		b := int(im.b[i])
		maxV := max3(r, g, b)
		minV := min3(r, g, b)
		delta := maxV - minV
		v[i] = uint8(maxV)
		if maxV == 0 {
			continue
		}
		s[i] = uint8((delta*255 + maxV/2) / maxV)
		if delta == 0 {
			continue
		}
		var hue int
		switch maxV {
		case r:
			hue = (g - b) * 30 / delta
		case g:
			hue = 60 + (b-r)*30/delta
		default:
			hue = 120 + (r-g)*30/delta
		}
		if hue < 0 {
			hue += 180
		}
		h[i] = uint8(hue)
	}
	return h, s, v
}

// floatImage is a single-channel float image, used for score maps, masks and
// edge maps. A nil slice is not a valid image; construct with newFloatImage.
type floatImage struct {
	w, h int
	px   []float32
}

func newFloatImage(w, h int, fill float32) *floatImage {
	im := &floatImage{w: w, h: h, px: make([]float32, w*h)}
	if fill != 0 {
		for i := range im.px {
			im.px[i] = fill
		}
	}
	return im
}

func (im *floatImage) set(x, y int, v float32) {
	if x < 0 || y < 0 || x >= im.w || y >= im.h {
		return
	}
	im.px[y*im.w+x] = v
}

// gray01 returns luminance in [0, 1], matching OpenCV's BGR2GRAY coefficients.
func (im *rgbImage) gray01() *floatImage {
	out := newFloatImage(im.w, im.h, 0)
	for i := range out.px {
		out.px[i] = (0.114*float32(im.b[i]) + 0.587*float32(im.g[i]) + 0.299*float32(im.r[i])) / 255
	}
	return out
}

// areaWeight is one destination pixel's source span and normalized weights.
type areaWeight struct {
	start int
	w     []float64
}

func areaWeights(srcN, dstN int) []areaWeight {
	out := make([]areaWeight, dstN)
	if srcN <= 0 || dstN <= 0 {
		return out
	}
	scale := float64(srcN) / float64(dstN)
	for i := 0; i < dstN; i++ {
		s0 := float64(i) * scale
		s1 := float64(i+1) * scale
		x0 := clampInt(int(math.Floor(s0)), 0, srcN-1)
		x1 := clampInt(int(math.Ceil(s1)), 1, srcN)
		if x1 <= x0 {
			x1 = x0 + 1
		}
		ws := make([]float64, x1-x0)
		sum := 0.0
		for x := x0; x < x1; x++ {
			l := math.Max(s0, float64(x))
			r := math.Min(s1, float64(x+1))
			if r > l {
				ws[x-x0] = r - l
				sum += r - l
			}
		}
		if sum > 0 {
			for j := range ws {
				ws[j] /= sum
			}
		}
		out[i] = areaWeight{start: x0, w: ws}
	}
	return out
}

// resizeArea resizes a float image with the same pixel-area averaging OpenCV's
// INTER_AREA uses, which is what v2t uses for every template and mask resize.
func resizeArea(src *floatImage, dstW, dstH int) *floatImage {
	out := newFloatImage(dstW, dstH, 0)
	if src == nil || src.w == 0 || src.h == 0 || dstW <= 0 || dstH <= 0 {
		return out
	}
	xw := areaWeights(src.w, dstW)
	yw := areaWeights(src.h, dstH)
	for dy := 0; dy < dstH; dy++ {
		ywRow := yw[dy]
		for dx := 0; dx < dstW; dx++ {
			xwCol := xw[dx]
			var sum float64
			for yy, wy := range ywRow.w {
				row := (ywRow.start+yy)*src.w + xwCol.start
				for xx, wx := range xwCol.w {
					sum += float64(src.px[row+xx]) * wx * wy
				}
			}
			out.px[dy*dstW+dx] = float32(sum)
		}
	}
	return out
}

// resizeAreaRGB resizes straight RGB planes with pixel-area averaging.
func resizeAreaRGB(src *rgbImage, dstW, dstH int) *rgbImage {
	out := newRGBImage(dstW, dstH)
	if src == nil || src.w == 0 || src.h == 0 || dstW <= 0 || dstH <= 0 {
		return out
	}
	xw := areaWeights(src.w, dstW)
	yw := areaWeights(src.h, dstH)
	for dy := 0; dy < dstH; dy++ {
		ywRow := yw[dy]
		for dx := 0; dx < dstW; dx++ {
			xwCol := xw[dx]
			var sr, sg, sb float64
			for yy, wy := range ywRow.w {
				row := (ywRow.start+yy)*src.w + xwCol.start
				for xx, wx := range xwCol.w {
					wt := wx * wy
					sr += float64(src.r[row+xx]) * wt
					sg += float64(src.g[row+xx]) * wt
					sb += float64(src.b[row+xx]) * wt
				}
			}
			di := dy*dstW + dx
			out.r[di] = uint8(clampFloat(sr, 0, 255) + 0.5)
			out.g[di] = uint8(clampFloat(sg, 0, 255) + 0.5)
			out.b[di] = uint8(clampFloat(sb, 0, 255) + 0.5)
		}
	}
	return out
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

// reflect101 mirrors an out-of-range index the way OpenCV's default border
// mode does: ... 2 1 0 | 0 1 2 ... n-1 | n-1 n-2 ...
func reflect101(i, n int) int {
	if n <= 1 {
		return 0
	}
	for i < 0 || i >= n {
		if i < 0 {
			i = -i
		} else {
			i = 2*n - i - 2
		}
	}
	return i
}

// padReflect101 pads a float image by pad pixels on every side.
func padReflect101(src *floatImage, pad int) *floatImage {
	if pad <= 0 {
		return src
	}
	out := newFloatImage(src.w+2*pad, src.h+2*pad, 0)
	for y := 0; y < out.h; y++ {
		sy := reflect101(y-pad, src.h)
		for x := 0; x < out.w; x++ {
			sx := reflect101(x-pad, src.w)
			out.px[y*out.w+x] = src.px[sy*src.w+sx]
		}
	}
	return out
}

// boxFilter returns the normalized k x k box average with reflect-101 borders.
// k is expected to be odd, as every v2t box size is.
func boxFilter(src []float32, w, h, k int) []float32 {
	if w <= 0 || h <= 0 {
		return nil
	}
	if k <= 1 {
		out := make([]float32, len(src))
		copy(out, src)
		return out
	}
	r := k / 2
	padded := newFloatImage(w+2*r, h+2*r, 0)
	for y := 0; y < padded.h; y++ {
		sy := reflect101(y-r, h)
		for x := 0; x < padded.w; x++ {
			sx := reflect101(x-r, w)
			padded.px[y*padded.w+x] = src[sy*w+sx]
		}
	}
	// 2-D integral image of the padded plane.
	iw, ih := padded.w+1, padded.h+1
	integral := make([]float64, iw*ih)
	for y := 0; y < padded.h; y++ {
		rowSum := 0.0
		for x := 0; x < padded.w; x++ {
			rowSum += float64(padded.px[y*padded.w+x])
			integral[(y+1)*iw+(x+1)] = integral[y*iw+(x+1)] + rowSum
		}
	}
	out := make([]float32, w*h)
	inv := 1.0 / float64(k*k)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			x0, y0 := x, y
			x1, y1 := x+k, y+k
			sum := integral[y1*iw+x1] - integral[y0*iw+x1] - integral[y1*iw+x0] + integral[y0*iw+x0]
			out[y*w+x] = float32(sum * inv)
		}
	}
	return out
}

// maxFilter applies a truncated (2r+1) square maximum filter. Truncation at
// the border matches OpenCV's dilate border value, which never invents a peak
// outside the image.
func maxFilter(src []float32, w, h, r int) []float32 {
	if r <= 0 {
		out := make([]float32, len(src))
		copy(out, src)
		return out
	}
	tmp := make([]float32, w*h)
	out := make([]float32, w*h)
	for y := 0; y < h; y++ {
		row := src[y*w : (y+1)*w]
		for x := 0; x < w; x++ {
			lo := x - r
			if lo < 0 {
				lo = 0
			}
			hi := x + r
			if hi >= w {
				hi = w - 1
			}
			m := row[lo]
			for xx := lo + 1; xx <= hi; xx++ {
				if row[xx] > m {
					m = row[xx]
				}
			}
			tmp[y*w+x] = m
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			lo := y - r
			if lo < 0 {
				lo = 0
			}
			hi := y + r
			if hi >= h {
				hi = h - 1
			}
			m := tmp[lo*w+x]
			for yy := lo + 1; yy <= hi; yy++ {
				if tmp[yy*w+x] > m {
					m = tmp[yy*w+x]
				}
			}
			out[y*w+x] = m
		}
	}
	return out
}

// crossOffsets is OpenCV's 7x7 MORPH_ELLIPSE structuring element, which v2t
// uses to suppress a team ring bleeding into the other team's channel.
func crossOffsets() [][2]int {
	rows := [7][2]int{{3, 3}, {1, 5}, {0, 6}, {0, 6}, {0, 6}, {1, 5}, {3, 3}}
	offs := make([][2]int, 0, 29)
	for y, span := range rows {
		for x := span[0]; x <= span[1]; x++ {
			offs = append(offs, [2]int{x - 3, y - 3})
		}
	}
	return offs
}

// crossDilate applies the fixed 7x7 ellipse dilation.
func crossDilate(src []float32, w, h int) []float32 {
	offs := crossOffsets()
	out := make([]float32, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m := float32(math.Inf(-1))
			for _, o := range offs {
				xx, yy := x+o[0], y+o[1]
				if xx < 0 || yy < 0 || xx >= w || yy >= h {
					continue
				}
				if v := src[yy*w+xx]; v > m {
					m = v
				}
			}
			if math.IsInf(float64(m), -1) {
				m = 0
			}
			out[y*w+x] = m
		}
	}
	return out
}

// span is an inclusive horizontal interval.
type span struct{ lo, hi int }

// kernelRow is one row of a circular structuring element.
type kernelRow struct {
	dy    int
	spans []span
}

// circularKernel precomputes the row intervals of an annulus or disk. The
// interval arithmetic includes exactly the integer offsets whose squared
// distance passes the same comparisons NumPy uses.
func circularKernel(kind string, rIn, rOut float64) ([]kernelRow, int) {
	kr := int(math.Ceil(rOut)) + 1
	rows := make([]kernelRow, 0, 2*kr+1)
	count := 0
	for dy := -kr; dy <= kr; dy++ {
		d := float64(dy)
		if math.Abs(d) > rOut {
			continue
		}
		outer := math.Sqrt(rOut*rOut - d*d)
		hi := int(math.Floor(outer))
		lo := int(math.Ceil(-outer))
		if hi < lo {
			continue
		}
		var spans []span
		if kind == "ring" && math.Abs(d) < rIn {
			inner := math.Sqrt(rIn*rIn - d*d)
			negHi := int(math.Floor(-inner))
			posLo := int(math.Ceil(inner))
			if lo <= negHi {
				spans = append(spans, span{lo, negHi})
			}
			if posLo <= hi {
				spans = append(spans, span{posLo, hi})
			}
		} else {
			spans = append(spans, span{lo, hi})
		}
		for _, sp := range spans {
			count += sp.hi - sp.lo + 1
		}
		if len(spans) > 0 {
			rows = append(rows, kernelRow{dy: dy, spans: spans})
		}
	}
	return rows, count
}

// donutRing computes the normalized annulus score and the normalized centre
// disk score for every pixel, then the v2t donut score
// max(0, ring - 0.6*center). maskF is returned for the view-cone tip.
func donutRing(mask []bool, w, h int, rIn, rOut, centerR float64) (donut, maskF []float32) {
	ringRows, ringCount := circularKernel("ring", rIn, rOut)
	centerRows, centerCount := circularKernel("disk", 0, centerR)
	pad := int(math.Ceil(rOut)) + 1
	maskF = make([]float32, w*h)
	for i, v := range mask {
		if v {
			maskF[i] = 1
		}
	}

	padded := newFloatImage(w+2*pad, h+2*pad, 0)
	for y := 0; y < padded.h; y++ {
		sy := reflect101(y-pad, h)
		for x := 0; x < padded.w; x++ {
			sx := reflect101(x-pad, w)
			padded.px[y*padded.w+x] = maskF[sy*w+sx]
		}
	}
	// Row prefix sums let each kernel interval cost O(1).
	prefix := make([]int32, (padded.h)*(padded.w+1))
	for y := 0; y < padded.h; y++ {
		row := y * (padded.w + 1)
		for x := 0; x < padded.w; x++ {
			prefix[row+x+1] = prefix[row+x] + int32(padded.px[y*padded.w+x])
		}
	}
	sumRows := func(rows []kernelRow, x, y int) int32 {
		var total int32
		for _, kr := range rows {
			py := y + pad + kr.dy
			row := py * (padded.w + 1)
			px := x + pad
			for _, sp := range kr.spans {
				total += prefix[row+px+sp.hi+1] - prefix[row+px+sp.lo]
			}
		}
		return total
	}

	donut = make([]float32, w*h)
	if ringCount == 0 {
		ringCount = 1
	}
	if centerCount == 0 {
		centerCount = 1
	}
	ringInv := 1.0 / float64(ringCount)
	centerInv := 1.0 / float64(centerCount)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			ring := float64(sumRows(ringRows, x, y)) * ringInv
			center := float64(sumRows(centerRows, x, y)) * centerInv
			d := ring - 0.6*center
			if d < 0 {
				d = 0
			}
			donut[y*w+x] = float32(d)
		}
	}
	return donut, maskF
}

// rotateFloatCW rotates a float image by k quarter turns clockwise. It is the
// Go equivalent of v2t's _rotate_img for the map/mask inputs.
func rotateFloatCW(src *floatImage, k int) *floatImage {
	k = ((k % 4) + 4) % 4
	if k == 0 {
		return src
	}
	var out *floatImage
	switch k {
	case 1:
		out = newFloatImage(src.h, src.w, 0)
		for y := 0; y < out.h; y++ {
			for x := 0; x < out.w; x++ {
				out.px[y*out.w+x] = src.px[(src.h-1-x)*src.w+y]
			}
		}
	case 2:
		out = newFloatImage(src.w, src.h, 0)
		for y := 0; y < out.h; y++ {
			for x := 0; x < out.w; x++ {
				out.px[y*out.w+x] = src.px[(src.h-1-y)*src.w+(src.w-1-x)]
			}
		}
	default: // 3
		out = newFloatImage(src.h, src.w, 0)
		for y := 0; y < out.h; y++ {
			for x := 0; x < out.w; x++ {
				out.px[y*out.w+x] = src.px[x*src.w+(src.w-1-y)]
			}
		}
	}
	return out
}

// gaussianBlur3 is the 3x3 Gaussian OpenCV uses in the minimap edge maps
// (sigma 0.8), with reflect-101 borders.
func gaussianBlur3(src *floatImage) *floatImage {
	const sigma = 0.8
	k := [3]float64{}
	var sum float64
	for i := -1; i <= 1; i++ {
		v := math.Exp(-float64(i*i) / (2 * sigma * sigma))
		k[i+1] = v
		sum += v
	}
	for i := range k {
		k[i] /= sum
	}
	w, h := src.w, src.h
	tmp := newFloatImage(w, h, 0)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var v float64
			for i := -1; i <= 1; i++ {
				v += k[i+1] * float64(src.px[y*w+reflect101(x+i, w)])
			}
			tmp.px[y*w+x] = float32(v)
		}
	}
	out := newFloatImage(w, h, 0)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var v float64
			for i := -1; i <= 1; i++ {
				v += k[i+1] * float64(tmp.px[reflect101(y+i, h)*w+x])
			}
			out.px[y*w+x] = float32(v)
		}
	}
	return out
}

// sobelMagnitude runs the 3x3 Sobel derivative and returns its gradient
// magnitude, mirroring cv2.Sobel(..., ksize=3) + cv2.hypot.
func sobelMagnitude(src *floatImage) *floatImage {
	w, h := src.w, src.h
	out := newFloatImage(w, h, 0)
	gx := [3][3]float64{{-1, 0, 1}, {-2, 0, 2}, {-1, 0, 1}}
	gy := [3][3]float64{{-1, -2, -1}, {0, 0, 0}, {1, 2, 1}}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy float64
			for ky := -1; ky <= 1; ky++ {
				sy := reflect101(y+ky, h)
				for kx := -1; kx <= 1; kx++ {
					v := float64(src.px[sy*w+reflect101(x+kx, w)])
					dx += gx[ky+1][kx+1] * v
					dy += gy[ky+1][kx+1] * v
				}
			}
			out.px[y*w+x] = float32(math.Hypot(dx, dy))
		}
	}
	return out
}

func max3(a, b, c int) int {
	m := a
	if b > m {
		m = b
	}
	if c > m {
		m = c
	}
	return m
}

func min3(a, b, c int) int {
	m := a
	if b < m {
		m = b
	}
	if c < m {
		m = c
	}
	return m
}
