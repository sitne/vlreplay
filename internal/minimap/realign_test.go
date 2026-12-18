package minimap

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func TestAlignmentTrackerCleanFrame(t *testing.T) {
	mapImg := syntheticMapImage(256)
	frame := syntheticFrame(900, 700)
	initial := Transform{RotK: 0, X0: 80, Y0: 100, Size: 300, Score: 0.9}
	pasteMinimap(frame, mapImg, initial.RotK, initial.Size, initial.X0, initial.Y0)

	tracker, err := NewAlignmentTracker(mapImg, initial, AlignOptions{}, AlignmentTrackerConfig{
		CheckIntervalFrames: 5,
	})
	if err != nil {
		t.Fatalf("NewAlignmentTracker: %v", err)
	}

	// Frames 1..4 are non-check frames and should fast-path AlignOK without NCC.
	blank := image.NewNRGBA(image.Rect(0, 0, 900, 700))
	for i := 1; i <= 4; i++ {
		tr, status, score, err := tracker.Evaluate(blank, false)
		if err != nil {
			t.Fatalf("frame %d Evaluate: %v", i, err)
		}
		if status != AlignOK {
			t.Fatalf("frame %d status = %v, want AlignOK (non-check frame)", i, status)
		}
		if tr != initial {
			t.Fatalf("frame %d transform = %+v, want %+v", i, tr, initial)
		}
		if score != initial.Score {
			t.Fatalf("frame %d score = %.3f, want %.3f", i, score, initial.Score)
		}
	}

	// Frame 5 triggers periodic check on a clean frame -> AlignOK with high score.
	tr, status, score, err := tracker.Evaluate(frame, false)
	if err != nil {
		t.Fatalf("frame 5 Evaluate: %v", err)
	}
	if status != AlignOK {
		t.Fatalf("frame 5 status = %v, want AlignOK", status)
	}
	if score < 0.7 {
		t.Fatalf("frame 5 score = %.3f, want >= 0.7", score)
	}
	if tr.X0 != initial.X0 || tr.Y0 != initial.Y0 || tr.Size != initial.Size || tr.RotK != initial.RotK {
		t.Fatalf("frame 5 transform = %+v, want %+v", tr, initial)
	}
	if tracker.RealignCount != 0 || tracker.NonLiveFrames != 0 {
		t.Fatalf("unexpected telemetry: RealignCount=%d NonLiveFrames=%d", tracker.RealignCount, tracker.NonLiveFrames)
	}
	if math.Abs(tracker.LastScore-score) > 1e-9 {
		t.Fatalf("LastScore = %.6f, want %.6f", tracker.LastScore, score)
	}
}

func TestAlignmentTrackerShiftedRecovery(t *testing.T) {
	mapImg := syntheticMapImage(256)
	initial := Transform{RotK: 1, X0: 80, Y0: 100, Size: 300, Score: 0.9}

	tracker, err := NewAlignmentTracker(mapImg, initial, AlignOptions{
		SearchROI: image.Rect(0, 20, 620, 620),
		SizeMin:   260,
		SizeMax:   450,
	}, AlignmentTrackerConfig{})
	if err != nil {
		t.Fatalf("NewAlignmentTracker: %v", err)
	}

	// Shift minimap by (+12, -10) and grow size by +6 within LocalSearchPadPx=24, LocalSizePadPx=16.
	wantX, wantY, wantSize := 92, 90, 306
	shifted := syntheticFrame(900, 700)
	pasteMinimap(shifted, mapImg, initial.RotK, wantSize, wantX, wantY)

	got, status, score, err := tracker.Evaluate(shifted, true)
	if err != nil {
		t.Fatalf("Evaluate(shifted): %v", err)
	}
	if status != AlignRealigned {
		t.Fatalf("status = %v, want AlignRealigned (score=%.3f)", status, score)
	}
	if score < 0.7 {
		t.Fatalf("realigned score = %.3f, want >= 0.7", score)
	}
	if math.Abs(float64(got.X0-wantX)) > 2 || math.Abs(float64(got.Y0-wantY)) > 2 {
		t.Fatalf("realigned pos = (%d, %d), want (%d, %d)", got.X0, got.Y0, wantX, wantY)
	}
	if math.Abs(float64(got.Size-wantSize)) > 2 {
		t.Fatalf("realigned size = %d, want %d", got.Size, wantSize)
	}
	if tracker.RealignCount != 1 {
		t.Fatalf("RealignCount = %d, want 1", tracker.RealignCount)
	}
	if tracker.NonLiveFrames != 0 {
		t.Fatalf("NonLiveFrames = %d, want 0", tracker.NonLiveFrames)
	}

	// Subsequent check on the same shifted frame should now pass as AlignOK.
	_, status2, score2, err := tracker.Evaluate(shifted, true)
	if err != nil {
		t.Fatalf("second Evaluate(shifted): %v", err)
	}
	if status2 != AlignOK {
		t.Fatalf("second status = %v, want AlignOK (score=%.3f)", status2, score2)
	}
	if tracker.RealignCount != 1 {
		t.Fatalf("RealignCount after OK = %d, want 1", tracker.RealignCount)
	}
}

