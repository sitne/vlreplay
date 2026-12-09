package vodpipeline

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"testing"

	"github.com/sitne/vlreplay/internal/hudocr"
)

const (
	// scoreROILeft and scoreROIRight name the two score crops.
	scoreROILeft  = "left"
	scoreROIRight = "right"
)

// roiScoreOCR answers by which score ROI the crop carries, not by call order:
// the sampler paints a marker in each score rectangle, so a change in read order
// cannot silently swap the left and right answers.
type roiScoreOCR struct {
	byROI map[string]string
	calls int
	reads map[string]int
}

func (s *roiScoreOCR) Read(_ context.Context, roi image.Image) (hudocr.Raw, error) {
	s.calls++
	if s.reads == nil {
		s.reads = map[string]int{}
	}
	name := ""
	if roi != nil && !roi.Bounds().Empty() {
		r, g, b, _ := roi.At(0, 0).RGBA()
		switch {
		case r>>8 > 200 && b>>8 > 200 && g>>8 < 60:
			name = scoreROILeft
		case b>>8 > 200 && r>>8 < 60 && g>>8 < 60:
			name = scoreROIRight
		}
	}
	text, ok := s.byROI[name]
	if !ok {
		return hudocr.Raw{}, fmt.Errorf("score OCR: unmarked ROI on call %d", s.calls)
	}
	s.reads[name]++
	return hudocr.Raw{Text: text, Confidence: 0.99}, nil
}

// makeScoreTintFrame paints the score crops' ROI markers and the teal side tint
// the sampler reads to decide which side currently defends.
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
	layout := hudocr.VCT2026()
	mark := func(rect hudocr.ROIRect, c color.RGBA) {
		b := rect.Bounds(img.Bounds())
		for y := b.Min.Y; y < b.Min.Y+2 && y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Min.X+2 && x < b.Max.X; x++ {
				img.SetRGBA(x, y, c)
			}
		}
	}
	// The markers sit above the teal fill (ROI y=10, teal starts at y=20).
	mark(layout.LeftScore, color.RGBA{R: 255, B: 255, A: 255})
	mark(layout.RightScore, color.RGBA{B: 255, A: 255})
	return img
}

// TestHUDSamplerScorePolarity pins which top-bar column is the attacker score.
// rounds.SideSwappedForRound flips it after halftime and on every overlapping
// overtime round, so the boundary cases spell the round number out.
func TestHUDSamplerScorePolarity(t *testing.T) {
	cases := []struct {
		name      string
		left      string
		right     string
		leftTeal  bool
		rightTeal bool
		wantAtk   int
		wantDef   int
		wantDefV  int
		wantAtkV  int
	}{
		{"firstHalfLeftDef", "3", "0", true, false, 0, 3, 1, 0},
		{"firstHalfLeftAtk", "3", "0", false, true, 3, 0, 0, 1},
		{"secondHalfRightTealMeansLeftStartDef", "9", "11", false, true, 11, 9, 1, 0},
		{"secondHalfRightTealSwapped", "10", "8", false, true, 8, 10, 1, 0},
		{"secondHalfLeftTealNowMeansStartAtk", "10", "8", true, false, 10, 8, 0, 1},
		{"monochromeFallback", "4", "2", false, false, 4, 2, 0, 0},
		{"r12UnswappedLeftScoreStaysDefender", "11", "0", true, false, 0, 11, 1, 0},
		{"r13HalftimeLeftScoreBecomesAttacker", "12", "0", true, false, 12, 0, 0, 1},
		{"r24SwappedRightScoreIsAttacker", "11", "12", false, true, 12, 11, 1, 0},
		{"r25OTUnswappedTie", "12", "12", true, false, 12, 12, 1, 0},
		{"r26OTSwapped", "13", "12", true, false, 13, 12, 0, 1},
		{"r27OTUnswappedTie", "13", "13", true, false, 13, 13, 1, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ocr := &roiScoreOCR{byROI: map[string]string{
				scoreROILeft:  tc.left,
				scoreROIRight: tc.right,
			}}
			sampler := newHUDSampler(ocr, hudocr.VCT2026(), 10, nil)
			atk, def, ok := sampler.readScore(context.Background(), makeScoreTintFrame(tc.leftTeal, tc.rightTeal))
			if !ok {
				t.Fatalf("readScore failed")
			}
			if atk != tc.wantAtk || def != tc.wantDef {
				t.Fatalf("got (atk=%d, def=%d), want (atk=%d, def=%d)", atk, def, tc.wantAtk, tc.wantDef)
			}
			if got := ocr.reads[scoreROILeft]; got != 1 {
				t.Errorf("left ROI read %d times, want once", got)
			}
			if got := ocr.reads[scoreROIRight]; got != 1 {
				t.Errorf("right ROI read %d times, want once", got)
			}
			if sampler.leftStartDefVotes != tc.wantDefV || sampler.leftStartAtkVotes != tc.wantAtkV {
				t.Errorf("start-side votes = %d def / %d atk, want %d / %d",
					sampler.leftStartDefVotes, sampler.leftStartAtkVotes, tc.wantDefV, tc.wantAtkV)
			}
		})
	}
}
