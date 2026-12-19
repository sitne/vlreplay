package adapters

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"math"
	"sync"

	"github.com/sitne/vlreplay/internal/cues"
	"github.com/sitne/vlreplay/internal/livestate"
	"github.com/sitne/vlreplay/internal/perceive"
	"github.com/sitne/vlreplay/internal/pipeline"
	"github.com/sitne/vlreplay/internal/rectify"
	"github.com/sitne/vlreplay/internal/solver"
	"github.com/sitne/vlreplay/internal/spec"
)

const (
	tensorMagic   = "VLR7"
	tensorVersion = uint32(1)
	tensorHeader  = 20 // magic(4) + version(4) + C(4) + H(4) + W(4)
)

// Compile-time assertions against internal/pipeline consumer interfaces.
var (
	_ pipeline.SpecProvider  = (*SpecAdapter)(nil)
	_ pipeline.LiveStateGate = (*LiveStateAdapter)(nil)
	_ pipeline.Rectifier     = (*RectifyAdapter)(nil)
	_ pipeline.Perceiver     = (*PerceiveAdapter)(nil)
	_ pipeline.CueReader     = (*CueAdapter)(nil)
	_ pipeline.RoundSolver   = (*SolverAdapter)(nil)
)

// PerceptionRecord is serialized in pipeline.Perception.Payload.
type PerceptionRecord struct {
	FrameIndex  int              `json:"frame_index"`
	TimestampMs int64            `json:"timestamp_ms"`
	Width       int              `json:"width"`
	Height      int              `json:"height"`
	Peaks       []PeakRecord     `json:"peaks"`
	Spike       *SpikePeakRecord `json:"spike,omitempty"`
}

// PeakRecord holds a single NMS-free agent peak with view angle and ring class.
type PeakRecord struct {
	Class        int       `json:"class"`
	X            float32   `json:"x"`
	Y            float32   `json:"y"`
	IntX         int       `json:"int_x"`
	IntY         int       `json:"int_y"`
	Score        float32   `json:"score"`
	Dx           float32   `json:"dx"`
	Dy           float32   `json:"dy"`
	HasView      bool      `json:"has_view"`
	ViewAngleRad float64   `json:"view_angle_rad,omitempty"`
	RingProbs    []float32 `json:"ring_probs,omitempty"`
	RingType     string    `json:"ring_type,omitempty"` // "atk", "def", "spectated_white"
}

// SpikePeakRecord holds the argmax spike peak in pixel and normalized UV coordinates.
type SpikePeakRecord struct {
	X     int     `json:"x"`
	Y     int     `json:"y"`
	Score float32 `json:"score"`
	U     float64 `json:"u"`
	V     float64 `json:"v"`
}

// CuePayload is serialized in pipeline.Cue.Payload.
type CuePayload struct {
	TimestampMs   int64            `json:"timestamp_ms"`
	RoundBoundary bool             `json:"round_boundary"`
	Kind          string           `json:"kind"`
	SideHUD       *cues.SideHUDCue `json:"side_hud,omitempty"`
	Kills         []cues.KillCue   `json:"kills,omitempty"`
	SpikeUI       *cues.SpikeUICue `json:"spike_ui,omitempty"`
}

// SpecAdapter adapts spec.Store and an active map slug to pipeline.SpecProvider.
type SpecAdapter struct {
	store   spec.Store
	mapSlug string

	mu        sync.RWMutex
	snapshot  *spec.Snapshot
	activeMap spec.MapSpec
	hasMap    bool
}

// NewSpecAdapter constructs a SpecAdapter.
func NewSpecAdapter(store spec.Store, mapSlug string) *SpecAdapter {
	return &SpecAdapter{store: store, mapSlug: mapSlug}
}

// Spec implements pipeline.SpecProvider.
func (a *SpecAdapter) Spec(ctx context.Context) (pipeline.Spec, error) {
	if a == nil || a.store == nil {
		return pipeline.Spec{}, errors.New("adapters: nil spec store")
	}
	snap, err := a.store.LoadSnapshot(ctx)
	if err != nil {
		return pipeline.Spec{}, fmt.Errorf("adapters: load spec snapshot: %w", err)
	}
	if snap == nil {
		return pipeline.Spec{}, errors.New("adapters: spec store returned nil snapshot")
	}
	a.mu.Lock()
	a.snapshot = snap
	if a.mapSlug != "" {
		m, ok := snap.MapBySlug(a.mapSlug)
		a.activeMap = m
		a.hasMap = ok
	} else {
		a.activeMap = spec.MapSpec{}
		a.hasMap = false
	}
	a.mu.Unlock()

	id := snap.Source()
	if a.mapSlug != "" {
		id = id + ":" + a.mapSlug
	}
	return pipeline.Spec{ID: id, Version: snap.Build()}, nil
}

