package videoexport

import (
	"errors"
	"testing"
)

// TestOrErrNilError pins the nil safety that the concurrent-Finish path needs:
// a loser read a nil wait error and reached the old err.Error() call.
func TestOrErrNilError(t *testing.T) {
	if got := orErr("", nil); got != "" {
		t.Errorf(`orErr("", nil) = %q, want ""`, got)
	}
	if got := orErr("ffmpeg said no", nil); got != "ffmpeg said no" {
		t.Errorf(`orErr(tail, nil) = %q, want the tail`, got)
	}
	if got := orErr("", errors.New("boom")); got != "boom" {
		t.Errorf(`orErr("", err) = %q, want %q`, got, "boom")
	}
	if got := orErr("tail", errors.New("boom")); got != "tail" {
		t.Errorf(`orErr(tail, err) = %q, want the tail`, got)
	}
}

// TestFinishRejectsSecondCaller checks that a session already being finished is
// refused instead of racing the first Finish.
func TestFinishRejectsSecondCaller(t *testing.T) {
	mgr := newTestManager(t)
	const id = "abcdef0123456789"
	s := &session{id: id, done: make(chan struct{}), finishing: true}
	mgr.mu.Lock()
	mgr.sessions[id] = s
	mgr.mu.Unlock()
	// The manager's shutdown stops whatever is left; this hand-built session
	// has no process to stop.
	defer func() {
		mgr.mu.Lock()
		delete(mgr.sessions, id)
		mgr.mu.Unlock()
	}()

	if _, err := mgr.Finish(id); err == nil {
		t.Fatal("Finish accepted a session that was already finishing")
	} else if got := StatusOf(err); got != 409 {
		t.Fatalf("Finish on a finishing session = %d (%v), want 409", got, err)
	}
}
