package nativeui

import (
	"sync"
	"testing"

	"github.com/sitne/vlreplay/internal/assets"
)

// TestMetaSnapshotRoundTrips checks the accessor pair the background open and
// the UI-side sync now share.
func TestMetaSnapshotRoundTrips(t *testing.T) {
	a := &App{}
	if got := a.metaSnapshot(); got != nil {
		t.Fatalf("metaSnapshot on a fresh app = %v, want nil", got)
	}
	want := &assets.Metadata{}
	a.setMeta(want)
	if got := a.metaSnapshot(); got != want {
		t.Fatalf("metaSnapshot = %p, want the installed %p", got, want)
	}
}

// TestMetaSnapshotConcurrentWithSync keeps a background reader on the accessor
// while the UI thread swaps the metadata, which is what an open does during a
// game-data sync. The race detector in CI (-race) is what fails when the field
// is read bare.
func TestMetaSnapshotConcurrentWithSync(t *testing.T) {
	a := &App{meta: &assets.Metadata{}}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			_ = a.metaSnapshot()
		}
	}()
	for i := 0; i < 500; i++ {
		a.setMeta(&assets.Metadata{})
	}
	wg.Wait()
}
