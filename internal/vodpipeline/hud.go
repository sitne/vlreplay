package vodpipeline

import (
	"context"
	"fmt"
	"image"
	"image/draw"

	"github.com/sitne/vlreplay/internal/hudocr"
	"github.com/sitne/vlreplay/internal/rounds"
)

// hudSampler reads the round timer and both top-bar scores from every frame and
// turns them into the observations internal/rounds consumes.
//
// A failed read is dropped, never guessed: a nil field means "not observed", and
// votes over repeated values keep one bad crop from moving a boundary. A frame
// whose timer could not be read keeps the last buy-phase state: the phase is a
// state, and an outage is not evidence that the buy phase ended.
type hudSampler struct {
	reader         OCR
	layout         hudocr.Layout
	maxConsecutive int
	phase          phaseTracker
	// guard ends the run when the HUD says the match is over.
	guard *rounds.Guard

	observations []rounds.Observation
	failures     int
	warnings     []string

	streakStart int64
	streakEnd   int64
	streakLen   int

	cacheScore     bool
	lastScoreLeft  []uint8
	lastScoreRight []uint8
	lastScoreAtk   int
	lastScoreDef   int
	haveLastScore  bool
	scoreCacheHits int
}

// newHUDSampler builds a sampler for one run.
func newHUDSampler(reader OCR, layout hudocr.Layout, maxConsecutive int, guard *rounds.Guard) *hudSampler {
	_, visual := reader.(*hudocr.Reader)
	return &hudSampler{reader: reader, layout: layout, maxConsecutive: maxConsecutive, guard: guard, cacheScore: visual}
}

// observe reads one frame and appends its observation. It never fails: OCR
// errors are counted, and the frame is still represented by a timestamp-only
// observation so the observation timeline keeps the run's end.
func (h *hudSampler) observe(ctx context.Context, tMs int64, frame image.Image) {
	timer, timerOK := h.readTimer(ctx, frame)
	attacker, defender, scoreOK := h.readScore(ctx, frame)
	if timerOK {
		h.phase.update(timer)
	}

	observation := rounds.Observation{TMs: tMs, BuyPhase: h.phase.current()}
	if timerOK {
		observation.RoundTimer = &timer
	}
	if scoreOK {
		observation.ScoreAtk = &attacker
		observation.ScoreDef = &defender
	}
	h.observations = append(h.observations, observation)
	h.guard.Observe(observation)

	if !timerOK && !scoreOK {
		h.noteFailure(tMs)
		return
	}
	h.noteSuccess()
}

// finish records a trailing OCR outage once the frame stream has ended.
func (h *hudSampler) finish() {
	h.flushStreak()
}

// readTimer returns the round timer in seconds.
func (h *hudSampler) readTimer(ctx context.Context, frame image.Image) (int, bool) {
	raw, ok := h.read(ctx, frame, h.layout.Timer)
	if !ok {
		return 0, false
	}
	value, ok := hudocr.Interpret(raw, hudocr.KindTimer)
	if !ok {
		return 0, false
	}
	return value.Number, true
}

// readScore returns the left and right top-bar scores as attacker and defender.
// Both sides must be read: internal/rounds votes the pair, never one side on
// its own.
func (h *hudSampler) readScore(ctx context.Context, frame image.Image) (int, int, bool) {
	leftBounds := h.layout.LeftScore.Bounds(frame.Bounds())
	rightBounds := h.layout.RightScore.Bounds(frame.Bounds())
	if leftBounds.Empty() || rightBounds.Empty() {
		return 0, 0, false
	}
	leftCrop := crop(frame, leftBounds)
	rightCrop := crop(frame, rightBounds)
	leftLuma, leftContrast := lumaFingerprint(leftCrop)
	rightLuma, rightContrast := lumaFingerprint(rightCrop)

	if h.cacheScore && h.haveLastScore && h.scoreCacheHits < 20 &&
		leftContrast >= 16 && rightContrast >= 16 &&
		lumaMeanAbsDiff(leftLuma, h.lastScoreLeft) < 1.5 &&
		lumaMeanAbsDiff(rightLuma, h.lastScoreRight) < 1.5 {
		h.scoreCacheHits++
		return h.lastScoreAtk, h.lastScoreDef, true
	}

	left, leftErr := h.reader.Read(ctx, leftCrop)
	right, rightErr := h.reader.Read(ctx, rightCrop)
	if leftErr != nil || rightErr != nil {
		h.haveLastScore = false
		return 0, 0, false
	}
	combined := hudocr.Raw{
		Text:       left.Text + " - " + right.Text,
		Confidence: min(left.Confidence, right.Confidence),
	}
	value, ok := hudocr.Interpret(combined, hudocr.KindScore)
	if !ok {
		h.haveLastScore = false
		return 0, 0, false
	}
	h.lastScoreLeft = leftLuma
	h.lastScoreRight = rightLuma
	h.lastScoreAtk = value.Left
	h.lastScoreDef = value.Right
	h.haveLastScore = true
	h.scoreCacheHits = 0
	return value.Left, value.Right, true
}

