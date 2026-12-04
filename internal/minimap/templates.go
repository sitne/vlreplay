package minimap

import (
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"sort"

	_ "golang.org/x/image/webp"

	"github.com/sitne/vlreplay/internal/assets"
)

// template is one agent's inner-portrait patch prepared for NCC. Values are in
// straight 0..255 RGB, matching the frame pixels it is compared against.
type template struct {
	size int
	half int
	px   [3][]float32
	mean [3]float64
	norm [3]float64 // sum((template - mean)^2)
}

// newTemplate builds the 13*scale icon template v2t matches: crop the central
// cropFraction of the source icon, resize it to iconSize, then keep the inner
// iconSize-2 square that excludes the outer ring pixels.
func newTemplate(src image.Image, iconSize, innerSize int, cropFraction float64) (*template, error) {
	if src == nil || src.Bounds().Empty() {
		return nil, errors.New("minimap: empty agent icon")
	}
	if !(cropFraction > 0 && cropFraction <= 1) {
		return nil, fmt.Errorf("minimap: crop fraction %g is outside (0, 1]", cropFraction)
	}
	if iconSize <= 0 || innerSize <= 0 || innerSize > iconSize {
		return nil, fmt.Errorf("minimap: invalid template sizes %d/%d", iconSize, innerSize)
	}

	full := rgbFromImageRegion(src, src.Bounds())
	marginY := int((1 - cropFraction) * float64(full.h) * 0.5)
	marginX := int((1 - cropFraction) * float64(full.w) * 0.5)
	sub := full
	if marginY > 0 && marginX > 0 {
		sub = full.crop(marginX, marginY, full.w-2*marginX, full.h-2*marginY)
	}

	resized := resizeAreaRGB(sub, iconSize, iconSize)
	trim := (iconSize - innerSize) / 2
	inner := resized
	if trim > 0 {
		inner = resized.crop(trim, trim, innerSize, innerSize)
	}

	t := &template{
		size: innerSize,
		half: innerSize / 2,
		px:   [3][]float32{make([]float32, innerSize*innerSize), make([]float32, innerSize*innerSize), make([]float32, innerSize*innerSize)},
	}
	planes := [3][]uint8{inner.r, inner.g, inner.b}
	for c := 0; c < 3; c++ {
		var sum float64
		for i, v := range planes[c] {
			f := float64(v)
			t.px[c][i] = float32(f)
			sum += f
		}
		mean := sum / float64(len(planes[c]))
		t.mean[c] = mean
		var norm float64
		for _, v := range t.px[c] {
			d := float64(v) - mean
			norm += d * d
		}
		t.norm[c] = norm
	}
	return t, nil
}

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
	return total / 3
}

// LoadAgentIcons decodes agent icons through an assets.Store. It tries the v2t
// agent icon first and falls back to the killfeed portrait, so a partial asset
// cache still yields a usable template. No image data is embedded in this
// package: callers point it at the same assets the rest of the app uses.
func LoadAgentIcons(store *assets.Store, slugs []string) (map[string]image.Image, error) {
	if store == nil {
		return nil, errors.New("minimap: nil asset store")
	}
	unique := make([]string, 0, len(slugs))
	seen := make(map[string]bool, len(slugs))
	for _, slug := range slugs {
		if slug == "" || seen[slug] {
			continue
		}
		seen[slug] = true
		unique = append(unique, slug)
	}
	sort.Strings(unique)

	out := make(map[string]image.Image, len(unique))
	for _, slug := range unique {
		keys := []string{
			"v2t/agents/" + slug + ".webp",
			"v2t/agents/" + slug + ".png",
			"v2t/agents/" + slug + "_killfeed.webp",
			"v2t/agents/" + slug + "_killfeed.png",
		}
		img, err := decodeFirst(store, keys)
		if err != nil {
			return nil, fmt.Errorf("%w: %s", ErrMissingAgentIcon, slug)
		}
		out[slug] = img
	}
	return out, nil
}

// LoadMapIcon decodes an official minimap texture through an assets.Store. It
// is the image AlignMinimap and the playable-area mask consume.
func LoadMapIcon(store *assets.Store, mapSlug string) (image.Image, error) {
	if store == nil {
		return nil, errors.New("minimap: nil asset store")
	}
	if mapSlug == "" {
		return nil, errors.New("minimap: empty map slug")
	}
	return decodeFirst(store, []string{
		"v2t/maps/" + mapSlug + ".webp",
		"v2t/maps/" + mapSlug + ".png",
	})
}

func decodeFirst(store *assets.Store, keys []string) (image.Image, error) {
	var lastErr error
	for _, key := range keys {
		path, err := store.ResolveImagePath(key)
		if err != nil {
			lastErr = err
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			lastErr = err
			continue
		}
		img, _, decErr := image.Decode(f)
		closeErr := f.Close()
		if decErr != nil {
			lastErr = decErr
			continue
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if img == nil || img.Bounds().Empty() {
			lastErr = errors.New("minimap: decoded image is empty")
			continue
		}
		return img, nil
	}
	if lastErr == nil {
		lastErr = os.ErrNotExist
	}
	return nil, lastErr
}
