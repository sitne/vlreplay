package minimap

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func onnxTestFrame(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 20, G: 20, B: 20, A: 255})
		}
	}
	return img
}

func onnxDrawRing(img *image.NRGBA, cx, cy, rIn, rOut int, c color.NRGBA) {
	for y := cy - rOut; y <= cy+rOut; y++ {
		for x := cx - rOut; x <= cx+rOut; x++ {
			d := math.Hypot(float64(x-cx), float64(y-cy))
			if d >= float64(rIn) && d <= float64(rOut) {
				img.SetNRGBA(x, y, c)
			}
		}
	}
}

func onnxDrawDisk(img *image.NRGBA, cx, cy, radius int, c color.NRGBA) {
	for y := cy - radius; y <= cy+radius; y++ {
		for x := cx - radius; x <= cx+radius; x++ {
			if math.Hypot(float64(x-cx), float64(y-cy)) <= float64(radius) {
				img.SetNRGBA(x, y, c)
			}
		}
	}
}

func TestPreprocessYOLO640LetterboxRoundTrip(t *testing.T) {
	frame := onnxTestFrame(1280, 720)
	cases := []struct {
		name string
		roi  image.Rectangle
	}{
		{"430x430", image.Rect(100, 60, 530, 490)},
		{"400x300", image.Rect(40, 20, 440, 320)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tensor, scale, padX, padY, err := preprocessYOLO640(frame, tc.roi)
			if err != nil {
				t.Fatalf("preprocessYOLO640: %v", err)
			}
			if len(tensor) != 3*onnxInputSize*onnxInputSize {
				t.Fatalf("tensor length = %d, want %d", len(tensor), 3*onnxInputSize*onnxInputSize)
			}
			wantScale := math.Min(float64(onnxInputSize)/float64(tc.roi.Dx()), float64(onnxInputSize)/float64(tc.roi.Dy()))
			if math.Abs(scale-wantScale) > 1e-9 {
				t.Errorf("scale = %v, want %v", scale, wantScale)
			}
			outW := int(math.Round(float64(tc.roi.Dx()) * wantScale))
			outH := int(math.Round(float64(tc.roi.Dy()) * wantScale))
			wantPadX := float64((onnxInputSize - outW) / 2)
			wantPadY := float64((onnxInputSize - outH) / 2)
			if padX != wantPadX || padY != wantPadY {
				t.Errorf("padding = (%v, %v), want (%v, %v)", padX, padY, wantPadX, wantPadY)
			}
			pad := float32(114.0 / 255.0)
			if padY > 0 {
				idx := int(padY-1)*onnxInputSize + onnxInputSize/2
				if math.Abs(float64(tensor[idx]-pad)) > 1e-6 {
					t.Errorf("letterbox padding row = %v, want pad %v", tensor[idx], pad)
				}
			}
			if padX > 0 {
				idx := (onnxInputSize / 2) * onnxInputSize
				if math.Abs(float64(tensor[idx]-pad)) > 1e-6 {
					t.Errorf("letterbox padding column = %v, want pad %v", tensor[idx], pad)
				}
			}
			points := []image.Point{
				{0, 0},
				{tc.roi.Dx() - 1, tc.roi.Dy() - 1},
				{tc.roi.Dx() / 2, tc.roi.Dy() / 2},
			}
			for _, p := range points {
				lx := float64(p.X)*scale + padX
				ly := float64(p.Y)*scale + padY
				backX := (lx - padX) / scale
				backY := (ly - padY) / scale
				if math.Abs(backX-float64(p.X)) > 1e-9 || math.Abs(backY-float64(p.Y)) > 1e-9 {
					t.Errorf("roi-local round-trip (%d,%d) -> (%v,%v)", p.X, p.Y, backX, backY)
				}
				fullX, fullY, ok := onnxFramePoint(lx, ly, tc.roi, scale, padX, padY)
				if !ok {
					t.Fatalf("onnxFramePoint reported invalid transform")
				}
				wantX := float64(tc.roi.Min.X + p.X)
				wantY := float64(tc.roi.Min.Y + p.Y)
				if math.Abs(fullX-wantX) > 1e-9 || math.Abs(fullY-wantY) > 1e-9 {
					t.Errorf("frame round-trip (%d,%d) = (%v,%v), want (%v,%v)", p.X, p.Y, fullX, fullY, wantX, wantY)
				}
			}
		})
	}
}

