package nativeui

// Tests for read-only board sharing: the 共有 pill starts the loopback server,
// copies the URL, serves the state the native session holds, and republishes
// when a mark is committed. The share package's own tests cover the SSE stream,
// the room routing and the slow-subscriber policy.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/share"
)

// TestShareButtonStartsTheReadOnlyViewer drives the real screen: the button is
// in the top bar, pressing it binds a 127.0.0.1 server and copies the URL, the
// state route answers with the open replay, and a committed mark reaches the
// spectator.
func TestShareButtonStartsTheReadOnlyViewer(t *testing.T) {
	a := New(syntheticPaths(t))
	if err := a.Open(syntheticReplayID); err != nil {
		t.Fatalf("Open(%q): %v", syntheticReplayID, err)
	}
	var copied []string
	a.copyText = func(text string) { copied = append(copied, text) }

	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	if _, ok := tt.Access("共有"); !ok {
		t.Fatalf("the top bar has no 共有 control; texts: %q", tt.Texts())
	}
	if err := tt.Click("共有"); err != nil {
		t.Fatalf("click 共有: %v", err)
	}
	tt.Frame()

	url := a.share.url
	if url == "" {
		t.Fatal("共有 did not start a share room")
	}
	if !strings.HasPrefix(url, "http://127.0.0.1:") || !strings.Contains(url, "/share/") {
		t.Errorf("share URL = %q, want a loopback /share/{room} URL", url)
	}
	if len(copied) != 1 || copied[0] != url {
		t.Errorf("clipboard = %q, want the share URL %q", copied, url)
	}
	// The screenshot hook the other dialogs use: with V2T_PICKER_CAPTURE set,
	// this writes the bar with the 共有 pill and its confirmation toast.
	maybeCapturePicker(t, "share-button.png", tt.Image())

	state := fetchShareState(t, url+"/state")
	if state.ReplayID != a.rep.id {
		t.Errorf("shared replayId = %q, want %q", state.ReplayID, a.rep.id)
	}
	if state.Round != a.rep.roundIndex {
		t.Errorf("shared round = %d, want the showing round %d", state.Round, a.rep.roundIndex)
	}
	if state.UpdatedAt == "" {
		t.Error("shared state has no updatedAt")
	}

	page := fetchText(t, url)
	if !strings.Contains(page, a.share.room.ID()) || !strings.Contains(page, "読み取り専用") {
		t.Error("the share page does not name the room and its read-only contract")
	}

	// A committed mark is published at once, without waiting for the next save
	// frame: the spectator's page is the host's board, not a stale copy.
	p := a.rep
	p.annotations = append(p.annotations, session.TacticalAnnotation{
		ID:     "ann-share-test",
		Kind:   annotationKindArrow,
		Color:  "#facc15",
		Points: [][2]float64{{-400, -200}, {400, 200}},
		V:      session.AnnotationVersion,
		Style: &session.AnnotationStyle{
			Dash: session.DashSolid, StartCap: session.CapNone, EndCap: session.CapArrow,
		},
	})
	p.commitDrawing()

	state = fetchShareState(t, url+"/state")
	round := state.Drawings[p.roundKey()]
	found := false
	for _, ann := range round.Annotations {
		if ann.ID == "ann-share-test" {
			found = true
			if len(ann.Points) != 2 || ann.Points[1] != [2]float64{400, 200} {
				t.Errorf("shared mark points = %+v, want the committed geometry", ann.Points)
			}
		}
	}
	if !found {
		t.Errorf("the committed mark is not in the shared round: %+v", round.Annotations)
	}

	// Pressing 共有 again keeps the same room: two ports (and two URLs) for one
	// board would leave the first spectator watching an abandoned room.
	if err := tt.Click("共有"); err != nil {
		t.Fatalf("click 共有 again: %v", err)
	}
	tt.Frame()
	if a.share.url != url {
		t.Errorf("the second 共有 press changed the URL from %q to %q", url, a.share.url)
	}
	if len(copied) != 2 || copied[1] != url {
		t.Errorf("the second 共有 press did not re-copy the URL: %q", copied)
	}
}

// fetchShareState reads and decodes one JSON snapshot from the share server.
func fetchShareState(t *testing.T, url string) share.Snapshot {
	t.Helper()
	var snap share.Snapshot
	body := fetchText(t, url)
	if err := json.Unmarshal([]byte(body), &snap); err != nil {
		t.Fatalf("decode %s: %v; body: %s", url, err, body)
	}
	return snap
}

