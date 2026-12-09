package vodpipeline

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/hudocr"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/minimap"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/rounds"
	"github.com/sitne/vlreplay/internal/vod"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

const (
	testMapURL      = "/Game/Maps/Ascent/Ascent"
	testXMultiplier = 7.2e-5
	testYMultiplier = -7.2e-5
)

// testMetadata is the one-map asset catalog a bundle needs to load.
func testMetadata() *assets.Metadata {
	return &assets.Metadata{
		MapsByUrl: map[string]assets.MapAsset{
			testMapURL: {
				UUID:         "map-ascent",
				DisplayName:  "Ascent",
				MapURL:       testMapURL,
				XMultiplier:  testXMultiplier,
				YMultiplier:  testYMultiplier,
				XScalarToAdd: 0.5,
				YScalarToAdd: 0.5,
			},
		},
		AgentsByDev: map[string]assets.AgentAsset{
			"jett": {UUID: "agent-jett", DisplayName: "Jett", DeveloperName: "Jett"},
		},
	}
}

// testFrame is the shared 1280x720 frame the synthetic source yields. The fake
// OCR and the fixed detector ignore its pixels; only its size matters, so the
// HUD rectangles are non-empty and the minimap slot fits.
func testFrame() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for y := 0; y < 720; y += 4 {
		for x := 0; x < 1280; x += 4 {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 64, A: 255})
		}
	}
	return img
}

// testTransform is the minimap slot the injected detector works in.
func testTransform() minimap.Transform {
	return minimap.Transform{X0: 900, Y0: 520, Size: 200, Score: 0.9}
}

// testCandidates is a full ten-player round: five attackers and five
// defenders, each a distinct agent so track association has no ambiguity.
func testCandidates() []minimap.Candidate {
	agents := []string{"jett", "omen", "raze", "sage", "sova", "viper", "cypher", "reyna", "breach", "neon"}
	out := make([]minimap.Candidate, len(agents))
	for i, agent := range agents {
		role := minimap.RoleAttack
		if i%2 == 1 {
			role = minimap.RoleDefense
		}
		out[i] = minimap.Candidate{
			Agent:      agent,
			Role:       role,
			PX:         950 + float64(i%5)*8,
			PY:         550 + float64(i/5)*8,
			AgentScore: 0.9,
			RingScore:  0.5,
		}
	}
	return out
}

// scriptSource yields one shared frame at the given timestamps.
type scriptSource struct {
	frame    image.Image
	times    []int64
	cancelAt int
	cancel   context.CancelFunc
}

func (s *scriptSource) Frames(ctx context.Context, yield func(vodanalyze.SourceFrame) error) error {
	for i, tMs := range s.times {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.cancelAt > 0 && i == s.cancelAt {
			s.cancel()
			return ctx.Err()
		}
		if err := yield(vodanalyze.SourceFrame{TMs: tMs, Image: s.frame}); err != nil {
			return err
		}
	}
	return nil
}

// scriptedDetector returns a fixed candidate list, or one list per frame.
type scriptedDetector struct {
	fixed    []minimap.Candidate
	perFrame [][]minimap.Candidate
	calls    int
}

func (d *scriptedDetector) Detect(image.Image, image.Rectangle) ([]minimap.Candidate, error) {
	index := d.calls
	d.calls++
	if d.perFrame != nil {
		if index >= len(d.perFrame) {
			return nil, nil
		}
		return d.perFrame[index], nil
	}
	return d.fixed, nil
}

// ocrResult is one scripted OCR answer.
type ocrResult struct {
	raw hudocr.Raw
	err error
}

// ocrFrame is the scripted HUD content of one frame: each field is either a
// text value or an explicit read failure.
type ocrFrame struct {
	timer                          string
	left, right                    string
	failTimer, failLeft, failRight bool
}

// good is a frame whose timer and scores all read.
func good(timer, left, right string) ocrFrame {
	return ocrFrame{timer: timer, left: left, right: right}
}

// unreadable is a frame where every HUD read fails.
func unreadable() ocrFrame {
	return ocrFrame{failTimer: true, failLeft: true, failRight: true}
}

