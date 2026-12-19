package adapters

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/sitne/vlreplay/internal/perceive"
)

func TestRealMultiOutputONNXInference(t *testing.T) {
	dllPath := os.Getenv("VLREPLAY_ONNXRUNTIME_DLL")
	if dllPath == "" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			cand := filepath.Join(appData, "vlreplay", "runtime", "onnxruntime.dll")
			if _, err := os.Stat(cand); err == nil {
				dllPath = cand
			}
		}
	}
	modelPath := os.Getenv("VLREPLAY_ONNX_7CH_MODEL")
	if modelPath == "" {
		cand := filepath.Join("..", "..", "models", "minimap_7ch.onnx")
		if _, err := os.Stat(cand); err == nil {
			modelPath = cand
		}
	}
	if dllPath == "" || modelPath == "" {
		t.Skip("onnxruntime.dll or models/minimap_7ch.onnx not present")
	}

	outNames := []string{
		perceive.DefaultAgentsTensor,
		perceive.DefaultViewTensor,
		perceive.DefaultRingTensor,
		perceive.DefaultSpikeTensor,
		perceive.DefaultDeathXTensor,
		perceive.DefaultSmokeTensor,
	}
	sess, err := NewMultiOutputInferAdapter(dllPath, modelPath, "input_7ch", outNames)
	if err != nil {
		t.Fatalf("NewMultiOutputInferAdapter: %v", err)
	}
	defer sess.Close()

	const size = 128
	input := make([]float32, perceive.InputChannels*size*size)
	outs, dims, err := sess.Run(input, []int64{1, perceive.InputChannels, size, size})
	if err != nil {
		t.Fatalf("RunMulti: %v", err)
	}
	for _, name := range outNames {
		vals, ok := outs[name]
		if !ok || len(vals) == 0 {
			t.Fatalf("missing or empty output %q", name)
		}
		for i, v := range vals {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatalf("output %q[%d] is non-finite: %v", name, i, v)
			}
		}
		t.Logf("head %s: dims=%v len=%d", name, dims[name], len(vals))
	}
}
