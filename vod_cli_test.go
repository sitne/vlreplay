package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/rounds"
	"github.com/sitne/vlreplay/internal/vod"
	"github.com/sitne/vlreplay/internal/vodanalyze"
	"github.com/sitne/vlreplay/internal/vodpipeline"
	"github.com/sitne/vlreplay/internal/vodreplay"
)

// fixedVODNow is a deterministic clock: it pins the diagnostic file name and
// makes stage durations 0.0s, which the assertions do not care about.
var fixedVODNow = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// vodTestHarness owns a temp data directory and the two output buffers.
type vodTestHarness struct {
	deps   vodCLIDeps
	stdout bytes.Buffer
	stderr bytes.Buffer
	data   string
}

func newVODTestHarness(t *testing.T) *vodTestHarness {
	t.Helper()
	h := &vodTestHarness{data: t.TempDir()}
	h.deps = vodCLIDeps{
		resolvePaths: func() config.Paths { return config.Paths{DataDir: h.data} },
		inspectVLR: func(config.Paths, string) (*ingest.VLRInspectResult, error) {
			t.Fatal("inspectVLR was not expected")
			return nil, nil
		},
		runPipeline: func(context.Context, vodpipeline.Options) (*vodpipeline.Result, error) {
			t.Fatal("runPipeline was not expected")
			return nil, nil
		},
		now:    func() time.Time { return fixedVODNow },
		stdout: &h.stdout,
		stderr: &h.stderr,
	}
	return h
}

func (h *vodTestHarness) run(t *testing.T, args ...string) int {
	t.Helper()
	return runVODCLI(args, h.deps)
}

func (h *vodTestHarness) logsDir() string { return filepath.Join(h.data, "logs") }

// onlyLog returns the single diagnostic log in the harness data directory.
func (h *vodTestHarness) onlyLog(t *testing.T) string {
	t.Helper()
	patterns, err := filepath.Glob(filepath.Join(h.logsDir(), "vod-*.log"))
	if err != nil {
		t.Fatalf("glob logs: %v", err)
	}
	if len(patterns) != 1 {
		t.Fatalf("logs = %v, want exactly one", patterns)
	}
	return patterns[0]
}

// decodeOneVODJSON decodes exactly one JSON value and fails on trailing data.
func decodeOneVODJSON(t *testing.T, raw string, into any) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(raw))
	if err := dec.Decode(into); err != nil {
		t.Fatalf("decode JSON from stdout: %v\nstdout:\n%s", err, raw)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		t.Fatalf("stdout contains more than one JSON value: %q", raw)
	}
}

// emitVODStages plays the progress sequence a real run produces, including the
// interleaved per-frame OCR/detect reports.
func emitVODStages(progress func(string, int, int), frames int) {
	if progress == nil {
		return
	}
	progress(vodpipeline.StageTools, 0, 1)
	progress(vodpipeline.StageTools, 1, 1)
	progress(vodpipeline.StageExtract, 0, 100)
	progress(vodpipeline.StageExtract, 100, 100)
	for i := 1; i <= frames; i++ {
		progress(vodpipeline.StageOCR, i, frames)
		progress(vodpipeline.StageDetect, i, frames)
	}
	progress(vodpipeline.StageRounds, 0, 1)
	progress(vodpipeline.StageRounds, 1, 1)
	progress(vodpipeline.StageWrite, 0, 1)
	progress(vodpipeline.StageWrite, 1, 1)
}

// writeVODTestBundle writes the minimum manifest replayIDFromBundle reads.
func writeVODTestBundle(t *testing.T, dir, replayID string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create bundle dir: %v", err)
	}
	raw, err := json.Marshal(map[string]string{"replayId": replayID})
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "replay.json"), raw, 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
}

// successVODPipeline returns a run that reports every stage and writes a
// plausible bundle.
func successVODPipeline(t *testing.T, frames, players, misses int, warnings []string) func(context.Context, vodpipeline.Options) (*vodpipeline.Result, error) {
	t.Helper()
	return func(_ context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
		emitVODStages(opts.Progress, frames)
		if opts.ToolStderr != nil {
			fmt.Fprintln(opts.ToolStderr, "--- yt-dlp stderr ---")
			fmt.Fprintln(opts.ToolStderr, "yt-dlp warning: fragment retry")
			fmt.Fprintln(opts.ToolStderr, "--- ffmpeg stderr ---")
			fmt.Fprintln(opts.ToolStderr, "ffmpeg warning: deprecated pixel format")
		}
		if opts.Progress != nil {
			opts.Progress(vodpipeline.StageWrite, 1, 1)
		}
		writeVODTestBundle(t, opts.BundleDir, opts.ReplayID)
		return &vodpipeline.Result{
			BundleDir:  opts.BundleDir,
			AlignScore: 0.87,
			Players:    players,
			Stats: vodpipeline.Stats{
				FrameCount:   frames,
				OCRFailures:  2,
				DetectMisses: misses,
			},
			Rounds: []rounds.Round{{
				Number: 1, StartMs: 0, EndMs: 40_000, Winner: rounds.WinnerAtk,
				ScoreAtk: 1, ScoreDef: 0, Confidence: 0.9,
			}},
			Warnings: warnings,
		}, nil
	}
}

// failureVODPipeline writes n lines of tool stderr and returns err.
func failureVODPipeline(err error, stderrLines int) func(context.Context, vodpipeline.Options) (*vodpipeline.Result, error) {
	return func(_ context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
		if opts.ToolStderr != nil {
			for i := 1; i <= stderrLines; i++ {
				fmt.Fprintf(opts.ToolStderr, "L%d\n", i)
			}
		}
		return nil, err
	}
}

func validVODAnalyzeArgs(extra ...string) []string {
	args := []string{
		"analyze",
		"--url", "https://www.youtube.com/watch?v=abcdefghijk",
		"--map", "ascent",
		"--start", "1:00",
		"--end", "3:00",
		"--fps", "2",
	}
	return append(args, extra...)
}

