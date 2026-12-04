package hudocr

import (
	"errors"
	"math"
	"testing"
)

func TestCharsetDecodeCollapsesRepeatsAndBlanks(t *testing.T) {
	charset := testCharset(t)
	// 0=blank, 1="0", 2="1", 3="4", 4=":", 5=" "
	a := classOf(t, charset, "1")
	b := classOf(t, charset, ":")

	tests := []struct {
		name    string
		indices []int
		want    string
	}{
		{name: "all blank", indices: []int{0, 0, 0}, want: ""},
		{name: "single", indices: []int{0, a, 0}, want: "1"},
		{name: "repeated without blank collapses", indices: []int{a, a, a}, want: "1"},
		{name: "blank separates repeated characters", indices: []int{a, 0, a}, want: "11"},
		{name: "alternating", indices: []int{a, b, a, b}, want: "1:1:"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			scores := oneHotScores(charset.Len(), test.indices...)
			text, confidence, err := charset.Decode(scores, len(test.indices), charset.Len())
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if text != test.want {
				t.Fatalf("text = %q, want %q", text, test.want)
			}
			if test.want == "" {
				if confidence != 0 {
					t.Fatalf("confidence = %v, want 0", confidence)
				}
				return
			}
			if math.Abs(confidence-1) > 1e-6 {
				t.Fatalf("confidence = %v, want 1", confidence)
			}
		})
	}
}

func TestCharsetDecodeAveragesEmittedConfidences(t *testing.T) {
	charset := testCharset(t)
	a := classOf(t, charset, "1")
	b := classOf(t, charset, "4")
	classes := charset.Len()
	scores := make([]float32, 3*classes)
	scores[0*classes+a] = 0.9
	scores[0*classes+0] = 0.1
	scores[1*classes+b] = 0.8
	scores[1*classes+0] = 0.2
	// Last timestep is blank.
	scores[2*classes+0] = 1

	text, confidence, err := charset.Decode(scores, 3, classes)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if text != "14" {
		t.Fatalf("text = %q, want %q", text, "14")
	}
	if math.Abs(confidence-0.85) > 1e-6 {
		t.Fatalf("confidence = %v, want 0.85", confidence)
	}
}

func TestCharsetDecodeRejectsBadShapes(t *testing.T) {
	charset := testCharset(t)
	if _, _, err := (*Charset)(nil).Decode(nil, 1, 1); !errors.Is(err, ErrCharsetInvalid) {
		t.Fatalf("nil charset error = %v, want ErrCharsetInvalid", err)
	}
	if _, _, err := charset.Decode(make([]float32, 3), 0, 3); !errors.Is(err, ErrOutputShape) {
		t.Fatalf("zero steps error = %v, want ErrOutputShape", err)
	}
	if _, _, err := charset.Decode(make([]float32, 3), 1, 2); !errors.Is(err, ErrCharsetInvalid) {
		t.Fatalf("class mismatch error = %v, want ErrCharsetInvalid", err)
	}
	if _, _, err := charset.Decode(make([]float32, 2), 1, charset.Len()); !errors.Is(err, ErrOutputShape) {
		t.Fatalf("score count error = %v, want ErrOutputShape", err)
	}
}

func TestCharsetDecodeDropsClassesOutsideHUDAlphabet(t *testing.T) {
	charset, err := NewCharset([]string{"A", "中", "1"})
	if err != nil {
		t.Fatal(err)
	}
	// Classes: 0 blank, 1 "A", 2 "中", 3 "1", 4 space. The CJK class is
	// treated as blank, so only "A" and "1" are emitted.
	scores := oneHotScores(charset.Len(),
		classOf(t, charset, "A"),
		classOf(t, charset, "中"),
		classOf(t, charset, "1"),
	)
	text, confidence, err := charset.Decode(scores, 3, charset.Len())
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if text != "A1" {
		t.Fatalf("text = %q, want %q", text, "A1")
	}
	if math.Abs(confidence-1) > 1e-6 {
		t.Fatalf("confidence = %v, want 1 (the dropped class must not count)", confidence)
	}

	// A single disallowed class decodes to no text at all.
	scores = oneHotScores(charset.Len(), classOf(t, charset, "中"))
	text, confidence, err = charset.Decode(scores, 1, charset.Len())
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if text != "" || confidence != 0 {
		t.Fatalf("disallowed-only output = (%q, %v), want empty", text, confidence)
	}
}

func TestCharsetDecodeHandlesNaNLikeBlank(t *testing.T) {
	charset := testCharset(t)
	classes := charset.Len()
	scores := make([]float32, 2*classes)
	scores[0] = float32(math.NaN())
	for class := 1; class < classes; class++ {
		scores[class] = float32(math.NaN())
	}
	text, confidence, err := charset.Decode(scores, 2, classes)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if text != "" || confidence != 0 {
		t.Fatalf("NaN scores decoded to %q with confidence %v, want empty", text, confidence)
	}
}
