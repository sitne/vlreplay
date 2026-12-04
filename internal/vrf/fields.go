package vrf

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/parquet-go/parquet-go"
)

// exactFieldNames are the fields.parquet/checkpoint_fields.parquet field names
// that any extractor consumes verbatim.
var exactFieldNames = map[string]struct{}{
	"MulticastSetPhase.NewPhase": {},
	"PlantedAtSite":              {},
	"bIsCrouched":                {},
	"bCrouchHeld":                {},
	"NewCurrentEquippable":       {},
	"CurrentEquippable":          {},
	"AuthResourceAmount":         {},
	"Money":                      {},
	"NumUltimatePoints":          {},
	"AssignedTeamState":          {},
	"A":                          {},
	"B":                          {},
	"C":                          {},
	"D":                          {},
	"SpawnedCharacter":           {},
	"TeamComponent":              {},
	"InitialRole":                {},
	"TeamRole":                   {},
	"Owner":                      {},
	"Instigator":                 {},
	"CreatedByCharacter":         {},
	"PurchasingPlayerState":      {},
	"HighestProgress":            {},
	"DefuseProgress":             {},
	"CurrentDefuser":             {},
	"ReplicatedMovement":         {},
}

// fieldNamePrefixes are RPC/array field-name prefixes the extractors consume.
var fieldNamePrefixes = []string{
	"RoundResults[",
	"MulticastNotifyDamage_",
	"ReplayPlayContinuousEffectAtLocation.",
	"MulticastPlayContinuousEffectFromClient.",
	"MulticastPlayOneShotEffectFromClient.",
	"MulticastPlayContinuousEffect.",
	"MulticastStopContinuousEffect.",
	"MulticastAddSmokeScreenPoint.",
	"MulticastAddAnchor.",
	"MulticastAddTunnelPoint.",
	"MulticastInitializeTrapAnchors.",
	"MulticastInitializeWall.",
}

// fieldNameSubstrings are consumed as a family (array members and
// lifecycle members share no stable prefix).
var fieldNameSubstrings = []string{
	"LifeChange",
	"ActiveBlinds",
	"__vrfkit_",
	"Trajectory",
	"ServerPosition",
	"SpeedAlongSpline",
	"MulticastStopWave",
}

// rawBitsFieldNames keep their raw_bits payload; every other kept row drops it
// to bound peak memory (the blob is the largest per-row allocation).
func needRawBits(fieldName string) bool {
	switch fieldName {
	case "AssignedTeamState", "TeamComponent", "InitialRole", "TeamRole", "ReplicatedMovement":
		return true
	}
	// Spline-track sources that carry their payload in raw_bits.
	if contains(fieldName, "ServerPosition") || contains(fieldName, "Trajectory") {
		return true
	}
	for _, prefix := range []string{
		"MulticastInitializeTrapAnchors.",
		"MulticastInitializeWall.",
		"MulticastAddAnchor.",
		"MulticastAddTunnelPoint.",
		"__vrfkit_",
	} {
		if len(fieldName) >= len(prefix) && fieldName[:len(prefix)] == prefix {
			return true
		}
	}
	return false
}

// fieldKept reports whether any extractor can consume this row.
func fieldKept(name string, group *string) bool {
	if _, ok := exactFieldNames[name]; ok {
		return true
	}
	for _, prefix := range fieldNamePrefixes {
		if len(name) >= len(prefix) && name[:len(prefix)] == prefix {
			return true
		}
	}
	for _, sub := range fieldNameSubstrings {
		if contains(name, sub) {
			return true
		}
	}
	return false
}

func contains(s, sub string) bool {
	if len(sub) > len(s) {
		return false
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// readFieldsBounded reads fields.parquet (millions of rows) keeping only rows
// an extractor consumes. It validates the schema first, then narrows each row:
// unconsumed rows and unneeded raw_bits never reach the retained slice, which
// is what keeps a 47–95 MB .vrf from needing 0.8–1.9 GB of heap.
func readFieldsBounded(path string) ([]FieldRow, error) {
	f, _, err := openParquet(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := parquet.NewGenericReader[FieldRow](f)
	defer r.Close()

	var out []FieldRow
	for {
		buf := make([]FieldRow, 4096)
		n, err := r.Read(buf)
		for i := 0; i < n; i++ {
			row := buf[i]
			if !fieldKept(row.FieldName, row.GroupPath) {
				continue
			}
			if !needRawBits(row.FieldName) {
				row.RawBits = nil
			}
			out = append(out, row)
		}
		if err == nil {
			continue
		}
		if errors.Is(err, io.EOF) {
			break
		}
		return nil, fmt.Errorf("%s: read parquet: %w", path, err)
	}
	return out, nil
}

// readFieldsByChannels reads every field row on the given channel indexes,
// used by the map-door extractor (which needs unmodelled per-channel fields).
func readFieldsByChannels(path string, channels map[int64]bool) ([]FieldRow, error) {
	if len(channels) == 0 {
		return nil, nil
	}
	f, _, err := openParquet(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := parquet.NewGenericReader[FieldRow](f)
	defer r.Close()
	var out []FieldRow
	for {
		buf := make([]FieldRow, 4096)
		n, err := r.Read(buf)
		for i := 0; i < n; i++ {
			if buf[i].ChannelIndex == nil || !channels[*buf[i].ChannelIndex] {
				continue
			}
			out = append(out, buf[i])
		}
		if err == nil {
			continue
		}
		if errors.Is(err, io.EOF) {
			break
		}
		return nil, fmt.Errorf("%s: read parquet: %w", path, err)
	}
	return out, nil
}

// readCheckpointFieldsBounded keeps only the checkpoint rows player/team
// resolution reads. checkpoint_fields.parquet is ~0.5 M rows and only
// AssignedTeamState / SpawnedCharacter / FGuid / team fields matter.
func readCheckpointFieldsBounded(path string) ([]FieldRow, error) {
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return nil, nil
	}
	f, _, err := openParquet(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := parquet.NewGenericReader[FieldRow](f)
	defer r.Close()

	var out []FieldRow
	for {
		buf := make([]FieldRow, 4096)
		n, err := r.Read(buf)
		for i := 0; i < n; i++ {
			row := buf[i]
			switch row.FieldName {
			case "AssignedTeamState", "SpawnedCharacter", "TeamComponent", "InitialRole", "TeamRole", "A", "B", "C", "D":
				out = append(out, row)
			}
		}
		if err == nil {
			continue
		}
		if errors.Is(err, io.EOF) {
			break
		}
		return nil, fmt.Errorf("%s: read parquet: %w", path, err)
	}
	return out, nil
}
