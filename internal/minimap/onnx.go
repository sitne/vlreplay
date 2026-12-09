package minimap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	xdraw "golang.org/x/image/draw"

	"github.com/sitne/vlreplay/internal/infer"
)

const (
	onnxInputSize       = 640
	onnxPadGray         = 114.0 / 255.0
	onnxDefaultConf     = 0.25
	onnxDefaultIoU      = 0.45
	onnxModelEnv        = "VLREPLAY_MINIMAP_ONNX"
	onnxModelDir        = "models"
	onnxModelFileName   = "valorant-minimap.onnx"
	onnxClassesFileName = "classes.json"
	onnxInputName       = "images"
	onnxOutputName      = "output0"
	onnxScoreFloor      = 0.05
	onnxUniverseBoost   = 1.15
	onnxRingBand        = 2
	onnxMinRingPixels   = 3
	onnxSpikeSlug       = "spike"
)

var errONNXClosed = errors.New("minimap: ONNX detector is closed")

type ONNXConfig struct {
	ModelPath     string
	ClassesPath   string
	RuntimePath   string
	Transform     Transform
	AttackAgents  []string
	DefenseAgents []string
	Map           image.Image
	Background    image.Image
	ConfThreshold float64
	IoUThreshold  float64
}

type onnxRunner interface {
	Run(input []float32, shape []int64) ([]float32, []int64, error)
	Close() error
}

type ONNXDetector struct {
	mu sync.Mutex

	session      onnxRunner
	closed       bool
	classes      []onnxClass
	attack       []string
	defense      []string
	attackSet    map[string]struct{}
	defenseSet   map[string]struct{}
	universe     map[string]struct{}
	transform    Transform
	scale        float64
	conf         float64
	iou          float64
	mapAlpha     *floatImage
	background   *rgbImage
	backgroundOK bool
	view         *viewCone
	ringRIn      float64
	ringROut     float64
	centerR      float64

	spikePX   float64
	spikePY   float64
	spikeConf float64
	spikeOK   bool
}

var _ Detector = (*ONNXDetector)(nil)

type onnxClass struct {
	ID            int    `json:"id"`
	DisplayName   string `json:"displayName"`
	DeveloperName string `json:"developerName"`
	Slug          string `json:"slug"`
}

type yoloDetection struct {
	cx         float64
	cy         float64
	w          float64
	h          float64
	conf       float64
	class      int
	slug       string
	agentScore float64
	scores     map[string]float64
}

func ResolveONNXModel(dataDir string) (modelPath, classesPath string, ok bool) {
	var candidates []string
	if env := strings.TrimSpace(os.Getenv(onnxModelEnv)); env != "" {
		candidates = append(candidates, env)
	}
	candidates = append(candidates, filepath.Join(strings.TrimSpace(dataDir), onnxModelDir, onnxModelFileName))
	for _, path := range candidates {
		if !strings.EqualFold(filepath.Ext(path), ".onnx") {
			continue
		}
		st, err := os.Stat(path)
		if err != nil || st.IsDir() {
			continue
		}
		classes := filepath.Join(filepath.Dir(path), onnxClassesFileName)
		if st, err := os.Stat(classes); err != nil || st.IsDir() {
			continue
		}
		return path, classes, true
	}
	return "", "", false
}

func NewONNXDetector(cfg ONNXConfig) (*ONNXDetector, error) {
	modelPath := strings.TrimSpace(cfg.ModelPath)
	if modelPath == "" {
		return nil, fmt.Errorf("minimap: ONNX model path is empty")
	}
	if st, err := os.Stat(modelPath); err != nil {
		return nil, fmt.Errorf("minimap: ONNX model %s: %w", modelPath, err)
	} else if st.IsDir() {
		return nil, fmt.Errorf("minimap: ONNX model %s is a directory", modelPath)
	}
	classesPath := strings.TrimSpace(cfg.ClassesPath)
	if classesPath == "" {
		classesPath = filepath.Join(filepath.Dir(modelPath), onnxClassesFileName)
	}
	classes, err := loadONNXClasses(classesPath)
	if err != nil {
		return nil, err
	}
	runtimePath := strings.TrimSpace(cfg.RuntimePath)
	if runtimePath == "" {
		runtimePath, err = infer.ResolveRuntime(context.Background(), "")
		if err != nil {
			return nil, err
		}
	}
	session, err := openONNXSession(runtimePath, modelPath, len(classes))
	if err != nil {
		return nil, err
	}
	detector, err := newONNXDetector(cfg, session, classes)
	if err != nil {
		_ = session.Close()
		return nil, err
	}
	return detector, nil
}

