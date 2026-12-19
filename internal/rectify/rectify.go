package rectify

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
)

var (
	ErrNilImage         = errors.New("rectify: image is nil or empty")
	ErrInvalidTransform = errors.New("rectify: invalid transform")
)

type Transform struct {
	TX, TY float64
	Scale  float64
	RotRad float64
}

func (t Transform) Valid() bool {
	return isFinite(t.TX) && isFinite(t.TY) && isFinite(t.Scale) && isFinite(t.RotRad) && t.Scale > 0
}

func (t Transform) NormToFrame(u, v float64) (px, py float64) {
	du := u - 0.5
	dv := v - 0.5
	cos := math.Cos(t.RotRad)
	sin := math.Sin(t.RotRad)
	px = t.TX + t.Scale*(cos*du-sin*dv)
	py = t.TY + t.Scale*(sin*du+cos*dv)
	return px, py
}

func (t Transform) FrameToNorm(px, py float64) (u, v float64) {
	if !t.Valid() {
		return 0, 0
	}
	dx := (px - t.TX) / t.Scale
	dy := (py - t.TY) / t.Scale
	cos := math.Cos(t.RotRad)
	sin := math.Sin(t.RotRad)
	u = 0.5 + (cos*dx + sin*dy)
	v = 0.5 + (-sin*dx + cos*dy)
	return u, v
}

type Config struct {
	OutputWidth      int
	OutputHeight     int
	InitialTransform Transform
	SearchROI        image.Rectangle
	MinScale         float64
	MaxScale         float64
	MaxRotRad        float64
	ColorFit         ColorFitOptions
	AlphaThreshold   float32
}

type Rectified struct {
	Width    int
	Height   int
	Crop     *image.NRGBA
	Diff     *image.NRGBA
	DiffGray *image.Gray
	MapAlpha []float32
	ColorFit ColorFit
}

type Rectifier struct {
	cfg           Config
	outW, outH    int
	cleanRGB      []float64
	cleanGray     []float64
	cleanEdge     []float64
	cleanAlpha    []float32
	lastTransform Transform
	hasLast       bool
	lastColorFit  ColorFit
}

func NewRectifier(cleanMap image.Image, cfg Config) (*Rectifier, error) {
	if cleanMap == nil || cleanMap.Bounds().Empty() {
		return nil, ErrNilImage
	}
	b := cleanMap.Bounds()
	outW, outH := cfg.OutputWidth, cfg.OutputHeight
	if outW <= 0 {
		outW = b.Dx()
	}
	if outH <= 0 {
		outH = b.Dy()
	}
	if outW < 2 || outH < 2 {
		return nil, fmt.Errorf("rectify: output size %dx%d must be >= 2x2", outW, outH)
	}
	cfg.OutputWidth, cfg.OutputHeight = outW, outH
	cfg.ColorFit = cfg.ColorFit.withDefaults()
	if cfg.MaxRotRad == 0 {
		cfg.MaxRotRad = 0.08
	} else if cfg.MaxRotRad < 0 {
		cfg.MaxRotRad = 0
	}
	if cfg.AlphaThreshold <= 0 {
		cfg.AlphaThreshold = 0.1
	}

	cleanRGB, cleanGray, cleanAlpha := resampleCleanMap(cleanMap, outW, outH)
	cleanEdge := computeSobelMagnitude(cleanGray, cleanAlpha, outW, outH)
	r := &Rectifier{
		cfg: cfg, outW: outW, outH: outH,
		cleanRGB: cleanRGB, cleanGray: cleanGray, cleanEdge: cleanEdge, cleanAlpha: cleanAlpha,
		lastColorFit: IdentityColorFit(),
	}
	if cfg.InitialTransform.Valid() {
		r.lastTransform = cfg.InitialTransform
		r.hasLast = true
	}
	return r, nil
}

