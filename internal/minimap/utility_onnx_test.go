package minimap

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
)

type utilityTestRunner struct {
	output   []float32
	dims     []int64
	runErr   error
	closeErr error
	runs     int
	closed   bool
}

func (r *utilityTestRunner) Run(input []float32, shape []int64) ([]float32, []int64, error) {
	r.runs++
	if r.runErr != nil {
		return nil, nil, r.runErr
	}
	return r.output, r.dims, nil
}

func (r *utilityTestRunner) Close() error {
	r.closed = true
	return r.closeErr
}

type syntheticYOLOAnchor struct {
	cx, cy, w, h float32
	classIdx     int
	conf         float32
}

func buildSyntheticYOLOTensor(numClasses int, anchors []syntheticYOLOAnchor, transposed bool) ([]float32, []int64) {
	channels := 4 + numClasses
	n := len(anchors)
	data := make([]float32, channels*n)
	set := func(c, i int, v float32) {
		if transposed {
			data[i*channels+c] = v
		} else {
			data[c*n+i] = v
		}
	}
	for i, a := range anchors {
		set(0, i, a.cx)
		set(1, i, a.cy)
		set(2, i, a.w)
		set(3, i, a.h)
		if a.classIdx >= 0 && a.classIdx < numClasses {
			set(4+a.classIdx, i, a.conf)
		}
	}
	if transposed {
		return data, []int64{1, int64(n), int64(channels)}
	}
	return data, []int64{1, int64(channels), int64(n)}
}

func TestClassifyUtilitySlug(t *testing.T) {
	cases := []struct {
		slug      string
		wantKind  UtilityKind
		wantTeam  string
		wantAgent string
		wantOK    bool
	}{
		// v2 classes
		{"smoke_atk", UtilitySmoke, RoleAttack, "", true},
		{"smoke_def", UtilitySmoke, RoleDefense, "", true},
		{" Smoke_ATK ", UtilitySmoke, RoleAttack, "", true},
		{"wall_line", UtilityWall, "", "", true},
		{"deployable_turret", UtilityDeployable, "", "", true},
		{"deployable_gadget", UtilityDeployable, "", "", true},
		{"zone_scan", UtilityScan, "", "", true},
		{"summon_drone", UtilityPossessable, "", "", true},
		{"death_x", UtilityDeathX, "", "", true},
		{"DEATH_X", UtilityDeathX, "", "", true},

		// v3 / v34 classes
		{"possessable_sova_drone", UtilityPossessable, "", "sova", true},
		{"possessable_fade_prowler", UtilityPossessable, "", "fade", true},
		{"possessable_skye_trailblazer", UtilityPossessable, "", "skye", true},
		{"possessable_sova_drone_atk", UtilityPossessable, RoleAttack, "sova", true},
		{"icon_sova_recon", UtilityIcon, "", "sova", true},
		{"icon_killjoy_turret", UtilityIcon, "", "killjoy", true},
		{"icon_cypher_cam_def", UtilityIcon, RoleDefense, "cypher", true},
		{"icon_kay/o_knife", UtilityIcon, "", "kayo", true},
		{"icon_generic", UtilityIcon, "", "", true},

		// Non-utility classes must be rejected
		{"jett", "", "", "", false},
		{"sova", "", "", "", false},
		{"kayo", "", "", "", false},
		{"spike", "", "", "", false},
		{"spike_planted", "", "", "", false},
		{"player_dot_numbered", "", "", "", false},
		{"", "", "", "", false},
	}

	for _, tc := range cases {
		kind, team, agent, ok := ClassifyUtilitySlug(tc.slug)
		if ok != tc.wantOK || kind != tc.wantKind || team != tc.wantTeam || agent != tc.wantAgent {
			t.Errorf("ClassifyUtilitySlug(%q) = (%q, %q, %q, %v), want (%q, %q, %q, %v)",
				tc.slug, kind, team, agent, ok, tc.wantKind, tc.wantTeam, tc.wantAgent, tc.wantOK)
		}
	}
}

