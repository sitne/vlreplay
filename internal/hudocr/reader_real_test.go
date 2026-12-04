package hudocr

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/infer"
)

// TestReaderRealModel is the opt-in end-to-end check. It only runs when both
// VLREPLAY_HUDOCR_MODEL and VLREPLAY_ONNXRUNTIME_DLL point at a real model and
// DLL, so CI never downloads or bundles either.
//
// The input is synthetic text in a standard Go bitmap font, not a VOD frame.
// This proves preprocessing, ONNX Runtime, CTC decoding, normalisation and
// range-checked interpretation are wired correctly; accuracy on the broadcast
// game font remains unverified.
func TestReaderRealModel(t *testing.T) {
	modelPath := strings.TrimSpace(os.Getenv(modelPathEnv))
	runtimePath := strings.TrimSpace(os.Getenv("VLREPLAY_ONNXRUNTIME_DLL"))
	if modelPath == "" || runtimePath == "" {
		t.Skip("set VLREPLAY_HUDOCR_MODEL and VLREPLAY_ONNXRUNTIME_DLL to run real PP-OCRv4 inference")
	}

	reader, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer reader.Close()
	if session, ok := reader.session.(*infer.Session); ok {
		t.Logf("ONNX Runtime %s, alphabet size %d", session.Version(), reader.charset.Len())
	}

	ctx := context.Background()
	// Digit-only reads are asserted strictly: they exercise the full path with
	// an unambiguous expected string. Punctuated cases are checked through
	// Interpret because a 7x13 bitmap font is not the HUD font.
	for _, want := range []string{"8", "42", "100"} {
		raw, err := reader.Read(ctx, syntheticText(t, want, 6))
		if err != nil {
			t.Fatalf("Read(%q): %v", want, err)
		}
		t.Logf("%q -> %q (decoded %q, confidence %.3f)", want, raw.Text, raw.Decoded, raw.Confidence)
		if raw.Text != want {
			t.Errorf("Read(%q).Text = %q, want %q", want, raw.Text, want)
		}
		if raw.Decoded == "" {
			t.Errorf("Read(%q).Decoded is empty", want)
		}
		if raw.Confidence <= 0 || raw.Confidence > 1 {
			t.Errorf("Read(%q).Confidence = %v, want (0, 1]", want, raw.Confidence)
		}
	}

	for _, test := range []struct {
		text       string
		kind       Kind
		wantNumber int
		wantLeft   int
		wantRight  int
		wantOK     bool
	}{
		{text: "1:40", kind: KindTimer, wantNumber: 100, wantOK: true},
		{text: "9,000", kind: KindMoney, wantNumber: 9000, wantOK: true},
		// The model reads the grouped comma as a period; 9,900 is parsable but
		// outside the 0..9,000 money range, so Interpret must reject it.
		{text: "9,900", kind: KindMoney, wantOK: false},
		{text: "DEF 0 - 2 ATK", kind: KindScore, wantLeft: 0, wantRight: 2, wantOK: true},
	} {
		raw, err := reader.Read(ctx, syntheticText(t, test.text, 4))
		if err != nil {
			t.Fatalf("Read(%q): %v", test.text, err)
		}
		t.Logf("%q -> %q (decoded %q, confidence %.3f)", test.text, raw.Text, raw.Decoded, raw.Confidence)
		if raw.Text == "" {
			t.Errorf("Read(%q).Text is empty", test.text)
			continue
		}
		value, ok := Interpret(raw, test.kind)
		if ok != test.wantOK {
			t.Errorf("Interpret(%q, %q) ok = %v, want %v", raw.Text, test.kind, ok, test.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if test.kind == KindScore {
			if value.Left != test.wantLeft || value.Right != test.wantRight {
				t.Errorf("Interpret(%q, %q) = %d - %d, want %d - %d",
					raw.Text, test.kind, value.Left, value.Right, test.wantLeft, test.wantRight)
			}
			continue
		}
		if value.Number != test.wantNumber {
			t.Errorf("Interpret(%q, %q).Number = %d, want %d", raw.Text, test.kind, value.Number, test.wantNumber)
		}
	}
}
