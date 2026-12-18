package nativeui

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/service"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/tactical"
	"github.com/sitne/vlreplay/internal/videoexport"
	_ "golang.org/x/image/webp"
)

type screen int

const (
	screenLibrary screen = iota
	screenReplay
)

const (
	seekStepMs = 2000.0

	seekStepCoarseMs = 5000.0
)

// App is the native app's state; View may run twice per frame, so input changes are deferred to applyPending.
type App struct {
	paths            config.Paths
	sessions         *session.Store
	boards           *tactical.BoardStore
	stratPicker      stratPickerState
	stratRosterMeta  *assets.Metadata
	stratRosterCache map[string][]assets.AgentAsset
	assets           *assets.Store
	meta             *assets.Metadata
	theme            *ui.Theme

	svc *service.ReplayService
	api pickerAPI

	artCache
	appVersion string
	update     updateState
	fileIO     fileIOState
	reloading  bool

	exports   *videoexport.Manager
	exportAPI exportBackend

	saveDialog func(mygo.SaveDialogOptions) (string, error)
	openPath   func(string) error
	openURL    func(string) error

	exitApp func(int)

	toggleFullScreen func()
	isFullScreen     func() bool
	requestClose     func()
	closeConfirmOpen bool
	forceClose       bool

	focusSearchRequested bool

	exportMu sync.Mutex
	export   exportState

	paintGate     sync.Mutex
	paintGateHeld bool

	copyText       func(string)
	openFileDialog func(mygo.OpenDialogOptions) ([]string, error)

	runBackground func(func())
	bgPending     atomic.Int64
	bgMu          sync.Mutex
	win           *mygo.Window
	interactive   bool
	bg            []func()

	opening openingState
	toasts  toastState

	boot       bootState
	bootLoader func() bootData

	pendingSeekMs int64
	pendingJump   roundJump

	drop dropState

	jobsTray jobsTrayState

	annotPresets drawPresetState

	shell   shellState
	palette paletteState

	screen    screen
	workspace workspaceState

	items         []library.ReplaySummary
	list          ui.ListState
	selected      int
	errMsg        string
	pendingReload bool
	pendingOpen   string
	pendingClose  bool

	jobPollState

	picker pickerState

	titleRenameFromTopBar bool

	rep *replaySession

	vodPreview vodPreviewState
	vodWeb     vodWebState

	drawer     drawerState
	watchparty watchpartyState

	share shareState

	settings displaySettings
	dialogSet

	lastScreen     screen
	lastReplayID   string
	lastPlayerSlot int
	stateErr       string

	importJSON func(*ui.Context)
}

func New(paths config.Paths) *App {
	a := &App{
		paths:             paths,
		sessions:          session.NewStore(paths.DataDir),
		assets:            assets.NewStore(paths),
		theme:             newTheme(),
		icons:             map[string]*ui.Bitmap{},
		iconMisses:        map[string]bool{},
		abilityIcons:      map[string]*ui.Bitmap{},
		abilityIconMisses: map[string]bool{},
		feedArt:           newKillFeedArt(),
		wallMasks:         map[string]*wallMask{},
		wallMaskMisses:    map[string]bool{},
		selected:          -1,
		lastPlayerSlot:    focusNone,
		jobsSeen:          map[string]string{},
		jobFailuresSeen:   map[string]bool{},
		settings:          defaultDisplaySettings(),
		copyText:          mygo.Clipboard.WriteText,
		openFileDialog:    mygo.Dialog.Open,
		saveDialog:        mygo.Dialog.Save,
		openPath:          mygo.Shell.OpenPath,
		openURL:           openExternalURL,
		exitApp:           os.Exit,
	}
	a.loadNativeState()
	a.loadShareRoomID()
	a.importJSON = a.pickJSONFiles
	a.picker.vodAnalyzeFPS = defaultVODAnalyzeFPS
	a.shell.setTitle = a.setNativeWindowTitle

	exportsDir := filepath.Join(dataDirOf(paths), "exports")
	exports := videoexport.NewManager(exportsDir)
	exports.SetToolsDir(filepath.Join(dataDirOf(paths), "tools"))
	exports.CleanupStale()
	a.exports = exports
	a.exportAPI = exports
	a.resetExportDefaults()
	a.svc = service.NewReplayService(
		paths,
		library.NewStore(paths),
		a.assets,
		a.sessions,
		ingest.NewManager(paths),
		exports,
		"native",
		"dev",
		nil,
		nil,
	)
	a.api = newPickerAPI(a.svc)
	var (
		jobWakeMu    sync.Mutex
		jobWakeLast  time.Time
		jobWakeTimer *time.Timer
	)
	a.svc.SetOnJobChange(func() {
		const minInterval = 100 * time.Millisecond
		jobWakeMu.Lock()
		elapsed := time.Since(jobWakeLast)
		if elapsed >= minInterval {
			jobWakeLast = time.Now()
			if jobWakeTimer != nil {
				jobWakeTimer.Stop()
				jobWakeTimer = nil
			}
			jobWakeMu.Unlock()
			a.deferToUI(func() { a.jobsForce = true })
			return
		}
		if jobWakeTimer == nil {
			jobWakeTimer = time.AfterFunc(minInterval-elapsed, func() {
				jobWakeMu.Lock()
				jobWakeLast = time.Now()
				jobWakeTimer = nil
				jobWakeMu.Unlock()
				a.deferToUI(func() { a.jobsForce = true })
			})
		}
		jobWakeMu.Unlock()
	})
	a.bootLoader = a.loadBootData

	_ = a.applyBootData(a.loadBootData())
	a.boot.phase = bootReady
	a.resetDrawerForReplay()
	return a
}