func openONNXSession(runtimePath, modelPath string, classCount int) (onnxRunner, error) {
	pairs := [][2]string{
		{onnxInputName, onnxOutputName},
		{onnxInputName, "output"},
		{"input", onnxOutputName},
		{"input", "output"},
	}
	var lastErr error
	for _, pair := range pairs {
		session, err := infer.NewSession(runtimePath, modelPath, pair[0], pair[1])
		if err != nil {
			lastErr = err
			continue
		}
		probe := make([]float32, 3*onnxInputSize*onnxInputSize)
		_, dims, err := session.Run(probe, []int64{1, 3, onnxInputSize, onnxInputSize})
		if err == nil {
			_, _, _, err = onnxOutputLayout(dims, classCount, -1)
			if err == nil {
				return session, nil
			}
		}
		lastErr = err
		_ = session.Close()
	}
	if lastErr == nil {
		lastErr = errors.New("no candidate input/output name worked")
	}
	return nil, fmt.Errorf("minimap: open YOLO ONNX model %s: %w", modelPath, lastErr)
}

func loadONNXClasses(path string) ([]onnxClass, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("minimap: read classes %s: %w", path, err)
	}
	var classes []onnxClass
	if err := json.Unmarshal(data, &classes); err != nil {
		return nil, fmt.Errorf("minimap: decode classes %s: %w", path, err)
	}
	if len(classes) == 0 {
		return nil, fmt.Errorf("minimap: classes %s is empty", path)
	}
	sort.Slice(classes, func(i, j int) bool { return classes[i].ID < classes[j].ID })
	seen := make(map[string]bool, len(classes))
	for i := range classes {
		if classes[i].ID != i {
			return nil, fmt.Errorf("minimap: classes %s has id %d at index %d", path, classes[i].ID, i)
		}
		slug := strings.ToLower(strings.TrimSpace(classes[i].Slug))
		if slug == "" {
			slug = strings.ToLower(strings.TrimSpace(classes[i].DisplayName))
		}
		if slug == "" {
			return nil, fmt.Errorf("minimap: classes %s index %d has no slug", path, i)
		}
		if seen[slug] {
			return nil, fmt.Errorf("minimap: classes %s duplicates slug %q", path, slug)
		}
		seen[slug] = true
		classes[i].Slug = slug
	}
	return classes, nil
}

