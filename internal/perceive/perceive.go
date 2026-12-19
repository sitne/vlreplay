package perceive

import (
	"errors"
	"fmt"
	"math"
)

const (
	InputChannels           = 7
	DefaultAgentsTensor     = "agent_heatmaps"
	DefaultViewTensor       = "view_vec"
	DefaultRingTensor       = "ring_logits"
	DefaultSpikeTensor      = "spike_map"
	DefaultDeathXTensor     = "deathx_map"
	DefaultSmokeTensor      = "smoke_map"
	DefaultPeakThreshold    = float32(0.25)
	DefaultPeakNeighborhood = 1
)

type InferenceSession interface {
	Run(input []float32, shape []int64) (outputs map[string][]float32, dims map[string][]int64, err error)
	Close() error
}

type Config struct {
	AgentsTensor          string
	ViewTensor            string
	RingTensor            string
	SpikeTensor           string
	DeathXTensor          string
	SmokeTensor           string
	PeakThreshold         float32
	PeakNeighborhood      int
	MaxPeaksPerClass      int
	ApplySigmoidToAgents  bool
	ApplySigmoidToObjects bool
}

func (c Config) withDefaults() (Config, error) {
	if c.AgentsTensor == "" {
		c.AgentsTensor = DefaultAgentsTensor
	}
	if c.ViewTensor == "" {
		c.ViewTensor = DefaultViewTensor
	}
	if c.RingTensor == "" {
		c.RingTensor = DefaultRingTensor
	}
	if c.SpikeTensor == "" {
		c.SpikeTensor = DefaultSpikeTensor
	}
	if c.DeathXTensor == "" {
		c.DeathXTensor = DefaultDeathXTensor
	}
	if c.SmokeTensor == "" {
		c.SmokeTensor = DefaultSmokeTensor
	}
	if c.PeakThreshold < 0 {
		return Config{}, errors.New("perceive: PeakThreshold must be >= 0")
	}
	if c.PeakThreshold == 0 {
		c.PeakThreshold = DefaultPeakThreshold
	}
	if c.PeakNeighborhood < 0 {
		return Config{}, errors.New("perceive: PeakNeighborhood must be >= 0")
	}
	if c.PeakNeighborhood == 0 {
		c.PeakNeighborhood = DefaultPeakNeighborhood
	}
	if c.MaxPeaksPerClass < 0 {
		return Config{}, errors.New("perceive: MaxPeaksPerClass must be >= 0")
	}
	return c, nil
}

type Engine struct {
	session InferenceSession
	cfg     Config
}

func NewEngine(session InferenceSession, cfg Config) (*Engine, error) {
	if session == nil {
		return nil, errors.New("perceive: session must not be nil")
	}
	norm, err := cfg.withDefaults()
	if err != nil {
		return nil, err
	}
	return &Engine{session: session, cfg: norm}, nil
}

func (e *Engine) Close() error {
	if e == nil || e.session == nil {
		return nil
	}
	return e.session.Close()
}

type ViewVector struct {
	Cos, Sin, Conf float32
}

type RingProbs struct {
	Atk, Def, SpectatedWhite float32
}

type RingLogits struct {
	Atk, Def, SpectatedWhite float32
}

type Peak struct {
	Class      int
	X, Y       float32
	IntX, IntY int
	Score      float32
	Dx, Dy     float32
}

type HeatmapFrame struct {
	tMs           int64
	height, width int
	numAgents     int
	agentHeatmaps []float32
	agentLogits   []float32
	viewCos       []float32
	viewSin       []float32
	viewConf      []float32
	ringProbs     []float32
	ringLogits    []float32
	spikeMap      []float32
	spikeLogits   []float32
	deathXMap     []float32
	deathXLogits  []float32
	smokeMap      []float32
	smokeLogits   []float32
	peaks         []Peak
}

func (f *HeatmapFrame) TimestampMs() int64 { return f.tMs }
func (f *HeatmapFrame) Height() int        { return f.height }
func (f *HeatmapFrame) Width() int         { return f.width }
func (f *HeatmapFrame) NumAgents() int     { return f.numAgents }

func (f *HeatmapFrame) AgentHeatmap(c int) ([]float32, error) {
	if c < 0 || c >= f.numAgents {
		return nil, fmt.Errorf("perceive: agent class %d out of range [0, %d)", c, f.numAgents)
	}
	plane := f.height * f.width
	return cloneSlice(f.agentHeatmaps[c*plane : (c+1)*plane]), nil
}

func (f *HeatmapFrame) AgentLogits(c int) ([]float32, error) {
	if c < 0 || c >= f.numAgents {
		return nil, fmt.Errorf("perceive: agent class %d out of range [0, %d)", c, f.numAgents)
	}
	plane := f.height * f.width
	return cloneSlice(f.agentLogits[c*plane : (c+1)*plane]), nil
}

