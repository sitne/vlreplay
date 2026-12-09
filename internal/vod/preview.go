package vod

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sitne/vlreplay/internal/procutil"
	"github.com/sitne/vlreplay/internal/videoexport"
)

const (
	PreviewQuantumSec = 0.25
	PreviewWidth      = 480
	PreviewHeight     = 270
	previewCacheSize  = 24

	previewResolveFormat  = "bestvideo[height<=480][ext=mp4]/best[height<=480]/best"
	previewResolveTimeout = 2 * time.Minute
)

var (
	previewStreamTTL = 30 * time.Minute
	lookPreviewYTDLP = func() (string, error) { return exec.LookPath(toolYTDLP) }
	runPreviewYTDLP  = func(ctx context.Context, exe string, args []string) (string, string, error) {
		cmd := exec.CommandContext(ctx, exe, args...)
		procutil.HideWindow(cmd)
		cmd.Env = sanitizedChildEnv(os.Environ())
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		return string(out), stderr.String(), err
	}
	runPreviewFFmpeg = func(ctx context.Context, exe string, args []string) (string, error) {
		cmd := exec.CommandContext(ctx, exe, args...)
		procutil.HideWindow(cmd)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		return strings.TrimSpace(stderr.String()), err
	}
)

func PreviewFrameMs(sec float64) int64 {
	if math.IsNaN(sec) || sec < 0 {
		sec = 0
	}
	return int64(math.Round(sec/PreviewQuantumSec)) * int64(PreviewQuantumSec*1000)
}

type PreviewDecoder struct {
	Source        string
	FFmpeg        string
	ResolveStream func(ctx context.Context, rawURL string) (string, error)
	DecodeFrame   func(ctx context.Context, source string, sec float64) (*image.RGBA, error)

	mu          sync.Mutex
	cache       map[int64]*image.RGBA
	order       []int64
	pendingKey  int64
	pending     bool
	inflightKey int64
	inflight    bool
	closed      bool
	started     bool
	err         error
	wake        chan struct{}
	done        chan struct{}
	cancel      context.CancelFunc
	wg          sync.WaitGroup
	streamRaw   string
	streamURL   string
	streamAt    time.Time
}

func NewPreviewDecoder(source string) *PreviewDecoder {
	d := &PreviewDecoder{
		Source: strings.TrimSpace(source),
		FFmpeg: videoexport.FindFFmpeg(),
	}
	if d.FFmpeg == "" {
		d.FFmpeg = "ffmpeg"
	}
	return d
}

func (d *PreviewDecoder) FrameAt(sec float64) (*image.RGBA, bool) {
	key := PreviewFrameMs(sec)
	d.mu.Lock()
	d.initLocked()
	if d.closed {
		d.mu.Unlock()
		return nil, false
	}
	if img, ok := d.cache[key]; ok {
		d.touchLocked(key)
		d.mu.Unlock()
		return img, true
	}
	d.startLocked()
	if d.inflight && d.inflightKey == key {
		d.pending = false
		d.mu.Unlock()
		return nil, false
	}
	d.pendingKey = key
	d.pending = true
	select {
	case d.wake <- struct{}{}:
	default:
	}
	d.mu.Unlock()
	return nil, false
}

func (d *PreviewDecoder) Err() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.err
}

func (d *PreviewDecoder) Close() {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.closed = true
	if d.cancel != nil {
		d.cancel()
	}
	if d.done != nil {
		close(d.done)
	}
	d.mu.Unlock()
	d.wg.Wait()
}

func (d *PreviewDecoder) initLocked() {
	if d.cache == nil {
		d.cache = map[int64]*image.RGBA{}
	}
	if d.wake == nil {
		d.wake = make(chan struct{}, 1)
	}
}

