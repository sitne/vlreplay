package nativeui

// Tests for the four ported WebView layers (layers.go): the shot tracers and
// their fade, the movement trails' sampling and splitting, the vision cone fill,
// the layer-visibility flags, real-replay pixel assertions on the replay screen,
// and the export snapshot carrying the layers.

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
)

// testPathsForBench is testPaths for a benchmark: the resolved sibling
// workspaces with a throwaway data directory.
func testPathsForBench(b *testing.B) config.Paths {
	b.Helper()
	paths := config.Resolve("")
	paths.DataDir = b.TempDir()
	return paths
}

// layerTestFrame builds a frame with alive players at the given slots, team
// defenders for slots 0–4 and attackers for 5–9.
func layerTestFrame(tMs int64, slots ...int) *replay.FrameState {
	frame := &replay.FrameState{TMs: tMs}
	for i, slot := range slots {
		team := teamDefender
		if slot >= 5 {
			team = teamAttacker
		}
		frame.Players = append(frame.Players, replay.PlayerLiveState{
			Player: replay.Player{Slot: slot},
			Team:   team,
			Alive:  true,
			Pose: replay.Pose{
				Valid: true,
				X:     float64(i) * 100,
				Y:     float64(i) * 100,
			},
		})
	}
	return frame
}

// straightPose is a sampler whose slot 0 walks +X at 1 cm per ms, for the trail
// tests. Other slots are invalid.
func straightPose(tMs float64) []replay.Pose {
	poses := make([]replay.Pose, 10)
	poses[0] = replay.Pose{Valid: true, X: tMs, Y: 0}
	return poses
}

// TestTracerAlpha checks the 260 ms fade at its ends and middle.
func TestTracerAlpha(t *testing.T) {
	cases := []struct {
		age  float64
		want float64
	}{
		{0, 1},
		{65, 0.75},
		{130, 0.5},
		{195, 0.25},
		{260, 0},
		{300, 0},
		{-10, 1},
		{math.NaN(), 0},
	}
	for _, tc := range cases {
		if got := tracerAlpha(tc.age); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("tracerAlpha(%v) = %v, want %v", tc.age, got, tc.want)
		}
	}
}

// TestBuildShotVisuals checks the tracer geometry copies renderer §7's fallbacks:
// a target wins, a direction is the fallback, and a shot with neither is dropped.
func TestBuildShotVisuals(t *testing.T) {
	frame := &replay.FrameState{TMs: 1000, RecentShots: []replay.ShotEvent{
		{T: 1000, Origin: []float64{100, 200, 0}, Target: []float64{300, 400, 0}},
		{T: 900, Origin: []float64{10, 20, 0}, Dir: []float64{1, 0, 0}},
		{T: 950, Origin: []float64{5, 6, 0}},
		{T: 980, Origin: []float64{math.NaN(), 0}},
	}}
	shots := buildShotVisuals(frame)
	if len(shots) != 2 {
		t.Fatalf("shot visuals = %+v, want the two drawable shots", shots)
	}
	if !shots[0].hasTarget || shots[0].targetX != 300 || shots[0].targetY != 400 {
		t.Errorf("target shot = %+v, want its target", shots[0])
	}
	if shots[1].hasTarget || !shots[1].hasDir || shots[1].dirX != 1 {
		t.Errorf("direction shot = %+v, want its direction", shots[1])
	}
	if got := buildShotVisuals(&replay.FrameState{}); got != nil {
		t.Errorf("an empty frame's shots = %v, want nil", got)
	}
}

