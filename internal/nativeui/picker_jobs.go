package nativeui

// Ingest job polling and rendering. The picker's 取り込み tab lists the jobs and
// the library screen's job tray shows the active and recent ones (PICK-25);
// both read a.jobs, which is only updated on the UI thread from background poll
// results.
//
// Why polling exists at all: internal/ingest tracks v2t and .vrf jobs in memory
// and reports progress by mutating them from the parser's goroutine, so the UI
// has to ask. ListIngestJobs may make one HTTP request per active remote v2t job
// (syncRemoteV2TJob), so it never runs on the UI thread: pumpJobs starts it in a
// goroutine and applies the list at the start of the next frame.

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/ingest"
)

// pumpJobs runs the job poll loop for a frame: it keeps frames coming while
// background work or active jobs exist, and starts a throttled poll when one is
// due. It runs on the UI thread.
func (a *App) pumpJobs(c *ui.Context) {
	if a.bgPending.Load() > 0 {
		// A native dialog, an upload or a VLR.gg request is in flight: keep
		// frames coming so its result is applied even without user input.
		c.AnimationFrame()
	}
	active := activeJobCount(a.jobs) > 0
	if active || a.jobsForce {
		c.AnimationFrame()
	}
	now := c.Now()
	if a.jobsBusy {
		return
	}
	if !a.jobsForce && !jobPollDue(now, a.jobsAt, false, active) {
		return
	}
	a.jobsForce = false
	a.jobsAt = now
	a.jobsBusy = true
	a.runAsync(func() {
		jobs, err := a.api.listJobs()
		a.deferToUI(func() {
			a.jobsBusy = false
			if err != nil {
				// A transient poll failure keeps the last snapshot.
				return
			}
			a.applyJobList(jobs)
		})
	})
}

// requestJobRefresh asks the next frame to poll the jobs regardless of cadence.
func (a *App) requestJobRefresh(c *ui.Context) {
	a.jobsForce = true
	c.Invalidate()
}

// applyJobList installs a polled job list and reacts to transitions: a job that
// became completed refreshes the library once so its replay row is there whether
// or not the picker is open, and both a completion and a failure raise a toast —
// the poll runs at most four times a second, and a persisted status is only
// announced on the transition, so the same failure cannot repeat (toast.go).
func (a *App) applyJobList(jobs []ingest.IngestJob) {
	completed := false
	seen := make(map[string]string, len(jobs))
	for _, job := range jobs {
		seen[job.JobID] = job.Status
		previous, known := a.jobsSeen[job.JobID]
		switch {
		case job.Status == ingestStatusCompleted && (!known || previous != ingestStatusCompleted):
			completed = true
			a.notifySuccess("取り込みが完了しました: "+jobDisplayTitle(job), "")
		case job.Status == ingestStatusFailed && (!known || previous != ingestStatusFailed):
			a.notifyError("取り込みに失敗しました: "+jobDisplayTitle(job), jobFailureDetail(job))
		}
	}
	a.jobsSeen = seen
	a.jobs = jobs
	if completed {
		a.pendingReload = true
	}
}

// jobFailureDetail is the detail line of a failed job's toast: its error, or
// what the job was doing when no error text came with it.
func jobFailureDetail(job ingest.IngestJob) string {
	if detail := strings.TrimSpace(job.Error); detail != "" {
		return detail
	}
	return jobDetail(job)
}

// upsertJob puts a job the app just started at the front of the list, so it
// shows immediately instead of waiting for the next poll.
func (a *App) upsertJob(job *ingest.IngestJob) {
	if job == nil {
		return
	}
	next := make([]ingest.IngestJob, 0, len(a.jobs)+1)
	next = append(next, *job)
	for i := range a.jobs {
		if a.jobs[i].JobID == job.JobID {
			continue
		}
		next = append(next, a.jobs[i])
	}
	a.jobs = next
	if a.jobsSeen == nil {
		a.jobsSeen = map[string]string{}
	}
	a.jobsSeen[job.JobID] = job.Status
	if job.Status == ingestStatusCompleted && job.ReplayID != "" {
		a.pendingReload = true
	}
	// Poll as soon as possible: a queued job's progress should follow at once.
	a.jobsAt = time.Time{}
}

// jobsTrayState is the library header ingest job tray's popover state (PICK-25).
// The job list itself is a.jobs; this is only the popover's own open flag, kept
// on App so it survives frames and MyGo's second build pass.
type jobsTrayState struct {
	open bool
}

// The job tray's list window: at most jobTrayRecentLimit recent jobs, and a
// finished job stays recent for jobTrayRecentWindow after its last update.
const (
	jobTrayRecentLimit  = 6
	jobTrayRecentWindow = 2 * time.Minute
)

