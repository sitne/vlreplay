package share

// Conflict tests for the collaborative op log. They are network-independent
// except where they deliberately drive the HTTP surface: the merge rules and
// the log are tested by calling the room directly, so the semantics are pinned
// without a listener, a socket or a timing assumption.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sitne/vlreplay/internal/session"
)

// testOpsRoom is an in-memory room for the merge tests.
func testOpsRoom(t *testing.T) *Room {
	t.Helper()
	srv := NewServer()
	room, err := srv.NewRoom()
	if err != nil {
		t.Fatalf("NewRoom: %v", err)
	}
	return room
}

// testMark is a two-point mark with a recognisable end point.
func testMark(id string, x, y float64) *session.TacticalAnnotation {
	return &session.TacticalAnnotation{
		ID:     id,
		Kind:   "arrow",
		Color:  "#facc15",
		Points: [][2]float64{{0, 0}, {x, y}},
	}
}

// testOp builds one op with a fresh ID, the way a native client would.
func testOp(t *testing.T, client string, seq int64, kind, round, markID string, mark *session.TacticalAnnotation, atMs int64) Op {
	t.Helper()
	id, err := NewULID()
	if err != nil {
		t.Fatalf("NewULID: %v", err)
	}
	return Op{
		ID:       id,
		ClientID: client,
		Seq:      seq,
		Kind:     kind,
		Round:    round,
		MarkID:   markID,
		Mark:     mark,
		AtMs:     atMs,
	}
}

// marksOf returns one round's marks from the room's current snapshot.
func marksOf(t *testing.T, room *Room, round string) []session.TacticalAnnotation {
	t.Helper()
	snap, _ := room.Snapshot()
	return snap.Drawings[round].Annotations
}

// applyOne applies one op and fails the test on an unexpected error.
func applyOne(t *testing.T, room *Room, op Op) ApplyResult {
	t.Helper()
	result, err := room.ApplyOps([]Op{op})
	if err != nil {
		t.Fatalf("ApplyOps(%s): %v", op.Kind, err)
	}
	return result
}

// TestOpsLWWUpdateUsesAtMsThenClientID pins the merge rule: a mark's winner is
// the larger (AtMs, ClientID), so a newer edit wins and the tie is broken the
// same way on both clients.
func TestOpsLWWUpdateUsesAtMsThenClientID(t *testing.T) {
	room := testOpsRoom(t)

	first := applyOne(t, room, testOp(t, "alpha", 1, OpAdd, "0", "", testMark("m1", 100, 100), 100))
	if first.Applied != 1 || first.Ignored != 0 {
		t.Fatalf("add = %+v, want applied 1", first)
	}

	// A newer edit from zeta wins over the mark alpha wrote.
	win := applyOne(t, room, testOp(t, "zeta", 1, OpUpdate, "0", "", testMark("m1", 200, 200), 150))
	if win.Applied != 1 {
		t.Fatalf("newer zeta update = %+v, want applied 1", win)
	}

	// beta's update has the same AtMs and a smaller client ID: it loses.
	loss := applyOne(t, room, testOp(t, "beta", 1, OpUpdate, "0", "", testMark("m1", 300, 300), 150))
	if loss.Applied != 0 || loss.Ignored != 1 {
		t.Fatalf("same-AtMs beta update = %+v, want ignored 1", loss)
	}

	// An older edit from any client loses too, whatever its seq.
	older := applyOne(t, room, testOp(t, "alpha", 2, OpUpdate, "0", "", testMark("m1", 400, 400), 120))
	if older.Applied != 0 || older.Ignored != 1 {
		t.Fatalf("older alpha update = %+v, want ignored 1", older)
	}

	// A strictly newer AtMs wins even from the client that lost the tie.
	latest := applyOne(t, room, testOp(t, "alpha", 3, OpUpdate, "0", "", testMark("m1", 500, 500), 200))
	if latest.Applied != 1 {
		t.Fatalf("latest alpha update = %+v, want applied 1", latest)
	}

	marks := marksOf(t, room, "0")
	if len(marks) != 1 {
		t.Fatalf("round marks = %+v, want one", marks)
	}
	if got := marks[0].Points[len(marks[0].Points)-1]; got != [2]float64{500, 500} {
		t.Errorf("winning point = %+v, want the AtMs 200 edit", got)
	}

	// Only the winner is logged: a replay must not resurrect a lost write.
	ops, seq := room.OpsSince(0)
	if seq != 3 || len(ops) != 3 {
		t.Errorf("log has %d ops at seq %d, want the add and the two winning updates", len(ops), seq)
	}
}