// Snapshot returns the most recently loaded snapshot.
func (a *SpecAdapter) Snapshot() *spec.Snapshot {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.snapshot
}

// ActiveMap returns the resolved MapSpec for the configured map slug.
func (a *SpecAdapter) ActiveMap() (spec.MapSpec, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.activeMap, a.hasMap
}

// LiveStateAdapter adapts livestate.Classifier to pipeline.LiveStateGate.
type LiveStateAdapter struct {
	mu         sync.Mutex
	classifier *livestate.Classifier
}

// NewLiveStateAdapter constructs a LiveStateAdapter.
func NewLiveStateAdapter(cfg livestate.Config) *LiveStateAdapter {
	return &LiveStateAdapter{classifier: livestate.NewClassifier(cfg)}
}

// Evaluate implements pipeline.LiveStateGate.
func (a *LiveStateAdapter) Evaluate(_ context.Context, frame pipeline.Frame) (pipeline.LiveState, error) {
	if a == nil || a.classifier == nil {
		return pipeline.LiveState{}, errors.New("adapters: nil livestate classifier")
	}
	tMs := frame.Timestamp.Milliseconds()

	var sig livestate.Signal
	if err := json.Unmarshal(frame.Data, &sig); err == nil && hasSignalFields(sig) {
		if sig.TMs == 0 {
			sig.TMs = tMs
		}
	} else {
		sig = heuristicSignal(tMs, frame.Data)
	}

	a.mu.Lock()
	res := a.classifier.Step(sig)
	a.mu.Unlock()

	return pipeline.LiveState{
		Live:   res.IsLive(),
		Reason: fmt.Sprintf("%s (conf=%.2f, p=%.2f)", res.State.String(), res.Confidence, res.TransitionProb),
	}, nil
}

func hasSignalFields(sig livestate.Signal) bool {
	return sig.TMs != 0 || sig.MinimapScore != 0 || sig.HUDVisible ||
		sig.TimerVisible || sig.SpikePlanted || sig.TopBarVisible || sig.MapOverviewScore != 0
}

func heuristicSignal(tMs int64, data []byte) livestate.Signal {
	sig := livestate.Signal{TMs: tMs}
	if len(data) == 0 {
		return sig
	}
	if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
		b := img.Bounds()
		w, h := b.Dx(), b.Dy()
		if w <= 0 || h <= 0 {
			return sig
		}
		var sum, sumSq, count float64
		stepX := maxInt(1, w/32)
		stepY := maxInt(1, h/32)
		for y := b.Min.Y; y < b.Max.Y; y += stepY {
			for x := b.Min.X; x < b.Max.X; x += stepX {
				r, g, bl, _ := img.At(x, y).RGBA()
				lum := (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(bl)) / 65535.0
				sum += lum
				sumSq += lum * lum
				count++
			}
		}
		if count > 0 {
			mean := sum / count
			variance := sumSq/count - mean*mean
			if mean > 0.04 && mean < 0.96 && variance > 0.002 {
				sig.MinimapScore = math.Min(1.0, 0.60+variance*4.0)
				sig.HUDVisible = true
				sig.TimerVisible = true
				sig.TopBarVisible = true
			}
		}
		return sig
	}
	return sig
}

// RectifyAdapter adapts rectify.Rectifier to pipeline.Rectifier.
type RectifyAdapter struct {
	mu            sync.Mutex
	rectifier     *rectify.Rectifier
	lastTransform rectify.Transform
	hasTransform  bool
}

// NewRectifyAdapter constructs a RectifyAdapter.
func NewRectifyAdapter(r *rectify.Rectifier) *RectifyAdapter {
	return &RectifyAdapter{rectifier: r}
}

