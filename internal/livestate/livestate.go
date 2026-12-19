package livestate

import "math"

type State int

const (
	StateBuyPhase State = iota
	StateLive
	StatePostPlant
	StateRoundEnd
	StateReplay
	StatePlayerCam
	StateTimeout
	StateMapOverview
	StateTransition

	numStates = 9
)

var stateNames = [numStates]string{
	StateBuyPhase:    "BUY_PHASE",
	StateLive:        "LIVE",
	StatePostPlant:   "POST_PLANT",
	StateRoundEnd:    "ROUND_END",
	StateReplay:      "REPLAY",
	StatePlayerCam:   "PLAYER_CAM",
	StateTimeout:     "TIMEOUT",
	StateMapOverview: "MAP_OVERVIEW",
	StateTransition:  "TRANSITION",
}

func (s State) String() string {
	if s >= 0 && int(s) < numStates {
		return stateNames[s]
	}
	return "UNKNOWN"
}

func (s State) IsLive() bool {
	return s == StateLive || s == StatePostPlant
}

type Signal struct {
	TMs              int64
	MinimapScore     float64
	HUDVisible       bool
	TimerVisible     bool
	SpikePlanted     bool
	TopBarVisible    bool
	MapOverviewScore float64
}

type Result struct {
	TMs            int64
	State          State
	Confidence     float64
	TransitionProb float64
}

func (r Result) IsLive() bool {
	return r.State.IsLive()
}

type Config struct {
	EmissionFloor        float64
	InitialState         State
	HasInitialState      bool
	InitialPriorStrength float64
	Transition           [numStates][numStates]float64
}

func DefaultConfig() Config {
	return Config{
		EmissionFloor: 0.02,
		Transition:    defaultTransitionMatrix(),
	}
}

type stateProfile struct {
	minimapMean     float64
	minimapStd      float64
	mapOverviewMean float64
	mapOverviewStd  float64
	pHUD            float64
	pTimer          float64
	pSpike          float64
	pTopBar         float64
}

var emissionProfiles = [numStates]stateProfile{
	StateBuyPhase:    {0.85, 0.22, 0.05, 0.15, 0.94, 0.92, 0.02, 0.95},
	StateLive:        {0.88, 0.22, 0.04, 0.15, 0.96, 0.96, 0.03, 0.96},
	StatePostPlant:   {0.84, 0.22, 0.04, 0.15, 0.95, 0.18, 0.96, 0.95},
	StateRoundEnd:    {0.55, 0.30, 0.05, 0.15, 0.78, 0.10, 0.15, 0.86},
	StateReplay:      {0.10, 0.20, 0.05, 0.15, 0.08, 0.07, 0.04, 0.10},
	StatePlayerCam:   {0.08, 0.18, 0.05, 0.15, 0.10, 0.10, 0.02, 0.82},
	StateTimeout:     {0.12, 0.22, 0.08, 0.18, 0.12, 0.88, 0.02, 0.90},
	StateMapOverview: {0.15, 0.22, 0.90, 0.18, 0.18, 0.28, 0.04, 0.78},
	StateTransition:  {0.04, 0.16, 0.04, 0.15, 0.05, 0.05, 0.02, 0.07},
}

func defaultTransitionMatrix() [numStates][numStates]float64 {
	return [numStates][numStates]float64{
		StateBuyPhase:    {0.840, 0.100, 0.005, 0.005, 0.005, 0.010, 0.015, 0.010, 0.010},
		StateLive:        {0.005, 0.920, 0.040, 0.015, 0.003, 0.003, 0.003, 0.003, 0.008},
		StatePostPlant:   {0.002, 0.005, 0.930, 0.045, 0.003, 0.003, 0.002, 0.002, 0.008},
		StateRoundEnd:    {0.050, 0.010, 0.005, 0.850, 0.030, 0.025, 0.005, 0.005, 0.020},
		StateReplay:      {0.015, 0.010, 0.002, 0.010, 0.900, 0.020, 0.008, 0.005, 0.030},
		StatePlayerCam:   {0.015, 0.010, 0.002, 0.010, 0.020, 0.895, 0.015, 0.008, 0.025},
		StateTimeout:     {0.025, 0.015, 0.002, 0.005, 0.005, 0.015, 0.910, 0.008, 0.015},
		StateMapOverview: {0.015, 0.025, 0.005, 0.005, 0.005, 0.010, 0.010, 0.910, 0.015},
		StateTransition:  {0.040, 0.040, 0.010, 0.020, 0.040, 0.030, 0.020, 0.020, 0.780},
	}
}

type Classifier struct {
	cfg         Config
	trans       [numStates][numStates]float64
	logTrans    [numStates][numStates]float64
	prior       [numStates]float64
	logPrior    [numStates]float64
	belief      [numStates]float64
	prevState   State
	lastTMs     int64
	initialized bool
}

func NewClassifier(cfg Config) *Classifier {
	norm := normalizeConfig(cfg)
	c := &Classifier{cfg: norm, trans: normalizeMatrix(norm.Transition)}
	for i := 0; i < numStates; i++ {
		for j := 0; j < numStates; j++ {
			c.logTrans[i][j] = math.Log(c.trans[i][j])
		}
	}
	c.prior = buildInitialPrior(norm)
	for i := 0; i < numStates; i++ {
		c.logPrior[i] = math.Log(c.prior[i])
	}
	c.Reset()
	return c
}

