package hudocr

import (
	"context"
	"os"
	"strings"
	"testing"
)

// BenchmarkPreprocess measures the pure-Go resize/normalise step on a
// synthetic HUD-sized crop. It needs no model.
func BenchmarkPreprocess(b *testing.B) {
	image := syntheticText(b, "1:40", 4)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := preprocess(image); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkInterpret measures parsing plus range validation, including the
// out-of-range path that must return ok=false.
func BenchmarkInterpret(b *testing.B) {
	cases := []struct {
		name string
		raw  Raw
		kind Kind
	}{
		{name: "hp-valid", raw: Raw{Text: "100"}, kind: KindHP},
		{name: "timer-valid", raw: Raw{Text: "1:40"}, kind: KindTimer},
		{name: "money-out-of-range", raw: Raw{Text: "9,900"}, kind: KindMoney},
		{name: "score-out-of-range", raw: Raw{Text: "100 - 0"}, kind: KindScore},
	}
	for _, test := range cases {
		b.Run(test.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_, _ = Interpret(test.raw, test.kind)
			}
		})
	}
}

// BenchmarkReaderRun measures one real PP-OCRv4 rec inference per synthetic
// crop. It is skipped unless the opt-in model and runtime env vars are set.
func BenchmarkReaderRun(b *testing.B) {
	if strings.TrimSpace(os.Getenv(modelPathEnv)) == "" ||
		strings.TrimSpace(os.Getenv("VLREPLAY_ONNXRUNTIME_DLL")) == "" {
		b.Skip("set VLREPLAY_HUDOCR_MODEL and VLREPLAY_ONNXRUNTIME_DLL to benchmark real inference")
	}
	reader, err := Open(context.Background(), b.TempDir())
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	defer reader.Close()

	image := syntheticText(b, "1:40", 6)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := reader.Run(ctx, image); err != nil {
			b.Fatal(err)
		}
	}
}
