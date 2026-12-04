package share

// Collaborative editing on top of a shared room.
//
// The room used to be a one-way mirror: the host published a Snapshot and the
// spectators watched. Co-editing makes the board a small replicated state
// machine. Every native client turns a committing drawing edit into one or more
// Ops and posts them to the room in a batch; the room applies them, appends the
// accepted ones to an append-only log and broadcasts the resulting snapshot on
// the existing SSE stream. A client that was disconnected catches up with
// GET /ops?since=<seq>.
//
// Merge policy: last-writer-wins per mark. A mark's version is (AtMs, ClientID),
// compared in that order, so the later edit wins and a tie is broken by the
// client ID — both sides of a race agree on the winner without a clock. A
// delete is a tombstone: it keeps the mark ID so an add that was already in
// flight (or is replayed from the log) cannot bring the mark back. Tombstones
// are permanent, which is also why undo of a delete restores the mark under a
// fresh ID (nativeui/share.go).
//
// Ordering: Seq is the client's own per-connection counter, required to rise
// strictly. A repeated or reordered op is ignored rather than applied twice, so
// a retried batch is harmless. The room's log position is separate: it is the
// op's 1-based line in the log, and GET /ops?since=<seq> returns the ops after
// that position.
//
// Durability: the accepted ops are appended to
// <DataDir>/share/<room>/ops.jsonl, one op per line, and fsynced once per batch
// before the in-memory state changes. Reopening the room (Server.OpenRoom)
// replays the log and rebuilds the same state; a crash-truncated tail line is
// dropped and the file is cut back to its last complete op.

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sitne/vlreplay/internal/session"
)

// The op kinds a client may post.
const (
	// OpAdd creates a mark. An add for an ID a tombstone already covers is
	// ignored — that is the tombstone contract.
	OpAdd = "add"
	// OpUpdate replaces a mark's geometry and look. It is the same LWW write as
	// an add; a mark the room has never seen is created (the room may not have
	// been seeded when the peer's first edit arrived).
	OpUpdate = "update"
	// OpDelete removes a mark and leaves a tombstone behind.
	OpDelete = "delete"
	// OpClear removes every mark of one round by tombstoning each of them.
	OpClear = "clear"
)

const (
	// MaxBatchOps bounds one POST /ops request. A longer batch is a client bug
	// (or an abuse attempt) and is rejected before any op is applied.
	MaxBatchOps = 256
	// maxOpsBodyBytes bounds the request body as well: a batch of 256 ops each
	// carrying a maxMarkPoints-point stroke is still far below it.
	maxOpsBodyBytes = 1 << 20
	// maxMarkPoints bounds one mark's geometry. A freehand stroke is thinned
	// before it is committed (nativeui), so a real mark is far below this.
	maxMarkPoints = 4096
	// maxMarkLabel and maxMarkColor bound the free-form strings a mark carries.
	maxMarkLabel = 256
	maxMarkColor = 32
	// maxRoundLen bounds a round key: the native client keys rounds by decimal
	// index (and strat steps the same way), so six digits is already generous.
	maxRoundLen = 6
	// maxRoundIndex is the largest round key accepted.
	maxRoundIndex = 1_000_000
)

// Op is one collaborative edit to one round of the board.
//
// ID is the client-generated operation ID (ULID style), used for logging and
// diagnosis, not for deduplication: Seq is the idempotency key. Room is optional
// on the wire (the path names the room) and is stamped by the server before the
// op is logged. Mark is present for add and update only; MarkID is present for
// every kind and is derived from Mark.ID when the client leaves it empty.
type Op struct {
	ID       string                      `json:"id"`
	Room     string                      `json:"room,omitempty"`
	ClientID string                      `json:"clientId"`
	Seq      int64                       `json:"seq"`
	Kind     string                      `json:"kind"`
	Round    string                      `json:"round"`
	MarkID   string                      `json:"markId,omitempty"`
	Mark     *session.TacticalAnnotation `json:"mark,omitempty"`
	AtMs     int64                       `json:"atMs"`
}

// ApplyResult reports what POST /ops did. Seq is the room's log position after
// the batch, which is the cursor for GET /ops?since=. Ignored counts the ops
// that changed nothing: a repeated or reordered Seq, an add blocked by a
// tombstone, or an LWW write older than the mark already stored.
type ApplyResult struct {
	Seq     int64 `json:"seq"`
	Applied int   `json:"applied"`
	Ignored int   `json:"ignored"`
}

