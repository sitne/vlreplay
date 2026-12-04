package nativeui

// Video export for the native replay screen: the 書き出し dialog (範囲/解像度/
// FPS/品質/options), the offscreen renderer that paints one frame at a time, and
// the worker that encodes those frames into an MP4 through
// internal/videoexport's ffmpeg session — the same Manager the WebView app's
// browser→Go export flow drives.
//
// Threading model
//
// The renderer runs off the UI thread, so everything it needs is captured on the
// UI thread first (buildExportSnapshot): the bundle pointer, the map asset and a
// bitmap of its own, one icon bitmap per player, the round drawings, the title
// and the per-frame timeline. The snapshot owns those bitmaps, so the worker
// never paints a ui.Bitmap the interactive screen is also painting (ui.Bitmap
// keeps per-renderer state). The bundle is the one shared value: the worker
// samples FrameStateAt under App.exportMu, prepare takes the same lock, and
// playback is paused for the duration of the export (see replayView), so the
// pose/movement caches behind FrameStateAt are never sampled from two threads.
// The worker reports with a channel the UI polls once per frame (pumpExport),
// which keeps a 1080p60 export cancellable and progressing without the UI
// thread ever doing JPEG or ffmpeg work.

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/videoexport"
)

// Export pipeline constants.
const (
	// exportJPEGQuality is the JPEG quality of one rendered frame. It matches
	// the WebView overlay's canvas.toBlob(off, 0.9).
	exportJPEGQuality = 90
	// exportEventBuffer is the worker→UI event channel's buffer. Progress events
	// are dropped when it is full (a later one supersedes them); the terminal
	// event blocks, so the worker cannot outrun the UI's polling forever.
	exportEventBuffer = 128
	// exportTimelineCountLimit bounds the dialog's frame-count walk: one frame
	// past the manager's cap is enough for the dialog and the frame-cap check to
	// know a range is too long, and it keeps a corrupt bundle with a huge end
	// time from spinning the UI.
	exportTimelineCountLimit = videoexport.MaxDurationFrames + 1
)

// exportRangeMode is the dialog's 範囲 choice.
type exportRangeMode int

const (
	exportRangeCurrent exportRangeMode = iota
	exportRangeAll
	exportRangeCustom
)

// exportBuyMode is the dialog's 購入フェーズ choice: where a round's export
// starts and how fast it steps through the buy phase, as BuyPhaseMode in
// src/lib/exportRenderer.ts. Its zero value is React's default (skip2s).
type exportBuyMode int

const (
	exportBuySkip2s exportBuyMode = iota
	exportBuyFast3x
	exportBuyNormal
)

// exportBuyModeChoice is one 購入フェーズ radio: its mode and the dialog's
// label and hint. The labels are React's (VideoExportOverlay.tsx:720-727).
type exportBuyModeChoice struct {
	mode  exportBuyMode
	label string
	hint  string
}

// exportBuyModes are the 購入フェーズ choices, in React's order.
var exportBuyModes = []exportBuyModeChoice{
	{exportBuySkip2s, "開始2秒前から（推奨）", "ラウンド開始の2秒前から書き出す"},
	{exportBuyFast3x, "3倍速で早送り", "購入フェーズだけ3倍速で早送りする"},
	{exportBuyNormal, "通常通り含める", "購入フェーズも等速で含める"},
}

// exportSpeedChoices are the dialog's 再生速度 choices, as React's [1, 1.5, 2].
var exportSpeedChoices = []float64{1, 1.5, 2}

// exportDefaultSpeed is React's default export speed (VideoExportOverlay's
// useState(2)): the timeline steps twice as fast, so the exported clip is half
// the replay's length unless the speed is changed.
const exportDefaultSpeed = 2.0

// exportTimelineClipTailMs is how long React keeps exporting after a round's
// post-round start: clipEnd = min(endMs, postRoundMs + 3200 ms).
const exportTimelineClipTailMs = 3200

// exportSkipBuyMs is how far before the buy phase's end the skip2s mode starts.
const exportSkipBuyMs = 2000

// exportSize is one selectable output resolution, in the order internal/
// videoexport allows.
type exportSize struct {
	width, height int
	label         string
}

// exportSizes are the dialog's 解像度 buttons: the manager's allowed sizes, with
// the labels the WebView overlay uses.
var exportSizes = []exportSize{
	{1280, 720, "720p (1280×720)"},
	{1920, 1080, "1080p (1920×1080)"},
	{1080, 1080, "1080×1080 (1:1)"},
}

// exportQuality is one 品質 preset: the manager's preset name plus the dialog's
// label and hint. The CRF values mirror internal/videoexport.
type exportQuality struct {
	name, label, hint string
}

// exportQualities are the dialog's 品質 buttons, in the manager's order.
var exportQualities = []exportQuality{
	{"discord", "軽量", "Discord 向け (CRF 24)"},
	{"balanced", "標準", "バランス (CRF 21)"},
	{"high", "高画質", "高ビットレート (CRF 18)"},
}

// exportFPSChoices are the dialog's frame rates, in order (EXP-8: the manager
// only encodes 24 and 30, so both choices are ones it accepts — React exports
// at a fixed 30). A rate the manager's Capabilities().FPS does not list stays
// visible but disabled (see exportFPSSupported).
var exportFPSChoices = []int{30, 24}

// exportPhase is where the dialog's export is.
type exportPhase int

const (
	exportIdle exportPhase = iota
	exportRendering
	exportFinalizing
	exportDone
	exportFailed
)

// busy reports whether an export is running, i.e. the worker is between Start
// and Finish (or about to be).
func (p exportPhase) busy() bool { return p == exportRendering || p == exportFinalizing }

// exportSettings are the dialog's choices at the moment an export starts.
type exportSettings struct {
	rangeMode exportRangeMode
	// fromRound and toRound are the 範囲指定 rounds, 0-based and inclusive.
	// Only exportRangeCustom reads them; the span resolver clamps and swaps
	// them, so a stale value can never produce an invalid request.
	fromRound, toRound int
	// buyMode and speed shape the timeline (see exportFramePoints).
	buyMode exportBuyMode
	speed   float64
	width   int
	height  int
	fps     int
	quality string
	// defName and atkName are the team names the burned-in scoreboard shows
	// (EXP-9): the names of the teams that started the match on defence and on
	// attack. A side switch swaps which one the HUD prints next to a score.
	defName, atkName string
	includeDrawings  bool
	includeHUD       bool
	includeKillFeed  bool
}

// exportState is the dialog's state. It lives on App, so it survives frames,
// MyGo's second build pass and closing/reopening the dialog.
type exportState struct {
	open bool
	caps videoexport.Capabilities

	rangeMode exportRangeMode
	// fromRound and toRound are the 範囲指定 inputs, 1-based as React's number
	// inputs are; 0 means "not set yet", which SetExportOpen fills with the
	// bundle's first and last round.
	fromRound, toRound float64
	buyMode            exportBuyMode
	speed              float64
	defName, atkName   string
	size               int
	fps                int
	quality            int
	includeDrawings    bool
	includeHUD         bool
	includeKillFeed    bool

	// preview is the dialog's live preview (EXP-2): the replay-time cursor its
	// transport moves and the renderer state it paints from.
	preview exportPreview

	// pendingStart asks the next frame's applyPending to capture the snapshot
	// and start the worker, so the frame that handled the click does not also
	// pause playback and decode bitmaps. startSpan is the span the click
	// resolved, so a 現在のラウンド export keeps the round the user was
	// previewing even if a preview tick runs before the next frame.
	pendingStart bool
	startSpan    exportSpan

	phase   exportPhase
	errMsg  string
	done    int
	total   int
	current float64 // the frame's replay time in ms
	started time.Time

	// The result of the last finished export.
	name      string
	path      string
	sizeBytes int64
	frames    int
	savedTo   string
	saveErr   string
	saveBusy  bool

	// exportID is the live manager session, cancel the UI's cancel signal and
	// events the worker's progress channel. None of them is persisted UI state.
	exportID string
	cancel   atomic.Bool
	events   chan exportEvent
}

// exportPreview is the export dialog's live preview (EXP-2), the native
// counterpart of the preview canvas and toolbar in VideoExportOverlay.tsx
// (:160-264,266-338,551-658): a replay-time cursor the transport moves inside the
// configured range, a preview clock independent of the main replay's, and the
// renderer state the preview paints from.
//
// Threading: the preview paints on the UI thread, inside the dialog's paint pass,
// so it shares the interactive session's bitmaps (the export worker gets its own
// copy of them instead). It never runs while a real export does: pumpExportPreview
// pauses it and exportPreviewFrameState refuses to build a frame, so the worker
// is the only thing sampling the bundle.
type exportPreview struct {
	// playing runs the preview clock: pumpExportPreview advances ms by the
	// frame's elapsed wall time times the configured export speed, as React's
	// preview plays the clip (dt * exportSpeed).
	playing bool
	// ms is the preview's replay time in milliseconds, kept inside the
	// configured range by previewSeek/pumpExportPreview.
	ms float64
	// lastTick is the frame time of the last advance, so resuming after a pause
	// does not jump by the time the preview stood still.
	lastTick time.Time
	// hideUI hides the settings half of the dialog (H), leaving the preview and
	// its transport, so the frame gets the room. React's H hides the whole
	// overlay chrome; the native dialog keeps the header and footer usable.
	hideUI bool

	// point is the export timeline frame nearest ms: what the preview paints and
	// the transport labels. It is resolved once per UI frame by
	// pumpExportPreview.
	point   exportFramePoint
	pointOK bool

	// snapshot and frame are the renderer state the preview paints, cached
	// between paints and rebuilt only when their keys change: the preview never
	// decodes or allocates a bitmap per frame.
	snapshot    *exportSnapshot
	snapshotKey string
	frame       *exportFrame
	frameKey    string

	// rect is where the last paint drew the preview, in window coordinates. It
	// is the hook the pixel tests compare the window image against.
	rect ui.Rect
	// layout is the dialog's measured layout from the last build, kept so the
	// tests can assert the preview and the settings fit the window.
	layout exportModalLayout
}

