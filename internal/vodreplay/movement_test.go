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

// testSampleIntervalMs is one analysis sample interval at fps.
func testSampleIntervalMs(fps float64) int64 {
	return int64(math.Ceil(1000.0 / fps))
}

// testMaxSampleGapMs is the gap budget Build derives from fps.
func testMaxSampleGapMs(fps float64) int64 {
	if gap := int64(math.Ceil(3.5 * 1000.0 / fps)); gap > DefaultMaxSampleGapMs {
		return gap
	}
	return DefaultMaxSampleGapMs
}

// testWorldReachCm is the farthest a knife-running player can move in dtMs.
func testWorldReachCm(spec replay.MobilitySpec, dtMs int64) float64 {
	return spec.BaseSpeedCmPerSec.KnifeRun*float64(dtMs)/1000.0 + spec.TrackerMarginCm
}

// movementDecodedFrame is one frame of a one-player movement binary, decoded
// straight from the flags rather than through replay's interpolation, so a test
// can tell an unobserved frame from a held one.
type movementDecodedFrame struct {
	tMs   int64
	x, y  float64
	valid bool
}

// decodeMovementFrames decodes a one-player movement binary.
func decodeMovementFrames(t *testing.T, raw []byte) []movementDecodedFrame {
	t.Helper()
	if len(raw) < movementHeaderBytes {
		t.Fatalf("movement binary is %d bytes, want at least %d", len(raw), movementHeaderBytes)
	}
	numFrames := int64(binary.LittleEndian.Uint32(raw[0:4]))
	startMs := int64(binary.LittleEndian.Uint32(raw[4:8]))
	stepMs := int64(binary.LittleEndian.Uint32(raw[8:12]))
	numPlayers := int64(binary.LittleEndian.Uint32(raw[12:16]))
	if numPlayers != 1 {
		t.Fatalf("movement binary has %d player slots, want 1", numPlayers)
	}
	frames := make([]movementDecodedFrame, 0, numFrames)
	for f := int64(0); f < numFrames; f++ {
		off := movementHeaderBytes + int(f*numPlayers*movementSampleFloats)*4
		flags := int32(math.Float32frombits(binary.LittleEndian.Uint32(raw[off+16 : off+20])))
		frames = append(frames, movementDecodedFrame{
			tMs:   startMs + f*stepMs,
			x:     float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[off : off+4]))),
			y:     float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[off+4 : off+8]))),
			valid: flags&flagValid != 0,
		})
	}
	return frames
}

// movementFrameAt returns the decoded frame at tMs.
func movementFrameAt(t *testing.T, frames []movementDecodedFrame, tMs int64) movementDecodedFrame {
	t.Helper()
	for _, fr := range frames {
		if fr.tMs == tMs {
			return fr
		}
	}
	t.Fatalf("movement binary has no frame at %d ms", tMs)
	return movementDecodedFrame{}
}

// testAgentAbility returns one ability from the real mobility catalog.
func testAgentAbility(t *testing.T, spec replay.MobilitySpec, agent, abilityID string) replay.MobilityAbilitySpec {
	t.Helper()
	agentSpec, ok := spec.Agents[agent]
	if !ok {
		t.Fatalf("mobility spec has no agent %q", agent)
	}
	for _, ability := range agentSpec.Abilities {
		if ability.ID == abilityID {
			return ability
		}
	}
	t.Fatalf("mobility spec has no %s ability %q", agent, abilityID)
	return replay.MobilityAbilitySpec{}
}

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
	cfg := buildConfig{mapAsset: m, frameStep: DefaultFrameStepMs, maxGap: testMaxSampleGapMs(2)}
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
	// A hole longer than 1.2 s is left unobserved, so the frames right after
	// the respawn sample carry no invented pose. They must never show the
	// previous round's tail.
	for _, tMs := range []int64{30_040, 30_080} {
		if pose := bundle.PoseAtMs(0, tMs)[0]; pose.Valid && math.Abs(pose.X-4375) > 1 {
			t.Errorf("frame at %d ms = %+v, want unobserved or the spawn pose", tMs, pose)
		}
	}
}

