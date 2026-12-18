package vodanalyze

import (
	"image"
	"image/color"
	"testing"
)

var (
	abilityTestBright = color.RGBA{R: 235, G: 240, B: 245, A: 255}
	abilityTestDim    = color.RGBA{R: 35, G: 38, B: 44, A: 255}
)

func abilityTestAllAliveHP() [10]int {
	var hp [10]int
	for i := range hp {
		hp[i] = 100
	}
	return hp
}

func abilityTestDrawSlotPips(img *image.RGBA, card, slot, litPips int, litIcon bool) {
	b := img.Bounds()
	iconRect, pipRect := AbilitySlotROIs(b, card, slot)
	iconCol := abilityTestDim
	if litIcon {
		iconCol = abilityTestBright
	}
	hudTestFill(img, iconRect.Min.X, iconRect.Min.Y, iconRect.Max.X, iconRect.Max.Y, iconCol)

	pipW := pipRect.Dx()
	for p := 0; p < abilityPipCount; p++ {
		px0 := pipRect.Min.X + (p*pipW)/abilityPipCount
		px1 := pipRect.Min.X + ((p+1)*pipW)/abilityPipCount
		col := abilityTestDim
		if p < litPips {
			col = abilityTestBright
		}
		hudTestFill(img, px0, pipRect.Min.Y, px1, pipRect.Max.Y, col)
	}
}

func abilityTestMakeFrame(tMs int64, charges [10][3]int, visible bool) SideHUDAbilityFrame {
	f := SideHUDAbilityFrame{
		TMs:     tMs,
		Visible: visible,
		Charges: charges,
	}
	for card := 0; card < 10; card++ {
		for slot := 0; slot < 3; slot++ {
			if visible && charges[card][slot] >= 0 {
				f.Observed[card][slot] = true
			}
		}
	}
	return f
}

func TestSideHUDAbilityDetector_SyntheticCardStrips(t *testing.T) {
	img := hudTestFrame()
	// Card 0 (left): C=0, Q=2, E=3
	abilityTestDrawSlotPips(img, 0, AbilitySlotC, 0, false)
	abilityTestDrawSlotPips(img, 0, AbilitySlotQ, 2, true)
	abilityTestDrawSlotPips(img, 0, AbilitySlotE, 3, true)
	// Card 4 (bottom left): C=1 (icon-only, no pips), Q=1 (pip), E=0
	abilityTestDrawSlotPips(img, 4, AbilitySlotC, 0, true)
	abilityTestDrawSlotPips(img, 4, AbilitySlotQ, 1, false)
	abilityTestDrawSlotPips(img, 4, AbilitySlotE, 0, false)
	// Card 5 (top right, mirrored): C=3, Q=1, E=2
	abilityTestDrawSlotPips(img, 5, AbilitySlotC, 3, true)
	abilityTestDrawSlotPips(img, 5, AbilitySlotQ, 1, true)
	abilityTestDrawSlotPips(img, 5, AbilitySlotE, 2, true)
	// Card 9 (bottom right, mirrored): C=2, Q=0, E=1
	abilityTestDrawSlotPips(img, 9, AbilitySlotC, 2, true)
	abilityTestDrawSlotPips(img, 9, AbilitySlotQ, 0, false)
	abilityTestDrawSlotPips(img, 9, AbilitySlotE, 1, true)

	det := NewSideHUDAbilityDetector()
	got := det.SampleFrame(1500, img, true, abilityTestAllAliveHP())

	if !got.Visible || got.TMs != 1500 {
		t.Fatalf("unexpected frame header: visible=%v tMs=%d", got.Visible, got.TMs)
	}

	checks := []struct {
		card, slot, want int
	}{
		{0, AbilitySlotC, 0},
		{0, AbilitySlotQ, 2},
		{0, AbilitySlotE, 3},
		{4, AbilitySlotC, 1},
		{4, AbilitySlotQ, 1},
		{4, AbilitySlotE, 0},
		{5, AbilitySlotC, 3},
		{5, AbilitySlotQ, 1},
		{5, AbilitySlotE, 2},
		{9, AbilitySlotC, 2},
		{9, AbilitySlotQ, 0},
		{9, AbilitySlotE, 1},
	}
	for _, tc := range checks {
		if !got.Observed[tc.card][tc.slot] {
			t.Errorf("card %d slot %d: expected Observed=true", tc.card, tc.slot)
		}
		if got.Charges[tc.card][tc.slot] != tc.want {
			t.Errorf("card %d slot %d: got %d charges, want %d", tc.card, tc.slot, got.Charges[tc.card][tc.slot], tc.want)
		}
	}
}

