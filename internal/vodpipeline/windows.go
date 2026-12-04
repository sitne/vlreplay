package vodpipeline

// Windowed analysis for ranges longer than one extraction.
//
// internal/vod and internal/vodanalyze each reject a range longer than
// vod.MaxRangeSeconds (75 minutes) because one extraction has to fit the frame
// and download budgets. A tournament VOD with the analyst desk between maps is
// routinely longer than that, so treating the whole range as one analysis would
// drop every round past the cap. Run divides the range into contiguous windows,
// analyzes each window as its own vodanalyze.Analyze call (one extraction and
// one minimap alignment per window) and stitches the per-frame results back onto
// one timeline by adding the window offset. The window frame directories are
// removed as soon as their window has been analyzed, so the run never needs the
// disk space of the whole range at once.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/sitne/vlreplay/internal/vod"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

// DefaultWindowSeconds is the window length the CLI and the ingest job request.
// Options.MaxWindowSeconds zero keeps the whole range in one window, so a
// caller that does not expect long tournament VODs is unchanged.
const DefaultWindowSeconds = 1800

// ErrInvalidWindow reports a negative or non-finite Options.MaxWindowSeconds.
var ErrInvalidWindow = errors.New("vodpipeline: max window seconds must be zero or positive")

// analyzeFunc is the per-window analysis seam: nil runs vodanalyze.Analyze.
type analyzeFunc func(context.Context, vodanalyze.Options, frameWindow) (*vodanalyze.Analysis, error)

// frameWindow is one contiguous slice of the requested range, in VOD seconds.
type frameWindow struct {
	index    int
	startSec float64
	endSec   float64
}

// offsetMs is the window start in milliseconds relative to base, the start of
// the whole range.
func (w frameWindow) offsetMs(base float64) int64 {
	return int64(math.Round((w.startSec - base) * 1000))
}

// maxWindowCount bounds the windows one run may create. A window shorter than
// one frame interval would produce empty extractions, so a pathological value
// is rejected before the window slice is allocated.
const maxWindowCount = 1 << 16

// splitWindows divides [start,end] into contiguous windows no longer than
// maxWindow seconds. Zero, or a range that already fits, produces the single
// window the pipeline analyzed before windowing existed.
func splitWindows(start, end, maxWindow float64) ([]frameWindow, error) {
	if math.IsNaN(maxWindow) || math.IsInf(maxWindow, 0) || maxWindow < 0 {
		return nil, ErrInvalidWindow
	}
	duration := end - start
	if math.IsNaN(duration) || math.IsInf(duration, 0) || duration <= 0 {
		// An invalid range is vodanalyze's to reject; splitting it would only
		// hide the range error behind a window count.
		return []frameWindow{{index: 0, startSec: start, endSec: end}}, nil
	}
	if maxWindow == 0 || duration <= maxWindow {
		return []frameWindow{{index: 0, startSec: start, endSec: end}}, nil
	}
	span := duration / maxWindow
	if math.IsInf(span, 0) || span > maxWindowCount {
		return nil, fmt.Errorf("%w: %g seconds would need %g windows", ErrInvalidWindow, duration, span)
	}
	count := int(math.Ceil(span))
	windows := make([]frameWindow, 0, count)
	for i := 0; i < count; i++ {
		windowStart := start + float64(i)*maxWindow
		windowEnd := windowStart + maxWindow
		if i == count-1 {
			// Pin the last end to the requested end so float accumulation
			// cannot leave a sliver of the range outside every window.
			windowEnd = end
		}
		windows = append(windows, frameWindow{index: i, startSec: windowStart, endSec: windowEnd})
	}
	return windows, nil
}

// errWindowEnd stops the inner source at a window's upper bound. windowSource
// consumes it instead of returning it to vodanalyze.
var errWindowEnd = errors.New("vodpipeline: window end")

// windowSource rebases an injected source onto one window: frames before the
// window are dropped, the first frame at or after its end stops the walk, and
// yielded times are relative to the window start. Stopping early keeps a window
// from decoding the frames that follow it.
type windowSource struct {
	inner  vodanalyze.FrameSource
	fromMs int64
	toMs   int64
}

// Frames walks the inner source and yields only the window's frames.
func (s *windowSource) Frames(ctx context.Context, yield func(vodanalyze.SourceFrame) error) error {
	err := s.inner.Frames(ctx, func(frame vodanalyze.SourceFrame) error {
		if frame.TMs < s.fromMs {
			return nil
		}
		if frame.TMs >= s.toMs {
			return errWindowEnd
		}
		frame.TMs -= s.fromMs
		return yield(frame)
	})
	if errors.Is(err, errWindowEnd) {
		return nil
	}
	return err
}