// TestVODAnalyzeSuccessIsLoudAndLogged covers the success contract: one line
// per stage on stderr, a human summary on stdout, a written bundle, and a
// diagnostic log that contains the stats and both tools' stderr.
func TestVODAnalyzeSuccessIsLoudAndLogged(t *testing.T) {
	h := newVODTestHarness(t)
	h.deps.runPipeline = successVODPipeline(t, 100, 10, 3, []string{"test warning"})

	code := h.run(t, validVODAnalyzeArgs()...)
	if code != vodExitOK {
		t.Fatalf("exit = %d, want 0\nstderr:\n%s", code, h.stderr.String())
	}

	stderr := h.stderr.String()
	for _, want := range []string{
		"[tools] start", "[tools] done",
		"[extract] start", "[extract] done",
		"[ocr] start", "[ocr] done",
		"[detect] start", "[detect] done",
		"[rounds] start", "[rounds] done",
		"[write] start", "[write] done",
		"[diag] ",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr is missing %q\n%s", want, stderr)
		}
	}
	if strings.Count(stderr, "[ocr] start") != 1 {
		t.Errorf("OCR start must be printed once, not per frame:\n%s", stderr)
	}

	stdout := h.stdout.String()
	for _, want := range []string{"bundle: ", "rounds: 1", "players: 10", "frames: 100", "align score: 0.870", "test warning"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout is missing %q\n%s", want, stdout)
		}
	}

	bundleDir := filepath.Join(h.data, "replays")
	entries, err := os.ReadDir(bundleDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("replays = %v, %v; want one committed bundle", entries, err)
	}
	if _, err := os.Stat(filepath.Join(bundleDir, entries[0].Name(), "replay.json")); err != nil {
		t.Errorf("committed bundle has no replay.json: %v", err)
	}

	logPath := h.onlyLog(t)
	if filepath.Dir(logPath) != h.logsDir() {
		t.Errorf("log path = %s, want under %s", logPath, h.logsDir())
	}
	if base := filepath.Base(logPath); !strings.HasPrefix(base, "vod-20260102T030405.000000000Z") {
		t.Errorf("log name = %q, want the UTC timestamp form", base)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	logText := string(raw)
	for _, want := range []string{
		"outcome: success",
		"alignScore: 0.870000",
		"players: 10",
		"stats: frameCount=100 ocrFailures=2 detectMisses=3",
		"yt-dlp warning: fragment retry",
		"ffmpeg warning: deprecated pixel format",
		"round 1: 00:00.000-00:40.000 winner=atk score=1-0",
		"test warning",
		"=== stages ===",
	} {
		if !strings.Contains(logText, want) {
			t.Errorf("diagnostic log is missing %q\n%s", want, logText)
		}
	}
	// The whole stderr, not a tail, must be in the log.
	if !strings.Contains(logText, "--- yt-dlp stderr ---") || !strings.Contains(logText, "--- ffmpeg stderr ---") {
		t.Errorf("diagnostic log does not keep both tool sections:\n%s", logText)
	}
}

// TestVODAnalyzeWarnsAboutALongExtraction covers the fail-loud budget note: a
// 75-minute range prints one WARNING line on stderr before the stages run, and
// the same note reaches the stdout summary and the diagnostic log exactly once.
// The short range stays quiet.
func TestVODAnalyzeWarnsAboutALongExtraction(t *testing.T) {
	h := newVODTestHarness(t)
	h.deps.runPipeline = successVODPipeline(t, 10, 10, 0, nil)

	code := h.run(t, "analyze",
		"--url", "https://www.youtube.com/watch?v=abcdefghijk",
		"--map", "ascent",
		"--start", "0:00",
		"--end", "1:15:00",
		"--fps", "1")
	if code != vodExitOK {
		t.Fatalf("exit = %d, want 0\nstderr:\n%s", code, h.stderr.String())
	}
	want := vod.DownloadBudgetWarning(0, vod.MaxRangeSeconds)
	if want == "" {
		t.Fatal("the 75-minute range must have a budget warning")
	}
	if got := strings.Count(h.stderr.String(), "WARNING: "+want); got != 1 {
		t.Errorf("stderr has %d long-extraction warnings, want 1:\n%s", got, h.stderr.String())
	}
	if got := strings.Count(h.stdout.String(), want); got != 1 {
		t.Errorf("stdout has %d long-extraction warnings, want 1:\n%s", got, h.stdout.String())
	}
	raw, err := os.ReadFile(h.onlyLog(t))
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if got := strings.Count(string(raw), want); got != 1 {
		t.Errorf("diagnostic log has %d long-extraction warnings, want 1", got)
	}

	short := newVODTestHarness(t)
	short.deps.runPipeline = successVODPipeline(t, 10, 10, 0, nil)
	if code := short.run(t, validVODAnalyzeArgs()...); code != vodExitOK {
		t.Fatalf("short run exit = %d, want 0\nstderr:\n%s", code, short.stderr.String())
	}
	if strings.Contains(short.stderr.String(), "WARNING: ") {
		t.Errorf("a two-minute range must not warn:\n%s", short.stderr.String())
	}
}

// TestVODAnalyzeFailureClassification pins the exit code and the FAILED line
// for every documented failure class.
func TestVODAnalyzeFailureClassification(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		wantCode  int
		wantStage string
	}{
		{
			name:      "tools",
			err:       fmt.Errorf("vodpipeline: resolve VOD tools: %w", vod.ErrToolNotFound),
			wantCode:  vodExitTools,
			wantStage: "tools",
		},
		{
			name:      "extract no frames",
			err:       fmt.Errorf("vodpipeline: extract VOD frames: %w", vod.ErrNoFrames),
			wantCode:  vodExitExtract,
			wantStage: "extract",
		},
		{
			name:      "extract range too long",
			err:       fmt.Errorf("vodpipeline: extract VOD frames: %w", vod.ErrRangeTooLong),
			wantCode:  vodExitExtract,
			wantStage: "extract",
		},
		{
			name:      "align",
			err:       fmt.Errorf("vodpipeline: analyze VOD frames: %w", vodanalyze.ErrAlignment),
			wantCode:  vodExitAlign,
			wantStage: "align",
		},
		{
			name:      "rounds",
			err:       fmt.Errorf("vodpipeline: %w", vodpipeline.ErrNoRounds),
			wantCode:  vodExitRounds,
			wantStage: "rounds",
		},
		{
			name:      "write unknown map",
			err:       fmt.Errorf("vodpipeline: build replay bundle: %w", vodreplay.ErrUnknownMap),
			wantCode:  vodExitWrite,
			wantStage: "write",
		},
		{
			name:      "invalid URL is usage",
			err:       fmt.Errorf("vodpipeline: extract VOD frames: %w", vod.ErrInvalidURL),
			wantCode:  vodExitUsage,
			wantStage: "usage",
		},
		{
			name:      "unclassified",
			err:       errors.New("unexpected explosion"),
			wantCode:  vodExitFailure,
			wantStage: "analyze",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newVODTestHarness(t)
			h.deps.runPipeline = failureVODPipeline(tc.err, 30)

			code := h.run(t, validVODAnalyzeArgs()...)
			if code != tc.wantCode {
				t.Fatalf("exit = %d, want %d\nstderr:\n%s", code, tc.wantCode, h.stderr.String())
			}
			stderr := h.stderr.String()
			if !strings.Contains(stderr, "FAILED at "+tc.wantStage+":") {
				t.Errorf("stderr is missing the classified failure:\n%s", stderr)
			}
			if !strings.Contains(stderr, "tool stderr (last 20 lines):") {
				t.Errorf("stderr does not show the tool output tail:\n%s", stderr)
			}
			// Only the last 20 lines are shown, but the log keeps all 30.
			if !strings.Contains(stderr, "  L30\n") || !strings.Contains(stderr, "  L11\n") {
				t.Errorf("stderr tail does not contain the last 20 lines:\n%s", stderr)
			}
			if strings.Contains(stderr, "  L10\n") {
				t.Errorf("stderr tail contains line 10, so it is longer than 20 lines:\n%s", stderr)
			}
			if _, err := os.Stat(filepath.Join(h.data, "replays")); err == nil {
				entries, _ := os.ReadDir(filepath.Join(h.data, "replays"))
				for _, entry := range entries {
					if strings.Contains(entry.Name(), ".building") {
						t.Errorf("failed run left a staging directory behind: %s", entry.Name())
					}
				}
			}
			logPath := h.onlyLog(t)
			logText := string(mustReadFile(t, logPath))
			for _, want := range []string{
				"outcome: FAILED",
				"stage: " + tc.wantStage,
				fmt.Sprintf("exitCode: %d", tc.wantCode),
				"stats: ",
				"L1\n",
				"L30\n",
			} {
				if !strings.Contains(logText, want) {
					t.Errorf("diagnostic log is missing %q\n%s", want, logText)
				}
			}
		})
	}
}