func dataDirOf(paths config.Paths) string {
	if dir := strings.TrimSpace(paths.DataDir); dir != "" {
		return dir
	}
	return filepath.Join(os.TempDir(), "vlreplay")
}

func (a *App) reloadAsync() {
	if a.reloading {
		return
	}
	a.reloading = true
	a.runAsync(func() {
		items, err := a.api.listReplays()
		a.deferToUI(func() {
			a.reloading = false
			a.applyReloadResult(items, err)
		})
	})
}

func (a *App) applyReloadResult(items []library.ReplaySummary, err error) {
	if err != nil {
		a.errMsg = "ライブラリの読み込みに失敗しました: " + err.Error()
		a.notifyError("ライブラリの読み込みに失敗しました", err.Error())
		return
	}
	a.items = items
	a.errMsg = ""
	if len(items) == 0 {
		a.selected = -1
	} else if a.selected < 0 || a.selected >= len(items) {
		a.selected = 0
	}
}

func (a *App) Reload() {
	items, err := a.api.listReplays()
	if err != nil {
		a.errMsg = "ライブラリの読み込みに失敗しました: " + err.Error()
		a.notifyError("ライブラリの読み込みに失敗しました", err.Error())
		return
	}
	a.items = items
	a.errMsg = ""
	if len(items) == 0 {
		a.selected = -1
		return
	}
	if a.selected < 0 || a.selected >= len(items) {
		a.selected = 0
	}
}

// Open returns an error only when the payload cannot be read; an unparseable replay opens with an explanation.
func (a *App) Open(id string) error {
	a.cancelOpening()
	data, err := a.loadOpenedReplay(id, a.summaryCopy(id))
	if err != nil {
		return err
	}
	a.adoptOpenedReplay(data)
	return nil
}

func (a *App) View(c *ui.Context) {
	a.enterFrame()
	a.applyTextScale(a.effectiveTextScale(c.Preferences()))
	c.SetTheme(a.theme)
	a.globalKeys(c)
	a.applyPending()
	if a.screen != screenReplay && a.vodPreview.open {
		a.closeVODPreview()
	}
	a.applyShell()
	a.pumpJobs(c)
	a.pumpExport(c)
	a.flushToasts(c)
	a.flushAnnouncements(c)
	root := ui.Box(c).Fill()
	a.pollDrop(c.Root(), c)
	root.Children(func() {
		a.shellChrome(c)
		ui.Box(c).Grow(1).Children(func() {
			if a.boot.phase != bootReady {
				a.bootView(c)
				return
			}
			if a.screen == screenReplay && a.rep != nil {
				if a.workspace.active && a.workspace.match != nil {
					a.workspaceView(c)
				} else {
					a.replayView(c)
				}
			} else {
				a.libraryView(c)
			}
			a.settingsSheet(c)
			a.pickerModal(c)
			a.stratBoardModal(c)
			a.exportModal(c)
			a.helpModal(c)
			a.playerDetailModal(c)
			a.warningsModal(c)
			a.paletteModal(c)
			a.closeConfirmModal(c)
			a.openingOverlay(c)
		})
	})
	a.dropHint(c)
	a.toastViewport(c)
}

