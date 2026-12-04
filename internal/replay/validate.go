package replay

// Validation of decoded replays.
//
// json.Unmarshal zero-fills every field a payload does not carry, so a bundle
// whose keys were renamed, whose file was truncated, or that was written by a
// newer vlrr used to decode into a usable-looking Bundle: no round times, every
// player at the world origin, no kills. The native viewer then drew an empty
// map without an error. The checks here turn that class of damage into
// something the caller can see:
//
//   - Version regulation: LoadVLRR rejects any bundle version other than
//     BundleVersion, and reports it as UnsupportedBundleVersionError
//     (errors.Is(err, ErrUnsupportedBundleVersion)).
//   - Structural errors: checkBundleStructure rejects a bundle whose rounds
//     cannot describe a real round at all (a non-positive round duration, a
//     reversed or negative time). errors.Is(err, ErrInvalidReplay).
//   - Warnings: Validate returns the anomalies a replay can still be drawn
//     with, e.g. non-monotonic rounds or a plant outside its round. The
//     loaders record them in Bundle.Warnings; the UI can show them, and the
//     replay still plays.
//
// All checks are O(size of the bundle), run once per load, and never panic on
// malformed input.

import (
	"errors"
	"fmt"
	"strings"
)

// BundleVersion is the vlrr ReplayBundle schema version this package reads.
// vlrr bumps BUNDLE_VERSION in its backend when replay.json's shape changes;
// a bundle with any other version is refused instead of being decoded into
// zero values.
const BundleVersion = 7

// ErrUnsupportedBundleVersion reports a vlrr bundle written by a different
// (newer or older) vlrr than this build understands. A caller should tell the
// user the replay needs a newer app rather than show an empty map.
var ErrUnsupportedBundleVersion = errors.New("unsupported replay bundle version")

// ErrInvalidReplay reports a structurally broken replay: one that cannot be
// drawn because its round timings do not describe a round (all-zero or
// negative times, endMs before resetMs, ...). Recoverable anomalies do not
// produce this error; they go to Bundle.Warnings.
var ErrInvalidReplay = errors.New("invalid replay bundle")

// UnsupportedBundleVersionError is the error LoadVLRR returns for a bundle
// whose version is not BundleVersion. It unwraps to
// ErrUnsupportedBundleVersion, so errors.Is works across package boundaries.
type UnsupportedBundleVersionError struct {
	// Got is the version field of the rejected bundle (0 when the field is
	// missing, which is what a payload without one decodes to).
	Got int
	// Want is the version this build reads (BundleVersion).
	Want int
}

// Error implements error.
func (e *UnsupportedBundleVersionError) Error() string {
	if e.Got == 0 {
		return fmt.Sprintf("replay bundle has no supported version (got %d, want %d): "+
			"the file is not a vlrr replay bundle, is corrupt, or was produced by a newer vlrr; update the app",
			e.Got, e.Want)
	}
	return fmt.Sprintf("replay bundle version %d is not supported (this app reads version %d): "+
		"the replay was produced by a newer vlrr and needs an app update", e.Got, e.Want)
}

// Unwrap reports ErrUnsupportedBundleVersion.
func (e *UnsupportedBundleVersionError) Unwrap() error { return ErrUnsupportedBundleVersion }

// maxWarnings bounds Bundle.Warnings so a severely corrupt payload cannot make
// the loader build an unbounded list. The list ends with a count of what was
// left out.
const maxWarnings = 64

// warningList collects throttled warning messages.
type warningList struct {
	items   []string
	dropped int
}

// add records one warning. Calls past maxWarnings are counted, not stored.
func (w *warningList) add(format string, args ...any) {
	if len(w.items) >= maxWarnings {
		w.dropped++
		return
	}
	w.items = append(w.items, fmt.Sprintf(format, args...))
}

// list returns the collected warnings plus a summary of the dropped ones.
func (w *warningList) list() []string {
	if w == nil || len(w.items) == 0 {
		return nil
	}
	out := make([]string, len(w.items), len(w.items)+1)
	copy(out, w.items)
	if w.dropped > 0 {
		out = append(out, fmt.Sprintf("%d more anomalies were not recorded", w.dropped))
	}
	return out
}

