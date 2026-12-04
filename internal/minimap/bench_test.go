package minimap

import (
	"image"
	"image/color"
	"testing"
	"time"
)

// BenchmarkDetect reports the cost of one 1080p-frame minimap crop with one
// marker per team. The frame and templates are built once; only Detect is
// measured.
func BenchmarkDetect(b *testing.B) {
	icons := map[string]image.Image{
		"jett": newSyntheticIcon(0),
		"omen": newSyntheticIcon(1),
	}
	bg := syntheticFrame(560, 520)
	frame := syntheticFrame(560, 520)
	detector, err := NewClassicalDetector(ClassicalConfig{
		Transform:     Transform{X0: 60, Y0: 40, Size: 415},
		AgentIcons:    icons,
		AttackAgents:  []string{"jett"},
		DefenseAgents: []string{"omen"},
		Background:    bg,
	})
	if err != nil {
		b.Fatal(err)
	}
	drawRing(frame, 180, 160, 6, 9, color.NRGBA{R: 220, G: 30, B: 40, A: 255})
	drawTemplate(frame, 180, 160, detector.templates["jett"])
	drawRing(frame, 340, 300, 6, 9, color.NRGBA{R: 20, G: 200, B: 160, A: 255})
	drawTemplate(frame, 340, 300, detector.templates["omen"])
	roi := Transform{X0: 60, Y0: 40, Size: 415}.ROI(24)

	b.ReportAllocs()
	b.ResetTimer()
	start := time.Now()
	for i := 0; i < b.N; i++ {
		if _, err := detector.Detect(frame, roi); err != nil {
			b.Fatal(err)
		}
	}
	elapsed := time.Since(start)
	b.ReportMetric(float64(elapsed.Nanoseconds())/float64(b.N)/1e6, "ms/frame")
}