func TestAlignmentTrackerBlankAndNonLive(t *testing.T) {
	mapImg := syntheticMapImage(256)
	initial := Transform{RotK: 0, X0: 80, Y0: 100, Size: 300, Score: 0.9}

	tracker, err := NewAlignmentTracker(mapImg, initial, AlignOptions{}, AlignmentTrackerConfig{
		CheckIntervalFrames: 1,
		MinLiveScore:        0.35,
		RealignThreshold:    0.45,
		MaxConsecutiveLow:   3,
	})
	if err != nil {
		t.Fatalf("NewAlignmentTracker: %v", err)
	}

	// Blank solid-color frame (timeout/transition) -> score ~0 < MinLiveScore*0.6 -> immediate AlignNonLive.
	blank := image.NewNRGBA(image.Rect(0, 0, 900, 700))
	for y := 0; y < 700; y++ {
		for x := 0; x < 900; x++ {
			blank.SetNRGBA(x, y, color.NRGBA{R: 15, G: 18, B: 22, A: 255})
		}
	}

	tr, status, score, err := tracker.Evaluate(blank, false)
	if err != nil {
		t.Fatalf("Evaluate(blank): %v", err)
	}
	if status != AlignNonLive {
		t.Fatalf("blank status = %v, want AlignNonLive (score=%.3f)", status, score)
	}
	if tr.X0 != initial.X0 || tr.Y0 != initial.Y0 || tr.Size != initial.Size {
		t.Fatalf("transform changed on non-live frame: got %+v, want %+v", tr, initial)
	}
	if tracker.NonLiveFrames != 1 {
		t.Fatalf("NonLiveFrames = %d, want 1", tracker.NonLiveFrames)
	}
	if tracker.RealignCount != 0 {
		t.Fatalf("RealignCount = %d, want 0", tracker.RealignCount)
	}
}

