package vodanalyze

import (
	"image"
	"math"
)

type KillFeedObservation struct {
	TMs         int64   `json:"tMs"`
	KillerAgent string  `json:"killerAgent"`
	KillerRole  string  `json:"killerRole"`
	VictimAgent string  `json:"victimAgent"`
	VictimRole  string  `json:"victimRole"`
	Confidence  float64 `json:"confidence"`
}

const (
	killFeedRoleAttack  = "attack"
	killFeedRoleDefense = "defense"

	killFeedMaxRows    = 5
	killFeedRowTop     = 95.0
	killFeedRowStride  = 42.0
	killFeedRowHeight  = 36.0
	killFeedPatchSize  = 16
	killFeedMinBand    = 0.5
	killFeedMinNCC     = 0.25
	killFeedDebounceMs = int64(6000)
	killFeedBandGap    = 6.0

	killFeedVictimBandX0 = 1756.0
	killFeedVictimBandX1 = 1838.0
	killFeedVictimIconX0 = 1840.0
	killFeedVictimIconX1 = 1899.0
	killFeedKillerBandX0 = 1520.0
	killFeedKillerBandX1 = 1754.0
	killFeedKillerIconW  = 56.0
)

type killFeedKey struct {
	killerRole  string
	killerAgent string
	victimRole  string
	victimAgent string
}

type killFeedCollector struct {
	templates map[string][2][]float64
	attack    []string
	defense   []string
	seen      map[killFeedKey]int64
	out       []KillFeedObservation
}

func newKillFeedCollector(icons map[string]image.Image, atkAgents, defAgents []string) *killFeedCollector {
	c := &killFeedCollector{
		templates: make(map[string][2][]float64, len(icons)),
		attack:    append([]string(nil), atkAgents...),
		defense:   append([]string(nil), defAgents...),
		seen:      make(map[killFeedKey]int64),
	}
	for slug, icon := range icons {
		if icon == nil {
			continue
		}
		ib := icon.Bounds()
		if ib.Dx() < 2 || ib.Dy() < 2 {
			continue
		}
		normal := sampleGrayPatch(icon, ib.Min.X, ib.Min.Y, ib.Max.X, ib.Max.Y, killFeedPatchSize)
		c.templates[slug] = [2][]float64{normal, flipGrayPatch(normal, killFeedPatchSize)}
	}
	return c
}

func flipGrayPatch(patch []float64, size int) []float64 {
	out := make([]float64, len(patch))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			out[y*size+x] = patch[y*size+(size-1-x)]
		}
	}
	return out
}

func (c *killFeedCollector) AddFrame(tMs int64, img image.Image) {
	if c == nil || img == nil {
		return
	}
	b := img.Bounds()
	if b.Dx() < 640 || b.Dy() < 360 {
		return
	}
	sx := float64(b.Dx()) / 1920.0
	sy := float64(b.Dy()) / 1080.0
	px := func(v float64) int { return b.Min.X + int(math.Round(v*sx)) }
	py := func(v float64) int { return b.Min.Y + int(math.Round(v*sy)) }

	vbx0, vbx1 := px(killFeedVictimBandX0), px(killFeedVictimBandX1)
	vix0, vix1 := px(killFeedVictimIconX0), px(killFeedVictimIconX1)
	kbx0, kbx1 := px(killFeedKillerBandX0), px(killFeedKillerBandX1)
	iconW := int(math.Round(killFeedKillerIconW * sx))
	if iconW < 4 {
		iconW = 4
	}
	bandGap := int(math.Max(1, math.Round(killFeedBandGap*sy)))

	for row := 0; row < killFeedMaxRows; row++ {
		top := killFeedRowTop + float64(row)*killFeedRowStride
		y0, y1 := py(top), py(top+killFeedRowHeight)
		if y1 <= y0 || vbx1 <= vbx0 || vix1 <= vix0 || kbx1 <= kbx0 {
			continue
		}
		victimColor, ok := killFeedBandColor(img, vbx0, vbx1, y0, y1)
		if !ok {
			continue
		}
		killerColor, edge, ok := killFeedKillerBand(img, kbx0, kbx1, y0, y1, bandGap)
		if !ok || killerColor == victimColor {
			continue
		}
		kix0 := edge - iconW
		if kix0 < b.Min.X {
			continue
		}
		killerRole := killFeedRole(killerColor)
		victimRole := killFeedRole(victimColor)
		killerAgents := c.agentsFor(killerRole)
		victimAgents := c.agentsFor(victimRole)
		if len(killerAgents) == 0 || len(victimAgents) == 0 {
			continue
		}
		killerPatch := sampleGrayPatch(img, kix0, y0, edge, y1, killFeedPatchSize)
		victimPatch := sampleGrayPatch(img, vix0, y0, vix1, y1, killFeedPatchSize)
		killerAgent, killerScore, ok := c.matchIcon(killerPatch, killerAgents)
		if !ok {
			continue
		}
		victimAgent, victimScore, ok := c.matchIcon(victimPatch, victimAgents)
		if !ok {
			continue
		}
		key := killFeedKey{
			killerRole:  killerRole,
			killerAgent: killerAgent,
			victimRole:  victimRole,
			victimAgent: victimAgent,
		}
		if last, seen := c.seen[key]; seen && tMs-last <= killFeedDebounceMs {
			if tMs > last {
				c.seen[key] = tMs
			}
			continue
		}
		c.seen[key] = tMs
		c.out = append(c.out, KillFeedObservation{
			TMs:         tMs,
			KillerAgent: killerAgent,
			KillerRole:  killerRole,
			VictimAgent: victimAgent,
			VictimRole:  victimRole,
			Confidence:  math.Round(math.Min(killerScore, victimScore)*1e4) / 1e4,
		})
	}
}

