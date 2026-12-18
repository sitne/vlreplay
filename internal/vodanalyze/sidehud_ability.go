package vodanalyze

import (
	"image"
	"math"
)

const (
	AbilitySlotC = 0
	AbilitySlotQ = 1
	AbilitySlotE = 2

	abilityCardCount          = 10
	abilitySlotCount          = 3
	abilityPipCount           = 3
	abilityDefaultConfirm     = 2
	abilityRoundResetMinCards = 3

	abilityRefWidth  = 1920.0
	abilityRefHeight = 1080.0
	abilityMinWidth  = 640
	abilityMinHeight = 360

	// Broadcast HUD card layout in 1920x1080 reference coordinates,
	// aligned with sidehud.go (HP bar x=74..324 / 1596..1846, ult y=596..642, stride 106).
	abilityRowY0       = 596.0
	abilityRowStride   = 106.0
	abilityLeftX0      = 80.0
	abilitySlotWidth   = 34.0
	abilitySlotGap     = 3.0
	abilityIconYOffset = 2.0
	abilityIconHeight  = 30.0
	abilityPipYOffset  = 34.0
	abilityPipHeight   = 10.0

	abilityDefaultBrightLuma      = 165.0
	abilityDefaultPipBrightRatio  = 0.25
	abilityDefaultPipMinMeanLuma  = 90.0
	abilityDefaultIconBrightRatio = 0.28
	abilityDefaultIconMinMeanLuma = 110.0
)

// SideHUDAbilityFrame holds non-OCR sampled basic ability (C/Q/E) charge counts
// across all 10 broadcast Side-HUD player cards for a single video frame.
// Charges is -1 when a slot is unobserved.
type SideHUDAbilityFrame struct {
	TMs      int64       `json:"tMs"`
	Visible  bool        `json:"visible"`
	Charges  [10][3]int  `json:"charges"`
	Observed [10][3]bool `json:"observed"`
}

// AbilityChargeDrop represents a debounced decrease in an ability slot's charge count.
type AbilityChargeDrop struct {
	TMs         int64   `json:"tMs"`
	Card        int     `json:"card"`        // 0..9
	AbilitySlot int     `json:"abilitySlot"` // 0=C, 1=Q, 2=E
	PrevCharges int     `json:"prevCharges"`
	NewCharges  int     `json:"newCharges"`
	Confidence  float64 `json:"confidence"`
}

// SideHUDAbilityDetector samples basic ability (C/Q/E) charge pips and icon
// brightness from broadcast Side-HUD player cards using luminance and
// bright-pixel ratios (no OCR).
type SideHUDAbilityDetector struct {
	BrightLumaThreshold      float64
	PipBrightRatioThreshold  float64
	PipMinMeanLuma           float64
	IconBrightRatioThreshold float64
	IconMinMeanLuma          float64
}

// NewSideHUDAbilityDetector returns a SideHUDAbilityDetector initialized with
// default luminance and bright-pixel ratio thresholds.
func NewSideHUDAbilityDetector() *SideHUDAbilityDetector {
	return &SideHUDAbilityDetector{
		BrightLumaThreshold:      abilityDefaultBrightLuma,
		PipBrightRatioThreshold:  abilityDefaultPipBrightRatio,
		PipMinMeanLuma:           abilityDefaultPipMinMeanLuma,
		IconBrightRatioThreshold: abilityDefaultIconBrightRatio,
		IconMinMeanLuma:          abilityDefaultIconMinMeanLuma,
	}
}

func (d *SideHUDAbilityDetector) thresholds() (brightLuma, pipRatio, pipMean, iconRatio, iconMean float64) {
	brightLuma = abilityDefaultBrightLuma
	pipRatio = abilityDefaultPipBrightRatio
	pipMean = abilityDefaultPipMinMeanLuma
	iconRatio = abilityDefaultIconBrightRatio
	iconMean = abilityDefaultIconMinMeanLuma
	if d == nil {
		return
	}
	if d.BrightLumaThreshold > 0 {
		brightLuma = d.BrightLumaThreshold
	}
	if d.PipBrightRatioThreshold > 0 {
		pipRatio = d.PipBrightRatioThreshold
	}
	if d.PipMinMeanLuma > 0 {
		pipMean = d.PipMinMeanLuma
	}
	if d.IconBrightRatioThreshold > 0 {
		iconRatio = d.IconBrightRatioThreshold
	}
	if d.IconMinMeanLuma > 0 {
		iconMean = d.IconMinMeanLuma
	}
	return
}

func newUnobservedAbilityFrame(tMs int64) SideHUDAbilityFrame {
	out := SideHUDAbilityFrame{TMs: tMs}
	for card := 0; card < abilityCardCount; card++ {
		for slot := 0; slot < abilitySlotCount; slot++ {
			out.Charges[card][slot] = -1
		}
	}
	return out
}

