package vrf

import (
	"encoding/binary"
	"math"
	"path/filepath"
	"sort"
	"sync"

	"github.com/sitne/vlreplay/internal/replay"
)

const (
	// Hidden/parked character pawn coordinates filtered out by vlrr/vrfkit.
	parkX      = -50000.0
	parkZ      = -49900.0
	parkRadius = 2000.0
)

// movementSample is one 25 Hz pose sample of a player pawn.
type movementSample struct {
	t       int64
	x, y, z float64
	yaw     float64
}

// buildSlotSamples groups movement rows per slot, dropping parked pawns and
// duplicate timestamps (keeping the last sample, as vlrr does).
func buildSlotSamples(movements []MovementRow, pawnToSlot map[int64]int, numPlayers int) [][]movementSample {
	perSlot := make([][]movementSample, numPlayers)
	for _, mv := range movements {
		slot, ok := pawnToSlot[mv.CharacterNetGUID]
		if !ok || slot < 0 || slot >= numPlayers {
			continue
		}
		x, y, z := float64(mv.PosX), float64(mv.PosY), float64(mv.PosZ)
		yaw := float64(mv.Yaw)
		if !isFinite(x) || !isFinite(y) || !isFinite(z) || !isFinite(yaw) {
			// A non-finite yaw poisoned the whole round's orientation through
			// the interpolation, so the row is dropped like a bad position.
			continue
		}
		if math.Abs(x-parkX) < parkRadius && math.Abs(z-parkZ) < parkRadius {
			continue
		}
		perSlot[slot] = append(perSlot[slot], movementSample{t: mv.TimeMs, x: x, y: y, z: z, yaw: yaw})
	}
	for slot := range perSlot {
		samples := perSlot[slot]
		sort.SliceStable(samples, func(i, j int) bool { return samples[i].t < samples[j].t })
		if len(samples) > 1 {
			dedup := samples[:1]
			for i := 1; i < len(samples); i++ {
				if samples[i].t == dedup[len(dedup)-1].t {
					dedup[len(dedup)-1] = samples[i]
					continue
				}
				dedup = append(dedup, samples[i])
			}
			samples = dedup
		}
		perSlot[slot] = samples
	}
	return perSlot
}

// maxBundleMovementFrames bounds the frames one round binary may declare. The
// reader refuses anything larger (replay.maxMovementFrames), and a manifest
// with a corrupt duration used to drive make() past that bound and panic with
// "makeslice: len out of range".
const maxBundleMovementFrames = 3_600_000

// movementSampleFloats is the number of float32 per player per frame (x, y, z,
// yaw, flags), as the reader's movementSampleFloats.
const movementSampleFloats = 5

// movementFramesFor returns the frame count a round's binary carries: one per
// 25 Hz step from start to end inclusive.
func movementFramesFor(startMs, endMs int64) int {
	if endMs < startMs {
		endMs = startMs
	}
	frames := int64(math.Ceil(float64(endMs-startMs)/float64(movementStepMs))) + 1
	if frames < 1 {
		return 1
	}
	if frames > maxBundleMovementFrames {
		return maxBundleMovementFrames
	}
	return int(frames)
}

