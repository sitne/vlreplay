package main

// Diagnostic log and stage reporting for `vlreplay vod analyze`.
//
// The log is written incrementally while the pipeline runs, so a crash still
// leaves the stages that started and whatever yt-dlp / ffmpeg wrote. It is not
// a debug extra: a successful run writes it too, which is what makes a later
// "why is this bundle wrong?" question answerable.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sitne/vlreplay/internal/rounds"
	"github.com/sitne/vlreplay/internal/vodpipeline"
)

// vodDiag is the per-run diagnostic log. All writes are serialised because the
// extraction's progress callback can run on the child-output scanner goroutine.
type vodDiag struct {
	mu   sync.Mutex
	file *os.File
	path string
	now  func() time.Time
}

// newVODDiag creates <DataDir>/logs/vod-<UTC timestamp>.log. A collision in
// the timestamp (two runs started inside one nanosecond, or a test clock)
// appends -1, -2, … instead of failing the analysis.
func newVODDiag(dataDir string, now func() time.Time) (*vodDiag, error) {
	dir := filepath.Join(dataDir, "logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create log directory %s: %w", dir, err)
	}
	stamp := now().UTC().Format("20060102T150405.000000000Z")
	for attempt := 0; attempt < 100; attempt++ {
		suffix := ""
		if attempt > 0 {
			suffix = fmt.Sprintf("-%d", attempt)
		}
		path := filepath.Join(dir, "vod-"+stamp+suffix+".log")
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			return &vodDiag{file: file, path: path, now: now}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("create log file %s: %w", path, err)
		}
	}
	return nil, fmt.Errorf("create log file in %s: too many collisions for %s", dir, stamp)
}

// Path is the log's absolute path.
func (d *vodDiag) Path() string {
	if d == nil {
		return ""
	}
	return d.path
}

// Close flushes nothing (writes are unbuffered) and closes the file.
func (d *vodDiag) Close() {
	if d == nil || d.file == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.file != nil {
		_ = d.file.Close()
		d.file = nil
	}
}

// line writes one formatted line.
func (d *vodDiag) line(format string, args ...any) {
	if d == nil || d.file == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.file == nil {
		return
	}
	_, _ = fmt.Fprintf(d.file, format+"\n", args...)
}

// section starts a labelled section.
func (d *vodDiag) section(title string) {
	d.line("\n=== %s ===", title)
}

// raw writes text verbatim, ending with a newline when missing.
func (d *vodDiag) raw(text string) {
	if d == nil || d.file == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.file == nil {
		return
	}
	_, _ = io.WriteString(d.file, text)
	if !strings.HasSuffix(text, "\n") {
		_, _ = io.WriteString(d.file, "\n")
	}
}

// vodDiagHeader is the information written before the pipeline starts.
type vodDiagHeader struct {
	Version   string
	Args      []string
	DataDir   string
	URL       string
	MapName   string
	Title     string
	StartSec  float64
	EndSec    float64
	FPS       float64
	ReplayID  string
	StageDir  string
	FinalDir  string
	StartedAt time.Time
}

// WriteHeader writes the run's identity and inputs.
func (d *vodDiag) WriteHeader(h vodDiagHeader) {
	d.line("vlreplay vod analyze")
	d.line("version: %s", h.Version)
	d.line("started: %s", h.StartedAt.UTC().Format(time.RFC3339))
	d.line("args: %s", formatVODArgs(h.Args))
	d.line("dataDir: %s", h.DataDir)
	d.line("url: %s", h.URL)
	d.line("map: %s", h.MapName)
	if strings.TrimSpace(h.Title) != "" {
		d.line("title: %s", quoteVODArg(h.Title))
	}
	d.line("range: %.3fs - %.3fs (%.3fs)", h.StartSec, h.EndSec, h.EndSec-h.StartSec)
	d.line("fps: %g", h.FPS)
	d.line("replayId: %s", h.ReplayID)
	d.line("bundleStageDir: %s", h.StageDir)
	d.line("bundleFinalDir: %s", h.FinalDir)
}

