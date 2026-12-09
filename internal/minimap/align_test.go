package minimap

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"testing"
)

func rotateRGB(src *rgbImage, k int) *rgbImage {
	k = ((k % 4) + 4) % 4
	if k == 0 {
		return src
	}
	var out *rgbImage
	switch k {
	case 1:
		out = newRGBImage(src.h, src.w)
		for y := 0; y < out.h; y++ {
			for x := 0; x < out.w; x++ {
				sx, sy := y, src.h-1-x
				di := y*out.w + x
				si := sy*src.w + sx
				out.r[di], out.g[di], out.b[di] = src.r[si], src.g[si], src.b[si]
			}
		}
	case 2:
		out = newRGBImage(src.w, src.h)
		for y := 0; y < out.h; y++ {
			for x := 0; x < out.w; x++ {
				sx, sy := src.w-1-x, src.h-1-y
				di := y*out.w + x
				si := sy*src.w + sx
				out.r[di], out.g[di], out.b[di] = src.r[si], src.g[si], src.b[si]
			}
		}
	default:
		out = newRGBImage(src.h, src.w)
		for y := 0; y < out.h; y++ {
			for x := 0; x < out.w; x++ {
				sx, sy := src.w-1-y, x
				di := y*out.w + x
				si := sy*src.w + sx
				out.r[di], out.g[di], out.b[di] = src.r[si], src.g[si], src.b[si]
			}
		}
	}
	return out
}

func syntheticMapImage(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 24, G: 28, B: 34, A: 255})
		}
	}
	hash := func(a, b uint32) uint32 {
		h := a*374761393 + b*668265263
		h = (h ^ (h >> 13)) * 1274126177
		return h ^ (h >> 16)
	}
	drawRect := func(x0, y0, w, h int, v uint8) {
		for y := y0; y < y0+h; y++ {
			for x := x0; x < x0+w; x++ {
				if x >= 0 && y >= 0 && x < size && y < size {
					img.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
				}
			}
		}
	}
	// Asymmetric, edge-rich map-like texture: rooms, corridors and a
	// diagonal band so no rotation is ambiguous.
	for i := 0; i < 36; i++ {
		a := hash(uint32(i), 17)
		b := hash(uint32(i), 91)
		x := int(a % uint32(size-20))
		y := int(b % uint32(size-20))
		w := 12 + int(hash(uint32(i), 5)%uint32(40))
		h := 12 + int(hash(uint32(i), 7)%uint32(40))
		drawRect(x, y, w, h, uint8(70+int(hash(uint32(i), 3)%150)))
	}
	for i := 0; i < size; i++ {
		for d := 0; d < 6; d++ {
			x := i + d
			y := size - 1 - i + d
			if x >= 0 && x < size && y >= 0 && y < size {
				img.SetNRGBA(x, y, color.NRGBA{R: 230, G: 220, B: 200, A: 255})
			}
		}
	}
	return img
}

func pasteMinimap(frame *image.NRGBA, mapImg image.Image, k, size, x0, y0 int) {
	rgb := rgbFromImageRegion(mapImg, mapImg.Bounds())
	rot := rotateRGB(rgb, k)
	scaled := resizeAreaRGB(rot, size, size)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			i := y*size + x
			frame.SetNRGBA(x0+x, y0+y, color.NRGBA{
				R: scaled.r[i], G: scaled.g[i], B: scaled.b[i], A: 255,
			})
		}
	}
}

func TestAlignMinimapSynthetic(t *testing.T) {
	const mapSize = 256
	mapImg := syntheticMapImage(mapSize)
	for _, k := range []int{0, 1, 2, 3} {
		t.Run("rot"+strconv.Itoa(k), func(t *testing.T) {
			frame := syntheticFrame(900, 700)
			const wantSize, wantX, wantY = 300, 80, 100
			pasteMinimap(frame, mapImg, k, wantSize, wantX, wantY)

			got, err := AlignMinimap(frame, mapImg, AlignOptions{
				SearchROI: image.Rect(0, 20, 620, 620),
				SizeMin:   260,
				SizeMax:   450,
			})
			if err != nil {
				t.Fatalf("AlignMinimap: %v", err)
			}
			if got.RotK != k {
				t.Fatalf("rotation = %d, want %d", got.RotK, k)
			}
			if math.Abs(float64(got.X0-wantX)) > 4 || math.Abs(float64(got.Y0-wantY)) > 4 {
				t.Fatalf("position = (%d, %d), want (%d, %d)", got.X0, got.Y0, wantX, wantY)
			}
			if math.Abs(float64(got.Size-wantSize)) > 4 {
				t.Fatalf("size = %d, want %d", got.Size, wantSize)
			}
			if got.Score < 0.5 {
				t.Fatalf("score = %.3f, want >= 0.5", got.Score)
			}
		})
	}
}

