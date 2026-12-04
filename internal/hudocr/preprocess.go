package hudocr

import (
	"fmt"
	"image"
	"math"

	xdraw "golang.org/x/image/draw"
)

const (
	// InputHeight is the height PP-OCR rec models expect.
	InputHeight = 48

	// MaxInputWidth caps the aspect-preserving resize. Wider ROIs are scaled
	// down and padded instead of being squashed.
	MaxInputWidth = 320

	// padGray is the source value of the padding. After the
	// (x/255-0.5)/0.5 normalisation it is almost exactly zero, matching
	// RapidOCR's zero-initialised padding tensor.
	padGray = 128
)

// preprocess scales roi to PP-OCR rec's H=48, W<=320 input, pads the remainder
// with gray, and returns a [1,3,48,W] float32 tensor in CHW order plus W.
//
// The channel order is BGR because PaddleOCR feeds OpenCV's BGR images to the
// model; Go images are RGB, so red and blue are swapped here. Values are
// normalised with (x/255-0.5)/0.5 exactly as PaddleOCR does.
func preprocess(roi image.Image) ([]float32, int, error) {
	if roi == nil {
		return nil, 0, ErrEmptyROI
	}
	bounds := roi.Bounds()
	if bounds.Empty() {
		return nil, 0, ErrEmptyROI
	}

	srcWidth, srcHeight := bounds.Dx(), bounds.Dy()
	scale := math.Min(
		float64(InputHeight)/float64(srcHeight),
		float64(MaxInputWidth)/float64(srcWidth),
	)
	outWidth := int(math.Round(float64(srcWidth) * scale))
	outHeight := int(math.Round(float64(srcHeight) * scale))
	if outWidth < 1 {
		outWidth = 1
	}
	if outHeight < 1 {
		outHeight = 1
	}
	if outWidth > MaxInputWidth {
		outWidth = MaxInputWidth
	}
	if outHeight > InputHeight {
		outHeight = InputHeight
	}

	dst := image.NewRGBA(image.Rect(0, 0, outWidth, outHeight))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), roi, bounds, xdraw.Src, nil)

	plane := InputHeight * outWidth
	tensor := make([]float32, 3*plane)
	padding := normalizeChannel(padGray)
	for i := range tensor {
		tensor[i] = padding
	}
	for y := 0; y < outHeight; y++ {
		for x := 0; x < outWidth; x++ {
			pixel := dst.RGBAAt(x, y)
			index := y*outWidth + x
			tensor[index] = normalizeChannel(pixel.B)
			tensor[plane+index] = normalizeChannel(pixel.G)
			tensor[2*plane+index] = normalizeChannel(pixel.R)
		}
	}
	return tensor, outWidth, nil
}

// normalizeChannel maps an 8-bit channel to PP-OCR's [-1, 1] range.
func normalizeChannel(value uint8) float32 {
	return float32(value)/255*2 - 1
}

// inputShape reports the tensor shape for a preprocessed width.
func inputShape(width int) ([]int64, error) {
	if width <= 0 || width > MaxInputWidth {
		return nil, fmt.Errorf("hudocr: input width %d is outside (0, %d]", width, MaxInputWidth)
	}
	return []int64{1, 3, InputHeight, int64(width)}, nil
}
