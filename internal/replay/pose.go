package replay

import (
	"math"
	"sort"
)

// Pose source rules for v2t snapshot tracks, matching V2tPoseStore.sampleAt in
// src/lib/v2tPoseStore.ts.
const (
	// snapshotStaleMs is how far a sample may be from the requested time before
	// the player is considered to have no pose (dead, or out of the round).
	snapshotStaleMs = 30_000
	// snapshotMaxGapMs is the longest gap between two samples the store still
	// interpolates across; beyond it the earlier sample is held.
	snapshotMaxGapMs = 3_500
	// snapshotTeleportCm is the x+y distance above which a sample pair is a
	// teleport (respawn, ability) and the store snaps instead of sliding.
	snapshotTeleportCm = 900
)

// poseTrack is one player's sorted snapshot samples in a round: V2tPoseStore's
// SnapshotSample, with t on the replay's global millisecond timeline and the
// position in world centimetres.
type poseTrack struct {
	t   int64
	x   float64
	y   float64
	yaw float64
}

// roundPoseTracks is one round's ten per-slot snapshot tracks, indexed by
// player slot as the pose arrays are elsewhere.
type roundPoseTracks struct {
	slots [10][]poseTrack
}

// PoseAt samples every player's pose at tMs (milliseconds on the replay's
// global timeline) in round roundIndex, always returning 10 poses indexable by
// player slot.
//
// v2t bundles interpolate their in-memory snapshot tracks; vlrr bundles read
// the round's movement binary. A round whose data is missing or unreadable
// yields 10 invalid poses rather than an error, as the TypeScript pose
// providers do, so the caller can keep drawing the map.
func (b *Bundle) PoseAt(roundIndex int, tMs float64) []Pose {
	if b == nil || roundIndex < 0 || roundIndex >= len(b.Rounds) {
		return make([]Pose, 10)
	}
	if b.poseTracks != nil {
		return b.sampleTrackPoses(roundIndex, tMs)
	}
	return b.movement(roundIndex).sample(tMs)
}

// PoseAtMs is PoseAt for a whole-millisecond time, the form the per-frame
// state API (FrameStateAt) uses. PoseAt keeps its float64 signature so the
// existing native viewer and tests compile unchanged; the two are equivalent
// because the replay timeline is in milliseconds.
func (b *Bundle) PoseAtMs(roundIndex int, tMs int64) []Pose {
	return b.PoseAt(roundIndex, float64(tMs))
}

// sampleTrackPoses is V2tPoseStore.sampleAt: it finds the last sample at or
// before tMs and either interpolates to the next one, holds the last sample, or
// reports no pose when the track is empty or too stale.
func (b *Bundle) sampleTrackPoses(roundIndex int, tMs float64) []Pose {
	out := make([]Pose, 10)
	if roundIndex < 0 || roundIndex >= len(b.poseTracks) {
		return out
	}
	tracks := &b.poseTracks[roundIndex]
	for slot := 0; slot < 10; slot++ {
		arr := tracks.slots[slot]
		if len(arr) == 0 {
			continue
		}
		idx := upperBoundSample(arr, tMs)
		if idx < 0 {
			// Before the player's first sample: show the first pose while it is
			// within the staleness window, else nothing.
			first := arr[0]
			if float64(first.t)-tMs <= snapshotStaleMs {
				out[slot] = trackPose(first.x, first.y, first.yaw)
			}
			continue
		}

		p0 := arr[idx]
		if idx+1 >= len(arr) {
			// Last sample: hold it until it goes stale.
			if tMs-float64(p0.t) > snapshotStaleMs {
				continue
			}
			out[slot] = trackPose(p0.x, p0.y, p0.yaw)
			continue
		}
		p1 := arr[idx+1]
		if p1.t <= p0.t || float64(p1.t-p0.t) > snapshotMaxGapMs {
			out[slot] = trackPose(p0.x, p0.y, p0.yaw)
			continue
		}

		alpha := clamp01((tMs - float64(p0.t)) / float64(p1.t-p0.t))
		dx := p1.x - p0.x
		dy := p1.y - p0.y
		a := alpha
		if math.Abs(dx)+math.Abs(dy) > snapshotTeleportCm {
			a = 0
			if alpha > 0.5 {
				a = 1
			}
		}
		out[slot] = trackPose(p0.x+dx*a, p0.y+dy*a, yawLerp(p0.yaw, p1.yaw, a))
	}
	return out
}

// trackPose builds the pose of a snapshot sample. v2t snapshots carry no
// height, crouch or fall state, so z is 0 and both flags are false, as
// V2tPoseStore returns them. Yaw is normalized to [0, 360) here even in the
// before-the-first-sample branch, where the TypeScript store passes the raw
// value through: the adapter only stores normalized yaws, so the two agree on
// everything it produces.
func trackPose(x, y, yaw float64) Pose {
	return Pose{X: x, Y: y, Z: 0, Yaw: mod360(yaw), Valid: true}
}

// upperBoundSample returns the index of the last sample with t <= tMs, or -1.
// It copies upperBoundT from src/lib/v2tPoseStore.ts.
func upperBoundSample(arr []poseTrack, tMs float64) int {
	lo, hi := 0, len(arr)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if float64(arr[mid].t) <= tMs {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo - 1
}

// sortTracks orders each slot's samples by time. adaptV2tReplay sorts with
// Array.prototype.sort before handing the tracks to the store; sorting here too
// keeps the binary search valid for hand-written documents.
func (t *roundPoseTracks) sort() {
	for slot := range t.slots {
		arr := t.slots[slot]
		if len(arr) < 2 {
			continue
		}
		sort.SliceStable(arr, func(i, j int) bool { return arr[i].t < arr[j].t })
	}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