// TestClassifyVODFailureDeadlineFollowsTheStage pins where a deadline is
// reported: extraction is its own failure (exit 4), while a deadline in a later
// stage keeps the generic analyze failure (exit 1). It also proves the stage
// fallback is reachable for errors without a sentinel.
func TestClassifyVODFailureDeadlineFollowsTheStage(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		fallback  string
		wantStage string
		wantCode  int
	}{
		{
			name:      "extract deadline",
			err:       fmt.Errorf("vodpipeline: extract VOD frames: %w", context.DeadlineExceeded),
			fallback:  vodpipeline.StageExtract,
			wantStage: "extract",
			wantCode:  vodExitExtract,
		},
		{
			name:      "bare extract deadline",
			err:       context.DeadlineExceeded,
			fallback:  vodpipeline.StageExtract,
			wantStage: "extract",
			wantCode:  vodExitExtract,
		},
		{
			name:      "analyze deadline",
			err:       fmt.Errorf("vodpipeline: analyze VOD frames: %w", context.DeadlineExceeded),
			fallback:  vodpipeline.StageOCR,
			wantStage: "analyze",
			wantCode:  vodExitFailure,
		},
		{
			name:      "deadline without a stage",
			err:       context.DeadlineExceeded,
			fallback:  "",
			wantStage: "analyze",
			wantCode:  vodExitFailure,
		},
		{
			name:      "cancel is not an extraction failure",
			err:       fmt.Errorf("vod: yt-dlp cancelled: %w", context.Canceled),
			fallback:  vodpipeline.StageExtract,
			wantStage: "analyze",
			wantCode:  vodExitFailure,
		},
		{
			name:      "unsentineled extraction failure uses the fallback",
			err:       errors.New("unexpected explosion"),
			fallback:  vodpipeline.StageExtract,
			wantStage: "extract",
			wantCode:  vodExitExtract,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stage, code := classifyVODFailure(tc.err, tc.fallback)
			if stage != tc.wantStage || code != tc.wantCode {
				t.Fatalf("classifyVODFailure(%v, %q) = (%q, %d), want (%q, %d)",
					tc.err, tc.fallback, stage, code, tc.wantStage, tc.wantCode)
			}
		})
	}
}

// TestVODAnalyzeExtractTimeoutIsAnExtractionFailure is the real-run regression:
// yt-dlp's section budget expiring while extract is open used to exit 1 with
// stage "analyze". It is an extraction failure: exit 4, stage extract.
func TestVODAnalyzeExtractTimeoutIsAnExtractionFailure(t *testing.T) {
	h := newVODTestHarness(t)
	h.deps.runPipeline = func(_ context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
		if opts.Progress != nil {
			opts.Progress(vodpipeline.StageTools, 0, 1)
			opts.Progress(vodpipeline.StageTools, 1, 1)
			opts.Progress(vodpipeline.StageExtract, 0, 100)
			opts.Progress(vodpipeline.StageExtract, 42, 100)
		}
		return nil, fmt.Errorf("vodpipeline: extract VOD frames: %w",
			fmt.Errorf("vod: yt-dlp did not finish within 11m6.7s: %w", context.DeadlineExceeded))
	}

	code := h.run(t, validVODAnalyzeArgs()...)
	if code != vodExitExtract {
		t.Fatalf("exit = %d, want %d\nstderr:\n%s", code, vodExitExtract, h.stderr.String())
	}
	if !strings.Contains(h.stderr.String(), "FAILED at extract:") {
		t.Errorf("stderr does not report the extraction stage:\n%s", h.stderr.String())
	}
	if !strings.Contains(h.stderr.String(), "did not finish within") {
		t.Errorf("stderr lost the timeout cause:\n%s", h.stderr.String())
	}
	logText := string(mustReadFile(t, h.onlyLog(t)))
	for _, want := range []string{"stage: extract", "exitCode: 4", "extract: aborted 0.0s (42%, ~240 frames)"} {
		if !strings.Contains(logText, want) {
			t.Errorf("diagnostic log is missing %q\n%s", want, logText)
		}
	}
}

// TestVODAnalyzeAnalyzeTimeoutKeepsTheGenericFailure is the other half of the
// contract: once extraction finished, a deadline is still the generic analyze
// failure (exit 1), not exit 4.
func TestVODAnalyzeAnalyzeTimeoutKeepsTheGenericFailure(t *testing.T) {
	h := newVODTestHarness(t)
	h.deps.runPipeline = func(_ context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
		if opts.Progress != nil {
			opts.Progress(vodpipeline.StageTools, 0, 1)
			opts.Progress(vodpipeline.StageTools, 1, 1)
			opts.Progress(vodpipeline.StageExtract, 0, 100)
			opts.Progress(vodpipeline.StageExtract, 100, 100)
			opts.Progress(vodpipeline.StageOCR, 0, 100)
		}
		return nil, fmt.Errorf("vodpipeline: analyze VOD frames: %w", context.DeadlineExceeded)
	}

	code := h.run(t, validVODAnalyzeArgs()...)
	if code != vodExitFailure {
		t.Fatalf("exit = %d, want %d\nstderr:\n%s", code, vodExitFailure, h.stderr.String())
	}
	if !strings.Contains(h.stderr.String(), "FAILED at analyze:") {
		t.Errorf("stderr does not report the generic stage:\n%s", h.stderr.String())
	}
	logText := string(mustReadFile(t, h.onlyLog(t)))
	for _, want := range []string{"stage: analyze", "exitCode: 1"} {
		if !strings.Contains(logText, want) {
			t.Errorf("diagnostic log is missing %q\n%s", want, logText)
		}
	}
}

