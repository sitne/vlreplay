package nativeui

// Co-editable board sharing (internal/share).
//
// The replay top bar's 共有 pill starts a loopback-only HTTP server on an
// ephemeral 127.0.0.1 port, creates one room and copies the room URL to the
// clipboard. A spectator on the same machine opens the URL and follows the
// board read-only: internal/share serves the page, the JSON snapshot and the SSE
// stream, and this file keeps the room in step with the host's board.
//
// Co-editing runs through the room's op log. Every committed drawing change —
// an added mark, a move, an erase, a clear, an undo or a redo — is diffed
// against the round's previously committed marks and posted to the room as a
// batch of ops (add/update/delete/clear). The room merges each mark by
// last-writer-wins, appends the accepted ops to its log and broadcasts the
// merged snapshot. A peer's ops are applied to the host's own board on the UI
// thread, skipping the host's own ClientID; the browser page keeps its
// read-only rendering, so co-editing is native-to-native.
//
// The URL is the secret: the room ID is 12 random characters and an unknown or
// another room's ID is a 404. There is deliberately no authentication, so the
// listener stays on 127.0.0.1 and is never widened to a LAN address.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/share"
	"github.com/sitne/vlreplay/internal/tactical"
)

// shareState is the app's sharing session: nil until the 共有 pill is pressed,
// and then for the rest of the process. Reopening another replay or board
// republishes the same room, so one shared URL follows what the host shows.
type shareState struct {
	server      *share.Server
	room        *share.Room
	url         string
	err         string
	savedRoomID string

	// clientID identifies this process's ops in the room. Two clients of one
	// room must never share it, because an op is skipped locally by this ID.
	clientID string
	// seq is the per-client op sequence; it rises strictly with every op this
	// process posts. lastAtMs keeps the LWW timestamp of two ops made in the
	// same millisecond strictly increasing.
	seq      int64
	lastAtMs int64
	// tombstones are the mark IDs this process knows are deleted in the room.
	// A tombstone is permanent in the op model, so undoing a delete restores
	// the mark under a fresh ID (remapTombstoned) rather than reusing a dead one.
	tombstones map[string]struct{}
}

// startShare creates the room and starts serving it, once. A second call is a
// no-op, which is what makes 共有 idempotent: pressing it again re-copies the
// URL rather than opening a second port.
func (a *App) startShare() error {
	if a.share.room != nil {
		return nil
	}
	clientID, err := share.NewClientID()
	if err != nil {
		return err
	}
	// The room's op log lives under DataDir/share/<room>/ops.jsonl, so a server
	// that reopens this room (Server.OpenRoom) replays the board it had. The
	// room ID itself is kept under DataDir/share/room-id, so a restart shares
	// the same room (and its log) instead of starting an empty one.
	dataDir := dataDirOf(a.paths)
	server := share.NewServerAt(dataDir)
	room, err := a.openShareRoom(server)
	if err != nil {
		return err
	}
	// 127.0.0.1 with port 0: the OS picks a free port, so two vlreplay
	// processes and a developer's other servers never collide. Binding only the
	// loopback interface is the access control here.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	a.rememberShareRoom(room.ID())
	a.share = shareState{
		server:      server,
		room:        room,
		url:         "http://" + listener.Addr().String() + "/share/" + room.ID(),
		clientID:    clientID,
		savedRoomID: room.ID(),
		tombstones:  map[string]struct{}{},
	}
	room.OnOps(a.handleShareOps)
	httpSrv := &http.Server{
		Handler:           server,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		// Serve only returns when the listener fails; the process owns the
		// listener for its lifetime and never closes it, so the error has no
		// recovery here.
		_ = httpSrv.Serve(listener)
	}()
	return nil
}

// shareRoomIDPath is the file that remembers the room across restarts, beside
// the rooms' op logs.
func (a *App) shareRoomIDPath() string {
	return filepath.Join(dataDirOf(a.paths), "share", "room-id")
}

func (a *App) loadShareRoomID() {
	if raw, err := os.ReadFile(a.shareRoomIDPath()); err == nil {
		a.share.savedRoomID = strings.TrimSpace(string(raw))
	}
}

