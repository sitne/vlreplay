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
// MaxFrames and MaxOutputBytes are the contract the ingest UI can budget
// against; exceeding one is a classified error and leaves no partial output
// behind.
//
// The package only touches the network in EnsureTools, and only to install a
// build whose SHA-256 matches a compiled-in pin. An empty pin fails closed: an
// unverifiable tool is never downloaded.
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

// Limits and defaults for one extraction. They are constants rather than
// options because the first v2t-free ingest step should not let a caller spend
// a host's disk and a VOD host's bandwidth silently; a future change needs a
// review and a bump here.
const (
	// MaxRangeSeconds caps one extraction window (75 minutes). One VALORANT
	// map lasts 45–60 minutes with tech pauses and overtime, so a window
	// inferred from a VLR match must be able to cover a whole map.
	MaxRangeSeconds = 75 * 60
	// MaxFrames caps the frames one extraction may produce (6000). It is
	// independent of MaxRangeSeconds and is applied to the product of the
	// window and the fps: 75 minutes at 5 fps is 22500 frames, so such a
	// request passes the range check but fails the frame check with
	// ErrTooManyFrames. A full window therefore only fits at a low fps (1 fps
	// is 4500 frames); shortening the range or lowering the fps is the fix.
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
	// URL. Only those hosts are accepted: yt-dlp would happily read file:// and
	// arbitrary sites, and the URL arrives from untrusted match metadata.
	ErrInvalidURL = errors.New("vod: VOD URL must be a YouTube or Twitch http(s) URL")
	// ErrInvalidRange reports a negative, empty, or non-finite range.
	ErrInvalidRange = errors.New("vod: invalid time range")
	// ErrRangeTooLong reports a range longer than MaxRangeSeconds.
	ErrRangeTooLong = errors.New("vod: range is longer than 75 minutes")
	// ErrTooManyFrames reports a request or an output that exceeds MaxFrames.
	ErrTooManyFrames = errors.New("vod: frame budget exceeded")
	// ErrOutputTooLarge reports output frames totalling more than MaxOutputBytes.
	ErrOutputTooLarge = errors.New("vod: output size budget exceeded")
	// ErrToolNotFound reports that yt-dlp or ffmpeg was neither resolved by
	// EnsureTools nor passed in.
	ErrToolNotFound = errors.New("vod: external tool not found")
	// ErrPinMissing reports that a tool has no compiled-in SHA-256 pin, so
	// EnsureTools refuses to download it.
	ErrPinMissing = errors.New("vod: tool SHA-256 pin is not configured")
	// ErrChecksumMismatch reports that a downloaded or installed tool does not
	// match its pinned hash.
	ErrChecksumMismatch = errors.New("vod: SHA-256 mismatch")
	// ErrNoFrames reports that ffmpeg exited successfully without producing a
	// single frame (a range past the end of the VOD, for example).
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

// ProgressFunc observes one extraction. stage is StageDownload or
// StageConvert and fraction is the progress of that stage in [0, 1]. It is
// called during ExtractFrames, including from the goroutine that scans the
// child's output, so it must not block or call back into the pipeline.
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
	// negative/NaN value) means DefaultFPS.
	FPS float64
	// OutDir receives frame_000001.<ext> …. Files already matching that
	// pattern are removed first, so point OutDir at a directory dedicated to
	// this extraction; it is created when missing.
	OutDir string
	// Format selects JPEG (zero value) or PNG.
	Format Format
	// Tools are the programs resolved by EnsureTools. ExtractFrames never
	// guesses paths.
	Tools Tools
	// Progress is optional.
	Progress ProgressFunc
	// ToolStderr, when non-nil, receives the complete stderr of yt-dlp and
	// ffmpeg, each introduced by a "--- <tool> stderr ---" header line. It is
	// a diagnostics hook for callers that must show the child's own words when
	// an extraction fails; the classified error still carries the tail it
	// always did. Writes happen from the process-copy goroutines, so an
	// implementation must be safe for concurrent use.
	ToolStderr io.Writer
	// Warn, when non-nil, receives recoverable notes about the run before the
	// tools start, currently the long-extraction warning for a download budget
	// over one hour. It is called once, on the goroutine that called
	// ExtractFrames; a caller that keeps the note must be safe for concurrent
	// use.
	Warn func(string)

	// Test seams. Production always uses execRunner and the default stage
	// timeouts; tests drive the pipeline through a fake runner because CI has
	// neither a VOD nor network access. downloadTimeout overrides the
	// range-proportional budget downloadTimeoutFor computes from the download
	// bytes and the keyframe re-encode, whichever is larger.
	runner          runner
	downloadTimeout time.Duration
	convertTimeout  time.Duration
}

