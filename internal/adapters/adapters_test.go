package adapters_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"testing"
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

type sliceFrameSource struct {
	frames []pipeline.Frame
	pos    int
}

func (s *sliceFrameSource) Next(context.Context) (pipeline.Frame, error) {
	if s.pos >= len(s.frames) {
		return pipeline.Frame{}, io.EOF
	}
	fr := s.frames[s.pos]
	s.pos++
	return fr, nil
}

type fakeSession struct{ step int }

func (f *fakeSession) Run(_ []float32, shape []int64) (map[string][]float32, map[string][]int64, error) {
	h, w := int(shape[2]), int(shape[3])
	plane := h * w
	const numAgents = 2
	agents := make([]float32, numAgents*plane)
	view := make([]float32, 3*plane)
	ring := make([]float32, 3*plane)
	spike := make([]float32, plane)
	death := make([]float32, plane)
	smoke := make([]float32, plane)

	x0 := 6 + f.step
	if x0 >= w-2 {
		x0 = w - 3
	}
	y0 := 8
	// Class 0 peak
	agents[0*plane+y0*w+x0] = 0.95
	view[0*plane+y0*w+x0] = 1.0
	view[2*plane+y0*w+x0] = 0.9
	ring[2*plane+y0*w+x0] = 3.0 // spectated_white

	// Class 1 peak
	agents[1*plane+(y0+4)*w+(w-x0)] = 0.92
	ring[1*plane+(y0+4)*w+(w-x0)] = 2.5 // def

	f.step++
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

func (f *fakeSession) Close() error { return nil }

type fakeExtractor struct{}

func (fakeExtractor) Extract(tMs int64, _ any) (cues.Sample, error) {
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

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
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
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestAdaptersEndToEndPipelineAndJSONLExport(t *testing.T) {
	snap, err := spec.NewSnapshot(
		spec.Meta{SchemaVersion: "1", Build: spec.DefaultBuild, Source: spec.DefaultSourceURL},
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
		t.Fatalf("NewSnapshot: %v", err)
	}

	cleanImg := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			cleanImg.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 8), G: uint8(y * 8), B: 96, A: 255})
		}
	}
	rectifier, err := rectify.NewRectifier(cleanImg, rectify.Config{OutputWidth: 32, OutputHeight: 32})
	if err != nil {
		t.Fatalf("NewRectifier: %v", err)
	}
	eng, err := perceive.NewEngine(&fakeSession{}, perceive.Config{PeakThreshold: 0.3})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	specAd := adapters.NewSpecAdapter(memSpecStore{snap: snap}, "ascent")
	p, err := pipeline.New(pipeline.Deps{
		SpecProvider:  specAd,
		LiveStateGate: adapters.NewLiveStateAdapter(livestate.DefaultConfig()),
		Rectifier:     adapters.NewRectifyAdapter(rectifier),
		Perceiver:     adapters.NewPerceiveAdapter(eng),
		CueReader:     adapters.NewCueAdapter(fakeExtractor{}, cues.NewTimeline(cues.Config{})),
		RoundSolver:   adapters.NewSolverAdapter(solver.DefaultConfig(), specAd),
	})
	if err != nil {
		t.Fatalf("pipeline.New: %v", err)
	}

	pngBytes := makeTestPNG(t, 32, 32)
	src := &sliceFrameSource{frames: []pipeline.Frame{
		{Index: 0, Timestamp: 0, Data: pngBytes},
		{Index: 1, Timestamp: 100 * time.Millisecond, Data: pngBytes},
		{Index: 2, Timestamp: 200 * time.Millisecond, Data: pngBytes},
	}}

	out, err := p.Run(context.Background(), src)
	if err != nil {
		t.Fatalf("Pipeline.Run: %v", err)
	}
	if out.Metrics.TotalFrames != 3 || out.Metrics.LiveFrames != 3 || out.Metrics.RoundCount != 1 {
		t.Fatalf("unexpected metrics: %+v", out.Metrics)
	}

	var ro solver.RoundOutput
	if err := json.Unmarshal(out.Rounds[0].Payload, &ro); err != nil {
		t.Fatalf("unmarshal RoundOutput: %v", err)
	}
	if len(ro.Timestamps) != 3 {
		t.Fatalf("expected 3 timestamps in RoundOutput, got %d", len(ro.Timestamps))
	}

	var jsonl bytes.Buffer
	if err := adapters.ExportEvalJSONL(&jsonl, out); err != nil {
		t.Fatalf("ExportEvalJSONL: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(jsonl.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSONL lines, got %d: %s", len(lines), jsonl.String())
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &parsed); err != nil {
		t.Fatalf("invalid JSONL line: %v", err)
	}
	if _, ok := parsed["players"]; !ok {
		t.Fatalf("missing players field in JSONL: %v", parsed)
	}
}