// TestOpsDeleteTombstonesLaterAdd pins the tombstone contract: once a mark is
// deleted its ID is dead, even for an add with a newer AtMs, while a delete
// older than the mark loses to it.
func TestOpsDeleteTombstonesLaterAdd(t *testing.T) {
	room := testOpsRoom(t)
	applyOne(t, room, testOp(t, "alpha", 1, OpAdd, "0", "", testMark("m1", 100, 100), 100))

	deleted := applyOne(t, room, testOp(t, "alpha", 2, OpDelete, "0", "m1", nil, 200))
	if deleted.Applied != 1 {
		t.Fatalf("delete = %+v, want applied 1", deleted)
	}

	// A later add — even a strictly newer one — is ignored forever.
	revive := applyOne(t, room, testOp(t, "beta", 1, OpAdd, "0", "", testMark("m1", 300, 300), 300))
	if revive.Applied != 0 || revive.Ignored != 1 {
		t.Fatalf("add after delete = %+v, want ignored 1", revive)
	}
	if marks := marksOf(t, room, "0"); len(marks) != 0 {
		t.Errorf("round marks after a tombstoned add = %+v, want none", marks)
	}

	// A delete older than the live mark loses LWW and leaves the mark alone.
	applyOne(t, room, testOp(t, "beta", 2, OpAdd, "0", "", testMark("m2", 10, 10), 500))
	stale := applyOne(t, room, testOp(t, "beta", 3, OpDelete, "0", "m2", nil, 400))
	if stale.Applied != 0 || stale.Ignored != 1 {
		t.Fatalf("stale delete = %+v, want ignored 1", stale)
	}
	if marks := marksOf(t, room, "0"); len(marks) != 1 || marks[0].ID != "m2" {
		t.Errorf("marks after a stale delete = %+v, want m2", marks)
	}

	// A clear tombstones every mark of its round and leaves a new ID free.
	applyOne(t, room, testOp(t, "gamma", 1, OpAdd, "0", "", testMark("m3", 20, 20), 600))
	cleared := applyOne(t, room, testOp(t, "gamma", 2, OpClear, "0", "", nil, 700))
	if cleared.Applied != 1 {
		t.Fatalf("clear = %+v, want applied 1", cleared)
	}
	if marks := marksOf(t, room, "0"); len(marks) != 0 {
		t.Errorf("marks after clear = %+v, want none", marks)
	}
	reviveCleared := applyOne(t, room, testOp(t, "gamma", 3, OpAdd, "0", "", testMark("m3", 30, 30), 800))
	if reviveCleared.Applied != 0 || reviveCleared.Ignored != 1 {
		t.Fatalf("add of a cleared mark = %+v, want ignored 1", reviveCleared)
	}
	fresh := applyOne(t, room, testOp(t, "gamma", 4, OpAdd, "0", "", testMark("m4", 40, 40), 800))
	if fresh.Applied != 1 {
		t.Fatalf("add of a new mark after clear = %+v, want applied 1", fresh)
	}
}

// TestOpsSinceReturnsOnlyTheGap checks the reconnect path: since is a log
// position, the gap is exact, and applying the first op plus the gap rebuilds
// exactly the state a full replay builds.
func TestOpsSinceReturnsOnlyTheGap(t *testing.T) {
	room := testOpsRoom(t)
	batch := []Op{
		testOp(t, "alpha", 1, OpAdd, "0", "", testMark("m1", 10, 10), 100),
		testOp(t, "alpha", 2, OpUpdate, "0", "", testMark("m1", 20, 20), 200),
		testOp(t, "alpha", 3, OpAdd, "1", "", testMark("m2", 30, 30), 300),
	}
	if _, err := room.ApplyOps(batch); err != nil {
		t.Fatalf("ApplyOps: %v", err)
	}

	all, seq := room.OpsSince(0)
	if seq != 3 || len(all) != 3 {
		t.Fatalf("OpsSince(0) = %d ops at seq %d, want 3 at 3", len(all), seq)
	}
	gap, seq := room.OpsSince(1)
	if seq != 3 || len(gap) != 2 || gap[0].Seq != 2 || gap[1].Seq != 3 {
		t.Fatalf("OpsSince(1) = %+v at seq %d, want the seq 2 and 3 ops", gap, seq)
	}
	if tail, seq := room.OpsSince(3); len(tail) != 0 || seq != 3 {
		t.Errorf("OpsSince(3) = %d ops at seq %d, want none at 3", len(tail), seq)
	}
	if tail, seq := room.OpsSince(99); len(tail) != 0 || seq != 3 {
		t.Errorf("OpsSince(99) = %d ops at seq %d, want none at 3", len(tail), seq)
	}

	// A client that saw position 1 applies the gap to the one op it already
	// had, and ends where a full replay ends.
	replica := testOpsRoom(t)
	if _, err := replica.ApplyOps(stripRoom(all[:1])); err != nil {
		t.Fatalf("replica first op: %v", err)
	}
	if _, err := replica.ApplyOps(stripRoom(gap)); err != nil {
		t.Fatalf("replica gap: %v", err)
	}
	if got, want := snapshotDrawings(t, replica), snapshotDrawings(t, room); !reflect.DeepEqual(got, want) {
		t.Errorf("replica board = %+v, want %+v", got, want)
	}
}

