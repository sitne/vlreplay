package vodanalyze

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/minimap"
	"github.com/sitne/vlreplay/internal/replay"
)

// testUVPerCm is the standard VALORANT minimap scale, so the physical gates in
// tests match a real map asset.
const testUVPerCm = 8e-5

// testTrackingMap is the map asset the tracker and roster tests resolve their
// cm envelopes against.
func testTrackingMap() *assets.MapAsset {
	return &assets.MapAsset{
		MapURL:       "ascent",
		DisplayName:  "Ascent",
		XMultiplier:  testUVPerCm,
		YMultiplier:  -testUVPerCm,
		XScalarToAdd: 0.5,
		YScalarToAdd: 0.5,
	}
}

// testTMs is one frame's timestamp in milliseconds at fps.
func testTMs(frame int, fps float64) int64 {
	return int64(math.Round(float64(frame) * 1000 / fps))
}

// trackerGatePx is the tracker's physical association gate in frame pixels.
func trackerGatePx(fps float64, size int) float64 {
	spec := replay.DefaultMobilitySpec()
	return (spec.BaseSpeedCmPerSec.KnifeRun/fps + spec.TrackerMarginCm) * testUVPerCm * float64(size)
}

// stepPx converts a world distance in centimetres to frame pixels.
func stepPx(cm float64, size int) float64 { return cm * testUVPerCm * float64(size) }

// testFrame returns a small non-uniform frame for tests that only need a
// decodable image.
func testFrame(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x*17 + y*31) % 256),
				G: uint8((x*7 + y*13) % 256),
				B: uint8((x*3 + y*11) % 256),
				A: 255,
			})
		}
	}
	return img
}

type sliceSource struct {
	frames []SourceFrame
	err    error
}

func (s *sliceSource) Frames(ctx context.Context, yield func(SourceFrame) error) error {
	for _, frame := range s.frames {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := yield(frame); err != nil {
			return err
		}
	}
	return s.err
}

type sequenceDetector struct {
	frames [][]minimap.Candidate
	calls  int
	err    error
}

func (d *sequenceDetector) Detect(image.Image, image.Rectangle) ([]minimap.Candidate, error) {
	if d.err != nil {
		return nil, d.err
	}
	if d.calls >= len(d.frames) {
		d.calls++
		return nil, nil
	}
	out := d.frames[d.calls]
	d.calls++
	return out, nil
}

func testOptions(source FrameSource, detector minimap.Detector) Options {
	return Options{
		Source:    source,
		Detector:  detector,
		Transform: minimap.Transform{X0: 100, Y0: 50, Size: 400, Score: 0.75},
		MapName:   "ascent",
		StartSec:  0,
		EndSec:    10,
		FPS:       2,
		Tracking:  TrackingOptions{MaxAge: 3},
	}
}

func detectOne(agent, role string, x, y float64) []minimap.Candidate {
	return []minimap.Candidate{{
		Agent:      agent,
		Role:       role,
		PX:         x,
		PY:         y,
		AgentScore: 0.9,
		RingScore:  0.2,
	}}
}

func TestAnalyzeKeepsIDsAlongKnownTrajectories(t *testing.T) {
	frames := make([]SourceFrame, 6)
	detections := make([][]minimap.Candidate, 6)
	for i := range frames {
		frames[i] = SourceFrame{TMs: int64(i) * 500, Image: testFrame(16, 16)}
		detections[i] = []minimap.Candidate{
			{Agent: "jett", Role: minimap.RoleAttack, PX: 100 + 10*float64(i), PY: 50, AgentScore: 0.9},
			{Agent: "omen", Role: minimap.RoleDefense, PX: 300, PY: 300 - 5*float64(i), AgentScore: 0.8},
		}
	}
	analysis, err := Analyze(context.Background(), testOptions(
		&sliceSource{frames: frames},
		&sequenceDetector{frames: detections},
	))
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(analysis.Frames) != len(frames) {
		t.Fatalf("frames = %d, want %d", len(analysis.Frames), len(frames))
	}
	for i, frame := range analysis.Frames {
		if len(frame.Agents) != 2 {
			t.Fatalf("frame %d agents = %d, want 2", i, len(frame.Agents))
		}
		if frame.Agents[0].ID != "a1" || frame.Agents[1].ID != "a2" {
			t.Fatalf("frame %d IDs = %q,%q, want a1,a2", i, frame.Agents[0].ID, frame.Agents[1].ID)
		}
		if frame.Agents[0].Agent != "jett" || frame.Agents[0].Role != minimap.RoleAttack {
			t.Fatalf("frame %d first agent = %+v", i, frame.Agents[0])
		}
		if frame.Agents[1].Agent != "omen" || frame.Agents[1].Role != minimap.RoleDefense {
			t.Fatalf("frame %d second agent = %+v", i, frame.Agents[1])
		}
	}
	if got, want := analysis.Frames[5].Agents[0].X, 0.125; got != want {
		t.Errorf("last jett x = %v, want %v", got, want)
	}
	if got, want := analysis.Frames[5].Agents[1].Y, 0.5625; got != want {
		t.Errorf("last omen y = %v, want %v", got, want)
	}
	if got, want := analysis.Frames[0].Agents[0].X, 0.0; got != want {
		t.Errorf("first jett x = %v, want %v", got, want)
	}
	if got, want := analysis.Frames[0].Agents[0].Score, 0.9; got != want {
		t.Errorf("first jett score = %v, want %v", got, want)
	}
}

func TestAnalyzeRetiresIDsAfterTheGap(t *testing.T) {
	frames := make([]SourceFrame, 6)
	detections := make([][]minimap.Candidate, 6)
	for i := range frames {
		frames[i] = SourceFrame{TMs: int64(i) * 500, Image: testFrame(8, 8)}
	}
	detections[0] = detectOne("jett", minimap.RoleAttack, 100, 100)
	detections[1] = detectOne("jett", minimap.RoleAttack, 102, 100)
	detections[5] = detectOne("jett", minimap.RoleAttack, 110, 100)

	opts := testOptions(
		&sliceSource{frames: frames},
		&sequenceDetector{frames: detections},
	)
	// The roster merge would treat a1 and a2 as one player; this test is about
	// the tracker's ID lifecycle, so turn the bound off.
	opts.MaxRoster = -1
	analysis, err := Analyze(context.Background(), opts)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if got := analysis.Frames[1].Agents[0].ID; got != "a1" {
		t.Fatalf("frame 1 ID = %q, want a1", got)
	}
	if len(analysis.Frames[3].Agents) != 0 {
		t.Fatalf("frame 3 agents = %+v, want none", analysis.Frames[3].Agents)
	}
	if got := analysis.Frames[5].Agents[0].ID; got != "a2" {
		t.Fatalf("frame 5 ID = %q, want a2 after a 4-frame gap", got)
	}
}

func TestAnalyzeKeepsIDAcrossShortGap(t *testing.T) {
	frames := []SourceFrame{
		{TMs: 0, Image: testFrame(8, 8)},
		{TMs: 500, Image: testFrame(8, 8)},
		{TMs: 1000, Image: testFrame(8, 8)},
	}
	detections := [][]minimap.Candidate{
		detectOne("jett", minimap.RoleAttack, 100, 100),
		nil,
		detectOne("jett", minimap.RoleAttack, 103, 100),
	}
	analysis, err := Analyze(context.Background(), testOptions(
		&sliceSource{frames: frames},
		&sequenceDetector{frames: detections},
	))
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if got := analysis.Frames[2].Agents[0].ID; got != "a1" {
		t.Fatalf("frame 2 ID = %q, want a1 across a one-frame gap", got)
	}
}