// exportEventKind is what the worker tells the UI.
type exportEventKind int

const (
	exportEventProgress exportEventKind = iota
	exportEventFinished
	exportEventFailed
	exportEventCancelled
)

// exportEvent is one worker→UI message. Progress events carry the frame
// counters; the terminal ones carry the result or the manager's error text.
type exportEvent struct {
	kind      exportEventKind
	done      int
	total     int
	currentMs float64
	name      string
	path      string
	sizeBytes int64
	frames    int
	err       string
}

// exportBackend is the slice of *videoexport.Manager the dialog drives, as an
// interface so the dialog's tests can fake ffmpeg availability and the encoder.
// Production points at App.exports (see New).
type exportBackend interface {
	Capabilities() videoexport.Capabilities
	Start(width, height, fps int, quality, filenameHint string) (*videoexport.StartResult, error)
	WriteFrames(id string, payload []byte, frameCount int) (*videoexport.FrameResult, error)
	Finish(id string) (*videoexport.FinishResult, error)
	Cancel(id string) error
	DownloadPath(id string) (path string, name string, err error)
	Dir() string
}

// exportSpan is the replay time span one range choice covers.
type exportSpan struct {
	startMs, endMs float64
	firstRound     int
	lastRound      int
	ok             bool
}

// exportFramePoint is one frame of the export timeline: its replay time and the
// round it belongs to.
type exportFramePoint struct {
	roundIdx int
	tMs      float64
}

// exportDrawing is one round's tactical drawings, copied for the worker. A
// ruler is a mark among the annotations, so the snapshot needs no separate slot
// for it.
type exportDrawing struct {
	annotations []session.TacticalAnnotation
}

// exportSnapshot is everything one export needs, captured on the UI thread
// before the worker starts. Nothing in it is written by the UI after the worker
// starts: scene is the worker's own replaySession (map asset, export-owned
// bitmaps, drawings), and frames is the precomputed timeline.
type exportSnapshot struct {
	settings     exportSettings
	width        int
	height       int
	fps          int
	quality      string
	filenameHint string
	title        string
	mapName      string
	bundle       *replay.Bundle
	span         exportSpan
	frames       []exportFramePoint

	scene    *replaySession
	drawings map[int]exportDrawing
	// customNames are the name overrides the frames' visuals apply (the bundle's
	// default names under the open session's custom names).
	customNames map[string]string
	// feedArt is the kill feed's decoded art (killfeed.go), captured with the
	// snapshot's own bitmaps so the worker paints its own copy of the portraits
	// and weapon icons rather than the interactive cache's.
	feedArt *killFeedArt
	// lock is App.exportMu, taken while the worker samples the bundle.
	lock *sync.Mutex
	// theme is the snapshot's own theme, so the renderer never reads App state.
	theme *ui.Theme
}

// resetExportDefaults sets the dialog's defaults: the current round, the
// skip2s buy mode and 2× speed React starts with, 720p, the first supported
// frame rate, the lightest quality and all three overlays on.
func (a *App) resetExportDefaults() {
	st := &a.export
	st.rangeMode = exportRangeCurrent
	st.fromRound, st.toRound = 0, 0
	st.buyMode = exportBuySkip2s
	st.speed = exportDefaultSpeed
	st.defName, st.atkName = "", ""
	st.size = 0
	st.fps = exportFPSChoices[0]
	st.quality = 0
	st.includeDrawings = true
	st.includeHUD = true
	st.includeKillFeed = true
}

// SetExportOpen opens or closes the video-export dialog, loading the encoder's
// capabilities when it opens. It is exported so the desktop integration (or a
// startup flag) can open the dialog without a click, as SetPickerOpen does for
// the library picker. Closing a running export cancels it, as the WebView
// overlay's ← 通常表示に戻る does (EXP-16): the worker notices between frames
// and cleans up its ffmpeg session.
func (a *App) SetExportOpen(open bool) {
	st := &a.export
	if open {
		st.caps = a.exportCapabilities()
		// The export dialog, the library picker and the help/settings/player
		// dialogs are all full-window modals: only one of them shows at a time.
		a.picker.open = false
		a.pickerDismissed()
		a.help.open = false
		a.settingsPane.open = false
		a.player.open = false
		// React pauses playback when the export overlay opens (App.tsx:180-183),
		// and so does the native preview: 現在のラウンド then names the round the
		// user was watching instead of following the replay behind the dialog.
		if p := a.rep; p != nil {
			p.clock.pause(time.Now())
		}
		// React's 範囲指定 inputs start at the first and last round; a range
		// left over from a replay with more rounds is clamped here.
		if p := a.rep; p != nil && p.bundle != nil && len(p.bundle.Rounds) > 0 {
			last := float64(len(p.bundle.Rounds))
			if st.fromRound < 1 {
				st.fromRound = 1
			}
			if st.toRound < 1 || st.toRound > last {
				st.toRound = last
			}
			if st.fromRound > st.toRound {
				st.fromRound = 1
			}
		}
		a.resetExportPreview()
	} else {
		// Closing cancels a running export (EXP-16), as the React overlay does:
		// the dialog closes and the worker stops at its next frame.
		a.requestExportCancel()
		// The preview clock is the dialog's: it stops with it (EXP-2), and its
		// cached frame goes, so nothing keeps a stale picture alive.
		a.clearExportPreview()
		st.errMsg = ""
	}
	st.open = open
}

// exportCapabilities reads the encoder's capabilities, reporting "no ffmpeg"
// for an App built without an export backend (a hand-built test session).
func (a *App) exportCapabilities() videoexport.Capabilities {
	if a.exportAPI == nil {
		return videoexport.Capabilities{}
	}
	return a.exportAPI.Capabilities()
}

// exportFPSSupported reports whether the encoder accepts fps.
func exportFPSSupported(caps videoexport.Capabilities, fps int) bool {
	for _, f := range caps.FPS {
		if f == fps {
			return true
		}
	}
	return false
}

// exportDefaultFPS is the frame rate the dialog starts at: the first supported
// choice, or the manager's first rate when none of the choices is supported.
func exportDefaultFPS(caps videoexport.Capabilities) int {
	for _, fps := range exportFPSChoices {
		if exportFPSSupported(caps, fps) {
			return fps
		}
	}
	if len(caps.FPS) > 0 {
		return caps.FPS[0]
	}
	return exportFPSChoices[0]
}

// currentSettings reads the dialog's choices, clamping each index so a stale
// state (or a hand-built App) still produces a valid request. The 範囲指定
// inputs are converted from the dialog's 1-based floats to 0-based round
// indexes; the span resolver clamps them against the bundle.
func (st *exportState) currentSettings() exportSettings {
	size := exportSizes[0]
	if st.size >= 0 && st.size < len(exportSizes) {
		size = exportSizes[st.size]
	}
	quality := exportQualities[0]
	if st.quality >= 0 && st.quality < len(exportQualities) {
		quality = exportQualities[st.quality]
	}
	fps := st.fps
	if fps <= 0 {
		fps = exportFPSChoices[0]
	}
	return exportSettings{
		rangeMode: st.rangeMode,
		fromRound: exportRoundInput(st.fromRound),
		toRound:   exportRoundInput(st.toRound),
		buyMode:   st.buyMode,
		speed:     exportSpeedOrDefault(st.speed),
		width:     size.width,
		height:    size.height,
		fps:       fps,
		quality:   quality.name,
		// The scoreboard trims the names itself, as React's drawScoreboard
		// does, so the snapshot carries exactly what the user typed.
		defName:         st.defName,
		atkName:         st.atkName,
		includeDrawings: st.includeDrawings,
		includeHUD:      st.includeHUD,
		includeKillFeed: st.includeKillFeed,
	}
}

// exportRoundInput converts one 範囲指定 input (1-based, 0 = unset) to the
// 0-based round index the span resolver clamps.
func exportRoundInput(value float64) int {
	if !finite(value) || value < 1 {
		return 0
	}
	return int(value) - 1
}