// TestOpsLogReplayRebuildsTheSameBoard pins the durability contract: every
// accepted op is in the log, and a new server over the same directory restores
// the board and the log positions.
func TestOpsLogReplayRebuildsTheSameBoard(t *testing.T) {
	dir := t.TempDir()
	srv := NewServerAt(dir)
	room, err := srv.NewRoom()
	if err != nil {
		t.Fatalf("NewRoom: %v", err)
	}

	// Seed two rounds the way toggleShare publishes the host's board.
	room.Publish(Snapshot{
		ReplayID: "replay-1",
		Round:    0,
		Drawings: map[string]session.RoundDrawing{
			"0": {Annotations: []session.TacticalAnnotation{
				{ID: "seed-a", Kind: "pen", Color: "#38bdf8", Points: [][2]float64{{0, 0}, {5, 5}}},
			}},
			"1": {Annotations: []session.TacticalAnnotation{
				{ID: "seed-b", Kind: "arrow", Color: "#ef4444", Points: [][2]float64{{1, 1}, {2, 2}}},
			}},
		},
	})

	ops := []Op{
		testOp(t, "alpha", 1, OpAdd, "0", "", testMark("m1", 100, 100), 1000),
		testOp(t, "beta", 1, OpUpdate, "0", "", testMark("seed-a", 200, 200), 1100),
		testOp(t, "alpha", 2, OpAdd, "1", "", testMark("m2", 300, 300), 1200),
		testOp(t, "alpha", 3, OpDelete, "0", "m1", nil, 1300),
		testOp(t, "beta", 2, OpDelete, "1", "seed-b", nil, 1400),
	}
	if _, err := room.ApplyOps(ops); err != nil {
		t.Fatalf("ApplyOps: %v", err)
	}
	before := snapshotDrawings(t, room)
	beforeOps, beforeSeq := room.OpsSince(0)

	// A fresh server over the same directory reopens the room by ID.
	reopened, err := NewServerAt(dir).OpenRoom(room.ID())
	if err != nil {
		t.Fatalf("OpenRoom: %v", err)
	}
	if got := snapshotDrawings(t, reopened); !reflect.DeepEqual(got, before) {
		t.Errorf("replayed board = %+v, want %+v", got, before)
	}
	if snap, _ := reopened.Snapshot(); snap.ReplayID != "replay-1" || snap.Round != 0 {
		t.Errorf("replayed metadata = replay %q round %d, want replay-1 / 0", snap.ReplayID, snap.Round)
	}
	afterOps, afterSeq := reopened.OpsSince(0)
	if afterSeq != beforeSeq || !reflect.DeepEqual(afterOps, beforeOps) {
		t.Errorf("replayed log = %d ops at seq %d, want %d at %d", len(afterOps), afterSeq, len(beforeOps), beforeSeq)
	}
	if len(beforeOps) != len(ops)+2 {
		t.Errorf("log has %d ops, want %d: the two seeded marks are logged too", len(beforeOps), len(ops)+2)
	}
}

