package vodpipeline

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"
)

// oneRoundHUD is one synthetic round at 2 FPS: a short buy, a live countdown
// and a single attacker score increase.
func oneRoundHUD() []ocrFrame {
	var frames []ocrFrame
	add := func(count int, frame ocrFrame) {
		for i := 0; i < count; i++ {
			frames = append(frames, frame)
		}
	}
	add(3, good("0:00", "0", "0"))
	add(4, good("0:30", "0", "0"))
	add(3, good("1:40", "0", "0"))
	add(4, good("0:03", "0", "0"))
	add(3, good("0:00", "1", "0"))
	add(3, good("0:00", "1", "0"))
	return frames
}

// BenchmarkRunOneRound measures one full synthetic round through OCR, round
// estimation and the bundle writer, with no VOD or network access.
func BenchmarkRunOneRound(b *testing.B) {
	hud := oneRoundHUD()
	frame := testFrame()
	meta := testMetadata()
	baseDir := b.TempDir()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		opts := Options{
			Source:                    &scriptSource{frame: frame, times: frameTimes(len(hud))},
			Detector:                  &scriptedDetector{fixed: testCandidates()},
			Transform:                 testTransform(),
			OCR:                       &scriptedOCR{reads: ocrReads(hud)},
			MapName:                   "ascent",
			StartSec:                  0,
			EndSec:                    float64(len(hud)) * 0.5,
			FPS:                       2,
			Meta:                      meta,
			BundleDir:                 filepath.Join(baseDir, strconv.Itoa(i)),
			ReplayID:                  "bench-vodpipeline",
			MaxConsecutiveOCRFailures: 3,
		}
		result, err := Run(context.Background(), opts)
		if err != nil {
			b.Fatalf("Run: %v", err)
		}
		if len(result.Rounds) != 1 {
			b.Fatalf("rounds = %d, want 1", len(result.Rounds))
		}
	}
}