func TestPreprocessYOLO640PixelMapping(t *testing.T) {
	frame := onnxTestFrame(800, 600)
	roi := image.Rect(100, 50, 500, 350)
	for y := 198; y <= 202; y++ {
		for x := 298; x <= 302; x++ {
			frame.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
		}
	}
	tensor, scale, padX, padY, err := preprocessYOLO640(frame, roi)
	if err != nil {
		t.Fatalf("preprocessYOLO640: %v", err)
	}
	plane := onnxInputSize * onnxInputSize
	best, bestX, bestY := -1.0, 0, 0
	for y := 0; y < onnxInputSize; y++ {
		for x := 0; x < onnxInputSize; x++ {
			v := float64(tensor[y*onnxInputSize+x])
			if v > best {
				best, bestX, bestY = v, x, y
			}
		}
	}
	if best < 0.9 {
		t.Fatalf("red marker peak = %v, want near 1", best)
	}
	px := float64(roi.Min.X) + (float64(bestX)-padX)/scale
	py := float64(roi.Min.Y) + (float64(bestY)-padY)/scale
	if math.Abs(px-300) > 2 || math.Abs(py-200) > 2 {
		t.Errorf("marker mapped to (%v,%v), want (300,200)", px, py)
	}
	gIndex := plane + bestY*onnxInputSize + bestX
	bIndex := 2*plane + bestY*onnxInputSize + bestX
	if tensor[gIndex] > 0.1 || tensor[bIndex] > 0.1 {
		t.Errorf("marker channels are not RGB: G=%v B=%v", tensor[gIndex], tensor[bIndex])
	}
}

func onnxTestClasses() []onnxClass {
	slugs := []string{"jett", "omen", "raze", "spike"}
	classes := make([]onnxClass, len(slugs))
	for i, slug := range slugs {
		classes[i] = onnxClass{ID: i, DisplayName: strings.ToUpper(slug), DeveloperName: slug, Slug: slug}
	}
	return classes
}

func onnxSetDetection(data []float32, n, channels, i int, cx, cy, w, h float64, class int, prob float64) {
	data[0*n+i] = float32(cx)
	data[1*n+i] = float32(cy)
	data[2*n+i] = float32(w)
	data[3*n+i] = float32(h)
	data[(4+class)*n+i] = float32(prob)
}

func TestDecodeYOLOOutputFiltersAndNMS(t *testing.T) {
	classes := onnxTestClasses()
	const n = 10
	channels := 4 + len(classes)
	data := make([]float32, channels*n)
	onnxSetDetection(data, n, channels, 0, 320, 320, 40, 40, 0, 0.90)
	onnxSetDetection(data, n, channels, 1, 322, 320, 41, 41, 1, 0.88)
	onnxSetDetection(data, n, channels, 2, 100, 100, 30, 30, 2, 0.70)
	onnxSetDetection(data, n, channels, 3, 500, 500, 30, 30, 1, 0.20)
	onnxSetDetection(data, n, channels, 4, 200, 400, 30, 30, 3, 0.80)
	onnxSetDetection(data, n, channels, 5, 201, 401, 31, 31, 3, 0.60)

	dets, spike, err := decodeYOLOOutput(data, []int64{1, int64(channels), n}, classes, 0.25, 0.45, nil)
	if err != nil {
		t.Fatalf("decodeYOLOOutput: %v", err)
	}
	if len(dets) != 2 {
		t.Fatalf("detections = %d (%+v), want 2", len(dets), dets)
	}
	if dets[0].slug != "jett" || math.Abs(dets[0].conf-0.90) > 1e-6 {
		t.Errorf("first detection = %s/%v, want jett/0.9", dets[0].slug, dets[0].conf)
	}
	if math.Abs(dets[0].scores["jett"]-0.9) > 1e-6 {
		t.Errorf("AgentScores[jett] = %v, want 0.9", dets[0].scores["jett"])
	}
	if dets[1].slug != "raze" || math.Abs(dets[1].conf-0.70) > 1e-6 {
		t.Errorf("second detection = %s/%v, want raze/0.7", dets[1].slug, dets[1].conf)
	}
	if math.Abs(dets[1].scores["raze"]-0.7) > 1e-6 {
		t.Errorf("AgentScores[raze] = %v, want 0.7", dets[1].scores["raze"])
	}
	for _, det := range dets {
		if det.slug == "omen" {
			t.Errorf("overlapping omen box survived class-agnostic NMS")
		}
	}
	if spike == nil {
		t.Fatal("spike detection was not separated")
	}
	if math.Abs(spike.conf-0.80) > 1e-6 || spike.slug != "spike" {
		t.Errorf("spike = %s/%v, want spike/0.8", spike.slug, spike.conf)
	}
	if math.Abs(spike.cx-200) > 1e-6 || math.Abs(spike.cy-400) > 1e-6 {
		t.Errorf("spike centre = (%v,%v), want (200,400)", spike.cx, spike.cy)
	}
}

