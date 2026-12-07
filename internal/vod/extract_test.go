package vod

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The fake tools are never executed: the injected runner records the command
// line and simulates the child's effects, so CI needs neither yt-dlp, ffmpeg,
// nor network access.
var fakeTools = Tools{
	YTDLP:  filepath.Join("fake-tools", "yt-dlp"),
	FFmpeg: filepath.Join("fake-tools", "ffmpeg"),
}

type fakeCall struct {
	exe  string
	args []string
}

type fakeRunner struct {
	mu    sync.Mutex
	calls []fakeCall
	fn    func(ctx context.Context, call fakeCall, stdout, stderr io.Writer) error
}

func (f *fakeRunner) Run(ctx context.Context, exe string, args []string, stdout, stderr io.Writer) error {
	call := fakeCall{exe: exe, args: append([]string(nil), args...)}
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
	if f.fn != nil {
		return f.fn(ctx, call, stdout, stderr)
	}
	return nil
}

func (f *fakeRunner) recorded() []fakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeCall(nil), f.calls...)
}

// successRunner makes the fake yt-dlp leave a source file and the fake ffmpeg
// write frames, so the pipeline runs end to end. The start probe answers with
// the requested position (a zero container timestamp), so the copy strategy sees
// a cut that landed where it was asked to.
func successRunner(t *testing.T, frames, frameSize int) *fakeRunner {
	t.Helper()
	return &fakeRunner{fn: func(_ context.Context, call fakeCall, stdout, stderr io.Writer) error {
		switch call.exe {
		case fakeTools.YTDLP:
			out := argValue(t, call.args, "-o")
			src := strings.Replace(out, "%(ext)s", "mp4", 1)
			if err := os.WriteFile(src, []byte("fake section bytes"), 0o644); err != nil {
				t.Fatalf("write fake source: %v", err)
			}
			fmt.Fprintln(stdout, "[download]  50.0% of 10.00MiB at 1.00MiB/s ETA 00:05")
			fmt.Fprintln(stdout, "[download] 100.0% of 10.00MiB in 00:05")
		case fakeTools.FFmpeg:
			if isProbeArgs(call.args) {
				fmt.Fprintln(stderr, "  demuxer -> ist_index:0:0 type:video pkt_pts:0 pkt_pts_time:0.000000")
				return nil
			}
			writeFrames(t, call.args[len(call.args)-1], frames, frameSize)
			fmt.Fprintln(stdout, "out_time_us=30000000")
			fmt.Fprintln(stdout, "progress=end")
		}
		return nil
	}}
}

// isProbeArgs reports whether the fake ffmpeg was asked for the start probe
// rather than for the frame sampling.
func isProbeArgs(args []string) bool {
	return hasArg(args, "-debug_ts")
}

// probeAnswer makes the fake ffmpeg report a container timestamp of seconds for
// the start probe.
func probeAnswer(seconds float64) func(w io.Writer) {
	return func(w io.Writer) {
		fmt.Fprintf(w, "  demuxer -> ist_index:0:0 type:video pkt_pts:0 pkt_pts_time:%f\n", seconds)
	}
}

func testOptions(outDir string) ExtractOptions {
	return ExtractOptions{
		URL:             "https://www.youtube.com/watch?v=abcdefghijk",
		StartSec:        60,
		EndSec:          120,
		FPS:             2,
		OutDir:          outDir,
		Tools:           fakeTools,
		downloadTimeout: 5 * time.Second,
		convertTimeout:  5 * time.Second,
		// Most tests exercise the cut, not the codec probe. An H.264 answer
		// keeps auto's copy-first chain, so their call sequences stay about the
		// cut; the probe's own outcomes have dedicated tests.
		probeSourceCodec: fixedSourceCodec(codecH264, nil),
	}
}

// fixedSourceCodec answers the codec probe without a tool call.
func fixedSourceCodec(codec sourceCodec, err error) func(context.Context, string) (sourceCodec, error) {
	return func(context.Context, string) (sourceCodec, error) { return codec, err }
}

func argValue(t *testing.T, args []string, name string) string {
	t.Helper()
	for i := 0; i+1 < len(args); i++ {
		if args[i] == name {
			return args[i+1]
		}
	}
	t.Fatalf("%s is missing from %v", name, args)
	return ""
}

func hasArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}

func writeFrames(t *testing.T, pattern string, n, size int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		path := strings.Replace(pattern, "%06d", fmt.Sprintf("%06d", i), 1)
		if err := os.WriteFile(path, bytes.Repeat([]byte("x"), size), 0o644); err != nil {
			t.Fatalf("write fake frame %s: %v", path, err)
		}
	}
}

func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func assertDirEmpty(t *testing.T, dir string) {
	t.Helper()
	if names := dirEntries(t, dir); len(names) != 0 {
		t.Fatalf("expected %s to be empty, found %v", dir, names)
	}
}

type progressEvent struct {
	stage    Stage
	fraction float64
}

type progressLog struct {
	mu     sync.Mutex
	events []progressEvent
}

func (p *progressLog) fn(stage Stage, fraction float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, progressEvent{stage: stage, fraction: fraction})
}

func (p *progressLog) snapshot() []progressEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]progressEvent(nil), p.events...)
}