// RectifyAndDiff implements pipeline.Rectifier.
func (a *RectifyAdapter) RectifyAndDiff(_ context.Context, _ pipeline.Spec, frame pipeline.Frame) (pipeline.RectifiedFrame, error) {
	if a == nil || a.rectifier == nil {
		return pipeline.RectifiedFrame{}, errors.New("adapters: nil rectifier")
	}
	img, _, err := image.Decode(bytes.NewReader(frame.Data))
	if err != nil {
		return pipeline.RectifiedFrame{}, fmt.Errorf("adapters: decode frame %d: %w", frame.Index, err)
	}

	a.mu.Lock()
	tr, _, alignErr := a.rectifier.Align(img)
	if alignErr != nil {
		if !a.hasTransform {
			a.mu.Unlock()
			return pipeline.RectifiedFrame{}, fmt.Errorf("adapters: align frame %d: %w", frame.Index, alignErr)
		}
		tr = a.lastTransform
	} else {
		a.lastTransform = tr
		a.hasTransform = true
	}
	rect, err := a.rectifier.RectifyAndDiff(img, tr)
	a.mu.Unlock()
	if err != nil {
		return pipeline.RectifiedFrame{}, fmt.Errorf("adapters: rectify frame %d: %w", frame.Index, err)
	}

	payload, err := encodeRectifiedTensor7CHW(rect)
	if err != nil {
		return pipeline.RectifiedFrame{}, fmt.Errorf("adapters: encode tensor frame %d: %w", frame.Index, err)
	}

	var diffPayload []byte
	if rect.DiffGray != nil {
		var buf bytes.Buffer
		if err := png.Encode(&buf, rect.DiffGray); err == nil {
			diffPayload = buf.Bytes()
		}
	}

	return pipeline.RectifiedFrame{
		FrameIndex:  frame.Index,
		Timestamp:   frame.Timestamp,
		Payload:     payload,
		DiffPayload: diffPayload,
	}, nil
}

// EncodeTensor7CHW serializes a 7-channel NCHW float32 tensor in little-endian binary format.
func EncodeTensor7CHW(data []float32, h, w int) ([]byte, error) {
	expected := perceive.InputChannels * h * w
	if h <= 0 || w <= 0 || len(data) != expected {
		return nil, fmt.Errorf("adapters: invalid tensor shape (%d,%d,%d) len=%d", perceive.InputChannels, h, w, len(data))
	}
	buf := make([]byte, tensorHeader+len(data)*4)
	copy(buf[0:4], tensorMagic)
	binary.LittleEndian.PutUint32(buf[4:8], tensorVersion)
	binary.LittleEndian.PutUint32(buf[8:12], uint32(perceive.InputChannels))
	binary.LittleEndian.PutUint32(buf[12:16], uint32(h))
	binary.LittleEndian.PutUint32(buf[16:20], uint32(w))
	off := tensorHeader
	for _, v := range data {
		binary.LittleEndian.PutUint32(buf[off:off+4], math.Float32bits(v))
		off += 4
	}
	return buf, nil
}

// DecodeTensor7CHW parses a binary tensor produced by EncodeTensor7CHW.
func DecodeTensor7CHW(payload []byte) (data []float32, h, w int, err error) {
	if len(payload) < tensorHeader {
		return nil, 0, 0, errors.New("adapters: tensor payload too short")
	}
	if string(payload[0:4]) != tensorMagic {
		return nil, 0, 0, errors.New("adapters: invalid tensor magic")
	}
	if binary.LittleEndian.Uint32(payload[4:8]) != tensorVersion {
		return nil, 0, 0, errors.New("adapters: unsupported tensor version")
	}
	c := int(binary.LittleEndian.Uint32(payload[8:12]))
	h = int(binary.LittleEndian.Uint32(payload[12:16]))
	w = int(binary.LittleEndian.Uint32(payload[16:20]))
	if c != perceive.InputChannels || h <= 0 || w <= 0 {
		return nil, 0, 0, fmt.Errorf("adapters: unexpected tensor shape (%d,%d,%d)", c, h, w)
	}
	n := c * h * w
	if len(payload) != tensorHeader+n*4 {
		return nil, 0, 0, fmt.Errorf("adapters: tensor byte length mismatch: got %d want %d", len(payload), tensorHeader+n*4)
	}
	data = make([]float32, n)
	off := tensorHeader
	for i := 0; i < n; i++ {
		data[i] = math.Float32frombits(binary.LittleEndian.Uint32(payload[off : off+4]))
		off += 4
	}
	return data, h, w, nil
}

