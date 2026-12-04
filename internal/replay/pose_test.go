package replay

import (
	"math"
	"testing"
)

// testTrackBundle builds a one-round bundle whose poses come from the snapshot
// tracks of v2tPoseStore.test.ts: slot 0 has a full track with a teleport and a
// long gap, slot 1 is out of order and slot 2 has a single sample.
func testTrackBundle() *Bundle {
	bundle := &Bundle{
		Rounds: []Round{{
			Index: 0, RoundNumber: 0, ResetMs: 0, StartMs: 0, BuyEndMs: 30_000,
			PostRoundMs: ptr(int64(100_000)), EndMs: 100_000,
			AttackerStartTeam: "attacker",
		}},
	}
	tracks := make([]roundPoseTracks, 1)
	tracks[0].slots[0] = []poseTrack{
		{t: 30_000, x: 1000, y: 2000, yaw: 10},
		{t: 31_000, x: 1400, y: 2200, yaw: 350},
		{t: 32_000, x: 5500, y: 1200, yaw: 90}, // large teleport jump
		{t: 32_900, x: 6000, y: 700, yaw: 180},
		{t: 33_400, x: 6450, y: 1150, yaw: 200},  // |dx|+|dy| == 900 exactly
		{t: 36_900, x: 6850, y: 1350, yaw: 220},  // 3500 ms gap exactly
		{t: 41_000, x: 7000, y: 2500, yaw: -400}, // 4100 ms gap, negative yaw
	}
	tracks[0].slots[1] = []poseTrack{
		{t: 10_000, x: 100, y: 100, yaw: -45},
		{t: 9000, x: 200, y: 200, yaw: 90}, // out of order, as the TypeScript test passes it
	}
	tracks[0].slots[2] = []poseTrack{{t: 30_000, x: 50, y: 50, yaw: 0}}
	bundle.poseTracks = tracks
	return bundle
}