// ocrReads flattens per-frame HUD content into the call order the sampler uses
// (timer, left score, right score per frame).
func ocrReads(frames []ocrFrame) []ocrResult {
	out := make([]ocrResult, 0, len(frames)*3)
	for _, frame := range frames {
		out = append(out,
			ocrResultFor(frame.timer, frame.failTimer),
			ocrResultFor(frame.left, frame.failLeft),
			ocrResultFor(frame.right, frame.failRight),
		)
	}
	return out
}

func ocrResultFor(text string, fail bool) ocrResult {
	if fail {
		return ocrResult{err: errors.New("scripted OCR: no text")}
	}
	return ocrResult{raw: hudocr.Raw{Text: text, Decoded: text, Confidence: 0.9}}
}

// scriptedOCR answers from a precomputed list of results.
type scriptedOCR struct {
	reads []ocrResult
	calls int
}

func (o *scriptedOCR) Read(ctx context.Context, _ image.Image) (hudocr.Raw, error) {
	if err := ctx.Err(); err != nil {
		return hudocr.Raw{}, err
	}
	if o.calls >= len(o.reads) {
		return hudocr.Raw{}, fmt.Errorf("scripted OCR: unexpected call %d", o.calls)
	}
	result := o.reads[o.calls]
	o.calls++
	return result.raw, result.err
}

// twoRoundHUD is a synthetic two-round broadcast at 2 FPS. Each round has a
// short 0:30 buy phase, a 1:40 live countdown, a late-round countdown to 0:00
// and one score increase; the first round is won by the attacker side and the
// second by the defender side.
func twoRoundHUD() []ocrFrame {
	var frames []ocrFrame
	add := func(count int, frame ocrFrame) {
		for i := 0; i < count; i++ {
			frames = append(frames, frame)
		}
	}
	add(3, good("0:00", "0", "0")) // pre-round
	add(4, good("0:30", "0", "0")) // round 1 buy
	add(3, good("1:40", "0", "0")) // round 1 live
	add(1, good("0:03", "0", "0"))
	add(1, good("0:02", "0", "0"))
	add(1, good("0:01", "0", "0"))
	add(1, good("0:00", "0", "0"))
	add(3, good("0:00", "1", "0")) // round 1 result: attacker 1-0
	add(4, good("0:30", "1", "0")) // round 2 buy
	add(3, good("1:40", "1", "0")) // round 2 live
	add(1, good("0:03", "1", "0"))
	add(1, good("0:02", "1", "0"))
	add(1, good("0:01", "1", "0"))
	add(1, good("0:00", "1", "0"))
	add(3, good("0:00", "1", "1")) // round 2 result: defender 1-1
	add(4, good("0:00", "1", "1")) // post-round
	return frames
}

// frameTimes is the 2 FPS clock for count frames.
func frameTimes(count int) []int64 {
	times := make([]int64, count)
	for i := range times {
		times[i] = int64(i) * 500
	}
	return times
}

// testOptions is a complete network-free configuration: synthetic frames, a
// fake OCR and an injected detector.
func testOptions(t *testing.T, hud []ocrFrame, detector minimap.Detector) Options {
	t.Helper()
	return Options{
		Source:                    &scriptSource{frame: testFrame(), times: frameTimes(len(hud))},
		Detector:                  detector,
		Transform:                 testTransform(),
		OCR:                       &scriptedOCR{reads: ocrReads(hud)},
		MapName:                   "ascent",
		StartSec:                  0,
		EndSec:                    float64(len(hud)) * 0.5,
		FPS:                       2,
		Meta:                      testMetadata(),
		BundleDir:                 t.TempDir(),
		ReplayID:                  "vodpipeline-test",
		MaxConsecutiveOCRFailures: 3,
	}
}

// loadBundle reads the written bundle through replay.Load, the same path the
// app uses.
func loadBundle(t *testing.T, dir string, meta *assets.Metadata) *replay.Bundle {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "replay.json"))
	if err != nil {
		t.Fatalf("read replay.json: %v", err)
	}
	bundle, err := replay.Load(&library.LoadedReplay{ID: "vodpipeline-test", Source: library.SourceVLRR, RawJSON: raw}, meta)
	if err != nil {
		t.Fatalf("replay.Load rejected the bundle: %v", err)
	}
	return bundle
}

