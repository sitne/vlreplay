package vod

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"
	"os"
	"strings"
	"time"
)

type StreamResult struct {
	Frames         int
	EffectiveFPS   float64
	ActualStartSec float64
	Encoder        Encoder
	Elapsed        time.Duration
	Warnings       []string
}

type FetchedSection struct {
	attempt    pipeline
	sourcePath string
	tmpDir     string
	started    time.Time
	warnings   []string
}

func (f *FetchedSection) Close() {
	if f != nil && f.tmpDir != "" {
		_ = os.RemoveAll(f.tmpDir)
		f.tmpDir = ""
	}
}

func (f *FetchedSection) StreamDecode(ctx context.Context, yield func(index int, tMs int64, img image.Image) error) (*StreamResult, error) {
	if f == nil {
		return nil, errors.New("vod: nil fetched section")
	}
	if yield == nil {
		return nil, errors.New("vod: stream yield callback is required")
	}
	count, yieldErr, err := f.attempt.streamDecode(ctx, f.sourcePath, yield)
	res := &StreamResult{
		Frames:         count,
		EffectiveFPS:   f.attempt.fps,
		ActualStartSec: f.attempt.actualStart,
		Encoder:        f.attempt.encoder,
		Elapsed:        time.Since(f.started),
		Warnings:       append([]string(nil), f.warnings...),
	}
	if yieldErr != nil {
		return res, yieldErr
	}
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, fmt.Errorf("%w: %.0f–%.0fs produced no frames", ErrNoFrames, f.attempt.start, f.attempt.end)
	}
	return res, nil
}

func FetchSection(ctx context.Context, opts ExtractOptions) (*FetchedSection, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	target, err := validateVODURL(opts.URL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.Tools.YTDLP) == "" || strings.TrimSpace(opts.Tools.FFmpeg) == "" {
		return nil, fmt.Errorf("%w: yt-dlp and ffmpeg paths are required", ErrToolNotFound)
	}
	start, end, err := normalizeRange(opts.StartSec, opts.EndSec)
	if err != nil {
		return nil, err
	}
	fps, err := normalizeFPS(opts.FPS)
	if err != nil {
		return nil, err
	}
	encoder, err := resolveExtractionEncoder(opts.Encoder)
	if err != nil {
		return nil, err
	}

	downloadTimeout := stageTimeout(opts.downloadTimeout, downloadTimeoutFor(start, end))
	var warnings []string
	if downloadTimeout > longDownloadBudget {
		warnings = append(warnings, longDownloadWarning(end-start, downloadTimeout))
	}
	if opts.Warn != nil {
		for _, w := range warnings {
			opts.Warn(w)
		}
	}

	tmpDir, err := os.MkdirTemp("", "vlreplay-vod-stream-*")
	if err != nil {
		return nil, fmt.Errorf("vod: create staging directory: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(tmpDir)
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
		tmpDir:          tmpDir,
		start:           start,
		end:             end,
		fps:             fps,
		format:          FormatJPEG,
		actualStart:     start,
		downloadTimeout: downloadTimeout,
		convertTimeout:  stageTimeout(opts.convertTimeout, convertTimeoutFor(start, end)),
	}

	attempts, selection, err := base.planAttempts(ctx, encoder, target, opts.probeSourceCodec)
	if err != nil {
		return nil, err
	}
	base.selection = selection

	started := time.Now()
	var tried []Encoder
	for _, enc := range attempts {
		tried = append(tried, enc)
		attempt := base
		attempt.encoder = enc
		attempt.actualStart = base.start
		attempt.warnings = nil

		src, fetchErr := attempt.fetch(ctx, target)
		if fetchErr == nil {
			if enc == EncoderCopy {
				attempt.actualStart = attempt.measureStart(ctx, src)
			}
			cleanup = false
			return &FetchedSection{
				attempt:    attempt,
				sourcePath: src,
				tmpDir:     tmpDir,
				started:    started,
				warnings:   append(warnings, append(base.warnings, attempt.warnings...)...),
			}, nil
		}
		if !fallbackAllowed(fetchErr) {
			return nil, fetchErr
		}
		if len(tried) == len(attempts) {
			return nil, exhaustedError(fetchErr, tried)
		}
		if resetErr := attempt.reset(); resetErr != nil {
			return nil, resetErr
		}
		base.note("%s", downgradeNote(enc, attempts[len(tried)], fetchErr))
	}
	return nil, errors.New("vod: no encoder strategy was attempted")
}

func StreamFrames(ctx context.Context, opts ExtractOptions, yield func(index int, tMs int64, img image.Image) error) (*StreamResult, error) {
	sec, err := FetchSection(ctx, opts)
	if err != nil {
		return nil, err
	}
	defer sec.Close()
	return sec.StreamDecode(ctx, yield)
}

func (p *pipeline) streamPipeArgs(source string) []string {
	return []string{
		"-hide_banner",
		"-nostdin",
		"-loglevel", "error",
		"-hwaccel", "auto",
		"-ss", "0",
		"-t", formatSeconds(p.sampleSpan()),
		"-i", source,
		"-an",
		"-vf", "fps=" + formatFPS(p.fps),
		"-f", "image2pipe",
		"-vcodec", "mjpeg",
		"-q:v", "2",
		"pipe:1",
	}
}

func (p *pipeline) streamDecode(ctx context.Context, source string, yield func(index int, tMs int64, img image.Image) error) (int, error, error) {
	cctx, cancel := context.WithTimeout(ctx, p.convertTimeout)
	defer cancel()

	tail := newTailBuffer(maxChildTail)
	stderr := io.Writer(tail)
	if p.toolStderr != nil {
		fmt.Fprintln(p.toolStderr, "--- ffmpeg stream stderr ---")
		stderr = io.MultiWriter(tail, p.toolStderr)
	}

	pr, pw := io.Pipe()
	startOffsetMs := ActualStartOffsetMs(p.actualStart, p.start)
	duration := p.end - p.sampleStart()

	var (
		count    int
		yieldErr error
		decErr   error
	)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer pr.Close()
		count, decErr = decodeMJPEGStream(pr, func(idx int, img image.Image) error {
			tSec := float64(idx) / p.fps
			if duration > 0 {
				reportProgress(p.progress, StageConvert, tSec/duration)
			}
			tMs := startOffsetMs + int64(math.Round(tSec*1000))
			if err := yield(idx, tMs, img); err != nil {
				yieldErr = err
				cancel()
				return err
			}
			return nil
		})
	}()

	reportProgress(p.progress, StageConvert, 0)
	runErr := p.run.Run(cctx, p.tools.FFmpeg, p.streamPipeArgs(source), pw, stderr)
	_ = pw.Close()
	<-done

	if yieldErr != nil {
		return count, yieldErr, nil
	}
	if runErr != nil {
		return count, nil, commandError("ffmpeg", runErr, ctx.Err(), cctx.Err(), p.convertTimeout, tail.String())
	}
	if decErr != nil {
		return count, nil, fmt.Errorf("vod: decode streamed frames: %w", decErr)
	}
	reportProgress(p.progress, StageConvert, 1)
	return count, nil, nil
}