// TestBuildTrailLinesStraight checks a straight six-second movement becomes one
// polyline of 100 ms samples, clamped to the round reset.
func TestBuildTrailLinesStraight(t *testing.T) {
	frame := layerTestFrame(6000, 0)
	lines := buildTrailLines(frame, 0, straightPose)
	if len(lines) != 1 {
		t.Fatalf("trail lines = %d, want one polyline", len(lines))
	}
	if got, want := len(lines[0].points), 61; got != want {
		t.Errorf("polyline points = %d, want %d samples", got, want)
	}
	if lines[0].team != teamDefender {
		t.Errorf("trail team = %q, want defender", lines[0].team)
	}
	if first, last := lines[0].points[0], lines[0].points[len(lines[0].points)-1]; first[0] != 0 || last[0] != 6000 {
		t.Errorf("trail spans %v..%v, want 0..6000", first, last)
	}

	// The round reset clamps the window: six seconds at 10 s with a 5 s reset
	// is five seconds of samples.
	lines = buildTrailLines(layerTestFrame(10000, 0), 5000, straightPose)
	if len(lines) != 1 || lines[0].points[0][0] != 5000 {
		t.Fatalf("reset-clamped trail = %+v, want it to start at 5000", lines)
	}
	if got, want := len(lines[0].points), 51; got != want {
		t.Errorf("reset-clamped points = %d, want %d", got, want)
	}

	// A frame with no living player has no trails at all.
	if lines := buildTrailLines(layerTestFrame(6000), 0, straightPose); lines != nil {
		t.Errorf("trails without a living player = %+v, want nil", lines)
	}
}

// TestBuildTrailLinesSplitOnTeleport checks a jump above 800 cm starts a new
// polyline, as the WebView's samplers split.
func TestBuildTrailLinesSplitOnTeleport(t *testing.T) {
	sampler := func(tMs float64) []replay.Pose {
		x := tMs
		if tMs >= 3000 {
			x += 5000 // a teleport at 3000 ms
		}
		poses := make([]replay.Pose, 10)
		poses[0] = replay.Pose{Valid: true, X: x}
		return poses
	}
	lines := buildTrailLines(layerTestFrame(6000, 0), 0, sampler)
	if len(lines) != 2 {
		t.Fatalf("trail lines = %d, want a split at the teleport", len(lines))
	}
	if got, want := len(lines[0].points), 30; got != want {
		t.Errorf("pre-teleport points = %d, want %d", got, want)
	}
	if got, want := len(lines[1].points), 31; got != want {
		t.Errorf("post-teleport points = %d, want %d", got, want)
	}
}

// TestBuildTrailLinesSplitOnGap checks invalid pose samples end the current
// polyline and the next valid sample starts a new one.
func TestBuildTrailLinesSplitOnGap(t *testing.T) {
	sampler := func(tMs float64) []replay.Pose {
		poses := make([]replay.Pose, 10)
		if tMs < 3000 || tMs > 3200 {
			poses[0] = replay.Pose{Valid: true, X: tMs}
		}
		return poses
	}
	lines := buildTrailLines(layerTestFrame(6000, 0), 0, sampler)
	if len(lines) != 2 {
		t.Fatalf("trail lines = %d, want a split at the invalid samples", len(lines))
	}
	if got, want := len(lines[0].points), 30; got != want {
		t.Errorf("points before the gap = %d, want %d", got, want)
	}
	if got, want := len(lines[1].points), 28; got != want {
		t.Errorf("points after the gap = %d, want %d", got, want)
	}
}

// TestBuildTrailLinesAliveOnly checks only the frame's living players get a
// trail, even when the pose source has samples for everyone.
func TestBuildTrailLinesAliveOnly(t *testing.T) {
	sampler := func(tMs float64) []replay.Pose {
		poses := make([]replay.Pose, 10)
		for slot := range poses {
			poses[slot] = replay.Pose{Valid: true, X: tMs, Y: float64(slot) * 1000}
		}
		return poses
	}
	frame := layerTestFrame(6000, 3)
	lines := buildTrailLines(frame, 0, sampler)
	if len(lines) != 1 {
		t.Fatalf("trail lines = %d, want only the living player's", len(lines))
	}
	for _, point := range lines[0].points {
		if point[1] != 3000 {
			t.Fatalf("trail point = %v, want the living slot's y=3000", point)
		}
	}
}

