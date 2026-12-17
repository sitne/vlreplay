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
	"strconv"
	"strings"
	"sync"

	xdraw "golang.org/x/image/draw"

	"github.com/sitne/vlreplay/internal/infer"
)

const (
	onnxInputSize       = 640
	onnxPadGray         = 114.0 / 255.0
	onnxDefaultConf     = 0.18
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
	onnxPlayerDotSlug   = "player_dot_numbered"
	onnxCenterMergeRate = 0.65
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

	maskROI    image.Rectangle
	maskFloor  []bool
	maskPlayab []bool
	maskReady  bool
}

type onnxRingStats struct {
	red        int
	teal       int
	white      int
	atkScore   float64
	defScore   float64
	whiteScore float64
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

func normalizeONNXSlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "/", "")
	return s
}

func isSpikeSlug(slug string) bool {
	return slug == onnxSpikeSlug || slug == "spike_planted"
}

func isNonPlayerAbilitySlug(slug string) bool {
	if strings.HasPrefix(slug, "possessable_") ||
		strings.HasPrefix(slug, "icon_") ||
		strings.HasPrefix(slug, "smoke_") ||
		strings.HasPrefix(slug, "deployable_") {
		return true
	}
	switch slug {
	case "death_x", "wall_line", "zone_scan", "summon_drone":
		return true
	}
	return false
}

func loadONNXClasses(path string) ([]onnxClass, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("minimap: read classes %s: %w", path, err)
	}
	var classes []onnxClass
	if err := json.Unmarshal(data, &classes); err != nil {
		var names []string
		if err2 := json.Unmarshal(data, &names); err2 != nil {
			return nil, fmt.Errorf("minimap: decode classes %s: %w", path, err)
		}
		classes = make([]onnxClass, len(names))
		for i, name := range names {
			classes[i] = onnxClass{
				ID:          i,
				DisplayName: name,
				Slug:        normalizeONNXSlug(name),
			}
		}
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
		slug := normalizeONNXSlug(classes[i].Slug)
		if slug == "" {
			slug = normalizeONNXSlug(classes[i].DisplayName)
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
		if env := strings.TrimSpace(os.Getenv("VLREPLAY_ONNX_CONF")); env != "" {
			if v, err := strconv.ParseFloat(env, 64); err == nil && v > 0 && v < 1 {
				conf = v
			}
		}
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
		if math.IsNaN(bestProb) {
			continue
		}
		effProb := bestProb
		if effProb < confThreshold && len(universe) > 0 {
			var uSum, uBest float64
			for c, cls := range classes {
				if isSpikeSlug(cls.Slug) || isNonPlayerAbilitySlug(cls.Slug) {
					continue
				}
				if _, ok := universe[cls.Slug]; !ok {
					continue
				}
				p := at(4+c, i)
				if p > 0 {
					uSum += p
					if p > uBest {
						uBest = p
					}
				}
			}
			if uBest >= onnxScoreFloor {
				boosted := math.Min(1, math.Max(uBest*onnxUniverseBoost, uSum))
				if boosted > effProb {
					effProb = boosted
				}
			}
		}
		if effProb < confThreshold {
			continue
		}
		det := yoloDetection{
			cx:    at(0, i),
			cy:    at(1, i),
			w:     at(2, i),
			h:     at(3, i),
			conf:  effProb,
			class: best,
		}
		if isSpikeSlug(classes[best].Slug) {
			det.slug = onnxSpikeSlug
			spikes = append(spikes, det)
			continue
		}
		if isNonPlayerAbilitySlug(classes[best].Slug) {
			continue
		}
		probs := make([]float64, len(classes))
		for c := range probs {
			probs[c] = at(4+c, i)
		}
		det.scores, det.slug, det.agentScore = classifyProbabilities(probs, classes, universe)
		dets = append(dets, det)
	}
	dets = suppressCloseDetections(nmsYOLO(dets, iouThreshold))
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
		if i >= len(probs) || isSpikeSlug(class.Slug) || class.Slug == onnxPlayerDotSlug || isNonPlayerAbilitySlug(class.Slug) {
			continue
		}
		if len(universe) > 0 {
			if _, ok := universe[class.Slug]; !ok {
				continue
			}
		}
		p := probs[i]
		if p < 0 {
			p = 0
		}
		if len(universe) > 0 && p > 0 {
			p = math.Min(1, p*onnxUniverseBoost)
		}
		if p >= onnxScoreFloor {
			scores[class.Slug] = p
		}
		if p > best {
			best = p
			bestSlug = class.Slug
		}
	}
	if bestSlug == "" || best < onnxScoreFloor {
		return scores, "", 0
	}
	if _, ok := scores[bestSlug]; !ok {
		scores[bestSlug] = best
	}
	return scores, bestSlug, best
}