// OpError is a malformed batch: the request is a 400 and no op is applied.
type OpError struct {
	Index  int
	Reason string
}

func (e *OpError) Error() string {
	return fmt.Sprintf("op %d: %s", e.Index, e.Reason)
}

// seedClientID is the synthetic client that owns the ops a Publish turns a
// snapshot's existing marks into. The '$' is outside validToken, so a real
// client can never post as the seed and skip its own Seq checks.
const seedClientID = "$seed"

// seedOps turns a snapshot's drawings into add ops, so the board's starting
// marks are part of the log too: a restart and a late-joining peer then see the
// same board the host published, not just the edits made afterwards. Round and
// mark order is sorted, making the seeded log deterministic. atMs is the
// synthetic version of the seed, and startSeq is the last Seq already issued to
// the seed client (0 on a fresh room).
func seedOps(drawings map[string]session.RoundDrawing, atMs, startSeq int64) []Op {
	rounds := make([]string, 0, len(drawings))
	for round, drawing := range drawings {
		if len(drawing.Annotations) > 0 {
			rounds = append(rounds, round)
		}
	}
	sort.Strings(rounds)
	ops := make([]Op, 0)
	seq := startSeq
	for _, round := range rounds {
		annotations := append([]session.TacticalAnnotation(nil), drawings[round].Annotations...)
		sort.Slice(annotations, func(i, j int) bool { return annotations[i].ID < annotations[j].ID })
		for _, ann := range annotations {
			mark := cloneMark(ann)
			if mark.ID == "" {
				continue
			}
			session.NormalizeAnnotation(&mark)
			seq++
			id, err := NewULID()
			if err != nil {
				// A random-read failure is not worth failing the publish for:
				// the op ID is diagnostic only.
				id = fmt.Sprintf("seed-%d", seq)
			}
			ops = append(ops, Op{
				ID:       id,
				ClientID: seedClientID,
				Seq:      seq,
				Kind:     OpAdd,
				Round:    round,
				MarkID:   mark.ID,
				Mark:     &mark,
				AtMs:     atMs,
			})
		}
	}
	return ops
}

// applySeedOpsLocked applies the synthetic ops and appends the ones that
// changed the state to the log. The caller holds r.mu and has already advanced
// board.lastSeq[seedClientID] past the batch.
func (r *Room) applySeedOpsLocked(ops []Op) {
	if len(ops) == 0 {
		return
	}
	applied := make([]Op, 0, len(ops))
	for _, op := range ops {
		if r.board.applyOp(op) {
			applied = append(applied, op)
		}
	}
	if len(applied) == 0 {
		return
	}
	if err := appendOps(r.logPath, applied); err == nil {
		r.log = append(r.log, applied...)
	}
}

// seedLocked turns a published snapshot's marks into the board's starting
// state. The ops are appended to the log as well, so the snapshot survives a
// restart exactly like a posted edit. A log write failure is not fatal here
// (Publish has no error to return and the host can republish), but the
// in-memory log stays complete either way.
func (r *Room) seedLocked(drawings map[string]session.RoundDrawing) {
	r.board.seeded = true
	start := r.board.lastSeq[seedClientID]
	ops := seedOps(drawings, 0, start)
	if len(ops) == 0 {
		return
	}
	r.board.lastSeq[seedClientID] = ops[len(ops)-1].Seq
	r.applySeedOpsLocked(ops)
}

// resetBoardLocked replaces the board's marks — the host switched to another
// replay or strat board. The old marks are cleared with ordinary clear ops and
// the new board is seeded, so the switch is in the log and every peer (and a
// restart) converges on the new board instead of an overlay of the two.
func (r *Room) resetBoardLocked(drawings map[string]session.RoundDrawing) {
	atMs := time.Now().UnixMilli()
	if latest := r.board.latestAtMs(); atMs <= latest {
		atMs = latest + 1
	}
	rounds := make([]string, 0, len(r.board.rounds))
	for round, marks := range r.board.rounds {
		if len(marks) > 0 {
			rounds = append(rounds, round)
		}
	}
	sort.Strings(rounds)
	clearOps := make([]Op, 0, len(rounds))
	for _, round := range rounds {
		r.board.lastSeq[seedClientID]++
		id, err := NewULID()
		if err != nil {
			id = fmt.Sprintf("reset-%d", r.board.lastSeq[seedClientID])
		}
		clearOps = append(clearOps, Op{
			ID:       id,
			ClientID: seedClientID,
			Seq:      r.board.lastSeq[seedClientID],
			Kind:     OpClear,
			Round:    round,
			AtMs:     atMs,
		})
	}
	r.applySeedOpsLocked(clearOps)

	start := r.board.lastSeq[seedClientID]
	ops := seedOps(drawings, atMs+1, start)
	if len(ops) == 0 {
		r.board.seeded = true
		return
	}
	r.board.lastSeq[seedClientID] = ops[len(ops)-1].Seq
	r.applySeedOpsLocked(ops)
	r.board.seeded = true
}

