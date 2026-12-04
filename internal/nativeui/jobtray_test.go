package nativeui

// Tests for the library header's ingest job tray popover (docs/native-parity-
// audit.md PICK-25): the trigger's active/failed/recent states, the popover's
// job list with 開く and 取り込み画面へ, dismissal by Escape and an outside
// press, the recent-jobs limit, and the absence of toast spam from opening the
// tray or from repeated polls of unchanged jobs.

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/ingest"
)

// trayTestJob builds an ingest job with a fresh RFC3339 update time.
func trayTestJob(id, kind, status, title string) ingest.IngestJob {
	job := ingest.IngestJob{
		JobID: id, Kind: kind, Status: status, Title: title,
		Progress: 0.35, Message: "処理中...",
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	switch status {
	case ingestStatusCompleted:
		job.Progress = 1
		job.Message = "解析完了"
	case ingestStatusFailed:
		job.Error = "解析に失敗しました"
	}
	return job
}

// openJobTray builds the library screen's tester and clicks the job tray
// trigger, asserting the popover opened.
func openJobTray(t *testing.T, h *pickerHarness) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	label, _ := h.app.jobTraySummary()
	if label == "" {
		t.Fatalf("no job tray trigger; texts: %q", tt.Texts())
	}
	if err := tt.Click(label); err != nil {
		t.Fatalf("click the job tray trigger %q: %v", label, err)
	}
	tt.Frame()
	if !h.app.jobsTray.open {
		t.Fatalf("the job tray did not open; texts: %q", tt.Texts())
	}
	return tt
}

// TestJobTrayListsJobs checks the popover lists the active and recent jobs with
// their kind, title, status, progress and detail, and that its 開く action opens
// the completed job's replay.
func TestJobTrayListsJobs(t *testing.T) {
	h := newPickerHarness(t)
	running := trayTestJob("vrf_running", "vrf", ingestStatusRunning, "Lotus 解析")
	running.Progress = 0.35
	failed := trayTestJob("vrf_failed", "vrf", ingestStatusFailed, "Ascent 解析")
	completed := trayTestJob("v2t_done", "v2t", ingestStatusCompleted, "決勝 Lotus")
	completed.ReplayID = pickerTestLotus
	h.installJobs(running, failed, completed)

	tt := openJobTray(t, h)
	maybeCapturePicker(t, "job-tray-1100x780.png", tt.Image())
	for _, want := range []string{
		"取り込みジョブ", "1件処理中",
		".VRF", "VLR / VOD", "Lotus 解析", "Ascent 解析", "決勝 Lotus",
		"実行中", "35%", "失敗", "完了",
		"解析に失敗しました", "解析完了",
		"更新", "取り込み画面へ",
	} {
		if !tt.HasText(want) {
			t.Errorf("the job tray does not show %q; texts: %q", want, tt.Texts())
		}
	}
	// F-51: one refresh icon, no redundant close button or 完了 count. The
	// icon is named by the object it refreshes (F-37: ジョブを更新).
	if _, ok := tt.Access("ジョブを更新"); !ok {
		t.Errorf("the job tray lost its refresh control")
	}
	if got := countText(tt, "閉じる"); got != 0 {
		t.Errorf("the job tray still paints %d close buttons; texts: %q", got, tt.Texts())
	}
	if err := tt.Click("開く"); err != nil {
		t.Fatalf("click the completed job's 開く: %v", err)
	}
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if h.app.rep == nil || h.app.rep.id != pickerTestLotus {
		t.Fatalf("replay = %+v after the tray's 開く, want %q", h.app.rep, pickerTestLotus)
	}
	if h.app.jobsTray.open {
		t.Error("the job tray stayed open after opening a replay")
	}
}

// TestJobTrayDismisses checks the popover closes on Escape and on an outside
// press, as ui.Popover provides.
func TestJobTrayDismisses(t *testing.T) {
	h := newPickerHarness(t)
	h.installJobs(trayTestJob("vrf_1", "vrf", ingestStatusRunning, "解析中"))
	tt := openJobTray(t, h)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if h.app.jobsTray.open {
		t.Fatalf("Escape left the job tray open; texts: %q", tt.Texts())
	}
	tt = openJobTray(t, h)
	tt.ClickAt(20, 20)
	tt.Frame()
	if h.app.jobsTray.open {
		t.Fatalf("an outside press left the job tray open; texts: %q", tt.Texts())
	}
}

