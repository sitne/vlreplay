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
	web           *mygo.WebView
	replayID      string
	url           string
	err           string
	lastPoll      time.Time
	lastAppMs     float64
	lastWebMs     float64
	lastAppPlay   bool
	lastPollKnown bool
	skipUntil     time.Time
	outOfRange    bool
	muted         bool
	// settlePaused is set when the app seeks while paused. YouTube may begin
	// playing a cued video on seekTo(); until the target position is observed
	// paused (or seekDeadline passes) the old web position is never adopted
	// back into the app clock, and any web autoplay is paused again.
	settlePaused bool
	seekTargetMs float64
	seekDeadline time.Time
	// holdPausedUntil is a short guard after an app-initiated pause or paused
	// seek. YouTube reports the old playing state for a poll or two, and may
	// auto-play after a cued seek; while the guard is live, web playback is
	// paused again instead of being mistaken for the user pressing play.
	holdPausedUntil time.Time
	lastAppRate     float64
	rateSyncUntil   time.Time
	stop            chan struct{}
	dirty           *atomic.Bool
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
		web:         web,
		replayID:    p.id,
		url:         embedURL,
		lastAppMs:   -1,
		lastWebMs:   -1,
		lastAppRate: 1,
		stop:        make(chan struct{}),
		dirty:       &atomic.Bool{},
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
  var muted = 1;
  try { muted = player.isMuted() ? 1 : 0; } catch (e) {}
  var rate = 1;
  try { rate = player.getPlaybackRate() || 1; } catch (e) {}
  return [player.getCurrentTime() || 0, paused, 1, window.__vodError || 0, muted, rate, s];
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
window.__vodSetRate = function(rate) {
  if (!player || !window.__vodReady) return 0;
  var allowed = [0.25, 0.5, 1, 1.5, 2];
  var best = 1;
  var bestDist = Math.abs(rate - 1);
  for (var i = 0; i < allowed.length; i++) {
    var d = Math.abs(rate - allowed[i]);
    if (d < bestDist) { best = allowed[i]; bestDist = d; }
  }
  try { player.setPlaybackRate(best); } catch (e) { return 0; }
  return best;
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

// vodWebSnapshot is the embedded player's state decoded into the fields the
// sync reasons about. Keeping the decoding in one place lets tests pin the
// "not loaded yet is not out of range" rule that a bare currentTime cannot
// express: before the iframe is ready currentTime is 0, which is far below a
// VOD that starts at 06:01:18.
type vodWebSnapshot struct {
	ms      float64
	paused  bool
	ready   bool
	errCode int
	muted   bool
	rate    float64
	// state is YouTube's raw player state (1 playing, 2 paused, 3 buffering,
	// 0 ended, 5 cued, -1 unstarted). hasState is false for older/short
	// payloads. Buffering is why a paused seek must not be considered
	// finished: currentTime reaches the target while state is still 3, and
	// playback begins right after.
	state    int
	hasState bool
}

func parseVODWebState(state []float64, startSec float64) (vodWebSnapshot, bool) {
	if len(state) < 3 {
		return vodWebSnapshot{}, false
	}
	s := vodWebSnapshot{
		ms:     (state[0] - startSec) * 1000,
		paused: state[1] != 0,
		ready:  state[2] > 0,
		rate:   1,
	}
	if len(state) >= 4 {
		s.errCode = int(state[3])
	}
	if len(state) >= 5 {
		s.muted = state[4] > 0
	}
	if len(state) >= 6 && state[5] > 0 {
		s.rate = state[5]
	}
	if len(state) >= 7 {
		s.state = int(state[6])
		s.hasState = true
	}
	return s, true
}

// playing is true only for YouTube's state 1. Buffering and unstarted are not
// "playing" even though the wrapper's legacy paused flag lumps them together;
// the raw state is the authoritative check for the app-clock transitions.
func (s vodWebSnapshot) playing() bool { return s.ready && !s.paused }

// settledPaused is true for a true pause/end/cue, not for buffering. Only a
// settled pause ends a paused-seek settling window or pauses the app clock.
func (s vodWebSnapshot) settledPaused() bool {
	return s.paused && (!s.hasState || s.state != 3)
}

// inReplayRange reports whether the player is showing a position the replay
// can map. A not-yet-ready player has no position at all and is never "out of
// range"; errors are reported by the error field instead of the range hint.
func (s vodWebSnapshot) inReplayRange(durationMs float64) bool {
	return s.ready && s.ms >= -1500 && s.ms <= durationMs+1500
}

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
	a.vodWeb.seekTargetMs = tMs
	a.vodWeb.skipUntil = time.Now().Add(1500 * time.Millisecond)
}