func TestExtractFramesBuildsTheCommands(t *testing.T) {
	outDir := t.TempDir()
	opts := testOptions(outDir)
	opts.Encoder = EncoderCPU
	run := successRunner(t, 3, 10)
	opts.runner = run
	var progress progressLog
	opts.Progress = progress.fn

	res, err := ExtractFrames(context.Background(), opts)
	if err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}

	calls := run.recorded()
	if len(calls) != 2 {
		t.Fatalf("expected yt-dlp then ffmpeg, got %d calls: %+v", len(calls), calls)
	}
	down, enc := calls[0], calls[1]
	if down.exe != fakeTools.YTDLP || enc.exe != fakeTools.FFmpeg {
		t.Fatalf("unexpected tool order: %q then %q", down.exe, enc.exe)
	}

	// yt-dlp: only the requested section, video-only H.264 at most 1080p, cut
	// exactly.
	if got := argValue(t, down.args, "--download-sections"); got != "*60.000-120.000" {
		t.Errorf("--download-sections = %q, want *60.000-120.000", got)
	}
	if got := argValue(t, down.args, "-f"); got != downloadFormat {
		t.Errorf("-f = %q, want the video-only selector %q", got, downloadFormat)
	}
	if got := argValue(t, down.args, "--merge-output-format"); got != "mp4" {
		t.Errorf("--merge-output-format = %q, want mp4", got)
	}
	if got := argValue(t, down.args, "--ffmpeg-location"); got != filepath.Dir(fakeTools.FFmpeg) {
		t.Errorf("--ffmpeg-location = %q, want %q", got, filepath.Dir(fakeTools.FFmpeg))
	}
	if !hasArg(down.args, "--no-playlist") || !hasArg(down.args, "--no-part") ||
		!hasArg(down.args, "--force-keyframes-at-cuts") || !hasArg(down.args, "--newline") {
		t.Errorf("yt-dlp is missing required flags: %v", down.args)
	}
	if n := len(down.args); n < 2 || down.args[n-2] != "--" || down.args[n-1] != opts.URL {
		t.Errorf("the URL must be last and preceded by --: %v", down.args)
	}
	output := argValue(t, down.args, "-o")
	if filepath.Base(output) != "source.%(ext)s" {
		t.Errorf("-o = %q, want a source.%%(ext)s pattern", output)
	}
	staging := filepath.Dir(output)
	if !strings.HasPrefix(filepath.Base(staging), ".vod-download-") {
		t.Errorf("download staging %q is not a .vod-download-* directory", staging)
	}
	if filepath.Dir(staging) != outDir {
		t.Errorf("staging %q is not inside the output directory %q", staging, outDir)
	}

	// ffmpeg: sample the trimmed section at fps, bounded by the frame budget.
	if got := argValue(t, enc.args, "-ss"); got != "0" {
		t.Errorf("-ss = %q, want 0", got)
	}
	if got := argValue(t, enc.args, "-t"); got != "60.000" {
		t.Errorf("-t = %q, want 60.000", got)
	}
	if got := argValue(t, enc.args, "-vf"); got != "fps=2" {
		t.Errorf("-vf = %q, want fps=2", got)
	}
	if got := argValue(t, enc.args, "-frames:v"); got != "6001" {
		t.Errorf("-frames:v = %q, want 6001 (the budget plus one)", got)
	}
	if got := argValue(t, enc.args, "-start_number"); got != "1" {
		t.Errorf("-start_number = %q, want 1", got)
	}
	if !hasArg(enc.args, "-an") || !hasArg(enc.args, "-y") {
		t.Errorf("ffmpeg is missing -an/-y: %v", enc.args)
	}
	if got := enc.args[len(enc.args)-1]; got != filepath.Join(outDir, "frame_%06d.jpg") {
		t.Errorf("output pattern = %q, want %q", got, filepath.Join(outDir, "frame_%06d.jpg"))
	}

	// The result counts exactly what is on disk, in order, and names the
	// strategy that produced it.
	if res.Dir != outDir || res.Frames != 3 || res.Bytes != 30 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Encoder != EncoderCPU || res.ActualStartSec != 60 {
		t.Errorf("a cpu run must report encoder=cpu and the requested start, got %+v", res)
	}
	if len(res.Files) != 3 || filepath.Base(res.Files[0]) != "frame_000001.jpg" {
		t.Fatalf("unexpected frames: %v", res.Files)
	}

	// Staging is gone and only frames remain.
	for _, name := range dirEntries(t, outDir) {
		if strings.HasPrefix(name, ".vod-download-") {
			t.Errorf("staging directory %q survived a successful run", name)
		}
	}

	// Progress runs download then convert, ends at 1.0, and reports the
	// download percentage the child printed.
	events := progress.snapshot()
	if len(events) == 0 {
		t.Fatal("no progress reports")
	}
	if events[0].stage != StageDownload {
		t.Errorf("first progress stage = %q, want %q", events[0].stage, StageDownload)
	}
	sawHalf := false
	for _, ev := range events {
		if ev.stage == StageDownload && math.Abs(ev.fraction-0.5) < 1e-9 {
			sawHalf = true
		}
		if ev.fraction < 0 || ev.fraction > 1 {
			t.Errorf("progress %v is outside [0,1]", ev)
		}
	}
	if !sawHalf {
		t.Errorf("no 50%% download report: %v", events)
	}
	if last := events[len(events)-1]; last.stage != StageConvert || last.fraction != 1 {
		t.Errorf("last progress = %v, want convert at 1", last)
	}
}