// AbilitySlotROIs returns the scaled icon and pip-strip rectangles for a given
// broadcast player card (0..9) and basic ability slot (0=C, 1=Q, 2=E).
func AbilitySlotROIs(bounds image.Rectangle, card, slot int) (iconRect, pipRect image.Rectangle) {
	if card < 0 || card >= abilityCardCount || slot < 0 || slot >= abilitySlotCount {
		return image.Rectangle{}, image.Rectangle{}
	}
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return image.Rectangle{}, image.Rectangle{}
	}
	sx := float64(w) / abilityRefWidth
	sy := float64(h) / abilityRefHeight

	row := card % 5
	rowY := abilityRowY0 + float64(row)*abilityRowStride

	lx0 := abilityLeftX0 + float64(slot)*(abilitySlotWidth+abilitySlotGap)
	lx1 := lx0 + abilitySlotWidth

	x0f, x1f := lx0, lx1
	if card >= 5 {
		x0f = abilityRefWidth - lx1
		x1f = abilityRefWidth - lx0
	}

	x0 := bounds.Min.X + int(math.Round(x0f*sx))
	x1 := bounds.Min.X + int(math.Round(x1f*sx))
	iconY0 := bounds.Min.Y + int(math.Round((rowY+abilityIconYOffset)*sy))
	iconY1 := bounds.Min.Y + int(math.Round((rowY+abilityIconYOffset+abilityIconHeight)*sy))
	pipY0 := bounds.Min.Y + int(math.Round((rowY+abilityPipYOffset)*sy))
	pipY1 := bounds.Min.Y + int(math.Round((rowY+abilityPipYOffset+abilityPipHeight)*sy))

	return image.Rect(x0, iconY0, x1, iconY1), image.Rect(x0, pipY0, x1, pipY1)
}

// SampleFrame inspects the 10 broadcast player cards and estimates remaining
// C/Q/E ability charges via pip-strip and icon luminance/bright-pixel ratios.
// Dead players (hp[card] <= 0) and invisible HUD frames are ignored.
func (d *SideHUDAbilityDetector) SampleFrame(tMs int64, frame image.Image, hudVisible bool, hp [10]int) SideHUDAbilityFrame {
	out := newUnobservedAbilityFrame(tMs)
	if frame == nil || !hudVisible {
		return out
	}
	b := frame.Bounds()
	if b.Dx() < abilityMinWidth || b.Dy() < abilityMinHeight {
		return out
	}

	out.Visible = true
	sx := float64(b.Dx()) / abilityRefWidth
	iconStep := int(math.Max(1, math.Round(2*sx)))
	brightLuma, pipRatioThresh, pipMeanThresh, iconRatioThresh, iconMeanThresh := d.thresholds()

	for card := 0; card < abilityCardCount; card++ {
		if hp[card] <= 0 {
			continue
		}
		for slot := 0; slot < abilitySlotCount; slot++ {
			iconRect, pipRect := AbilitySlotROIs(b, card, slot)
			iconRect = iconRect.Intersect(b)
			pipRect = pipRect.Intersect(b)
			if iconRect.Empty() || pipRect.Empty() {
				continue
			}

			litPips := 0
			pipWidth := pipRect.Dx()
			for p := 0; p < abilityPipCount; p++ {
				px0 := pipRect.Min.X + (p*pipWidth)/abilityPipCount
				px1 := pipRect.Min.X + ((p+1)*pipWidth)/abilityPipCount
				sub := image.Rect(px0, pipRect.Min.Y, px1, pipRect.Max.Y)
				if sub.Empty() {
					continue
				}
				ratio, mean := sampleROILuma(frame, sub, 1, brightLuma)
				if ratio >= pipRatioThresh && mean >= pipMeanThresh {
					litPips++
				}
			}

			charges := litPips
			if charges == 0 {
				iconRatio, iconMean := sampleROILuma(frame, iconRect, iconStep, brightLuma)
				if iconRatio >= iconRatioThresh && iconMean >= iconMeanThresh {
					charges = 1
				}
			}

			out.Observed[card][slot] = true
			out.Charges[card][slot] = charges
		}
	}

	return out
}

func sampleROILuma(img image.Image, rect image.Rectangle, step int, brightLuma float64) (brightRatio, meanLuma float64) {
	if step < 1 {
		step = 1
	}
	var sumLuma float64
	var bright, total int
	for y := rect.Min.Y; y < rect.Max.Y; y += step {
		for x := rect.Min.X; x < rect.Max.X; x += step {
			r16, g16, b16, _ := img.At(x, y).RGBA()
			luma := 0.299*float64(r16>>8) + 0.587*float64(g16>>8) + 0.114*float64(b16>>8)
			sumLuma += luma
			if luma >= brightLuma {
				bright++
			}
			total++
		}
	}
	if total == 0 {
		return 0, 0
	}
	return float64(bright) / float64(total), sumLuma / float64(total)
}

type abilitySlotTrack struct {
	hasBaseline   bool
	baseline      int
	stableFrames  int
	pendingActive bool
	pendingTMs    int64
	pendingPrev   int
	pendingTarget int
	pendingCount  int
}