func newONNXDetector(cfg ONNXConfig, session onnxRunner, classes []onnxClass) (*ONNXDetector, error) {
	if session == nil {
		return nil, fmt.Errorf("minimap: ONNX session is nil")
	}
	if len(classes) == 0 {
		return nil, fmt.Errorf("minimap: ONNX classes are empty")
	}
	transform, err := mustPositiveTransform(cfg.Transform)
	if err != nil {
		return nil, err
	}
	conf := cfg.ConfThreshold
	if !(conf > 0) || math.IsNaN(conf) || math.IsInf(conf, 0) {
		conf = onnxDefaultConf
	}
	iou := cfg.IoUThreshold
	if !(iou > 0) || math.IsNaN(iou) || math.IsInf(iou, 0) {
		iou = onnxDefaultIoU
	}
	if iou > 1 {
		iou = 1
	}
	d := &ONNXDetector{
		session:   session,
		classes:   classes,
		transform: transform,
		scale:     float64(transform.Size) / referenceSize,
		conf:      conf,
		iou:       iou,
		attack:    normalizeONNXAgents(cfg.AttackAgents),
		defense:   normalizeONNXAgents(cfg.DefenseAgents),
	}
	d.attackSet = stringSet(d.attack)
	d.defenseSet = stringSet(d.defense)
	if universe := unionSorted(d.attack, d.defense); len(universe) > 0 {
		d.universe = stringSet(universe)
	}
	d.view = newViewCone(d.scale)
	d.ringRIn = 5.5 * d.scale
	d.ringROut = 9.0 * d.scale
	d.centerR = 3.5 * d.scale
	if cfg.Map != nil {
		alpha := alphaMask01(cfg.Map)
		rot := rotateFloatCW(alpha, transform.RotK)
		d.mapAlpha = resizeArea(rot, transform.Size, transform.Size)
	}
	if cfg.Background != nil {
		d.background = rgbFromImageRegion(cfg.Background, cfg.Background.Bounds())
		d.backgroundOK = true
	}
	return d, nil
}

func normalizeONNXAgents(in []string) []string {
	out := make([]string, 0, len(in))
	for _, slug := range in {
		slug = strings.ToLower(strings.TrimSpace(slug))
		if slug != "" {
			out = append(out, slug)
		}
	}
	return sortedUnique(out)
}

func stringSet(in []string) map[string]struct{} {
	out := make(map[string]struct{}, len(in))
	for _, s := range in {
		out[s] = struct{}{}
	}
	return out
}

func preprocessYOLO640(frame image.Image, roi image.Rectangle) ([]float32, float64, float64, float64, error) {
	if frame == nil || frame.Bounds().Empty() {
		return nil, 0, 0, 0, ErrEmptyFrame
	}
	clamped := roi.Intersect(frame.Bounds())
	if clamped.Empty() {
		return nil, 0, 0, 0, ErrInvalidROI
	}
	srcW, srcH := clamped.Dx(), clamped.Dy()
	scale := math.Min(float64(onnxInputSize)/float64(srcW), float64(onnxInputSize)/float64(srcH))
	outW := int(math.Round(float64(srcW) * scale))
	outH := int(math.Round(float64(srcH) * scale))
	if outW < 1 {
		outW = 1
	}
	if outH < 1 {
		outH = 1
	}
	if outW > onnxInputSize {
		outW = onnxInputSize
	}
	if outH > onnxInputSize {
		outH = onnxInputSize
	}
	padX := float64((onnxInputSize - outW) / 2)
	padY := float64((onnxInputSize - outH) / 2)
	resized := image.NewNRGBA(image.Rect(0, 0, outW, outH))
	xdraw.ApproxBiLinear.Scale(resized, resized.Bounds(), frame, clamped, xdraw.Src, nil)
	plane := onnxInputSize * onnxInputSize
	tensor := make([]float32, 3*plane)
	pad := float32(onnxPadGray)
	for i := range tensor {
		tensor[i] = pad
	}
	offX := int(padX)
	offY := int(padY)
	for y := 0; y < outH; y++ {
		for x := 0; x < outW; x++ {
			pixel := resized.NRGBAAt(x, y)
			i := (offY+y)*onnxInputSize + offX + x
			tensor[i] = float32(pixel.R) / 255
			tensor[plane+i] = float32(pixel.G) / 255
			tensor[2*plane+i] = float32(pixel.B) / 255
		}
	}
	return tensor, scale, padX, padY, nil
}

func onnxOutputLayout(dims []int64, classCount, count int) (channels, n int, transposed bool, err error) {
	if len(dims) != 3 || dims[0] != 1 {
		return 0, 0, false, fmt.Errorf("minimap: YOLO output shape %v, want [1 4+C N]", dims)
	}
	channels = 4 + classCount
	for _, flip := range []bool{false, true} {
		var width int
		if flip {
			if dims[2] != int64(channels) {
				continue
			}
			width = int(dims[1])
		} else {
			if dims[1] != int64(channels) {
				continue
			}
			width = int(dims[2])
		}
		if width <= 0 && count > 0 {
			width = count / channels
		}
		if count > 0 && width*channels != count {
			continue
		}
		return channels, width, flip, nil
	}
	if count > 0 && count%channels == 0 {
		return channels, count / channels, false, nil
	}
	return 0, 0, false, fmt.Errorf("minimap: YOLO output shape %v has no %d-channel axis for %d classes", dims, channels, classCount)
}