func encodeRectifiedTensor7CHW(rect rectify.Rectified) ([]byte, error) {
	h, w := rect.Height, rect.Width
	if (h <= 0 || w <= 0) && rect.Crop != nil {
		b := rect.Crop.Bounds()
		w, h = b.Dx(), b.Dy()
	}
	if h <= 0 || w <= 0 {
		return nil, errors.New("adapters: empty rectified dimensions")
	}
	plane := h * w
	data := make([]float32, perceive.InputChannels*plane)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			idx := y*w + x
			if rect.Crop != nil {
				c := rect.Crop.NRGBAAt(rect.Crop.Rect.Min.X+x, rect.Crop.Rect.Min.Y+y)
				data[0*plane+idx] = float32(c.R) / 255.0
				data[1*plane+idx] = float32(c.G) / 255.0
				data[2*plane+idx] = float32(c.B) / 255.0
			}
			if rect.Diff != nil {
				d := rect.Diff.NRGBAAt(rect.Diff.Rect.Min.X+x, rect.Diff.Rect.Min.Y+y)
				data[3*plane+idx] = float32(d.R) / 255.0
				data[4*plane+idx] = float32(d.G) / 255.0
				data[5*plane+idx] = float32(d.B) / 255.0
			}
			if idx < len(rect.MapAlpha) {
				data[6*plane+idx] = rect.MapAlpha[idx]
			} else {
				data[6*plane+idx] = 1.0
			}
		}
	}
	return EncodeTensor7CHW(data, h, w)
}

// PerceiveAdapter adapts perceive.Engine to pipeline.Perceiver.
type PerceiveAdapter struct {
	mu             sync.Mutex
	engine         *perceive.Engine
	spikeThreshold float32
}

// NewPerceiveAdapter constructs a PerceiveAdapter.
func NewPerceiveAdapter(engine *perceive.Engine) *PerceiveAdapter {
	return &PerceiveAdapter{engine: engine, spikeThreshold: 0.5}
}

// Perceive implements pipeline.Perceiver.
func (a *PerceiveAdapter) Perceive(_ context.Context, _ pipeline.Spec, rect pipeline.RectifiedFrame) (pipeline.Perception, error) {
	if a == nil || a.engine == nil {
		return pipeline.Perception{}, errors.New("adapters: nil perceive engine")
	}
	input, h, w, err := DecodeTensor7CHW(rect.Payload)
	if err != nil {
		return pipeline.Perception{}, fmt.Errorf("adapters: decode tensor frame %d: %w", rect.FrameIndex, err)
	}

	tMs := rect.Timestamp.Milliseconds()
	a.mu.Lock()
	hf, err := a.engine.Infer(tMs, input, h, w)
	a.mu.Unlock()
	if err != nil {
		return pipeline.Perception{}, fmt.Errorf("adapters: perceive frame %d: %w", rect.FrameIndex, err)
	}

	peaks := hf.Peaks()
	rec := PerceptionRecord{
		FrameIndex:  rect.FrameIndex,
		TimestampMs: hf.TimestampMs(),
		Width:       hf.Width(),
		Height:      hf.Height(),
		Peaks:       make([]PeakRecord, 0, len(peaks)),
	}
	for _, p := range peaks {
		pr := PeakRecord{
			Class: p.Class,
			X:     p.X,
			Y:     p.Y,
			IntX:  p.IntX,
			IntY:  p.IntY,
			Score: p.Score,
			Dx:    p.Dx,
			Dy:    p.Dy,
		}
		if vv, err := hf.ViewVectorAt(p.IntY, p.IntX); err == nil {
			mag := math.Hypot(float64(vv.Cos), float64(vv.Sin))
			if mag > 1e-6 && vv.Conf > 0 {
				pr.HasView = true
				pr.ViewAngleRad = math.Atan2(float64(vv.Sin), float64(vv.Cos))
			}
		}
		if rp, err := hf.RingProbsAt(p.IntY, p.IntX); err == nil {
			pr.RingProbs = []float32{rp.Atk, rp.Def, rp.SpectatedWhite}
			pr.RingType = bestRingType(rp)
		}
		rec.Peaks = append(rec.Peaks, pr)
	}

	if spikeMap := hf.SpikeMap(); len(spikeMap) == hf.Width()*hf.Height() && len(spikeMap) > 0 {
		bestIdx := 0
		bestScore := spikeMap[0]
		for i := 1; i < len(spikeMap); i++ {
			if spikeMap[i] > bestScore {
				bestScore = spikeMap[i]
				bestIdx = i
			}
		}
		if bestScore >= a.spikeThreshold {
			sy := bestIdx / hf.Width()
			sx := bestIdx % hf.Width()
			rec.Spike = &SpikePeakRecord{
				X:     sx,
				Y:     sy,
				Score: bestScore,
				U:     (float64(sx) + 0.5) / float64(hf.Width()),
				V:     (float64(sy) + 0.5) / float64(hf.Height()),
			}
		}
	}

	payload, err := json.Marshal(rec)
	if err != nil {
		return pipeline.Perception{}, fmt.Errorf("adapters: marshal perception frame %d: %w", rect.FrameIndex, err)
	}
	return pipeline.Perception{
		FrameIndex: rect.FrameIndex,
		Timestamp:  rect.Timestamp,
		Payload:    payload,
	}, nil
}

