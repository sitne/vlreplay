// Package share serves a tactical board to other machines on the loopback
// interface.
//
// The host — the native UI — creates a room, binds it to a loopback HTTP server
// and publishes a Snapshot whenever the board changes. A spectator opens the
// room's URL in a browser: the page draws the board from GET /share/{room}/state
// and then follows GET /share/{room}/events, an SSE stream that pushes a "state"
// event on every publish and a comment ping every 15 seconds.
//
// A room can also be co-edited by native clients: POST /share/{room}/ops applies
// a batch of drawing operations (ops.go) with last-writer-wins merging and
// append-only persistence, and GET /share/{room}/ops?since= lets a reconnecting
// client catch up. The browser page stays read-only; only native clients post
// ops.
//
// Rooms live in memory and are named by 12 random characters, so a room ID
// cannot be guessed and one room never exposes another's board. There is no
// authentication: the server is for a loopback-only share, and the host is
// responsible for keeping the listener on 127.0.0.1.
package share

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/tactical"
)

const (
	// RoomIDLen is the character count of a room ID: 12 characters of a 36
	// character alphabet is about 62 bits, far past guessing.
	RoomIDLen = 12
	// subscriberBuffer is how many unpublished snapshots one subscriber may
	// have queued. A publisher never blocks: a subscriber whose buffer is full
	// is dropped rather than allowed to stall the room.
	subscriberBuffer = 1
	// pingInterval keeps an idle SSE stream and any intermediate proxy alive.
	pingInterval = 15 * time.Second
)

// roomAlphabet is the room ID alphabet: lower-case letters and digits, so an
// ID survives a URL, a clipboard and a chat message unchanged.
const roomAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// Snapshot is the board state a spectator sees: which replay (or strat board)
// it belongs to, the round (or step) showing, and every round's drawings.
type Snapshot struct {
	ReplayID  string                           `json:"replayId"`
	Round     int                              `json:"round"`
	Drawings  map[string]session.RoundDrawing  `json:"drawings"`
	Tokens    map[string][]tactical.BoardToken `json:"tokens,omitempty"`
	StepNames map[string]string                `json:"stepNames,omitempty"`
	StepNotes map[string]string                `json:"stepNotes,omitempty"`
	UpdatedAt string                           `json:"updatedAt"`
}

// clone deep-copies the snapshot, so a published state can never change after
// the publisher returns and every subscriber reads the same immutable value.
func (s Snapshot) clone() Snapshot {
	out := s
	out.Drawings = make(map[string]session.RoundDrawing, len(s.Drawings))
	for key, drawing := range s.Drawings {
		cp := session.RoundDrawing{
			Annotations: make([]session.TacticalAnnotation, len(drawing.Annotations)),
		}
		for i, ann := range drawing.Annotations {
			cp.Annotations[i] = ann
			cp.Annotations[i].Points = append([][2]float64(nil), ann.Points...)
			if ann.Style != nil {
				style := *ann.Style
				cp.Annotations[i].Style = &style
			}
		}
		if drawing.Ruler != nil {
			ruler := *drawing.Ruler
			cp.Ruler = &ruler
		}
		out.Drawings[key] = cp
	}
	if len(s.Tokens) > 0 {
		out.Tokens = make(map[string][]tactical.BoardToken, len(s.Tokens))
		for key, toks := range s.Tokens {
			out.Tokens[key] = tactical.CloneTokens(toks)
		}
	}
	if len(s.StepNames) > 0 {
		out.StepNames = make(map[string]string, len(s.StepNames))
		for k, v := range s.StepNames {
			out.StepNames[k] = v
		}
	}
	if len(s.StepNotes) > 0 {
		out.StepNotes = make(map[string]string, len(s.StepNotes))
		for k, v := range s.StepNotes {
			out.StepNotes[k] = v
		}
	}
	return out
}

// NewRoomID returns an unguessable room ID of RoomIDLen characters.
func NewRoomID() (string, error) {
	id := make([]byte, 0, RoomIDLen)
	buf := make([]byte, RoomIDLen*2)
	for len(id) < RoomIDLen {
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("share: generate room id: %w", err)
		}
		for _, b := range buf {
			// 252 is the largest multiple of 36 below 256, so the modulo below
			// stays uniform instead of favouring the first bytes of the range.
			if int(b) >= 252 {
				continue
			}
			id = append(id, roomAlphabet[int(b)%len(roomAlphabet)])
			if len(id) == RoomIDLen {
				break
			}
		}
	}
	return string(id), nil
}

// Server is the host's HTTP surface: one mux over every room it created. It is
// the value passed to http.Serve, so it is the host's http.Handler.
type Server struct {
	mu    sync.Mutex
	rooms map[string]*Room
	mux   *http.ServeMux

	// dataDir is the root of the rooms' op logs (ops.go). An empty dataDir
	// keeps every room in memory, which is what NewServer does.
	dataDir string
}

