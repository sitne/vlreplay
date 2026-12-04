// Package vod extracts still frames from a time range of a VOD (YouTube or
// Twitch) with the external yt-dlp and ffmpeg programs. It is the first half of
// moving VOD ingest off the Python v2t server: the orchestration, the limits
// and the tool provisioning are Pure Go, and the two child processes are
// discovered the same way the rest of the app discovers them.
//
// A caller resolves the tools once with EnsureTools, then asks for a range:
//
//	tools, err := vod.EnsureTools(ctx, paths.DataDir)
//	res, err := vod.ExtractFrames(ctx, vod.ExtractOptions{
//		URL:      "https://www.youtube.com/watch?v=…",
//		StartSec: 3600, EndSec: 3720, FPS: 2,
//		OutDir:   filepath.Join(paths.DataDir, "vod-frames", replayID),
//		Tools:    tools,
//	})
//
// Every extraction is bounded on purpose: a caller cannot ask for a 7-hour
// tournament archive, 60 fps, or an unbounded JPEG dump. MaxRangeSeconds,
// MaxFrames and MaxOutputBytes are the budget; a rate above MaxFrames is
// lowered to fit, and a failure leaves no partial output behind.
//
// The package only touches the network in EnsureTools, and only to install a
// build whose SHA-256 matches a compiled-in pin; an empty pin fails closed.
package vod

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Limits and defaults for one extraction. They are constants so a caller
// cannot spend a host's disk and a VOD host's bandwidth silently.
const (
	// MaxRangeSeconds caps one extraction window (75 minutes): one map with
	// tech pauses and overtime.
	MaxRangeSeconds = 75 * 60
	// MaxFrames caps the frames one extraction may produce (6000); a request
	// above the budget is lowered to a whole rate unless MinFPS does not fit.
	MaxFrames = 6000
	// MaxOutputBytes caps the total size of the produced frames (2 GiB).
	MaxOutputBytes int64 = 2 << 30
	// MinFPS and MaxFPS bound the sampling rate; DefaultFPS applies when the
	// caller leaves FPS unset.
	MinFPS     = 1
	MaxFPS     = 5
	DefaultFPS = 1
)

// Errors callers can match with errors.Is. Every limit breach and every
// verification failure has its own sentinel so the ingest UI can react without
// parsing messages.
var (
	// ErrInvalidURL reports that the input is not an http(s) YouTube or Twitch
	// URL; only those hosts are accepted because yt-dlp reads anything.
	ErrInvalidURL = errors.New("vod: VOD URL must be a YouTube or Twitch http(s) URL")
	// ErrInvalidRange reports a negative, empty, or non-finite range.
	ErrInvalidRange = errors.New("vod: invalid time range")
	// ErrRangeTooLong reports a range longer than MaxRangeSeconds.
	ErrRangeTooLong = errors.New("vod: range is longer than 75 minutes")
	// ErrTooManyFrames reports a range or an output that exceeds MaxFrames.
	ErrTooManyFrames = errors.New("vod: frame budget exceeded")
	// ErrFPSBelowMinimum reports a positive sampling rate below MinFPS.
	ErrFPSBelowMinimum = errors.New("vod: fps is below the minimum")
	// ErrOutputTooLarge reports output frames totalling more than MaxOutputBytes.
	ErrOutputTooLarge = errors.New("vod: output size budget exceeded")
	// ErrToolNotFound reports that yt-dlp or ffmpeg was neither resolved by
	// EnsureTools nor passed in.
	ErrToolNotFound = errors.New("vod: external tool not found")
	// ErrPinMissing reports that a tool has no compiled-in SHA-256 pin.
	ErrPinMissing = errors.New("vod: tool SHA-256 pin is not configured")
	// ErrChecksumMismatch reports that a downloaded or installed tool does not
	// match its pinned hash.
	ErrChecksumMismatch = errors.New("vod: SHA-256 mismatch")
	// ErrNoFrames reports that ffmpeg produced no frame (a range past the end
	// of the VOD, for example).
	ErrNoFrames = errors.New("vod: no frames were produced")
)

// Stage names the phase a ProgressFunc report belongs to.
type Stage string

const (
	// StageDownload is yt-dlp fetching the requested section.
	StageDownload Stage = "download"
	// StageConvert is ffmpeg sampling that section into frames.
	StageConvert Stage = "convert"
)

