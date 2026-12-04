package hudocr

import (
	"context"
	"fmt"
	"image"

	"github.com/sitne/vlreplay/internal/infer"
)

// Model input and output names. They belong to the pinned PP-OCRv4 rec model
// (ONNX exported by RapidOCR); a different export needs these updated together
// with the SHA-256 pin.
const (
	modelInputName  = "x"
	modelOutputName = "softmax_11.tmp_0"
)

// runner is the part of infer.Session Reader uses. Keeping it an interface lets
// the unit tests exercise the full tensor/decoding path without the DLL.
type runner interface {
	Run(input []float32, shape []int64) ([]float32, []int64, error)
	Close() error
}

// Reader recognises text in one HUD ROI at a time with PP-OCRv4 rec.
//
// A Reader is safe for concurrent use: infer.Session serialises Run calls. It
// does not own the frame; Run only reads roi.
type Reader struct {
	session runner
	charset *Charset
}

// Open resolves the pinned ONNX Runtime and the pinned PP-OCRv4 rec model under
// dataDir, installs the model on first use, and builds a Reader.
//
// VLREPLAY_ONNXRUNTIME_DLL and VLREPLAY_HUDOCR_MODEL override the two paths for
// local evaluation and the opt-in real-model test. With both set, Open performs
// no download and the model override is not hash-checked.
func Open(ctx context.Context, dataDir string) (*Reader, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	modelPath, err := ResolveModel(ctx, dataDir)
	if err != nil {
		return nil, err
	}
	charset, err := LoadCharset(modelPath)
	if err != nil {
		return nil, err
	}
	runtimePath, err := infer.ResolveRuntime(ctx, dataDir)
	if err != nil {
		return nil, err
	}
	session, err := infer.NewSession(runtimePath, modelPath, modelInputName, modelOutputName)
	if err != nil {
		return nil, err
	}
	return &Reader{session: session, charset: charset}, nil
}

// Read recognises the text in roi without interpreting it. It returns the
// normalised text, the decoder's original string and the mean per-character
// confidence in [0, 1]; an empty result has confidence 0 and a nil error. The
// ROI is resized to the model's 48-pixel height with the width capped at 320
// (see preprocess.go).
//
// Read deliberately stops before field parsing. Pass the result to Interpret so
// the value is range-checked before it is adopted.
func (r *Reader) Read(ctx context.Context, roi image.Image) (Raw, error) {
	if err := ctx.Err(); err != nil {
		return Raw{}, err
	}
	if r == nil || r.session == nil || r.charset == nil {
		return Raw{}, ErrReaderNotOpen
	}
	tensor, width, err := preprocess(roi)
	if err != nil {
		return Raw{}, err
	}
	shape, err := inputShape(width)
	if err != nil {
		return Raw{}, err
	}
	output, dims, err := r.session.Run(tensor, shape)
	if err != nil {
		return Raw{}, err
	}
	if len(dims) != 3 || dims[0] != 1 || dims[1] <= 0 || dims[2] != int64(r.charset.Len()) {
		return Raw{}, fmt.Errorf("%w: got %v, want [1 T %d]", ErrOutputShape, dims, r.charset.Len())
	}
	decoded, confidence, err := r.charset.Decode(output, int(dims[1]), int(dims[2]))
	if err != nil {
		return Raw{}, err
	}
	return Raw{
		Text:       NormalizeText(decoded),
		Decoded:    decoded,
		Confidence: confidence,
	}, nil
}

// Run is Read's shorthand for callers that only need the normalised text and
// confidence. Use Read when the pre-normalisation string must be kept, and
// Interpret to obtain a range-checked field value.
func (r *Reader) Run(ctx context.Context, roi image.Image) (string, float64, error) {
	raw, err := r.Read(ctx, roi)
	if err != nil {
		return "", 0, err
	}
	return raw.Text, raw.Confidence, nil
}

// Close releases the ONNX Runtime session. It is safe to call more than once.
func (r *Reader) Close() error {
	if r == nil || r.session == nil {
		return nil
	}
	return r.session.Close()
}