// TestV2TTrackSampling ports V2tPoseStore.sampleAt's tests: interpolation, the
// teleport snap, the 3500 ms gap hold, the 30 s staleness window and yaw
// normalization.
func TestV2TTrackSampling(t *testing.T) {
	bundle := testTrackBundle()

	if poses := bundle.PoseAt(99, 30_000); len(poses) != 10 {
		t.Fatalf("missing round: %d poses, want 10", len(poses))
	}
	for slot, pose := range bundle.PoseAt(99, 30_000) {
		if pose.Valid || pose.Crouching || pose.Falling {
			t.Errorf("missing round slot %d = %+v, want an invalid pose", slot, pose)
		}
	}

	atMid := bundle.PoseAt(0, 30_500)
	if len(atMid) != 10 {
		t.Fatalf("poses = %d, want 10", len(atMid))
	}
	if pose := atMid[2]; !pose.Valid || pose.X != 50 || pose.Y != 50 || pose.Crouching || pose.Falling {
		t.Errorf("single-sample slot = %+v, want valid 50,50", pose)
	}
	if pose := bundle.PoseAt(0, 0)[0]; !pose.Valid || pose.X != 1000 || pose.Y != 2000 || pose.Yaw != 10 {
		t.Errorf("before the first sample = %+v, want the first pose within 30 s", pose)
	}
	if bundle.PoseAt(0, -1)[0].Valid {
		t.Error("a sample more than 30 s in the future should be invalid")
	}

	// Linear interpolation, and yaw along the short way round.
	mid := atMid[0]
	if !mid.Valid {
		t.Fatal("interpolated pose is invalid")
	}
	if math.Abs(mid.X-1200) > 0.01 || math.Abs(mid.Y-2100) > 0.01 {
		t.Errorf("interpolated position = %v,%v want 1200,2100", mid.X, mid.Y)
	}
	if math.Abs(mid.Yaw-0) > 0.01 {
		t.Errorf("interpolated yaw = %v, want 0 (350 -> 10 the short way)", mid.Yaw)
	}
	if pose := bundle.PoseAt(0, 31_000)[0]; pose.X != 1400 || pose.Yaw != 350 {
		t.Errorf("exact sample = %+v, want 1400 with yaw 350", pose)
	}

	// A gap wider than 3500 ms holds the earlier sample; exactly 3500 ms still
	// interpolates.
	if pose := bundle.PoseAt(0, 41_000)[0]; pose.X != 7000 || pose.Y != 2500 {
		t.Errorf("pose at 41000 = %+v, want the 41000 sample", pose)
	}
	if x := bundle.PoseAt(0, 35_150)[0].X; math.Abs(x-6650) > 0.01 {
		t.Errorf("x at 35150 = %v, want 6650", x)
	}
	if pose := bundle.PoseAt(0, 38_950)[0]; pose.X != 6850 || pose.Yaw != 220 {
		t.Errorf("pose in the long gap = %+v, want the held 6850/220", pose)
	}

	// Teleports (|dx|+|dy| > 900) snap at alpha 0.5 instead of sliding.
	if x := bundle.PoseAt(0, 31_500)[0].X; x != 1400 {
		t.Errorf("x at 31500 = %v, want the snap to 1400", x)
	}
	if x := bundle.PoseAt(0, 31_600)[0].X; x != 5500 {
		t.Errorf("x at 31600 = %v, want the snap to 5500", x)
	}
	if x := bundle.PoseAt(0, 32_400)[0].X; x != 5500 {
		t.Errorf("x at 32400 = %v, want the snap to 5500", x)
	}
	if x := bundle.PoseAt(0, 33_150)[0].X; math.Abs(x-6225) > 0.01 {
		t.Errorf("x at 33150 = %v, want 6225 (exactly 900 cm interpolates)", x)
	}

	// An out-of-order pair settles on the sample the TypeScript binary search
	// picks, with the yaw normalized.
	want := Pose{Valid: true, X: 200, Y: 200, Z: 0, Yaw: 90}
	if got := bundle.PoseAt(0, 10_500)[1]; got != want {
		t.Errorf("out-of-order slot pose = %+v, want %+v", got, want)
	}

	// The 30 s staleness window is inclusive: 41000 + 30000 is valid, one more
	// millisecond is not, and the held yaw is normalized.
	if pose := bundle.PoseAt(0, 71_000)[0]; !pose.Valid || pose.X != 7000 || pose.Yaw != 320 {
		t.Errorf("pose at the staleness boundary = %+v, want valid 7000/320", pose)
	}
	if bundle.PoseAt(0, 71_001)[0].Valid {
		t.Error("a pose past the 30 s staleness window should be invalid")
	}

	// PoseAtMs is the same sampler with a whole-millisecond signature.
	if got, want := bundle.PoseAtMs(0, 30_500), bundle.PoseAt(0, 30_500); len(got) != len(want) {
		t.Fatal("PoseAtMs and PoseAt disagree on the pose count")
	} else {
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("slot %d: PoseAtMs = %+v, PoseAt = %+v", i, got[i], want[i])
			}
		}
	}
}

// TestYawLerp checks the yaw helpers against the TypeScript expressions.
func TestYawLerp(t *testing.T) {
	cases := []struct {
		from, to, alpha, want float64
	}{
		{350, 10, 0.5, 0},    // short way through 0
		{10, 350, 0.5, 0},    // short way back through 0
		{0, 180, 0.5, 270},   // an exact half turn resolves to the negative delta
		{90, 270, 0, 90},     // alpha 0 stays
		{90, 270, 1, 270},    // alpha 1 arrives
		{-400, 10, 0.5, 345}, // negative input normalizes first
	}
	for _, tc := range cases {
		if got := yawLerp(tc.from, tc.to, tc.alpha); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("yawLerp(%v, %v, %v) = %v, want %v", tc.from, tc.to, tc.alpha, got, tc.want)
		}
	}
	if got := mod360(-400); got != 320 {
		t.Errorf("mod360(-400) = %v, want 320", got)
	}
	if got := mod360(720); got != 0 {
		t.Errorf("mod360(720) = %v, want 0", got)
	}
}