// markVersion is the LWW version of a mark: the wall-clock millisecond the edit
// was made and the client that made it. A later AtMs wins; equal AtMs is broken
// by the larger ClientID, so both sides of a race pick the same winner.
type markVersion struct {
	AtMs     int64
	ClientID string
}

// newer reports whether v should replace other.
func (v markVersion) newer(other markVersion) bool {
	if v.AtMs != other.AtMs {
		return v.AtMs > other.AtMs
	}
	return v.ClientID > other.ClientID
}

// markRecord is one live mark and the version that wrote it.
type markRecord struct {
	mark    session.TacticalAnnotation
	version markVersion
}

// tombstone is a deleted mark's ID and the version that deleted it. The ID is
// kept forever: a later add is ignored, even one with a newer AtMs.
type tombstone struct {
	version markVersion
	round   string
}

// boardState is the room's mark state: every round's live marks, the tombstones
// that block resurrection, and each client's last accepted Seq.
type boardState struct {
	rounds     map[string]map[string]*markRecord
	tombstones map[string]tombstone
	lastSeq    map[string]int64
	seeded     bool
}

func newBoardState() *boardState {
	return &boardState{
		rounds:     map[string]map[string]*markRecord{},
		tombstones: map[string]tombstone{},
		lastSeq:    map[string]int64{},
	}
}

// clone copies the whole state, so a batch can be applied to the copy and only
// adopted once its ops are safely on disk.
func (b *boardState) clone() *boardState {
	out := &boardState{
		rounds:     make(map[string]map[string]*markRecord, len(b.rounds)),
		tombstones: make(map[string]tombstone, len(b.tombstones)),
		lastSeq:    make(map[string]int64, len(b.lastSeq)),
		seeded:     b.seeded,
	}
	for round, marks := range b.rounds {
		cp := make(map[string]*markRecord, len(marks))
		for id, rec := range marks {
			cp[id] = &markRecord{mark: cloneMark(rec.mark), version: rec.version}
		}
		out.rounds[round] = cp
	}
	for id, ts := range b.tombstones {
		out.tombstones[id] = ts
	}
	for client, seq := range b.lastSeq {
		out.lastSeq[client] = seq
	}
	return out
}

// latestAtMs is the largest AtMs any live mark or tombstone carries, or -1 for
// a board with no history. A board switch uses it so its synthetic clears are
// newer than everything already merged.
func (b *boardState) latestAtMs() int64 {
	latest := int64(-1)
	for _, marks := range b.rounds {
		for _, rec := range marks {
			if rec.version.AtMs > latest {
				latest = rec.version.AtMs
			}
		}
	}
	for _, ts := range b.tombstones {
		if ts.version.AtMs > latest {
			latest = ts.version.AtMs
		}
	}
	return latest
}

// untouched reports whether no op has ever been applied and no snapshot has
// been seeded. It is what lets the first Publish of a read-only room fill the
// board while a later Publish only moves the round metadata.
func (b *boardState) untouched() bool {
	return len(b.rounds) == 0 && len(b.tombstones) == 0 && len(b.lastSeq) == 0 && !b.seeded
}

// accept applies a batch to the state and reports the state-changing ops. An op
// whose Seq is not greater than the client's last accepted Seq is ignored, as is
// one that loses LWW or hits a tombstone; neither is logged.
func (b *boardState) accept(ops []Op) ([]Op, int) {
	accepted := make([]Op, 0, len(ops))
	ignored := 0
	for _, op := range ops {
		if last, ok := b.lastSeq[op.ClientID]; ok && op.Seq <= last {
			ignored++
			continue
		}
		b.lastSeq[op.ClientID] = op.Seq
		if !b.applyOp(op) {
			ignored++
			continue
		}
		accepted = append(accepted, op)
	}
	return accepted, ignored
}

