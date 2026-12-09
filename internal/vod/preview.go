package vod

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"github.com/sitne/vlreplay/internal/procutil"
	"github.com/sitne/vlreplay/internal/videoexport"
)

const (
	PreviewQuantumSec = 0.25
	PreviewWidth      = 480
	PreviewHeight     = 270
	previewCacheSize  = 24
)

func PreviewFrameMs(sec float64) int64 {
	if math.IsNaN(sec) || sec < 0 {
		sec = 0
	}
	return int64(math.Round(sec/PreviewQuantumSec)) * int64(PreviewQuantumSec*1000)
}

type PreviewDecoder struct {
	Source      string
	FFmpeg      string
	DecodeFrame func(ctx context.Context, source string, sec float64) (*image.RGBA, error)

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
			d.mu.Unlock()

			var (
				img *image.RGBA
				err error
			)
			if decode != nil {
				img, err = decode(ctx, source, sec)
			} else {
				if ffmpeg == "" {
					ffmpeg = "ffmpeg"
				}
				img, err = decodePreviewFrame(ctx, ffmpeg, source, sec)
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