// fetchText GETs url with a bounded wait, so a share server that never answers
// fails the test instead of hanging the native UI suite.
func fetchText(t *testing.T, url string) string {
	t.Helper()
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status %d", url, resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	return string(body)
}

// readShareOps reads the room's op log from disk, one JSON op per line.
func readShareOps(t *testing.T, dataDir, roomID string) []share.Op {
	t.Helper()
	path := filepath.Join(dataDir, "share", roomID, "ops.jsonl")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read op log %s: %v", path, err)
	}
	var ops []share.Op
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var op share.Op
		if err := json.Unmarshal([]byte(line), &op); err != nil {
			t.Fatalf("decode %q: %v", line, err)
		}
		ops = append(ops, op)
	}
	return ops
}

// postShareOps posts a remote batch to the room and returns the result.
func postShareOps(t *testing.T, url string, ops []share.Op) share.ApplyResult {
	t.Helper()
	body, err := json.Marshal(ops)
	if err != nil {
		t.Fatalf("marshal ops: %v", err)
	}
	resp, err := http.Post(url+"/ops", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST ops: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST ops status = %d: %s", resp.StatusCode, raw)
	}
	var result share.ApplyResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode apply result: %v", err)
	}
	return result
}

// findShareMark returns the mark with id in the snapshot's round.
func findShareMark(snap share.Snapshot, round, id string) *session.TacticalAnnotation {
	for i := range snap.Drawings[round].Annotations {
		if snap.Drawings[round].Annotations[i].ID == id {
			return &snap.Drawings[round].Annotations[i]
		}
	}
	return nil
}

// TestShareLocalEditsBecomeRoomOps drives the real screen: a committed mark, a
// move and a delete each arrive at the room as an add, an update and a delete op
// from this app's client ID, and the op log on disk holds them.
func TestShareLocalEditsBecomeRoomOps(t *testing.T) {
	paths := syntheticPaths(t)
	a, _, p := startSharedReplayWithPaths(t, paths)
	round := p.shareRoundKey()
	p.annotations = append(p.annotations, session.TacticalAnnotation{
		ID:     "ann-local",
		Kind:   annotationKindArrow,
		Color:  "#facc15",
		Points: [][2]float64{{0, 0}, {100, 100}},
	})
	p.commitDrawing()

	state := fetchShareState(t, a.share.url+"/state")
	mark := findShareMark(state, round, "ann-local")
	if mark == nil {
		t.Fatalf("the committed mark is not in the shared round: %+v", state.Drawings[round].Annotations)
	}
	if got := opsFromClient(readShareOps(t, paths.DataDir, a.share.room.ID()), a.share.clientID); len(got) != 1 || got[0].Kind != share.OpAdd || got[0].MarkID != "ann-local" {
		t.Fatalf("local ops after the add = %+v, want one add for ann-local", got)
	}

	// A move is an update op with the same ID, not a delete+add pair.
	for i := range p.annotations {
		if p.annotations[i].ID == "ann-local" {
			p.annotations[i].Points = [][2]float64{{0, 0}, {250, 250}}
		}
	}
	p.commitDrawing()
	state = fetchShareState(t, a.share.url+"/state")
	mark = findShareMark(state, round, "ann-local")
	if mark == nil || mark.Points[len(mark.Points)-1] != [2]float64{250, 250} {
		t.Fatalf("moved mark = %+v, want the update's geometry", mark)
	}
	got := opsFromClient(readShareOps(t, paths.DataDir, a.share.room.ID()), a.share.clientID)
	if len(got) != 2 || got[1].Kind != share.OpUpdate || got[1].MarkID != "ann-local" {
		t.Fatalf("local ops after the move = %+v, want the add then an update", got)
	}

	// A second mark keeps the delete a delete op rather than a clear: deleting
	// the round's last mark empties the round, which the diff expresses as clear.
	p.annotations = append(p.annotations, session.TacticalAnnotation{
		ID: "ann-keeper", Kind: annotationKindPen, Color: "#38bdf8",
		Points: [][2]float64{{5, 5}, {15, 15}},
	})
	p.commitDrawing()

	// Deleting the selected mark is a delete op, and the room drops it.
	p.selected = drawHit{kind: drawHitAnnotation, id: "ann-local"}
	if !p.deleteSelected() {
		t.Fatal("deleteSelected did not delete ann-local")
	}
	state = fetchShareState(t, a.share.url+"/state")
	if mark := findShareMark(state, round, "ann-local"); mark != nil {
		t.Fatalf("the deleted mark is still shared: %+v", mark)
	}
	got = opsFromClient(readShareOps(t, paths.DataDir, a.share.room.ID()), a.share.clientID)
	if len(got) != 4 || got[2].Kind != share.OpAdd || got[3].Kind != share.OpDelete || got[3].MarkID != "ann-local" {
		t.Fatalf("local ops after the delete = %+v, want add, update, add, delete", got)
	}

	// Undo restores the deleted mark under a fresh ID (the old ID is
	// tombstoned), redo deletes it again, and 全消去 ends the round with a
	// clear op; every step is an op a peer follows.
	if !p.undoDrawing() {
		t.Fatal("undoDrawing did not undo the delete")
	}
	state = fetchShareState(t, a.share.url+"/state")
	if mark := findShareMark(state, round, "ann-local"); mark != nil {
		t.Errorf("undo kept the tombstoned ID: %+v", mark)
	}
	if len(state.Drawings[round].Annotations) != 2 {
		t.Errorf("marks in the room after undo = %+v, want the keeper and the restored mark", state.Drawings[round].Annotations)
	}
	if !p.redoDrawing() {
		t.Fatal("redoDrawing did not redo the delete")
	}
	state = fetchShareState(t, a.share.url+"/state")
	if len(state.Drawings[round].Annotations) != 1 || state.Drawings[round].Annotations[0].ID != "ann-keeper" {
		t.Errorf("marks after redo = %+v, want only ann-keeper", state.Drawings[round].Annotations)
	}
	if !p.clearDrawings() {
		t.Fatal("clearDrawings reported nothing to clear")
	}
	state = fetchShareState(t, a.share.url+"/state")
	if len(state.Drawings[round].Annotations) != 0 {
		t.Errorf("the room still has marks after 全消去: %+v", state.Drawings[round].Annotations)
	}
	got = opsFromClient(readShareOps(t, paths.DataDir, a.share.room.ID()), a.share.clientID)
	if len(got) != 7 || got[4].Kind != share.OpAdd || got[5].Kind != share.OpDelete || got[6].Kind != share.OpClear {
		t.Fatalf("local ops after undo, redo and clear = %+v, want add/delete/clear at the end", got)
	}
}

