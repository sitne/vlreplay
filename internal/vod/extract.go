package vod

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// minDownloadTimeout and maxDownloadTimeout bound yt-dlp for one section.
	// A section still downloading after the cap is not going to finish in a
	// session, while the floor still covers the handshake, the keyframe cut and
	// the merge of a short section. The 75-minute range limit is budgeted at
	// 121 minutes (75 × 1.6 + 60s), so the cap must stay above that with room
	// for a host slower than the development machine; 150 minutes does, and
	// still stops a download that is never going to finish.
	minDownloadTimeout = 10 * time.Minute
	maxDownloadTimeout = 150 * time.Minute

	// longDownloadBudget is when an extraction is long enough to warn about
	// before it starts: a cpu cut spends over an hour re-encoding the
	// keyframes, and an operator who expected a short run must not mistake
	// that for a hang.
	longDownloadBudget = 60 * time.Minute

	// downloadBytesPerSecond is the measured yt-dlp throughput when a section
	// is fetched from a VOD host (about 0.9 MB/s on the development machine).
	downloadBytesPerSecond = 900 * 1000
	// sectionBytesPerSecond is the assumed size of one second of the section:
	// 1080p mp4 video, about 4 Mbit/s.
	sectionBytesPerSecond = 500 * 1000

	// reencodeBudgetFactor and reencodeBudgetOverhead model the extra step a
	// cpu cut takes: yt-dlp re-encodes the whole section with libx264 so the
	// cut lands on a keyframe. The measured progress is about 1.3 media seconds
	// per wall second, so 1.6 is about twice the inverse and the minute covers
	// the handshake, the merge and the keyframe seek.
	reencodeBudgetFactor   = 1.6
	reencodeBudgetOverhead = 60 * time.Second

	minConvertTimeout = 10 * time.Minute
	maxConvertTimeout = 60 * time.Minute
	convertOverhead   = 2 * time.Minute

	// maxChildTail bounds the child output kept for error messages.
	maxChildTail = 8 << 10

	// downloadFormat selects a video-only H.264 stream: every strategy drops
	// the audio, and only H.264 keeps the copy cut cheap. https/mp4_dash at
	// 30 fps is enough for the sampler; later arms fall back to any VOD.
	downloadFormat = "bestvideo[vcodec^=avc1][height<=1080][fps<=30][protocol^=http][ext=mp4]/" +
		"bestvideo[vcodec^=avc1][height<=1080][fps<=30][ext=mp4]/" +
		"bestvideo[vcodec^=avc1][height<=1080][protocol^=http][ext=mp4]/" +
		"bestvideo[vcodec^=avc1][height<=1080][ext=mp4]/" +
		"bestvideo[vcodec^=avc1][height<=1080]/" +
		"bestvideo[ext=mp4][height<=1080]/best[height<=1080]"

	// sourceStem names the downloaded section inside the staging directory.
	sourceStem = "source"
)

// downloadTimeoutFor budgets yt-dlp for one section from its length. Two costs
// are modelled and the larger wins: the bytes on the wire (a section of N
// seconds holds N × sectionBytesPerSecond, fetched at downloadBytesPerSecond)
// and the libx264 re-encode --force-keyframes-at-cuts adds (N ×
// reencodeBudgetFactor + reencodeBudgetOverhead). The result is clamped to
// [minDownloadTimeout, maxDownloadTimeout]. A fixed ten-minute budget cut long
// maps off mid-download; a byte-only budget cut them off mid-re-encode, because
// the re-encode is slower than the wire and was not modelled at all.
func downloadTimeoutFor(startSec, endSec float64) time.Duration {
	seconds := endSec - startSec
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 {
		return minDownloadTimeout
	}
	downloadSeconds := seconds * float64(sectionBytesPerSecond) / float64(downloadBytesPerSecond)
	encodeSeconds := seconds*reencodeBudgetFactor + reencodeBudgetOverhead.Seconds()
	estimated := math.Max(downloadSeconds, encodeSeconds)
	switch {
	case estimated <= minDownloadTimeout.Seconds():
		return minDownloadTimeout
	case estimated >= maxDownloadTimeout.Seconds():
		return maxDownloadTimeout
	}
	// A timeout needs no sub-second precision; rounding keeps the number the
	// operator sees in the failure message and the tests exact.
	return time.Duration(math.Round(estimated * float64(time.Second)))
}