func TestDecodeYOLOOutputUniverseAndTranspose(t *testing.T) {
	classes := onnxTestClasses()
	const n = 3
	channels := 4 + len(classes)
	data := make([]float32, channels*n)
	onnxSetDetection(data, n, channels, 0, 100, 100, 30, 30, 2, 0.70)
	onnxSetDetection(data, n, channels, 1, 200, 200, 30, 30, 0, 0.80)
	onnxSetDetection(data, n, channels, 2, 300, 300, 30, 30, 1, 0.10)
	data[(4+0)*n+0] = 0.10

	universe := map[string]struct{}{"jett": {}}
	dets, spike, err := decodeYOLOOutput(data, []int64{1, int64(channels), n}, classes, 0.25, 0.45, universe)
	if err != nil {
		t.Fatalf("decodeYOLOOutput: %v", err)
	}
	if spike != nil {
		t.Fatalf("unexpected spike %+v", spike)
	}
	if len(dets) != 2 {
		t.Fatalf("detections = %d, want 2", len(dets))
	}
	if dets[0].slug != "jett" || math.Abs(dets[0].conf-0.80) > 1e-6 {
		t.Errorf("first = %s/%v, want jett/0.8", dets[0].slug, dets[0].conf)
	}
	if dets[1].slug != "jett" {
		t.Errorf("out-of-universe raze was not relabelled: %s", dets[1].slug)
	}
	if got := dets[1].scores["jett"]; math.Abs(got-0.115) > 1e-6 {
		t.Errorf("boosted AgentScores[jett] = %v, want 0.115", got)
	}
	if _, ok := dets[1].scores["raze"]; ok {
		t.Errorf("out-of-universe raze leaked into AgentScores")
	}

	transposed := make([]float32, channels*n)
	for c := 0; c < channels; c++ {
		for i := 0; i < n; i++ {
			transposed[i*channels+c] = data[c*n+i]
		}
	}
	tdets, _, err := decodeYOLOOutput(transposed, []int64{1, n, int64(channels)}, classes, 0.25, 0.45, nil)
	if err != nil {
		t.Fatalf("transposed decodeYOLOOutput: %v", err)
	}
	if len(tdets) != 2 {
		t.Fatalf("transposed detections = %d, want 2", len(tdets))
	}
	wantSlugs := []string{"jett", "raze"}
	wantConfs := []float64{0.80, 0.70}
	for i := range wantSlugs {
		if tdets[i].slug != wantSlugs[i] || math.Abs(tdets[i].conf-wantConfs[i]) > 1e-6 {
			t.Errorf("transposed detection %d = %s/%v, want %s/%v", i, tdets[i].slug, tdets[i].conf, wantSlugs[i], wantConfs[i])
		}
	}
}

type fakeONNXRunner struct {
	output []float32
	dims   []int64
	input  []float32
	shape  []int64
	closed bool
}

func (f *fakeONNXRunner) Run(input []float32, shape []int64) ([]float32, []int64, error) {
	f.input = append([]float32(nil), input...)
	f.shape = append([]int64(nil), shape...)
	return f.output, f.dims, nil
}

func (f *fakeONNXRunner) Close() error {
	f.closed = true
	return nil
}

