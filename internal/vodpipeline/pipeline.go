package vodpipeline

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/hudocr"
	"github.com/sitne/vlreplay/internal/minimap"
	"github.com/sitne/vlreplay/internal/rounds"
	"github.com/sitne/vlreplay/internal/vod"
	"github.com/sitne/vlreplay/internal/vodanalyze"
	"github.com/sitne/vlreplay/internal/vodreplay"
)

const (
	// DefaultFPS is the sampling rate used when Options.FPS is zero, negative,
	// NaN or infinite. Two frames per displayed timer second is what the
	// internal/rounds vote window assumes.
	DefaultFPS = vodanalyze.DefaultFPS

	// Stage names reported through Options.Progress. They follow the pipeline's
	// execution order: resolve the tools, extract the range, OCR and track each
	// frame, estimate rounds, then write the bundle.
	//
	// StageOCR and StageDetect are reported once per analyzed frame, because
	// both happen inside the same frame loop.
	StageTools   = "tools"
	StageExtract = "extract"
	StageOCR     = "ocr"
	StageDetect  = "detect"
	StageRounds  = "rounds"
	StageWrite   = "write"

	// DefaultMaxConsecutiveOCRFailures is how many back-to-back frames with no
	// readable HUD field are tolerated before Run records a warning. At the
	// default 2 FPS that is five seconds.
	DefaultMaxConsecutiveOCRFailures = 10

	// BuyPhaseSeconds is the VALORANT buy-phase length the timer-based
	// inference starts a buy phase in. It matches internal/vodreplay's
	// DefaultBuyPhaseMs.
	BuyPhaseSeconds = 30

	// buyPhaseResetTolerance is how close to zero the previous timer reading
	// must be for a rise into the buy window to count as a round reset. It
	// absorbs one missed sample around 0:00 without letting a mid-round
	// misread of a large jump start a buy phase.
	buyPhaseResetTolerance = 10
)

// Errors callers can match with errors.Is.
var (
	// ErrNoMapName reports that Options.MapName is empty. The map name is part
	// of both the analysis and the bundle contract.
	ErrNoMapName = errors.New("vodpipeline: map name is required")
	// ErrNoBundleDir reports that Options.BundleDir is empty.
	ErrNoBundleDir = errors.New("vodpipeline: bundle directory is required")
	// ErrNoMetadata reports that neither Options.Meta nor Options.Store can
	// supply the asset catalog the bundle needs.
	ErrNoMetadata = errors.New("vodpipeline: asset metadata is required")
	// ErrNoFrames reports that the frame source produced no frames at all.
	ErrNoFrames = errors.New("vodpipeline: no frames were analyzed")
	// ErrNoRounds reports that internal/rounds could not place a single round
	// boundary: there is nothing to write a bundle from.
	ErrNoRounds = errors.New("vodpipeline: no rounds were estimated")
)

// Stats holds the counters of one run.
type Stats struct {
	// FrameCount is the number of frames the analysis consumed.
	FrameCount int
	// OCRFailures is the number of frames whose timer and both score reads all
	// failed. Frames where at least one field was read are not counted.
	OCRFailures int
	// DetectMisses is the number of frames in which the analysis tracked no
	// player at all.
	DetectMisses int
}

// Result is what one successful run produced.
type Result struct {
	// BundleDir is the absolute directory vodreplay wrote.
	BundleDir string
	// Rounds are the estimated segments, before vodreplay's bundle mapping.
	Rounds []rounds.Round
	// Warnings are recoverable anomalies: OCR outages, rounds without an
	// observed result, and vodreplay's own warnings.
	Warnings []string
	// Stats are the run's counters.
	Stats Stats
	// AlignScore is the minimap alignment NCC score the run adopted (the
	// injected Transform's score when a Detector was supplied). It is the
	// first thing to look at when the tracked positions look wrong.
	AlignScore float64
	// Players is the number of tracked agents in the written bundle. A run
	// that tracked nobody is a failure inside vodreplay, but exposing the
	// count lets a CLI reject a bundle that claims success with an empty
	// roster.
	Players int
}

// OCR reads one HUD rectangle. hudocr.Reader implements it; tests inject a
// fake so no model, ONNX Runtime or network is needed.
type OCR interface {
	Read(ctx context.Context, roi image.Image) (hudocr.Raw, error)
}

