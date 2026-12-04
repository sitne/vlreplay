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

func longHUD(seconds, fps int) []ocrFrame {
	hud := twoRoundHUD()
	for len(hud) < seconds*fps {
		hud = append(hud, good("0:00", "1", "1"))
	}
	return hud[:seconds*fps]
}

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
		t.Errorf("last OCR done = %d, want %d", ocrDone, len(hud))
	}
	if len(result.Rounds) != 2 {
		t.Fatalf("rounds = %d, want 2", len(result.Rounds))
	}
	loadBundle(t, result.BundleDir, testMetadata())
}

func TestRunWindowedMatchesSingleWindowIdentically(t *testing.T) {
	hud := longHUD(36, 2)
	singleOpts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})
	singleOpts.MaxWindowSeconds = 0
	singleRes, err := Run(context.Background(), singleOpts)
	if err != nil {
		t.Fatalf("single Run: %v", err)
	}

	windowedOpts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})
	windowedOpts.MaxWindowSeconds = 12
	windowedRes, err := Run(context.Background(), windowedOpts)
	if err != nil {
		t.Fatalf("windowed Run: %v", err)
	}

	if windowedRes.Windows != 3 {
		t.Fatalf("Windows = %d, want 3", windowedRes.Windows)
	}
	if windowedRes.Players != singleRes.Players {
		t.Fatalf("Players = %d, want %d", windowedRes.Players, singleRes.Players)
	}
	if windowedRes.Stats.FrameCount != singleRes.Stats.FrameCount {
		t.Fatalf("FrameCount = %d, want %d", windowedRes.Stats.FrameCount, singleRes.Stats.FrameCount)
	}

	b1 := loadBundle(t, singleRes.BundleDir, testMetadata())
	b2 := loadBundle(t, windowedRes.BundleDir, testMetadata())
	if len(b1.Players) != len(b2.Players) {
		t.Fatalf("bundle players = %d vs %d", len(b1.Players), len(b2.Players))
	}
	for i := range b1.Players {
		if b1.Players[i] != b2.Players[i] {
			t.Errorf("player[%d] mismatch: single=%+v windowed=%+v", i, b1.Players[i], b2.Players[i])
		}
	}
}

func TestRunHandlesUltraLongOvertimeMatch(t *testing.T) {
	const rangeSec = 7200
	hud := twoRoundHUD()
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})
	opts.StartSec = 0
	opts.EndSec = rangeSec
	opts.MaxWindowSeconds = 0

	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("120-minute Run failed: %v", err)
	}
	if result.Windows != 4 {
		t.Errorf("Windows = %d, want 4 auto-chunked windows for 120m range", result.Windows)
	}
	if result.Stats.FrameCount != len(hud) {
		t.Errorf("FrameCount = %d, want %d", result.Stats.FrameCount, len(hud))
	}
}

func TestRunFailsWhenAlignmentFails(t *testing.T) {
	opts := testOptions(t, twoRoundHUD(), &scriptedDetector{fixed: testCandidates()})
	opts.MaxWindowSeconds = 6
	opts.analyze = func(context.Context, vodanalyze.Options, frameWindow) (*vodanalyze.Analysis, error) {
		return nil, fmt.Errorf("scripted alignment failure: %w", vodanalyze.ErrAlignment)
	}

	result, err := Run(context.Background(), opts)
	if err == nil {
		t.Fatal("Run succeeded with alignment failure")
	}
	if result != nil {
		t.Fatalf("Run returned a result alongside an error: %+v", result)
	}
	if !errors.Is(err, vodanalyze.ErrAlignment) {
		t.Fatalf("Run error = %v, want vodanalyze.ErrAlignment", err)
	}
}

func TestRunRejectsANegativeMaxWindow(t *testing.T) {
	for _, maxWindow := range []float64{-1, math.NaN(), math.Inf(1)} {
		opts := testOptions(t, twoRoundHUD(), &scriptedDetector{fixed: testCandidates()})
		opts.MaxWindowSeconds = maxWindow
		if _, err := Run(context.Background(), opts); !errors.Is(err, ErrInvalidWindow) {
			t.Fatalf("MaxWindowSeconds = %v error = %v, want ErrInvalidWindow", maxWindow, err)
		}
	}
}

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
	if got, want := result.Stats.FrameCount, len(hud); got != want {
		t.Errorf("FrameCount = %d, want %d", got, want)
	}
}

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
	const stopWindow = 9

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
