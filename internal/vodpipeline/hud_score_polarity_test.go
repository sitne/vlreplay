package vodpipeline

import (
	"context"
	"image"
	"image/color"
	"testing"

	"github.com/sitne/vlreplay/internal/hudocr"
)

type staticScoreOCR struct {
	left  string
	right string
	calls int
}

func (s *staticScoreOCR) Read(_ context.Context, _ image.Image) (hudocr.Raw, error) {
	s.calls++
	if s.calls%2 == 1 {
		return hudocr.Raw{Text: s.left, Confidence: 0.99}, nil
	}
	return hudocr.Raw{Text: s.right, Confidence: 0.99}, nil
}

func makeScoreTintFrame(leftTeal, rightTeal bool) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	teal := color.RGBA{R: 30, G: 210, B: 175, A: 255}
	if leftTeal {
		for y := 20; y < 60; y++ {
			for x := 790; x < 870; x++ {
				img.SetRGBA(x, y, teal)
			}
		}
	}
	if rightTeal {
		for y := 20; y < 60; y++ {
			for x := 1050; x < 1130; x++ {
				img.SetRGBA(x, y, teal)
			}
		}
	}
	return img
}

func TestHUDSamplerScorePolarity(t *testing.T) {
	cases := []struct {
		name      string
		left      string
		right     string
		leftTeal  bool
		rightTeal bool
		wantAtk   int
		wantDef   int
	}{
		{"firstHalfLeftDef", "3", "0", true, false, 0, 3},
		{"firstHalfLeftAtk", "3", "0", false, true, 3, 0},
		{"secondHalfMidStartLeftAtkNowMeansStartDef", "9", "11", false, true, 9, 11},
		{"secondHalfMidStartRightTealSwapped", "10", "8", false, true, 10, 8},
		{"secondHalfMidStartLeftTealNowMeansStartAtk", "10", "8", true, false, 10, 8},
		{"monochromeFallback", "4", "2", false, false, 4, 2},
	}
	// Fix expectation for secondHalfMidStartLeftTealNow: total=18>=12, leftTealNow=true => leftIsStartDef=false => left=StartAtk(10), right=StartDef(8).
	// For secondHalfMidStartRightTeal: total>=12, rightTealNow=true => leftIsDefNow=false => leftIsStartDef=true => left=StartDef, right=StartAtk!
	cases[2].wantAtk, cases[2].wantDef = 11, 9
	cases[3].wantAtk, cases[3].wantDef = 8, 10

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ocr := &staticScoreOCR{left: tc.left, right: tc.right}
			sampler := newHUDSampler(ocr, hudocr.VCT2026(), 10, nil)
			atk, def, ok := sampler.readScore(context.Background(), makeScoreTintFrame(tc.leftTeal, tc.rightTeal))
			if !ok {
				t.Fatalf("readScore failed")
			}
			if atk != tc.wantAtk || def != tc.wantDef {
				t.Fatalf("got (atk=%d, def=%d), want (atk=%d, def=%d)", atk, def, tc.wantAtk, tc.wantDef)
			}
		})
	}
}
