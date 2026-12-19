package solver

import "math"

const NumSlots = 10

type Source uint8

const (
	SourceObserved Source = iota
	SourceOccludedInterpolated
	SourceHeld
	SourceInferredFromHUD
)

func (s Source) String() string {
	switch s {
	case SourceObserved:
		return "observed"
	case SourceOccludedInterpolated:
		return "occluded_interpolated"
	case SourceHeld:
		return "held"
	case SourceInferredFromHUD:
		return "inferred_from_hud"
	default:
		return "unknown"
	}
}

type RingType uint8

const (
	RingUnknown RingType = iota
	RingTeam
	RingWhite
)

type Vec2 struct{ X, Y float64 }

type Observation struct {
	TMs          int64
	Pos          Vec2
	HasView      bool
	ViewAngleRad float64
	Ring         RingType
	SlotProb     [NumSlots]float64
	Quality      float64
	ObsID        int
}

type DeathInterval struct {
	Slot    int
	StartMs int64
	EndMs   int64
}

func (d DeathInterval) Contains(tMs, marginMs int64) bool {
	if tMs < d.StartMs-marginMs {
		return false
	}
	if d.EndMs >= d.StartMs && tMs > d.EndMs+marginMs {
		return false
	}
	return true
}

type SpectatedHint struct {
	TMs        int64
	Slot       int
	Confidence float64
}

type AbilityDropWindow struct {
	Slot     int
	StartMs  int64
	EndMs    int64
	Pos      Vec2
	RadiusCm float64
}

type SpawnHint struct {
	Slot       int
	TMs        int64
	Pos        Vec2
	Confidence float64
}

type SpikeObs struct {
	TMs         int64
	Pos         Vec2
	CarrierSlot int
	Confidence  float64
}

type RoundInput struct {
	Observations     []Observation
	DeathIntervals   []DeathInterval
	SpectatedHints   []SpectatedHint
	AbilityDrops     []AbilityDropWindow
	SpawnHints       []SpawnHint
	SpikeObs         []SpikeObs
	MaxSpeedCmPerSec float64
	SampleStepMs     int64
	StartMs          int64
	EndMs            int64
}

type Config struct {
	MaxSpeedCmPerSec         float64
	TeleportDistCm           float64
	MaxGapInterpolateMs      int64
	MaxHoldMs                int64
	WhiteRingPriorBonus      float64
	WhiteRingMismatchPenalty float64
	SlotProbWeight           float64
	VelocityWeight           float64
	ViewAngleWeight          float64
	UnassignedCost           float64
	ProcessNoisePosCm        float64
	ProcessNoiseVelCm        float64
	MeasNoisePosCm           float64
	SpawnHintBonus           float64
	AbilityDropBonus         float64
	SpikeCarrierBonus        float64
	DeathMaskMarginMs        int64
}

func DefaultConfig() Config {
	return Config{
		MaxSpeedCmPerSec:         850.0,
		TeleportDistCm:           600.0,
		MaxGapInterpolateMs:      1500,
		MaxHoldMs:                2000,
		WhiteRingPriorBonus:      8.0,
		WhiteRingMismatchPenalty: 12.0,
		SlotProbWeight:           1.5,
		VelocityWeight:           2.0,
		ViewAngleWeight:          1.5,
		UnassignedCost:           100.0,
		ProcessNoisePosCm:        40.0,
		ProcessNoiseVelCm:        300.0,
		MeasNoisePosCm:           25.0,
		SpawnHintBonus:           3.0,
		AbilityDropBonus:         2.0,
		SpikeCarrierBonus:        1.5,
	}
}

type SlotState struct {
	Slot         int
	TMs          int64
	Alive        bool
	Pos          Vec2
	Vel          Vec2
	HasView      bool
	ViewAngleRad float64
	Confidence   float64
	Source       Source
	ObsIndex     int
}

type AssignmentRecord struct {
	TMs      int64
	ObsIndex int
	Slot     int
	Cost     float64
}

type Diagnostics struct {
	TotalObservations    int
	AssignedObservations int
	MaskedByDeath        int
	SegmentBreaks        int
	WhiteRingBindings    int
}

type RoundOutput struct {
	Timestamps  []int64
	Tracks      [NumSlots][]SlotState
	Assignments []AssignmentRecord
	Diagnostics Diagnostics
}

func dist(a, b Vec2) float64 { return math.Hypot(a.X-b.X, a.Y-b.Y) }
func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
func wrapAngle(a float64) float64 {
	for a > math.Pi {
		a -= 2 * math.Pi
	}
	for a < -math.Pi {
		a += 2 * math.Pi
	}
	return a
}
func angleDiff(a, b float64) float64 { return wrapAngle(a - b) }
func effectiveQuality(q float64) float64 {
	if q <= 0 {
		return 1.0
	}
	return clamp(q, 0.05, 1.0)
}
func isDeadAt(deaths []DeathInterval, slot int, tMs, marginMs int64) bool {
	for _, d := range deaths {
		if d.Slot == slot && d.Contains(tMs, marginMs) {
			return true
		}
	}
	return false
}