func (d *PreviewDecoder) startLocked() {
	if d.started || d.closed {
		return
	}
	d.started = true
	if d.done == nil {
		d.done = make(chan struct{})
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	d.wg.Add(1)
	go d.loop(ctx)
}

func (d *PreviewDecoder) loop(ctx context.Context) {
	defer d.wg.Done()
	for {
		select {
		case <-d.done:
			return
		case <-d.wake:
		}
		for {
			d.mu.Lock()
			if d.closed {
				d.mu.Unlock()
				return
			}
			if !d.pending {
				d.mu.Unlock()
				break
			}
			key := d.pendingKey
			d.pending = false
			if _, ok := d.cache[key]; ok {
				d.mu.Unlock()
				continue
			}
			d.inflight = true
			d.inflightKey = key
			sec := float64(key) / 1000
			source := d.Source
			decode := d.DecodeFrame
			ffmpeg := d.FFmpeg
			resolve := d.ResolveStream
			d.mu.Unlock()

			var (
				img *image.RGBA
				err error
			)
			if needsPreviewStreamResolve(source) && (resolve != nil || decode == nil) {
				var resolved string
				resolved, err = d.resolveSource(ctx, source, resolve)
				if err == nil {
					source = resolved
				}
			}
			if err == nil {
				if decode != nil {
					img, err = decode(ctx, source, sec)
				} else {
					if ffmpeg == "" {
						ffmpeg = "ffmpeg"
					}
					img, err = decodePreviewFrame(ctx, ffmpeg, source, sec)
				}
			}

			d.mu.Lock()
			d.inflight = false
			if err != nil {
				d.err = err
			} else if img != nil {
				d.err = nil
				d.storeLocked(key, img)
			}
			more := d.pending && !d.closed
			d.mu.Unlock()
			if !more {
				break
			}
		}
	}
}

func (d *PreviewDecoder) storeLocked(key int64, img *image.RGBA) {
	if _, ok := d.cache[key]; ok {
		return
	}
	d.cache[key] = img
	d.order = append(d.order, key)
	for len(d.order) > previewCacheSize {
		oldest := d.order[0]
		d.order = d.order[1:]
		delete(d.cache, oldest)
	}
}

func (d *PreviewDecoder) touchLocked(key int64) {
	for i, k := range d.order {
		if k == key {
			d.order = append(d.order[:i], d.order[i+1:]...)
			break
		}
	}
	d.order = append(d.order, key)
}

func decodePreviewFrame(ctx context.Context, ffmpeg, source string, sec float64) (*image.RGBA, error) {
	if sec < 0 {
		sec = 0
	}
	args := []string{
		"-loglevel", "error",
		"-ss", strconv.FormatFloat(sec, 'f', 3, 64),
		"-i", source,
		"-frames:v", "1",
		"-vf", fmt.Sprintf("scale=%d:-2", PreviewWidth),
		"-f", "rawvideo",
		"-pix_fmt", "rgba",
		"pipe:1",
	}
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	procutil.HideWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return nil, fmt.Errorf("vod preview: %w", err)
		}
		return nil, fmt.Errorf("vod preview: %w: %s", err, msg)
	}
	rowBytes := PreviewWidth * 4
	if len(out) == 0 || len(out)%rowBytes != 0 {
		return nil, fmt.Errorf("vod preview: unexpected frame size %d", len(out))
	}
	h := len(out) / rowBytes
	if h > PreviewHeight {
		out = out[:PreviewHeight*rowBytes]
		h = PreviewHeight
	}
	img := image.NewRGBA(image.Rect(0, 0, PreviewWidth, h))
	copy(img.Pix, out)
	return img, nil
}

func needsPreviewStreamResolve(source string) bool {
	lower := strings.ToLower(strings.TrimSpace(source))
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return false
	}
	u, err := url.Parse(lower)
	if err != nil {
		return true
	}
	switch path.Ext(u.Path) {
	case ".mp4", ".m4v", ".mov", ".mkv", ".webm", ".ts", ".m3u8", ".mpd":
		return false
	}
	return true
}

