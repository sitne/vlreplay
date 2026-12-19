package solver

import (
	"math"
	"testing"
)

func TestCrossingIDSwapResistance(t *testing.T) {
	var obs []Observation
	for step := 0; step <= 6; step++ {
		tMs := int64(step * 100)
		// Slot 0 moves left->right (+x), Slot 1 moves right->left (-x), crossing at step 3.
		obs = append(obs,
			Observation{TMs: tMs, Pos: Vec2{X: float64(step * 40), Y: 0}, HasView: true, ViewAngleRad: 0, Quality: 1},
			Observation{TMs: tMs, Pos: Vec2{X: float64(240 - step*40), Y: 10}, HasView: true, ViewAngleRad: math.Pi, Quality: 1},
		)
	}
	obs[0].SlotProb[0] = 1.0
	obs[1].SlotProb[1] = 1.0

	out, err := Solve(RoundInput{Observations: obs}, DefaultConfig())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	last0 := out.Tracks[0][len(out.Tracks[0])-1]
	last1 := out.Tracks[1][len(out.Tracks[1])-1]
	if last0.Pos.X < 180 || last1.Pos.X > 60 {
		t.Fatalf("ID swap detected: slot0.X=%.1f slot1.X=%.1f", last0.Pos.X, last1.Pos.X)
	}
}

func TestDeathMaskingAndWhiteRingBinding(t *testing.T) {
	var p0, p1 [NumSlots]float64
	p0[0], p1[3] = 1.0, 1.0
	in := RoundInput{
		Observations: []Observation{
			{TMs: 0, Pos: Vec2{X: 0, Y: 0}, SlotProb: p0, Quality: 1},
			{TMs: 500, Pos: Vec2{X: 10, Y: 0}, SlotProb: p0, Quality: 1}, // after death
			{TMs: 500, Pos: Vec2{X: 500, Y: 500}, Ring: RingWhite, SlotProb: p1, Quality: 1},
		},
		DeathIntervals: []DeathInterval{{Slot: 0, StartMs: 200, EndMs: -1}},
		SpectatedHints: []SpectatedHint{{TMs: 500, Slot: 3, Confidence: 1.0}},
	}
	out, err := Solve(in, DefaultConfig())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if out.Diagnostics.WhiteRingBindings != 1 {
		t.Fatalf("expected 1 white ring binding, got %d", out.Diagnostics.WhiteRingBindings)
	}
	if out.Tracks[0][1].Alive {
		t.Fatalf("expected slot 0 dead at 500ms")
	}
	if out.Tracks[3][1].Source != SourceObserved {
		t.Fatalf("expected slot 3 observed at 500ms, got %s", out.Tracks[3][1].Source)
	}
}

func TestProvenanceLabelsAndOcclusionInterpolation(t *testing.T) {
	var p0 [NumSlots]float64
	p0[0] = 1.0
	in := RoundInput{
		Observations: []Observation{
			{TMs: 100, Pos: Vec2{X: 0, Y: 0}, SlotProb: p0, Quality: 1},
			{TMs: 300, Pos: Vec2{X: 100, Y: 0}, SlotProb: p0, Quality: 1},
		},
		SpawnHints:   []SpawnHint{{Slot: 2, TMs: 100, Pos: Vec2{X: 900, Y: 900}, Confidence: 0.5}},
		SampleStepMs: 100,
		StartMs:      100,
		EndMs:        500,
	}
	out, err := Solve(in, DefaultConfig())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if out.Tracks[0][0].Source != SourceObserved || out.Tracks[0][1].Source != SourceOccludedInterpolated || out.Tracks[0][3].Source != SourceHeld {
		t.Fatalf("unexpected provenance sequence: %s, %s, %s", out.Tracks[0][0].Source, out.Tracks[0][1].Source, out.Tracks[0][3].Source)
	}
	if out.Tracks[2][0].Source != SourceInferredFromHUD {
		t.Fatalf("expected SourceInferredFromHUD for slot 2, got %s", out.Tracks[2][0].Source)
	}
}
