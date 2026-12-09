package vodreplay

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

// Movement binary layout, mirroring the reader in internal/replay/movement.go: a
// 16-byte header (numFrames, startMs, stepMs, numPlayers, all little-endian
// uint32) followed by numFrames*numPlayers*5 little-endian float32 per frame and
// player (x, y, z, yaw, flags).
const (
	movementHeaderBytes        = 16
	movementSampleFloats       = 5
	flagValid            int32 = 1
)

// Calibration fallbacks that viewer.WorldToRawUV applies to a map asset with no
// usable multipliers. They live here so the inverse stays the exact inverse for
// the same asset.
const (
	fallbackXMultiplier = 8e-5
	fallbackYMultiplier = -8e-5
)

// trackPoint is one tracked position on the analysis clock, in the normalised
// map coordinates (0..1) that vodanalyze.Analysis reports.
type trackPoint struct {
	tMs      int64
	u, v     float64
	viewDX   float64
	viewDY   float64
	viewConf float64
}

// normToWorld converts a normalised map coordinate back into VALORANT world
// centimetres. It is the inverse of viewer.WorldToRawUV:
//
//	u = worldY*xMultiplier + xScalarToAdd
//
// with the same fallback multipliers for a map whose asset carries none. It
// reports false for a point that cannot be projected.
func normToWorld(u, v float64, m *assets.MapAsset) (float64, float64, bool) {
	if m == nil || !isFinite(u) || !isFinite(v) {
		return 0, 0, false
	}
	xm, ym := m.XMultiplier, m.YMultiplier
	if xm == 0 || math.IsNaN(xm) || math.IsInf(xm, 0) {
		xm = fallbackXMultiplier
	}
	if ym == 0 || math.IsNaN(ym) || math.IsInf(ym, 0) {
		ym = fallbackYMultiplier
	}
	worldX := (v - m.YScalarToAdd) / ym
	worldY := (u - m.XScalarToAdd) / xm
	if !isFinite(worldX) || !isFinite(worldY) {
		return 0, 0, false
	}
	return worldX, worldY, true
}

// movementBinary encodes one round's movement track for every player slot.
//
// The frame grid starts at the round's reset time and steps at cfg.frameStep for
// as long as the round lasts. A frame whose interpolated position projects into
// the map is marked valid; one that does not is written as the zero pose with
// the valid bit clear. The reader and viewer already treat an invalid (0, 0)
// pose as "not shown", so an occluded or dead player disappears instead of
// leaving a frozen ghost dot at their last known position. Facing comes from the
// marker's observed facing vector when the tracker reported one, otherwise 0; z
// is 0 because the minimap carries no height.
func movementBinary(round replay.Round, tracks [][]trackPoint, cfg buildConfig) ([]byte, error) {
	numPlayers := len(tracks)
	if numPlayers == 0 || numPlayers > maxRosterPlayers {
		return nil, fmt.Errorf("%w: %d player slots", ErrTooManyPlayers, numPlayers)
	}
	span := round.EndMs - round.ResetMs
	if span < 0 {
		span = 0
	}
	numFrames := span/cfg.frameStep + 1
	if numFrames > maxMovementFrames {
		return nil, fmt.Errorf("%w: round %d is %d ms long, which needs %d frames at %d ms",
			ErrRoundTooLong, round.Index, span, numFrames, cfg.frameStep)
	}

	resolved := resolveRoundTrajectories(round, tracks, cfg)
	data := make([]float32, numFrames*int64(numPlayers)*movementSampleFloats)
	for slot := 0; slot < numPlayers; slot++ {
		cleanTrack := resolved[slot]
		lastYaw := 0.0
		for f := int64(0); f < numFrames; f++ {
			offset := (f*int64(numPlayers) + int64(slot)) * movementSampleFloats
			tMs := round.ResetMs + f*cfg.frameStep
			x, y, ok := sampleResolvedTrackAt(cleanTrack, tMs, cfg.maxGap)
			if !ok || !isFinite(x) || !isFinite(y) {
				// Unobserved, occluded or dead: a zero pose with the valid
				// bit clear. Holding the last position here drew a frozen
				// ghost dot at the player's last known spot for the rest of
				// the round; the viewer hides a (0, 0) invalid pose.
				continue
			}
			if yaw, hasYaw := sampleResolvedYawAt(cleanTrack, tMs, cfg.maxGap, cfg.mapAsset); hasYaw {
				lastYaw = yaw
			}
			data[offset] = float32(x)
			data[offset+1] = float32(y)
			data[offset+3] = float32(lastYaw)
			data[offset+4] = float32(flagValid)
		}
	}
	return encodeMovementBinary(numFrames, round.ResetMs, cfg.frameStep, int64(numPlayers), data)
}

// encodeMovementBinary serialises a movement binary. The caller supplies the
// header values and exactly numFrames*numPlayers*5 samples; the size is checked
// so a corrupt round cannot write a file the reader would refuse.
func encodeMovementBinary(numFrames, startMs, stepMs, numPlayers int64, data []float32) ([]byte, error) {
	switch {
	case numFrames <= 0 || numFrames > maxMovementFrames:
		return nil, fmt.Errorf("%w: %d frames", ErrRoundTooLong, numFrames)
	case stepMs <= 0:
		return nil, fmt.Errorf("vodreplay: movement step %d ms is not positive", stepMs)
	case numPlayers <= 0 || numPlayers > maxRosterPlayers:
		return nil, fmt.Errorf("%w: %d player slots", ErrTooManyPlayers, numPlayers)
	case startMs < 0 || startMs > math.MaxUint32:
		return nil, fmt.Errorf("vodreplay: movement start %d ms does not fit the binary header", startMs)
	}
	if want := numFrames * numPlayers * movementSampleFloats; int64(len(data)) != want {
		return nil, fmt.Errorf("vodreplay: movement data has %d samples, want %d", len(data), want)
	}

	buf := make([]byte, movementHeaderBytes+len(data)*4)
	binary.LittleEndian.PutUint32(buf[0:4], uint32(numFrames))
	binary.LittleEndian.PutUint32(buf[4:8], uint32(startMs))
	binary.LittleEndian.PutUint32(buf[8:12], uint32(stepMs))
	binary.LittleEndian.PutUint32(buf[12:16], uint32(numPlayers))
	for i, sample := range data {
		offset := movementHeaderBytes + i*4
		binary.LittleEndian.PutUint32(buf[offset:offset+4], math.Float32bits(sample))
	}
	return buf, nil
}

// absI64 returns |v|.
func absI64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func rawUVVecToYawDeg(du, dv float64, m *assets.MapAsset) (float64, bool) {
	if m == nil || !isFinite(du) || !isFinite(dv) || (du == 0 && dv == 0) {
		return 0, false
	}
	xm, ym := m.XMultiplier, m.YMultiplier
	if xm == 0 || math.IsNaN(xm) || math.IsInf(xm, 0) {
		xm = fallbackXMultiplier
	}
	if ym == 0 || math.IsNaN(ym) || math.IsInf(ym, 0) {
		ym = fallbackYMultiplier
	}
	yaw := math.Atan2(du/xm, dv/ym) * 180.0 / math.Pi
	if !isFinite(yaw) {
		return 0, false
	}
	return yaw, true
}