func convertTimeoutFor(startSec, endSec float64) time.Duration {
	seconds := endSec - startSec
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 {
		return minConvertTimeout
	}
	estimated := seconds + convertOverhead.Seconds()
	switch {
	case estimated <= minConvertTimeout.Seconds():
		return minConvertTimeout
	case estimated >= maxConvertTimeout.Seconds():
		return maxConvertTimeout
	}
	return time.Duration(math.Round(estimated * float64(time.Second)))
}

// DownloadBudgetWarning returns the note shown when the yt-dlp budget for a
// range exceeds an hour, or "" when the range is short enough to run quietly.
// ExtractFrames reports the same note through ExtractOptions.Warn; exporting it
// lets a caller that already knows the range (the CLI) print the warning before
// the run starts waiting.
func DownloadBudgetWarning(startSec, endSec float64) string {
	budget := downloadTimeoutFor(startSec, endSec)
	if budget <= longDownloadBudget {
		return ""
	}
	return longDownloadWarning(endSec-startSec, budget)
}

// longDownloadWarning formats the note for a budget over longDownloadBudget. The
// budget is the worst case, so the note names the slow branch.
func longDownloadWarning(seconds float64, budget time.Duration) string {
	return fmt.Sprintf(
		"this %.0f-minute extraction is budgeted for up to %s of yt-dlp work; a cpu cut re-encodes the section, so expect a long run if the fast cuts are unavailable",
		seconds/60, formatDownloadBudget(budget))
}

// formatDownloadBudget renders a budget in whole minutes, as hours and minutes
// once it passes an hour.
func formatDownloadBudget(d time.Duration) string {
	minutes := int((d + 30*time.Second) / time.Minute)
	if minutes < 60 {
		return fmt.Sprintf("%dm", minutes)
	}
	return fmt.Sprintf("%dh%dm", minutes/60, minutes%60)
}

// downloadPercentRe matches yt-dlp's --newline progress lines.
var downloadPercentRe = regexp.MustCompile(`^\[download\]\s+(\d+(?:\.\d+)?)%`)
var ffmpegTimeRe = regexp.MustCompile(`\btime=(\d+):(\d{2}):(\d{2}(?:\.\d+)?)`)

// pipeline carries one extraction through its two stages. Each attempt of an
// auto run gets its own value, so a failed strategy cannot leak into the next.
type pipeline struct {
	run        runner
	tools      Tools
	progress   ProgressFunc
	toolStderr io.Writer
	warn       func(string)

	outDir          string
	tmpDir          string
	start           float64
	end             float64
	fps             float64
	format          Format
	encoder         Encoder
	selection       string
	actualStart     float64
	warnings        []string
	downloadTimeout time.Duration
	convertTimeout  time.Duration
}

// stageTimeout returns d, or fallback when d is unset.
func stageTimeout(d, fallback time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return fallback
}