func bestRingType(rp perceive.RingProbs) string {
	if rp.SpectatedWhite >= rp.Atk && rp.SpectatedWhite >= rp.Def {
		return "spectated_white"
	}
	if rp.Def >= rp.Atk {
		return "def"
	}
	return "atk"
}

// CueAdapter adapts cues.Extractor and cues.Timeline to pipeline.CueReader.
type CueAdapter struct {
	mu            sync.Mutex
	extractor     cues.Extractor
	timeline      *cues.Timeline
	lastSwapCount int
}

// NewCueAdapter constructs a CueAdapter. extractor may be nil.
func NewCueAdapter(extractor cues.Extractor, timeline *cues.Timeline) *CueAdapter {
	return &CueAdapter{extractor: extractor, timeline: timeline}
}

// ReadCues implements pipeline.CueReader.
func (a *CueAdapter) ReadCues(_ context.Context, _ pipeline.Spec, frame pipeline.Frame) ([]pipeline.Cue, error) {
	if a == nil || a.extractor == nil {
		return nil, nil
	}
	tMs := frame.Timestamp.Milliseconds()

	a.mu.Lock()
	defer a.mu.Unlock()

	sample, err := a.extractor.Extract(tMs, frame)
	if err != nil {
		return nil, fmt.Errorf("adapters: extract cues frame %d: %w", frame.Index, err)
	}

	roundBoundary := false
	if a.timeline != nil {
		a.timeline.AddSample(sample)
		if swaps := a.timeline.SideSwaps(); len(swaps) > a.lastSwapCount {
			roundBoundary = true
			a.lastSwapCount = len(swaps)
		}
	}

	var out []pipeline.Cue
	emit := func(kind string, rb bool, cp CuePayload) error {
		cp.TimestampMs = sample.TMs
		cp.RoundBoundary = rb
		cp.Kind = kind
		b, err := json.Marshal(cp)
		if err != nil {
			return err
		}
		out = append(out, pipeline.Cue{
			FrameIndex:    frame.Index,
			Timestamp:     frame.Timestamp,
			Kind:          kind,
			RoundBoundary: rb,
			Payload:       b,
		})
		return nil
	}

	if sample.SideHUD != nil {
		if err := emit("side_hud", roundBoundary, CuePayload{SideHUD: sample.SideHUD}); err != nil {
			return nil, err
		}
	} else if roundBoundary {
		if err := emit("round_boundary", true, CuePayload{}); err != nil {
			return nil, err
		}
	}
	if len(sample.Kills) > 0 {
		if err := emit("kill", false, CuePayload{Kills: sample.Kills}); err != nil {
			return nil, err
		}
	}
	if sample.SpikeUI != nil {
		if err := emit("spike_ui", false, CuePayload{SpikeUI: sample.SpikeUI}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Timeline returns the aggregated cues.Timeline.
func (a *CueAdapter) Timeline() *cues.Timeline {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.timeline
}

// SolverAdapter adapts solver.Solve to pipeline.RoundSolver.
type SolverAdapter struct {
	cfg         solver.Config
	specAdapter *SpecAdapter
	mapSpec     spec.MapSpec
	hasMap      bool
}

// NewSolverAdapter constructs a SolverAdapter.
func NewSolverAdapter(cfg solver.Config, specAdapter *SpecAdapter) *SolverAdapter {
	return &SolverAdapter{cfg: cfg, specAdapter: specAdapter}
}

// SetMapSpec overrides the active MapSpec used for UVToWorld transforms.
func (a *SolverAdapter) SetMapSpec(m spec.MapSpec) {
	a.mapSpec = m
	a.hasMap = true
}

// Solve implements pipeline.RoundSolver.
func (a *SolverAdapter) Solve(_ context.Context, _ pipeline.Spec, round pipeline.Round) (pipeline.RoundResult, []pipeline.Correction, error) {
	if a == nil {
		return pipeline.RoundResult{}, nil, errors.New("adapters: nil solver adapter")
	}

	var activeMap spec.MapSpec
	hasMap := a.hasMap
	if hasMap {
		activeMap = a.mapSpec
	} else if a.specAdapter != nil {
		activeMap, hasMap = a.specAdapter.ActiveMap()
	}

	var input solver.RoundInput
	nextObsID := 1

	for _, p := range round.Perceptions {
		var rec PerceptionRecord
		if err := json.Unmarshal(p.Payload, &rec); err != nil {
			return pipeline.RoundResult{}, nil, fmt.Errorf("adapters: unmarshal perception frame %d: %w", p.FrameIndex, err)
		}
		for _, pk := range rec.Peaks {
			u, v := float64(pk.X), float64(pk.Y)
			if rec.Width > 0 && rec.Height > 0 {
				u = float64(pk.X) / float64(rec.Width)
				v = float64(pk.Y) / float64(rec.Height)
			}
			wx, wy := u, v
			if hasMap {
				wx, wy = activeMap.Transform.UVToWorld(u, v)
			}

			var slotProb [solver.NumSlots]float64
			if pk.Class >= 0 && pk.Class < solver.NumSlots {
				slotProb[pk.Class] = float64(pk.Score)
			}

			input.Observations = append(input.Observations, solver.Observation{
				TMs:          rec.TimestampMs,
				Pos:          solver.Vec2{X: wx, Y: wy},
				HasView:      pk.HasView,
				ViewAngleRad: pk.ViewAngleRad,
				Ring:         toSolverRingType(pk.RingType),
				SlotProb:     slotProb,
				Quality:      float64(pk.Score),
				ObsID:        nextObsID,
			})
			nextObsID++
		}
		if rec.Spike != nil {
			wx, wy := rec.Spike.U, rec.Spike.V
			if hasMap {
				wx, wy = activeMap.Transform.UVToWorld(rec.Spike.U, rec.Spike.V)
			}
			input.SpikeObs = append(input.SpikeObs, solver.SpikeObs{
				TMs:         rec.TimestampMs,
				Pos:         solver.Vec2{X: wx, Y: wy},
				CarrierSlot: -1,
				Confidence:  float64(rec.Spike.Score),
			})
		}
	}

	for _, c := range round.Cues {
		if len(c.Payload) == 0 {
			continue
		}
		var cp CuePayload
		if err := json.Unmarshal(c.Payload, &cp); err != nil {
			return pipeline.RoundResult{}, nil, fmt.Errorf("adapters: unmarshal cue frame %d: %w", c.FrameIndex, err)
		}
		if cp.SideHUD != nil && cp.SideHUD.Visible && cp.SideHUD.SpectatedSlot >= 0 {
			input.SpectatedHints = append(input.SpectatedHints, solver.SpectatedHint{
				TMs:        cp.SideHUD.TMs,
				Slot:       cp.SideHUD.SpectatedSlot,
				Confidence: 1.0,
			})
		}
		for _, k := range cp.Kills {
			if k.VictimSlot >= 0 && k.VictimSlot < solver.NumSlots {
				input.DeathIntervals = append(input.DeathIntervals, solver.DeathInterval{
					Slot:    k.VictimSlot,
					StartMs: k.TMs,
					EndMs:   k.TMs - 1, // open-ended until round end
				})
			}
		}
	}

	out, err := solver.Solve(input, a.cfg)
	if err != nil {
		return pipeline.RoundResult{}, nil, fmt.Errorf("adapters: solve round %d: %w", round.Index, err)
	}

	payload, err := json.Marshal(out)
	if err != nil {
		return pipeline.RoundResult{}, nil, fmt.Errorf("adapters: marshal round %d output: %w", round.Index, err)
	}

	res := pipeline.RoundResult{
		RoundIndex: round.Index,
		StartFrame: round.StartFrame,
		EndFrame:   round.EndFrame,
		Payload:    payload,
	}
	return res, nil, nil
}

func toSolverRingType(label string) solver.RingType {
	switch label {
	case "spectated_white":
		return solver.RingWhite
	case "atk", "def":
		return solver.RingTeam
	default:
		return solver.RingUnknown
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