func (r *Rectifier) Align(frame image.Image) (Transform, float64, error) {
	if frame == nil || frame.Bounds().Empty() {
		return Transform{}, 0, ErrNilImage
	}
	fb := frame.Bounds()
	fMinX, fMinY := float64(fb.Min.X), float64(fb.Min.Y)
	fW, fH := float64(fb.Dx()), float64(fb.Dy())
	minScale, maxScale := r.cfg.MinScale, r.cfg.MaxScale
	if minScale <= 0 {
		minScale = 0.25 * math.Min(fW, fH)
	}
	if maxScale <= minScale {
		maxScale = 1.05 * math.Max(fW, fH)
	}
	stride := 1
	maxDim := r.outW
	if r.outH > maxDim {
		maxDim = r.outH
	}
	if maxDim > 96 {
		stride = maxDim / 64
	}
	samples := r.buildAlignSamples(stride)
	if len(samples) < 8 {
		return Transform{}, 0, errors.New("rectify: insufficient opaque reference pixels for alignment")
	}

	var best Transform
	bestScore := math.Inf(-1)
	trySeed := func(tr Transform) {
		if !tr.Valid() || tr.Scale < minScale || tr.Scale > maxScale || math.Abs(tr.RotRad) > r.cfg.MaxRotRad+1e-9 {
			return
		}
		if s := scoreTransform(frame, tr, samples); s > bestScore {
			bestScore, best = s, tr
		}
	}
	if r.hasLast {
		trySeed(r.lastTransform)
	}
	if r.cfg.InitialTransform.Valid() {
		trySeed(r.cfg.InitialTransform)
	}
	if bestScore < 0.7 {
		roi := r.cfg.SearchROI
		if roi.Empty() {
			roi = fb
		} else if roi = roi.Intersect(fb); roi.Empty() {
			roi = fb
		}
		rMinX, rMinY := float64(roi.Min.X), float64(roi.Min.Y)
		rW, rH := float64(roi.Dx()), float64(roi.Dy())
		for si := 0; si < 5; si++ {
			sc := minScale + (float64(si)/4.0)*(maxScale-minScale)
			for yi := 0; yi < 5; yi++ {
				cy := rMinY + (float64(yi)+0.5)/5.0*rH
				for xi := 0; xi < 5; xi++ {
					cx := rMinX + (float64(xi)+0.5)/5.0*rW
					trySeed(Transform{TX: cx, TY: cy, Scale: sc})
				}
			}
		}
		trySeed(Transform{TX: rMinX + 0.5*rW, TY: rMinY + 0.5*rH, Scale: clamp(float64(r.outW), minScale, maxScale)})
	}
	if !best.Valid() {
		best = Transform{TX: fMinX + 0.5*fW, TY: fMinY + 0.5*fH, Scale: clamp(0.8*math.Min(fW, fH), minScale, maxScale)}
		bestScore = scoreTransform(frame, best, samples)
	}

	txStep := math.Max(1.0, 0.08*best.Scale)
	tyStep := txStep
	scStep := math.Max(1.0, 0.08*best.Scale)
	rotStep := 0.02
	if r.cfg.MaxRotRad <= 0 {
		rotStep = 0
	}
	for level := 0; level < 10; level++ {
		improved := true
		for iter := 0; iter < 6 && improved; iter++ {
			improved = false
			for _, dir := range []float64{-1, 1} {
				c := best
				c.TX += dir * txStep
				if s := scoreTransform(frame, c, samples); s > bestScore+1e-6 {
					best, bestScore, improved = c, s, true
				}
			}
			for _, dir := range []float64{-1, 1} {
				c := best
				c.TY += dir * tyStep
				if s := scoreTransform(frame, c, samples); s > bestScore+1e-6 {
					best, bestScore, improved = c, s, true
				}
			}
			for _, dir := range []float64{-1, 1} {
				c := best
				c.Scale = clamp(c.Scale+dir*scStep, minScale, maxScale)
				if c.Scale != best.Scale {
					if s := scoreTransform(frame, c, samples); s > bestScore+1e-6 {
						best, bestScore, improved = c, s, true
					}
				}
			}
			if rotStep > 0 {
				for _, dir := range []float64{-1, 1} {
					c := best
					c.RotRad = clamp(c.RotRad+dir*rotStep, -r.cfg.MaxRotRad, r.cfg.MaxRotRad)
					if c.RotRad != best.RotRad {
						if s := scoreTransform(frame, c, samples); s > bestScore+1e-6 {
							best, bestScore, improved = c, s, true
						}
					}
				}
			}
		}
		txStep *= 0.5
		tyStep *= 0.5
		scStep *= 0.5
		rotStep *= 0.5
	}
	r.lastTransform, r.hasLast = best, true
	return best, bestScore, nil
}