// TestDownloadFormatPrefersH264VideoOnly pins the selector's priorities: the
// first arm is a video-only H.264 1080p mp4 stream so the cut can be a copy,
// and audio never appears because every strategy drops it anyway.
func TestDownloadFormatPrefersH264VideoOnly(t *testing.T) {
	if strings.Contains(downloadFormat, "bestaudio") || strings.Contains(downloadFormat, "+") {
		t.Errorf("downloadFormat = %q, want a video-only selector", downloadFormat)
	}
	arms := strings.Split(downloadFormat, "/")
	first := arms[0]
	for _, want := range []string{"vcodec^=avc1", "height<=1080", "fps<=30", "protocol^=http", "ext=mp4"} {
		if !strings.Contains(first, want) {
			t.Errorf("first arm %q is missing %q", first, want)
		}
	}
	if !strings.HasPrefix(first, "bestvideo[") {
		t.Errorf("first arm = %q, want a bestvideo selector", first)
	}
	// Every arm keeps the 1080p cap and the last ones stay playable.
	for _, arm := range arms {
		if !strings.Contains(arm, "height<=1080") {
			t.Errorf("arm %q drops the 1080p cap", arm)
		}
	}
	if last := arms[len(arms)-1]; last != "best[height<=1080]" {
		t.Errorf("last arm = %q, want the best fallback", last)
	}
}

func TestExtractFramesNormalizesFPS(t *testing.T) {
	cases := []struct {
		name string
		fps  float64
		want string
	}{
		{"unset", 0, "fps=1"},
		{"negative", -3, "fps=1"},
		{"nan", math.NaN(), "fps=1"},
		{"fractional", 2.5, "fps=2.5"},
		{"above maximum", 99, "fps=5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := testOptions(t.TempDir())
			opts.FPS = tc.fps
			run := successRunner(t, 1, 1)
			opts.runner = run
			if _, err := ExtractFrames(context.Background(), opts); err != nil {
				t.Fatalf("ExtractFrames: %v", err)
			}
			if got := argValue(t, lastConvertArgs(t, run), "-vf"); got != tc.want {
				t.Errorf("fps %v produced %q, want %q", tc.fps, got, tc.want)
			}
		})
	}
}

// lastConvertArgs returns the arguments of the frame-sampling ffmpeg call: an
// extraction may run the start probe, the sampler never takes -progress.
func lastConvertArgs(t *testing.T, run *fakeRunner) []string {
	t.Helper()
	for i := len(run.recorded()) - 1; i >= 0; i-- {
		call := run.recorded()[i]
		if call.exe == fakeTools.FFmpeg && hasArg(call.args, "-progress") {
			return call.args
		}
	}
	t.Fatalf("no frame-sampling ffmpeg call in %+v", run.recorded())
	return nil
}

func TestExtractFramesFormatsPNG(t *testing.T) {
	outDir := t.TempDir()
	opts := testOptions(outDir)
	opts.Format = FormatPNG
	run := successRunner(t, 1, 4)
	opts.runner = run

	res, err := ExtractFrames(context.Background(), opts)
	if err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	convertArgs := lastConvertArgs(t, run)
	if got := convertArgs[len(convertArgs)-1]; got != filepath.Join(outDir, "frame_%06d.png") {
		t.Errorf("output pattern = %q, want frame_%%06d.png", got)
	}
	if hasArg(convertArgs, "-q:v") {
		t.Errorf("-q:v is a JPEG option and must not be passed for PNG: %v", convertArgs)
	}
	if res.Frames != 1 || filepath.Ext(res.Files[0]) != ".png" {
		t.Errorf("unexpected result: %+v", res)
	}
}

func TestExtractFramesRejectsUnknownFormat(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.Format = "webp"
	run := successRunner(t, 1, 1)
	opts.runner = run
	if _, err := ExtractFrames(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "unsupported frame format") {
		t.Fatalf("unknown format must be rejected, got %v", err)
	}
	if len(run.recorded()) != 0 {
		t.Fatal("no tool may run for an invalid request")
	}
}

func TestExtractFramesAcceptsOneMapRange(t *testing.T) {
	// One VALORANT map runs 45–60 minutes once tech pauses and overtime are
	// counted, and the cap itself must be usable rather than only "one second
	// short of it". 1 fps keeps both inside MaxFrames (4500 at most).
	for _, seconds := range []float64{60 * 60, MaxRangeSeconds} {
		t.Run(fmt.Sprintf("%.0fs", seconds), func(t *testing.T) {
			opts := testOptions(t.TempDir())
			opts.StartSec, opts.EndSec, opts.FPS = 0, seconds, 1
			opts.runner = successRunner(t, 1, 1)
			if _, err := ExtractFrames(context.Background(), opts); err != nil {
				t.Fatalf("a %.0f second range must be accepted: %v", seconds, err)
			}
		})
	}
}

func TestExtractFramesRejectsOverlongRange(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "out")
	opts := testOptions(outDir)
	opts.StartSec, opts.EndSec = 0, MaxRangeSeconds+1
	run := successRunner(t, 1, 1)
	opts.runner = run

	_, err := ExtractFrames(context.Background(), opts)
	if !errors.Is(err, ErrRangeTooLong) {
		t.Fatalf("error = %v, want ErrRangeTooLong", err)
	}
	if !strings.Contains(err.Error(), "75 minutes") {
		t.Errorf("the error must name the new cap: %v", err)
	}
	if len(run.recorded()) != 0 {
		t.Fatal("no tool may run for an overlong range")
	}
	if _, statErr := os.Stat(outDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("the output directory must not be created for a rejected request")
	}
}