// TestVODAnalyzeDeadlineAfterExtractionIsNotAnExtractionFailure covers the
// boundary: extraction finished and no later stage has started yet (for
// example, alignment is taking long). The last stage that ran is "extract",
// but it is not open, so the deadline must not be reported as exit 4.
func TestVODAnalyzeDeadlineAfterExtractionIsNotAnExtractionFailure(t *testing.T) {
	h := newVODTestHarness(t)
	h.deps.runPipeline = func(_ context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
		if opts.Progress != nil {
			opts.Progress(vodpipeline.StageTools, 0, 1)
			opts.Progress(vodpipeline.StageTools, 1, 1)
			opts.Progress(vodpipeline.StageExtract, 0, 100)
			opts.Progress(vodpipeline.StageExtract, 100, 100)
		}
		return nil, fmt.Errorf("vodpipeline: analyze VOD frames: %w", context.DeadlineExceeded)
	}

	code := h.run(t, validVODAnalyzeArgs()...)
	if code != vodExitFailure {
		t.Fatalf("exit = %d, want %d\nstderr:\n%s", code, vodExitFailure, h.stderr.String())
	}
	if !strings.Contains(h.stderr.String(), "FAILED at analyze:") {
		t.Errorf("a finished extraction must not own the deadline:\n%s", h.stderr.String())
	}
	logText := string(mustReadFile(t, h.onlyLog(t)))
	for _, want := range []string{"stage: analyze", "exitCode: 1"} {
		if !strings.Contains(logText, want) {
			t.Errorf("diagnostic log is missing %q\n%s", want, logText)
		}
	}
}

// TestVODAnalyzeJSONFailureContract checks that --json puts exactly one object
// on stdout, keeps the fail-loud stderr, and carries the log path.
func TestVODAnalyzeJSONFailureContract(t *testing.T) {
	h := newVODTestHarness(t)
	h.deps.runPipeline = failureVODPipeline(fmt.Errorf("vodpipeline: analyze VOD frames: %w", vodanalyze.ErrAlignment), 25)

	code := h.run(t, validVODAnalyzeArgs("--json")...)
	if code != vodExitAlign {
		t.Fatalf("exit = %d, want %d\nstderr:\n%s", code, vodExitAlign, h.stderr.String())
	}
	var failure vodFailureJSON
	decodeOneVODJSON(t, h.stdout.String(), &failure)
	if failure.Stage != "align" {
		t.Errorf("stage = %q, want align", failure.Stage)
	}
	if !strings.Contains(failure.Error, "alignment failed") {
		t.Errorf("error = %q, want the alignment error", failure.Error)
	}
	if failure.Log == "" {
		t.Fatalf("JSON failure has no log path")
	}
	if _, err := os.Stat(failure.Log); err != nil {
		t.Errorf("JSON log path does not exist: %v", err)
	}
	if !strings.Contains(h.stderr.String(), "FAILED at align:") {
		t.Errorf("fail-loud stderr was suppressed by --json:\n%s", h.stderr.String())
	}
}

// TestVODAnalyzeJSONSuccessContract checks the success object is the pipeline
// result plus the committed path and log path.
func TestVODAnalyzeJSONSuccessContract(t *testing.T) {
	h := newVODTestHarness(t)
	h.deps.runPipeline = successVODPipeline(t, 40, 10, 1, []string{"json warning"})

	code := h.run(t, validVODAnalyzeArgs("--json")...)
	if code != vodExitOK {
		t.Fatalf("exit = %d, want 0\nstderr:\n%s", code, h.stderr.String())
	}
	var success vodAnalyzeSuccessJSON
	decodeOneVODJSON(t, h.stdout.String(), &success)
	if success.BundleDir == "" || !strings.HasPrefix(filepath.Base(success.BundleDir), "vod_") {
		t.Errorf("bundleDir = %q, want the default vod_<hash> path", success.BundleDir)
	}
	if success.ReplayID == "" {
		t.Errorf("replayId is empty")
	}
	if success.RoundCount != 1 || len(success.Rounds) != 1 {
		t.Errorf("rounds = %d/%d, want 1", success.RoundCount, len(success.Rounds))
	}
	if success.PlayerCount != 10 {
		t.Errorf("playerCount = %d, want 10", success.PlayerCount)
	}
	if success.Stats.FrameCount != 40 || success.Stats.OCRFailures != 2 || success.Stats.DetectMisses != 1 {
		t.Errorf("stats = %+v, want 40/2/1", success.Stats)
	}
	if success.AlignScore != 0.87 {
		t.Errorf("alignScore = %v, want 0.87", success.AlignScore)
	}
	if len(success.Warnings) != 1 || success.Warnings[0] != "json warning" {
		t.Errorf("warnings = %v, want [json warning]", success.Warnings)
	}
	if success.Log == "" {
		t.Fatalf("success JSON has no log path")
	}
	if _, err := os.Stat(filepath.Join(success.BundleDir, "replay.json")); err != nil {
		t.Errorf("reported bundle is missing replay.json: %v", err)
	}
	if _, err := os.Stat(success.Log); err != nil {
		t.Errorf("reported log is missing: %v", err)
	}
}

// TestVODAnalyzeEmptySuccessIsFailure forbids a quiet "success" that produced
// no frames, no rounds, or no players.
func TestVODAnalyzeEmptySuccessIsFailure(t *testing.T) {
	cases := []struct {
		name    string
		result  vodpipeline.Result
		want    int
		wantMsg string
	}{
		{
			name: "no frames",
			result: vodpipeline.Result{
				AlignScore: 0.8, Players: 10,
				Stats:  vodpipeline.Stats{FrameCount: 0},
				Rounds: []rounds.Round{{Number: 1}},
			},
			want:    vodExitExtract,
			wantMsg: "0 analyzed frames",
		},
		{
			name: "no rounds",
			result: vodpipeline.Result{
				AlignScore: 0.8, Players: 10,
				Stats: vodpipeline.Stats{FrameCount: 10},
			},
			want:    vodExitRounds,
			wantMsg: "0 rounds",
		},
		{
			name: "no players",
			result: vodpipeline.Result{
				AlignScore: 0.8,
				Stats:      vodpipeline.Stats{FrameCount: 10},
				Rounds:     []rounds.Round{{Number: 1}},
			},
			want:    vodExitWrite,
			wantMsg: "0 tracked players",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newVODTestHarness(t)
			tc := tc
			h.deps.runPipeline = func(_ context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
				emitVODStages(opts.Progress, 0)
				writeVODTestBundle(t, opts.BundleDir, opts.ReplayID)
				result := tc.result
				result.BundleDir = opts.BundleDir
				return &result, nil
			}

			code := h.run(t, validVODAnalyzeArgs()...)
			if code != tc.want {
				t.Fatalf("exit = %d, want %d\nstderr:\n%s", code, tc.want, h.stderr.String())
			}
			if !strings.Contains(h.stderr.String(), "FAILED at ") || !strings.Contains(h.stderr.String(), tc.wantMsg) {
				t.Errorf("stderr does not explain the empty success:\n%s", h.stderr.String())
			}
			if _, err := os.Stat(filepath.Join(h.data, "replays")); err == nil {
				entries, _ := os.ReadDir(filepath.Join(h.data, "replays"))
				if len(entries) != 0 {
					t.Errorf("an empty success was committed: %v", entries)
				}
			}
			logText := string(mustReadFile(t, h.onlyLog(t)))
			if !strings.Contains(logText, "outcome: FAILED") || !strings.Contains(logText, tc.wantMsg) {
				t.Errorf("log does not explain the empty success:\n%s", logText)
			}
		})
	}
}