// TestBuildFrameLayersFlags checks the layer toggles gate the geometry: vision
// off builds no cones, trails off (or no sampler) builds no polylines, 壁遮蔽 off
// leaves the cones unoccluded, and no map or frame builds nothing.
func TestBuildFrameLayersFlags(t *testing.T) {
	frame := layerTestFrame(6000, 0, 5)
	mapAsset := testMapAsset()

	bothOff := buildFrameLayers(frame, mapAsset, renderDisplay{hideVision: true, hideTrails: true}, nil, 0, nil)
	if len(bothOff.cones) != 0 || len(bothOff.trails) != 0 {
		t.Errorf("layers with both toggles off = %+v, want empty", bothOff)
	}

	cones := buildFrameLayers(frame, mapAsset, renderDisplay{}, nil, 0, nil)
	if len(cones.cones) != 2 {
		t.Errorf("cones = %d, want one per living player", len(cones.cones))
	}
	for _, cone := range cones.cones {
		if len(cone.points) != visionRayCount+1 {
			t.Errorf("cone points = %d, want %d", len(cone.points), visionRayCount+1)
		}
	}

	bothPose := func(tMs float64) []replay.Pose {
		poses := make([]replay.Pose, 10)
		for _, slot := range []int{0, 5} {
			poses[slot] = replay.Pose{Valid: true, X: tMs, Y: float64(slot) * 100}
		}
		return poses
	}
	trails := buildFrameLayers(frame, mapAsset, renderDisplay{hideVision: true}, nil, 0, bothPose)
	if len(trails.trails) != 2 {
		t.Errorf("trails = %d, want one per living player", len(trails.trails))
	}
	if got := buildFrameLayers(frame, mapAsset, renderDisplay{}, nil, 0, nil); len(got.trails) != 0 {
		t.Error("a nil pose sampler still built trails")
	}
	if got := buildFrameLayers(nil, mapAsset, renderDisplay{}, nil, 0, straightPose); len(got.cones) != 0 || len(got.trails) != 0 {
		t.Error("a nil frame built layers")
	}
	if got := buildFrameLayers(frame, nil, renderDisplay{}, nil, 0, straightPose); len(got.cones) != 0 || len(got.trails) != 0 {
		t.Error("a nil map built layers")
	}
}

// wallAboveMask is a mask with a wall block above the map's centre, for the
// 壁遮蔽 toggle test: a cone facing raw -V from (0.5, 0.5) hits it.
func wallAboveMask() *wallMask {
	const size = 100
	m := &wallMask{size: size, solid: make([]uint8, size*size)}
	for y := 35; y < 45; y++ {
		for x := 40; x < 60; x++ {
			m.solid[y*size+x] = 1
		}
	}
	return m
}

// TestBuildFrameLayersWallOcclusion checks 壁遮蔽 off gives the cones their full
// range while on clamps them at the mask.
func TestBuildFrameLayersWallOcclusion(t *testing.T) {
	frame := layerTestFrame(1000, 0)
	frame.Players[0].Pose.Yaw = 0 // on testMapAsset, yaw 0 faces raw -V
	mask := wallAboveMask()
	middleDist := func(layers frameLayers) float64 {
		cone := layers.cones[0]
		mid := cone.points[1+visionRayCount/2]
		return math.Hypot(mid.u-cone.points[0].u, mid.v-cone.points[0].v)
	}

	blocked := buildFrameLayers(frame, testMapAsset(), renderDisplay{}, mask, 0, nil)
	open := buildFrameLayers(frame, testMapAsset(), renderDisplay{ignoreWalls: true}, mask, 0, nil)
	if len(blocked.cones) != 1 || len(open.cones) != 1 {
		t.Fatalf("cones = %d/%d, want one each", len(blocked.cones), len(open.cones))
	}
	if !(middleDist(blocked) < middleDist(open)) {
		t.Errorf("occluded middle ray = %v, want shorter than the unoccluded %v",
			middleDist(blocked), middleDist(open))
	}
	if math.Abs(middleDist(open)-visionRangeUV) > 1e-9 {
		t.Errorf("unoccluded middle ray = %v, want the full range %v", middleDist(open), visionRangeUV)
	}
}