// TestDownloadTimeoutForCoversDownloadAndReencode pins the section budget. Two
// costs are compared and the larger wins: the bytes on the wire (~0.56s per
// media second at the measured 0.9 MB/s) and the keyframe re-encode
// --force-keyframes-at-cuts triggers (~0.77s per media second at the measured
// 1.3x, budgeted as 1.6x plus a minute).
func TestDownloadTimeoutForCoversDownloadAndReencode(t *testing.T) {
	cases := []struct {
		name       string
		start, end float64
		want       time.Duration
	}{
		{"short section", 0, 60, minDownloadTimeout},
		{"ten minutes", 0, 600, 17 * time.Minute},
		{"twenty minutes", 0, 1200, 33 * time.Minute},
		{"the 75 minute range", 0, MaxRangeSeconds, 121 * time.Minute},
		{"the clamp begins at 150 minutes", 0, 5587.5, maxDownloadTimeout},
		{"past the cap is clamped", 0, 3 * MaxRangeSeconds, maxDownloadTimeout},
		{"empty range", 0, 0, minDownloadTimeout},
		{"non-finite range", math.NaN(), 10, minDownloadTimeout},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := downloadTimeoutFor(tc.start, tc.end); got != tc.want {
				t.Fatalf("downloadTimeoutFor(%v, %v) = %s, want %s", tc.start, tc.end, got, tc.want)
			}
		})
	}
	// The measured re-encode advances 1.3 media seconds per wall second, so
	// every supported section length must get at least that wall time. The
	// byte model alone missed it: 1200s got 666.7s and the run was killed.
	for _, seconds := range []float64{600, 1200, MaxRangeSeconds} {
		got := downloadTimeoutFor(0, seconds)
		required := time.Duration(seconds / 1.3 * float64(time.Second))
		if got < required {
			t.Errorf("downloadTimeoutFor(0, %.0f) = %s, below the %.0fs the measured re-encode needs",
				seconds, got, required.Seconds())
		}
	}
	if downloadTimeoutFor(0, 30*60) <= downloadTimeoutFor(0, 10*60) {
		t.Error("the download budget must grow with the range")
	}
}

// TestDownloadTimeoutForFullMapMeetsRequiredBudget pins the acceptance number
// for the 75-minute range: at the measured 1.3 media-sec per wall-sec the run
// needs 5850s, and the range-proportional budget must be at least that. The
// formula is unchanged, so 75 × 60 × 1.6 + 60 = 7260s (121m).
func TestDownloadTimeoutForFullMapMeetsRequiredBudget(t *testing.T) {
	const rangeSeconds = 75 * 60
	got := downloadTimeoutFor(0, rangeSeconds)
	if want := 5850 * time.Second; got < want {
		t.Fatalf("downloadTimeoutFor(0, 4500) = %s, want at least %s", got, want)
	}
	if want := 121 * time.Minute; got != want {
		t.Errorf("downloadTimeoutFor(0, 4500) = %s, want the unchanged formula's %s", got, want)
	}
	if got := downloadTimeoutFor(0, 3*MaxRangeSeconds); got != maxDownloadTimeout {
		t.Errorf("long ranges must clamp to %s, got %s", maxDownloadTimeout, got)
	}
	if maxDownloadTimeout != 150*time.Minute {
		t.Errorf("maxDownloadTimeout = %s, want 150m", maxDownloadTimeout)
	}
}

// TestDownloadBudgetWarning pins when the long-extraction note is produced.
// The note exists only while the budget is over an hour; a 60-minute budget
// exactly is still quiet, and the 75-minute range always warns.
func TestDownloadBudgetWarning(t *testing.T) {
	cases := []struct {
		name       string
		start, end float64
		want       bool
	}{
		{"short section", 0, 600, false},
		{"exactly one hour", 0, 2212.5, false},
		{"just over one hour", 0, 2213.5, true},
		{"the 75 minute range", 0, MaxRangeSeconds, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DownloadBudgetWarning(tc.start, tc.end)
			if (got != "") != tc.want {
				t.Fatalf("DownloadBudgetWarning(%v, %v) = %q, want warning=%v", tc.start, tc.end, got, tc.want)
			}
			if !tc.want {
				return
			}
			if !strings.Contains(got, "long run") {
				t.Errorf("warning %q does not say the run is long", got)
			}
		})
	}
	if full := DownloadBudgetWarning(0, MaxRangeSeconds); !strings.Contains(full, "75-minute") ||
		!strings.Contains(full, "2h1m") {
		t.Errorf("the 75-minute warning must name the window and the budget: %q", full)
	}
	if DownloadBudgetWarning(0, 30*60) != "" {
		t.Error("a 30-minute range must not warn")
	}
}

// TestExtractFramesBudgetsTheDownloadByRangeLength checks the wiring: a run
// without an explicit timeout hands yt-dlp the range-proportional budget.
func TestExtractFramesBudgetsTheDownloadByRangeLength(t *testing.T) {
	outDir := t.TempDir()
	opts := testOptions(outDir)
	opts.StartSec, opts.EndSec, opts.FPS = 0, 60*60, 1
	opts.downloadTimeout = 0

	success := successRunner(t, 1, 1)
	var budget time.Duration
	opts.runner = &fakeRunner{fn: func(ctx context.Context, call fakeCall, stdout, stderr io.Writer) error {
		if call.exe == fakeTools.YTDLP {
			if deadline, ok := ctx.Deadline(); ok {
				budget = time.Until(deadline)
			}
		}
		return success.fn(ctx, call, stdout, stderr)
	}}

	if _, err := ExtractFrames(context.Background(), opts); err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	want := downloadTimeoutFor(opts.StartSec, opts.EndSec)
	if budget < want-5*time.Second || budget > want+5*time.Second {
		t.Fatalf("yt-dlp budget = %s, want %s for a one-hour range", budget, want)
	}
}