func decodeYOLOOutput(output []float32, dims []int64, classes []onnxClass, confThreshold, iouThreshold float64, universe map[string]struct{}) ([]yoloDetection, *yoloDetection, error) {
	if len(classes) == 0 {
		return nil, nil, fmt.Errorf("minimap: no classes for YOLO output")
	}
	channels, n, transposed, err := onnxOutputLayout(dims, len(classes), len(output))
	if err != nil {
		return nil, nil, err
	}
	if n <= 0 {
		return nil, nil, nil
	}
	if !(confThreshold > 0) || math.IsNaN(confThreshold) || math.IsInf(confThreshold, 0) {
		confThreshold = onnxDefaultConf
	}
	if !(iouThreshold > 0) || math.IsNaN(iouThreshold) || math.IsInf(iouThreshold, 0) {
		iouThreshold = onnxDefaultIoU
	}
	if iouThreshold > 1 {
		iouThreshold = 1
	}
	at := func(c, i int) float64 {
		if transposed {
			return float64(output[i*channels+c])
		}
		return float64(output[c*n+i])
	}
	var dets, spikes []yoloDetection
	for i := 0; i < n; i++ {
		best := 0
		bestProb := at(4, i)
		for c := 1; c < len(classes); c++ {
			if p := at(4+c, i); p > bestProb {
				best, bestProb = c, p
			}
		}
		if math.IsNaN(bestProb) || bestProb < confThreshold {
			continue
		}
		det := yoloDetection{
			cx:    at(0, i),
			cy:    at(1, i),
			w:     at(2, i),
			h:     at(3, i),
			conf:  bestProb,
			class: best,
		}
		if classes[best].Slug == onnxSpikeSlug {
			det.slug = onnxSpikeSlug
			spikes = append(spikes, det)
			continue
		}
		probs := make([]float64, len(classes))
		for c := range probs {
			probs[c] = at(4+c, i)
		}
		det.scores, det.slug, det.agentScore = classifyProbabilities(probs, classes, universe)
		dets = append(dets, det)
	}
	dets = nmsYOLO(dets, iouThreshold)
	spikes = nmsYOLO(spikes, iouThreshold)
	var spike *yoloDetection
	if len(spikes) > 0 {
		best := spikes[0]
		spike = &best
	}
	return dets, spike, nil
}

func classifyProbabilities(probs []float64, classes []onnxClass, universe map[string]struct{}) (map[string]float64, string, float64) {
	scores := make(map[string]float64, len(classes))
	bestSlug := ""
	best := -1.0
	for i, class := range classes {
		if i >= len(probs) || class.Slug == onnxSpikeSlug {
			continue
		}
		p := probs[i]
		if p < 0 {
			p = 0
		}
		if len(universe) > 0 {
			if _, ok := universe[class.Slug]; !ok {
				continue
			}
			if p > 0 {
				p = math.Min(1, p*onnxUniverseBoost)
			}
		}
		if p >= onnxScoreFloor {
			scores[class.Slug] = p
		}
		if p > best {
			best = p
			bestSlug = class.Slug
		}
	}
	if bestSlug == "" {
		return nil, "", 0
	}
	if best < 0 {
		best = 0
	}
	if _, ok := scores[bestSlug]; !ok {
		scores[bestSlug] = best
	}
	return scores, bestSlug, best
}