func (c *killFeedCollector) Finalize() []KillFeedObservation {
	if c == nil || len(c.out) == 0 {
		return nil
	}
	out := make([]KillFeedObservation, len(c.out))
	copy(out, c.out)
	return out
}

func (c *killFeedCollector) agentsFor(role string) []string {
	if role == killFeedRoleAttack {
		return c.attack
	}
	return c.defense
}

func (c *killFeedCollector) matchIcon(patch []float64, agents []string) (string, float64, bool) {
	bestAgent := ""
	bestScore := -1.0
	for _, slug := range agents {
		tmpl, ok := c.templates[slug]
		if !ok {
			continue
		}
		score := patchNCC(patch, tmpl[0])
		if flipped := patchNCC(patch, tmpl[1]); flipped > score {
			score = flipped
		}
		if score > bestScore {
			bestScore = score
			bestAgent = slug
		}
	}
	if bestAgent == "" || bestScore < killFeedMinNCC {
		return "", 0, false
	}
	return bestAgent, bestScore, true
}

func killFeedRole(color hudBarColor) string {
	if color == hudBarRed {
		return killFeedRoleAttack
	}
	return killFeedRoleDefense
}

func killFeedBandColor(img image.Image, x0, x1, y0, y1 int) (hudBarColor, bool) {
	redPx, tealPx := 0, 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r16, g16, b16, _ := img.At(x, y).RGBA()
			r, g, b := int(r16>>8), int(g16>>8), int(b16>>8)
			switch {
			case hudRedPixel(r, g, b):
				redPx++
			case hudTealPixel(r, g, b):
				tealPx++
			}
		}
	}
	total := float64((x1 - x0) * (y1 - y0))
	if total <= 0 {
		return 0, false
	}
	redShare := float64(redPx) / total
	tealShare := float64(tealPx) / total
	switch {
	case redShare >= killFeedMinBand && redShare > tealShare:
		return hudBarRed, true
	case tealShare >= killFeedMinBand && tealShare > redShare:
		return hudBarTeal, true
	}
	return 0, false
}

func killFeedKillerBand(img image.Image, x0, x1, y0, y1, gapPixels int) (hudBarColor, int, bool) {
	color, ok := killFeedBandColor(img, x0, x1, y0, y1)
	if !ok {
		return 0, 0, false
	}
	if gapPixels < 1 {
		gapPixels = 1
	}
	rows := y1 - y0
	colored := func(x int) bool {
		hits := 0
		for y := y0; y < y1; y++ {
			r16, g16, b16, _ := img.At(x, y).RGBA()
			if hudColorMatch(color, int(r16>>8), int(g16>>8), int(b16>>8)) {
				hits++
			}
		}
		return hits*2 >= rows
	}
	edge := 0
	found := false
	gap := 0
	for x := x1 - 1; x >= x0; x-- {
		if colored(x) {
			edge = x
			found = true
			gap = 0
			continue
		}
		gap++
		if gap > gapPixels {
			break
		}
	}
	if !found {
		return 0, 0, false
	}
	return color, edge, true
}