// coneTestSession is a session over the synthetic map with one player's cone,
// for the painter's pixel assertions.
func coneTestSession() *replaySession {
	p := &replaySession{mapAsset: testMapAsset(), rotation: 0, visual: &frameVisual{}}
	pts := computeVisionConeRawUV(0.5, 0.5, -math.Pi/2, visionFOVRad, visionRangeUV,
		nil, visionRayCount, nil)
	p.visual.cones = []visionCone{{team: teamDefender, points: pts}}
	return p
}

// TestVisionConePixels checks the cone painter draws pixels, the toggle removes
// them, and the two teams' cones differ in hue.
func TestVisionConePixels(t *testing.T) {
	p := coneTestSession()
	paint := func(pt *ui.Painter, r ui.Rect) {
		drawVisionCones(p, pt, newMapViewport(r))
	}
	on := renderPaint(t, 360, 360, paint)
	if got := paintedPixels(on); got == 0 {
		t.Fatal("the vision cone painted no pixels")
	}
	p.display.hideVision = true
	if got := paintedPixels(renderPaint(t, 360, 360, paint)); got != 0 {
		t.Errorf("vision off still painted %d pixels", got)
	}
	p.display.hideVision = false

	// An attacker's cone differs in colour from a defender's at the same spot.
	attacker := coneTestSession()
	attacker.visual.cones[0].team = teamAttacker
	defender := renderPaint(t, 360, 360, func(pt *ui.Painter, r ui.Rect) {
		drawVisionCones(p, pt, newMapViewport(r))
	})
	attack := renderPaint(t, 360, 360, func(pt *ui.Painter, r ui.Rect) {
		drawVisionCones(attacker, pt, newMapViewport(r))
	})
	if frameDiff(defender, attack) <= 0 {
		t.Error("the defender and attacker cones painted the same pixels")
	}
}

// TestMovementTrailPixels checks the trail painter draws the polyline and the
// toggle draws nothing.
func TestMovementTrailPixels(t *testing.T) {
	p := &replaySession{
		mapAsset: testMapAsset(),
		rotation: 0,
		visual: &frameVisual{trails: []trailLine{{
			team:   teamAttacker,
			points: [][2]float64{{-5000, 0}, {0, 0}, {5000, 0}},
		}}},
	}
	paint := func(pt *ui.Painter, r ui.Rect) {
		drawMovementTrails(p, pt, newMapViewport(r))
	}
	if got := paintedPixels(renderPaint(t, 360, 360, paint)); got == 0 {
		t.Fatal("the movement trail painted no pixels")
	}
	p.display.hideTrails = true
	if got := paintedPixels(renderPaint(t, 360, 360, paint)); got != 0 {
		t.Errorf("trails off still painted %d pixels", got)
	}
}

// TestShotTracerPixels checks the tracer painter draws a line and a target dot
// while the shot is fresh, fades out past 260 ms, and draws nothing when the
// toggle is off.
func TestShotTracerPixels(t *testing.T) {
	p := &replaySession{
		mapAsset: testMapAsset(),
		rotation: 0,
		visual: &frameVisual{
			tMs: 1000,
			shots: []shotVisual{{
				tMs:     1000,
				originX: 0, originY: 0,
				targetX: 3000, targetY: 3000,
				hasTarget: true,
			}},
		},
	}
	paint := func(pt *ui.Painter, r ui.Rect) {
		drawShotTracers(p, pt, newMapViewport(r))
	}
	fresh := renderPaint(t, 360, 360, paint)
	if got := paintedPixels(fresh); got == 0 {
		t.Fatal("a fresh tracer painted no pixels")
	}
	p.display.hideTracers = true
	if got := paintedPixels(renderPaint(t, 360, 360, paint)); got != 0 {
		t.Errorf("tracers off still painted %d pixels", got)
	}
	p.display.hideTracers = false

	// At 130 ms the tracer is half faded but still drawn; at 260 ms it is gone.
	p.visual.tMs = 1130
	half := renderPaint(t, 360, 360, paint)
	if frameDiff(fresh, half) <= 0 {
		t.Error("the tracer did not fade at 130 ms")
	}
	p.visual.tMs = 1260
	if got := paintedPixels(renderPaint(t, 360, 360, paint)); got != 0 {
		t.Errorf("a 260 ms old tracer still painted %d pixels", got)
	}
}

