package vodpipeline

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/sitne/vlreplay/internal/rounds"
	"github.com/sitne/vlreplay/internal/vod"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

// TestSplitWindowsCoversALongRange pins the window rule: a 4000 s range becomes
// three contiguous 1800/1800/400 s windows whose union is the whole range.
func TestSplitWindowsCoversALongRange(t *testing.T) {
	windows, err := splitWindows(0, 4000, 1800)
	if err != nil {
		t.Fatalf("splitWindows: %v", err)
	}
	want := []frameWindow{
		{index: 0, startSec: 0, endSec: 1800},
		{index: 1, startSec: 1800, endSec: 3600},
		{index: 2, startSec: 3600, endSec: 4000},
	}
	if len(windows) != len(want) {
		t.Fatalf("windows = %d, want %d", len(windows), len(want))
	}
	for i := range want {
		if windows[i] != want[i] {
			t.Errorf("window %d = %+v, want %+v", i, windows[i], want[i])
		}
	}
}

// TestSplitWindowsKeepsOneWindow checks the no-op cases: windowing disabled,
// an exactly fitting range, and a short range with a long window.
func TestSplitWindowsKeepsOneWindow(t *testing.T) {
	cases := []struct {
		name      string
		start     float64
		end       float64
		maxWindow float64
	}{
		{"disabled", 0, 4000, 0},
		{"exactly fits", 100, 1900, 1800},
		{"shorter than the window", 0, 60, 1800},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			windows, err := splitWindows(test.start, test.end, test.maxWindow)
			if err != nil {
				t.Fatalf("splitWindows: %v", err)
			}
			if len(windows) != 1 {
				t.Fatalf("windows = %d, want 1", len(windows))
			}
			if windows[0].startSec != test.start || windows[0].endSec != test.end {
				t.Errorf("window = %+v, want [%g,%g]", windows[0], test.start, test.end)
			}
		})
	}
}

// TestSplitWindowsRejectsInvalidLimits covers the documented error cases and the
// guard against a window so short that the slice would be enormous.
func TestSplitWindowsRejectsInvalidLimits(t *testing.T) {
	cases := []struct {
		name      string
		maxWindow float64
	}{
		{"negative", -1},
		{"NaN", math.NaN()},
		{"positive infinity", math.Inf(1)},
		{"sub-microsecond", 1e-9},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if _, err := splitWindows(0, 4000, test.maxWindow); !errors.Is(err, ErrInvalidWindow) {
				t.Fatalf("splitWindows(%g) error = %v, want ErrInvalidWindow", test.maxWindow, err)
			}
		})
	}
}

// TestSplitWindowsLeavesAnInvalidRangeToOneWindow checks a non-finite range is
// not turned into a window count: vodanalyze has to reject the range.
func TestSplitWindowsLeavesAnInvalidRangeToOneWindow(t *testing.T) {
	for _, bounds := range [][2]float64{{math.NaN(), 10}, {0, math.Inf(1)}, {10, 5}} {
		windows, err := splitWindows(bounds[0], bounds[1], 1800)
		if err != nil {
			t.Fatalf("splitWindows(%v,%v): %v", bounds[0], bounds[1], err)
		}
		if len(windows) != 1 {
			t.Fatalf("splitWindows(%v,%v) = %d windows, want 1", bounds[0], bounds[1], len(windows))
		}
	}
}

