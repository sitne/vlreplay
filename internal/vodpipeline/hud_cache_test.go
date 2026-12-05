package vodpipeline

import (
	"context"
	"image"
	"image/color"
	"testing"

	"github.com/sitne/vlreplay/internal/hudocr"
)

type stubScoreOCR struct {
	calls int
	text  string
}

func (s *stubScoreOCR) Read(_ context.Context, _ image.Image) (hudocr.Raw, error) {
	s.calls++
	return hudocr.Raw{Text: s.text, Confidence: 0.99}, nil
}

func TestHUDScoreCacheSkipsStaticFramesAndRefreshesOnChange(t *testing.T) {
	layout := hudocr.VCT2026()
	makeHUDFrame := func(bright byte) image.Image {
		img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
		for _, rect := range []hudocr.ROIRect{layout.LeftScore, layout.RightScore} {
			b := rect.Bounds(img.Bounds())
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					v := byte(10)
					if (x+y)%2 == 0 {
						v = bright
					}
					img.SetRGBA(x, y, color.RGBA{R: v, G: v, B: v, A: 255})
				}
			}
		}
		return img
	}
	reader := &stubScoreOCR{text: "5"}
	s := newHUDSampler(reader, layout, 0, nil)
	s.cacheScore = true
	staticFrame := makeHUDFrame(220)
	for i := 0; i < 10; i++ {
		a, d, ok := s.readScore(context.Background(), staticFrame)
		if !ok || a != 5 || d != 5 {
			t.Fatalf("frame %d: got (%d,%d,%v), want (5,5,true)", i, a, d, ok)
		}
	}
	if reader.calls != 2 {
		t.Fatalf("static score frames triggered %d OCR reads, want 2 (1 left + 1 right)", reader.calls)
	}
	reader.text = "6"
	a, d, ok := s.readScore(context.Background(), makeHUDFrame(140))
	if !ok || a != 6 || d != 6 {
		t.Fatalf("changed frame: got (%d,%d,%v), want (6,6,true)", a, d, ok)
	}
	if reader.calls != 4 {
		t.Fatalf("changed frame should re-run OCR: calls = %d, want 4", reader.calls)
	}
}