// TestDirectionTracerPixels checks a tracer without a target uses the direction
// fallback and draws no target dot, while a shot with no geometry paints
// nothing.
func TestDirectionTracerPixels(t *testing.T) {
	p := &replaySession{
		mapAsset: testMapAsset(),
		rotation: 0,
		visual: &frameVisual{
			tMs: 0,
			shots: []shotVisual{{
				originX: 0, originY: 0,
				dirX: 0.5, dirY: 0.5,
				hasDir: true,
			}},
		},
	}
	dirOnly := renderPaint(t, 360, 360, func(pt *ui.Painter, r ui.Rect) {
		drawShotTracers(p, pt, newMapViewport(r))
	})
	if got := paintedPixels(dirOnly); got == 0 {
		t.Fatal("a direction-only tracer painted no pixels")
	}
	p.visual.shots[0].hasDir = false
	if got := paintedPixels(renderPaint(t, 360, 360, func(pt *ui.Painter, r ui.Rect) {
		drawShotTracers(p, pt, newMapViewport(r))
	})); got != 0 {
		t.Errorf("a tracer with neither target nor direction painted %d pixels", got)
	}
}

// TestPortedLayersOnRealReplay checks the three visible layers on a real replay
// screen: the cone and trail toggles change the map's pixels, and a frame at a
// real shot shows tracers until they are turned off.
func TestPortedLayersOnRealReplay(t *testing.T) {
	h := newDialogHarness(t, 1280, 860)
	p := h.app.rep
	if p.visual == nil {
		t.Fatal("the replay screen has no prepared frame")
	}
	if len(p.visual.cones) == 0 {
		t.Fatalf("the mid-round frame has no vision cone; texts: %q", h.tt.Texts())
	}
	before := h.tt.Image()
	h.app.settings.layers.showVision = false
	h.app.applyDisplayToOpenReplay()
	h.tt.Frame()
	h.tt.Frame()
	if diff := frameDiff(before, h.tt.Image()); diff <= 0 {
		t.Error("hiding the vision cones did not change the map pixels")
	}
	// 壁遮蔽 off changes the cones too (walls no longer clamp them).
	h.app.settings.layers.showVision = true
	h.app.settings.layers.wallOcclusion = false
	h.app.applyDisplayToOpenReplay()
	h.tt.Frame()
	h.tt.Frame()
	unoccluded := h.tt.Image()
	if frameDiff(before, unoccluded) <= 0 {
		t.Error("turning 壁遮蔽 off did not change the cones")
	}
	h.app.settings.layers.wallOcclusion = true
	h.app.applyDisplayToOpenReplay()
	h.tt.Frame()
	h.tt.Frame()

	// Trails: the default is off, so turning them on paints movement.
	h.app.settings.layers.showTrails = true
	h.app.applyDisplayToOpenReplay()
	h.tt.Frame()
	h.tt.Frame()
	withTrails := h.tt.Image()
	if len(p.visual.trails) == 0 {
		t.Fatalf("no movement trail in the last 6 s; texts: %q", h.tt.Texts())
	}
	if diff := frameDiff(before, withTrails); diff <= 0 {
		t.Error("turning the movement trails on did not change the map pixels")
	}
	h.app.settings.layers.showTrails = false
	h.app.applyDisplayToOpenReplay()
	h.tt.Frame()

	// Tracers: seek to a real shot in the showing round.
	var shot *replay.ShotEvent
	for i := range p.bundle.Shots {
		candidate := &p.bundle.Shots[i]
		if candidate.Round == p.roundIndex && candidate.T >= p.bundle.Rounds[p.roundIndex].ResetMs {
			shot = candidate
			break
		}
	}
	if shot == nil {
		t.Skip("the replay's showing round has no shot to draw a tracer for")
	}
	p.clock.seek(float64(shot.T)+5, h.tt.Now())
	h.tt.Frame()
	if len(p.visual.shots) == 0 {
		t.Fatalf("no tracer at the shot time %d", shot.T)
	}
	withTracers := h.tt.Image()
	h.app.settings.layers.showTracers = false
	h.app.applyDisplayToOpenReplay()
	h.tt.Frame()
	h.tt.Frame()
	if diff := frameDiff(withTracers, h.tt.Image()); diff <= 0 {
		t.Error("hiding the shot tracers did not change the map pixels")
	}
}