// setVODWebRate mirrors the app's playback speed to YouTube. YouTube supports
// 0.25–2x; the speed picker removes 4x while the embed is active, and the JS
// side clamps to the nearest supported rate as a second line of defence.
func (a *App) setVODWebRate(rate float64) {
	if a.vodWeb.web == nil {
		return
	}
	_, _ = mygo.EvalAs[float64](a.vodWeb.web.Page(), fmt.Sprintf(`(() => {
  return window.__vodSetRate ? window.__vodSetRate(%f) : 0;
})()`, rate))
}

// webPlaybackSpeedLabels are the playback speeds YouTube's iframe supports
// (0.25–2x). 4x stays available for the frame-preview player only.
var webPlaybackSpeedLabels = []string{"0.25x", "0.5x", "1x", "1.5x", "2x"}

// beginPausedSeek remembers that the app asked for a seek while paused.
// YouTube can begin playing a cued video on seekTo(); sync keeps pausing that
// unwanted autoplay and refuses to adopt the old web position until the seek
// target is actually observed (or the 4 s deadline passes).
func (a *App) beginPausedSeek(now time.Time) {
	a.vodWeb.settlePaused = true
	a.vodWeb.seekDeadline = now.Add(4 * time.Second)
	a.vodWeb.holdPausedUntil = now.Add(2500 * time.Millisecond)
}

// playVODWebAligned starts the embedded player and anchors the app clock to
// where the video actually started. playVODWeb may wait for autoplay or a
// muted retry; without this re-anchor the app clock would already be seconds
// ahead when playback begins.
func (a *App) playVODWebAligned(c *ui.Context, p *replaySession) bool {
	if !a.playVODWeb() {
		return false
	}
	now := c.Now()
	if sec, ok := a.vodWebCurrentSec(); ok {
		start := a.vodPreview.startSec
		if start == 0 {
			start = p.bundle.SourceVODStartSec
		}
		webMs := (sec - start) * 1000
		if webMs >= 0 && webMs <= float64(p.durationMs) {
			p.clock.seek(webMs, now)
			p.prepare(webMs)
		}
	}
	return true
}

