package ingest

import (
	"fmt"
	"testing"
	"time"

	"github.com/sitne/vlreplay/internal/config"
)

// TestListJobsReturnsEveryJob is the regression test for the 20-job window: the
// desktop's poll notices a completion by comparing statuses with the previous
// poll, so a job that fell out of a truncated list was never observed finishing
// (no library refresh, no toast).
func TestListJobsReturnsEveryJob(t *testing.T) {
	m := NewManager(config.Paths{DataDir: t.TempDir()})
	m.mu.Lock()
	for i := 0; i < 25; i++ {
		id := fmt.Sprintf("vrf_10%d_abcdef", i)
		m.jobs[id] = &IngestJob{
			JobID:     id,
			Kind:      "vrf",
			Status:    "running",
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		}
	}
	m.mu.Unlock()

	jobs := m.ListJobs()
	if len(jobs) != 25 {
		t.Fatalf("ListJobs returned %d jobs, want all 25", len(jobs))
	}
	seen := make(map[string]bool, len(jobs))
	for _, job := range jobs {
		seen[job.JobID] = true
	}
	if !seen["vrf_100_abcdef"] {
		t.Error("ListJobs dropped the oldest job")
	}
}