func TestDecodeYOLOUtilitiesV2AndV34AndNMS(t *testing.T) {
	classes := []onnxClass{
		{ID: 0, Slug: "jett"},
		{ID: 1, Slug: "spike"},
		{ID: 2, Slug: "smoke_atk"},
		{ID: 3, Slug: "smoke_def"},
		{ID: 4, Slug: "wall_line"},
		{ID: 5, Slug: "deployable_turret"},
		{ID: 6, Slug: "deployable_gadget"},
		{ID: 7, Slug: "zone_scan"},
		{ID: 8, Slug: "summon_drone"},
		{ID: 9, Slug: "death_x"},
		{ID: 10, Slug: "possessable_sova_drone"},
		{ID: 11, Slug: "icon_sova_recon"},
	}

	anchors := []syntheticYOLOAnchor{
		// Player & spike must be ignored
		{cx: 100, cy: 100, w: 24, h: 24, classIdx: 0, conf: 0.95},
		{cx: 150, cy: 150, w: 18, h: 18, classIdx: 1, conf: 0.92},
		// Smoke with overlapping lower-conf duplicate (IoU > 0.45 -> NMS drops lower)
		{cx: 200, cy: 200, w: 80, h: 80, classIdx: 2, conf: 0.88},
		{cx: 204, cy: 202, w: 80, h: 80, classIdx: 3, conf: 0.62},
		// Small death_x inside the large smoke (IoU << 0.45 -> must NOT be suppressed)
		{cx: 200, cy: 200, w: 14, h: 14, classIdx: 9, conf: 0.77},
		// v2 and v34 utilities
		{cx: 320, cy: 180, w: 90, h: 16, classIdx: 4, conf: 0.81},
		{cx: 400, cy: 250, w: 20, h: 20, classIdx: 5, conf: 0.72},
		{cx: 450, cy: 300, w: 22, h: 22, classIdx: 10, conf: 0.84},
		{cx: 500, cy: 360, w: 18, h: 18, classIdx: 11, conf: 0.79},
		// Below threshold -> must be filtered
		{cx: 540, cy: 400, w: 20, h: 20, classIdx: 7, conf: 0.12},
	}

	for _, transposed := range []bool{false, true} {
		name := "standard"
		if transposed {
			name = "transposed"
		}
		t.Run(name, func(t *testing.T) {
			out, dims := buildSyntheticYOLOTensor(len(classes), anchors, transposed)
			dets, err := DecodeYOLOUtilities(out, dims, classes, 0.25, 0.45)
			if err != nil {
				t.Fatalf("DecodeYOLOUtilities: %v", err)
			}
			if len(dets) != 6 {
				t.Fatalf("len(dets) = %d, want 6; got %+v", len(dets), dets)
			}
			// Sorted by confidence descending from nmsYOLO.
			wantSlugs := []string{
				"smoke_atk",
				"possessable_sova_drone",
				"wall_line",
				"icon_sova_recon",
				"death_x",
				"deployable_turret",
			}
			for i, want := range wantSlugs {
				if dets[i].slug != want {
					t.Errorf("dets[%d].slug = %q, want %q", i, dets[i].slug, want)
				}
			}
		})
	}
}

func TestDecodeYOLOUtilitiesErrors(t *testing.T) {
	if _, err := DecodeYOLOUtilities(nil, []int64{1, 5, 1}, nil, 0.2, 0.45); err == nil {
		t.Fatal("expected error for empty classes")
	}
	classes := []onnxClass{{ID: 0, Slug: "smoke_atk"}}
	if _, err := DecodeYOLOUtilities([]float32{1, 2}, []int64{1, 9, 1}, classes, 0.2, 0.45); err == nil {
		t.Fatal("expected error for invalid output shape")
	}
}

