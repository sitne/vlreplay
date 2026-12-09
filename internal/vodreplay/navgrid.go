package vodreplay

import (
	"container/heap"
	"image"
	"math"
)

const (
	navGridSize            = 128
	navAlphaFloorThreshold = 24
	navDiagonalCost        = math.Sqrt2
	navMaxLineCells        = 4 * navGridSize
)

type navGrid struct {
	walkable [navGridSize][navGridSize]bool
}

func newNavGrid(img image.Image) *navGrid {
	if img == nil {
		return nil
	}
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return nil
	}
	var xSpans, ySpans [navGridSize][2]int
	for i := 0; i < navGridSize; i++ {
		xSpans[i][0], xSpans[i][1] = navCellSpan(bounds.Min.X, width, i)
		ySpans[i][0], ySpans[i][1] = navCellSpan(bounds.Min.Y, height, i)
	}
	var floorMask [navGridSize][navGridSize]bool
	for gy := 0; gy < navGridSize; gy++ {
		y0, y1 := ySpans[gy][0], ySpans[gy][1]
		for gx := 0; gx < navGridSize; gx++ {
			x0, x1 := xSpans[gx][0], xSpans[gx][1]
			total, floor := 0, 0
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					total++
					if navFloorPixel(img, x, y) {
						floor++
					}
				}
			}
			if total > 0 && floor*2 >= total {
				floorMask[gx][gy] = true
			}
		}
	}
	grid := &navGrid{}
	for y := 0; y < navGridSize; y++ {
		for x := 0; x < navGridSize; x++ {
			if !floorMask[x][y] {
				continue
			}
			for dy := -1; dy <= 1; dy++ {
				ny := y + dy
				if ny < 0 || ny >= navGridSize {
					continue
				}
				for dx := -1; dx <= 1; dx++ {
					nx := x + dx
					if nx < 0 || nx >= navGridSize {
						continue
					}
					grid.walkable[nx][ny] = true
				}
			}
		}
	}
	return grid
}

func navCellSpan(min, size, index int) (int, int) {
	start := min + index*size/navGridSize
	end := min + (index+1)*size/navGridSize
	if end <= start {
		end = start + 1
	}
	if limit := min + size; end > limit {
		end = limit
	}
	return start, end
}

func navFloorPixel(img image.Image, x, y int) bool {
	_, _, _, a := img.At(x, y).RGBA()
	return int(a>>8) > navAlphaFloorThreshold
}

func navUVInUnit(v float64) bool {
	return v >= 0 && v <= 1
}

func navUVToCell(u, v float64) (int, int) {
	cx := int(u * navGridSize)
	cy := int(v * navGridSize)
	if cx >= navGridSize {
		cx = navGridSize - 1
	}
	if cy >= navGridSize {
		cy = navGridSize - 1
	}
	if cx < 0 {
		cx = 0
	}
	if cy < 0 {
		cy = 0
	}
	return cx, cy
}

func (g *navGrid) cellWalkable(x, y int) bool {
	if g == nil || x < 0 || x >= navGridSize || y < 0 || y >= navGridSize {
		return false
	}
	return g.walkable[x][y]
}

func (g *navGrid) walkableUV(u, v float64) bool {
	if g == nil || !navUVInUnit(u) || !navUVInUnit(v) {
		return false
	}
	cx, cy := navUVToCell(u, v)
	return g.cellWalkable(cx, cy)
}

func (g *navGrid) PathUV(u0, v0, u1, v1 float64) [][2]float64 {
	if g == nil || !g.walkableUV(u0, v0) || !g.walkableUV(u1, v1) {
		return nil
	}
	if g.lineClearUV(u0, v0, u1, v1) {
		return [][2]float64{{u0, v0}, {u1, v1}}
	}
	sx, sy := navUVToCell(u0, v0)
	gx, gy := navUVToCell(u1, v1)
	cells := g.astarCells(sx, sy, gx, gy)
	if len(cells) == 0 {
		return nil
	}
	raw := make([][2]float64, 0, len(cells)+2)
	raw = append(raw, [2]float64{u0, v0})
	for _, idx := range cells {
		cx, cy := idx%navGridSize, idx/navGridSize
		raw = append(raw, [2]float64{
			(float64(cx) + 0.5) / navGridSize,
			(float64(cy) + 0.5) / navGridSize,
		})
	}
	raw = append(raw, [2]float64{u1, v1})
	path := g.simplifyPath(raw)
	if len(path) < 2 {
		return nil
	}
	return path
}