// applyOp applies one op and reports whether it changed the state. It is the
// one place the LWW and tombstone rules live, so a live batch and a replayed log
// take exactly the same path.
func (b *boardState) applyOp(op Op) bool {
	switch op.Kind {
	case OpAdd, OpUpdate:
		if op.Mark == nil {
			return false
		}
		mark := cloneMark(*op.Mark)
		if mark.ID == "" {
			return false
		}
		if _, dead := b.tombstones[mark.ID]; dead {
			return false
		}
		version := markVersion{AtMs: op.AtMs, ClientID: op.ClientID}
		if existing := b.find(mark.ID); existing != nil {
			if !version.newer(existing.version) {
				return false
			}
			b.remove(mark.ID)
		}
		if b.rounds[op.Round] == nil {
			b.rounds[op.Round] = map[string]*markRecord{}
		}
		b.rounds[op.Round][mark.ID] = &markRecord{mark: mark, version: version}
		return true

	case OpDelete:
		version := markVersion{AtMs: op.AtMs, ClientID: op.ClientID}
		changed := false
		if existing := b.find(op.MarkID); existing != nil {
			if !version.newer(existing.version) {
				// A stale delete loses to the mark it tries to remove.
				return false
			}
			b.remove(op.MarkID)
			changed = true
		}
		if current, ok := b.tombstones[op.MarkID]; !ok || version.newer(current.version) {
			b.tombstones[op.MarkID] = tombstone{version: version, round: op.Round}
			changed = true
		}
		return changed

	case OpClear:
		version := markVersion{AtMs: op.AtMs, ClientID: op.ClientID}
		changed := false
		for id, rec := range b.rounds[op.Round] {
			if !version.newer(rec.version) {
				continue
			}
			delete(b.rounds[op.Round], id)
			b.tombstones[id] = tombstone{version: version, round: op.Round}
			changed = true
		}
		return changed
	}
	return false
}

// find returns the live record for id, whichever round it is in. Mark IDs are
// globally unique, so the search needs only the ID.
func (b *boardState) find(id string) *markRecord {
	for _, marks := range b.rounds {
		if rec, ok := marks[id]; ok {
			return rec
		}
	}
	return nil
}

// remove drops a live mark from whichever round holds it.
func (b *boardState) remove(id string) {
	for round, marks := range b.rounds {
		if _, ok := marks[id]; !ok {
			continue
		}
		delete(marks, id)
		if len(marks) == 0 {
			delete(b.rounds, round)
		}
		return
	}
}

// drawings renders the board as the snapshot's map. Live marks are ordered by
// version (oldest first) and then by ID, which is the same order on every
// client and after a restart; a mark drawn later is hittable and painted later,
// as the single-user board expects.
func (b *boardState) drawings() map[string]session.RoundDrawing {
	out := make(map[string]session.RoundDrawing, len(b.rounds))
	for round, marks := range b.rounds {
		if len(marks) == 0 {
			continue
		}
		records := make([]*markRecord, 0, len(marks))
		for _, rec := range marks {
			records = append(records, rec)
		}
		sort.Slice(records, func(i, j int) bool {
			a, b := records[i].version, records[j].version
			if a.AtMs != b.AtMs {
				return a.AtMs < b.AtMs
			}
			if a.ClientID != b.ClientID {
				return a.ClientID < b.ClientID
			}
			return records[i].mark.ID < records[j].mark.ID
		})
		annotations := make([]session.TacticalAnnotation, len(records))
		for i, rec := range records {
			annotations[i] = cloneMark(rec.mark)
		}
		out[round] = session.RoundDrawing{Annotations: annotations}
	}
	return out
}

// cloneMark deep-copies a mark, so neither a request body nor a snapshot reader
// can reach into the room's state.
func cloneMark(mark session.TacticalAnnotation) session.TacticalAnnotation {
	out := mark
	out.Points = append([][2]float64(nil), mark.Points...)
	if mark.Style != nil {
		style := *mark.Style
		out.Style = &style
	}
	return out
}

// normalizeOp clones the op's mark, normalizes it (the v2 defaults and the
// ruler label) and stamps the room and the derived MarkID. The normalized op is
// what the log stores and what the SSE/apply hook sees.
func normalizeOp(roomID string, op Op) Op {
	out := op
	if out.Room == "" {
		out.Room = roomID
	}
	if out.Mark != nil {
		mark := cloneMark(*out.Mark)
		session.NormalizeAnnotation(&mark)
		out.Mark = &mark
		out.MarkID = mark.ID
	}
	return out
}