// TestWindowSourceAndMergeCoverTheWholeRange is the 4000 s contract without the
// bundle writer: every window rebases its frames to zero, and the merged
// timeline is strictly monotonic and covers every sampled second of the range.
func TestWindowSourceAndMergeCoverTheWholeRange(t *testing.T) {
	const frames = 4000
	times := make([]int64, frames)
	for i := range times {
		times[i] = int64(i) * 1000
	}
	provider := &frameProvider{
		cfg:    &config{startSec: 0, fps: 1},
		source: &scriptSource{frame: testFrame(), times: times},
	}
	windows, err := splitWindows(0, frames, 1800)
	if err != nil {
		t.Fatalf("splitWindows: %v", err)
	}

	parts := make([]windowAnalysis, 0, len(windows))
	for _, window := range windows {
		source, _, release, err := provider.openWindow(context.Background(), window, len(windows))
		if err != nil {
			t.Fatalf("window %d: %v", window.index, err)
		}
		framesInWindow := 0
		var collected []vodanalyze.Frame
		err = source.Frames(context.Background(), func(frame vodanalyze.SourceFrame) error {
			collected = append(collected, vodanalyze.Frame{TMs: frame.TMs})
			framesInWindow++
			return nil
		})
		release()
		if err != nil {
			t.Fatalf("window %d frames: %v", window.index, err)
		}
		if len(collected) == 0 {
			t.Fatalf("window %d yielded no frames", window.index)
		}
		if got, want := collected[0].TMs, int64(0); got != want {
			t.Errorf("window %d first TMs = %d, want %d (window-relative clock)", window.index, got, want)
		}
		if windowMs := int64((window.endSec - window.startSec) * 1000); collected[len(collected)-1].TMs >= windowMs {
			t.Errorf("window %d last TMs = %d, want below %d", window.index, collected[len(collected)-1].TMs, windowMs)
		}
		parts = append(parts, windowAnalysis{
			window:   window,
			analysis: &vodanalyze.Analysis{MapName: "ascent", FPS: 1, Frames: collected},
		})
	}

	merged := mergeWindowAnalyses(parts, 0)
	if merged == nil {
		t.Fatal("mergeWindowAnalyses returned nil")
	}
	if len(merged.Frames) != frames {
		t.Fatalf("merged frames = %d, want %d", len(merged.Frames), frames)
	}
	previous := int64(-1)
	for i := range merged.Frames {
		if merged.Frames[i].TMs <= previous {
			t.Fatalf("merged TMs not increasing at frame %d: %d after %d", i, merged.Frames[i].TMs, previous)
		}
		previous = merged.Frames[i].TMs
	}
	if got := merged.Frames[0].TMs; got != 0 {
		t.Errorf("first merged TMs = %d, want 0", got)
	}
	if got, want := merged.Frames[len(merged.Frames)-1].TMs, int64((frames-1)*1000); got != want {
		t.Errorf("last merged TMs = %d, want %d", got, want)
	}
}

// TestMergeWindowAnalysesKeepsTheFirstRecordedTransform checks the metadata the
// merged analysis carries: the first successful window's transform, the
// concatenated warnings and the summed roster stats.
func TestMergeWindowAnalysesKeepsTheFirstRecordedTransform(t *testing.T) {
	parts := []windowAnalysis{
		{
			window: frameWindow{index: 0, startSec: 0, endSec: 10},
			analysis: &vodanalyze.Analysis{
				MapName:   "ascent",
				FPS:       2,
				Transform: vodanalyze.Transform{Size: 200, Score: 0.71},
				Frames:    []vodanalyze.Frame{{TMs: 0}, {TMs: 500}},
				Warnings:  []string{"first window warning"},
				RosterStats: &vodanalyze.RosterStats{
					TrackIDs: 12, KeptPlayers: 10, RemappedObservations: 3, DroppedObservations: 1,
				},
			},
		},
		{
			window: frameWindow{index: 1, startSec: 10, endSec: 20},
			analysis: &vodanalyze.Analysis{
				MapName:   "ascent",
				FPS:       2,
				Transform: vodanalyze.Transform{Size: 200, Score: 0.90},
				Frames:    []vodanalyze.Frame{{TMs: 0}, {TMs: 500}},
				Warnings:  []string{"second window warning"},
				RosterStats: &vodanalyze.RosterStats{
					TrackIDs: 11, KeptPlayers: 10, RemappedObservations: 2, DroppedObservations: 4,
				},
			},
		},
	}
	merged := mergeWindowAnalyses(parts, 0)
	if got, want := merged.Transform.Score, 0.71; got != want {
		t.Errorf("transform score = %v, want the first window's %v", got, want)
	}
	if len(merged.Warnings) != 2 {
		t.Errorf("warnings = %v, want both windows'", merged.Warnings)
	}
	if got, want := merged.RosterStats.TrackIDs, 23; got != want {
		t.Errorf("TrackIDs = %d, want %d", got, want)
	}
	if got, want := merged.RosterStats.DroppedObservations, 5; got != want {
		t.Errorf("DroppedObservations = %d, want %d", got, want)
	}
	if got, want := merged.Frames[2].TMs, int64(10_000); got != want {
		t.Errorf("second window first TMs = %d, want %d", got, want)
	}
}

