package pipeline_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/sitne/vlreplay/internal/pipeline"
)

type fakeFrameSource struct {
	frames []pipeline.Frame
	pos    int
	onNext func(index int)
}

func (f *fakeFrameSource) Next(ctx context.Context) (pipeline.Frame, error) {
	if err := ctx.Err(); err != nil {
		return pipeline.Frame{}, err
	}
	if f.pos >= len(f.frames) {
		return pipeline.Frame{}, io.EOF
	}
	fr := f.frames[f.pos]
	f.pos++
	if f.onNext != nil {
		f.onNext(fr.Index)
	}
	return fr, nil
}

type fakeSpecProvider struct{ spec pipeline.Spec }

func (f *fakeSpecProvider) Spec(context.Context) (pipeline.Spec, error) { return f.spec, nil }

type fakeLiveStateGate struct{ liveByFrame map[int]pipeline.LiveState }

func (f *fakeLiveStateGate) Evaluate(_ context.Context, frame pipeline.Frame) (pipeline.LiveState, error) {
	if st, ok := f.liveByFrame[frame.Index]; ok {
		return st, nil
	}
	return pipeline.LiveState{Live: true, Reason: "default-live"}, nil
}

type fakeRectifier struct{ calls []int }

func (f *fakeRectifier) RectifyAndDiff(_ context.Context, _ pipeline.Spec, frame pipeline.Frame) (pipeline.RectifiedFrame, error) {
	f.calls = append(f.calls, frame.Index)
	return pipeline.RectifiedFrame{FrameIndex: frame.Index, Timestamp: frame.Timestamp}, nil
}

type fakePerceiver struct{ calls []int }

func (f *fakePerceiver) Perceive(_ context.Context, _ pipeline.Spec, rect pipeline.RectifiedFrame) (pipeline.Perception, error) {
	f.calls = append(f.calls, rect.FrameIndex)
	return pipeline.Perception{FrameIndex: rect.FrameIndex, Timestamp: rect.Timestamp}, nil
}

type fakeCueReader struct {
	calls       []int
	cuesByFrame map[int][]pipeline.Cue
}

func (f *fakeCueReader) ReadCues(_ context.Context, _ pipeline.Spec, frame pipeline.Frame) ([]pipeline.Cue, error) {
	f.calls = append(f.calls, frame.Index)
	return f.cuesByFrame[frame.Index], nil
}

type fakeRoundSolver struct{ rounds []pipeline.Round }

func (f *fakeRoundSolver) Solve(_ context.Context, _ pipeline.Spec, round pipeline.Round) (pipeline.RoundResult, []pipeline.Correction, error) {
	f.rounds = append(f.rounds, round)
	return pipeline.RoundResult{RoundIndex: round.Index, StartFrame: round.StartFrame, EndFrame: round.EndFrame, Payload: []byte(fmt.Sprintf("solved:%d", round.Index))},
		[]pipeline.Correction{{FrameIndex: round.StartFrame, RoundIndex: round.Index, Kind: "sync"}}, nil
}

type fakeCorrectionWriter struct{ written []pipeline.Correction }

func (f *fakeCorrectionWriter) WriteCorrections(_ context.Context, c []pipeline.Correction) error {
	f.written = append(f.written, c...)
	return nil
}

func TestPipelineRunEndToEndAndNonLiveGating(t *testing.T) {
	frames := []pipeline.Frame{
		{Index: 0, Timestamp: 0}, {Index: 1, Timestamp: time.Second},
		{Index: 2, Timestamp: 2 * time.Second}, {Index: 3, Timestamp: 3 * time.Second},
		{Index: 4, Timestamp: 4 * time.Second},
	}
	rect, perc, solver, writer := &fakeRectifier{}, &fakePerceiver{}, &fakeRoundSolver{}, &fakeCorrectionWriter{}
	cues := &fakeCueReader{cuesByFrame: map[int][]pipeline.Cue{3: {{FrameIndex: 3, RoundBoundary: true}}}}
	p, err := pipeline.New(pipeline.Deps{
		SpecProvider:     &fakeSpecProvider{spec: pipeline.Spec{ID: "spec-v2"}},
		LiveStateGate:    &fakeLiveStateGate{liveByFrame: map[int]pipeline.LiveState{1: {Live: false}, 3: {Live: false}}},
		Rectifier:        rect,
		Perceiver:        perc,
		CueReader:        cues,
		RoundSolver:      solver,
		CorrectionWriter: writer,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	out, err := p.Run(context.Background(), &fakeFrameSource{frames: frames})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out.Metrics.TotalFrames != 5 || out.Metrics.LiveFrames != 3 || out.Metrics.SkippedNonLive != 2 || out.Metrics.RoundCount != 2 {
		t.Fatalf("unexpected metrics: %+v", out.Metrics)
	}
	if len(cues.calls) != 5 || len(rect.calls) != 3 || len(perc.calls) != 3 || len(writer.written) != 2 {
		t.Fatalf("unexpected call counts cues=%d rect=%d perc=%d corr=%d", len(cues.calls), len(rect.calls), len(perc.calls), len(writer.written))
	}
}

func TestPipelineRunContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	solver := &fakeRoundSolver{}
	p, _ := pipeline.New(pipeline.Deps{
		SpecProvider:  &fakeSpecProvider{spec: pipeline.Spec{ID: "spec-v2"}},
		LiveStateGate: &fakeLiveStateGate{},
		Rectifier:     &fakeRectifier{},
		Perceiver:     &fakePerceiver{},
		CueReader:     &fakeCueReader{},
		RoundSolver:   solver,
	})
	_, err := p.Run(ctx, &fakeFrameSource{
		frames: []pipeline.Frame{{Index: 0}, {Index: 1}, {Index: 2}},
		onNext: func(i int) {
			if i == 1 {
				cancel()
			}
		},
	})
	if !errors.Is(err, context.Canceled) || len(solver.rounds) != 0 {
		t.Fatalf("expected context.Canceled and 0 rounds, got err=%v rounds=%d", err, len(solver.rounds))
	}
}