// TestRunWritesLoadableTwoRoundBundle is the end-to-end contract: two synthetic
// rounds go through OCR, round estimation and the bundle writer, and the
// written directory loads back with the same round count, scores and roster.
func TestRunWritesLoadableTwoRoundBundle(t *testing.T) {
	opts := testOptions(t, twoRoundHUD(), &scriptedDetector{fixed: testCandidates()})
	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.BundleDir != opts.BundleDir {
		t.Errorf("BundleDir = %q, want %q", result.BundleDir, opts.BundleDir)
	}
	for _, name := range []string{"replay.json", "summary.json", "rounds/r00.bin", "rounds/r01.bin"} {
		if _, err := os.Stat(filepath.Join(result.BundleDir, filepath.FromSlash(name))); err != nil {
			t.Fatalf("bundle is missing %s: %v", name, err)
		}
	}
	if result.Stats.FrameCount != len(twoRoundHUD()) {
		t.Errorf("FrameCount = %d, want %d", result.Stats.FrameCount, len(twoRoundHUD()))
	}
	if result.Stats.OCRFailures != 0 {
		t.Errorf("OCRFailures = %d, want 0", result.Stats.OCRFailures)
	}
	if result.Stats.DetectMisses != 0 {
		t.Errorf("DetectMisses = %d, want 0", result.Stats.DetectMisses)
	}
	if result.AlignScore != testTransform().Score {
		t.Errorf("AlignScore = %v, want the injected transform's %v", result.AlignScore, testTransform().Score)
	}
	if result.Players != 10 {
		t.Errorf("Players = %d, want the 10 tracked agents", result.Players)
	}

	if len(result.Rounds) != 2 {
		t.Fatalf("rounds = %d, want 2", len(result.Rounds))
	}
	first, second := result.Rounds[0], result.Rounds[1]
	if first.ScoreAtk != 1 || first.ScoreDef != 0 || first.Winner != rounds.WinnerAtk {
		t.Errorf("round 1 = %+v, want attacker 1-0", first)
	}
	if second.ScoreAtk != 1 || second.ScoreDef != 1 || second.Winner != rounds.WinnerDef {
		t.Errorf("round 2 = %+v, want defender 1-1", second)
	}
	// The buy-phase inference places each boundary at the buy reset, not at the
	// live timer's restart. The 2 FPS clock puts the two resets at 1.5 s and
	// 8.5 s.
	if first.Number != 1 || first.StartMs != 1_500 || first.EndMs != 8_500 {
		t.Errorf("round 1 = number %d, %d–%d ms; want 1, 1500–8500", first.Number, first.StartMs, first.EndMs)
	}
	if second.Number != 2 || second.StartMs != 8_500 || second.EndMs != 17_000 {
		t.Errorf("round 2 = number %d, %d–%d ms; want 2, 8500–17000", second.Number, second.StartMs, second.EndMs)
	}

	loaded := loadBundle(t, result.BundleDir, testMetadata())
	if warnings := replay.Validate(loaded); len(warnings) != 0 {
		t.Errorf("replay.Validate rejected the bundle's content: %v", warnings)
	}
	if len(loaded.Warnings) != 0 {
		t.Errorf("replay.Load recorded warnings: %v", loaded.Warnings)
	}
	if len(loaded.Players) != 10 {
		t.Fatalf("players = %d, want 10", len(loaded.Players))
	}
	for slot := range loaded.Players {
		if want := fmt.Sprintf("a%d", slot+1); loaded.Players[slot].Subject != want {
			t.Errorf("player %d subject = %q, want %q", slot, loaded.Players[slot].Subject, want)
		}
		if loaded.Players[slot].Slot != slot {
			t.Errorf("player %d slot = %d, want %d", slot, loaded.Players[slot].Slot, slot)
		}
	}
	if len(loaded.Rounds) != 2 {
		t.Fatalf("loaded rounds = %d, want 2", len(loaded.Rounds))
	}
	if got := loaded.Rounds[0]; got.ScoreAttackerStart != 1 || got.ScoreDefenderStart != 0 {
		t.Errorf("loaded round 1 score = %d-%d, want 1-0", got.ScoreAttackerStart, got.ScoreDefenderStart)
	}
	if got := loaded.Rounds[1]; got.ScoreAttackerStart != 1 || got.ScoreDefenderStart != 1 {
		t.Errorf("loaded round 2 score = %d-%d, want 1-1", got.ScoreAttackerStart, got.ScoreDefenderStart)
	}
	if firstWon := loaded.Rounds[0].WinningSide; firstWon == nil || *firstWon != "attacker" {
		t.Errorf("loaded round 1 winningSide = %v, want attacker", firstWon)
	}
	if secondWon := loaded.Rounds[1].WinningSide; secondWon == nil || *secondWon != "defender" {
		t.Errorf("loaded round 2 winningSide = %v, want defender", secondWon)
	}
}

