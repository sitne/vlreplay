package vod

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// Encoder is how the requested section is cut out of the VOD. Its values are
// the accepted VLREPLAY_VOD_ENCODER settings.
type Encoder string

const (
	// EncoderAuto probes the source codec and tries the cuts that suit it: a
	// GPU re-encode overlaps the download for every codec, while a stream copy
	// is only cheap for H.264, whose decoder keeps up after the download.
	EncoderAuto Encoder = "auto"
	// EncoderCopy downloads the section with ffmpeg's stream copy: no frame is
	// re-encoded, and the cut can only land on a keyframe.
	EncoderCopy Encoder = "copy"
	// EncoderNVENC re-encodes the section with the GPU during the download, so
	// the cut is exact at a fraction of libx264's cost.
	EncoderNVENC Encoder = "nvenc"
	// EncoderCPU re-encodes the section with libx264, the only strategy that
	// needs no GPU at all.
	EncoderCPU Encoder = "cpu"

	// EncoderEnv selects the strategy. Unset, empty or "auto" means auto.
	EncoderEnv = "VLREPLAY_VOD_ENCODER"

	// nvencArgs reaches yt-dlp's ffmpeg download as its output options, so the
	// section is cut and encoded in the pass that downloads it. -an drops the
	// audio the frame sampler never reads.
	nvencArgs = "ffmpeg_o:-c:v h264_nvenc -preset p4 -tune hq -b:v 6M -an"
	// copyArgs keeps that single pass a stream copy and drops the audio.
	copyArgs = "ffmpeg_o:-an"
)

// ErrInvalidEncoder reports an unknown VLREPLAY_VOD_ENCODER value: the
// environment is where the operator states the intent, so a typo must fail
// rather than silently pick a strategy nobody asked for.
var ErrInvalidEncoder = errors.New("vod: invalid VOD encoder strategy")

// ResolveEncoder reads the configured strategy from the environment.
func ResolveEncoder() (Encoder, error) {
	return ParseEncoder(os.Getenv(EncoderEnv))
}

// resolveExtractionEncoder applies the caller's pin, or the environment when the
// caller left the strategy unset. A pin wins: a caller that named a strategy is
// stating what this run may spend, and the environment is only the default.
func resolveExtractionEncoder(pinned Encoder) (Encoder, error) {
	if strings.TrimSpace(string(pinned)) == "" {
		return ResolveEncoder()
	}
	return ParseEncoder(string(pinned))
}

// ParseEncoder validates one strategy value; the empty string means auto.
func ParseEncoder(raw string) (Encoder, error) {
	switch encoder := Encoder(strings.ToLower(strings.TrimSpace(raw))); encoder {
	case "", EncoderAuto:
		return EncoderAuto, nil
	case EncoderCopy, EncoderNVENC, EncoderCPU:
		return encoder, nil
	default:
		return "", fmt.Errorf("%w: %q (use auto, copy, nvenc or cpu)", ErrInvalidEncoder, raw)
	}
}

// cutArgs returns the yt-dlp flags that decide how the section is cut. Only the
// cpu strategy asks yt-dlp to force keyframes, because that is the flag that
// re-encodes the whole section with libx264; the two faster ones hand the cut to
// ffmpeg through --downloader-args so the download and the cut stay one pass.
func (e Encoder) cutArgs() []string {
	switch e {
	case EncoderCPU:
		return []string{"--force-keyframes-at-cuts"}
	case EncoderNVENC:
		return []string{"--downloader-args", nvencArgs}
	case EncoderCopy:
		return []string{"--downloader-args", copyArgs}
	default:
		return nil
	}
}

// attempts returns the strategies to run and auto's reason for the first. A
// pinned strategy runs alone: asking for copy must not yield a re-encode.
func (e Encoder) attempts(codec sourceCodec, probeErr error) ([]Encoder, string) {
	if e != EncoderAuto {
		return []Encoder{e}, ""
	}
	return autoPlan(codec, probeErr)
}

// fallbackAllowed reports whether the next strategy may retry. A failed child
// is worth another strategy because the cut is the only step that differs; a
// cancellation, a stage timeout and a classified output breach are not, because
// the retry would spend the same budget on the same limit.
func fallbackAllowed(err error) bool {
	switch {
	case err == nil,
		errors.Is(err, context.Canceled),
		errors.Is(err, context.DeadlineExceeded):
		return false
	}
	return !errors.Is(err, ErrNoFrames) &&
		!errors.Is(err, ErrTooManyFrames) &&
		!errors.Is(err, ErrOutputTooLarge)
}

// downgradeNote explains a fallback in the run's warnings. The child's reason
// is kept because the next strategy starts from scratch and the operator needs
// to know what the cheap one died of.
func downgradeNote(failed, next Encoder, err error) string {
	return fmt.Sprintf("the %s cut failed (%s); falling back to %s", failed, shortCause(err), next)
}

// shortCause renders a child failure on one line of a warning.
func shortCause(err error) string {
	message := strings.Join(strings.Fields(err.Error()), " ")
	if len(message) > 200 {
		message = message[:197] + "..."
	}
	return message
}

// exhaustedError keeps the last failure matchable while naming the strategies
// already discarded, so a total failure explains the whole chain.
func exhaustedError(last error, tried []Encoder) error {
	if len(tried) < 2 {
		return last
	}
	names := make([]string, 0, len(tried)-1)
	for _, encoder := range tried[:len(tried)-1] {
		names = append(names, string(encoder))
	}
	return fmt.Errorf("%w (after %s also failed)", last, strings.Join(names, " and "))
}

// runSummary is the diagnostics line for a finished extraction: the strategy
// that won, auto's reason, where the frames start on the VOD clock and what the
// run cost -- the numbers a slow or shifted extraction is diagnosed from.
func runSummary(result *Result, requestedStartSec float64, selection string) string {
	encoder := string(result.Encoder)
	if selection != "" {
		encoder += " (" + selection + ")"
	}
	return fmt.Sprintf("encoder=%s actual-start=%.3fs start-offset=%+.3fs elapsed=%s",
		encoder, result.ActualStartSec, result.ActualStartSec-requestedStartSec,
		result.Elapsed.Round(time.Millisecond))
}