// windowAnalysis is one successfully analyzed window and the slice of the range
// it covers.
type windowAnalysis struct {
	window   frameWindow
	analysis *vodanalyze.Analysis
}

// mergeWindowAnalyses stitches per-window analyses into the single Analysis
// vodreplay consumes. Frame times become relative to the start of the whole
// range, which is the clock the round boundaries and the bundle already use.
// The first successful window supplies the recorded minimap transform.
func mergeWindowAnalyses(parts []windowAnalysis, rangeStart float64) *vodanalyze.Analysis {
	if len(parts) == 0 {
		return nil
	}
	merged := &vodanalyze.Analysis{
		MapName:   parts[0].analysis.MapName,
		FPS:       parts[0].analysis.FPS,
		Transform: parts[0].analysis.Transform,
		Frames:    []vodanalyze.Frame{},
	}
	for _, part := range parts {
		offset := part.window.offsetMs(rangeStart)
		for _, frame := range part.analysis.Frames {
			frame.TMs += offset
			merged.Frames = append(merged.Frames, frame)
		}
		merged.Warnings = append(merged.Warnings, part.analysis.Warnings...)
		if stats := part.analysis.RosterStats; stats != nil {
			if merged.RosterStats == nil {
				merged.RosterStats = &vodanalyze.RosterStats{}
			}
			merged.RosterStats.TrackIDs += stats.TrackIDs
			merged.RosterStats.KeptPlayers += stats.KeptPlayers
			merged.RosterStats.RemappedObservations += stats.RemappedObservations
			merged.RosterStats.DroppedObservations += stats.DroppedObservations
		}
	}
	remap := unifyWindowTracks(parts, merged, rangeStart)
	merged.Profiles = mergeWindowProfiles(parts, remap)
	return merged
}

// frameProvider supplies one window's frames and frees their disk when the
// window has been analyzed. An injected Source bypasses tools and disk; the
// production path extracts each window into its own directory.
type frameProvider struct {
	cfg     *config
	source  vodanalyze.FrameSource
	tools   vod.Tools
	baseDir string
}

// openFrameProvider resolves the tools and prepares the directory the
// per-window extractions write into; extractFrames replaces the tools entirely.
func (c *config) openFrameProvider(ctx context.Context) (*frameProvider, func(), error) {
	if c.source != nil {
		return &frameProvider{cfg: c, source: c.source}, func() {}, nil
	}

	var tools vod.Tools
	if c.extractFrames == nil {
		c.progress.report(StageTools, 0, 1)
		resolved, err := vod.EnsureTools(ctx, c.dataDir)
		if err != nil {
			return nil, nil, fmt.Errorf("vodpipeline: resolve VOD tools: %w", err)
		}
		// A PATH yt-dlp older than the pinned release is replaced by the
		// managed build; the note explains the substitution in the result.
		c.warnings.addAll(resolved.Warnings)
		c.progress.report(StageTools, 1, 1)
		tools = resolved
	}

	baseDir := c.outDir
	temp := false
	if strings.TrimSpace(baseDir) == "" {
		dir, err := os.MkdirTemp("", "vlreplay-vodpipeline-*")
		if err != nil {
			return nil, nil, fmt.Errorf("vodpipeline: create frame directory: %w", err)
		}
		baseDir = dir
		temp = true
	}
	cleanup := func() {}
	if temp {
		cleanup = func() { _ = os.RemoveAll(baseDir) }
	}
	return &frameProvider{cfg: c, tools: tools, baseDir: baseDir}, cleanup, nil
}

