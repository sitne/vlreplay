package vodpipeline

// Tests for the timer-derived buy phase: the rising edge the broadcast can
// hide, a video that starts mid-buy, the red spike warning that must not be
// mistaken for a round start, and a late-round countdown that must stay live.

import (
	"context"
	"errors"
	"image"
	"image/color"
	"testing"

	"github.com/sitne/vlreplay/internal/hudocr"
)

// phaseStubOCR answers the timer and score fields with the text mapped to the
// ROI's top-left colour, and fails every unmapped colour.
type phaseStubOCR struct {
	texts map[color.RGBA]string
}

func (p *phaseStubOCR) Read(_ context.Context, roi image.Image) (hudocr.Raw, error) {
	c := color.RGBAModel.Convert(roi.At(0, 0)).(color.RGBA)
	text, ok := p.texts[c]
	if !ok {
		return hudocr.Raw{}, errors.New("phase stub: no text")
	}
	return hudocr.Raw{Text: text, Confidence: 0.99}, nil
}

// phaseColor allocates a distinct ROI colour per field value.
func phaseColor(n byte) color.RGBA {
	return color.RGBA{R: 10 + n, G: 2, B: 3, A: 255}
}

// phaseFrame paints the timer and both score cells with the colours the stub
// maps to timer / left / right, or leaves them black when the text is empty so
// the read fails.
type phaseFrame struct {
	ocr                *phaseStubOCR
	layout             hudocr.Layout
	timer, left, right string
	timerColor         color.RGBA
}

func (f *phaseFrame) image(t *testing.T) image.Image {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	if f.timer != "" {
		c := f.timerColor
		if c == (color.RGBA{}) {
			c = phaseColor(byte(len(f.ocr.texts) + 1))
		}
		f.ocr.texts[c] = f.timer
		fillHUDCell(img, f.layout.Timer, c)
	}
	for _, side := range []struct {
		rect hudocr.ROIRect
		text string
	}{{f.layout.LeftScore, f.left}, {f.layout.RightScore, f.right}} {
		if side.text == "" {
			continue
		}
		c := color.RGBA{R: uint8(60 + len(f.ocr.texts)), G: 9, B: 9, A: 255}
		f.ocr.texts[c] = side.text
		fillHUDCell(img, side.rect, c)
	}
	return img
}

// phaseSampler runs one observation per frame and returns the buy-phase flags.
func phaseSampler(t *testing.T, frames ...*phaseFrame) (*hudSampler, []bool) {
	t.Helper()
	layout := hudocr.VCT2026()
	ocr := &phaseStubOCR{texts: map[color.RGBA]string{}}
	sampler := newHUDSampler(ocr, layout, 10, nil)
	var got []bool
	for i, f := range frames {
		f.ocr = ocr
		f.layout = layout
		sampler.observe(context.Background(), int64(i+1)*500, f.image(t))
		got = append(got, sampler.observations[len(sampler.observations)-1].BuyPhase)
	}
	return sampler, got
}

func TestPhaseTrackerDetectsBuyPhaseAfterTimerOutage(t *testing.T) {
	_, got := phaseSampler(t,
		&phaseFrame{timer: "1:40", left: "0", right: "0"},
		&phaseFrame{}, // the HUD is gone for one frame
		&phaseFrame{timer: "0:24"},
	)
	want := []bool{false, false, true}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("buy phases = %v, want %v", got, want)
		}
	}
}

func TestPhaseTrackerDetectsVideoStartingMidBuy(t *testing.T) {
	// The first readable timer of the run is already inside the buy window, so
	// the rising edge is not in the video at all.
	_, got := phaseSampler(t, &phaseFrame{timer: "0:27"})
	if len(got) != 1 || !got[0] {
		t.Fatalf("buy phases = %v, want the mid-buy video start detected", got)
	}
}

func TestPhaseTrackerDetectsBuyPhaseAfterScoreChange(t *testing.T) {
	_, changed := phaseSampler(t,
		&phaseFrame{timer: "1:40", left: "0", right: "0"},
		&phaseFrame{timer: "0:26", left: "1", right: "0"},
	)
	_, unchanged := phaseSampler(t,
		&phaseFrame{timer: "1:40", left: "0", right: "0"},
		&phaseFrame{timer: "0:26", left: "0", right: "0"},
	)
	if !changed[1] {
		t.Fatalf("buy phases = %v, want the score change to start a buy phase", changed)
	}
	if unchanged[1] {
		t.Fatalf("buy phases without a score change = %v, want the live phase kept", unchanged)
	}
}

func TestPhaseTrackerKeepsLateRoundCountdownLive(t *testing.T) {
	_, got := phaseSampler(t,
		&phaseFrame{timer: "1:40", left: "0", right: "0"},
		&phaseFrame{timer: "0:25", left: "0", right: "0"},
		&phaseFrame{timer: "0:24", left: "0", right: "0"},
	)
	for i, buy := range got {
		if buy {
			t.Fatalf("buy phases = %v: frame %d is a late-round countdown, not a buy phase", got, i)
		}
	}
}

func TestPhaseTrackerRejectsRedSpikeWarning(t *testing.T) {
	red := color.RGBA{R: 230, G: 20, B: 20, A: 255}
	_, got := phaseSampler(t,
		&phaseFrame{timer: "1:40"},
		&phaseFrame{},
		&phaseFrame{timer: "0:20", timerColor: red},
	)
	if len(got) != 3 || got[2] {
		t.Fatalf("buy phases = %v, want the red spike warning vetoed", got)
	}
}

func TestPhaseTrackerRisingEdgeBelowTwentyIsBuy(t *testing.T) {
	var p phaseTracker
	p.update(0, timerSignal{})
	p.update(14, timerSignal{})
	if !p.current() {
		t.Fatal("a near-zero rise into the buy window did not start the buy phase")
	}
	p.update(100, timerSignal{})
	if p.current() {
		t.Fatal("a live countdown did not end the buy phase")
	}
}

func TestPhaseTrackerIgnoresSignalOutsideBuyWindow(t *testing.T) {
	var p phaseTracker
	p.update(100, timerSignal{})
	p.update(31, timerSignal{afterGap: true, timerRed: true})
	if p.current() {
		t.Fatal("a timer above the buy window started a buy phase")
	}
	p.update(30, timerSignal{timerRed: true})
	if p.current() {
		t.Fatal("a red timer reading started a buy phase")
	}
	p.update(0, timerSignal{afterGap: true})
	if p.current() {
		t.Fatal("a zero reading started a buy phase")
	}
}

// TestTimerWarningRedCountsOnlyRedROI checks the pixel veto is relative to the
// timer ROI: a white countdown and a mostly black frame are not the warning,
// while a red timer is.
func TestTimerWarningRedCountsOnlyRedROI(t *testing.T) {
	layout := hudocr.VCT2026()
	bounds := layout.Timer.Bounds(image.Rect(0, 0, 1920, 1080))

	white := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	fillHUDCell(white, layout.Timer, color.RGBA{R: 250, G: 248, B: 245, A: 255})
	if timerWarningRed(white, bounds) {
		t.Error("a white countdown was taken for the red spike warning")
	}

	red := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	fillHUDCell(red, layout.Timer, color.RGBA{R: 230, G: 20, B: 20, A: 255})
	if !timerWarningRed(red, bounds) {
		t.Error("a solid red timer ROI was not detected as the spike warning")
	}

	empty := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	if timerWarningRed(empty, bounds) {
		t.Error("an empty timer ROI was taken for the red spike warning")
	}
	if timerWarningRed(nil, bounds) {
		t.Error("a nil frame was taken for the red spike warning")
	}
}