// exportSpeedOrDefault normalizes the dialog's speed: an unset or invalid
// value is React's 2×, and the speed never drops below 1× (a slower export
// would only replay the same frames for longer).
func exportSpeedOrDefault(speed float64) float64 {
	if !finite(speed) || speed <= 0 {
		return exportDefaultSpeed
	}
	if speed < 1 {
		return 1
	}
	return speed
}

// exportSpeedLabel is the speed label React's ExportMeta.speedLabel burns into
// the video: empty at 1× and "1.5x"/"2x" otherwise.
func exportSpeedLabel(speed float64) string {
	speed = exportSpeedOrDefault(speed)
	if speed == 1 {
		return ""
	}
	return strconv.FormatFloat(speed, 'g', -1, 64) + "x"
}

// exportSpanAtMode returns the span the dialog's 範囲 choice covers at tMs:
// the round showing (現在), every round (全体), or the 範囲指定 rounds
// (custom). The span's round range is what the timeline builder walks; its
// times drive the progress read-out, the filename and an explicit sub-round
// span a test (or the capture hook) may ask for.
func exportSpanAtMode(b *replay.Bundle, tMs float64, s exportSettings) exportSpan {
	if s.rangeMode == exportRangeCustom {
		return exportSpanRounds(b, s.fromRound, s.toRound)
	}
	return exportSpanAt(b, tMs, s.rangeMode)
}

// exportSpanRounds returns the span covering rounds first..last (0-based,
// inclusive), clamped into the bundle and swapped when they are reversed, as
// React's range memo does.
func exportSpanRounds(b *replay.Bundle, first, last int) exportSpan {
	if b == nil || len(b.Rounds) == 0 {
		return exportSpan{}
	}
	lo, hi := first, last
	if lo > hi {
		lo, hi = hi, lo
	}
	if lo < 0 {
		lo = 0
	}
	if hi >= len(b.Rounds) {
		hi = len(b.Rounds) - 1
	}
	if lo > hi {
		return exportSpan{}
	}
	start := float64(b.Rounds[lo].ResetMs)
	end := float64(b.Rounds[hi].EndMs)
	if hi == len(b.Rounds)-1 {
		if total := b.TotalDuration(); total > end {
			end = total
		}
	}
	return normalizeSpan(start, end, lo, hi)
}

// exportSpanAt returns the span the range choice covers at tMs: the round
// showing, or every round from the first reset to the last round's end.
func exportSpanAt(b *replay.Bundle, tMs float64, mode exportRangeMode) exportSpan {
	if b == nil || len(b.Rounds) == 0 {
		return exportSpan{}
	}
	if mode == exportRangeAll || mode == exportRangeCustom {
		return exportSpanRounds(b, 0, len(b.Rounds)-1)
	}
	ri := replay.FindRoundIndexAtTime(b.Rounds, tMs)
	round := &b.Rounds[ri]
	return normalizeSpan(float64(round.ResetMs), float64(round.EndMs), ri, ri)
}

// exportSpanFor is the span the dialog works over: the 範囲 choice resolved at
// the preview's cursor. 現在のラウンド follows the preview's own round, so the
// transport's 前R/次R can browse the replay in that mode, exactly as React's
// range memo follows its preview's current round (:350-356); the whole-replay
// and 範囲指定 choices do not depend on the cursor. Everything that must agree
// on the range (the estimate, the preview, the frame-cap check and the export
// itself) resolves it here, so starting an export always uses the range the
// dialog showed, from the range's start rather than from the cursor.
func (a *App) exportSpanFor(p *replaySession, s exportSettings) exportSpan {
	if p == nil || p.bundle == nil {
		return exportSpan{}
	}
	tMs := p.clock.T()
	if a.export.open {
		tMs = a.export.preview.ms
	}
	return exportSpanAtMode(p.bundle, tMs, s)
}

// exportClampMs clamps t into [lo, hi], reporting lo for a non-finite t and
// keeping a degenerate range at lo.
func exportClampMs(t, lo, hi float64) float64 {
	if !finite(t) {
		return lo
	}
	if hi < lo {
		hi = lo
	}
	if t < lo {
		return lo
	}
	if t > hi {
		return hi
	}
	return t
}

// normalizeSpan makes a span usable: a finite, non-negative start and a strictly
// positive length (a round whose end is missing still exports one second, so a
// broken bundle yields one frame rather than an empty request).
func normalizeSpan(start, end float64, first, last int) exportSpan {
	if !finite(start) || start < 0 {
		start = 0
	}
	if !finite(end) || end <= start {
		end = start + 1000
	}
	return exportSpan{
		startMs:    start,
		endMs:      end,
		firstRound: first,
		lastRound:  last,
		ok:         true,
	}
}

// exportDuration is the running time of frames frames at fps, in seconds.
func exportDuration(frames, fps int) float64 {
	if fps <= 0 {
		return 0
	}
	return float64(frames) / float64(fps)
}

// exportBuyClipStart is where a round's export begins for a buy mode: the
// round reset, or, in skip2s mode, two seconds before the buy phase ends — but
// never before the reset, as buildExportTimeline's
// `Math.max(r.resetMs, r.buyEndMs - 2000)` does.
func exportBuyClipStart(r *replay.Round, mode exportBuyMode) float64 {
	reset := float64(r.ResetMs)
	if mode != exportBuySkip2s {
		return reset
	}
	start := float64(r.BuyEndMs) - exportSkipBuyMs
	if start < reset {
		start = reset
	}
	return start
}

// exportRoundClipEnd is React's clipEnd for a round: the round's end, or 3.2 s
// after its post-round starts when that is sooner, so the clip keeps a beat of
// the post-round and drops the rest.
func exportRoundClipEnd(r *replay.Round) float64 {
	end := float64(r.EndMs)
	post := end
	if r.PostRoundMs != nil {
		post = float64(*r.PostRoundMs)
	}
	if clip := post + exportTimelineClipTailMs; clip < end {
		end = clip
	}
	return end
}

// exportStepMs is one frame's replay-time step: the frame interval scaled by
// the export speed, and during a fast-forwarded buy phase by React's
// `Math.max(3, speed * 2)`.
func exportStepMs(inBuy bool, mode exportBuyMode, speed float64, fps int) float64 {
	base := 1000 / float64(fps)
	if inBuy && mode == exportBuyFast3x {
		mult := speed * 2
		if mult < 3 {
			mult = 3
		}
		return base * mult
	}
	return base * speed
}

// exportTimelineWalk walks the export timeline over the span's rounds, the
// port of buildExportTimeline in src/lib/exportRenderer.ts (EXP-4/EXP-5): for
// each round from the buy mode's clip start to the clip end, step by the
// export speed (faster through the buy phase for fast3x), then one last frame
// just before the clip end. The span's times only narrow that window when the
// caller asked for an explicit sub-round span; the dialog's spans are whole
// rounds, so the timeline is React's. emit returns false to stop early.
func exportTimelineWalk(b *replay.Bundle, span exportSpan, mode exportBuyMode, speed float64, fps int, emit func(exportFramePoint) bool) {
	if b == nil || len(b.Rounds) == 0 || !span.ok || fps <= 0 || emit == nil {
		return
	}
	lo, hi := span.firstRound, span.lastRound
	if lo > hi {
		lo, hi = hi, lo
	}
	if lo < 0 {
		lo = 0
	}
	if hi >= len(b.Rounds) {
		hi = len(b.Rounds) - 1
	}
	if lo > hi {
		return
	}
	for ri := lo; ri <= hi; ri++ {
		if !exportRoundWalk(b, span, ri, mode, speed, fps, emit) {
			return
		}
	}
}

// exportRoundWalk walks one round's part of the export timeline: the frames the
// full walk emits for bundles.Rounds[ri]. The timeline is a per-round
// concatenation, so the preview resolves its nearest frame by walking the one
// round its cursor sits in instead of the whole range. The boolean reports
// whether the caller wants the walk to go on (false from emit stops it).
func exportRoundWalk(b *replay.Bundle, span exportSpan, ri int, mode exportBuyMode, speed float64, fps int, emit func(exportFramePoint) bool) bool {
	if b == nil || len(b.Rounds) == 0 || !span.ok || fps <= 0 || emit == nil {
		return false
	}
	if ri < 0 {
		ri = 0
	}
	if ri >= len(b.Rounds) {
		ri = len(b.Rounds) - 1
	}
	speed = exportSpeedOrDefault(speed)
	r := &b.Rounds[ri]
	reset := float64(r.ResetMs)
	clipEnd := exportRoundClipEnd(r)
	if clipEnd > span.endMs {
		clipEnd = span.endMs
	}
	t := exportBuyClipStart(r, mode)
	if t < span.startMs {
		t = span.startMs
	}
	buyEnd := float64(r.BuyEndMs)
	for t < clipEnd {
		if !emit(exportFramePoint{roundIdx: ri, tMs: t}) {
			return false
		}
		step := exportStepMs(t < buyEnd, mode, speed, fps)
		if !finite(step) || step <= 0 {
			break
		}
		t += step
	}
	// The clip's own last frame, one millisecond before its end, as React
	// pushes it after the loop: playback lands exactly on the post-round.
	last := clipEnd - 1
	if last < reset {
		last = reset
	}
	return emit(exportFramePoint{roundIdx: ri, tMs: last})
}

