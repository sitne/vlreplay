package nativeui

import (
	"fmt"
	"testing"

	"github.com/sitne/vlreplay/internal/ingest"
)

// TestApplyJobListSeesCompletionsPastTheDisplayWindow is the regression test for
// the 21st job: the poll used to receive only the newest 20 and replaced the
// remembered states with that window, so a job that completed after falling out
// of it never refreshed the library or raised a toast.
func TestApplyJobListSeesCompletionsPastTheDisplayWindow(t *testing.T) {
	h := newPickerHarness(t)
	// Twenty-five jobs, newest first, as ListJobs returns them. The oldest is
	// still running from the previous poll.
	jobs := make([]ingest.IngestJob, 0, 25)
	for i := 25; i >= 1; i-- {
		status := ingestStatusCompleted
		if i == 1 {
			status = ingestStatusRunning
		}
		jobs = append(jobs, ingest.IngestJob{
			JobID:  jobIDForTest(i),
			Kind:   "vrf",
			Status: status,
			Title:  "scrim",
		})
	}
	h.app.applyJobList(jobs)
	if len(h.app.jobsSeen) != 25 {
		t.Fatalf("tracked %d jobs, want all 25", len(h.app.jobsSeen))
	}

	// The oldest job finishes. It is outside the first 20, but the poll has to
	// notice, refresh the library and tell the user.
	h.app.pendingReload = false
	finished := make([]ingest.IngestJob, len(jobs))
	copy(finished, jobs)
	finished[len(finished)-1].Status = ingestStatusCompleted
	h.app.applyJobList(finished)

	if !h.app.pendingReload {
		t.Error("a completion outside the display window did not refresh the library")
	}
	if got := h.app.jobsSeen[jobIDForTest(1)]; got != ingestStatusCompleted {
		t.Errorf("job 1 tracked as %q, want completed", got)
	}
	// The list itself stays a readable length.
	if len(h.app.jobs) != len(finished) {
		t.Errorf("the picker's job list has %d entries, want %d (it holds them all; the view bounds itself)", len(h.app.jobs), len(finished))
	}
}

// jobIDForTest builds a job id in the shape the manager uses (seq_name).
func jobIDForTest(n int) string {
	return fmt.Sprintf("vrf_10%d_abcdef", n)
}
