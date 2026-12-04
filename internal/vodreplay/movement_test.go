package vodreplay

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/viewer"
)

// TestNormToWorldRoundTrip proves the conversion is the exact inverse of
// viewer.WorldToRawUV, the function the viewer projects every pose with, for a
// real map calibration (including the negative y multiplier).
func TestNormToWorldRoundTrip(t *testing.T) {
	m := &assets.MapAsset{
		XMultiplier:  7.2e-5,
		YMultiplier:  -7.2e-5,
		XScalarToAdd: 0.5,
		YScalarToAdd: 0.5,
	}
	worlds := [][2]float64{{0, 0}, {1234.5, -567.25}, {-4800, 3200}, {9000, 9000}}
	for _, world := range worlds {
		uv := viewer.WorldToRawUV(world[0], world[1], m)
		gotX, gotY, ok := normToWorld(uv.U, uv.V, m)
		if !ok {
			t.Fatalf("normToWorld(%v) reported no projection", world)
		}
		if math.Abs(gotX-world[0]) > 1e-6 || math.Abs(gotY-world[1]) > 1e-6 {
			t.Errorf("normToWorld(WorldToRawUV(%v)) = (%v, %v), want the original point", world, gotX, gotY)
		}
	}
}

// TestNormToWorldFallbacks checks the multiplier fallbacks match the forward
// projection's, so a map asset with no calibration still round-trips.
func TestNormToWorldFallbacks(t *testing.T) {
	m := &assets.MapAsset{XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	uv := viewer.WorldToRawUV(400, -800, m)
	gotX, gotY, ok := normToWorld(uv.U, uv.V, m)
	if !ok {
		t.Fatal("normToWorld reported no projection for an uncalibrated map")
	}
	if math.Abs(gotX-400) > 1e-6 || math.Abs(gotY-(-800)) > 1e-6 {
		t.Errorf("normToWorld(WorldToRawUV(400, -800)) = (%v, %v), want (400, -800)", gotX, gotY)
	}

	if _, _, ok := normToWorld(0.5, 0.5, nil); ok {
		t.Error("normToWorld accepted a nil map asset")
	}
	if _, _, ok := normToWorld(math.NaN(), 0.5, m); ok {
		t.Error("normToWorld accepted a NaN coordinate")
	}
}

// TestSampleTrackAt covers the interpolation, snap and staleness rules the
// movement grid depends on.
func TestSampleTrackAt(t *testing.T) {
	points := []trackPoint{
		{tMs: 0, u: 0, v: 0},
		{tMs: 1000, u: 1, v: 0.5},
		{tMs: 5000, u: 0, v: 1},
	}
	cases := []struct {
		name      string
		tMs       int64
		maxGapMs  int64
		wantU     float64
		wantV     float64
		wantFound bool
	}{
		{name: "before the first sample", tMs: -100, maxGapMs: 500, wantU: 0, wantV: 0, wantFound: true},
		{name: "far before the first sample", tMs: -600, maxGapMs: 500, wantFound: false},
		{name: "on a sample", tMs: 1000, maxGapMs: 500, wantU: 1, wantV: 0.5, wantFound: true},
		{name: "interpolated half way", tMs: 500, maxGapMs: 1000, wantU: 0.5, wantV: 0.25, wantFound: true},
		{name: "after the last sample", tMs: 5400, maxGapMs: 500, wantU: 0, wantV: 1, wantFound: true},
		{name: "far after the last sample", tMs: 5600, maxGapMs: 500, wantFound: false},
		// A 4 s hole is wider than the gap budget: the nearer sample still
		// wins while it is itself inside the budget, otherwise nothing.
		{name: "inside a hole near its start", tMs: 1400, maxGapMs: 500, wantU: 1, wantV: 0.5, wantFound: true},
		{name: "inside a hole away from both ends", tMs: 3000, maxGapMs: 500, wantFound: false},
		{name: "inside a hole near its end", tMs: 4600, maxGapMs: 500, wantU: 0, wantV: 1, wantFound: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, v, found := sampleTrackAt(points, tc.tMs, tc.maxGapMs)
			if found != tc.wantFound {
				t.Fatalf("sampleTrackAt(%d) found = %v, want %v", tc.tMs, found, tc.wantFound)
			}
			if !found {
				return
			}
			if math.Abs(u-tc.wantU) > 1e-9 || math.Abs(v-tc.wantV) > 1e-9 {
				t.Errorf("sampleTrackAt(%d) = (%v, %v), want (%v, %v)", tc.tMs, u, v, tc.wantU, tc.wantV)
			}
		})
	}
	if _, _, found := sampleTrackAt(nil, 0, 500); found {
		t.Error("sampleTrackAt accepted an empty track")
	}
}