func nmsYOLO(dets []yoloDetection, iouThreshold float64) []yoloDetection {
	if len(dets) == 0 {
		return nil
	}
	ordered := make([]yoloDetection, len(dets))
	copy(ordered, dets)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].conf != ordered[j].conf {
			return ordered[i].conf > ordered[j].conf
		}
		return ordered[i].class < ordered[j].class
	})
	kept := make([]yoloDetection, 0, len(ordered))
	for _, det := range ordered {
		drop := false
		for _, other := range kept {
			if yoloIoU(det, other) > iouThreshold {
				drop = true
				break
			}
		}
		if !drop {
			kept = append(kept, det)
		}
	}
	return kept
}

func yoloIoU(a, b yoloDetection) float64 {
	ax0, ay0 := a.cx-a.w/2, a.cy-a.h/2
	ax1, ay1 := a.cx+a.w/2, a.cy+a.h/2
	bx0, by0 := b.cx-b.w/2, b.cy-b.h/2
	bx1, by1 := b.cx+b.w/2, b.cy+b.h/2
	interW := math.Min(ax1, bx1) - math.Max(ax0, bx0)
	interH := math.Min(ay1, by1) - math.Max(ay0, by0)
	if interW <= 0 || interH <= 0 {
		return 0
	}
	inter := interW * interH
	union := a.w*a.h + b.w*b.h - inter
	if union <= 0 {
		return 0
	}
	return inter / union
}

func (d *ONNXDetector) Detect(frame image.Image, roi image.Rectangle) ([]Candidate, error) {
	if d == nil || d.session == nil {
		return nil, errONNXClosed
	}
	clamped, err := checkROI(frame, roi)
	if err != nil {
		return nil, err
	}
	tensor, scale, padX, padY, err := preprocessYOLO640(frame, clamped)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil, errONNXClosed
	}
	output, dims, err := d.session.Run(tensor, []int64{1, 3, onnxInputSize, onnxInputSize})
	d.mu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("minimap: ONNX run: %w", err)
	}
	dets, spike, err := decodeYOLOOutput(output, dims, d.classes, d.conf, d.iou, d.universe)
	if err != nil {
		return nil, err
	}
	if spike != nil {
		if px, py, ok := onnxFramePoint(spike.cx, spike.cy, clamped, scale, padX, padY); ok {
			d.mu.Lock()
			if !d.spikeOK || spike.conf >= d.spikeConf {
				d.spikePX, d.spikePY, d.spikeConf, d.spikeOK = px, py, spike.conf, true
			}
			d.mu.Unlock()
		}
	}
	if len(dets) == 0 {
		return nil, nil
	}
	crop := rgbFromImageRegion(frame, clamped)
	w, h := crop.w, crop.h
	hue, sat, val := crop.hsv()
	floor, playable := d.playableMasks(clamped, w, h)
	rings := computeRingField(crop, hue, sat, val, playable, d.ringRIn, d.ringROut, d.centerR)
	coneEnergy, err := d.coneEnergyForCrop(frame, clamped, crop, floor, sat, val)
	if err != nil {
		return nil, err
	}
	out := make([]Candidate, 0, len(dets))
	for _, det := range dets {
		px, py, ok := onnxFramePoint(det.cx, det.cy, clamped, scale, padX, padY)
		if !ok {
			continue
		}
		cx := clampInt(int(math.Round((det.cx-padX)/scale)), 0, w-1)
		cy := clampInt(int(math.Round((det.cy-padY)/scale)), 0, h-1)
		box := onnxLocalBox(det, scale, padX, padY, w, h)
		red, teal, white := ringBandCounts(hue, sat, val, w, h, box, onnxRingBand)
		role := d.roleFor(det.slug, red, teal, white, hue, sat, val, w, h, cx, cy)
		ringScore := max3x3(rings.atk, cx, cy, w, h)
		teamMask := rings.atkMask
		if role == RoleDefense {
			ringScore = max3x3(rings.def, cx, cy, w, h)
			teamMask = rings.defMask
		}
		whiteScore := max3x3(rings.white, cx, cy, w, h)
		dx, dy, conf := d.view.estimate(cx, cy, coneEnergy, teamMask, w, h)
		out = append(out, Candidate{
			PX:             px,
			PY:             py,
			Role:           role,
			RingScore:      ringScore,
			WhiteRingScore: whiteScore,
			AgentScore:     det.agentScore,
			Agent:          det.slug,
			AgentScores:    det.scores,
			ViewDX:         dx,
			ViewDY:         dy,
			ViewConf:       conf,
		})
	}
	return out, nil
}