// ValidateOps checks a whole batch before anything is applied. One bad op
// rejects the batch: a partially applied request would leave the client unsure
// which ops took effect.
func ValidateOps(roomID string, ops []Op) error {
	if len(ops) == 0 {
		return &OpError{Reason: "empty batch"}
	}
	if len(ops) > MaxBatchOps {
		return &OpError{Reason: fmt.Sprintf("batch has %d ops, limit is %d", len(ops), MaxBatchOps)}
	}
	for i := range ops {
		if err := validateOp(roomID, ops[i]); err != nil {
			return &OpError{Index: i, Reason: err.Error()}
		}
	}
	return nil
}

func validateOp(roomID string, op Op) error {
	if !validToken(op.ID, 128) {
		return errors.New("missing or invalid id")
	}
	if !validToken(op.ClientID, 64) {
		return errors.New("missing or invalid clientId")
	}
	if op.Room != "" && op.Room != roomID {
		return errors.New("room does not match the request path")
	}
	if op.Seq < 0 {
		return errors.New("negative seq")
	}
	if op.AtMs < 0 {
		return errors.New("negative atMs")
	}
	if !validRoundKey(op.Round) {
		return fmt.Errorf("unknown round %q", op.Round)
	}
	switch op.Kind {
	case OpAdd, OpUpdate:
		if op.Mark == nil {
			return errors.New("mark is required for " + op.Kind)
		}
		if !validToken(op.Mark.ID, 128) {
			return errors.New("missing or invalid mark id")
		}
		if op.MarkID != "" && op.MarkID != op.Mark.ID {
			return errors.New("markId does not match mark.id")
		}
		mark := cloneMark(*op.Mark)
		session.NormalizeAnnotation(&mark)
		if len(mark.Points) == 0 {
			return errors.New("mark has no points")
		}
		if len(mark.Points) > maxMarkPoints {
			return fmt.Errorf("mark has %d points, limit is %d", len(mark.Points), maxMarkPoints)
		}
		for _, pt := range mark.Points {
			if !finite(pt[0]) || !finite(pt[1]) {
				return errors.New("mark has a non-finite point")
			}
		}
		if len(mark.Label) > maxMarkLabel {
			return errors.New("mark label is too long")
		}
		if len(mark.Color) > maxMarkColor {
			return errors.New("mark color is too long")
		}
		if !utf8.ValidString(mark.Label) || !utf8.ValidString(mark.Color) {
			return errors.New("mark text is not valid UTF-8")
		}
	case OpDelete:
		if !validToken(op.MarkID, 128) {
			return errors.New("markId is required for delete")
		}
	case OpClear:
		// MarkID is not needed: clear acts on the whole round.
	default:
		return fmt.Errorf("unknown kind %q", op.Kind)
	}
	return nil
}

// validToken reports whether s is a non-empty ASCII token of at most max
// characters. Client ids and mark ids end up in a JSON log and in memory maps,
// never in a path, so a plain token alphabet is enough.
func validToken(s string, max int) bool {
	if s == "" || len(s) > max {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case c == '-', c == '_', c == '.', c == ':':
		default:
			return false
		}
	}
	return true
}

// validRoundKey accepts the decimal round index the native client keys drawings
// by, without a sign, a leading zero or an absurd index.
func validRoundKey(s string) bool {
	if s == "" || len(s) > maxRoundLen {
		return false
	}
	if len(s) > 1 && s[0] == '0' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	value, err := strconv.Atoi(s)
	return err == nil && value < maxRoundIndex
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// ulidAlphabet is Crockford's base32, the alphabet a ULID uses.
const ulidAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// NewULID returns a ULID-style 26-character identifier: 48 bits of millisecond
// timestamp followed by 80 bits of randomness. It sorts roughly by creation
// time and needs no clock outside the process, which is all an op or client ID
// needs here.
func NewULID() (string, error) {
	var raw [16]byte
	ms := uint64(time.Now().UnixMilli())
	for i := 5; i >= 0; i-- {
		raw[i] = byte(ms)
		ms >>= 8
	}
	if _, err := rand.Read(raw[6:]); err != nil {
		return "", fmt.Errorf("share: generate id: %w", err)
	}
	// 16 bytes = 128 bits encoded in 26 base32 characters. 26*5 = 130 bits, so
	// the first two bits of the encoding are zero padding, exactly as a ULID.
	out := make([]byte, 26)
	for i := range out {
		var value byte
		for j := 0; j < 5; j++ {
			bit := i*5 + j - 2
			value <<= 1
			if bit >= 0 && bit < 128 {
				value |= (raw[bit/8] >> (7 - uint(bit%8))) & 1
			}
		}
		out[i] = ulidAlphabet[value]
	}
	return string(out), nil
}

// ClientIDLen is the length of a share client ID: 26 characters of the same
// ULID encoding NewClientID returns.
const ClientIDLen = 26

// NewClientID returns this process's identity for one room. Two clients of the
// same room must never share one, and a client ID is only compared as a string.
func NewClientID() (string, error) { return NewULID() }

// roomIDPattern is the shape NewRoomID produces: lower-case letters and digits.
func validRoomID(id string) bool {
	if len(id) != RoomIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		if !strings.ContainsRune(roomAlphabet, rune(id[i])) {
			return false
		}
	}
	return true
}