// TestExportSnapshotCarriesLayers checks the video export snapshot builds and
// paints the ported layers: the scene carries the wall mask, the frames carry
// cones and trails when their toggles are on, and the rendered export frame
// differs when the layers are switched off.
func TestExportSnapshotCarriesLayers(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	if p == nil || p.bundle == nil || len(p.bundle.Rounds) == 0 || p.mapAsset == nil {
		t.Skip("the replay has no map asset to build cones for")
	}
	round := p.bundle.Rounds[p.roundIndex]
	span := normalizeSpan(float64(round.ResetMs), float64(round.ResetMs)+2000,
		p.roundIndex, p.roundIndex)

	h.app.settings.layers.showTrails = true
	h.app.applyDisplayToOpenReplay()
	settings := exportSettings{width: 1280, height: 720, fps: 30, quality: "discord",
		includeDrawings: true, includeHUD: true, includeKillFeed: true}
	layersOn, err := h.app.buildExportSnapshotSpan(p, settings, span)
	if err != nil {
		t.Fatalf("buildExportSnapshotSpan(layers on): %v", err)
	}
	if layersOn.scene.wallMask == nil {
		t.Error("the export scene has no wall mask for the real map")
	}
	frame := layersOn.frameAt(len(layersOn.frames) / 2)
	if len(frame.visual.cones) == 0 {
		t.Fatal("the export frame has no vision cones")
	}
	if len(frame.visual.trails) == 0 {
		t.Fatal("the export frame has no movement trails with 移動トレイル on")
	}
	onImage := renderExportFrame(layersOn, frame)

	// The same frame with the layers off renders different pixels.
	h.app.settings.layers.showVision = false
	h.app.settings.layers.showTrails = false
	h.app.settings.layers.showTracers = false
	h.app.applyDisplayToOpenReplay()
	layersOff, err := h.app.buildExportSnapshotSpan(p, settings, span)
	if err != nil {
		t.Fatalf("buildExportSnapshotSpan(layers off): %v", err)
	}
	offFrame := layersOff.frameAt(len(layersOff.frames) / 2)
	offImage := renderExportFrame(layersOff, offFrame)
	if diff := frameDiff(onImage, offImage); diff <= 0 {
		t.Error("the exported frame did not change when the ported layers were turned off")
	}
}