// Options describes one VOD-to-bundle run.
type Options struct {
	// URL is the VOD page URL. It is required when Source is nil and is
	// validated by internal/vod (YouTube or Twitch http(s) only).
	URL string
	// StartSec and EndSec select the analyzed range on the VOD clock. They are
	// required and validated by internal/vodanalyze and internal/vod.
	StartSec float64
	EndSec   float64
	// FPS is the sampling rate, clamped to [1, 5]. Zero selects DefaultFPS.
	FPS float64
	// MapName is the map slug (for example "ascent") recorded in the analysis
	// and resolved in the asset metadata for the bundle.
	MapName string
	// DataDir is where internal/vod installs yt-dlp and ffmpeg and where
	// internal/hudocr installs the OCR model and ONNX Runtime on first use.
	DataDir string
	// OutDir receives the extracted frames. Empty means a temporary directory
	// that is removed when Run returns; a caller-supplied directory is left in
	// place.
	OutDir string
	// BundleDir is the directory vodreplay writes. It is created when missing
	// and required.
	BundleDir string

	// ReplayID, MatchID, Branch and TimestampUTC are copied into the bundle.
	ReplayID     string
	MatchID      string
	Branch       string
	TimestampUTC string
	// BuyPhaseMs is the freezetime assumed when a round carries no buy timing
	// of its own. Zero selects internal/vodreplay's default and adds a
	// warning; negative selects no buy phase.
	BuyPhaseMs int64

	// Meta is the asset catalog used to resolve the map. When nil,
	// Store.GetMetadata() is used.
	Meta *assets.Metadata
	// Store supplies Meta and, when Detector is nil, the map texture and agent
	// icons the default classical detector needs.
	Store *assets.Store

	// Layout is the HUD rectangle table. Nil selects hudocr.VCT2026().
	Layout *hudocr.Layout

	// Source replaces the default frame supply (EnsureTools + ExtractFrames +
	// file decoding). When set, no tool is resolved and no network access
	// happens; DataDir is then only used to open the default OCR.
	Source vodanalyze.FrameSource
	// OCR replaces hudocr.Reader. When nil, Run calls hudocr.Open(DataDir).
	OCR OCR

	// Detector replaces the minimap detector. When set, Transform must
	// describe the minimap slot the detector works in, and no alignment runs.
	// When nil, vodanalyze aligns the minimap and builds a
	// minimap.ClassicalDetector.
	Detector  minimap.Detector
	Transform minimap.Transform
	// MapImage, AgentIcons and Background override the images the default
	// detector loads from Store. AttackAgents and DefenseAgents are the agent
	// slugs whose markers it looks for.
	MapImage      image.Image
	AgentIcons    map[string]image.Image
	Background    image.Image
	AttackAgents  []string
	DefenseAgents []string
	// Pad is the extra pixels around the minimap passed to the detector.
	Pad int
	// AlignOptions tunes the one-shot minimap alignment.
	AlignOptions minimap.AlignOptions
	// MinAlignScore is the lowest accepted alignment score. Zero selects
	// vodanalyze.DefaultMinAlignScore.
	MinAlignScore float64
	// Tracking tunes minimap track association.
	Tracking vodanalyze.TrackingOptions

	// VoteWindow is the internal/rounds vote window (3..5). Zero selects the
	// package default.
	VoteWindow int
	// MaxConsecutiveOCRFailures is how many consecutive frames with no
	// readable HUD field are tolerated before a warning is recorded. Zero
	// selects DefaultMaxConsecutiveOCRFailures; a negative value disables the
	// warning.
	MaxConsecutiveOCRFailures int

	// Progress, when set, observes the run's stage transitions and per-frame
	// analysis. stage is one of the Stage constants; done is the completed unit
	// count and total the expected count, or 0 when the total is unknown.
	//
	// StageExtract reports percent units (done of 100) because the extraction
	// itself only publishes a fraction; every other stage reports real counts.
	// Progress may be called from the extraction's output scanner goroutine, so
	// it must be safe for concurrent use and must not block.
	Progress func(stage string, done, total int)
	// ToolStderr, when set, receives the complete stderr of yt-dlp and ffmpeg
	// on the production path (Options.Source bypasses both). It is a
	// diagnostics hook: the errors returned by Run still carry the tail of the
	// same output. Writes may happen from a process-copy goroutine, so the
	// writer must be safe for concurrent use.
	ToolStderr io.Writer
}

