package replay

import (
	_ "embed"
	"encoding/json"
	"math"
	"strings"
	"sync"
)

//go:embed mobility.json
var mobilityJSON []byte

// MobilitySpec holds movement speeds, per-agent ability envelopes
// (range/cast/charge requirements), revive capability, and map links such as
// Bind teleporters, all in real VALORANT world units.
type MobilitySpec struct {
	Version           int                          `json:"version"`
	BaseSpeedCmPerSec BaseSpeedSpec                `json:"baseSpeedCmPerSec"`
	TrackerMarginCm   float64                      `json:"trackerMarginCm"`
	Agents            map[string]AgentMobilitySpec `json:"agents"`
	MapLinks          map[string][]MapSpatialLink  `json:"mapLinks"`
}

type BaseSpeedSpec struct {
	KnifeRun float64 `json:"knifeRun"`
	RifleRun float64 `json:"rifleRun"`
	Walk     float64 `json:"walk"`
	Crouch   float64 `json:"crouch"`
}

type AgentMobilitySpec struct {
	Revive    bool                  `json:"revive,omitempty"`
	Abilities []MobilityAbilitySpec `json:"abilities"`
}

type MobilityAbilitySpec struct {
	ID               string  `json:"id"`
	Slot             string  `json:"slot"`
	MaxRangeCm       float64 `json:"maxRangeCm,omitempty"`
	MaxSpeedCmPerSec float64 `json:"maxSpeedCmPerSec,omitempty"`
	CastMs           int64   `json:"castMs,omitempty"`
	CooldownMs       int64   `json:"cooldownMs,omitempty"`
	MaxPerRound      int     `json:"maxPerRound,omitempty"`
	Teleport         bool    `json:"teleport,omitempty"`
	RequiresCharge   bool    `json:"requiresCharge,omitempty"`
	RequiresUlt      bool    `json:"requiresUlt,omitempty"`
	Global           bool    `json:"global,omitempty"`
	Revive           bool    `json:"revive,omitempty"`
}

type MapSpatialLink struct {
	Name        string     `json:"name"`
	FromCm      [2]float64 `json:"fromCm"`
	ToCm        [2]float64 `json:"toCm"`
	ToleranceCm float64    `json:"toleranceCm"`
}

// MoveCheckInput describes a candidate step between two world-cm positions.
type MoveCheckInput struct {
	AgentName   string
	MapSlug     string
	FromCm      [2]float64
	ToCm        [2]float64
	DtMs        int64
	ChargeSpent bool // true if HUD/state observed an ability charge drop near this step
	UltSpent    bool // true if HUD/state observed ultimate consumption near this step
}

// MoveCheckResult reports whether a step is plausible and which rule matched.
type MoveCheckResult struct {
	Plausible   bool
	DistanceCm  float64
	MaxAllowCm  float64
	Reason      string
	IsTeleport  bool
	AbilityID   string
	CooldownMs  int64
	MaxPerRound int
}

var (
	mobilityOnce sync.Once
	mobilityData MobilitySpec
)

// DefaultMobilitySpec returns the embedded physical movement & mobility spec.
func DefaultMobilitySpec() MobilitySpec {
	mobilityOnce.Do(func() {
		if err := json.Unmarshal(mobilityJSON, &mobilityData); err != nil {
			panic("replay: invalid embedded mobility.json: " + err.Error())
		}
	})
	return mobilityData
}

// CheckPhysicalMove evaluates whether moving from FromCm to ToCm in DtMs is
// physically plausible under VALORANT's movement speed, map links (e.g. Bind
// teleporters), and the agent's mobility abilities gated by charge/ult usage.
func CheckPhysicalMove(spec MobilitySpec, in MoveCheckInput) MoveCheckResult {
	return checkPhysicalMove(spec, in, true, false)
}

// CheckPhysicalMoveEnvelope evaluates deterministic physical feasibility for VOD
// trajectories where HUD ability-charge/ult telemetry is not directly observed.
func CheckPhysicalMoveEnvelope(spec MobilitySpec, in MoveCheckInput, allowTeamSpeedBuff bool) MoveCheckResult {
	return checkPhysicalMove(spec, in, false, allowTeamSpeedBuff)
}