func (a *App) hasActiveWorkForClose() bool {
	if a.stateErr != "" || a.export.phase.busy() {
		return true
	}
	if a.opening.active || a.drop.importing || a.fileIO.active {
		return true
	}
	if a.picker.vlrBusy || a.picker.vlrExtractBusy || a.picker.vodAnalyzeBusy ||
		a.picker.vodCancelBusy || a.picker.vrfScanning || a.picker.vrfUploading {
		return true
	}
	if activeJobCount(a.jobs) > 0 {
		return true
	}
	a.closeVODPreview()
	return false
}

func (a *App) globalKeys(c *ui.Context) {
	if a.boot.phase == bootReady && !a.palette.open {
		if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyP) || c.Shortcut(ui.Cmd, ui.KeyK) {
			a.openPalette(c)
		}
	}
	if a.settingsPane.open && c.Shortcut(0, ui.KeyEscape) {
		a.settingsPane.open = false
		c.Invalidate()
		return
	}
	if c.Shortcut(0, ui.KeyF11) && !c.ShortcutRepeated() {
		if a.toggleFullScreen != nil {
			a.toggleFullScreen()
		}
		c.Invalidate()
	}
	if !c.FocusTakesText() && (c.Shortcut(0, ui.KeyF1) || c.Shortcut(ui.Shift, ui.KeySlash)) {
		a.toggleHelp(c)
	}
	if !c.FocusTakesText() && c.Shortcut(0, ui.KeySlash) {
		a.focusSearchRequested = true
		c.Invalidate()
	}
	if !c.FocusTakesText() && c.Shortcut(ui.Cmd, ui.KeyF) && !c.ShortcutRepeated() {
		a.focusSearchRequested = true
		c.Invalidate()
	}
	if c.Shortcut(ui.Cmd, ui.KeyO) && !c.FocusTakesText() && !c.ShortcutRepeated() {
		if a.importJSON != nil {
			a.importJSON(c)
		}
		c.Invalidate()
	}
}

// MyGo's Windows text backend and ui.Bitmap keep process-wide state, so a UI
// frame and the export worker's ui.Render must never overlap.
func (a *App) enterFrame() {
	if a.paintGateHeld {
		a.paintGate.Unlock()
	}
	a.paintGate.Lock()
	a.paintGateHeld = true
}

func (a *App) beginExportPaint() { a.paintGate.Lock() }

func (a *App) withExportPaint(paint func()) {
	a.beginExportPaint()
	defer a.endExportPaint()
	paint()
}

func (a *App) endExportPaint() { a.paintGate.Unlock() }

func (a *App) applyPending() {
	a.applyBackground()
	a.pickerApplyOps()
	if a.titleRenameFromTopBar {
		a.titleRenameFromTopBar = false
		if !a.picker.open {
			a.picker.notice, a.picker.err = "", ""
		}
	}
	a.applyExportStart()
	a.applyDrop()
	if a.rep != nil && a.rep.pendingSave {
		a.rep.pendingSave = false
		if a.rep.stratBoard != nil {
			a.saveStratBoard(a.rep)
		} else {
			a.saveSession(a.rep)
		}
	}
	if a.pendingReload {
		a.pendingReload = false
		if a.isInteractive() {
			a.reloadAsync()
		} else {
			a.Reload()
		}
	}
	if a.pendingClose {
		a.pendingClose = false
		a.closeVODPreview()
		a.resetWorkspace()
		if a.rep != nil {
			a.lastReplayID = a.rep.id
		}
		a.rep = nil
		a.screen = screenLibrary
		a.player.open = false
		a.annotPresets.reset()
		a.recordReplayClosed()
		a.Reload()
	}
	if a.pendingOpen != "" {
		id := a.pendingOpen
		a.pendingOpen = ""
		a.jobsTray.open = false
		a.annotPresets.reset()
		a.openReplayAsync(id)
	}
	a.applyPendingRoundJump()
	a.applyBootSeek()
	if a.rep != nil && a.rep.pendingFocus != focusKeep {
		a.rep.focusedSlot = a.rep.pendingFocus
		if a.rep.focusedSlot >= 0 {
			a.lastPlayerSlot = a.rep.focusedSlot
		}
		a.rep.pendingFocus = focusKeep
	}
	if a.rep != nil && a.rep.pendingDetail {
		a.rep.pendingDetail = false
		a.openPlayerDetail(a.rep.pendingDetailSlot)
	}
}

