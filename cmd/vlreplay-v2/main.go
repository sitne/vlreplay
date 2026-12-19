package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/sitne/vlreplay/internal/adapters"
	"github.com/sitne/vlreplay/internal/cues"
	"github.com/sitne/vlreplay/internal/livestate"
	"github.com/sitne/vlreplay/internal/perceive"
	"github.com/sitne/vlreplay/internal/pipeline"
	"github.com/sitne/vlreplay/internal/rectify"
	"github.com/sitne/vlreplay/internal/solver"
	"github.com/sitne/vlreplay/internal/spec"
)

type memSpecStore struct{ snap *spec.Snapshot }

func (m memSpecStore) LoadSnapshot(context.Context) (*spec.Snapshot, error) { return m.snap, nil }

type sliceSource struct {
	frames []pipeline.Frame
	pos    int
}

func (s *sliceSource) Next(context.Context) (pipeline.Frame, error) {
	if s.pos >= len(s.frames) {
		return pipeline.Frame{}, io.EOF
	}
	fr := s.frames[s.pos]
	s.pos++
	return fr, nil
}

type demoSession struct{ step int }

func (d *demoSession) Run(_ []float32, shape []int64) (map[string][]float32, map[string][]int64, error) {
	h, w := int(shape[2]), int(shape[3])
	plane := h * w
	const numAgents = 2
	agents := make([]float32, numAgents*plane)
	view := make([]float32, 3*plane)
	ring := make([]float32, 3*plane)
	spike := make([]float32, plane)
	death := make([]float32, plane)
	smoke := make([]float32, plane)

	x0 := 8 + d.step*2
	if x0 >= w-3 {
		x0 = w - 3
	}
	y0 := 10
	agents[0*plane+y0*w+x0] = 0.95
	view[0*plane+y0*w+x0] = 1.0
	view[2*plane+y0*w+x0] = 0.95
	ring[2*plane+y0*w+x0] = 3.0 // spectated_white

	agents[1*plane+(y0+6)*w+(w-x0)] = 0.90
	ring[1*plane+(y0+6)*w+(w-x0)] = 2.5 // def

	d.step++
	return map[string][]float32{
			perceive.DefaultAgentsTensor: agents,
			perceive.DefaultViewTensor:   view,
			perceive.DefaultRingTensor:   ring,
			perceive.DefaultSpikeTensor:  spike,
			perceive.DefaultDeathXTensor: death,
			perceive.DefaultSmokeTensor:  smoke,
		}, map[string][]int64{
			perceive.DefaultAgentsTensor: {1, numAgents, int64(h), int64(w)},
			perceive.DefaultViewTensor:   {1, 3, int64(h), int64(w)},
			perceive.DefaultRingTensor:   {1, 3, int64(h), int64(w)},
			perceive.DefaultSpikeTensor:  {1, 1, int64(h), int64(w)},
			perceive.DefaultDeathXTensor: {1, 1, int64(h), int64(w)},
			perceive.DefaultSmokeTensor:  {1, 1, int64(h), int64(w)},
		}, nil
}

func (d *demoSession) Close() error { return nil }

type demoCueExtractor struct{}

func (demoCueExtractor) Extract(tMs int64, _ any) (cues.Sample, error) {
	return cues.Sample{
		TMs: tMs,
		SideHUD: &cues.SideHUDCue{
			TMs:            tMs,
			Visible:        true,
			LeftIsAttacker: true,
			SpectatedSlot:  0,
		},
	}, nil
}

type noopCueExtractor struct{}

func (noopCueExtractor) Extract(tMs int64, _ any) (cues.Sample, error) {
	return cues.Sample{TMs: tMs}, nil
}

func makeDemoImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x * 255) / w),
				G: uint8((y * 255) / h),
				B: 96,
				A: 255,
			})
		}
	}
	return img
}