// TestOpsRestartKeepsTheBoardIdentity checks the persisted room metadata: after
// a restart the room still knows which board it shows, so republishing the same
// board changes nothing while a different one replaces the old marks.
func TestOpsRestartKeepsTheBoardIdentity(t *testing.T) {
	dir := t.TempDir()
	srv := NewServerAt(dir)
	room, err := srv.NewRoom()
	if err != nil {
		t.Fatalf("NewRoom: %v", err)
	}
	room.Publish(Snapshot{
		ReplayID: "replay-a",
		Drawings: map[string]session.RoundDrawing{
			"0": {Annotations: []session.TacticalAnnotation{*testMark("mark-a", 1, 1)}},
		},
	})

	reopened, err := NewServerAt(dir).OpenRoom(room.ID())
	if err != nil {
		t.Fatalf("OpenRoom: %v", err)
	}
	// The host republishes the board it just reopened: same ReplayID, so the
	// log's marks are kept.
	reopened.Publish(Snapshot{
		ReplayID: "replay-a",
		Drawings: map[string]session.RoundDrawing{
			"0": {Annotations: []session.TacticalAnnotation{*testMark("stale-mark", 2, 2)}},
		},
	})
	if marks := marksOf(t, reopened, "0"); len(marks) != 1 || marks[0].ID != "mark-a" {
		t.Fatalf("marks after republishing the same board = %+v, want mark-a", marks)
	}

	// A different ReplayID is a board switch: clear the old marks, seed the new.
	reopened.Publish(Snapshot{
		ReplayID: "replay-b",
		Drawings: map[string]session.RoundDrawing{
			"0": {Annotations: []session.TacticalAnnotation{*testMark("mark-b", 3, 3)}},
		},
	})
	if marks := marksOf(t, reopened, "0"); len(marks) != 1 || marks[0].ID != "mark-b" {
		t.Fatalf("marks after switching boards = %+v, want only mark-b", marks)
	}
}

// TestOpsPublishSwitchingBoardsReplacesTheOldOne pins the host-switch path: a
// publish whose ReplayID changes replaces the board's marks through ordinary
// clear/seed ops, so the room never shows an overlay of two boards and a restart
// reproduces only the new one.
func TestOpsPublishSwitchingBoardsReplacesTheOldOne(t *testing.T) {
	dir := t.TempDir()
	srv := NewServerAt(dir)
	room, err := srv.NewRoom()
	if err != nil {
		t.Fatalf("NewRoom: %v", err)
	}
	room.Publish(Snapshot{
		ReplayID: "replay-a",
		Drawings: map[string]session.RoundDrawing{
			"0": {Annotations: []session.TacticalAnnotation{*testMark("old-mark", 1, 1)}},
		},
	})
	room.Publish(Snapshot{
		ReplayID: "replay-b",
		Drawings: map[string]session.RoundDrawing{
			"0": {Annotations: []session.TacticalAnnotation{*testMark("new-mark", 2, 2)}},
		},
	})
	marks := marksOf(t, room, "0")
	if len(marks) != 1 || marks[0].ID != "new-mark" {
		t.Fatalf("marks after switching boards = %+v, want only new-mark", marks)
	}
	if snap, _ := room.Snapshot(); snap.ReplayID != "replay-b" {
		t.Errorf("shared replayId = %q, want replay-b", snap.ReplayID)
	}

	reopened, err := NewServerAt(dir).OpenRoom(room.ID())
	if err != nil {
		t.Fatalf("OpenRoom: %v", err)
	}
	marks = marksOf(t, reopened, "0")
	if len(marks) != 1 || marks[0].ID != "new-mark" {
		t.Errorf("marks after replaying the board switch = %+v, want only new-mark", marks)
	}
}

// TestOpsPublishAfterOpsKeepsPeerEdits pins the split between Publish and the
// op log: the first Publish seeds the board, and a later Publish only moves the
// metadata. A late snapshot carrying a stale board must not wipe a peer's op
// that landed between the host's edits.
func TestOpsPublishAfterOpsKeepsPeerEdits(t *testing.T) {
	room := testOpsRoom(t)
	room.Publish(Snapshot{
		ReplayID: "replay-1",
		Round:    0,
		Drawings: map[string]session.RoundDrawing{
			"0": {Annotations: []session.TacticalAnnotation{*testMark("seed-mark", 1, 1)}},
		},
	})
	applyOne(t, room, testOp(t, "peer", 1, OpAdd, "0", "", testMark("peer-mark", 2, 2), 500))

	// The host's next publish carries only its own seeded mark, as the host's
	// in-memory board would before it applies the peer's op; the room must keep
	// both marks and only take the new round.
	room.Publish(Snapshot{
		ReplayID: "replay-1",
		Round:    4,
		Drawings: map[string]session.RoundDrawing{
			"0": {Annotations: []session.TacticalAnnotation{*testMark("seed-mark", 1, 1)}},
		},
	})
	snap, _ := room.Snapshot()
	marks := snap.Drawings["0"].Annotations
	if len(marks) != 2 {
		t.Fatalf("round marks after a late publish = %+v, want both the seed and the peer mark", marks)
	}
	if snap.Round != 4 {
		t.Errorf("published round = %d, want 4", snap.Round)
	}
}

