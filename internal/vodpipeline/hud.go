package vodpipeline

import (
	"context"
	"fmt"
	"image"
	"image/draw"

	"github.com/sitne/vlreplay/internal/hudocr"
	"github.com/sitne/vlreplay/internal/rounds"
)

const (
	// neverSampledEconMs marks lastEconMs before the first economy sample.
	neverSampledEconMs = -100000

	scoreTealMinPixels = 80

	economyMinGapMs    = 15000
	economyRetryGapMs  = 25000
	economyEarlyMinSec = 65
	economyEarlyMaxSec = 105
	economyLateMinSec  = 70
	economyLateMaxSec  = 102

	timerOutageGapMs        = 10000
	timerRedWarningFraction = 0.10
)

type cardEconomySample struct {
	tMs    int64
	shield [10]int
	money  [10]int
}

// hudSampler reads the round timer and both top-bar scores from every frame and
// turns them into the observations internal/rounds consumes. A failed read is
// dropped, never guessed: votes over repeated values keep one bad crop from
// moving a boundary, and an unreadable timer keeps the last buy-phase state.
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

	cacheScore        bool
	lastScoreLeft     []uint8
	lastScoreRight    []uint8
	lastScoreAtk      int
	lastScoreDef      int
	haveLastScore     bool
	scoreCacheHits    int
	leftStartDefVotes int
	leftStartAtkVotes int

	haveTimerRead   bool
	lastTimerReadMs int64
	timerMissed     bool
	phaseScore      [2]int
	havePhaseScore  bool

	sampleEconomy bool
	economies     []cardEconomySample
	lastEconMs    int64
	lastEconScore [2]int
	haveEconScore bool
}

// newHUDSampler builds a sampler for one run.
func newHUDSampler(reader OCR, layout hudocr.Layout, maxConsecutive int, guard *rounds.Guard) *hudSampler {
	_, visual := reader.(*hudocr.Reader)
	return &hudSampler{
		reader:         reader,
		layout:         layout,
		maxConsecutive: maxConsecutive,
		guard:          guard,
		cacheScore:     visual,
		lastEconMs:     neverSampledEconMs,
	}
}