// openShareRoom reopens the remembered room, replaying its op log, and falls
// back to a fresh room when there is no remembered ID or it cannot be used.
func (a *App) openShareRoom(server *share.Server) (*share.Room, error) {
	if id := a.share.savedRoomID; id != "" {
		if room, err := server.OpenRoom(id); err == nil {
			return room, nil
		}
	}
	return server.NewRoom()
}

// rememberShareRoom writes the room ID for the next launch. It is best effort:
// an unwritable data directory still leaves a working in-memory room.
func (a *App) rememberShareRoom(id string) {
	a.share.savedRoomID = id
	path := a.shareRoomIDPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	_ = os.WriteFile(path, []byte(id+"\n"), 0o644)
}

// attachShare wires an open session to the shared room: a committed drawing
// change becomes ops, and a round switch republishes the board's metadata. It
// is safe to call before the room exists — the hooks check the room — so every
// open path can attach unconditionally.
func (a *App) attachShare(p *replaySession) {
	if p == nil {
		return
	}
	p.onDrawingsChanged = func() { a.publishShare(p) }
	p.onShareOps = func(round string, before, after []session.TacticalAnnotation) {
		a.shareLocalEdit(p, round, before, after)
	}
}

// shareSnapshot is the state a spectator sees for the open board. The drawings
// are the session's own map (all rounds), and Round is the round index of the
// key the viewer shows; a strat board publishes its steps under the same keys,
// so the same viewer works for both screens.
func (a *App) shareSnapshot(p *replaySession) share.Snapshot {
	snap := share.Snapshot{Drawings: map[string]session.RoundDrawing{}}
	if p == nil {
		return snap
	}
	if p.stratBoard != nil {
		snap.ReplayID = p.stratBoard.ID
		snap.Round = p.stratStepIdx
		snap.Tokens = make(map[string][]tactical.BoardToken, len(p.stratBoard.Steps))
		snap.StepNames = make(map[string]string, len(p.stratBoard.Steps))
		snap.StepNotes = make(map[string]string, len(p.stratBoard.Steps))
		for i := range p.stratBoard.Steps {
			k := strconv.Itoa(i)
			snap.Drawings[k] = session.RoundDrawing{
				Annotations: p.stratBoard.Steps[i].Annotations,
			}
			snap.Tokens[k] = tactical.CloneTokens(p.stratBoard.Steps[i].Tokens)
			snap.StepNames[k] = p.stratBoard.Steps[i].Name
			snap.StepNotes[k] = p.stratBoard.Steps[i].Notes
		}
		return snap
	}
	snap.ReplayID = p.id
	snap.Round = p.roundIndex
	if p.sess.Drawings != nil {
		snap.Drawings = p.sess.Drawings
	}
	return snap
}

// publishShare pushes the current board's metadata to the shared room: the
// room's first publish also seeds it with the board's marks, while later ones
// only move the shared ReplayID/Round (the ops own the marks). It is the
// replaySession.onDrawingsChanged hook's target and the save paths' extra call;
// with no room open it does nothing.
func (a *App) publishShare(p *replaySession) {
	if a.share.room == nil || p == nil {
		return
	}
	a.share.room.Publish(a.shareSnapshot(p))
}

// shareControl is the top bar's 共有 pill: pressing it starts the room (once),
// copies the URL and shows it. The accent face marks the open room the same way
// it marks the open analysis drawer, so the state is visible at a glance.
func (a *App) shareControl(c *ui.Context, p *replaySession) {
	sharing := a.share.room != nil
	pill := topBarTextPill(c, "share-open", "共有",
		"このボードの共有URLを発行してコピー（127.0.0.1 のみ・ネイティブ同士は共同編集）", sharing)
	if pill.Clicked() {
		a.toggleShare(p)
		c.Invalidate()
	}
}

// toggleShare starts sharing, or re-copies the URL of the running room, and
// reports the URL both to the clipboard and as a toast: the toast is the
// on-screen copy a user reads when the clipboard is unavailable.
func (a *App) toggleShare(p *replaySession) {
	if err := a.startShare(); err != nil {
		a.share.err = "共有サーバを起動できませんでした: " + err.Error()
		a.notifyError("共有できませんでした", err.Error())
		return
	}
	a.publishShare(p)
	if a.copyText != nil {
		a.copyText(a.share.url)
		a.notifySuccess("共有URLをコピーしました", a.share.url)
	} else {
		a.notifyInfo("共有URL", a.share.url)
	}
	a.announce("共有URL: " + a.share.url)
}

