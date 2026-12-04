package share

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sitne/vlreplay/internal/session"
)

// testSnapshot is a board with one arrow and one ruler, the two shapes a
// spectator has to see.
func testSnapshot(replayID string, round int) Snapshot {
	return Snapshot{
		ReplayID: replayID,
		Round:    round,
		Drawings: map[string]session.RoundDrawing{
			"2": {Annotations: []session.TacticalAnnotation{
				{
					ID:     "ann-1",
					Kind:   "arrow",
					Color:  "#facc15",
					Points: [][2]float64{{100, 200}, {400, 500}},
					V:      session.AnnotationVersion,
					Style:  &session.AnnotationStyle{Dash: session.DashDashed, StartCap: session.CapNone, EndCap: session.CapArrow},
				},
				{
					ID:     session.LegacyRulerMarkID,
					Kind:   session.RulerMarkKind,
					Color:  session.RulerMarkColor,
					Points: [][2]float64{{0, 0}, {300, 400}},
					Label:  "5.0 m  (近接武器 0.7s / ライフル 0.9s)",
					V:      session.AnnotationVersion,
					Style:  &session.AnnotationStyle{Dash: session.DashSolid, StartCap: session.CapNone, EndCap: session.CapNone},
				},
			}},
		},
	}
}

// TestStateReturnsTheCurrentSnapshot checks the read-only state route: the
// published board comes back unchanged, the timestamp is stamped by the room,
// and the published value is isolated from later edits to the caller's maps.
func TestStateReturnsTheCurrentSnapshot(t *testing.T) {
	srv := NewServer()
	room, err := srv.NewRoom()
	if err != nil {
		t.Fatalf("NewRoom: %v", err)
	}
	state := testSnapshot("replay-1", 2)
	room.Publish(state)

	// The published snapshot must be a copy: the host keeps editing its session
	// maps after publishing.
	state.Drawings["2"].Annotations[0].Points[0][0] = 9999
	delete(state.Drawings, "2")

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/share/"+room.ID()+"/state", nil)
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("state status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Errorf("state Content-Type = %q, want application/json", got)
	}
	var got Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode state: %v; body: %s", err, rec.Body.String())
	}
	if got.ReplayID != "replay-1" || got.Round != 2 {
		t.Errorf("state = replayId %q round %d, want replay-1 / 2", got.ReplayID, got.Round)
	}
	if len(got.Drawings) != 1 || len(got.Drawings["2"].Annotations) != 2 {
		t.Fatalf("state drawings = %+v, want the one published round with two marks", got.Drawings)
	}
	if got.Drawings["2"].Annotations[0].Points[0][0] != 100 {
		t.Errorf("published points changed with the caller's map: %+v", got.Drawings["2"].Annotations[0].Points)
	}
	if got.UpdatedAt == "" {
		t.Error("state has no updatedAt")
	}
	if _, err := time.Parse(time.RFC3339Nano, got.UpdatedAt); err != nil {
		t.Errorf("updatedAt %q is not RFC3339: %v", got.UpdatedAt, err)
	}
}

// TestUnknownRoomIs404 checks that a room the server did not create is
// invisible on every route: a guessed ID never reads another room's board.
func TestUnknownRoomIs404(t *testing.T) {
	srv := NewServer()
	room, err := srv.NewRoom()
	if err != nil {
		t.Fatalf("NewRoom: %v", err)
	}
	room.Publish(testSnapshot("replay-1", 0))

	other, err := srv.NewRoom()
	if err != nil {
		t.Fatalf("NewRoom: %v", err)
	}
	if other.ID() == room.ID() {
		t.Fatal("two rooms got the same ID")
	}

	for _, path := range []string{
		"/share/does-not-exist/state",
		"/share/does-not-exist/events",
		"/share/does-not-exist",
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404", path, rec.Code)
		}
	}

	// A real but different room answers, and it shows its own empty board, not
	// the other room's drawings.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/share/"+other.ID()+"/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("the second room's state status = %d, want 200", rec.Code)
	}
	var got Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode the second room's state: %v", err)
	}
	if got.ReplayID != "" || len(got.Drawings) != 0 {
		t.Errorf("the second room sees another room's board: %+v", got)
	}
}

