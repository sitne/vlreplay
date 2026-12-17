package nativeui

// Thin Native UI adapter for tactical colour palettes and line presets.
// Core data types, limits, built-ins, hex validation, and normalization live in
// internal/tactical/presets.go so Native UI, Web UI, and strat boards share the
// exact same palette/preset contract.

import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/tactical"
)

const (
	maxPalettes         = tactical.MaxPalettes
	maxPaletteColors    = tactical.MaxPaletteColors
	maxPresets          = tactical.MaxPresets
	maxPaletteNameRunes = tactical.MaxPaletteNameRunes
	maxPresetNameRunes  = tactical.MaxPresetNameRunes

	paletteTacticalID = tactical.PaletteTacticalID
	paletteTeamID     = tactical.PaletteTeamID
	paletteWarroomID  = tactical.PaletteWarroomID

	presetArrowID    = tactical.PresetArrowID
	presetLineID     = tactical.PresetLineID
	presetDashedID   = tactical.PresetDashedID
	presetEmphasisID = tactical.PresetEmphasisID
)

type annotationPalette = tactical.Palette
type annotationPreset = tactical.Preset

func builtinPalettes() []annotationPalette { return tactical.BuiltinPalettes() }
func builtinPresets() []annotationPreset   { return tactical.BuiltinPresets() }
func isBuiltinPaletteID(id string) bool    { return tactical.IsBuiltinPaletteID(id) }
func isBuiltinPresetID(id string) bool     { return tactical.IsBuiltinPresetID(id) }

func tacticalPaletteColors() []string {
	return append([]string(nil), tactical.DefaultTacticalColors...)
}

var drawPresetSeq atomic.Uint64

func newDrawPresetID(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36) + "-" +
		strconv.FormatUint(drawPresetSeq.Add(1), 36)
}

func normalizeHexColor(raw string) (string, bool) { return tactical.NormalizeHexColor(raw) }
func normalizeColorList(in []string) []string     { return tactical.NormalizeColorList(in) }
func normalizePalettes(in []annotationPalette) []annotationPalette {
	return tactical.NormalizePalettes(in)
}
func normalizeActivePalette(id string, palettes []annotationPalette) string {
	return tactical.NormalizeActivePalette(id, palettes)
}
func normalizePresets(in []annotationPreset) []annotationPreset {
	return tactical.NormalizePresets(in)
}
func normalizePreset(in annotationPreset) (annotationPreset, bool) {
	return tactical.NormalizePreset(in)
}
func normalizeEntryName(name, fallback string, max int) string {
	return tactical.NormalizeEntryName(name, fallback, max)
}
func capRunes(s string, n int) string { return tactical.CapRunes(s, n) }

// drawColorNames names the built-in palettes' colours that are not in the rail's
// original four (drawColors), so a chip from the チーム or ウォールーム palette is
// announced by a colour word rather than a hex string. A colour the user typed
// has no entry and is named by its hex, which is the honest name for it.
var drawColorNames = map[string]string{
	"#1de9b6": "ミント",
	"#ff4655": "レッド",
	"#f5b642": "アンバー",
	"#eef3f7": "オフホワイト",
	"#4ade80": "グリーン",
	"#fb923c": "オレンジ",
	"#a78bfa": "パープル",
	"#f472b6": "ピンク",
	"#2dd4bf": "ティール",
	"#94a3b8": "グレー",
	"#a3e635": "ライム",
	"#fb7185": "ローズ",
	"#8b98a8": "グレー",
	"#ff5468": "コーラル",
	"#2ce8c8": "ターコイズ",
}

// drawColorName is the word a colour chip is labelled with: the built-in name
// for a known colour, else the hex itself.
func drawColorName(color string) string {
	for _, spec := range drawColors {
		if strings.EqualFold(spec.color, color) {
			return spec.label
		}
	}
	if name, ok := drawColorNames[strings.ToLower(color)]; ok {
		return name
	}
	return color
}

// paletteIndex is the index of the palette with id, or -1.
func (a *App) paletteIndex(id string) int {
	for i := range a.settings.palettes {
		if a.settings.palettes[i].ID == id {
			return i
		}
	}
	return -1
}

// activePalette is the palette the rail shows and the popover edits: the
// persisted choice, or the first palette when the choice no longer exists.
func (a *App) activePalette() annotationPalette {
	if i := a.paletteIndex(a.settings.activePalette); i >= 0 {
		return a.settings.palettes[i]
	}
	if len(a.settings.palettes) > 0 {
		return a.settings.palettes[0]
	}
	return annotationPalette{
		ID: paletteTacticalID, Name: "タクティカル", Colors: tacticalPaletteColors(),
	}
}

// activePaletteCustom reports whether the active palette may be deleted.
func (a *App) activePaletteCustom() bool {
	return !isBuiltinPaletteID(a.settings.activePalette)
}

