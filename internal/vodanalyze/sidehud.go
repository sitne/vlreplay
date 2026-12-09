package vodanalyze

import (
	"image"
	"math"
)

type SideHUDFrame struct {
	TMs            int64    `json:"tMs"`
	Visible        bool     `json:"visible"`
	HP             [10]int  `json:"hp"`
	SpikePlanted   bool     `json:"spikePlanted,omitempty"`
	LeftIsAttacker bool     `json:"leftIsAttacker,omitempty"`
	UltReady       [10]bool `json:"ultReady,omitempty"`
	UltObserved    [10]bool `json:"ultObserved,omitempty"`
}

type UltConsumption struct {
	Card int
	TMs  int64
}

type hudBarColor int

const (
	hudBarTeal hudBarColor = iota
	hudBarRed
)

const (
	hudBarGapBasePixels   = 3.0
	hudBarColumnCoverage  = 0.4
	hudLeftBarX0          = 74.0
	hudLeftBarX1          = 324.0
	hudRightBarX0         = 1596.0
	hudRightBarX1         = 1846.0
	sideHUDStableFrameCap = 15
	sideHUDPatchSize      = 16
	hudUltLeftX0          = 21.0
	hudUltLeftX1          = 67.0
	hudUltRightX0         = 1853.0
	hudUltRightX1         = 1899.0
	hudUltY0              = 596.0
	hudUltHeight          = 46.0
	hudUltReadyShare      = 0.20
	hudUltReadyStreak     = 2
)

func hudTealPixel(r, g, b int) bool {
	return g > 125 && b > 95 && g-r > 45
}

func hudRedPixel(r, g, b int) bool {
	return r > 155 && r-g > 45 && r-b > 35
}

func hudColorMatch(color hudBarColor, r, g, b int) bool {
	if color == hudBarTeal {
		return hudTealPixel(r, g, b)
	}
	return hudRedPixel(r, g, b)
}

