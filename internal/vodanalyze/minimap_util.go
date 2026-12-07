package vodanalyze

import (
	"image"
	"math"
	"sort"

	"github.com/sitne/vlreplay/internal/minimap"
)

type SpikeSample struct {
	TMs    int64
	X      float64
	Y      float64
	Pixels int
}

type MinimapSmoke struct {
	StartMs int64
	EndMs   int64
	X       float64
	Y       float64
	Team    string
	AvgArea float64
}

type utilFrameGrid struct {
	tMs  int64
	luma []uint8
	tint []uint8
}

type minimapUtilCollector struct {
	tr       minimap.Transform
	gridSize int
	mapAlpha []bool
	frames   []utilFrameGrid
	spikes   []SpikeSample
}

func newMinimapUtilCollector(mapImg image.Image, tr minimap.Transform) *minimapUtilCollector {
	tr = tr.Normalized()
	if tr.Size <= 0 || mapImg == nil {
		return nil
	}
	gs := tr.Size
	if gs > 192 {
		gs = 192
	}
	alpha := buildRotatedMapAlpha(mapImg, gs, tr.RotK)
	return &minimapUtilCollector{
		tr:       tr,
		gridSize: gs,
		mapAlpha: alpha,
	}
}

func buildRotatedMapAlpha(mapImg image.Image, gs, rotK int) []bool {
	b := mapImg.Bounds()
	mw, mh := b.Dx(), b.Dy()
	out := make([]bool, gs*gs)
	if mw <= 0 || mh <= 0 {
		return out
	}
	rotK = ((rotK % 4) + 4) % 4
	for y := 0; y < gs; y++ {
		v := (float64(y) + 0.5) / float64(gs)
		for x := 0; x < gs; x++ {
			u := (float64(x) + 0.5) / float64(gs)
			var mu, mv float64
			switch rotK {
			case 1:
				mu, mv = v, 1.0-u
			case 2:
				mu, mv = 1.0-u, 1.0-v
			case 3:
				mu, mv = 1.0-v, u
			default:
				mu, mv = u, v
			}
			sx := b.Min.X + int(mu*float64(mw))
			sy := b.Min.Y + int(mv*float64(mh))
			if sx < b.Min.X {
				sx = b.Min.X
			} else if sx >= b.Max.X {
				sx = b.Max.X - 1
			}
			if sy < b.Min.Y {
				sy = b.Min.Y
			} else if sy >= b.Max.Y {
				sy = b.Max.Y - 1
			}
			_, _, _, a := mapImg.At(sx, sy).RGBA()
			out[y*gs+x] = (a >> 8) > 60
		}
	}
	return out
}

func (c *minimapUtilCollector) AddFrame(tMs int64, img image.Image) {
	if c == nil || img == nil {
		return
	}
	b := img.Bounds()
	x0, y0, size := c.tr.X0, c.tr.Y0, c.tr.Size
	if x0 < b.Min.X || y0 < b.Min.Y || x0+size > b.Max.X || y0+size > b.Max.Y {
		return
	}
	gs := c.gridSize
	luma := make([]uint8, gs*gs)
	tint := make([]uint8, gs*gs)
	scale := float64(size) / float64(gs)

	var spXs, spYs []float64
	for gy := 0; gy < gs; gy++ {
		py := y0 + int((float64(gy)+0.5)*scale)
		rowOff := gy * gs
		for gx := 0; gx < gs; gx++ {
			px := x0 + int((float64(gx)+0.5)*scale)
			r16, g16, b16, _ := img.At(px, py).RGBA()
			r, g, bl := int(r16>>8), int(g16>>8), int(b16>>8)
			luma[rowOff+gx] = uint8((299*r + 587*g + 114*bl) / 1000)
			if r-maxInt(g, bl) > 25 && r > 85 {
				tint[rowOff+gx] = 1
			} else if minInt(g, bl)-r > 18 && g > 85 {
				tint[rowOff+gx] = 2
			}
			if c.mapAlpha[rowOff+gx] && r > 165 && g > 155 && bl < 80 && r-bl > 90 && g-bl > 75 {
				spXs = append(spXs, float64(gx)+0.5)
				spYs = append(spYs, float64(gy)+0.5)
			}
		}
	}
	if len(c.frames) < 2400 {
		c.frames = append(c.frames, utilFrameGrid{tMs: tMs, luma: luma, tint: tint})
	}
	if len(spXs) >= 2 && len(spXs) <= 60 {
		mx := medianFloat(spXs)
		my := medianFloat(spYs)
		rad := float64(gs) * 0.032
		if rad < 5 {
			rad = 5
		}
		rad2 := rad * rad
		var sumX, sumY float64
		cnt := 0
		for i := range spXs {
			dx, dy := spXs[i]-mx, spYs[i]-my
			if dx*dx+dy*dy <= rad2 {
				sumX += spXs[i]
				sumY += spYs[i]
				cnt++
			}
		}
		if cnt >= 2 {
			u, v := c.gridToNorm(sumX/float64(cnt), sumY/float64(cnt))
			c.spikes = append(c.spikes, SpikeSample{
				TMs:    tMs,
				X:      u,
				Y:      v,
				Pixels: cnt,
			})
		}
	}
}

