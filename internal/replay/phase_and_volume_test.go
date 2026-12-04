package replay

import (
	"testing"
)

// TestPlantedRoundReachesPostPhase pins the phase order for a round with a real
// post-round window: a planted round whose data carries no defuse or explode
// time used to stay in PhasePlanted forever, counting the spike down past the
// post phase while the score had already been decided.
func TestPlantedRoundReachesPostPhase(t *testing.T) {
	plant := int64(30_000)
	post := int64(80_000)
	r := &Round{
		Index: 0, RoundNumber: 0,
		ResetMs: 0, StartMs: 0, BuyEndMs: 10_000, EndMs: 100_000,
		PostRoundMs: &post, PlantMs: &plant,
	}
	// Just before the post window the spike is still ticking.
	if got := r.PhaseAt(79_999).Phase; got != PhasePlanted {
		t.Errorf("phase at 79999 = %q, want planted", got)
	}
	if info := r.PhaseAt(80_000); info.Phase != PhasePost || info.Clock != "0:00" {
		t.Errorf("phase at 80000 = %q %q, want post 0:00", info.Phase, info.Clock)
	}
	if got := r.PhaseAt(95_000).Phase; got != PhasePost {
		t.Errorf("phase at 95000 = %q, want post", got)
	}
}

// TestPlantedRoundWithoutPostWindowKeepsCounting pins the v2t adapter's shape:
// postRoundMs equal to the document length is not a post phase, so the spike
// keeps counting down (the adapter's clock behaviour is pinned by
// TestV2TClockBehaviourUnchanged).
func TestPlantedRoundWithoutPostWindowKeepsCounting(t *testing.T) {
	plant := int64(50_000)
	end := int64(60_000)
	r := &Round{
		Index: 0, RoundNumber: 0,
		ResetMs: 0, StartMs: 0, BuyEndMs: 3_000, EndMs: end,
		PostRoundMs: &end, PlantMs: &plant,
	}
	if got := r.PhaseAt(70_000).Phase; got != PhasePlanted {
		t.Errorf("phase at 70000 = %q, want planted (no post window)", got)
	}
}

// TestGroundVolumeStopsAtItsRound pins the round guard: a volume with no
// closeMs used to be painted in every later round.
func TestGroundVolumeStopsAtItsRound(t *testing.T) {
	b := &Bundle{
		Version: BundleVersion,
		Rounds: []Round{
			{Index: 0, RoundNumber: 0, ResetMs: 0, StartMs: 0, BuyEndMs: 10_000, EndMs: 50_000},
			{Index: 1, RoundNumber: 1, ResetMs: 50_000, StartMs: 50_000, BuyEndMs: 60_000, EndMs: 100_000},
		},
		Players: make([]Player, 10),
		GroundVolumes: []GroundVolumeInstance{{
			ID: "v", Round: 0, ClassPath: "v2t/molly", Name: "Molly", Category: CategoryMolly,
			SpawnMs: 20_000,
			Snapshots: []GroundVolumeSnapshot{{
				T:        20_000,
				Polygons: [][][]float64{{{0, 0}, {1, 0}, {1, 1}}},
			}},
		}},
	}
	b.normalize()
	if got := b.FrameStateAt(30_000); len(got.ActiveGroundVolumes) != 1 {
		t.Errorf("round 0 has %d volumes, want 1", len(got.ActiveGroundVolumes))
	}
	if got := b.FrameStateAt(70_000); len(got.ActiveGroundVolumes) != 0 {
		t.Errorf("round 1 still paints round 0's volume (%d)", len(got.ActiveGroundVolumes))
	}
}
