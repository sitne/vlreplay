package vodpipeline

import (
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/sitne/vlreplay/internal/vod"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

// writePipelineFrames writes count tiny PNG frames and returns their paths.
func writePipelineFrames(t *testing.T, count int) []string {
	t.Helper()
	dir := t.TempDir()
	files := make([]string, 0, count)
	for i := 0; i < count; i++ {
		path := filepath.Join(dir, "frame_"+strconv.Itoa(i+1)+".png")
		file, err := os.Create(path)
		if err != nil {
			t.Fatalf("create frame: %v", err)
		}
		if err := png.Encode(file, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
			t.Fatalf("encode frame: %v", err)
		}
		if err := file.Close(); err != nil {
			t.Fatalf("close frame: %v", err)
		}
		files = append(files, path)
	}
	return files
}

// collectTimes runs a frame source and returns its timestamps.
func collectTimes(t *testing.T, source vodanalyze.FrameSource) []int64 {
	t.Helper()
	var times []int64
	if err := source.Frames(context.Background(), func(frame vodanalyze.SourceFrame) error {
		times = append(times, frame.TMs)
		return nil
	}); err != nil {
		t.Fatalf("Frames: %v", err)
	}
	return times
}

// TestFrameSourceForOffsetsTheClockToTheRealStart pins the contract between the
// extraction result and the analysis clock: when a stream copy starts 1.8 s
// before the requested range, frame times move by that much so a round boundary
// still lands where the caller asked for it.
func TestFrameSourceForOffsetsTheClockToTheRealStart(t *testing.T) {
	files := writePipelineFrames(t, 3)
	result := &vod.Result{Files: files, Frames: 3, ActualStartSec: 58.2}

	got := collectTimes(t, frameSourceFor(result, 60, 2))
	want := []int64{-1800, -1300, -800}
	if len(got) != len(want) {
		t.Fatalf("frames = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("frame %d TMs = %d, want %d", i, got[i], want[i])
		}
	}
}

// TestFrameSourceForKeepsAnExactCutOnTheRangeClock pins the common case: a cut
// that landed where it was asked to leaves the frame clock alone.
func TestFrameSourceForKeepsAnExactCutOnTheRangeClock(t *testing.T) {
	files := writePipelineFrames(t, 2)
	result := &vod.Result{Files: files, Frames: 2, ActualStartSec: 60}

	got := collectTimes(t, frameSourceFor(result, 60, 2))
	if len(got) != 2 || got[0] != 0 || got[1] != 500 {
		t.Errorf("frame times = %v, want [0 500]", got)
	}
}

// TestFrameSourceForToleratesAnUnreportedStart pins the zero value: an
// extraction that reported no start (every strategy except a measured copy) is
// treated as exact rather than shifting the clock by the whole range.
func TestFrameSourceForToleratesAnUnreportedStart(t *testing.T) {
	files := writePipelineFrames(t, 2)
	result := &vod.Result{Files: files, Frames: 2}

	got := collectTimes(t, frameSourceFor(result, 60, 2))
	if len(got) != 2 || got[0] != 0 || got[1] != 500 {
		t.Errorf("frame times = %v, want [0 500]", got)
	}
}