func TestONNXDetectorDetectUtilitiesAlphaMaskAndCoords(t *testing.T) {
	// Create a 100x100 map image where only the left half (x < 50) is opaque.
	mapImg := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 50; x++ {
			mapImg.SetNRGBA(x, y, color.NRGBA{R: 120, G: 120, B: 120, A: 255})
		}
	}

	// Minimap square at (40, 20), size 320, RotK = 1 (90 deg CW).
	// For RotK = 1, opaque left half of map (u in [0, 0.5)) rotates to top half
	// of minimap square (rv = u in [0, 0.5), i.e., y in [20, 180)).
	transform := Transform{RotK: 1, X0: 40, Y0: 20, Size: 320}
	roi := transform.Rect() // 320x320 -> scale = 640/320 = 2.0, padX=0, padY=0.

	classes := []onnxClass{
		{ID: 0, Slug: "jett"},
		{ID: 1, Slug: "smoke_atk"},
		{ID: 2, Slug: "icon_sova_recon"},
		{ID: 3, Slug: "death_x"},
	}

	anchors := []syntheticYOLOAnchor{
		// Inside playable top half: roi-local (160, 80) -> tensor (320, 160) -> frame (200, 100)
		{cx: 320, cy: 160, w: 64, h: 64, classIdx: 1, conf: 0.90},
		// Inside playable top half: roi-local (80, 60) -> tensor (160, 120) -> frame (120, 80)
		{cx: 160, cy: 120, w: 20, h: 20, classIdx: 2, conf: 0.82},
		// Outside playable area (bottom half, far past 10px dilation): roi-local (160, 280) -> tensor (320, 560)
		{cx: 320, cy: 560, w: 20, h: 20, classIdx: 3, conf: 0.95},
		// Player detection must not appear in DetectUtilities
		{cx: 200, cy: 100, w: 24, h: 24, classIdx: 0, conf: 0.99},
	}

	out, dims := buildSyntheticYOLOTensor(len(classes), anchors, false)
	runner := &utilityTestRunner{output: out, dims: dims}
	det, err := newONNXDetector(ONNXConfig{
		Transform:     transform,
		Map:           mapImg,
		ConfThreshold: 0.25,
		IoUThreshold:  0.45,
	}, runner, classes)
	if err != nil {
		t.Fatalf("newONNXDetector: %v", err)
	}

	frame := onnxTestFrame(640, 480)
	utils, err := det.DetectUtilities(frame, roi)
	if err != nil {
		t.Fatalf("DetectUtilities: %v", err)
	}
	if len(utils) != 2 {
		t.Fatalf("len(utils) = %d, want 2 (1 out-of-map death_x + 1 player filtered); got %+v", len(utils), utils)
	}

	// First result: smoke_atk at frame (200, 100), full-frame size 32x32
	smoke := utils[0]
	if smoke.Slug != "smoke_atk" || smoke.Kind != UtilitySmoke || smoke.Team != RoleAttack || smoke.AgentHint != "" {
		t.Errorf("unexpected smoke classification: %+v", smoke)
	}
	if math.Abs(smoke.PX-200) > 1e-6 || math.Abs(smoke.PY-100) > 1e-6 {
		t.Errorf("smoke pos = (%.2f, %.2f), want (200, 100)", smoke.PX, smoke.PY)
	}
	if math.Abs(smoke.W-32) > 1e-6 || math.Abs(smoke.H-32) > 1e-6 {
		t.Errorf("smoke size = (%.2f, %.2f), want (32, 32)", smoke.W, smoke.H)
	}
	wantU, wantV := transform.FrameToNorm(200, 100)
	if math.Abs(smoke.U-wantU) > 1e-6 || math.Abs(smoke.V-wantV) > 1e-6 {
		t.Errorf("smoke norm = (%.4f, %.4f), want (%.4f, %.4f)", smoke.U, smoke.V, wantU, wantV)
	}

	// Second result: icon_sova_recon
	recon := utils[1]
	if recon.Slug != "icon_sova_recon" || recon.Kind != UtilityIcon || recon.Team != "" || recon.AgentHint != "sova" {
		t.Errorf("unexpected recon classification: %+v", recon)
	}

	// Verify DetectUtilities did not interfere with spike state or player Detect.
	if _, _, _, ok := det.LastSpike(); ok {
		t.Errorf("DetectUtilities should not mutate spike state")
	}
	players, err := det.Detect(frame, roi)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(players) != 1 || players[0].Agent != "jett" {
		t.Fatalf("player Detect affected: got %+v", players)
	}
}

func TestONNXDetectorDetectUtilitiesSkipsPlayerOnlyModel(t *testing.T) {
	runner := &utilityTestRunner{}
	det, err := newONNXDetector(ONNXConfig{
		Transform: Transform{X0: 0, Y0: 0, Size: 320},
	}, runner, []onnxClass{
		{ID: 0, Slug: "jett"},
		{ID: 1, Slug: "spike"},
	})
	if err != nil {
		t.Fatalf("newONNXDetector: %v", err)
	}

	frame := onnxTestFrame(320, 320)
	utils, err := det.DetectUtilities(frame, image.Rect(0, 0, 320, 320))
	if err != nil {
		t.Fatalf("DetectUtilities: %v", err)
	}
	if len(utils) != 0 {
		t.Fatalf("expected 0 utilities, got %d", len(utils))
	}
	if runner.runs != 0 {
		t.Fatalf("expected 0 ONNX runs on player-only model, got %d", runner.runs)
	}
}