// ProgressFunc observes one extraction: stage is StageDownload or StageConvert
// and fraction is that stage's progress in [0, 1]. It may be called from the
// child's scanner goroutine, so it must not block.
type ProgressFunc func(stage Stage, fraction float64)

// Format is the image format of the extracted frames.
type Format string

const (
	// FormatJPEG writes frame_000001.jpg (the default).
	FormatJPEG Format = "jpg"
	// FormatPNG writes frame_000001.png.
	FormatPNG Format = "png"
)

func (f Format) extension() string { return string(f) }

// Result is what one successful extraction wrote. Frames are only ever
// published on success: a failed run removes what it wrote.
type Result struct {
	// Dir is the absolute output directory.
	Dir string
	// Files are the absolute frame paths, in playback order.
	Files []string
	// Frames is len(Files).
	Frames int
	// Bytes is the total size of the frames.
	Bytes int64
	// EffectiveFPS is the sampling rate the run actually used: FPS, lowered to
	// a whole rate when the frame budget demanded it.
	EffectiveFPS float64
	// Encoder is the strategy that produced the frames, after any fallback.
	Encoder Encoder
	// ActualStartSec is where frame one sits on the VOD clock; a stream copy
	// can only cut on a keyframe, so it can precede StartSec by up to a GOP.
	ActualStartSec float64
	// Elapsed is the wall time of the whole extraction, failed attempts included.
	Elapsed time.Duration
	// Warnings are recoverable notes: a lowered fps, a long download budget,
	// an encoder fallback and a cut that landed early.
	Warnings []string
}

// ExtractOptions describes one range extraction.
type ExtractOptions struct {
	// URL is the VOD page URL: youtube.com, youtu.be or twitch.tv (any
	// subdomain), http or https.
	URL string
	// StartSec and EndSec are positions in the VOD, in seconds. EndSec must be
	// greater than StartSec and the window may not exceed MaxRangeSeconds.
	StartSec float64
	EndSec   float64
	// FPS is the sampling rate, clamped to [MinFPS, MaxFPS]. Zero (or a
	// negative/NaN value) means DefaultFPS; a positive rate below MinFPS is
	// ErrFPSBelowMinimum. A rate that does not fit MaxFrames is lowered to a
	// whole rate and reported in Result.Warnings.
	FPS float64
	// OutDir receives frame_000001.<ext> …. Files already matching that
	// pattern are removed first, so point OutDir at a directory dedicated to
	// this extraction; it is created when missing.
	OutDir string
	// Format selects JPEG (zero value) or PNG.
	Format Format
	// Encoder selects how the section is cut. Zero means VLREPLAY_VOD_ENCODER
	// (auto when unset, codec-aware; a pin is tried alone and never demoted).
	Encoder Encoder
	// Tools are the programs resolved by EnsureTools. ExtractFrames never
	// guesses paths.
	Tools Tools
	// Progress is optional.
	Progress ProgressFunc
	// ToolStderr, when non-nil, receives the complete stderr of yt-dlp and
	// ffmpeg, each introduced by a "--- <tool> stderr ---" header line. It is
	// a diagnostics hook for callers that must show the child's own words when
	// an extraction fails. Writes happen from the process-copy goroutines, so
	// an implementation must be safe for concurrent use.
	ToolStderr io.Writer
	// Warn, when non-nil, receives recoverable notes: a lowered fps and the
	// long-extraction warning before the tools start, then each strategy
	// fallback or rounded cut as it happens. It is called more than once, on
	// the goroutine that called ExtractFrames; a caller that keeps the notes
	// must be safe for concurrent use.
	Warn func(string)

	// Test seams: production uses execRunner, the default stage timeouts and
	// the real codec probe; tests replace them because CI has neither a VOD nor
	// network access. downloadTimeout overrides the range-proportional budget
	// downloadTimeoutFor computes.
	runner           runner
	downloadTimeout  time.Duration
	convertTimeout   time.Duration
	probeSourceCodec func(ctx context.Context, target string) (sourceCodec, error)
}