// longHUD is the two-round broadcast padded with post-round frames until it
// covers seconds of video at fps.
func longHUD(seconds, fps int) []ocrFrame {
	hud := twoRoundHUD()
	for len(hud) < seconds*fps {
		hud = append(hud, good("0:00", "1", "1"))
	}
	return hud[:seconds*fps]
}

// TestRunAnalyzesARangeInWindows runs a 36 s range as three 12 s windows and
// checks that every sampled frame is analyzed once, in order, and that the
// window progress is monotonic across the windows.
func TestRunAnalyzesARangeInWindows(t *testing.T) {
	hud := longHUD(36, 2)
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})
	opts.MaxWindowSeconds = 12
	var events []progressEvent
	opts.Progress = func(stage string, done, total int) {
		events = append(events, progressEvent{stage: stage, done: done, total: total})
	}

	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Windows != 3 {
		t.Errorf("Windows = %d, want 3", result.Windows)
	}
	if result.EffectiveFPS != 2 {
		t.Errorf("EffectiveFPS = %v, want the injected 2", result.EffectiveFPS)
	}
	if result.SkippedWindows != nil {
		t.Errorf("SkippedWindows = %v, want nil", result.SkippedWindows)
	}
	if got, want := result.Stats.FrameCount, len(hud); got != want {
		t.Errorf("FrameCount = %d, want %d", got, want)
	}

	var windowEvents []progressEvent
	ocrDone := 0
	for _, event := range events {
		if event.stage == StageWindow {
			windowEvents = append(windowEvents, event)
		}
		if event.stage == StageOCR {
			ocrDone = event.done
			if event.total != len(hud) {
				t.Errorf("OCR total = %d, want %d", event.total, len(hud))
			}
		}
	}
	if len(windowEvents) != 6 {
		t.Fatalf("window reports = %d, want 6 (before and after each window)", len(windowEvents))
	}
	if first := windowEvents[0]; first.done != 0 || first.total != 3 {
		t.Errorf("first window report = %+v, want 0/3", first)
	}
	if last := windowEvents[len(windowEvents)-1]; last.done != 3 || last.total != 3 {
		t.Errorf("last window report = %+v, want 3/3", last)
	}
	if ocrDone != len(hud) {
		t.Errorf("last OCR done = %d, want %d (one report per frame across windows)", ocrDone, len(hud))
	}

	if len(result.Rounds) != 2 {
		t.Fatalf("rounds = %d, want 2", len(result.Rounds))
	}
	loadBundle(t, result.BundleDir, testMetadata())
}

