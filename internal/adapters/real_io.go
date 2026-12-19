package adapters

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/sitne/vlreplay/internal/cues"
	"github.com/sitne/vlreplay/internal/hudocr"
	"github.com/sitne/vlreplay/internal/infer"
	"github.com/sitne/vlreplay/internal/perceive"
	"github.com/sitne/vlreplay/internal/pipeline"
)

var (
	_ pipeline.FrameSource      = (*LocalFFmpegFrameSource)(nil)
	_ perceive.InferenceSession = (*InferSessionAdapter)(nil)
	_ cues.Extractor            = (*HUDOCRCueExtractor)(nil)
)

// FFmpegOptions configures LocalFFmpegFrameSource.
type FFmpegOptions struct {
	FFmpegPath string  // optional; defaults to "ffmpeg" on PATH
	InputPath  string  // required local video path (e.g. .mp4)
	FPS        float64 // sampling FPS; defaults to 1.0
	StartSec   float64 // optional seek offset in seconds
	Duration   float64 // optional clip duration in seconds (0 = full)
	Width      int     // optional scale width (0 = keep source)
	Height     int     // optional scale height (0 = keep source)
}

// LocalFFmpegFrameSource decodes frames from a local video file using ffmpeg
// image2pipe (PNG) and streams them as pipeline.Frame values.
type LocalFFmpegFrameSource struct {
	opts      FFmpegOptions
	cmd       *exec.Cmd
	stdout    io.ReadCloser
	reader    *bufio.Reader
	stderrBuf bytes.Buffer
	started   bool
	closed    bool
	index     int
	fps       float64
	startMs   int64
}

// NewLocalFFmpegFrameSource constructs a LocalFFmpegFrameSource.
func NewLocalFFmpegFrameSource(opts FFmpegOptions) (*LocalFFmpegFrameSource, error) {
	if opts.InputPath == "" {
		return nil, errors.New("adapters: ffmpeg InputPath is required")
	}
	if _, err := os.Stat(opts.InputPath); err != nil {
		return nil, fmt.Errorf("adapters: stat input video: %w", err)
	}
	if opts.FFmpegPath == "" {
		opts.FFmpegPath = "ffmpeg"
	}
	if opts.FPS <= 0 {
		opts.FPS = 1.0
	}
	return &LocalFFmpegFrameSource{
		opts:    opts,
		fps:     opts.FPS,
		startMs: int64(opts.StartSec * 1000.0),
	}, nil
}

func (s *LocalFFmpegFrameSource) start(ctx context.Context) error {
	args := []string{"-hide_banner", "-loglevel", "error"}
	if s.opts.StartSec > 0 {
		args = append(args, "-ss", strconv.FormatFloat(s.opts.StartSec, 'f', 3, 64))
	}
	args = append(args, "-i", s.opts.InputPath)
	if s.opts.Duration > 0 {
		args = append(args, "-t", strconv.FormatFloat(s.opts.Duration, 'f', 3, 64))
	}
	vf := fmt.Sprintf("fps=%.6f", s.fps)
	if s.opts.Width > 0 && s.opts.Height > 0 {
		vf += fmt.Sprintf(",scale=%d:%d", s.opts.Width, s.opts.Height)
	}
	args = append(args, "-vf", vf, "-f", "image2pipe", "-vcodec", "png", "-")

	cmd := exec.CommandContext(ctx, s.opts.FFmpegPath, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("adapters: ffmpeg stdout pipe: %w", err)
	}
	cmd.Stderr = &s.stderrBuf
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("adapters: start ffmpeg: %w", err)
	}
	s.cmd = cmd
	s.stdout = stdout
	s.reader = bufio.NewReaderSize(stdout, 1<<20)
	s.started = true
	return nil
}

var pngSig = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
var pngIEND = []byte{0x00, 0x00, 0x00, 0x00, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82}

// Next implements pipeline.FrameSource.
func (s *LocalFFmpegFrameSource) Next(ctx context.Context) (pipeline.Frame, error) {
	if s.closed {
		return pipeline.Frame{}, io.EOF
	}
	if !s.started {
		if err := s.start(ctx); err != nil {
			return pipeline.Frame{}, err
		}
	}
	frameBytes, err := readNextPNG(s.reader)
	if errors.Is(err, io.EOF) {
		waitErr := s.Close()
		if waitErr != nil {
			return pipeline.Frame{}, fmt.Errorf("adapters: ffmpeg exited with error: %w (stderr=%s)", waitErr, s.stderrBuf.String())
		}
		return pipeline.Frame{}, io.EOF
	}
	if err != nil {
		_ = s.Close()
		return pipeline.Frame{}, fmt.Errorf("adapters: read ffmpeg frame %d: %w", s.index, err)
	}
	idx := s.index
	s.index++
	tMs := s.startMs + int64(float64(idx)*1000.0/s.fps)
	return pipeline.Frame{
		Index:     idx,
		Timestamp: time.Duration(tMs) * time.Millisecond,
		Data:      frameBytes,
	}, nil
}

// Close stops the underlying ffmpeg process if still running.
func (s *LocalFFmpegFrameSource) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.stdout != nil {
		_ = s.stdout.Close()
	}
	if s.cmd != nil && s.cmd.Process != nil {
		return s.cmd.Wait()
	}
	return nil
}