// writeTestFrames writes count decodable PNG frames and returns their paths in
// playback order.
func writeTestFrames(t *testing.T, count int) []string {
	t.Helper()
	dir := t.TempDir()
	img := testFrame()
	paths := make([]string, count)
	for i := range paths {
		path := filepath.Join(dir, fmt.Sprintf("frame_%06d.png", i+1))
		file, err := os.Create(path)
		if err != nil {
			t.Fatalf("create frame: %v", err)
		}
		encodeErr := png.Encode(file, img)
		closeErr := file.Close()
		if encodeErr != nil || closeErr != nil {
			t.Fatalf("write frame %s: %v / %v", path, encodeErr, closeErr)
		}
		paths[i] = path
	}
	return paths
}

// TestRunReportsEffectiveFPS pins the rate a run reports for a caller-injected
// source: it is the pipeline's normalized Options.FPS.
func TestRunReportsEffectiveFPS(t *testing.T) {
	cases := []struct {
		name string
		fps  float64
		want float64
	}{
		{"requested", 2, 2},
		{"default", 0, DefaultFPS},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := testOptions(t, twoRoundHUD(), &scriptedDetector{fixed: testCandidates()})
			opts.FPS = tc.fps
			result, err := Run(context.Background(), opts)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if result.EffectiveFPS != tc.want {
				t.Errorf("EffectiveFPS = %v, want %v", result.EffectiveFPS, tc.want)
			}
		})
	}
}

// TestRunAppliesTheExtractedFPS is the regression test for a run whose frame
// budget lowers the rate from 2 fps to 1: the analysis clock, the round times
// and the bundle duration must all follow the extraction's EffectiveFPS.
func TestRunAppliesTheExtractedFPS(t *testing.T) {
	hud := twoRoundHUD()
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})
	opts.Source = nil
	opts.FPS = 2
	opts.EndSec = float64(len(hud))
	frames := writeTestFrames(t, len(hud))
	opts.extractFrames = func(context.Context, float64, float64, string) (*vod.Result, error) {
		return &vod.Result{Files: frames, Frames: len(frames), EffectiveFPS: 1}, nil
	}

	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.EffectiveFPS != 1 {
		t.Errorf("EffectiveFPS = %v, want the extraction's 1", result.EffectiveFPS)
	}
	if result.Stats.FrameCount != len(hud) {
		t.Errorf("FrameCount = %d, want %d", result.Stats.FrameCount, len(hud))
	}
	if len(result.Rounds) != 2 {
		t.Fatalf("rounds = %d, want 2", len(result.Rounds))
	}
	// At 1 fps the first buy reset (HUD frame 3) is at 3 s, not the 1.5 s the
	// requested 2 fps would place it at.
	if result.Rounds[0].StartMs != 3_000 {
		t.Errorf("round 1 start = %d ms, want 3000 at 1 fps", result.Rounds[0].StartMs)
	}

	loaded := loadBundle(t, result.BundleDir, testMetadata())
	if len(loaded.Rounds) != 2 || loaded.Rounds[0].StartMs != 3_000 {
		t.Errorf("bundle rounds = %+v, want two rounds starting at 3000 ms", loaded.Rounds)
	}
	// frame 34 at 1 fps is 34 s; the requested 2 fps would have made it 17 s.
	if loaded.DurationMs != 34_000 {
		t.Errorf("bundle durationMs = %d, want 34000 at 1 fps", loaded.DurationMs)
	}
}