func TestONNXDetectorDetectRolesAndSpike(t *testing.T) {
	classes := onnxTestClasses()
	const n = 3
	channels := 4 + len(classes)
	data := make([]float32, channels*n)
	onnxSetDetection(data, n, channels, 0, 150, 150, 22, 22, 0, 0.92)
	onnxSetDetection(data, n, channels, 1, 450, 450, 22, 22, 1, 0.88)
	onnxSetDetection(data, n, channels, 2, 320, 500, 18, 18, 3, 0.80)

	frame := onnxTestFrame(640, 640)
	onnxDrawRing(frame, 150, 150, 7, 11, color.NRGBA{R: 235, G: 20, B: 20, A: 255})
	onnxDrawDisk(frame, 150, 150, 4, color.NRGBA{R: 90, G: 90, B: 90, A: 255})
	onnxDrawRing(frame, 450, 450, 7, 11, color.NRGBA{R: 20, G: 190, B: 190, A: 255})
	onnxDrawDisk(frame, 450, 450, 4, color.NRGBA{R: 90, G: 90, B: 90, A: 255})

	runner := &fakeONNXRunner{output: data, dims: []int64{1, int64(channels), n}}
	detector, err := newONNXDetector(ONNXConfig{
		Transform:     Transform{X0: 0, Y0: 0, Size: 415},
		AttackAgents:  []string{"jett"},
		DefenseAgents: []string{"omen"},
	}, runner, classes)
	if err != nil {
		t.Fatalf("newONNXDetector: %v", err)
	}
	cands, err := detector.Detect(frame, image.Rect(0, 0, 640, 640))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(runner.shape) != 4 || runner.shape[0] != 1 || runner.shape[1] != 3 ||
		runner.shape[2] != onnxInputSize || runner.shape[3] != onnxInputSize {
		t.Errorf("Run shape = %v, want [1 3 640 640]", runner.shape)
	}
	if len(runner.input) != 3*onnxInputSize*onnxInputSize {
		t.Errorf("Run input length = %d, want %d", len(runner.input), 3*onnxInputSize*onnxInputSize)
	}
	if len(cands) != 2 {
		t.Fatalf("candidates = %d (%+v), want 2", len(cands), cands)
	}
	byRole := map[string]Candidate{}
	for _, c := range cands {
		byRole[c.Role] = c
	}
	atk, ok := byRole[RoleAttack]
	if !ok {
		t.Fatalf("no attack candidate: %+v", cands)
	}
	if atk.Agent != "jett" || math.Abs(atk.PX-150) > 1 || math.Abs(atk.PY-150) > 1 {
		t.Errorf("attack candidate = %s (%v,%v), want jett (150,150)", atk.Agent, atk.PX, atk.PY)
	}
	if atk.RingScore <= 0.2 {
		t.Errorf("attack RingScore = %v, want the red ring", atk.RingScore)
	}
	if math.Abs(atk.AgentScores["jett"]-1) > 1e-6 {
		t.Errorf("attack AgentScores[jett] = %v, want the boosted 1.0", atk.AgentScores["jett"])
	}
	if math.IsNaN(atk.ViewDX) || math.IsNaN(atk.ViewDY) || atk.ViewConf < 0 || atk.ViewConf > 1 {
		t.Errorf("attack view = (%v,%v,%v)", atk.ViewDX, atk.ViewDY, atk.ViewConf)
	}
	def, ok := byRole[RoleDefense]
	if !ok {
		t.Fatalf("no defense candidate: %+v", cands)
	}
	if def.Agent != "omen" || math.Abs(def.PX-450) > 1 || math.Abs(def.PY-450) > 1 {
		t.Errorf("defense candidate = %s (%v,%v), want omen (450,450)", def.Agent, def.PX, def.PY)
	}
	if def.RingScore <= 0.2 {
		t.Errorf("defense RingScore = %v, want the teal ring", def.RingScore)
	}
	px, py, conf, ok := detector.LastSpike()
	if !ok {
		t.Fatal("LastSpike reported no spike")
	}
	if math.Abs(px-320) > 1 || math.Abs(py-500) > 1 || math.Abs(conf-0.8) > 1e-6 {
		t.Errorf("LastSpike = (%v,%v,%v), want (320,500,0.8)", px, py, conf)
	}
	if err := detector.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !runner.closed {
		t.Error("Close did not close the runner")
	}
	if _, err := detector.Detect(frame, image.Rect(0, 0, 640, 640)); err == nil {
		t.Error("Detect after Close returned no error")
	}
}

func TestONNXDetectorWhiteRingFallsBackToUniverse(t *testing.T) {
	classes := onnxTestClasses()
	const n = 2
	channels := 4 + len(classes)
	data := make([]float32, channels*n)
	onnxSetDetection(data, n, channels, 0, 120, 120, 22, 22, 0, 0.90)
	onnxSetDetection(data, n, channels, 1, 300, 300, 22, 22, 1, 0.85)

	frame := onnxTestFrame(640, 640)
	onnxDrawRing(frame, 120, 120, 7, 11, color.NRGBA{R: 250, G: 250, B: 250, A: 255})
	onnxDrawDisk(frame, 120, 120, 4, color.NRGBA{R: 90, G: 90, B: 90, A: 255})
	onnxDrawRing(frame, 300, 300, 7, 11, color.NRGBA{R: 250, G: 250, B: 250, A: 255})
	onnxDrawDisk(frame, 300, 300, 4, color.NRGBA{R: 90, G: 90, B: 90, A: 255})

	runner := &fakeONNXRunner{output: data, dims: []int64{1, int64(channels), n}}
	detector, err := newONNXDetector(ONNXConfig{
		Transform:     Transform{Size: 415},
		AttackAgents:  []string{"jett"},
		DefenseAgents: []string{"omen"},
	}, runner, classes)
	if err != nil {
		t.Fatalf("newONNXDetector: %v", err)
	}
	cands, err := detector.Detect(frame, image.Rect(0, 0, 640, 640))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(cands) != 2 {
		t.Fatalf("candidates = %d, want 2", len(cands))
	}
	for _, c := range cands {
		if c.WhiteRingScore <= 0.2 {
			t.Errorf("%s WhiteRingScore = %v, want the white ring", c.Agent, c.WhiteRingScore)
		}
		want := RoleAttack
		if c.Agent == "omen" {
			want = RoleDefense
		}
		if c.Role != want {
			t.Errorf("%s role = %q, want %q from the team universe", c.Agent, c.Role, want)
		}
	}
}