// writeMovementBinaries ports vlrr's _generate_movement_bins: a 25 Hz grid per
// round, linear interpolation between samples with snapping across teleports
// and long gaps, shortest-arc yaw interpolation, and the valid/crouch/falling
// flag bits.
func writeMovementBinaries(
	rounds []replay.Round,
	perSlot [][]movementSample,
	crouchBySlot map[int][]crouchEvent,
	numPlayers int,
	bundleDir string,
) error {
	if numPlayers < 1 {
		numPlayers = 10
	}
	for s := range crouchBySlot {
		sort.Slice(crouchBySlot[s], func(i, j int) bool { return crouchBySlot[s][i].t < crouchBySlot[s][j].t })
	}

	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	for _, r := range rounds {
		r := r
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := r.ResetMs
			if start < 0 {
				start = 0
			}
			end := r.EndMs
			if end < start {
				end = start
			}
			numFrames := movementFramesFor(start, end)
			size := int64(16) + int64(numFrames)*int64(numPlayers)*movementSampleFloats*4
			buf := make([]byte, size)
			binary.LittleEndian.PutUint32(buf[0:4], uint32(numFrames))
			binary.LittleEndian.PutUint32(buf[4:8], uint32(start))
			binary.LittleEndian.PutUint32(buf[8:12], uint32(movementStepMs))
			binary.LittleEndian.PutUint32(buf[12:16], uint32(numPlayers))

			for slot := 0; slot < numPlayers; slot++ {
				samples := perSlot[slot]
				if len(samples) == 0 {
					continue
				}
				crouches := crouchBySlot[slot]
				crouchIdx := -1
				for f := 0; f < numFrames; f++ {
					tMs := start + int64(f*movementStepMs)

					// searchsorted(samples, tMs, "left")
					hi := sort.Search(len(samples), func(i int) bool { return samples[i].t >= tMs })
					lo := hi - 1
					if lo < 0 {
						lo = 0
					}
					hiC := hi
					if hiC >= len(samples) {
						hiC = len(samples) - 1
					}
					sLo, sHi := samples[lo], samples[hiC]
					dt := sHi.t - sLo.t
					nearest := absI64(tMs - sLo.t)
					if v := absI64(sHi.t - tMs); v < nearest {
						nearest = v
					}
					valid := tMs >= samples[0].t-200 && tMs <= samples[len(samples)-1].t+5000 && nearest < 15000

					alpha := 0.0
					if dt > 0 {
						alpha = float64(tMs-sLo.t) / float64(dt)
						if alpha < 0 {
							alpha = 0
						} else if alpha > 1 {
							alpha = 1
						}
					} else {
						alpha = 0
					}
					if dt > 500 || math.Abs(sHi.x-sLo.x)+math.Abs(sHi.y-sLo.y) > 1500 {
						if absI64(sHi.t-tMs) < absI64(tMs-sLo.t) {
							alpha = 1
						} else {
							alpha = 0
						}
					}
					x := sLo.x + (sHi.x-sLo.x)*alpha
					y := sLo.y + (sHi.y-sLo.y)*alpha
					z := sLo.z + (sHi.z-sLo.z)*alpha
					yaw := interpolateYaw(sLo.yaw, sHi.yaw, alpha)

					flags := float64(0)
					if valid {
						flags = 1
					}
					if len(crouches) > 0 {
						for crouchIdx+1 < len(crouches) && crouches[crouchIdx+1].t <= tMs {
							crouchIdx++
						}
						if crouchIdx >= 0 && crouches[crouchIdx].crouched {
							flags += 2
						}
					}
					// Falling bit: the Abyss pit drops players far below the map.
					if z < -3000 {
						flags += 4
					}

					off := 16 + (f*numPlayers+slot)*5*4
					binary.LittleEndian.PutUint32(buf[off:off+4], math.Float32bits(float32(x)))
					binary.LittleEndian.PutUint32(buf[off+4:off+8], math.Float32bits(float32(y)))
					binary.LittleEndian.PutUint32(buf[off+8:off+12], math.Float32bits(float32(z)))
					binary.LittleEndian.PutUint32(buf[off+12:off+16], math.Float32bits(float32(yaw)))
					binary.LittleEndian.PutUint32(buf[off+16:off+20], math.Float32bits(float32(flags)))
				}
			}

			outPath := filepath.Join(bundleDir, filepath.FromSlash(r.MovementFile))
			if err := writeAtomic(outPath, buf); err != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				errMu.Unlock()
			}
		}()
	}
	wg.Wait()
	return firstErr
}

// interpolateYaw interpolates along the shortest arc, matching vlrr's
// ((dyaw + 540) % 360) - 180 formula.
func interpolateYaw(from, to, alpha float64) float64 {
	dyaw := normalizeYawDeg(to-from+180) - 180
	// normalizeYawDeg, not math.Mod: Mod keeps the sign of the dividend, so a
	// negative result (a yaw below zero in the data) stayed negative and the
	// reader's short-arc lerp went the long way round.
	return normalizeYawDeg(from + dyaw*alpha)
}

// normalizeYawDeg folds an angle into [0, 360).
func normalizeYawDeg(v float64) float64 {
	m := math.Mod(v, 360)
	if m < 0 {
		m += 360
	}
	return m
}

func absI64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