// TestRunFailsWhenOCRReadsNothing requires a clear error rather than an empty
// bundle when no HUD field is readable: zero rounds is a failed run.
func TestRunFailsWhenOCRReadsNothing(t *testing.T) {
	hud := make([]ocrFrame, len(twoRoundHUD()))
	for i := range hud {
		hud[i] = unreadable()
	}
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})

	result, err := Run(context.Background(), opts)
	if !errors.Is(err, ErrNoRounds) {
		t.Fatalf("Run error = %v, want ErrNoRounds", err)
	}
	if result != nil {
		t.Fatalf("Run returned a result alongside an error: %+v", result)
	}
}

// TestRunContinuesAfterPartialOCRFailure keeps a run alive when a few frames
// are unreadable, and reports an outage longer than the threshold as a warning.
func TestRunContinuesAfterPartialOCRFailure(t *testing.T) {
	t.Run("short outage", func(t *testing.T) {
		hud := twoRoundHUD()
		hud[10], hud[11] = unreadable(), unreadable()
		opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})

		result, err := Run(context.Background(), opts)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(result.Rounds) != 2 {
			t.Fatalf("rounds = %d, want 2", len(result.Rounds))
		}
		if result.Stats.OCRFailures != 2 {
			t.Errorf("OCRFailures = %d, want 2", result.Stats.OCRFailures)
		}
		if containsWarning(result.Warnings, "consecutive") {
			t.Errorf("a two-frame outage should not warn: %v", result.Warnings)
		}
	})

	t.Run("long outage", func(t *testing.T) {
		hud := twoRoundHUD()
		for i := 31; i < 35; i++ {
			hud[i] = unreadable()
		}
		opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})

		result, err := Run(context.Background(), opts)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(result.Rounds) != 2 {
			t.Fatalf("rounds = %d, want 2", len(result.Rounds))
		}
		if result.Stats.OCRFailures != 4 {
			t.Errorf("OCRFailures = %d, want 4", result.Stats.OCRFailures)
		}
		if !containsWarning(result.Warnings, "4 consecutive frames") {
			t.Errorf("warnings = %v, want a four-frame outage warning", result.Warnings)
		}
	})
}

// TestRunStopsOnCancelledContext checks both an already-cancelled context and
// one cancelled while the frame source is running.
func TestRunStopsOnCancelledContext(t *testing.T) {
	t.Run("before start", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		opts := testOptions(t, twoRoundHUD(), &scriptedDetector{fixed: testCandidates()})
		if _, err := Run(ctx, opts); !errors.Is(err, context.Canceled) {
			t.Fatalf("Run error = %v, want context.Canceled", err)
		}
	})

	t.Run("during frames", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		hud := twoRoundHUD()
		opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})
		opts.Source = &scriptSource{frame: testFrame(), times: frameTimes(len(hud)), cancelAt: 5, cancel: cancel}

		result, err := Run(ctx, opts)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run error = %v, want context.Canceled", err)
		}
		if result != nil {
			t.Fatalf("Run returned a result alongside a cancellation: %+v", result)
		}
	})
}

// TestRunFailsWhenTheSourceYieldsNoFrames requires a classified no-frames
// error instead of the analysis error leaking through.
func TestRunFailsWhenTheSourceYieldsNoFrames(t *testing.T) {
	opts := testOptions(t, nil, &scriptedDetector{fixed: testCandidates()})
	opts.Source = &scriptSource{frame: testFrame()}
	opts.EndSec = 10

	if _, err := Run(context.Background(), opts); !errors.Is(err, ErrNoFrames) {
		t.Fatalf("Run error = %v, want ErrNoFrames", err)
	}
}