// checkBundleStructure returns an error when the bundle cannot describe a
// replay at all: no rounds, no players, or a round whose timings are not a
// round. It is the hard gate LoadVLRR applies before the bundle is used; the
// v2t adapter builds its rounds itself, so it only needs the bundle-wide part.
func checkBundleStructure(b *Bundle) error {
	if b == nil {
		return fmt.Errorf("%w: no bundle", ErrInvalidReplay)
	}
	if len(b.Rounds) == 0 {
		return fmt.Errorf("%w: no rounds", ErrInvalidReplay)
	}
	if len(b.Players) == 0 {
		return fmt.Errorf("%w: no players", ErrInvalidReplay)
	}
	// The frame state finds the round for a time with a binary search, so the
	// rounds must be in time order. Sorting here would break every index-based
	// reference between rounds, scores and events, so an unordered bundle is
	// refused instead of played with the wrong round.
	for i := 1; i < len(b.Rounds); i++ {
		if b.Rounds[i].ResetMs < b.Rounds[i-1].ResetMs {
			return fmt.Errorf("%w: round %d: resetMs %d is before round %d's %d (rounds must be time-ordered)",
				ErrInvalidReplay, i, b.Rounds[i].ResetMs, i-1, b.Rounds[i-1].ResetMs)
		}
	}
	for i := range b.Rounds {
		if err := checkRoundTiming(i, &b.Rounds[i]); err != nil {
			return err
		}
	}
	return nil
}

// checkRoundTiming validates one round's times. The rules are deliberately
// minimal: a round must have a positive duration and non-negative times, and
// its buy phase must not start before the round does. Everything else (a buy
// phase ending after the round, a plant outside its round) is a warning, so a
// hand-written bundle keeps loading.
func checkRoundTiming(index int, round *Round) error {
	if round.ResetMs < 0 {
		return fmt.Errorf("%w: round %d: resetMs %d is negative", ErrInvalidReplay, index, round.ResetMs)
	}
	if round.StartMs < 0 {
		return fmt.Errorf("%w: round %d: startMs %d is negative", ErrInvalidReplay, index, round.StartMs)
	}
	if round.BuyEndMs < 0 {
		return fmt.Errorf("%w: round %d: buyEndMs %d is negative", ErrInvalidReplay, index, round.BuyEndMs)
	}
	if round.EndMs < 0 {
		return fmt.Errorf("%w: round %d: endMs %d is negative", ErrInvalidReplay, index, round.EndMs)
	}
	for _, optional := range []struct {
		name  string
		value *int64
	}{
		{"postRoundMs", round.PostRoundMs},
		{"plantMs", round.PlantMs},
		{"defuseMs", round.DefuseMs},
		{"explodeMs", round.ExplodeMs},
	} {
		if optional.value != nil && *optional.value < 0 {
			return fmt.Errorf("%w: round %d: %s %d is negative", ErrInvalidReplay, index, optional.name, *optional.value)
		}
	}
	if round.BuyEndMs < round.ResetMs {
		return fmt.Errorf("%w: round %d: buyEndMs %d is before resetMs %d (the buyEndMs key may be missing or renamed)",
			ErrInvalidReplay, index, round.BuyEndMs, round.ResetMs)
	}
	if round.EndMs <= round.ResetMs {
		return fmt.Errorf("%w: round %d: endMs %d is not after resetMs %d (the round has no duration; "+
			"the bundle is truncated or its keys were renamed)",
			ErrInvalidReplay, index, round.EndMs, round.ResetMs)
	}
	return nil
}

// Validate returns the recoverable anomalies of a decoded bundle: things a
// viewer can still draw, but that signal the payload does not match the schema
// the package expects. It never returns an error and never panics; nil yields
// no warnings, and a zero-value bundle reports what it is missing.
//
// It is exported so callers that build a Bundle outside the loaders (tests, an
// importer) can run the same checks. The loaders already record the result in
// Bundle.Warnings.
func Validate(b *Bundle) []string {
	if b == nil {
		return nil
	}
	w := &warningList{}
	if b.Version != BundleVersion {
		w.add("bundle version %d is not the supported version %d; it was decoded anyway", b.Version, BundleVersion)
	}
	validatePlayers(b, w)
	validateRounds(b, w)
	validateTimelines(b, w)
	return w.list()
}