func suppressCloseDetections(dets []yoloDetection) []yoloDetection {
	if len(dets) < 2 {
		return dets
	}
	kept := make([]yoloDetection, 0, len(dets))
	for _, det := range dets {
		duplicate := false
		for _, other := range kept {
			diameter := math.Max(math.Min(det.w, det.h), math.Min(other.w, other.h))
			if diameter <= 0 {
				continue
			}
			limit := diameter * onnxCenterMergeRate
			dx, dy := det.cx-other.cx, det.cy-other.cy
			if dx*dx+dy*dy < limit*limit {
				duplicate = true
				break
			}
		}
		if !duplicate {
			kept = append(kept, det)
		}
	}
	return kept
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
	w, h := clamped.Dx(), clamped.Dy()
	floor, playable := d.playableMasksCached(clamped, w, h)
	if spike != nil {
		if px, py, ok := onnxFramePoint(spike.cx, spike.cy, clamped, scale, padX, padY); ok {
			scx := clampInt(int(math.Round((spike.cx-padX)/scale)), 0, w-1)
			scy := clampInt(int(math.Round((spike.cy-padY)/scale)), 0, h-1)
			if playable[scy*w+scx] {
				d.mu.Lock()
				if !d.spikeOK || spike.conf >= d.spikeConf {
					d.spikePX, d.spikePY, d.spikeConf, d.spikeOK = px, py, spike.conf, true
				}
				d.mu.Unlock()
			}
		}
	}
	if len(dets) == 0 {
		return nil, nil
	}
	crop := rgbFromImageRegion(frame, clamped)
	hue, sat, val := crop.hsv()
	bg, bgX0, bgY0, err := d.backgroundForROI(frame, clamped, w, h)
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
		if !playable[cy*w+cx] {
			continue
		}
		box := onnxLocalBox(det, scale, padX, padY, w, h)
		stats := sampleONNXRing(hue, sat, val, w, h, cx, cy, d.ringRIn, d.ringROut, d.centerR)
		red, teal, white := ringBandCounts(hue, sat, val, w, h, box, onnxRingBand)
		stats.red += red
		stats.teal += teal
		stats.white += white
		role := d.roleFor(det.slug, stats, hue, sat, val, w, h, cx, cy)
		ringScore := math.Max(stats.atkScore, stats.defScore)
		if role == RoleAttack {
			ringScore = stats.atkScore
		} else if role == RoleDefense {
			ringScore = stats.defScore
		}
		dx, dy, conf := d.estimateView(cx, cy, hue, sat, val, floor, playable, bg, bgX0, bgY0, w, h, onnxTeamKind(role))
		out = append(out, Candidate{
			PX:             px,
			PY:             py,
			Role:           role,
			RingScore:      ringScore,
			WhiteRingScore: stats.whiteScore,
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

func sampleONNXRing(hue, sat, val []uint8, w, h, cx, cy int, rIn, rOut, centerR float64) onnxRingStats {
	var stats onnxRingStats
	if w <= 0 || h <= 0 || cx < 0 || cx >= w || cy < 0 || cy >= h || rOut <= 0 {
		return stats
	}
	outer := int(math.Ceil(rOut))
	inner2, outer2, center2 := rIn*rIn, rOut*rOut, centerR*centerR
	var redRing, tealRing, whiteRing int
	var redCenter, tealCenter, whiteCenter int
	var ringPixels, centerPixels int
	for y := maxInt(0, cy-outer); y <= minInt(h-1, cy+outer); y++ {
		dy := float64(y - cy)
		for x := maxInt(0, cx-outer); x <= minInt(w-1, cx+outer); x++ {
			dx := float64(x - cx)
			d2 := dx*dx + dy*dy
			if d2 > outer2 {
				continue
			}
			kind := onnxHueKind(hue[y*w+x], sat[y*w+x], val[y*w+x])
			if d2 >= inner2 {
				ringPixels++
				switch kind {
				case 1:
					redRing++
				case 2:
					tealRing++
				case 3:
					whiteRing++
				}
			} else if d2 <= center2 {
				centerPixels++
				switch kind {
				case 1:
					redCenter++
				case 2:
					tealCenter++
				case 3:
					whiteCenter++
				}
			}
		}
	}
	stats.red, stats.teal, stats.white = redRing, tealRing, whiteRing
	if ringPixels > 0 {
		ringInv := 1.0 / float64(ringPixels)
		centerInv := 0.0
		if centerPixels > 0 {
			centerInv = 1.0 / float64(centerPixels)
		}
		stats.atkScore = clamp01(float64(redRing)*ringInv - 0.6*float64(redCenter)*centerInv)
		stats.defScore = clamp01(float64(tealRing)*ringInv - 0.6*float64(tealCenter)*centerInv)
		stats.whiteScore = clamp01(float64(whiteRing)*ringInv - 0.6*float64(whiteCenter)*centerInv)
	}
	return stats
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func onnxTeamKind(role string) int {
	switch role {
	case RoleAttack:
		return 1
	case RoleDefense:
		return 2
	}
	return 0
}

func (d *ONNXDetector) playableMasksCached(roi image.Rectangle, w, h int) ([]bool, []bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.maskReady && d.maskROI == roi && len(d.maskFloor) == w*h && len(d.maskPlayab) == w*h {
		return d.maskFloor, d.maskPlayab
	}
	floor, playable := d.playableMasks(roi, w, h)
	d.maskROI, d.maskFloor, d.maskPlayab, d.maskReady = roi, floor, playable, true
	return floor, playable
}

func (d *ONNXDetector) backgroundForROI(frame image.Image, roi image.Rectangle, w, h int) (*rgbImage, int, int, error) {
	if !d.backgroundOK {
		return nil, 0, 0, nil
	}
	bx := roi.Min.X - frame.Bounds().Min.X
	by := roi.Min.Y - frame.Bounds().Min.Y
	if bx < 0 || by < 0 || bx+w > d.background.w || by+h > d.background.h {
		return nil, 0, 0, ErrBackgroundMismatch
	}
	return d.background, bx, by, nil
}

func (d *ONNXDetector) estimateView(cx, cy int, hue, sat, val []uint8, floor, playable []bool, bg *rgbImage, bgX0, bgY0, w, h, teamKind int) (float64, float64, float64) {
	v := d.view
	if v == nil {
		return 1, 0, 0
	}
	vr := v.viewRad
	if cx-vr < 0 || cy-vr < 0 || cx+vr >= w || cy+vr >= h {
		return 1, 0, 0
	}
	grid := 2*vr + 1
	var coneHist, tipHist [72]float64
	for gy := 0; gy < grid; gy++ {
		y := cy - vr + gy
		for gx := 0; gx < grid; gx++ {
			i := gy*grid + gx
			if !v.coneMask[i] && !v.tipMask[i] {
				continue
			}
			x := cx - vr + gx
			idx := y*w + x
			if v.coneMask[i] && floor[idx] {
				dv := float64(val[idx])
				if bg != nil {
					bi := (bgY0+y)*bg.w + bgX0 + x
					dv -= float64(max3(int(bg.r[bi]), int(bg.g[bi]), int(bg.b[bi])))
				}
				if dv > 0 {
					s := float64(sat[idx]) / 85
					coneHist[v.coneBins[i]] += dv * math.Exp(-s*s)
				}
			}
			if v.tipMask[i] && teamKind != 0 && playable[idx] && onnxHueKind(hue[idx], sat[idx], val[idx]) == teamKind {
				tipHist[v.tipBins[i]]++
			}
		}
	}
	coneSm := circularSmooth(coneHist[:], 5)
	tipSm := circularSmooth(tipHist[:], 2)
	cMax := maxSlice(coneSm)
	tMax := maxSlice(tipSm)
	var comb [72]float64
	for i := 0; i < 72; i++ {
		cNorm := 0.0
		if cMax > 1e-5 {
			cNorm = coneSm[i] / cMax
		}
		tNorm := 0.0
		if tMax > 1e-5 {
			tNorm = tipSm[i] / tMax
		}
		comb[i] = 0.5*cNorm + tNorm
	}
	peak := 0
	for i := 1; i < 72; i++ {
		if comb[i] > comb[peak] {
			peak = i
		}
	}
	conf := cMax/30.0 + 0.5*float64(b2i(tMax > 1))
	if conf > 1 {
		conf = 1
	}
	var vx, vy float64
	for delta := -3; delta <= 3; delta++ {
		idx := (peak + delta + 72) % 72
		weight := math.Max(0, comb[idx])
		vx += weight * math.Cos(v.binAngles[idx])
		vy += weight * math.Sin(v.binAngles[idx])
	}
	norm := math.Hypot(vx, vy)
	if norm == 0 {
		norm = 1
	}
	return vx / norm, vy / norm, conf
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

func (d *ONNXDetector) roleFor(slug string, stats onnxRingStats, hue, sat, val []uint8, w, h, cx, cy int) string {
	switch {
	case stats.red >= onnxMinRingPixels && stats.red > stats.teal:
		return RoleAttack
	case stats.teal >= onnxMinRingPixels && stats.teal > stats.red:
		return RoleDefense
	}
	_, attack := d.attackSet[slug]
	_, defense := d.defenseSet[slug]
	switch {
	case attack && !defense:
		return RoleAttack
	case defense && !attack:
		return RoleDefense
	}
	if stats.white >= onnxMinRingPixels {
		if role, ok := d.nearestRingRole(hue, sat, val, w, h, cx, cy); ok {
			return role
		}
	}
	if len(d.attackSet) == 0 && len(d.defenseSet) == 0 {
		return RoleAttack
	}
	return ""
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
