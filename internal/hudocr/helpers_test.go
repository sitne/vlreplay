package hudocr

import (
	"image"
	"image/color"
	"image/draw"
	"testing"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// solidImage returns an opaque image of the given size filled with c.
func solidImage(width, height int, c color.NRGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: c}, image.Point{}, draw.Src)
	return img
}

// syntheticText renders text in black on white using the standard Go bitmap
// font, then scales it up so the rec model has enough pixels. The real HUD uses
// a game font, so this only checks the plumbing; accuracy on broadcast frames
// is explicitly unverified (see docs/hudocr.md).
func syntheticText(t testing.TB, text string, scale int) image.Image {
	t.Helper()
	if scale < 1 {
		scale = 1
	}
	face := basicfont.Face7x13
	metrics := face.Metrics()
	width := font.MeasureString(face, text).Ceil() + 8
	height := metrics.Ascent.Ceil() + metrics.Descent.Ceil() + 8
	small := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(small, small.Bounds(), image.White, image.Point{}, draw.Src)
	drawer := font.Drawer{
		Dst:  small,
		Src:  image.Black,
		Face: face,
		Dot:  fixed.P(4, 4+metrics.Ascent.Ceil()),
	}
	drawer.DrawString(text)

	big := image.NewRGBA(image.Rect(0, 0, width*scale, height*scale))
	xdraw.NearestNeighbor.Scale(big, big.Bounds(), small, small.Bounds(), xdraw.Src, nil)
	return big
}

// testCharset builds a small alphabet for decoding tests. Class order is blank,
// the listed characters, then PP-OCR's trailing space.
func testCharset(t testing.TB) *Charset {
	t.Helper()
	charset, err := NewCharset([]string{"0", "1", "4", ":", ","})
	if err != nil {
		t.Fatalf("NewCharset: %v", err)
	}
	return charset
}

// classOf returns the CTC class index of character c in charset.
func classOf(t testing.TB, charset *Charset, c string) int {
	t.Helper()
	for i, entry := range charset.chars {
		if entry == c {
			return i
		}
	}
	t.Fatalf("character %q is not in the charset", c)
	return 0
}

// oneHotScores builds a [len(classes), classes] output where each timestep has
// probability 1 at the requested class.
func oneHotScores(classes int, indices ...int) []float32 {
	scores := make([]float32, len(indices)*classes)
	for step, index := range indices {
		scores[step*classes+index] = 1
	}
	return scores
}

// fakeSession records the tensor and returns a canned output.
type fakeSession struct {
	run    func(input []float32, shape []int64) ([]float32, []int64, error)
	closed bool
}

func (f *fakeSession) Run(input []float32, shape []int64) ([]float32, []int64, error) {
	return f.run(input, shape)
}

func (f *fakeSession) Close() error {
	f.closed = true
	return nil
}