// TestRunCountsDetectionMisses checks the Stats counters, including a detector
// that loses the players on the last two frames.
func TestRunCountsDetectionMisses(t *testing.T) {
	hud := twoRoundHUD()
	perFrame := make([][]minimap.Candidate, len(hud))
	for i := range perFrame {
		if i < len(hud)-2 {
			perFrame[i] = testCandidates()
		}
	}
	opts := testOptions(t, hud, &scriptedDetector{perFrame: perFrame})

	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Rounds) != 2 {
		t.Fatalf("rounds = %d, want 2", len(result.Rounds))
	}
	if result.Stats.FrameCount != len(hud) {
		t.Errorf("FrameCount = %d, want %d", result.Stats.FrameCount, len(hud))
	}
	if result.Stats.OCRFailures != 0 {
		t.Errorf("OCRFailures = %d, want 0", result.Stats.OCRFailures)
	}
	if result.Stats.DetectMisses != 2 {
		t.Errorf("DetectMisses = %d, want 2", result.Stats.DetectMisses)
	}
}

// TestRunRequiresConfiguration pins the fast-fail validation that must happen
// before any extraction or OCR starts.
func TestRunRequiresConfiguration(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Options)
		want   error
	}{
		{"map name", func(o *Options) { o.MapName = " " }, ErrNoMapName},
		{"bundle directory", func(o *Options) { o.BundleDir = "" }, ErrNoBundleDir},
		{"metadata", func(o *Options) { o.Meta = nil }, ErrNoMetadata},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			opts := testOptions(t, twoRoundHUD(), &scriptedDetector{fixed: testCandidates()})
			test.mutate(&opts)
			if _, err := Run(context.Background(), opts); !errors.Is(err, test.want) {
				t.Fatalf("Run error = %v, want %v", err, test.want)
			}
		})
	}
}

// progressEvent is one Options.Progress report recorded by a test.
type progressEvent struct {
	stage string
	done  int
	total int
}

// TestRunReportsStageAndFrameProgress pins the progress contract Options
// exposes to the ingest job: one OCR and one detection report per analyzed
// frame (with the frame total the range implies) and a final write report.
func TestRunReportsStageAndFrameProgress(t *testing.T) {
	hud := twoRoundHUD()
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})
	var events []progressEvent
	opts.Progress = func(stage string, done, total int) {
		events = append(events, progressEvent{stage: stage, done: done, total: total})
	}

	if _, err := Run(context.Background(), opts); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(events) == 0 {
		t.Fatal("Run reported no progress")
	}
	for _, event := range events {
		if event.done < 0 || event.total < 0 {
			t.Fatalf("negative progress event: %+v", event)
		}
	}

	counts := map[string]int{}
	for _, event := range events {
		counts[event.stage]++
		if (event.stage == StageOCR || event.stage == StageDetect) && event.total != len(hud) {
			t.Fatalf("%s reported total %d, want %d", event.stage, event.total, len(hud))
		}
	}
	if counts[StageOCR] != len(hud) || counts[StageDetect] != len(hud) {
		t.Fatalf("OCR reports = %d, detect reports = %d, want %d each",
			counts[StageOCR], counts[StageDetect], len(hud))
	}
	if counts[StageRounds] == 0 || counts[StageWrite] == 0 {
		t.Fatalf("missing stage reports: %v", counts)
	}

	// Detection is reported after each frame's detector call, so its done
	// counter walks 1..frameCount in order.
	nextDetect := 1
	for _, event := range events {
		if event.stage != StageDetect {
			continue
		}
		if event.done != nextDetect {
			t.Fatalf("detect done = %d, want %d", event.done, nextDetect)
		}
		nextDetect++
	}

	last := events[len(events)-1]
	if last.stage != StageWrite || last.done != 1 || last.total != 1 {
		t.Fatalf("last progress event = %+v, want write 1/1", last)
	}
}

// containsWarning reports whether any warning contains fragment.
func containsWarning(warnings []string, fragment string) bool {
	for _, warning := range warnings {
		if strings.Contains(warning, fragment) {
			return true
		}
	}
	return false
}