const (
	focusKeep = -2
	focusNone = -1
)

type replaySession struct {
	drawingState

	id      string
	title   string
	mapName string
	source  library.ReplaySource

	message       string
	messageDetail string

	bundle   *replay.Bundle
	mapAsset *assets.MapAsset

	wallMask   *wallMask
	rotation   int
	bitmap     *ui.Bitmap
	durationMs float64
	clock      playbackClock

	speedText string

	canonicalRotation int
	userRotation      int

	names map[string]string

	display renderDisplay

	extras         *replay.Extras
	extrasErr      string
	slidesRound    int
	slidesForRound []replay.SlideEntry

	focusedSlot  int
	pendingFocus int

	// inspectActive, not focusNone, marks "nothing inspected": slot 0 is a real slot.
	inspectSlot   int
	inspectActive bool

	titleEditing bool
	titleDraft   string

	pendingDetail     bool
	pendingDetailSlot int

	zoom, panX, panY float64
	zoomTarget       float64
	zoomAnchorX      float32
	zoomAnchorY      float32
	zoomAnimating    bool
	zoomLastTick     time.Time
	hoverSlot        int
	hoverX, hoverY   float32

	hover                mapHoverTarget
	hoverAbilityID       string
	hoverDoorID          string
	dragging             bool
	dragMoved            float32
	dragLastX, dragLastY float32
	rightPending         bool
	rightPressX          float32
	rightPressY          float32

	mapBounds ui.Rect

	stratBoard            *tactical.StratBoard
	stratStepIdx          int
	selectedTokenID       string
	selectedTokenIDs      map[string]bool
	draggingTokenID       string
	draggingTokenHandle   int
	tokenDragLastWorld    [2]float64
	tokenDragUndoSnap     drawSnapshot
	tokenDragUndoValid    bool
	tokenDragMoved        bool
	marqueeActive         bool
	marqueeStartX         float32
	marqueeStartY         float32
	marqueeEndX           float32
	marqueeEndY           float32
	rulerWeapon           string
	rulerFreehand         bool
	lineShowDist          bool
	lastDrawTool          tacticalTool
	stratDragItem         *stratPlacement
	stratDragStartWin     [2]float32
	stratDragActive       bool
	stratDragOverMap      bool
	stratDragWorld        [2]float64
	stratDragHandled      bool
	stratPlaceSeq         int
	stratShowGhost        bool
	stratStepDelConfirm   int
	stratTeam             string
	stratRoleFilter       string
	stratSelectedAgent    string
	stratArmed            *stratPlacement
	stratPlacing          bool
	stratPlaceStart       [2]float64
	stratPlaceEnd         [2]float64
	stratPaletteCollapsed bool
	stratPaletteScroll    ui.ScrollState
	stratStepEditing      bool
	stratStepDraft        string
	stratLastPNGPath      string
	tokenColorPick        ui.Color
	tokenColorPickFor     string
	tokenColorPickOpen    bool

	roundBarBounds  ui.Rect
	tileRowBounds   ui.Rect
	dockBounds      ui.Rect
	scrubHoverFrac  float64
	scrubTip        string
	scrubActive     bool
	scrubMarker     bool
	scrubWasPlaying bool

	tMs         float64
	roundIndex  int
	roundNumber int
	roundCount  int
	phase       replay.PhaseInfo
	defScore    int
	atkScore    int
	poses       []replay.Pose
	playerAt    [10]*replay.Player

	frame    *replay.FrameState
	frameMs  int64
	frameSet bool
	visual   *frameVisual

	icons     map[string]*ui.Bitmap
	iconScale float64

	abilityIcons map[string]*ui.Bitmap

	sampleMu *sync.Mutex
}

func (p *replaySession) buildPlayers() {
	if p.bundle == nil {
		return
	}
	for i := range p.bundle.Players {
		player := &p.bundle.Players[i]
		if player.Slot >= 0 && player.Slot < len(p.playerAt) {
			p.playerAt[player.Slot] = player
		}
	}
}

