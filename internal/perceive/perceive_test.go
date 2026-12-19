package perceive_test

import (
	"errors"
	"math"
	"testing"

	"github.com/sitne/vlreplay/internal/perceive"
)

type fakeSession struct {
	lastShape []int64
	outputs   map[string][]float32
	dims      map[string][]int64
	runErr    error
	closed    bool
}

func (s *fakeSession) Run(_ []float32, shape []int64) (map[string][]float32, map[string][]int64, error) {
	s.lastShape = append([]int64(nil), shape...)
	if s.runErr != nil {
		return nil, nil, s.runErr
	}
	return s.outputs, s.dims, nil
}

func (s *fakeSession) Close() error { s.closed = true; return nil }

func makeDenseOutputs(numAgents, h, w int) (map[string][]float32, map[string][]int64) {
	plane := h * w
	return map[string][]float32{
			perceive.DefaultAgentsTensor: make([]float32, numAgents*plane),
			perceive.DefaultViewTensor:   make([]float32, 3*plane),
			perceive.DefaultRingTensor:   make([]float32, 3*plane),
			perceive.DefaultSpikeTensor:  make([]float32, plane),
			perceive.DefaultDeathXTensor: make([]float32, plane),
			perceive.DefaultSmokeTensor:  make([]float32, plane),
		}, map[string][]int64{
			perceive.DefaultAgentsTensor: {1, int64(numAgents), int64(h), int64(w)},
			perceive.DefaultViewTensor:   {1, 3, int64(h), int64(w)},
			perceive.DefaultRingTensor:   {1, 3, int64(h), int64(w)},
			perceive.DefaultSpikeTensor:  {1, 1, int64(h), int64(w)},
			perceive.DefaultDeathXTensor: {1, 1, int64(h), int64(w)},
			perceive.DefaultSmokeTensor:  {1, 1, int64(h), int64(w)},
		}
}

func TestSubPixelQuadraticPeakExtraction(t *testing.T) {
	const numAgents, h, w = 2, 24, 24
	outputs, dims := makeDenseOutputs(numAgents, h, w)
	class1 := outputs[perceive.DefaultAgentsTensor][h*w:]
	const wantX, wantY = 12.35, 7.80
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := float64(x)-wantX, float64(y)-wantY
			if v := float32(0.92 - 0.08*(dx*dx+dy*dy)); v > class1[y*w+x] {
				class1[y*w+x] = v
			}
		}
	}
	eng, err := perceive.NewEngine(&fakeSession{outputs: outputs, dims: dims}, perceive.Config{PeakThreshold: 0.30})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	frame, err := eng.Infer(1234, make([]float32, 7*h*w), h, w)
	if err != nil {
		t.Fatalf("Infer: %v", err)
	}
	peaks := frame.Peaks()
	if len(peaks) != 1 || peaks[0].Class != 1 || math.Abs(float64(peaks[0].X)-wantX) > 1e-4 || math.Abs(float64(peaks[0].Y)-wantY) > 1e-4 {
		t.Fatalf("unexpected peaks: %+v", peaks)
	}
}

func TestPreservesTwoCloselyOverlappingPeaks(t *testing.T) {
	const h, w = 20, 20
	outputs, dims := makeDenseOutputs(1, h, w)
	hm := outputs[perceive.DefaultAgentsTensor]
	hm[10*w+9], hm[10*w+10], hm[10*w+11], hm[10*w+12], hm[10*w+13] = 0.72, 0.95, 0.45, 0.80, 0.50
	eng, err := perceive.NewEngine(&fakeSession{outputs: outputs, dims: dims}, perceive.Config{PeakThreshold: 0.25, PeakNeighborhood: 1})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	frame, err := eng.Infer(2000, make([]float32, 7*h*w), h, w)
	if err != nil {
		t.Fatalf("Infer: %v", err)
	}
	peaks := frame.Peaks()
	if len(peaks) != 2 || peaks[0].IntX != 10 || peaks[1].IntX != 12 {
		t.Fatalf("expected BOTH overlapping peaks preserved, got %+v", peaks)
	}
}

func TestMultiTaskErrorsAndImmutability(t *testing.T) {
	if _, err := perceive.NewEngine(nil, perceive.Config{}); err == nil {
		t.Fatal("expected error for nil session")
	}
	sess := &fakeSession{runErr: errors.New("boom")}
	eng, _ := perceive.NewEngine(sess, perceive.Config{})
	if _, err := eng.Infer(0, make([]float32, 7*4*4), 4, 4); err == nil {
		t.Fatal("expected propagated error")
	}
	if err := eng.Close(); err != nil || !sess.closed {
		t.Fatal("expected Close delegation")
	}
}