// exportNearestFramePoint returns the export timeline frame nearest tMs: the
// frame the preview paints for a cursor at that time. A cursor in the buy phase a
// mode clips away resolves to the round's first exported frame, and a cursor at a
// round boundary resolves inside the round it falls in, as 現在のラウンド does.
// The walk covers the cursor's round (the timeline is a per-round concatenation
// whose last frame can sit just before the previous step's time), so the nearest
// frame of that round is the nearest frame of the timeline.
func exportNearestFramePoint(b *replay.Bundle, span exportSpan, s exportSettings, tMs float64) (exportFramePoint, bool) {
	if b == nil || len(b.Rounds) == 0 || !span.ok || s.fps <= 0 {
		return exportFramePoint{}, false
	}
	lo, hi := span.firstRound, span.lastRound
	if lo > hi {
		lo, hi = hi, lo
	}
	if lo < 0 {
		lo = 0
	}
	if hi >= len(b.Rounds) {
		hi = len(b.Rounds) - 1
	}
	if lo > hi {
		return exportFramePoint{}, false
	}
	t := exportClampMs(tMs, span.startMs, span.endMs)
	ri := replay.FindRoundIndexAtTime(b.Rounds, t)
	if ri < lo {
		ri = lo
	}
	if ri > hi {
		ri = hi
	}
	best := exportFramePoint{roundIdx: ri}
	bestDist := 0.0
	found := false
	exportRoundWalk(b, span, ri, s.buyMode, s.speed, s.fps, func(fp exportFramePoint) bool {
		dist := fp.tMs - t
		if dist < 0 {
			dist = -dist
		}
		if !found || dist < bestDist {
			best, bestDist, found = fp, dist, true
		}
		return true
	})
	return best, found
}

// exportPreviewRound returns the round the preview cursor is over: the point's
// round when the timeline resolved one, else the round showing at the cursor.
func exportPreviewRound(b *replay.Bundle, pr *exportPreview, tMs float64) (index, number, count int) {
	if b == nil || len(b.Rounds) == 0 {
		return -1, 0, 0
	}
	ri := replay.FindRoundIndexAtTime(b.Rounds, tMs)
	if pr != nil && pr.pointOK {
		ri = pr.point.roundIdx
	}
	if ri < 0 {
		ri = 0
	}
	if ri >= len(b.Rounds) {
		ri = len(b.Rounds) - 1
	}
	return ri, b.Rounds[ri].RoundNumber + 1, len(b.Rounds)
}

// clearExportPreview drops the preview's renderer state and stops its clock: a
// closed dialog then holds no frame and a reopened one paints fresh instead of a
// stale image.
func (a *App) clearExportPreview() {
	pr := &a.export.preview
	pr.playing = false
	pr.lastTick = time.Time{}
	pr.point, pr.pointOK = exportFramePoint{}, false
	pr.snapshot, pr.snapshotKey = nil, ""
	pr.frame, pr.frameKey = nil, ""
	pr.rect = ui.Rect{}
	pr.layout = exportModalLayout{}
}

// resetExportPreview puts the preview back where opening the dialog starts it:
// paused, shown, at the main playhead (which opening the dialog paused), snapped
// to the nearest export frame. It also drops the cached renderer state, so a
// reopened dialog paints its first frame fresh instead of a stale one.
func (a *App) resetExportPreview() {
	st := &a.export
	pr := &st.preview
	a.clearExportPreview()
	pr.hideUI = false
	pr.ms = 0
	if p := a.rep; p != nil {
		pr.ms = p.clock.T()
	}
	a.snapExportPreview()
}

// snapExportPreview clamps the preview cursor into the configured range and
// snaps it to the nearest frame the export timeline paints, so the label, the
// slider and the painted frame agree after opening the dialog or changing a
// setting. The 現在のラウンド range follows the cursor, so the span is resolved
// again after the clamp.
func (a *App) snapExportPreview() {
	st := &a.export
	pr := &st.preview
	ms, point, ok := a.previewCursor(pr.ms)
	pr.point, pr.pointOK = point, ok
	if ok {
		pr.ms = ms
	}
}

// previewCursor resolves a replay time into the preview's range: it clamps the
// time against the configured range (for 現在のラウンド the round the time falls
// in, so the range moves with the seek) and returns the nearest export timeline
// frame. It is the one place the preview's cursor arithmetic lives, so a seek, a
// settings change and the clock's end-of-range check agree on the range.
func (a *App) previewCursor(tMs float64) (float64, exportFramePoint, bool) {
	st := &a.export
	p := a.rep
	if p == nil || p.bundle == nil || len(p.bundle.Rounds) == 0 {
		return tMs, exportFramePoint{}, false
	}
	settings := st.currentSettings()
	// The span is resolved at the *target* time, so a 現在のラウンド seek moves
	// the range to the round it asks for instead of being pulled back into the
	// round the cursor came from.
	span := exportSpanAtMode(p.bundle, tMs, settings)
	if !span.ok {
		return tMs, exportFramePoint{}, false
	}
	ms := exportClampMs(tMs, span.startMs, span.endMs)
	point, ok := exportNearestFramePoint(p.bundle, span, settings, ms)
	return ms, point, ok
}

// previewSeek moves the preview cursor to tMs inside the configured range,
// snapped to the nearest export frame while paused. The transport's buttons, the
// seek slider and the arrow keys all end up here (EXP-19).
func (a *App) previewSeek(tMs float64) {
	st := &a.export
	pr := &st.preview
	ms, point, ok := a.previewCursor(tMs)
	pr.lastTick = time.Time{}
	pr.point, pr.pointOK = point, ok
	if !ok {
		pr.ms = ms
		return
	}
	if pr.playing {
		// The clock is running: keep its continuous time and let the next tick
		// advance from the seeked position.
		pr.ms = ms
		return
	}
	pr.ms = point.tMs
}

// previewStepRound moves the preview to the start of the previous or next
// round, as React's 前R/次R seek to that round's reset (:583-601). 全体 and
// 範囲指定 clamp the step to their rounds; 現在のラウンド browses the whole
// replay because its range follows the cursor.
func (a *App) previewStepRound(delta int) {
	st := &a.export
	p := a.rep
	if p == nil || p.bundle == nil || len(p.bundle.Rounds) == 0 || delta == 0 {
		return
	}
	settings := st.currentSettings()
	span := a.exportSpanFor(p, settings)
	if !span.ok {
		return
	}
	lo, hi := 0, len(p.bundle.Rounds)-1
	if settings.rangeMode != exportRangeCurrent {
		lo, hi = span.firstRound, span.lastRound
	}
	// The stroke the transport shows decides where the step goes: the point's
	// round, not the raw cursor (a cursor on a round boundary belongs to the
	// next round's reset numerically but is painted as the round before it).
	ri, _, _ := exportPreviewRound(p.bundle, &st.preview, st.preview.ms)
	target := ri + delta
	if target < lo {
		target = lo
	}
	if target > hi {
		target = hi
	}
	a.previewSeek(float64(p.bundle.Rounds[target].ResetMs))
}

// previewTogglePlaying starts or stops the preview clock (Space, the 再生
// button). Starting at the end of the range wraps to its start, so a finished
// preview plays again; while the preview is not shown (a running export, or the
// finished result) the clock stays stopped.
func (a *App) previewTogglePlaying() {
	st := &a.export
	pr := &st.preview
	if !st.open || !a.showPreview(a.rep) {
		pr.playing = false
		pr.lastTick = time.Time{}
		return
	}
	p := a.rep
	settings := st.currentSettings()
	span := a.exportSpanFor(p, settings)
	if !span.ok {
		pr.playing = false
		return
	}
	if pr.playing {
		pr.playing = false
		pr.lastTick = time.Time{}
		return
	}
	if pr.ms >= span.endMs {
		pr.ms = span.startMs
	}
	pr.playing = true
	pr.lastTick = time.Time{}
}

// previewSeekBy seeks the preview by delta ms (the arrow keys), staying inside
// the round the cursor is over, as React's round-local seek does.
func (a *App) previewSeekBy(deltaMs float64) {
	st := &a.export
	pr := &st.preview
	if deltaMs == 0 {
		return
	}
	a.previewSeek(pr.ms + deltaMs)
}

// exportPreviewKey identifies the preview's renderer state: the replay, the
// preview's pixel size and every setting that changes what a frame paints. The
// cursor and the range only choose which frame paints, so they are not part of
// the key and moving the preview never rebuilds its snapshot.
func exportPreviewKey(p *replaySession, s exportSettings, width, height int, iconScale float64) string {
	return fmt.Sprintf("%p|%d|%d|%d|%+v|%.3f|%t|%t|%t|%q|%q|%q|%q|%q",
		p.bundle, width, height, p.rotation, p.display, iconScale,
		s.includeHUD, s.includeKillFeed, s.includeDrawings,
		s.defName, s.atkName, p.title, p.mapName, p.id)
}

