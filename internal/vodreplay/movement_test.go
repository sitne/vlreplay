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
		{tMs: 1000, u: 0.06, v: 0.03},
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
		{name: "on a sample", tMs: 1000, maxGapMs: 500, wantU: 0.06, wantV: 0.03, wantFound: true},
		{name: "interpolated half way", tMs: 500, maxGapMs: 1000, wantU: 0.03, wantV: 0.015, wantFound: true},
		{name: "after the last sample", tMs: 5400, maxGapMs: 500, wantU: 0, wantV: 1, wantFound: true},
		{name: "far after the last sample", tMs: 5600, maxGapMs: 500, wantFound: false},
		// A 4 s hole is wider than the gap budget: the nearer sample still
		// wins while it is itself inside the budget, otherwise nothing.
		{name: "inside a hole near its start", tMs: 1400, maxGapMs: 500, wantU: 0.06, wantV: 0.03, wantFound: true},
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

// TestMovementBinaryKeepsRespawnAtRoundStart replays a track whose previous
// round ended far from the next round's spawn: the respawn must survive the
// round window's sanitize, or the player pops into the round late.
func TestMovementBinaryKeepsRespawnAtRoundStart(t *testing.T) {
	m := &assets.MapAsset{XMultiplier: 8e-5, YMultiplier: -8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	track := []trackPoint{
		{tMs: 1_000, u: 0.85, v: 0.85},
		{tMs: 2_000, u: 0.85, v: 0.85},
		{tMs: 19_000, u: 0.85, v: 0.85},
		{tMs: 30_000, u: 0.15, v: 0.15},
		{tMs: 32_000, u: 0.23, v: 0.15},
		{tMs: 34_000, u: 0.31, v: 0.15},
	}
	cfg := buildConfig{mapAsset: m, frameStep: 40, maxGap: 2500}
	round := replay.Round{Index: 1, ResetMs: 30_000, EndMs: 36_000}
	raw, err := movementBinary(round, [][]trackPoint{track}, cfg)
	if err != nil {
		t.Fatalf("movementBinary: %v", err)
	}
	bundle := &replay.Bundle{Rounds: []replay.Round{round}}
	if err := bundle.SetMovementBytes(0, raw); err != nil {
		t.Fatalf("replay rejected the encoded binary: %v", err)
	}

	first := bundle.PoseAtMs(0, round.ResetMs)[0]
	if !first.Valid {
		t.Fatal("the respawn frame is not valid: the previous round's tail swallowed it")
	}
	if math.Abs(first.X-4375) > 1 || math.Abs(first.Y-(-4375)) > 1 {
		t.Errorf("respawn frame = (%v, %v), want (4375, -4375)", first.X, first.Y)
	}
	for _, tMs := range []int64{30_040, 30_080} {
		if pose := bundle.PoseAtMs(0, tMs)[0]; !pose.Valid {
			t.Errorf("frame at %d ms is not valid", tMs)
		}
	}
}

func TestMovementBinarySuppressesHalfSecondTeleports(t *testing.T) {
	m := &assets.MapAsset{XMultiplier: 6.5e-5, YMultiplier: -6.5e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	track := []trackPoint{
		{tMs: 0, u: 0.20, v: 0.20},
		{tMs: 400, u: 0.33, v: 0.20},
		{tMs: 600, u: 0.33, v: 0.20},
		{tMs: 800, u: 0.33, v: 0.20},
		{tMs: 1_000, u: 0.33, v: 0.20},
		{tMs: 1_400, u: 0.20, v: 0.20},
		{tMs: 1_600, u: 0.20, v: 0.20},
		{tMs: 1_800, u: 0.20, v: 0.20},
		{tMs: 2_000, u: 0.20, v: 0.20},
		{tMs: 2_400, u: 0.33, v: 0.20},
		{tMs: 2_600, u: 0.33, v: 0.20},
		{tMs: 2_800, u: 0.33, v: 0.20},
		{tMs: 3_000, u: 0.33, v: 0.20},
	}
	cfg := buildConfig{mapAsset: m, frameStep: 40, maxGap: 2500}
	round := replay.Round{Index: 3, ResetMs: 0, EndMs: 4_000}
	raw, err := movementBinary(round, [][]trackPoint{track}, cfg)
	if err != nil {
		t.Fatalf("movementBinary: %v", err)
	}
	numFrames := int64(binary.LittleEndian.Uint32(raw[0:4]))
	startMs := int64(binary.LittleEndian.Uint32(raw[4:8]))
	stepMs := int64(binary.LittleEndian.Uint32(raw[8:12]))
	numPlayers := int64(binary.LittleEndian.Uint32(raw[12:16]))
	if numPlayers != 1 {
		t.Fatalf("binary has %d player slots, want 1", numPlayers)
	}
	lastF := int64(-1)
	lastX, lastY := 0.0, 0.0
	teleports := 0
	validFrames := 0
	for f := int64(0); f < numFrames; f++ {
		off := movementHeaderBytes + int(f*numPlayers*movementSampleFloats)*4
		flags := int32(math.Float32frombits(binary.LittleEndian.Uint32(raw[off+16 : off+20])))
		if flags&flagValid == 0 {
			continue
		}
		x := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[off : off+4])))
		y := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[off+4 : off+8])))
		distance := math.Hypot(x-lastX, y-lastY)
		if lastF >= 0 && (f-lastF)*stepMs <= 500 && distance > 1500 {
			teleports++
			t.Errorf("valid frames at %d ms and %d ms are %.0f cm apart",
				startMs+lastF*stepMs, startMs+f*stepMs, distance)
		}
		lastF, lastX, lastY = f, x, y
		validFrames++
	}
	if validFrames < 20 {
		t.Fatalf("binary has %d valid frames, want a live track", validFrames)
	}
	if teleports != 0 {
		t.Fatalf("found %d teleports between valid frames within 500 ms", teleports)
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

func TestMovementBinaryPreservesLegitimateOmenTeleportAndSnaps(t *testing.T) {
	m := &assets.MapAsset{DisplayName: "Haven", XMultiplier: 7.5e-5, YMultiplier: -7.5e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	uvA := viewer.WorldToRawUV(0, 0, m)
	uvB := viewer.WorldToRawUV(1400, 0, m) // 14m Shrouded Step (< 15m max)
	track := []trackPoint{
		{tMs: 0, u: uvA.U, v: uvA.V},
		{tMs: 500, u: uvA.U, v: uvA.V},
		{tMs: 1000, u: uvB.U, v: uvB.V},
		{tMs: 1500, u: uvB.U, v: uvB.V},
		{tMs: 2000, u: uvB.U, v: uvB.V},
	}
	cfg := buildConfig{
		mapAsset:  m,
		players:   []replay.Player{{DeveloperName: "omen", StartTeam: "attacker"}},
		frameStep: 40,
		maxGap:    2500,
	}
	round := replay.Round{Index: 0, ResetMs: 0, EndMs: 2000}
	raw, err := movementBinary(round, [][]trackPoint{track}, cfg)
	if err != nil {
		t.Fatalf("movementBinary: %v", err)
	}
	bundle := &replay.Bundle{Rounds: []replay.Round{round}}
	if err := bundle.SetMovementBytes(0, raw); err != nil {
		t.Fatalf("SetMovementBytes: %v", err)
	}
	// Midpoint before TP (t=760ms) must stay at origin, not glide mid-air to x=700.
	pre := bundle.PoseAtMs(0, 760)[0]
	if !pre.Valid || math.Abs(pre.X-0) > 10 {
		t.Fatalf("pre-TP pose at 760ms = %+v, want snap-held near (0,0)", pre)
	}
	// Arrival at t=1000ms must snap cleanly to destination (1400, 0).
	post := bundle.PoseAtMs(0, 1000)[0]
	if !post.Valid || math.Abs(post.X-1400) > 10 {
		t.Fatalf("post-TP pose at 1000ms = %+v, want snapped near (1400,0)", post)
	}
}

func TestMovementBinaryPreservesBindTeleporterForNormalAgent(t *testing.T) {
	m := &assets.MapAsset{
		DisplayName:  "Bind",
		MapURL:       "/Game/Maps/Duality/Duality",
		XMultiplier:  5.9e-5,
		YMultiplier:  -5.9e-5,
		XScalarToAdd: 0.576941,
		YScalarToAdd: 0.967566,
	}
	uvIn := viewer.WorldToRawUV(7650, -3200, m)
	uvOut := viewer.WorldToRawUV(3100, 4950, m)
	track := []trackPoint{
		{tMs: 0, u: uvIn.U, v: uvIn.V},
		{tMs: 500, u: uvOut.U, v: uvOut.V},
		{tMs: 1000, u: uvOut.U, v: uvOut.V},
		{tMs: 1500, u: uvOut.U, v: uvOut.V},
	}
	cfg := buildConfig{
		mapAsset:  m,
		players:   []replay.Player{{DeveloperName: "sova", StartTeam: "attacker"}},
		frameStep: 40,
		maxGap:    2500,
	}
	round := replay.Round{Index: 0, ResetMs: 0, EndMs: 1500}
	raw, err := movementBinary(round, [][]trackPoint{track}, cfg)
	if err != nil {
		t.Fatalf("movementBinary: %v", err)
	}
	bundle := &replay.Bundle{Rounds: []replay.Round{round}}
	if err := bundle.SetMovementBytes(0, raw); err != nil {
		t.Fatalf("SetMovementBytes: %v", err)
	}
	post := bundle.PoseAtMs(0, 520)[0]
	if !post.Valid || math.Hypot(post.X-3100, post.Y-4950) > 25 {
		t.Fatalf("Bind TP pose = %+v, want near (3100, 4950)", post)
	}
}

func TestMovementBinaryRejectsOmenBounceBackSpike(t *testing.T) {
	m := &assets.MapAsset{DisplayName: "Haven", XMultiplier: 7.5e-5, YMultiplier: -7.5e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	uvA := viewer.WorldToRawUV(0, 0, m)
	uvB := viewer.WorldToRawUV(1400, 0, m)
	track := []trackPoint{
		{tMs: 0, u: uvA.U, v: uvA.V},
		{tMs: 400, u: uvB.U, v: uvB.V}, // 1-frame bounce-back spike
		{tMs: 800, u: uvA.U, v: uvA.V},
		{tMs: 1200, u: uvA.U, v: uvA.V},
	}
	cfg := buildConfig{
		mapAsset:  m,
		players:   []replay.Player{{DeveloperName: "omen", StartTeam: "attacker"}},
		frameStep: 40,
		maxGap:    2500,
	}
	round := replay.Round{Index: 0, ResetMs: 0, EndMs: 1200}
	raw, err := movementBinary(round, [][]trackPoint{track}, cfg)
	if err != nil {
		t.Fatalf("movementBinary: %v", err)
	}
	bundle := &replay.Bundle{Rounds: []replay.Round{round}}
	if err := bundle.SetMovementBytes(0, raw); err != nil {
		t.Fatalf("SetMovementBytes: %v", err)
	}
	mid := bundle.PoseAtMs(0, 400)[0]
	if !mid.Valid || math.Abs(mid.X-0) > 25 {
		t.Fatalf("bounce-back spike leaked at 400ms: %+v", mid)
	}
}

func TestResolveRoundTrajectoriesRepairsTeammateCrossingSwap(t *testing.T) {
	m := &assets.MapAsset{DisplayName: "Sunset", XMultiplier: 7.8e-5, YMultiplier: -7.8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	pt := func(tMs int64, wx, wy float64) trackPoint {
		uv := viewer.WorldToRawUV(wx, wy, m)
		return trackPoint{tMs: tMs, u: uv.U, v: uv.V}
	}
	// Player 0 moves East (+X), Player 1 moves North (+Y); they cross near (0,0)
	// at t=1000ms and their tracker IDs mistakenly swap at t=2000ms and t=3000ms.
	track0 := []trackPoint{
		pt(0, -500, 0),
		pt(1000, 0, 0),
		pt(2000, 0, 500),  // actually player 1
		pt(3000, 0, 1000), // actually player 1
	}
	track1 := []trackPoint{
		pt(0, 0, -500),
		pt(1000, 100, 0),
		pt(2000, 500, 0),  // actually player 0
		pt(3000, 1000, 0), // actually player 0
	}
	cfg := buildConfig{
		mapAsset: m,
		players: []replay.Player{
			{DeveloperName: "sova", StartTeam: "attacker"},
			{DeveloperName: "cypher", StartTeam: "attacker"},
		},
		frameStep: 40,
		maxGap:    2500,
	}
	round := replay.Round{Index: 0, ResetMs: 0, EndMs: 3000}
	resolved := resolveRoundTrajectories(round, [][]trackPoint{track0, track1}, cfg)
	end0 := resolved[0][len(resolved[0])-1]
	end1 := resolved[1][len(resolved[1])-1]
	if math.Hypot(end0.worldX-1000, end0.worldY-0) > 100 {
		t.Fatalf("player 0 end = (%.0f, %.0f), want repaired East trajectory near (1000, 0)", end0.worldX, end0.worldY)
	}
	if math.Hypot(end1.worldX-0, end1.worldY-1000) > 100 {
		t.Fatalf("player 1 end = (%.0f, %.0f), want repaired North trajectory near (0, 1000)", end1.worldX, end1.worldY)
	}
}

func TestMovementBinaryOcclusionGapDoesNotCauseMidpointSnapTeleport(t *testing.T) {
	m := &assets.MapAsset{DisplayName: "Sunset", XMultiplier: 7.8e-5, YMultiplier: -7.8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	uvA := viewer.WorldToRawUV(0, 0, m)
	uvB := viewer.WorldToRawUV(1800, 0, m) // 18m walked over 3.5s occlusion (> maxGap 2.5s)
	track := []trackPoint{
		{tMs: 0, u: uvA.U, v: uvA.V},
		{tMs: 500, u: uvA.U, v: uvA.V},
		{tMs: 4000, u: uvB.U, v: uvB.V},
		{tMs: 4500, u: uvB.U, v: uvB.V},
	}
	cfg := buildConfig{
		mapAsset:  m,
		players:   []replay.Player{{DeveloperName: "Hunter", AgentName: "Sova", StartTeam: "defender"}},
		frameStep: 40,
		maxGap:    2500,
	}
	round := replay.Round{Index: 0, ResetMs: 0, EndMs: 4500}
	raw, err := movementBinary(round, [][]trackPoint{track}, cfg)
	if err != nil {
		t.Fatalf("movementBinary: %v", err)
	}
	bundle := &replay.Bundle{Rounds: []replay.Round{round}}
	if err := bundle.SetMovementBytes(0, raw); err != nil {
		t.Fatalf("SetMovementBytes: %v", err)
	}
	// Midpoint of the 3.5s occlusion must be unobserved (Valid==false), never a 40ms 18m teleport!
	if mid := bundle.PoseAtMs(0, 2240)[0]; mid.Valid {
		t.Fatalf("occlusion midpoint should be invalid/unobserved, got %+v", mid)
	}
}

func TestMovementBinaryEnforcesRoundChargeAndCooldownLimits(t *testing.T) {
	m := &assets.MapAsset{DisplayName: "Summit", XMultiplier: 7.5e-5, YMultiplier: -7.5e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	pt := func(tMs int64, wx, wy float64) trackPoint {
		uv := viewer.WorldToRawUV(wx, wy, m)
		return trackPoint{tMs: tMs, u: uv.U, v: uv.V}
	}
	// Chamber Rendezvous has a 30s cooldown: a second 20m TP only 4s later must be rejected!
	track := []trackPoint{
		pt(0, 0, 0),
		pt(500, 2000, 0), // 1st legal Rendezvous (settled)
		pt(1000, 2000, 0),
		pt(1500, 2000, 0),
		pt(4500, 4000, 0), // 2nd 20m TP only 4s later (< 30s cooldown) -> rejected
		pt(5000, 4000, 0),
		pt(5500, 4000, 0),
	}
	cfg := buildConfig{
		mapAsset:  m,
		players:   []replay.Player{{DeveloperName: "Deadeye", AgentName: "Chamber", StartTeam: "defender"}},
		frameStep: 40,
		maxGap:    2500,
	}
	round := replay.Round{Index: 0, ResetMs: 0, EndMs: 5500}
	resolved := resolveRoundTrajectories(round, [][]trackPoint{track}, cfg)
	tpCount := 0
	for _, p := range resolved[0] {
		if p.ruleTag == "ability:rendezvous" {
			tpCount++
		}
	}
	if tpCount != 1 {
		t.Fatalf("chamber rendezvous count within 5.5s = %d, want 1 (cooldown 30s)", tpCount)
	}
}

func TestMovementBinaryDropsPreRoundRespawnGhost(t *testing.T) {
	m := &assets.MapAsset{DisplayName: "Sunset", XMultiplier: 7.8e-5, YMultiplier: -7.8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	pt := func(tMs int64, wx, wy float64) trackPoint {
		uv := viewer.WorldToRawUV(wx, wy, m)
		return trackPoint{tMs: tMs, u: uv.U, v: uv.V}
	}
	// Previous round tail at t=9500 (x=4500) -> next round respawn at t=10500 (x=-4500), 90m apart.
	// ResetMs is 10000: frames in [10000, 10500) must NOT carry the previous round's (4500, 0) ghost!
	track := []trackPoint{
		pt(9000, 4500, 0),
		pt(9500, 4500, 0),
		pt(10500, -4500, 0),
		pt(11000, -4500, 0),
	}
	cfg := buildConfig{
		mapAsset:  m,
		players:   []replay.Player{{DeveloperName: "Thorne", AgentName: "Sage", StartTeam: "defender"}},
		frameStep: 40,
		maxGap:    2500,
	}
	round := replay.Round{Index: 1, ResetMs: 10000, EndMs: 11000}
	raw, err := movementBinary(round, [][]trackPoint{track}, cfg)
	if err != nil {
		t.Fatalf("movementBinary: %v", err)
	}
	bundle := &replay.Bundle{Rounds: []replay.Round{round}}
	if err := bundle.SetMovementBytes(0, raw); err != nil {
		t.Fatalf("SetMovementBytes: %v", err)
	}
	// Every valid frame in the new round must already be near spawn (-4500, 0), never the old (4500, 0).
	for tMs := int64(10000); tMs <= 11000; tMs += 40 {
		pose := bundle.PoseAtMs(0, tMs)[0]
		if pose.Valid && math.Abs(pose.X-(-4500)) > 50 {
			t.Fatalf("frame at %dms leaked previous-round ghost position %+v", tMs, pose)
		}
	}
}