// TestMovementBinaryLayout checks the encoder writes the header and sample
// order the reader in internal/replay expects, and that the reader decodes it.
func TestMovementBinaryLayout(t *testing.T) {
	data := make([]float32, 4*2*movementSampleFloats)
	for frame := 0; frame < 4; frame++ {
		for slot := 0; slot < 2; slot++ {
			offset := (frame*2 + slot) * movementSampleFloats
			data[offset] = float32(frame * 100)
			data[offset+1] = float32(slot * 10)
			data[offset+4] = float32(flagValid)
		}
	}
	raw, err := encodeMovementBinary(4, 1000, 40, 2, data)
	if err != nil {
		t.Fatalf("encodeMovementBinary: %v", err)
	}
	if len(raw) != movementHeaderBytes+len(data)*4 {
		t.Fatalf("binary is %d bytes, want %d", len(raw), movementHeaderBytes+len(data)*4)
	}
	header := []uint32{
		binary.LittleEndian.Uint32(raw[0:4]),
		binary.LittleEndian.Uint32(raw[4:8]),
		binary.LittleEndian.Uint32(raw[8:12]),
		binary.LittleEndian.Uint32(raw[12:16]),
	}
	if want := []uint32{4, 1000, 40, 2}; header[0] != want[0] || header[1] != want[1] || header[2] != want[2] || header[3] != want[3] {
		t.Fatalf("header = %v, want %v", header, want)
	}

	// The real decoder is the acceptance test.
	bundle := &replay.Bundle{Rounds: []replay.Round{{ResetMs: 1000, EndMs: 2000}}}
	if err := bundle.SetMovementBytes(0, raw); err != nil {
		t.Fatalf("replay rejected the encoded binary: %v", err)
	}
	poses := bundle.PoseAt(0, 1040)
	if !poses[0].Valid || !poses[1].Valid {
		t.Fatalf("decoded poses are not valid: %+v", poses)
	}
	if poses[0].X != 100 || poses[1].X != 100 || poses[1].Y != 10 {
		t.Errorf("decoded poses = %+v, want frame 1 at x=100, slot 1 y=10", poses[:2])
	}
}

// TestEncodeMovementBinaryRejectsBadHeader covers the header values the reader
// would refuse; the encoder must not write them.
func TestEncodeMovementBinaryRejectsBadHeader(t *testing.T) {
	valid := make([]float32, movementSampleFloats)
	cases := []struct {
		name                       string
		numFrames, startMs, stepMs int64
		numPlayers                 int64
		data                       []float32
	}{
		{name: "no frames", numFrames: 0, startMs: 0, stepMs: 40, numPlayers: 1, data: valid},
		{name: "zero step", numFrames: 1, startMs: 0, stepMs: 0, numPlayers: 1, data: valid},
		{name: "no players", numFrames: 1, startMs: 0, stepMs: 40, numPlayers: 0, data: valid},
		{name: "too many players", numFrames: 1, startMs: 0, stepMs: 40, numPlayers: 65, data: valid},
		{name: "negative start", numFrames: 1, startMs: -1, stepMs: 40, numPlayers: 1, data: valid},
		{name: "sample count mismatch", numFrames: 2, startMs: 0, stepMs: 40, numPlayers: 1, data: valid},
		{name: "too many frames", numFrames: maxMovementFrames + 1, startMs: 0, stepMs: 40, numPlayers: 1, data: valid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := encodeMovementBinary(tc.numFrames, tc.startMs, tc.stepMs, tc.numPlayers, tc.data); err == nil {
				t.Fatal("encodeMovementBinary accepted an invalid header")
			}
		})
	}
}

// TestMovementBinaryRejectsOverlongRound checks a round beyond the format's
// frame budget is refused with a matchable error instead of allocating.
func TestMovementBinaryRejectsOverlongRound(t *testing.T) {
	cfg := buildConfig{mapAsset: &assets.MapAsset{XMultiplier: 8e-5, YMultiplier: -8e-5}, frameStep: 40, maxGap: 1000}
	_, err := movementBinary(replay.Round{Index: 0, ResetMs: 0, EndMs: (maxMovementFrames + 1) * 40}, [][]trackPoint{nil}, cfg)
	if !errors.Is(err, ErrRoundTooLong) {
		t.Fatalf("movementBinary error = %v, want ErrRoundTooLong", err)
	}
}
