package hudocr

import "errors"

var (
	// ErrEmptyROI reports an ROI image that is nil or has zero size.
	ErrEmptyROI = errors.New("hudocr: ROI image is empty")

	// ErrModelMissing reports that no PP-OCR rec model could be resolved.
	// ResolveModel can also return it when a VLREPLAY_HUDOCR_MODEL path does
	// not exist.
	ErrModelMissing = errors.New("hudocr: PP-OCR rec model not found")

	// ErrModelPinMissing reports that the compiled-in SHA-256 pin is empty.
	// EnsureModel fails closed in that case instead of downloading an
	// unverified model.
	ErrModelPinMissing = errors.New("hudocr: PP-OCR rec model SHA-256 pin is not configured")

	// ErrCharsetMissing reports that the model has no "character" metadata and
	// no usable character list could be derived from it.
	ErrCharsetMissing = errors.New("hudocr: model does not embed a PP-OCR character list")

	// ErrCharsetInvalid reports a character list that cannot be used for CTC
	// decoding (too short, empty entries, or a size that does not match the
	// model output).
	ErrCharsetInvalid = errors.New("hudocr: invalid PP-OCR character list")

	// ErrOutputShape reports a model output that is not [1, T, C]. C must
	// match the character list loaded from the model.
	ErrOutputShape = errors.New("hudocr: unexpected model output shape")

	// ErrReaderNotOpen reports a Reader whose session has not been
	// initialised.
	ErrReaderNotOpen = errors.New("hudocr: reader is not open")
)