// formatVODArgs renders the command line the log records. Args are joined with
// spaces, so anything with whitespace (--title "quarter final", a --out path
// with a space) is quoted first; otherwise the log's copy of the command looks
// like more or fewer arguments than the run had.
func formatVODArgs(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = quoteVODArg(arg)
	}
	return strings.Join(quoted, " ")
}

// quoteVODArg quotes one log value when it would otherwise be ambiguous. Plain
// URLs, map slugs and clocks stay readable; an empty or whitespace-bearing
// value is quoted with strconv, which keeps UTF-8 text intact.
func quoteVODArg(arg string) string {
	if arg == "" {
		return `""`
	}
	if strings.ContainsAny(arg, " \t\r\n\"'\\") {
		return strconv.Quote(arg)
	}
	return arg
}

// success records a complete run. It deliberately includes the counters and
// the round list: they are the first facts a post-mortem needs.
func (d *vodDiag) success(result *vodpipeline.Result, bundleDir string, warnings []string, toolStderr string, tracker *vodStageTracker) {
	if tracker != nil {
		d.section("stages")
		for _, line := range tracker.SummaryLines() {
			d.line("%s", line)
		}
	}
	d.section("tool stderr")
	d.writeToolStderr(toolStderr)
	d.section("result")
	d.line("outcome: success")
	d.line("bundleDir: %s", bundleDir)
	d.line("alignScore: %.6f", result.AlignScore)
	d.line("players: %d", result.Players)
	d.writeStats(result)
	d.writeWarnings(warnings)
	if d.now != nil {
		d.line("finished: %s", d.now().UTC().Format(time.RFC3339))
	}
	d.section("rounds")
	if len(result.Rounds) == 0 {
		d.line("(none)")
		return
	}
	for _, round := range result.Rounds {
		d.line("%s", formatVODRound(round))
	}
}

// failure records why a run stopped. It is called for every classified
// failure, including the "empty success" checks, so the log always names the
// stage and the exit code.
func (d *vodDiag) failure(stage string, code int, err error, toolStderr string, tracker *vodStageTracker, result *vodpipeline.Result) {
	if tracker != nil {
		d.section("stages")
		for _, line := range tracker.SummaryLines() {
			d.line("%s", line)
		}
	}
	d.section("tool stderr")
	d.writeToolStderr(toolStderr)
	d.section("result")
	d.line("outcome: FAILED")
	d.line("stage: %s", stage)
	d.line("exitCode: %d", code)
	d.line("error: %v", err)
	if result == nil {
		d.line("stats: (unavailable: the run produced no result)")
		d.line("rounds: (unavailable: the run produced no result)")
	} else {
		d.line("bundleDir: %s", result.BundleDir)
		d.line("alignScore: %.6f", result.AlignScore)
		d.line("players: %d", result.Players)
		d.writeStats(result)
		d.writeWarnings(result.Warnings)
		d.line("rounds: %d", len(result.Rounds))
	}
	if d.now != nil {
		d.line("finished: %s", d.now().UTC().Format(time.RFC3339))
	}
}

// writeToolStderr writes the complete captured child output, never a tail. An
// empty capture is stated explicitly so its absence is not ambiguous.
func (d *vodDiag) writeToolStderr(toolStderr string) {
	if strings.TrimSpace(toolStderr) == "" {
		d.line("(no yt-dlp/ffmpeg stderr captured: the run failed before a tool started, or a FrameSource was injected)")
		return
	}
	d.raw(toolStderr)
}

// writeStats writes the counters and the detection-miss rate.
func (d *vodDiag) writeStats(result *vodpipeline.Result) {
	rate := 0.0
	if result.Stats.FrameCount > 0 {
		rate = float64(result.Stats.DetectMisses) / float64(result.Stats.FrameCount)
	}
	d.line("stats: frameCount=%d ocrFailures=%d detectMisses=%d detectMissRate=%.4f",
		result.Stats.FrameCount, result.Stats.OCRFailures, result.Stats.DetectMisses, rate)
}