func (g *navGrid) simplifyPath(points [][2]float64) [][2]float64 {
	if len(points) <= 2 {
		return points
	}
	out := make([][2]float64, 0, len(points))
	out = append(out, points[0])
	cur := 0
	for cur < len(points)-1 {
		next := len(points) - 1
		for next > cur+1 && !g.lineClearUV(points[cur][0], points[cur][1], points[next][0], points[next][1]) {
			next--
		}
		out = append(out, points[next])
		cur = next
	}
	return out
}

func navLineCoord(u float64) float64 {
	c := u * navGridSize
	if c >= navGridSize {
		return math.Nextafter(float64(navGridSize), 0)
	}
	if c < 0 {
		return 0
	}
	return c
}

func (g *navGrid) lineClearUV(u0, v0, u1, v1 float64) bool {
	if g == nil || !navUVInUnit(u0) || !navUVInUnit(v0) || !navUVInUnit(u1) || !navUVInUnit(v1) {
		return false
	}
	x0, y0 := navLineCoord(u0), navLineCoord(v0)
	x1, y1 := navLineCoord(u1), navLineCoord(v1)
	cx, cy := int(x0), int(y0)
	ex, ey := int(x1), int(y1)
	if !g.cellWalkable(cx, cy) || !g.cellWalkable(ex, ey) {
		return false
	}
	dx, dy := x1-x0, y1-y0
	if dx == 0 && dy == 0 {
		return true
	}
	stepX, stepY := 0, 0
	if dx > 0 {
		stepX = 1
	} else if dx < 0 {
		stepX = -1
	}
	if dy > 0 {
		stepY = 1
	} else if dy < 0 {
		stepY = -1
	}
	tMaxX, tDeltaX := math.Inf(1), math.Inf(1)
	if stepX != 0 {
		nextX := float64(cx + 1)
		if stepX < 0 {
			nextX = float64(cx)
		}
		tMaxX = (nextX - x0) / dx
		tDeltaX = 1 / math.Abs(dx)
	}
	tMaxY, tDeltaY := math.Inf(1), math.Inf(1)
	if stepY != 0 {
		nextY := float64(cy + 1)
		if stepY < 0 {
			nextY = float64(cy)
		}
		tMaxY = (nextY - y0) / dy
		tDeltaY = 1 / math.Abs(dy)
	}
	for i := 0; i < navMaxLineCells; i++ {
		switch {
		case tMaxX < tMaxY:
			if tMaxX > 1 {
				return true
			}
			cx += stepX
			tMaxX += tDeltaX
		case tMaxY < tMaxX:
			if tMaxY > 1 {
				return true
			}
			cy += stepY
			tMaxY += tDeltaY
		default:
			if tMaxX > 1 {
				return true
			}
			if !g.cellWalkable(cx+stepX, cy) || !g.cellWalkable(cx, cy+stepY) {
				return false
			}
			cx += stepX
			cy += stepY
			tMaxX += tDeltaX
			tMaxY += tDeltaY
		}
		if !g.cellWalkable(cx, cy) {
			return false
		}
	}
	return false
}

type navHeapNode struct {
	idx  int
	f, g float64
}

type navHeap []navHeapNode

func (h navHeap) Len() int {
	return len(h)
}

func (h navHeap) Less(i, j int) bool {
	if h[i].f != h[j].f {
		return h[i].f < h[j].f
	}
	return h[i].g > h[j].g
}

func (h navHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
}

func (h *navHeap) Push(x any) {
	*h = append(*h, x.(navHeapNode))
}

func (h *navHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}

func navOctile(ax, ay, bx, by int) float64 {
	dx := math.Abs(float64(ax - bx))
	dy := math.Abs(float64(ay - by))
	if dx < dy {
		dx, dy = dy, dx
	}
	return dx + (navDiagonalCost-1)*dy
}

