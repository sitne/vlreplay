// Package replay reads replay data for the native viewer.
//
// It supports both replay formats of the unified library:
//
//   - vlrr: a replay.json that already has the unified ReplayBundle shape
//     documented in src/types/replay.ts, with per-round binary movement files
//     beside it (LoadVLRR, then SetDir and PoseAt).
//   - v2t: a VOD ReplayDocument ({"replayData": {...}}) that this package
//     adapts into the same ReplayBundle shape (LoadV2T), reading poses from the
//     per-round "snapshot" event tracks the document carries.
//
// Load dispatches on the payload shape, and FrameStateAt computes the same
// per-frame state as computeFrameState in src/lib/stateAtTime.ts for both.
//
// A payload this package cannot trust fails the load instead of drawing an
// empty map: an unknown bundle version yields UnsupportedBundleVersionError and a
// round with unusable timings yields an error wrapping ErrInvalidReplay (see
// validate.go). Anomalies a replay can still be drawn with, such as an unknown
// event type or a non-monotonic timeline, are recorded in Bundle.Warnings.
// Game-rule clock durations are derived from the bundle's own round timings
// where they are conclusive (see rules.go), so a replay produced after a rule
// change counts down correctly.
package replay

import (
	"sync"

	"github.com/sitne/vlreplay/internal/library"
)

// Pose is one player's sampled position and orientation at a moment, in
// VALORANT world centimetres and yaw degrees, as src/lib/movementStore.ts
// reports it.
type Pose struct {
	X   float64 `json:"x"`
	Y   float64 `json:"y"`
	Z   float64 `json:"z"`
	Yaw float64 `json:"yaw"`
	// Valid is false where the pose source has no sample for the player:
	// before a round's first frames, after death (the movement stream freezes
	// their last position), or when the round's data could not be read.
	Valid     bool `json:"valid"`
	Crouching bool `json:"crouching"`
	Falling   bool `json:"falling"`
}

// Player mirrors ReplayPlayer in src/types/replay.ts for the fields the
// viewer needs.
type Player struct {
	Subject            string `json:"subject"`
	AgentUUID          string `json:"agentUuid"`
	AgentName          string `json:"agentName"`
	DeveloperName      string `json:"developerName"`
	StartTeam          string `json:"startTeam"` // "defender" or "attacker"
	RawTeam            string `json:"rawTeam"`   // "Blue" or "Red"
	CharacterNetGUID   *int64 `json:"characterNetGuid"`
	PlayerStateNetGUID *int64 `json:"playerStateNetGuid"`
	Slot               int    `json:"slot"`
}

// Round mirrors ReplayRound in src/types/replay.ts for the fields the viewer
// needs. Times are milliseconds on the replay's global timeline.
type Round struct {
	Index              int       `json:"index"`
	RoundNumber        int       `json:"roundNumber"`
	ResetMs            int64     `json:"resetMs"`
	StartMs            int64     `json:"startMs"`
	BuyEndMs           int64     `json:"buyEndMs"`
	PostRoundMs        *int64    `json:"postRoundMs"`
	EndMs              int64     `json:"endMs"`
	SideSwitch         bool      `json:"sideSwitch"`
	AttackerStartTeam  string    `json:"attackerStartTeam"`
	PlantMs            *int64    `json:"plantMs"`
	DefuseMs           *int64    `json:"defuseMs"`
	ExplodeMs          *int64    `json:"explodeMs"`
	PlantSite          *string   `json:"plantSite"`
	PlantPos           []float64 `json:"plantPos"`
	WinningSide        *string   `json:"winningSide"`
	Result             *string   `json:"result"`
	ScoreDefenderStart int       `json:"scoreDefenderStart"`
	ScoreAttackerStart int       `json:"scoreAttackerStart"`
	MovementFile       string    `json:"movementFile"`

	// spikeTimerMs and roundTimerMs are the game-rule clock durations
	// Bundle.resolveRules resolved for this round from the bundle's own event
	// timings (see rules.go). They are not part of the ReplayBundle JSON shape.
	// Zero means "use the built-in defaults" (DefaultSpikeMs, DefaultRoundMs),
	// which is what a Round built by hand gets; it is also what the rules
	// resolve to for every real bundle, where the observed timings agree with
	// the defaults within a game tick.
	spikeTimerMs int64
	roundTimerMs int64
}

