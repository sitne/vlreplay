package nativeui

// App state persistence: the native app's restart state lives in a small JSON
// document under the app's data directory (DataDir/native_state.json), the
// native counterpart of the WebView app's localStorage preferences and URL
// screen. It records the screen and replay showing, the coaching drawer, the
// drawing toolbar's selection and the display settings (layer toggles and icon
// scales, which the WebView keeps in useDisplayPrefs' localStorage entry and
// mirrors into the replay session's IconScales).
//
// The file is a convenience, never a source of truth: a missing or corrupt file
// leaves every default in place and keeps the app usable (the settings dialog
// shows what failed), and every field is written by the code that owns it.
// Writes are immediate and atomic (a temp file and a rename), since the state
// changes are user actions a frame apart at most and the document is tiny.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sitne/vlreplay/internal/session"
)

// nativeStateFilename is the document's file name under paths.DataDir.
const nativeStateFilename = "native_state.json"

// nativeStateVersion is the document's version, so a future change can tell old
// files apart. Reading ignores it; writing stamps it.
const nativeStateVersion = 1

// nativeStateFile is the on-disk app state.
//
// The layer keys are the WebView's (src/app/useDisplayPrefs.ts) so the two
// front ends' preferences read alike; showKillFeed and showHPBars are the
// native app's own additions for the layers only it can toggle.
type nativeStateFile struct {
	Version      int                `json:"version"`
	Screen       string             `json:"screen,omitempty"`
	LastReplayID string             `json:"lastReplayId,omitempty"`
	DrawerOpen   bool               `json:"drawerOpen"`
	Tool         string             `json:"tool,omitempty"`
	DrawColor    string             `json:"drawColor,omitempty"`
	Layers       nativeLayerState   `json:"layers"`
	IconScales   session.IconScales `json:"iconScales"`
	// Palettes, ActivePalette and Presets are the drawing layer's colour
	// palettes and line presets (drawpresets.go). They are app-wide — every
	// replay draws with them — so they live here rather than in a session; the
	// built-in palettes are written out too, because their colours are the
	// user's to change.
	Palettes      []annotationPalette `json:"palettes,omitempty"`
	ActivePalette string              `json:"activePalette,omitempty"`
	Presets       []annotationPreset  `json:"presets,omitempty"`
	// HUDCollapsed remembers the player inspector folded into its 28 px rail
	// (PLR-2), the native counterpart of the WebView's manual inspector
	// collapse.
	HUDCollapsed bool `json:"hudCollapsed,omitempty"`
	// ToolRailCollapsed remembers the drawing tool rail folded into its 28 px
	// column (toolrail.go), so the map a user made room for comes back the same
	// width after a restart.
	ToolRailCollapsed bool `json:"toolRailCollapsed,omitempty"`
	// TextScale is the 文字サイズ preference (1, 1.25 or 1.5): the app's own
	// text scale, since its custom-painted text does not follow the OS text
	// size through the theme (I-07).
	TextScale float32 `json:"textScale,omitempty"`
}

// nativeLayerState is the layer toggles in the WebView's names.
type nativeLayerState struct {
	ShowVision    bool `json:"showVision"`
	WallOcclusion bool `json:"wallOcclusion"`
	ShowAbilities bool `json:"showAbilities"`
	ShowTracers   bool `json:"showTracers"`
	ShowTrails    bool `json:"showTrails"`
	ShowCallouts  bool `json:"showCallouts"`
	ShowKillFeed  bool `json:"showKillFeed"`
	ShowHPBars    bool `json:"showHPBars"`
	// ShowRuler is the 定規 display layer, which the native app owns. A state
	// file written before it existed has no key for it, and loadNativeState
	// decodes into the defaults, so those files keep the layer on.
	ShowRuler bool `json:"showRuler"`
}

// nativeStatePath is where the state document lives: beside the sessions and
// the exports directories, under the same DataDir (with the same temp fallback
// dataDirOf gives a path-less configuration).
func (a *App) nativeStatePath() string {
	return filepath.Join(dataDirOf(a.paths), nativeStateFilename)
}