// fetch downloads just the requested section with yt-dlp and returns the local
// media file in the staging directory.
func (p *pipeline) fetch(ctx context.Context, target string) (string, error) {
	dctx, cancel := context.WithTimeout(ctx, p.downloadTimeout)
	defer cancel()

	tail := newTailBuffer(maxChildTail)
	reader, writer := io.Pipe()
	scanned := make(chan struct{})
	go func() {
		defer close(scanned)
		scanLines(reader, func(line string) {
			_, _ = tail.Write([]byte(line + "\n"))
			if m := downloadPercentRe.FindStringSubmatch(line); m != nil {
				if pct, err := strconv.ParseFloat(m[1], 64); err == nil {
					reportProgress(p.progress, StageDownload, pct/100)
				}
			} else if sec, ok := parseFFmpegTimeSeconds(line); ok {
				if span := p.end - p.start; span > 0 {
					reportProgress(p.progress, StageDownload, sec/span)
				}
			}
		})
	}()

	// yt-dlp prints progress to stdout and warnings to stderr; both feed the
	// same tail so an error message keeps whichever explained the failure. The
	// diagnostics writer also gets stderr, but never stdout, so a log that
	// says "stderr" contains only stderr.
	stderr := io.Writer(writer)
	if p.toolStderr != nil {
		fmt.Fprintln(p.toolStderr, "--- yt-dlp stderr ---")
		stderr = io.MultiWriter(writer, p.toolStderr)
	}
	err := p.run.Run(dctx, p.tools.YTDLP, p.downloadArgs(target), writer, stderr)
	_ = writer.Close()
	<-scanned
	if err != nil {
		return "", commandError("yt-dlp", err, ctx.Err(), dctx.Err(), p.downloadTimeout, tail.String())
	}

	source, err := findSource(p.tmpDir)
	if err != nil {
		return "", fmt.Errorf("vod: yt-dlp left no media behind: %w%s", err, tailSuffix(tail.String()))
	}
	reportProgress(p.progress, StageDownload, 1)
	return source, nil
}

// downloadArgs builds the yt-dlp command. yt-dlp fetches the section itself
// instead of handing ffmpeg a direct link: the CDN URLs from `-g` need headers
// yt-dlp knows about and expire quickly, and a section download keeps the whole
// pipeline to one network client.
func (p *pipeline) downloadArgs(target string) []string {
	args := []string{
		"--no-playlist",
		"--newline",
		"--no-part",
		"-f", downloadFormat,
		"--merge-output-format", "mp4",
		"--download-sections", fmt.Sprintf("*%s-%s", formatSeconds(p.start), formatSeconds(p.end)),
	}
	args = append(args, p.encoder.cutArgs()...)
	// Let yt-dlp's own cut/merge use the same ffmpeg this pipeline resolves
	// when that binary lives in a directory (a plain PATH name has none).
	if dir := filepath.Dir(p.tools.FFmpeg); dir != "" && dir != "." {
		args = append(args, "--ffmpeg-location", dir)
	}
	args = append(args,
		"-o", filepath.Join(p.tmpDir, sourceStem+".%(ext)s"),
		// The URL comes from match metadata; "--" keeps a value that starts
		// with "-" from being parsed as an option.
		"--", target,
	)
	return args
}

