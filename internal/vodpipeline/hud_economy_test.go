package vodpipeline

import (
	"context"
	"image"
	"image/color"
	"strconv"
	"testing"

	"github.com/sitne/vlreplay/internal/hudocr"
)

type economyStubOCR struct {
	texts      map[color.RGBA]string
	armor      map[color.RGBA]bool
	money      map[color.RGBA]bool
	armorReads int
	moneyReads int
}

func newEconomyStubOCR() *economyStubOCR {
	return &economyStubOCR{
		texts: map[color.RGBA]string{},
		armor: map[color.RGBA]bool{},
		money: map[color.RGBA]bool{},
	}
}

func (s *economyStubOCR) Read(_ context.Context, roi image.Image) (hudocr.Raw, error) {
	c := color.RGBAModel.Convert(roi.At(0, 0)).(color.RGBA)
	if s.armor[c] {
		s.armorReads++
	}
	if s.money[c] {
		s.moneyReads++
	}
	return hudocr.Raw{Text: s.texts[c], Confidence: 0.99}, nil
}

func (s *economyStubOCR) add(text string, c color.RGBA) color.RGBA {
	s.texts[c] = text
	return c
}

func (s *economyStubOCR) addArmor(text string, c color.RGBA) color.RGBA {
	s.armor[c] = true
	return s.add(text, c)
}

func (s *economyStubOCR) addMoney(text string, c color.RGBA) color.RGBA {
	s.money[c] = true
	return s.add(text, c)
}

func fillHUDCell(frame *image.RGBA, rect hudocr.ROIRect, c color.RGBA) {
	b := rect.Bounds(frame.Bounds())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			frame.SetRGBA(x, y, c)
		}
	}
}

func TestHUDSamplerCardEconomyRoundStart(t *testing.T) {
	layout := hudocr.VCT2026()
	frame := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	ocr := newEconomyStubOCR()
	fillHUDCell(frame, layout.Timer, ocr.add("1:30", color.RGBA{R: 200, G: 1, A: 255}))
	fillHUDCell(frame, layout.LeftScore, ocr.add("3", color.RGBA{R: 201, G: 1, A: 255}))
	fillHUDCell(frame, layout.RightScore, ocr.add("0", color.RGBA{R: 202, G: 1, A: 255}))
	wantShield := [10]int{0, 25, 50, 0, 25, 50, 0, 25, 50, 0}
	fillSide := func(cards [5]hudocr.CardROIs, base int) {
		for i, card := range cards {
			slot := base + i
			armorColor := color.RGBA{R: uint8(100 + slot), G: 2, B: 3, A: 255}
			moneyColor := color.RGBA{R: uint8(50 + slot), G: 4, B: 5, A: 255}
			fillHUDCell(frame, card.Armor, ocr.addArmor(strconv.Itoa(wantShield[slot]), armorColor))
			fillHUDCell(frame, card.Money, ocr.addMoney("2500", moneyColor))
		}
	}
	fillSide(layout.LeftCards, 0)
	fillSide(layout.RightCards, 5)

	sampler := newHUDSampler(ocr, layout, 10, nil)
	sampler.sampleEconomy = true
	sampler.observe(context.Background(), 1000, frame)

	if len(sampler.economies) != 1 {
		t.Fatalf("economies = %d, want 1", len(sampler.economies))
	}
	sample := sampler.economies[0]
	if sample.tMs != 1000 {
		t.Fatalf("sample tMs = %d, want 1000", sample.tMs)
	}
	for slot, want := range wantShield {
		if sample.shield[slot] != want {
			t.Fatalf("slot %d shield = %d, want %d", slot, sample.shield[slot], want)
		}
		if sample.money[slot] != 2500 {
			t.Fatalf("slot %d money = %d, want 2500", slot, sample.money[slot])
		}
	}
	if sampler.lastEconMs != 1000 {
		t.Fatalf("lastEconMs = %d, want 1000", sampler.lastEconMs)
	}
	if sampler.failures != 0 {
		t.Fatalf("failures = %d, want 0", sampler.failures)
	}
	if ocr.armorReads != 10 || ocr.moneyReads != 10 {
		t.Fatalf("economy reads = (%d, %d), want (10, 10)", ocr.armorReads, ocr.moneyReads)
	}

	armorReads, moneyReads := ocr.armorReads, ocr.moneyReads
	sampler.observe(context.Background(), 10000, frame)
	if len(sampler.economies) != 1 {
		t.Fatalf("economies after 9s = %d, want 1", len(sampler.economies))
	}
	if ocr.armorReads != armorReads || ocr.moneyReads != moneyReads {
		t.Fatalf("economy re-read within 15s: armor %d->%d, money %d->%d",
			armorReads, ocr.armorReads, moneyReads, ocr.moneyReads)
	}
}

func TestHUDSamplerCardEconomyFailureIsNotCounted(t *testing.T) {
	layout := hudocr.VCT2026()
	frame := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	ocr := newEconomyStubOCR()
	fillHUDCell(frame, layout.Timer, ocr.add("1:30", color.RGBA{R: 200, G: 1, A: 255}))
	fillHUDCell(frame, layout.LeftScore, ocr.add("3", color.RGBA{R: 201, G: 1, A: 255}))
	fillHUDCell(frame, layout.RightScore, ocr.add("0", color.RGBA{R: 202, G: 1, A: 255}))
	for slot, card := range layout.LeftCards {
		fillHUDCell(frame, card.Armor, ocr.addArmor("unreadable", color.RGBA{R: uint8(100 + slot), G: 2, B: 3, A: 255}))
		fillHUDCell(frame, card.Money, ocr.addMoney("unreadable", color.RGBA{R: uint8(50 + slot), G: 4, B: 5, A: 255}))
	}
	for slot, card := range layout.RightCards {
		fillHUDCell(frame, card.Armor, ocr.addArmor("unreadable", color.RGBA{R: uint8(110 + slot), G: 2, B: 3, A: 255}))
		fillHUDCell(frame, card.Money, ocr.addMoney("unreadable", color.RGBA{R: uint8(60 + slot), G: 4, B: 5, A: 255}))
	}

	sampler := newHUDSampler(ocr, layout, 10, nil)
	sampler.sampleEconomy = true
	sampler.observe(context.Background(), 1000, frame)

	if len(sampler.economies) != 0 {
		t.Fatalf("economies = %d, want 0", len(sampler.economies))
	}
	if sampler.lastEconMs != neverSampledEconMs {
		t.Fatalf("lastEconMs = %d, want the never-sampled sentinel %d", sampler.lastEconMs, int64(neverSampledEconMs))
	}
	if sampler.failures != 0 {
		t.Fatalf("failures = %d, want 0", sampler.failures)
	}
	if len(sampler.warnings) != 0 {
		t.Fatalf("warnings = %v, want none", sampler.warnings)
	}
}