// syncWorkspaceVODWeb mirrors the embedded player and the match clock. The
// YouTube player is the source of truth for video position; app-initiated
// seeks and play/pause changes are pushed back into it.
func (a *App) syncWorkspaceVODWeb(c *ui.Context, p *replaySession) {
	if !a.vodWebReady(p) {
		return
	}
	now := c.Now()
	appPlaying := p.clock.isPlaying()
	appRate := p.clock.playbackSpeed()
	if appRate > 2 {
		appRate = 2
		p.clock.setSpeed(2, now)
		p.speedText = "2x"
	}
	appChanged := a.vodWeb.lastPollKnown && a.vodWeb.lastAppMs >= 0 && math.Abs(p.tMs-a.vodWeb.lastAppMs) > 300
	playChanged := a.vodWeb.lastPollKnown && a.vodWeb.lastAppPlay != appPlaying
	dirty := a.vodWeb.dirty != nil && a.vodWeb.dirty.Swap(false)
	if !dirty && !a.vodWeb.lastPoll.IsZero() && now.Sub(a.vodWeb.lastPoll) < 200*time.Millisecond && !appChanged && !playChanged {
		return
	}
	a.vodWeb.lastPoll = now
	state, err := mygo.EvalAs[[]float64](a.vodWeb.web.Page(), vodWebStateJS)
	if err != nil {
		return
	}
	start := a.vodPreview.startSec
	if start == 0 {
		start = p.bundle.SourceVODStartSec
	}
	snap, ok := parseVODWebState(state, start)
	if !ok {
		return
	}
	if snap.errCode > 0 {
		a.vodWeb.err = fmt.Sprintf("YouTube エラー %d", snap.errCode)
	} else if strings.HasPrefix(a.vodWeb.err, "YouTube エラー") {
		a.vodWeb.err = ""
	}
	a.vodWeb.muted = snap.muted
	if !snap.ready {
		// Loading (or an error before ready): currentTime is 0, which is not a
		// position. Never turn that into the out-of-range hint.
		a.vodWeb.outOfRange = false
		return
	}
	appMoved := a.vodWeb.lastPollKnown && a.vodWeb.lastAppMs >= 0 && math.Abs(p.tMs-a.vodWeb.lastAppMs) > 300
	if !snap.inReplayRange(float64(p.durationMs)) {
		// A native YouTube scrub can land outside the analysed part of the VOD
		// (the embed is the whole broadcast, the replay is one window in it).
		// Do not move the clock or map there; the VOD pane explains the
		// mismatch. If the app itself then moves (round list, timeline, keys),
		// bring the embed back to the app instead of leaving it stranded.
		a.vodWeb.outOfRange = true
		if appMoved && math.Abs(snap.ms-p.tMs) > 700 {
			a.seekVODWeb(p.tMs)
			if !appPlaying {
				a.beginPausedSeek(now)
			}
			a.vodWeb.outOfRange = false
		}
		a.vodWeb.lastAppPlay = appPlaying
		a.vodWeb.lastAppMs = p.tMs
		a.vodWeb.lastPollKnown = true
		return
	}
	a.vodWeb.outOfRange = false
	webMs := snap.ms
	if a.vodWeb.settlePaused {
		// Only a paused web at the target completes a paused seek. If YouTube
		// auto-started near the target, keep settlePaused so the switch below
		// pauses it before the app clock can resume.
		if snap.settledPaused() && math.Abs(webMs-a.vodWeb.seekTargetMs) <= 600 {
			a.vodWeb.settlePaused = false
		} else if now.After(a.vodWeb.seekDeadline) {
			a.vodWeb.settlePaused = false
		}
	}
	if a.vodWeb.lastPollKnown && math.Abs(appRate-a.vodWeb.lastAppRate) > 0.01 {
		// The app changed speed: push it to YouTube and ignore YouTube's old
		// rate for a moment while setPlaybackRate takes effect.
		a.setVODWebRate(appRate)
		a.vodWeb.lastAppRate = appRate
		a.vodWeb.rateSyncUntil = now.Add(1500 * time.Millisecond)
	} else if a.vodWeb.lastPollKnown && snap.rate > 0 &&
		math.Abs(snap.rate-appRate) > 0.01 && now.After(a.vodWeb.rateSyncUntil) {
		// The speed was chosen in YouTube's own menu: adopt it.
		p.clock.setSpeed(snap.rate, now)
		p.speedText = fmt.Sprintf("%gx", snap.rate)
		a.vodWeb.lastAppRate = snap.rate
	}
	if a.vodWeb.lastPollKnown {
		if now.After(a.vodWeb.skipUntil) {
			if appMoved && math.Abs(webMs-p.tMs) > 700 {
				a.seekVODWeb(p.tMs)
				if !appPlaying {
					a.beginPausedSeek(now)
				}
			} else if !a.vodWeb.settlePaused && math.Abs(webMs-p.tMs) > 600 {
				p.clock.seek(webMs, now)
				p.prepare(webMs)
			}
		}
		switch {
		case a.vodWeb.lastAppPlay != appPlaying:
			// The app paused or resumed: mirror that to the YouTube iframe.
			if appPlaying {
				a.vodWeb.holdPausedUntil = time.Time{}
				if a.playVODWebAligned(c, p) {
					c.AnimationFrame()
				}
			} else {
				a.pauseVODWeb()
				a.vodWeb.holdPausedUntil = now.Add(1200 * time.Millisecond)
			}
		case snap.settledPaused() && appPlaying:
			p.clock.pause(now)
			c.AnimationFrame()
		case snap.playing() && !appPlaying:
			if a.vodWeb.settlePaused || now.Before(a.vodWeb.holdPausedUntil) {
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