// exportFramePoints builds the timeline slice from the walk.
func exportFramePoints(b *replay.Bundle, span exportSpan, mode exportBuyMode, speed float64, fps int) []exportFramePoint {
	var out []exportFramePoint
	exportTimelineWalk(b, span, mode, speed, fps, func(fp exportFramePoint) bool {
		out = append(out, fp)
		return true
	})
	return out
}

// exportTimeline builds the dialog's frame timeline for a span and its
// settings.
func exportTimeline(b *replay.Bundle, span exportSpan, s exportSettings) []exportFramePoint {
	return exportFramePoints(b, span, s.buyMode, s.speed, s.fps)
}

// exportTimelineCount counts the timeline's frames without building the slice:
// the dialog shows the estimate every frame it is open (and every frame of a
// running export), so a long range must not allocate its whole timeline just to
// print the count. It stops once the count passes limit (0 means no limit), so
// a corrupt bundle with a huge end time cannot spin the UI.
func exportTimelineCount(b *replay.Bundle, span exportSpan, s exportSettings, limit int) int {
	n := 0
	exportTimelineWalk(b, span, s.buyMode, s.speed, s.fps, func(exportFramePoint) bool {
		if limit > 0 && n >= limit {
			return false
		}
		n++
		return true
	})
	return n
}

// exportTeamLabel is the "DEF vs ATK" label React prepends to the filename when
// the user named the teams; an empty string when neither was named.
func exportTeamLabel(s exportSettings) string {
	def := strings.TrimSpace(s.defName)
	atk := strings.TrimSpace(s.atkName)
	var parts []string
	if def != "" {
		parts = append(parts, def)
	}
	if atk != "" {
		parts = append(parts, atk)
	}
	return strings.Join(parts, " vs ")
}

// exportFilenameHint is the file-name hint handed to the manager: the team
// label (when the user named the teams), the replay title (or the map name, or
// "replay") and the exported rounds, as the WebView overlay builds its download
// name. The manager sanitizes it and appends ".mp4".
func exportFilenameHint(title, mapName string, span exportSpan, teams string) string {
	base := strings.TrimSpace(title)
	if base == "" {
		base = strings.TrimSpace(mapName)
	}
	if base == "" {
		base = "replay"
	}
	if teams = strings.TrimSpace(teams); teams != "" {
		base = teams + " - " + base
	}
	if span.firstRound == span.lastRound {
		return fmt.Sprintf("%s R%d", base, span.firstRound+1)
	}
	return fmt.Sprintf("%s R%d-R%d", base, span.firstRound+1, span.lastRound+1)
}

// exportIconScale is the icon-radius multiplier for a frame size: the map
// square of a 1280×720 frame is the reference, so bigger frames draw bigger
// icons (capped, so a huge frame does not turn the icons into blobs).
func exportIconScale(width, height int) float64 {
	side := float64(width)
	if height < width {
		side = float64(height)
	}
	scale := side / 720
	if scale < 1 {
		scale = 1
	}
	if scale > 2 {
		scale = 2
	}
	return scale
}

// buildExportSnapshot captures everything the export worker needs, on the UI
// thread. It decodes the map bitmap and every player's agent icon into bitmaps
// of the snapshot's own (the interactive cache's bitmaps must not be handed to
// another thread), and copies the tactical drawings.
func (a *App) buildExportSnapshot(p *replaySession, s exportSettings) (*exportSnapshot, error) {
	if p == nil || p.bundle == nil || len(p.bundle.Rounds) == 0 {
		return nil, fmt.Errorf("書き出せるラウンドがありません")
	}
	span := exportSpanAtMode(p.bundle, p.clock.T(), s)
	if !span.ok {
		return nil, fmt.Errorf("書き出せるラウンドがありません")
	}
	return a.buildExportSnapshotSpan(p, s, span)
}

// buildExportSnapshotSpan is buildExportSnapshot for an explicit span: the
// dialog derives the span from its 範囲 choice, while a test (or a future
// range-selection UI) can ask for any other part of the replay. The span's
// round range drives the timeline builder; its times narrow the clip for an
// explicit sub-round span.
func (a *App) buildExportSnapshotSpan(p *replaySession, s exportSettings, span exportSpan) (*exportSnapshot, error) {
	if p == nil || p.bundle == nil || len(p.bundle.Rounds) == 0 || !span.ok {
		return nil, fmt.Errorf("書き出せるラウンドがありません")
	}
	frames := exportTimeline(p.bundle, span, s)
	if len(frames) == 0 {
		return nil, fmt.Errorf("フレーム数が 0 です")
	}

	// The vision cones and the movement trails are built from the map art, the
	// wall mask and the pose source, so the snapshot carries the mask (an
	// immutable mask shared with the App's cache) and the display flags that
	// say which layers to build.
	wallMask := p.wallMask
	if wallMask == nil && (p.display.visionUsesWalls() || p.display.abilitiesUseWalls()) {
		wallMask = a.wallMaskFor(p.mapAsset)
	}
	scene := &replaySession{
		id:        p.id,
		title:     p.title,
		mapName:   p.mapName,
		source:    p.source,
		mapAsset:  p.mapAsset,
		wallMask:  wallMask,
		rotation:  p.rotation,
		bitmap:    a.loadMinimap(p.mapAsset),
		icons:     map[string]*ui.Bitmap{},
		iconScale: exportIconScale(s.width, s.height) * a.playerIconScale(),
		// The export shows the layers and ability scale the interactive screen
		// shows, so the video matches what the coach was looking at.
		display:      p.display,
		zoom:         1,
		focusedSlot:  focusNone,
		hoverSlot:    focusNone,
		pendingFocus: focusKeep,
	}
	for i := range p.bundle.Players {
		uuid := p.bundle.Players[i].AgentUUID
		if uuid == "" {
			continue
		}
		if _, ok := scene.icons[uuid]; ok {
			continue
		}
		if bm := a.loadAgentIcon(uuid); bm != nil {
			scene.icons[uuid] = bm
		}
	}
	// The ability badge art is decoded here, on the UI thread, into bitmaps the
	// snapshot owns: the export worker paints its own badge art (MAP-18), never
	// the interactive cache's.
	scene.abilityIcons = a.preloadAbilityArt(p.bundle)

	snap := &exportSnapshot{
		settings:     s,
		width:        s.width,
		height:       s.height,
		fps:          s.fps,
		quality:      s.quality,
		filenameHint: exportFilenameHint(p.title, p.mapName, span, exportTeamLabel(s)),
		title:        p.title,
		mapName:      p.mapName,
		bundle:       p.bundle,
		span:         span,
		frames:       frames,
		scene:        scene,
		lock:         p.sampleMu,
		theme:        newTheme(),
		// The names the session's display-name edits apply are copied too, so the
		// exported kill feed and HUD show the same labels as the screen.
		customNames: p.frameNames(),
	}
	// The kill feed's portraits and the player cards' weapon icons are decoded
	// here, on the UI thread, into bitmaps the snapshot owns: the worker paints
	// those, never the interactive cache's. A frame that burns in neither the
	// feed nor the HUD needs none of them.
	if s.includeKillFeed || s.includeHUD {
		snap.feedArt = a.preloadFeedArt(p.bundle)
		if s.includeHUD {
			a.preloadExportPlayerWeapons(snap.feedArt, p.bundle)
		}
	}
	if snap.lock == nil {
		snap.lock = &a.exportMu
	}
	if s.includeDrawings {
		snap.drawings = a.exportDrawings(p)
	}
	return snap, nil
}

// preloadExportPlayerWeapons extends the snapshot's art with every weapon a
// player card can show: the export HUD's cards draw the weapon icon each
// player's current weapon resolves to, so every weapon change in the bundle is
// resolved once on the UI thread into the snapshot's own bitmap. The card falls
// back to the weapon's name when an entry has no art.
func (a *App) preloadExportPlayerWeapons(art *killFeedArt, b *replay.Bundle) {
	if art == nil || b == nil {
		return
	}
	agentBySlot := make(map[int]string, len(b.Players))
	for i := range b.Players {
		player := &b.Players[i]
		if player.Slot >= 0 {
			agentBySlot[player.Slot] = player.AgentUUID
		}
	}
	for i := range b.WeaponTimeline {
		change := &b.WeaponTimeline[i]
		a.ensureFeedEquip(art, change.Weapon, agentBySlot[change.Slot])
	}
}

// ensurePreviewFeedArt warms the app's kill-feed art cache with everything the
// preview's kill feed and player cards draw: every player's portrait, every
// kill's weapon and every weapon change the cards can show. The export snapshot
// decodes the same art into caches of its own for the worker; the preview paints
// on the UI thread, so it shares the interactive cache instead of duplicating
// the bitmaps.
func (a *App) ensurePreviewFeedArt(b *replay.Bundle) *killFeedArt {
	art := a.killFeedArtCache()
	if b == nil {
		return art
	}
	bySlot := make(map[int]string, len(b.Players))
	for i := range b.Players {
		player := &b.Players[i]
		if player.Slot >= 0 {
			bySlot[player.Slot] = player.AgentUUID
		}
		a.ensureFeedPortrait(art, player.AgentUUID)
	}
	for i := range b.Kills {
		kill := &b.Kills[i]
		killerAgent := ""
		if kill.KillerSlot != nil {
			killerAgent = bySlot[*kill.KillerSlot]
		}
		a.ensureFeedEquip(art, kill.Weapon, killerAgent)
	}
	a.preloadExportPlayerWeapons(art, b)
	return art
}