// shareID is the board identity a Snapshot carries: a strat board's own ID, or
// the replay's ID for an opened replay.
func (p *replaySession) shareID() string {
	if p.stratBoard != nil {
		return p.stratBoard.ID
	}
	return p.id
}

// shareLocalEdit turns one committed drawing change into room ops. before is
// the round's marks as of the previous commit and after is the live mark list
// (commitDrawing's p.annotations); the two describe an add, an update, a delete
// or a whole-round clear, and an undo or redo produces the same difference in
// reverse. The ops are posted synchronously to this process's own loopback
// server, which is the one path a spectator and a peer ever see.
func (a *App) shareLocalEdit(p *replaySession, round string, before, after []session.TacticalAnnotation) {
	if a.share.room == nil || p == nil || round == "" {
		return
	}
	// A mark whose ID is tombstoned cannot come back: undo of a delete must
	// restore it under a fresh ID, in the local board and in the op.
	a.share.remapTombstoned(p, round, before, after)
	ops := a.share.diffOps(round, before, after)
	if len(ops) == 0 {
		return
	}
	for _, op := range ops {
		switch op.Kind {
		case share.OpDelete:
			a.share.tombstones[op.MarkID] = struct{}{}
		case share.OpClear:
			for _, mark := range before {
				a.share.tombstones[mark.ID] = struct{}{}
			}
		}
	}
	if err := a.share.postOps(ops); err != nil {
		a.notifyOnce(toastWarning, "share-ops",
			"共有ボードの同期に失敗しました", err.Error())
		return
	}
	a.clearNotifyOnce("share-ops")
}

// handleShareOps is the room's OnOps listener. It runs on the HTTP handler's
// goroutine, so it only filters this process's own ops (they are already in the
// local board) and queues the rest for the UI thread.
func (a *App) handleShareOps(ops []share.Op) {
	if len(ops) == 0 || a.share.room == nil {
		return
	}
	remote := make([]share.Op, 0, len(ops))
	for _, op := range ops {
		if op.ClientID == a.share.clientID {
			continue
		}
		remote = append(remote, op)
	}
	if len(remote) == 0 {
		return
	}
	a.deferToUI(func() { a.applyRemoteShareOps(remote) })
}

// applyRemoteShareOps applies a peer's ops to the open board on the UI thread.
// The room's snapshot already has them; this keeps the host's own canvas, its
// next save and its undo history in agreement with what spectators see.
func (a *App) applyRemoteShareOps(ops []share.Op) {
	p := a.rep
	if p == nil || a.share.room == nil || len(ops) == 0 {
		return
	}
	// The room follows the board the host shows. An op queued just before the
	// host switched boards must not be painted onto the new one.
	if snap, ok := a.share.room.Snapshot(); ok && snap.ReplayID != "" && snap.ReplayID != p.shareID() {
		return
	}
	changed := false
	for _, op := range ops {
		if op.ClientID == a.share.clientID {
			continue
		}
		if a.applyRemoteOp(p, op) {
			changed = true
		}
	}
	if changed {
		// The next frame's save writes the peer's edit to the session file, so
		// reopening the replay later does not silently drop it.
		p.pendingSave = true
	}
}

// applyRemoteOp merges one peer op into the local board. The room already
// resolved the merge, so an op is applied in log order without a second LWW
// check. The current round's undo/redo snapshots are updated too: an undo after
// a peer's edit must undo the local edit, not the peer's.
func (a *App) applyRemoteOp(p *replaySession, op share.Op) bool {
	changed := false
	if p.sess.Drawings == nil {
		p.sess.Drawings = map[string]session.RoundDrawing{}
	}
	drawing := p.sess.Drawings[op.Round]
	if marks, ok := a.share.applyMarks(drawing.Annotations, op); ok {
		changed = true
		if len(marks) == 0 {
			delete(p.sess.Drawings, op.Round)
		} else {
			drawing.Annotations = marks
			p.sess.Drawings[op.Round] = drawing
		}
	}
	if p.stratBoard != nil {
		if idx, err := strconv.Atoi(op.Round); err == nil && idx >= 0 && idx < len(p.stratBoard.Steps) {
			step := &p.stratBoard.Steps[idx]
			if marks, ok := a.share.applyMarks(step.Annotations, op); ok {
				step.Annotations = marks
				changed = true
			}
		}
	}
	if p.shareRoundKey() != op.Round {
		return changed
	}
	if marks, ok := a.share.applyMarks(p.annotations, op); ok {
		p.annotations = marks
		changed = true
	}
	for i := range p.undo {
		if marks, ok := a.share.applyMarks(p.undo[i].annotations, op); ok {
			p.undo[i].annotations = marks
		}
	}
	for i := range p.redo {
		if marks, ok := a.share.applyMarks(p.redo[i].annotations, op); ok {
			p.redo[i].annotations = marks
		}
	}
	return changed
}