func TestMovementBinarySuppressesHalfSecondTeleports(t *testing.T) {
	spec := replay.DefaultMobilitySpec()
	fps := 2.0
	sampleMs := testSampleIntervalMs(fps)
	maxReachCm := testWorldReachCm(spec, sampleMs)
	jumpCm := spec.BaseSpeedCmPerSec.KnifeRun * 2.0
	if jumpCm <= maxReachCm {
		t.Fatalf("jump %.0f cm is not beyond the %.0f cm a player can cover in one sample",
			jumpCm, maxReachCm)
	}
	m := &assets.MapAsset{XMultiplier: 6.5e-5, YMultiplier: -6.5e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	origin := viewer.WorldToRawUV(0, 0, m)
	jump := viewer.WorldToRawUV(jumpCm, 0, m)
	track := []trackPoint{
		{tMs: 0, u: origin.U, v: origin.V},
		{tMs: 400, u: jump.U, v: jump.V},
		{tMs: 600, u: jump.U, v: jump.V},
		{tMs: 800, u: jump.U, v: jump.V},
		{tMs: 1_000, u: jump.U, v: jump.V},
		{tMs: 1_400, u: origin.U, v: origin.V},
		{tMs: 1_600, u: origin.U, v: origin.V},
		{tMs: 1_800, u: origin.U, v: origin.V},
		{tMs: 2_000, u: origin.U, v: origin.V},
		{tMs: 2_400, u: jump.U, v: jump.V},
		{tMs: 2_600, u: jump.U, v: jump.V},
		{tMs: 2_800, u: jump.U, v: jump.V},
		{tMs: 3_000, u: jump.U, v: jump.V},
	}
	cfg := buildConfig{mapAsset: m, frameStep: DefaultFrameStepMs, maxGap: testMaxSampleGapMs(fps)}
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
		if lastF >= 0 && (f-lastF)*stepMs <= sampleMs && distance > maxReachCm {
			teleports++
			t.Errorf("valid frames at %d ms and %d ms are %.0f cm apart, beyond the %.0f cm one sample allows",
				startMs+lastF*stepMs, startMs+f*stepMs, distance, maxReachCm)
		}
		lastF, lastX, lastY = f, x, y
		validFrames++
	}
	if validFrames < 20 {
		t.Fatalf("binary has %d valid frames, want a live track", validFrames)
	}
	if teleports != 0 {
		t.Fatalf("found %d teleports between valid frames within %d ms", teleports, sampleMs)
	}
}

// TestMovementBinaryRejectsOverlongRound checks a round beyond the format's
// frame budget is refused with a matchable error instead of allocating.
func TestMovementBinaryRejectsOverlongRound(t *testing.T) {
	cfg := buildConfig{mapAsset: &assets.MapAsset{XMultiplier: 8e-5, YMultiplier: -8e-5}, frameStep: DefaultFrameStepMs, maxGap: 1000}
	_, err := movementBinary(replay.Round{Index: 0, ResetMs: 0, EndMs: (maxMovementFrames + 1) * 40}, [][]trackPoint{nil}, cfg)
	if !errors.Is(err, ErrRoundTooLong) {
		t.Fatalf("movementBinary error = %v, want ErrRoundTooLong", err)
	}
}