// convert samples the downloaded section into numbered frames.
func (p *pipeline) convert(ctx context.Context, source string) ([]string, int64, error) {
	cctx, cancel := context.WithTimeout(ctx, p.convertTimeout)
	defer cancel()

	tail := newTailBuffer(maxChildTail)
	reader, writer := io.Pipe()
	scanned := make(chan struct{})
	duration := p.end - p.sampleStart()
	go func() {
		defer close(scanned)
		scanLines(reader, func(line string) {
			if us, ok := progressMicroseconds(line); ok && duration > 0 {
				reportProgress(p.progress, StageConvert, float64(us)/1e6/duration)
			}
		})
	}()

	reportProgress(p.progress, StageConvert, 0)
	stderr := io.Writer(tail)
	if p.toolStderr != nil {
		fmt.Fprintln(p.toolStderr, "--- ffmpeg stderr ---")
		stderr = io.MultiWriter(tail, p.toolStderr)
	}
	hwaccel := ffmpegHWAccel()
	err := p.run.Run(cctx, p.tools.FFmpeg, p.convertArgsWithHWAccel(source, hwaccel), writer, stderr)
	_ = writer.Close()
	<-scanned
	if err != nil && hwaccel != "" && shouldFallbackSoftwareDecode(err, tail.String()) {
		p.note("ffmpeg hwaccel (%s) failed; retrying with software decode", hwaccel)
		tail = newTailBuffer(maxChildTail)
		stderr = io.Writer(tail)
		if p.toolStderr != nil {
			fmt.Fprintln(p.toolStderr, "--- ffmpeg stderr (software fallback) ---")
			stderr = io.MultiWriter(tail, p.toolStderr)
		}
		r2, w2 := io.Pipe()
		scanned2 := make(chan struct{})
		go func() {
			defer close(scanned2)
			scanLines(r2, func(line string) {
				if us, ok := progressMicroseconds(line); ok && duration > 0 {
					reportProgress(p.progress, StageConvert, float64(us)/1e6/duration)
				}
			})
		}()
		err = p.run.Run(cctx, p.tools.FFmpeg, p.convertArgsWithHWAccel(source, ""), w2, stderr)
		_ = w2.Close()
		<-scanned2
	}
	if err != nil {
		return nil, 0, commandError("ffmpeg", err, ctx.Err(), cctx.Err(), p.convertTimeout, tail.String())
	}

	files, total, err := collectFrames(p.outDir, p.format)
	if err != nil {
		return nil, 0, err
	}
	if len(files) == 0 {
		return nil, 0, fmt.Errorf("%w: %.0f–%.0fs produced no frames%s", ErrNoFrames, p.start, p.end, tailSuffix(tail.String()))
	}
	// The pre-check above bounds the request; these bound what ffmpeg actually
	// wrote (a filter or an ffmpeg version can still overshoot by a frame). A
	// copy is allowed the frames its pre-roll spans: the strategy cannot fail
	// a budget it was never asked to respect.
	if limit := MaxFrames + p.preRollFrames(); len(files) > limit {
		return nil, 0, fmt.Errorf("%w: ffmpeg wrote %d frames (limit %d)", ErrTooManyFrames, len(files), limit)
	}
	if total > MaxOutputBytes {
		return nil, 0, fmt.Errorf("%w: frames total %d bytes (limit %d)", ErrOutputTooLarge, total, MaxOutputBytes)
	}
	reportProgress(p.progress, StageConvert, 1)
	return files, total, nil
}

// convertArgs builds the ffmpeg command.
//
// The downloaded section starts at the file's first frame, which for a stream
// copy is the keyframe before the requested start. The sampler therefore reads
// the whole file: the extra leading frames sit on the VOD clock below the
// requested start, and the caller's frame clock (see Result.ActualStartSec)
// says where frame one really is. -t (not -to) bounds the output duration, whose
// semantics do not depend on how the file was cut.
//
// -frames:v MaxFrames+1 is a hard ceiling: ffmpeg stops one frame past the
// budget, so a runaway filter cannot fill the disk before the post-check.
func ffmpegHWAccel() string {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("VLREPLAY_HWACCEL")))
	switch v {
	case "":
		return "auto"
	case "none", "off", "0", "false":
		return ""
	default:
		return v
	}
}

func shouldFallbackSoftwareDecode(err error, stderrTail string) bool {
	if err == nil {
		return false
	}
	combined := strings.ToLower(err.Error() + "\n" + stderrTail)
	for _, pat := range []string{
		"direct3d",
		"d3d11",
		"device creation failed",
		"0xc0000005",
		"3221225477",
		"hwaccel",
		"failed setup for format d3d11",
	} {
		if strings.Contains(combined, pat) {
			return true
		}
	}
	return false
}

func (p *pipeline) convertArgs(source string) []string {
	return p.convertArgsWithHWAccel(source, ffmpegHWAccel())
}