// validatePlayers warns about a roster the renderer cannot fill: too few
// players, duplicate slots, or slots outside the ten the state arrays hold.
func validatePlayers(b *Bundle, w *warningList) {
	if len(b.Players) != 10 {
		w.add("bundle has %d players, want 10", len(b.Players))
	}
	seen := make(map[int]bool, len(b.Players))
	for i := range b.Players {
		slot := b.Players[i].Slot
		switch {
		case slot < 0 || slot >= 10:
			w.add("player %d (%s) has slot %d outside 0..9 and will not be drawn", i, b.Players[i].Subject, slot)
		case seen[slot]:
			w.add("players share slot %d; only one of them is drawn", slot)
		}
		seen[slot] = true
	}
}

// validateRounds warns about round timings that are usable but inconsistent:
// non-monotonic or overlapping rounds, a buy phase past the round end, a plant
// or defuse outside its round, times past the declared duration.
func validateRounds(b *Bundle, w *warningList) {
	previous := -1
	for i := range b.Rounds {
		round := &b.Rounds[i]
		if previous >= 0 {
			prev := &b.Rounds[previous]
			switch {
			case round.ResetMs < prev.ResetMs:
				w.add("round %d starts at %d ms, before round %d at %d ms; round lookup may be wrong",
					i, round.ResetMs, previous, prev.ResetMs)
			case round.ResetMs == prev.ResetMs:
				w.add("rounds %d and %d both start at %d ms; round lookup may be wrong",
					previous, i, round.ResetMs)
			case round.ResetMs < prev.EndMs:
				w.add("round %d starts at %d ms, inside round %d (ends %d ms)",
					i, round.ResetMs, previous, prev.EndMs)
			}
		}
		previous = i

		if round.StartMs < round.ResetMs {
			w.add("round %d: startMs %d is before resetMs %d", i, round.StartMs, round.ResetMs)
		}
		if round.BuyEndMs < round.ResetMs {
			w.add("round %d: buyEndMs %d is before resetMs %d", i, round.BuyEndMs, round.ResetMs)
		}
		if round.BuyEndMs > round.EndMs {
			w.add("round %d: buyEndMs %d is after endMs %d (the whole round counts as buy phase)",
				i, round.BuyEndMs, round.EndMs)
		}
		if round.PostRoundMs != nil {
			switch {
			case *round.PostRoundMs < round.BuyEndMs:
				w.add("round %d: postRoundMs %d is before buyEndMs %d", i, *round.PostRoundMs, round.BuyEndMs)
			case *round.PostRoundMs > round.EndMs:
				w.add("round %d: postRoundMs %d is after endMs %d", i, *round.PostRoundMs, round.EndMs)
			}
		}
		if round.PlantMs != nil && (*round.PlantMs < round.ResetMs || *round.PlantMs > round.EndMs) {
			w.add("round %d: plantMs %d is outside the round [%d, %d]",
				i, *round.PlantMs, round.ResetMs, round.EndMs)
		}
		if round.DefuseMs != nil && (*round.DefuseMs < round.ResetMs || *round.DefuseMs > round.EndMs) {
			w.add("round %d: defuseMs %d is outside the round [%d, %d]",
				i, *round.DefuseMs, round.ResetMs, round.EndMs)
		}
		if round.ExplodeMs != nil && (*round.ExplodeMs < round.ResetMs || *round.ExplodeMs > round.EndMs) {
			w.add("round %d: explodeMs %d is outside the round [%d, %d]",
				i, *round.ExplodeMs, round.ResetMs, round.EndMs)
		}
		if round.PlantMs != nil && round.DefuseMs != nil && *round.DefuseMs < *round.PlantMs {
			w.add("round %d: defuseMs %d is before plantMs %d", i, *round.DefuseMs, *round.PlantMs)
		}
		if round.PlantMs != nil && round.ExplodeMs != nil && *round.ExplodeMs < *round.PlantMs {
			w.add("round %d: explodeMs %d is before plantMs %d", i, *round.ExplodeMs, *round.PlantMs)
		}
	}
	if b.DurationMs <= 0 {
		w.add("bundle durationMs is %d; the timeline length falls back to the last round's endMs", b.DurationMs)
	} else if n := len(b.Rounds); n > 0 && b.Rounds[n-1].EndMs > b.DurationMs {
		w.add("last round ends at %d ms, after the bundle duration %d ms", b.Rounds[n-1].EndMs, b.DurationMs)
	}
	if b.poseTracks == nil {
		validateMovementFiles(b, w)
	}
	validateSpikePlanted(b, w)
}