// defaultNativeState is the state a fresh install starts from: the library
// screen, the drawer closed, the pan tool and the default display prefs.
func defaultNativeState() nativeStateFile {
	layers := defaultLayerPrefs()
	scales := defaultIconScales()
	return nativeStateFile{
		Version:       nativeStateVersion,
		Screen:        "library",
		Tool:          toolName(toolPan),
		DrawColor:     defaultDrawColor,
		Layers:        layers.toNativeState(),
		IconScales:    scales,
		Palettes:      builtinPalettes(),
		ActivePalette: paletteTacticalID,
		TextScale:     1,
	}
}

// nativeStateDocument is the app's current state in the on-disk shape.
func (a *App) nativeStateDocument() nativeStateFile {
	doc := defaultNativeState()
	if a.rep != nil {
		doc.Screen = "replay"
		doc.LastReplayID = a.rep.id
	} else {
		doc.Screen = "library"
		doc.LastReplayID = a.lastReplayID
	}
	doc.DrawerOpen = a.drawer.open
	doc.Tool = toolName(a.settings.tool)
	doc.DrawColor = a.settings.drawColor
	doc.Layers = a.settings.layers.toNativeState()
	doc.IconScales = a.settings.iconScales
	doc.Palettes = a.settings.palettes
	doc.ActivePalette = a.settings.activePalette
	doc.Presets = a.settings.presets
	doc.HUDCollapsed = a.settings.hudCollapsed
	doc.ToolRailCollapsed = a.settings.toolRailCollapsed
	doc.TextScale = clampTextScale(a.settings.textScale)
	return doc
}

// nativeStateSaveKey is the notifyOnce key of a failed app-state save: one
// toast until a save succeeds again, never one per change.
const nativeStateSaveKey = "native-state-save"

// loadNativeState reads the persisted state in New. A missing file leaves the
// defaults; a corrupt one leaves the defaults and records why for the settings
// dialog, so a broken preferences file can never keep the app from starting.
func (a *App) loadNativeState() {
	path := a.nativeStatePath()
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			a.stateErr = "アプリ状態を読み込めませんでした: " + err.Error()
			a.notifyWarning("アプリ状態を読み込めませんでした", err.Error())
		}
		return
	}
	doc := defaultNativeState()
	if err := json.Unmarshal(raw, &doc); err != nil {
		a.stateErr = "アプリ状態のファイルが壊れています: " + err.Error()
		a.notifyWarning("アプリ状態のファイルが壊れています", err.Error())
		return
	}
	a.applyNativeState(doc)
}

// applyNativeState installs a loaded document into the app's live state. Values
// are clamped and unknown names fall back to the defaults, so a hand-edited file
// cannot put the app in a state its UI cannot leave.
func (a *App) applyNativeState(doc nativeStateFile) {
	a.settings.layers = layerPrefsFromNativeState(doc.Layers)
	a.settings.iconScales = clampIconScales(doc.IconScales)
	a.settings.hudCollapsed = doc.HUDCollapsed
	a.settings.toolRailCollapsed = doc.ToolRailCollapsed
	a.settings.textScale = clampTextScale(doc.TextScale)
	a.settings.tool = parseToolName(doc.Tool)
	// A stored stroke colour is kept only when it is a real colour; a
	// hand-edited file falls back to the default rather than handing the painter
	// a string it cannot read.
	if color, ok := normalizeHexColor(doc.DrawColor); ok {
		a.settings.drawColor = color
	}
	// The palettes and presets are clamped and validated like every other
	// persisted value: a hand-edited file cannot install a palette with a
	// broken colour, nor grow either list past what the UI can manage.
	a.settings.palettes = normalizePalettes(doc.Palettes)
	a.settings.activePalette = normalizeActivePalette(doc.ActivePalette, a.settings.palettes)
	a.settings.presets = normalizePresets(doc.Presets)
	a.drawer.open = doc.DrawerOpen
	a.lastReplayID = strings.TrimSpace(doc.LastReplayID)
	if doc.Screen == "replay" {
		a.lastScreen = screenReplay
	} else {
		a.lastScreen = screenLibrary
	}
}