// TestLayerCapture writes replay-screen frames with each ported layer toggled,
// for a human to look at. It skips without V2T_LAYER_CAPTURE, so the suite stays
// quiet.
func TestLayerCapture(t *testing.T) {
	dir := os.Getenv("V2T_LAYER_CAPTURE")
	if dir == "" {
		t.Skip("set V2T_LAYER_CAPTURE to write layer capture frames")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create capture dir: %v", err)
	}
	h := newDialogHarness(t, 1280, 860)
	p := h.app.rep
	seek := func(name string) {
		h.tt.Frame()
		writeCapture(t, filepath.Join(dir, name), h.tt.Image())
	}
	// Vision cones with and without wall occlusion, then without trails.
	h.app.settings.layers.showTrails = true
	h.app.applyDisplayToOpenReplay()
	seek("layers-default.png")
	h.app.settings.layers.wallOcclusion = false
	h.app.applyDisplayToOpenReplay()
	seek("layers-no-wall-occlusion.png")
	h.app.settings.layers.wallOcclusion = true
	h.app.settings.layers.showTrails = false
	h.app.applyDisplayToOpenReplay()
	seek("layers-no-trails.png")
	// A tracer at a real shot.
	for i := range p.bundle.Shots {
		shot := &p.bundle.Shots[i]
		if shot.Round == p.roundIndex {
			p.clock.seek(float64(shot.T)+5, h.tt.Now())
			seek("layers-tracer.png")
			break
		}
	}
}

// coneBenchSession is a session with ten cones spread over the synthetic map,
// for the paint benchmarks.
func coneBenchSession() *replaySession {
	p := &replaySession{mapAsset: testMapAsset(), rotation: 0, visual: &frameVisual{}}
	mask := realSizeMask()
	for i := 0; i < 10; i++ {
		origin := worldToRawUV(float64(i-5)*1200, float64(i-5)*1200, p.mapAsset)
		pts := computeVisionConeRawUV(origin.u, origin.v, float64(i)*0.6,
			visionFOVRad, visionRangeUV, mask, visionRayCount, nil)
		team := teamDefender
		if i >= 5 {
			team = teamAttacker
		}
		p.visual.cones = append(p.visual.cones, visionCone{team: team, points: pts})
	}
	return p
}

// paintConeFrame renders one 1280×860 frame of the cone layer, or of nothing
// when hide is set, so the two benchmarks' difference is the layer's paint cost.
func paintConeFrame(b *testing.B, hide bool) {
	b.Helper()
	p := coneBenchSession()
	p.display.hideVision = hide
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		img := ui.Render(func(c *ui.Context) {
			c.SetTheme(newTheme())
			ui.Box(c).Fill().Children(func() {
				ui.Box(c).Fill().Draw(func(pt *ui.Painter, r ui.Rect) {
					pt.Fill(r, ui.Hex(colorBGDeep), 0)
					drawVisionCones(p, pt, newMapViewport(r))
				})
			})
		}, 1280, 860, 1)
		if img == nil {
			b.Fatal("ui.Render returned no frame")
		}
	}
}

// BenchmarkPaintConesOn measures painting the ten-cone layer.
func BenchmarkPaintConesOn(b *testing.B) { paintConeFrame(b, false) }

// BenchmarkPaintConesOff is the same frame with the layer hidden: the baseline
// the paint cost is measured against.
func BenchmarkPaintConesOff(b *testing.B) { paintConeFrame(b, true) }

// BenchmarkCastRayToWall measures one ray walk through a real-sized mask, the
// core of the cone build: 34 rays per player, up to 10 players per frame.
func BenchmarkCastRayToWall(b *testing.B) {
	mask := wallAboveMask()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		angle := float64(i%360) * math.Pi / 180
		castRayToWall(0.5, 0.5, angle, visionRangeUV, mask, nil)
	}
}

// BenchmarkVisionConesFrame measures building the ten cones of a frame.
func BenchmarkVisionConesFrame(b *testing.B) {
	frame := layerTestFrame(6000, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9)
	mask := wallAboveMask()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := buildVisionCones(frame, testMapAsset(), mask, nil); len(got) != 10 {
			b.Fatalf("cones = %d, want 10", len(got))
		}
	}
}

