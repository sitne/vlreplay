package replay

import (
	"encoding/json"
	"testing"
)

func TestCanonicalActorAndDoorCatalogs(t *testing.T) {
	if len(embeddedActorCatalog.ExactRules) < 50 {
		t.Fatalf("expected >= 50 actor rules, got %d", len(embeddedActorCatalog.ExactRules))
	}
	if rule, ok := LookupActorAbility("/Game/Characters/Cashew/Pawn_Cashew_4_Spider_LockOn"); !ok || rule.Name != "Stealth Drone" {
		t.Fatalf("LookupActorAbility(Stealth Drone) = (%+v, %v)", rule, ok)
	}
	if _, ok := LookupActorAbility("/Game/Weapons/Gun_Vandal_C"); ok {
		t.Fatalf("ignored Gun_ class should not match actor ability")
	}
	lotusDoors := KnownMapDoors("/Game/Maps/Jam/Jam")
	if len(lotusDoors) < 2 {
		t.Fatalf("expected Lotus doors in map_doors.json, got %d", len(lotusDoors))
	}
}

func TestV2TFullAnalyticsAndTimingContract(t *testing.T) {
	rawAnalytics := []byte(`{
		"map": "lotus",
		"nRounds": 1,
		"teams": {"A": "SRG"},
		"players": [{"id": "p1"}],
		"zones": [{"name": "A Main"}],
		"rounds": [{
			"roundNum": 1,
			"attackerTeam": "A",
			"rotations": [{"from": "A", "to": "C"}],
			"openingShapes": [{"tag": "default"}],
			"utilities": [{"slug": "dark-cover"}],
			"kills": [{"t": 12000}],
			"tradeability": {"rate": 0.5},
			"decisions": [{"kind": "retake"}],
			"featureVector": [0.1, 0.2, 0.3]
		}]
	}`)
	var doc AnalyticsDocument
	if err := json.Unmarshal(rawAnalytics, &doc); err != nil {
		t.Fatalf("unmarshal analytics: %v", err)
	}
	if len(doc.Rounds) != 1 || len(doc.Zones) == 0 || len(doc.Rounds[0].Rotations) == 0 ||
		len(doc.Rounds[0].OpeningShapes) == 0 || len(doc.Rounds[0].Tradeability) == 0 ||
		len(doc.Rounds[0].Decisions) == 0 || len(doc.Rounds[0].FeatureVector) != 3 {
		t.Fatalf("analytics extended fields not preserved: %+v", doc)
	}

	rawTiming := []byte(`{
		"video": "match.mp4",
		"rounds": {"1": {"roundT0Sec": 10, "startSec": 10, "buyEndSec": 40, "endSec": 120}},
		"segments": [{"startSec": 10, "endSec": 120}],
		"transform": {"offsetSec": 0.5}
	}`)
	var td TimingDocument
	if err := json.Unmarshal(rawTiming, &td); err != nil {
		t.Fatalf("unmarshal timing: %v", err)
	}
	if len(td.Segments) == 0 || len(td.Transform) == 0 {
		t.Fatalf("timing extended fields not preserved: %+v", td)
	}
}