// TestUVPerCmFallsBackThroughMapAssetMultipliers pins the scale derivation:
// the X multiplier first, then Y, then the standard minimap scale.
func TestUVPerCmFallsBackThroughMapAssetMultipliers(t *testing.T) {
	cases := []struct {
		name  string
		asset *assets.MapAsset
		want  float64
	}{
		{"x multiplier", &assets.MapAsset{XMultiplier: 7.8e-5, YMultiplier: -7.9e-5}, 7.8e-5},
		{"y fallback", &assets.MapAsset{XMultiplier: 0, YMultiplier: -9e-5}, 9e-5},
		{"no multipliers", &assets.MapAsset{}, fallbackUVPerCm},
		{"no asset", nil, fallbackUVPerCm},
	}
	for _, tc := range cases {
		if got := uvPerCmForMap(tc.asset); math.Abs(got-tc.want) > 1e-12 {
			t.Errorf("%s: uvPerCm = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestTrackingDefaultsFollowTheClock pins the frame-count defaults: a track
// lives 5 seconds and the alignment search lasts 5 minutes at any rate.
func TestTrackingDefaultsFollowTheClock(t *testing.T) {
	for _, fps := range []float64{1, 2, 4} {
		if got, want := defaultMaxAgeFrames(fps), int(math.Ceil(5*fps)); got != want {
			t.Errorf("fps %v: max age = %d frames, want %d", fps, got, want)
		}
		if got, want := defaultAlignSkipFrames(fps), int(math.Ceil(300*fps)); got != want {
			t.Errorf("fps %v: align skip = %d frames, want %d", fps, got, want)
		}
		if got, want := denseAlignFrames(fps), int(math.Ceil(30*fps)); got != want {
			t.Errorf("fps %v: dense align = %d frames, want %d", fps, got, want)
		}
		if got, want := newTracker(TrackingOptions{}, fps, nil).maxAge, int(math.Ceil(5*fps)); got != want {
			t.Errorf("fps %v: tracker max age = %d frames, want %d", fps, got, want)
		}
	}
	tracking, err := normalizeTracking(TrackingOptions{}, 4)
	if err != nil {
		t.Fatalf("normalizeTracking: %v", err)
	}
	if tracking.MaxAge != 20 {
		t.Fatalf("normalized max age = %d, want 20 at 4 fps", tracking.MaxAge)
	}
	if tracking.MaxDistanceFraction != 0 {
		t.Fatalf("default distance fraction = %v, want the physical gate", tracking.MaxDistanceFraction)
	}
}

func TestAnalyzeClampsFPS(t *testing.T) {
	cases := []struct {
		in   float64
		want float64
	}{
		{0, 2},
		{-3, 2},
		{math.NaN(), 2},
		{math.Inf(1), 2},
		{0.4, 1},
		{2.5, 2.5},
		{99, 5},
	}
	for _, tc := range cases {
		opts := testOptions(
			&sliceSource{frames: []SourceFrame{{TMs: 0, Image: testFrame(8, 8)}}},
			&sequenceDetector{frames: [][]minimap.Candidate{nil}},
		)
		opts.FPS = tc.in
		analysis, err := Analyze(context.Background(), opts)
		if err != nil {
			t.Fatalf("FPS %v: %v", tc.in, err)
		}
		if analysis.FPS != tc.want {
			t.Errorf("FPS %v -> %v, want %v", tc.in, analysis.FPS, tc.want)
		}
	}
}

func TestAnalyzeValidatesOptions(t *testing.T) {
	source := &sliceSource{frames: []SourceFrame{{TMs: 0, Image: testFrame(8, 8)}}}
	valid := testOptions(source, &sequenceDetector{frames: [][]minimap.Candidate{nil}})

	tests := []struct {
		name   string
		mutate func(*Options)
		want   error
	}{
		{"missing map", func(o *Options) { o.MapName = "  " }, ErrInvalidMap},
		{"negative start", func(o *Options) { o.StartSec = -1 }, ErrInvalidRange},
		{"empty range", func(o *Options) { o.EndSec = o.StartSec }, ErrInvalidRange},
		{"non-finite end", func(o *Options) { o.EndSec = math.Inf(1) }, ErrInvalidRange},
		{"range too long", func(o *Options) { o.Source = nil; o.URL = "https://example.com/vod"; o.EndSec = MaxRangeSeconds + 1 }, ErrRangeTooLong},
		{"missing URL", func(o *Options) { o.Source = nil; o.URL = "" }, ErrMissingURL},
		{"missing transform", func(o *Options) { o.Transform = minimap.Transform{} }, ErrMissingTransform},
		{"negative max age", func(o *Options) { o.Tracking.MaxAge = -1 }, ErrInvalidTracking},
		{"negative max IDs", func(o *Options) { o.Tracking.MaxIDs = -1 }, ErrInvalidTracking},
		{"bad distance", func(o *Options) { o.Tracking.MaxDistanceFraction = 1.5 }, ErrInvalidTracking},
		{"NaN distance", func(o *Options) { o.Tracking.MaxDistanceFraction = math.NaN() }, ErrInvalidTracking},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := valid
			source := &sliceSource{frames: []SourceFrame{{TMs: 0, Image: testFrame(8, 8)}}}
			opts.Source = source
			tc.mutate(&opts)
			_, err := Analyze(context.Background(), opts)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("Analyze: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}

	opts := valid
	opts.Source = &sliceSource{frames: []SourceFrame{{TMs: 0, Image: testFrame(8, 8)}}}
	opts.Pad = -1
	if _, err := Analyze(context.Background(), opts); err == nil {
		t.Fatal("negative pad succeeded")
	}
}

func TestAnalyzeRequiresARealFrameSource(t *testing.T) {
	opts := Options{
		Source:    &sliceSource{},
		Detector:  &sequenceDetector{},
		Transform: minimap.Transform{Size: 400},
		MapName:   "ascent",
		StartSec:  0,
		EndSec:    10,
	}
	if _, err := Analyze(context.Background(), opts); !errors.Is(err, ErrNoFrames) {
		t.Fatalf("err = %v, want ErrNoFrames", err)
	}
}

func TestAnalyzeRejectsEmptyFrames(t *testing.T) {
	opts := testOptions(
		&sliceSource{frames: []SourceFrame{{TMs: 0, Image: nil}}},
		&sequenceDetector{frames: [][]minimap.Candidate{nil}},
	)
	if _, err := Analyze(context.Background(), opts); !errors.Is(err, ErrEmptyFrame) {
		t.Fatalf("nil image: err = %v, want ErrEmptyFrame", err)
	}

	opts = testOptions(
		&sliceSource{frames: []SourceFrame{{TMs: 0, Image: image.NewNRGBA(image.Rect(0, 0, 0, 0))}}},
		&sequenceDetector{frames: [][]minimap.Candidate{nil}},
	)
	if _, err := Analyze(context.Background(), opts); !errors.Is(err, ErrEmptyFrame) {
		t.Fatalf("zero image: err = %v, want ErrEmptyFrame", err)
	}
}

func TestAnalyzeKeepsFramesWithZeroDetections(t *testing.T) {
	frames := []SourceFrame{
		{TMs: 0, Image: testFrame(8, 8)},
		{TMs: 500, Image: testFrame(8, 8)},
	}
	analysis, err := Analyze(context.Background(), testOptions(
		&sliceSource{frames: frames},
		&sequenceDetector{},
	))
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(analysis.Frames) != 2 {
		t.Fatalf("frames = %d, want 2", len(analysis.Frames))
	}
	for i, frame := range analysis.Frames {
		if frame.Agents == nil {
			t.Fatalf("frame %d agents is nil, want an empty slice", i)
		}
		if len(frame.Agents) != 0 {
			t.Fatalf("frame %d agents = %+v, want none", i, frame.Agents)
		}
	}
	path := filepath.Join(t.TempDir(), "zero.json")
	if err := analysis.WriteJSON(path); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(raw), `"agents": []`) {
		t.Fatalf("JSON does not encode empty agents as []: %s", raw)
	}
}

func TestAnalyzeHonoursCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	opts := testOptions(
		&sliceSource{frames: []SourceFrame{{TMs: 0, Image: testFrame(8, 8)}}},
		&sequenceDetector{},
	)
	if _, err := Analyze(ctx, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled: err = %v, want context.Canceled", err)
	}

	ctx, cancel = context.WithCancel(context.Background())
	source := &cancellingSource{cancel: cancel}
	opts.Source = source
	if _, err := Analyze(ctx, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("mid-analysis: err = %v, want context.Canceled", err)
	}
}

type cancellingSource struct {
	cancel context.CancelFunc
}

func (s *cancellingSource) Frames(ctx context.Context, yield func(SourceFrame) error) error {
	if err := yield(SourceFrame{TMs: 0, Image: testFrame(8, 8)}); err != nil {
		return err
	}
	s.cancel()
	return ctx.Err()
}

func TestAnalyzePropagatesSourceAndDetectorErrors(t *testing.T) {
	sourceErr := errors.New("source exploded")
	opts := testOptions(&sliceSource{err: sourceErr}, &sequenceDetector{})
	opts.Source = &sliceSource{frames: []SourceFrame{{TMs: 0, Image: testFrame(8, 8)}}, err: sourceErr}
	if _, err := Analyze(context.Background(), opts); !errors.Is(err, sourceErr) {
		t.Fatalf("source err = %v, want %v", err, sourceErr)
	}

	detectorErr := errors.New("detector exploded")
	opts = testOptions(
		&sliceSource{frames: []SourceFrame{{TMs: 0, Image: testFrame(8, 8)}}},
		&sequenceDetector{err: detectorErr},
	)
	if _, err := Analyze(context.Background(), opts); !errors.Is(err, detectorErr) {
		t.Fatalf("detector err = %v, want %v", err, detectorErr)
	}
}

// testAgentIcon returns a small, aperiodic icon. Aperiodicity keeps the
// classical detector's NCC template from producing duplicate peaks.
func testAgentIcon(pattern int) image.Image {
	const size = 32
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	palette := []color.NRGBA{
		{R: 30, G: 60, B: 200, A: 255},
		{R: 210, G: 130, B: 20, A: 255},
		{R: 50, G: 190, B: 120, A: 255},
		{R: 180, G: 50, B: 180, A: 255},
	}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			h := uint32(pattern+1)*374761393 + uint32(x/4)*668265263 + uint32(y/4)*2147483647
			h = (h ^ (h >> 13)) * 1274126177
			h ^= h >> 16
			img.SetNRGBA(x, y, palette[h%uint32(len(palette))])
		}
	}
	return img
}

func defaultDetectorOptions(source FrameSource, align func(image.Image) (minimap.Transform, error)) Options {
	return Options{
		Source:        source,
		MapName:       "ascent",
		StartSec:      0,
		EndSec:        10,
		FPS:           2,
		MapImage:      testFrame(32, 32),
		AgentIcons:    map[string]image.Image{"jett": testAgentIcon(0)},
		AttackAgents:  []string{"jett"},
		MinAlignScore: 0.5,
		align:         align,
	}
}

func TestAnalyzeBuildsTheDefaultDetectorFromTheFirstFrame(t *testing.T) {
	transform := minimap.Transform{X0: 20, Y0: 20, Size: 400, Score: 0.8}
	opts := defaultDetectorOptions(
		&sliceSource{frames: []SourceFrame{{TMs: 0, Image: testFrame(600, 600)}}},
		func(image.Image) (minimap.Transform, error) { return transform, nil },
	)
	analysis, err := Analyze(context.Background(), opts)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if got, want := analysis.Transform, (Transform{RotK: 0, X0: 20, Y0: 20, Size: 400, Score: 0.8}); got != want {
		t.Fatalf("transform = %+v, want %+v", got, want)
	}
	if len(analysis.Frames) != 1 {
		t.Fatalf("frames = %d, want 1", len(analysis.Frames))
	}
}

func TestAnalyzeRejectsLowAlignmentScores(t *testing.T) {
	opts := defaultDetectorOptions(
		&sliceSource{frames: []SourceFrame{{TMs: 0, Image: testFrame(600, 600)}}},
		func(image.Image) (minimap.Transform, error) {
			return minimap.Transform{Size: 400, Score: 0.1}, nil
		},
	)
	if _, err := Analyze(context.Background(), opts); !errors.Is(err, ErrAlignment) {
		t.Fatalf("err = %v, want ErrAlignment", err)
	}
}

// alignmentSequence returns an align seam that reports the given scores in
// order and repeats the last one. A negative score means the frame cannot be
// aligned at all (the broadcast is still flying over the map).
func alignmentSequence(scores ...float64) func(image.Image) (minimap.Transform, error) {
	calls := 0
	return func(image.Image) (minimap.Transform, error) {
		index := calls
		if index >= len(scores) {
			index = len(scores) - 1
		}
		calls++
		if scores[index] < 0 {
			return minimap.Transform{}, errors.New("no minimap in this frame")
		}
		return minimap.Transform{X0: 20, Y0: 20, Size: 400, Score: scores[index]}, nil
	}
}

// analysisFrames builds a source of n identical decodable frames.
func analysisFrames(n int) *sliceSource {
	frames := make([]SourceFrame, n)
	for i := range frames {
		frames[i] = SourceFrame{TMs: int64(i) * 500, Image: testFrame(600, 600)}
	}
	return &sliceSource{frames: frames}
}

// TestAnalyzeSkipsLeadingFramesThatFailToAlign pins the real-VOD case: a
// VLR.gg ?t= clip starts during the broadcast's fly-through, so the first
// frames have no minimap. Those frames are skipped and the analysis continues
// with the first frame that aligns.
func TestAnalyzeSkipsLeadingFramesThatFailToAlign(t *testing.T) {
	opts := defaultDetectorOptions(analysisFrames(8), alignmentSequence(-1, -1, -1, 0.8))
	analysis, err := Analyze(context.Background(), opts)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(analysis.Frames) != 5 {
		t.Fatalf("frames = %d, want the 5 frames after the 3 skipped ones", len(analysis.Frames))
	}
	if got, want := analysis.Frames[0].TMs, int64(1500); got != want {
		t.Errorf("first analyzed frame = %d ms, want %d ms (the 4th frame)", got, want)
	}
	if analysis.Transform.Size != 400 || analysis.Transform.Y0 != 20 {
		t.Errorf("transform = %+v, want the adopted alignment", analysis.Transform)
	}
}

// TestAnalyzeFindsMinimapAfterLongPreGame covers a match's first map that opens
// with a pre-game segment longer than the old 30-second window. Alignment
// probes are dense for the first 30 seconds, then every couple of seconds; the
// analysis starts on the first frame that actually aligns.
func TestAnalyzeFindsMinimapAfterLongPreGame(t *testing.T) {
	const failedProbes = 70
	probes := 0
	align := func(image.Image) (minimap.Transform, error) {
		probes++
		if probes <= failedProbes {
			return minimap.Transform{}, errors.New("no minimap yet")
		}
		return minimap.Transform{X0: 20, Y0: 20, Size: 400, Score: 0.8}, nil
	}
	opts := defaultDetectorOptions(analysisFrames(160), align)
	analysis, err := Analyze(context.Background(), opts)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	// Probes 1..60 are frames 1..60; probe 61 is frame 61 (index 60) and each
	// later probe is 4 frames (2 s) apart. Probe 71 is frame index 100, i.e. 50 s.
	if probes != failedProbes+1 {
		t.Errorf("alignment probes = %d, want %d", probes, failedProbes+1)
	}
	if got := analysis.Frames[0].TMs; got != 50_000 {
		t.Errorf("first analyzed frame = %d ms, want 50000 ms", got)
	}
}

// TestAnalyzeAdoptsTheBestAlignmentInTheSkippedWindow checks that a weak (but
// accepted) alignment does not win just because it came first: the whole
// leading window is searched and its highest score is used.
func TestAnalyzeAdoptsTheBestAlignmentInTheSkippedWindow(t *testing.T) {
	opts := defaultDetectorOptions(analysisFrames(6), alignmentSequence(0.33, 0.31, 0.40, 0.20, 0.20, 0.20))
	opts.MinAlignScore = 0.30
	opts.AlignSkipFrames = 3
	analysis, err := Analyze(context.Background(), opts)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if got := analysis.Transform.Score; math.Abs(got-0.40) > 1e-9 {
		t.Errorf("transform score = %v, want the best of the window (0.40)", got)
	}
	if len(analysis.Frames) != 3 {
		t.Fatalf("frames = %d, want the 3 frames after the window", len(analysis.Frames))
	}
	if got, want := analysis.Frames[0].TMs, int64(1500); got != want {
		t.Errorf("first analyzed frame = %d ms, want %d ms", got, want)
	}
}

// TestAnalyzeFailsWhenNoLeadingFrameAligns is the other half of the retry
// contract: when the whole window misses, the analysis still fails instead of
// emitting frames it cannot place on the map.
func TestAnalyzeFailsWhenNoLeadingFrameAligns(t *testing.T) {
	opts := defaultDetectorOptions(analysisFrames(8), alignmentSequence(-1))
	opts.AlignSkipFrames = 2
	_, err := Analyze(context.Background(), opts)
	if !errors.Is(err, ErrAlignment) {
		t.Fatalf("err = %v, want ErrAlignment", err)
	}
	if !strings.Contains(err.Error(), "first 3") {
		t.Errorf("err = %v, want it to report the 3 frames it tried", err)
	}
}

// TestAnalyzeReportsAlignmentWhenTheSourceEndsInsideTheWindow checks that a
// range shorter than the alignment window fails as an alignment failure, not
// as an empty range: the two have different fixes.
func TestAnalyzeReportsAlignmentWhenTheSourceEndsInsideTheWindow(t *testing.T) {
	opts := defaultDetectorOptions(analysisFrames(3), alignmentSequence(-1))
	_, err := Analyze(context.Background(), opts)
	if !errors.Is(err, ErrAlignment) {
		t.Fatalf("err = %v, want ErrAlignment", err)
	}
}

// TestAnalyzeAlignSkipFramesCanBeDisabled keeps the strict mode available: a
// negative AlignSkipFrames aligns on the first frame only.
func TestAnalyzeAlignSkipFramesCanBeDisabled(t *testing.T) {
	opts := defaultDetectorOptions(analysisFrames(4), alignmentSequence(-1, 0.8))
	opts.AlignSkipFrames = -1
	if _, err := Analyze(context.Background(), opts); !errors.Is(err, ErrAlignment) {
		t.Fatalf("err = %v, want ErrAlignment on the first frame", err)
	}
}

func TestAnalyzeRejectsInvalidDefaultDetectorOptions(t *testing.T) {
	source := &sliceSource{frames: []SourceFrame{{TMs: 0, Image: testFrame(8, 8)}}}
	opts := defaultDetectorOptions(source, func(image.Image) (minimap.Transform, error) {
		return minimap.Transform{Size: 400, Score: 0.8}, nil
	})
	opts.AgentIcons = nil
	opts.Store = nil
	if _, err := Analyze(context.Background(), opts); !errors.Is(err, ErrNoAgentIcons) {
		t.Fatalf("missing icons: err = %v, want ErrNoAgentIcons", err)
	}

	opts = defaultDetectorOptions(source, func(image.Image) (minimap.Transform, error) {
		return minimap.Transform{Size: 400, Score: 0.8}, nil
	})
	opts.AttackAgents = nil
	opts.DefenseAgents = nil
	if _, err := Analyze(context.Background(), opts); !errors.Is(err, ErrNoAgents) {
		t.Fatalf("missing agents: err = %v, want ErrNoAgents", err)
	}
}

func TestAnalysisJSONContract(t *testing.T) {
	detector := &sequenceDetector{frames: [][]minimap.Candidate{
		{{Agent: "jett", Role: "atk", PX: 140.123456, PY: 130.00004, AgentScore: 0.87654}},
		{{Agent: "jett", Role: "atk", PX: 141.23456, PY: 130.00004, AgentScore: 0.87654}},
	}}
	opts := testOptions(
		&sliceSource{frames: []SourceFrame{
			{TMs: 0, Image: testFrame(8, 8)},
			{TMs: 500, Image: testFrame(8, 8)},
		}},
		detector,
	)
	opts.Transform = minimap.Transform{X0: 100, Y0: 50, Size: 400, Score: 0.75}
	analysis, err := Analyze(context.Background(), opts)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	path := filepath.Join(t.TempDir(), "nested", "analysis.json")
	if err := analysis.WriteJSON(path); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	want := `{
  "mapName": "ascent",
  "fps": 2,
  "transform": {
    "rotK": 0,
    "x0": 100,
    "y0": 50,
    "size": 400,
    "score": 0.75
  },
  "frames": [
    {
      "tMs": 0,
      "agents": [
        {
          "id": "a1",
          "agent": "jett",
          "role": "atk",
          "x": 0.1003,
          "y": 0.2,
          "score": 0.8765
        }
      ]
    },
    {
      "tMs": 500,
      "agents": [
        {
          "id": "a1",
          "agent": "jett",
          "role": "atk",
          "x": 0.1031,
          "y": 0.2,
          "score": 0.8765
        }
      ]
    }
  ]
}
`
	if got := string(raw); got != want {
		t.Fatalf("JSON mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestWriteJSONReplacesTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "analysis.json")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	analysis := &Analysis{MapName: "ascent", FPS: 2, Frames: []Frame{}}
	if err := analysis.WriteJSON(path); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "old") || !strings.Contains(string(raw), `"frames": []`) {
		t.Fatalf("unexpected JSON: %s", raw)
	}
}

func TestWriteJSONRejectsEmptyPaths(t *testing.T) {
	var nilAnalysis *Analysis
	if err := nilAnalysis.WriteJSON("x.json"); err == nil {
		t.Fatal("nil analysis succeeded")
	}
	analysis := &Analysis{}
	if err := analysis.WriteJSON(" "); err == nil {
		t.Fatal("empty path succeeded")
	}
}

func TestTrackerEmitsCreationOrder(t *testing.T) {
	tr := newTracker(TrackingOptions{MaxAge: 2}, 2, testTrackingMap())
	transform := minimap.Transform{X0: 0, Y0: 0, Size: 400}
	first := tr.updateAt(0, 0, []minimap.Candidate{
		{Agent: "sova", Role: "def", PX: 300, PY: 300},
		{Agent: "jett", Role: "atk", PX: 100, PY: 100},
	}, transform)
	second := tr.updateAt(1, testTMs(1, 2), []minimap.Candidate{
		{Agent: "jett", Role: "atk", PX: 101, PY: 100},
		{Agent: "sova", Role: "def", PX: 299, PY: 300},
	}, transform)
	var got []string
	for _, agent := range second {
		got = append(got, agent.ID)
	}
	if !reflect.DeepEqual(got, []string{"a1", "a2"}) {
		t.Fatalf("IDs = %v, want [a1 a2] in creation order", got)
	}
	if first[0].ID != "a1" || first[1].ID != "a2" {
		t.Fatalf("first frame IDs = %q,%q", first[0].ID, first[1].ID)
	}
}

// TestTrackerReusesRetiredIDs pins the first ID-budget rule: a candidate that
// matches nothing must reuse a retired ID of the same role instead of issuing
// a new one, while a different role that is not near the track gets its own ID.
func TestTrackerReusesRetiredIDs(t *testing.T) {
	transform := minimap.Transform{Size: 400}
	tr := newTracker(TrackingOptions{MaxAge: 2}, 2, testTrackingMap())

	tr.updateAt(0, 0, detectOne("jett", "atk", 100, 100), transform)
	for frame := 1; frame <= 3; frame++ {
		if got := tr.updateAt(frame, testTMs(frame, 2), nil, transform); len(got) != 0 {
			t.Fatalf("frame %d emitted %+v", frame, got)
		}
	}
	// Frame 3 is the first missed frame beyond MaxAge: the track is retired at
	// the end of this update and becomes reusable.
	if len(tr.tracks) != 0 {
		t.Fatalf("track was not retired after a %d-frame gap", tr.maxAge+1)
	}
	got := tr.updateAt(4, testTMs(4, 2), detectOne("jett", "atk", 300, 300), transform)
	if len(got) != 1 || got[0].ID != "a1" {
		t.Fatalf("reappeared marker IDs = %+v, want the retired a1", got)
	}
	if tr.nextID != 1 {
		t.Fatalf("issued IDs = %d, want 1 after reuse", tr.nextID)
	}
	// The same role with a different agent also reuses a retired ID: the role
	// is what the association can trust.
	for frame := 5; frame <= 7; frame++ {
		tr.updateAt(frame, testTMs(frame, 2), nil, transform)
	}
	got = tr.updateAt(8, testTMs(8, 2), detectOne("omen", "atk", 320, 300), transform)
	if len(got) != 1 || got[0].ID != "a1" {
		t.Fatalf("same-role candidate IDs = %+v, want a1", got)
	}
	// A different role on the same marker continues the live track: role is a
	// penalty in the association cost, not a hard identity condition. The
	// track's reported role stays the majority label, so the flip is visible
	// only as evidence, not as a new player.
	got = tr.updateAt(9, testTMs(9, 2), detectOne("omen", "def", 320, 300), transform)
	if len(got) != 1 || got[0].ID != "a1" {
		t.Fatalf("role-flipped candidate IDs = %+v, want the continued a1", got)
	}
	if got[0].Role != minimap.RoleAttack {
		t.Fatalf("role-flipped track role = %q, want the majority %q", got[0].Role, minimap.RoleAttack)
	}
	// A different role far from the track is a different player.
	got = tr.updateAt(10, testTMs(10, 2), detectOne("sova", "def", 50, 50), transform)
	if len(got) != 1 || got[0].ID == "a1" {
		t.Fatalf("far different-role candidate IDs = %+v, want a new ID", got)
	}
	if tr.nextID != 2 {
		t.Fatalf("issued IDs = %d, want 2 after the far candidate", tr.nextID)
	}
}

// TestTrackerSurvivesFourSecondOcclusionWithoutSplitting pins the longer
// occlusion memory: a player seen for 2 s, hidden for 4 s (eight 2 fps frame
// intervals), and reappearing inside the ground a knife-run can cover keeps the
// same live track instead of retiring it and spending a second ID. The track
// must never leave the live set during the gap, which is what the 5 s default
// buys; the reappearance is also far beyond one frame's gate, so the physical
// reacquire envelope is what brings it home.
func TestTrackerSurvivesFourSecondOcclusionWithoutSplitting(t *testing.T) {
	const fps = 2.0
	transform := minimap.Transform{Size: 400}
	tr := newTracker(TrackingOptions{}, fps, testTrackingMap())
	if tr.maxAge != 10 {
		t.Fatalf("default max age = %d frames at 2 fps, want 10 (5 s)", tr.maxAge)
	}

	// Seen at t=0..2 s, walking +x at 16 px/s.
	lastX := 100.0
	for frame := 0; frame <= 4; frame++ {
		lastX = 100 + 8*float64(frame)
		tr.updateAt(frame, testTMs(frame, fps), detectOne("jett", minimap.RoleAttack, lastX, 100), transform)
	}
	// 4 s of occlusion: frames 5..11 carry no candidate. The track stays live
	// for the whole gap, so its ID is never retired and the roster bound does
	// not have to merge a split back together.
	for frame := 5; frame <= 11; frame++ {
		tr.updateAt(frame, testTMs(frame, fps), nil, transform)
		if len(tr.tracks) != 1 || len(tr.retired) != 0 {
			t.Fatalf("frame %d: %d live and %d retired tracks, want the one live a1", frame, len(tr.tracks), len(tr.retired))
		}
	}

	// Reappear at t=6 s after walking 70 px (~2190 cm) during the gap, well
	// inside the 2910 cm a knife-running player can cover in 4 s.
	const gapX = 70.0
	spec := replay.DefaultMobilitySpec()
	legalCm := spec.BaseSpeedCmPerSec.KnifeRun*4 + spec.TrackerMarginCm
	if gotCm := gapX / (testUVPerCm * float64(transform.Size)); gotCm >= legalCm {
		t.Fatalf("reappearance moved %v cm, want less than the legal %v cm", gotCm, legalCm)
	}
	got := tr.updateAt(12, testTMs(12, fps), detectOne("jett", minimap.RoleAttack, lastX+gapX, 100), transform)
	if len(got) != 1 || got[0].ID != "a1" {
		t.Fatalf("post-occlusion IDs = %+v, want the same live a1", got)
	}
	if tr.nextID != 1 {
		t.Fatalf("issued IDs = %d after a 4 s occlusion, want 1", tr.nextID)
	}
}

// TestTrackerReacquireRejectsCrossMapJumpAfterOcclusion pins the other half of
// the longer memory: after the same 4 s gap, a marker that appears beyond the
// physical movement envelope is not stapled onto the live track. Only the legal
// ground covered by the legs (speed x dt + margin) widens reacquire.
func TestTrackerReacquireRejectsCrossMapJumpAfterOcclusion(t *testing.T) {
	const fps = 2.0
	transform := minimap.Transform{Size: 400}
	tr := newTracker(TrackingOptions{}, fps, testTrackingMap())

	tr.updateAt(0, testTMs(0, fps), detectOne("jett", minimap.RoleAttack, 100, 100), transform)
	for frame := 1; frame <= 9; frame++ {
		tr.updateAt(frame, testTMs(frame, fps), nil, transform)
	}
	// Four seconds after the last sighting, the far corner is thousands of cm
	// beyond the 2910 cm envelope, so it is a different player: a new ID.
	got := tr.updateAt(10, testTMs(10, fps), detectOne("jett", minimap.RoleAttack, 380, 380), transform)
	if len(got) != 1 || got[0].ID == "a1" {
		t.Fatalf("cross-map jump IDs = %+v, want a new ID", got)
	}
	if tr.nextID != 2 {
		t.Fatalf("issued IDs = %d, want 2 after the cross-map jump", tr.nextID)
	}
}

// TestTrackerAssignsAtTheIDCap pins the ID-budget rule: once the budget is
// spent, a same-role candidate is assigned to an existing ID only when it is
// inside the reacquire radius, so a marker of another player cannot be stapled
// onto a track and mix two players' positions into one history. A candidate
// with no track close enough, or no same-role track at all, is counted and
// dropped.
func TestTrackerAssignsAtTheIDCap(t *testing.T) {
	transform := minimap.Transform{Size: 400}
	gate := trackerGatePx(2, transform.Size)
	// The reacquire radius is 2x the physical gate at 2 fps.
	tr := newTracker(TrackingOptions{MaxAge: 2, MaxIDs: 1}, 2, testTrackingMap())

	tr.updateAt(0, 0, detectOne("jett", "atk", 100, 100), transform)
	if tr.nextID != 1 {
		t.Fatalf("issued IDs = %d, want 1", tr.nextID)
	}
	// 1.7x the gate is outside the first pass, so the different, mobility
	// agent stops the reacquire pass; the cap then assigns the candidate to a1
	// because it is inside the 2x radius.
	got := tr.updateAt(1, testTMs(1, 2), detectOne("omen", "atk", 100+gate*1.7, 100), transform)
	if tr.nextID != 1 {
		t.Fatalf("issued IDs = %d, want the cap of 1", tr.nextID)
	}
	if len(got) != 1 || got[0].ID != "a1" {
		t.Fatalf("capped candidate IDs = %+v, want the existing a1", got)
	}
	// A jump to the far corner is far outside every radius, so the spent
	// budget must not staple that marker onto a1.
	got = tr.updateAt(2, testTMs(2, 2), detectOne("jett", "atk", 350, 350), transform)
	if len(got) != 0 {
		t.Fatalf("far capped candidate emitted %+v, want none", got)
	}
	// No defense track exists and the budget is spent: the far candidate is
	// dropped and counted instead of growing the roster.
	got = tr.updateAt(3, testTMs(3, 2), detectOne("sova", "def", 200, 200), transform)
	if len(got) != 0 {
		t.Fatalf("unplaceable candidate emitted %+v, want none", got)
	}
	if tr.nextID != 1 || tr.dropped != 2 {
		t.Fatalf("issued IDs = %d, dropped = %d, want 1 and 2", tr.nextID, tr.dropped)
	}
}

// TestTrackerReusesAnExpiredIDForTheSameAgent pins the long-gap rule: a player
// who was gone for longer than maxAge is still the same player when the role and
// the agent match, so the ID continues instead of spending a new one.
func TestTrackerReusesAnExpiredIDForTheSameAgent(t *testing.T) {
	transform := minimap.Transform{Size: 400}
	tr := newTracker(TrackingOptions{MaxAge: 2}, 2, testTrackingMap())

	tr.updateAt(0, 0, detectOne("jett", "atk", 100, 100), transform)
	for frame := 1; frame <= 5; frame++ {
		tr.updateAt(frame, testTMs(frame, 2), nil, transform)
	}
	// Frame 6 is four frames past the retirement: only the agent can prove the
	// identity, and the marker is far from where the player was last seen.
	got := tr.updateAt(6, testTMs(6, 2), detectOne("jett", "atk", 350, 350), transform)
	if len(got) != 1 || got[0].ID != "a1" {
		t.Fatalf("long-gap same-agent IDs = %+v, want the retired a1", got)
	}
	if tr.nextID != 1 {
		t.Fatalf("issued IDs = %d, want 1 after the long-gap reuse", tr.nextID)
	}
	// A different agent cannot claim that identity once it is old again, so the
	// long-gap rule does not merge two players of one role.
	for frame := 7; frame <= 11; frame++ {
		tr.updateAt(frame, testTMs(frame, 2), nil, transform)
	}
	got = tr.updateAt(12, testTMs(12, 2), detectOne("omen", "atk", 50, 50), transform)
	if len(got) != 1 || got[0].ID == "a1" {
		t.Fatalf("long-gap different-agent IDs = %+v, want a new ID", got)
	}
}

// TestTrackerRecyclesAnExpiredIDAtTheIDCap pins the exhaustion fallback: with the
// budget spent and no recent retirement to reuse, the longest-retired ID of the
// role is recycled instead of dropping the detection and its positions, but only
// when the marker is near the retired spot or carries the same agent. A marker
// that appeared across the map is counted and dropped rather than inheriting an
// unrelated player's identity.
func TestTrackerRecyclesAnExpiredIDAtTheIDCap(t *testing.T) {
	transform := minimap.Transform{Size: 400}
	gate := trackerGatePx(2, transform.Size)
	tr := newTracker(TrackingOptions{MaxAge: 1, MaxIDs: 1}, 2, testTrackingMap())

	tr.updateAt(0, 0, detectOne("jett", "atk", 100, 100), transform)
	for frame := 1; frame <= 3; frame++ {
		tr.updateAt(frame, testTMs(frame, 2), nil, transform)
	}
	// Frame 4 is past maxAge since the retirement, so takeRetired refuses the
	// different agent; 0.85x the recycle radius is still inside it, so the
	// spent budget recycles the ID.
	recycle := gate * recycleGateFactor
	got := tr.updateAt(4, testTMs(4, 2), detectOne("omen", "atk", 100+recycle*0.85, 100), transform)
	if len(got) != 1 || got[0].ID != "a1" {
		t.Fatalf("capped recycled IDs = %+v, want the recycled a1", got)
	}
	if tr.nextID != 1 || tr.dropped != 0 {
		t.Fatalf("issued IDs = %d, dropped = %d, want 1 and 0", tr.nextID, tr.dropped)
	}
	// A different agent across the map cannot claim the identity.
	for frame := 5; frame <= 7; frame++ {
		tr.updateAt(frame, testTMs(frame, 2), nil, transform)
	}
	if got := tr.updateAt(8, testTMs(8, 2), detectOne("sova", "atk", 350, 350), transform); len(got) != 0 {
		t.Fatalf("far capped candidate emitted %+v, want none", got)
	}
	if tr.dropped != 1 {
		t.Fatalf("dropped = %d, want the far candidate counted", tr.dropped)
	}
}

// TestTrackerKeepsTheIDBudgetOverALongMatch covers the real budget pressure: a
// map repeatedly loses every marker for longer than maxAge (round breaks,
// deaths), and the same ten agents must keep their IDs instead of spending one
// new ID per round until the 256-ID cap runs out.
func TestTrackerKeepsTheIDBudgetOverALongMatch(t *testing.T) {
	const playerCount = 10
	transform := minimap.Transform{Size: 400}
	tr := newTracker(TrackingOptions{MaxAge: 2}, 1, testTrackingMap())
	agents := []struct{ agent, role string }{
		{"jett", minimap.RoleAttack}, {"omen", minimap.RoleAttack},
		{"raze", minimap.RoleAttack}, {"sage", minimap.RoleAttack},
		{"sova", minimap.RoleAttack}, {"viper", minimap.RoleDefense},
		{"cypher", minimap.RoleDefense}, {"reyna", minimap.RoleDefense},
		{"breach", minimap.RoleDefense}, {"neon", minimap.RoleDefense},
	}

	frame := 0
	for round := 0; round < 6; round++ {
		cands := make([]minimap.Candidate, 0, playerCount)
		for i, a := range agents {
			cands = append(cands, minimap.Candidate{
				Agent:      a.agent,
				Role:       a.role,
				PX:         50 + 20*float64(round) + 10*float64(i%5),
				PY:         50 + 20*float64(i/5),
				AgentScore: 0.9,
				RingScore:  0.4,
			})
		}
		tr.updateAt(frame, testTMs(frame, 1), cands, transform)
		frame++
		for gap := 0; gap < 5; gap++ {
			tr.updateAt(frame, testTMs(frame, 1), nil, transform)
			frame++
		}
	}
	if tr.nextID != playerCount {
		t.Fatalf("issued IDs = %d over six rounds, want the %d original players", tr.nextID, playerCount)
	}
	if len(tr.retired) > playerCount {
		t.Fatalf("retired pool holds %d IDs, want at most %d", len(tr.retired), playerCount)
	}
}

// TestTrackerIDTotalStaysBounded runs a long noisy sequence with intermittent
// detection gaps in which every frame's positions defeat the distance gate.
// The ID budget must hold for the whole analysis, not just per frame.
func TestTrackerIDTotalStaysBounded(t *testing.T) {
	const maxIDs = 12
	tr := newTracker(TrackingOptions{MaxAge: 2, MaxIDs: maxIDs}, 2, testTrackingMap())
	transform := minimap.Transform{Size: 400}
	agents := []struct{ agent, role string }{
		{"jett", "atk"}, {"omen", "atk"}, {"sova", "atk"}, {"raze", "atk"}, {"neon", "atk"},
		{"cypher", "def"}, {"sage", "def"}, {"killjoy", "def"}, {"viper", "def"}, {"breach", "def"},
	}
	seen := make(map[string]bool)
	for frame := 0; frame < 400; frame++ {
		// Drop every seventh frame and jump positions every eleventh frame so
		// the tracker keeps needing IDs instead of matching the gate.
		if frame%7 == 3 {
			tr.updateAt(frame, testTMs(frame, 2), nil, transform)
			continue
		}
		cands := make([]minimap.Candidate, 0, len(agents))
		for i, a := range agents {
			x := 50 + float64((frame*37+i*91)%300)
			y := 50 + float64((frame*53+i*67)%300)
			if frame%11 == 0 {
				x = 50 + float64((frame*41+i*113)%300)
				y = 50 + float64((frame*59+i*71)%300)
			}
			cands = append(cands, minimap.Candidate{
				Agent:      a.agent,
				Role:       a.role,
				PX:         x,
				PY:         y,
				AgentScore: 0.9,
				RingScore:  0.4,
			})
		}
		got := tr.updateAt(frame, testTMs(frame, 2), cands, transform)
		if len(got) > len(agents) {
			t.Fatalf("frame %d emitted %d tracks for %d candidates", frame, len(got), len(agents))
		}
		for _, a := range got {
			seen[a.ID] = true
		}
		if tr.nextID > maxIDs {
			t.Fatalf("frame %d issued %d IDs, cap is %d", frame, tr.nextID, maxIDs)
		}
	}
	if tr.nextID != maxIDs {
		t.Fatalf("issued IDs = %d, want the sequence to reach the cap %d", tr.nextID, maxIDs)
	}
	if len(seen) > maxIDs {
		t.Fatalf("emitted %d distinct IDs, cap is %d", len(seen), maxIDs)
	}
}

// TestTrimRosterKeepsTheMostEvidencedIDs pins the selection rule: the bound
// applies per role even when the total is already small, and IDs that were
// active for more frames beat IDs that flashed once.
func TestTrimRosterKeepsTheMostEvidencedIDs(t *testing.T) {
	agent := func(id, role string) TrackedAgent {
		return TrackedAgent{ID: id, Role: role, Agent: "jett", Score: 0.5}
	}
	var frame Frame
	for i := 0; i < 6; i++ {
		frame.Agents = append(frame.Agents, agent(fmt.Sprintf("atk%d", i), minimap.RoleAttack))
	}
	for i := 0; i < 4; i++ {
		frame.Agents = append(frame.Agents, agent(fmt.Sprintf("def%d", i), minimap.RoleDefense))
	}
	frames := []Frame{frame, frame}
	trimmed, _ := trimRoster(frames, DefaultMaxRoster, 2)
	perRole := map[string]int{}
	for _, a := range trimmed[0].Agents {
		perRole[a.Role]++
	}
	if perRole[minimap.RoleAttack] != 5 || perRole[minimap.RoleDefense] != 4 {
		t.Fatalf("role split = %v, want 5 attack and 4 defense", perRole)
	}

	// Three attack IDs observed for 1, 3 and 2 frames; a bound of four (two
	// per role) keeps the two longer-lived IDs. Each ID names a different agent
	// so the roster merge cannot treat them as one player, and the dropped ID
	// is far from both kept players so its observation is dropped rather than
	// remapped.
	short := Frame{TMs: 0, Agents: []TrackedAgent{{ID: "a1", Role: minimap.RoleAttack, Agent: "jett", X: 0.9, Y: 0.9, Score: 0.5}}}
	long := Frame{TMs: 1, Agents: []TrackedAgent{{ID: "a2", Role: minimap.RoleAttack, Agent: "omen", X: 0.1, Y: 0.1, Score: 0.5}}}
	medium := Frame{TMs: 2, Agents: []TrackedAgent{{ID: "a3", Role: minimap.RoleAttack, Agent: "sova", X: 0.1, Y: 0.2, Score: 0.5}}}
	trimmed, stats := trimRoster([]Frame{short, long, medium, long, medium, long}, 4, 2)
	kept := map[string]bool{}
	for _, frame := range trimmed {
		for _, a := range frame.Agents {
			kept[a.ID] = true
		}
	}
	if !kept["a2"] || !kept["a3"] || kept["a1"] {
		t.Fatalf("kept IDs = %v, want the two most-observed (a2, a3)", kept)
	}
	if len(trimmed[0].Agents) != 0 {
		t.Fatalf("dropped a1 still emitted: %+v", trimmed[0].Agents)
	}
	if stats.DroppedObservations != 1 || stats.RemappedObservations != 0 {
		t.Fatalf("stats = %+v, want one dropped observation and no remap", stats)
	}
}

// TestAnalyzeBoundsTheActiveRoster runs a long sequence in which the detector
// reports twelve players per frame at ever-changing positions. Analyze must
// keep five attack and five defense IDs overall, so vodreplay's bundle roster
// cannot grow round by round.
func TestAnalyzeBoundsTheActiveRoster(t *testing.T) {
	const frameCount = 300
	frames := make([]SourceFrame, frameCount)
	detections := make([][]minimap.Candidate, frameCount)
	for frame := range frames {
		frames[frame] = SourceFrame{TMs: int64(frame) * 500, Image: testFrame(8, 8)}
		cands := make([]minimap.Candidate, 0, 12)
		for i := 0; i < 6; i++ {
			cands = append(cands,
				minimap.Candidate{
					Agent: fmt.Sprintf("atk%d", i), Role: minimap.RoleAttack,
					PX: 100 + float64((frame*37+i*61)%300), PY: 100 + float64((frame*53+i*29)%300),
					AgentScore: 0.9, RingScore: 0.4,
				},
				minimap.Candidate{
					Agent: fmt.Sprintf("def%d", i), Role: minimap.RoleDefense,
					PX: 100 + float64((frame*43+i*71)%300), PY: 100 + float64((frame*59+i*37)%300),
					AgentScore: 0.9, RingScore: 0.4,
				},
			)
		}
		detections[frame] = cands
	}
	analysis, err := Analyze(context.Background(), testOptions(
		&sliceSource{frames: frames},
		&sequenceDetector{frames: detections},
	))
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	seen := make(map[string]string)
	for frame, analyzed := range analysis.Frames {
		if len(analyzed.Agents) > DefaultMaxRoster {
			t.Fatalf("frame %d has %d active agents, want <= %d", frame, len(analyzed.Agents), DefaultMaxRoster)
		}
		perRole := map[string]int{}
		for _, agent := range analyzed.Agents {
			perRole[agent.Role]++
			if role, ok := seen[agent.ID]; ok && role != agent.Role {
				t.Fatalf("ID %q changed role from %q to %q", agent.ID, role, agent.Role)
			}
			seen[agent.ID] = agent.Role
		}
		if perRole[minimap.RoleAttack] > DefaultMaxRoster/2 || perRole[minimap.RoleDefense] > DefaultMaxRoster/2 {
			t.Fatalf("frame %d role split = %v, want at most 5+5", frame, perRole)
		}
	}
	if len(seen) > DefaultMaxRoster {
		t.Fatalf("analysis contains %d distinct IDs, want <= %d", len(seen), DefaultMaxRoster)
	}

	// The bound is optional: a negative MaxRoster disables it.
	opts := testOptions(
		&sliceSource{frames: frames[:10]},
		&sequenceDetector{frames: detections[:10]},
	)
	opts.MaxRoster = -1
	unbounded, err := Analyze(context.Background(), opts)
	if err != nil {
		t.Fatalf("Analyze without the bound: %v", err)
	}
	if got := len(unbounded.Frames[0].Agents); got != 12 {
		t.Fatalf("unbounded first frame has %d agents, want 12", got)
	}
}

// TestAssociationGateScalesWithFPS pins the physical gate: one sample's worth of
// knife-run ground plus the tracker margin, in minimap units, so the pixel gate
// follows the frame interval. The explicit fraction override keeps its 2 fps
// reference calibration.
func TestAssociationGateScalesWithFPS(t *testing.T) {
	spec := replay.DefaultMobilitySpec()
	for _, fps := range []float64{1, 2, 4} {
		tr := newTracker(TrackingOptions{MaxAge: 2}, fps, testTrackingMap())
		want := (spec.BaseSpeedCmPerSec.KnifeRun/fps + spec.TrackerMarginCm) * testUVPerCm * 400
		if got := tr.gate(minimap.Transform{Size: 400}); math.Abs(got-want) > 1e-9 {
			t.Errorf("fps %v: gate = %v px, want %v", fps, got, want)
		}
	}
	// An unset or unusable FPS falls back to DefaultFPS instead of zeroing the
	// gate, which would drop every association.
	want := trackerGatePx(DefaultFPS, 400)
	for _, fps := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		tr := newTracker(TrackingOptions{MaxAge: 2}, fps, testTrackingMap())
		if got := tr.gate(minimap.Transform{Size: 400}); got != want {
			t.Errorf("fps %v: gate = %v px, want the DefaultFPS gate %v", fps, got, want)
		}
	}
	tr := newTracker(TrackingOptions{MaxAge: 2, MaxDistanceFraction: 0.05}, 1, testTrackingMap())
	if got := tr.gate(minimap.Transform{Size: 400}); math.Abs(got-40) > 1e-9 {
		t.Errorf("explicit fraction gate = %v px, want the 2 fps reference 40", got)
	}
}

// TestTrackerGateFollowsTheFrameInterval is the behavioural half of the gate
// formula: the same 22 px step is one player at 1 fps (the physical gate covers
// a whole second) but a new ID at 2 fps (half a second cannot cover it), because
// a 2 fps sample sees twice the implied speed.
func TestTrackerGateFollowsTheFrameInterval(t *testing.T) {
	transform := minimap.Transform{Size: 400}
	gate := trackerGatePx(1, transform.Size)
	step := gate * 0.77

	slow := newTracker(TrackingOptions{MaxAge: 2}, 1, testTrackingMap())
	slow.updateAt(0, 0, detectOne("sova", minimap.RoleAttack, 100, 100), transform)
	if got := slow.updateAt(1, testTMs(1, 1), detectOne("omen", minimap.RoleAttack, 100+step, 100), transform); len(got) != 1 || got[0].ID != "a1" {
		t.Fatalf("1 fps step IDs = %+v, want the continued a1", got)
	}
	if slow.nextID != 1 {
		t.Fatalf("1 fps issued %d IDs for one step, want 1", slow.nextID)
	}

	fast := newTracker(TrackingOptions{MaxAge: 2}, 2, testTrackingMap())
	fast.updateAt(0, 0, detectOne("sova", minimap.RoleAttack, 100, 100), transform)
	if got := fast.updateAt(1, testTMs(1, 2), detectOne("omen", minimap.RoleAttack, 100+step, 100), transform); len(got) != 1 || got[0].ID == "a1" {
		t.Fatalf("2 fps step IDs = %+v, want a new ID", got)
	}
	if fast.nextID != 2 {
		t.Fatalf("2 fps issued %d IDs for the same step, want the split 2", fast.nextID)
	}
}

// TestTrackerReacquiresTheSameAgentAndKeepsTheMajorityLabel pins the split
// suppression: a candidate that misses the gate but still has a live track of
// the same role and agent within the reacquire radius keeps that ID. A label
// flip on the same marker also continues the track, and a jump beyond the
// reacquire radius still starts a new ID.
func TestTrackerReacquiresTheSameAgentAndKeepsTheMajorityLabel(t *testing.T) {
	transform := minimap.Transform{Size: 400}
	gate := trackerGatePx(2, transform.Size)
	tr := newTracker(TrackingOptions{MaxAge: 2}, 2, testTrackingMap())

	tr.updateAt(0, 0, detectOne("jett", minimap.RoleAttack, 100, 100), transform)
	// 1.8x the gate is outside the first pass but inside the 2x reacquire
	// radius.
	if got := tr.updateAt(1, testTMs(1, 2), detectOne("jett", minimap.RoleAttack, 100+gate*1.8, 100), transform); len(got) != 1 || got[0].ID != "a1" {
		t.Fatalf("same-agent step IDs = %+v, want a1", got)
	}
	if tr.nextID != 1 {
		t.Fatalf("issued IDs = %d after a same-agent step, want 1", tr.nextID)
	}
	// A different agent on the same marker continues the track; the reported
	// label stays the majority, so one flipped frame does not rename the player.
	got := tr.updateAt(2, testTMs(2, 2), detectOne("omen", minimap.RoleAttack, 100+gate*1.8, 100), transform)
	if len(got) != 1 || got[0].ID != "a1" {
		t.Fatalf("agent-flipped step IDs = %+v, want a1", got)
	}
	if got[0].Agent != "jett" {
		t.Fatalf("agent-flipped track agent = %q, want the majority jett", got[0].Agent)
	}
	// A jump far past the reacquire radius is not a step: the marker appeared
	// somewhere else.
	if got := tr.updateAt(3, testTMs(3, 2), detectOne("jett", minimap.RoleAttack, 300, 300), transform); len(got) != 1 || got[0].ID == "a1" {
		t.Fatalf("far jump IDs = %+v, want a new ID", got)
	}
	if tr.nextID != 2 {
		t.Fatalf("issued IDs = %d, want 2 (the far jump)", tr.nextID)
	}
}

// TestTrackerKeepsOneIDThroughLabelFlips pins the majority update: agent and
// role flips on a nearby marker stay on the same track, the first flip keeps
// the old labels on a tie, and the second flip makes the new labels the
// majority without ever issuing a second ID.
func TestTrackerKeepsOneIDThroughLabelFlips(t *testing.T) {
	transform := minimap.Transform{Size: 400}
	tr := newTracker(TrackingOptions{MaxAge: 2}, 2, testTrackingMap())

	tr.updateAt(0, 0, detectOne("jett", minimap.RoleAttack, 100, 100), transform)

	got := tr.updateAt(1, testTMs(1, 2), detectOne("omen", minimap.RoleDefense, 104, 100), transform)
	if len(got) != 1 || got[0].ID != "a1" {
		t.Fatalf("first label flip IDs = %+v, want a1", got)
	}
	if got[0].Agent != "jett" || got[0].Role != minimap.RoleAttack {
		t.Fatalf("first label flip = %+v, want the tied majority jett/atk", got[0])
	}

	got = tr.updateAt(2, testTMs(2, 2), detectOne("omen", minimap.RoleDefense, 108, 100), transform)
	if len(got) != 1 || got[0].ID != "a1" {
		t.Fatalf("second label flip IDs = %+v, want a1", got)
	}
	if got[0].Agent != "omen" || got[0].Role != minimap.RoleDefense {
		t.Fatalf("second label flip = %+v, want the new majority omen/def", got[0])
	}
	if tr.nextID != 1 {
		t.Fatalf("issued IDs = %d, want the single a1", tr.nextID)
	}
}

// TestTrimRosterMergesSplitTracksOfTheSamePlayer pins the merge rule: two
// non-overlapping tracks with the same role and agent are one player, and the
// earlier ID represents both. An overlapping track cannot be that player and
// keeps its own ID.
func TestTrimRosterMergesSplitTracksOfTheSamePlayer(t *testing.T) {
	frames := make([]Frame, 6)
	for i := 0; i < 3; i++ {
		frames[i] = Frame{TMs: int64(i) * 500, Agents: []TrackedAgent{{
			ID: "a1", Role: minimap.RoleAttack, Agent: "jett", X: 0.1, Y: 0.1, Score: 0.8,
		}}}
	}
	for i := 3; i < 6; i++ {
		frames[i] = Frame{TMs: int64(i) * 500, Agents: []TrackedAgent{{
			ID: "a2", Role: minimap.RoleAttack, Agent: "jett", X: 0.2, Y: 0.2, Score: 0.8,
		}}}
	}

	merged, _ := trimRoster(frames, DefaultMaxRoster, 2)
	for i, frame := range merged {
		if len(frame.Agents) != 1 || frame.Agents[0].ID != "a1" {
			t.Fatalf("frame %d agents = %+v, want the merged a1", i, frame.Agents)
		}
	}
	if got, want := merged[5].Agents[0].X, 0.2; got != want {
		t.Errorf("merged position = %v, want the later track's %v", got, want)
	}

	// A second same-agent track that runs at the same time is a second player
	// (the two IDs cannot be one marker in one frame), so it is not merged.
	frames[3].Agents = append(frames[3].Agents, TrackedAgent{
		ID: "a3", Role: minimap.RoleAttack, Agent: "jett", X: 0.3, Y: 0.3, Score: 0.8,
	})
	for i := 4; i < 6; i++ {
		frames[i].Agents = append(frames[i].Agents, TrackedAgent{
			ID: "a3", Role: minimap.RoleAttack, Agent: "jett", X: 0.3, Y: 0.3, Score: 0.8,
		})
	}
	kept := map[string]bool{}
	for _, frame := range mustTrimRoster(t, frames) {
		for _, agent := range frame.Agents {
			kept[agent.ID] = true
		}
	}
	if len(kept) != 2 || !kept["a1"] || !kept["a3"] {
		t.Fatalf("kept IDs = %v, want the merged a1 and the overlapping a3", kept)
	}
}

// TestTrimRosterMergeGapFollowsTheClock pins the gap threshold and its
// scaling: the window is one buy phase, measured in frames at the analysis
// rate, so the same rejoining marker merges at 1, 2 and 4 fps and stops merging
// one frame later in each case.
func TestTrimRosterMergeGapFollowsTheClock(t *testing.T) {
	wantSeconds := replay.DefaultBuyPhaseMs / 1000
	for _, tc := range []struct {
		fps       float64
		gapFrames int
	}{
		{fps: 1, gapFrames: int(wantSeconds)},
		{fps: 2, gapFrames: int(wantSeconds) * 2},
		{fps: 4, gapFrames: int(wantSeconds) * 4},
	} {
		if got := rosterMergeGapFrames(tc.fps); got != tc.gapFrames {
			t.Errorf("fps %v: merge gap = %d frames, want %d", tc.fps, got, tc.gapFrames)
		}
		makeFrames := func(lastFrame int) []Frame {
			frames := make([]Frame, lastFrame+1)
			frames[0] = Frame{Agents: []TrackedAgent{{ID: "a1", Role: minimap.RoleAttack, Agent: "jett"}}}
			frames[1] = Frame{Agents: []TrackedAgent{{ID: "a1", Role: minimap.RoleAttack, Agent: "jett"}}}
			frames[lastFrame] = Frame{Agents: []TrackedAgent{{ID: "a2", Role: minimap.RoleAttack, Agent: "jett"}}}
			return frames
		}
		// a1 ends at frame 1, so the gap is lastFrame-2 silent frames: the
		// window itself still merges and one frame more splits.
		if got := trimmedIDs(t, makeFrames(tc.gapFrames+2), tc.fps); len(got) != 1 || !got["a1"] {
			t.Errorf("fps %v: %d-frame gap IDs = %v, want the merged a1", tc.fps, tc.gapFrames, got)
		}
		if got := trimmedIDs(t, makeFrames(tc.gapFrames+3), tc.fps); len(got) != 2 {
			t.Errorf("fps %v: %d-frame gap IDs = %v, want both a1 and a2", tc.fps, tc.gapFrames+1, got)
		}
	}
}

// trimmedIDs runs trimRoster and returns the distinct IDs it kept.
func trimmedIDs(t *testing.T, frames []Frame, fps float64) map[string]bool {
	t.Helper()
	trimmed, _ := trimRoster(frames, DefaultMaxRoster, fps)
	ids := make(map[string]bool)
	for _, frame := range trimmed {
		for _, agent := range frame.Agents {
			ids[agent.ID] = true
		}
	}
	return ids
}

// mustTrimRoster runs trimRoster at the default analysis rate for tests that
// only inspect the returned frames.
func mustTrimRoster(t *testing.T, frames []Frame) []Frame {
	t.Helper()
	trimmed, _ := trimRoster(frames, DefaultMaxRoster, 2)
	return trimmed
}

// TestTrimRosterSelectsFiveAttackFiveDefenseWithoutDuplicates builds the real
// failure shape: every one of the ten players was split into two IDs and two
// noisy single-frame players were tracked as well. The roster keeps five
// attack and five defense players, each player appears under one ID, and the
// merged ID is the same in the player's first and last frame.
func TestTrimRosterSelectsFiveAttackFiveDefenseWithoutDuplicates(t *testing.T) {
	const frames = 10
	positions := make([]Frame, frames)
	add := func(frame int, id, role, agent string) {
		positions[frame].Agents = append(positions[frame].Agents, TrackedAgent{
			ID: id, Role: role, Agent: agent, X: 0.1, Y: 0.1, Score: 0.9,
		})
	}
	for i := 0; i < 5; i++ {
		attackAgent := fmt.Sprintf("atkagent%d", i)
		defenseAgent := fmt.Sprintf("defagent%d", i)
		for frame := 0; frame < frames; frame++ {
			// The detector splits each player at the half-way frame; the two
			// IDs do not overlap.
			suffix := "a"
			if frame >= frames/2 {
				suffix = "b"
			}
			add(frame, fmt.Sprintf("atk%d%s", i, suffix), minimap.RoleAttack, attackAgent)
			add(frame, fmt.Sprintf("def%d%s", i, suffix), minimap.RoleDefense, defenseAgent)
		}
	}
	// Noise: two more agents that flashed for one frame only.
	add(0, "raze-noise", minimap.RoleAttack, "raze")
	add(0, "cypher-noise", minimap.RoleDefense, "cypher")

	trimmed, _ := trimRoster(positions, DefaultMaxRoster, 2)
	kept := make(map[string]string, DefaultMaxRoster)
	for _, frame := range trimmed {
		if len(frame.Agents) > DefaultMaxRoster {
			t.Fatalf("trimmed frame has %d agents, want at most %d", len(frame.Agents), DefaultMaxRoster)
		}
		for _, agent := range frame.Agents {
			if role, ok := kept[agent.ID]; ok && role != agent.Role {
				t.Fatalf("ID %q changed role from %q to %q", agent.ID, role, agent.Role)
			}
			kept[agent.ID] = agent.Role
		}
	}
	if len(kept) != DefaultMaxRoster {
		t.Fatalf("kept %d IDs (%v), want %d", len(kept), kept, DefaultMaxRoster)
	}
	// Every frame carries the merged roster, so the first frame is
	// representative of the role split and of each player's ID.
	perRole := map[string]int{}
	first := map[string]string{}
	for _, agent := range trimmed[0].Agents {
		perRole[agent.Role]++
		first[agent.Agent] = agent.ID
	}
	if perRole[minimap.RoleAttack] != 5 || perRole[minimap.RoleDefense] != 5 {
		t.Fatalf("first frame role split = %v, want 5 attack and 5 defense", perRole)
	}
	if _, ok := kept["raze-noise"]; ok {
		t.Fatalf("one-frame noise survived the roster bound: %v", kept)
	}
	if _, ok := kept["cypher-noise"]; ok {
		t.Fatalf("one-frame noise survived the roster bound: %v", kept)
	}
	// IDs are unique per player, and a split player keeps one ID across the
	// split point.
	seenAgents := map[string]bool{}
	for _, agent := range trimmed[0].Agents {
		if seenAgents[agent.Agent] {
			t.Fatalf("agent %q appears twice in the roster", agent.Agent)
		}
		seenAgents[agent.Agent] = true
	}
	for _, agent := range trimmed[frames-1].Agents {
		if first[agent.Agent] != agent.ID {
			t.Errorf("agent %q changed ID across the split: %q then %q", agent.Agent, first[agent.Agent], agent.ID)
		}
	}
}

// oppositeTestRole returns the other marker role.
func oppositeTestRole(role string) string {
	if role == minimap.RoleAttack {
		return minimap.RoleDefense
	}
	return minimap.RoleAttack
}

// TestConsolidateMatchRosterSurvivesDeathGapsAndHalftimeFlip is the full-map
// regression: each player's tracker ID restarts after a 90-second death gap in
// every round and the sides swap at halftime. Consolidation must merge the
// fragments per canonical team and keep all ten mirrored players across the
// whole match without losing a single observed frame.
func TestConsolidateMatchRosterSurvivesDeathGapsAndHalftimeFlip(t *testing.T) {
	const (
		fps            = 2.0
		roundFrames    = 60
		deathGapFrames = 180 // 90 seconds at 2 fps
		rounds         = 8
		firstHalf      = 4
	)
	halfStartFrame := firstHalf * (roundFrames + deathGapFrames)
	halfStartMs := int64(halfStartFrame) * 500
	frames := make([]Frame, rounds*roundFrames+(rounds-1)*deathGapFrames)
	for i := range frames {
		frames[i].TMs = int64(i) * 500
	}

	agents := []string{"jett", "omen", "raze", "sage", "sova"}
	for round := 0; round < rounds; round++ {
		start := round * (roundFrames + deathGapFrames)
		secondHalf := round >= firstHalf
		for f := 0; f < roundFrames; f++ {
			frame := &frames[start+f]
			for player := 0; player < 10; player++ {
				role := minimap.RoleAttack
				if player >= 5 {
					role = minimap.RoleDefense
				}
				if secondHalf {
					role = oppositeTestRole(role)
				}
				frame.Agents = append(frame.Agents, TrackedAgent{
					ID:    fmt.Sprintf("p%d_r%d", player, round+1),
					Role:  role,
					Agent: agents[player%len(agents)],
					X:     0.05 + float64(player)*0.09,
					Y:     0.5,
					Score: 0.9,
				})
			}
		}
	}

	analysis := &Analysis{Frames: frames}
	ConsolidateMatchRoster(analysis, halfStartMs, fps, nil, nil, "")

	observed := 0
	for i, frame := range analysis.Frames {
		if len(frame.Agents) == 0 {
			continue
		}
		observed++
		if len(frame.Agents) != 10 {
			t.Fatalf("frame %d has %d agents, want all 10", i, len(frame.Agents))
		}
	}
	if want := rounds * roundFrames; observed != want {
		t.Fatalf("observed frames = %d, want %d: frames were lost", observed, want)
	}

	first := make(map[float64]string, 10)
	for _, agent := range analysis.Frames[0].Agents {
		first[agent.X] = agent.ID
	}
	if len(first) != 10 {
		t.Fatalf("round 1 roster = %v, want 10 players", first)
	}
	for i, frame := range analysis.Frames {
		for _, agent := range frame.Agents {
			if id := first[agent.X]; id != agent.ID {
				t.Fatalf("frame %d player at x=%.2f has ID %q, want the round-1 %q", i, agent.X, agent.ID, id)
			}
		}
	}
	if analysis.RosterStats != nil {
		t.Fatalf("RosterStats = %+v, want no remap or drop", *analysis.RosterStats)
	}
}

// TestSelectMatchRosterPlayersCapsAOneTeamMatch pins the 10v0 regression: when
// only one canonical team survives consolidation, the selection still enforces
// the five-player team size instead of keeping ten on one side.
func TestSelectMatchRosterPlayersCapsAOneTeamMatch(t *testing.T) {
	players := make([]*rosterPlayer, 0, replay.RosterSize)
	for i := 0; i < replay.RosterSize; i++ {
		players = append(players, &rosterPlayer{
			role: "atk", rep: fmt.Sprintf("a%d", i+1), order: i, frames: 10 + i,
		})
	}
	kept := selectMatchRosterPlayers(players, replay.RosterSize, nil, nil)
	if len(kept) != replay.TeamSize {
		t.Fatalf("kept %d players from one team, want %d", len(kept), replay.TeamSize)
	}
	for _, player := range kept {
		if player.role != "atk" {
			t.Fatalf("kept a %q player, want only attack", player.role)
		}
	}
}

// TestSelectMatchRosterPlayersEnforcesOneAgentPerTeam pins the V10 Sunset
// regression: an Omen track split into two fragments must not take two attacker
// slots and drop a genuine fifth agent. The higher-ranked duplicate Omen is
// skipped so the unique Chamber keeps the last slot.
func TestSelectMatchRosterPlayersEnforcesOneAgentPerTeam(t *testing.T) {
	players := []*rosterPlayer{
		{role: "atk", rep: "omen-high", order: 0, frames: 100},
		{role: "atk", rep: "sage", order: 1, frames: 90},
		{role: "atk", rep: "omen-medium", order: 2, frames: 80},
		{role: "atk", rep: "fade", order: 3, frames: 70},
		{role: "atk", rep: "neon", order: 4, frames: 60},
		{role: "atk", rep: "chamber", order: 5, frames: 50},
	}
	agentOf := map[*rosterPlayer]string{
		players[0]: "omen",
		players[1]: "sage",
		players[2]: "omen",
		players[3]: "fade",
		players[4]: "neon",
		players[5]: "chamber",
	}

	kept := selectMatchRosterPlayers(players, replay.RosterSize, agentOf, nil)
	if len(kept) != replay.TeamSize {
		t.Fatalf("kept %d players, want %d", len(kept), replay.TeamSize)
	}
	gotAgents := make(map[string]int, len(kept))
	for _, player := range kept {
		gotAgents[agentOf[player]]++
	}
	for _, want := range []string{"omen", "sage", "fade", "neon", "chamber"} {
		if gotAgents[want] != 1 {
			t.Fatalf("agent %q kept %d times, want once; kept agents = %v", want, gotAgents[want], gotAgents)
		}
	}
	for _, player := range kept {
		if player.rep == "omen-medium" {
			t.Fatalf("kept duplicate Omen fragment %q, want it dropped", player.rep)
		}
	}
}

// TestSelectMatchRosterPlayersPrefersTheTeamUniverse pins the V11 Sunset 1st
// regression on the selection half: an off-list label ranked above the genuine
// fifth agent must not take its slot, and an unlabelled track must never
// preempt a labelled in-universe candidate.
func TestSelectMatchRosterPlayersPrefersTheTeamUniverse(t *testing.T) {
	players := []*rosterPlayer{
		{role: "def", rep: "sage", order: 0, frames: 100},
		{role: "def", rep: "neon", order: 1, frames: 90},
		{role: "def", rep: "chamber", order: 2, frames: 80},
		{role: "def", rep: "sova", order: 3, frames: 70},
		{role: "def", rep: "fade-misread", order: 4, frames: 65},
		{role: "def", rep: "a40", order: 5, frames: 60},
		{role: "def", rep: "omen", order: 6, frames: 50},
	}
	agentOf := map[*rosterPlayer]string{
		players[0]: "sage",
		players[1]: "neon",
		players[2]: "chamber",
		players[3]: "sova",
		players[4]: "fade",
		players[6]: "omen",
	}
	universeOf := map[string][]string{"def": {"sage", "neon", "chamber", "sova", "omen"}}

	kept := selectMatchRosterPlayers(players, replay.RosterSize, agentOf, universeOf)
	if len(kept) != replay.TeamSize {
		t.Fatalf("kept %d players, want %d", len(kept), replay.TeamSize)
	}
	got := make(map[string]bool, len(kept))
	for _, player := range kept {
		got[player.rep] = true
	}
	if !got["omen"] {
		t.Fatalf("kept %v, want the genuine fifth agent omen", got)
	}
	for _, dropped := range []string{"fade-misread", "a40"} {
		if got[dropped] {
			t.Fatalf("kept %q, want it dropped for the in-universe line-up: %v", dropped, got)
		}
	}
}

// TestTrimRosterRemapsDroppedObservations pins the remap rule: an ID that the
// roster bound does not keep is not deleted wholesale. Its observations are
// attributed to the nearest kept player of the same role when that player was
// close in space and time, so the frames keep the detection instead of losing
// a slot; observations with no such player are dropped and counted.
func TestTrimRosterRemapsDroppedObservations(t *testing.T) {
	const frameCount = 6
	frames := make([]Frame, frameCount)
	add := func(frame int, id, agent string, x, y float64) {
		frames[frame].Agents = append(frames[frame].Agents, TrackedAgent{
			ID: id, Role: minimap.RoleAttack, Agent: agent, X: x, Y: y, Score: 0.9,
		})
	}
	// Four stable attack players that the bound keeps.
	for frame := 0; frame < frameCount; frame++ {
		for i := 0; i < 4; i++ {
			add(frame, fmt.Sprintf("a%d", i+2), fmt.Sprintf("agent%d", i+2),
				0.1*float64(i+1), 0.1*float64(i+1))
		}
	}
	// a1 is the fifth kept attack player. It is detected from frame 2 on at
	// the position a6 carries in the frames before that.
	for frame := 2; frame < frameCount; frame++ {
		add(frame, "a1", "agent1", 0.5, 0.5)
	}
	// a6 is the dropped split of the same player: same role, same place,
	// complementary frames.
	for frame := 0; frame < 3; frame++ {
		add(frame, "a6", "agent6", 0.52, 0.5)
	}
	// a7 flashes once far from every kept player and cannot be remapped.
	add(3, "a7", "agent7", 0.95, 0.95)

	before := len(frames[0].Agents)
	trimmed, stats := trimRoster(frames, DefaultMaxRoster, 2)
	if got := len(trimmed[0].Agents); got != before {
		t.Fatalf("frame 0 has %d agents after trim, want the %d detections kept", got, before)
	}
	for _, frame := range []int{0, 1} {
		found := false
		for _, agent := range trimmed[frame].Agents {
			if agent.ID == "a1" {
				found = true
				if math.Abs(agent.X-0.52) > 1e-9 || math.Abs(agent.Y-0.5) > 1e-9 {
					t.Fatalf("frame %d remapped a1 = (%.3f, %.3f), want the dropped detection's (0.52, 0.5)",
						frame, agent.X, agent.Y)
				}
			}
			if agent.ID == "a6" || agent.ID == "a7" {
				t.Fatalf("frame %d still emits the unselected ID %q", frame, agent.ID)
			}
		}
		if !found {
			t.Fatalf("frame %d lost the detection: %+v", frame, trimmed[frame].Agents)
		}
	}
	want := RosterStats{TrackIDs: 7, KeptPlayers: 5, RemappedObservations: 3, DroppedObservations: 1}
	if stats != want {
		t.Fatalf("stats = %+v, want %+v", stats, want)
	}
}

// TestAnalyzeReportsTheRosterRemap is the end-to-end half of the remap: Analyze
// attaches the RosterStats and a warning when the bound remapped or dropped
// observations, so a caller can see the detection loss the bound caused.
func TestAnalyzeReportsTheRosterRemap(t *testing.T) {
	const frameCount = 10
	frames := make([]SourceFrame, frameCount)
	detections := make([][]minimap.Candidate, frameCount)
	for i := range frames {
		frames[i] = SourceFrame{TMs: int64(i) * 500, Image: testFrame(8, 8)}
		cands := make([]minimap.Candidate, 0, 6)
		for j := 0; j < 4; j++ {
			cands = append(cands, minimap.Candidate{
				Agent: fmt.Sprintf("agent%d", j+2), Role: minimap.RoleAttack,
				PX: 120 + 40*float64(j), PY: 100, AgentScore: 0.9,
			})
		}
		if i >= 2 {
			cands = append(cands, minimap.Candidate{
				Agent: "jett", Role: minimap.RoleAttack, PX: 300, PY: 250, AgentScore: 0.9,
			})
		}
		if i < 3 {
			cands = append(cands, minimap.Candidate{
				Agent: "agent6", Role: minimap.RoleAttack, PX: 306, PY: 250, AgentScore: 0.9,
			})
		}
		detections[i] = cands
	}
	analysis, err := Analyze(context.Background(), testOptions(
		&sliceSource{frames: frames},
		&sequenceDetector{frames: detections},
	))
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if analysis.RosterStats == nil {
		t.Fatal("RosterStats is nil, want the remap report")
	}
	if analysis.RosterStats.RemappedObservations == 0 {
		t.Fatalf("RosterStats = %+v, want remapped observations", *analysis.RosterStats)
	}
	if !strings.Contains(strings.Join(analysis.Warnings, "\n"), "the roster bound kept") {
		t.Fatalf("Warnings = %v, want the roster-bound report", analysis.Warnings)
	}
}

// TestAnalyzeMergesSplitIDsIntoOnePlayer is the end-to-end version of the merge:
// a marker jumps further than the reacquire radius, gets a second ID from the
// tracker, and Analyze reports it under the first ID in every frame.
func TestAnalyzeMergesSplitIDsIntoOnePlayer(t *testing.T) {
	frames := make([]SourceFrame, 6)
	detections := make([][]minimap.Candidate, 6)
	for i := range frames {
		frames[i] = SourceFrame{TMs: int64(i) * 500, Image: testFrame(8, 8)}
		x := 100.0
		if i >= 3 {
			x = 300
		}
		detections[i] = detectOne("jett", minimap.RoleAttack, x, 100)
	}
	newOptions := func() Options {
		opts := testOptions(
			&sliceSource{frames: frames},
			&sequenceDetector{frames: detections},
		)
		opts.Tracking.MaxAge = 1
		return opts
	}

	// Without the roster bound the tracker's split is visible: a1, then a2.
	unbounded := newOptions()
	unbounded.MaxRoster = -1
	raw, err := Analyze(context.Background(), unbounded)
	if err != nil {
		t.Fatalf("Analyze without the bound: %v", err)
	}
	if got := raw.Frames[0].Agents[0].ID; got != "a1" {
		t.Fatalf("first frame ID = %q, want a1", got)
	}
	if got := raw.Frames[5].Agents[0].ID; got != "a2" {
		t.Fatalf("last frame ID = %q, want the split's a2", got)
	}

	// With the bound, the two non-overlapping same-agent tracks are one player.
	analysis, err := Analyze(context.Background(), newOptions())
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	for i, frame := range analysis.Frames {
		if len(frame.Agents) != 1 || frame.Agents[0].ID != "a1" {
			t.Fatalf("frame %d agents = %+v, want the split merged into a1", i, frame.Agents)
		}
	}
}

// TestTrimRosterRemapsAcrossRoundBoundaries pins the remap's time rule: an
// unselected ID's observation is attributed to the nearest kept same-role
// player by position alone. The kept player's history stops at frame 3 and the
// observations are 347 frames (almost six minutes at 1 fps) later, so any remap
// bounded by the merge window would have dropped every one of them. The offset
// is half the cm-derived remap gate, so the test also pins the spatial radius.
func TestTrimRosterRemapsAcrossRoundBoundaries(t *testing.T) {
	const frameCount = 400
	gate := rosterRemapGate(1, testUVPerCm)
	remappedX := 0.30 + gate*0.5
	frames := make([]Frame, frameCount)
	add := func(frame int, id, agent string, x, y float64) {
		frames[frame].Agents = append(frames[frame].Agents, TrackedAgent{
			ID: id, Role: minimap.RoleAttack, Agent: agent, X: x, Y: y, Score: 0.9,
		})
	}
	for frame := 0; frame < 4; frame++ {
		add(frame, "a1", "jett", 0.30, 0.30)
	}
	for frame := 350; frame < 353; frame++ {
		add(frame, "a2", "omen", remappedX, 0.30)
	}

	trimmed, stats := trimRoster(frames, 2, 1)
	for frame := 350; frame < 353; frame++ {
		if len(trimmed[frame].Agents) != 1 || trimmed[frame].Agents[0].ID != "a1" {
			t.Fatalf("frame %d agents = %+v, want the remapped a1", frame, trimmed[frame].Agents)
		}
		if got := trimmed[frame].Agents[0].X; math.Abs(got-remappedX) > 1e-9 {
			t.Fatalf("frame %d remapped position = %v, want the observation's %v", frame, got, remappedX)
		}
	}
	want := RosterStats{TrackIDs: 2, KeptPlayers: 1, RemappedObservations: 3, DroppedObservations: 0}
	if stats != want {
		t.Fatalf("stats = %+v, want %+v", stats, want)
	}
}

// TestTrimRosterFavoursCoverageOverDensity pins the selection rule: evidence is
// the covered round slots times the observations, so a player seen once in each
// of six slots beats one seen twelve times inside a single round, which is the
// choice the old observation count made the other way round.
func TestTrimRosterFavoursCoverageOverDensity(t *testing.T) {
	slotFrames := rosterSlotFrames(1)
	const slotCount = 6
	frames := make([]Frame, slotCount*slotFrames)
	for slot := 0; slot < slotCount; slot++ {
		frames[slot*slotFrames].Agents = append(frames[slot*slotFrames].Agents, TrackedAgent{
			ID: "wide", Role: minimap.RoleAttack, Agent: "neon", X: 0.2, Y: 0.2, Score: 0.9,
		})
	}
	for frame := 0; frame < 12; frame++ {
		frames[frame].Agents = append(frames[frame].Agents, TrackedAgent{
			ID: "dense", Role: minimap.RoleAttack, Agent: "sage", X: 0.8, Y: 0.8, Score: 0.9,
		})
	}

	trimmed, _ := trimRoster(frames, 2, 1)
	kept := map[string]bool{}
	for _, frame := range trimmed {
		for _, agent := range frame.Agents {
			kept[agent.ID] = true
		}
	}
	if !kept["wide"] || kept["dense"] {
		t.Fatalf("kept IDs = %v, want the six-slot wide player instead of the single-round dense one", kept)
	}
}

// TestTrimRosterKeepsCoverageOnALongWindow is the acceptance target for the real
// 45-minute measurements: of the observations the bound has to place, fewer than
// 30% may be dropped, and every kept player must still be present in at least
// 90% of the analyzed frames. The measured baseline was 82.81% coverage and
// 57.4% dropped, and the fix must not come near it.
//
// The analysis is 45 minutes at 1 fps with ten players whose tracks the tracker
// restarts after every eighth-frame gap (fragment IDs that merge), twenty
// three-frame label confusions near a player (remapped) and five far from the
// roster (dropped).
func TestTrimRosterKeepsCoverageOnALongWindow(t *testing.T) {
	const (
		frameCount  = 45 * 60
		playerCount = 10
		missMod     = 25
		segment     = 300
		segmentGap  = 8
	)
	homeX := func(i int) float64 { return 0.08 + 0.14*float64(i%5) }
	homeY := func(i int) float64 {
		if i >= 5 {
			return 0.75
		}
		return 0.2
	}
	roleOf := func(i int) string {
		if i >= 5 {
			return minimap.RoleDefense
		}
		return minimap.RoleAttack
	}

	frames := make([]Frame, frameCount)
	for f := 0; f < frameCount; f++ {
		for i := 0; i < playerCount; i++ {
			if (f+i*7)%missMod == 0 || f%segment < segmentGap {
				continue
			}
			frames[f].Agents = append(frames[f].Agents, TrackedAgent{
				ID:    fmt.Sprintf("p%d_%d", i, f/segment),
				Role:  roleOf(i),
				Agent: fmt.Sprintf("agent%d", i),
				X:     homeX(i) + 0.01*float64((f+i)%3),
				Y:     homeY(i),
				Score: 0.9,
			})
		}
	}
	addGhost := func(g int, x, y float64) {
		base := g % playerCount
		for f := 0; f < 3; f++ {
			frame := 100 + g*100 + f
			frames[frame].Agents = append(frames[frame].Agents, TrackedAgent{
				ID:    fmt.Sprintf("ghost%d", g),
				Role:  roleOf(base),
				Agent: fmt.Sprintf("ghostagent%d", g),
				X:     x, Y: y, Score: 0.9,
			})
		}
	}
	for g := 0; g < 20; g++ {
		base := g % playerCount
		addGhost(g, homeX(base)+0.02, homeY(base))
	}
	for g := 20; g < 25; g++ {
		addGhost(g, 0.95, 0.95)
	}

	trimmed, stats := trimRoster(frames, DefaultMaxRoster, 1)
	if stats.KeptPlayers != playerCount {
		t.Fatalf("kept %d players, want the %d real ones", stats.KeptPlayers, playerCount)
	}
	if want := 90 + 25; stats.TrackIDs != want {
		t.Fatalf("track IDs = %d, want %d", stats.TrackIDs, want)
	}
	placed := stats.RemappedObservations + stats.DroppedObservations
	if placed == 0 {
		t.Fatal("no observation needed placing, so the bound was not exercised")
	}
	if rate := float64(stats.DroppedObservations) / float64(placed); rate >= 0.30 {
		t.Fatalf("dropped %.1f%% of the observations needing placement, want below 30%%", rate*100)
	}

	seen := make(map[string]int, playerCount)
	for _, frame := range trimmed {
		for _, agent := range frame.Agents {
			seen[agent.ID]++
		}
	}
	for i := 0; i < playerCount; i++ {
		id := fmt.Sprintf("p%d_0", i)
		if got := float64(seen[id]) / float64(frameCount); got < 0.90 {
			t.Errorf("player %q covers %.1f%% of the window, want at least 90%%", id, got*100)
		}
	}
}

// TestHungarianPreventsGreedyIDSwap is the gridlock case the global solver
// exists for: the geometrically nearest pair (a1 with the defense marker) costs
// an agent penalty, and taking it first would force the attack marker onto a2,
// swapping two IDs. The minimum-cost assignment keeps each marker on its own
// track.
func TestHungarianPreventsGreedyIDSwap(t *testing.T) {
	transform := minimap.Transform{Size: 400}
	tr := newTracker(TrackingOptions{MaxAge: 2}, 2, testTrackingMap())
	tr.updateAt(0, 0, []minimap.Candidate{
		{Agent: "jett", Role: minimap.RoleAttack, PX: 100, PY: 100},
		{Agent: "omen", Role: minimap.RoleDefense, PX: 200, PY: 200},
	}, transform)

	got := tr.updateAt(1, testTMs(1, 2), []minimap.Candidate{
		{Agent: "omen", Role: minimap.RoleDefense, PX: 194, PY: 200},
		{Agent: "jett", Role: minimap.RoleAttack, PX: 113, PY: 100},
	}, transform)
	byID := make(map[string]string, len(got))
	for _, agent := range got {
		byID[agent.ID] = agent.Agent
	}
	if len(got) != 2 || byID["a1"] != "jett" || byID["a2"] != "omen" {
		t.Fatalf("assignment = %v, want a1=jett and a2=omen without a swap", byID)
	}
}

// TestReacquireRespectsAgentMobility pins the reacquire radii: a mobility agent
// keeps an ID across a jump no normal agent may claim, and a normal agent that
// reappears far away still starts a new ID.
func TestReacquireRespectsAgentMobility(t *testing.T) {
	transform := minimap.Transform{Size: 400}
	gate := trackerGatePx(2, transform.Size)
	// A mobility agent reacquires up to 4x the physical gate; a normal agent
	// only 2x.
	jump := gate * 3.3
	jett := newTracker(TrackingOptions{MaxAge: 2}, 2, testTrackingMap())
	jett.updateAt(0, 0, detectOne("jett", minimap.RoleAttack, 100, 100), transform)
	if got := jett.updateAt(1, testTMs(1, 2), detectOne("jett", minimap.RoleAttack, 100+jump, 100), transform); len(got) != 1 || got[0].ID != "a1" {
		t.Fatalf("mobility jump IDs = %+v, want the continued a1", got)
	}

	sova := newTracker(TrackingOptions{MaxAge: 2}, 2, testTrackingMap())
	sova.updateAt(0, 0, detectOne("sova", minimap.RoleAttack, 100, 100), transform)
	got := sova.updateAt(1, testTMs(1, 2), detectOne("sova", minimap.RoleAttack, 100+jump, 100), transform)
	if len(got) != 1 || got[0].ID == "a1" {
		t.Fatalf("normal jump IDs = %+v, want a new ID", got)
	}
	if sova.nextID != 2 {
		t.Fatalf("issued IDs = %d, want 2", sova.nextID)
	}
}

// TestMergeRosterRejectsShortGapTeleportForNormalAgent pins the merge guard
// against the world-cm mobility envelope: two same-agent non-mobility tracks
// four seconds apart farther than a live round can cover are two mislabeled
// players, while a jump inside the envelope, a mobility agent and a long gap
// all merge.
func TestMergeRosterRejectsShortGapTeleportForNormalAgent(t *testing.T) {
	const fps = 2.0
	spec := replay.DefaultMobilitySpec()
	envelopeCm := spec.BaseSpeedCmPerSec.KnifeRun*rosterTeleportGapSeconds + spec.TrackerMarginCm
	makeFrames := func(agent string, jumpCm float64) []Frame {
		frames := make([]Frame, 34)
		for frame := 0; frame <= 3; frame++ {
			frames[frame].TMs = int64(frame) * 500
			frames[frame].Agents = []TrackedAgent{{
				ID: "a1", Role: minimap.RoleAttack, Agent: agent, X: 0.10, Y: 0.10, Score: 0.9,
			}}
		}
		frames[11].TMs = 5500
		frames[11].Agents = []TrackedAgent{{
			ID: "a2", Role: minimap.RoleAttack, Agent: agent,
			X: 0.10 + jumpCm*testUVPerCm, Y: 0.10, Score: 0.9,
		}}
		return frames
	}

	// a1 ends at frame 3 (1.5 s), a2 starts at frame 11 (5.5 s): four seconds
	// apart and beyond the ground the envelope covers.
	if got := trimmedIDs(t, makeFrames("sova", envelopeCm*1.4), fps); len(got) != 2 || !got["a1"] || !got["a2"] {
		t.Fatalf("short-gap teleport kept IDs = %v, want a1 and a2 separate", got)
	}
	// The same jump inside the envelope is legitimate movement.
	if got := trimmedIDs(t, makeFrames("sova", envelopeCm*0.7), fps); len(got) != 1 || !got["a1"] {
		t.Fatalf("in-envelope jump kept IDs = %v, want the merged a1", got)
	}
	// A mobility agent may cover the longer jump.
	if got := trimmedIDs(t, makeFrames("raze", envelopeCm*1.4), fps); len(got) != 1 || !got["a1"] {
		t.Fatalf("mobility jump kept IDs = %v, want the merged a1", got)
	}
	// A gap past one live round merges again, which is the round-boundary case.
	long := makeFrames("sova", envelopeCm*1.4)
	for frame := 4; frame < len(long); frame++ {
		long[frame] = Frame{TMs: int64(frame) * 500}
	}
	long[33] = Frame{TMs: 16500, Agents: []TrackedAgent{{
		ID: "a2", Role: minimap.RoleAttack, Agent: "sova", X: 0.10 + envelopeCm*1.4*testUVPerCm, Y: 0.10, Score: 0.9,
	}}}
	if got := trimmedIDs(t, long, fps); len(got) != 1 || !got["a1"] {
		t.Fatalf("long-gap kept IDs = %v, want the merged a1", got)
	}
}