func lumaFingerprint(img image.Image) ([]uint8, uint8) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := make([]uint8, 0, w*h)
	var minL, maxL uint8 = 255, 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			l := uint8((299*(r>>8) + 587*(g>>8) + 114*(bl>>8)) / 1000)
			out = append(out, l)
			if l < minL {
				minL = l
			}
			if l > maxL {
				maxL = l
			}
		}
	}
	return out, maxL - minL
}

func lumaMeanAbsDiff(a, b []uint8) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 255
	}
	var sum int
	for i := range a {
		d := int(a[i]) - int(b[i])
		if d < 0 {
			d = -d
		}
		sum += d
	}
	return float64(sum) / float64(len(a))
}

// read crops one HUD rectangle and runs OCR on it.
func (h *hudSampler) read(ctx context.Context, frame image.Image, rect hudocr.ROIRect) (hudocr.Raw, bool) {
	bounds := rect.Bounds(frame.Bounds())
	if bounds.Empty() {
		return hudocr.Raw{}, false
	}
	raw, err := h.reader.Read(ctx, crop(frame, bounds))
	if err != nil {
		return hudocr.Raw{}, false
	}
	return raw, true
}

// noteFailure counts a frame whose every HUD read failed.
func (h *hudSampler) noteFailure(tMs int64) {
	if h.streakLen == 0 {
		h.streakStart = tMs
	}
	h.streakLen++
	h.streakEnd = tMs
	h.failures++
}

// noteSuccess ends any OCR outage.
func (h *hudSampler) noteSuccess() {
	h.flushStreak()
}

// flushStreak records the outage's warning when it was longer than the
// configured threshold.
func (h *hudSampler) flushStreak() {
	if h.streakLen == 0 {
		return
	}
	if h.maxConsecutive > 0 && h.streakLen > h.maxConsecutive {
		h.warnings = append(h.warnings, fmt.Sprintf(
			"HUD OCR found no readable field for %d consecutive frames (%d–%d ms); round boundaries in that span may be missing",
			h.streakLen, h.streakStart, h.streakEnd))
	}
	h.streakLen = 0
}

// crop copies bounds out of frame into a standalone image.
func crop(frame image.Image, bounds image.Rectangle) image.Image {
	dst := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(dst, dst.Bounds(), frame, bounds.Min, draw.Src)
	return dst
}

// phaseTracker derives the buy-phase flag from the round timer.
//
// The HUD timer shows the buy countdown in the same field as the live countdown,
// so the phase is not a separate text field. A reset from near zero into the
// 0:30 window starts the buy phase; a reading above 0:30 starts the live phase.
// A decreasing timer never changes the phase, and a small increase (an OCR
// misread inside a phase) is ignored because it does not start near zero.
type phaseTracker struct {
	buy       bool
	lastTimer int
	haveTimer bool
}

// update feeds one timer reading and advances the phase.
func (p *phaseTracker) update(timer int) {
	switch {
	case timer > BuyPhaseSeconds:
		p.buy = false
	case p.haveTimer && timer > p.lastTimer &&
		p.lastTimer <= buyPhaseResetTolerance &&
		timer >= BuyPhaseSeconds-buyPhaseResetTolerance:
		p.buy = true
	}
	p.lastTimer = timer
	p.haveTimer = true
}

// current returns the phase the latest observation belongs to.
func (p *phaseTracker) current() bool { return p.buy }