// TestExtractFramesWarnsAboutALongBudget checks the wiring from the computed
// budget to ExtractOptions.Warn: a 75-minute range warns once, while the short
// range and an explicit short budget stay quiet, and an explicit budget over
// an hour warns even for a short range.
func TestExtractFramesWarnsAboutALongBudget(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.StartSec, opts.EndSec, opts.FPS = 0, MaxRangeSeconds, 1
	opts.downloadTimeout = 0
	var warnings []string
	opts.Warn = func(message string) { warnings = append(warnings, message) }
	opts.runner = successRunner(t, 1, 1)

	if _, err := ExtractFrames(context.Background(), opts); err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	want := DownloadBudgetWarning(0, MaxRangeSeconds)
	if len(warnings) != 1 || warnings[0] != want {
		t.Fatalf("warnings = %v, want [%q]", warnings, want)
	}

	short := testOptions(t.TempDir())
	short.downloadTimeout = 0
	warnings = nil
	short.Warn = func(message string) { warnings = append(warnings, message) }
	short.runner = successRunner(t, 1, 1)
	if _, err := ExtractFrames(context.Background(), short); err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("a short extraction warned: %v", warnings)
	}

	overridden := testOptions(t.TempDir())
	overridden.downloadTimeout = 61 * time.Minute
	warnings = nil
	overridden.Warn = func(message string) { warnings = append(warnings, message) }
	overridden.runner = successRunner(t, 1, 1)
	if _, err := ExtractFrames(context.Background(), overridden); err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	if len(warnings) != 1 {
		t.Errorf("an over-an-hour explicit budget must warn, got %v", warnings)
	}
}

// budgetRunner simulates an ffmpeg that writes exactly the frames the fps
// filter and duration imply, so a test can count the frames a real run would
// produce.
func budgetRunner(t *testing.T, duration float64) *fakeRunner {
	t.Helper()
	return &fakeRunner{fn: func(_ context.Context, call fakeCall, _ io.Writer, stderr io.Writer) error {
		switch call.exe {
		case fakeTools.YTDLP:
			out := argValue(t, call.args, "-o")
			return os.WriteFile(strings.Replace(out, "%(ext)s", "mp4", 1), []byte("fake section bytes"), 0o644)
		case fakeTools.FFmpeg:
			if isProbeArgs(call.args) {
				probeAnswer(0)(stderr)
				return nil
			}
			raw := strings.TrimPrefix(argValue(t, call.args, "-vf"), "fps=")
			fps, err := strconv.ParseFloat(raw, 64)
			if err != nil {
				t.Fatalf("-vf fps value %q: %v", raw, err)
			}
			writeFrames(t, call.args[len(call.args)-1], int(math.Ceil(duration*fps)), 1)
		}
		return nil
	}}
}

func TestExtractFramesLowersFPSForTheFrameBudget(t *testing.T) {
	// 75 minutes at 2 fps is 9000 frames; the 6000-frame budget lowers the
	// rate to floor(6000/4500) = 1 fps instead of failing the run.
	opts := testOptions(t.TempDir())
	opts.StartSec, opts.EndSec, opts.FPS = 0, MaxRangeSeconds, 2
	var warned []string
	opts.Warn = func(message string) { warned = append(warned, message) }
	run := budgetRunner(t, MaxRangeSeconds)
	opts.runner = run

	res, err := ExtractFrames(context.Background(), opts)
	if err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	if res.EffectiveFPS != 1 {
		t.Errorf("EffectiveFPS = %v, want 1", res.EffectiveFPS)
	}
	if res.Frames > MaxFrames || res.Frames != int(MaxRangeSeconds) {
		t.Errorf("frames = %d, want %d (budget %d)", res.Frames, MaxRangeSeconds, MaxFrames)
	}
	calls := run.recorded()
	if got := argValue(t, calls[len(calls)-1].args, "-vf"); got != "fps=1" {
		t.Errorf("-vf = %q, want fps=1", got)
	}
	if len(warned) != 1 || !strings.Contains(warned[0], "9000") || !strings.Contains(warned[0], "6000") {
		t.Fatalf("Warn = %v, want one note naming 9000 frames and the 6000 limit", warned)
	}
	if len(res.Warnings) != 1 || res.Warnings[0] != warned[0] {
		t.Errorf("Result.Warnings = %v, want the same note", res.Warnings)
	}
}

