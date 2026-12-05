package vodpipeline

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/sitne/vlreplay/internal/vod"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

const DefaultWindowSeconds = 1800

var ErrInvalidWindow = errors.New("vodpipeline: max window seconds must be zero or positive")

type analyzeFunc func(context.Context, vodanalyze.Options, frameWindow) (*vodanalyze.Analysis, error)

type frameWindow struct {
	index    int
	startSec float64
	endSec   float64
}

func (w frameWindow) offsetMs(base float64) int64 {
	return int64(math.Round((w.startSec - base) * 1000))
}

const maxWindowCount = 1 << 16

func splitWindows(start, end, maxWindow float64) ([]frameWindow, error) {
	if math.IsNaN(maxWindow) || math.IsInf(maxWindow, 0) || maxWindow < 0 {
		return nil, ErrInvalidWindow
	}
	duration := end - start
	if math.IsNaN(duration) || math.IsInf(duration, 0) || duration <= 0 {
		return []frameWindow{{index: 0, startSec: start, endSec: end}}, nil
	}
	if maxWindow == 0 && duration > vod.MaxRangeSeconds {
		maxWindow = DefaultWindowSeconds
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
			windowEnd = end
		}
		windows = append(windows, frameWindow{index: i, startSec: windowStart, endSec: windowEnd})
	}
	return windows, nil
}

var errWindowEnd = errors.New("vodpipeline: window end")

type windowSource struct {
	inner  vodanalyze.FrameSource
	fromMs int64
	toMs   int64
}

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

type frameProvider struct {
	cfg     *config
	source  vodanalyze.FrameSource
	tools   vod.Tools
	baseDir string
}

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

func (p *frameProvider) openWindow(ctx context.Context, w frameWindow, total int) (vodanalyze.FrameSource, float64, func(), error) {
	c := p.cfg
	if p.source != nil {
		if total == 1 {
			return p.source, c.fps, func() {}, nil
		}
		fromMs := w.offsetMs(c.startSec)
		toMs := int64(math.Round((w.endSec - c.startSec) * 1000))
		return &windowSource{inner: p.source, fromMs: fromMs, toMs: toMs}, c.fps, func() {}, nil
	}

	dir := p.baseDir
	cleanup := func() {}
	if total > 1 {
		dir = filepath.Join(p.baseDir, fmt.Sprintf("window_%03d", w.index+1))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, 0, nil, fmt.Errorf("vodpipeline: create window frame directory: %w", err)
		}
		cleanup = func() { _ = os.RemoveAll(dir) }
	}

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
	c.warnings.addAll(result.Warnings)
	c.progress.report(StageExtract, (w.index+1)*100/total, 100)
	return frameSourceFor(result, w.startSec, fps), fps, cleanup, nil
}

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
		Warn:       func(message string) { c.warnings.add("%s", message) },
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

type streamingWindowSource struct {
	cfg          *config
	provider     *frameProvider
	windows      []frameWindow
	sampler      *hudSampler
	effectiveFPS float64
	minWindowFPS float64
	maxWindowFPS float64
	frameTotal   int
	windowCount  int
}

type prefetchedWindow struct {
	cancel context.CancelFunc
	done   chan struct{}
	sec    *vod.FetchedSection
	err    error
}

func (p *prefetchedWindow) abort() {
	if p == nil {
		return
	}
	p.cancel()
	<-p.done
	if p.sec != nil {
		p.sec.Close()
	}
}

func (s *streamingWindowSource) startPrefetch(ctx context.Context, w frameWindow) *prefetchedWindow {
	pctx, cancel := context.WithCancel(ctx)
	pf := &prefetchedWindow{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(pf.done)
		pf.sec, pf.err = vod.FetchSection(pctx, s.windowExtractOptions(w, false))
	}()
	return pf
}

func (s *streamingWindowSource) windowExtractOptions(w frameWindow, reportProgress bool) vod.ExtractOptions {
	c := s.cfg
	total := len(s.windows)
	opts := vod.ExtractOptions{
		URL:        c.url,
		StartSec:   w.startSec,
		EndSec:     w.endSec,
		FPS:        c.fps,
		Tools:      s.provider.tools,
		ToolStderr: c.toolStderr,
		Warn:       func(message string) { c.warnings.add("%s", message) },
	}
	if reportProgress {
		opts.Progress = func(_ vod.Stage, fraction float64) {
			percent := (w.index*100 + extractPercent(fraction)) / total
			c.progress.report(StageExtract, percent, 100)
		}
	}
	return opts
}

