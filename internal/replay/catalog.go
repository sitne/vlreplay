package replay

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed actor_catalog.json
var actorCatalogJSON []byte

//go:embed map_doors.json
var mapDoorsCatalogJSON []byte

// ActorAbilityRule is one canonical UE actor class-path classification rule
// exported from vlrr's ability_catalog.py.
type ActorAbilityRule struct {
	Match        string         `json:"match"`
	Name         string         `json:"name"`
	Category     string         `json:"category"`
	Shape        string         `json:"shape"`
	Color        string         `json:"color"`
	RadiusCm     float64        `json:"radiusCm"`
	AbilitySlot  *string        `json:"abilitySlot"`
	IsPersistent bool           `json:"isPersistent"`
	LOSOccluded  bool           `json:"losOccluded"`
	SubtleRing   bool           `json:"subtleRing"`
	Meta         map[string]any `json:"meta,omitempty"`
}

// ActorCatalog holds the embedded UE actor classification table.
type ActorCatalog struct {
	Version          int                `json:"version"`
	IgnoreSubstrings []string           `json:"ignoreSubstrings"`
	ExactRules       []ActorAbilityRule `json:"exactRules"`
}

// KnownDoorSpec describes a permanent interactive map door and its switches
// exported from vlrr's map_doors.py.
type KnownDoorSpec struct {
	Kind         string    `json:"kind"`
	Name         string    `json:"name"`
	P1           []float64 `json:"p1"`
	P2           []float64 `json:"p2"`
	DefaultMaxHp *float64  `json:"defaultMaxHp"`
	Switches     []struct {
		ActorName string    `json:"actorName"`
		ID        string    `json:"id"`
		Label     string    `json:"label"`
		Pos       []float64 `json:"pos"`
	} `json:"switches"`
}

type mapDoorsCatalogFile struct {
	Version int                                 `json:"version"`
	Maps    map[string]map[string]KnownDoorSpec `json:"maps"`
}

var (
	embeddedActorCatalog ActorCatalog
	embeddedMapDoors     mapDoorsCatalogFile
)

func init() {
	if err := json.Unmarshal(actorCatalogJSON, &embeddedActorCatalog); err != nil {
		panic("decode embedded actor_catalog.json: " + err.Error())
	}
	if err := json.Unmarshal(mapDoorsCatalogJSON, &embeddedMapDoors); err != nil {
		panic("decode embedded map_doors.json: " + err.Error())
	}
}

// LookupActorAbility classifies a VALORANT UE actor class path using the
// canonical embedded actor catalog.
func LookupActorAbility(classPath string) (*ActorAbilityRule, bool) {
	if classPath == "" {
		return nil, false
	}
	for _, ign := range embeddedActorCatalog.IgnoreSubstrings {
		if strings.Contains(classPath, ign) {
			return nil, false
		}
	}
	for i := range embeddedActorCatalog.ExactRules {
		rule := &embeddedActorCatalog.ExactRules[i]
		if strings.Contains(classPath, rule.Match) {
			cp := *rule
			return &cp, true
		}
	}
	return nil, false
}

// KnownMapDoors returns the canonical door definitions for mapURL, if any.
func KnownMapDoors(mapURL string) map[string]KnownDoorSpec {
	if mapURL == "" {
		return nil
	}
	return embeddedMapDoors.Maps[mapURL]
}

func LookupAbilityByName(name string) (ActorAbilityRule, bool) {
	want := strings.ToLower(strings.TrimSpace(name))
	if want == "" {
		return ActorAbilityRule{}, false
	}
	var best ActorAbilityRule
	found := false
	for _, r := range embeddedActorCatalog.ExactRules {
		if !strings.EqualFold(strings.TrimSpace(r.Name), want) {
			continue
		}
		if !found || r.RadiusCm > best.RadiusCm || (r.RadiusCm == best.RadiusCm && r.LOSOccluded && !best.LOSOccluded) {
			best = r
			found = true
		}
	}
	return best, found
}

var agentSmokeAbilitySlug = map[string]string{
	"astra":     "nebula",
	"brimstone": "sky-smoke",
	"clove":     "ruse",
	"cypher":    "cyber-cage",
	"harbor":    "cove",
	"omen":      "dark-cover",
	"viper":     "poison-cloud",
}

func SmokeRadiusCmForAgent(agentSlug string) float64 {
	if slug, ok := agentSmokeAbilitySlug[normalizeMobilityAgentKey(agentSlug)]; ok {
		if d, ok := smokeDefaults[slug]; ok && d.radiusCm > 0 {
			return d.radiusCm
		}
	}
	if d, ok := smokeDefaults["smoke"]; ok && d.radiusCm > 0 {
		return d.radiusCm
	}
	return 410
}