// writeWarnings writes the run's warning list.
func (d *vodDiag) writeWarnings(warnings []string) {
	if len(warnings) == 0 {
		d.line("warnings: (none)")
		return
	}
	d.line("warnings:")
	for _, warning := range warnings {
		d.line("  - %s", warning)
	}
}

// formatVODRound renders one round for the log.
func formatVODRound(round rounds.Round) string {
	return fmt.Sprintf("round %d: %s-%s winner=%s score=%d-%d confidence=%.2f",
		round.Number,
		formatVODMs(round.StartMs),
		formatVODMs(round.EndMs),
		orNone(round.Winner),
		round.ScoreAtk,
		round.ScoreDef,
		round.Confidence)
}

// formatVODMs renders a timeline position as MM:SS.mmm (or H:MM:SS.mmm).
func formatVODMs(ms int64) string {
	if ms < 0 {
		return fmt.Sprintf("%dms", ms)
	}
	hours := ms / 3_600_000
	minutes := (ms % 3_600_000) / 60_000
	seconds := (ms % 60_000) / 1_000
	millis := ms % 1_000
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d.%03d", hours, minutes, seconds, millis)
	}
	return fmt.Sprintf("%02d:%02d.%03d", minutes, seconds, millis)
}

// vodStageMark is the last progress value seen for one stage.
type vodStageMark struct {
	Done  int
	Total int
}

// vodStageTracker turns the per-frame Progress callback into one start line and
// one done line per stage. It never prints a line per frame.
type vodStageTracker struct {
	mu             sync.Mutex
	stderr         io.Writer
	diag           *vodDiag
	now            func() time.Time
	expectedFrames int

	started map[string]bool
	done    map[string]bool
	starts  map[string]time.Time
	marks   map[string]vodStageMark
	// elapsed is the measured duration of a stage, stored when it finishes or
	// when the run aborts. SummaryLines must never recompute now-start: the
	// summary is written after the whole run, so that would charge a 4.5s
	// tools stage with the 11 minutes the extraction took after it.
	elapsed map[string]time.Duration
	order   []string
	aborted bool
}

// newVODStageTracker builds a tracker. expectedFrames is only used to annotate
// the extract line; 0 means "unknown".
func newVODStageTracker(stderr io.Writer, diag *vodDiag, now func() time.Time, expectedFrames int) *vodStageTracker {
	return &vodStageTracker{
		stderr:         stderr,
		diag:           diag,
		now:            now,
		expectedFrames: expectedFrames,
		started:        map[string]bool{},
		done:           map[string]bool{},
		starts:         map[string]time.Time{},
		marks:          map[string]vodStageMark{},
		elapsed:        map[string]time.Duration{},
	}
}

// Observe is the Options.Progress callback. It may run on the extraction's
// scanner goroutine, so it only takes the tracker's lock and writes short
// lines.
func (t *vodStageTracker) Observe(stage string, done, total int) {
	if t == nil || stage == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.aborted {
		return
	}
	if !t.started[stage] {
		t.started[stage] = true
		t.starts[stage] = t.now()
		t.order = append(t.order, stage)
		t.emitLocked(fmt.Sprintf("[%s] start", stage))
	}
	t.marks[stage] = vodStageMark{Done: done, Total: total}
	if total > 0 && done >= total {
		t.finishLocked(stage)
	}
}

// FinishAll closes every stage that is still open. It is called after a
// successful Run, where the last per-frame event may not have hit the exact
// total (an estimated frame count, for example).
func (t *vodStageTracker) FinishAll() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, stage := range t.order {
		if !t.done[stage] {
			t.finishLocked(stage)
		}
	}
}