func (r *Rectifier) RectifyAndDiff(frame image.Image, tr Transform) (Rectified, error) {
	if frame == nil || frame.Bounds().Empty() {
		return Rectified{}, ErrNilImage
	}
	if !tr.Valid() {
		return Rectified{}, ErrInvalidTransform
	}
	w, h := r.outW, r.outH
	n := w * h
	obsRGB := make([]float64, 3*n)
	crop := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		v := (float64(y) + 0.5) / float64(h)
		for x := 0; x < w; x++ {
			u := (float64(x) + 0.5) / float64(w)
			px, py := tr.NormToFrame(u, v)
			sr, sg, sb := sampleBilinearRGB(frame, px, py)
			i := y*w + x
			obsRGB[3*i], obsRGB[3*i+1], obsRGB[3*i+2] = sr, sg, sb
			crop.SetNRGBA(x, y, color.NRGBA{R: floatToByte(sr), G: floatToByte(sg), B: floatToByte(sb), A: 255})
		}
	}
	fit := fitColorPlanes(r.cleanRGB, obsRGB, r.cleanAlpha, r.cfg.ColorFit)
	r.lastColorFit, r.lastTransform, r.hasLast = fit, tr, true

	diff := image.NewNRGBA(image.Rect(0, 0, w, h))
	diffGray := image.NewGray(image.Rect(0, 0, w, h))
	mapAlpha := make([]float32, n)
	copy(mapAlpha, r.cleanAlpha)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			if r.cleanAlpha[i] < r.cfg.AlphaThreshold {
				diff.SetNRGBA(x, y, color.NRGBA{A: 255})
				diffGray.SetGray(x, y, color.Gray{Y: 0})
				continue
			}
			cr, cg, cb := fit.Apply(r.cleanRGB[3*i], r.cleanRGB[3*i+1], r.cleanRGB[3*i+2])
			dr := math.Abs(obsRGB[3*i] - cr)
			dg := math.Abs(obsRGB[3*i+1] - cg)
			db := math.Abs(obsRGB[3*i+2] - cb)
			dMag := math.Sqrt((dr*dr + dg*dg + db*db) / 3.0)
			diff.SetNRGBA(x, y, color.NRGBA{R: floatToByte(dr), G: floatToByte(dg), B: floatToByte(db), A: 255})
			diffGray.SetGray(x, y, color.Gray{Y: floatToByte(dMag)})
		}
	}
	return Rectified{Width: w, Height: h, Crop: crop, Diff: diff, DiffGray: diffGray, MapAlpha: mapAlpha, ColorFit: fit}, nil
}

type alignSample struct{ u, v, gray, weight float64 }

func (r *Rectifier) buildAlignSamples(stride int) []alignSample {
	if stride < 1 {
		stride = 1
	}
	var samples []alignSample
	for y := 0; y < r.outH; y += stride {
		v := (float64(y) + 0.5) / float64(r.outH)
		for x := 0; x < r.outW; x += stride {
			i := y*r.outW + x
			a := float64(r.cleanAlpha[i])
			if a < 0.25 {
				continue
			}
			samples = append(samples, alignSample{u: (float64(x) + 0.5) / float64(r.outW), v: v, gray: r.cleanGray[i], weight: a * (1.0 + 2.0*r.cleanEdge[i])})
		}
	}
	return samples
}

func scoreTransform(frame image.Image, tr Transform, samples []alignSample) float64 {
	var sw, sumX, sumY float64
	fb := frame.Bounds()
	minX, maxX := float64(fb.Min.X), float64(fb.Max.X-1)
	minY, maxY := float64(fb.Min.Y), float64(fb.Max.Y-1)
	xs := make([]float64, 0, len(samples))
	ys := make([]float64, 0, len(samples))
	ws := make([]float64, 0, len(samples))
	for _, s := range samples {
		px, py := tr.NormToFrame(s.u, s.v)
		if px < minX || px > maxX || py < minY || py > maxY {
			continue
		}
		sr, sg, sb := sampleBilinearRGB(frame, px, py)
		lum := rgbToLuma(sr, sg, sb)
		xs = append(xs, s.gray)
		ys = append(ys, lum)
		ws = append(ws, s.weight)
		sw += s.weight
		sumX += s.weight * s.gray
		sumY += s.weight * lum
	}
	if len(xs) < len(samples)/2 || sw <= 1e-9 {
		return -1
	}
	meanX, meanY := sumX/sw, sumY/sw
	var num, varX, varY float64
	for i := range xs {
		dx, dy, w := xs[i]-meanX, ys[i]-meanY, ws[i]
		num += w * dx * dy
		varX += w * dx * dx
		varY += w * dy * dy
	}
	denom := math.Sqrt(varX * varY)
	if !isFinite(denom) || denom < 1e-9 {
		return 0
	}
	return num / denom
}