// TestOpsOpenRoomRejectsUnsafeIDs keeps the room ID from ever becoming a path
// outside the share directory.
func TestOpsOpenRoomRejectsUnsafeIDs(t *testing.T) {
	srv := NewServerAt(t.TempDir())
	for _, id := range []string{"", "../escape", "short", "ABCDEFGHIJKL", "abcdefghijk/", strings.Repeat("a", 13)} {
		if _, err := srv.OpenRoom(id); err == nil {
			t.Errorf("OpenRoom(%q) succeeded, want an error", id)
		}
	}
}

// TestOpsLogDropsATruncatedTail checks crash recovery: a half-written last line
// is cut off, the complete ops survive, and a later op appends cleanly.
func TestOpsLogDropsATruncatedTail(t *testing.T) {
	dir := t.TempDir()
	srv := NewServerAt(dir)
	room, err := srv.NewRoom()
	if err != nil {
		t.Fatalf("NewRoom: %v", err)
	}
	applyOne(t, room, testOp(t, "alpha", 1, OpAdd, "0", "", testMark("m1", 1, 1), 100))
	path := filepath.Join(dir, "share", room.ID(), "ops.jsonl")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("op log %s: %v", path, err)
	}
	partial := []byte(`{"id":"broken","clientId":"alpha","seq":2,`)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatalf("open op log: %v", err)
	}
	if _, err := file.Write(partial); err != nil {
		file.Close()
		t.Fatalf("write partial line: %v", err)
	}
	file.Close()

	reopened, err := NewServerAt(dir).OpenRoom(room.ID())
	if err != nil {
		t.Fatalf("OpenRoom after a partial line: %v", err)
	}
	if marks := marksOf(t, reopened, "0"); len(marks) != 1 || marks[0].ID != "m1" {
		t.Errorf("marks after a partial line = %+v, want m1", marks)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read op log: %v", err)
	}
	if bytes.Contains(raw, []byte("broken")) {
		t.Errorf("the partial line was not truncated: %q", raw)
	}

	// The room is writable again after recovery, and the next restart keeps
	// both ops.
	applyOne(t, reopened, testOp(t, "alpha", 2, OpAdd, "0", "", testMark("m2", 2, 2), 200))
	again, err := NewServerAt(dir).OpenRoom(room.ID())
	if err != nil {
		t.Fatalf("second OpenRoom: %v", err)
	}
	if marks := marksOf(t, again, "0"); len(marks) != 2 {
		t.Errorf("marks after append = %+v, want m1 and m2", marks)
	}
}