func TestExtractFramesKeepsFPSWithinTheFrameBudget(t *testing.T) {
	cases := []struct {
		name    string
		seconds float64
		fps     float64
		frames  int
	}{
		{"600s at 2 fps", 600, 2, 1200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := testOptions(t.TempDir())
			opts.StartSec, opts.EndSec, opts.FPS = 0, tc.seconds, tc.fps
			var warned []string
			opts.Warn = func(message string) { warned = append(warned, message) }
			opts.runner = budgetRunner(t, tc.seconds)

			res, err := ExtractFrames(context.Background(), opts)
			if err != nil {
				t.Fatalf("ExtractFrames: %v", err)
			}
			if res.EffectiveFPS != tc.fps {
				t.Errorf("EffectiveFPS = %v, want %v", res.EffectiveFPS, tc.fps)
			}
			if res.Frames != tc.frames {
				t.Errorf("frames = %d, want %d", res.Frames, tc.frames)
			}
			if len(warned) != 0 || len(res.Warnings) != 0 {
				t.Errorf("a run inside the budget warned: %v / %v", warned, res.Warnings)
			}
		})
	}
}

func TestExtractFramesRejectsFPSBelowMinimum(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.FPS = 0.5
	run := successRunner(t, 1, 1)
	opts.runner = run

	_, err := ExtractFrames(context.Background(), opts)
	if !errors.Is(err, ErrFPSBelowMinimum) {
		t.Fatalf("error = %v, want ErrFPSBelowMinimum", err)
	}
	if len(run.recorded()) != 0 {
		t.Fatal("no tool may run for a rate below the minimum")
	}
}

func TestFitFPS(t *testing.T) {
	cases := []struct {
		name    string
		fps     float64
		seconds float64
		want    float64
		lowered bool
	}{
		{"75 minutes at 2 fps", 2, MaxRangeSeconds, 1, true},
		{"75 minutes at 5 fps", 5, MaxRangeSeconds, 1, true},
		{"600s at 2 fps", 2, 600, 2, false},
		{"exactly the budget", 5, 1200, 5, false},
		{"fractional request inside the budget", 1.5, 3000, 1.5, false},
		{"fractional request over the budget", 2.5, 3000, 2, true},
		{"1 fps at the maximum range", 1, MaxRangeSeconds, 1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, lowered, err := fitFPS(tc.fps, tc.seconds)
			if err != nil {
				t.Fatalf("fitFPS(%v, %v): %v", tc.fps, tc.seconds, err)
			}
			if got != tc.want || lowered != tc.lowered {
				t.Errorf("fitFPS(%v, %v) = (%v, %v), want (%v, %v)",
					tc.fps, tc.seconds, got, lowered, tc.want, tc.lowered)
			}
		})
	}

	if _, _, err := fitFPS(1, MaxFrames*2); !errors.Is(err, ErrTooManyFrames) {
		t.Fatalf("a window that needs more than MaxFrames at 1 fps must fail, got %v", err)
	}
}

func TestExtractFramesRejectsInvalidRange(t *testing.T) {
	cases := []struct {
		name       string
		start, end float64
	}{
		{"negative start", -1, 10},
		{"empty", 10, 10},
		{"reversed", 20, 10},
		{"nan", math.NaN(), 10},
		{"infinite", 0, math.Inf(1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := testOptions(t.TempDir())
			opts.StartSec, opts.EndSec = tc.start, tc.end
			run := successRunner(t, 1, 1)
			opts.runner = run
			_, err := ExtractFrames(context.Background(), opts)
			if !errors.Is(err, ErrInvalidRange) {
				t.Fatalf("error = %v, want ErrInvalidRange", err)
			}
			if len(run.recorded()) != 0 {
				t.Fatal("no tool may run for an invalid range")
			}
		})
	}
}

func TestValidateVODURL(t *testing.T) {
	accepted := []string{
		"https://www.youtube.com/watch?v=abcdefghijk&t=60",
		"https://youtu.be/abcdefghijk?t=120",
		"https://m.youtube.com/watch?v=abcdefghijk",
		"http://twitch.tv/videos/123456789",
		"https://www.twitch.tv/videos/123456789?t=1h2m3s",
		"https://clips.twitch.tv/SomeClipSlug",
	}
	for _, raw := range accepted {
		if _, err := validateVODURL(raw); err != nil {
			t.Errorf("validateVODURL(%q) = %v, want accepted", raw, err)
		}
	}

	rejected := []string{
		"",
		"   ",
		"file:///C:/Windows/win.ini",
		"ftp://youtube.com/watch?v=abcdefghijk",
		"https://evil.example/watch?v=abcdefghijk",
		// A suffix match must not accept a look-alike host.
		"https://youtube.com.evil.example/watch?v=abcdefghijk",
		"https://user:password@youtube.com/watch?v=abcdefghijk",
	}
	for _, raw := range rejected {
		if _, err := validateVODURL(raw); !errors.Is(err, ErrInvalidURL) {
			t.Errorf("validateVODURL(%q) = %v, want ErrInvalidURL", raw, err)
		}
	}
}

func TestExtractFramesRejectsForeignURLs(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.URL = "file:///C:/Windows/win.ini"
	run := successRunner(t, 1, 1)
	opts.runner = run
	_, err := ExtractFrames(context.Background(), opts)
	if !errors.Is(err, ErrInvalidURL) {
		t.Fatalf("error = %v, want ErrInvalidURL", err)
	}
	if len(run.recorded()) != 0 {
		t.Fatal("no tool may run for a foreign URL")
	}
}

func TestExtractFramesRequiresToolsAndOutDir(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.Tools = Tools{}
	run := successRunner(t, 1, 1)
	opts.runner = run
	if _, err := ExtractFrames(context.Background(), opts); !errors.Is(err, ErrToolNotFound) {
		t.Fatalf("error = %v, want ErrToolNotFound", err)
	}

	opts = testOptions("  ")
	opts.runner = run
	if _, err := ExtractFrames(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "output directory is empty") {
		t.Fatalf("an empty output directory must be rejected, got %v", err)
	}
	if len(run.recorded()) != 0 {
		t.Fatal("no tool may run without resolved tools or an output directory")
	}
}

