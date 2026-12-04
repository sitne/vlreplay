package hudocr

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
)

func TestPreprocessResizesToModelHeight(t *testing.T) {
	roi := solidImage(96, 32, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	tensor, width, err := preprocess(roi)
	if err != nil {
		t.Fatalf("preprocess: %v", err)
	}
	if width != 144 {
		t.Fatalf("width = %d, want 144 (32 px -> 48 px, aspect preserved)", width)
	}
	if got, want := len(tensor), 3*InputHeight*width; got != want {
		t.Fatalf("tensor has %d values, want %d", got, want)
	}
	for i, value := range tensor {
		if math.Abs(float64(value)-1) > 1e-6 {
			t.Fatalf("tensor[%d] = %v, want 1 for a white ROI", i, value)
		}
	}
}

func TestPreprocessNormalizesBlackAndGray(t *testing.T) {
	black, _, err := preprocess(solidImage(48, 48, color.NRGBA{A: 255}))
	if err != nil {
		t.Fatalf("preprocess black: %v", err)
	}
	if math.Abs(float64(black[0])+1) > 1e-6 {
		t.Fatalf("black[0] = %v, want -1", black[0])
	}

	gray, _, err := preprocess(solidImage(48, 48, color.NRGBA{R: 128, G: 128, B: 128, A: 255}))
	if err != nil {
		t.Fatalf("preprocess gray: %v", err)
	}
	if want := normalizeChannel(128); math.Abs(float64(gray[0])-float64(want)) > 1e-6 {
		t.Fatalf("gray[0] = %v, want %v", gray[0], want)
	}
}

func TestPreprocessUsesBGRChannelOrder(t *testing.T) {
	red := solidImage(8, 8, color.NRGBA{R: 255, A: 255})
	tensor, width, err := preprocess(red)
	if err != nil {
		t.Fatalf("preprocess: %v", err)
	}
	plane := InputHeight * width
	// PaddleOCR feeds OpenCV BGR images: a red pixel is 0 in B and 255 in R.
	if tensor[0] != -1 {
		t.Fatalf("blue plane = %v, want -1 for a red ROI", tensor[0])
	}
	if tensor[plane] != -1 {
		t.Fatalf("green plane = %v, want -1 for a red ROI", tensor[plane])
	}
	if tensor[2*plane] != 1 {
		t.Fatalf("red plane = %v, want 1 for a red ROI", tensor[2*plane])
	}
}

func TestPreprocessCapsWidthAndPadsWithGray(t *testing.T) {
	roi := solidImage(1000, 24, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	tensor, width, err := preprocess(roi)
	if err != nil {
		t.Fatalf("preprocess: %v", err)
	}
	if width != MaxInputWidth {
		t.Fatalf("width = %d, want the %d cap", width, MaxInputWidth)
	}
	if got, want := len(tensor), 3*InputHeight*width; got != want {
		t.Fatalf("tensor has %d values, want %d", got, want)
	}
	// The scaled image is 8 px tall (24 * 320/1000), so rows 8..47 are padding.
	plane := InputHeight * width
	pad := normalizeChannel(padGray)
	if math.Abs(float64(tensor[40*width])-float64(pad)) > 1e-6 {
		t.Fatalf("padding row = %v, want %v", tensor[40*width], pad)
	}
	if math.Abs(float64(tensor[2*plane+40*width])-float64(pad)) > 1e-6 {
		t.Fatalf("padding row in red plane = %v, want %v", tensor[2*plane+40*width], pad)
	}
}

func TestPreprocessRejectsEmptyROI(t *testing.T) {
	if _, _, err := preprocess(nil); !errors.Is(err, ErrEmptyROI) {
		t.Fatalf("nil ROI error = %v, want ErrEmptyROI", err)
	}
	empty := image.NewRGBA(image.Rectangle{})
	if _, _, err := preprocess(empty); !errors.Is(err, ErrEmptyROI) {
		t.Fatalf("empty ROI error = %v, want ErrEmptyROI", err)
	}
}

func TestPreprocessUsesImageBoundsAsSource(t *testing.T) {
	// A sub-image whose bounds do not start at the origin must still scale the
	// same number of pixels.
	full := solidImage(40, 20, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
	sub := full.SubImage(image.Rect(10, 5, 30, 15))
	tensor, width, err := preprocess(sub)
	if err != nil {
		t.Fatalf("preprocess: %v", err)
	}
	if width != 96 {
		t.Fatalf("width = %d, want 96 for a 20x10 ROI", width)
	}
	if math.Abs(float64(tensor[0])-float64(normalizeChannel(30))) > 1e-6 {
		t.Fatalf("blue = %v, want %v", tensor[0], normalizeChannel(30))
	}
}

func TestInputShape(t *testing.T) {
	shape, err := inputShape(144)
	if err != nil {
		t.Fatalf("inputShape: %v", err)
	}
	want := []int64{1, 3, InputHeight, 144}
	for i := range want {
		if shape[i] != want[i] {
			t.Fatalf("shape = %v, want %v", shape, want)
		}
	}
	if _, err := inputShape(0); err == nil {
		t.Fatal("inputShape(0) succeeded")
	}
	if _, err := inputShape(MaxInputWidth + 1); err == nil {
		t.Fatal("inputShape over the width cap succeeded")
	}
}