// Run extracts one VOD range, reads its HUD, analyzes the minimap, estimates
// rounds and writes the replay bundle.
//
// Failures are stage-classified and wrap the underlying sentinel, so a caller
// can tell a missing tool (internal/vod) from a failed alignment
// (vodanalyze.ErrAlignment) or an unreadable HUD (ErrNoRounds). Recoverable
// anomalies are returned as warnings alongside a written bundle. A cancelled
// context surfaces as ctx.Err().
func Run(ctx context.Context, opts Options) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg, err := prepare(opts)
	if err != nil {
		return nil, err
	}
	warnings := &warningList{}
	cfg.warnings = warnings

	source, frameTotal, cleanup, err := cfg.openSource(ctx)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	reader := cfg.ocr
	if reader == nil {
		opened, err := hudocr.Open(ctx, cfg.dataDir)
		if err != nil {
			return nil, fmt.Errorf("vodpipeline: open HUD OCR: %w", err)
		}
		defer opened.Close()
		reader = opened
	}

	sampler := newHUDSampler(reader, cfg.layout, cfg.maxConsecutive)
	observed := &observingSource{inner: source, hud: sampler, total: frameTotal, report: cfg.progress}

	analysis, err := vodanalyze.Analyze(ctx, vodanalyze.Options{
		StartSec:      cfg.startSec,
		EndSec:        cfg.endSec,
		FPS:           cfg.fps,
		DataDir:       cfg.dataDir,
		OutDir:        cfg.outDir,
		MapName:       cfg.mapName,
		Source:        observed,
		Detector:      cfg.detector,
		Transform:     cfg.transform,
		Pad:           cfg.pad,
		Store:         cfg.store,
		MapImage:      cfg.mapImage,
		AgentIcons:    cfg.agentIcons,
		Background:    cfg.background,
		AttackAgents:  cfg.attackAgents,
		DefenseAgents: cfg.defenseAgents,
		AlignOptions:  cfg.alignOptions,
		MinAlignScore: cfg.minAlignScore,
		Tracking:      cfg.tracking,
	})
	if err != nil {
		if errors.Is(err, vodanalyze.ErrNoFrames) || errors.Is(err, vod.ErrNoFrames) {
			return nil, fmt.Errorf("%w: %w", ErrNoFrames, err)
		}
		return nil, fmt.Errorf("vodpipeline: analyze VOD frames: %w", err)
	}
	sampler.finish()

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cfg.progress.report(StageRounds, 0, 1)
	estimated, err := rounds.Estimate(sampler.observations, rounds.Options{VoteWindow: cfg.voteWindow})
	if err != nil {
		return nil, fmt.Errorf("vodpipeline: estimate rounds: %w", err)
	}
	if len(estimated) == 0 {
		return nil, fmt.Errorf("%w: %d HUD observations over %d frames", ErrNoRounds, len(sampler.observations), len(analysis.Frames))
	}
	cfg.progress.report(StageRounds, 1, 1)

	cfg.progress.report(StageWrite, 0, 1)
	bundle, err := vodreplay.Build(analysis, estimated, cfg.meta, vodreplay.Options{
		Dir:          cfg.bundleDir,
		ReplayID:     opts.ReplayID,
		MatchID:      opts.MatchID,
		Branch:       opts.Branch,
		TimestampUTC: opts.TimestampUTC,
		BuyPhaseMs:   opts.BuyPhaseMs,
	})
	if err != nil {
		return nil, fmt.Errorf("vodpipeline: build replay bundle: %w", err)
	}
	cfg.progress.report(StageWrite, 1, 1)

	warnings.addAll(sampler.warnings)
	warnings.addAll(analysis.Warnings)
	if missing := roundsWithoutResult(estimated); missing > 0 {
		warnings.add("%d of %d rounds have no observed result; their winner and score are the last confirmed values", missing, len(estimated))
	}
	warnings.addAll(bundle.Warnings)

	return &Result{
		BundleDir:  cfg.bundleDir,
		Rounds:     estimated,
		Warnings:   warnings.list(),
		AlignScore: analysis.Transform.Score,
		Players:    len(bundle.Players),
		Stats: Stats{
			FrameCount:   len(analysis.Frames),
			OCRFailures:  sampler.failures,
			DetectMisses: detectMisses(analysis),
		},
	}, nil
}

// config is Options after validation and defaulting.
type config struct {
	url       string
	startSec  float64
	endSec    float64
	fps       float64
	mapName   string
	dataDir   string
	outDir    string
	bundleDir string

	meta      *assets.Metadata
	store     *assets.Store
	layout    hudocr.Layout
	ocr       OCR
	source    vodanalyze.FrameSource
	detector  minimap.Detector
	transform minimap.Transform
	pad       int

	mapImage      image.Image
	agentIcons    map[string]image.Image
	background    image.Image
	attackAgents  []string
	defenseAgents []string
	alignOptions  minimap.AlignOptions
	minAlignScore float64
	tracking      vodanalyze.TrackingOptions

	voteWindow     int
	maxConsecutive int
	progress       progressReporter
	// warnings collects recoverable anomalies from the stages that run before
	// the analysis (tool resolution), so they end up in Result.Warnings
	// alongside the HUD and bundle ones.
	warnings   *warningList
	toolStderr io.Writer
}