func main() {
	var (
		syntheticDemo bool
		vodPath       string
		onnxPath      string
		ortDLL        string
		outJSONL      string
		specDir       string
		mapSlug       string
		fps           float64
		startSec      float64
		duration      float64
		size          int
	)
	flag.BoolVar(&syntheticDemo, "synthetic-demo", false, "run built-in synthetic frame smoke test")
	flag.StringVar(&vodPath, "vod", "", "path to local VOD video file (.mp4/.webm) for real inference")
	flag.StringVar(&onnxPath, "onnx", "", "path to single-file 6-head 7ch ONNX model (required with --vod)")
	flag.StringVar(&ortDLL, "ort-dll", "", "path to onnxruntime.dll (defaults to %APPDATA%\\vlreplay\\runtime\\onnxruntime.dll)")
	flag.StringVar(&outJSONL, "out-jsonl", "out.jsonl", "path to write EVAL-001 JSONL output")
	flag.StringVar(&specDir, "spec-dir", "", "optional directory containing meta.json/maps.json/agents.json/rules.json")
	flag.StringVar(&mapSlug, "map", "ascent", "map slug to resolve from spec snapshot")
	flag.Float64Var(&fps, "fps", 1.0, "sampling FPS for --vod")
	flag.Float64Var(&startSec, "start-sec", 0.0, "start offset in seconds for --vod")
	flag.Float64Var(&duration, "duration", 0.0, "optional clip duration in seconds for --vod (0 = full)")
	flag.IntVar(&size, "size", 128, "square model input size for --vod")
	flag.Parse()

	if !syntheticDemo && vodPath == "" {
		fmt.Fprintln(os.Stderr, "vlreplay-v2: specify either --synthetic-demo or --vod <path> --onnx <model.onnx>")
		os.Exit(2)
	}

	var store spec.Store
	if specDir != "" {
		store = spec.NewFSStore(specDir)
	} else {
		snap, err := spec.NewSnapshot(
			spec.Meta{SchemaVersion: "1", Build: spec.DefaultBuild, Source: "in-memory-demo"},
			[]spec.MapSpec{{
				Slug:        "ascent",
				DisplayName: "Ascent",
				Transform:   spec.Transform{XMultiplier: 0.00007, YMultiplier: -0.00007, XAdd: 0.813895, YAdd: 0.573242},
			}},
			nil,
			spec.SpikeRules{DetonateTimeSec: 45},
			spec.GameSpec{RoundTimeSec: 100},
		)
		if err != nil {
			fmt.Fprintf(os.Stderr, "spec error: %v\n", err)
			os.Exit(1)
		}
		store = memSpecStore{snap: snap}
	}

	var (
		src      pipeline.FrameSource
		sess     perceive.InferenceSession
		cueExt   cues.Extractor
		cleanImg *image.NRGBA
	)
	if vodPath != "" {
		if onnxPath == "" {
			fmt.Fprintln(os.Stderr, "vlreplay-v2: --onnx is required with --vod")
			os.Exit(2)
		}
		if ortDLL == "" && os.Getenv("APPDATA") != "" {
			ortDLL = filepath.Join(os.Getenv("APPDATA"), "vlreplay", "runtime", "onnxruntime.dll")
		}
		ffSrc, err := adapters.NewLocalFFmpegFrameSource(adapters.FFmpegOptions{
			InputPath: vodPath,
			FPS:       fps,
			StartSec:  startSec,
			Duration:  duration,
			Width:     size,
			Height:    size,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "ffmpeg source error: %v\n", err)
			os.Exit(1)
		}
		defer ffSrc.Close()
		src = ffSrc

		outNames := []string{
			perceive.DefaultAgentsTensor,
			perceive.DefaultViewTensor,
			perceive.DefaultRingTensor,
			perceive.DefaultSpikeTensor,
			perceive.DefaultDeathXTensor,
			perceive.DefaultSmokeTensor,
		}
		inferAd, err := adapters.NewMultiOutputInferAdapter(ortDLL, onnxPath, "input_7ch", outNames)
		if err != nil {
			fmt.Fprintf(os.Stderr, "onnx session error: %v\n", err)
			os.Exit(1)
		}
		defer inferAd.Close()
		sess = inferAd
		cueExt = noopCueExtractor{}
		cleanImg = makeDemoImage(size, size)
	} else {
		size = 32
		cleanImg = makeDemoImage(size, size)
		var buf bytes.Buffer
		if err := png.Encode(&buf, cleanImg); err != nil {
			fmt.Fprintf(os.Stderr, "png encode error: %v\n", err)
			os.Exit(1)
		}
		pngBytes := buf.Bytes()
		frames := make([]pipeline.Frame, 0, 8)
		for i := 0; i < 8; i++ {
			frames = append(frames, pipeline.Frame{
				Index:     i,
				Timestamp: time.Duration(i*100) * time.Millisecond,
				Data:      pngBytes,
			})
		}
		src = &sliceSource{frames: frames}
		sess = &demoSession{}
		cueExt = demoCueExtractor{}
	}

	rectifier, err := rectify.NewRectifier(cleanImg, rectify.Config{OutputWidth: size, OutputHeight: size})
	if err != nil {
		fmt.Fprintf(os.Stderr, "rectify error: %v\n", err)
		os.Exit(1)
	}
	eng, err := perceive.NewEngine(sess, perceive.Config{PeakThreshold: 0.3})
	if err != nil {
		fmt.Fprintf(os.Stderr, "perceive error: %v\n", err)
		os.Exit(1)
	}

	specAd := adapters.NewSpecAdapter(store, mapSlug)
	p, err := pipeline.New(pipeline.Deps{
		SpecProvider:  specAd,
		LiveStateGate: adapters.NewLiveStateAdapter(livestate.DefaultConfig()),
		Rectifier:     adapters.NewRectifyAdapter(rectifier),
		Perceiver:     adapters.NewPerceiveAdapter(eng),
		CueReader:     adapters.NewCueAdapter(cueExt, cues.NewTimeline(cues.Config{})),
		RoundSolver:   adapters.NewSolverAdapter(solver.DefaultConfig(), specAd),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "pipeline init error: %v\n", err)
		os.Exit(1)
	}

	out, err := p.Run(context.Background(), src)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pipeline run error: %v\n", err)
		os.Exit(1)
	}

	if dir := filepath.Dir(outJSONL); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "mkdir error: %v\n", err)
			os.Exit(1)
		}
	}
	f, err := os.Create(outJSONL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create jsonl error: %v\n", err)
		os.Exit(1)
	}
	defer f.Close()
	if err := adapters.ExportEvalJSONL(f, out); err != nil {
		fmt.Fprintf(os.Stderr, "export jsonl error: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("vlreplay-v2 OK: TotalFrames=%d LiveFrames=%d SkippedNonLive=%d RoundCount=%d out=%s\n",
		out.Metrics.TotalFrames, out.Metrics.LiveFrames, out.Metrics.SkippedNonLive, out.Metrics.RoundCount, outJSONL)
}
