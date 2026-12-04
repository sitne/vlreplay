package videoexport

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// blockingStdin parks a Write until the test releases it, standing in for an
// ffmpeg that stopped reading its stdin.
type blockingStdin struct {
	started chan struct{}
	release chan struct{}
}

func (b *blockingStdin) Write([]byte) (int, error) {
	close(b.started)
	<-b.release
	return 0, errors.New("stdin closed")
}

func (b *blockingStdin) Close() error { return nil }

// TestCancelIsNotBlockedByAStuckFrameWrite pins the lock split: WriteFrames used
// to hold the session lock across the blocking stdin write, so Cancel (and the
// idle reaper, and Shutdown) waited for an encoder that never read again.
func TestCancelIsNotBlockedByAStuckFrameWrite(t *testing.T) {
	mgr := newTestManager(t)
	dir := t.TempDir()
	stderr, err := os.Create(filepath.Join(dir, "ffmpeg.log"))
	if err != nil {
		t.Fatal(err)
	}
	stdin := &blockingStdin{started: make(chan struct{}), release: make(chan struct{})}
	const id = "abcdef0123456789"
	s := &session{
		id:         id,
		stdin:      stdin,
		stderrFile: stderr,
		stderrPath: filepath.Join(dir, "ffmpeg.log"),
		partPath:   filepath.Join(dir, id+".part.mp4"),
		done:       make(chan struct{}),
	}
	mgr.mu.Lock()
	mgr.sessions[id] = s
	mgr.mu.Unlock()
	defer func() {
		mgr.mu.Lock()
		delete(mgr.sessions, id)
		mgr.mu.Unlock()
	}()

	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		_, _ = mgr.WriteFrames(id, []byte("jpeg"), 1)
	}()
	<-stdin.started

	// The encoder is gone; Cancel must not wait for the parked write.
	close(s.done)
	cancelled := make(chan struct{})
	go func() {
		_ = mgr.Cancel(id)
		close(cancelled)
	}()
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		close(stdin.release)
		<-writeDone
		t.Fatal("Cancel blocked on a stuck frame write")
	}

	close(stdin.release)
	<-writeDone
}