// observe reads one frame and appends its observation. It never fails: OCR
// errors are counted, and the frame is still represented by a timestamp-only
// observation so the observation timeline keeps the run's end.
func (h *hudSampler) observe(ctx context.Context, tMs int64, frame image.Image) {
	prevAtk, prevDef, hadScore := h.phaseScore[0], h.phaseScore[1], h.havePhaseScore
	timer, timerOK := h.readTimer(ctx, frame)
	attacker, defender, scoreOK := h.readScore(ctx, frame)
	if timerOK {
		signal := timerSignal{
			afterGap:     !h.haveTimerRead || h.timerMissed || tMs-h.lastTimerReadMs > timerOutageGapMs,
			scoreChanged: scoreOK && hadScore && (attacker != prevAtk || defender != prevDef),
		}
		if timer > 0 && timer <= BuyPhaseSeconds {
			signal.timerRed = timerWarningRed(frame, h.layout.Timer.Bounds(frame.Bounds()))
		}
		h.phase.update(timer, signal)
		h.haveTimerRead = true
		h.lastTimerReadMs = tMs
		h.timerMissed = false
	} else {
		h.timerMissed = true
	}
	if scoreOK {
		h.phaseScore = [2]int{attacker, defender}
		h.havePhaseScore = true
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
	if h.economyDue(tMs, timer, timerOK, attacker, defender, scoreOK) {
		if scoreOK {
			h.lastEconScore = [2]int{attacker, defender}
			h.haveEconScore = true
		}
		h.readCardEconomy(ctx, tMs, frame)
	}
}

func (h *hudSampler) economyDue(tMs int64, timer int, timerOK bool, attacker, defender int, scoreOK bool) bool {
	if !h.cacheScore && !h.sampleEconomy {
		return false
	}
	if tMs-h.lastEconMs < economyMinGapMs {
		return false
	}
	if !timerOK {
		return false
	}
	changed := scoreOK && (!h.haveEconScore || attacker != h.lastEconScore[0] || defender != h.lastEconScore[1])
	if changed && timer >= economyEarlyMinSec && timer <= economyEarlyMaxSec {
		return true
	}
	return tMs-h.lastEconMs >= economyRetryGapMs &&
		timer >= economyLateMinSec && timer <= economyLateMaxSec
}

func (h *hudSampler) readCardEconomy(ctx context.Context, tMs int64, frame image.Image) {
	sample := cardEconomySample{tMs: tMs}
	for i := range sample.shield {
		sample.shield[i] = -1
		sample.money[i] = -1
	}
	found := false
	readCard := func(slot int, card hudocr.CardROIs) {
		if value, ok := h.readEconomyROI(ctx, frame, card.Armor, hudocr.KindShield); ok {
			sample.shield[slot] = value
			found = true
		}
		if value, ok := h.readEconomyROI(ctx, frame, card.Money, hudocr.KindMoney); ok {
			sample.money[slot] = value
			found = true
		}
	}
	for i, card := range h.layout.LeftCards {
		readCard(i, card)
	}
	for i, card := range h.layout.RightCards {
		readCard(len(h.layout.LeftCards)+i, card)
	}
	if !found {
		return
	}
	h.economies = append(h.economies, sample)
	h.lastEconMs = tMs
}

func (h *hudSampler) readEconomyROI(ctx context.Context, frame image.Image, rect hudocr.ROIRect, kind hudocr.Kind) (int, bool) {
	raw, ok := h.read(ctx, frame, rect)
	if !ok {
		return 0, false
	}
	value, ok := hudocr.Interpret(raw, kind)
	if !ok {
		return 0, false
	}
	return value.Number, true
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
	h.observeScorePolarity(frame, value.Left+value.Right)
	atk, def := value.Left, value.Right
	if h.leftStartDefVotes > h.leftStartAtkVotes {
		atk, def = value.Right, value.Left
	}
	h.lastScoreLeft = leftLuma
	h.lastScoreRight = rightLuma
	h.lastScoreAtk = atk
	h.lastScoreDef = def
	h.haveLastScore = true
	h.scoreCacheHits = 0
	return atk, def, true
}

func (h *hudSampler) observeScorePolarity(frame image.Image, totalScore int) {
	if frame == nil {
		return
	}
	b := frame.Bounds()
	w, fh := b.Dx(), b.Dy()
	if w < 640 || fh < 360 {
		return
	}
	sx := float64(w) / 1920.0
	sy := float64(fh) / 1080.0
	countTeal := func(x0f, y0f, x1f, y1f float64) int {
		x0 := b.Min.X + int(x0f*sx)
		y0 := b.Min.Y + int(y0f*sy)
		x1 := b.Min.X + int(x1f*sx)
		y1 := b.Min.Y + int(y1f*sy)
		if x0 < b.Min.X {
			x0 = b.Min.X
		}
		if y0 < b.Min.Y {
			y0 = b.Min.Y
		}
		if x1 > b.Max.X {
			x1 = b.Max.X
		}
		if y1 > b.Max.Y {
			y1 = b.Max.Y
		}
		teal := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				r16, g16, b16, _ := frame.At(x, y).RGBA()
				r, g, bl := int(r16>>8), int(g16>>8), int(b16>>8)
				if g > 100 && bl > 75 && g-r > 30 {
					teal++
				}
			}
		}
		return teal
	}
	minPx := int(float64(scoreTealMinPixels) * sx * sy)
	if minPx < 16 {
		minPx = 16
	}
	leftTeal := countTeal(780, 10, 880, 72)
	rightTeal := countTeal(1040, 10, 1140, 72)
	var leftIsDefNow bool
	switch {
	case leftTeal >= minPx && leftTeal >= rightTeal*3:
		leftIsDefNow = true
	case rightTeal >= minPx && rightTeal >= leftTeal*3:
		leftIsDefNow = false
	default:
		return
	}
	leftIsStartDef := leftIsDefNow
	if rounds.SideSwappedForRound(totalScore + 1) {
		leftIsStartDef = !leftIsDefNow
	}
	if leftIsStartDef {
		h.leftStartDefVotes++
	} else {
		h.leftStartAtkVotes++
	}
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
// The HUD timer shows the buy countdown in the same field as the live
// countdown. A reading above 0:30 starts the live phase; a rise from near zero
// into the buy window starts the buy phase. A buy-window reading after a timer
// outage or score change is equally a round start, since the broadcast can hide
// the rising edge; a clearly red timer ROI vetoes it as the spike warning.
type phaseTracker struct {
	buy       bool
	lastTimer int
	haveTimer bool
}

type timerSignal struct {
	afterGap     bool
	scoreChanged bool
	timerRed     bool
}

// update feeds one timer reading and advances the phase.
func (p *phaseTracker) update(timer int, signal timerSignal) {
	switch {
	case timer > BuyPhaseSeconds:
		p.buy = false
	case p.haveTimer && timer > p.lastTimer &&
		p.lastTimer <= buyPhaseResetTolerance &&
		timer >= BuyPhaseSeconds-buyPhaseResetTolerance:
		p.buy = true
	case timer > 0 && timer <= BuyPhaseSeconds && !signal.timerRed &&
		(p.haveTimer && timer > p.lastTimer && p.lastTimer <= buyPhaseResetTolerance ||
			signal.afterGap || signal.scoreChanged):
		p.buy = true
	}
	p.lastTimer = timer
	p.haveTimer = true
}

func timerWarningRed(frame image.Image, bounds image.Rectangle) bool {
	if frame == nil || bounds.Empty() {
		return false
	}
	red, total := 0, 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r16, g16, b16, _ := frame.At(x, y).RGBA()
			r, g, b := int(r16>>8), int(g16>>8), int(b16>>8)
			total++
			if r >= 120 && r-g >= 60 && r-b >= 60 {
				red++
			}
		}
	}
	return total > 0 && float64(red)/float64(total) >= timerRedWarningFraction
}

// current returns the phase the latest observation belongs to.
func (p *phaseTracker) current() bool { return p.buy }