func resampleCleanMap(img image.Image, w, h int) (rgb, gray []float64, alpha []float32) {
	b := img.Bounds()
	bw, bh := float64(b.Dx()), float64(b.Dy())
	n := w * h
	rgb, gray, alpha = make([]float64, 3*n), make([]float64, n), make([]float32, n)
	for y := 0; y < h; y++ {
		sy := float64(b.Min.Y) + (float64(y)+0.5)/float64(h)*bh - 0.5
		for x := 0; x < w; x++ {
			sx := float64(b.Min.X) + (float64(x)+0.5)/float64(w)*bw - 0.5
			r, g, bl, a := sampleBilinearRGBA(img, sx, sy)
			i := y*w + x
			rgb[3*i], rgb[3*i+1], rgb[3*i+2] = r, g, bl
			gray[i] = rgbToLuma(r, g, bl)
			alpha[i] = float32(a)
		}
	}
	return rgb, gray, alpha
}

func computeSobelMagnitude(gray []float64, alpha []float32, w, h int) []float64 {
	mag := make([]float64, w*h)
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			i := y*w + x
			if alpha[i] < 0.25 {
				continue
			}
			tl, tc, tr := gray[(y-1)*w+x-1], gray[(y-1)*w+x], gray[(y-1)*w+x+1]
			ml, mr := gray[y*w+x-1], gray[y*w+x+1]
			bl, bc, br := gray[(y+1)*w+x-1], gray[(y+1)*w+x], gray[(y+1)*w+x+1]
			mag[i] = math.Hypot(-tl+tr-2*ml+2*mr-bl+br, -tl-2*tc-tr+bl+2*bc+br)
		}
	}
	return mag
}

func sampleBilinearRGB(img image.Image, px, py float64) (float64, float64, float64) {
	r, g, b, _ := sampleBilinearRGBA(img, px, py)
	return r, g, b
}

func sampleBilinearRGBA(img image.Image, px, py float64) (r, g, b, a float64) {
	fb := img.Bounds()
	px = clamp(px, float64(fb.Min.X), float64(fb.Max.X-1))
	py = clamp(py, float64(fb.Min.Y), float64(fb.Max.Y-1))
	x0, y0 := int(math.Floor(px)), int(math.Floor(py))
	x1, y1 := min(x0+1, fb.Max.X-1), min(y0+1, fb.Max.Y-1)
	fx, fy := px-float64(x0), py-float64(y0)
	r00, g00, b00, a00 := pixelNRGBAFloat(img.At(x0, y0))
	r10, g10, b10, a10 := pixelNRGBAFloat(img.At(x1, y0))
	r01, g01, b01, a01 := pixelNRGBAFloat(img.At(x0, y1))
	r11, g11, b11, a11 := pixelNRGBAFloat(img.At(x1, y1))
	w00, w10, w01, w11 := (1-fx)*(1-fy), fx*(1-fy), (1-fx)*fy, fx*fy
	return w00*r00 + w10*r10 + w01*r01 + w11*r11,
		w00*g00 + w10*g10 + w01*g01 + w11*g11,
		w00*b00 + w10*b10 + w01*b01 + w11*b11,
		w00*a00 + w10*a10 + w01*a01 + w11*a11
}

func pixelNRGBAFloat(c color.Color) (r, g, b, a float64) {
	cr, cg, cb, ca := c.RGBA()
	if ca == 0 {
		return 0, 0, 0, 0
	}
	return float64(cr) / float64(ca), float64(cg) / float64(ca), float64(cb) / float64(ca), float64(ca) / 65535.0
}

func rgbToLuma(r, g, b float64) float64 { return 0.2126*r + 0.7152*g + 0.0722*b }
func floatToByte(v float64) uint8       { return uint8(math.Round(clamp01(v) * 255.0)) }
