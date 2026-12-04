package nativeui

// The spike's own artwork (MAP-23, THM-2): the SVG plates and hex of
// src/lib/spikeGeometry.ts (SPIKE_PLATES_PATH, SPIKE_HEX_PATH), ported as
// sampled polygons so the native painter draws the same silhouette the WebView
// does — three bracket plates with triangular cut-outs around a hexagonal
// core. The points are the SVG path data flattened at build time (arcs sampled
// in 16 steps, quadratic curves in 12) in the SVG's 128×128 view box, drawn the
// way renderer.ts's drawSpikeIcon places them: centred on (64, 60) and scaled so
// 58 local units make the marker's radius.
//
// The artwork is static data, so a marker costs a few dozen path points and
// never a bitmap decode; MyGo's path-mask cache keys on the shape relative to
// the pixel grid, so repeated frames reuse the mask.

import "github.com/egoist/mygo/ui"

const (
	// spikeArtCenterX and spikeArtCenterY are drawSpikeIcon's translate(-64,
	// -60): the point of the view box placed on the marker's centre.
	spikeArtCenterX = 64.0
	spikeArtCenterY = 60.0
	// spikeArtScaleBase is the local-unit radius drawSpikeIcon divides by
	// (radius / 58).
	spikeArtScaleBase = 58.0
	// spikeArtPlatesStroke, spikeArtHexStroke and spikeArtHexAlpha are
	// drawSpikeIcon's line widths in local units and its 0.82 hex fill.
	spikeArtPlatesStroke = 14.0
	spikeArtHexStroke    = 10.0
	spikeArtHexAlpha     = 0.82
)

// spikeArtPlates is SPIKE_PLATES_PATH's three plates (each with its triangular
// cut-out subpath), sampled into the 128×128 view box.
var spikeArtPlates = [][][2]float64{
	{{58.50, 6.00}, {12.00, 6.00}, {10.86, 6.04}, {9.78, 6.17}, {8.75, 6.38}, {7.78, 6.67}, {6.86, 7.04}, {6.00, 7.50}, {5.19, 8.04}, {4.44, 8.67}, {3.75, 9.38}, {3.11, 10.17}, {2.53, 11.04}, {2.00, 12.00}, {1.00, 14.50}, {0.78, 15.33}, {0.61, 16.17}, {0.50, 17.00}, {0.44, 17.83}, {0.44, 18.67}, {0.50, 19.50}, {0.61, 20.33}, {0.78, 21.17}, {1.00, 22.00}, {1.28, 22.83}, {1.61, 23.67}, {2.00, 24.50}, {25.00, 66.50}, {34.50, 61.00}, {33.41, 57.54}, {32.68, 53.99}, {32.34, 50.38}, {32.37, 46.76}, {32.79, 43.16}, {33.59, 39.62}, {34.76, 36.19}, {36.28, 32.90}, {38.14, 29.79}, {40.32, 26.89}, {42.80, 24.24}, {45.53, 21.86}, {48.51, 19.79}, {51.68, 18.04}, {55.03, 16.64}, {58.50, 15.60}},
	{{19.50, 10.50}, {30.50, 29.50}, {8.50, 29.50}},
	{{69.50, 6.00}, {116.00, 6.00}, {117.14, 6.04}, {118.22, 6.17}, {119.25, 6.38}, {120.22, 6.67}, {121.14, 7.04}, {122.00, 7.50}, {122.81, 8.04}, {123.56, 8.67}, {124.25, 9.38}, {124.89, 10.17}, {125.47, 11.04}, {126.00, 12.00}, {127.00, 14.50}, {127.22, 15.33}, {127.39, 16.17}, {127.50, 17.00}, {127.56, 17.83}, {127.56, 18.67}, {127.50, 19.50}, {127.39, 20.33}, {127.22, 21.17}, {127.00, 22.00}, {126.72, 22.83}, {126.39, 23.67}, {126.00, 24.50}, {103.00, 66.50}, {93.50, 61.00}, {94.59, 57.54}, {95.32, 53.99}, {95.66, 50.38}, {95.63, 46.76}, {95.21, 43.16}, {94.41, 39.62}, {93.24, 36.19}, {91.72, 32.90}, {89.86, 29.79}, {87.68, 26.89}, {85.20, 24.24}, {82.47, 21.86}, {79.49, 19.79}, {76.32, 18.04}, {72.97, 16.64}, {69.50, 15.60}},
	{{108.50, 10.50}, {119.50, 29.50}, {97.50, 29.50}},
	{{30.00, 79.00}, {39.50, 73.50}, {42.00, 75.81}, {44.73, 77.87}, {47.64, 79.64}, {50.71, 81.12}, {53.92, 82.28}, {57.22, 83.12}, {60.59, 83.63}, {64.00, 83.80}, {67.41, 83.63}, {70.78, 83.12}, {74.08, 82.28}, {77.29, 81.12}, {80.36, 79.64}, {83.27, 77.87}, {86.00, 75.81}, {88.50, 73.50}, {98.00, 79.00}, {74.50, 119.50}, {74.07, 119.98}, {73.62, 120.42}, {73.16, 120.81}, {72.67, 121.17}, {72.16, 121.48}, {71.62, 121.75}, {71.07, 121.98}, {70.50, 122.17}, {69.91, 122.31}, {69.29, 122.42}, {68.66, 122.48}, {68.00, 122.50}, {60.00, 122.50}, {59.34, 122.48}, {58.71, 122.42}, {58.09, 122.31}, {57.50, 122.17}, {56.93, 121.98}, {56.38, 121.75}, {55.84, 121.48}, {55.33, 121.17}, {54.84, 120.81}, {54.38, 120.42}, {53.93, 119.98}, {53.50, 119.50}},
	{{64.00, 89.00}, {76.00, 108.50}, {52.00, 108.50}},
}

// spikeArtHex is SPIKE_HEX_PATH's outer and inner hexagon, sampled into the
// same view box.
var spikeArtHex = [][][2]float64{
	{{64.00, 25.00}, {85.20, 37.20}, {85.20, 61.80}, {64.00, 74.00}, {42.80, 61.80}, {42.80, 37.20}},
	{{64.00, 35.00}, {76.60, 42.20}, {76.60, 56.80}, {64.00, 64.00}, {51.40, 56.80}, {51.40, 42.20}},
}

// spikeArtPath builds one of the artwork's paths at a marker: every polygon is
// transformed from the SVG view box to (cx, cy) and radius, as drawSpikeIcon's
// translate/scale does.
func spikeArtPath(polygons [][][2]float64, cx, cy, radius float32) *ui.Path {
	if radius <= 0 || len(polygons) == 0 {
		return nil
	}
	scale := float64(radius) / spikeArtScaleBase
	path := &ui.Path{}
	usable := false
	for _, polygon := range polygons {
		if len(polygon) < 3 {
			continue
		}
		for i, point := range polygon {
			x := float32(float64(cx) + (point[0]-spikeArtCenterX)*scale)
			y := float32(float64(cy) + (point[1]-spikeArtCenterY)*scale)
			if !finite(float64(x)) || !finite(float64(y)) {
				return nil
			}
			if i == 0 {
				path.MoveTo(x, y)
			} else {
				path.LineTo(x, y)
			}
		}
		path.Close()
		usable = true
	}
	if !usable {
		return nil
	}
	return path.FillRule(ui.EvenOdd)
}
