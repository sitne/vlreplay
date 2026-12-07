package vodanalyze

import (
	"image"
	"math"
)

type SideHUDFrame struct {
	TMs          int64   `json:"tMs"`
	Visible      bool    `json:"visible"`
	HP           [10]int `json:"hp"`
	SpikePlanted bool    `json:"spikePlanted,omitempty"`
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

	anyBar := false
	for i := 0; i < 5; i++ {
		y0 := b.Min.Y + int(math.Round(float64(588+i*106)*sy))
		y1 := b.Min.Y + int(math.Round(float64(594+i*106)*sy))
		lx0 := b.Min.X + int(math.Round(74.0*sx))
		lx1 := b.Min.X + int(math.Round(322.0*sx))
		lhp := measureHPBar(img, lx0, lx1, y0, y1, true)
		if lhp > 0 {
			anyBar = true
		}
		out.HP[i] = lhp

		rx0 := b.Min.X + int(math.Round(1596.0*sx))
		rx1 := b.Min.X + int(math.Round(1846.0*sx))
		rhp := measureHPBar(img, rx0, rx1, y0, y1, false)
		if rhp > 0 {
			anyBar = true
		}
		out.HP[5+i] = rhp
	}
	out.Visible = anyBar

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

func measureHPBar(img image.Image, x0, x1, y0, y1 int, leftSide bool) int {
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	totalCols := x1 - x0
	rows := y1 - y0
	filledCols := 0
	for x := x0; x < x1; x++ {
		hits := 0
		for y := y0; y < y1; y++ {
			r16, g16, b16, _ := img.At(x, y).RGBA()
			r, g, bl := int(r16>>8), int(g16>>8), int(b16>>8)
			gold := r > 175 && g > 145 && bl < 140
			var match bool
			if leftSide {
				match = (g > 125 && bl > 95 && g-r > 45) || gold
			} else {
				match = (r > 155 && r-g > 45 && r-bl > 35) || gold
			}
			if match {
				hits++
			}
		}
		if float64(hits) > float64(rows)*0.4 {
			filledCols++
		}
	}
	hp := int(math.Round(100.0 * float64(filledCols) / float64(totalCols)))
	if hp < 0 {
		return 0
	}
	if hp > 100 {
		return 100
	}
	return hp
}

func matchSideHUDPortraits(img image.Image, icons map[string]image.Image, defAgents, atkAgents []string) [10]string {
	var out [10]string
	if img == nil || len(icons) == 0 {
		return out
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 640 || h < 360 {
		return out
	}
	sx := float64(w) / 1920.0
	sy := float64(h) / 1080.0

	matchSide := func(x0f, x1f float64, agents []string, offset int) {
		if len(agents) == 0 {
			return
		}
		scores := make([][]float64, 5)
		for i := 0; i < 5; i++ {
			y0 := b.Min.Y + int(math.Round(float64(556+i*106)*sy))
			y1 := b.Min.Y + int(math.Round(float64(610+i*106)*sy))
			x0 := b.Min.X + int(math.Round(x0f*sx))
			x1 := b.Min.X + int(math.Round(x1f*sx))
			patch := sampleGrayPatch(img, x0, y0, x1, y1, 16)
			scores[i] = make([]float64, len(agents))
			for j, slug := range agents {
				ic := icons[slug]
				if ic == nil {
					scores[i][j] = -1
					continue
				}
				ib := ic.Bounds()
				tmpl := sampleGrayPatch(ic, ib.Min.X, ib.Min.Y, ib.Max.X, ib.Max.Y, 16)
				scores[i][j] = patchNCC(patch, tmpl)
			}
		}
		used := make([]bool, len(agents))
		bestTot := -1e9
		bestAssign := make([]int, 5)
		curAssign := make([]int, 5)
		var dfs func(pos int, tot float64)
		dfs = func(pos int, tot float64) {
			if pos == 5 {
				if tot > bestTot {
					bestTot = tot
					copy(bestAssign, curAssign)
				}
				return
			}
			for j := range agents {
				if used[j] {
					continue
				}
				used[j] = true
				curAssign[pos] = j
				dfs(pos+1, tot+scores[pos][j])
				used[j] = false
			}
		}
		if len(agents) >= 5 && len(agents) <= 8 {
			dfs(0, 0)
			for i := 0; i < 5; i++ {
				out[offset+i] = agents[bestAssign[i]]
			}
		}
	}
	matchSide(18, 72, defAgents, 0)
	matchSide(1848, 1902, atkAgents, 5)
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
