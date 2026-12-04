package replay

// Tests for the replay validation layer: the bundle version gate, the
// structural round checks, the recoverable warnings, and the movement-binary
// hardening.

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/library"
)

// minimalVLRRJSON wraps body fragments in a version-7 vlrr bundle envelope.
func minimalVLRRJSON(body string) []byte {
	return []byte(`{"version":7,"durationMs":1000,"players":[{"slot":0}],` + body + `}`)
}

func TestLoadVLRRRejectsUnsupportedVersion(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want int
	}{
		{"version 0", `{"version":0,"players":[{"slot":0}],"rounds":[{"index":0,"resetMs":0,"buyEndMs":0,"endMs":1000}]}`, 0},
		{"version 1", `{"version":1,"players":[{"slot":0}],"rounds":[{"index":0,"resetMs":0,"buyEndMs":0,"endMs":1000}]}`, 1},
		{"version 6", `{"version":6,"players":[{"slot":0}],"rounds":[{"index":0,"resetMs":0,"buyEndMs":0,"endMs":1000}]}`, 6},
		{"version 8", `{"version":8,"players":[{"slot":0}],"rounds":[{"index":0,"resetMs":0,"buyEndMs":0,"endMs":1000}]}`, 8},
		{"missing version", `{"players":[{"slot":0}],"rounds":[{"index":0,"resetMs":0,"buyEndMs":0,"endMs":1000}]}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadVLRR([]byte(tc.raw))
			if err == nil {
				t.Fatal("LoadVLRR accepted an unsupported bundle version")
			}
			if !errors.Is(err, ErrUnsupportedBundleVersion) {
				t.Fatalf("error %v does not wrap ErrUnsupportedBundleVersion", err)
			}
			if errors.Is(err, ErrInvalidReplay) {
				t.Errorf("version error also matches ErrInvalidReplay: %v", err)
			}
			var versionErr *UnsupportedBundleVersionError
			if !errors.As(err, &versionErr) {
				t.Fatalf("error %v is not an UnsupportedBundleVersionError", err)
			}
			if versionErr.Got != tc.want || versionErr.Want != BundleVersion {
				t.Errorf("version error = got %d want %d, want got %d want %d",
					versionErr.Got, versionErr.Want, tc.want, BundleVersion)
			}
			if !strings.Contains(err.Error(), "version") {
				t.Errorf("version error is not actionable: %q", err.Error())
			}
		})
	}
	// The shape dispatcher applies the same version gate as LoadVLRR.
	badVersion := []byte(`{"version":8,"players":[{"slot":0}],"rounds":[{"index":0,"resetMs":0,"buyEndMs":0,"endMs":1000}]}`)
	loaded := &library.LoadedReplay{ID: "v8", Source: library.SourceImported, RawJSON: badVersion}
	if _, err := Load(loaded, nil); !errors.Is(err, ErrUnsupportedBundleVersion) {
		t.Errorf("Load(version 8) = %v, want ErrUnsupportedBundleVersion", err)
	}
}

func TestLoadVLRRAcceptsCurrentVersion(t *testing.T) {
	raw := minimalVLRRJSON(`"rounds":[{"index":0,"resetMs":0,"buyEndMs":0,"endMs":1000}]`)
	bundle, err := LoadVLRR(raw)
	if err != nil {
		t.Fatalf("LoadVLRR: %v", err)
	}
	if bundle.Version != BundleVersion {
		t.Errorf("version = %d, want %d", bundle.Version, BundleVersion)
	}
}

// TestLoadVLRRRejectsBrokenRoundStructure covers the silent-corruption case the
// review calls out: a renamed or missing set of timing keys decodes to zeros,
// which used to draw an empty map. It must now be an error wrapping
// ErrInvalidReplay instead.
func TestLoadVLRRRejectsBrokenRoundStructure(t *testing.T) {
	cases := map[string]string{
		"no round times at all": `{"index":0}`,
		"zero length round":     `{"index":0,"resetMs":1000,"startMs":1000,"buyEndMs":1000,"endMs":1000}`,
		"reversed round":        `{"index":0,"resetMs":5000,"startMs":5000,"buyEndMs":5000,"endMs":1000}`,
		"negative reset":        `{"index":0,"resetMs":-1,"buyEndMs":0,"endMs":1000}`,
		"negative plant":        `{"index":0,"resetMs":0,"buyEndMs":0,"endMs":1000,"plantMs":-5}`,
		"buy phase before reset": `{"index":0,"resetMs":5000,"startMs":5000,` +
			`"buyEndMs":0,"endMs":9000}`,
	}
	for name, round := range cases {
		t.Run(name, func(t *testing.T) {
			raw := minimalVLRRJSON(`"rounds":[` + round + `]`)
			_, err := LoadVLRR(raw)
			if err == nil {
				t.Fatal("LoadVLRR accepted a structurally broken round")
			}
			if !errors.Is(err, ErrInvalidReplay) {
				t.Fatalf("error %v does not wrap ErrInvalidReplay", err)
			}
			if !strings.Contains(err.Error(), "round 0") {
				t.Errorf("error does not name the broken round: %q", err.Error())
			}
		})
	}
	// A payload with no rounds or no players is invalid too, and still says so.
	if _, err := LoadVLRR(minimalVLRRJSON(`"rounds":[]`)); !errors.Is(err, ErrInvalidReplay) {
		t.Errorf("empty rounds error = %v, want ErrInvalidReplay", err)
	}
	if _, err := LoadVLRR([]byte(`{"version":7,"rounds":[{"index":0,"resetMs":0,"buyEndMs":0,"endMs":1000}]}`)); !errors.Is(err, ErrInvalidReplay) {
		t.Errorf("empty players error = %v, want ErrInvalidReplay", err)
	}
}

// TestLoadVLRRWarnings checks that a bundle that can still be drawn records its
// anomalies in Bundle.Warnings instead of failing.
func TestLoadVLRRWarnings(t *testing.T) {
	raw := []byte(`{
		"version": 7,
		"durationMs": 150000,
		"players": [{"slot": 0, "subject": "a"}, {"slot": 0, "subject": "b"}],
		"rounds": [
			{"index": 0, "resetMs": 0, "startMs": 0, "buyEndMs": 30000, "endMs": 100000},
			{"index": 1, "resetMs": 90000, "startMs": 90000, "buyEndMs": 120000, "endMs": 150000}
		],
		"kills": [{"t": 5000, "victimSlot": 3}, {"t": 1000, "victimSlot": 2}]
	}`)
	bundle, err := LoadVLRR(raw)
	if err != nil {
		t.Fatalf("LoadVLRR: %v", err)
	}
	joined := strings.Join(bundle.Warnings, "\n")
	for _, want := range []string{
		"share slot",         // two players on slot 0
		"inside round 0",     // round 1 starts before round 0 ends
		"not sorted by time", // the kill feed arrived out of order
		"2 players, want 10", // roster is not a ten player match
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings do not mention %q:\n%s", want, joined)
		}
	}
	// The same payload loaded through the shape dispatcher keeps the warnings.
	loaded := &library.LoadedReplay{ID: "imp", Source: library.SourceImported, RawJSON: raw}
	if bundle2, err := Load(loaded, nil); err != nil {
		t.Fatalf("Load: %v", err)
	} else if len(bundle2.Warnings) == 0 {
		t.Error("Load dropped the warnings")
	}
	// A clean bundle has none of these warnings.
	clean, err := LoadVLRR(minimalVLRRJSON(`"rounds":[{"index":0,"resetMs":0,"buyEndMs":0,"endMs":1000}]`))
	if err != nil {
		t.Fatalf("LoadVLRR(clean): %v", err)
	}
	if joined := strings.Join(clean.Warnings, "\n"); strings.Contains(joined, "not sorted") ||
		strings.Contains(joined, "share slot") || strings.Contains(joined, "inside round") {
		t.Errorf("clean bundle reported structural warnings: %v", clean.Warnings)
	}
}

func TestValidateRoundAnomalies(t *testing.T) {
	round := Round{
		ResetMs:     10_000,
		StartMs:     -1,
		BuyEndMs:    60_000,
		EndMs:       40_000,
		PostRoundMs: i64(30_000),
		PlantMs:     i64(50_000),
		DefuseMs:    i64(45_000),
		ExplodeMs:   i64(5_000),
	}
	bundle := &Bundle{
		Version:    BundleVersion,
		DurationMs: 50_000,
		Rounds:     []Round{round},
	}
	joined := strings.Join(Validate(bundle), "\n")
	for _, want := range []string{
		"startMs -1 is before resetMs 10000",
		"buyEndMs 60000 is after endMs 40000",
		"postRoundMs 30000 is before buyEndMs 60000",
		"plantMs 50000 is outside the round",
		"defuseMs 45000 is outside the round",
		"explodeMs 5000 is outside the round",
		"defuseMs 45000 is before plantMs 50000",
		"explodeMs 5000 is before plantMs 50000",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("Validate does not mention %q:\n%s", want, joined)
		}
	}

	// Timeline and event anomalies.
	timeline := &Bundle{
		Version:    BundleVersion,
		DurationMs: 100_000,
		Rounds:     []Round{{ResetMs: 0, StartMs: 0, BuyEndMs: 30_000, EndMs: 100_000}},
		Kills:      []KillEvent{{T: -5, VictimSlot: 12}, {T: 1000, KillerSlot: ptr(11), VictimSlot: 1}},
		HpTimeline: []HpSnapshot{{T: 0, Slot: 10, Hp: 100}},
		Shots:      []ShotEvent{{T: 0, Slot: -1}},
		StatusEffects: []StatusEffectInterval{
			{Slot: 0, Kind: EffectBlind, StartMs: 500, EndMs: 100},
		},
		Abilities: []AbilityInstance{
			{ID: "bad-round", Round: 7, SpawnMs: 0, CloseMs: i64(1)},
			{ID: "bad-close", Round: 0, SpawnMs: 500, CloseMs: i64(100)},
		},
		Spike: SpikeTimeline{PlantedEvents: []SpikePlantedEvent{
			{Round: 4, T: 0},
			{Round: 0, T: 900_000},
		}},
	}
	joined = strings.Join(Validate(timeline), "\n")
	for _, want := range []string{
		"victim slot 12 outside 0..9",
		"killer slot 11 outside 0..9",
		"timeline entries name a player slot outside 0..9",
		"1 kills have a negative timestamp",
		"status effect 0 (blind) ends at 100 ms before it starts at 500 ms",
		`ability "bad-round" names round 7`,
		`ability "bad-close" closes at 100 ms before it spawns at 500 ms`,
		"spike planted event 0 names round 4",
		"spike planted event 1 at 900000 ms is outside round 0",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("Validate does not mention %q:\n%s", want, joined)
		}
	}
}

// TestValidateIsNilSafeAndBounded checks the exported validator never panics on
// a hand-built bundle and caps how many warnings it returns.
func TestValidateIsNilSafeAndBounded(t *testing.T) {
	if warnings := Validate(nil); warnings != nil {
		t.Errorf("Validate(nil) = %v, want nil", warnings)
	}
	if warnings := Validate(&Bundle{}); len(warnings) == 0 {
		t.Error("Validate(zero bundle) returned no warnings")
	}
	bundle := &Bundle{
		Version:    BundleVersion,
		DurationMs: 1000,
		Rounds:     []Round{{ResetMs: 0, BuyEndMs: 0, EndMs: 1000}},
	}
	for i := 0; i < 200; i++ {
		bundle.Players = append(bundle.Players, Player{Slot: 5})
		bundle.Rounds = append(bundle.Rounds, Round{ResetMs: int64(i), BuyEndMs: int64(i), EndMs: int64(i)})
	}
	warnings := Validate(bundle)
	if len(warnings) > maxWarnings+1 {
		t.Fatalf("Validate returned %d warnings, want at most %d", len(warnings), maxWarnings+1)
	}
	if last := warnings[len(warnings)-1]; !strings.Contains(last, "more anomalies") {
		t.Errorf("last warning = %q, want the dropped-anomaly summary", last)
	}
}

func TestValidateMovementFilesWarning(t *testing.T) {
	for name, bundle := range map[string]*Bundle{
		"nil":       nil,
		"no rounds": {},
	} {
		if warnings := bundle.ValidateMovements(); warnings != nil {
			t.Errorf("%s: ValidateMovements = %v, want nil", name, warnings)
		}
	}
	bundle := &Bundle{Rounds: []Round{{MovementFile: "rounds/r00.bin"}}}
	warnings := bundle.ValidateMovements()
	if len(warnings) != 1 || !strings.Contains(warnings[0], "directory is not set") {
		t.Fatalf("warnings = %v, want one directory warning", warnings)
	}
}

// TestValidateMovements checks the header-level movement binary audit: missing
// files, bad sizes, mismatched player counts and windows that miss their round.
func TestValidateMovements(t *testing.T) {
	dir := t.TempDir()
	roundsDir := filepath.Join(dir, "rounds")
	if err := os.MkdirAll(roundsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name string, raw []byte) {
		if err := os.WriteFile(filepath.Join(roundsDir, name), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	valid := twoPlayerFrames(t)
	write("r00.bin", valid)                                                   // consistent
	write("r02.bin", valid[:len(valid)-8])                                    // wrong size
	write("r03.bin", float32Bytes(t, 1, 0, 40, 1, make([]float32, 5)))        // 1 player
	write("r04.bin", float32Bytes(t, 1, 0, 40, 2, make([]float32, 10)))       // starts before its round
	write("r06.bin", float32Bytes(t, 1, 999_999, 40, 2, make([]float32, 10))) // starts after its round

	bundle := &Bundle{
		Players: []Player{{Slot: 0}, {Slot: 1}},
		Rounds: []Round{
			{Index: 0, ResetMs: 0, BuyEndMs: 0, EndMs: 1000, MovementFile: "rounds/r00.bin"},
			{Index: 1, ResetMs: 0, BuyEndMs: 0, EndMs: 1000, MovementFile: "rounds/missing.bin"},
			{Index: 2, ResetMs: 0, BuyEndMs: 0, EndMs: 1000, MovementFile: "rounds/r02.bin"},
			{Index: 3, ResetMs: 0, BuyEndMs: 0, EndMs: 1000, MovementFile: "rounds/r03.bin"},
			{Index: 4, ResetMs: 5000, BuyEndMs: 5000, EndMs: 9000, MovementFile: "rounds/r04.bin"},
			{Index: 5, ResetMs: 0, BuyEndMs: 0, EndMs: 1000, MovementFile: "../escape.bin"},
			{Index: 6, ResetMs: 0, BuyEndMs: 0, EndMs: 1000, MovementFile: "rounds/r06.bin"},
			{Index: 7, ResetMs: 0, BuyEndMs: 0, EndMs: 1000},
		},
	}
	bundle.SetDir(dir)
	warnings := bundle.ValidateMovements()
	joined := strings.Join(warnings, "\n")
	for _, want := range []string{
		"round 1 (rounds/missing.bin): cannot be read",
		"but its header describes a 136-byte binary",
		"holds 1 players, but the bundle rosters 2",
		"ends at 0 ms, before its round starts at 5000 ms",
		"is not a plain relative path",
		"starts at 999999 ms, after its round ends at 1000 ms",
		"round 7 has no movementFile",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("ValidateMovements does not mention %q:\n%s", want, joined)
		}
	}
	if len(warnings) != 7 {
		t.Errorf("warnings = %d, want 7:\n%s", len(warnings), joined)
	}
}

// TestDecodeMovementRejectsHostileHeaders pins the overflow-safe header checks:
// a 16-byte file claiming 2^32 frames of 2^32 players must be an error, not a
// huge allocation or a negative make() length.
func TestDecodeMovementRejectsHostileHeaders(t *testing.T) {
	header := func(frames, startMs, stepMs, players uint32) []byte {
		raw := make([]byte, movementHeaderBytes)
		binary.LittleEndian.PutUint32(raw[0:4], frames)
		binary.LittleEndian.PutUint32(raw[4:8], startMs)
		binary.LittleEndian.PutUint32(raw[8:12], stepMs)
		binary.LittleEndian.PutUint32(raw[12:16], players)
		return raw
	}
	cases := map[string][]byte{
		"overflowing frames and players":    header(0xFFFFFFFF, 0, 40, 0xFFFFFFFF),
		"too many players":                  header(1, 0, 40, maxMovementPlayers+1),
		"too many frames":                   header(maxMovementFrames+1, 0, 40, 1),
		"trailing bytes":                    append(twoPlayerFrames(t), 0, 0, 0, 0),
		"zero frames is empty, not invalid": header(0, 0, 40, 2),
	}
	for name, raw := range cases {
		_, err := decodeMovement(raw)
		if name == "zero frames is empty, not invalid" {
			if err != nil {
				t.Errorf("%s: decodeMovement = %v, want no error", name, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: decodeMovement succeeded, want an error", name)
			continue
		}
		if !strings.Contains(err.Error(), "movement binary") {
			t.Errorf("%s: error = %v, want an invalid-movement-binary error", name, err)
		}
	}
}