// realSizeMask is a 512 mask with scattered wall blocks, so a ray walks the
// same ~90 one-pixel steps a real map's mask makes over the 0.175 range.
func realSizeMask() *wallMask {
	m := &wallMask{size: wallMaskSize, solid: make([]uint8, wallMaskSize*wallMaskSize)}
	for y := 0; y < wallMaskSize; y++ {
		for x := 0; x < wallMaskSize; x++ {
			if (x/8+y/8)%11 == 0 {
				m.solid[y*wallMaskSize+x] = 1
			}
		}
	}
	return m
}

// BenchmarkVisionConesFrameRealMask measures the ten-cone build with a
// real-sized (512×512) mask, the once-per-frame cost the map pays when 視界コーン
// and 壁遮蔽 are on.
func BenchmarkVisionConesFrameRealMask(b *testing.B) {
	frame := layerTestFrame(6000, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9)
	mask := realSizeMask()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := buildVisionCones(frame, testMapAsset(), mask, nil); len(got) != 10 {
			b.Fatalf("cones = %d, want 10", len(got))
		}
	}
}

// BenchmarkTrailLinesFrame measures sampling six seconds of ten players and
// building their polylines.
func BenchmarkTrailLinesFrame(b *testing.B) {
	frame := layerTestFrame(6000, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9)
	sampler := func(tMs float64) []replay.Pose {
		poses := make([]replay.Pose, 10)
		for slot := range poses {
			poses[slot] = replay.Pose{Valid: true, X: tMs, Y: float64(slot) * 100}
		}
		return poses
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := buildTrailLines(frame, 0, sampler); len(got) != 10 {
			b.Fatalf("trails = %d, want 10", len(got))
		}
	}
}

// benchmarkReplaySession opens the local library's first vlrr replay and seeks
// mid-round, for the end-to-end prepare benchmarks. It skips without a local
// replay.
func benchmarkReplaySession(b *testing.B) *replaySession {
	b.Helper()
	paths := testPathsForBench(b)
	a := New(paths)
	var id string
	for _, item := range a.items {
		if item.Source == library.SourceVLRR {
			id = item.ID
			break
		}
	}
	if id == "" {
		b.Skip("no vlrr replay in the local library")
	}
	if err := a.Open(id); err != nil {
		b.Fatalf("Open(%q): %v", id, err)
	}
	p := a.rep
	if p == nil || p.bundle == nil || len(p.bundle.Rounds) == 0 || p.mapAsset == nil {
		b.Skip("the replay has no map to prepare")
	}
	round := p.bundle.Rounds[0]
	p.clock.seek(float64(round.ResetMs+round.EndMs)/2, time.Now())
	p.wallMask = a.wallMaskFor(p.mapAsset)
	p.prepare(p.clock.T())
	return p
}

// BenchmarkPrepareRealReplayDefault measures one real frame's prepare with the
// app's default layers: vision cones and wall occlusion on, trails off.
func BenchmarkPrepareRealReplayDefault(b *testing.B) {
	p := benchmarkReplaySession(b)
	p.display = renderDisplay{abilityScale: 1, hideTrails: true}
	tMs := p.clock.T()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.frameSet = false
		p.prepare(tMs)
	}
}

// BenchmarkPrepareRealReplayTrails measures the same prepare with the movement
// trails (and therefore six seconds of pose sampling) added.
func BenchmarkPrepareRealReplayTrails(b *testing.B) {
	p := benchmarkReplaySession(b)
	p.display = renderDisplay{abilityScale: 1, hideTrails: false}
	tMs := p.clock.T()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.frameSet = false
		p.prepare(tMs)
	}
}

// BenchmarkPrepareRealReplayNoLayers measures the prepare with the cones and
// trails both off, the baseline the layers' cost is reported against.
func BenchmarkPrepareRealReplayNoLayers(b *testing.B) {
	p := benchmarkReplaySession(b)
	p.display = renderDisplay{abilityScale: 1, hideVision: true, hideTrails: true}
	tMs := p.clock.T()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.frameSet = false
		p.prepare(tMs)
	}
}