func TestAlignDefaultsScaleWithFrameHeight(t *testing.T) {
	cases := []struct {
		name             string
		height           int
		wantROI          image.Rectangle
		wantMin, wantMax int
	}{
		{"720p", 720, image.Rect(0, 13, 347, 320), 173, 300},
		{"1080p", 1080, image.Rect(0, 20, 520, 480), 260, 450},
		{"1440p", 1440, image.Rect(0, 27, 693, 640), 347, 600},
		{"2160p", 2160, image.Rect(0, 40, 1040, 960), 520, 900},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := (AlignOptions{}).normalized(tc.height)
			if got.searchROI != tc.wantROI {
				t.Fatalf("search ROI = %v, want %v", got.searchROI, tc.wantROI)
			}
			if got.sizeMin != tc.wantMin || got.sizeMax != tc.wantMax {
				t.Fatalf("size bounds = %d..%d, want %d..%d", got.sizeMin, got.sizeMax, tc.wantMin, tc.wantMax)
			}
		})
	}

	// Explicit options are frame pixels and must not be scaled again.
	explicit := AlignOptions{
		SearchROI: image.Rect(10, 20, 700, 700),
		SizeMin:   300,
		SizeMax:   500,
	}.normalized(2160)
	if explicit.searchROI != image.Rect(10, 20, 700, 700) || explicit.sizeMin != 300 || explicit.sizeMax != 500 {
		t.Fatalf("explicit options were rescaled: %+v", explicit)
	}
}

func TestAlignMinimapDefaultOptionsAt720p(t *testing.T) {
	mapImg := syntheticMapImage(256)
	frame := syntheticFrame(1280, 720)
	const wantSize, wantX, wantY = 200, 53, 67
	pasteMinimap(frame, mapImg, 0, wantSize, wantX, wantY)

	got, err := AlignMinimap(frame, mapImg, AlignOptions{})
	if err != nil {
		t.Fatalf("AlignMinimap: %v", err)
	}
	if got.RotK != 0 {
		t.Fatalf("rotation = %d, want 0", got.RotK)
	}
	if math.Abs(float64(got.X0-wantX)) > 4 || math.Abs(float64(got.Y0-wantY)) > 4 {
		t.Fatalf("position = (%d, %d), want (%d, %d)", got.X0, got.Y0, wantX, wantY)
	}
	if math.Abs(float64(got.Size-wantSize)) > 4 {
		t.Fatalf("size = %d, want %d", got.Size, wantSize)
	}
}

func TestTransformRotationAndROI(t *testing.T) {
	tr := Transform{X0: 100, Y0: 40, Size: 400, RotK: 1}.Normalized()
	x, y := tr.NormToFrame(0, 0)
	if math.Abs(x-500) > 1e-9 || math.Abs(y-40) > 1e-9 {
		t.Fatalf("NormToFrame(0,0) = (%v, %v), want (500, 40)", x, y)
	}
	u, v := tr.FrameToNorm(x, y)
	if math.Abs(u) > 1e-9 || math.Abs(v) > 1e-9 {
		t.Fatalf("round trip = (%v, %v), want (0, 0)", u, v)
	}
	if got := tr.ROI(24); got != image.Rect(76, 16, 524, 464) {
		t.Fatalf("ROI = %v", got)
	}
	if !tr.Valid() || tr.Rect() != image.Rect(100, 40, 500, 440) {
		t.Fatalf("transform rect/valid mismatch: %v %v", tr.Rect(), tr.Valid())
	}
}
