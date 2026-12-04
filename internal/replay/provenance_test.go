package replay

import (
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/library"
)

func TestInferProvenanceMatrix(t *testing.T) {
	// 1. Sparse RIB.GG riot event snapshot (match 1836 shape)
	ribSparse := `{
		"replayData": {
			"source": "riot",
			"map": "sunset",
			"agents": {"a1": "Sage", "a2": "Omen"},
			"roster": {"a1": {"name": "Yotaa", "team": "B"}, "a2": {"name": "Darker", "team": "A"}},
			"rounds": [{
				"roundNum": 1, "attackerTeam": "B", "winner": "B", "winType": "opponentEliminated", "durationMs": 90000,
				"events": [
					{"t": 15000, "type": "snapshot", "actorId": "a1", "pos": {"x": 100, "y": 200}, "viewVector": {"x": 0.7, "y": -0.7}},
					{"t": 45000, "type": "snapshot", "actorId": "a1", "pos": {"x": 500, "y": 400}, "viewVector": {"x": 0.3, "y": 0.9}}
				],
				"playerStates": {"a1": [{"t": 0, "alive": true, "health": 100}]}
			}]
		}
	}`
	bRIB, err := LoadV2T([]byte(ribSparse), library.SourceImported, nil)
	if err != nil {
		t.Fatalf("LoadV2T sparse rib failed: %v", err)
	}
	if bRIB.Provenance.Kind != ProvenanceRIB || bRIB.Provenance.BadgeLabel != "RIB" || bRIB.Provenance.ContinuousPos {
		t.Fatalf("unexpected RIB provenance: %+v", bRIB.Provenance)
	}
	if !strings.Contains(bRIB.Provenance.TooltipJP(), "イベント時点の座標のみ") {
		t.Fatalf("tooltip should explain sparse event snapshots: %q", bRIB.Provenance.TooltipJP())
	}

	// 2. Continuous VOD-only (6Hz)
	vodCont := `{
		"replayData": {
			"source": "vod",
			"map": "summit",
			"agents": {"a1": "Chamber"},
			"roster": {"a1": {"name": "Derke", "team": "A"}},
			"rounds": [{
				"roundNum": 5, "attackerTeam": "B", "winner": "A", "durationMs": 10000,
				"events": [
					{"t": 0, "type": "snapshot", "actorId": "a1", "pos": {"x": 0, "y": 0}, "viewVector": {"x": 1, "y": 0}},
					{"t": 200, "type": "snapshot", "actorId": "a1", "pos": {"x": 50, "y": 10}, "viewVector": {"x": 0.9, "y": 0.4}},
					{"t": 400, "type": "snapshot", "actorId": "a1", "pos": {"x": 100, "y": 20}, "viewVector": {"x": 0.8, "y": 0.6}},
					{"t": 600, "type": "snapshot", "actorId": "a1", "pos": {"x": 150, "y": 30}, "viewVector": {"x": 0.7, "y": 0.7}}
				]
			}]
		}
	}`
	bVOD, err := LoadV2T([]byte(vodCont), library.SourceV2T, nil)
	if err != nil {
		t.Fatalf("LoadV2T continuous vod failed: %v", err)
	}
	if bVOD.Provenance.Kind != ProvenanceVOD || !bVOD.Provenance.ContinuousPos || !bVOD.Provenance.HasFacing {
		t.Fatalf("unexpected VOD provenance: %+v", bVOD.Provenance)
	}
	if !strings.Contains(bVOD.Provenance.TooltipJP(), "連続座標") {
		t.Fatalf("tooltip should report continuous coords: %q", bVOD.Provenance.TooltipJP())
	}
}
