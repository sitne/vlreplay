package replay

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// float32Bytes encodes frames as the movement binary format: the 4 x uint32
// header, then numFrames*numPlayers*5 float32.
func float32Bytes(t *testing.T, numFrames, startMs, stepMs, numPlayers uint32, data []float32) []byte {
	t.Helper()
	if len(data) != int(numFrames*numPlayers*5) {
		t.Fatalf("data has %d floats, want %d", len(data), numFrames*numPlayers*5)
	}
	raw := make([]byte, 16+len(data)*4)
	binary.LittleEndian.PutUint32(raw[0:4], numFrames)
	binary.LittleEndian.PutUint32(raw[4:8], startMs)
	binary.LittleEndian.PutUint32(raw[8:12], stepMs)
	binary.LittleEndian.PutUint32(raw[12:16], numPlayers)
	for i, v := range data {
		binary.LittleEndian.PutUint32(raw[16+i*4:], math.Float32bits(v))
	}
	return raw
}

// twoPlayerFrames builds 3 frames x 2 players of poses, with flags in the 5th
// word of each player's sample.
func twoPlayerFrames(t *testing.T) []byte {
	t.Helper()
	const nf, np = 3, 2
	data := make([]float32, nf*np*5)
	set := func(frame, player int, x, y, z, yaw, flags float32) {
		i := (frame*np + player) * 5
		data[i], data[i+1], data[i+2], data[i+3], data[i+4] = x, y, z, yaw, flags
	}
	set(0, 0, 100, 200, 0, 10, 1)
	set(1, 0, 200, 400, 10, 20, 1)
	set(2, 0, 300, 600, 20, 30, 3)
	set(0, 1, 1000, 0, 0, 0, 1)
	set(1, 1, 1000, 900, 0, 0, 1) // teleport: |dx|+|dy| = 900 > 800
	set(2, 1, 1000, 1800, 0, 0, 5)
	return float32Bytes(t, nf, 100, 50, np, data)
}

func TestDecodeMovementHeader(t *testing.T) {
	m, err := decodeMovement(twoPlayerFrames(t))
	if err != nil {
		t.Fatalf("decodeMovement: %v", err)
	}
	if m.numFrames != 3 || m.startMs != 100 || m.stepMs != 50 || m.numPlayers != 2 {
		t.Fatalf("header = %+v, want frames=3 start=100 step=50 players=2", m)
	}
	if len(m.data) != 30 {
		t.Fatalf("data has %d floats, want 30", len(m.data))
	}
}

func TestDecodeMovementRejectsBadHeaders(t *testing.T) {
	good := twoPlayerFrames(t)
	for name, raw := range map[string][]byte{
		"empty":     nil,
		"short":     good[:10],
		"truncated": good[:len(good)-8],
		"players0":  float32Bytes(t, 1, 0, 40, 0, nil),
		"step0":     float32Bytes(t, 1, 0, 0, 1, make([]float32, 5)),
	} {
		if _, err := decodeMovement(raw); err == nil {
			t.Errorf("%s: decodeMovement succeeded, want error", name)
		}
	}
}

func TestSampleInterpolation(t *testing.T) {
	m, err := decodeMovement(twoPlayerFrames(t))
	if err != nil {
		t.Fatalf("decodeMovement: %v", err)
	}
	// At the exact first frame.
	p := m.sample(100)
	if !p[0].Valid || p[0].X != 100 || p[0].Y != 200 || p[0].Yaw != 10 {
		t.Fatalf("t=100 slot 0 = %+v, want frame 0", p[0])
	}
	// Halfway between frames 0 and 1: 100 + (200-100)*0.5.
	p = m.sample(125)
	if !p[0].Valid || p[0].X != 150 || p[0].Y != 300 || p[0].Z != 5 || p[0].Yaw != 15 {
		t.Fatalf("t=125 slot 0 = %+v, want halfway", p[0])
	}
	// Before the first frame clamps to it.
	if p = m.sample(0); p[0].X != 100 || p[0].Yaw != 10 {
		t.Fatalf("t=0 slot 0 = %+v, want clamped to frame 0", p[0])
	}
	// After the last frame clamps to it.
	if p = m.sample(1_000_000); p[0].X != 300 || p[0].Z != 20 {
		t.Fatalf("t=1000000 slot 0 = %+v, want clamped to last frame", p[0])
	}
	// Crouch flag at the last frame (flags 3).
	if !p[0].Crouching || p[0].Falling {
		t.Fatalf("last frame flags: crouching=%v falling=%v, want crouching only", p[0].Crouching, p[0].Falling)
	}
}

func TestSampleTeleportSnaps(t *testing.T) {
	m, err := decodeMovement(twoPlayerFrames(t))
	if err != nil {
		t.Fatalf("decodeMovement: %v", err)
	}
	// |dx|+|dy| = 900 > 800, so alpha <= 0.5 keeps the earlier frame's pose
	// and above 0.5 takes the later one, with no interpolation between.
	if p := m.sample(125); p[1].Y != 0 {
		t.Fatalf("t=125 slot 1 y = %v, want 0 (frame 0)", p[1].Y)
	}
	if p := m.sample(175); p[1].Y != 900 {
		t.Fatalf("t=175 slot 1 y = %v, want 900 (frame 1)", p[1].Y)
	}
	if p := m.sample(187.5); p[1].Y != 1800 {
		t.Fatalf("t=187.5 slot 1 y = %v, want 1800 (frame 2)", p[1].Y)
	}
	// flags 5 = valid|falling, taken at the alpha > 0.5 frame.
	if p := m.sample(187.5); !p[1].Falling || p[1].Crouching {
		t.Fatalf("t=187.5 slot 1 flags: crouching=%v falling=%v, want falling only", p[1].Crouching, p[1].Falling)
	}
}