// validateMovementFiles warns when a vlrr-style bundle has rounds without a
// movement file, or names that would escape the bundle directory: both make
// PoseAt draw nothing for that round.
func validateMovementFiles(b *Bundle, w *warningList) {
	missing := 0
	for i := range b.Rounds {
		name := strings.TrimSpace(b.Rounds[i].MovementFile)
		switch {
		case name == "":
			missing++
		case strings.Contains(strings.ReplaceAll(name, "\\", "/"), ".."):
			w.add("round %d: movementFile %q points outside the bundle directory and is ignored", i, name)
		}
	}
	if missing > 0 {
		w.add("%d of %d rounds have no movementFile; their players are drawn without poses", missing, len(b.Rounds))
	}
}

// validateSpikePlanted warns about planted-spike events that do not line up
// with a round, which the spike state then cannot show.
func validateSpikePlanted(b *Bundle, w *warningList) {
	for i := range b.Spike.PlantedEvents {
		planted := &b.Spike.PlantedEvents[i]
		if planted.Round < 0 || planted.Round >= len(b.Rounds) {
			w.add("spike planted event %d names round %d, outside 0..%d", i, planted.Round, len(b.Rounds)-1)
			continue
		}
		round := &b.Rounds[planted.Round]
		if planted.T < round.ResetMs || planted.T > round.EndMs {
			w.add("spike planted event %d at %d ms is outside round %d [%d, %d]",
				i, planted.T, planted.Round, round.ResetMs, round.EndMs)
		}
	}
}

// validateTimelines warns about timeline entries the state lookup ignores: a
// slot outside the ten it holds, or a negative/absurd timestamp on a global
// timeline.
func validateTimelines(b *Bundle, w *warningList) {
	outOfRangeSlots := 0
	for i := range b.HpTimeline {
		if !validSlot(b.HpTimeline[i].Slot) {
			outOfRangeSlots++
		}
	}
	for i := range b.WeaponTimeline {
		if !validSlot(b.WeaponTimeline[i].Slot) {
			outOfRangeSlots++
		}
	}
	for i := range b.AmmoTimeline {
		if !validSlot(b.AmmoTimeline[i].Slot) {
			outOfRangeSlots++
		}
	}
	for i := range b.EconomyTimeline {
		if !validSlot(b.EconomyTimeline[i].Slot) {
			outOfRangeSlots++
		}
	}
	for i := range b.AbilityChargeTimeline {
		if !validSlot(b.AbilityChargeTimeline[i].Slot) {
			outOfRangeSlots++
		}
	}
	for i := range b.Shots {
		if !validSlot(b.Shots[i].Slot) {
			outOfRangeSlots++
		}
	}
	if outOfRangeSlots > 0 {
		w.add("%d timeline entries name a player slot outside 0..9 and are ignored", outOfRangeSlots)
	}
	for i := range b.Kills {
		kill := &b.Kills[i]
		if !validSlot(kill.VictimSlot) {
			w.add("kill %d at %d ms has victim slot %d outside 0..9", i, kill.T, kill.VictimSlot)
		}
		if kill.KillerSlot != nil && !validSlot(*kill.KillerSlot) {
			w.add("kill %d at %d ms has killer slot %d outside 0..9", i, kill.T, *kill.KillerSlot)
		}
	}
	negative := 0
	for i := range b.Kills {
		if b.Kills[i].T < 0 {
			negative++
		}
	}
	if negative > 0 {
		w.add("%d kills have a negative timestamp", negative)
	}
	for i := range b.StatusEffects {
		effect := &b.StatusEffects[i]
		if effect.StartMs > effect.EndMs {
			w.add("status effect %d (%s) ends at %d ms before it starts at %d ms",
				i, effect.Kind, effect.EndMs, effect.StartMs)
		}
	}
	for i := range b.Abilities {
		ability := &b.Abilities[i]
		if ability.Round < 0 || ability.Round >= len(b.Rounds) {
			w.add("ability %q names round %d, outside 0..%d", ability.ID, ability.Round, len(b.Rounds)-1)
			continue
		}
		if ability.CloseMs != nil && *ability.CloseMs < ability.SpawnMs {
			w.add("ability %q closes at %d ms before it spawns at %d ms", ability.ID, *ability.CloseMs, ability.SpawnMs)
		}
	}
}

