package vod

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"
)

// codecProbeTimeout bounds the metadata probe. It reads the extractor's format
// list and no media, so a minute is already a dead connection; waiting longer
// only delays the fallback to a GPU re-encode.
const codecProbeTimeout = time.Minute

// sourceCodec is the video codec of the stream yt-dlp selects. Auto's first
// strategy depends on it because a stream copy serializes the download and the
// frame decode, while a re-encode runs both in the same yt-dlp pass: the copy
// is only the cheaper cut when decoding the source is cheap too.
type sourceCodec string

const (
	// codecUnknown is an unprobed source or one whose probe reported nothing
	// usable. Auto treats it like a slow codec rather than gamble on the
	// serialized decode a copy would impose.
	codecUnknown sourceCodec = "unknown"
	// codecH264 is the one family whose decoder keeps up after the download,
	// so a copy makes the whole cut with no re-encode and still finishes first.
	codecH264 sourceCodec = "h264"
	// codecAV1 and codecHEVC are decoded in software frame by frame; under a
	// copy that decode cannot begin until the download ends.
	codecAV1  sourceCodec = "av1"
	codecHEVC sourceCodec = "hevc"
)

// copyCheap reports whether a copy's serialized decode beats an overlapped
// re-encode for this codec. Any codec the probe cannot name is assumed slow:
// guessing wrong here costs the whole extraction, while a misplaced re-encode
// only costs a GPU pass the machine may already have.
func (c sourceCodec) copyCheap() bool { return c == codecH264 }

// planAttempts resolves the strategy chain for one extraction and returns it
// with the reason diagnostics record. A codec probe failure narrows auto to
// the GPU-first chain instead of failing the run; a cancelled context does
// fail it, because the caller asked to stop rather than to try another cut.
func (p *pipeline) planAttempts(ctx context.Context, encoder Encoder, target string, probe func(context.Context, string) (sourceCodec, error)) ([]Encoder, string, error) {
	if encoder != EncoderAuto {
		attempts, _ := encoder.attempts(codecUnknown, nil)
		return attempts, "", nil
	}
	if probe == nil {
		probe = p.probeSourceCodec
	}
	codec, probeErr := probe(ctx, target)
	if probeErr != nil && ctx.Err() != nil {
		return nil, "", probeErr
	}
	attempts, selection := encoder.attempts(codec, probeErr)
	return attempts, selection, nil
}

// probeSourceCodec asks yt-dlp which video codec it would download for this
// range.
//
// The extractor's format metadata is the only codec answer that exists before
// the section is on disk: a VOD page URL is not a media stream, so ffprobe and
// ffmpeg cannot open it, and the CDN URL behind it needs the headers and tokens
// yt-dlp keeps to itself. The value describes the format yt-dlp is about to
// hand the downloader, so it is what a probe of the finished section reports.
func (p *pipeline) probeSourceCodec(ctx context.Context, target string) (sourceCodec, error) {
	cctx, cancel := context.WithTimeout(ctx, codecProbeTimeout)
	defer cancel()

	tail := newTailBuffer(maxChildTail)
	stderr := io.Writer(tail)
	if p.toolStderr != nil {
		fmt.Fprintln(p.toolStderr, "--- yt-dlp codec probe stderr ---")
		stderr = io.MultiWriter(tail, p.toolStderr)
	}
	stdout := newTailBuffer(maxChildTail)
	if err := p.run.Run(cctx, p.tools.YTDLP, p.codecProbeArgs(target), stdout, stderr); err != nil {
		return codecUnknown, commandError("yt-dlp", err, ctx.Err(), cctx.Err(), codecProbeTimeout, tail.String())
	}
	codec, err := parseSourceCodec(firstLine(stdout.String()))
	if err != nil {
		return codecUnknown, fmt.Errorf("vod: codec probe: %w%s", err, tailSuffix(tail.String()))
	}
	return codec, nil
}

// codecProbeArgs asks for the codec of the format this pipeline would download.
// yt-dlp simulates the download for --print, so the probe costs one extractor
// pass and no media.
func (p *pipeline) codecProbeArgs(target string) []string {
	return []string{
		"--no-playlist",
		"--simulate",
		"--print", "%(vcodec)s",
		"-f", downloadFormat,
		// The URL comes from match metadata; "--" keeps a value that starts
		// with "-" from being parsed as an option.
		"--", target,
	}
}

// parseSourceCodec maps yt-dlp's codec string to the decision class. yt-dlp
// reports the RFC 6381 form ("av01.0.09M.08", "avc1.640033"), so the prefix
// carries the family; anything else keeps its own name for diagnostics and is
// treated as slow.
func parseSourceCodec(raw string) (sourceCodec, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case value == "", value == "none":
		return codecUnknown, fmt.Errorf("yt-dlp reported no video codec (%q)", raw)
	case strings.HasPrefix(value, "avc1"), value == "h264":
		return codecH264, nil
	case strings.HasPrefix(value, "av01"), value == "av1":
		return codecAV1, nil
	case strings.HasPrefix(value, "hev1"), strings.HasPrefix(value, "hvc1"), value == "hevc":
		return codecHEVC, nil
	default:
		return sourceCodec(value), nil
	}
}

// firstLine returns the first non-empty line of a child's output.
func firstLine(output string) string {
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// autoPlan returns auto's attempt chain and the one-line reason diagnostics
// record for it. A source whose copy cannot cut cheaply -- AV1, HEVC, an
// unnamed codec or a failed probe -- starts with the GPU re-encode, whose pass
// overlaps the download with the decode. Only H.264 starts with the copy: its
// decoder keeps up after the download and no encode is needed at all.
func autoPlan(codec sourceCodec, probeErr error) ([]Encoder, string) {
	if probeErr != nil {
		return []Encoder{EncoderNVENC, EncoderCPU, EncoderCopy}, "source unknown: the codec probe failed"
	}
	if codec.copyCheap() {
		return []Encoder{EncoderCopy, EncoderNVENC, EncoderCPU}, "source=h264: copy is cheaper than a re-encode"
	}
	return []Encoder{EncoderNVENC, EncoderCPU, EncoderCopy},
		fmt.Sprintf("source=%s: copy would serialize the decode", codec)
}