// logicalTwoRoundHUD is the two-round broadcast at one sample per second: a
// buyer reset from 0:00 to 0:30, the 1:40 live clock, the countdown and the
// score increase. Sampling this script at 1, 2 and 4 fps is the same match read
// at three rates.
func logicalTwoRoundHUD() []ocrFrame {
	return []ocrFrame{
		good("0:00", "0", "0"),
		good("0:30", "0", "0"), good("0:30", "0", "0"),
		good("1:40", "0", "0"),
		good("0:03", "0", "0"), good("0:02", "0", "0"), good("0:01", "0", "0"), good("0:00", "0", "0"),
		good("0:00", "1", "0"), good("0:00", "1", "0"),
		good("0:30", "1", "0"), good("0:30", "1", "0"),
		good("1:40", "1", "0"),
		good("0:03", "1", "0"), good("0:02", "1", "0"), good("0:01", "1", "0"), good("0:00", "1", "0"),
		good("0:00", "1", "1"), good("0:00", "1", "1"),
	}
}

// sampleHUDAtFPS repeats each second of script fps times.
func sampleHUDAtFPS(script []ocrFrame, fps int) []ocrFrame {
	out := make([]ocrFrame, 0, len(script)*fps)
	for _, frame := range script {
		for i := 0; i < fps; i++ {
			out = append(out, frame)
		}
	}
	return out
}

// frameTimesAt is the clock for count frames sampled at fps.
func frameTimesAt(count int, fps float64) []int64 {
	times := make([]int64, count)
	for i := range times {
		times[i] = int64(math.Round(float64(i) * 1000 / fps))
	}
	return times
}

// TestPipelineMultiFPSEquivalence pins that the same logical match sampled at
// 1, 2 and 4 fps produces the same rounds: the same count, scores and winners,
// and round starts within one frame interval of each other.
func TestPipelineMultiFPSEquivalence(t *testing.T) {
	type sample struct {
		fps    float64
		result *Result
	}
	var samples []sample
	for _, fps := range []float64{1, 2, 4} {
		hud := sampleHUDAtFPS(logicalTwoRoundHUD(), int(fps))
		opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})
		opts.Source = &scriptSource{frame: testFrame(), times: frameTimesAt(len(hud), fps)}
		opts.FPS = fps
		opts.EndSec = float64(len(hud)) / fps

		result, err := Run(context.Background(), opts)
		if err != nil {
			t.Fatalf("fps %g: Run: %v", fps, err)
		}
		samples = append(samples, sample{fps: fps, result: result})
	}

	base := samples[0]
	if len(base.result.Rounds) != 2 {
		t.Fatalf("1 fps: rounds = %d, want 2", len(base.result.Rounds))
	}
	if first, second := base.result.Rounds[0], base.result.Rounds[1]; first.Winner != rounds.WinnerAtk ||
		first.ScoreAtk != 1 || first.ScoreDef != 0 ||
		second.Winner != rounds.WinnerDef || second.ScoreAtk != 1 || second.ScoreDef != 1 {
		t.Fatalf("1 fps rounds = %+v / %+v, want attacker 1-0 then defender 1-1", first, second)
	}

	for _, got := range samples[1:] {
		if len(got.result.Rounds) != len(base.result.Rounds) {
			t.Fatalf("fps %g: rounds = %d, want %d", got.fps, len(got.result.Rounds), len(base.result.Rounds))
		}
		tolerance := int64(math.Ceil(1000 / got.fps))
		for i := range base.result.Rounds {
			want, have := base.result.Rounds[i], got.result.Rounds[i]
			if have.ScoreAtk != want.ScoreAtk || have.ScoreDef != want.ScoreDef ||
				have.Winner != want.Winner {
				t.Errorf("fps %g round %d = %+v, want %+v", got.fps, i+1, have, want)
			}
			if delta := have.StartMs - want.StartMs; delta > tolerance || delta < -tolerance {
				t.Errorf("fps %g round %d start = %d ms, want %d ms within one frame (%d ms)",
					got.fps, i+1, have.StartMs, want.StartMs, tolerance)
			}
		}
	}
}
