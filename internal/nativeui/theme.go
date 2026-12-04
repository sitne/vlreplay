package nativeui

import (
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/theme"
)

// Colors follow the War Room design language defined in internal/theme so the
// Native UI, Web UI stylesheet, and WASM canvas share a single source of truth.
const (
	colorBGDeep       = theme.BGDeep
	colorBGPanel      = theme.BGPanel
	colorBGCard       = theme.BGCard
	colorBGHover      = theme.BGHover
	colorText         = theme.Text
	colorTextMuted    = theme.TextMuted
	colorAccent       = theme.Accent
	colorAccentStrong = theme.AccentStrong
	colorDefender     = theme.Defender
	colorAttacker     = theme.Attacker

	// Borders come in two weights (F-26). Decorative hairlines — panel edges,
	// section rules, dividers — only group. A control's outline uses
	// colorBorderControl (WCAG >= 3:1 against panel/card/app surfaces).
	colorBorderDecorative = theme.BorderDecorative
	colorBorderControl    = theme.BorderControl

	// colorDisabledFill is the flat neutral fill a disabled control takes on top
	// of MyGo's half-opacity dimming (F-27).
	colorDisabledFill = theme.DisabledFill

	// The team tint drawn inside an icon ring and on a kill-feed name.
	colorDefenderBorder = "#5efce8"
	colorAttackerBorder = "#ff7b86"
	// Death X markers keep the WebView's slightly different team hues.
	colorDeathDefender = "#22d3ee"
	colorDeathAttacker = theme.Attacker

	// The HUD's hp/shield/overheal bar tokens (--bar-hp, --bar-shield,
	// --bar-overheal, --state-danger).
	colorBarHP       = "#f8fafc"
	colorBarShield   = "#60a5fa"
	colorBarOverheal = "#d946ef"
	colorDanger      = "#f87171"
	colorWarn        = "#fbbf24"
	colorGold        = "#facc15"

	// The HP arc around a player icon's team ring (renderer.ts drawPlayer,
	// MAP-25): white above 30 hp and this red at 30 or below.
	colorHPLow = "#ef4444"

	// The metric scale bar (renderer.ts drawScaleBar, MAP-28).
	colorScaleBarBox  = "#0b1118"
	colorScaleBarLine = "#e2e8f0"

	// Map furniture: doors, the spike halo and its blast ring.
	colorSlate         = "#94a3b8"
	colorDoorMoving    = "#38bdf8"
	colorDoorJamb      = "#cbd5e1"
	colorDoorHover     = "#fde047"
	colorDoorRotating  = "#f59e0b"
	colorBreakableHigh = "#d97706"
	colorBreakableMid  = "#f97316"
	colorDoorBreakFill = "#ef4444"
	colorSwitchLED     = "#22c55e"
	colorSpikePlanted  = "#ef4444"
	colorSpikeDefused  = "#38bdf8"
	colorSpikeExploded = "#f97316"
	colorSpikeDropped  = "#cbd5e1"

	// colorTracer is the shot-tracer yellow; the tracer's target dot uses colorDanger.
	colorTracer = "#fde047"

	// The ability icon badge's palette and floating entity tooltip.
	colorAbilityBadge = "#090e14"
	colorTooltipBG    = theme.TooltipBG
	colorTooltipTitle = theme.TooltipTitle
	colorTooltipSub   = theme.TooltipSub

	// colorSelection is the accent a selected tactical drawing is outlined in.
	colorSelection = theme.Selection

	// The map canvas's static radial backdrop (MAP-1): colorMapWash at the
	// centre fading to colorBGDeep at 70 % of the canvas's longer side.
	colorMapWash = theme.MapWash

	// Timeline round outcome tiles and buy phase tokens.
	colorWinDefender = "#0d9488"
	colorWinAttacker = "#e11d48"
	colorWinUnknown  = "#334155"
	colorBuyPhase    = "#60a5fa"

	// Planted and post-round timeline zones.
	colorPlantZone  = "#ef4444"
	colorPostZone   = "#cbd5e1"
	colorMarkerDark = theme.BGDeep

	// Desktop shell title bar and command palette chrome.
	colorShellBar        = "#05070a"
	colorPalettePanel    = "#111821"
	colorPaletteSelected = "#1b2632"
)

