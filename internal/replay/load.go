package replay

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/library"
)

// ErrUnsupportedReplay reports a JSON payload that is neither a vlrr
// ReplayBundle nor a v2t ReplayDocument.
var ErrUnsupportedReplay = errors.New("unsupported replay JSON: neither a vlrr ReplayBundle nor a v2t ReplayDocument")

// LoadVLRR decodes a vlrr replay.json, which already has the unified
// ReplayBundle shape of src/types/replay.ts.
//
// It errors for anything else, notably a v2t ReplayDocument (whose data sits
// under "replayData"): use Load or LoadV2T for those. A bundle whose version is
// not BundleVersion is refused with an UnsupportedBundleVersionError, and a
// bundle whose rounds cannot describe a round (all-zero or reversed timings,
// the shape a renamed JSON key leaves behind) is refused with an error wrapping
// ErrInvalidReplay, so a broken payload fails loudly instead of drawing an
// empty map. Recoverable anomalies are recorded in Bundle.Warnings.
func LoadVLRR(raw []byte) (*Bundle, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty replay JSON")
	}
	var bundle Bundle
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return nil, fmt.Errorf("decode vlrr replay: %w", err)
	}
	if bundle.Version != BundleVersion {
		return nil, &UnsupportedBundleVersionError{Got: bundle.Version, Want: BundleVersion}
	}
	if len(bundle.Rounds) == 0 {
		return nil, fmt.Errorf("%w: not a vlrr replay bundle: no rounds", ErrInvalidReplay)
	}
	if len(bundle.Players) == 0 {
		return nil, fmt.Errorf("%w: not a vlrr replay bundle: no players", ErrInvalidReplay)
	}
	if err := checkBundleStructure(&bundle); err != nil {
		return nil, err
	}
	unsorted := unsortedTimelineWarnings(&bundle)
	bundle.Source = library.SourceVLRR
	bundle.normalize()
	bundle.Provenance = inferProvenance(&bundle, "vrf")
	appendWarnings(&bundle, unsorted, Validate(&bundle))
	return &bundle, nil
}

// Load decodes a replay payload from the library, dispatching on its shape:
// a v2t ReplayDocument (has "replayData") goes through the v2t adapter, a
// vlrr bundle through LoadVLRR. loaded.Source only labels the bundle; the
// payload shape decides the decoder, as importReplayBytes in the WebView app
// does.
//
// For a vlrr bundle the caller must still point the bundle at its movement
// binaries with SetDir: LoadedReplay carries the WebView URL base, not a
// filesystem path. v2t bundles carry their poses in memory.
func Load(loaded *library.LoadedReplay, meta *assets.Metadata) (*Bundle, error) {
	if loaded == nil || len(loaded.RawJSON) == 0 {
		return nil, errors.New("empty replay JSON")
	}
	var probe struct {
		ReplayData json.RawMessage `json:"replayData"`
		Rounds     json.RawMessage `json:"rounds"`
	}
	if err := json.Unmarshal(loaded.RawJSON, &probe); err != nil {
		return nil, fmt.Errorf("decode replay JSON: %w", err)
	}
	switch {
	case len(probe.ReplayData) > 0 && string(probe.ReplayData) != "null":
		bundle, err := LoadV2TReplay(loaded.ID, loaded.RawJSON, loaded.Source, meta)
		if err != nil {
			return nil, err
		}
		return bundle, nil
	case len(probe.Rounds) > 0:
		bundle, err := LoadVLRR(loaded.RawJSON)
		if err != nil {
			return nil, err
		}
		if loaded.Source != "" {
			bundle.Source = loaded.Source
			bundle.Provenance = inferProvenance(bundle, "vrf")
		}
		enrichPlayersFromMetadata(bundle, meta)
		return bundle, nil
	default:
		return nil, ErrUnsupportedReplay
	}
}

// SetDir sets the bundle directory the round movement files live in.
func (b *Bundle) SetDir(dir string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.Dir == dir {
		return
	}
	b.Dir = dir
	b.movements = nil
	b.movementOrder = nil
}

