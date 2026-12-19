package pipeline

import (
	"context"
	"errors"
	"fmt"
	"io"
)

type Deps struct {
	SpecProvider     SpecProvider
	LiveStateGate    LiveStateGate
	Rectifier        Rectifier
	Perceiver        Perceiver
	CueReader        CueReader
	RoundSolver      RoundSolver
	CorrectionWriter CorrectionWriter
}

type Pipeline struct {
	deps Deps
}

func New(deps Deps) (*Pipeline, error) {
	switch {
	case deps.SpecProvider == nil:
		return nil, errors.New("pipeline: nil SpecProvider")
	case deps.LiveStateGate == nil:
		return nil, errors.New("pipeline: nil LiveStateGate")
	case deps.Rectifier == nil:
		return nil, errors.New("pipeline: nil Rectifier")
	case deps.Perceiver == nil:
		return nil, errors.New("pipeline: nil Perceiver")
	case deps.CueReader == nil:
		return nil, errors.New("pipeline: nil CueReader")
	case deps.RoundSolver == nil:
		return nil, errors.New("pipeline: nil RoundSolver")
	}
	return &Pipeline{deps: deps}, nil
}

func (p *Pipeline) Run(ctx context.Context, src FrameSource) (*Output, error) {
	if ctx == nil {
		return nil, errors.New("pipeline: nil context")
	}
	if src == nil {
		return nil, errors.New("pipeline: nil FrameSource")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	spec, err := p.deps.SpecProvider.Spec(ctx)
	if err != nil {
		return nil, fmt.Errorf("pipeline: spec lookup: %w", err)
	}

	out := &Output{Spec: spec}
	var rounds []Round
	var currentRound *Round

	closeCurrentRound := func() {
		if currentRound == nil {
			return
		}
		rounds = append(rounds, *currentRound)
		currentRound = nil
	}

	startRound := func(frameIndex int) *Round {
		r := Round{Index: len(rounds), StartFrame: frameIndex, EndFrame: frameIndex}
		currentRound = &r
		return currentRound
	}

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		frame, err := src.Next(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("pipeline: read frame: %w", err)
		}

		out.Metrics.TotalFrames++
		cues, err := p.deps.CueReader.ReadCues(ctx, spec, frame)
		if err != nil {
			return nil, fmt.Errorf("pipeline: read cues frame %d: %w", frame.Index, err)
		}
		state, err := p.deps.LiveStateGate.Evaluate(ctx, frame)
		if err != nil {
			return nil, fmt.Errorf("pipeline: live-state gate frame %d: %w", frame.Index, err)
		}

		prov := FrameProvenance{
			FrameIndex: frame.Index, Timestamp: frame.Timestamp,
			Live: state.Live, LiveReason: state.Reason, CueCount: len(cues), RoundIndex: -1,
		}
		hasBoundary := hasRoundBoundary(cues)

		if !state.Live {
			out.Metrics.SkippedNonLive++
			if hasBoundary && currentRound != nil {
				currentRound.Cues = append(currentRound.Cues, cues...)
				closeCurrentRound()
			}
			out.Provenance = append(out.Provenance, prov)
			continue
		}

		out.Metrics.LiveFrames++
		rect, err := p.deps.Rectifier.RectifyAndDiff(ctx, spec, frame)
		if err != nil {
			return nil, fmt.Errorf("pipeline: rectify frame %d: %w", frame.Index, err)
		}
		prov.Rectified = true
		perc, err := p.deps.Perceiver.Perceive(ctx, spec, rect)
		if err != nil {
			return nil, fmt.Errorf("pipeline: perceive frame %d: %w", frame.Index, err)
		}
		prov.Perceived = true

		if hasBoundary && currentRound != nil {
			closeCurrentRound()
		}
		if currentRound == nil {
			startRound(frame.Index)
		}
		currentRound.EndFrame = frame.Index
		currentRound.Perceptions = append(currentRound.Perceptions, perc)
		if len(cues) > 0 {
			currentRound.Cues = append(currentRound.Cues, cues...)
		}
		prov.RoundIndex = currentRound.Index
		out.Provenance = append(out.Provenance, prov)
	}

	closeCurrentRound()
	out.Metrics.RoundCount = len(rounds)
	out.Rounds = make([]RoundResult, 0, len(rounds))
	for _, round := range rounds {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res, corrections, err := p.deps.RoundSolver.Solve(ctx, spec, round)
		if err != nil {
			return nil, fmt.Errorf("pipeline: solve round %d: %w", round.Index, err)
		}
		out.Rounds = append(out.Rounds, res)
		if p.deps.CorrectionWriter != nil && len(corrections) > 0 {
			if err := p.deps.CorrectionWriter.WriteCorrections(ctx, corrections); err != nil {
				return nil, fmt.Errorf("pipeline: write corrections round %d: %w", round.Index, err)
			}
		}
	}
	return out, nil
}

func hasRoundBoundary(cues []Cue) bool {
	for _, cue := range cues {
		if cue.RoundBoundary {
			return true
		}
	}
	return false
}