// TestVODAnalyzeWarnsLoudlyOnDetectionMisses is the "success but suspicious"
// case: the run must still warn on stderr, in the summary, in --json and in the
// log when more than half the frames had no player.
func TestVODAnalyzeWarnsLoudlyOnDetectionMisses(t *testing.T) {
	h := newVODTestHarness(t)
	h.deps.runPipeline = successVODPipeline(t, 100, 10, 60, nil)

	code := h.run(t, validVODAnalyzeArgs("--json")...)
	if code != vodExitOK {
		t.Fatalf("exit = %d, want 0\nstderr:\n%s", code, h.stderr.String())
	}
	if !strings.Contains(h.stderr.String(), "WARNING: detection missed 60 of 100 frames (60.0%)") {
		t.Errorf("stderr does not make the detection miss prominent:\n%s", h.stderr.String())
	}
	var success vodAnalyzeSuccessJSON
	decodeOneVODJSON(t, h.stdout.String(), &success)
	joined := strings.Join(success.Warnings, "\n")
	if !strings.Contains(joined, "detection missed 60 of 100 frames") {
		t.Errorf("JSON warnings do not include the detection miss: %v", success.Warnings)
	}
	logText := string(mustReadFile(t, h.onlyLog(t)))
	if !strings.Contains(logText, "detection missed 60 of 100 frames") {
		t.Errorf("log warnings do not include the detection miss:\n%s", logText)
	}
}

// TestVODAnalyzeBundleMissingManifest proves the CLI does not trust a
// pipeline result whose bundle is not actually on disk.
func TestVODAnalyzeBundleMissingManifest(t *testing.T) {
	h := newVODTestHarness(t)
	h.deps.runPipeline = func(_ context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
		emitVODStages(opts.Progress, 10)
		return &vodpipeline.Result{
			BundleDir: opts.BundleDir, Players: 10, AlignScore: 0.8,
			Stats:  vodpipeline.Stats{FrameCount: 10},
			Rounds: []rounds.Round{{Number: 1}},
		}, nil
	}
	code := h.run(t, validVODAnalyzeArgs()...)
	if code != vodExitWrite {
		t.Fatalf("exit = %d, want %d\nstderr:\n%s", code, vodExitWrite, h.stderr.String())
	}
	if !strings.Contains(h.stderr.String(), "wrote no replay.json") {
		t.Errorf("stderr does not name the missing manifest:\n%s", h.stderr.String())
	}
}

// TestVODAnalyzeExplicitOut checks --out writes the bundle at the requested
// path and that a non-empty directory is refused as usage.
func TestVODAnalyzeExplicitOut(t *testing.T) {
	t.Run("empty path", func(t *testing.T) {
		h := newVODTestHarness(t)
		h.deps.runPipeline = successVODPipeline(t, 10, 10, 0, nil)
		out := filepath.Join(t.TempDir(), "bundle")
		if err := os.MkdirAll(out, 0o755); err != nil {
			t.Fatal(err)
		}
		code := h.run(t, validVODAnalyzeArgs("--out", out)...)
		if code != vodExitOK {
			t.Fatalf("exit = %d, want 0\nstderr:\n%s", code, h.stderr.String())
		}
		if _, err := os.Stat(filepath.Join(out, "replay.json")); err != nil {
			t.Errorf("explicit --out has no replay.json: %v", err)
		}
	})
	t.Run("non-empty path", func(t *testing.T) {
		h := newVODTestHarness(t)
		out := t.TempDir()
		if err := os.WriteFile(filepath.Join(out, "keep.txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		code := h.run(t, validVODAnalyzeArgs("--out", out)...)
		if code != vodExitUsage {
			t.Fatalf("exit = %d, want %d\nstderr:\n%s", code, vodExitUsage, h.stderr.String())
		}
		if !strings.Contains(h.stderr.String(), "FAILED at usage:") || !strings.Contains(h.stderr.String(), "not empty") {
			t.Errorf("stderr does not explain the non-empty --out:\n%s", h.stderr.String())
		}
	})
}

// TestVODAnalyzeUsageFailures pins the usage exit code for argument errors.
func TestVODAnalyzeUsageFailures(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"missing url", []string{"analyze", "--map", "ascent", "--start", "1:00", "--end", "2:00"}, "--url is required"},
		{"bad url", []string{"analyze", "--url", "not-a-url", "--map", "ascent", "--start", "1:00", "--end", "2:00"}, "--url:"},
		{"missing map", []string{"analyze", "--url", "https://youtu.be/abc", "--start", "1:00", "--end", "2:00"}, "--map is required"},
		{"bad start", []string{"analyze", "--url", "https://youtu.be/abc", "--map", "ascent", "--start", "1:99", "--end", "2:00"}, "--start:"},
		{"end before start", []string{"analyze", "--url", "https://youtu.be/abc", "--map", "ascent", "--start", "2:00", "--end", "1:00"}, "must be after"},
		{"fps too high", []string{"analyze", "--url", "https://youtu.be/abc", "--map", "ascent", "--start", "1:00", "--end", "2:00", "--fps", "6"}, "--fps"},
		{"negative window", []string{"analyze", "--url", "https://youtu.be/abc", "--map", "ascent", "--start", "1:00", "--end", "2:00", "--window", "-1"}, "--window"},
		{"unknown flag", []string{"analyze", "--nope"}, "invalid analyze flags"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newVODTestHarness(t)
			code := h.run(t, tc.args...)
			if code != vodExitUsage {
				t.Fatalf("exit = %d, want %d\nstderr:\n%s", code, vodExitUsage, h.stderr.String())
			}
			if !strings.Contains(h.stderr.String(), "FAILED at usage:") || !strings.Contains(h.stderr.String(), tc.want) {
				t.Errorf("stderr = %q, want it to contain %q", h.stderr.String(), tc.want)
			}
		})
	}
}

