package vodpipeline

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/hudocr"
	"github.com/sitne/vlreplay/internal/minimap"
	"github.com/sitne/vlreplay/internal/replay"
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

	// Stage names reported through Options.Progress in execution order, plus the
	// per-window StageWindow; StageOCR and StageDetect repeat per analyzed frame.
	StageTools   = "tools"
	StageExtract = "extract"
	StageOCR     = "ocr"
	StageDetect  = "detect"
	StageRounds  = "rounds"
	StageWrite   = "write"
	// StageWindow reports the analyzed window (done of total windows).
	StageWindow = "window"

	// DefaultMaxConsecutiveOCRFailures is the zero-fps fallback at the default 2 FPS.
	DefaultMaxConsecutiveOCRFailures = 10

	// defaultMaxOCROutageSeconds is the wall-clock span the threshold scales from.
	defaultMaxOCROutageSeconds = 5.0

	// BuyPhaseSeconds is the VALORANT buy-phase length the timer-based inference
	// starts a buy phase in, derived from replay.DefaultBuyPhaseMs.
	BuyPhaseSeconds = int(replay.DefaultBuyPhaseMs / 1000)

	// buyPhaseResetTolerance is how close to zero the previous timer reading must
	// be for a rise into the buy window to count as a reset; it absorbs a missed
	// sample at 0:00 without letting a large mid-round misread start a buy phase.
	buyPhaseResetTolerance = 10
)

// Errors callers can match with errors.Is.
var (
	// ErrNoMapName reports that Options.MapName is empty, for the analysis and
	// the bundle alike.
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
	// DetectMisses is the number of frames in which the analysis tracked no player.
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
	// EffectiveFPS is the rate the analysis sampled at; the extraction may lower Options.FPS.
	EffectiveFPS float64
	// AlignScore is the minimap alignment NCC score the run adopted. It is the
	// first thing to look at when the tracked positions look wrong.
	AlignScore float64
	// Players is the number of tracked agents written to the bundle.
	Players int
	// Windows is the number of contiguous windows the range was split into; it
	// is 1 when MaxWindowSeconds is zero or the range already fits.
	Windows int
	// SkippedWindows are the zero-based indices of windows whose minimap
	// alignment failed. Their frames are absent; the other windows still ran.
	SkippedWindows []int
	// StoppedAtSec is where the analysis stopped on the VOD clock, in seconds.
	StoppedAtSec float64
	// StopReason is "score", "hud-missing" or "stalled"; empty means no stop.
	StopReason string
}

// OCR reads one HUD rectangle. hudocr.Reader implements it; tests inject a
// fake so no model, ONNX Runtime or network is needed.
type OCR interface {
	Read(ctx context.Context, roi image.Image) (hudocr.Raw, error)
}