// TestRunContinuesAfterAWindowFailsToAlign keeps a middle window's alignment
// failure from failing the run: the window is reported as skipped and the other
// windows still produce frames and a bundle.
func TestRunContinuesAfterAWindowFailsToAlign(t *testing.T) {
	hud := twoRoundHUD()
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})
	opts.MaxWindowSeconds = 6
	opts.analyze = func(ctx context.Context, analyzeOptions vodanalyze.Options, window frameWindow) (*vodanalyze.Analysis, error) {
		if window.index == 1 {
			return nil, fmt.Errorf("scripted window failure: %w", vodanalyze.ErrAlignment)
		}
		return vodanalyze.Analyze(ctx, analyzeOptions)
	}

	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Windows != 3 {
		t.Errorf("Windows = %d, want 3", result.Windows)
	}
	if len(result.SkippedWindows) != 1 || result.SkippedWindows[0] != 1 {
		t.Errorf("SkippedWindows = %v, want [1]", result.SkippedWindows)
	}
	if !containsWarning(result.Warnings, "窓 2 をスキップ") {
		t.Errorf("warnings = %v, want the window-2 skip note", result.Warnings)
	}
	if result.AlignScore != testTransform().Score {
		t.Errorf("AlignScore = %v, want the surviving windows' %v", result.AlignScore, testTransform().Score)
	}
	if len(result.Rounds) == 0 {
		t.Fatal("rounds = 0, want at least one from the surviving windows")
	}
	loadBundle(t, result.BundleDir, testMetadata())
}

// TestRunFailsWhenEveryWindowFailsToAlign requires the alignment sentinel when
// no window produced a transform, instead of an empty bundle.
func TestRunFailsWhenEveryWindowFailsToAlign(t *testing.T) {
	opts := testOptions(t, twoRoundHUD(), &scriptedDetector{fixed: testCandidates()})
	opts.MaxWindowSeconds = 6
	opts.analyze = func(context.Context, vodanalyze.Options, frameWindow) (*vodanalyze.Analysis, error) {
		return nil, fmt.Errorf("scripted alignment failure: %w", vodanalyze.ErrAlignment)
	}

	result, err := Run(context.Background(), opts)
	if err == nil {
		t.Fatal("Run succeeded with every window unaligned")
	}
	if result != nil {
		t.Fatalf("Run returned a result alongside an error: %+v", result)
	}
	if !errors.Is(err, vodanalyze.ErrAlignment) {
		t.Fatalf("Run error = %v, want vodanalyze.ErrAlignment", err)
	}
}

// TestRunRejectsANegativeMaxWindow checks the options validation happens before
// any frame work.
func TestRunRejectsANegativeMaxWindow(t *testing.T) {
	for _, maxWindow := range []float64{-1, math.NaN(), math.Inf(1)} {
		opts := testOptions(t, twoRoundHUD(), &scriptedDetector{fixed: testCandidates()})
		opts.MaxWindowSeconds = maxWindow
		if _, err := Run(context.Background(), opts); !errors.Is(err, ErrInvalidWindow) {
			t.Fatalf("MaxWindowSeconds = %v error = %v, want ErrInvalidWindow", maxWindow, err)
		}
	}
}

// TestRunWithWindowingDisabledUsesOneWindow keeps the previous behavior
// observable: zero means one window even for a range wider than the default.
func TestRunWithWindowingDisabledUsesOneWindow(t *testing.T) {
	hud := twoRoundHUD()
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})
	if opts.MaxWindowSeconds != 0 {
		t.Fatalf("test options changed the default MaxWindowSeconds")
	}
	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Windows != 1 {
		t.Errorf("Windows = %d, want 1", result.Windows)
	}
	if result.SkippedWindows != nil {
		t.Errorf("SkippedWindows = %v, want nil", result.SkippedWindows)
	}
	if got, want := result.Stats.FrameCount, len(hud); got != want {
		t.Errorf("FrameCount = %d, want %d", got, want)
	}
}