func (f *HeatmapFrame) AgentHeatmaps() []float32 { return cloneSlice(f.agentHeatmaps) }

func (f *HeatmapFrame) ViewVectorAt(y, x int) (ViewVector, error) {
	idx, err := f.pixelIndex(y, x)
	if err != nil {
		return ViewVector{}, err
	}
	return ViewVector{Cos: f.viewCos[idx], Sin: f.viewSin[idx], Conf: f.viewConf[idx]}, nil
}

func (f *HeatmapFrame) ViewCos() []float32  { return cloneSlice(f.viewCos) }
func (f *HeatmapFrame) ViewSin() []float32  { return cloneSlice(f.viewSin) }
func (f *HeatmapFrame) ViewConf() []float32 { return cloneSlice(f.viewConf) }

func (f *HeatmapFrame) RingProbsAt(y, x int) (RingProbs, error) {
	idx, err := f.pixelIndex(y, x)
	if err != nil {
		return RingProbs{}, err
	}
	plane := f.height * f.width
	return RingProbs{Atk: f.ringProbs[idx], Def: f.ringProbs[plane+idx], SpectatedWhite: f.ringProbs[2*plane+idx]}, nil
}

func (f *HeatmapFrame) RingLogitsAt(y, x int) (RingLogits, error) {
	idx, err := f.pixelIndex(y, x)
	if err != nil {
		return RingLogits{}, err
	}
	plane := f.height * f.width
	return RingLogits{Atk: f.ringLogits[idx], Def: f.ringLogits[plane+idx], SpectatedWhite: f.ringLogits[2*plane+idx]}, nil
}

func (f *HeatmapFrame) RingProbs() []float32    { return cloneSlice(f.ringProbs) }
func (f *HeatmapFrame) RingLogits() []float32   { return cloneSlice(f.ringLogits) }
func (f *HeatmapFrame) SpikeMap() []float32     { return cloneSlice(f.spikeMap) }
func (f *HeatmapFrame) SpikeLogits() []float32  { return cloneSlice(f.spikeLogits) }
func (f *HeatmapFrame) DeathXMap() []float32    { return cloneSlice(f.deathXMap) }
func (f *HeatmapFrame) DeathXLogits() []float32 { return cloneSlice(f.deathXLogits) }
func (f *HeatmapFrame) SmokeMap() []float32     { return cloneSlice(f.smokeMap) }
func (f *HeatmapFrame) SmokeLogits() []float32  { return cloneSlice(f.smokeLogits) }

func (f *HeatmapFrame) Peaks() []Peak {
	if len(f.peaks) == 0 {
		return nil
	}
	out := make([]Peak, len(f.peaks))
	copy(out, f.peaks)
	return out
}

func (f *HeatmapFrame) pixelIndex(y, x int) (int, error) {
	if y < 0 || y >= f.height || x < 0 || x >= f.width {
		return 0, fmt.Errorf("perceive: coordinate (%d, %d) out of bounds for %dx%d", y, x, f.height, f.width)
	}
	return y*f.width + x, nil
}