func TestSideHUDAbilityDetector_ScaledResolution(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	hudTestFill(img, 0, 0, 1280, 720, hudTestDark)
	abilityTestDrawSlotPips(img, 2, AbilitySlotQ, 2, true)
	abilityTestDrawSlotPips(img, 7, AbilitySlotE, 3, true)

	// Zero-value detector should fall back to defaults.
	var det SideHUDAbilityDetector
	got := det.SampleFrame(2000, img, true, abilityTestAllAliveHP())
	if !got.Visible {
		t.Fatalf("expected Visible=true on 1280x720 frame")
	}
	if got.Charges[2][AbilitySlotQ] != 2 {
		t.Errorf("card 2 Q: got %d, want 2", got.Charges[2][AbilitySlotQ])
	}
	if got.Charges[7][AbilitySlotE] != 3 {
		t.Errorf("card 7 E: got %d, want 3", got.Charges[7][AbilitySlotE])
	}
}

func TestSideHUDAbilityDetector_DeadAndInvisibleSuppression(t *testing.T) {
	img := hudTestFrame()
	abilityTestDrawSlotPips(img, 0, AbilitySlotC, 2, true)
	abilityTestDrawSlotPips(img, 1, AbilitySlotQ, 3, true)

	det := NewSideHUDAbilityDetector()

	// Invisible HUD: everything unobserved and -1.
	inv := det.SampleFrame(500, img, false, abilityTestAllAliveHP())
	if inv.Visible {
		t.Fatalf("expected Visible=false when hudVisible=false")
	}
	if inv.Observed[0][AbilitySlotC] || inv.Charges[0][AbilitySlotC] != -1 {
		t.Fatalf("expected unobserved/-1 when HUD invisible, got obs=%v ch=%d", inv.Observed[0][AbilitySlotC], inv.Charges[0][AbilitySlotC])
	}

	// Dead player (card 1 has hp=0) should be skipped while card 0 is observed.
	hp := abilityTestAllAliveHP()
	hp[1] = 0
	got := det.SampleFrame(1000, img, true, hp)
	if !got.Observed[0][AbilitySlotC] || got.Charges[0][AbilitySlotC] != 2 {
		t.Fatalf("alive card 0 expected obs=true ch=2, got obs=%v ch=%d", got.Observed[0][AbilitySlotC], got.Charges[0][AbilitySlotC])
	}
	for slot := 0; slot < 3; slot++ {
		if got.Observed[1][slot] || got.Charges[1][slot] != -1 {
			t.Errorf("dead card 1 slot %d expected obs=false ch=-1, got obs=%v ch=%d", slot, got.Observed[1][slot], got.Charges[1][slot])
		}
	}
}