// TestShareAppliesRemoteOps checks the other half: a peer's ops posted to the
// room reach the host's board on the next frame, without being re-posted by the
// host, and the host's session is saved with them.
func TestShareAppliesRemoteOps(t *testing.T) {
	paths := syntheticPaths(t)
	a, tt, p := startSharedReplayWithPaths(t, paths)
	round := p.shareRoundKey()

	remoteID, err := share.NewULID()
	if err != nil {
		t.Fatalf("NewULID: %v", err)
	}
	atMs := time.Now().UnixMilli()
	postShareOps(t, a.share.url, []share.Op{{
		ID:       remoteID,
		ClientID: "remote-client",
		Seq:      1,
		Kind:     share.OpAdd,
		Round:    round,
		MarkID:   "ann-remote",
		Mark: &session.TacticalAnnotation{
			ID: "ann-remote", Kind: annotationKindPen, Color: "#38bdf8",
			Points: [][2]float64{{0, 0}, {20, 20}},
		},
		AtMs: atMs,
	}})
	tt.Frame()

	if mark := findMarkIn(p.annotations, "ann-remote"); mark == nil {
		t.Fatalf("the remote mark is not on the host board: %+v", p.annotations)
	}
	state := fetchShareState(t, a.share.url+"/state")
	if mark := findShareMark(state, round, "ann-remote"); mark == nil {
		t.Fatalf("the remote mark is not in the room: %+v", state.Drawings[round].Annotations)
	}
	// The host must not echo a peer's op back into the room.
	if got := opsFromClient(readShareOps(t, paths.DataDir, a.share.room.ID()), a.share.clientID); len(got) != 0 {
		t.Fatalf("the host posted %d ops for a remote edit: %+v", len(got), got)
	}
	// The next frame's save wrote the peer's mark into the session file.
	saved, err := a.sessions.Get(syntheticReplayID)
	if err != nil {
		t.Fatalf("Get session: %v", err)
	}
	if mark := findMarkIn(saved.Drawings[round].Annotations, "ann-remote"); mark == nil {
		t.Errorf("the remote mark was not saved: %+v", saved.Drawings[round].Annotations)
	}

	// A peer's update changes the geometry on the host board.
	postShareOps(t, a.share.url, []share.Op{{
		ID:       mustShareULID(t),
		ClientID: "remote-client",
		Seq:      2,
		Kind:     share.OpUpdate,
		Round:    round,
		MarkID:   "ann-remote",
		Mark: &session.TacticalAnnotation{
			ID: "ann-remote", Kind: annotationKindPen, Color: "#38bdf8",
			Points: [][2]float64{{0, 0}, {90, 90}},
		},
		AtMs: atMs + 10,
	}})
	tt.Frame()
	if mark := findMarkIn(p.annotations, "ann-remote"); mark == nil || mark.Points[len(mark.Points)-1] != [2]float64{90, 90} {
		t.Fatalf("host mark after the remote update = %+v, want the update's geometry", mark)
	}

	// A peer's delete removes it locally too.
	postShareOps(t, a.share.url, []share.Op{{
		ID:       mustShareULID(t),
		ClientID: "remote-client",
		Seq:      3,
		Kind:     share.OpDelete,
		Round:    round,
		MarkID:   "ann-remote",
		AtMs:     atMs + 20,
	}})
	tt.Frame()
	if mark := findMarkIn(p.annotations, "ann-remote"); mark != nil {
		t.Fatalf("the remote delete left the mark on the host board: %+v", mark)
	}
}