// BundleDir returns the bundle directory.
func (b *Bundle) BundleDir() string {
	if b == nil {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Dir
}

// normalize sorts every timeline the per-frame state reads with a binary
// search, so an out-of-order payload still yields the same "latest entry at or
// before t" answer as a sorted one. The WebView app relies on the producers
// emitting sorted arrays; sorting here makes hand-written imported JSON safe
// without changing the result for well-formed bundles. Stable sorts keep
// duplicate timestamps in their original order, matching a backward scan that
// takes the last of them.
//
// It also resolves the game-rule clocks the bundle's own round timings imply
// (rules.go) and stamps them on the rounds, so PhaseAt follows a bundle whose
// data shows different rules without any code change.
func (b *Bundle) normalize() {
	sortStableByTime(b.Kills, func(e *KillEvent) int64 { return e.T })
	sortStableByTime(b.Shots, func(e *ShotEvent) int64 { return e.T })
	sortStableByTime(b.HpTimeline, func(e *HpSnapshot) int64 { return e.T })
	sortStableByTime(b.WeaponTimeline, func(e *WeaponChange) int64 { return e.T })
	sortStableByTime(b.AmmoTimeline, func(e *AmmoChange) int64 { return e.T })
	sortStableByTime(b.EconomyTimeline, func(e *EconomyChange) int64 { return e.T })
	sortStableByTime(b.AbilityChargeTimeline, func(e *AbilityChargeChange) int64 { return e.T })
	sortStableByTime(b.Spike.CarrierTimeline, func(e *SpikeCarrierPoint) int64 { return e.T })
	sortStableByTime(b.Spike.ProgressTimeline, func(e *SpikeProgressPoint) int64 { return e.T })
	for i := range b.GroundVolumes {
		sortStableByTime(b.GroundVolumes[i].Snapshots, func(e *GroundVolumeSnapshot) int64 { return e.T })
	}
	for i := range b.MapDoors {
		door := &b.MapDoors[i]
		sortStableByTime(door.Events, func(e *DoorStateEvent) int64 { return e.T })
		sortStableByTime(door.Presses, func(e *DoorPressEvent) int64 { return e.T })
	}
	for i := range b.Abilities {
		ability := &b.Abilities[i]
		// state.go binary-searches both tracks (abilityPose / the wall span), so
		// an out-of-order payload silently sampled the wrong segment.
		sortStableByTime(ability.Tracks, func(e *AbilityTrackPoint) int64 { return e.T })
		sortStableByTime(ability.WallPoints, func(e *AbilityTrackPoint) int64 { return e.T })
	}
	for i := range b.poseTracks {
		b.poseTracks[i].sort()
	}
	b.resolveRules()
}

// sortStableByTime is a generic stable sort over a slice of events by their
// millisecond timestamp.
func sortStableByTime[T any](arr []T, at func(*T) int64) {
	if len(arr) < 2 {
		return
	}
	sort.SliceStable(arr, func(i, j int) bool { return at(&arr[i]) < at(&arr[j]) })
}

// enrichPlayersFromMetadata fills missing AgentUUID and display AgentName from
// assets.Metadata using DeveloperName. This repairs replays that were parsed
// before the local asset catalog finished syncing.
func enrichPlayersFromMetadata(bundle *Bundle, meta *assets.Metadata) {
	if bundle == nil || meta == nil {
		return
	}
	for i := range bundle.Players {
		p := &bundle.Players[i]
		if p.AgentUUID != "" && !strings.EqualFold(p.AgentName, p.DeveloperName) {
			continue
		}
		dev := strings.ToLower(strings.TrimSpace(p.DeveloperName))
		if dev == "" {
			dev = strings.ToLower(strings.TrimSpace(p.AgentName))
		}
		if dev == "" {
			continue
		}
		if ag, ok := meta.AgentsByDev[dev]; ok {
			if p.AgentUUID == "" {
				p.AgentUUID = ag.UUID
			}
			if p.AgentName == "" || strings.EqualFold(p.AgentName, dev) || strings.HasPrefix(p.AgentName, "Player ") {
				p.AgentName = ag.DisplayName
			}
			if p.DeveloperName == "" {
				p.DeveloperName = ag.DeveloperName
			}
		}
	}
}
