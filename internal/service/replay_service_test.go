package service

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/videoexport"
)

func assertMarshalsAsEmptyArray(t *testing.T, label string, v any) {
	t.Helper()
	encoded, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("%s: json.Marshal failed: %v", label, err)
	}
	if string(encoded) != "[]" {
		t.Fatalf("%s: expected JSON [], got %s (nil slice would encode as null)", label, encoded)
	}
}

// newTestService builds a ReplayService with temp roots and a real (but empty)
// export manager rooted at a temp directory.
func newTestService(t *testing.T, paths config.Paths, mode string) *ReplayService {
	t.Helper()
	exports := videoexport.NewManager(filepath.Join(paths.DataDir, "exports"))
	exports.CleanupStale()
	return NewReplayService(paths, library.NewStore(paths), nil, session.NewStore(paths.DataDir), nil, exports, mode, "test", nil, nil)
}

func TestListMethodsReturnNonNilSlices(t *testing.T) {
	paths := config.Paths{DataDir: t.TempDir()}
	svc := newTestService(t, paths, "web")

	replays, err := svc.ListReplays()
	if err != nil {
		t.Fatalf("ListReplays failed: %v", err)
	}
	assertMarshalsAsEmptyArray(t, "ListReplays", replays)

	vrfs, err := svc.ListLocalVRFs()
	if err != nil {
		t.Fatalf("ListLocalVRFs failed: %v", err)
	}
	assertMarshalsAsEmptyArray(t, "ListLocalVRFs", vrfs)

	jobs, err := svc.ListIngestJobs()
	if err != nil {
		t.Fatalf("ListIngestJobs failed: %v", err)
	}
	assertMarshalsAsEmptyArray(t, "ListIngestJobs", jobs)
}

func TestListMethodsReturnNonNilSlicesWithManager(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", filepath.Join(tmp, "empty_localappdata"))
	paths := config.Paths{DataDir: filepath.Join(tmp, "data")}
	lib := library.NewStore(paths)
	mgr := ingest.NewManager(paths)
	exports := videoexport.NewManager(filepath.Join(paths.DataDir, "exports"))
	svc := NewReplayService(paths, lib, nil, session.NewStore(paths.DataDir), mgr, exports, "desktop", "test", nil, nil)

	replays, err := svc.ListReplays()
	if err != nil {
		t.Fatalf("ListReplays failed: %v", err)
	}
	assertMarshalsAsEmptyArray(t, "ListReplays", replays)

	vrfs, err := svc.ListLocalVRFs()
	if err != nil {
		t.Fatalf("ListLocalVRFs failed: %v", err)
	}
	if vrfs == nil {
		t.Fatal("ListLocalVRFs returned nil slice from an empty ingest manager")
	}
	assertMarshalsAsEmptyArray(t, "ListLocalVRFs", vrfs)

	jobs, err := svc.ListIngestJobs()
	if err != nil {
		t.Fatalf("ListIngestJobs failed: %v", err)
	}
	assertMarshalsAsEmptyArray(t, "ListIngestJobs", jobs)
}