// TestShareUndoOfDeleteRestoresAFreshMarkID pins the tombstone/undo rule: a
// delete is permanent for its ID, so undo restores the mark under a new ID and
// the room accepts it, while an add for the dead ID is still ignored.
func TestShareUndoOfDeleteRestoresAFreshMarkID(t *testing.T) {
	paths := syntheticPaths(t)
	a, _, p := startSharedReplayWithPaths(t, paths)
	round := p.shareRoundKey()

	// Two marks, so deleting one is a delete op rather than a clear.
	p.annotations = append(p.annotations,
		session.TacticalAnnotation{
			ID: "ann-keep", Kind: annotationKindPen, Color: "#facc15",
			Points: [][2]float64{{0, 0}, {10, 10}},
		},
		session.TacticalAnnotation{
			ID: "ann-dead", Kind: annotationKindPen, Color: "#ef4444",
			Points: [][2]float64{{20, 20}, {30, 30}},
		})
	p.commitDrawing()
	p.selected = drawHit{kind: drawHitAnnotation, id: "ann-dead"}
	if !p.deleteSelected() {
		t.Fatal("deleteSelected did not delete ann-dead")
	}
	if !p.undoDrawing() {
		t.Fatal("undoDrawing did not undo the delete")
	}

	restored := findMarkIn(p.annotations, "ann-dead")
	if restored != nil {
		t.Fatalf("undo reused the tombstoned mark ID: %+v", p.annotations)
	}
	marks := p.annotations
	if len(marks) != 2 || marks[0].ID != "ann-keep" || !strings.HasPrefix(marks[1].ID, "ann-") {
		t.Fatalf("marks after undo = %+v, want ann-keep and a fresh mark", marks)
	}
	freshID := marks[1].ID

	state := fetchShareState(t, a.share.url+"/state")
	if findShareMark(state, round, "ann-dead") != nil {
		t.Error("the room kept the tombstoned mark")
	}
	if mark := findShareMark(state, round, freshID); mark == nil {
		t.Errorf("the room did not accept the restored mark %q: %+v", freshID, state.Drawings[round].Annotations)
	}

	// The dead ID stays dead even for a newer remote add.
	result := postShareOps(t, a.share.url, []share.Op{{
		ID:       mustShareULID(t),
		ClientID: "remote-client",
		Seq:      1,
		Kind:     share.OpAdd,
		Round:    round,
		MarkID:   "ann-dead",
		Mark: &session.TacticalAnnotation{
			ID: "ann-dead", Kind: annotationKindPen, Color: "#facc15",
			Points: [][2]float64{{0, 0}, {1, 1}},
		},
		AtMs: time.Now().UnixMilli() + 1000,
	}})
	if result.Applied != 0 || result.Ignored != 1 {
		t.Fatalf("add of a tombstoned ID = %+v, want ignored 1", result)
	}
}