func TestMovementBinaryPreservesLegitimateOmenTeleportAndSnaps(t *testing.T) {
	spec := replay.DefaultMobilitySpec()
	shroudedStep := testAgentAbility(t, spec, "omen", "shrouded-step")
	distanceCm := shroudedStep.MaxRangeCm * 0.9
	if distanceCm <= testWorldReachCm(spec, testSampleIntervalMs(2)) {
		t.Fatalf("omen teleport %.0f cm is within normal movement", distanceCm)
	}
	m := &assets.MapAsset{DisplayName: "Haven", XMultiplier: 7.5e-5, YMultiplier: -7.5e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	uvA := viewer.WorldToRawUV(0, 0, m)
	uvB := viewer.WorldToRawUV(distanceCm, 0, m)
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
		frameStep: DefaultFrameStepMs,
		maxGap:    testMaxSampleGapMs(2),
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
	// Midpoint before the teleport must stay at the origin, not glide mid-air.
	pre := bundle.PoseAtMs(0, 760)[0]
	if !pre.Valid || math.Abs(pre.X-0) > 10 {
		t.Fatalf("pre-TP pose at 760ms = %+v, want snap-held near (0,0)", pre)
	}
	post := bundle.PoseAtMs(0, 1000)[0]
	if !post.Valid || math.Abs(post.X-distanceCm) > 10 {
		t.Fatalf("post-TP pose at 1000ms = %+v, want snapped near (%.0f,0)", post, distanceCm)
	}
}

func TestMovementBinaryPreservesBindTeleporterForNormalAgent(t *testing.T) {
	spec := replay.DefaultMobilitySpec()
	links := spec.MapLinks["bind"]
	if len(links) == 0 {
		t.Fatal("mobility spec declares no Bind teleporter")
	}
	link := links[0]
	m := &assets.MapAsset{
		DisplayName:  "Bind",
		MapURL:       "/Game/Maps/Duality/Duality",
		XMultiplier:  5.9e-5,
		YMultiplier:  -5.9e-5,
		XScalarToAdd: 0.576941,
		YScalarToAdd: 0.967566,
	}
	uvIn := viewer.WorldToRawUV(link.FromCm[0], link.FromCm[1], m)
	uvOut := viewer.WorldToRawUV(link.ToCm[0], link.ToCm[1], m)
	track := []trackPoint{
		{tMs: 0, u: uvIn.U, v: uvIn.V},
		{tMs: 500, u: uvOut.U, v: uvOut.V},
		{tMs: 1000, u: uvOut.U, v: uvOut.V},
		{tMs: 1500, u: uvOut.U, v: uvOut.V},
	}
	cfg := buildConfig{
		mapAsset:  m,
		players:   []replay.Player{{DeveloperName: "sova", StartTeam: "attacker"}},
		frameStep: DefaultFrameStepMs,
		maxGap:    testMaxSampleGapMs(2),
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
	if !post.Valid || math.Hypot(post.X-link.ToCm[0], post.Y-link.ToCm[1]) > 25 {
		t.Fatalf("Bind TP pose = %+v, want near (%.0f, %.0f)", post, link.ToCm[0], link.ToCm[1])
	}
}

func TestMovementBinaryRejectsOmenBounceBackSpike(t *testing.T) {
	spec := replay.DefaultMobilitySpec()
	shroudedStep := testAgentAbility(t, spec, "omen", "shrouded-step")
	spikeCm := shroudedStep.MaxRangeCm * 0.9
	if spikeCm <= testWorldReachCm(spec, 400) {
		t.Fatalf("bounce-back spike %.0f cm is within normal movement", spikeCm)
	}
	m := &assets.MapAsset{DisplayName: "Haven", XMultiplier: 7.5e-5, YMultiplier: -7.5e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	uvA := viewer.WorldToRawUV(0, 0, m)
	uvB := viewer.WorldToRawUV(spikeCm, 0, m)
	track := []trackPoint{
		{tMs: 0, u: uvA.U, v: uvA.V},
		{tMs: 400, u: uvB.U, v: uvB.V}, // 1-frame bounce-back spike
		{tMs: 800, u: uvA.U, v: uvA.V},
		{tMs: 1200, u: uvA.U, v: uvA.V},
	}
	cfg := buildConfig{
		mapAsset:  m,
		players:   []replay.Player{{DeveloperName: "omen", StartTeam: "attacker"}},
		frameStep: DefaultFrameStepMs,
		maxGap:    testMaxSampleGapMs(2),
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
		frameStep: DefaultFrameStepMs,
		maxGap:    testMaxSampleGapMs(2),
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
	spec := replay.DefaultMobilitySpec()
	fps := 2.0
	frameStep := DefaultFrameStepMs
	maxGapMs := testMaxSampleGapMs(fps)
	occlusionMs := maxGapMs + 1000
	distanceCm := spec.BaseSpeedCmPerSec.KnifeRun * float64(occlusionMs) / 1000.0
	m := &assets.MapAsset{DisplayName: "Sunset", XMultiplier: 7.8e-5, YMultiplier: -7.8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	uvA := viewer.WorldToRawUV(0, 0, m)
	uvB := viewer.WorldToRawUV(distanceCm, 0, m)
	startMs := int64(0)
	track := []trackPoint{
		{tMs: startMs, u: uvA.U, v: uvA.V},
		{tMs: startMs + 500, u: uvA.U, v: uvA.V},
		{tMs: startMs + 500 + occlusionMs, u: uvB.U, v: uvB.V},
		{tMs: startMs + 1000 + occlusionMs, u: uvB.U, v: uvB.V},
	}
	cfg := buildConfig{
		mapAsset:  m,
		players:   []replay.Player{{DeveloperName: "Hunter", AgentName: "Sova", StartTeam: "defender"}},
		frameStep: frameStep,
		maxGap:    maxGapMs,
	}
	round := replay.Round{Index: 0, ResetMs: 0, EndMs: startMs + 1000 + occlusionMs}
	raw, err := movementBinary(round, [][]trackPoint{track}, cfg)
	if err != nil {
		t.Fatalf("movementBinary: %v", err)
	}
	bundle := &replay.Bundle{Rounds: []replay.Round{round}}
	if err := bundle.SetMovementBytes(0, raw); err != nil {
		t.Fatalf("SetMovementBytes: %v", err)
	}
	midFrame := startMs + 500 + (occlusionMs/2/frameStep)*frameStep
	if mid := bundle.PoseAtMs(0, midFrame)[0]; mid.Valid {
		t.Fatalf("occlusion midpoint at %d ms should be invalid/unobserved, got %+v", midFrame, mid)
	}
}

// TestMovementBinaryGapReacquireDoesNotEmit40msTeleport pins the distinction
// between an occlusion reacquire and a genuine teleport: a gap-tagged reacquire
// after >=1.5s of occlusion must leave the interval before it unobserved (not
// hold the pre-gap point until the reacquire frame, which reads as a 40ms
// teleport), while a legitimate Chamber/Omen ability teleport still snaps at one
// frame step.
func TestMovementBinaryGapReacquireDoesNotEmit40msTeleport(t *testing.T) {
	spec := replay.DefaultMobilitySpec()
	m := &assets.MapAsset{DisplayName: "Sunset", XMultiplier: 7.8e-5, YMultiplier: -7.8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	pt := func(tMs int64, wx, wy float64) trackPoint {
		uv := viewer.WorldToRawUV(wx, wy, m)
		return trackPoint{tMs: tMs, u: uv.U, v: uv.V}
	}

	t.Run("gap reacquire stays unobserved", func(t *testing.T) {
		const (
			anchorX = 0.0
			// 10 m over 1.5 s is 673*1.5 + 220 = 12.3 m of reach for a
			// knife-running agent, so it is a physically possible reacquire.
			// A 20 m reacquire would need >= 2.7 s of occlusion, not 1.5 s.
			reacquireX  = 1000.0
			lastSeenMs  = int64(500)
			reacquireMs = int64(2000) // 1.5 s with no samples
			roundEndMs  = reacquireMs + 1000
		)
		track := []trackPoint{
			pt(0, anchorX, 0),
			pt(lastSeenMs, anchorX, 0),
			pt(reacquireMs, reacquireX, 0),
			pt(reacquireMs+500, reacquireX, 0),
			pt(roundEndMs, reacquireX, 0),
		}
		cfg := buildConfig{
			mapAsset:  m,
			players:   []replay.Player{{DeveloperName: "cypher", StartTeam: "defender"}},
			frameStep: DefaultFrameStepMs,
			maxGap:    DefaultMaxSampleGapMs,
		}
		round := replay.Round{Index: 0, ResetMs: 0, EndMs: roundEndMs}
		raw, err := movementBinary(round, [][]trackPoint{track}, cfg)
		if err != nil {
			t.Fatalf("movementBinary: %v", err)
		}
		frames := decodeMovementFrames(t, raw)

		// The 1500 ms gap exceeds the 1200 ms interpolation cap, so no
		// interpolation glides the player across it; everything from the
		// last seen sample (plus at most the 600 ms edge hold) until the
		// reacquire is unobserved.
		for _, fr := range frames {
			if fr.tMs >= 920 && fr.tMs < reacquireMs && fr.valid {
				t.Fatalf("frame at %d ms is valid (%v,%v) during the occlusion; want unobserved until %d ms",
					fr.tMs, fr.x, fr.y, reacquireMs)
			}
		}
		if fr := movementFrameAt(t, frames, reacquireMs); !fr.valid || math.Abs(fr.x-reacquireX) > 25 {
			t.Fatalf("reacquire frame at %d ms = %+v, want valid near (%.0f,0)", reacquireMs, fr, reacquireX)
		}

		// No two valid frames one frame step apart may carry the jump.
		last := movementDecodedFrame{tMs: -1}
		for _, fr := range frames {
			if !fr.valid {
				continue
			}
			if last.tMs >= 0 && fr.tMs-last.tMs <= DefaultFrameStepMs &&
				math.Hypot(fr.x-last.x, fr.y-last.y) > 1000 {
				t.Fatalf("valid frames at %d ms and %d ms are %.0f cm apart: a 40ms gap teleport",
					last.tMs, fr.tMs, math.Hypot(fr.x-last.x, fr.y-last.y))
			}
			last = fr
		}
	})

	t.Run("ability teleport still snaps", func(t *testing.T) {
		rendezvous := testAgentAbility(t, spec, "chamber", "rendezvous")
		distanceCm := rendezvous.MaxRangeCm * 0.8
		if distanceCm <= testWorldReachCm(spec, 500) {
			t.Fatalf("rendezvous jump %.0f cm is within normal movement", distanceCm)
		}
		track := []trackPoint{
			pt(0, 0, 0),
			pt(500, 0, 0),
			pt(1000, distanceCm, 0),
			pt(1500, distanceCm, 0),
			pt(2000, distanceCm, 0),
		}
		cfg := buildConfig{
			mapAsset:  m,
			players:   []replay.Player{{DeveloperName: "Deadeye", AgentName: "Chamber", StartTeam: "defender"}},
			frameStep: DefaultFrameStepMs,
			maxGap:    DefaultMaxSampleGapMs,
		}
		round := replay.Round{Index: 0, ResetMs: 0, EndMs: 2000}
		raw, err := movementBinary(round, [][]trackPoint{track}, cfg)
		if err != nil {
			t.Fatalf("movementBinary: %v", err)
		}
		frames := decodeMovementFrames(t, raw)
		pre := movementFrameAt(t, frames, 960)
		if !pre.valid || math.Abs(pre.x-0) > 25 {
			t.Fatalf("pre-TP frame at 960 ms = %+v, want held near (0,0)", pre)
		}
		post := movementFrameAt(t, frames, 1000)
		if !post.valid || math.Abs(post.x-distanceCm) > 25 {
			t.Fatalf("post-TP frame at 1000 ms = %+v, want snapped near (%.0f,0)", post, distanceCm)
		}
	})
}

// TestMovementBinaryRejectsMaxGapBounceBackSpike covers the Sunset slot-7 Omen
// case: a false 21m jump that holds for ~2520ms (right at the sample-gap budget)
// and then returns to the original anchor must be rejected as a bounce-back
// spike instead of becoming a teleport plus a reacquire.
func TestMovementBinaryRejectsMaxGapBounceBackSpike(t *testing.T) {
	const (
		anchorX      = 0.0
		spikeX       = 2100.0 // 21 m, beyond Omen's real shrouded-step range
		spikeMs      = int64(720)
		holdMs       = int64(2520) // near DefaultMaxSampleGapMs
		returnMs     = spikeMs + holdMs
		sampleStepMs = int64(360)
	)
	m := &assets.MapAsset{DisplayName: "Sunset", XMultiplier: 7.8e-5, YMultiplier: -7.8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	pt := func(tMs int64, wx, wy float64) trackPoint {
		uv := viewer.WorldToRawUV(wx, wy, m)
		return trackPoint{tMs: tMs, u: uv.U, v: uv.V}
	}
	track := []trackPoint{
		pt(0, anchorX, 0),
		pt(spikeMs-sampleStepMs, anchorX, 0),
		pt(spikeMs, spikeX, 0),
	}
	for tMs := spikeMs + sampleStepMs; tMs < returnMs; tMs += sampleStepMs {
		track = append(track, pt(tMs, spikeX, 0))
	}
	track = append(track,
		pt(returnMs, anchorX, 0),
		pt(returnMs+sampleStepMs, anchorX, 0),
		pt(returnMs+2*sampleStepMs, anchorX, 0),
	)
	cfg := buildConfig{
		mapAsset:  m,
		players:   []replay.Player{{DeveloperName: "omen", StartTeam: "attacker"}},
		frameStep: DefaultFrameStepMs,
		maxGap:    DefaultMaxSampleGapMs,
	}
	round := replay.Round{Index: 0, ResetMs: 0, EndMs: returnMs + 2*sampleStepMs}
	raw, err := movementBinary(round, [][]trackPoint{track}, cfg)
	if err != nil {
		t.Fatalf("movementBinary: %v", err)
	}
	frames := decodeMovementFrames(t, raw)

	// The whole false-hold window must stay at the original anchor: the spike
	// sample is filtered, not rendered as a teleport.
	for _, fr := range frames {
		if fr.tMs < spikeMs || fr.tMs >= returnMs || !fr.valid {
			continue
		}
		if math.Abs(fr.x-anchorX) > 500 {
			t.Fatalf("false spike leaked at %d ms: %+v, want near (%.0f,0)", fr.tMs, fr, anchorX)
		}
	}
	spike := movementFrameAt(t, frames, spikeMs)
	if spike.valid {
		// The rejected spike leaves a >1.2 s hole behind it, which is now
		// honestly unobserved instead of held at the anchor.
		t.Fatalf("frame at the rejected spike time %d ms = %+v, want no invented pose", spikeMs, spike)
	}
	end := movementFrameAt(t, frames, returnMs+sampleStepMs)
	if !end.valid || math.Abs(end.x-anchorX) > 25 {
		t.Fatalf("frame after the bounce-back = %+v, want the track alive at the anchor", end)
	}
}

func TestMovementBinaryEnforcesRoundChargeAndCooldownLimits(t *testing.T) {
	spec := replay.DefaultMobilitySpec()
	rendezvous := testAgentAbility(t, spec, "chamber", "rendezvous")
	distanceCm := rendezvous.MaxRangeCm
	firstJumpMs := int64(1000)
	secondJumpMs := firstJumpMs + rendezvous.CooldownMs/10
	if secondJumpMs-firstJumpMs >= rendezvous.CooldownMs {
		t.Fatalf("second jump at %d ms is outside the %d ms cooldown", secondJumpMs, rendezvous.CooldownMs)
	}
	if distanceCm <= testWorldReachCm(spec, secondJumpMs-2000) {
		t.Fatalf("rendezvous %.0f cm is within normal movement over the test window", distanceCm)
	}
	m := &assets.MapAsset{DisplayName: "Summit", XMultiplier: 7.5e-5, YMultiplier: -7.5e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	pt := func(tMs int64, wx, wy float64) trackPoint {
		uv := viewer.WorldToRawUV(wx, wy, m)
		return trackPoint{tMs: tMs, u: uv.U, v: uv.V}
	}
	track := []trackPoint{
		pt(0, 0, 0),
		pt(500, 0, 0),
		pt(firstJumpMs, distanceCm, 0),
		pt(1500, distanceCm, 0),
		pt(2000, distanceCm, 0),
		pt(secondJumpMs, 0, 0),
		pt(secondJumpMs+500, 0, 0),
	}
	cfg := buildConfig{
		mapAsset:  m,
		players:   []replay.Player{{DeveloperName: "Deadeye", AgentName: "Chamber", StartTeam: "defender"}},
		frameStep: DefaultFrameStepMs,
		maxGap:    testMaxSampleGapMs(2),
	}
	round := replay.Round{Index: 0, ResetMs: 0, EndMs: secondJumpMs + 500}
	resolved := resolveRoundTrajectories(round, [][]trackPoint{track}, cfg)
	tpCount := 0
	for _, p := range resolved[0] {
		if p.ruleTag == "ability:rendezvous" {
			tpCount++
		}
	}
	if tpCount != 1 {
		t.Fatalf("chamber rendezvous count within %d ms = %d, want 1 (cooldown %d ms)",
			round.EndMs, tpCount, rendezvous.CooldownMs)
	}
}

// TestMovementBinaryDoesNotCompressOcclusionGap pins the rendered elapsed time
// across a >1.2 s occlusion: a 2.0 s gap used to be held ~500 ms at both edges,
// which left only 1000 ms between the last pre-gap frame and the first
// reacquire frame. A physically possible 10 m walk over 2.0 s then rendered as
// an impossible 10 m jump in 1.0 s.
func TestMovementBinaryDoesNotCompressOcclusionGap(t *testing.T) {
	spec := replay.DefaultMobilitySpec()
	m := &assets.MapAsset{DisplayName: "Sunset", XMultiplier: 7.8e-5, YMultiplier: -7.8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	pt := func(tMs int64, wx, wy float64) trackPoint {
		uv := viewer.WorldToRawUV(wx, wy, m)
		return trackPoint{tMs: tMs, u: uv.U, v: uv.V}
	}
	const (
		lastSeenMs  = int64(500)
		reacquireMs = int64(2520) // 2.02 s with no samples
		reacquireX  = 1000.0      // reachable: 673 cm/s * 2.0 s + 220 cm margin
		roundEndMs  = int64(3520)
	)
	if reacquireX > testWorldReachCm(spec, reacquireMs-lastSeenMs) {
		t.Fatalf("reacquire %.0f cm is not physically possible in %d ms", reacquireX, reacquireMs-lastSeenMs)
	}
	track := []trackPoint{
		pt(0, 0, 0),
		pt(lastSeenMs, 0, 0),
		pt(reacquireMs, reacquireX, 0),
		pt(reacquireMs+500, reacquireX, 0),
		pt(roundEndMs, reacquireX, 0),
	}
	cfg := buildConfig{
		mapAsset:  m,
		players:   []replay.Player{{DeveloperName: "Hunter", AgentName: "Sova", StartTeam: "defender"}},
		frameStep: DefaultFrameStepMs,
		maxGap:    DefaultMaxSampleGapMs,
	}
	round := replay.Round{Index: 0, ResetMs: 0, EndMs: roundEndMs}
	raw, err := movementBinary(round, [][]trackPoint{track}, cfg)
	if err != nil {
		t.Fatalf("movementBinary: %v", err)
	}
	frames := decodeMovementFrames(t, raw)

	for _, fr := range frames {
		if fr.tMs > lastSeenMs && fr.tMs < reacquireMs && fr.valid {
			t.Fatalf("frame at %d ms is valid (%v,%v) inside the occlusion; want the whole gap unobserved",
				fr.tMs, fr.x, fr.y)
		}
	}
	if fr := movementFrameAt(t, frames, reacquireMs); !fr.valid || math.Abs(fr.x-reacquireX) > 25 {
		t.Fatalf("reacquire frame at %d ms = %+v, want valid near (%.0f,0)", reacquireMs, fr, reacquireX)
	}

	last := movementDecodedFrame{tMs: -1}
	for _, fr := range frames {
		if !fr.valid {
			continue
		}
		if last.tMs >= 0 {
			dtMs := fr.tMs - last.tMs
			if dtMs >= 500 && dtMs <= 1200 {
				reach := testWorldReachCm(spec, dtMs)
				if dist := math.Hypot(fr.x-last.x, fr.y-last.y); dist > reach {
					t.Fatalf("valid frames at %d ms and %d ms are %.0f cm apart in a %d ms window, beyond the %.0f cm reach",
						last.tMs, fr.tMs, dist, dtMs, reach)
				}
			}
		}
		last = fr
	}
}

// TestMovementBinaryBuyPhaseRelocationDoesNotEmit40msSnap pins the round-start
// spawn relocation rule end to end: a cross-map step during the buy phase is an
// unobserved transition, not a from-the-shadows snap. The old edge hold kept the
// stale pre-spawn pose valid until the relocation sample and rendered the whole
// 95 m move as a single 40 ms frame step.
func TestMovementBinaryBuyPhaseRelocationDoesNotEmit40msSnap(t *testing.T) {
	spec := replay.DefaultMobilitySpec()
	m := &assets.MapAsset{DisplayName: "Sunset", XMultiplier: 7.8e-5, YMultiplier: -7.8e-5, XScalarToAdd: 0.5, YScalarToAdd: 0.5}
	pt := func(tMs int64, wx, wy float64) trackPoint {
		uv := viewer.WorldToRawUV(wx, wy, m)
		return trackPoint{tMs: tMs, u: uv.U, v: uv.V}
	}
	const (
		relocationMs = int64(2520)
		spawnX       = 9500.0
		roundEndMs   = int64(3500)
	)
	track := []trackPoint{
		pt(0, 0, 0),
		pt(500, 0, 0),
		pt(1000, 0, 0),
		pt(relocationMs, spawnX, 0),
		pt(3000, spawnX, 0),
		pt(roundEndMs, spawnX, 0),
	}
	cfg := buildConfig{
		mapAsset:  m,
		players:   []replay.Player{{DeveloperName: "wraith", AgentName: "Omen", StartTeam: "defender"}},
		frameStep: DefaultFrameStepMs,
		maxGap:    DefaultMaxSampleGapMs,
	}
	round := replay.Round{Index: 1, ResetMs: 0, BuyEndMs: 5000, EndMs: roundEndMs}
	raw, err := movementBinary(round, [][]trackPoint{track}, cfg)
	if err != nil {
		t.Fatalf("movementBinary: %v", err)
	}
	frames := decodeMovementFrames(t, raw)

	if fr := movementFrameAt(t, frames, relocationMs); !fr.valid || math.Abs(fr.x-spawnX) > 25 {
		t.Fatalf("relocation frame at %d ms = %+v, want valid near (%.0f,0)", relocationMs, fr, spawnX)
	}
	last := movementDecodedFrame{tMs: -1}
	for _, fr := range frames {
		if !fr.valid {
			continue
		}
		if last.tMs >= 0 {
			dtMs := fr.tMs - last.tMs
			if dtMs <= 1200 {
				reach := testWorldReachCm(spec, dtMs)
				if dist := math.Hypot(fr.x-last.x, fr.y-last.y); dist > reach {
					t.Fatalf("valid frames at %d ms and %d ms are %.0f cm apart in %d ms: a 40 ms relocation snap",
						last.tMs, fr.tMs, dist, dtMs)
				}
			}
		}
		last = fr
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
		frameStep: DefaultFrameStepMs,
		maxGap:    testMaxSampleGapMs(2),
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