// ExtractFrames downloads just the requested range with yt-dlp and samples it
// into numbered frames with ffmpeg.
//
// On success the staging download is removed and the frames stay in OutDir. On
// failure nothing is left behind, so a retry cannot mix with a partial run.
func ExtractFrames(ctx context.Context, opts ExtractOptions) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	target, err := validateVODURL(opts.URL)
	if err != nil {
		return nil, err
	}
	start, end, err := normalizeRange(opts.StartSec, opts.EndSec)
	if err != nil {
		return nil, err
	}
	fps, err := normalizeFPS(opts.FPS)
	if err != nil {
		return nil, err
	}
	format, err := normalizeFormat(opts.Format)
	if err != nil {
		return nil, err
	}
	// Fit the rate to the budget before touching the disk or the network; the
	// note keeps the rate the caller asked for when the fit lowers it.
	effective, lowered, err := fitFPS(fps, end-start)
	if err != nil {
		return nil, err
	}
	var warnings []string
	if lowered {
		warnings = append(warnings, frameBudgetWarning(fps, effective, end-start))
	}
	fps = effective
	if strings.TrimSpace(opts.OutDir) == "" {
		return nil, errors.New("vod: output directory is empty")
	}
	if opts.Tools.YTDLP == "" || opts.Tools.FFmpeg == "" {
		return nil, fmt.Errorf("%w: resolve yt-dlp and ffmpeg with EnsureTools first (got yt-dlp=%q, ffmpeg=%q)",
			ErrToolNotFound, opts.Tools.YTDLP, opts.Tools.FFmpeg)
	}
	encoder, err := resolveExtractionEncoder(opts.Encoder)
	if err != nil {
		return nil, err
	}

	// Say the slowdown while the operator is still waiting for the download
	// to start, not after the run has been silent for an hour.
	downloadTimeout := stageTimeout(opts.downloadTimeout, downloadTimeoutFor(start, end))
	if downloadTimeout > longDownloadBudget {
		warnings = append(warnings, longDownloadWarning(end-start, downloadTimeout))
	}
	if opts.Warn != nil {
		for _, warning := range warnings {
			opts.Warn(warning)
		}
	}

	outDir, err := filepath.Abs(opts.OutDir)
	if err != nil {
		return nil, fmt.Errorf("vod: resolve output directory: %w", err)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, fmt.Errorf("vod: create output directory: %w", err)
	}
	if err := removeFrames(outDir, format); err != nil {
		return nil, err
	}

	tmpDir, err := os.MkdirTemp(outDir, ".vod-download-")
	if err != nil {
		return nil, fmt.Errorf("vod: create staging directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	// publish is only set once the frames passed every check; until then a
	// failure deletes whatever this run wrote.
	published := false
	defer func() {
		if !published {
			_ = removeFrames(outDir, format)
		}
	}()

	run := opts.runner
	if run == nil {
		run = execRunner{}
	}
	base := pipeline{
		run:             run,
		tools:           opts.Tools,
		progress:        opts.Progress,
		toolStderr:      opts.ToolStderr,
		warn:            opts.Warn,
		outDir:          outDir,
		tmpDir:          tmpDir,
		start:           start,
		end:             end,
		fps:             fps,
		format:          format,
		actualStart:     start,
		downloadTimeout: downloadTimeout,
		convertTimeout:  stageTimeout(opts.convertTimeout, convertTimeoutFor(opts.StartSec, opts.EndSec)),
	}

	attempts, selection, err := base.planAttempts(ctx, encoder, target, opts.probeSourceCodec)
	if err != nil {
		return nil, err
	}
	base.selection = selection

	result, err := runAttempts(ctx, base, target, attempts)
	if err != nil {
		return nil, err
	}
	result.EffectiveFPS = fps
	result.Warnings = append(warnings, result.Warnings...)

	published = true
	return result, nil
}

// validateVODURL accepts only http(s) YouTube/Twitch page URLs and returns the
// normalized form handed to yt-dlp.
func validateVODURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ErrInvalidURL
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidURL, err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return "", fmt.Errorf("%w: scheme %q is not supported", ErrInvalidURL, u.Scheme)
	}
	if u.User != nil {
		return "", fmt.Errorf("%w: credentials are not allowed", ErrInvalidURL)
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	for _, suffix := range []string{"youtube.com", "youtu.be", "twitch.tv"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return u.String(), nil
		}
	}
	return "", fmt.Errorf("%w: host %q", ErrInvalidURL, host)
}