// TestPageServesTheRoomViewer checks the spectator page: it is HTML, it names
// the room in its script, and an unknown room is still a 404 rather than a
// working page pointed at nothing.
func TestPageServesTheRoomViewer(t *testing.T) {
	srv := NewServer()
	room, err := srv.NewRoom()
	if err != nil {
		t.Fatalf("NewRoom: %v", err)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/share/"+room.ID(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("page status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Errorf("page Content-Type = %q, want text/html", got)
	}
	body := rec.Body.String()
	for _, want := range []string{"vlreplay 共有ボード", `var ROOM = "` + room.ID() + `";`, "/events"} {
		if !strings.Contains(body, want) {
			t.Errorf("page does not contain %q", want)
		}
	}
}

// TestEventsPublishesOneStateAndUnsubscribesOnDisconnect drives the SSE route
// through a real HTTP server: one publish is one "state" event, and closing
// the client's body removes the subscription.
func TestEventsPublishesOneStateAndUnsubscribesOnDisconnect(t *testing.T) {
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
	if got := resp.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
		resp.Body.Close()
		t.Fatalf("events Content-Type = %q, want text/event-stream", got)
	}
	// Publish after GET returned: the handler subscribes before it writes the
	// response headers, so this event is delivered to the registered stream.
	room.Publish(testSnapshot("replay-1", 1))

	reader := bufio.NewReader(resp.Body)
	event, err := readEvent(reader, 3*time.Second)
	if err != nil {
		resp.Body.Close()
		t.Fatalf("read SSE event: %v", err)
	}
	if event.name != "state" {
		resp.Body.Close()
		t.Fatalf("event name = %q, want state", event.name)
	}
	var got Snapshot
	if err := json.Unmarshal([]byte(event.data), &got); err != nil {
		resp.Body.Close()
		t.Fatalf("decode event data: %v; data: %s", err, event.data)
	}
	if got.ReplayID != "replay-1" || got.Round != 1 {
		resp.Body.Close()
		t.Errorf("event state = replayId %q round %d, want replay-1 / 1", got.ReplayID, got.Round)
	}

	if count := room.subscriberCount(); count != 1 {
		t.Errorf("subscriber count = %d while the stream is open, want 1", count)
	}
	resp.Body.Close()
	if !waitFor(3*time.Second, func() bool { return room.subscriberCount() == 0 }) {
		t.Fatalf("subscriber count = %d after the client disconnected, want 0", room.subscriberCount())
	}
}