func TestDualONNXDetectorPrimaryAndSecondary(t *testing.T) {
	transform := Transform{X0: 0, Y0: 0, Size: 320}
	roi := transform.Rect()
	frame := onnxTestFrame(320, 320)

	// Primary model: player + spike only
	primaryClasses := []onnxClass{
		{ID: 0, Slug: "jett"},
		{ID: 1, Slug: "spike"},
	}
	pOut, pDims := buildSyntheticYOLOTensor(len(primaryClasses), []syntheticYOLOAnchor{
		{cx: 320, cy: 320, w: 24, h: 24, classIdx: 0, conf: 0.91},
		{cx: 200, cy: 200, w: 18, h: 18, classIdx: 1, conf: 0.85},
	}, false)
	pRunner := &utilityTestRunner{output: pOut, dims: pDims}
	primary, err := newONNXDetector(ONNXConfig{Transform: transform}, pRunner, primaryClasses)
	if err != nil {
		t.Fatalf("primary newONNXDetector: %v", err)
	}

	// Secondary model: utilities
	secClasses := []onnxClass{
		{ID: 0, Slug: "smoke_def"},
		{ID: 1, Slug: "possessable_fade_prowler"},
	}
	sOut, sDims := buildSyntheticYOLOTensor(len(secClasses), []syntheticYOLOAnchor{
		{cx: 240, cy: 240, w: 60, h: 60, classIdx: 0, conf: 0.87},
		{cx: 400, cy: 400, w: 22, h: 22, classIdx: 1, conf: 0.76},
	}, false)
	sRunner := &utilityTestRunner{output: sOut, dims: sDims}
	secondary, err := newONNXDetector(ONNXConfig{Transform: transform}, sRunner, secClasses)
	if err != nil {
		t.Fatalf("secondary newONNXDetector: %v", err)
	}

	dual, err := NewDualONNXDetector(primary, secondary)
	if err != nil {
		t.Fatalf("NewDualONNXDetector: %v", err)
	}

	players, err := dual.Detect(frame, roi)
	if err != nil {
		t.Fatalf("dual.Detect: %v", err)
	}
	if len(players) != 1 || players[0].Agent != "jett" {
		t.Fatalf("unexpected players: %+v", players)
	}
	if pRunner.runs != 1 || sRunner.runs != 0 {
		t.Fatalf("after Detect: primary runs=%d secondary runs=%d, want 1, 0", pRunner.runs, sRunner.runs)
	}
	if _, _, _, ok := dual.LastSpike(); !ok {
		t.Errorf("expected LastSpike to delegate to primary")
	}

	utils, err := dual.DetectUtilities(frame, roi)
	if err != nil {
		t.Fatalf("dual.DetectUtilities: %v", err)
	}
	if len(utils) != 2 {
		t.Fatalf("len(utils) = %d, want 2", len(utils))
	}
	if utils[0].Kind != UtilitySmoke || utils[0].Team != RoleDefense {
		t.Errorf("unexpected utils[0]: %+v", utils[0])
	}
	if utils[1].Kind != UtilityPossessable || utils[1].AgentHint != "fade" {
		t.Errorf("unexpected utils[1]: %+v", utils[1])
	}
	if pRunner.runs != 1 || sRunner.runs != 1 {
		t.Fatalf("after DetectUtilities: primary runs=%d secondary runs=%d, want 1, 1", pRunner.runs, sRunner.runs)
	}

	if err := dual.Close(); err != nil {
		t.Fatalf("dual.Close: %v", err)
	}
	if !pRunner.closed || !sRunner.closed {
		t.Errorf("expected both runners closed, got primary=%v secondary=%v", pRunner.closed, sRunner.closed)
	}
	if _, err := dual.Detect(frame, roi); !errors.Is(err, errONNXClosed) {
		t.Errorf("Detect after Close = %v, want errONNXClosed", err)
	}
	if _, err := dual.DetectUtilities(frame, roi); !errors.Is(err, errONNXClosed) {
		t.Errorf("DetectUtilities after Close = %v, want errONNXClosed", err)
	}
}

func TestDualONNXDetectorFallbackToPrimary(t *testing.T) {
	transform := Transform{X0: 0, Y0: 0, Size: 320}
	roi := transform.Rect()
	frame := onnxTestFrame(320, 320)

	classes := []onnxClass{
		{ID: 0, Slug: "sova"},
		{ID: 1, Slug: "zone_scan"},
	}
	out, dims := buildSyntheticYOLOTensor(len(classes), []syntheticYOLOAnchor{
		{cx: 320, cy: 320, w: 24, h: 24, classIdx: 0, conf: 0.90},
		{cx: 480, cy: 160, w: 40, h: 40, classIdx: 1, conf: 0.80},
	}, false)
	runner := &utilityTestRunner{output: out, dims: dims}
	primary, err := newONNXDetector(ONNXConfig{Transform: transform}, runner, classes)
	if err != nil {
		t.Fatalf("newONNXDetector: %v", err)
	}

	if _, err := NewDualONNXDetector(nil, nil); err == nil {
		t.Fatal("expected error when primary is nil")
	}

	dual, err := NewDualONNXDetector(primary, nil)
	if err != nil {
		t.Fatalf("NewDualONNXDetector: %v", err)
	}
	if dual.Primary() != primary || dual.Secondary() != nil {
		t.Fatalf("unexpected Primary/Secondary accessors")
	}

	utils, err := dual.DetectUtilities(frame, roi)
	if err != nil {
		t.Fatalf("dual.DetectUtilities fallback: %v", err)
	}
	if len(utils) != 1 || utils[0].Kind != UtilityScan || utils[0].Slug != "zone_scan" {
		t.Fatalf("unexpected fallback utilities: %+v", utils)
	}
	if err := dual.Close(); err != nil {
		t.Fatalf("dual.Close: %v", err)
	}
	if !runner.closed {
		t.Errorf("expected primary runner to be closed")
	}
}