// normalizeRange validates and returns the requested window.
func normalizeRange(start, end float64) (float64, float64, error) {
	if math.IsNaN(start) || math.IsNaN(end) || math.IsInf(start, 0) || math.IsInf(end, 0) {
		return 0, 0, fmt.Errorf("%w: positions must be finite", ErrInvalidRange)
	}
	if start < 0 {
		return 0, 0, fmt.Errorf("%w: start %.3f is negative", ErrInvalidRange, start)
	}
	if end <= start {
		return 0, 0, fmt.Errorf("%w: end %.3f must be greater than start %.3f", ErrInvalidRange, end, start)
	}
	if end-start > MaxRangeSeconds {
		return 0, 0, fmt.Errorf("%w: %.0fs requested (limit %ds)", ErrRangeTooLong, end-start, MaxRangeSeconds)
	}
	return start, end, nil
}

// normalizeFPS defaults, validates and caps the sampling rate.
func normalizeFPS(fps float64) (float64, error) {
	if math.IsNaN(fps) || math.IsInf(fps, 0) || fps <= 0 {
		return DefaultFPS, nil
	}
	if fps < MinFPS {
		return 0, fmt.Errorf("%w: %g fps requested (minimum %d)", ErrFPSBelowMinimum, fps, MinFPS)
	}
	if fps > MaxFPS {
		return MaxFPS, nil
	}
	return fps, nil
}

// fitFPS lowers fps to a whole rate that keeps durationSeconds within
// MaxFrames. The lowered rate is floored: the frame count must hold at every
// point of the window, and a whole rate keeps the sample clock exact.
func fitFPS(fps, durationSeconds float64) (float64, bool, error) {
	if math.IsNaN(durationSeconds) || math.IsInf(durationSeconds, 0) || durationSeconds <= 0 {
		return fps, false, nil
	}
	budget := float64(MaxFrames) / durationSeconds
	if fps <= budget {
		return fps, false, nil
	}
	whole := math.Floor(budget)
	if whole < MinFPS {
		return 0, false, fmt.Errorf(
			"%w: %.0fs at %g fps needs more than %d frames even at %d fps; shorten the range",
			ErrTooManyFrames, durationSeconds, fps, MaxFrames, MinFPS)
	}
	return whole, true, nil
}

// frameBudgetWarning explains an automatic rate reduction.
func frameBudgetWarning(requested, effective, durationSeconds float64) string {
	return fmt.Sprintf(
		"the %.0fs range at %g fps would need %d frames (limit %d); sampling at %g fps instead",
		durationSeconds, requested, int(math.Ceil(durationSeconds*requested)), MaxFrames, effective)
}

// normalizeFormat accepts an empty format (JPEG) plus jpg/jpeg/png; an unknown
// value is an error because a typo would write the wrong format.
func normalizeFormat(f Format) (Format, error) {
	switch strings.ToLower(strings.TrimSpace(string(f))) {
	case "", string(FormatJPEG), "jpeg":
		return FormatJPEG, nil
	case string(FormatPNG):
		return FormatPNG, nil
	default:
		return "", fmt.Errorf("vod: unsupported frame format %q (use jpg or png)", f)
	}
}

// reportProgress clamps a fraction and drops non-finite values so a misbehaving
// child cannot paint 250 % in the UI.
func reportProgress(fn ProgressFunc, stage Stage, fraction float64) {
	if fn == nil || math.IsNaN(fraction) || math.IsInf(fraction, 0) {
		return
	}
	if fraction < 0 {
		fraction = 0
	} else if fraction > 1 {
		fraction = 1
	}
	fn(stage, fraction)
}

// withTail appends the child's output tail to an error message when there is
// one.
func withTail(msg, tail string) string {
	if tail == "" {
		return msg
	}
	return msg + " (" + tail + ")"
}

// framePattern returns ffmpeg's output pattern for the format.
func framePattern(format Format) string {
	return "frame_%06d." + format.extension()
}

// isFrameName reports whether name is one of the frames this package writes.
func isFrameName(name string, format Format) bool {
	return strings.HasPrefix(name, "frame_") && strings.HasSuffix(name, "."+format.extension())
}

// removeFrames deletes frame_*.<ext> from dir. It is safe when dir does not
// exist.
func removeFrames(dir string, format Format) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("vod: read output directory: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !isFrameName(entry.Name(), format) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("vod: remove frame %s: %w", entry.Name(), err)
		}
	}
	return nil
}