func (g *navGrid) astarCells(sx, sy, gx, gy int) []int {
	total := navGridSize * navGridSize
	start := sy*navGridSize + sx
	goal := gy*navGridSize + gx
	if !g.cellWalkable(sx, sy) || !g.cellWalkable(gx, gy) {
		return nil
	}
	if start == goal {
		return []int{start}
	}
	gScore := make([]float64, total)
	parent := make([]int32, total)
	closed := make([]bool, total)
	for i := range gScore {
		gScore[i] = math.Inf(1)
		parent[i] = -1
	}
	gScore[start] = 0
	open := &navHeap{{idx: start, f: navOctile(sx, sy, gx, gy), g: 0}}
	for open.Len() > 0 {
		cur := heap.Pop(open).(navHeapNode)
		if closed[cur.idx] {
			continue
		}
		closed[cur.idx] = true
		if cur.idx == goal {
			break
		}
		cx, cy := cur.idx%navGridSize, cur.idx/navGridSize
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				if dx == 0 && dy == 0 {
					continue
				}
				nx, ny := cx+dx, cy+dy
				if !g.cellWalkable(nx, ny) {
					continue
				}
				if dx != 0 && dy != 0 {
					if !g.cellWalkable(cx+dx, cy) || !g.cellWalkable(cx, cy+dy) {
						continue
					}
				}
				next := ny*navGridSize + nx
				if closed[next] {
					continue
				}
				step := 1.0
				if dx != 0 && dy != 0 {
					step = navDiagonalCost
				}
				ng := cur.g + step
				if ng >= gScore[next] {
					continue
				}
				gScore[next] = ng
				parent[next] = int32(cur.idx)
				heap.Push(open, navHeapNode{idx: next, f: ng + navOctile(nx, ny, gx, gy), g: ng})
			}
		}
	}
	if !closed[goal] {
		return nil
	}
	reversed := make([]int, 0, 64)
	for at := goal; ; {
		reversed = append(reversed, at)
		if at == start {
			break
		}
		p := int(parent[at])
		if p < 0 {
			return nil
		}
		at = p
	}
	path := make([]int, len(reversed))
	for i := range reversed {
		path[i] = reversed[len(reversed)-1-i]
	}
	return path
}

func navPathLength(path [][2]float64) float64 {
	total := 0.0
	for i := 1; i < len(path); i++ {
		total += math.Hypot(path[i][0]-path[i-1][0], path[i][1]-path[i-1][1])
	}
	return total
}

func (g *navGrid) GeodesicDistCm(u0, v0, u1, v1, cmPerUV float64) float64 {
	euclidean := math.Hypot(u1-u0, v1-v0) * cmPerUV
	if g == nil || math.IsNaN(cmPerUV) || math.IsInf(cmPerUV, 0) || cmPerUV <= 0 {
		return euclidean
	}
	if !g.walkableUV(u0, v0) || !g.walkableUV(u1, v1) {
		return euclidean
	}
	path := g.PathUV(u0, v0, u1, v1)
	if len(path) == 0 {
		return euclidean
	}
	return navPathLength(path) * cmPerUV
}

func (g *navGrid) SamplePath(path [][2]float64, frac float64) (float64, float64) {
	return SamplePath(path, frac)
}

func SamplePath(path [][2]float64, frac float64) (float64, float64) {
	if len(path) == 0 {
		return 0, 0
	}
	if math.IsNaN(frac) || frac <= 0 {
		return path[0][0], path[0][1]
	}
	if frac >= 1 {
		last := path[len(path)-1]
		return last[0], last[1]
	}
	if len(path) == 1 {
		return path[0][0], path[0][1]
	}
	total := navPathLength(path)
	if total <= 0 {
		return path[0][0], path[0][1]
	}
	target := frac * total
	acc := 0.0
	for i := 1; i < len(path); i++ {
		seg := math.Hypot(path[i][0]-path[i-1][0], path[i][1]-path[i-1][1])
		if seg <= 0 {
			continue
		}
		if acc+seg >= target {
			t := (target - acc) / seg
			return path[i-1][0] + (path[i][0]-path[i-1][0])*t,
				path[i-1][1] + (path[i][1]-path[i-1][1])*t
		}
		acc += seg
	}
	last := path[len(path)-1]
	return last[0], last[1]
}