func (c *minimapUtilCollector) gridToNorm(gx, gy float64) (float64, float64) {
	u := gx / float64(c.gridSize)
	v := gy / float64(c.gridSize)
	rotK := ((c.tr.RotK % 4) + 4) % 4
	switch rotK {
	case 1:
		return v, 1.0 - u
	case 2:
		return 1.0 - u, 1.0 - v
	case 3:
		return 1.0 - v, u
	default:
		return u, v
	}
}

func (c *minimapUtilCollector) Finalize(frames []Frame) ([]SpikeSample, []MinimapSmoke) {
	if c == nil {
		return nil, nil
	}
	spikes := filterSpikeOutliers(c.spikes)
	if len(c.frames) < 10 {
		return spikes, nil
	}
	gs := c.gridSize
	bgLuma := computeMedianBgLuma(c.frames, gs)

	agentsByT := make(map[int64][]TrackedAgent, len(frames))
	for _, fr := range frames {
		agentsByT[fr.TMs] = fr.Agents
	}

	type smokeCluster struct {
		startMs  int64
		endMs    int64
		u, v     float64
		n        int
		areaSum  float64
		atkC     int
		defC     int
		overlapC int
	}
	var clusters []*smokeCluster

	scaleFactor := float64(gs) / 192.0
	minArea := int(math.Round(18.0 * scaleFactor * scaleFactor))
	if minArea < 10 {
		minArea = 10
	}
	maxArea := int(math.Round(220.0 * scaleFactor * scaleFactor))
	minSide := int(math.Round(4.0 * scaleFactor))
	maxSide := int(math.Round(20.0 * scaleFactor))
	ringIn := 3.5 * scaleFactor
	ringOut := 7.5 * scaleFactor
	ringPad := int(math.Ceil(ringOut))

	vis := make([]bool, gs*gs)
	dark := make([]bool, gs*gs)
	queue := make([]int, 0, 256)

	for _, fr := range c.frames {
		for i := 0; i < gs*gs; i++ {
			vis[i] = false
			dark[i] = c.mapAlpha[i] && fr.luma[i] < 85 && int(bgLuma[i])-int(fr.luma[i]) > 24
		}
		agents := agentsByT[fr.tMs]
		for y := 0; y < gs; y++ {
			for x := 0; x < gs; x++ {
				start := y*gs + x
				if !dark[start] || vis[start] {
					continue
				}
				vis[start] = true
				queue = queue[:0]
				queue = append(queue, start)
				minX, maxX, minY, maxY := x, x, y, y
				var sumX, sumY float64
				area := 0
				for head := 0; head < len(queue); head++ {
					cur := queue[head]
					cy, cx := cur/gs, cur%gs
					area++
					sumX += float64(cx) + 0.5
					sumY += float64(cy) + 0.5
					if cx < minX {
						minX = cx
					}
					if cx > maxX {
						maxX = cx
					}
					if cy < minY {
						minY = cy
					}
					if cy > maxY {
						maxY = cy
					}
					if cx > 0 && dark[cur-1] && !vis[cur-1] {
						vis[cur-1] = true
						queue = append(queue, cur-1)
					}
					if cx+1 < gs && dark[cur+1] && !vis[cur+1] {
						vis[cur+1] = true
						queue = append(queue, cur+1)
					}
					if cy > 0 && dark[cur-gs] && !vis[cur-gs] {
						vis[cur-gs] = true
						queue = append(queue, cur-gs)
					}
					if cy+1 < gs && dark[cur+gs] && !vis[cur+gs] {
						vis[cur+gs] = true
						queue = append(queue, cur+gs)
					}
				}
				if area < minArea || area > maxArea {
					continue
				}
				bw, bh := maxX-minX+1, maxY-minY+1
				if bw < minSide || bh < minSide || bw > maxSide || bh > maxSide {
					continue
				}
				ratio := float64(bw) / float64(bh)
				if ratio < 0.55 || ratio > 1.85 {
					continue
				}
				if float64(area)/float64(bw*bh) < 0.42 {
					continue
				}
				cx := sumX / float64(area)
				cy := sumY / float64(area)
				u, v := c.gridToNorm(cx, cy)

				nearAgent := false
				for _, ag := range agents {
					if math.Hypot(ag.X-u, ag.Y-v) <= 0.042 {
						nearAgent = true
						break
					}
				}

				redC, tealC := 0, 0
				yLo, yHi := maxInt(0, int(cy)-ringPad), minInt(gs-1, int(cy)+ringPad)
				xLo, xHi := maxInt(0, int(cx)-ringPad), minInt(gs-1, int(cx)+ringPad)
				for yy := yLo; yy <= yHi; yy++ {
					dy := float64(yy) + 0.5 - cy
					for xx := xLo; xx <= xHi; xx++ {
						dx := float64(xx) + 0.5 - cx
						r := math.Hypot(dx, dy)
						if r >= ringIn && r <= ringOut {
							t := fr.tint[yy*gs+xx]
							if t == 1 {
								redC++
							} else if t == 2 {
								tealC++
							}
						}
					}
				}
				isAtk := redC >= tealC

				var matched *smokeCluster
				for _, cl := range clusters {
					if fr.tMs-cl.endMs <= 2500 && math.Hypot(u-cl.u, v-cl.v) <= 0.035 {
						matched = cl
						break
					}
				}
				if matched != nil {
					n := float64(matched.n)
					matched.u = (matched.u*n + u) / (n + 1)
					matched.v = (matched.v*n + v) / (n + 1)
					matched.endMs = fr.tMs
					matched.n++
					matched.areaSum += float64(area)
					if isAtk {
						matched.atkC++
					} else {
						matched.defC++
					}
					if nearAgent {
						matched.overlapC++
					}
				} else {
					cl := &smokeCluster{
						startMs: fr.tMs,
						endMs:   fr.tMs,
						u:       u,
						v:       v,
						n:       1,
						areaSum: float64(area),
					}
					if isAtk {
						cl.atkC = 1
					} else {
						cl.defC = 1
					}
					if nearAgent {
						cl.overlapC = 1
					}
					clusters = append(clusters, cl)
				}
			}
		}
	}

	minMeanArea := 30.0 * scaleFactor * scaleFactor
	var smokes []MinimapSmoke
	for _, cl := range clusters {
		durMs := cl.endMs - cl.startMs
		avgArea := cl.areaSum / float64(cl.n)
		overlapRatio := float64(cl.overlapC) / float64(cl.n)
		if durMs >= 3500 && cl.n >= 5 && avgArea >= minMeanArea && overlapRatio < 0.65 {
			team := "atk"
			if cl.defC > cl.atkC {
				team = "def"
			}
			smokes = append(smokes, MinimapSmoke{
				StartMs: cl.startMs,
				EndMs:   cl.endMs,
				X:       cl.u,
				Y:       cl.v,
				Team:    team,
				AvgArea: avgArea,
			})
		}
	}
	return spikes, smokes
}