func (s *streamingWindowSource) Frames(ctx context.Context, yield func(vodanalyze.SourceFrame) error) error {
	var nextPrefetch *prefetchedWindow
	defer func() {
		nextPrefetch.abort()
	}()

	for idx, w := range s.windows {
		if s.sampler.gameEnded() {
			break
		}
		s.cfg.progress.report(StageWindow, w.index, len(s.windows))
		if s.provider.source == nil && s.cfg.extractFrames == nil {
			var (
				sec *vod.FetchedSection
				err error
			)
			if nextPrefetch != nil {
				<-nextPrefetch.done
				sec, err = nextPrefetch.sec, nextPrefetch.err
				nextPrefetch = nil
			} else {
				s.cfg.progress.report(StageExtract, w.index*100/len(s.windows), 100)
				sec, err = vod.FetchSection(ctx, s.windowExtractOptions(w, true))
			}
			if err != nil {
				return fmt.Errorf("vodpipeline: extract VOD frames: %w", err)
			}
			if idx+1 < len(s.windows) && !s.sampler.gameEnded() {
				nextPrefetch = s.startPrefetch(ctx, s.windows[idx+1])
			}
			streamErr := s.decodeFetchedWindow(ctx, w, sec, yield)
			sec.Close()
			if streamErr != nil {
				if errors.Is(streamErr, errGameEnd) {
					nextPrefetch.abort()
					nextPrefetch = nil
					s.cfg.progress.report(StageWindow, w.index+1, len(s.windows))
					return errGameEnd
				}
				return streamErr
			}
			s.windowCount++
			s.cfg.progress.report(StageWindow, w.index+1, len(s.windows))
			if s.sampler.gameEnded() {
				nextPrefetch.abort()
				nextPrefetch = nil
				break
			}
			continue
		}
		source, fps, release, err := s.provider.openWindow(ctx, w, len(s.windows))
		if err != nil {
			return err
		}
		if s.frameTotal == 0 {
			s.effectiveFPS = fps
			s.frameTotal = estimateFrameTotal(s.cfg.startSec, s.cfg.endSec, s.effectiveFPS)
		}
		if s.minWindowFPS == 0 || fps < s.minWindowFPS {
			s.minWindowFPS = fps
		}
		if fps > s.maxWindowFPS {
			s.maxWindowFPS = fps
		}
		offset := w.offsetMs(s.cfg.startSec)
		walkErr := source.Frames(ctx, func(frame vodanalyze.SourceFrame) error {
			frame.TMs += offset
			return yield(frame)
		})
		release()
		s.windowCount++
		if walkErr != nil {
			if errors.Is(walkErr, errGameEnd) {
				s.cfg.progress.report(StageWindow, w.index+1, len(s.windows))
				return errGameEnd
			}
			return walkErr
		}
		s.cfg.progress.report(StageWindow, w.index+1, len(s.windows))
		if s.sampler.gameEnded() {
			break
		}
	}
	return nil
}

func (s *streamingWindowSource) decodeFetchedWindow(ctx context.Context, w frameWindow, sec *vod.FetchedSection, yield func(vodanalyze.SourceFrame) error) error {
	c := s.cfg
	total := len(s.windows)
	offset := w.offsetMs(c.startSec)
	if s.frameTotal == 0 {
		s.effectiveFPS = c.fps
		s.frameTotal = estimateFrameTotal(c.startSec, c.endSec, c.fps)
	}
	if s.minWindowFPS == 0 || c.fps < s.minWindowFPS {
		s.minWindowFPS = c.fps
	}
	if c.fps > s.maxWindowFPS {
		s.maxWindowFPS = c.fps
	}
	result, err := sec.StreamDecode(ctx, func(_ int, tMs int64, img image.Image) error {
		return yield(vodanalyze.SourceFrame{TMs: tMs + offset, Image: img})
	})
	if result != nil {
		c.warnings.addAll(result.Warnings)
	}
	if err != nil {
		if errors.Is(err, errGameEnd) {
			return errGameEnd
		}
		return fmt.Errorf("vodpipeline: extract VOD frames: %w", err)
	}
	c.progress.report(StageExtract, (w.index+1)*100/total, 100)
	return nil
}