func TestSampleMissingPlayerIsInvalid(t *testing.T) {
	// 1 player in the binary: slots 1..9 have no sample and stay invalid.
	raw := float32Bytes(t, 1, 0, 40, 1, []float32{1, 2, 3, 45, 1})
	m, err := decodeMovement(raw)
	if err != nil {
		t.Fatalf("decodeMovement: %v", err)
	}
	poses := m.sample(0)
	if len(poses) != 10 {
		t.Fatalf("sample returned %d poses, want 10", len(poses))
	}
	if !poses[0].Valid {
		t.Fatal("slot 0 should be valid")
	}
	for slot := 1; slot < 10; slot++ {
		if poses[slot].Valid {
			t.Fatalf("slot %d should be invalid", slot)
		}
	}
}

func TestSampleInvalidBothFrames(t *testing.T) {
	data := []float32{10, 20, 0, 90, 0}
	m, err := decodeMovement(float32Bytes(t, 1, 0, 40, 1, data))
	if err != nil {
		t.Fatalf("decodeMovement: %v", err)
	}
	// Invalid, but the frozen coordinates are kept so the viewer can show a
	// dimmed dot where the player was.
	p := m.sample(0)[0]
	if p.Valid {
		t.Fatalf("pose = %+v, want invalid", p)
	}
	if p.X != 10 || p.Y != 20 || p.Yaw != 90 {
		t.Fatalf("frozen pose = %+v, want x=10 y=20 yaw=90", p)
	}
}

func TestYawLerpWraps(t *testing.T) {
	cases := []struct {
		name      string
		y0, y1, a float64
		want      float64
	}{
		{"short way over 360", 350, 370, 0.5, 0},
		{"short way under 0", 350, 10, 0.5, 0},
		{"negative start", -20, 20, 0.5, 0},
		{"plain", 10, 20, 0.5, 15},
		{"full turn", 0, 360, 0.5, 0},
		{"short way backwards", 10, 350, 0.5, 0},
		{"endpoints stay in range", 710, 730, 1, 10},
	}
	for _, tc := range cases {
		if got := yawLerp(tc.y0, tc.y1, tc.a); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("%s: yawLerp(%v, %v, %v) = %v, want %v", tc.name, tc.y0, tc.y1, tc.a, got, tc.want)
		}
	}
	// The result is always in [0, 360).
	for _, y := range []float64{-720, -1, 0, 359.9, 360, 721} {
		if got := yawLerp(y, y+0.5, 0.5); got < 0 || got >= 360 {
			t.Errorf("yawLerp(%v, ...) = %v, outside [0, 360)", y, got)
		}
	}
}

// TestPoseAtReadsRoundFile writes a synthetic bundle to a temp directory and
// checks that PoseAt reads the round binary named by movementFile lazily.
func TestPoseAtReadsRoundFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "rounds"), 0o755); err != nil {
		t.Fatal(err)
	}
	raw := twoPlayerFrames(t)
	if err := os.WriteFile(filepath.Join(dir, "rounds", "r00.bin"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	b := &Bundle{
		Rounds:  []Round{{Index: 0, MovementFile: "rounds/r00.bin"}},
		Players: []Player{{Slot: 0}, {Slot: 1}},
	}
	if got := b.PoseAt(0, 125); got[0].X != 0 {
		t.Fatalf("before SetDir: slot 0 x = %v, want 0 (no movement)", got[0].X)
	}
	b.SetDir(dir)
	if got := b.PoseAt(0, 125); got[0].X != 150 {
		t.Fatalf("after SetDir: slot 0 x = %v, want 150", got[0].X)
	}
	// A round with no movement file is all invalid, not a panic.
	b.Rounds = append(b.Rounds, Round{Index: 1})
	if got := b.PoseAt(1, 0); len(got) != 10 {
		t.Fatalf("PoseAt(1) returned %d poses, want 10", len(got))
	} else if got[0].Valid {
		t.Fatal("PoseAt(1) should be invalid")
	}
	// Out-of-range rounds are all invalid too.
	if got := b.PoseAt(9, 0); len(got) != 10 || got[0].Valid {
		t.Fatalf("PoseAt(9) = %+v, want 10 invalid poses", got)
	}
}

func TestMovementPathRejectsEscapes(t *testing.T) {
	b := &Bundle{Dir: `C:\bundle`, Rounds: []Round{
		{MovementFile: "../secret.bin"},
		{MovementFile: `/etc/passwd`},
		{MovementFile: `rounds\r00.bin`},
	}}
	if _, ok := b.movementPath(0); ok {
		t.Error("movementPath accepted a parent-directory escape")
	}
	if _, ok := b.movementPath(1); ok {
		t.Error("movementPath accepted an absolute path")
	}
	got, ok := b.movementPath(2)
	if !ok {
		t.Fatal("movementPath rejected a plain relative file")
	}
	if want := filepath.Join(`C:\bundle`, "rounds", "r00.bin"); got != want {
		t.Fatalf("movementPath = %q, want %q", got, want)
	}
}
