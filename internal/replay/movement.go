package replay

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// maxCachedMovements bounds the decoded round binaries kept per bundle, as
// MAX_CACHED_ROUNDS does in src/lib/movementStore.ts.
const maxCachedMovements = 8

// Movement binary sanity bounds. The header is four uint32 values, so a corrupt
// or hostile file can claim ~2^32 frames of ~2^32 players; multiplying those
// out overflows both uint64 and int and used to turn a 16-byte file into a huge
// allocation or a negative make() length (a panic). The bounds keep the size
// arithmetic exact and let decodeMovement reject the file with an error
// instead.
const (
	// maxMovementPlayers bounds the players per frame. VALORANT records ten;
	// the binary sample only ever indexes the first ten.
	maxMovementPlayers = 64
	// maxMovementFrames bounds the frames per round at an hour of 1 ms frames,
	// far beyond any real round while keeping frames*players*5*4 well inside
	// int64.
	maxMovementFrames = 3_600_000
	// movementHeaderBytes is the size of the 4 x uint32 header.
	movementHeaderBytes = 16
	// movementSampleFloats is the number of float32 per player per frame:
	// x, y, z, yaw, flags.
	movementSampleFloats = 5
)

var errBadMovement = errors.New("invalid movement binary")

// movement is one decoded rounds/*.bin: a 4 x uint32 little-endian header
// (numFrames, startMs, stepMs, numPlayers) followed by
// numFrames*numPlayers*5 little-endian float32 (x, y, z, yaw, flags).
type movement struct {
	numFrames  uint32
	startMs    uint32
	stepMs     uint32
	numPlayers uint32
	data       []float32
}

// decodeMovement parses a movement binary, with the same validity rules as
// BinaryMovementStore.load in src/lib/movementStore.ts, plus bounds that keep
// a corrupt header from overflowing the size arithmetic. The file must be
// exactly the size its header describes: the format has no magic or version
// field, so trailing bytes mean the record layout changed (P1-4 in
// docs/review-2026-11-28.md) and the coordinates would silently be garbage.
func decodeMovement(raw []byte) (*movement, error) {
	m, err := decodeMovementHeader(raw)
	if err != nil {
		return nil, err
	}
	if expected := expectedMovementBytes(m); int64(len(raw)) != expected {
		return nil, fmt.Errorf("%w: %d frames x %d players needs exactly %d bytes, got %d",
			errBadMovement, m.numFrames, m.numPlayers, expected, len(raw))
	}
	m.data = make([]float32, int(m.numFrames)*int(m.numPlayers)*movementSampleFloats)
	for i := range m.data {
		off := movementHeaderBytes + i*4
		m.data[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[off : off+4]))
	}
	return m, nil
}

// decodeMovementHeader parses and sanity-checks the 16-byte header. The bounds
// it enforces keep the size arithmetic in expectedMovementBytes exact.
func decodeMovementHeader(raw []byte) (*movement, error) {
	if len(raw) < movementHeaderBytes {
		return nil, fmt.Errorf("%w: %d bytes is shorter than the header", errBadMovement, len(raw))
	}
	m := &movement{
		numFrames:  binary.LittleEndian.Uint32(raw[0:4]),
		startMs:    binary.LittleEndian.Uint32(raw[4:8]),
		stepMs:     binary.LittleEndian.Uint32(raw[8:12]),
		numPlayers: binary.LittleEndian.Uint32(raw[12:16]),
	}
	switch {
	case m.numPlayers == 0:
		return nil, fmt.Errorf("%w: header says 0 players", errBadMovement)
	case m.stepMs == 0:
		return nil, fmt.Errorf("%w: header says a 0 ms frame step", errBadMovement)
	case m.numPlayers > maxMovementPlayers:
		return nil, fmt.Errorf("%w: header says %d players, at most %d are supported",
			errBadMovement, m.numPlayers, maxMovementPlayers)
	case m.numFrames > maxMovementFrames:
		return nil, fmt.Errorf("%w: header says %d frames, at most %d are supported",
			errBadMovement, m.numFrames, maxMovementFrames)
	}
	return m, nil
}

// expectedMovementBytes is the exact byte size a movement binary with this
// header must have. The header bounds make the multiplication overflow-free.
func expectedMovementBytes(m *movement) int64 {
	return movementHeaderBytes + int64(m.numFrames)*int64(m.numPlayers)*movementSampleFloats*4
}

