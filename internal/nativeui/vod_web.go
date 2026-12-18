package nativeui

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/ingest"
)

// vodWebState is one embedded YouTube player. It is used instead of the frame
// grabber for YouTube VODs so playback is smooth and seeking is instant, the
// way RoundSeek's preview works. Non-YouTube sources keep the frame preview.
type vodWebState struct {
	web               *mygo.WebView
	replayID          string
	url               string
	err               string
	lastPoll          time.Time
	lastAppMs         float64
	lastWebMs         float64
	lastAppPlay       bool
	lastPollKnown     bool
	skipUntil         time.Time
	suppressPlayUntil time.Time
	stop              chan struct{}
	dirty             *atomic.Bool
}

func (a *App) ensureWorkspaceVODWeb(p *replaySession) {
	if p == nil || p.bundle == nil || a.win == nil {
		return
	}
	if a.vodWeb.web != nil && a.vodWeb.replayID == p.id {
		return
	}
	raw := strings.TrimSpace(p.bundle.SourceVODURL)
	if raw == "" {
		return
	}
	videoKey, parsedStart, _ := ingest.ParseVODTimestamp(raw)
	if !strings.HasPrefix(videoKey, "yt:") {
		return
	}
	videoID := strings.TrimPrefix(videoKey, "yt:")
	start := int(p.bundle.SourceVODStartSec)
	if start <= 0 {
		start = parsedStart
	}
	embedURL, err := vodWebPlayerURL(videoID, start)
	if err != nil {
		a.vodWeb.err = err.Error()
		return
	}
	a.destroyVODWeb()
	web, err := a.win.NewWebView(mygo.WebViewOptions{
		URL:             embedURL,
		BackgroundColor: "#000000",
	})
	if err != nil {
		a.vodWeb.err = err.Error()
		return
	}
	a.vodWeb = vodWebState{
		web:       web,
		replayID:  p.id,
		url:       embedURL,
		lastAppMs: -1,
		lastWebMs: -1,
		stop:      make(chan struct{}),
		dirty:     &atomic.Bool{},
	}
	go a.watchVODWeb(web, a.win, a.vodWeb.stop, a.vodWeb.dirty)
}

var vodVideoIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{6,}$`)

var (
	vodWebServerMu   sync.Mutex
	vodWebServerBase string
)

// ensureVODWebServer starts the tiny loopback origin that hosts the YouTube
// IFrame API wrapper. A direct youtube.com/embed navigation from WebView2 has
// no HTTP Referer and YouTube rejects it with error 153; a page on localhost
// gives the embed the referrer it expects and gives our native controls a
// stable JavaScript API.
func ensureVODWebServer() (string, error) {
	vodWebServerMu.Lock()
	defer vodWebServerMu.Unlock()
	if vodWebServerBase != "" {
		return vodWebServerBase, nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/player", handleVODWebPlayer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("YouTube プレビュー用サーバー: %w", err)
	}
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(ln) }()
	vodWebServerBase = "http://" + ln.Addr().String()
	return vodWebServerBase, nil
}

func vodWebPlayerURL(videoID string, startSec int) (string, error) {
	base, err := ensureVODWebServer()
	if err != nil {
		return "", err
	}
	if startSec < 0 {
		startSec = 0
	}
	q := url.Values{}
	q.Set("v", videoID)
	q.Set("start", strconv.Itoa(startSec))
	return base + "/player?" + q.Encode(), nil
}

func handleVODWebPlayer(w http.ResponseWriter, r *http.Request) {
	videoID := r.URL.Query().Get("v")
	if !vodVideoIDRe.MatchString(videoID) {
		http.Error(w, "bad video id", http.StatusBadRequest)
		return
	}
	startSec := 0
	if raw := r.URL.Query().Get("start"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			startSec = n
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(strings.NewReplacer(
		"__VIDEO_ID__", videoID,
		"__START_SEC__", strconv.Itoa(startSec),
	).Replace(vodWebPlayerHTML)))
}

const vodWebPlayerHTML = `<!doctype html>
<html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<style>
html,body{margin:0;width:100%;height:100%;overflow:hidden;background:#000}
#player{position:absolute;inset:0;width:100%;height:100%}
#player iframe{width:100%;height:100%;border:0}
</style></head>
<body><div id="player"></div>
<script src="https://www.youtube.com/iframe_api"></script>
<script>
var player = null;
var startSec = __START_SEC__;
var videoId = "__VIDEO_ID__";
window.__vodReady = false;
window.__vodError = 0;
function onYouTubeIframeAPIReady() {
  player = new YT.Player("player", {
    videoId: videoId,
    playerVars: {start: startSec, controls: 1, rel: 0, playsinline: 1, modestbranding: 1, iv_load_policy: 3, fs: 0, origin: window.location.origin},
    events: {
      onReady: function() { window.__vodReady = true; },
      onError: function(e) { window.__vodError = e.data || 1; }
    }
  });
}
function waitFor(pred, ms) {
  return new Promise(function(resolve) {
    var t0 = Date.now();
    (function tick() {
      if (pred() || Date.now() - t0 > ms) return resolve(pred());
      setTimeout(tick, 100);
    })();
  });
}
window.__vodState = function() {
  if (!player || !window.__vodReady) return [0, 1, 0, window.__vodError || 0];
  var s = player.getPlayerState();
  // Only state 1 is really playing. Buffering (3) and unstarted/cued states
  // must not look like playback, or a paused seek would start the app clock.
  var paused = (s === 1) ? 0 : 1;
  return [player.getCurrentTime() || 0, paused, 1, window.__vodError || 0];
};
window.__vodPlay = async function() {
  if (!player || !window.__vodReady) return -1;
  player.playVideo();
  var ok = await waitFor(function() { return player.getPlayerState() === 1; }, 1800);
  if (!ok) {
    player.mute();
    player.playVideo();
    ok = await waitFor(function() { return player.getPlayerState() === 1; }, 2500);
  }
  return ok ? 1 : 0;
};
window.__vodPause = function() {
  if (player && window.__vodReady) player.pauseVideo();
  return 1;
};
window.__vodSeek = function(sec) {
  if (player && window.__vodReady) player.seekTo(sec, true);
  return 1;
};
</script></body></html>`

func (a *App) destroyVODWeb() {
	if a.vodWeb.stop != nil {
		close(a.vodWeb.stop)
	}
	if a.vodWeb.web != nil {
		a.vodWeb.web.Destroy()
	}
	a.vodWeb = vodWebState{}
}

// watchVODWeb wakes the native view when the YouTube player's state changes
// on its own (its own controls clicked, or playback ending) while the app is
// otherwise idle. Without this a paused app would never run the 200 ms sync
// and clicks inside the embedded player would not reach the clock or map.
func (a *App) watchVODWeb(web *mygo.WebView, win *mygo.Window, stop <-chan struct{}, dirty *atomic.Bool) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		if web == nil || web.IsDestroyed() {
			return
		}
		if dirty != nil {
			dirty.Store(true)
		}
		if win != nil {
			func() {
				defer func() { _ = recover() }()
				win.Invalidate()
			}()
		}
	}
}

func (a *App) vodWebReady(p *replaySession) bool {
	return p != nil && a.vodWeb.web != nil && a.vodWeb.replayID == p.id
}

const vodWebStateJS = `(() => {
  return window.__vodState ? window.__vodState() : [];
})()`

func (a *App) vodWebCurrentSec() (float64, bool) {
	if a.vodWeb.web == nil {
		return 0, false
	}
	state, err := mygo.EvalAs[[]float64](a.vodWeb.web.Page(), vodWebStateJS)
	if err != nil || len(state) < 1 || state[0] <= 0 {
		return 0, false
	}
	return state[0], true
}

func (a *App) pauseVODWeb() {
	if a.vodWeb.web == nil {
		return
	}
	_, _ = mygo.EvalAs[float64](a.vodWeb.web.Page(), `(() => {
  return window.__vodPause ? window.__vodPause() : 1;
})()`)
}

// playVODWeb asks the embedded player to play. Browsers may refuse audible
// autoplay from a script; in that case it retries muted so the picture still
// moves and the viewer can unmute with YouTube's own volume control.
func (a *App) playVODWeb() bool {
	if a.vodWeb.web == nil {
		return false
	}
	result, err := mygo.EvalAs[float64](a.vodWeb.web.Page(), `(async () => {
  return window.__vodPlay ? await window.__vodPlay() : -1;
})()`)
	if err != nil {
		a.vodWeb.err = err.Error()
		return false
	}
	if result <= 0 {
		a.vodWeb.err = "YouTube プレビューを再生できませんでした"
		return false
	}
	a.vodWeb.err = ""
	return true
}

func (a *App) seekVODWeb(tMs float64) {
	if a.vodWeb.web == nil {
		return
	}
	sec := a.vodPreview.startSec + tMs/1000
	_, _ = mygo.EvalAs[float64](a.vodWeb.web.Page(), fmt.Sprintf(`(() => {
  return window.__vodSeek ? window.__vodSeek(%f) : 1;
})()`, sec))
	a.vodWeb.lastAppMs = tMs
	a.vodWeb.skipUntil = time.Now().Add(600 * time.Millisecond)
}

// syncWorkspaceVODWeb mirrors the embedded player and the match clock. The
// YouTube player is the source of truth for video position; app-initiated
// seeks and play/pause changes are pushed back into it.
func (a *App) syncWorkspaceVODWeb(c *ui.Context, p *replaySession) {
	if !a.vodWebReady(p) {
		return
	}
	now := c.Now()
	appChanged := a.vodWeb.lastPollKnown && a.vodWeb.lastAppMs >= 0 && math.Abs(p.tMs-a.vodWeb.lastAppMs) > 300
	playChanged := a.vodWeb.lastPollKnown && a.vodWeb.lastAppPlay != p.clock.isPlaying()
	dirty := a.vodWeb.dirty != nil && a.vodWeb.dirty.Swap(false)
	if !dirty && !a.vodWeb.lastPoll.IsZero() && now.Sub(a.vodWeb.lastPoll) < 200*time.Millisecond && !appChanged && !playChanged {
		return
	}
	a.vodWeb.lastPoll = now
	state, err := mygo.EvalAs[[]float64](a.vodWeb.web.Page(), vodWebStateJS)
	if err != nil || len(state) < 3 {
		return
	}
	if len(state) >= 4 && state[3] > 0 {
		a.vodWeb.err = fmt.Sprintf("YouTube エラー %d", int(state[3]))
	}
	start := a.vodPreview.startSec
	if start == 0 {
		start = p.bundle.SourceVODStartSec
	}
	webMs := (state[0] - start) * 1000
	if webMs < -1500 || webMs > p.durationMs+1500 {
		return
	}
	webPaused := state[1] != 0
	appPlaying := p.clock.isPlaying()
	if a.vodWeb.lastPollKnown {
		appMoved := a.vodWeb.lastAppMs >= 0 && math.Abs(p.tMs-a.vodWeb.lastAppMs) > 300
		if now.After(a.vodWeb.skipUntil) {
			if appMoved && math.Abs(webMs-p.tMs) > 700 {
				a.seekVODWeb(p.tMs)
				if !appPlaying {
					// YouTube can start playing a cued video when seekTo is
					// called. Suppress that for a moment, and keep it paused:
					// jumping to a round while paused must stay paused.
					a.vodWeb.suppressPlayUntil = now.Add(1500 * time.Millisecond)
				}
			} else if math.Abs(webMs-p.tMs) > 600 {
				p.clock.seek(webMs, now)
				p.prepare(webMs)
			}
		}
		switch {
		case a.vodWeb.lastAppPlay != appPlaying:
			// The app paused or resumed: mirror that to the YouTube iframe.
			if appPlaying {
				a.playVODWeb()
			} else {
				a.pauseVODWeb()
			}
		case webPaused && appPlaying:
			p.clock.pause(now)
			c.AnimationFrame()
		case !webPaused && !appPlaying && state[2] > 0:
			if now.Before(a.vodWeb.suppressPlayUntil) {
				a.pauseVODWeb()
			} else {
				p.clock.seek(webMs, now)
				p.clock.play(now)
				c.AnimationFrame()
			}
		}
	}
	a.vodWeb.lastAppPlay = p.clock.isPlaying()
	a.vodWeb.lastAppMs = p.tMs
	a.vodWeb.lastWebMs = webMs
	a.vodWeb.lastPollKnown = true
}

func (a *App) captureVODWebHUD() (*image.RGBA, bool) {
	if a.vodWeb.web == nil {
		return nil, false
	}
	raw, err := a.vodWeb.web.CapturePage()
	if err != nil || len(raw) == 0 {
		return nil, false
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, false
	}
	b := img.Bounds()
	frame := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(frame, frame.Bounds(), img, b.Min, draw.Src)
	return cropWorkspaceHUD(frame)
}
