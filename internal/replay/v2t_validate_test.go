package replay

// Tests for the v2t adapter's recoverable warnings: the pieces of a VOD
// document it cannot draw (unknown event types, out-of-roster actors), and
// degenerate documents whose keys may have been renamed.

import (
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/library"
)

func TestLoadV2TWarnings(t *testing.T) {
	doc := `{"replayData":{"map":"unknown_map","agents":{},"roster":{"1":{"name":"a","team":"A"}},
		"rounds":[
			{"roundNum":1,"attackerTeam":"A","durationMs":10000,"events":[
				{"t":100,"type":"ability","actorId":"1"},
				{"t":200,"type":"mystery","actorId":"99"},
				{"t":300,"type":"kill","actorId":"1","targetId":"77"}
			]},
			{"roundNum":2,"attackerTeam":"A","durationMs":10000}
		]}}`
	bundle, err := LoadV2T([]byte(doc), library.SourceImported, mockAssets())
	if err != nil {
		t.Fatalf("LoadV2T: %v", err)
	}
	joined := strings.Join(bundle.Warnings, "\n")
	for _, want := range []string{
		`map "unknown_map" is not in the asset metadata`,
		"events have a type the adapter does not draw",
		"ability x1",
		"mystery x1",
		"events reference an actor that is not in the roster",
		"v2t roster has 1 entries, want 10",
		"1 of 2 rounds have no events",
		"2 of 2 rounds have no playerStates",
		"bundle has 1 players, want 10",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings do not mention %q:\n%s", want, joined)
		}
	}
	// The bundle is still usable: a frame can be computed for every round.
	for i := range bundle.Rounds {
		mid := (bundle.Rounds[i].ResetMs + bundle.Rounds[i].EndMs) / 2
		if state := bundle.FrameStateAt(mid); state == nil {
			t.Fatalf("nil frame state in round %d", i)
		}
	}
}

func TestLoadV2TDegenerateDocumentWarnings(t *testing.T) {
	// No map slug, an empty roster and no events: the keys may have been
	// renamed, which used to draw an empty map without a word.
	doc := `{"replayData":{"roster":{},"rounds":[{"roundNum":1,"attackerTeam":"A","durationMs":5000}]}}`
	bundle, err := LoadV2T([]byte(doc), library.SourceImported, nil)
	if err != nil {
		t.Fatalf("LoadV2T: %v", err)
	}
	joined := strings.Join(bundle.Warnings, "\n")
	for _, want := range []string{
		"v2t document has no map slug",
		"v2t document has no roster",
		"no events in any of its 1 rounds",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings do not mention %q:\n%s", want, joined)
		}
	}
	if len(bundle.Rounds) != 1 || bundle.Rounds[0].EndMs != 5000 {
		t.Errorf("rounds = %+v, want one round ending at 5000", bundle.Rounds)
	}
}

// TestLoadV2TNonPositiveDurationWarns checks the round-length floor records why
// it was used.
func TestLoadV2TNonPositiveDurationWarns(t *testing.T) {
	doc := `{"replayData":{"map":"lotus","roster":{"1":{"name":"a","team":"A"}},
		"rounds":[{"roundNum":1,"attackerTeam":"A","durationMs":-5000,
			"playerStates":{"1":[{"t":0,"alive":true}]}}]}}`
	bundle, err := LoadV2T([]byte(doc), library.SourceImported, nil)
	if err != nil {
		t.Fatalf("LoadV2T: %v", err)
	}
	if bundle.Rounds[0].EndMs != 2000 {
		t.Errorf("endMs = %d, want the 2000 ms floor", bundle.Rounds[0].EndMs)
	}
	joined := strings.Join(bundle.Warnings, "\n")
	if !strings.Contains(joined, "durationMs -5000 is not positive") {
		t.Errorf("warnings = %v, want a non-positive duration warning", bundle.Warnings)
	}
}

// TestV2TClockBehaviourUnchanged pins the adapter's clock values for a
// synthetic document with the standard timings: the live round counts down
// from 1:40 and the spike from 0:45, as stateAtTime.ts does.
func TestV2TClockBehaviourUnchanged(t *testing.T) {
	doc := `{"replayData":{"map":"lotus","agents":{},"roster":{"1":{"name":"a","team":"A"}},
		"rounds":[{"roundNum":1,"attackerTeam":"A","durationMs":60000,"freezetimeEndT":3000,
			"events":[{"t":50000,"type":"plant","actorId":"1","pos":{"x":100,"y":200}}],
			"playerStates":{"1":[{"t":0,"alive":true,"health":100}]}}]}}`
	bundle, err := LoadV2T([]byte(doc), library.SourceImported, nil)
	if err != nil {
		t.Fatalf("LoadV2T: %v", err)
	}
	round := bundle.Rounds[0]
	if got := round.PhaseAt(float64(round.BuyEndMs)); got.Phase != PhaseLive || got.Clock != "1:40" {
		t.Errorf("live start = %s %q, want live 1:40", got.Phase, got.Clock)
	}
	if got := round.PhaseAt(float64(round.BuyEndMs) + 40_000); got.Clock != "1:00" {
		t.Errorf("live mid = %q, want 1:00", got.Clock)
	}
	if round.PlantMs == nil || *round.PlantMs != 50_000 {
		t.Fatalf("plantMs = %v, want 50000", round.PlantMs)
	}
	if got := round.PhaseAt(50_000); got.Phase != PhasePlanted || got.Clock != "0:45" {
		t.Errorf("planted = %s %q, want planted 0:45", got.Phase, got.Clock)
	}
	if got := round.PhaseAt(50_000 + 20_000); got.Clock != "0:25" {
		t.Errorf("planted after 20 s = %q, want 0:25", got.Clock)
	}
}