// buildExportPreviewSnapshot builds the live preview's renderer state: an
// exportSnapshot whose scene is a view of the open session sharing its bitmaps,
// since the preview paints on the UI thread and the export worker is not
// running while it does. It is what paintExportFrame paints, so the preview is
// the export frame, not an approximation of it: the same HUD cards, scoreboard,
// kill feed, spikes, drawings and buy-mode timeline.
func (a *App) buildExportPreviewSnapshot(p *replaySession, s exportSettings, width, height int) *exportSnapshot {
	if p == nil || p.bundle == nil || len(p.bundle.Rounds) == 0 || width <= 0 || height <= 0 {
		return nil
	}
	wallMask := p.wallMask
	if wallMask == nil && (p.display.visionUsesWalls() || p.display.abilitiesUseWalls()) {
		wallMask = a.wallMaskFor(p.mapAsset)
	}
	scene := &replaySession{
		id:           p.id,
		title:        p.title,
		mapName:      p.mapName,
		source:       p.source,
		bundle:       p.bundle,
		mapAsset:     p.mapAsset,
		wallMask:     wallMask,
		rotation:     p.rotation,
		bitmap:       p.bitmap,
		icons:        p.icons,
		abilityIcons: p.abilityIcons,
		iconScale:    exportIconScale(width, height) * a.playerIconScale(),
		display:      p.display,
		zoom:         1,
		focusedSlot:  focusNone,
		hoverSlot:    focusNone,
		pendingFocus: focusKeep,
		sampleMu:     p.sampleMu,
	}
	snap := &exportSnapshot{
		settings:    s,
		width:       width,
		height:      height,
		fps:         s.fps,
		quality:     s.quality,
		title:       p.title,
		mapName:     p.mapName,
		bundle:      p.bundle,
		span:        a.exportSpanFor(p, s),
		scene:       scene,
		lock:        p.sampleMu,
		theme:       a.theme,
		customNames: p.frameNames(),
		feedArt:     a.ensurePreviewFeedArt(p.bundle),
	}
	if snap.lock == nil {
		snap.lock = &a.exportMu
	}
	if s.includeDrawings {
		snap.drawings = a.exportDrawings(p)
	}
	return snap
}

// exportPreviewFrameState resolves the preview's renderer state for a paint of
// width×height: the snapshot paintExportFrame paints and the export frame nearest
// the preview cursor. Both are cached on the state and rebuilt only when their
// keys change, so a preview frame allocates no bitmaps. It reports nil while a
// real export runs, so the preview never samples the bundle beside the worker.
func (a *App) exportPreviewFrameState(p *replaySession, st *exportState, width, height int) (*exportSnapshot, *exportFrame) {
	if p == nil || p.bundle == nil || len(p.bundle.Rounds) == 0 || width <= 0 || height <= 0 {
		return nil, nil
	}
	if !a.showPreview(p) {
		return nil, nil
	}
	settings := st.currentSettings()
	span := a.exportSpanFor(p, settings)
	if !span.ok {
		return nil, nil
	}
	point, ok := exportNearestFramePoint(p.bundle, span, settings, st.preview.ms)
	if !ok {
		return nil, nil
	}
	pr := &st.preview
	iconScale := a.playerIconScale()
	key := exportPreviewKey(p, settings, width, height, iconScale)
	if pr.snapshot == nil || pr.snapshotKey != key {
		pr.snapshot = a.buildExportPreviewSnapshot(p, settings, width, height)
		pr.snapshotKey = key
		pr.frame, pr.frameKey = nil, ""
	}
	if pr.snapshot == nil {
		return nil, nil
	}
	frameKey := fmt.Sprintf("%s|%d|%.3f", key, point.roundIdx, point.tMs)
	if pr.frame == nil || pr.frameKey != frameKey {
		pr.frame = pr.snapshot.buildFrame(point)
		pr.frameKey = frameKey
	}
	return pr.snapshot, pr.frame
}

// exportDrawings copies the drawings the range covers: every persisted round's
// marks, with the showing round's live (possibly unsaved) state on top. The
// painter switches per frame by round index, so a whole-replay export shows each
// round's own drawings. A round stored by an older build is normalized here, so
// its v1 ruler is exported as the ruler mark it became.
func (a *App) exportDrawings(p *replaySession) map[int]exportDrawing {
	out := map[int]exportDrawing{}
	for key, rd := range p.sess.Drawings {
		idx, err := strconv.Atoi(strings.TrimSpace(key))
		if err != nil || idx < 0 {
			continue
		}
		session.NormalizeDrawing(&rd)
		out[idx] = exportDrawing{annotations: cloneAnnotations(rd.Annotations)}
	}
	out[p.roundIndex] = exportDrawing{annotations: p.cloneAnnotations()}
	return out
}

// frameAt samples the bundle for frame i and builds its drawable form. It runs
// on the worker: the bundle sampling takes the snapshot's export lock, and
// buildFrameVisual then works on the returned value alone.
func (s *exportSnapshot) frameAt(i int) *exportFrame {
	return s.buildFrame(s.frames[i])
}

// buildFrame samples the bundle for one timeline point and builds its drawable
// form: the worker's frameAt and the live preview (which walks its own cursor's
// round) both come through here, so a previewed frame and an exported frame at
// the same time carry exactly the same data. The bundle sampling takes the
// snapshot's export lock, and buildFrameVisual then works on the returned value
// alone.
func (s *exportSnapshot) buildFrame(point exportFramePoint) *exportFrame {
	out := &exportFrame{
		tMs:        point.tMs,
		roundIndex: point.roundIdx,
		roundCount: len(s.bundle.Rounds),
	}
	if point.roundIdx >= 0 && point.roundIdx < len(s.bundle.Rounds) {
		out.roundNumber = s.bundle.Rounds[point.roundIdx].RoundNumber + 1
	}
	var layers frameLayers
	if s.lock != nil {
		s.lock.Lock()
	}
	frame := s.bundle.FrameStateAt(int64(point.tMs))
	if point.roundIdx >= 0 && point.roundIdx < len(s.bundle.Rounds) {
		round := &s.bundle.Rounds[point.roundIdx]
		phase := round.PhaseAt(point.tMs)
		out.phaseLabel = phase.Phase.Label()
		out.roundPhase = string(phase.Phase)
		out.attackerStart = round.AttackerStartTeam
		out.clockText = phase.Clock
		out.defScore, out.atkScore = s.bundle.ScoreAt(point.roundIdx, point.tMs)
	}
	// The player cards need each slot's raw weapon name and the spike's
	// in-flight plant/defuse; both come straight from the frame state, which is
	// what React's drawPlayerCard/drawSpikeProgress read.
	if frame != nil {
		for i := range frame.Players {
			ps := &frame.Players[i]
			if ps.Player.Slot >= 0 && ps.Player.Slot < len(out.weapons) {
				out.weapons[ps.Player.Slot] = ps.Weapon
			}
		}
		if prog := frame.Spike.ActiveProgress; prog != nil {
			out.spikeProgress = &exportSpikeProgress{
				kind:     prog.Kind,
				progress: clamp01(prog.Progress),
				slot:     -1,
			}
			if prog.Slot != nil {
				out.spikeProgress.slot = *prog.Slot
			}
		}
	}
	layers = s.frameLayers(frame, point.roundIdx)
	if s.lock != nil {
		s.lock.Unlock()
	}
	out.visual = buildFrameVisual(frame, s.customNames)
	out.visual.cones = layers.cones
	out.visual.trails = layers.trails
	if d, ok := s.drawings[point.roundIdx]; ok {
		out.annotations = d.annotations
	}
	return out
}

// frameLayers builds the export frame's vision cones and movement trails with
// the snapshot's own scene (map art, rotation, wall mask, display flags). It
// must run under the snapshot lock, because the trails sample the bundle's pose
// source. A round index outside the bundle (or a synthetic snapshot without
// one) yields no trails, and a scene without a map yields no layers at all.
func (s *exportSnapshot) frameLayers(frame *replay.FrameState, roundIndex int) frameLayers {
	if frame == nil || s.scene == nil {
		return frameLayers{}
	}
	var samplePose func(float64) []replay.Pose
	roundResetMs := int64(0)
	if s.bundle != nil && roundIndex >= 0 && roundIndex < len(s.bundle.Rounds) {
		roundResetMs = s.bundle.Rounds[roundIndex].ResetMs
		if !s.scene.display.hideTrails {
			samplePose = func(t float64) []replay.Pose { return s.bundle.PoseAt(roundIndex, t) }
		}
	}
	return buildFrameLayers(frame, s.scene.mapAsset, s.scene.display,
		s.scene.wallMask, roundResetMs, samplePose)
}