func TestDecodeYOLOOutputSuppressesCloseCenterDuplicates(t *testing.T) {
	classes := onnxTestClasses()
	const n = 3
	channels := 4 + len(classes)
	data := make([]float32, channels*n)
	onnxSetDetection(data, n, channels, 0, 300, 300, 22, 22, 0, 0.90)
	onnxSetDetection(data, n, channels, 1, 310, 300, 22, 22, 1, 0.80)
	onnxSetDetection(data, n, channels, 2, 350, 300, 22, 22, 2, 0.70)

	dets, spike, err := decodeYOLOOutput(data, []int64{1, int64(channels), n}, classes, 0.25, 0.45, nil)
	if err != nil {
		t.Fatalf("decodeYOLOOutput: %v", err)
	}
	if spike != nil {
		t.Fatalf("unexpected spike %+v", spike)
	}
	if len(dets) != 2 {
		t.Fatalf("detections = %d (%+v), want 2 after close-centre suppression", len(dets), dets)
	}
	if dets[0].slug != "jett" || math.Abs(dets[0].conf-0.90) > 1e-6 {
		t.Errorf("first detection = %s/%v, want jett/0.9", dets[0].slug, dets[0].conf)
	}
	if dets[1].slug != "raze" || math.Abs(dets[1].conf-0.70) > 1e-6 {
		t.Errorf("second detection = %s/%v, want raze/0.7", dets[1].slug, dets[1].conf)
	}
}

func onnxRosterClasses() []onnxClass {
	slugs := []string{"jett", "omen", "tejo", "breach", "spike"}
	classes := make([]onnxClass, len(slugs))
	for i, slug := range slugs {
		classes[i] = onnxClass{ID: i, DisplayName: strings.ToUpper(slug), DeveloperName: slug, Slug: slug}
	}
	return classes
}

func TestDecodeYOLOOutputConstrainsClassesToTheRoster(t *testing.T) {
	classes := onnxRosterClasses()
	const n = 2
	channels := 4 + len(classes)
	data := make([]float32, channels*n)
	onnxSetDetection(data, n, channels, 0, 200, 200, 22, 22, 2, 0.95)
	data[(4+0)*n+0] = 0.20
	onnxSetDetection(data, n, channels, 1, 480, 480, 22, 22, 1, 0.35)

	universe := map[string]struct{}{"jett": {}, "omen": {}}
	dets, _, err := decodeYOLOOutput(data, []int64{1, int64(channels), n}, classes, 0.25, 0.45, universe)
	if err != nil {
		t.Fatalf("decodeYOLOOutput: %v", err)
	}
	if len(dets) != 2 {
		t.Fatalf("detections = %d (%+v), want 2", len(dets), dets)
	}
	if dets[0].slug != "jett" {
		t.Errorf("off-roster tejo won the class decision: %s", dets[0].slug)
	}
	if _, ok := dets[0].scores["tejo"]; ok {
		t.Errorf("off-roster tejo leaked into AgentScores: %+v", dets[0].scores)
	}
	if got := dets[0].scores["jett"]; math.Abs(got-0.20*onnxUniverseBoost) > 1e-6 {
		t.Errorf("AgentScores[jett] = %v, want %v", got, 0.20*onnxUniverseBoost)
	}
}

func TestDecodeYOLOOutputLeavesAnAgentUnknownBelowTheFloor(t *testing.T) {
	classes := onnxRosterClasses()
	const n = 1
	channels := 4 + len(classes)
	data := make([]float32, channels*n)
	onnxSetDetection(data, n, channels, 0, 300, 300, 22, 22, 2, 0.90)
	data[(4+0)*n+0] = 0.01

	universe := map[string]struct{}{"jett": {}, "omen": {}}
	dets, _, err := decodeYOLOOutput(data, []int64{1, int64(channels), n}, classes, 0.25, 0.45, universe)
	if err != nil {
		t.Fatalf("decodeYOLOOutput: %v", err)
	}
	if len(dets) != 1 {
		t.Fatalf("detections = %d, want the marker kept", len(dets))
	}
	if dets[0].slug != "" || dets[0].agentScore != 0 {
		t.Errorf("below-floor roster class = %q/%v, want unknown", dets[0].slug, dets[0].agentScore)
	}
	if len(dets[0].scores) != 0 {
		t.Errorf("below-floor scores leaked: %+v", dets[0].scores)
	}
}

func TestDecodeYOLOOutputKeepsSpikeOutsideTheRoster(t *testing.T) {
	classes := onnxRosterClasses()
	const n = 1
	channels := 4 + len(classes)
	data := make([]float32, channels*n)
	onnxSetDetection(data, n, channels, 0, 320, 320, 18, 18, 4, 0.90)

	universe := map[string]struct{}{"jett": {}, "omen": {}}
	dets, spike, err := decodeYOLOOutput(data, []int64{1, int64(channels), n}, classes, 0.25, 0.45, universe)
	if err != nil {
		t.Fatalf("decodeYOLOOutput: %v", err)
	}
	if len(dets) != 0 {
		t.Fatalf("spike leaked into player detections: %+v", dets)
	}
	if spike == nil || spike.slug != onnxSpikeSlug || math.Abs(spike.conf-0.90) > 1e-6 {
		t.Fatalf("spike = %+v, want the roster-independent spike at 0.9", spike)
	}
}

