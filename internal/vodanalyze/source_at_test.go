package vodanalyze

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// writeFrames writes n tiny PNG frames and returns their paths.
func writeTestFrames(t *testing.T, n int) []string {
	t.Helper()
	dir := t.TempDir()
	files := make([]string, 0, n)
	for i := 0; i < n; i++ {
		path := filepath.Join(dir, "frame_"+strconv.Itoa(i+1)+".png")
		file, err := os.Create(path)
		if err != nil {
			t.Fatalf("create frame: %v", err)
		}
		img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		img.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
		if err := png.Encode(file, img); err != nil {
			t.Fatalf("encode frame: %v", err)
		}
		if err := file.Close(); err != nil {
			t.Fatalf("close frame: %v", err)
		}
		files = append(files, path)
	}
	return files
}

// TestNewFileSourceAtMovesTheClock pins the offset a stream copy needs: when
// the cut started before the requested range, the frame times move with it so
// the analysis stays on the range's clock.
func TestNewFileSourceAtMovesTheClock(t *testing.T) {
	files := writeTestFrames(t, 3)

	var got []int64
	err := NewFileSourceAt(files, 2, -1800).Frames(context.Background(), func(frame SourceFrame) error {
		got = append(got, frame.TMs)
		return nil
	})
	if err != nil {
		t.Fatalf("Frames: %v", err)
	}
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

// TestNewFileSourceKeepsAZeroOffset pins that the plain constructor is the
// zero offset, so existing callers see no behaviour change.
func TestNewFileSourceKeepsAZeroOffset(t *testing.T) {
	files := writeTestFrames(t, 2)

	var got []int64
	if err := NewFileSource(files, 2).Frames(context.Background(), func(frame SourceFrame) error {
		got = append(got, frame.TMs)
		return nil
	}); err != nil {
		t.Fatalf("Frames: %v", err)
	}
	if len(got) != 2 || got[0] != 0 || got[1] != 500 {
		t.Errorf("frame times = %v, want [0 500]", got)
	}
}

// TestNewFileSourceAtDefaultsTheFPS pins that a bad fps selects DefaultFPS
// instead of dividing by zero.
func TestNewFileSourceAtDefaultsTheFPS(t *testing.T) {
	files := writeTestFrames(t, 2)

	var got []int64
	if err := NewFileSourceAt(files, 0, 100).Frames(context.Background(), func(frame SourceFrame) error {
		got = append(got, frame.TMs)
		return nil
	}); err != nil {
		t.Fatalf("Frames: %v", err)
	}
	want := int64(100 + 1000/DefaultFPS)
	if len(got) != 2 || got[0] != 100 || got[1] != want {
		t.Errorf("frame times = %v, want [100 %d]", got, want)
	}
}