// TestVODAnalyzeFlagsReachThePipeline checks the flags are actually wired into
// vodpipeline.Options, not parsed and dropped.
func TestVODAnalyzeFlagsReachThePipeline(t *testing.T) {
	h := newVODTestHarness(t)
	var got vodpipeline.Options
	h.deps.runPipeline = func(_ context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
		got = opts
		writeVODTestBundle(t, opts.BundleDir, opts.ReplayID)
		return &vodpipeline.Result{
			BundleDir: opts.BundleDir, Players: 10, AlignScore: 0.9,
			Stats:  vodpipeline.Stats{FrameCount: 10},
			Rounds: []rounds.Round{{Number: 1}},
		}, nil
	}
	code := h.run(t, "analyze",
		"--url", "https://www.twitch.tv/videos/123456",
		"--map", "bind",
		"--start", "1:02:03",
		"--end", "1:10:03",
		"--fps", "3",
		"--window", "900",
		"--title", "quarterfinal",
	)
	if code != vodExitOK {
		t.Fatalf("exit = %d, want 0\nstderr:\n%s", code, h.stderr.String())
	}
	if got.URL != "https://www.twitch.tv/videos/123456" || got.MapName != "bind" {
		t.Errorf("URL/map = %q/%q", got.URL, got.MapName)
	}
	if got.StartSec != 3723 || got.EndSec != 4203 || got.FPS != 3 {
		t.Errorf("range/fps = %v-%v @ %v", got.StartSec, got.EndSec, got.FPS)
	}
	if got.MaxWindowSeconds != 900 {
		t.Errorf("MaxWindowSeconds = %v, want the --window value 900", got.MaxWindowSeconds)
	}
	if got.DataDir != h.data {
		t.Errorf("DataDir = %q, want %q", got.DataDir, h.data)
	}
	if got.Progress == nil || got.ToolStderr == nil {
		t.Errorf("Progress/ToolStderr seams are nil")
	}
	if !strings.HasPrefix(got.ReplayID, "vod_") {
		t.Errorf("ReplayID = %q, want a vod_ id", got.ReplayID)
	}
	if logText := string(mustReadFile(t, h.onlyLog(t))); !strings.Contains(logText, "title: quarterfinal") {
		t.Errorf("log does not record the title:\n%s", logText)
	}
}

// TestVODAnalyzeQuotesTheTitleInTheLog keeps the diagnostic header's command
// line unambiguous: --title is the flag most likely to contain a space, and an
// unquoted value reads as extra arguments.
func TestVODAnalyzeQuotesTheTitleInTheLog(t *testing.T) {
	h := newVODTestHarness(t)
	h.deps.runPipeline = successVODPipeline(t, 10, 10, 0, nil)

	code := h.run(t, validVODAnalyzeArgs("--title", "quarter final")...)
	if code != vodExitOK {
		t.Fatalf("exit = %d, want 0\nstderr:\n%s", code, h.stderr.String())
	}
	logText := string(mustReadFile(t, h.onlyLog(t)))
	for _, want := range []string{
		`args: vod analyze --url https://www.youtube.com/watch?v=abcdefghijk --map ascent --start 1:00 --end 3:00 --fps 2 --title "quarter final"`,
		`title: "quarter final"`,
	} {
		if !strings.Contains(logText, want) {
			t.Errorf("diagnostic log is missing %q\n%s", want, logText)
		}
	}
}

// TestVODAnalyzeVLRRosterReachesThePipeline is the terminal counterpart of the
// ingest fix: --vlr inspects the match page and the map's roster becomes the
// detector's agent lists. Without it the pipeline stops at ErrNoAgents.
func TestVODAnalyzeVLRRosterReachesThePipeline(t *testing.T) {
	h := newVODTestHarness(t)
	inspectedURL := ""
	h.deps.inspectVLR = func(_ config.Paths, rawURL string) (*ingest.VLRInspectResult, error) {
		inspectedURL = rawURL
		return &ingest.VLRInspectResult{
			MatchID: "12345", TeamA: "Alpha", TeamB: "Bravo",
			Maps: []ingest.VLRMapInfo{
				{MapIndex: 1, MapSlug: "lotus", MapName: "Lotus", Players: []ingest.VLRPlayerInfo{
					{Name: "a1", Team: "A", Agent: "omen"},
				}},
				{MapIndex: 2, MapSlug: "ascent", MapName: "Ascent", Players: []ingest.VLRPlayerInfo{
					{Name: "a1", Team: "A", Agent: "jett"},
					{Name: "a2", Team: "A", Agent: "omen"},
					{Name: "b1", Team: "B", Agent: "sova"},
				}},
			},
		}, nil
	}
	var got vodpipeline.Options
	h.deps.runPipeline = func(_ context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
		got = opts
		writeVODTestBundle(t, opts.BundleDir, opts.ReplayID)
		return &vodpipeline.Result{
			BundleDir: opts.BundleDir, Players: 10, AlignScore: 0.9,
			Stats:  vodpipeline.Stats{FrameCount: 10},
			Rounds: []rounds.Round{{Number: 1}},
		}, nil
	}
	vlrURL := "https://www.vlr.gg/12345/team-a-vs-team-b"
	code := h.run(t, validVODAnalyzeArgs("--vlr", vlrURL)...)
	if code != vodExitOK {
		t.Fatalf("exit = %d, want 0\nstderr:\n%s", code, h.stderr.String())
	}
	if inspectedURL != vlrURL {
		t.Errorf("inspected %q, want %q", inspectedURL, vlrURL)
	}
	if got.MaxWindowSeconds != vodpipeline.DefaultWindowSeconds {
		t.Errorf("MaxWindowSeconds = %v, want the default %v", got.MaxWindowSeconds, vodpipeline.DefaultWindowSeconds)
	}
	want := []string{"jett", "omen", "sova"}
	if !reflect.DeepEqual(got.AttackAgents, want) || !reflect.DeepEqual(got.DefenseAgents, want) {
		t.Errorf("agents = (%v, %v), want the map's roster %v in both lists",
			got.AttackAgents, got.DefenseAgents, want)
	}
}