func TestONNXDetectorMirroredWhiteRingLeavesRoleUnknown(t *testing.T) {
	classes := onnxTestClasses()
	const n = 2
	channels := 4 + len(classes)
	data := make([]float32, channels*n)
	onnxSetDetection(data, n, channels, 0, 120, 120, 22, 22, 0, 0.90)
	onnxSetDetection(data, n, channels, 1, 300, 300, 22, 22, 1, 0.85)

	frame := onnxTestFrame(640, 640)
	for _, p := range [][2]int{{120, 120}, {300, 300}} {
		onnxDrawRing(frame, p[0], p[1], 7, 11, color.NRGBA{R: 250, G: 250, B: 250, A: 255})
		onnxDrawDisk(frame, p[0], p[1], 4, color.NRGBA{R: 90, G: 90, B: 90, A: 255})
	}

	runner := &fakeONNXRunner{output: data, dims: []int64{1, int64(channels), n}}
	detector, err := newONNXDetector(ONNXConfig{
		Transform:     Transform{Size: 415},
		AttackAgents:  []string{"jett", "omen"},
		DefenseAgents: []string{"jett", "omen"},
	}, runner, classes)
	if err != nil {
		t.Fatalf("newONNXDetector: %v", err)
	}
	cands, err := detector.Detect(frame, image.Rect(0, 0, 640, 640))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(cands) != 2 {
		t.Fatalf("candidates = %d, want 2", len(cands))
	}
	for _, c := range cands {
		if c.Role != "" {
			t.Errorf("mirrored %s with an ambiguous white ring got role %q, want unknown", c.Agent, c.Role)
		}
		if c.WhiteRingScore <= 0.2 {
			t.Errorf("%s WhiteRingScore = %v, want the white ring", c.Agent, c.WhiteRingScore)
		}
	}
}

func TestONNXDetectorReadsTeamColourInsideTheWhiteRing(t *testing.T) {
	classes := onnxTestClasses()
	const n = 1
	channels := 4 + len(classes)
	data := make([]float32, channels*n)
	onnxSetDetection(data, n, channels, 0, 120, 300, 22, 22, 0, 0.90)

	frame := onnxTestFrame(640, 640)
	onnxDrawRing(frame, 120, 300, 5, 7, color.NRGBA{R: 235, G: 20, B: 20, A: 255})
	onnxDrawRing(frame, 120, 300, 9, 12, color.NRGBA{R: 250, G: 250, B: 250, A: 255})
	onnxDrawDisk(frame, 120, 300, 4, color.NRGBA{R: 90, G: 90, B: 90, A: 255})

	runner := &fakeONNXRunner{output: data, dims: []int64{1, int64(channels), n}}
	detector, err := newONNXDetector(ONNXConfig{
		Transform:     Transform{Size: 415},
		AttackAgents:  []string{"jett", "omen"},
		DefenseAgents: []string{"jett", "omen"},
	}, runner, classes)
	if err != nil {
		t.Fatalf("newONNXDetector: %v", err)
	}
	cands, err := detector.Detect(frame, image.Rect(0, 0, 640, 640))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(cands) != 1 {
		t.Fatalf("candidates = %d, want 1", len(cands))
	}
	if cands[0].Role != RoleAttack {
		t.Errorf("role = %q, want attack from the inner red ring", cands[0].Role)
	}
	if cands[0].RingScore <= 0.2 {
		t.Errorf("RingScore = %v, want the inner red ring", cands[0].RingScore)
	}
}