// windowEndMs is the global time of the last frame the binary holds.
func (m *movement) windowEndMs() int64 {
	if m == nil {
		return 0
	}
	if m.numFrames == 0 {
		return int64(m.startMs)
	}
	return int64(m.startMs) + int64(m.numFrames-1)*int64(m.stepMs)
}

// sample mirrors BinaryMovementStore.sampleAt in src/lib/movementStore.ts:
// linear interpolation between the two frames around tMs, a hard swap across
// teleports (more than 800 cm in x+y), interpolation of yaw along the short
// way round, and an invalid pose for a player missing from either frame.
func (m *movement) sample(tMs float64) []Pose {
	out := make([]Pose, 10)
	if m == nil || m.numFrames == 0 {
		return out
	}
	n := int(m.numFrames)
	rel := (tMs - float64(m.startMs)) / float64(m.stepMs)
	f0 := clampInt(int(math.Floor(rel)), 0, n-1)
	f1 := clampInt(f0+1, 0, n-1)
	alpha := 0.0
	if f0 != f1 {
		alpha = math.Max(0, math.Min(1, rel-float64(f0)))
	}

	stride := int(m.numPlayers) * 5
	off0, off1 := f0*stride, f1*stride
	d := m.data
	active := min(10, int(m.numPlayers))
	for slot := 0; slot < active; slot++ {
		i0 := off0 + slot*5
		i1 := off1 + slot*5
		flags0 := int(int32(d[i0+4]))
		flags1 := int(int32(d[i1+4]))
		valid0 := flags0&1 != 0
		valid1 := flags1&1 != 0

		switch {
		case !valid0 && !valid1:
			// No live sample: the stream keeps each player's last position
			// (their spawn before the round starts), so keep the coordinates
			// and let the viewer draw them as a dimmed "not alive" dot. The
			// TypeScript provider drops them; the native viewer shows them
			// rather than an empty map.
			out[slot] = poseFrom(d, i0, flags0)
			out[slot].Valid = false
		case valid0 && !valid1:
			out[slot] = poseFrom(d, i0, flags0)
		case !valid0 && valid1:
			out[slot] = poseFrom(d, i1, flags1)
		default:
			dx := float64(d[i1] - d[i0])
			dy := float64(d[i1+1] - d[i0+1])
			jump := math.Abs(dx)+math.Abs(dy) > 800
			a := alpha
			if jump {
				if alpha > 0.5 {
					a = 1
				} else {
					a = 0
				}
			}
			flags := flags0
			if alpha > 0.5 {
				flags = flags1
			}
			out[slot] = Pose{
				X:         float64(d[i0]) + dx*a,
				Y:         float64(d[i0+1]) + dy*a,
				Z:         float64(d[i0+2]) + float64(d[i1+2]-d[i0+2])*a,
				Yaw:       yawLerp(float64(d[i0+3]), float64(d[i1+3]), a),
				Valid:     true,
				Crouching: flags&2 != 0,
				Falling:   flags&4 != 0,
			}
		}
	}
	return out
}

func poseFrom(d []float32, i, flags int) Pose {
	return Pose{
		X:         float64(d[i]),
		Y:         float64(d[i+1]),
		Z:         float64(d[i+2]),
		Yaw:       float64(d[i+3]),
		Valid:     true,
		Crouching: flags&2 != 0,
		Falling:   flags&4 != 0,
	}
}

// yawLerp interpolates yaw along the short way round and returns a value in
// [0, 360), as sampleAt's `dyaw` and `(yaw0 + dyaw * a + 360) % 360` do.
func yawLerp(yaw0, yaw1, a float64) float64 {
	dyaw := mod360(mod360(yaw1-yaw0+180)) - 180
	return mod360(yaw0 + dyaw*a + 360)
}

// mod360 is JavaScript's `% 360` made non-negative, as the TypeScript code
// normalizes with `((x % 360) + 360) % 360`.
func mod360(v float64) float64 {
	v = math.Mod(v, 360)
	if v < 0 {
		v += 360
	}
	return v
}

// movement returns round roundIndex's decoded binary, reading it from the
// bundle directory the first time and caching the last few rounds. It returns
// nil where the file cannot be read.
func (b *Bundle) movement(roundIndex int) *movement {
	b.mu.Lock()
	defer b.mu.Unlock()
	if m, ok := b.movements[roundIndex]; ok {
		return m
	}
	if b.movements == nil {
		b.movements = make(map[int]*movement)
	}
	var m *movement
	if path, ok := b.movementPath(roundIndex); ok {
		if raw, err := os.ReadFile(path); err == nil {
			if decoded, err := decodeMovement(raw); err == nil {
				m = decoded
			}
		}
	}
	b.movements[roundIndex] = m
	b.movementOrder = append(b.movementOrder, roundIndex)
	for len(b.movementOrder) > maxCachedMovements {
		oldest := b.movementOrder[0]
		b.movementOrder = b.movementOrder[1:]
		if oldest != roundIndex {
			delete(b.movements, oldest)
		}
	}
	return m
}

