package vodanalyze

import (
	"image"
	"image/color"
	"testing"

	"github.com/sitne/vlreplay/internal/minimap"
	"github.com/sitne/vlreplay/internal/replay"
)

const utilTestSide = 48

func utilTestTransform() minimap.Transform {
	return minimap.Transform{Size: utilTestSide}
}

func utilTestMapImage() image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, utilTestSide, utilTestSide))
	for y := 0; y < utilTestSide; y++ {
		for x := 0; x < utilTestSide; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 90, G: 100, B: 110, A: 255})
		}
	}
	return img
}

func utilTestBlockFrame(bg uint8, block color.NRGBA, r image.Rectangle) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, utilTestSide, utilTestSide))
	for y := 0; y < utilTestSide; y++ {
		for x := 0; x < utilTestSide; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: bg, G: bg, B: bg, A: 255})
		}
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if image.Pt(x, y).In(img.Rect) {
				img.SetNRGBA(x, y, block)
			}
		}
	}
	return img
}

func utilTestCollector(t *testing.T) *minimapUtilCollector {
	t.Helper()
	c := newMinimapUtilCollector(utilTestMapImage(), utilTestTransform(), 2, testUVPerCm)
	if c == nil {
		t.Fatal("newMinimapUtilCollector returned nil")
	}
	return c
}

func utilStreamSmoke(c *minimapUtilCollector, startMs int64, n int, stepMs int64, idle, smoke image.Image, fromMs, toMs int64) []Frame {
	frames := make([]Frame, 0, n)
	for i := 0; i < n; i++ {
		tMs := startMs + int64(i)*stepMs
		img := idle
		if tMs >= fromMs && tMs <= toMs {
			img = smoke
		}
		c.AddFrame(tMs, img)
		frames = append(frames, Frame{TMs: tMs})
	}
	return frames
}

func TestFilterSpikeOutliersDoesNotPanicOnAllOutliers(t *testing.T) {
	samples := []SpikeSample{
		{TMs: 0, X: 0.10, Y: 0.10},
		{TMs: 1000, X: 0.90, Y: 0.90},
		{TMs: 2000, X: 0.15, Y: 0.85},
		{TMs: 3000, X: 0.88, Y: 0.12},
	}
	got := filterSpikeOutliers(samples, testUVPerCm)
	if len(got) > len(samples) {
		t.Fatalf("filterSpikeOutliers returned %d samples from %d", len(got), len(samples))
	}
	for _, kept := range got {
		if kept.X > 0.5 {
			t.Fatalf("filterSpikeOutliers kept an outlier %+v", kept)
		}
	}
	for n := 0; n <= len(samples); n++ {
		filterSpikeOutliers(samples[:n], testUVPerCm)
	}
}

func TestMinimapUtilCollectorExtractsSmokeBeyond2400Frames(t *testing.T) {
	c := utilTestCollector(t)
	idle := utilTestBlockFrame(160, color.NRGBA{}, image.Rectangle{})
	smoke := utilTestBlockFrame(160, color.NRGBA{R: 40, G: 40, B: 40, A: 255}, image.Rect(10, 20, 13, 24))

	const stepMs = int64(500)
	const smokeFrom = int64(1_250_000)
	const smokeTo = int64(1_270_000)
	frames := utilStreamSmoke(c, 0, 2600, stepMs, idle, smoke, smokeFrom, smokeTo)

	_, smokes := c.Finalize(frames)
	if len(smokes) == 0 {
		t.Fatal("no smoke extracted from a 2600-frame run")
	}
	found := false
	for _, sm := range smokes {
		if sm.StartMs >= 1_200_000 && sm.EndMs > sm.StartMs {
			found = true
		}
	}
	if !found {
		t.Fatalf("the smoke past frame 2400 is missing: %+v", smokes)
	}
}

func TestMinimapUtilCollectorDropsLongLivedSmoke(t *testing.T) {
	c := utilTestCollector(t)
	idle := utilTestBlockFrame(160, color.NRGBA{}, image.Rectangle{})
	smoke := utilTestBlockFrame(160, color.NRGBA{R: 40, G: 40, B: 40, A: 255}, image.Rect(10, 20, 13, 24))

	const stepMs = int64(500)
	frames := utilStreamSmoke(c, 0, 700, stepMs, idle, smoke, 100*stepMs, 160*stepMs)

	_, smokes := c.Finalize(frames)
	_, maxMs := replay.SmokeDurationRangeMs()
	for _, sm := range smokes {
		if d := sm.EndMs - sm.StartMs; d > maxMs+utilSmokeDurationSlackMs {
			t.Fatalf("a %d ms smoke survived the duration limit", d)
		}
	}
	if len(smokes) != 0 {
		t.Fatalf("a 30 s fixed-UI false positive was emitted: %+v", smokes)
	}
}

func TestMinimapUtilCollectorMergesSmokeFragments(t *testing.T) {
	c := utilTestCollector(t)
	idle := utilTestBlockFrame(160, color.NRGBA{}, image.Rectangle{})
	smoke := utilTestBlockFrame(160, color.NRGBA{R: 40, G: 40, B: 40, A: 255}, image.Rect(10, 20, 13, 24))

	const stepMs = int64(500)
	frames := make([]Frame, 0, 300)
	for i := 0; i < 300; i++ {
		tMs := int64(i) * stepMs
		img := idle
		if (tMs >= 50_000 && tMs <= 55_000) || (tMs >= 58_000 && tMs <= 63_000) {
			img = smoke
		}
		c.AddFrame(tMs, img)
		frames = append(frames, Frame{TMs: tMs})
	}

	_, smokes := c.Finalize(frames)
	if len(smokes) != 1 {
		t.Fatalf("fragments were not merged into one smoke: %+v", smokes)
	}
	if d := smokes[0].EndMs - smokes[0].StartMs; d != 13_000 {
		t.Fatalf("merged smoke duration = %d ms, want 13000", d)
	}
}

func TestMinimapUtilCollectorClampsNegativeTimes(t *testing.T) {
	c := utilTestCollector(t)
	spike := utilTestBlockFrame(160, color.NRGBA{R: 230, G: 220, B: 40, A: 255}, image.Rect(30, 30, 32, 32))

	var frames []Frame
	for _, tMs := range []int64{-4000, -2000, -1000, 0, 1000, 2000} {
		c.AddFrame(tMs, spike)
		frames = append(frames, Frame{TMs: maxInt64(tMs, 0)})
	}
	spikes, _ := c.Finalize(frames)
	if len(spikes) == 0 {
		t.Fatal("no spike samples collected")
	}
	for _, sp := range spikes {
		if sp.TMs < 0 {
			t.Fatalf("spike sample kept a negative time: %d", sp.TMs)
		}
	}

	c = utilTestCollector(t)
	for i := 0; i < 40; i++ {
		c.obs = append(c.obs, utilSmokeObs{
			tMs:   int64(i)*500 - 4000,
			u:     0.24,
			v:     0.46,
			area:  12,
			isAtk: true,
		})
	}
	_, smokes := c.Finalize(nil)
	if len(smokes) != 1 {
		t.Fatalf("no smoke from negative-time observations: %+v", smokes)
	}
	if smokes[0].StartMs != 0 {
		t.Fatalf("smoke start = %d ms, want it clamped to 0", smokes[0].StartMs)
	}
	if smokes[0].EndMs <= 0 {
		t.Fatalf("smoke end = %d ms, want it positive", smokes[0].EndMs)
	}
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