func sampleBroadcastHUD(img image.Image, tMs int64) SideHUDFrame {
	out := SideHUDFrame{TMs: tMs}
	if img == nil {
		return out
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 640 || h < 360 {
		return out
	}
	sx := float64(w) / 1920.0
	sy := float64(h) / 1080.0
	gapPixels := int(math.Max(1, math.Round(hudBarGapBasePixels*sy)))

	var leftTeal, leftRed, rightTeal, rightRed [5]int
	for i := 0; i < 5; i++ {
		y0 := b.Min.Y + int(math.Round(float64(588+i*106)*sy))
		y1 := b.Min.Y + int(math.Round(float64(594+i*106)*sy))
		lx0 := b.Min.X + int(math.Round(hudLeftBarX0*sx))
		lx1 := b.Min.X + int(math.Round(hudLeftBarX1*sx))
		rx0 := b.Min.X + int(math.Round(hudRightBarX0*sx))
		rx1 := b.Min.X + int(math.Round(hudRightBarX1*sx))
		leftTeal[i] = measureHPBar(img, lx0, lx1, y0, y1, true, hudBarTeal, gapPixels)
		leftRed[i] = measureHPBar(img, lx0, lx1, y0, y1, true, hudBarRed, gapPixels)
		rightTeal[i] = measureHPBar(img, rx0, rx1, y0, y1, false, hudBarTeal, gapPixels)
		rightRed[i] = measureHPBar(img, rx0, rx1, y0, y1, false, hudBarRed, gapPixels)
	}

	normalScore := 0
	swappedScore := 0
	for i := 0; i < 5; i++ {
		normalScore += leftTeal[i] + rightRed[i]
		swappedScore += leftRed[i] + rightTeal[i]
	}
	out.LeftIsAttacker = swappedScore > normalScore

	visible := 0
	for i := 0; i < 5; i++ {
		if out.LeftIsAttacker {
			out.HP[i] = leftRed[i]
			out.HP[5+i] = rightTeal[i]
		} else {
			out.HP[i] = leftTeal[i]
			out.HP[5+i] = rightRed[i]
		}
	}
	for _, hp := range out.HP {
		if hp > 0 {
			visible++
		}
	}
	out.Visible = visible >= 1
	if out.Visible {
		sampleSideHDUlt(img, b, sx, sy, &out)
	}

	tx0 := b.Min.X + int(math.Round(925.0*sx))
	tx1 := b.Min.X + int(math.Round(995.0*sx))
	ty0 := b.Min.Y + int(math.Round(15.0*sy))
	ty1 := b.Min.Y + int(math.Round(68.0*sy))
	redPx := 0
	for y := ty0; y < ty1; y++ {
		for x := tx0; x < tx1; x++ {
			r16, g16, b16, _ := img.At(x, y).RGBA()
			r, g, bl := int(r16>>8), int(g16>>8), int(b16>>8)
			if r > 180 && r-g > 80 && r-bl > 80 {
				redPx++
			}
		}
	}
	out.SpikePlanted = redPx > int(math.Round(80.0*sx*sy))
	return out
}

func sampleSideHDUlt(img image.Image, b image.Rectangle, sx, sy float64, out *SideHUDFrame) {
	step := int(math.Max(1, math.Round(2*sx)))
	for card := 0; card < 10; card++ {
		if out.HP[card] <= 0 {
			continue
		}
		x0f, x1f := hudUltLeftX0, hudUltLeftX1
		if card >= 5 {
			x0f, x1f = hudUltRightX0, hudUltRightX1
		}
		y0f := hudUltY0 + float64((card%5)*106)
		x0 := b.Min.X + int(math.Round(x0f*sx))
		x1 := b.Min.X + int(math.Round(x1f*sx))
		y0 := b.Min.Y + int(math.Round(y0f*sy))
		y1 := b.Min.Y + int(math.Round((y0f+hudUltHeight)*sy))
		if x0 < b.Min.X || y0 < b.Min.Y || x1 > b.Max.X || y1 > b.Max.Y || x1 <= x0 || y1 <= y0 {
			continue
		}
		lit, total := 0, 0
		for y := y0; y < y1; y += step {
			for x := x0; x < x1; x += step {
				r16, g16, b16, _ := img.At(x, y).RGBA()
				total++
				if hudUltLitPixel(int(r16>>8), int(g16>>8), int(b16>>8)) {
					lit++
				}
			}
		}
		if total == 0 {
			continue
		}
		out.UltObserved[card] = true
		out.UltReady[card] = float64(lit) >= float64(total)*hudUltReadyShare
	}
}

func hudUltLitPixel(r, g, b int) bool {
	max, min := r, r
	if g > max {
		max = g
	}
	if b > max {
		max = b
	}
	if g < min {
		min = g
	}
	if b < min {
		min = b
	}
	return max >= 150 && max-min >= 30
}

func UltConsumptions(frames []SideHUDFrame) []UltConsumption {
	out := []UltConsumption{}
	var seen, ready [10]bool
	var streak [10]int
	for _, frame := range frames {
		for card := 0; card < 10; card++ {
			if !frame.UltObserved[card] {
				continue
			}
			if !seen[card] {
				seen[card] = true
				ready[card] = frame.UltReady[card]
				if ready[card] {
					streak[card] = 1
				}
				continue
			}
			if ready[card] && !frame.UltReady[card] && streak[card] >= hudUltReadyStreak {
				out = append(out, UltConsumption{Card: card, TMs: frame.TMs})
			}
			ready[card] = frame.UltReady[card]
			if ready[card] {
				streak[card]++
			} else {
				streak[card] = 0
			}
		}
	}
	return out
}

func measureHPBar(img image.Image, x0, x1, y0, y1 int, fromLeft bool, color hudBarColor, gapPixels int) int {
	if img == nil {
		return 0
	}
	if gapPixels < 1 {
		gapPixels = 1
	}
	b := img.Bounds()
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
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	cols := x1 - x0
	rows := y1 - y0
	colored := func(x int) bool {
		hits := 0
		for y := y0; y < y1; y++ {
			r16, g16, b16, _ := img.At(x, y).RGBA()
			if hudColorMatch(color, int(r16>>8), int(g16>>8), int(b16>>8)) {
				hits++
			}
		}
		return float64(hits) > float64(rows)*hudBarColumnCoverage
	}

	last := -1
	gap := 0
	for step := 0; step < cols; step++ {
		x := x0 + step
		if !fromLeft {
			x = x1 - 1 - step
		}
		if colored(x) {
			last = step
			gap = 0
			continue
		}
		gap++
		if gap >= gapPixels {
			break
		}
	}
	if last < 0 {
		return 0
	}
	hp := int(math.Round(100.0 * float64(last+1) / float64(cols)))
	if hp < 1 {
		return 1
	}
	if hp > 100 {
		return 100
	}
	return hp
}

type sideHUDPortraitMatcher struct {
	templates map[string][]float64
	sums      [10]map[string]float64
	frames    int
}

func newSideHUDPortraitMatcher(icons map[string]image.Image) *sideHUDPortraitMatcher {
	m := &sideHUDPortraitMatcher{templates: make(map[string][]float64, len(icons))}
	for slug, icon := range icons {
		if icon == nil {
			continue
		}
		ib := icon.Bounds()
		if ib.Dx() < 2 || ib.Dy() < 2 {
			continue
		}
		m.templates[slug] = sampleGrayPatch(icon, ib.Min.X, ib.Min.Y, ib.Max.X, ib.Max.Y, sideHUDPatchSize)
	}
	for i := range m.sums {
		m.sums[i] = make(map[string]float64, len(m.templates))
	}
	return m
}

func (m *sideHUDPortraitMatcher) observe(img image.Image, sh SideHUDFrame) bool {
	if m == nil || img == nil || !sh.Visible || len(m.templates) == 0 || m.frames >= sideHUDStableFrameCap {
		return false
	}
	b := img.Bounds()
	if b.Dx() < 640 || b.Dy() < 360 {
		return false
	}
	sx := float64(b.Dx()) / 1920.0
	sy := float64(b.Dy()) / 1080.0
	for side := 0; side < 2; side++ {
		x0f, x1f := 18.0, 74.0
		if side == 1 {
			x0f, x1f = 1846.0, 1902.0
		}
		x0 := b.Min.X + int(math.Round(x0f*sx))
		x1 := b.Min.X + int(math.Round(x1f*sx))
		for i := 0; i < 5; i++ {
			y0 := b.Min.Y + int(math.Round(float64(554+i*106)*sy))
			y1 := b.Min.Y + int(math.Round(float64(586+i*106)*sy))
			patch := sampleGrayPatch(img, x0, y0, x1, y1, sideHUDPatchSize)
			slot := side*5 + i
			for slug, tmpl := range m.templates {
				score := patchNCC(patch, tmpl)
				if score > 0 {
					m.sums[slot][slug] += score
				}
			}
		}
	}
	m.frames++
	return true
}

func (m *sideHUDPortraitMatcher) Observe(img image.Image) bool {
	if m == nil {
		return false
	}
	return m.observe(img, sampleBroadcastHUD(img, 0))
}

func (m *sideHUDPortraitMatcher) Resolve(leftAgents, rightAgents []string) [10]string {
	var out [10]string
	if m == nil || m.frames == 0 {
		return out
	}
	left := assignSideHUDPortraits(m.sums[0:5], leftAgents)
	right := assignSideHUDPortraits(m.sums[5:10], rightAgents)
	for i := 0; i < 5; i++ {
		out[i] = left[i]
		out[5+i] = right[i]
	}
	return out
}

func (m *sideHUDPortraitMatcher) ResolveTeams(teamA, teamB []string) ([10]string, bool) {
	var out [10]string
	if m == nil || m.frames == 0 || len(teamA) == 0 || len(teamB) == 0 {
		return out, false
	}
	leftA, scoreLA := assignSideHUDPortraitsScored(m.sums[0:5], teamA)
	rightB, scoreRB := assignSideHUDPortraitsScored(m.sums[5:10], teamB)
	leftB, scoreLB := assignSideHUDPortraitsScored(m.sums[0:5], teamB)
	rightA, scoreRA := assignSideHUDPortraitsScored(m.sums[5:10], teamA)
	if scoreLA+scoreRB >= scoreLB+scoreRA {
		for i := 0; i < 5; i++ {
			out[i] = leftA[i]
			out[5+i] = rightB[i]
		}
		return out, true
	}
	for i := 0; i < 5; i++ {
		out[i] = leftB[i]
		out[5+i] = rightA[i]
	}
	return out, false
}

func assignSideHUDPortraitsScored(sums []map[string]float64, agents []string) ([5]string, float64) {
	assigned := assignSideHUDPortraits(sums, agents)
	total := 0.0
	for i := 0; i < 5; i++ {
		if slug := assigned[i]; slug != "" && i < len(sums) {
			total += sums[i][slug]
		}
	}
	return assigned, total
}

func assignSideHUDPortraits(sums []map[string]float64, agents []string) [5]string {
	var out [5]string
	candidates := make([]string, 0, len(agents))
	seen := make(map[string]bool, len(agents))
	for _, agent := range agents {
		if agent == "" || seen[agent] {
			continue
		}
		seen[agent] = true
		candidates = append(candidates, agent)
	}
	n := len(candidates)
	if n == 0 || len(sums) == 0 {
		return out
	}

	var score [5][]float64
	rowMax := [5]float64{}
	for slot := 0; slot < 5; slot++ {
		score[slot] = make([]float64, n)
		for j, slug := range candidates {
			value := -1.0
			if sums[slot] != nil {
				if v, ok := sums[slot][slug]; ok {
					value = v
				}
			}
			score[slot][j] = value
			if value > rowMax[slot] {
				rowMax[slot] = value
			}
		}
	}
	var suffixMax [6]float64
	for slot := 4; slot >= 0; slot-- {
		suffixMax[slot] = suffixMax[slot+1] + rowMax[slot]
	}

	best := math.Inf(-1)
	cur := [5]int{-1, -1, -1, -1, -1}
	bestAssign := [5]int{-1, -1, -1, -1, -1}
	used := make([]bool, n)
	want := n
	if want > 5 {
		want = 5
	}
	var dfs func(pos int, total float64, assigned int)
	dfs = func(pos int, total float64, assigned int) {
		if pos == 5 {
			if assigned == want && total > best {
				best = total
				bestAssign = cur
			}
			return
		}
		if !math.IsInf(best, -1) && total+suffixMax[pos] <= best {
			return
		}
		if n-assigned < 5-pos {
			cur[pos] = -1
			dfs(pos+1, total, assigned)
		}
		if assigned >= n {
			return
		}
		for j := 0; j < n; j++ {
			if used[j] {
				continue
			}
			used[j] = true
			cur[pos] = j
			dfs(pos+1, total+score[pos][j], assigned+1)
			used[j] = false
		}
		cur[pos] = -1
	}
	dfs(0, 0, 0)
	for slot := 0; slot < 5; slot++ {
		if bestAssign[slot] >= 0 {
			out[slot] = candidates[bestAssign[slot]]
		}
	}
	return out
}

func sampleGrayPatch(img image.Image, x0, y0, x1, y1, size int) []float64 {
	out := make([]float64, size*size)
	if x1 <= x0 || y1 <= y0 {
		return out
	}
	for py := 0; py < size; py++ {
		y := y0 + (py*(y1-y0))/size
		for px := 0; px < size; px++ {
			x := x0 + (px*(x1-x0))/size
			r16, g16, b16, _ := img.At(x, y).RGBA()
			out[py*size+px] = 0.299*float64(r16>>8) + 0.587*float64(g16>>8) + 0.114*float64(b16>>8)
		}
	}
	return out
}

func patchNCC(a, b []float64) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return -1
	}
	var ma, mb float64
	for i := range a {
		ma += a[i]
		mb += b[i]
	}
	n := float64(len(a))
	ma /= n
	mb /= n
	var num, da, db float64
	for i := range a {
		va := a[i] - ma
		vb := b[i] - mb
		num += va * vb
		da += va * va
		db += vb * vb
	}
	if da <= 1e-6 || db <= 1e-6 {
		return -1
	}
	return num / math.Sqrt(da*db)
}