// openWindow returns the frame source for one window, the rate its timestamps
// use and the function that releases its storage. A single window keeps the
// pre-windowing behavior: an injected source is passed through and an extracted
// window is left in place when the caller supplied OutDir; with several windows
// each extraction gets its own directory, removed after the analysis, and the
// rate is the extraction's EffectiveFPS, which internal/vod may have lowered.
func (p *frameProvider) openWindow(ctx context.Context, w frameWindow, total int) (vodanalyze.FrameSource, float64, func(), error) {
	c := p.cfg
	if p.source != nil {
		if total == 1 {
			return p.source, c.fps, func() {}, nil
		}
		return &windowSource{
			inner:  p.source,
			fromMs: w.offsetMs(c.startSec),
			toMs:   int64(math.Round((w.endSec - c.startSec) * 1000)),
		}, c.fps, func() {}, nil
	}

	dir := p.baseDir
	cleanup := func() {}
	if total > 1 {
		dir = filepath.Join(p.baseDir, fmt.Sprintf("window-%03d", w.index))
		cleanup = func() { _ = os.RemoveAll(dir) }
	}

	// internal/vod only publishes a fraction for the download and the
	// conversion, so this stage reports percent units. The percent is scaled by
	// the window index, which keeps StageExtract a single 0..100 stage even
	// though several extractions run.
	c.progress.report(StageExtract, w.index*100/total, 100)
	result, err := p.extractWindow(ctx, w, dir, total)
	if err != nil {
		cleanup()
		return nil, 0, nil, err
	}
	if result.Frames == 0 {
		cleanup()
		return nil, 0, nil, fmt.Errorf("%w: the range produced no frames", ErrNoFrames)
	}
	fps := c.fps
	if result.EffectiveFPS > 0 {
		fps = result.EffectiveFPS
	}
	// The extraction's notes explain a lowered rate and a long download
	// budget; record them even when Warn was not read here.
	c.warnings.addAll(result.Warnings)
	c.progress.report(StageExtract, (w.index+1)*100/total, 100)
	return frameSourceFor(result, w.startSec, fps), fps, cleanup, nil
}

// extractWindow runs one window's extraction, either through the test seam or
// through internal/vod with the tools the provider resolved once.
func (p *frameProvider) extractWindow(ctx context.Context, w frameWindow, outDir string, total int) (*vod.Result, error) {
	c := p.cfg
	if c.extractFrames != nil {
		result, err := c.extractFrames(ctx, w.startSec, w.endSec, outDir)
		if err != nil {
			return nil, fmt.Errorf("vodpipeline: extract VOD frames: %w", err)
		}
		return result, nil
	}

	result, err := vod.ExtractFrames(ctx, vod.ExtractOptions{
		URL:        c.url,
		StartSec:   w.startSec,
		EndSec:     w.endSec,
		FPS:        c.fps,
		OutDir:     outDir,
		Tools:      p.tools,
		ToolStderr: c.toolStderr,
		// The notes (a lowered fps, a long download budget) arrive before the
		// tools start.
		Warn: func(message string) { c.warnings.add("%s", message) },
		Progress: func(_ vod.Stage, fraction float64) {
			percent := (w.index*100 + extractPercent(fraction)) / total
			c.progress.report(StageExtract, percent, 100)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("vodpipeline: extract VOD frames: %w", err)
	}
	return result, nil
}

// analyzeWindow runs one window through vodanalyze, feeding the shared HUD
// sampler with timestamps on the whole-range clock. fps is the rate this
// window's timestamps use (the extraction may have lowered the requested one),
// while base and totalFrames are the global progress counters. The per-frame
// OCR and detection reports therefore stay monotonic across windows. A window of
// a multi-window run keeps every track it saw, because the identity pass needs
// all of them and the merged roster is bounded once after the merge.
func (c *config) analyzeWindow(ctx context.Context, w frameWindow, source vodanalyze.FrameSource, sampler *hudSampler, base, totalFrames, windows int, fps float64) (*vodanalyze.Analysis, error) {
	observed := &observingSource{
		inner:    source,
		hud:      sampler,
		base:     base,
		total:    totalFrames,
		offsetMs: w.offsetMs(c.startSec),
		report:   c.progress,
	}
	maxRoster := 0
	if windows > 1 {
		maxRoster = -1
	}
	options := vodanalyze.Options{
		StartSec:      w.startSec,
		EndSec:        w.endSec,
		FPS:           fps,
		DataDir:       c.dataDir,
		OutDir:        c.outDir,
		MapName:       c.mapName,
		Source:        observed,
		Detector:      c.detector,
		Transform:     c.transform,
		Pad:           c.pad,
		Store:         c.store,
		MapImage:      c.mapImage,
		AgentIcons:    c.agentIcons,
		Background:    c.background,
		AttackAgents:  c.attackAgents,
		DefenseAgents: c.defenseAgents,
		AlignOptions:  c.alignOptions,
		MinAlignScore: c.minAlignScore,
		Tracking:      c.tracking,
		MaxRoster:     maxRoster,
	}
	if c.analyze != nil {
		return c.analyze(ctx, options, w)
	}
	return vodanalyze.Analyze(ctx, options)
}