// exportSpikeProgress is the frame's in-flight plant or defuse, as React's
// drawScoreboard/drawSpikeProgress read state.spike.activeProgress: which
// action, who does it and how far along it is.
type exportSpikeProgress struct {
	kind     string // "plant" or "defuse"
	progress float64
	slot     int // -1 when the bundle does not say who acts
}

// exportFrame is one frame's data as the renderer paints it: the visual state,
// the HUD readouts and the round's drawings (ruler marks among them).
type exportFrame struct {
	tMs         float64
	roundIndex  int
	roundNumber int
	roundCount  int
	phaseLabel  string
	// roundPhase is the frame's replay.Phase ("buy", "live", "planted", "post"),
	// which the scoreboard's phase word switches on.
	roundPhase string
	// attackerStart is the round's AttackerStartTeam, which decides whose name
	// the scoreboard prints next to each side (EXP-9).
	attackerStart string
	clockText     string
	defScore      int
	atkScore      int
	// weapons is each slot's raw weapon name, which the player cards resolve to
	// their icon through the snapshot's feed art (visual.players[slot].weapon is
	// the display label, not the bundle's name).
	weapons       [10]string
	spikeProgress *exportSpikeProgress
	visual        *frameVisual
	annotations   []session.TacticalAnnotation
}

// applyExportStart starts the export pendingStart asked for, on the UI thread:
// it captures the snapshot, opens the manager session, pauses playback and
// starts the worker.
func (a *App) applyExportStart() {
	st := &a.export
	if !st.pendingStart {
		return
	}
	st.pendingStart = false
	p := a.rep
	if p == nil {
		st.phase = exportFailed
		st.errMsg = "リプレイが開かれていません"
		return
	}
	settings := st.currentSettings()
	// startExport froze the span when the button was clicked: a preview tick
	// between the click and this frame must not move a 現在のラウンド export to
	// another round.
	span := st.startSpan
	st.startSpan = exportSpan{}
	var snap *exportSnapshot
	var err error
	if span.ok {
		snap, err = a.buildExportSnapshotSpan(p, settings, span)
	} else {
		snap, err = a.buildExportSnapshot(p, settings)
	}
	if err != nil {
		st.phase = exportFailed
		st.errMsg = err.Error()
		return
	}
	backend := a.exportAPI
	if backend == nil {
		st.phase = exportFailed
		st.errMsg = "ffmpeg が見つかりません。PATH に追加してから再試行してください。"
		return
	}
	started, err := backend.Start(snap.width, snap.height, snap.fps, snap.quality, snap.filenameHint)
	if err != nil {
		st.phase = exportFailed
		st.errMsg = exportErrorMessage(err)
		return
	}

	st.exportID = started.ExportID
	st.phase = exportRendering
	st.errMsg = ""
	st.done, st.total, st.current = 0, len(snap.frames), snap.span.startMs
	st.started = time.Now()
	st.name, st.path, st.sizeBytes, st.frames = "", "", 0, 0
	st.savedTo, st.saveErr, st.saveBusy = "", "", false
	st.cancel.Store(false)
	st.events = make(chan exportEvent, exportEventBuffer)

	// Playback pauses for the duration of the export; the worker samples the
	// same bundle, so the interactive screen must not prepare new frames under
	// it (replayView skips prepare while a phase is busy).
	p.clock.pause(time.Now())

	events := st.events
	go a.runExportWorker(snap, started.ExportID, events, backend)
}

// runExportWorker renders and encodes the snapshot's frames. It runs on its own
// goroutine and touches no App state except the cancel flag (and the immutable
// snapshot); it reports through events. Each offscreen render holds the app's
// paint gate, so it never overlaps a UI frame's MyGo layout/paint (see
// enterFrame); the UI frame may therefore wait up to one rendered frame.
func (a *App) runExportWorker(snap *exportSnapshot, id string, events chan exportEvent, backend exportBackend) {
	defer func() {
		if r := recover(); r != nil {
			// A renderer panic must fail the export instead of leaving the
			// dialog busy forever.
			_ = backend.Cancel(id)
			sendExportTerminal(events, exportEvent{
				kind: exportEventFailed,
				err:  fmt.Sprintf("書き出し中にエラーが発生しました: %v", r),
			})
		}
	}()

	total := len(snap.frames)
	for i := 0; i < total; i++ {
		if a.export.cancel.Load() {
			_ = backend.Cancel(id)
			sendExportTerminal(events, exportEvent{kind: exportEventCancelled})
			return
		}
		frame := snap.frameAt(i)
		var img *image.RGBA
		a.withExportPaint(func() { img = renderExportFrame(snap, frame) })
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: exportJPEGQuality}); err != nil {
			_ = backend.Cancel(id)
			sendExportTerminal(events, exportEvent{
				kind: exportEventFailed,
				err:  "JPEG エンコードに失敗しました: " + err.Error(),
			})
			return
		}
		if _, err := backend.WriteFrames(id, buf.Bytes(), 1); err != nil {
			_ = backend.Cancel(id)
			sendExportTerminal(events, exportEvent{kind: exportEventFailed, err: exportErrorMessage(err)})
			return
		}
		select {
		case events <- exportEvent{kind: exportEventProgress, done: i + 1, total: total, currentMs: frame.tMs}:
		default:
			// The UI polls once a frame; a dropped progress event is always
			// superseded by a later one.
		}
	}
	if a.export.cancel.Load() {
		_ = backend.Cancel(id)
		sendExportTerminal(events, exportEvent{kind: exportEventCancelled})
		return
	}
	select {
	case events <- exportEvent{kind: exportEventProgress, done: total, total: total, currentMs: snap.span.endMs}:
	default:
	}
	finished, err := backend.Finish(id)
	if err != nil {
		sendExportTerminal(events, exportEvent{kind: exportEventFailed, err: exportErrorMessage(err)})
		return
	}
	path := filepath.Join(backend.Dir(), id+".mp4")
	if resolved, _, err := backend.DownloadPath(id); err == nil && resolved != "" {
		path = resolved
	}
	if a.export.cancel.Load() {
		// The cancel arrived while the encoder was finishing and the MP4 is
		// already published: remove it and report the cancel, so the user is
		// not handed an export they asked not to have.
		_ = os.Remove(path)
		_ = backend.Cancel(id)
		sendExportTerminal(events, exportEvent{kind: exportEventCancelled})
		return
	}
	sendExportTerminal(events, exportEvent{
		kind:      exportEventFinished,
		done:      total,
		total:     total,
		name:      finished.DownloadName,
		path:      path,
		sizeBytes: finished.SizeBytes,
		frames:    finished.Frames,
	})
}

// sendExportTerminal delivers the worker's last event, making room by dropping
// the oldest queued progress event if the buffer is somehow full: the worker
// must never block on an event the UI cannot read.
func sendExportTerminal(events chan exportEvent, ev exportEvent) {
	for {
		select {
		case events <- ev:
			return
		default:
			select {
			case <-events:
			default:
			}
		}
	}
}

// exportErrorMessage is the text shown for a failed export: the manager's own
// message, which is already client facing ("ffmpeg was not found on PATH",
// "unsupported resolution", ...).
func exportErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// pumpExport applies the worker's events and keeps frames coming while an export
// runs. It runs once per frame on the UI thread; the only place exportState's
// progress fields are written.
func (a *App) pumpExport(c *ui.Context) {
	st := &a.export
	if st.events != nil {
		for {
			select {
			case ev := <-st.events:
				a.applyExportEvent(ev)
			default:
				goto drained
			}
		}
	}
drained:
	if st.phase == exportRendering && st.total > 0 && st.done >= st.total {
		st.phase = exportFinalizing
	}
	if st.phase.busy() {
		c.AnimationFrame()
	}
	a.pumpExportPreview(c)
}

