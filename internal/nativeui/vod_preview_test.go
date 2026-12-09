package nativeui

import (
	"context"
	"image"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/vod"
)

func newVODPreviewApp(t *testing.T) *App {
	t.Helper()
	a, _ := portableCorpusApp(t)
	item := portableVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	if a.rep == nil || a.rep.bundle == nil {
		t.Fatal("the opened replay has no bundle")
	}
	return a
}

func TestVODPreviewToggleButtonAndShortcut(t *testing.T) {
	a := newVODPreviewApp(t)
	defer a.closeVODPreview()
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	if a.vodPreview.open {
		t.Fatal("the VOD preview starts open")
	}
	if err := tt.Click("VOD 映像"); err != nil {
		t.Fatalf("click the VOD preview toggle: %v", err)
	}
	tt.Frame()
	if !a.vodPreview.open {
		t.Fatal("the VOD preview toggle did not open the panel")
	}
	if !tt.HasText("VOD のパスまたはストリーム URL を接続できます") {
		t.Errorf("an unlinked replay does not show the attach input; texts: %q", tt.Texts())
	}
	tt.Key(ui.Shift, ui.KeyV)
	tt.Frame()
	if a.vodPreview.open {
		t.Fatal("Shift+V did not close the panel")
	}
	tt.Key(ui.Shift, ui.KeyV)
	tt.Frame()
	if !a.vodPreview.open {
		t.Fatal("Shift+V did not reopen the panel")
	}
	if err := tt.Click("閉じる"); err != nil {
		t.Fatalf("click the VOD preview close button: %v", err)
	}
	tt.Frame()
	if a.vodPreview.open {
		t.Fatal("the close button did not close the panel")
	}
}

func TestVODPreviewTimestampMath(t *testing.T) {
	if got, want := vodPreviewTimeSec(12.5, 3450), 15.95; math.Abs(got-want) > 1e-9 {
		t.Errorf("vodPreviewTimeSec(12.5, 3450) = %v, want %v", got, want)
	}
	if got, want := vodPreviewTimeSec(0, 125000), 125.0; got != want {
		t.Errorf("vodPreviewTimeSec(0, 125000) = %v, want %v", got, want)
	}
	cases := map[float64]string{
		-1:     "00:00:00",
		0:      "00:00:00",
		15.9:   "00:00:15",
		61:     "00:01:01",
		3661.9: "01:01:01",
	}
	for sec, want := range cases {
		if got := formatVODClock(sec); got != want {
			t.Errorf("formatVODClock(%v) = %q, want %q", sec, got, want)
		}
	}
}

func TestVODPreviewSourcePrefersProxyWithZeroOffset(t *testing.T) {
	dir := t.TempDir()
	proxy := filepath.Join(dir, "vod_proxy.mp4")
	local := filepath.Join(dir, "vod.mp4")
	for _, file := range []string{proxy, local} {
		if err := os.WriteFile(file, []byte("video"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const url = "https://www.youtube.com/watch?v=abc123"
	p := &replaySession{bundle: &replay.Bundle{
		Dir:                dir,
		SourceVODURL:       url,
		SourceVODFile:      local,
		SourceVODProxyFile: proxy,
		SourceVODStartSec:  42,
	}}

	source, startSec, isLocal := vodPreviewSource(p, "")
	if source != proxy || !isLocal || startSec != 0 {
		t.Errorf("proxy priority: source=%q start=%v local=%v, want %q/0/true", source, startSec, isLocal, proxy)
	}

	p.bundle.SourceVODProxyFile = filepath.Join(dir, "missing-proxy.mp4")
	source, startSec, isLocal = vodPreviewSource(p, "")
	if source != local || !isLocal || startSec != 42 {
		t.Errorf("local file: source=%q start=%v local=%v, want %q/42/true", source, startSec, isLocal, local)
	}

	p.bundle.SourceVODFile = filepath.Join(dir, "missing.mp4")
	source, startSec, isLocal = vodPreviewSource(p, "")
	if source != url || isLocal || startSec != 42 {
		t.Errorf("URL: source=%q start=%v local=%v, want %q/42/false", source, startSec, isLocal, url)
	}
}

func TestVODPreviewMockedFrameSyncsToTimeline(t *testing.T) {
	a := newVODPreviewApp(t)
	p := a.rep
	p.bundle.SourceVODStartSec = 10
	a.vodPreview.open = true
	a.vodPreview.sessionID = p.id
	a.vodPreview.attached = "mock-vod"
	a.vodPreview.source = "mock-vod"
	a.vodPreview.decoder = vod.NewPreviewDecoder("mock-vod")
	defer a.closeVODPreview()
	a.vodPreview.decoder.DecodeFrame = func(ctx context.Context, source string, sec float64) (*image.RGBA, error) {
		img := image.NewRGBA(image.Rect(0, 0, vod.PreviewWidth, vod.PreviewHeight))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i] = 230
			img.Pix[i+1] = 20
			img.Pix[i+2] = 230
			img.Pix[i+3] = 255
		}
		return img, nil
	}

	tt := ui.NewTester(a.View, 1100, 780)
	a.SeekTo(5000)
	wantKey := vod.PreviewFrameMs(vodPreviewTimeSec(p.bundle.SourceVODStartSec, 5000))
	deadline := time.Now().Add(3 * time.Second)
	for a.vodPreview.frameKey != wantKey || a.vodPreview.bitmap == nil {
		if time.Now().After(deadline) {
			t.Fatalf("no frame at key %d; key=%d bitmap=%v err=%q",
				wantKey, a.vodPreview.frameKey, a.vodPreview.bitmap != nil, a.vodPreview.err)
		}
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	tt.Frame()
	if got, want := a.vodPreview.frameSec, 15.0; got != want {
		t.Errorf("frameSec = %v, want %v", got, want)
	}
	if !tt.HasText("00:00:15") {
		t.Errorf("the panel does not show the synced VOD timestamp; texts: %q", tt.Texts())
	}
	if !tt.HasText("VOD") {
		t.Fatalf("the VOD panel is not painted; texts: %q", tt.Texts())
	}
	frame := tt.Image()
	if frame == nil {
		t.Fatal("the tester produced no image")
	}
	magenta := 0
	for y := 0; y < frame.Bounds().Dy(); y++ {
		for x := 0; x < frame.Bounds().Dx(); x++ {
			r, g, b, _ := frame.At(x, y).RGBA()
			if r>>8 > 180 && g>>8 < 90 && b>>8 > 180 {
				magenta++
				if magenta > 500 {
					break
				}
			}
		}
		if magenta > 500 {
			break
		}
	}
	if magenta <= 500 {
		t.Error("the mocked VOD frame was not painted in the panel")
	}
}