// TestJobTrayRecentLimit checks the popover caps its list at six jobs, active
// jobs first and the rest newest first.
func TestJobTrayRecentLimit(t *testing.T) {
	h := newPickerHarness(t)
	jobs := []ingest.IngestJob{trayTestJob("vrf_active", "vrf", ingestStatusRunning, "処理中")}
	for i := 0; i < 8; i++ {
		job := trayTestJob(fmt.Sprintf("v2t_done_%d", i), "v2t", ingestStatusCompleted,
			fmt.Sprintf("完了ジョブ %d", i))
		job.UpdatedAt = time.Now().Add(-time.Duration(i) * time.Second).UTC().Format(time.RFC3339)
		jobs = append(jobs, job)
	}
	h.installJobs(jobs...)
	listed := h.app.trayJobs()
	if len(listed) != jobTrayRecentLimit {
		t.Fatalf("tray lists %d jobs, want %d", len(listed), jobTrayRecentLimit)
	}
	if listed[0].JobID != "vrf_active" {
		t.Errorf("first tray job = %q, want the active job", listed[0].JobID)
	}
	tt := openJobTray(t, h)
	if !tt.HasText("完了ジョブ 0") {
		t.Errorf("the newest finished job is missing from the tray; texts: %q", tt.Texts())
	}
	if tt.HasText("完了ジョブ 7") {
		t.Errorf("the oldest finished job is listed past the limit; texts: %q", tt.Texts())
	}
}

// TestJobTrayIndicatorUpdates checks the trigger follows the job snapshot: an
// active count, then a neutral recent-history label once the job completes, and
// the completion toast is raised once, not on every poll.
func TestJobTrayIndicatorUpdates(t *testing.T) {
	h := newPickerHarness(t)
	h.installJobs(trayTestJob("vrf_1", "vrf", ingestStatusRunning, "解析中"))
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if !tt.HasText("取り込み中 1件") {
		t.Fatalf("the active indicator is missing; texts: %q", tt.Texts())
	}
	completed := trayTestJob("vrf_1", "vrf", ingestStatusCompleted, "解析中")
	completed.Progress = 1
	h.app.applyJobList([]ingest.IngestJob{completed})
	tt.Frame()
	if !tt.HasText("最近の取り込みジョブ") {
		t.Errorf("the trigger did not fall back to the recent label; texts: %q", tt.Texts())
	}
	if got := countRenderedTexts(tt, "取り込みが完了しました"); got != 1 {
		t.Errorf("the completion toast renders %d times, want 1; texts: %q", got, tt.Texts())
	}
	// The same completed snapshot again: no second toast.
	h.app.applyJobList([]ingest.IngestJob{completed})
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if got := countRenderedTexts(tt, "取り込みが完了しました"); got != 1 {
		t.Errorf("the unchanged job toasted again (%d renderings); texts: %q", got, tt.Texts())
	}
	if pending := queuedToasts(h.app); len(pending) != 0 {
		t.Errorf("unchanged polls queued %d toasts", len(pending))
	}
}

// TestJobTrayNoToastSpam checks opening and closing the tray raises no notices
// of its own and repeated polls of unchanged jobs stay quiet.
func TestJobTrayNoToastSpam(t *testing.T) {
	h := newPickerHarness(t)
	h.installJobs(trayTestJob("vrf_1", "vrf", ingestStatusRunning, "解析中"))
	tt := openJobTray(t, h)
	tt.ClickAt(20, 20) // dismiss outside everyone
	tt.Frame()
	if pending := queuedToasts(h.app); len(pending) != 0 {
		t.Fatalf("opening/closing the tray queued %d toasts: %+v", len(pending), pending)
	}
	for i := 0; i < 4; i++ {
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
	}
	if pending := queuedToasts(h.app); len(pending) != 0 {
		t.Errorf("repeated polls of the unchanged job queued %d toasts: %+v", len(pending), pending)
	}
}