// Bundle is a replay in the unified ReplayBundle shape of
// src/types/replay.ts.
//
// A vlrr bundle decodes straight from replay.json. A v2t document is adapted
// into one by LoadV2T: it fills the same fields plus the hidden pose tracks
// built from its snapshot events.
//
// Dir is the bundle directory, which for vlrr holds the round movement
// binaries named by Round.MovementFile; LoadVLRR and Load leave it empty and
// the caller sets it with SetDir. PoseAt reads those binaries lazily through a
// small cache. v2t bundles keep their poses in memory and ignore Dir.
type Bundle struct {
	Version            int      `json:"version"`
	ReplayID           string   `json:"replayId"`
	MatchID            string   `json:"matchId"`
	Branch             string   `json:"branch"`
	MapURL             string   `json:"mapUrl"`
	SourceVODURL       string   `json:"sourceVodUrl,omitempty"`
	SourceVODFile      string   `json:"sourceVodFile,omitempty"`
	SourceVODProxyFile string   `json:"sourceVodProxyFile,omitempty"`
	SourceVODStartSec  float64  `json:"sourceVodStartSec,omitempty"`
	DurationMs         int64    `json:"durationMs"`
	TimestampUTC       string   `json:"timestampUtc"`
	Players            []Player `json:"players"`
	Rounds             []Round  `json:"rounds"`

	Kills                 []KillEvent            `json:"kills"`
	Damages               []DamageEvent          `json:"damages"`
	Shots                 []ShotEvent            `json:"shots"`
	HpTimeline            []HpSnapshot           `json:"hpTimeline"`
	WeaponTimeline        []WeaponChange         `json:"weaponTimeline"`
	AmmoTimeline          []AmmoChange           `json:"ammoTimeline"`
	EconomyTimeline       []EconomyChange        `json:"economyTimeline"`
	AbilityChargeTimeline []AbilityChargeChange  `json:"abilityChargeTimeline,omitempty"`
	Abilities             []AbilityInstance      `json:"abilities"`
	GroundVolumes         []GroundVolumeInstance `json:"groundVolumes"`
	StatusEffects         []StatusEffectInterval `json:"statusEffects"`
	MapDoors              []MapDoor              `json:"mapDoors,omitempty"`
	Spike                 SpikeTimeline          `json:"spike"`

	// Source is the library source this bundle was loaded as ("v2t", "vlrr" or
	// "imported"). It is not part of the ReplayBundle JSON shape; the WebView
	// keeps it beside the bundle the same way.
	Source library.ReplaySource `json:"-"`
	// Provenance describes the actual underlying source engine & fidelity
	// (VRF vs RIB+VOD vs VLR+VOD vs RIB snapshot vs VOD-only).
	Provenance SourceProvenance `json:"-"`
	// DefaultCustomNames maps player subjects to their display names from the
	// source roster (e.g. v2t or VLR+VOD), as adaptV2tReplay's
	// extras.defaultCustomNames does. Empty for raw vrf bundles.
	DefaultCustomNames map[string]string `json:"defaultCustomNames,omitempty"`

	// Warnings lists recoverable anomalies the loaders found: data they could
	// read, but that does not match the shape the package expects (an unknown
	// v2t event type, a non-finite timestamp, a round whose buy phase runs past
	// its end, ...). The replay still loads and draws; a caller that shows the
	// bundle should surface these so a silently wrong picture becomes visible.
	// It is not part of the ReplayBundle JSON shape.
	Warnings []string `json:"-"`

	Dir string `json:"-"`

	mu            sync.Mutex
	movements     map[int]*movement
	movementOrder []int

	// poseTracks holds the per-round snapshot tracks of a v2t document, indexed
	// by round. It is nil for vlrr bundles, which sample their binaries.
	poseTracks []roundPoseTracks

	// rules holds the game-rule clocks resolveRules inferred from the round
	// timings at load time. The zero value (a bundle built by hand) means the
	// built-in defaults; Rules() reports the resolved values either way.
	rules GameRules

	indexOnce sync.Once
	index     *stateIndex
}

// GetWarnings returns a snapshot of the bundle's warnings.
func (b *Bundle) GetWarnings() []string {
	if b == nil || len(b.Warnings) == 0 {
		return nil
	}
	out := make([]string, len(b.Warnings))
	copy(out, b.Warnings)
	return out
}