// Abort stops accepting progress. It is called when Run returns an error; the
// open stages are closed at their measured duration, which is what the failure
// log reports.
func (t *vodStageTracker) Abort() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.aborted {
		return
	}
	t.aborted = true
	now := t.now()
	for _, stage := range t.order {
		if t.done[stage] {
			continue
		}
		elapsed := now.Sub(t.starts[stage])
		t.elapsed[stage] = elapsed
		t.emitLocked(fmt.Sprintf("[%s] aborted %.1fs %s", stage, elapsed.Seconds(), t.detailLocked(stage, t.marks[stage])))
	}
}

// CurrentStage returns the most recently started stage that has not finished.
// It is only a fallback for errors that carry no sentinel.
func (t *vodStageTracker) CurrentStage() string {
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := len(t.order) - 1; i >= 0; i-- {
		stage := t.order[i]
		if !t.done[stage] {
			return stage
		}
	}
	if len(t.order) > 0 {
		return t.order[len(t.order)-1]
	}
	return ""
}

// OpenStage returns the most recently started stage that has not finished, or
// "" when every started stage is done. It is stricter than CurrentStage: it
// never falls back to a finished stage, so a deadline after extraction cannot
// be mistaken for an extraction timeout.
func (t *vodStageTracker) OpenStage() string {
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := len(t.order) - 1; i >= 0; i-- {
		if !t.done[t.order[i]] {
			return t.order[i]
		}
	}
	return ""
}

// SummaryLines renders one line per started stage with its duration and final
// status. The diagnostic log's stage section is built from it.
func (t *vodStageTracker) SummaryLines() []string {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := make([]string, 0, len(t.order))
	for _, stage := range t.order {
		mark := t.marks[stage]
		status := "incomplete"
		switch {
		case t.done[stage]:
			status = "done"
		case t.aborted:
			status = "aborted"
		}
		elapsed := t.elapsed[stage].Seconds()
		lines = append(lines, fmt.Sprintf("%s: %s %.1fs %s", stage, status, elapsed, t.detailLocked(stage, mark)))
	}
	if len(lines) == 0 {
		return []string{"(no stage reported progress)"}
	}
	return lines
}

// finishLocked prints the stage's done line and closes it. The caller holds mu.
func (t *vodStageTracker) finishLocked(stage string) {
	if t.aborted || t.done[stage] || !t.started[stage] {
		return
	}
	t.done[stage] = true
	elapsed := t.now().Sub(t.starts[stage])
	t.elapsed[stage] = elapsed
	t.emitLocked(fmt.Sprintf("[%s] done %.1fs %s", stage, elapsed.Seconds(), t.detailLocked(stage, t.marks[stage])))
}

// detailLocked renders the unit suffix of a stage line.
func (t *vodStageTracker) detailLocked(stage string, mark vodStageMark) string {
	switch stage {
	case vodpipeline.StageTools:
		return fmt.Sprintf("(%d/%d)", mark.Done, mark.Total)
	case vodpipeline.StageExtract:
		if t.expectedFrames > 0 {
			return fmt.Sprintf("(%d%%, ~%d frames)", mark.Done, t.expectedFrames)
		}
		return fmt.Sprintf("(%d%%)", mark.Done)
	case vodpipeline.StageOCR, vodpipeline.StageDetect:
		return fmt.Sprintf("(%d frames)", mark.Done)
	case vodpipeline.StageRounds:
		return fmt.Sprintf("(%d/%d)", mark.Done, mark.Total)
	case vodpipeline.StageWrite:
		if mark.Done >= mark.Total && mark.Total > 0 {
			return "(bundle written)"
		}
		return fmt.Sprintf("(%d/%d)", mark.Done, mark.Total)
	default:
		return fmt.Sprintf("(%d/%d)", mark.Done, mark.Total)
	}
}

// emitLocked writes one line to stderr and mirrors it into the log. The caller
// holds mu.
func (t *vodStageTracker) emitLocked(line string) {
	if t.stderr != nil {
		fmt.Fprintln(t.stderr, line)
	}
	if t.diag != nil {
		t.diag.line("%s", line)
	}
}