// movementPath resolves a round's movement file inside the bundle directory,
// refusing names that would escape it.
func (b *Bundle) movementPath(roundIndex int) (string, bool) {
	if b.Dir == "" || roundIndex < 0 || roundIndex >= len(b.Rounds) {
		return "", false
	}
	rel := strings.TrimSpace(b.Rounds[roundIndex].MovementFile)
	if rel == "" {
		return "", false
	}
	rel = filepath.ToSlash(strings.ReplaceAll(rel, "\\", "/"))
	if strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") {
		return "", false
	}
	return filepath.Join(b.Dir, filepath.FromSlash(rel)), true
}

// ValidateMovements checks the round movement binaries the bundle names, for a
// caller that has pointed the bundle at its directory with SetDir. It reads
// only each file's 16-byte header (never the samples), so it is O(rounds) file
// opens and cheap enough for a load path, and it reports problems as warnings
// instead of failing: PoseAt keeps drawing whatever it can read.
//
// It reports rounds with no movementFile, files that cannot be read or decoded,
// binaries whose player count differs from the bundle's roster, and binaries
// whose frame window does not cover their round. Load itself cannot run it
// because the bundle directory is set afterwards (the library hands out a
// WebView URL base, not a filesystem path).
func (b *Bundle) ValidateMovements() []string {
	if b == nil || len(b.Rounds) == 0 {
		return nil
	}
	w := &warningList{}
	if b.BundleDir() == "" {
		w.add("bundle directory is not set; %d movement binaries were not checked", len(b.Rounds))
		return w.list()
	}
	for i := range b.Rounds {
		round := &b.Rounds[i]
		name := strings.TrimSpace(round.MovementFile)
		if name == "" {
			w.add("round %d has no movementFile; its players are drawn without poses", i)
			continue
		}
		path, ok := b.movementPath(i)
		if !ok {
			w.add("round %d: movementFile %q is not a plain relative path and was ignored", i, name)
			continue
		}
		if warning := validateMovementFile(path, round, len(b.Players)); warning != "" {
			w.add("round %d (%s): %s", i, name, warning)
		}
	}
	return w.list()
}

// validateMovementFile checks one movement binary against its round, reading
// the header and the file size but not the samples. It returns "" when the file
// is consistent.
func validateMovementFile(path string, round *Round, bundlePlayers int) string {
	file, err := os.Open(path)
	if err != nil {
		return "cannot be read: " + err.Error()
	}
	defer file.Close()
	header := make([]byte, movementHeaderBytes)
	if _, err := io.ReadFull(file, header); err != nil {
		return fmt.Sprintf("is shorter than its %d-byte header", movementHeaderBytes)
	}
	info, err := file.Stat()
	if err != nil {
		return "cannot be stat'ed: " + err.Error()
	}
	m, err := decodeMovementHeader(header)
	if err != nil {
		return err.Error()
	}
	if expected := expectedMovementBytes(m); info.Size() != expected {
		return fmt.Sprintf("is %d bytes, but its header describes a %d-byte binary", info.Size(), expected)
	}
	if bundlePlayers > 0 && int(m.numPlayers) != bundlePlayers {
		return fmt.Sprintf("holds %d players, but the bundle rosters %d", m.numPlayers, bundlePlayers)
	}
	if round != nil {
		if int64(m.startMs) > round.EndMs {
			return fmt.Sprintf("starts at %d ms, after its round ends at %d ms", m.startMs, round.EndMs)
		}
		if m.windowEndMs() < round.ResetMs {
			return fmt.Sprintf("ends at %d ms, before its round starts at %d ms", m.windowEndMs(), round.ResetMs)
		}
	}
	return ""
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// SetMovementBytes decodes and caches a round's movement binary from memory
// (used by the Go WASM web viewer, which fetches rounds/*.bin over HTTP).
func (b *Bundle) SetMovementBytes(roundIndex int, raw []byte) error {
	if b == nil {
		return errors.New("nil bundle")
	}
	m, err := decodeMovement(raw)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.movements == nil {
		b.movements = make(map[int]*movement)
	}
	b.movements[roundIndex] = m
	return nil
}