func (p *replaySession) refreshNames() {
	if p.bundle == nil || (len(p.bundle.DefaultCustomNames) == 0 && len(p.sess.CustomNames) == 0) {
		p.names = nil
		return
	}
	merged := make(map[string]string, len(p.bundle.DefaultCustomNames)+len(p.sess.CustomNames))
	for subject, name := range p.bundle.DefaultCustomNames {
		merged[subject] = name
	}
	for subject, name := range p.sess.CustomNames {
		if strings.TrimSpace(name) == "" {
			continue
		}
		merged[subject] = name
	}
	p.names = merged
}

func (p *replaySession) frameNames() map[string]string {
	if p.names != nil {
		return p.names
	}
	if p.bundle != nil {
		return p.bundle.DefaultCustomNames
	}
	return nil
}

func (p *replaySession) invalidateFrame() { p.frameSet = false }

func (p *replaySession) rotateMap(delta int) {
	p.userRotation = ((p.userRotation+delta*90)%360 + 360) % 360
	p.rotation = (p.canonicalRotation + p.userRotation) % 360
	if p.rotation < 0 {
		p.rotation += 360
	}
}

func (p *replaySession) deathClock(ms int64) string {
	if p.bundle != nil && p.roundIndex >= 0 && p.roundIndex < len(p.bundle.Rounds) {
		return formatDrawerClock(ms - p.bundle.Rounds[p.roundIndex].ResetMs)
	}
	return formatDrawerClock(ms)
}

func (p *replaySession) prepare(tMs float64) {
	p.tMs = tMs
	if p.bundle == nil || len(p.bundle.Rounds) == 0 {
		p.frame = nil
		p.visual = nil
		p.frameSet = false
		return
	}
	ri := replay.FindRoundIndexAtTime(p.bundle.Rounds, tMs)
	p.roundIndex = ri
	if p.drawRound != ri {
		p.adoptRound(ri)
	}
	round := &p.bundle.Rounds[ri]
	p.roundNumber = round.RoundNumber + 1
	p.roundCount = len(p.bundle.Rounds)
	p.phase = round.PhaseAt(tMs)
	p.defScore, p.atkScore = p.bundle.ScoreAt(ri, tMs)

	frameMs := int64(tMs)
	if p.frameSet && p.frameMs == frameMs && p.frame != nil {
		return
	}
	// The export worker samples the frame and the poses, so both are read under this lock.
	var samplePose func(float64) []replay.Pose
	if !p.display.hideTrails {
		samplePose = func(t float64) []replay.Pose { return p.bundle.PoseAt(ri, t) }
	}
	if p.sampleMu != nil {
		p.sampleMu.Lock()
	}
	p.frame = p.bundle.FrameStateAt(frameMs)
	layers := buildFrameLayers(p.frame, p.mapAsset, p.display, p.wallMask,
		round.ResetMs, samplePose)
	if p.sampleMu != nil {
		p.sampleMu.Unlock()
	}
	p.frameMs = frameMs
	p.frameSet = true
	p.visual = buildFrameVisual(p.frame, p.frameNames())
	p.visual.cones = layers.cones
	p.visual.trails = layers.trails
	p.poses = posesOfFrame(p.frame)
}

func posesOfFrame(frame *replay.FrameState) []replay.Pose {
	poses := make([]replay.Pose, 10)
	if frame == nil {
		return poses
	}
	for i := range frame.Players {
		ps := &frame.Players[i]
		if ps.Player.Slot >= 0 && ps.Player.Slot < len(poses) {
			poses[ps.Player.Slot] = ps.Pose
		}
	}
	return poses
}

func (a *App) summary(id string) *library.ReplaySummary {
	for i := range a.items {
		if a.items[i].ID == id {
			return &a.items[i]
		}
	}
	return nil
}

func (a *App) bundleDir(id string, source library.ReplaySource, summary *library.ReplaySummary) string {
	switch source {
	case library.SourceVLRR:
		if a.paths.DataDir != "" {
			cand := filepath.Join(a.paths.DataDir, "replays", id, "bundle")
			if info, err := os.Stat(cand); err == nil && info.IsDir() {
				return cand
			}
		}
		if a.paths.VLRRReplaysDir != "" {
			cand := filepath.Join(a.paths.VLRRReplaysDir, id, "bundle")
			if info, err := os.Stat(cand); err == nil && info.IsDir() {
				return cand
			}
		}
		if summary != nil && summary.Path != "" {
			return filepath.Dir(summary.Path)
		}
	case library.SourceImported:
		if summary != nil && summary.Path != "" {
			return filepath.Dir(summary.Path)
		}
	}
	return ""
}

