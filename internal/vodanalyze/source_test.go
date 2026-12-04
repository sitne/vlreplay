package vodanalyze

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// TestNewFileSourceDecodesAndTimesFrames pins the clock and ordering the VOD
// pipeline's default source relies on: frame i is decoded in file order and
// timed at i/fps.
func TestNewFileSourceDecodesAndTimesFrames(t *testing.T) {
	dir := t.TempDir()
	var files []string
	for i, c := range []color.NRGBA{{R: 255, A: 255}, {G: 255, A: 255}, {B: 255, A: 255}} {
		path := filepath.Join(dir, "frame_"+strconv.Itoa(i+1)+".png")
		file, err := os.Create(path)
		if err != nil {
			t.Fatalf("create frame: %v", err)
		}
		img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
		if err := png.Encode(file, img); err != nil {
			t.Fatalf("encode frame: %v", err)
		}
		if err := file.Close(); err != nil {
			t.Fatalf("close frame: %v", err)
		}
		files = append(files, path)
	}

	type sampled struct {
		tMs    int64
		bounds image.Rectangle
	}
	var got []sampled
	err := NewFileSource(files, 2).Frames(context.Background(), func(frame SourceFrame) error {
		got = append(got, sampled{tMs: frame.TMs, bounds: frame.Image.Bounds()})
		return nil
	})
	if err != nil {
		t.Fatalf("Frames: %v", err)
	}
	if len(got) != len(files) {
		t.Fatalf("frames = %d, want %d", len(got), len(files))
	}
	for i, frame := range got {
		if want := int64(i) * 500; frame.tMs != want {
			t.Errorf("frame %d TMs = %d, want %d", i, frame.tMs, want)
		}
		if frame.bounds != image.Rect(0, 0, 4, 4) {
			t.Errorf("frame %d bounds = %v, want 4x4", i, frame.bounds)
		}
	}
}

// TestNewFileSourceStopsOnCancel checks that a cancelled context ends the
// source before a frame is decoded.
func TestNewFileSourceStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := NewFileSource([]string{"missing.png"}, 2).Frames(ctx, func(SourceFrame) error {
		t.Fatal("yield called with a cancelled context")
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Frames error = %v, want context.Canceled", err)
	}
}