func decodeMJPEGStream(r io.Reader, yield func(index int, img image.Image) error) (int, error) {
	br := bufio.NewReaderSize(r, 256<<10)
	var buf bytes.Buffer
	count := 0
	for {
		buf.Reset()
		if err := readNextJPEGFrame(br, &buf); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return count, nil
			}
			return count, err
		}
		img, err := jpeg.Decode(bytes.NewReader(buf.Bytes()))
		if err != nil {
			return count, err
		}
		if err := yield(count, img); err != nil {
			return count, err
		}
		count++
	}
}

func readNextJPEGFrame(br *bufio.Reader, out *bytes.Buffer) error {
	for {
		p, err := br.Peek(2)
		if err != nil {
			return err
		}
		if p[0] == 0xFF && p[1] == 0xD8 {
			_, _ = br.Discard(2)
			out.WriteByte(0xFF)
			out.WriteByte(0xD8)
			break
		}
		if _, err := br.ReadByte(); err != nil {
			return err
		}
	}
	inScan := false
	for {
		b, err := br.ReadByte()
		if err != nil {
			return err
		}
		out.WriteByte(b)
		if b != 0xFF {
			continue
		}
		marker, err := br.ReadByte()
		if err != nil {
			return err
		}
		for marker == 0xFF {
			out.WriteByte(marker)
			marker, err = br.ReadByte()
			if err != nil {
				return err
			}
		}
		out.WriteByte(marker)
		if marker == 0x00 || (marker >= 0xD0 && marker <= 0xD7) || marker == 0x01 {
			continue
		}
		if marker == 0xD9 {
			return nil
		}
		if inScan && marker != 0xDA {
			inScan = false
		}
		var lenBuf [2]byte
		if _, err := io.ReadFull(br, lenBuf[:]); err != nil {
			return err
		}
		out.Write(lenBuf[:])
		segLen := int(lenBuf[0])<<8 | int(lenBuf[1])
		if segLen < 2 {
			return errors.New("vod: invalid JPEG segment length")
		}
		if _, err := io.CopyN(out, br, int64(segLen-2)); err != nil {
			return err
		}
		if marker == 0xDA {
			inScan = true
		}
	}
}
