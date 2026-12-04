package nativeui

import (
	"testing"
	"time"
)

// TestExportPaintGateReleasedAfterPanic pins the invariant that keeps a
// renderer panic from freezing the app: enterFrame locks the same gate on the
// UI thread, so a panic that skipped the gate's release would block every later
// frame forever instead of failing the export.
func TestExportPaintGateReleasedAfterPanic(t *testing.T) {
	a := &App{}
	func() {
		defer func() { _ = recover() }()
		a.withExportPaint(func() { panic("renderer") })
	}()

	done := make(chan struct{})
	go func() {
		a.beginExportPaint()
		a.endExportPaint()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the export paint gate stayed locked after a renderer panic")
	}
}