func onnxFramePoint(cx, cy float64, roi image.Rectangle, scale, padX, padY float64) (float64, float64, bool) {
	if scale <= 0 {
		return 0, 0, false
	}
	return float64(roi.Min.X) + (cx-padX)/scale, float64(roi.Min.Y) + (cy-padY)/scale, true
}

func onnxLocalBox(det yoloDetection, scale, padX, padY float64, w, h int) image.Rectangle {
	if scale <= 0 {
		return image.Rectangle{}
	}
	x0 := int(math.Round((det.cx - det.w/2 - padX) / scale))
	y0 := int(math.Round((det.cy - det.h/2 - padY) / scale))
	x1 := int(math.Round((det.cx + det.w/2 - padX) / scale))
	y1 := int(math.Round((det.cy + det.h/2 - padY) / scale))
	return image.Rect(x0, y0, x1, y1).Intersect(image.Rect(0, 0, w, h))
}

func (d *ONNXDetector) playableMasks(roi image.Rectangle, w, h int) (floor, playable []bool) {
	n := w * h
	floor = make([]bool, n)
	playable = make([]bool, n)
	if d.mapAlpha == nil {
		for i := range floor {
			floor[i] = true
			playable[i] = true
		}
		return floor, playable
	}
	canvas := make([]float32, n)
	ox := d.transform.X0 - roi.Min.X
	oy := d.transform.Y0 - roi.Min.Y
	for y := 0; y < d.transform.Size; y++ {
		fy := oy + y
		if fy < 0 || fy >= h {
			continue
		}
		row := fy * w
		for x := 0; x < d.transform.Size; x++ {
			fx := ox + x
			if fx < 0 || fx >= w {
				continue
			}
			canvas[row+fx] = d.mapAlpha.px[y*d.transform.Size+x]
		}
	}
	dilated := maxFilter(canvas, w, h, 10)
	for i := range floor {
		floor[i] = canvas[i] > 0.3
		playable[i] = dilated[i] > 0.1
	}
	return floor, playable
}

func (d *ONNXDetector) coneEnergyForCrop(frame image.Image, roi image.Rectangle, crop *rgbImage, floor []bool, sat, val []uint8) ([]float32, error) {
	n := crop.w * crop.h
	out := make([]float32, n)
	var bg *rgbImage
	if d.backgroundOK {
		bx := roi.Min.X - frame.Bounds().Min.X
		by := roi.Min.Y - frame.Bounds().Min.Y
		if bx < 0 || by < 0 || bx+crop.w > d.background.w || by+crop.h > d.background.h {
			return nil, ErrBackgroundMismatch
		}
		bg = d.background.crop(bx, by, crop.w, crop.h)
	}
	for i := 0; i < n; i++ {
		if !floor[i] {
			continue
		}
		bgV := 0.0
		if bg != nil {
			bgV = float64(max3(int(bg.r[i]), int(bg.g[i]), int(bg.b[i])))
		}
		dv := float64(val[i]) - bgV
		if dv <= 0 {
			continue
		}
		s := float64(sat[i]) / 85
		out[i] = float32(dv * math.Exp(-s*s))
	}
	return out, nil
}

func (d *ONNXDetector) roleFor(slug string, red, teal, white int, hue, sat, val []uint8, w, h, cx, cy int) string {
	switch {
	case red >= onnxMinRingPixels && red > teal:
		return RoleAttack
	case teal >= onnxMinRingPixels && teal > red:
		return RoleDefense
	case white >= onnxMinRingPixels:
		if role, ok := d.nearestRingRole(hue, sat, val, w, h, cx, cy); ok {
			return role
		}
	}
	if _, ok := d.attackSet[slug]; ok {
		return RoleAttack
	}
	if _, ok := d.defenseSet[slug]; ok {
		return RoleDefense
	}
	return RoleAttack
}

