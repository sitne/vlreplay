package adapters

import (
	"bytes"
	"context"
	"image"
	_ "image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/sitne/vlreplay/internal/perceive"
)

func TestRealVODPipelineOnWinPC(t *testing.T) {
	dllPath := filepath.Join(os.Getenv("APPDATA"), "vlreplay", "runtime", "onnxruntime.dll")
	modelPath := filepath.Join("..", "..", "models", "minimap_7ch_vod.onnx")
	vodPath := filepath.Join("..", "..", "testdata", "vod_clips", "loud_vit_3600_minimap.mp4")

	for _, p := range []string{dllPath, modelPath, vodPath} {
		if _, err := os.Stat(p); err != nil {
			t.Skipf("missing local artifact %s: %v", p, err)
		}
	}

	src, err := NewLocalFFmpegFrameSource(FFmpegOptions{
		InputPath: vodPath,
		FPS:       1,
		Duration:  5,
		Width:     128,
		Height:    128,
	})
	if err != nil {
		t.Fatalf("NewLocalFFmpegFrameSource: %v", err)
	}
	defer src.Close()

	outputNames := []string{
		perceive.DefaultAgentsTensor,
		perceive.DefaultViewTensor,
		perceive.DefaultRingTensor,
		perceive.DefaultSpikeTensor,
		perceive.DefaultDeathXTensor,
		perceive.DefaultSmokeTensor,
	}
	ad, err := NewMultiOutputInferAdapter(dllPath, modelPath, "input_7ch", outputNames)
	if err != nil {
		t.Fatalf("NewMultiOutputInferAdapter: %v", err)
	}
	defer ad.Close()

	const size = 128
	const plane = size * size
	var bg [3 * plane]float32
	var decoded int
	for {
		fr, err := src.Next(context.Background())
		if err != nil {
			break
		}
		img, _, err := image.Decode(bytes.NewReader(fr.Data))
		if err != nil {
			t.Fatalf("decode frame %d: %v", fr.Index, err)
		}
		var rgb [3 * plane]float32
		b := img.Bounds()
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
				idx := y*size + x
				rgb[0*plane+idx] = float32(r>>8) / 255.0
				rgb[1*plane+idx] = float32(g>>8) / 255.0
				rgb[2*plane+idx] = float32(bl>>8) / 255.0
			}
		}
		if decoded == 0 {
			bg = rgb
		}
		inp := make([]float32, 7*plane)
		copy(inp[0:3*plane], rgb[:])
		for i := 0; i < 3*plane; i++ {
			inp[3*plane+i] = rgb[i] - bg[i]
		}
		for i := 0; i < plane; i++ {
			inp[6*plane+i] = 1.0
		}
		outs, dims, err := ad.Run(inp, []int64{1, 7, size, size})
		if err != nil {
			t.Fatalf("Run frame %d: %v", fr.Index, err)
		}
		hm := outs[perceive.DefaultAgentsTensor]
		sp := outs[perceive.DefaultSpikeTensor]
		var hmMax, spMax float32
		for _, v := range hm {
			if v > hmMax {
				hmMax = v
			}
		}
		for _, v := range sp {
			if v > spMax {
				spMax = v
			}
		}
		t.Logf("frame %d t=%v hm_dims=%v hm_max=%.4f spike_max=%.4f", fr.Index, fr.Timestamp, dims[perceive.DefaultAgentsTensor], hmMax, spMax)
		decoded++
	}
	if decoded == 0 {
		t.Fatal("decoded 0 frames from real VOD clip")
	}
}