// DetectAbilityChargeDrops detects debounced ability charge consumptions across
// a sequence of sampled Side-HUD frames. A drop is emitted only when a slot's
// charge count decreases and remains at or below the lower value for at least
// minConfirmFrames (default 2) consecutive visible frames. Simultaneous multi-card
// jumps (round resets) and dead/unobserved slots are suppressed.
func DetectAbilityChargeDrops(frames []SideHUDAbilityFrame, minConfirmFrames int) []AbilityChargeDrop {
	if minConfirmFrames <= 0 {
		minConfirmFrames = abilityDefaultConfirm
	}
	out := []AbilityChargeDrop{}

	var state [abilityCardCount][abilitySlotCount]abilitySlotTrack
	var cardWasEverSeen [abilityCardCount]bool
	var cardWasDead [abilityCardCount]bool

	for _, frame := range frames {
		if !frame.Visible {
			continue
		}

		// Detect round-reset frames where multiple cards simultaneously jump
		// charge counts or revive from dead/unobserved state.
		resetCards := 0
		for card := 0; card < abilityCardCount; card++ {
			cardObservedNow := false
			cardChanged := false
			for slot := 0; slot < abilitySlotCount; slot++ {
				obs := frame.Observed[card][slot] && frame.Charges[card][slot] >= 0
				if !obs {
					continue
				}
				cardObservedNow = true
				st := state[card][slot]
				if st.hasBaseline && frame.Charges[card][slot] != st.baseline {
					cardChanged = true
				}
			}
			if cardObservedNow && cardWasDead[card] {
				cardChanged = true
			}
			if cardChanged {
				resetCards++
			}
		}

		if resetCards >= abilityRoundResetMinCards {
			for card := 0; card < abilityCardCount; card++ {
				cardObservedNow := false
				for slot := 0; slot < abilitySlotCount; slot++ {
					obs := frame.Observed[card][slot] && frame.Charges[card][slot] >= 0
					if obs {
						cardObservedNow = true
						state[card][slot] = abilitySlotTrack{
							hasBaseline:  true,
							baseline:     frame.Charges[card][slot],
							stableFrames: 1,
						}
					} else {
						state[card][slot] = abilitySlotTrack{}
					}
				}
				if cardObservedNow {
					cardWasEverSeen[card] = true
					cardWasDead[card] = false
				} else if cardWasEverSeen[card] {
					cardWasDead[card] = true
				}
			}
			continue
		}

		for card := 0; card < abilityCardCount; card++ {
			cardObservedNow := false
			for slot := 0; slot < abilitySlotCount; slot++ {
				obs := frame.Observed[card][slot] && frame.Charges[card][slot] >= 0
				st := &state[card][slot]
				if !obs {
					// Player dead or slot unobserved: suppress any pending drop and reset baseline.
					*st = abilitySlotTrack{}
					continue
				}
				cardObservedNow = true
				cur := frame.Charges[card][slot]

				if !st.hasBaseline {
					st.hasBaseline = true
					st.baseline = cur
					st.stableFrames = 1
					continue
				}

				if cur < st.baseline {
					if !st.pendingActive {
						st.pendingActive = true
						st.pendingTMs = frame.TMs
						st.pendingPrev = st.baseline
						st.pendingTarget = cur
						st.pendingCount = 1
					} else {
						if cur < st.pendingTarget {
							st.pendingTarget = cur
						}
						st.pendingCount++
					}

					if st.pendingCount >= minConfirmFrames {
						out = append(out, AbilityChargeDrop{
							TMs:         st.pendingTMs,
							Card:        card,
							AbilitySlot: slot,
							PrevCharges: st.pendingPrev,
							NewCharges:  st.pendingTarget,
							Confidence:  abilityDropConfidence(st.stableFrames, st.pendingCount, st.pendingPrev-st.pendingTarget),
						})
						st.baseline = st.pendingTarget
						st.stableFrames = st.pendingCount
						st.pendingActive = false
						st.pendingCount = 0
					}
					continue
				}

				// Charge returned to baseline or increased (flicker recovery or recharge).
				if st.pendingActive {
					st.pendingActive = false
					st.pendingCount = 0
				}
				if cur > st.baseline {
					st.baseline = cur
					st.stableFrames = 1
				} else {
					st.stableFrames++
				}
			}
			if cardObservedNow {
				cardWasEverSeen[card] = true
				cardWasDead[card] = false
			} else if cardWasEverSeen[card] {
				cardWasDead[card] = true
			}
		}
	}

	return out
}

func abilityDropConfidence(stableFrames, confirmFrames, delta int) float64 {
	conf := 0.70
	if stableFrames >= 3 {
		conf += 0.15
	} else if stableFrames == 2 {
		conf += 0.10
	} else if stableFrames == 1 {
		conf += 0.05
	}
	if confirmFrames >= 2 {
		conf += 0.10
	}
	if delta == 1 {
		conf += 0.05
	}
	if conf > 0.99 {
		conf = 0.99
	}
	if conf < 0.50 {
		conf = 0.50
	}
	return conf
}