// TestVODAnalyzeVLRFlagFailures pins the loud failures around --vlr: an
// uninspectable page and a map that is not on it are usage errors, never an
// analysis without agents.
func TestVODAnalyzeVLRFlagFailures(t *testing.T) {
	t.Run("inspect fails", func(t *testing.T) {
		h := newVODTestHarness(t)
		h.deps.inspectVLR = func(config.Paths, string) (*ingest.VLRInspectResult, error) {
			return nil, errors.New("HTTP 404")
		}
		h.deps.runPipeline = func(context.Context, vodpipeline.Options) (*vodpipeline.Result, error) {
			t.Fatal("the pipeline must not run without a roster")
			return nil, nil
		}
		code := h.run(t, validVODAnalyzeArgs("--vlr", "https://www.vlr.gg/1/x")...)
		if code != vodExitUsage {
			t.Fatalf("exit = %d, want %d", code, vodExitUsage)
		}
		if !strings.Contains(h.stderr.String(), "--vlr: HTTP 404") {
			t.Errorf("stderr does not explain the inspect failure:\n%s", h.stderr.String())
		}
	})

	t.Run("map not in the match", func(t *testing.T) {
		h := newVODTestHarness(t)
		h.deps.inspectVLR = func(config.Paths, string) (*ingest.VLRInspectResult, error) {
			return &ingest.VLRInspectResult{Maps: []ingest.VLRMapInfo{
				{MapIndex: 1, MapSlug: "lotus", MapName: "Lotus", Players: []ingest.VLRPlayerInfo{{Agent: "omen"}}},
			}}, nil
		}
		h.deps.runPipeline = func(context.Context, vodpipeline.Options) (*vodpipeline.Result, error) {
			t.Fatal("the pipeline must not run without a roster")
			return nil, nil
		}
		code := h.run(t, validVODAnalyzeArgs("--vlr", "https://www.vlr.gg/1/x")...)
		if code != vodExitUsage {
			t.Fatalf("exit = %d, want %d", code, vodExitUsage)
		}
		if !strings.Contains(h.stderr.String(), "no agent roster for map") {
			t.Errorf("stderr does not explain the missing map:\n%s", h.stderr.String())
		}
	})
}

// TestVODInspectTextAndRanges covers the inspect output: map, score, VOD URL
// and the inferred range.
func TestVODInspectTextAndRanges(t *testing.T) {
	h := newVODTestHarness(t)
	h.deps.inspectVLR = func(_ config.Paths, rawURL string) (*ingest.VLRInspectResult, error) {
		if rawURL != "https://www.vlr.gg/12345/team-a-vs-team-b" {
			t.Errorf("inspect URL = %q", rawURL)
		}
		a, b := 2, 1
		return &ingest.VLRInspectResult{
			MatchID: "12345", URL: rawURL, Event: "Champions", Series: "Group A",
			TeamA: "Team A", TeamB: "Team B", ScoreA: &a, ScoreB: &b,
			AllVodURL: []string{"https://youtu.be/abcdef?t=5000"},
			Maps: []ingest.VLRMapInfo{
				{
					MapIndex: 1, MapSlug: "ascent", MapName: "Ascent",
					ScoreA: 13, ScoreB: 10, Supported: true,
					VodURLs: []string{"https://youtu.be/abcdef?t=5000"},
				},
				{
					MapIndex: 2, MapSlug: "bind", MapName: "Bind",
					ScoreA: 7, ScoreB: 13, Supported: true,
					VodURLs: []string{"https://youtu.be/abcdef?t=9000"},
				},
			},
		}, nil
	}
	code := h.run(t, "inspect", "https://www.vlr.gg/12345/team-a-vs-team-b")
	if code != vodExitOK {
		t.Fatalf("exit = %d, want 0\nstderr:\n%s", code, h.stderr.String())
	}
	stdout := h.stdout.String()
	for _, want := range []string{
		"match: 12345",
		"teams: Team A vs Team B  score 2-1",
		"map 1: Ascent (ascent)  score 13-10  supported=yes",
		"vod: https://youtu.be/abcdef?t=5000",
		"range: 1:22:50 - 2:30:00 (next_map)",
		"map 2: Bind (bind)  score 7-13  supported=yes",
		"vod: https://youtu.be/abcdef?t=9000",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout is missing %q\n%s", want, stdout)
		}
	}
	if !strings.Contains(h.stderr.String(), "[inspect] start") || !strings.Contains(h.stderr.String(), "[inspect] done") {
		t.Errorf("inspect did not report start/done:\n%s", h.stderr.String())
	}
}

// TestVODInspectJSON covers the inspect JSON contract and the missing-VOD
// warning (a valid match page with no VOD link must not fail).
func TestVODInspectJSON(t *testing.T) {
	h := newVODTestHarness(t)
	h.deps.inspectVLR = func(_ config.Paths, _ string) (*ingest.VLRInspectResult, error) {
		return &ingest.VLRInspectResult{
			MatchID: "777", URL: "https://www.vlr.gg/777", TeamA: "A", TeamB: "B",
			Maps: []ingest.VLRMapInfo{
				{MapIndex: 1, MapSlug: "haven", MapName: "Haven", ScoreA: 13, ScoreB: 5, Supported: true, VodURLs: []string{"https://youtu.be/xyz?t=100"}},
				{MapIndex: 2, MapSlug: "split", MapName: "Split", ScoreA: 13, ScoreB: 7, Supported: true},
			},
		}, nil
	}
	code := h.run(t, "inspect", "https://www.vlr.gg/777", "--json")
	if code != vodExitOK {
		t.Fatalf("exit = %d, want 0\nstderr:\n%s", code, h.stderr.String())
	}
	var out vodInspectOutput
	decodeOneVODJSON(t, h.stdout.String(), &out)
	if out.MatchID != "777" || len(out.Maps) != 2 {
		t.Fatalf("output = %+v", out)
	}
	if out.Maps[0].VODURL != "https://youtu.be/xyz?t=100" {
		t.Errorf("map 1 VOD = %q", out.Maps[0].VODURL)
	}
	if out.Maps[0].StartSec == nil || *out.Maps[0].StartSec != 70 {
		t.Errorf("map 1 start = %v, want 70", out.Maps[0].StartSec)
	}
	if out.Maps[1].VODURL != "" || out.Maps[1].StartSec != nil {
		t.Errorf("map 2 should have no VOD or range: %+v", out.Maps[1])
	}
	if !strings.Contains(h.stderr.String(), `warning: map 2 "Split" has no VOD URL`) {
		t.Errorf("missing-VOD warning is absent:\n%s", h.stderr.String())
	}
}

// TestVODInspectFailureIsLoud checks a VLR parse failure: non-zero, reason,
// and JSON on stdout when requested.
func TestVODInspectFailureIsLoud(t *testing.T) {
	t.Run("text", func(t *testing.T) {
		h := newVODTestHarness(t)
		h.deps.inspectVLR = func(config.Paths, string) (*ingest.VLRInspectResult, error) {
			return nil, errors.New("match-header is missing")
		}
		code := h.run(t, "inspect", "https://www.vlr.gg/1")
		if code != vodExitFailure {
			t.Fatalf("exit = %d, want 1", code)
		}
		if !strings.Contains(h.stderr.String(), "FAILED at inspect: match-header is missing") {
			t.Errorf("stderr does not explain the parse failure:\n%s", h.stderr.String())
		}
		if h.stdout.Len() != 0 {
			t.Errorf("text failure wrote to stdout: %q", h.stdout.String())
		}
	})
	t.Run("json", func(t *testing.T) {
		h := newVODTestHarness(t)
		h.deps.inspectVLR = func(config.Paths, string) (*ingest.VLRInspectResult, error) {
			return nil, errors.New("team names are missing")
		}
		code := h.run(t, "inspect", "https://www.vlr.gg/1", "--json")
		if code != vodExitFailure {
			t.Fatalf("exit = %d, want 1", code)
		}
		var failure vodFailureJSON
		decodeOneVODJSON(t, h.stdout.String(), &failure)
		if failure.Stage != "inspect" || !strings.Contains(failure.Error, "team names are missing") {
			t.Errorf("failure JSON = %+v", failure)
		}
		if failure.Log != "" {
			t.Errorf("inspect failure log = %q, want empty", failure.Log)
		}
	})
}

