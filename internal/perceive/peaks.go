package perceive

import (
	"math"
	"sort"
)

func extractPeaksMultiClass(heatmaps []float32, numClasses, h, w int, threshold float32, neighborhood, maxPerClass int) []Peak {
	if numClasses <= 0 || h <= 0 || w <= 0 {
		return nil
	}
	plane := h * w
	var all []Peak
	for c := 0; c < numClasses; c++ {
		classPeaks := ExtractPeaks(heatmaps[c*plane:(c+1)*plane], h, w, c, threshold, neighborhood)
		if maxPerClass > 0 && len(classPeaks) > maxPerClass {
			classPeaks = classPeaks[:maxPerClass]
		}
		all = append(all, classPeaks...)
	}
	sortPeaks(all)
	return all
}

func ExtractPeaks(hm []float32, h, w, class int, threshold float32, neighborhood int) []Peak {
	if h <= 0 || w <= 0 || len(hm) != h*w {
		return nil
	}
	if neighborhood < 1 {
		neighborhood = 1
	}
	var peaks []Peak
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := hm[y*w+x]
			if v < threshold || math.IsNaN(float64(v)) || !isLocalMaximum(hm, h, w, y, x, v, neighborhood) {
				continue
			}
			dx, dy := refineSubPixelQuadratic(hm, h, w, y, x)
			peaks = append(peaks, Peak{Class: class, X: float32(x) + dx, Y: float32(y) + dy, IntX: x, IntY: y, Score: v, Dx: dx, Dy: dy})
		}
	}
	sortPeaks(peaks)
	return peaks
}

func isLocalMaximum(hm []float32, h, w, y, x int, v float32, radius int) bool {
	yMin, yMax := max(0, y-radius), min(h-1, y+radius)
	xMin, xMax := max(0, x-radius), min(w-1, x+radius)
	for ny := yMin; ny <= yMax; ny++ {
		for nx := xMin; nx <= xMax; nx++ {
			if ny == y && nx == x {
				continue
			}
			nv := hm[ny*w+nx]
			if nv > v || (nv == v && (ny < y || (ny == y && nx < x))) {
				return false
			}
		}
	}
	return true
}

func refineSubPixelQuadratic(hm []float32, h, w, y, x int) (dx, dy float32) {
	c := float64(hm[y*w+x])
	if x > 0 && x < w-1 {
		dx = parabolicOffset(float64(hm[y*w+x-1]), c, float64(hm[y*w+x+1]))
	}
	if y > 0 && y < h-1 {
		dy = parabolicOffset(float64(hm[(y-1)*w+x]), c, float64(hm[(y+1)*w+x]))
	}
	return dx, dy
}

func parabolicOffset(left, center, right float64) float32 {
	denom := left - 2.0*center + right
	if denom >= 0 || math.Abs(denom) < 1e-12 {
		return 0
	}
	offset := 0.5 * (left - right) / denom
	if offset > 0.5 {
		return 0.5
	}
	if offset < -0.5 {
		return -0.5
	}
	return float32(offset)
}

func sortPeaks(peaks []Peak) {
	sort.Slice(peaks, func(i, j int) bool {
		if peaks[i].Score != peaks[j].Score {
			return peaks[i].Score > peaks[j].Score
		}
		if peaks[i].Class != peaks[j].Class {
			return peaks[i].Class < peaks[j].Class
		}
		if peaks[i].IntY != peaks[j].IntY {
			return peaks[i].IntY < peaks[j].IntY
		}
		return peaks[i].IntX < peaks[j].IntX
	})
}