// progressReporter is a nil-safe Options.Progress.
type progressReporter func(stage string, done, total int)

// report forwards one progress event when a callback was supplied.
func (p progressReporter) report(stage string, done, total int) {
	if p != nil {
		p(stage, done, total)
	}
}

// prepare validates the required options and resolves the defaults.
func prepare(opts Options) (*config, error) {
	mapName := strings.TrimSpace(opts.MapName)
	if mapName == "" {
		return nil, ErrNoMapName
	}
	if strings.TrimSpace(opts.BundleDir) == "" {
		return nil, ErrNoBundleDir
	}
	bundleDir, err := filepath.Abs(opts.BundleDir)
	if err != nil {
		return nil, fmt.Errorf("vodpipeline: resolve bundle directory: %w", err)
	}

	meta := opts.Meta
	if meta == nil {
		if opts.Store == nil {
			return nil, ErrNoMetadata
		}
		meta, err = opts.Store.GetMetadata()
		if err != nil {
			return nil, fmt.Errorf("vodpipeline: load asset metadata: %w", err)
		}
	}

	layout := hudocr.VCT2026()
	if opts.Layout != nil {
		layout = *opts.Layout
	}
	maxConsecutive := opts.MaxConsecutiveOCRFailures
	if maxConsecutive == 0 {
		maxConsecutive = DefaultMaxConsecutiveOCRFailures
	}

	return &config{
		url:            strings.TrimSpace(opts.URL),
		startSec:       opts.StartSec,
		endSec:         opts.EndSec,
		fps:            normalizeFPS(opts.FPS),
		mapName:        mapName,
		dataDir:        opts.DataDir,
		outDir:         opts.OutDir,
		bundleDir:      bundleDir,
		meta:           meta,
		store:          opts.Store,
		layout:         layout,
		ocr:            opts.OCR,
		source:         opts.Source,
		detector:       opts.Detector,
		transform:      opts.Transform,
		pad:            opts.Pad,
		mapImage:       opts.MapImage,
		agentIcons:     opts.AgentIcons,
		background:     opts.Background,
		attackAgents:   opts.AttackAgents,
		defenseAgents:  opts.DefenseAgents,
		alignOptions:   opts.AlignOptions,
		minAlignScore:  opts.MinAlignScore,
		tracking:       opts.Tracking,
		voteWindow:     opts.VoteWindow,
		maxConsecutive: maxConsecutive,
		progress:       progressReporter(opts.Progress),
		toolStderr:     opts.ToolStderr,
	}, nil
}

// openSource returns the frame supply, the number of frames it is expected to
// produce (0 when unknown) and a cleanup function. With no injected Source it
// resolves the tools, extracts the range and decodes the files the extraction
// wrote, which is the production path.
func (c *config) openSource(ctx context.Context) (vodanalyze.FrameSource, int, func(), error) {
	if c.source != nil {
		return c.source, estimateFrameTotal(c.startSec, c.endSec, c.fps), func() {}, nil
	}

	c.progress.report(StageTools, 0, 1)
	tools, err := vod.EnsureTools(ctx, c.dataDir)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("vodpipeline: resolve VOD tools: %w", err)
	}
	// A PATH yt-dlp older than the pinned release is replaced by the managed
	// build; the note explains the substitution in the result.
	c.warnings.addAll(tools.Warnings)
	c.progress.report(StageTools, 1, 1)

	outDir := c.outDir
	cleanup := func() {}
	if strings.TrimSpace(outDir) == "" {
		dir, err := os.MkdirTemp("", "vlreplay-vodpipeline-*")
		if err != nil {
			return nil, 0, nil, fmt.Errorf("vodpipeline: create frame directory: %w", err)
		}
		outDir = dir
		cleanup = func() { _ = os.RemoveAll(dir) }
	}

	c.progress.report(StageExtract, 0, 100)
	result, err := vod.ExtractFrames(ctx, vod.ExtractOptions{
		URL:        c.url,
		StartSec:   c.startSec,
		EndSec:     c.endSec,
		FPS:        c.fps,
		OutDir:     outDir,
		Tools:      tools,
		ToolStderr: c.toolStderr,
		// A range whose download budget is over an hour is reported before the
		// extraction starts, so the note reaches Result.Warnings even when the
		// caller gave no diagnostic writer.
		Warn: func(message string) { c.warnings.add("%s", message) },
		// internal/vod only publishes a fraction for the download and the
		// conversion, so this stage reports percent units.
		Progress: func(_ vod.Stage, fraction float64) {
			c.progress.report(StageExtract, extractPercent(fraction), 100)
		},
	})
	if err != nil {
		cleanup()
		return nil, 0, nil, fmt.Errorf("vodpipeline: extract VOD frames: %w", err)
	}
	if result.Frames == 0 {
		cleanup()
		return nil, 0, nil, fmt.Errorf("%w: the range produced no frames", ErrNoFrames)
	}
	c.progress.report(StageExtract, 100, 100)
	return vodanalyze.NewFileSource(result.Files, c.fps), result.Frames, cleanup, nil
}