// The app's type scale (F-25).
const (
	baseFontSizeMeta    = 11
	baseFontSizeSmall   = 12
	baseFontSizeBody    = 13
	baseFontSizeTitle   = 15
	baseFontSizeHeading = 17
	baseFontSizeDisplay = 22
)

// The live type scale: applyTextScale sets these from the base values.
var (
	fontSizeMeta    float32 = baseFontSizeMeta
	fontSizeSmall   float32 = baseFontSizeSmall
	fontSizeBody    float32 = baseFontSizeBody
	fontSizeTitle   float32 = baseFontSizeTitle
	fontSizeHeading float32 = baseFontSizeHeading
	fontSizeDisplay float32 = baseFontSizeDisplay
)

// textScaleMax caps the text-size preference: the audits' 150 % enlargement
// case, and the largest scale the 960×600 layout still lays out.
const textScaleMax = 1.5

// currentTextScale is the factor applyTextScale last installed.
var currentTextScale float32 = 1

// applyTextScale installs a text-size factor into the package's type scale and
// the app theme.
func (a *App) applyTextScale(scale float32) {
	if !finite(float64(scale)) || scale < 1 {
		scale = 1
	}
	if scale > textScaleMax {
		scale = textScaleMax
	}
	currentTextScale = scale
	fontSizeMeta = baseFontSizeMeta * scale
	fontSizeSmall = baseFontSizeSmall * scale
	fontSizeBody = baseFontSizeBody * scale
	fontSizeTitle = baseFontSizeTitle * scale
	fontSizeHeading = baseFontSizeHeading * scale
	fontSizeDisplay = baseFontSizeDisplay * scale
	a.theme.FontSize = fontSizeBody
}

// effectiveTextScale is the factor the current frame's type scale uses.
func (a *App) effectiveTextScale(p ui.Preferences) float32 {
	scale := a.settings.textScale
	if !finite(float64(scale)) || scale < 1 {
		scale = 1
	}
	if osScale := p.TextScale; osScale > scale {
		scale = osScale
	}
	if scale > textScaleMax {
		scale = textScaleMax
	}
	return scale
}

// textScalePresets are the 表示設定 sheet's 文字サイズ choices.
var textScalePresets = []float32{1, 1.25, 1.5}

// The app's spacing scale (F-42).
const (
	spaceXS = 4
	spaceS  = 8
	spaceM  = 12
	spaceL  = 16

	controlHitSize   = 44
	transportHitSize = 44
	hitSize          = 32
)

// newTheme builds the app's dark theme.
func newTheme() *ui.Theme {
	t := ui.DarkTheme()
	t.Background = ui.Hex(colorBGDeep)
	t.Surface = ui.Hex(colorBGPanel)
	t.SurfaceHover = ui.Hex(colorBGHover)
	t.SurfacePressed = ui.Hex(colorBGCard)
	t.Border = ui.Hex(colorBorderControl)
	t.Text = ui.Hex(colorText)
	t.TextMuted = ui.Hex(colorTextMuted)
	t.Accent = ui.Hex(colorAccent)
	t.AccentHover = ui.Hex("#ffd27a")
	t.AccentPressed = ui.Hex("#d99a2b")
	t.AccentText = ui.Hex("#1a1205")
	t.Danger = ui.Hex(colorAttacker)
	t.Warning = ui.Hex(colorAccent)
	t.Success = ui.Hex(colorDefender)
	t.Selection = ui.Hex(colorAccent).Alpha(0.28)
	t.Focus = ui.Hex(colorAccentStrong).Alpha(0.7)
	t.Scrollbar = ui.Hex(colorAccent).Alpha(0.35)
	t.Radius = 3
	t.Spacing = spaceXS
	t.FontSize = fontSizeBody
	return t
}

// defenderColor and attackerColor are the team dot colors.
var (
	defenderColor = ui.Hex(colorDefender)
	attackerColor = ui.Hex(colorAttacker)
)