// setActivePalette switches the rail's palette and persists the choice.
func (a *App) setActivePalette(id string) bool {
	if a.paletteIndex(id) < 0 || a.settings.activePalette == id {
		return false
	}
	a.settings.activePalette = id
	a.saveNativeState()
	return true
}

// addPalette creates a custom palette as a copy of the active one, names it
// カスタム N, switches to it and persists it. It returns the reason it could not
// when the palette limit is reached.
func (a *App) addPalette() string {
	if len(a.settings.palettes) >= maxPalettes {
		return fmt.Sprintf("パレットは %d 個までです", maxPalettes)
	}
	base := a.activePalette()
	pal := annotationPalette{
		ID:     newDrawPresetID("palette"),
		Name:   nextCustomPaletteName(a.settings.palettes),
		Colors: append([]string(nil), base.Colors...),
	}
	a.settings.palettes = append(a.settings.palettes, pal)
	a.settings.activePalette = pal.ID
	a.saveNativeState()
	return ""
}

// nextCustomPaletteName returns the first unused カスタム N name.
func nextCustomPaletteName(palettes []annotationPalette) string {
	used := make(map[string]bool, len(palettes))
	for _, pal := range palettes {
		used[pal.Name] = true
	}
	for n := 1; ; n++ {
		name := fmt.Sprintf("カスタム %d", n)
		if !used[name] {
			return name
		}
	}
}

// deleteActivePalette removes the active palette when it is a custom one and
// falls back to the built-in tactical palette.
func (a *App) deleteActivePalette() bool {
	if !a.activePaletteCustom() {
		return false
	}
	id := a.settings.activePalette
	out := make([]annotationPalette, 0, len(a.settings.palettes))
	for _, pal := range a.settings.palettes {
		if pal.ID != id {
			out = append(out, pal)
		}
	}
	a.settings.palettes = out
	a.settings.activePalette = paletteTacticalID
	a.saveNativeState()
	return true
}

// addPaletteColor adds a validated colour to the active palette and selects it
// for drawing. It returns the reason a colour was rejected, or "" on success.
func (a *App) addPaletteColor(raw string) string {
	color, ok := normalizeHexColor(raw)
	if !ok {
		return "色は 6 桁の hex（例: #38bdf8）で入力してください"
	}
	i := a.paletteIndex(a.settings.activePalette)
	if i < 0 {
		return "パレットが見つかりません"
	}
	pal := a.settings.palettes[i]
	if len(pal.Colors) >= maxPaletteColors {
		return fmt.Sprintf("1 つのパレットに追加できる色は %d 個までです", maxPaletteColors)
	}
	for _, existing := range pal.Colors {
		if existing == color {
			return "その色はすでにパレットにあります"
		}
	}
	pal.Colors = append(pal.Colors, color)
	a.settings.palettes[i] = pal
	a.saveNativeState()
	return ""
}

// removePaletteColor removes a colour from the active palette, keeping at least
// one colour in it. The current stroke colour is left alone: it stays a valid
// colour for the marks already drawn.
func (a *App) removePaletteColor(color string) bool {
	i := a.paletteIndex(a.settings.activePalette)
	if i < 0 {
		return false
	}
	pal := a.settings.palettes[i]
	if len(pal.Colors) <= 1 {
		return false
	}
	out := make([]string, 0, len(pal.Colors)-1)
	removed := false
	for _, existing := range pal.Colors {
		if existing == color && !removed {
			removed = true
			continue
		}
		out = append(out, existing)
	}
	if !removed {
		return false
	}
	pal.Colors = out
	a.settings.palettes[i] = pal
	a.saveNativeState()
	return true
}

// allPresets is the preset list the popover shows: the built-ins first, then
// the user's own in the order they were saved.
func (a *App) allPresets() []annotationPreset {
	out := builtinPresets()
	return append(out, a.settings.presets...)
}

// presetIndex is the index into allPresets of the preset with id, or -1.
func (a *App) presetIndex(id string) int {
	for i, preset := range a.allPresets() {
		if preset.ID == id {
			return i
		}
	}
	return -1
}

// applyAnnotationPreset installs a preset as the look of the next mark: it
// selects the preset's kind of tool, sets the style and width the drawing layer
// reads for the next stroke, switches the stroke colour, and remembers the tool
// and colour as the app state. It never changes the active palette.
func (a *App) applyAnnotationPreset(p *replaySession, preset annotationPreset) {
	if p == nil {
		return
	}
	if preset.Kind == annotationKindArrow {
		p.setTool(toolArrow)
	} else {
		p.setTool(toolPen)
	}
	style := preset.Style
	p.drawStyle = &style
	p.drawWidth = preset.Width
	p.drawPreset = preset.ID
	p.drawColor = preset.Color
	a.settings.tool = p.tool
	a.settings.drawColor = preset.Color
	a.saveNativeState()
	a.announce("プリセットを適用: " + preset.Name)
}