func TestAlignmentTrackerConsecutiveLowAndTelemetry(t *testing.T) {
	mapImg := syntheticMapImage(256)
	initial := Transform{RotK: 0, X0: 80, Y0: 100, Size: 300, Score: 0.9}

	// Create a partially occluded frame whose NCC sits between MinLiveScore*0.6 and MinLiveScore
	// by keeping the top-third of the minimap and blanking the rest.
	occluded := syntheticFrame(900, 700)
	pasteMinimap(occluded, mapImg, initial.RotK, initial.Size, initial.X0, initial.Y0)
	for y := initial.Y0 + initial.Size/3; y < initial.Y0+initial.Size; y++ {
		for x := initial.X0; x < initial.X0+initial.Size; x++ {
			occluded.SetNRGBA(x, y, color.NRGBA{R: 20, G: 20, B: 20, A: 255})
		}
	}

	// Measure the occluded score with a probe tracker so we can set exact thresholds around it.
	probe, err := NewAlignmentTracker(mapImg, initial, AlignOptions{}, AlignmentTrackerConfig{CheckIntervalFrames: 1})
	if err != nil {
		t.Fatalf("probe NewAlignmentTracker: %v", err)
	}
	occScore := probe.scoreCurrent(occluded)
	if occScore <= 0.1 || occScore >= 0.9 {
		t.Fatalf("unexpected occluded probe score %.3f; need an intermediate score", occScore)
	}

	// Configure MinLiveScore slightly above occScore so occScore is in [MinLiveScore*0.6, MinLiveScore).
	minLive := occScore + 0.05
	realignThresh := minLive + 0.10
	tracker, err := NewAlignmentTracker(mapImg, initial, AlignOptions{}, AlignmentTrackerConfig{
		CheckIntervalFrames: 1,
		MinLiveScore:        minLive,
		RealignThreshold:    realignThresh,
		MaxConsecutiveLow:   3,
		LocalSearchPadPx:    8,
		LocalSizePadPx:      4,
	})
	if err != nil {
		t.Fatalf("NewAlignmentTracker: %v", err)
	}

	// First two checks: below MinLiveScore but >= MinLiveScore*0.6 -> AlignDrifted.
	for i := 1; i <= 2; i++ {
		_, status, _, err := tracker.Evaluate(occluded, false)
		if err != nil {
			t.Fatalf("occluded check %d: %v", i, err)
		}
		if status != AlignDrifted {
			t.Fatalf("occluded check %d status = %v, want AlignDrifted (score=%.3f, minLive=%.3f)", i, status, tracker.LastScore, minLive)
		}
		if tracker.NonLiveFrames != 0 {
			t.Fatalf("occluded check %d NonLiveFrames = %d, want 0", i, tracker.NonLiveFrames)
		}
	}

	// Third consecutive low check hits MaxConsecutiveLow -> AlignNonLive.
	_, status, _, err := tracker.Evaluate(occluded, false)
	if err != nil {
		t.Fatalf("occluded check 3: %v", err)
	}
	if status != AlignNonLive {
		t.Fatalf("occluded check 3 status = %v, want AlignNonLive", status)
	}
	if tracker.NonLiveFrames != 1 {
		t.Fatalf("NonLiveFrames = %d, want 1", tracker.NonLiveFrames)
	}

	// Clean shifted frame recovers via AlignRealigned and resets consecutive low counter.
	shifted := syntheticFrame(900, 700)
	pasteMinimap(shifted, mapImg, initial.RotK, initial.Size, initial.X0+6, initial.Y0-4)
	_, status, score, err := tracker.Evaluate(shifted, false)
	if err != nil {
		t.Fatalf("shifted recovery: %v", err)
	}
	if status != AlignRealigned {
		t.Fatalf("shifted status = %v, want AlignRealigned (score=%.3f)", status, score)
	}
	if tracker.RealignCount != 1 || tracker.NonLiveFrames != 1 {
		t.Fatalf("telemetry = (RealignCount=%d, NonLiveFrames=%d), want (1, 1)", tracker.RealignCount, tracker.NonLiveFrames)
	}
	if math.Abs(tracker.LastScore-score) > 1e-9 {
		t.Fatalf("LastScore = %.6f, want %.6f", tracker.LastScore, score)
	}

	// One occluded check after recovery should be AlignDrifted again (counter was reset).
	_, status, _, err = tracker.Evaluate(occluded, false)
	if err != nil {
		t.Fatalf("post-recovery occluded: %v", err)
	}
	if status != AlignDrifted {
		t.Fatalf("post-recovery occluded status = %v, want AlignDrifted", status)
	}
}

func TestNewAlignmentTrackerValidation(t *testing.T) {
	validMap := syntheticMapImage(64)
	validTr := Transform{RotK: 0, X0: 10, Y0: 10, Size: 64}

	if _, err := NewAlignmentTracker(nil, validTr, AlignOptions{}, AlignmentTrackerConfig{}); err == nil {
		t.Fatal("expected error for nil map")
	}
	nonSquare := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	if _, err := NewAlignmentTracker(nonSquare, validTr, AlignOptions{}, AlignmentTrackerConfig{}); err == nil {
		t.Fatal("expected error for non-square map")
	}
	if _, err := NewAlignmentTracker(validMap, Transform{Size: 0}, AlignOptions{}, AlignmentTrackerConfig{}); err == nil {
		t.Fatal("expected error for zero-size transform")
	}

	tracker, err := NewAlignmentTracker(validMap, validTr, AlignOptions{}, AlignmentTrackerConfig{})
	if err != nil {
		t.Fatalf("valid NewAlignmentTracker: %v", err)
	}
	if _, _, _, err := tracker.Evaluate(nil, true); err == nil {
		t.Fatal("expected error for nil frame")
	}
}
