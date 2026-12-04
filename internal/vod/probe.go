package vod

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"time"
)

const (
	// probeTimeout bounds the start probe, which reads one packet of a local
	// file.
	probeTimeout = time.Minute

	// maxCutRoundingSec bounds how far a stream copy may have started before
	// the requested position. A GOP is a few seconds; a larger difference is
	// not a rounded cut but a timestamp that cannot be trusted as a VOD
	// position.
	maxCutRoundingSec = 10

	// startProbeToleranceSec is how close to the requested position the probe
	// must land before the cut counts as exact. A frame boundary is not a
	// clean number, so a fraction of a second is normal.
	startProbeToleranceSec = 0.5
)

// probePacketRe reads the container timestamp ffmpeg reports for the first
// packet it demuxes.
var probePacketRe = regexp.MustCompile(`demuxer -> .*pkt_pts_time:(-?[0-9]+(?:\.[0-9]+)?)`)

// probeArgs asks ffmpeg where the first packet of the file sits in the
// container's timeline. -debug_ts reports the container timestamp before any
// decode or filter changes it, which is the position the cut landed on.
func (p *pipeline) probeArgs(source string) []string {
	return []string{
		"-hide_banner",
		"-nostdin",
		"-loglevel", "info",
		"-debug_ts",
		"-i", source,
		"-map", "0:v:0",
		"-frames:v", "1",
		"-c", "copy",
		"-f", "null",
		"-",
	}
}

// measureStart returns the VOD position where the downloaded section begins. A
// stream copy can only cut on a keyframe, so the file can start before the
// requested position; the sampler trims that pre-roll and the frame clock has
// to follow the file, not the request.
//
// The default is the requested position: only a measured pre-roll changes it,
// because a failed probe explains nothing and a shifted clock with nothing
// measured behind it is worse than the request.
func (p *pipeline) measureStart(ctx context.Context, source string) float64 {
	cctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	tail := newTailBuffer(maxChildTail)
	stderr := io.Writer(tail)
	if p.toolStderr != nil {
		fmt.Fprintln(p.toolStderr, "--- ffmpeg start probe stderr ---")
		stderr = io.MultiWriter(tail, p.toolStderr)
	}
	if err := p.run.Run(cctx, p.tools.FFmpeg, p.probeArgs(source), io.Discard, stderr); err != nil {
		// The probe is an optimisation, not a requirement: the sampled window
		// already covers the pre-roll, and only the frame clock needs the
		// measured start, so a failed probe must not fail a usable extraction.
		p.note("the stream copy's start could not be measured (%s); frame times assume the requested range",
			shortCause(err))
		return p.start
	}
	offset, ok := firstPacketSeconds(tail.String())
	if !ok {
		p.note("the stream copy's start could not be measured; frame times assume the requested range")
		return p.start
	}
	preRoll := -offset
	switch {
	case preRoll <= startProbeToleranceSec:
		return p.start
	case preRoll > maxCutRoundingSec:
		p.note("the stream copy starts %.2fs after the requested range, which is beyond keyframe rounding; frame times assume the requested range",
			preRoll)
		return p.start
	}
	p.note("the stream copy starts %.2fs before the requested range (keyframe rounding); frame times are offset by it",
		preRoll)
	return p.start - preRoll
}

// firstPacketSeconds reads the first packet's container timestamp out of the
// probe's output.
func firstPacketSeconds(output string) (float64, bool) {
	match := probePacketRe.FindStringSubmatch(output)
	if match == nil {
		return 0, false
	}
	seconds, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0, false
	}
	return seconds, true
}