// TestOpsHTTPRejectsMalformedBatches drives the route with the invalid shapes a
// client bug produces: an unknown kind, an unknown round, an oversized batch
// and a batch aimed at another room.
func TestOpsHTTPRejectsMalformedBatches(t *testing.T) {
	srv := NewServer()
	room, err := srv.NewRoom()
	if err != nil {
		t.Fatalf("NewRoom: %v", err)
	}
	httpSrv := httptest.NewServer(srv)
	defer httpSrv.Close()
	endpoint := httpSrv.URL + "/share/" + room.ID() + "/ops"

	valid := testOp(t, "alpha", 1, OpAdd, "0", "", testMark("m1", 1, 1), 100)
	unknownKind := valid
	unknownKind.Kind = "paint"
	unknownKind.ID = mustULID(t)
	unknownRound := valid
	unknownRound.Round = "round-one"
	unknownRound.ID = mustULID(t)
	negativeAt := valid
	negativeAt.AtMs = -1
	negativeAt.ID = mustULID(t)
	wrongRoom := valid
	wrongRoom.Room = "zzzzzzzzzzzz"
	wrongRoom.ID = mustULID(t)
	badMark := valid
	badMark.Mark = &session.TacticalAnnotation{ID: "m9"}
	badMark.ID = mustULID(t)
	noClient := valid
	noClient.ClientID = ""
	noClient.ID = mustULID(t)
	mismatchedMarkID := valid
	mismatchedMarkID.MarkID = "other"
	mismatchedMarkID.ID = mustULID(t)
	var huge []Op
	for i := 0; i < MaxBatchOps+1; i++ {
		op := testOp(t, "alpha", int64(i+1), OpAdd, "0", "", testMark("m"+string(rune('a'+i%26)), 1, 1), int64(100+i))
		huge = append(huge, op)
	}

	cases := []struct {
		name string
		body any
	}{
		{"unknown kind", []Op{unknownKind}},
		{"unknown round", []Op{unknownRound}},
		{"negative atMs", []Op{negativeAt}},
		{"room mismatch", []Op{wrongRoom}},
		{"mark without points", []Op{badMark}},
		{"missing clientId", []Op{noClient}},
		{"mismatched markId", []Op{mismatchedMarkID}},
		{"empty batch", []Op{}},
		{"oversized batch", huge},
		{"not an array", map[string]any{"kind": "add"}},
	}
	for _, tc := range cases {
		body, err := json.Marshal(tc.body)
		if err != nil {
			t.Fatalf("%s: marshal: %v", tc.name, err)
		}
		resp, err := http.Post(endpoint, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("%s: POST: %v", tc.name, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", tc.name, resp.StatusCode)
		}
	}
	// Rejected batches left the board and the log untouched.
	if snap, _ := room.Snapshot(); len(snap.Drawings) != 0 {
		t.Errorf("the rejected batches changed the board: %+v", snap.Drawings)
	}
	if _, seq := room.OpsSince(0); seq != 0 {
		t.Errorf("the rejected batches wrote %d ops, want 0", seq)
	}

	// The same op shape is accepted once it is valid, and GET reports it.
	body, _ := json.Marshal([]Op{valid})
	resp, err := http.Post(endpoint, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("valid POST: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid POST status = %d, want 200", resp.StatusCode)
	}
	var result ApplyResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if result.Applied != 1 || result.Seq != 1 {
		t.Errorf("valid POST result = %+v, want applied 1 at seq 1", result)
	}

	for _, query := range []string{"?since=-1", "?since=abc"} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/share/"+room.ID()+"/ops"+query, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET ops%s status = %d, want 400", query, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/share/nosuchroom00/ops", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET ops on an unknown room status = %d, want 404", rec.Code)
	}
}

// TestOpsSeqReversalIsIgnored checks the per-client counter: a repeated or
// reordered Seq changes nothing, and the next in-order op still applies.
func TestOpsSeqReversalIsIgnored(t *testing.T) {
	room := testOpsRoom(t)
	first := applyOne(t, room, testOp(t, "alpha", 5, OpAdd, "0", "", testMark("m5", 5, 5), 100))
	if first.Applied != 1 {
		t.Fatalf("first op = %+v, want applied 1", first)
	}
	stale := applyOne(t, room, testOp(t, "alpha", 4, OpAdd, "0", "", testMark("m4", 4, 4), 200))
	if stale.Applied != 0 || stale.Ignored != 1 {
		t.Fatalf("stale seq = %+v, want ignored 1", stale)
	}
	repeat := applyOne(t, room, testOp(t, "alpha", 5, OpAdd, "0", "", testMark("m5b", 6, 6), 300))
	if repeat.Applied != 0 || repeat.Ignored != 1 {
		t.Fatalf("repeated seq = %+v, want ignored 1", repeat)
	}
	next := applyOne(t, room, testOp(t, "alpha", 6, OpAdd, "0", "", testMark("m6", 7, 7), 400))
	if next.Applied != 1 {
		t.Fatalf("next seq = %+v, want applied 1", next)
	}
	marks := marksOf(t, room, "0")
	if len(marks) != 2 || marks[0].ID != "m5" || marks[1].ID != "m6" {
		t.Errorf("marks = %+v, want only m5 and m6", marks)
	}
}