func TestExtractFramesCancelsAndCleansUp(t *testing.T) {
	outDir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	opts := testOptions(outDir)
	run := &fakeRunner{fn: func(ctx context.Context, _ fakeCall, _, _ io.Writer) error {
		cancel()
		<-ctx.Done()
		return ctx.Err()
	}}
	opts.runner = run

	res, err := ExtractFrames(ctx, opts)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if res != nil {
		t.Fatalf("a cancelled extraction must not return a result: %+v", res)
	}
	if got := len(run.recorded()); got != 1 {
		t.Errorf("expected only the download to start, got %d calls", got)
	}
	assertDirEmpty(t, outDir)
}

func TestExtractFramesTimesOut(t *testing.T) {
	outDir := t.TempDir()
	opts := testOptions(outDir)
	opts.downloadTimeout = 20 * time.Millisecond
	opts.runner = &fakeRunner{fn: func(ctx context.Context, _ fakeCall, _, _ io.Writer) error {
		<-ctx.Done()
		return ctx.Err()
	}}

	_, err := ExtractFrames(context.Background(), opts)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", err)
	}
	if !strings.Contains(err.Error(), "did not finish within") {
		t.Errorf("the timeout error must name the stage limit: %v", err)
	}
	assertDirEmpty(t, outDir)
}

// TestExtractFramesCapturesFullToolStderr proves ToolStderr is a diagnostics
// tap on both children: it keeps every stderr line, with a tool header, and
// never copies stdout progress into it.
func TestExtractFramesCapturesFullToolStderr(t *testing.T) {
	outDir := t.TempDir()
	var diag bytes.Buffer
	opts := testOptions(outDir)
	opts.ToolStderr = &diag

	var counter int
	opts.runner = &fakeRunner{fn: func(_ context.Context, call fakeCall, stdout, stderr io.Writer) error {
		counter++
		switch call.exe {
		case fakeTools.YTDLP:
			out := argValue(t, call.args, "-o")
			if err := os.WriteFile(strings.Replace(out, "%(ext)s", "mp4", 1), []byte("bytes"), 0o644); err != nil {
				return err
			}
			fmt.Fprintln(stdout, "[download]  50.0% of 10.00MiB at 1.00MiB/s")
			fmt.Fprintln(stderr, "yt-dlp warning one")
			fmt.Fprintln(stderr, "yt-dlp warning two")
		case fakeTools.FFmpeg:
			if isProbeArgs(call.args) {
				probeAnswer(0)(stderr)
				return nil
			}
			writeFrames(t, call.args[len(call.args)-1], 2, 4)
			fmt.Fprintln(stdout, "out_time_us=1000000")
			fmt.Fprintln(stderr, "ffmpeg error one")
		}
		return nil
	}}

	res, err := ExtractFrames(context.Background(), opts)
	if err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	if res.Frames != 2 {
		t.Fatalf("frames = %d, want 2", res.Frames)
	}
	if counter != 3 {
		t.Fatalf("runner calls = %d, want 3 (yt-dlp, start probe, sampler)", counter)
	}
	text := diag.String()
	for _, want := range []string{
		"--- yt-dlp stderr ---\nyt-dlp warning one\nyt-dlp warning two",
		"--- ffmpeg start probe stderr ---",
		"--- ffmpeg stderr ---\nffmpeg error one",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("ToolStderr is missing %q\n%s", want, text)
		}
	}
	if strings.Contains(text, "[download]") || strings.Contains(text, "out_time_us") {
		t.Errorf("ToolStderr must not receive stdout progress:\n%s", text)
	}
}

func TestExtractFramesCleansUpOnDownloadFailure(t *testing.T) {
	outDir := t.TempDir()
	opts := testOptions(outDir)
	opts.runner = &fakeRunner{fn: func(_ context.Context, _ fakeCall, _, stderr io.Writer) error {
		fmt.Fprintln(stderr, "ERROR: [youtube] abcdefghijk: Video unavailable")
		return errors.New("exit status 1")
	}}

	_, err := ExtractFrames(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "yt-dlp failed") {
		t.Fatalf("error = %v, want a yt-dlp failure", err)
	}
	if !strings.Contains(err.Error(), "Video unavailable") {
		t.Errorf("the error must include the child's output: %v", err)
	}
	assertDirEmpty(t, outDir)
}

func TestExtractFramesCleansUpOnConvertFailure(t *testing.T) {
	outDir := t.TempDir()
	opts := testOptions(outDir)
	opts.runner = &fakeRunner{fn: func(_ context.Context, call fakeCall, stdout, stderr io.Writer) error {
		if call.exe == fakeTools.YTDLP {
			out := argValue(t, call.args, "-o")
			return os.WriteFile(strings.Replace(out, "%(ext)s", "mp4", 1), []byte("bytes"), 0o644)
		}
		if isProbeArgs(call.args) {
			probeAnswer(0)(stderr)
			return nil
		}
		// ffmpeg wrote two frames before it gave up.
		writeFrames(t, call.args[len(call.args)-1], 2, 4)
		fmt.Fprintln(stdout, "progress=end")
		fmt.Fprintln(stderr, "Invalid data found when processing input")
		return errors.New("exit status 1")
	}}

	_, err := ExtractFrames(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "ffmpeg failed") {
		t.Fatalf("error = %v, want an ffmpeg failure", err)
	}
	if !strings.Contains(err.Error(), "Invalid data found") {
		t.Errorf("the error must include the child's output: %v", err)
	}
	assertDirEmpty(t, outDir)
}