func checkPhysicalMove(spec MobilitySpec, in MoveCheckInput, requireTelemetry, allowTeamSpeedBuff bool) MoveCheckResult {
	dist := math.Hypot(in.ToCm[0]-in.FromCm[0], in.ToCm[1]-in.FromCm[1])
	dtSec := math.Max(0.05, float64(in.DtMs)/1000.0)
	baseSpeed := spec.BaseSpeedCmPerSec.KnifeRun
	if allowTeamSpeedBuff {
		baseSpeed *= 1.15
	}
	baseMax := baseSpeed*dtSec + spec.TrackerMarginCm

	if dist <= baseMax {
		return MoveCheckResult{
			Plausible:  true,
			DistanceCm: dist,
			MaxAllowCm: baseMax,
			Reason:     "base",
		}
	}

	mapKey := normalizeMobilityMapKey(in.MapSlug)
	for _, link := range spec.MapLinks[mapKey] {
		dFrom := math.Hypot(in.FromCm[0]-link.FromCm[0], in.FromCm[1]-link.FromCm[1])
		dTo := math.Hypot(in.ToCm[0]-link.ToCm[0], in.ToCm[1]-link.ToCm[1])
		if dFrom <= link.ToleranceCm && dTo <= link.ToleranceCm {
			return MoveCheckResult{
				Plausible:  true,
				DistanceCm: dist,
				MaxAllowCm: dist,
				Reason:     "map-link:" + link.Name,
				IsTeleport: true,
				AbilityID:  link.Name,
			}
		}
	}

	agentKey := normalizeMobilityAgentKey(in.AgentName)
	bestAllow := baseMax
	var matched *MoveCheckResult
	if am, ok := spec.Agents[agentKey]; ok {
		for _, ab := range am.Abilities {
			if requireTelemetry {
				if ab.RequiresUlt && !in.UltSpent {
					continue
				}
				if ab.RequiresCharge && !in.ChargeSpent {
					continue
				}
			}
			allow := baseMax
			if ab.Global {
				allow = math.Inf(1)
			} else {
				if ab.MaxSpeedCmPerSec > 0 {
					allow = math.Max(allow, ab.MaxSpeedCmPerSec*dtSec+spec.TrackerMarginCm)
				}
				if ab.MaxRangeCm > 0 {
					walkDt := dtSec
					if ab.Teleport && ab.CastMs > 0 {
						walkDt = math.Max(0, dtSec-float64(ab.CastMs)/1000.0)
					}
					allow = math.Max(allow, ab.MaxRangeCm+baseSpeed*walkDt+spec.TrackerMarginCm)
				}
			}
			if !math.IsInf(allow, 1) && allow > bestAllow {
				bestAllow = allow
			}
			if dist <= allow {
				cand := MoveCheckResult{
					Plausible:   true,
					DistanceCm:  dist,
					MaxAllowCm:  allow,
					Reason:      "ability:" + ab.ID,
					IsTeleport:  ab.Teleport,
					AbilityID:   ab.ID,
					CooldownMs:  ab.CooldownMs,
					MaxPerRound: ab.MaxPerRound,
				}
				if matched == nil || cand.MaxAllowCm < matched.MaxAllowCm {
					c := cand
					matched = &c
				}
			}
		}
	}
	if matched != nil {
		return *matched
	}

	return MoveCheckResult{
		Plausible:  false,
		DistanceCm: dist,
		MaxAllowCm: bestAllow,
		Reason:     "implausible",
	}
}

var agentDevNameToSlug = map[string]string{
	"rift":         "astra",
	"breach":       "breach",
	"sarge":        "brimstone",
	"deadeye":      "chamber",
	"smonk":        "clove",
	"gumshoe":      "cypher",
	"cable":        "deadlock",
	"bountyhunter": "fade",
	"aggrobot":     "gekko",
	"mage":         "harbor",
	"paprika":      "hush",
	"sequoia":      "iso",
	"wushu":        "jett",
	"grenadier":    "kayo",
	"kay/o":        "kayo",
	"killjoy":      "killjoy",
	"iris":         "miks",
	"sprinter":     "neon",
	"wraith":       "omen",
	"phoenix":      "phoenix",
	"clay":         "raze",
	"vampire":      "reyna",
	"thorne":       "sage",
	"guide":        "skye",
	"hunter":       "sova",
	"cashew":       "tejo",
	"pine":         "veto",
	"pandemic":     "viper",
	"nox":          "vyse",
	"terra":        "waylay",
	"stealth":      "yoru",
}

func normalizeMobilityAgentKey(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.Index(s, " ("); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	if canonical, ok := agentDevNameToSlug[s]; ok {
		return canonical
	}
	return s
}

func normalizeMobilityMapKey(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.LastIndex(s, "/"); idx >= 0 {
		s = s[idx+1:]
	}
	if s == "duality" {
		return "bind"
	}
	return s
}

func AgentHasMobility(spec MobilitySpec, agentName string) bool {
	am, ok := spec.Agents[normalizeMobilityAgentKey(agentName)]
	return ok && len(am.Abilities) > 0
}

func AgentHasTeleport(spec MobilitySpec, agentName string) bool {
	am, ok := spec.Agents[normalizeMobilityAgentKey(agentName)]
	if !ok {
		return false
	}
	for _, ab := range am.Abilities {
		if ab.Teleport {
			return true
		}
	}
	return false
}

func AgentMaxNormalSpeedCmPerSec(spec MobilitySpec, agentName string, allowTeamSpeedBuff bool) float64 {
	speed := spec.BaseSpeedCmPerSec.KnifeRun
	if allowTeamSpeedBuff {
		speed *= 1.15
	}
	if am, ok := spec.Agents[normalizeMobilityAgentKey(agentName)]; ok {
		for _, ab := range am.Abilities {
			if !ab.Teleport && !ab.RequiresUlt && ab.MaxSpeedCmPerSec > speed {
				speed = ab.MaxSpeedCmPerSec
			}
		}
	}
	return speed
}

func TeamHasSpeedBuffAgent(agents []string) bool {
	for _, a := range agents {
		if normalizeMobilityAgentKey(a) == "brimstone" {
			return true
		}
	}
	return false
}

// TeamHasReviveAgent reports whether any agent can revive, as mobility.json
// declares it.
func TeamHasReviveAgent(agents []string) bool {
	return teamHasReviveAgent(DefaultMobilitySpec(), agents)
}

func teamHasReviveAgent(spec MobilitySpec, agents []string) bool {
	for _, a := range agents {
		am, ok := spec.Agents[normalizeMobilityAgentKey(a)]
		if !ok {
			continue
		}
		if am.Revive {
			return true
		}
		for _, ab := range am.Abilities {
			if ab.Revive {
				return true
			}
		}
	}
	return false
}