// TestOpsOnOpsHookGetsOnlyAcceptedOps checks the host's listener: it sees the
// ops that changed the state, normalized, and it may read the room from inside
// the hook (which would deadlock if the room lock were still held).
func TestOpsOnOpsHookGetsOnlyAcceptedOps(t *testing.T) {
	room := testOpsRoom(t)
	applyOne(t, room, testOp(t, "alpha", 1, OpAdd, "0", "", testMark("m1", 1, 1), 100))

	var got []Op
	room.OnOps(func(ops []Op) {
		got = append(got, ops...)
		if snap, ok := room.Snapshot(); !ok || len(snap.Drawings["0"].Annotations) != 2 {
			t.Errorf("Snapshot inside the hook = %+v, want the existing mark and the applied one", snap.Drawings)
		}
	})

	// One accepted add, one stale seq and one LWW loser in the same batch.
	_, err := room.ApplyOps([]Op{
		testOp(t, "beta", 1, OpAdd, "0", "", testMark("m2", 2, 2), 200),
		testOp(t, "alpha", 1, OpAdd, "0", "", testMark("m3", 3, 3), 300),
		testOp(t, "beta", 2, OpUpdate, "0", "", testMark("m1", 9, 9), 50),
	})
	if err != nil {
		t.Fatalf("ApplyOps: %v", err)
	}
	if len(got) != 1 || got[0].MarkID != "m2" {
		t.Fatalf("hook got %+v, want only the accepted m2 add", got)
	}
	if got[0].Mark == nil || got[0].Mark.V != session.AnnotationVersion {
		t.Errorf("hook op mark was not normalized: %+v", got[0].Mark)
	}
}

// TestOpsSSEBroadcastsTheMergedSnapshot checks that an op batch reaches the
// existing viewer stream as an ordinary state event.
func TestOpsSSEBroadcastsTheMergedSnapshot(t *testing.T) {
	srv := NewServer()
	room, err := srv.NewRoom()
	if err != nil {
		t.Fatalf("NewRoom: %v", err)
	}
	httpSrv := httptest.NewServer(srv)
	defer httpSrv.Close()

	resp, err := http.Get(httpSrv.URL + "/share/" + room.ID() + "/events")
	if err != nil {
		t.Fatalf("GET events: %v", err)
	}
	defer resp.Body.Close()

	body, _ := json.Marshal([]Op{testOp(t, "beta", 1, OpAdd, "2", "", testMark("remote-1", 42, 42), 500)})
	postResp, err := http.Post(httpSrv.URL+"/share/"+room.ID()+"/ops", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST ops: %v", err)
	}
	postResp.Body.Close()
	if postResp.StatusCode != http.StatusOK {
		t.Fatalf("POST ops status = %d, want 200", postResp.StatusCode)
	}

	event, err := readEvent(bufio.NewReader(resp.Body), 3*time.Second)
	if err != nil {
		t.Fatalf("read SSE event: %v", err)
	}
	if event.name != "state" {
		t.Fatalf("event name = %q, want state", event.name)
	}
	var snap Snapshot
	if err := json.Unmarshal([]byte(event.data), &snap); err != nil {
		t.Fatalf("decode state event: %v", err)
	}
	marks := snap.Drawings["2"].Annotations
	if len(marks) != 1 || marks[0].ID != "remote-1" {
		t.Errorf("broadcast marks = %+v, want remote-1", marks)
	}
}

// TestNewULIDIsTwentySixBase32Characters pins the identifier shape: the op ID
// is a client-generated ULID, so it must always be encodable and unique.
func TestNewULIDIsTwentySixBase32Characters(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 128; i++ {
		id, err := NewULID()
		if err != nil {
			t.Fatalf("NewULID: %v", err)
		}
		if len(id) != 26 {
			t.Fatalf("ULID %q has %d characters, want 26", id, len(id))
		}
		for _, r := range id {
			if !strings.ContainsRune(ulidAlphabet, r) {
				t.Fatalf("ULID %q contains %q, which is not in the ULID alphabet", id, r)
			}
		}
		if seen[id] {
			t.Fatalf("ULID %q repeated", id)
		}
		seen[id] = true
	}
}

// mustULID is a fresh op ID for a hand-built test op.
func mustULID(t *testing.T) string {
	t.Helper()
	id, err := NewULID()
	if err != nil {
		t.Fatalf("NewULID: %v", err)
	}
	return id
}

// stripRoom clears the server-stamped Room field, so a test can replay ops
// fetched from one room into another.
func stripRoom(ops []Op) []Op {
	out := make([]Op, len(ops))
	for i, op := range ops {
		op.Room = ""
		out[i] = op
	}
	return out
}

// snapshotDrawings returns a deep copy of the room's drawings for comparing two
// rooms.
func snapshotDrawings(t *testing.T, room *Room) map[string]session.RoundDrawing {
	t.Helper()
	snap, _ := room.Snapshot()
	return snap.Drawings
}