// saveNativeState writes the app state, atomically. It is called whenever a
// persisted value changes and when a replay opens or closes, so a crash loses at
// most the very last action. A write failure is kept for the settings dialog and
// surfaced once as a toast: the change itself is not undone, and a state that
// cannot be written would otherwise fail silently on every later change.
func (a *App) saveNativeState() {
	raw, err := json.MarshalIndent(a.nativeStateDocument(), "", "  ")
	if err != nil {
		a.stateSaveFailed(err)
		return
	}
	dir := dataDirOf(a.paths)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		a.stateSaveFailed(err)
		return
	}
	tmp, err := os.CreateTemp(dir, nativeStateFilename+".*.tmp")
	if err != nil {
		a.stateSaveFailed(err)
		return
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(raw); err != nil {
		cleanup()
		a.stateSaveFailed(err)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		a.stateSaveFailed(err)
		return
	}
	if err := os.Rename(tmpPath, a.nativeStatePath()); err != nil {
		_ = os.Remove(tmpPath)
		a.stateSaveFailed(err)
		return
	}
	a.stateErr = ""
	a.clearNotifyOnce(nativeStateSaveKey)
}

// stateSaveFailed records an app-state write failure once: the message stays for
// the settings dialog and the toast is raised the first time only, so a
// persistent failure (a read-only data directory) does not toast per change.
func (a *App) stateSaveFailed(err error) {
	a.stateErr = "アプリ状態を保存できませんでした: " + err.Error()
	a.notifyOnce(toastError, nativeStateSaveKey, "設定を保存できませんでした", err.Error())
}

// RestoreLastReplay reopens the replay or saved board the last session was
// showing, when the last screen was the replay screen and the document still
// exists. The desktop integration calls it at startup instead of opening one
// itself, so the app starts where the user left off; a deleted document (or a
// library the flag never chose) leaves the library screen showing.
func (a *App) RestoreLastReplay() {
	if a.rep != nil || a.lastScreen != screenReplay {
		return
	}
	id := strings.TrimSpace(a.lastReplayID)
	if id == "" {
		return
	}
	if a.summary(id) == nil && a.savedStratBoard(id) == nil {
		return
	}
	if err := a.Open(id); err != nil {
		a.errMsg = err.Error()
		a.notifyError("前回のリプレイを開けませんでした", err.Error())
	}
}

// recordReplayOpened persists the replay or board just opened and the screen
// it put the app on. Open and the board open path call it once the session is
// loaded, so the state file never points at a document that failed to open.
func (a *App) recordReplayOpened(id string) {
	a.lastScreen = screenReplay
	a.lastReplayID = id
	a.saveNativeState()
}

// recordReplayClosed persists the return to the library screen, keeping the
// last replay id so the file still says what was opened last.
func (a *App) recordReplayClosed() {
	a.lastScreen = screenLibrary
	if a.rep != nil {
		a.lastReplayID = a.rep.id
	}
	a.saveNativeState()
}

// toolName is a tool's persisted name.
func toolName(tool tacticalTool) string {
	switch tool {
	case toolRuler:
		return "ruler"
	case toolPen:
		return "pen"
	case toolArrow:
		return "arrow"
	case toolEraser:
		return "eraser"
	default:
		return "pan"
	}
}

// parseToolName reads a persisted tool name, falling back to the pan tool.
func parseToolName(name string) tacticalTool {
	switch strings.TrimSpace(name) {
	case "ruler":
		return toolRuler
	case "pen":
		return toolPen
	case "arrow":
		return toolArrow
	case "eraser":
		return toolEraser
	default:
		return toolPan
	}
}

// SeekTo moves the playhead to ms, for startup flags and tests.
func (a *App) SeekTo(ms float64) {
	if a.rep == nil {
		return
	}
	a.rep.clock.seek(ms, time.Now())
	a.rep.prepare(a.rep.clock.T())
}