// applyMarks applies one op to one mark list and reports whether the list
// changed. A delete or a clear records the removed IDs as tombstones, which is
// what makes a later local undo of the deletion allocate a fresh ID.
func (s *shareState) applyMarks(marks []session.TacticalAnnotation, op share.Op) ([]session.TacticalAnnotation, bool) {
	switch op.Kind {
	case share.OpAdd, share.OpUpdate:
		if op.Mark == nil {
			return marks, false
		}
		if _, dead := s.tombstones[op.Mark.ID]; dead {
			return marks, false
		}
		mark := cloneAnnotation(*op.Mark)
		for i := range marks {
			if marks[i].ID != mark.ID {
				continue
			}
			if reflect.DeepEqual(marks[i], mark) {
				return marks, false
			}
			marks[i] = mark
			return marks, true
		}
		return append(marks, mark), true
	case share.OpDelete:
		kept := make([]session.TacticalAnnotation, 0, len(marks))
		for _, mark := range marks {
			if mark.ID == op.MarkID {
				s.tombstones[mark.ID] = struct{}{}
				continue
			}
			kept = append(kept, mark)
		}
		if len(kept) == len(marks) {
			return marks, false
		}
		return kept, true
	case share.OpClear:
		if len(marks) == 0 {
			return marks, false
		}
		for _, mark := range marks {
			s.tombstones[mark.ID] = struct{}{}
		}
		return nil, true
	}
	return marks, false
}

// diffOps is the local edit to room ops: an add for a mark the round did not
// have, an update for one whose geometry or look changed, a delete for one that
// is gone, and one clear when the whole round was emptied. The order is stable
// (after-list order, then the before-only marks), so the log reads naturally.
func (s *shareState) diffOps(round string, before, after []session.TacticalAnnotation) []share.Op {
	if len(before) == 0 && len(after) == 0 {
		return nil
	}
	if len(after) == 0 {
		return []share.Op{s.newOp(share.OpClear, round, "", nil)}
	}
	beforeByID := make(map[string]session.TacticalAnnotation, len(before))
	for _, mark := range before {
		beforeByID[mark.ID] = mark
	}
	afterIDs := make(map[string]struct{}, len(after))
	ops := make([]share.Op, 0, len(before)+len(after))
	for i := range after {
		mark := after[i]
		afterIDs[mark.ID] = struct{}{}
		old, existed := beforeByID[mark.ID]
		switch {
		case !existed:
			ops = append(ops, s.newOp(share.OpAdd, round, "", &mark))
		case !reflect.DeepEqual(old, mark):
			ops = append(ops, s.newOp(share.OpUpdate, round, "", &mark))
		}
	}
	for _, mark := range before {
		if _, still := afterIDs[mark.ID]; !still {
			ops = append(ops, s.newOp(share.OpDelete, round, mark.ID, nil))
		}
	}
	return ops
}

// newOp builds one op with a fresh ID, this client's ID and a strictly rising
// timestamp, so two edits in the same millisecond still order the way the user
// made them.
func (s *shareState) newOp(kind, round, markID string, mark *session.TacticalAnnotation) share.Op {
	s.seq++
	id, err := share.NewULID()
	if err != nil {
		id = fmt.Sprintf("op-%d", s.seq)
	}
	op := share.Op{
		ID:       id,
		ClientID: s.clientID,
		Seq:      s.seq,
		Kind:     kind,
		Round:    round,
		MarkID:   markID,
		AtMs:     s.nextAtMs(),
	}
	if mark != nil {
		copied := cloneAnnotation(*mark)
		op.Mark = &copied
	}
	return op
}

