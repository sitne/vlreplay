// Package hudocr reads fixed HUD fields from VOD frames with the PP-OCRv4
// recognition model and ONNX Runtime.
//
// The survey in docs/ocr-survey.md found that running text detection first is
// both slower and less accurate on the small, fixed-position numbers of a
// broadcast HUD: det split "9,900" and "13 - 7" into pieces. This package
// therefore applies recognition only to caller-selected ROIs:
//
//	ROIRect.Bounds(frame) -> Reader.Read(ctx, roi) -> Raw -> Interpret(raw, kind)
//
// The decoder emits only the HUD alphabet (digits, a few separators and Latin
// letters); classes from the model's Chinese dictionary that fall outside it
// are treated as blank. Interpret then range-checks the parsed value and
// returns ok=false rather than clamping or guessing. Raw keeps both the
// normalised and the pre-normalisation text so a later audit can see what the
// post-processing hid.
//
// The model is PP-OCRv4 rec (Apache-2.0, PaddleOCR; ONNX conversion distributed
// by RapidOCR). It is downloaded on first use into <DataDir>/runtime, verified
// against a compiled-in SHA-256, and then reused offline. The CTC character
// list is read from the model's own ONNX metadata, so the class indices cannot
// drift from the pinned bytes. Inference runs through internal/infer, which
// loads onnxruntime.dll through purego without CGO.
//
// Everything except Open and Reader.Read/Run works without a model, network or
// native runtime; that is what the unit tests exercise. See docs/hudocr.md for
// the model provenance, pins, ROI table and the gated real-model test.
package hudocr