// TestShareRoomSurvivesRestart checks the persisted room ID: a second app over
// the same data directory reopens the same room and its op log instead of
// starting an empty room, so a restart does not strand spectators.
func TestShareRoomSurvivesRestart(t *testing.T) {
	paths := syntheticPaths(t)
	a, tt, p := startSharedReplayWithPaths(t, paths)
	p.annotations = append(p.annotations, session.TacticalAnnotation{
		ID: "ann-restart", Kind: annotationKindPen, Color: "#facc15",
		Points: [][2]float64{{0, 0}, {30, 30}},
	})
	p.commitDrawing()
	tt.Frame()
	roomID := a.share.room.ID()

	// A fresh App over the same data directory is the restart: 共有 reopens the
	// room stored in DataDir/share/room-id and replays its log.
	a2 := New(paths)
	if err := a2.Open(syntheticReplayID); err != nil {
		t.Fatalf("Open after restart: %v", err)
	}
	a2.copyText = func(string) {}
	if err := a2.startShare(); err != nil {
		t.Fatalf("startShare after restart: %v", err)
	}
	a2.publishShare(a2.rep)
	if got := a2.share.room.ID(); got != roomID {
		t.Fatalf("room after restart = %q, want the remembered %q", got, roomID)
	}
	state := fetchShareState(t, a2.share.url+"/state")
	if mark := findShareMark(state, a2.rep.shareRoundKey(), "ann-restart"); mark == nil {
		t.Errorf("the restarted room lost the op-log mark: %+v", state.Drawings)
	}
	saved, err := a2.sessions.Get(syntheticReplayID)
	if err != nil {
		t.Fatalf("Get session after restart: %v", err)
	}
	if mark := findMarkIn(saved.Drawings["0"].Annotations, "ann-restart"); mark == nil {
		t.Errorf("the reopened session lost the saved mark: %+v", saved.Drawings)
	}
}

// TestShareLargeUndoIsPostedInBatches checks that a change bigger than one
// room batch is split instead of rejected: undoing a clear of more than
// MaxBatchOps marks restores every one of them.
func TestShareLargeUndoIsPostedInBatches(t *testing.T) {
	paths := syntheticPaths(t)
	a, _, p := startSharedReplayWithPaths(t, paths)
	round := p.shareRoundKey()
	count := share.MaxBatchOps + 44
	p.annotations = make([]session.TacticalAnnotation, 0, count)
	for i := 0; i < count; i++ {
		p.annotations = append(p.annotations, session.TacticalAnnotation{
			ID:     "ann-batch-" + strconv.Itoa(i),
			Kind:   annotationKindPen,
			Color:  "#facc15",
			Points: [][2]float64{{float64(i), 0}, {float64(i), 10}},
		})
	}
	p.commitDrawing()
	state := fetchShareState(t, a.share.url+"/state")
	if got := len(state.Drawings[round].Annotations); got != count {
		t.Fatalf("shared marks after the bulk add = %d, want %d", got, count)
	}
	if !p.clearDrawings() {
		t.Fatal("clearDrawings reported nothing to clear")
	}
	if !p.undoDrawing() {
		t.Fatal("undoDrawing did not undo the clear")
	}
	state = fetchShareState(t, a.share.url+"/state")
	if got := len(state.Drawings[round].Annotations); got != count {
		t.Fatalf("shared marks after undoing the clear = %d, want %d", got, count)
	}
	got := opsFromClient(readShareOps(t, paths.DataDir, a.share.room.ID()), a.share.clientID)
	if len(got) != count+1+count {
		t.Fatalf("local ops after add/clear/undo = %d, want %d", len(got), count+1+count)
	}
}

// startSharedReplayWithPaths is startSharedReplay with the caller's paths, so a
// test can read the session store and the op log from the same directory.
func startSharedReplayWithPaths(t *testing.T, paths config.Paths) (*App, *ui.Tester, *replaySession) {
	t.Helper()
	a := New(paths)
	if err := a.Open(syntheticReplayID); err != nil {
		t.Fatalf("Open(%q): %v", syntheticReplayID, err)
	}
	// The real clipboard needs the running desktop app; the URL itself is
	// covered by TestShareButtonStartsTheReadOnlyViewer.
	a.copyText = func(string) {}
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	if err := tt.Click("共有"); err != nil {
		t.Fatalf("click 共有: %v", err)
	}
	tt.Frame()
	if a.share.room == nil {
		t.Fatal("共有 did not start a room")
	}
	return a, tt, a.rep
}

// findMarkIn returns the mark with id in annotations.
func findMarkIn(annotations []session.TacticalAnnotation, id string) *session.TacticalAnnotation {
	for i := range annotations {
		if annotations[i].ID == id {
			return &annotations[i]
		}
	}
	return nil
}

// opsFromClient filters the log to the ops this app posted.
func opsFromClient(ops []share.Op, clientID string) []share.Op {
	out := make([]share.Op, 0, len(ops))
	for _, op := range ops {
		if op.ClientID == clientID {
			out = append(out, op)
		}
	}
	return out
}

// mustShareULID is a fresh op ID for a remote test op.
func mustShareULID(t *testing.T) string {
	t.Helper()
	id, err := share.NewULID()
	if err != nil {
		t.Fatalf("NewULID: %v", err)
	}
	return id
}