func (d *PreviewDecoder) resolveSource(ctx context.Context, raw string, resolve func(context.Context, string) (string, error)) (string, error) {
	d.mu.Lock()
	if d.streamRaw == raw && d.streamURL != "" && !d.streamAt.IsZero() &&
		time.Since(d.streamAt) < previewStreamTTL {
		stream := d.streamURL
		d.mu.Unlock()
		return stream, nil
	}
	d.mu.Unlock()

	if resolve == nil {
		resolve = defaultPreviewResolve
	}
	resolved, err := resolve(ctx, raw)
	if err != nil {
		return "", fmt.Errorf("vod preview: resolve stream URL for %s: %w", raw, err)
	}
	resolved = firstLine(resolved)
	if resolved == "" {
		return "", fmt.Errorf("vod preview: yt-dlp returned no stream URL for %s", raw)
	}

	d.mu.Lock()
	d.streamRaw, d.streamURL, d.streamAt = raw, resolved, time.Now()
	d.mu.Unlock()
	return resolved, nil
}

func defaultPreviewResolve(ctx context.Context, rawURL string) (string, error) {
	return ResolveStreamURL(ctx, "", rawURL)
}

func ResolveStreamURL(ctx context.Context, ytdlp, rawURL string) (string, error) {
	exe := strings.TrimSpace(ytdlp)
	if exe == "" {
		found, err := lookPreviewYTDLP()
		if err != nil {
			return "", fmt.Errorf("%w: %s is required to resolve a VOD page URL", ErrToolNotFound, toolYTDLP)
		}
		exe = found
	}
	cctx, cancel := context.WithTimeout(ctx, previewResolveTimeout)
	defer cancel()
	out, stderr, err := runPreviewYTDLP(cctx, exe, []string{
		"-f", previewResolveFormat,
		"--no-playlist",
		"-g",
		"--",
		strings.TrimSpace(rawURL),
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		msg := strings.TrimSpace(stderr)
		if len(msg) > 300 {
			msg = msg[len(msg)-300:]
		}
		if msg != "" {
			return "", fmt.Errorf("%w: %s", err, msg)
		}
		return "", err
	}
	return out, nil
}

func BuildPreviewProxy(ctx context.Context, ffmpeg, inputPath, outputPath string, startSec, durationSec float64) error {
	if strings.TrimSpace(inputPath) == "" || strings.TrimSpace(outputPath) == "" {
		return errors.New("vod: preview proxy needs an input and an output path")
	}
	if info, err := os.Stat(outputPath); err == nil && !info.IsDir() && info.Size() > 0 {
		return nil
	}
	if strings.TrimSpace(ffmpeg) == "" {
		ffmpeg = toolFFmpeg
	}
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return fmt.Errorf("vod: create preview proxy directory: %w", err)
	}

	tmpPath := outputPath + ".tmp.mp4"
	args := []string{"-loglevel", "error", "-y"}
	if finitePreviewSec(startSec) && startSec > 0 {
		args = append(args, "-ss", formatSeconds(startSec))
	}
	args = append(args, "-i", inputPath)
	if finitePreviewSec(durationSec) && durationSec > 0 {
		args = append(args, "-t", formatSeconds(durationSec))
	}
	args = append(args,
		"-an",
		"-vf", fmt.Sprintf("scale=%d:-2", PreviewWidth),
		"-c:v", "libx264",
		"-preset", "ultrafast",
		"-crf", "30",
		"-g", "30",
		"-movflags", "+faststart",
		tmpPath,
	)
	stderr, err := runPreviewFFmpeg(ctx, ffmpeg, args)
	if err != nil {
		_ = os.Remove(tmpPath)
		if stderr != "" {
			return fmt.Errorf("vod: build preview proxy: %w: %s", err, stderr)
		}
		return fmt.Errorf("vod: build preview proxy: %w", err)
	}
	info, err := os.Stat(tmpPath)
	if err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("vod: build preview proxy: %w", err)
	}
	if info.IsDir() || info.Size() == 0 {
		_ = os.Remove(tmpPath)
		return errors.New("vod: build preview proxy: ffmpeg wrote no output")
	}
	if err := os.Rename(tmpPath, outputPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("vod: publish preview proxy: %w", err)
	}
	return nil
}

func finitePreviewSec(sec float64) bool {
	return !math.IsNaN(sec) && !math.IsInf(sec, 0)
}
