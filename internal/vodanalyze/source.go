package vodanalyze

import (
	"context"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/sitne/vlreplay/internal/vod"
)

// vodSource is the default FrameSource: it extracts the requested range with
// internal/vod and decodes each numbered frame in order.
type vodSource struct {
	url     string
	start   float64
	end     float64
	fps     float64
	dataDir string
	outDir  string
}

// Frames extracts the range and yields the decoded frames.
func (s *vodSource) Frames(ctx context.Context, yield func(SourceFrame) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tools, err := vod.EnsureTools(ctx, s.dataDir)
	if err != nil {
		return fmt.Errorf("vodanalyze: resolve VOD tools: %w", err)
	}

	outDir := s.outDir
	if strings.TrimSpace(outDir) == "" {
		dir, err := os.MkdirTemp("", "vlreplay-vodanalyze-*")
		if err != nil {
			return fmt.Errorf("vodanalyze: create frame directory: %w", err)
		}
		defer os.RemoveAll(dir)
		outDir = dir
	}

	result, err := vod.ExtractFrames(ctx, vod.ExtractOptions{
		URL:      s.url,
		StartSec: s.start,
		EndSec:   s.end,
		FPS:      s.fps,
		OutDir:   outDir,
		Tools:    tools,
	})
	if err != nil {
		return err
	}
	if result.Frames == 0 {
		return ErrNoFrames
	}

	return NewFileSourceAt(result.Files, s.fps, vod.ActualStartOffsetMs(result.ActualStartSec, s.start)).
		Frames(ctx, yield)
}

// NewFileSource returns a FrameSource that decodes the numbered frames
// internal/vod wrote, in playback order, and times frame i at i/fps seconds
// from the start of the range. internal/vodpipeline uses it for frames it
// extracted itself. A non-positive or non-finite fps selects DefaultFPS; the
// files must stay in place until Frames returns.
func NewFileSource(files []string, fps float64) FrameSource {
	return NewFileSourceAt(files, fps, 0)
}

// NewFileSourceAt is NewFileSource with the clock moved: frame i is timed at
// offsetMs + i/fps, so a stream copy's keyframe pre-roll lands back on the
// requested range.
func NewFileSourceAt(files []string, fps float64, offsetMs int64) FrameSource {
	if math.IsNaN(fps) || math.IsInf(fps, 0) || fps <= 0 {
		fps = DefaultFPS
	}
	return &fileSource{files: append([]string(nil), files...), fps: fps, offsetMs: offsetMs}
}

// fileSource decodes a fixed list of extracted frame files.
type fileSource struct {
	files    []string
	fps      float64
	offsetMs int64
}

// Frames yields the decoded frames in playback order.
func (s *fileSource) Frames(ctx context.Context, yield func(SourceFrame) error) error {
	for i, path := range s.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		frame, err := decodeFrame(path)
		if err != nil {
			return fmt.Errorf("vodanalyze: decode frame %s: %w", filepath.Base(path), err)
		}
		tms := s.offsetMs + int64(math.Round(float64(i)*1000/s.fps))
		if err := yield(SourceFrame{TMs: tms, Image: frame}); err != nil {
			return err
		}
	}
	return nil
}

// decodeFrame reads one extracted image.
func decodeFrame(path string) (image.Image, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	img, _, decErr := image.Decode(file)
	closeErr := file.Close()
	if decErr != nil {
		return nil, decErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return img, nil
}