func TestResolveONNXModelDiscovery(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(onnxModelEnv, "")
	if _, _, ok := ResolveONNXModel(dir); ok {
		t.Fatal("ResolveONNXModel found a model in an empty data directory")
	}
	models := filepath.Join(dir, "models")
	if err := os.MkdirAll(models, 0o755); err != nil {
		t.Fatalf("mkdir models: %v", err)
	}
	modelPath := filepath.Join(models, "valorant-minimap.onnx")
	if err := os.WriteFile(modelPath, []byte("onnx"), 0o644); err != nil {
		t.Fatalf("write model: %v", err)
	}
	if _, _, ok := ResolveONNXModel(dir); ok {
		t.Fatal("ResolveONNXModel accepted a model without classes.json")
	}
	classesPath := filepath.Join(models, "classes.json")
	if err := os.WriteFile(classesPath, []byte(`[{"id":0,"displayName":"Astra","developerName":"Rift","slug":"astra"}]`), 0o644); err != nil {
		t.Fatalf("write classes: %v", err)
	}
	gotModel, gotClasses, ok := ResolveONNXModel(dir)
	if !ok {
		t.Fatal("ResolveONNXModel did not find <dataDir>/models")
	}
	if gotModel != modelPath || gotClasses != classesPath {
		t.Errorf("ResolveONNXModel = (%q,%q), want (%q,%q)", gotModel, gotClasses, modelPath, classesPath)
	}

	envDir := t.TempDir()
	envModel := filepath.Join(envDir, "custom.onnx")
	envClasses := filepath.Join(envDir, "classes.json")
	if err := os.WriteFile(envModel, []byte("onnx"), 0o644); err != nil {
		t.Fatalf("write env model: %v", err)
	}
	if err := os.WriteFile(envClasses, []byte(`[{"id":0,"slug":"jett"}]`), 0o644); err != nil {
		t.Fatalf("write env classes: %v", err)
	}
	t.Setenv(onnxModelEnv, envModel)
	gotModel, gotClasses, ok = ResolveONNXModel(dir)
	if !ok || gotModel != envModel || gotClasses != envClasses {
		t.Errorf("env discovery = (%q,%q,%v), want (%q,%q,true)", gotModel, gotClasses, ok, envModel, envClasses)
	}
	t.Setenv(onnxModelEnv, filepath.Join(envDir, "missing.onnx"))
	gotModel, gotClasses, ok = ResolveONNXModel(dir)
	if !ok || gotModel != modelPath || gotClasses != classesPath {
		t.Errorf("missing env model did not fall back: (%q,%q,%v)", gotModel, gotClasses, ok)
	}
}

func TestLoadONNXClasses(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "classes.json")
	data := `[{"id":1,"displayName":"Omen","developerName":"Omen","slug":"OMEN"},{"id":0,"displayName":"Astra","developerName":"Rift","slug":"astra"},{"id":2,"displayName":"Spike","developerName":"Spike"}]`
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatalf("write classes: %v", err)
	}
	classes, err := loadONNXClasses(path)
	if err != nil {
		t.Fatalf("loadONNXClasses: %v", err)
	}
	if len(classes) != 3 {
		t.Fatalf("classes = %d, want 3", len(classes))
	}
	if classes[0].Slug != "astra" || classes[1].Slug != "omen" || classes[2].Slug != "spike" {
		t.Errorf("class slugs = %q, want astra/omen/spike", []string{classes[0].Slug, classes[1].Slug, classes[2].Slug})
	}
	if err := os.WriteFile(path, []byte(`[{"id":3,"slug":"jett"}]`), 0o644); err != nil {
		t.Fatalf("write bad classes: %v", err)
	}
	if _, err := loadONNXClasses(path); err == nil {
		t.Error("loadONNXClasses accepted a non-contiguous class id")
	}
}

func TestONNXDetectorFiltersOutOfMapDetections(t *testing.T) {
	classes := onnxTestClasses()
	const n = 3
	channels := 4 + len(classes)
	data := make([]float32, channels*n)
	onnxSetDetection(data, n, channels, 0, 320, 320, 22, 22, 0, 0.92)
	onnxSetDetection(data, n, channels, 1, 40, 40, 22, 22, 1, 0.95)
	onnxSetDetection(data, n, channels, 2, 45, 590, 18, 18, 3, 0.90)

	mapImg := image.NewNRGBA(image.Rect(0, 0, 640, 640))
	for y := 200; y < 440; y++ {
		for x := 200; x < 440; x++ {
			mapImg.SetNRGBA(x, y, color.NRGBA{R: 120, G: 120, B: 120, A: 255})
		}
	}
	frame := onnxTestFrame(640, 640)
	onnxDrawRing(frame, 320, 320, 7, 11, color.NRGBA{R: 235, G: 20, B: 20, A: 255})
	onnxDrawRing(frame, 40, 40, 7, 11, color.NRGBA{R: 20, G: 190, B: 190, A: 255})

	runner := &fakeONNXRunner{output: data, dims: []int64{1, int64(channels), n}}
	detector, err := newONNXDetector(ONNXConfig{
		Transform:     Transform{X0: 0, Y0: 0, Size: 640},
		AttackAgents:  []string{"jett"},
		DefenseAgents: []string{"omen"},
		Map:           mapImg,
	}, runner, classes)
	if err != nil {
		t.Fatalf("newONNXDetector: %v", err)
	}
	cands, err := detector.Detect(frame, image.Rect(0, 0, 640, 640))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(cands) != 1 {
		t.Fatalf("candidates = %d, want 1 (out-of-map detection must be filtered)", len(cands))
	}
	if cands[0].Agent != "jett" {
		t.Errorf("kept agent = %q, want jett", cands[0].Agent)
	}
	if _, _, _, ok := detector.LastSpike(); ok {
		t.Error("out-of-map spike detection should be ignored")
	}
}