func readNextPNG(r *bufio.Reader) ([]byte, error) {
	head, err := r.Peek(len(pngSig))
	if err != nil {
		if errors.Is(err, io.EOF) && len(head) == 0 {
			return nil, io.EOF
		}
		return nil, err
	}
	if !bytes.Equal(head, pngSig) {
		return nil, errors.New("unexpected non-PNG byte stream from ffmpeg")
	}
	var out bytes.Buffer
	buf := make([]byte, 0, len(pngIEND))
	for {
		b, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		out.WriteByte(b)
		if len(buf) < len(pngIEND) {
			buf = append(buf, b)
		} else {
			copy(buf, buf[1:])
			buf[len(pngIEND)-1] = b
		}
		if len(buf) == len(pngIEND) && bytes.Equal(buf, pngIEND) {
			return out.Bytes(), nil
		}
	}
}

// InferSessionAdapter wraps purego infer.Session to satisfy
// perceive.InferenceSession for both single-output and multi-head (7ch) models.
type InferSessionAdapter struct {
	session     *infer.Session
	outputNames []string
}

// NewInferSessionAdapter opens an ONNX Runtime session using internal/infer for
// a single output tensor.
func NewInferSessionAdapter(runtimeDLL, modelPath, inputName, outputName string) (*InferSessionAdapter, error) {
	sess, err := infer.NewSession(runtimeDLL, modelPath, inputName, outputName)
	if err != nil {
		return nil, fmt.Errorf("adapters: open infer session: %w", err)
	}
	return &InferSessionAdapter{session: sess, outputNames: []string{outputName}}, nil
}

// NewMultiOutputInferAdapter opens an ONNX Runtime session for a multi-head
// model (such as the 6-head 7ch perception U-Net).
func NewMultiOutputInferAdapter(runtimeDLL, modelPath, inputName string, outputNames []string) (*InferSessionAdapter, error) {
	if len(outputNames) == 0 {
		return nil, errors.New("adapters: outputNames must not be empty")
	}
	sess, err := infer.NewSession(runtimeDLL, modelPath, inputName, outputNames[0])
	if err != nil {
		return nil, fmt.Errorf("adapters: open multi-output infer session: %w", err)
	}
	names := append([]string(nil), outputNames...)
	return &InferSessionAdapter{session: sess, outputNames: names}, nil
}

// Run implements perceive.InferenceSession.
func (a *InferSessionAdapter) Run(input []float32, shape []int64) (map[string][]float32, map[string][]int64, error) {
	if a == nil || a.session == nil {
		return nil, nil, errors.New("adapters: nil infer session")
	}
	if len(a.outputNames) == 1 {
		out, dims, err := a.session.Run(input, shape)
		if err != nil {
			return nil, nil, fmt.Errorf("adapters: infer run: %w", err)
		}
		return map[string][]float32{a.outputNames[0]: out}, map[string][]int64{a.outputNames[0]: dims}, nil
	}
	outs, dims, err := a.session.RunMulti(input, shape, a.outputNames)
	if err != nil {
		return nil, nil, fmt.Errorf("adapters: infer run multi: %w", err)
	}
	return outs, dims, nil
}

// Close implements perceive.InferenceSession.
func (a *InferSessionAdapter) Close() error {
	if a == nil || a.session == nil {
		return nil
	}
	return a.session.Close()
}

// HUDOCRCueExtractor adapts internal/hudocr.Reader into cues.Extractor.
// It expects callers to configure ROI rectangles in normalized coordinates [0,1].
type HUDOCRCueExtractor struct {
	reader *hudocr.Reader
	roiFn  func(img image.Image) (timerROI, scoreROI image.Rectangle)
}

// OpenHUDOCRCueExtractor initializes the PP-OCRv4 reader from dataDir.
func OpenHUDOCRCueExtractor(ctx context.Context, dataDir string) (*HUDOCRCueExtractor, error) {
	r, err := hudocr.Open(ctx, dataDir)
	if err != nil {
		return nil, fmt.Errorf("adapters: open hudocr: %w", err)
	}
	return &HUDOCRCueExtractor{reader: r}, nil
}

// Extract implements cues.Extractor. It decodes frame data and runs OCR when a
// reader is configured; it never fabricates HUD values on failure.
func (e *HUDOCRCueExtractor) Extract(tMs int64, raw any) (cues.Sample, error) {
	sample := cues.Sample{TMs: tMs}
	frame, ok := raw.(pipeline.Frame)
	if !ok || e == nil || e.reader == nil || len(frame.Data) == 0 {
		return sample, nil
	}
	img, _, err := image.Decode(bytes.NewReader(frame.Data))
	if err != nil {
		return sample, fmt.Errorf("adapters: decode frame for hudocr: %w", err)
	}
	if e.roiFn == nil {
		return sample, nil
	}
	timerRect, _ := e.roiFn(img)
	if !timerRect.Empty() {
		type subImager interface {
			SubImage(r image.Rectangle) image.Image
		}
		if si, ok := img.(subImager); ok {
			_, err := e.reader.Read(context.Background(), si.SubImage(timerRect))
			if err != nil {
				return sample, fmt.Errorf("adapters: hudocr timer read: %w", err)
			}
		}
	}
	return sample, nil
}

// Close releases the underlying PP-OCRv4 session.
func (e *HUDOCRCueExtractor) Close() error {
	if e == nil || e.reader == nil {
		return nil
	}
	return e.reader.Close()
}