func (c *Classifier) Reset() {
	c.belief = c.prior
	c.prevState = argmax(c.belief)
	c.lastTMs = 0
	c.initialized = false
}

func (c *Classifier) Step(sig Signal) Result {
	emitLog := emissionLogProbs(sig, c.cfg.EmissionFloor)
	var unnormLog [numStates]float64
	if !c.initialized {
		for s := 0; s < numStates; s++ {
			unnormLog[s] = c.logPrior[s] + emitLog[s]
		}
	} else {
		for s := 0; s < numStates; s++ {
			var predicted float64
			for prev := 0; prev < numStates; prev++ {
				predicted += c.belief[prev] * c.trans[prev][s]
			}
			if predicted < 1e-12 {
				predicted = 1e-12
			}
			unnormLog[s] = math.Log(predicted) + emitLog[s]
		}
	}

	nextBelief := logSoftmax(unnormLog)
	state := argmax(nextBelief)
	transProb := c.prior[state]
	if c.initialized {
		transProb = c.trans[c.prevState][state]
	}

	c.belief = nextBelief
	c.prevState = state
	c.lastTMs = sig.TMs
	c.initialized = true

	return Result{TMs: sig.TMs, State: state, Confidence: nextBelief[state], TransitionProb: transProb}
}

func normalizeConfig(cfg Config) Config {
	if cfg.EmissionFloor <= 0 || cfg.EmissionFloor >= 1 {
		cfg.EmissionFloor = 0.02
	}
	if isZeroMatrix(cfg.Transition) {
		cfg.Transition = defaultTransitionMatrix()
	}
	if cfg.HasInitialState {
		if cfg.InitialState < 0 || int(cfg.InitialState) >= numStates {
			cfg.HasInitialState = false
		} else if cfg.InitialPriorStrength <= 0 || cfg.InitialPriorStrength >= 1 {
			cfg.InitialPriorStrength = 0.60
		}
	}
	return cfg
}

func buildInitialPrior(cfg Config) [numStates]float64 {
	var p [numStates]float64
	if cfg.HasInitialState {
		rem := (1.0 - cfg.InitialPriorStrength) / float64(numStates-1)
		for i := 0; i < numStates; i++ {
			if State(i) == cfg.InitialState {
				p[i] = cfg.InitialPriorStrength
			} else {
				p[i] = rem
			}
		}
		return p
	}
	u := 1.0 / float64(numStates)
	for i := 0; i < numStates; i++ {
		p[i] = u
	}
	return p
}

func isZeroMatrix(m [numStates][numStates]float64) bool {
	for i := 0; i < numStates; i++ {
		for j := 0; j < numStates; j++ {
			if m[i][j] != 0 {
				return false
			}
		}
	}
	return true
}

func normalizeMatrix(m [numStates][numStates]float64) [numStates][numStates]float64 {
	const minProb = 1e-6
	var out [numStates][numStates]float64
	for i := 0; i < numStates; i++ {
		var sum float64
		for j := 0; j < numStates; j++ {
			v := m[i][j]
			if v < minProb {
				v = minProb
			}
			out[i][j] = v
			sum += v
		}
		for j := 0; j < numStates; j++ {
			out[i][j] /= sum
		}
	}
	return out
}

func emissionLogProbs(sig Signal, floor float64) [numStates]float64 {
	minimap := clamp01(sig.MinimapScore)
	mapOv := clamp01(sig.MapOverviewScore)
	var out [numStates]float64
	for s := 0; s < numStates; s++ {
		prof := emissionProfiles[s]
		lik := gaussianKernel(minimap, prof.minimapMean, prof.minimapStd) *
			gaussianKernel(mapOv, prof.mapOverviewMean, prof.mapOverviewStd) *
			bernoulli(sig.HUDVisible, prof.pHUD) *
			bernoulli(sig.TimerVisible, prof.pTimer) *
			bernoulli(sig.SpikePlanted, prof.pSpike) *
			bernoulli(sig.TopBarVisible, prof.pTopBar)
		out[s] = math.Log((1.0-floor)*lik + floor)
	}
	return out
}

func gaussianKernel(x, mean, std float64) float64 {
	if std <= 0 {
		std = 0.15
	}
	d := (x - mean) / std
	return math.Exp(-0.5 * d * d)
}

func bernoulli(obs bool, p float64) float64 {
	if obs {
		return p
	}
	return 1.0 - p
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

func logSoftmax(vals [numStates]float64) [numStates]float64 {
	maxV := vals[0]
	for i := 1; i < numStates; i++ {
		if vals[i] > maxV {
			maxV = vals[i]
		}
	}
	var sum float64
	var out [numStates]float64
	for i := 0; i < numStates; i++ {
		e := math.Exp(vals[i] - maxV)
		out[i] = e
		sum += e
	}
	for i := 0; i < numStates; i++ {
		out[i] /= sum
	}
	return out
}

func argmax(probs [numStates]float64) State {
	best := 0
	for i := 1; i < numStates; i++ {
		if probs[i] > probs[best] {
			best = i
		}
	}
	return State(best)
}
