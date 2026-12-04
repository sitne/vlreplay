package hudocr

import (
	"context"
	"errors"
	"image"
	"image/color"
	"testing"
)

func TestReaderReadKeepsDecodedAndNormalizedText(t *testing.T) {
	charset, err := NewCharset([]string{"9", "a", "中"})
	if err != nil {
		t.Fatal(err)
	}
	session := &fakeSession{
		run: func(input []float32, shape []int64) ([]float32, []int64, error) {
			// The CJK class is dropped by the decoder; "a" is normalised to "A".
			return oneHotScores(charset.Len(),
					classOf(t, charset, "a"),
					classOf(t, charset, "中"),
					classOf(t, charset, "9"),
				),
				[]int64{1, 3, int64(charset.Len())}, nil
		},
	}
	reader := &Reader{session: session, charset: charset}
	raw, err := reader.Read(context.Background(), solidImage(48, 48, color.NRGBA{R: 255, G: 255, B: 255, A: 255}))
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if raw.Decoded != "a9" {
		t.Fatalf("Decoded = %q, want %q", raw.Decoded, "a9")
	}
	if raw.Text != "A9" {
		t.Fatalf("Text = %q, want %q", raw.Text, "A9")
	}
	if raw.Confidence != 1 {
		t.Fatalf("Confidence = %v, want 1", raw.Confidence)
	}
	text, confidence, err := reader.Run(context.Background(), solidImage(48, 48, color.NRGBA{R: 255, G: 255, B: 255, A: 255}))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if text != raw.Text || confidence != raw.Confidence {
		t.Fatalf("Run returned (%q, %v), want the Read result (%q, %v)", text, confidence, raw.Text, raw.Confidence)
	}
}

func TestReaderRunFeedsTensorAndDecodes(t *testing.T) {
	charset := testCharset(t)
	classes := charset.Len()
	// Decoded classes spell "1:40".
	indices := []int{
		classOf(t, charset, "1"),
		classOf(t, charset, ":"),
		classOf(t, charset, "4"),
		classOf(t, charset, "0"),
	}
	var gotShape []int64
	var gotInput []float32
	session := &fakeSession{
		run: func(input []float32, shape []int64) ([]float32, []int64, error) {
			gotInput = input
			gotShape = append([]int64(nil), shape...)
			return oneHotScores(classes, indices...), []int64{1, int64(len(indices)), int64(classes)}, nil
		},
	}
	reader := &Reader{session: session, charset: charset}

	text, confidence, err := reader.Run(context.Background(), solidImage(96, 32, color.NRGBA{R: 255, G: 255, B: 255, A: 255}))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if text != "1:40" {
		t.Fatalf("text = %q, want %q", text, "1:40")
	}
	if confidence != 1 {
		t.Fatalf("confidence = %v, want 1", confidence)
	}
	wantShape := []int64{1, 3, InputHeight, 144}
	if len(gotShape) != len(wantShape) {
		t.Fatalf("shape = %v, want %v", gotShape, wantShape)
	}
	for i := range wantShape {
		if gotShape[i] != wantShape[i] {
			t.Fatalf("shape = %v, want %v", gotShape, wantShape)
		}
	}
	if len(gotInput) != 3*InputHeight*144 {
		t.Fatalf("input has %d values, want %d", len(gotInput), 3*InputHeight*144)
	}
}

func TestReaderRunNormalizesOutput(t *testing.T) {
	// Lowercase model output is folded to uppercase by NormalizeText.
	charset, err := NewCharset([]string{"9", "a", ":"})
	if err != nil {
		t.Fatal(err)
	}
	session := &fakeSession{
		run: func(input []float32, shape []int64) ([]float32, []int64, error) {
			return oneHotScores(charset.Len(), classOf(t, charset, "9"), classOf(t, charset, "a")),
				[]int64{1, 2, int64(charset.Len())}, nil
		},
	}
	reader := &Reader{session: session, charset: charset}
	text, _, err := reader.Run(context.Background(), solidImage(48, 48, color.NRGBA{R: 255, G: 255, B: 255, A: 255}))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if text != "9A" {
		t.Fatalf("text = %q, want %q", text, "9A")
	}
}

func TestReaderRunRejectsBadOutput(t *testing.T) {
	charset := testCharset(t)
	tests := []struct {
		name string
		dims []int64
		out  []float32
	}{
		{name: "two dimensions", dims: []int64{4, int64(charset.Len())}},
		{name: "batch of two", dims: []int64{2, 4, int64(charset.Len())}},
		{name: "class mismatch", dims: []int64{1, 4, 2}},
		{name: "zero steps", dims: []int64{1, 0, int64(charset.Len())}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			session := &fakeSession{
				run: func(input []float32, shape []int64) ([]float32, []int64, error) {
					return test.out, test.dims, nil
				},
			}
			reader := &Reader{session: session, charset: charset}
			if _, _, err := reader.Run(context.Background(), solidImage(48, 48, color.NRGBA{A: 255})); !errors.Is(err, ErrOutputShape) {
				t.Fatalf("error = %v, want ErrOutputShape", err)
			}
		})
	}
}

func TestReaderRunRejectsEmptyROI(t *testing.T) {
	reader := &Reader{session: &fakeSession{}, charset: testCharset(t)}
	if _, _, err := reader.Run(context.Background(), nil); !errors.Is(err, ErrEmptyROI) {
		t.Fatalf("error = %v, want ErrEmptyROI", err)
	}
	if _, _, err := reader.Run(context.Background(), image.NewRGBA(image.Rectangle{})); !errors.Is(err, ErrEmptyROI) {
		t.Fatalf("error = %v, want ErrEmptyROI", err)
	}
}

func TestReaderRunHonorsCancelledContext(t *testing.T) {
	called := false
	reader := &Reader{
		session: &fakeSession{run: func(input []float32, shape []int64) ([]float32, []int64, error) {
			called = true
			return nil, nil, nil
		}},
		charset: testCharset(t),
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := reader.Run(ctx, solidImage(48, 48, color.NRGBA{A: 255})); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if called {
		t.Fatal("session was called with a cancelled context")
	}
}

func TestReaderRunWithoutSession(t *testing.T) {
	var reader *Reader
	if _, _, err := reader.Run(context.Background(), solidImage(48, 48, color.NRGBA{A: 255})); !errors.Is(err, ErrReaderNotOpen) {
		t.Fatalf("nil reader error = %v, want ErrReaderNotOpen", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("Close on nil reader: %v", err)
	}
}

func TestReaderClose(t *testing.T) {
	session := &fakeSession{run: func(input []float32, shape []int64) ([]float32, []int64, error) {
		return nil, nil, nil
	}}
	reader := &Reader{session: session, charset: testCharset(t)}
	if err := reader.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !session.closed {
		t.Fatal("Close did not close the session")
	}
}