func TestDetectAbilityChargeDrops_NormalDrop(t *testing.T) {
	base := [10][3]int{}
	for c := 0; c < 10; c++ {
		base[c] = [3]int{2, 2, 1}
	}
	afterDrop := base
	afterDrop[3][AbilitySlotQ] = 1

	frames := []SideHUDAbilityFrame{
		abilityTestMakeFrame(1000, base, true),
		abilityTestMakeFrame(2000, base, true),
		abilityTestMakeFrame(3000, afterDrop, true),
		abilityTestMakeFrame(4000, afterDrop, true),
	}

	drops := DetectAbilityChargeDrops(frames, 2)
	if len(drops) != 1 {
		t.Fatalf("got %d drops, want 1: %+v", len(drops), drops)
	}
	d := drops[0]
	if d.TMs != 3000 || d.Card != 3 || d.AbilitySlot != AbilitySlotQ || d.PrevCharges != 2 || d.NewCharges != 1 {
		t.Fatalf("unexpected drop: %+v", d)
	}
	if d.Confidence <= 0 || d.Confidence > 1 {
		t.Fatalf("unexpected confidence: %v", d.Confidence)
	}
}

func TestDetectAbilityChargeDrops_SingleFrameFlickerRejected(t *testing.T) {
	base := [10][3]int{}
	for c := 0; c < 10; c++ {
		base[c] = [3]int{2, 1, 1}
	}
	flicker := base
	flicker[0][AbilitySlotC] = 1

	frames := []SideHUDAbilityFrame{
		abilityTestMakeFrame(1000, base, true),
		abilityTestMakeFrame(2000, flicker, true), // single-frame drop
		abilityTestMakeFrame(3000, base, true),    // recovered
		abilityTestMakeFrame(4000, base, true),
	}

	drops := DetectAbilityChargeDrops(frames, 2)
	if len(drops) != 0 {
		t.Fatalf("expected flicker to be rejected, got %+v", drops)
	}
}

func TestDetectAbilityChargeDrops_DeadPlayerSuppression(t *testing.T) {
	base := [10][3]int{}
	for c := 0; c < 10; c++ {
		base[c] = [3]int{2, 2, 1}
	}
	card2Dead := base
	card2Dead[2] = [3]int{-1, -1, -1}

	frames := []SideHUDAbilityFrame{
		abilityTestMakeFrame(1000, base, true),
		abilityTestMakeFrame(2000, base, true),
		abilityTestMakeFrame(3000, card2Dead, true),
		abilityTestMakeFrame(4000, card2Dead, true),
	}

	drops := DetectAbilityChargeDrops(frames, 2)
	if len(drops) != 0 {
		t.Fatalf("expected dead-player suppression, got %+v", drops)
	}
}

func TestDetectAbilityChargeDrops_RoundResetSuppression(t *testing.T) {
	round1 := [10][3]int{}
	round2 := [10][3]int{}
	for c := 0; c < 10; c++ {
		round1[c] = [3]int{2, 2, 2}
		round2[c] = [3]int{2, 2, 2}
	}
	// Simultaneous reset on 4 cards at round transition (some drop, some change).
	round2[0][AbilitySlotC] = 1
	round2[1][AbilitySlotQ] = 0
	round2[5][AbilitySlotE] = 1
	round2[6][AbilitySlotC] = 0

	// Later in round 2, card 5 legitimately consumes Q (2 -> 1).
	round2Use := round2
	round2Use[5][AbilitySlotQ] = 1

	frames := []SideHUDAbilityFrame{
		abilityTestMakeFrame(1000, round1, true),
		abilityTestMakeFrame(2000, round1, true),
		abilityTestMakeFrame(3000, round2, true),
		abilityTestMakeFrame(4000, round2, true),
		abilityTestMakeFrame(5000, round2Use, true),
		abilityTestMakeFrame(6000, round2Use, true),
	}

	drops := DetectAbilityChargeDrops(frames, 2)
	if len(drops) != 1 {
		t.Fatalf("expected only post-reset drop (1), got %d: %+v", len(drops), drops)
	}
	if drops[0].Card != 5 || drops[0].AbilitySlot != AbilitySlotQ || drops[0].TMs != 5000 {
		t.Fatalf("unexpected drop after round reset: %+v", drops[0])
	}
}