// Options describes one VOD-to-bundle run.
type Options struct {
	// URL is the VOD page URL. It is required when Source is nil and must be a
	// YouTube or Twitch http(s) URL; it is copied into the bundle for preview.
	URL string
	// StartSec and EndSec select the analyzed range on the VOD clock. They are
	// required and validated by internal/vodanalyze and internal/vod.
	StartSec float64
	EndSec   float64
	// FPS is the sampling rate, clamped to [1, 5]. Zero selects DefaultFPS.
	// The extraction may lower it to fit its frame budget; Result.EffectiveFPS
	// reports the rate the analysis used.
	FPS float64
	// MaxWindowSeconds bounds one analysis window; zero keeps the whole range in
	// one window and a negative or non-finite value is an error. The CLI passes 1800.
	MaxWindowSeconds float64
	// MapName is the map slug (for example "ascent") recorded in the analysis
	// and resolved in the asset metadata for the bundle.
	MapName string
	// DataDir is where internal/vod installs yt-dlp and ffmpeg and where
	// internal/hudocr installs the OCR model and ONNX Runtime on first use.
	DataDir string
	// OutDir receives the extracted frames. With several windows it is the parent
	// of per-window directories removed after analysis; empty uses a temp directory.
	OutDir string
	// BundleDir is the directory vodreplay writes. It is created when missing
	// and required.
	BundleDir string

	// ReplayID, MatchID, Branch and TimestampUTC are copied into the bundle.
	ReplayID     string
	MatchID      string
	Branch       string
	TimestampUTC string
	// BuyPhaseMs is the freezetime assumed when a round carries no buy timing of
	// its own. Zero selects vodreplay's default and warns; negative selects none.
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
	// extractFrames replaces only the extraction, called once per window with
	// that window's range, so tests can drive the effective-FPS wiring.
	extractFrames func(ctx context.Context, startSec, endSec float64, outDir string) (*vod.Result, error)
	// OCR replaces hudocr.Reader. When nil, Run calls hudocr.Open(DataDir).
	OCR OCR
	// analyze is a test seam replacing vodanalyze.Analyze for one window.
	analyze analyzeFunc

	// Detector replaces the minimap detector. When set, Transform must
	// describe the minimap slot the detector works in, and no alignment runs.
	// When nil, vodanalyze aligns the minimap and builds a
	// minimap.ClassicalDetector.
	Detector  minimap.Detector
	Transform minimap.Transform
	// MapImage, AgentIcons and Background override the images the default
	// detector loads from Store. AttackAgents and DefenseAgents are the agent
	// slugs whose markers it looks for.
	MapImage           image.Image
	AgentIcons         map[string]image.Image
	Background         image.Image
	AttackAgents       []string
	DefenseAgents      []string
	TeamAAgents        []string
	TeamBAgents        []string
	TeamAFirstHalfSide string
	RosterPlayers      []vodreplay.RosterPlayer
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
	// VLRRounds, when non-empty, is the authoritative per-round winner/outcome
	// table from VLR.gg used to correct the estimated rounds.
	VLRRounds []rounds.VLRRoundTruth
	// MaxConsecutiveOCRFailures is how many consecutive frames with no
	// readable HUD field are tolerated before a warning is recorded. Zero
	// selects five seconds scaled by the run's effective FPS (10 frames at the
	// default 2 FPS); a negative value disables the warning.
	MaxConsecutiveOCRFailures int

	// Progress, when set, observes stage transitions and per-frame analysis.
	// stage is a Stage constant, done the completed unit count and total the
	// expected count, or 0 when unknown. StageExtract reports percent units
	// (done of 100). The callback may run on the extraction's scanner
	// goroutine, so it must be safe for concurrent use and never block.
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
	guard, err := rounds.NewGuard(rounds.StopOptions{VoteWindow: cfg.voteWindow, FPS: cfg.fps})
	if err != nil {
		return nil, fmt.Errorf("vodpipeline: watch for the end of the game: %w", err)
	}

	windows, err := splitWindows(cfg.startSec, cfg.endSec, cfg.maxWindow)
	if err != nil {
		return nil, err
	}
	provider, cleanup, err := cfg.openFrameProvider(ctx)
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

	sampler := newHUDSampler(reader, cfg.layout, cfg.maxConsecutive, guard)
	stream := &streamingWindowSource{
		cfg:          cfg,
		provider:     provider,
		windows:      windows,
		sampler:      sampler,
		effectiveFPS: cfg.fps,
	}
	if cfg.source != nil {
		stream.frameTotal = estimateFrameTotal(cfg.startSec, cfg.endSec, cfg.fps)
	}
	observed := &observingSource{
		inner:  stream,
		hud:    sampler,
		total:  func() int { return stream.frameTotal },
		report: cfg.progress,
	}
	teamAAgents, teamBAgents := opts.TeamAAgents, opts.TeamBAgents
	if len(teamAAgents) != replay.TeamSize || len(teamBAgents) != replay.TeamSize {
		if a, b := rosterTeamAgents(opts.RosterPlayers); len(a) == replay.TeamSize && len(b) == replay.TeamSize {
			teamAAgents, teamBAgents = a, b
		}
	}
	analyzeOpts := vodanalyze.Options{
		StartSec:           cfg.startSec,
		EndSec:             cfg.endSec,
		FPS:                cfg.fps,
		MapName:            cfg.mapName,
		Source:             observed,
		Detector:           cfg.detector,
		Transform:          cfg.transform,
		Pad:                cfg.pad,
		Store:              cfg.store,
		MapImage:           cfg.mapImage,
		AgentIcons:         cfg.agentIcons,
		Background:         cfg.background,
		AttackAgents:       cfg.attackAgents,
		DefenseAgents:      cfg.defenseAgents,
		TeamAAgents:        teamAAgents,
		TeamBAgents:        teamBAgents,
		TeamAFirstHalfSide: opts.TeamAFirstHalfSide,
		AlignOptions:       cfg.alignOptions,
		MinAlignScore:      cfg.minAlignScore,
		Tracking:           cfg.tracking,
		DeferRosterTrim:    cfg.analyze == nil,
	}
	var analysis *vodanalyze.Analysis
	if cfg.analyze != nil {
		analysis, err = cfg.analyze(ctx, analyzeOpts, frameWindow{index: 0, startSec: cfg.startSec, endSec: cfg.endSec})
	} else {
		analysis, err = vodanalyze.Analyze(ctx, analyzeOpts)
	}
	if err != nil {
		if errors.Is(err, vodanalyze.ErrNoFrames) || errors.Is(err, vod.ErrNoFrames) {
			return nil, fmt.Errorf("%w: %w", ErrNoFrames, err)
		}
		if errors.Is(err, ErrNoFrames) {
			return nil, err
		}
		return nil, fmt.Errorf("vodpipeline: analyze VOD frames: %w", err)
	}
	effectiveFPS := stream.effectiveFPS
	if cfg.source == nil && stream.minWindowFPS != stream.maxWindowFPS {
		effectiveFPS = stream.maxWindowFPS
		warnings.add("窓ごとに抽出 fps が異なります（%g と %g）: 最大値 %g を Result.EffectiveFPS に記録しました",
			stream.minWindowFPS, stream.maxWindowFPS, stream.maxWindowFPS)
	}
	analysis.FPS = effectiveFPS
	sampler.finish()

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cfg.progress.report(StageRounds, 0, 1)
	estimated, err := rounds.Estimate(sampler.observations, rounds.Options{VoteWindow: cfg.voteWindow})
	if err != nil {
		return nil, fmt.Errorf("vodpipeline: estimate rounds: %w", err)
	}
	if len(opts.VLRRounds) > 0 {
		estimated = rounds.AlignWithVLR(estimated, opts.VLRRounds)
	}
	var (
		stoppedAt  float64
		stopReason string
	)
	dataEndMs := sampler.lastObservationMs()
	stop, stopped := rounds.EndOfGame(sampler.earlyStop(), estimated, rounds.StopOptions{VoteWindow: cfg.voteWindow})
	if stopped {
		analysis.Frames = framesThrough(analysis.Frames, stop.TMs)
		if stop.Reason != rounds.StopReasonScore {
			estimated, err = estimateToStop(sampler, stop, cfg.voteWindow)
			if err != nil {
				return nil, err
			}
			if len(opts.VLRRounds) > 0 {
				estimated = rounds.AlignWithVLR(estimated, opts.VLRRounds)
			}
		}
		if stopCuts(stop, dataEndMs, cfg.startSec, cfg.endSec) {
			stoppedAt = stoppedAtSec(cfg.startSec, stop)
			stopReason = stop.Reason
			warnings.add("%s", stopWarning(stop, cfg.startSec))
		}
	}
	if len(estimated) == 0 {
		return nil, fmt.Errorf("%w: %d HUD observations over %d frames", ErrNoRounds, len(sampler.observations), len(analysis.Frames))
	}
	halfStartMs := int64(0)
	if start, ok := rounds.HalftimeStartMs(estimated); ok {
		halfStartMs = start
	}
	if !analysis.FixedSlots {
		vodanalyze.ConsolidateMatchRoster(analysis, halfStartMs, effectiveFPS, teamAAgents, teamBAgents, opts.TeamAFirstHalfSide)
	}
	cfg.progress.report(StageRounds, 1, 1)

	cfg.progress.report(StageWrite, 0, 1)
	cardEconomies := make([]vodreplay.CardEconomySample, 0, len(sampler.economies))
	for _, ec := range sampler.economies {
		cardEconomies = append(cardEconomies, vodreplay.CardEconomySample{
			TMs:    ec.tMs,
			Shield: ec.shield,
			Money:  ec.money,
		})
	}
	bundle, err := vodreplay.Build(analysis, estimated, cfg.meta, vodreplay.Options{
		Dir:                cfg.bundleDir,
		ReplayID:           opts.ReplayID,
		MatchID:            opts.MatchID,
		Branch:             opts.Branch,
		TimestampUTC:       opts.TimestampUTC,
		BuyPhaseMs:         opts.BuyPhaseMs,
		RosterPlayers:      opts.RosterPlayers,
		TeamAFirstHalfSide: opts.TeamAFirstHalfSide,
		CardEconomies:      cardEconomies,
		SourceVODURL:       cfg.url,
		SourceVODStartSec:  cfg.startSec,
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
		BundleDir:    cfg.bundleDir,
		Rounds:       estimated,
		Warnings:     warnings.list(),
		EffectiveFPS: effectiveFPS,
		AlignScore:   analysis.Transform.Score,
		Players:      len(bundle.Players),
		Windows:      len(windows),
		StoppedAtSec: stoppedAt,
		StopReason:   stopReason,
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

	meta          *assets.Metadata
	store         *assets.Store
	layout        hudocr.Layout
	ocr           OCR
	source        vodanalyze.FrameSource
	extractFrames func(ctx context.Context, startSec, endSec float64, outDir string) (*vod.Result, error)
	detector      minimap.Detector
	transform     minimap.Transform
	pad           int
	// maxWindow is Options.MaxWindowSeconds capped to the extractor's range
	// limit; zero means one window.
	maxWindow float64
	// analyze is Options.analyze, the per-window test seam.
	analyze analyzeFunc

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
	// warnings collects pre-analysis anomalies (tool resolution, a lowered
	// fps) so they reach Result.Warnings with the HUD and bundle ones.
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

func rosterTeamAgents(players []vodreplay.RosterPlayer) ([]string, []string) {
	var teamA, teamB []string
	seenA := make(map[string]bool, replay.TeamSize)
	seenB := make(map[string]bool, replay.TeamSize)
	for _, player := range players {
		slug := strings.ToLower(strings.TrimSpace(player.Agent))
		if slug == "" {
			continue
		}
		switch strings.ToUpper(strings.TrimSpace(player.Team)) {
		case "A":
			if !seenA[slug] {
				seenA[slug] = true
				teamA = append(teamA, slug)
			}
		case "B":
			if !seenB[slug] {
				seenB[slug] = true
				teamB = append(teamB, slug)
			}
		}
	}
	return teamA, teamB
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
	fps := normalizeFPS(opts.FPS)
	maxConsecutive := opts.MaxConsecutiveOCRFailures
	if maxConsecutive == 0 {
		maxConsecutive = defaultMaxConsecutiveOCRFailures(fps)
	}
	maxWindow := opts.MaxWindowSeconds
	if math.IsNaN(maxWindow) || math.IsInf(maxWindow, 0) || maxWindow < 0 {
		return nil, ErrInvalidWindow
	}
	if maxWindow > vodanalyze.MaxRangeSeconds {
		maxWindow = vodanalyze.MaxRangeSeconds
	}

	return &config{
		url:            strings.TrimSpace(opts.URL),
		startSec:       opts.StartSec,
		endSec:         opts.EndSec,
		fps:            fps,
		mapName:        mapName,
		dataDir:        opts.DataDir,
		outDir:         opts.OutDir,
		bundleDir:      bundleDir,
		meta:           meta,
		store:          opts.Store,
		layout:         layout,
		ocr:            opts.OCR,
		source:         opts.Source,
		extractFrames:  opts.extractFrames,
		detector:       opts.Detector,
		transform:      opts.Transform,
		pad:            opts.Pad,
		maxWindow:      maxWindow,
		analyze:        opts.analyze,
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
		toolStderr:     wrapLockedWriter(opts.ToolStderr),
	}, nil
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

// estimateFrameTotal is the frame count the requested range and rate imply; it
// gives Progress a total when a caller injects a Source.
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

// defaultMaxConsecutiveOCRFailures is defaultMaxOCROutageSeconds at fps.
func defaultMaxConsecutiveOCRFailures(fps float64) int {
	if math.IsNaN(fps) || math.IsInf(fps, 0) || fps <= 0 {
		return DefaultMaxConsecutiveOCRFailures
	}
	frames := int(math.Ceil(defaultMaxOCROutageSeconds * fps))
	if frames < 1 {
		return DefaultMaxConsecutiveOCRFailures
	}
	return frames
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

// observingSource OCRs every frame before handing it to the detector. base and
// offsetMs place window-local frames on the whole-range clock, so the HUD
// observations and the progress counters stay monotonic across windows.
type observingSource struct {
	inner  vodanalyze.FrameSource
	hud    *hudSampler
	total  func() int
	report progressReporter
}

// Frames OCRs each frame, yields it unchanged and reports the per-frame OCR and
// detection progress. The OCR report is emitted before the detector sees the
// frame and the detection report after it returns, so done never counts a frame
// whose detection has not finished.
func (s *observingSource) Frames(ctx context.Context, yield func(vodanalyze.SourceFrame) error) error {
	done := 0
	err := s.inner.Frames(ctx, func(frame vodanalyze.SourceFrame) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		// A nil or empty frame is left for Analyze to reject: reading a HUD
		// rectangle out of it would divide nothing but would panic on a nil
		// image.
		if s.hud.gameEnded() {
			return errGameEnd
		}
		var ocrDone chan struct{}
		if frame.Image != nil && !frame.Image.Bounds().Empty() {
			ocrDone = make(chan struct{})
			go func() {
				defer close(ocrDone)
				s.hud.observe(ctx, frame.TMs, frame.Image)
			}()
		}
		yieldErr := yield(frame)
		if ocrDone != nil {
			<-ocrDone
		}
		done++
		total := 0
		if s.total != nil {
			total = s.total()
		}
		s.report.report(StageOCR, done, total)
		if yieldErr != nil {
			return yieldErr
		}
		s.report.report(StageDetect, done, total)
		if s.hud.gameEnded() {
			return errGameEnd
		}
		return nil
	})
	if errors.Is(err, errGameEnd) {
		return nil
	}
	return err
}

// detectMisses counts the analyzed frames in which the tracker reported nobody.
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
	mu    sync.Mutex
	items []string
	seen  map[string]bool
}

// add records one warning.
func (w *warningList) add(format string, args ...any) {
	if w == nil {
		return
	}
	message := fmt.Sprintf(format, args...)
	w.mu.Lock()
	defer w.mu.Unlock()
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
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.items) == 0 {
		return nil
	}
	out := make([]string, len(w.items))
	copy(out, w.items)
	return out
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func wrapLockedWriter(w io.Writer) io.Writer {
	if w == nil {
		return nil
	}
	if _, ok := w.(*lockedWriter); ok {
		return w
	}
	return &lockedWriter{w: w}
}