// saveCurrentPreset saves the rail's current look — the tool's kind, the style
// and width in effect, and the stroke colour — as a new user preset. It returns
// the created preset and the reason it could not be created, if any.
func (a *App) saveCurrentPreset(p *replaySession, name string) (annotationPreset, string) {
	if p == nil {
		return annotationPreset{}, "リプレイを開いてください"
	}
	if len(a.allPresets()) >= maxPresets {
		return annotationPreset{}, fmt.Sprintf("プリセットは %d 件までです", maxPresets)
	}
	color, ok := normalizeHexColor(p.drawColor)
	if !ok {
		return annotationPreset{}, "現在の描画色が不正です"
	}
	kind := annotationKindPen
	if p.tool == toolArrow {
		kind = annotationKindArrow
	}
	style := kindDefaultStyle(kind)
	if p.drawStyle != nil {
		style = *p.drawStyle
	}
	preset := annotationPreset{
		ID:    newDrawPresetID("preset"),
		Name:  normalizeEntryName(name, nextCustomPresetName(a.allPresets()), maxPresetNameRunes),
		Kind:  kind,
		Style: style,
		Width: p.drawWidth,
		Color: color,
	}
	normalized, valid := normalizePreset(preset)
	if !valid {
		return annotationPreset{}, "プリセットを保存できませんでした"
	}
	a.settings.presets = append(a.settings.presets, normalized)
	a.saveNativeState()
	a.announce("プリセットを保存: " + normalized.Name)
	return normalized, ""
}

// nextCustomPresetName returns the first unused プリセット N name.
func nextCustomPresetName(presets []annotationPreset) string {
	used := make(map[string]bool, len(presets))
	for _, preset := range presets {
		used[preset.Name] = true
	}
	for n := 1; ; n++ {
		name := fmt.Sprintf("プリセット %d", n)
		if !used[name] {
			return name
		}
	}
}

// deletePreset removes a user preset. A built-in cannot be deleted. The applied
// look survives: only the preset's name goes, so the marks the user is about to
// draw keep the style and colour they chose.
func (a *App) deletePreset(p *replaySession, id string) bool {
	if isBuiltinPresetID(id) {
		return false
	}
	out := make([]annotationPreset, 0, len(a.settings.presets))
	removed := false
	for _, preset := range a.settings.presets {
		if preset.ID == id {
			removed = true
			continue
		}
		out = append(out, preset)
	}
	if !removed {
		return false
	}
	a.settings.presets = out
	if p != nil && p.drawPreset == id {
		p.drawPreset = ""
	}
	a.saveNativeState()
	return true
}

// clearMarkStyle drops the applied preset's look, returning the next mark to the
// tool's own default. The palette's colour is untouched.
func (p *replaySession) clearMarkStyle() {
	p.drawStyle = nil
	p.drawWidth = 0
	p.drawPreset = ""
}

// kindDefaultStyle is the style a mark of kind gets when no preset is applied:
// a solid line, and an arrowhead only on the straight kind.
func kindDefaultStyle(kind string) session.AnnotationStyle {
	style := session.AnnotationStyle{Dash: session.DashSolid, StartCap: session.CapNone, EndCap: session.CapNone}
	if kind == annotationKindArrow {
		style.EndCap = session.CapArrow
	}
	return style
}

// dashLabel is a dash style's Japanese name.
func dashLabel(dash string) string {
	switch dash {
	case session.DashDashed:
		return "破線"
	case session.DashDotted:
		return "点線"
	default:
		return "実線"
	}
}

// capLabel is a cap's Japanese name.
func capLabel(cap string) string {
	switch cap {
	case session.CapArrow:
		return "矢印"
	case session.CapDot:
		return "丸"
	case session.CapBar:
		return "棒"
	default:
		return "なし"
	}
}

// capSummary names the ends a style draws: empty when neither end has a cap,
// 「終端矢印」 when only the end does, 「両端丸」 when both do, and so on.
func capSummary(style session.AnnotationStyle) string {
	start, end := style.StartCap, style.EndCap
	switch {
	case start == session.CapNone && end == session.CapNone:
		return ""
	case start == session.CapNone:
		return "終端" + capLabel(end)
	case end == session.CapNone:
		return "始点" + capLabel(start)
	case start == end:
		return "両端" + capLabel(start)
	default:
		return "始点" + capLabel(start) + "/終端" + capLabel(end)
	}
}

// presetSummary is the one-line description a preset row shows: its kind, its
// dash and caps, and its width when it sets one.
func presetSummary(preset annotationPreset) string {
	kind := "フリー"
	if preset.Kind == annotationKindArrow {
		kind = "直線"
	}
	parts := []string{kind, dashLabel(preset.Style.Dash)}
	if caps := capSummary(preset.Style); caps != "" {
		parts = append(parts, caps)
	}
	if preset.Width > 0 {
		parts = append(parts, fmt.Sprintf("幅 %g", preset.Width))
	}
	return strings.Join(parts, "・")
}