// NewServer returns an empty in-memory server: rooms keep their op log in
// memory only and a restart loses them. Rooms are created with NewRoom.
func NewServer() *Server { return NewServerAt("") }

// NewServerAt returns an empty server that persists each room's op log under
// <dataDir>/share/<room>/ops.jsonl. Rooms are created with NewRoom or reopened
// with OpenRoom.
func NewServerAt(dataDir string) *Server {
	s := &Server{rooms: map[string]*Room{}, dataDir: dataDir}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /share/{room}", s.servePage)
	mux.HandleFunc("GET /share/{room}/state", s.serveState)
	mux.HandleFunc("GET /share/{room}/events", s.serveEvents)
	mux.HandleFunc("GET /share/{room}/ops", s.serveOpsGet)
	mux.HandleFunc("POST /share/{room}/ops", s.serveOpsPost)
	s.mux = mux
	return s
}

// NewRoom creates a room and returns it. The caller publishes its first
// snapshot and hands the room's ID to the spectator.
func (s *Server) NewRoom() (*Room, error) {
	for {
		id, err := NewRoomID()
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		if _, exists := s.rooms[id]; !exists {
			room, err := s.newRoomLocked(id)
			if err != nil {
				s.mu.Unlock()
				return nil, err
			}
			s.rooms[id] = room
			s.mu.Unlock()
			return room, nil
		}
		s.mu.Unlock()
	}
}

// OpenRoom opens the room with id, replaying its persisted op log when the
// server has a data directory. A host that wants the same room after a restart
// calls OpenRoom with the ID it shared before; NewRoom makes a fresh one.
func (s *Server) OpenRoom(id string) (*Room, error) {
	if !validRoomID(id) {
		return nil, fmt.Errorf("share: invalid room id %q", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if room, exists := s.rooms[id]; exists {
		return room, nil
	}
	room, err := s.newRoomLocked(id)
	if err != nil {
		return nil, err
	}
	s.rooms[id] = room
	return room, nil
}

// newRoomLocked builds a room and restores its board from the op log. The
// caller holds s.mu.
func (s *Server) newRoomLocked(id string) (*Room, error) {
	room := &Room{
		id:      id,
		dataDir: s.dataDir,
		state:   Snapshot{Drawings: map[string]session.RoundDrawing{}},
		subs:    map[*subscriber]struct{}{},
		board:   newBoardState(),
	}
	if err := room.openOpsLog(); err != nil {
		return nil, err
	}
	return room, nil
}

// Room returns the room with id. An unknown ID is the same answer as someone
// else's room: nothing.
func (s *Server) Room(id string) (*Room, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	room, ok := s.rooms[id]
	return room, ok
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

// Room is one shared board: its latest snapshot, the subscribers following it
// and the co-editing state behind it (ops.go).
type Room struct {
	id      string
	dataDir string

	mu       sync.Mutex
	state    Snapshot
	hasState bool
	subs     map[*subscriber]struct{}

	// board is the merged mark state the ops maintain; log is the accepted ops
	// in log order (log position = index + 1) and logPath is its file, or "" in
	// an in-memory server. metaPath keeps the published ReplayID/Round beside
	// the log. opHooks are the host's listeners (OnOps).
	board    *boardState
	log      []Op
	logPath  string
	metaPath string
	opHooks  []func([]Op)
}

// ID is the room's unguessable name, the path segment of its URL.
func (r *Room) ID() string { return r.id }

// Publish records state as the room's current snapshot and pushes it to every
// subscriber. It never blocks on a subscriber: one whose buffered channel is
// full is disconnected, so a stalled reader costs the room nothing but its own
// stream.
//
// With co-editing, Publish owns the snapshot's metadata — which replay is
// shared and which round is showing — while the ops own the marks. The first
// Publish of a room also seeds the board with the drawings it carries, so a
// room shared mid-session starts from the host's board; a later Publish only
// moves ReplayID/Round, because replacing the drawings would silently drop a
// peer's op that landed in between.
func (r *Room) Publish(state Snapshot) {
	snap := state.clone()
	if snap.Drawings == nil {
		snap.Drawings = map[string]session.RoundDrawing{}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case r.state.ReplayID != "" && snap.ReplayID != "" && snap.ReplayID != r.state.ReplayID:
		// The host switched to another replay or strat board while sharing:
		// clear the old board through the log and seed the new one, so peers
		// and a restart see the new board rather than an overlay of both.
		r.resetBoardLocked(snap.Drawings)
	case !r.board.seeded && r.board.untouched():
		r.seedLocked(snap.Drawings)
	}
	if r.state.ReplayID != snap.ReplayID || r.state.Round != snap.Round {
		r.writeMeta(roomMeta{ReplayID: snap.ReplayID, Round: snap.Round})
	}
	r.state.ReplayID = snap.ReplayID
	r.state.Round = snap.Round
	r.state.Drawings = r.board.drawings()
	r.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	r.hasState = true
	r.broadcastLocked(r.state)
}

// refreshStateLocked rebuilds the snapshot's drawings from the merged board
// after an op batch. The caller holds r.mu.
func (r *Room) refreshStateLocked() {
	r.state.Drawings = r.board.drawings()
	r.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	r.hasState = true
}

// broadcastLocked queues snap for every subscriber. The caller holds r.mu. A
// subscriber whose one-slot buffer is full is dropped rather than allowed to
// stall the room.
func (r *Room) broadcastLocked(snap Snapshot) {
	for sub := range r.subs {
		select {
		case sub.ch <- snap:
		default:
			r.removeLocked(sub)
		}
	}
}

// Snapshot returns a copy of the room's current state and whether anything has
// been published yet. The copy keeps a caller from editing the room through the
// value it was handed.
func (r *Room) Snapshot() (Snapshot, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.clone(), r.hasState
}

// subscriber is one live SSE stream's queue.
type subscriber struct {
	ch chan Snapshot
}

// subscribe registers a subscriber and returns the state to send it first, both
// under one lock, so a publish can never slip between the registration and the
// initial state.
func (r *Room) subscribe() (*subscriber, Snapshot, bool) {
	sub := &subscriber{ch: make(chan Snapshot, subscriberBuffer)}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.subs[sub] = struct{}{}
	return sub, r.state, r.hasState
}

// unsubscribe removes sub. It is idempotent: Publish may already have dropped
// the subscriber as slow, in which case its channel is closed and a second
// unsubscribe is a no-op.
func (r *Room) unsubscribe(sub *subscriber) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.removeLocked(sub)
}

// subscriberCount is how many streams the room is following. It is the test's
// view of a connection being cleaned up on disconnect.
func (r *Room) subscriberCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.subs)
}