func TestExtractFramesReportsNoFrames(t *testing.T) {
	outDir := t.TempDir()
	opts := testOptions(outDir)
	opts.runner = &fakeRunner{fn: func(_ context.Context, call fakeCall, _, _ io.Writer) error {
		if call.exe == fakeTools.YTDLP {
			out := argValue(t, call.args, "-o")
			return os.WriteFile(strings.Replace(out, "%(ext)s", "mp4", 1), []byte("bytes"), 0o644)
		}
		return nil // ffmpeg succeeds without writing a frame
	}}

	_, err := ExtractFrames(context.Background(), opts)
	if !errors.Is(err, ErrNoFrames) {
		t.Fatalf("error = %v, want ErrNoFrames", err)
	}
	assertDirEmpty(t, outDir)
}

func TestExtractFramesReplacesStaleFrames(t *testing.T) {
	outDir := t.TempDir()
	for _, name := range []string{"frame_000001.jpg", "frame_000009.jpg"} {
		if err := os.WriteFile(filepath.Join(outDir, name), []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	opts := testOptions(outDir)
	opts.runner = successRunner(t, 3, 4)

	res, err := ExtractFrames(context.Background(), opts)
	if err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	if res.Frames != 3 || res.Bytes != 12 {
		t.Fatalf("stale frames leaked into the result: %+v", res)
	}
	for _, name := range dirEntries(t, outDir) {
		if name == "frame_000009.jpg" {
			t.Errorf("a leftover frame from an earlier run survived")
		}
	}
}

func TestExtractFramesEnforcesFrameLimit(t *testing.T) {
	outDir := t.TempDir()
	opts := testOptions(outDir)
	opts.StartSec, opts.EndSec, opts.FPS = 0, 1200, 1
	opts.runner = &fakeRunner{fn: func(_ context.Context, call fakeCall, _, stderr io.Writer) error {
		if call.exe == fakeTools.YTDLP {
			out := argValue(t, call.args, "-o")
			return os.WriteFile(strings.Replace(out, "%(ext)s", "mp4", 1), []byte("bytes"), 0o644)
		}
		if isProbeArgs(call.args) {
			probeAnswer(0)(stderr)
			return nil
		}
		// More frames than the budget allows, as a runaway filter would.
		writeFrames(t, call.args[len(call.args)-1], MaxFrames+1, 1)
		return nil
	}}

	_, err := ExtractFrames(context.Background(), opts)
	if !errors.Is(err, ErrTooManyFrames) {
		t.Fatalf("error = %v, want ErrTooManyFrames", err)
	}
	assertDirEmpty(t, outDir)
}

func TestExtractFramesEnforcesByteLimit(t *testing.T) {
	outDir := t.TempDir()
	opts := testOptions(outDir)
	opts.runner = &fakeRunner{fn: func(_ context.Context, call fakeCall, _, stderr io.Writer) error {
		if call.exe == fakeTools.YTDLP {
			out := argValue(t, call.args, "-o")
			return os.WriteFile(strings.Replace(out, "%(ext)s", "mp4", 1), []byte("bytes"), 0o644)
		}
		if isProbeArgs(call.args) {
			probeAnswer(0)(stderr)
			return nil
		}
		pattern := call.args[len(call.args)-1]
		writeFrames(t, pattern, 1, 4)
		// Extend the frame to just over the byte budget without writing 2 GiB.
		return os.Truncate(strings.Replace(pattern, "%06d", "000001", 1), MaxOutputBytes+1)
	}}

	_, err := ExtractFrames(context.Background(), opts)
	if !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("error = %v, want ErrOutputTooLarge", err)
	}
	assertDirEmpty(t, outDir)
}

func TestProgressMicroseconds(t *testing.T) {
	cases := []struct {
		line string
		want int64
		ok   bool
	}{
		{"out_time_us=1500000", 1500000, true},
		{"out_time_ms=2500000", 2500000, true},
		{" out_time_us=1000 ", 1000, true},
		{"out_time_us=-1", 0, false},
		{"progress=end", 0, false},
		{"frame=12", 0, false},
	}
	for _, tc := range cases {
		got, ok := progressMicroseconds(tc.line)
		if ok != tc.ok || got != tc.want {
			t.Errorf("progressMicroseconds(%q) = (%d, %v), want (%d, %v)", tc.line, got, ok, tc.want, tc.ok)
		}
	}
}

func TestFindSourcePrefersTheLargestFile(t *testing.T) {
	dir := t.TempDir()
	for name, size := range map[string]int{"source.mp4": 3, "source.webm": 9, "source.mp4.part": 100, "other.mp4": 50} {
		if err := os.WriteFile(filepath.Join(dir, name), bytes.Repeat([]byte("x"), size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := findSource(dir)
	if err != nil {
		t.Fatalf("findSource: %v", err)
	}
	if filepath.Base(got) != "source.webm" {
		t.Fatalf("findSource = %q, want source.webm", got)
	}

	if _, err := findSource(t.TempDir()); err == nil {
		t.Fatal("an empty staging directory must be an error")
	}
}
