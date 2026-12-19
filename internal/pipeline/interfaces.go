package pipeline

import (
	"context"
	"time"
)

type Frame struct {
	Index     int
	Timestamp time.Duration
	Data      []byte
}

type Spec struct {
	ID      string
	Version string
}

type LiveState struct {
	Live   bool
	Reason string
}

type RectifiedFrame struct {
	FrameIndex  int
	Timestamp   time.Duration
	Payload     []byte
	DiffPayload []byte
}

type Perception struct {
	FrameIndex int
	Timestamp  time.Duration
	Payload    []byte
}

type Cue struct {
	FrameIndex    int
	Timestamp     time.Duration
	Kind          string
	RoundBoundary bool
	Payload       []byte
}

type Round struct {
	Index       int
	StartFrame  int
	EndFrame    int
	Perceptions []Perception
	Cues        []Cue
}

type RoundResult struct {
	RoundIndex int
	StartFrame int
	EndFrame   int
	Payload    []byte
}

type Correction struct {
	FrameIndex int
	RoundIndex int
	Kind       string
	Payload    []byte
}

type FrameProvenance struct {
	FrameIndex int
	Timestamp  time.Duration
	Live       bool
	LiveReason string
	Rectified  bool
	Perceived  bool
	CueCount   int
	RoundIndex int
}

type Metrics struct {
	TotalFrames    int
	LiveFrames     int
	SkippedNonLive int
	RoundCount     int
}

type Output struct {
	Spec       Spec
	Rounds     []RoundResult
	Provenance []FrameProvenance
	Metrics    Metrics
}

type FrameSource interface {
	Next(ctx context.Context) (Frame, error)
}
type SpecProvider interface {
	Spec(ctx context.Context) (Spec, error)
}
type LiveStateGate interface {
	Evaluate(ctx context.Context, frame Frame) (LiveState, error)
}
type Rectifier interface {
	RectifyAndDiff(ctx context.Context, spec Spec, frame Frame) (RectifiedFrame, error)
}
type Perceiver interface {
	Perceive(ctx context.Context, spec Spec, rect RectifiedFrame) (Perception, error)
}
type CueReader interface {
	ReadCues(ctx context.Context, spec Spec, frame Frame) ([]Cue, error)
}
type RoundSolver interface {
	Solve(ctx context.Context, spec Spec, round Round) (RoundResult, []Correction, error)
}
type CorrectionWriter interface {
	WriteCorrections(ctx context.Context, corrections []Correction) error
}