func (e *Engine) Infer(tMs int64, input []float32, h, w int) (*HeatmapFrame, error) {
	if e == nil || e.session == nil {
		return nil, errors.New("perceive: engine is not initialized")
	}
	if h <= 0 || w <= 0 {
		return nil, fmt.Errorf("perceive: invalid spatial dimensions %dx%d", h, w)
	}
	if expected := InputChannels * h * w; len(input) != expected {
		return nil, fmt.Errorf("perceive: expected input length %d (7x%dx%d), got %d", expected, h, w, len(input))
	}
	shape := []int64{1, InputChannels, int64(h), int64(w)}
	outputs, dims, err := e.session.Run(cloneSlice(input), shape)
	if err != nil {
		return nil, fmt.Errorf("perceive: inference failed: %w", err)
	}
	agentsRaw, agentsShape, err := requireTensor(outputs, dims, e.cfg.AgentsTensor, 4)
	if err != nil {
		return nil, err
	}
	if agentsShape[0] != 1 || agentsShape[1] <= 0 {
		return nil, fmt.Errorf("perceive: tensor %q must have shape [1, C>0, H, W], got %v", e.cfg.AgentsTensor, agentsShape)
	}
	numAgents, outH, outW := int(agentsShape[1]), int(agentsShape[2]), int(agentsShape[3])
	plane := outH * outW
	if outH <= 0 || outW <= 0 || len(agentsRaw) != numAgents*plane {
		return nil, fmt.Errorf("perceive: invalid tensor %q shape %v len %d", e.cfg.AgentsTensor, agentsShape, len(agentsRaw))
	}
	viewRaw, err := requireSpatialTensor(outputs, dims, e.cfg.ViewTensor, 3, outH, outW)
	if err != nil {
		return nil, err
	}
	ringRaw, err := requireSpatialTensor(outputs, dims, e.cfg.RingTensor, 3, outH, outW)
	if err != nil {
		return nil, err
	}
	spikeRaw, err := requireSpatialTensor(outputs, dims, e.cfg.SpikeTensor, 1, outH, outW)
	if err != nil {
		return nil, err
	}
	deathXRaw, err := requireSpatialTensor(outputs, dims, e.cfg.DeathXTensor, 1, outH, outW)
	if err != nil {
		return nil, err
	}
	smokeRaw, err := requireSpatialTensor(outputs, dims, e.cfg.SmokeTensor, 1, outH, outW)
	if err != nil {
		return nil, err
	}

	agentLogits := cloneSlice(agentsRaw)
	agentHeatmaps := cloneSlice(agentLogits)
	if e.cfg.ApplySigmoidToAgents {
		agentHeatmaps = applySigmoid(agentLogits)
	}
	ringLogits := cloneSlice(ringRaw)
	ringProbs := softmax3(ringLogits, plane)
	spikeLogits, deathXLogits, smokeLogits := cloneSlice(spikeRaw), cloneSlice(deathXRaw), cloneSlice(smokeRaw)
	spikeMap, deathXMap, smokeMap := cloneSlice(spikeLogits), cloneSlice(deathXLogits), cloneSlice(smokeLogits)
	if e.cfg.ApplySigmoidToObjects {
		spikeMap, deathXMap, smokeMap = applySigmoid(spikeLogits), applySigmoid(deathXLogits), applySigmoid(smokeLogits)
	}
	peaks := extractPeaksMultiClass(agentHeatmaps, numAgents, outH, outW, e.cfg.PeakThreshold, e.cfg.PeakNeighborhood, e.cfg.MaxPeaksPerClass)
	return &HeatmapFrame{
		tMs: tMs, height: outH, width: outW, numAgents: numAgents,
		agentHeatmaps: agentHeatmaps, agentLogits: agentLogits,
		viewCos: cloneSlice(viewRaw[:plane]), viewSin: cloneSlice(viewRaw[plane : 2*plane]), viewConf: cloneSlice(viewRaw[2*plane : 3*plane]),
		ringProbs: ringProbs, ringLogits: ringLogits,
		spikeMap: spikeMap, spikeLogits: spikeLogits,
		deathXMap: deathXMap, deathXLogits: deathXLogits,
		smokeMap: smokeMap, smokeLogits: smokeLogits,
		peaks: peaks,
	}, nil
}

func requireTensor(outputs map[string][]float32, dims map[string][]int64, name string, rank int) ([]float32, []int64, error) {
	data, ok := outputs[name]
	if !ok {
		return nil, nil, fmt.Errorf("perceive: missing output tensor %q", name)
	}
	shape, ok := dims[name]
	if !ok {
		return nil, nil, fmt.Errorf("perceive: missing dims for output tensor %q", name)
	}
	if len(shape) != rank {
		return nil, nil, fmt.Errorf("perceive: tensor %q must have rank %d, got shape %v", name, rank, shape)
	}
	return data, shape, nil
}

func requireSpatialTensor(outputs map[string][]float32, dims map[string][]int64, name string, channels, h, w int) ([]float32, error) {
	data, shape, err := requireTensor(outputs, dims, name, 4)
	if err != nil {
		return nil, err
	}
	if shape[0] != 1 || int(shape[1]) != channels || int(shape[2]) != h || int(shape[3]) != w || len(data) != channels*h*w {
		return nil, fmt.Errorf("perceive: tensor %q must have shape [1,%d,%d,%d], got %v (len=%d)", name, channels, h, w, shape, len(data))
	}
	return data, nil
}

func softmax3(logits []float32, plane int) []float32 {
	out := make([]float32, 3*plane)
	for i := 0; i < plane; i++ {
		l0, l1, l2 := float64(logits[i]), float64(logits[plane+i]), float64(logits[2*plane+i])
		maxVal := math.Max(l0, math.Max(l1, l2))
		e0, e1, e2 := math.Exp(l0-maxVal), math.Exp(l1-maxVal), math.Exp(l2-maxVal)
		inv := 1.0 / (e0 + e1 + e2)
		out[i], out[plane+i], out[2*plane+i] = float32(e0*inv), float32(e1*inv), float32(e2*inv)
	}
	return out
}

func applySigmoid(in []float32) []float32 {
	out := make([]float32, len(in))
	for i, v := range in {
		out[i] = float32(1.0 / (1.0 + math.Exp(-float64(v))))
	}
	return out
}

func cloneSlice(src []float32) []float32 {
	if len(src) == 0 {
		return nil
	}
	dst := make([]float32, len(src))
	copy(dst, src)
	return dst
}