func (r *Room) removeLocked(sub *subscriber) {
	if _, ok := r.subs[sub]; !ok {
		return
	}
	delete(r.subs, sub)
	close(sub.ch)
}

// servePage answers GET /share/{room} with the read-only viewer.
func (s *Server) servePage(w http.ResponseWriter, r *http.Request) {
	room, ok := s.Room(r.PathValue("room"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if err := pageTemplate.Execute(w, struct{ Room string }{Room: room.ID()}); err != nil {
		// The status is already 200 at this point; a broken write cannot be
		// reported to the client, and the spectator's EventSource retry is the
		// recovery path.
		return
	}
}

// serveState answers GET /share/{room}/state with the room's current snapshot.
func (s *Server) serveState(w http.ResponseWriter, r *http.Request) {
	room, ok := s.Room(r.PathValue("room"))
	if !ok {
		writeError(w, http.StatusNotFound, "share room not found")
		return
	}
	snap, hasState := room.Snapshot()
	if !hasState {
		// A room the host has not published to yet still answers with the empty
		// shape, so a spectator's first fetch is a board with no marks rather
		// than a transport error.
		snap = Snapshot{Drawings: map[string]session.RoundDrawing{}}
	}
	writeJSON(w, http.StatusOK, snap)
}

// serveEvents answers GET /share/{room}/events with the room's SSE stream.
func (s *Server) serveEvents(w http.ResponseWriter, r *http.Request) {
	room, ok := s.Room(r.PathValue("room"))
	if !ok {
		writeError(w, http.StatusNotFound, "share room not found")
		return
	}
	// Subscribe before the headers are written: a publish that lands between
	// subscribe and the first write is queued, never lost.
	sub, initial, hasState := room.subscribe()
	defer room.unsubscribe(sub)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flush(w)
	if hasState {
		if err := writeStateEvent(w, initial); err != nil {
			return
		}
		flush(w)
	}

	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case snap, ok := <-sub.ch:
			if !ok {
				// Publish dropped this subscriber as slow.
				return
			}
			if err := writeStateEvent(w, snap); err != nil {
				return
			}
			flush(w)
		case <-ping.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flush(w)
		}
	}
}

// writeStateEvent writes one SSE "state" event carrying snap as JSON.
func writeStateEvent(w io.Writer, snap Snapshot) error {
	payload, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: state\ndata: %s\n\n", payload)
	return err
}

func flush(w http.ResponseWriter) {
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	payload, err := json.Marshal(v)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encode the response")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(append(payload, '\n'))
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