// TestRunUsesTheMaximumWindowEffectiveFPS covers windows whose extractions were
// lowered to different rates: each window is analyzed on its own clock, the run
// reports the maximum rate and explains the difference instead of failing.
func TestRunUsesTheMaximumWindowEffectiveFPS(t *testing.T) {
	hud := longHUD(12, 2)
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})
	opts.Source = nil
	opts.FPS = 2
	opts.EndSec = 17.5
	opts.MaxWindowSeconds = 6
	opts.extractFrames = func(_ context.Context, startSec, endSec float64, _ string) (*vod.Result, error) {
		fps := 1.0
		if startSec >= 6 && startSec < 12 {
			fps = 2
		}
		frames := writeTestFrames(t, int(math.Ceil((endSec-startSec)*fps)))
		return &vod.Result{Files: frames, Frames: len(frames), EffectiveFPS: fps}, nil
	}

	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Windows != 3 {
		t.Errorf("Windows = %d, want 3", result.Windows)
	}
	if result.EffectiveFPS != 2 {
		t.Errorf("EffectiveFPS = %v, want the maximum window rate 2", result.EffectiveFPS)
	}
	if !containsWarning(result.Warnings, "窓ごとに抽出 fps が異なります") {
		t.Errorf("warnings = %v, want the mixed-fps note", result.Warnings)
	}
	if got, want := result.Stats.FrameCount, 6+12+6; got != want {
		t.Errorf("FrameCount = %d, want %d", got, want)
	}
	if len(result.Rounds) == 0 {
		t.Fatal("rounds = 0, want at least one")
	}
	loadBundle(t, result.BundleDir, testMetadata())
}

// TestRunDoesNotExtractWindowsAfterTheStop covers the window that confirms the
// end of the match while its alignment fails: the stop is known before the next
// window, so the pipeline must not spend another extraction on the post-match
// range.
func TestRunDoesNotExtractWindowsAfterTheStop(t *testing.T) {
	hud := scoreHUD(append(scoreList(rounds.RegulationWinScore), [][2]int{{13, 0}, {13, 0}}...))
	for len(hud) < 225 {
		hud = append(hud, good("0:00", "13", "0"))
	}
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})
	opts.Source = nil
	opts.FPS = 2
	opts.MaxWindowSeconds = 10

	var spans [][2]float64
	opts.extractFrames = func(_ context.Context, startSec, endSec float64, _ string) (*vod.Result, error) {
		spans = append(spans, [2]float64{startSec, endSec})
		frames := writeTestFrames(t, int(math.Ceil((endSec-startSec)*2)))
		return &vod.Result{Files: frames, Frames: len(frames), EffectiveFPS: 2, ActualStartSec: startSec}, nil
	}
	// scoreHUD confirms 13-0 in window 9 of the 10 s windows.
	const stopWindow = 9
	opts.analyze = func(ctx context.Context, analyzeOptions vodanalyze.Options, window frameWindow) (*vodanalyze.Analysis, error) {
		analysis := &vodanalyze.Analysis{MapName: "ascent", FPS: 2}
		err := analyzeOptions.Source.Frames(ctx, func(frame vodanalyze.SourceFrame) error {
			agents := make([]vodanalyze.TrackedAgent, 0, len(testCandidates()))
			for i, candidate := range testCandidates() {
				agents = append(agents, vodanalyze.TrackedAgent{
					ID: fmt.Sprintf("a%d", i+1), Role: candidate.Role, Agent: candidate.Agent,
					X: 0.1 + float64(i)*0.08, Y: 0.5, Score: 0.9,
				})
			}
			analysis.Frames = append(analysis.Frames, vodanalyze.Frame{TMs: frame.TMs, Agents: agents})
			return nil
		})
		if err != nil {
			return nil, err
		}
		if window.index == stopWindow {
			return nil, fmt.Errorf("scripted alignment failure: %w", vodanalyze.ErrAlignment)
		}
		return analysis, nil
	}

	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.StopReason != rounds.StopReasonScore {
		t.Errorf("StopReason = %q, want %q", result.StopReason, rounds.StopReasonScore)
	}
	if got, want := len(spans), stopWindow+1; got != want {
		t.Errorf("extractions = %d (%v), want %d: the windows after the stop must not be extracted", got, spans, want)
	}
}