// replayOps reads an op log, one JSON op per line, and returns the ops that
// parsed. A trailing line without its newline (a crash during an append) and
// any unparseable tail are cut off the file, so the next append starts on a
// clean line and the state that survives is exactly what was fsynced.
func replayOps(path string) ([]Op, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ops := make([]Op, 0, bytes.Count(data, []byte{'\n'}))
	offset := 0
	for offset < len(data) {
		end := bytes.IndexByte(data[offset:], '\n')
		if end < 0 {
			break
		}
		line := data[offset : offset+end]
		next := offset + end + 1
		if len(bytes.TrimSpace(line)) > 0 {
			var op Op
			if err := json.Unmarshal(line, &op); err != nil {
				break
			}
			ops = append(ops, op)
		}
		offset = next
	}
	if offset < len(data) {
		if err := os.Truncate(path, int64(offset)); err != nil {
			return nil, fmt.Errorf("share: truncate partial op log: %w", err)
		}
	}
	return ops, nil
}

// appendOps appends one batch of accepted ops to the room's log and fsyncs it
// once. The file is opened, written, synced and closed per batch: the room is
// loopback-only and a batch is a gesture, so one small write per edit costs
// nothing, while a handle held for the process lifetime would keep a test's
// temporary directory from being removed on Windows.
func appendOps(path string, ops []Op) error {
	if path == "" || len(ops) == 0 {
		return nil
	}
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	for _, op := range ops {
		if err := encoder.Encode(op); err != nil {
			return err
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	before, statErr := file.Stat()
	n, writeErr := file.Write(buf.Bytes())
	if writeErr == nil && n != buf.Len() {
		writeErr = io.ErrShortWrite
	}
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr != nil {
		// A half-written batch would leave a partial line in the middle of the
		// log; cut it back so the next append and the next replay stay clean.
		if statErr == nil {
			if truncateErr := os.Truncate(path, before.Size()); truncateErr != nil {
				writeErr = fmt.Errorf("%w (and rollback failed: %v)", writeErr, truncateErr)
			}
		}
		return writeErr
	}
	return closeErr
}

// serveOpsPost answers POST /share/{room}/ops with a batch of ops.
func (s *Server) serveOpsPost(w http.ResponseWriter, r *http.Request) {
	room, ok := s.Room(r.PathValue("room"))
	if !ok {
		writeError(w, http.StatusNotFound, "share room not found")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxOpsBodyBytes)
	decoder := json.NewDecoder(r.Body)
	var ops []Op
	if err := decoder.Decode(&ops); err != nil {
		writeError(w, http.StatusBadRequest, "invalid ops payload: "+err.Error())
		return
	}
	// Reject a second JSON value in the same body: a batch is one array.
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid ops payload: trailing data")
		return
	}
	result, err := room.ApplyOps(ops)
	if err != nil {
		var opErr *OpError
		if errors.As(err, &opErr) {
			writeError(w, http.StatusBadRequest, opErr.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to apply ops")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// serveOpsGet answers GET /share/{room}/ops?since=<seq> with the ops a client
// missed. seq is a log position: 0 starts from the beginning, and the response's
// seq is the position to pass next time.
func (s *Server) serveOpsGet(w http.ResponseWriter, r *http.Request) {
	room, ok := s.Room(r.PathValue("room"))
	if !ok {
		writeError(w, http.StatusNotFound, "share room not found")
		return
	}
	var since int64
	if raw := r.URL.Query().Get("since"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			writeError(w, http.StatusBadRequest, "invalid since: want a non-negative integer")
			return
		}
		since = value
	}
	ops, seq := room.OpsSince(since)
	if ops == nil {
		ops = []Op{}
	}
	writeJSON(w, http.StatusOK, struct {
		Ops []Op  `json:"ops"`
		Seq int64 `json:"seq"`
	}{Ops: ops, Seq: seq})
}

// OnOps registers fn to run after a batch is applied. It receives the ops that
// changed the state, in log order, with their marks normalized; it runs without
// the room lock, so a listener may read the snapshot. The host app uses it to
// apply a peer's edit to the local board (nativeui/share.go).
func (r *Room) OnOps(fn func([]Op)) {
	if fn == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opHooks = append(r.opHooks, fn)
}

// ApplyOps validates, merges and logs one batch and then broadcasts the new
// snapshot. Validation errors are *OpError (the HTTP layer answers 400) and
// leave the room untouched; a log write failure leaves the room untouched too.
func (r *Room) ApplyOps(ops []Op) (ApplyResult, error) {
	if err := ValidateOps(r.id, ops); err != nil {
		return ApplyResult{}, err
	}
	batch := make([]Op, len(ops))
	for i := range ops {
		batch[i] = normalizeOp(r.id, ops[i])
	}

	r.mu.Lock()
	next := r.board.clone()
	accepted, ignored := next.accept(batch)
	if err := appendOps(r.logPath, accepted); err != nil {
		r.mu.Unlock()
		return ApplyResult{}, fmt.Errorf("share: append op log: %w", err)
	}
	r.board = next
	r.log = append(r.log, accepted...)
	if len(accepted) > 0 {
		r.refreshStateLocked()
		r.broadcastLocked(r.state)
	}
	hooks := append([]func([]Op){}, r.opHooks...)
	result := ApplyResult{Seq: int64(len(r.log)), Applied: len(accepted), Ignored: ignored}
	r.mu.Unlock()

	if len(accepted) > 0 {
		notify := append([]Op(nil), accepted...)
		for _, hook := range hooks {
			hook(notify)
		}
	}
	return result, nil
}

// OpsSince returns the ops with a log position greater than since, and the
// room's current position. since past the end is clamped: a reconnecting client
// has simply missed nothing.
func (r *Room) OpsSince(since int64) ([]Op, int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	position := int64(len(r.log))
	if since < 0 {
		since = 0
	}
	if since > position {
		since = position
	}
	out := make([]Op, position-since)
	copy(out, r.log[since:])
	return out, position
}

// roomMeta is the room's published identity, kept beside the op log so a
// reopened room still knows which board it is showing. Without it a restart
// could not tell "the same board, edited on disk" from "the host opened another
// board", and would either drop the log's marks or overlay two boards.
type roomMeta struct {
	ReplayID string `json:"replayId"`
	Round    int    `json:"round"`
}

// writeMeta records the room's identity. It is best effort: failing to write it
// only costs a board-switch detection across a restart, never a live share.
func (r *Room) writeMeta(meta roomMeta) {
	if r.metaPath == "" {
		return
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return
	}
	_ = os.WriteFile(r.metaPath, append(raw, '\n'), 0o644)
}

// readMeta loads the room's identity, if a previous run wrote one.
func (r *Room) readMeta() {
	if r.metaPath == "" {
		return
	}
	raw, err := os.ReadFile(r.metaPath)
	if err != nil {
		return
	}
	var meta roomMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return
	}
	r.state.ReplayID = meta.ReplayID
	r.state.Round = meta.Round
}

// openOpsLog replays the room's log into the board state when the server has a
// data directory. It is what makes a restart restore the room.
func (r *Room) openOpsLog() error {
	if r.dataDir == "" {
		return nil
	}
	dir := filepath.Join(r.dataDir, "share", r.id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	r.logPath = filepath.Join(dir, "ops.jsonl")
	r.metaPath = filepath.Join(dir, "meta.json")
	ops, err := replayOps(r.logPath)
	if err != nil {
		return err
	}
	for _, op := range ops {
		r.board.accept([]Op{normalizeOp(r.id, op)})
	}
	r.log = ops
	r.readMeta()
	if len(ops) > 0 || r.state.ReplayID != "" {
		r.refreshStateLocked()
		r.hasState = true
	}
	return nil
}
