package vod

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// preRoll is how much media before the requested start the downloaded file
// carries. A stream copy can only cut on a keyframe, so it starts before the
// range; the other strategies cut where they were asked to.
func (p *pipeline) preRoll() float64 {
	if p.actualStart >= p.start || p.actualStart <= 0 {
		return 0
	}
	return p.start - p.actualStart
}

// sampleStart is the VOD position of the first frame the sampler writes.
func (p *pipeline) sampleStart() float64 {
	return p.start - p.preRoll()
}

// sampleSpan is the media the sampler has to read: the requested range plus any
// pre-roll the cut kept, so the whole window is sampled even when the file
// starts early.
func (p *pipeline) sampleSpan() float64 {
	return p.end - p.sampleStart()
}

// preRollFrames is how many extra frames the pre-roll adds to the budget. The
// budget itself stays the caller's: the copy strategy legitimately samples a
// GOP more media than it was asked for and must not fail the frame cap for it.
func (p *pipeline) preRollFrames() int {
	return int(math.Ceil(p.preRoll() * p.fps))
}

// note records one recoverable observation: it reaches the caller's Warn
// callback, the diagnostics stream and the result, so an operator who has only
// one of the three still sees it.
func (p *pipeline) note(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	p.warnings = append(p.warnings, message)
	if p.warn != nil {
		p.warn(message)
	}
	if p.toolStderr != nil {
		fmt.Fprintf(p.toolStderr, "--- vod note: %s ---\n", message)
	}
}

// reportExtraction records how the winning strategy performed.
func (p *pipeline) reportExtraction(result *Result) {
	if p.toolStderr == nil {
		return
	}
	fmt.Fprintf(p.toolStderr, "--- vod extraction: %s ---\n", runSummary(result, p.start, p.selection))
}

// extract runs one strategy end to end: the section is cut out of the stream
// while it downloads, then sampled into frames.
func (p *pipeline) extract(ctx context.Context, target string) ([]string, int64, error) {
	source, err := p.fetch(ctx, target)
	if err != nil {
		return nil, 0, err
	}
	if p.encoder == EncoderCopy {
		p.actualStart = p.measureStart(ctx, source)
	}
	return p.convert(ctx, source)
}

// reset removes what a failed attempt left behind, so the next strategy starts
// from an empty staging directory and cannot sample frames of the strategy that
// just failed.
func (p *pipeline) reset() error {
	if err := removeFrames(p.outDir, p.format); err != nil {
		return err
	}
	entries, err := os.ReadDir(p.tmpDir)
	if err != nil {
		return fmt.Errorf("vod: read staging directory: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), sourceStem+".") ||
			strings.HasSuffix(entry.Name(), ".part") {
			continue
		}
		if err := os.Remove(filepath.Join(p.tmpDir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("vod: remove %s: %w", entry.Name(), err)
		}
	}
	return nil
}

// runAttempts walks the strategies in order and returns the first extraction
// that produced frames. Each attempt gets its own copy of the pipeline so a
// failed strategy cannot leave its settings or its notes on the next one.
func runAttempts(ctx context.Context, base pipeline, target string, attempts []Encoder) (*Result, error) {
	started := time.Now()
	tried := make([]Encoder, 0, len(attempts))
	for _, encoder := range attempts {
		tried = append(tried, encoder)

		attempt := base
		attempt.encoder = encoder
		attempt.actualStart = base.start
		attempt.warnings = nil

		files, total, err := attempt.extract(ctx, target)
		if err == nil {
			result := &Result{
				Dir:            base.outDir,
				Files:          files,
				Frames:         len(files),
				Bytes:          total,
				Encoder:        encoder,
				ActualStartSec: attempt.actualStart,
				Elapsed:        time.Since(started),
				Warnings:       append(append([]string(nil), base.warnings...), attempt.warnings...),
			}
			base.reportExtraction(result)
			return result, nil
		}
		if !fallbackAllowed(err) {
			return nil, err
		}
		if len(tried) == len(attempts) {
			return nil, exhaustedError(err, tried)
		}
		if resetErr := attempt.reset(); resetErr != nil {
			return nil, resetErr
		}
		base.note("%s", downgradeNote(encoder, attempts[len(tried)], err))
	}
	return nil, errors.New("vod: no encoder strategy was attempted")
}

// ActualStartOffsetMs is how far the sampled frames sit from the requested
// range, in milliseconds: a stream copy that keeps the keyframe before the
// request yields a negative offset. It is zero when the extraction reported no
// start or the range begins at zero, where no rounding can be expressed.
func ActualStartOffsetMs(actualStartSec, requestedStartSec float64) int64 {
	if actualStartSec <= 0 || requestedStartSec <= 0 {
		return 0
	}
	return int64(math.Round((actualStartSec - requestedStartSec) * 1000))
}