func computeMedianBgLuma(frames []utilFrameGrid, gs int) []uint8 {
	n := len(frames)
	sampleCount := 35
	if n < sampleCount {
		sampleCount = n
	}
	picks := make([]int, sampleCount)
	for i := 0; i < sampleCount; i++ {
		if sampleCount == 1 {
			picks[i] = 0
		} else {
			picks[i] = i * (n - 1) / (sampleCount - 1)
		}
	}
	bg := make([]uint8, gs*gs)
	buf := make([]uint8, sampleCount)
	for px := 0; px < gs*gs; px++ {
		for k, fi := range picks {
			buf[k] = frames[fi].luma[px]
		}
		sort.Slice(buf, func(a, b int) bool { return buf[a] < buf[b] })
		bg[px] = buf[sampleCount/2]
	}
	return bg
}

func filterSpikeOutliers(in []SpikeSample) []SpikeSample {
	if len(in) < 3 {
		return in
	}
	out := make([]SpikeSample, 0, len(in))
	for i, cur := range in {
		if len(out) == 0 {
			if math.Hypot(cur.X-in[i+1].X, cur.Y-in[i+1].Y) <= 0.18 {
				out = append(out, cur)
			}
			continue
		}
		prev := out[len(out)-1]
		dtSec := float64(cur.TMs-prev.TMs) / 1000.0
		if dtSec < 0.25 {
			dtSec = 0.25
		}
		d := math.Hypot(cur.X-prev.X, cur.Y-prev.Y)
		if d <= 0.12*dtSec+0.06 {
			out = append(out, cur)
			continue
		}
		if i+1 < len(in) && math.Hypot(cur.X-in[i+1].X, cur.Y-in[i+1].Y) <= 0.08 {
			out = append(out, cur)
		}
	}
	return out
}

func medianFloat(xs []float64) float64 {
	cp := make([]float64, len(xs))
	copy(cp, xs)
	sort.Float64s(cp)
	return cp[len(cp)/2]
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
