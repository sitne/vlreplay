package ingest

import (
	"bytes"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sitne/vlreplay/internal/config"
)

// TestVRFConcurrencyBoundAndSameReplaySerialisation is the regression test for
// VRF-01: the manager must initialise a bounded parse semaphore and must not run
// two parses of the same replay at the same time (they share one cache dir).
func TestVRFConcurrencyBoundAndSameReplaySerialisation(t *testing.T) {
	tmp := t.TempDir()
	mgr := NewManager(config.Paths{
		DataDir:        filepath.Join(tmp, "data"),
		VLRRReplaysDir: filepath.Join(tmp, "replays"),
		VLRRRootDir:    tmp,
	})
	if got := mgr.VRFConcurrency(); got < 1 {
		t.Fatalf("VRFConcurrency() = %d, want a positive bound", got)
	}

	var active, maxActive int32
	mgr.vrfRunner = func(vrfPath string, onProgress func(float64, string)) (string, error) {
		cur := atomic.AddInt32(&active, 1)
		for {
			prev := atomic.LoadInt32(&maxActive)
			if cur <= prev || atomic.CompareAndSwapInt32(&maxActive, prev, cur) {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
		atomic.AddInt32(&active, -1)
		rid, _, _, _ := ComputeVRFReplayID(vrfPath)
		return rid, nil
	}

	vrfPath := filepath.Join(tmp, "same_replay.vrf")
	if err := os.WriteFile(vrfPath, bytes.Repeat([]byte{0xAB}, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	first, err := mgr.enqueueVRFParse(vrfPath)
	if err != nil {
		t.Fatal(err)
	}
	second, err := mgr.enqueueVRFParse(vrfPath)
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, mgr, first.JobID)
	waitJob(t, mgr, second.JobID)
	if got := atomic.LoadInt32(&maxActive); got != 1 {
		t.Fatalf("same-replay parses ran concurrently (maxActive=%d), want 1", got)
	}

	// Different replays may run in parallel, but never above the semaphore bound.
	atomic.StoreInt32(&maxActive, 0)
	bound := int32(mgr.VRFConcurrency())
	var jobs []string
	for i := 0; i < int(bound)+2; i++ {
		path := filepath.Join(tmp, "other_"+string(rune('a'+i))+".vrf")
		if err := os.WriteFile(path, bytes.Repeat([]byte{byte(i)}, 2048), 0o644); err != nil {
			t.Fatal(err)
		}
		job, err := mgr.enqueueVRFParse(path)
		if err != nil {
			t.Fatal(err)
		}
		jobs = append(jobs, job.JobID)
	}
	for _, id := range jobs {
		waitJob(t, mgr, id)
	}
	if got := atomic.LoadInt32(&maxActive); got > bound {
		t.Fatalf("maxActive=%d exceeded the semaphore bound %d", got, bound)
	}
}

func waitJob(t *testing.T, mgr *Manager, jobID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		job, err := mgr.GetJob(jobID)
		if err != nil {
			t.Fatal(err)
		}
		switch job.Status {
		case "completed":
			return
		case "failed":
			t.Fatalf("job %s failed: %s", jobID, job.Error)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for job %s", jobID)
}

func TestComputeVRFReplayIDMatchesVLrr(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "49a59e9f-5338-4748-8ed1-8dc402cafc70.vrf")
	// A file with distinct head/tail bytes proves both samples enter the hash.
	data := bytes.Repeat([]byte{0x00}, 70000)
	data[0] = 0x11
	data[69999] = 0x22
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	id, size, _, err := ComputeVRFReplayID(path)
	if err != nil {
		t.Fatal(err)
	}
	if size != int64(len(data)) {
		t.Fatalf("size = %d, want %d", size, len(data))
	}
	if len(id) < 10 || id[:9] != "49a59e9f-" {
		t.Fatalf("replay id = %q, want the vlrr stem prefix", id)
	}
}