func (a *App) resolveMap(mapURL, mapName string) *assets.MapAsset {
	if a.meta == nil {
		return nil
	}
	if mapURL != "" {
		if m, ok := a.meta.MapsByUrl[mapURL]; ok {
			return &m
		}
	}
	norm := strings.ToLower(strings.TrimSpace(mapName))
	if norm == "" {
		return nil
	}
	for url, m := range a.meta.MapsByUrl {
		lowerURL := strings.ToLower(url)
		if strings.ToLower(m.DisplayName) == norm || lowerURL == norm || strings.HasSuffix(lowerURL, "/"+norm) {
			return &m
		}
	}
	return nil
}

func (a *App) loadMinimap(m *assets.MapAsset) *ui.Bitmap {
	if m == nil || m.DisplayIconPath == nil {
		return nil
	}
	return a.loadAssetBitmap(*m.DisplayIconPath)
}

// vlrr assets are PNG and v2t assets WebP; the blank x/image/webp import registers that decoder.
func (a *App) loadAssetBitmap(assetPath string) *ui.Bitmap {
	rel := strings.TrimPrefix(assetPath, "/assets/")
	path, err := a.assets.ResolveImagePath(rel)
	if err != nil {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if bm, decErr := ui.DecodeBitmap(raw); decErr == nil {
		return bm
	}
	img, decErr := decodeImage(raw)
	if decErr != nil {
		return nil
	}
	return ui.NewBitmap(img)
}

func decodeImage(raw []byte) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(raw))
	return img, err
}

func (a *App) wallMaskFor(m *assets.MapAsset) *wallMask {
	if m == nil {
		return nil
	}
	key := strings.TrimSpace(m.MapURL)
	if key == "" && m.DisplayIconPath != nil {
		key = strings.TrimSpace(*m.DisplayIconPath)
	}
	if a.wallMasks == nil {
		a.wallMasks = map[string]*wallMask{}
	}
	if a.wallMaskMisses == nil {
		a.wallMaskMisses = map[string]bool{}
	}
	if mask, ok := a.wallMasks[key]; ok {
		return mask
	}
	if a.wallMaskMisses[key] {
		return nil
	}
	mask := a.loadWallMask(m)
	if mask == nil {
		a.wallMaskMisses[key] = true
		return nil
	}
	a.wallMasks[key] = mask
	return mask
}

func (a *App) loadWallMask(m *assets.MapAsset) *wallMask {
	if a.assets == nil || m == nil || m.DisplayIconPath == nil {
		return nil
	}
	rel := strings.TrimPrefix(*m.DisplayIconPath, "/assets/")
	path, err := a.assets.ResolveImagePath(rel)
	if err != nil {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	img, err := decodeImage(raw)
	if err != nil {
		return nil
	}
	return buildWallMask(img)
}

func agentIconFrom(icons map[string]*ui.Bitmap, agentUUID string) *ui.Bitmap {
	if agentUUID == "" || icons == nil {
		return nil
	}
	return icons[agentUUID]
}

func (a *App) agentIconAssetPath(agentUUID string) string {
	if agentUUID == "" || a.meta == nil {
		return ""
	}
	agent, ok := a.meta.AgentsByUuid[agentUUID]
	if !ok || agent.IconPath == nil {
		return ""
	}
	return *agent.IconPath
}

func (a *App) agentIcon(agentUUID string) *ui.Bitmap {
	if agentUUID == "" || a.meta == nil {
		return nil
	}
	if bm, ok := a.icons[agentUUID]; ok {
		return bm
	}
	if a.iconMisses[agentUUID] {
		return nil
	}
	if a.agentIconAssetPath(agentUUID) == "" {
		a.iconMisses[agentUUID] = true
		return nil
	}
	bm := a.loadAgentIcon(agentUUID)
	if bm == nil {
		a.iconMisses[agentUUID] = true
		return nil
	}
	a.icons[agentUUID] = bm
	return bm
}

// The export worker must own its bitmaps: ui.Bitmap keeps per-renderer state.
func (a *App) loadAgentIcon(agentUUID string) *ui.Bitmap {
	path := a.agentIconAssetPath(agentUUID)
	if path == "" {
		return nil
	}
	return a.loadAssetBitmap(path)
}

func fallbackTitle(title, id string) string {
	if strings.TrimSpace(title) != "" {
		return title
	}
	return id
}

func formatDuration(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	sec := ms / 1000
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}