// pumpExportPreview advances the dialog's live preview and keeps its frames
// coming: it runs once per UI frame, before the dialog builds, so the transport,
// the label and the painted frame all read the same cursor. The preview clock is
// independent of the replay's (which opening the dialog paused) and runs at the
// configured export speed, as React's preview advances its tMs by
// dt * exportSpeed. It stops while a real export runs, so the preview never
// samples the bundle beside the worker (EXP-2).
func (a *App) pumpExportPreview(c *ui.Context) {
	st := &a.export
	pr := &st.preview
	p := a.rep
	if !st.open || !a.showPreview(p) {
		// The preview clock is the dialog's: it stops with the dialog, while an
		// export runs (the worker owns the bundle), and behind the finished
		// result.
		pr.playing = false
		pr.lastTick = time.Time{}
		return
	}
	if p == nil || p.bundle == nil || len(p.bundle.Rounds) == 0 {
		pr.playing = false
		pr.lastTick = time.Time{}
		pr.point, pr.pointOK = exportFramePoint{}, false
		return
	}
	settings := st.currentSettings()
	span := a.exportSpanFor(p, settings)
	if !span.ok {
		pr.playing = false
		pr.point, pr.pointOK = exportFramePoint{}, false
		return
	}
	if pr.playing {
		now := c.Now()
		if pr.lastTick.IsZero() || now.Before(pr.lastTick) {
			pr.lastTick = now
		}
		dtMs := float64(now.Sub(pr.lastTick).Milliseconds())
		pr.lastTick = now
		// React clamps one preview tick to 100 ms (:272), so a stalled frame
		// does not jump the preview across a whole round.
		if dtMs > 100 {
			dtMs = 100
		}
		if dtMs > 0 {
			pr.ms += dtMs * exportSpeedOrDefault(settings.speed)
		}
		if pr.ms >= span.endMs {
			// 現在のラウンド follows the preview, so playback in that mode rolls
			// on into the next round instead of stopping at the round's end; the
			// whole-replay and 範囲指定 ranges stop at their own end.
			next := replay.FindRoundIndexAtTime(p.bundle.Rounds, span.endMs) + 1
			if settings.rangeMode == exportRangeCurrent && next < len(p.bundle.Rounds) {
				pr.ms = float64(p.bundle.Rounds[next].ResetMs)
			} else {
				pr.ms = span.endMs
				pr.playing = false
				pr.lastTick = time.Time{}
			}
		}
		c.AnimationFrame()
		// The range is resolved again at the advanced cursor, so a roll into the
		// next round paints that round's first frame in the same frame.
		span = a.exportSpanFor(p, settings)
	} else {
		pr.lastTick = time.Time{}
		// A stopped preview is frame-accurate: clamp it into the range the
		// settings now name and snap to the export frame the label and the
		// slider show.
		ms, point, ok := a.previewCursor(pr.ms)
		pr.point, pr.pointOK = point, ok
		if ok {
			pr.ms = point.tMs
		} else {
			pr.ms = ms
		}
		return
	}
	if point, ok := exportNearestFramePoint(p.bundle, span, settings, pr.ms); ok {
		pr.point, pr.pointOK = point, true
	} else {
		pr.point, pr.pointOK = exportFramePoint{}, false
	}
}

// applyExportEvent folds one worker event into the dialog's state and raises the
// toast the outcome deserves: the WebView app's export toast is the counterpart
// (a finished MP4, the encoder's failure, or a cancelled run).
func (a *App) applyExportEvent(ev exportEvent) {
	st := &a.export
	switch ev.kind {
	case exportEventProgress:
		if ev.total > 0 {
			st.total = ev.total
		}
		if ev.done > st.done {
			st.done = ev.done
		}
		st.current = ev.currentMs
	case exportEventFinished:
		st.phase = exportDone
		st.done, st.total = ev.done, ev.total
		st.current = ev.currentMs
		st.name, st.path, st.sizeBytes, st.frames = ev.name, ev.path, ev.sizeBytes, ev.frames
		st.errMsg = ""
		st.exportID = ""
		st.events = nil
		title := "書き出しが完了しました"
		name := strings.TrimSpace(st.name)
		if name == "" {
			name = filepath.Base(st.path)
		}
		if name != "" && name != "." {
			title += ": " + name
		}
		a.notifySuccess(title, "")
	case exportEventFailed:
		st.phase = exportFailed
		st.errMsg = ev.err
		st.exportID = ""
		st.events = nil
		a.notifyError("書き出しに失敗しました", ev.err)
	case exportEventCancelled:
		st.phase = exportIdle
		st.done, st.total = 0, 0
		st.exportID = ""
		st.events = nil
		a.notifyInfo("書き出しをキャンセルしました", "")
	}
}

// requestExportCancel raises the worker's cancel signal, if an export is
// running. The worker notices between frames, calls the manager's Cancel (which
// kills ffmpeg and removes its partial file) and reports back; the UI never
// blocks on the encoder.
func (a *App) requestExportCancel() {
	st := &a.export
	if !st.phase.busy() {
		return
	}
	st.cancel.Store(true)
}

// cancelExport asks the worker to stop and repaints the dialog.
func (a *App) cancelExport(c *ui.Context) {
	if !a.export.phase.busy() {
		return
	}
	a.requestExportCancel()
	c.Invalidate()
}

// startExport validates the dialog's choices and asks the next frame to start the
// export. A missing ffmpeg or an empty range is reported in the dialog.
func (a *App) startExport(c *ui.Context) {
	st := &a.export
	if st.phase.busy() || st.pendingStart {
		return
	}
	p := a.rep
	if p == nil || p.bundle == nil || len(p.bundle.Rounds) == 0 {
		st.phase = exportFailed
		st.errMsg = "書き出せるラウンドがありません"
		c.Invalidate()
		return
	}
	if !st.caps.Available {
		st.phase = exportFailed
		st.errMsg = "ffmpeg が見つかりません。PATH に追加してから再試行してください。"
		c.Invalidate()
		return
	}
	settings := st.currentSettings()
	// The span resolves at the preview's round for 現在のラウンド, so starting an
	// export from any preview time exports that round from its own start.
	span := a.exportSpanFor(p, settings)
	frames := exportTimelineCount(p.bundle, span, settings, exportTimelineCountLimit)
	switch {
	case frames == 0:
		st.phase = exportFailed
		st.errMsg = "書き出せるフレームがありません"
		c.Invalidate()
		return
	case frames > videoexport.MaxDurationFrames:
		st.phase = exportFailed
		st.errMsg = fmt.Sprintf(
			"書き出しが長すぎます（%d フレーム / 上限 %d フレーム = 約 %s）。範囲を短くしてください。",
			frames, videoexport.MaxDurationFrames,
			formatExportDuration(exportDuration(videoexport.MaxDurationFrames, settings.fps)))
		c.Invalidate()
		return
	}
	st.phase = exportIdle
	st.errMsg = ""
	st.startSpan = span
	st.pendingStart = true
	c.Invalidate()
}

// saveExport copies the finished MP4 where the user chooses with the native save
// dialog. The dialog and the copy run off the UI thread; the result is applied
// at the start of a later frame.
func (a *App) saveExport(c *ui.Context) {
	st := &a.export
	if st.phase != exportDone || st.path == "" || st.saveBusy {
		return
	}
	st.saveBusy = true
	st.saveErr = ""
	src := st.path
	name := st.name
	if name == "" {
		name = filepath.Base(src)
	}
	parent := a.windowHandle()
	save := a.saveDialog
	if save == nil {
		st.saveBusy = false
		st.saveErr = "保存ダイアログを開けませんでした"
		a.notifyError("保存ダイアログを開けませんでした", "")
		return
	}
	saveDir := filepath.Join(dataDirOf(a.paths), "exports")
	a.runAsync(func() {
		var err error
		saved := ""
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("%v", r)
				}
			}()
			dest, derr := save(mygo.SaveDialogOptions{
				Parent:      parent,
				Title:       "MP4 を保存",
				DefaultPath: filepath.Join(saveDir, name),
				Filters:     []mygo.FileFilter{{Name: "MP4 動画", Extensions: []string{"mp4"}}},
			})
			if derr != nil {
				err = derr
				return
			}
			if strings.TrimSpace(dest) == "" {
				return
			}
			if !strings.HasSuffix(strings.ToLower(dest), ".mp4") {
				dest += ".mp4"
			}
			saved, err = copyExportFile(src, dest)
		}()
		a.deferToUI(func() {
			st := &a.export
			st.saveBusy = false
			switch {
			case err != nil:
				st.saveErr = "保存に失敗しました: " + err.Error()
				a.notifyError("保存に失敗しました", err.Error())
			case saved != "":
				st.savedTo = saved
				st.saveErr = ""
				a.notifySuccess("MP4 を保存しました", saved)
			}
		})
	})
	c.Invalidate()
}

// openExportFolder opens the exports directory in the file manager.
func (a *App) openExportFolder() {
	if a.openPath == nil {
		return
	}
	dir := a.exportAPI.Dir()
	go func() { _ = a.openPath(dir) }()
}

// copyExportFile copies src to dst: it writes beside dst first and renames the
// finished copy over it, so a cancelled or failed save never leaves half an MP4
// at the user's path. A destination on another volume cannot be renamed onto, so
// the finished copy is copied across instead.
func copyExportFile(src, dst string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	part := dst + ".part"
	out, err := os.Create(part)
	if err != nil {
		return "", err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(part)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(part)
		return "", closeErr
	}
	if err := replaceExportFile(part, dst); err != nil {
		_ = os.Remove(part)
		return "", err
	}
	return dst, nil
}

// replaceExportFile moves part onto dst. When the rename cannot replace dst in
// place (a sharing violation, a read-only target, another volume), the finished
// copy is written beside dst and renamed over it. dst itself is never opened
// for writing: the old fallback truncated the user's existing file and then
// deleted it when the copy failed, losing both.
func replaceExportFile(part, dst string) error {
	if err := os.Rename(part, dst); err == nil {
		return nil
	}
	second := dst + ".part2"
	if err := copyFileContents(part, second); err != nil {
		_ = os.Remove(second)
		return err
	}
	if err := os.Rename(second, dst); err != nil {
		_ = os.Remove(second)
		return err
	}
	_ = os.Remove(part)
	return nil
}

// copyFileContents copies src to dst. dst is a scratch path the caller renames
// into place, so a failed copy never truncates anything the user keeps.
func copyFileContents(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return closeErr
	}
	return nil
}