// jobTray is the library header's ingest status: the same 取り込み中 / 取り込み失敗
// indicator as before, now a popover trigger (PICK-25). The popover lists the
// active and recent ingest jobs with their kind, title, status, progress,
// message and 開く action, plus a link to the import tab. Opening it counts as
// acknowledging the failed jobs it lists (the import tab still does too), so
// the failure badge does not nag once the user has seen the list.
func (a *App) jobTray(c *ui.Context) {
	label, tooltip := a.jobTraySummary()
	if label == "" {
		// Nothing active, no unseen failures and no recent history: no trigger.
		if a.jobsTray.open {
			a.jobsTray.open = false
		}
		return
	}
	anchor := ui.Button(c.Key("job-tray"), label).Tooltip(tooltip)
	if anchor.Clicked() {
		a.jobsTray.open = !a.jobsTray.open
		if a.jobsTray.open {
			a.acknowledgeJobFailures()
			// The popover shows live progress; ask for a fresh poll now.
			a.jobsForce = true
		}
		c.Invalidate()
	}
	if !a.jobsTray.open {
		return
	}
	pop := ui.Popover(c, anchor, &a.jobsTray.open, func() {
		a.jobTrayPanel(c)
	})
	if pop.Dismissed() {
		// Escape or an outside press closed the popover, as the WebView's tray
		// does; nothing transient to reset beyond the flag itself.
		c.Invalidate()
	}
}

// jobTraySummary is the trigger's text and tooltip: the active count, else the
// unseen failure count, else the recent history's neutral label. It returns an
// empty label when the tray has nothing to show.
func (a *App) jobTraySummary() (label, tooltip string) {
	if n := activeJobCount(a.jobs); n > 0 {
		return fmt.Sprintf("取り込み中 %d件", n), "取り込みジョブの一覧を開く"
	}
	if n := a.unacknowledgedFailedJobs(); n > 0 {
		return fmt.Sprintf("取り込み失敗 %d件", n), "失敗した取り込みジョブを確認する"
	}
	if len(a.trayRecentJobs()) > 0 {
		return "最近の取り込みジョブ", "最近の取り込みジョブを表示する"
	}
	return "", ""
}

// trayJobs is the popover's list: the active jobs first, then the finished jobs
// whose last update is inside jobTrayRecentWindow, newest first, capped at
// jobTrayRecentLimit. Active jobs always show, however old their last update.
func (a *App) trayJobs() []ingest.IngestJob {
	active, recent := a.trayActiveAndRecentJobs()
	out := make([]ingest.IngestJob, 0, len(active)+len(recent))
	out = append(out, active...)
	out = append(out, recent...)
	if len(out) > jobTrayRecentLimit {
		out = out[:jobTrayRecentLimit]
	}
	return out
}

// trayRecentJobs is trayJobs without the active jobs, for the summary label.
func (a *App) trayRecentJobs() []ingest.IngestJob {
	_, recent := a.trayActiveAndRecentJobs()
	return recent
}

// trayActiveAndRecentJobs splits the job snapshot the tray lists into the
// queued/running jobs and the recently finished ones, ordering each newest
// first by UpdatedAt.
func (a *App) trayActiveAndRecentJobs() (active, recent []ingest.IngestJob) {
	cutoff := time.Now().Add(-jobTrayRecentWindow)
	for i := range a.jobs {
		job := a.jobs[i]
		switch job.Status {
		case ingestStatusQueued, ingestStatusRunning:
			active = append(active, job)
			continue
		}
		updated, err := time.Parse(time.RFC3339, job.UpdatedAt)
		if err != nil || updated.Before(cutoff) {
			continue
		}
		recent = append(recent, job)
	}
	newestFirst := func(jobs []ingest.IngestJob) {
		sort.SliceStable(jobs, func(i, j int) bool {
			ti, errI := time.Parse(time.RFC3339, jobs[i].UpdatedAt)
			tj, errJ := time.Parse(time.RFC3339, jobs[j].UpdatedAt)
			if errI != nil || errJ != nil {
				return jobs[i].UpdatedAt > jobs[j].UpdatedAt
			}
			return ti.After(tj)
		})
	}
	newestFirst(active)
	newestFirst(recent)
	return active, recent
}

// jobTrayPanel is the popover's content: a header with the live counts, the
// job rows, the active jobs' aggregate progress and the 取り込み画面へ link.
func (a *App) jobTrayPanel(c *ui.Context) {
	t := a.theme
	jobs := a.trayJobs()
	active := activeJobCount(a.jobs)
	failed := a.unacknowledgedFailedJobs()
	ui.Column(c).Width(430).Gap(spaceXS).Children(func() {
		ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			title := "取り込みジョブ"
			switch {
			case active > 0:
				title += fmt.Sprintf("・%d件処理中", active)
			case failed > 0:
				title += fmt.Sprintf("・失敗 %d件", failed)
			}
			ui.Text(c, title).FontSize(fontSizeSmall).Bold().TextColor(t.Text).Grow(1)
			// One icon refresh action; the popover closes on Escape or a click
			// outside, so it needs no second 閉じる (F-51).
			refresh := ui.Button(c.Key("job-tray-refresh"), "").
				Size(hitSize, hitSize).Padding(0).
				Label("ジョブを更新").
				Tooltip("取り込みジョブの状態を今すぐ取得する")
			refresh.Children(func() {
				ui.Icon(c, uiIconRefresh).Size(15, 15)
			})
			if refresh.Clicked() {
				a.requestJobRefresh(c)
			}
		})
		// The active jobs' aggregate progress, as the WebView tray's bar.
		if active > 0 {
			sum := 0.0
			count := 0
			for i := range a.jobs {
				switch a.jobs[i].Status {
				case ingestStatusQueued, ingestStatusRunning:
					sum += a.jobs[i].Progress
					count++
				}
			}
			if count > 0 {
				ui.Progress(c, sum/float64(count)).FillWidth().Height(3)
			}
		}
		if len(jobs) == 0 {
			ui.Text(c, "処理中のジョブはありません").FontSize(fontSizeSmall).TextColor(t.TextMuted)
		}
		for i := range jobs {
			a.jobRow(c, jobs[i], jobsRowPrefixTray)
		}
		decorativeRule(c)
		ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			ui.Spacer(c)
			if ui.Button(c.Key("job-tray-import"), "取り込み画面へ").
				Tooltip("取り込みタブを開く").Clicked() {
				a.jobsTray.open = false
				a.openPicker(c, pickerTabImport)
			}
		})
	})
}