// nextAtMs returns the op's LWW timestamp: wall clock milliseconds, forced
// strictly forward so a later local edit always wins over an earlier one.
func (s *shareState) nextAtMs() int64 {
	now := time.Now().UnixMilli()
	if now <= s.lastAtMs {
		now = s.lastAtMs + 1
	}
	s.lastAtMs = now
	return now
}

// postOps sends a batch to this process's own room. It is synchronous: the
// room is loopback and a batch is one gesture, and a synchronous result means a
// failed sync is reported in the same frame that made the edit.
//
// A large change — undoing a clear can restore every mark of a busy round — is
// split into MaxBatchOps requests. The room's per-client Seq keeps the chunks in
// order and makes a retried chunk harmless.
func (s *shareState) postOps(ops []share.Op) error {
	if s.room == nil || s.url == "" {
		return nil
	}
	for start := 0; start < len(ops); start += share.MaxBatchOps {
		end := start + share.MaxBatchOps
		if end > len(ops) {
			end = len(ops)
		}
		if err := s.postOpChunk(ops[start:end]); err != nil {
			return err
		}
	}
	return nil
}

// postOpChunk posts one room-sized batch.
func (s *shareState) postOpChunk(ops []share.Op) error {
	payload, err := json.Marshal(ops)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url+"/ops", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("共有サーバが op を受け付けませんでした (HTTP %d)", resp.StatusCode)
	}
	return nil
}

// remapTombstoned gives a mark a fresh ID when its old ID is tombstoned. Undo of
// a delete, or undo of a clear, restores marks that the room has permanently
// deleted; keeping the old ID would make the room ignore the restore, so the
// local board and every list that remembers the mark are renamed and the add op
// carries the new ID.
func (s *shareState) remapTombstoned(p *replaySession, round string, lists ...[]session.TacticalAnnotation) {
	renamed := map[string]string{}
	for _, list := range lists {
		for i := range list {
			oldID := list[i].ID
			if oldID == "" {
				continue
			}
			if _, dead := s.tombstones[oldID]; !dead {
				continue
			}
			newID, ok := renamed[oldID]
			if !ok {
				newID = newShareMarkID()
				renamed[oldID] = newID
				p.renameMark(round, oldID, newID)
			}
			list[i].ID = newID
		}
	}
}

// renameMark replaces one mark ID everywhere the open session remembers the
// current round: the live list, the committed baseline, the save map, a strat
// step, and the undo/redo snapshots.
func (p *replaySession) renameMark(round, oldID, newID string) {
	for i := range p.annotations {
		if p.annotations[i].ID == oldID {
			p.annotations[i].ID = newID
		}
	}
	if drawing, ok := p.sess.Drawings[round]; ok {
		for i := range drawing.Annotations {
			if drawing.Annotations[i].ID == oldID {
				drawing.Annotations[i].ID = newID
			}
		}
		p.sess.Drawings[round] = drawing
	}
	if p.stratBoard != nil {
		if idx, err := strconv.Atoi(round); err == nil && idx >= 0 && idx < len(p.stratBoard.Steps) {
			for i := range p.stratBoard.Steps[idx].Annotations {
				if p.stratBoard.Steps[idx].Annotations[i].ID == oldID {
					p.stratBoard.Steps[idx].Annotations[i].ID = newID
				}
			}
		}
	}
	for i := range p.undo {
		for j := range p.undo[i].annotations {
			if p.undo[i].annotations[j].ID == oldID {
				p.undo[i].annotations[j].ID = newID
			}
		}
	}
	for i := range p.redo {
		for j := range p.redo[i].annotations {
			if p.redo[i].annotations[j].ID == oldID {
				p.redo[i].annotations[j].ID = newID
			}
		}
	}
}

// newShareMarkID returns a fresh annotation ID in the same shape newAnnotationID
// makes, so a restored mark is indistinguishable from a newly drawn one.
func newShareMarkID() string {
	if id, err := share.NewULID(); err == nil {
		return "ann-" + id
	}
	return "ann-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}