// validSlot reports whether slot can index the ten-element state arrays in
// state.go.
func validSlot(slot int) bool { return slot >= 0 && slot < 10 }

// unsortedTimelineWarnings reports the bundle timelines that are not in
// non-decreasing time order. normalize sorts them, so the replay still works;
// the warning is what makes a producer's ordering bug visible instead of silent.
// It is only run for decoded JSON payloads whose ordering is not this package's
// own doing (the v2t adapter builds its timelines itself and normalize sorts
// them without comment).
func unsortedTimelineWarnings(b *Bundle) []string {
	if b == nil {
		return nil
	}
	w := &warningList{}
	checkSorted := func(name string, sorted bool) {
		if !sorted {
			w.add("%s timeline is not sorted by time; it was sorted on load", name)
		}
	}
	checkSorted("kills", timesAscending(b.Kills, func(e *KillEvent) int64 { return e.T }))
	checkSorted("damages", timesAscending(b.Damages, func(e *DamageEvent) int64 { return e.T }))
	checkSorted("shots", timesAscending(b.Shots, func(e *ShotEvent) int64 { return e.T }))
	checkSorted("hp", timesAscending(b.HpTimeline, func(e *HpSnapshot) int64 { return e.T }))
	checkSorted("weapon", timesAscending(b.WeaponTimeline, func(e *WeaponChange) int64 { return e.T }))
	checkSorted("ammo", timesAscending(b.AmmoTimeline, func(e *AmmoChange) int64 { return e.T }))
	checkSorted("economy", timesAscending(b.EconomyTimeline, func(e *EconomyChange) int64 { return e.T }))
	checkSorted("ability charge", timesAscending(b.AbilityChargeTimeline, func(e *AbilityChargeChange) int64 { return e.T }))
	checkSorted("spike carrier", timesAscending(b.Spike.CarrierTimeline, func(e *SpikeCarrierPoint) int64 { return e.T }))
	checkSorted("spike progress", timesAscending(b.Spike.ProgressTimeline, func(e *SpikeProgressPoint) int64 { return e.T }))
	for i := range b.GroundVolumes {
		checkSorted(fmt.Sprintf("ground volume %q snapshot", b.GroundVolumes[i].ID),
			timesAscending(b.GroundVolumes[i].Snapshots, func(e *GroundVolumeSnapshot) int64 { return e.T }))
	}
	for i := range b.MapDoors {
		door := &b.MapDoors[i]
		checkSorted(fmt.Sprintf("door %q state", door.ID), timesAscending(door.Events, func(e *DoorStateEvent) int64 { return e.T }))
		checkSorted(fmt.Sprintf("door %q press", door.ID), timesAscending(door.Presses, func(e *DoorPressEvent) int64 { return e.T }))
	}
	return w.list()
}

// timesAscending reports whether arr is in non-decreasing time order.
func timesAscending[T any](arr []T, at func(*T) int64) bool {
	for i := 1; i < len(arr); i++ {
		if at(&arr[i]) < at(&arr[i-1]) {
			return false
		}
	}
	return true
}

// appendWarnings appends the loader's warnings to b.Warnings, dropping
// duplicates so a re-load of the same bundle does not grow the list.
func appendWarnings(b *Bundle, warnings ...[]string) {
	if b == nil {
		return
	}
	seen := make(map[string]bool, len(b.Warnings))
	for _, warning := range b.Warnings {
		seen[warning] = true
	}
	for _, group := range warnings {
		for _, warning := range group {
			if warning == "" || seen[warning] {
				continue
			}
			seen[warning] = true
			b.Warnings = append(b.Warnings, warning)
		}
	}
}