// jobsRowPrefixTray keeps the tray's job row keys apart from the import tab's
// copy of the same rows (MyGo panics on duplicate keys in tests).
const jobsRowPrefixTray = "tray:"

// unacknowledgedFailedJobs counts the failed jobs the user has not seen in the
// import tab's job list yet.
func (a *App) unacknowledgedFailedJobs() int {
	n := 0
	for i := range a.jobs {
		if a.jobs[i].Status != ingestStatusFailed {
			continue
		}
		if a.jobFailuresSeen[a.jobs[i].JobID] {
			continue
		}
		n++
	}
	return n
}

// acknowledgeJobFailures marks the failed jobs on screen as seen: opening the
// import tab's ジョブ一覧 is what acknowledges them.
func (a *App) acknowledgeJobFailures() {
	if a.jobFailuresSeen == nil {
		a.jobFailuresSeen = map[string]bool{}
	}
	for i := range a.jobs {
		if a.jobs[i].Status == ingestStatusFailed {
			a.jobFailuresSeen[a.jobs[i].JobID] = true
		}
	}
}

// pickerJobRow is one row of the ジョブ一覧: kind, title, status, progress and
// detail, with 開く for a completed job that produced a replay.
func (a *App) pickerJobRow(c *ui.Context, job ingest.IngestJob) {
	a.jobRow(c, job, "")
}

// jobBadgeColor is the kind badge's colour. Amber is reserved for a job that is
// actually running — the same meaning the status label's colour carries — so a
// queued, finished or failed badge stays on the muted War Room text token and
// two "amber" badges in one row cannot disagree about what is in progress.
func (a *App) jobBadgeColor(status string) ui.Color {
	if status == ingestStatusRunning {
		return a.theme.Accent
	}
	return a.theme.TextMuted
}

// jobStatusColor is a job status's colour on the job rows: the success and
// danger tokens for the two terminal states, the amber accent while a job is
// actually running, and the muted text token for anything still queued.
func (a *App) jobStatusColor(status string) ui.Color {
	switch status {
	case ingestStatusCompleted:
		return a.theme.Success
	case ingestStatusFailed:
		return a.theme.Danger
	case ingestStatusRunning:
		return a.theme.Accent
	default:
		return a.theme.TextMuted
	}
}

// jobRow renders one ingest job row. prefix keeps the tray's copy of a job's
// widgets' keys apart from the import tab's copy (MyGo panics on duplicate keys
// in tests, and both trees exist while the picker is open over the library).
func (a *App) jobRow(c *ui.Context, job ingest.IngestJob, prefix string) {
	color := a.jobStatusColor(job.Status)
	ui.Column(c).Key(pickerKey{prefix + job.JobID, "job"}).FillWidth().Gap(spaceXS).
		Padding(6, 8).Radius(6).Background(ui.Hex(colorBGCard)).Children(func() {
		ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			ui.Text(c, jobKindLabel(job.Kind)).FontSize(fontSizeMeta).Bold().
				TextColor(a.jobBadgeColor(job.Status))
			ui.Text(c, jobDisplayTitle(job)).FontSize(fontSizeMeta).Grow(1)
			ui.Text(c, jobStatusLabel(job.Status)).FontSize(fontSizeMeta).Bold().TextColor(color)
			if job.Status != ingestStatusCompleted && job.Status != ingestStatusFailed {
				ui.Textf(c, "%d%%", jobProgressPct(job.Progress)).FontSize(fontSizeMeta).TextColor(color)
			}
			if jobActionable(job) {
				if ui.Button(c.Key(pickerKey{prefix + job.JobID, "open"}), "開く").Clicked() {
					a.openFromPicker(c, job.ReplayID)
				}
			}
		})
		progress := job.Progress
		if job.Status == ingestStatusCompleted {
			progress = 1
		}
		ui.Progress(c, progress).FillWidth().Height(3)
		ui.Text(c, jobDetail(job)).FontSize(fontSizeMeta).TextColor(color).FillWidth()
	})
}