func (d *ONNXDetector) nearestRingRole(hue, sat, val []uint8, w, h, cx, cy int) (string, bool) {
	rMin := int(math.Ceil(d.ringROut * 1.2))
	rMax := int(math.Ceil(d.ringROut * 4))
	if rMin < 2 {
		rMin = 2
	}
	for r := rMin; r <= rMax; r++ {
		inner := float64(r) - 1
		if inner < 0 {
			inner = 0
		}
		outer := float64(r) + 1
		x0 := clampInt(int(math.Floor(float64(cx)-outer)), 0, w-1)
		x1 := clampInt(int(math.Ceil(float64(cx)+outer)), 0, w-1)
		y0 := clampInt(int(math.Floor(float64(cy)-outer)), 0, h-1)
		y1 := clampInt(int(math.Ceil(float64(cy)+outer)), 0, h-1)
		red, teal := 0, 0
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				dist := math.Hypot(float64(x-cx), float64(y-cy))
				if dist < inner || dist > outer {
					continue
				}
				switch onnxHueKind(hue[y*w+x], sat[y*w+x], val[y*w+x]) {
				case 1:
					red++
				case 2:
					teal++
				}
			}
		}
		if red > teal && red >= 2 {
			return RoleAttack, true
		}
		if teal > red && teal >= 2 {
			return RoleDefense, true
		}
	}
	return "", false
}

func ringBandCounts(hue, sat, val []uint8, w, h int, box image.Rectangle, band int) (red, teal, white int) {
	box = box.Intersect(image.Rect(0, 0, w, h))
	if box.Empty() {
		return 0, 0, 0
	}
	if band < 0 {
		band = 0
	}
	scan := box.Inset(-band).Intersect(image.Rect(0, 0, w, h))
	for y := scan.Min.Y; y < scan.Max.Y; y++ {
		for x := scan.Min.X; x < scan.Max.X; x++ {
			if onnxBoxBorderDistance(x, y, box) > band {
				continue
			}
			switch onnxHueKind(hue[y*w+x], sat[y*w+x], val[y*w+x]) {
			case 1:
				red++
			case 2:
				teal++
			case 3:
				white++
			}
		}
	}
	return red, teal, white
}

func onnxBoxBorderDistance(x, y int, box image.Rectangle) int {
	dx := 0
	if x < box.Min.X {
		dx = box.Min.X - x
	} else if x >= box.Max.X {
		dx = x - box.Max.X + 1
	}
	dy := 0
	if y < box.Min.Y {
		dy = box.Min.Y - y
	} else if y >= box.Max.Y {
		dy = y - box.Max.Y + 1
	}
	if dx > 0 || dy > 0 {
		if dx > dy {
			return dx
		}
		return dy
	}
	edge := x - box.Min.X
	if v := box.Max.X - 1 - x; v < edge {
		edge = v
	}
	if v := y - box.Min.Y; v < edge {
		edge = v
	}
	if v := box.Max.Y - 1 - y; v < edge {
		edge = v
	}
	return edge
}

func onnxHueKind(h, s, v uint8) int {
	switch {
	case (h <= 16 || h >= 158) && s >= 50 && v >= 75:
		return 1
	case h >= 70 && h <= 108 && s >= 45 && v >= 85:
		return 2
	case s <= 55 && v >= 195:
		return 3
	default:
		return 0
	}
}

func (d *ONNXDetector) LastSpike() (px, py, conf float64, ok bool) {
	if d == nil {
		return 0, 0, 0, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.spikePX, d.spikePY, d.spikeConf, d.spikeOK
}

func (d *ONNXDetector) Close() error {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	session := d.session
	d.mu.Unlock()
	if session == nil {
		return nil
	}
	return session.Close()
}