// extractPercent turns an extraction fraction into the 0..100 unit the
// StageExtract reports.
func extractPercent(fraction float64) int {
	if math.IsNaN(fraction) || fraction <= 0 {
		return 0
	}
	if fraction >= 1 {
		return 100
	}
	return int(math.Round(fraction * 100))
}

// estimateFrameTotal is the frame count the requested window and sampling rate
// imply. It is only known before decoding when a caller injects a Source, so it
// gives Progress a total for the per-frame reports.
func estimateFrameTotal(start, end, fps float64) int {
	if math.IsNaN(start) || math.IsNaN(end) || math.IsNaN(fps) ||
		math.IsInf(start, 0) || math.IsInf(end, 0) || math.IsInf(fps, 0) {
		return 0
	}
	frames := (end - start) * fps
	if frames <= 0 || frames > 1<<31 {
		return 0
	}
	return int(math.Ceil(frames))
}

// normalizeFPS applies the same clamp internal/vod applies, so the extraction
// rate and the frame timestamps the analysis sees cannot disagree.
func normalizeFPS(fps float64) float64 {
	if math.IsNaN(fps) || math.IsInf(fps, 0) || fps <= 0 {
		return DefaultFPS
	}
	if fps < vod.MinFPS {
		return vod.MinFPS
	}
	if fps > vod.MaxFPS {
		return vod.MaxFPS
	}
	return fps
}

// observingSource OCRs every frame before handing it to the detector.
type observingSource struct {
	inner  vodanalyze.FrameSource
	hud    *hudSampler
	total  int
	report progressReporter
}

// Frames OCRs each frame, yields it unchanged and reports the per-frame OCR and
// detection progress. The OCR report is emitted before the detector sees the
// frame and the detection report after it returns, so done never counts a frame
// whose detection has not finished.
func (s *observingSource) Frames(ctx context.Context, yield func(vodanalyze.SourceFrame) error) error {
	done := 0
	return s.inner.Frames(ctx, func(frame vodanalyze.SourceFrame) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		// A nil or empty frame is left for Analyze to reject: reading a HUD
		// rectangle out of it would divide nothing but would panic on a nil
		// image.
		if frame.Image != nil && !frame.Image.Bounds().Empty() {
			s.hud.observe(ctx, frame.TMs, frame.Image)
		}
		done++
		s.report.report(StageOCR, done, s.total)
		if err := yield(frame); err != nil {
			return err
		}
		s.report.report(StageDetect, done, s.total)
		return nil
	})
}

// detectMisses counts the analyzed frames in which the tracker reported no
// player.
func detectMisses(analysis *vodanalyze.Analysis) int {
	missing := 0
	for i := range analysis.Frames {
		if len(analysis.Frames[i].Agents) == 0 {
			missing++
		}
	}
	return missing
}

// roundsWithoutResult counts the estimated rounds that carry no winner, which
// means the score increase that would have decided them was never observed.
func roundsWithoutResult(estimated []rounds.Round) int {
	missing := 0
	for i := range estimated {
		if estimated[i].Winner == "" {
			missing++
		}
	}
	return missing
}

// warningList collects run warnings, dropping duplicates in insertion order.
type warningList struct {
	items []string
	seen  map[string]bool
}

// add records one warning.
func (w *warningList) add(format string, args ...any) {
	if w == nil {
		return
	}
	message := fmt.Sprintf(format, args...)
	if w.seen == nil {
		w.seen = make(map[string]bool)
	}
	if w.seen[message] {
		return
	}
	w.seen[message] = true
	w.items = append(w.items, message)
}

// addAll records every warning in other.
func (w *warningList) addAll(other []string) {
	for _, warning := range other {
		w.add("%s", warning)
	}
}

// list returns the recorded warnings, or nil.
func (w *warningList) list() []string {
	if w == nil || len(w.items) == 0 {
		return nil
	}
	out := make([]string, len(w.items))
	copy(out, w.items)
	return out
}
