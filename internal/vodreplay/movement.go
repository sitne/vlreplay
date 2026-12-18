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
	// openingPoseBackfillMs bounds how far before a player's first confirmed
	// sample their opening pose may be filled. It covers the longest observed
	// delayed first detection (about 24 s on a stream-start round).
	openingPoseBackfillMs int64 = 30_000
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

// walkEnvelope is an alive player's physically possible travel budget: the
// agent's maximum normal speed plus the tracker's margin, on the same scale the
// trajectory lint measures a walkable gap with.
type walkEnvelope struct {
	maxSpeedCmPerSec float64
	marginCm         float64
	nav              *navGrid
	mapAsset         *assets.MapAsset
}

// reachCm is how far the player can travel in dtMs.
func (w walkEnvelope) reachCm(dtMs int64) float64 {
	return w.maxSpeedCmPerSec*float64(dtMs)/1000.0 + w.marginCm
}

// movementBinary encodes one round's movement track for every player slot.
//
// The frame grid starts at the round's reset time and steps at cfg.frameStep for
// as long as the round lasts. An observed or walkable interpolated position is
// marked valid; an alive player the tracker lost keeps their last confirmed
// coordinates with the valid bit clear, so the viewer can draw an estimated
// icon instead of dropping them from the map. A confirmed death is the zero
// pose with the valid bit clear, because the death cross marks the spot. Facing
// comes from the marker's observed facing vector when the tracker reported one,
// otherwise 0; z is 0 because the minimap carries no height.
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
	spec := replay.DefaultMobilitySpec()
	buffByTeam := teamSpeedBuffByStartTeam(cfg.players)
	var deaths map[int]int64
	if round.Index >= 0 && round.Index < len(cfg.deathByRound) {
		deaths = cfg.deathByRound[round.Index]
	}
	data := make([]float32, numFrames*int64(numPlayers)*movementSampleFloats)
	for slot := 0; slot < numPlayers; slot++ {
		cleanTrack := resolved[slot]
		allowBuff := false
		if slot < len(cfg.players) {
			allowBuff = buffByTeam[cfg.players[slot].StartTeam]
		}
		walk := walkEnvelope{
			maxSpeedCmPerSec: replay.AgentMaxNormalSpeedCmPerSec(spec, playerAgentKey(cfg.players, slot), allowBuff),
			marginCm:         spec.TrackerMarginCm,
			nav:              cfg.nav,
			mapAsset:         cfg.mapAsset,
		}
		deathMs, dead := deaths[slot]
		dead = dead && deathMs > 0
		reviveMs := int64(0)
		hasRevive := false
		if dead {
			for _, point := range cleanTrack {
				if point.tMs > deathMs+250 && point.tMs <= round.EndMs {
					reviveMs, hasRevive = point.tMs, true
					break
				}
			}
		}
		lastYaw := 0.0
		lastX, lastY := 0.0, 0.0
		hasLast := false
		// A player whose first detection lands a few seconds into a round is
		// still alive at the opening. Hold their first confirmed pose back to
		// the round reset (bounded so a late round-entry cannot paint the whole
		// round) instead of leaving the slot empty until the tracker first sees
		// them. This is the opening-round counterpart of the last-confirmed
		// hold below: all ten agents are on the map from frame one.
		firstX, firstY, firstYaw, firstT := 0.0, 0.0, 0.0, int64(0)
		hasFirst := len(cleanTrack) > 0
		if hasFirst {
			first := cleanTrack[0]
			firstX, firstY, firstT = first.worldX, first.worldY, first.tMs
			firstYaw = lastYaw
			if yaw, hasYaw := sampleResolvedYawAt(cleanTrack, first.tMs, cfg.maxGap, cfg.mapAsset); hasYaw {
				firstYaw = yaw
			}
		}
		for f := int64(0); f < numFrames; f++ {
			offset := (f*int64(numPlayers) + int64(slot)) * movementSampleFloats
			tMs := round.ResetMs + f*cfg.frameStep
			if dead && tMs >= deathMs && (!hasRevive || tMs < reviveMs) {
				continue
			}
			if x, y, valid := sampleResolvedTrackAt(cleanTrack, tMs, cfg.maxGap, walk); valid &&
				isFinite(x) && isFinite(y) {
				lastX, lastY, hasLast = x, y, true
				if yaw, hasYaw := sampleResolvedYawAt(cleanTrack, tMs, cfg.maxGap, cfg.mapAsset); hasYaw {
					lastYaw = yaw
				}
				data[offset] = float32(x)
				data[offset+1] = float32(y)
				data[offset+3] = float32(lastYaw)
				data[offset+4] = float32(flagValid)
				continue
			}
			if !hasLast {
				if hasFirst && firstT > tMs && firstT-tMs <= openingPoseBackfillMs {
					data[offset] = float32(firstX)
					data[offset+1] = float32(firstY)
					data[offset+3] = float32(firstYaw)
					data[offset+4] = float32(flagValid)
				}
				continue
			}
			// An alive player the tracker lost is written at their last
			// confirmed spot with the valid bit clear: the viewer draws an
			// estimated icon there, so four or five agents do not vanish
			// during a short dropout.
			data[offset] = float32(lastX)
			data[offset+1] = float32(lastY)
			data[offset+3] = float32(lastYaw)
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

const ultTeleportWindowMs = int64(6000)

type ultTeleportGate struct {
	consumptions []int64
	used         []bool
}

func newUltTeleportGate(t *ultRoundTelemetry) *ultTeleportGate {
	if t == nil || t.observed == 0 {
		return nil
	}
	return &ultTeleportGate{consumptions: t.consumptions, used: make([]bool, len(t.consumptions))}
}

func (c buildConfig) ultGate(roundIndex, slot int) *ultTeleportGate {
	if roundIndex < 0 || roundIndex >= len(c.ultByRound) || slot < 0 {
		return nil
	}
	return newUltTeleportGate(c.ultByRound[roundIndex][slot])
}

func (g *ultTeleportGate) match(tMs int64) int {
	if g == nil {
		return -1
	}
	best, bestDelta := -1, ultTeleportWindowMs+1
	for i, at := range g.consumptions {
		if g.used[i] {
			continue
		}
		delta := absI64(tMs - at)
		if delta <= ultTeleportWindowMs && delta < bestDelta {
			best, bestDelta = i, delta
		}
	}
	return best
}

func (g *ultTeleportGate) claim(window int) {
	if g != nil && window >= 0 && window < len(g.used) {
		g.used[window] = true
	}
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