// TestSlowSubscriberDoesNotBlockTheRoom checks the publisher's non-blocking
// contract: a stream that never reads is dropped on the next publish, a reading
// stream still gets every event, and the publish itself never waits on either.
func TestSlowSubscriberDoesNotBlockTheRoom(t *testing.T) {
	srv := NewServer()
	room, err := srv.NewRoom()
	if err != nil {
		t.Fatalf("NewRoom: %v", err)
	}

	fast, _, _ := room.subscribe()
	slow, _, _ := room.subscribe()
	received := make(chan Snapshot, 4)
	go func() {
		for snap := range fast.ch {
			received <- snap
		}
	}()

	publish := func(snap Snapshot) {
		done := make(chan struct{})
		go func() {
			room.Publish(snap)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("Publish blocked on a slow subscriber")
		}
	}

	// The first event fills the slow subscriber's one-slot buffer. The fast
	// subscriber reads it, which is what makes room for the next publish.
	publish(testSnapshot("replay-1", 0))
	select {
	case snap := <-received:
		if snap.Round != 0 {
			t.Errorf("the first delivered round = %d, want 0", snap.Round)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the reading subscriber never got the first event")
	}

	// The second event cannot be queued on the slow subscriber, so it is
	// dropped from the room instead of blocking the publisher or the reader.
	publish(testSnapshot("replay-1", 1))
	select {
	case snap := <-received:
		if snap.Round != 1 {
			t.Errorf("the second delivered round = %d, want 1", snap.Round)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the reading subscriber never got the second event")
	}
	if count := room.subscriberCount(); count != 1 {
		t.Errorf("subscriber count = %d, want only the reading subscriber", count)
	}
	// The drop closes the channel, but a snapshot queued before the drop is
	// still readable once; the receive after it reports the closed channel.
	if _, ok := <-slow.ch; ok {
		if _, stillOpen := <-slow.ch; stillOpen {
			t.Error("the slow subscriber's channel is still open after it was dropped")
		}
	} else {
		t.Log("the slow subscriber was dropped before its buffered snapshot could be read")
	}

	room.unsubscribe(fast)
	if count := room.subscriberCount(); count != 0 {
		t.Errorf("subscriber count = %d after unsubscribing, want 0", count)
	}
}

// TestNewRoomIDIsTwelveRandomCharacters pins the unguessability contract: a
// fixed 12-character length from the room alphabet, never repeating.
func TestNewRoomIDIsTwelveRandomCharacters(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 256; i++ {
		id, err := NewRoomID()
		if err != nil {
			t.Fatalf("NewRoomID: %v", err)
		}
		if len(id) != RoomIDLen {
			t.Fatalf("room id %q has %d characters, want %d", id, len(id), RoomIDLen)
		}
		for _, r := range id {
			if !strings.ContainsRune(roomAlphabet, r) {
				t.Fatalf("room id %q contains %q, which is not in the room alphabet", id, r)
			}
		}
		if seen[id] {
			t.Fatalf("room id %q repeated", id)
		}
		seen[id] = true
	}
}

// TestRoomSnapshotIsReadOnly checks the accessor's copy: the returned snapshot
// cannot be used to mutate the room's state.
func TestRoomSnapshotIsReadOnly(t *testing.T) {
	srv := NewServer()
	room, err := srv.NewRoom()
	if err != nil {
		t.Fatalf("NewRoom: %v", err)
	}
	room.Publish(testSnapshot("replay-1", 0))
	snap, ok := room.Snapshot()
	if !ok {
		t.Fatal("Snapshot reports no state after a publish")
	}
	snap.Drawings["2"] = session.RoundDrawing{}
	if room.state.Drawings["2"].Annotations[0].Points[0] != [2]float64{100, 200} {
		t.Error("mutating the returned snapshot mutated the room")
	}
}

// sseEvent is one parsed event from the spectator stream.
type sseEvent struct {
	name string
	data string
}

// readEvent reads one complete SSE event or a comment ping, whichever comes
// first, within timeout. A ping is returned as an event with an empty name and
// data so a caller can skip it.
func readEvent(r *bufio.Reader, timeout time.Duration) (sseEvent, error) {
	type result struct {
		event sseEvent
		err   error
	}
	ch := make(chan result, 1)
	go func() {
		var event sseEvent
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				ch <- result{err: err}
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				if event.name != "" || event.data != "" {
					ch <- result{event: event}
					return
				}
				continue
			}
			if strings.HasPrefix(line, ":") {
				ch <- result{event: sseEvent{}}
				return
			}
			if value, ok := strings.CutPrefix(line, "event: "); ok {
				event.name = value
			} else if value, ok := strings.CutPrefix(line, "data: "); ok {
				event.data = value
			}
		}
	}()
	select {
	case got := <-ch:
		return got.event, got.err
	case <-time.After(timeout):
		return sseEvent{}, context.DeadlineExceeded
	}
}

func waitFor(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return cond()
}
