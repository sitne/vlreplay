package vod

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func encodeTestJPEG(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDecodeMJPEGStreamReadsMultipleFramesAndSupportsEarlyStop(t *testing.T) {
	var stream bytes.Buffer
	stream.Write(encodeTestJPEG(t, 200, 10, 10))
	stream.Write(encodeTestJPEG(t, 10, 200, 10))
	stream.Write(encodeTestJPEG(t, 10, 10, 200))

	var got int
	count, err := decodeMJPEGStream(bytes.NewReader(stream.Bytes()), func(index int, img image.Image) error {
		if img.Bounds().Dx() != 16 || img.Bounds().Dy() != 16 {
			t.Fatalf("frame %d bounds = %v, want 16x16", index, img.Bounds())
		}
		got++
		return nil
	})
	if err != nil {
		t.Fatalf("decodeMJPEGStream: %v", err)
	}
	if count != 3 || got != 3 {
		t.Fatalf("decoded %d/%d frames, want 3", count, got)
	}

	stopErr := errors.New("stop early")
	count, err = decodeMJPEGStream(bytes.NewReader(stream.Bytes()), func(index int, _ image.Image) error {
		if index == 1 {
			return stopErr
		}
		return nil
	})
	if !errors.Is(err, stopErr) {
		t.Fatalf("err = %v, want stopErr", err)
	}
	if count != 1 {
		t.Fatalf("count before stop = %d, want 1", count)
	}
}