func TestLoadONNXClassesFlatStrings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "classes.json")
	raw := `["Astra","KAY/O","Spike","possessable_sova_drone","icon_sova_recon","player_dot_numbered"]`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	classes, err := loadONNXClasses(path)
	if err != nil {
		t.Fatalf("loadONNXClasses flat string failed: %v", err)
	}
	if len(classes) != 6 {
		t.Fatalf("got %d classes, want 6", len(classes))
	}
	if classes[1].Slug != "kayo" {
		t.Fatalf("KAY/O slug = %q, want kayo", classes[1].Slug)
	}
	if classes[3].Slug != "possessable_sova_drone" || !isNonPlayerAbilitySlug(classes[3].Slug) {
		t.Fatalf("expected possessable_sova_drone to be non-player ability")
	}
	if classes[4].Slug != "icon_sova_recon" || !isNonPlayerAbilitySlug(classes[4].Slug) {
		t.Fatalf("expected icon_sova_recon to be non-player ability")
	}
	if classes[5].Slug != onnxPlayerDotSlug || isNonPlayerAbilitySlug(classes[5].Slug) {
		t.Fatalf("expected player_dot_numbered to remain a player detection")
	}
}

func TestDecodeYOLOOutputFiltersAbilitiesKeepsPlayerDot(t *testing.T) {
	classes := []onnxClass{
		{ID: 0, Slug: "omen"},
		{ID: 1, Slug: "spike"},
		{ID: 2, Slug: "possessable_fade_prowler"},
		{ID: 3, Slug: "icon_sova_recon"},
		{ID: 4, Slug: "player_dot_numbered"},
	}
	channels := 4 + len(classes)
	n := 5
	out := make([]float32, channels*n)
	set := func(i int, cx, cy, w, h float32, cls int, conf float32) {
		out[0*n+i] = cx
		out[1*n+i] = cy
		out[2*n+i] = w
		out[3*n+i] = h
		out[(4+cls)*n+i] = conf
	}
	set(0, 100, 100, 20, 20, 0, 0.90) // omen
	set(1, 200, 200, 18, 18, 1, 0.85) // spike
	set(2, 300, 300, 20, 20, 2, 0.95) // possessable -> must be filtered
	set(3, 400, 400, 20, 20, 3, 0.92) // icon -> must be filtered
	set(4, 500, 500, 20, 20, 4, 0.88) // player_dot_numbered -> kept as unlabeled player

	dets, spike, err := decodeYOLOOutput(out, []int64{1, int64(channels), int64(n)}, classes, 0.25, 0.45, map[string]struct{}{"omen": {}})
	if err != nil {
		t.Fatalf("decodeYOLOOutput failed: %v", err)
	}
	if spike == nil || spike.slug != "spike" {
		t.Fatalf("expected spike detection, got %+v", spike)
	}
	if len(dets) != 2 {
		t.Fatalf("got %d player dets, want 2 (omen + player_dot_numbered): %+v", len(dets), dets)
	}
	if dets[0].slug != "omen" {
		t.Fatalf("det[0].slug = %q, want omen", dets[0].slug)
	}
	if dets[1].slug != "" {
		t.Fatalf("det[1].slug = %q, want empty for player_dot_numbered", dets[1].slug)
	}
}

func TestDecodeYOLOOutputUniverseAwareGating(t *testing.T) {
	classes := []onnxClass{
		{ID: 0, DisplayName: "Fade", Slug: "fade"},
		{ID: 1, DisplayName: "Viper", Slug: "viper"},
		{ID: 2, DisplayName: "Jett", Slug: "jett"},
	}
	// Candidate 0: split probability across two match-roster agents (0.11 + 0.10 = 0.21 >= 0.18) -> kept.
	// Candidate 1: non-roster agent only (Jett 0.15 < 0.18) -> dropped.
	channels := 4 + len(classes)
	n := 2
	out := make([]float32, channels*n)
	set := func(c, i int, v float32) { out[c*n+i] = v }
	set(0, 0, 120)
	set(1, 0, 140)
	set(2, 0, 24)
	set(3, 0, 24)
	set(4+0, 0, 0.11)
	set(4+1, 0, 0.10)
	set(0, 1, 300)
	set(1, 1, 320)
	set(2, 1, 24)
	set(3, 1, 24)
	set(4+2, 1, 0.15)

	universe := map[string]struct{}{"fade": {}, "viper": {}}
	dets, _, err := decodeYOLOOutput(out, []int64{1, int64(channels), int64(n)}, classes, 0.18, 0.45, universe)
	if err != nil {
		t.Fatalf("decodeYOLOOutput: %v", err)
	}
	if len(dets) != 1 {
		t.Fatalf("got %d dets, want 1", len(dets))
	}
	if dets[0].slug != "fade" {
		t.Fatalf("got slug %q, want fade", dets[0].slug)
	}
}