// TestVODHelpAndDispatch covers `vlreplay vod --help` and the unknown
// subcommand exit code.
func TestVODHelpAndDispatch(t *testing.T) {
	h := newVODTestHarness(t)
	if code := h.run(t, "--help"); code != vodExitOK {
		t.Fatalf("--help exit = %d, want 0", code)
	}
	for _, want := range []string{"vlreplay vod inspect", "vlreplay vod analyze", "Exit codes:", "7  bundle write failed"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("help is missing %q\n%s", want, h.stdout.String())
		}
	}

	h = newVODTestHarness(t)
	if code := h.run(t, "nope"); code != vodExitUsage {
		t.Fatalf("unknown subcommand exit = %d, want %d", code, vodExitUsage)
	}
	if !strings.Contains(h.stderr.String(), "FAILED at usage: unknown vod subcommand") {
		t.Errorf("unknown subcommand was quiet:\n%s", h.stderr.String())
	}

	h = newVODTestHarness(t)
	if code := h.run(t); code != vodExitUsage {
		t.Fatalf("no subcommand exit = %d, want %d", code, vodExitUsage)
	}
	if !strings.Contains(h.stderr.String(), "Usage:") {
		t.Errorf("no-subcommand help is missing:\n%s", h.stderr.String())
	}
}

// TestParseVODClock pins the accepted clock forms and the rejected ones.
func TestParseVODClock(t *testing.T) {
	valid := map[string]float64{
		"0":        0,
		"90":       90,
		"90.5":     90.5,
		"1:30":     90,
		"01:30.5":  90.5,
		"1:02:03":  3723,
		"01:02:03": 3723,
		"2:00:00":  7200,
	}
	for raw, want := range valid {
		got, err := parseVODClock(raw)
		if err != nil {
			t.Errorf("parseVODClock(%q) error: %v", raw, err)
			continue
		}
		if got != want {
			t.Errorf("parseVODClock(%q) = %v, want %v", raw, got, want)
		}
	}
	for _, raw := range []string{"", "abc", "-1", "1:99", "1:90:00", "1.5:30", "NaN", "Inf", "1:2:3:4"} {
		if _, err := parseVODClock(raw); err == nil {
			t.Errorf("parseVODClock(%q) accepted an invalid time", raw)
		}
	}
}

// TestVODJSONRequested covers the raw --json detection used by usage errors.
func TestVODJSONRequested(t *testing.T) {
	cases := map[string]bool{
		"--json":       true,
		"-json":        true,
		"--json=true":  true,
		"--json=1":     true,
		"--json=false": false,
		"--json=0":     false,
		"json":         false,
	}
	for arg, want := range cases {
		if got := vodJSONRequested([]string{arg}); got != want {
			t.Errorf("vodJSONRequested(%q) = %v, want %v", arg, got, want)
		}
	}
}

// TestVODStageTrackerSummaryUsesMeasuredDurations pins the diagnostic stages
// line: each duration is what that stage took, not the wall time from its start
// to the end of the run. The old now-start math charged a 4s tools stage with
// the 11 minutes the extraction ran after it.
func TestVODStageTrackerSummaryUsesMeasuredDurations(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	clock := func() time.Time { return now }
	advance := func(d time.Duration) { now = now.Add(d) }

	var stderr bytes.Buffer
	tracker := newVODStageTracker(&stderr, nil, clock, 100)

	tracker.Observe(vodpipeline.StageTools, 0, 1)
	advance(4 * time.Second)
	tracker.Observe(vodpipeline.StageTools, 1, 1)

	advance(600 * time.Second)
	tracker.Observe(vodpipeline.StageExtract, 0, 100)
	advance(11 * time.Second)
	tracker.Observe(vodpipeline.StageExtract, 100, 100)

	advance(500 * time.Second)
	if open := tracker.OpenStage(); open != "" {
		t.Errorf("OpenStage = %q after every stage finished, want empty", open)
	}
	lines := strings.Join(tracker.SummaryLines(), "\n")
	for _, want := range []string{
		"tools: done 4.0s (1/1)",
		"extract: done 11.0s (100%, ~100 frames)",
	} {
		if !strings.Contains(lines, want) {
			t.Errorf("summary is missing %q\n%s", want, lines)
		}
	}
	// now-start would report 1115.0s for tools and 511.0s for extract here.
	if strings.Contains(lines, "1115.0s") || strings.Contains(lines, "511.0s") {
		t.Errorf("summary still uses now-start instead of the measured duration:\n%s", lines)
	}
	if !strings.Contains(stderr.String(), "[extract] done 11.0s") {
		t.Errorf("stderr done line does not carry the measured duration:\n%s", stderr.String())
	}
}

// TestVODStageTrackerAbortKeepsTheMeasuredDuration is the failure-path half:
// the open stage is closed at the duration measured when the run aborted, even
// though the summary is written later.
func TestVODStageTrackerAbortKeepsTheMeasuredDuration(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	clock := func() time.Time { return now }
	advance := func(d time.Duration) { now = now.Add(d) }

	var stderr bytes.Buffer
	tracker := newVODStageTracker(&stderr, nil, clock, 100)

	tracker.Observe(vodpipeline.StageTools, 0, 1)
	advance(2 * time.Second)
	tracker.Observe(vodpipeline.StageTools, 1, 1)
	tracker.Observe(vodpipeline.StageExtract, 0, 100)
	advance(9 * time.Second)
	tracker.Observe(vodpipeline.StageExtract, 42, 100)
	if open := tracker.OpenStage(); open != vodpipeline.StageExtract {
		t.Errorf("OpenStage = %q before the abort, want %q", open, vodpipeline.StageExtract)
	}
	tracker.Abort()
	advance(300 * time.Second)

	lines := strings.Join(tracker.SummaryLines(), "\n")
	for _, want := range []string{
		"tools: done 2.0s (1/1)",
		"extract: aborted 9.0s (42%, ~100 frames)",
	} {
		if !strings.Contains(lines, want) {
			t.Errorf("summary is missing %q\n%s", want, lines)
		}
	}
	if strings.Contains(lines, "309.0s") {
		t.Errorf("summary recomputed the aborted stage after the fact:\n%s", lines)
	}
	if !strings.Contains(stderr.String(), "[extract] aborted 9.0s (42%, ~100 frames)") {
		t.Errorf("stderr aborted line does not carry the measured duration:\n%s", stderr.String())
	}
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return raw
}
