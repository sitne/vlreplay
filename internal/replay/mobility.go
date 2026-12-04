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

// MobilitySpec holds physical movement speeds (cm/s), per-agent mobility
// ability envelopes (range/cast/charge requirements), and map-specific spatial
// links (such as Bind teleporters) used to validate tracked trajectories in
// real VALORANT world units rather than arbitrary pixel thresholds.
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
	Abilities []MobilityAbilitySpec `json:"abilities"`
}

type MobilityAbilitySpec struct {
	ID               string  `json:"id"`
	Slot             string  `json:"slot"`
	MaxRangeCm       float64 `json:"maxRangeCm,omitempty"`
	MaxSpeedCmPerSec float64 `json:"maxSpeedCmPerSec,omitempty"`
	CastMs           int64   `json:"castMs,omitempty"`
	RequiresCharge   bool    `json:"requiresCharge,omitempty"`
	RequiresUlt      bool    `json:"requiresUlt,omitempty"`
	Global           bool    `json:"global,omitempty"`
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

// MoveCheckResult reports whether a step is physically plausible and which
// rule justified it ("base", "map-link:<name>", "ability:<id>", or "implausible").
type MoveCheckResult struct {
	Plausible  bool
	DistanceCm float64
	MaxAllowCm float64
	Reason     string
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
	dist := math.Hypot(in.ToCm[0]-in.FromCm[0], in.ToCm[1]-in.FromCm[1])
	dtSec := math.Max(0.05, float64(in.DtMs)/1000.0)
	baseMax := spec.BaseSpeedCmPerSec.KnifeRun*dtSec + spec.TrackerMarginCm

	if dist <= baseMax {
		return MoveCheckResult{
			Plausible:  true,
			DistanceCm: dist,
			MaxAllowCm: baseMax,
			Reason:     "base",
		}
	}

	// Check fixed map spatial links (e.g. Bind one-way teleporters).
	mapKey := strings.ToLower(strings.TrimSpace(in.MapSlug))
	for _, link := range spec.MapLinks[mapKey] {
		dFrom := math.Hypot(in.FromCm[0]-link.FromCm[0], in.FromCm[1]-link.FromCm[1])
		dTo := math.Hypot(in.ToCm[0]-link.ToCm[0], in.ToCm[1]-link.ToCm[1])
		if dFrom <= link.ToleranceCm && dTo <= link.ToleranceCm {
			return MoveCheckResult{
				Plausible:  true,
				DistanceCm: dist,
				MaxAllowCm: dist,
				Reason:     "map-link:" + link.Name,
			}
		}
	}

	// Check agent-specific mobility abilities (respecting charge & ult gates).
	agentKey := strings.ToLower(strings.TrimSpace(in.AgentName))
	bestAllow := baseMax
	if am, ok := spec.Agents[agentKey]; ok {
		for _, ab := range am.Abilities {
			if ab.RequiresUlt && !in.UltSpent {
				continue
			}
			if ab.RequiresCharge && !in.ChargeSpent {
				continue
			}
			if ab.Global {
				return MoveCheckResult{
					Plausible:  true,
					DistanceCm: dist,
					MaxAllowCm: math.Inf(1),
					Reason:     "ability:" + ab.ID,
				}
			}
			allow := baseMax
			if ab.MaxSpeedCmPerSec > 0 {
				allow = math.Max(allow, ab.MaxSpeedCmPerSec*dtSec+spec.TrackerMarginCm)
			}
			if ab.MaxRangeCm > 0 {
				allow = math.Max(allow, ab.MaxRangeCm+baseMax)
			}
			if allow > bestAllow {
				bestAllow = allow
			}
			if dist <= allow {
				return MoveCheckResult{
					Plausible:  true,
					DistanceCm: dist,
					MaxAllowCm: allow,
					Reason:     "ability:" + ab.ID,
				}
			}
		}
	}

	return MoveCheckResult{
		Plausible:  false,
		DistanceCm: dist,
		MaxAllowCm: bestAllow,
		Reason:     "implausible",
	}
}