func (p *pipeline) convertArgsWithHWAccel(source, hwaccel string) []string {
	args := []string{
		"-hide_banner",
		"-nostdin",
		"-loglevel", "error",
		"-y",
	}
	if hwaccel != "" {
		args = append(args, "-hwaccel", hwaccel)
	}
	args = append(args,
		"-ss", "0",
		"-t", formatSeconds(p.sampleSpan()),
		"-i", source,
		"-an",
		"-vf", "fps="+formatFPS(p.fps),
		"-start_number", "1",
		"-frames:v", strconv.Itoa(MaxFrames+1+p.preRollFrames()),
		"-progress", "pipe:1",
		"-nostats",
	)
	if p.format == FormatJPEG {
		args = append(args, "-q:v", "2")
	}
	return append(args, filepath.Join(p.outDir, framePattern(p.format)))
}

// findSource picks the media file yt-dlp left in dir. -o fixes the stem, so
// only the extension depends on the chosen streams.
func findSource(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	best := ""
	var bestSize int64
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), sourceStem+".") || strings.HasSuffix(entry.Name(), ".part") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.Size() > bestSize {
			best = filepath.Join(dir, entry.Name())
			bestSize = info.Size()
		}
	}
	if best == "" {
		return "", errors.New("no " + sourceStem + ".* file in the staging directory")
	}
	return best, nil
}

// collectFrames lists the frames in dir in playback order plus their total
// size.
func collectFrames(dir string, format Format) ([]string, int64, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, fmt.Errorf("vod: read output directory: %w", err)
	}
	var files []string
	var total int64
	for _, entry := range entries {
		if entry.IsDir() || !isFrameName(entry.Name(), format) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, 0, fmt.Errorf("vod: stat frame %s: %w", entry.Name(), err)
		}
		files = append(files, filepath.Join(dir, entry.Name()))
		total += info.Size()
	}
	// Zero padded names sort in playback order.
	sort.Strings(files)
	return files, total, nil
}

// commandError classifies a runner failure: cancellation and the stage timeout
// keep their own cause (so callers can test errors.Is), and a real failure
// carries the tail of the child's output.
func commandError(tool string, runErr, parentErr, stageErr error, timeout time.Duration, tail string) error {
	switch {
	case parentErr != nil:
		return fmt.Errorf("vod: %s cancelled: %w", tool, parentErr)
	case errors.Is(stageErr, context.DeadlineExceeded):
		return fmt.Errorf("vod: %s did not finish within %s: %w", tool, timeout, stageErr)
	}
	if tail != "" {
		return fmt.Errorf("vod: %s failed: %s: %w", tool, tail, runErr)
	}
	return fmt.Errorf("vod: %s failed: %w", tool, runErr)
}

// progressMicroseconds reads one ffmpeg -progress line. ffmpeg reports
// out_time_us (and, for historical reasons, out_time_ms) in microseconds.
func progressMicroseconds(line string) (int64, bool) {
	line = strings.TrimSpace(line)
	for _, key := range []string{"out_time_us=", "out_time_ms="} {
		value, ok := strings.CutPrefix(line, key)
		if !ok {
			continue
		}
		us, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil || us < 0 {
			return 0, false
		}
		return us, true
	}
	return 0, false
}

// formatSeconds renders a position for --download-sections and -t, both of
// which accept decimal seconds.
func formatSeconds(sec float64) string {
	return strconv.FormatFloat(sec, 'f', 3, 64)
}

// formatFPS renders the sampling rate for the fps filter.
func formatFPS(fps float64) string {
	return strconv.FormatFloat(fps, 'f', -1, 64)
}

// tailSuffix formats a child output tail for an error message.
func tailSuffix(tail string) string {
	if tail == "" {
		return ""
	}
	return " (" + tail + ")"
}

func parseFFmpegTimeSeconds(line string) (float64, bool) {
	m := ffmpegTimeRe.FindStringSubmatch(line)
	if m == nil {
		return 0, false
	}
	h, err1 := strconv.ParseFloat(m[1], 64)
	min, err2 := strconv.ParseFloat(m[2], 64)
	sec, err3 := strconv.ParseFloat(m[3], 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, false
	}
	return h*3600 + min*60 + sec, true
}