// ExtractFrames downloads just the requested range with yt-dlp and samples it
// into numbered frames with ffmpeg.
//
// On success the staging download is removed and the frames are left in
// OutDir. On failure nothing is left behind: the staging directory and any
// frames the run produced are removed, so a retry cannot mix with a partial
// run.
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
	fps := normalizeFPS(opts.FPS)
	format, err := normalizeFormat(opts.Format)
	if err != nil {
		return nil, err
	}
	// Reject an impossible frame budget before touching the disk or the
	// network; the number the caller asked for is the number we explain.
	if frames := int(math.Ceil((end - start) * fps)); frames > MaxFrames {
		return nil, fmt.Errorf(
			"%w: %.0fs at %g fps is %d frames (limit %d); shorten the range or lower the fps",
			ErrTooManyFrames, end-start, fps, frames, MaxFrames)
	}
	if strings.TrimSpace(opts.OutDir) == "" {
		return nil, errors.New("vod: output directory is empty")
	}
	if opts.Tools.YTDLP == "" || opts.Tools.FFmpeg == "" {
		return nil, fmt.Errorf("%w: resolve yt-dlp and ffmpeg with EnsureTools first (got yt-dlp=%q, ffmpeg=%q)",
			ErrToolNotFound, opts.Tools.YTDLP, opts.Tools.FFmpeg)
	}

	// The budget is known before the first byte is fetched; say so while the
	// operator is still waiting for the download to start rather than after
	// the run has been silent for an hour.
	downloadTimeout := stageTimeout(opts.downloadTimeout, downloadTimeoutFor(start, end))
	if opts.Warn != nil && downloadTimeout > longDownloadBudget {
		opts.Warn(longDownloadWarning(end-start, downloadTimeout))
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
	p := &pipeline{
		run:             run,
		tools:           opts.Tools,
		progress:        opts.Progress,
		toolStderr:      opts.ToolStderr,
		outDir:          outDir,
		tmpDir:          tmpDir,
		start:           start,
		end:             end,
		fps:             fps,
		format:          format,
		downloadTimeout: downloadTimeout,
		convertTimeout:  stageTimeout(opts.convertTimeout, defaultConvertTimeout),
	}

	source, err := p.fetch(ctx, target)
	if err != nil {
		return nil, err
	}
	files, total, err := p.convert(ctx, source)
	if err != nil {
		return nil, err
	}

	published = true
	return &Result{Dir: outDir, Files: files, Frames: len(files), Bytes: total}, nil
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

// normalizeFPS clamps the sampling rate into the supported range.
func normalizeFPS(fps float64) float64 {
	if math.IsNaN(fps) || math.IsInf(fps, 0) || fps <= 0 {
		return DefaultFPS
	}
	if fps < MinFPS {
		return MinFPS
	}
	if fps > MaxFPS {
		return MaxFPS
	}
	return fps
}

// normalizeFormat accepts an empty format (JPEG) plus jpg/jpeg/png. An unknown
// value is an error rather than a silent fallback: a typo would otherwise
// produce a directory of frames in the wrong format.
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
