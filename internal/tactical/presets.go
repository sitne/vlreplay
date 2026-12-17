package tactical

import (
	"strings"

	"github.com/sitne/vlreplay/internal/session"
)

// Palette and preset limits shared across Native UI, Web UI, and strat boards.
const (
	MaxPalettes         = 8
	MaxPaletteColors    = 12
	MaxPresets          = 24
	MaxPaletteNameRunes = 24
	MaxPresetNameRunes  = 24
)

// Built-in palette IDs.
const (
	PaletteTacticalID = "tactical"
	PaletteTeamID     = "team"
	PaletteWarroomID  = "warroom"
)

// Built-in preset IDs.
const (
	PresetArrowID    = "preset-arrow"
	PresetLineID     = "preset-line"
	PresetDashedID   = "preset-dashed"
	PresetEmphasisID = "preset-emphasis"
)

// DefaultTacticalColors are the tactical stroke colours. The first four are the
// original rail colours; the rest give drawings a broader visual palette while
// leaving room to add a user colour without first deleting one.
var DefaultTacticalColors = []string{
	"#facc15", "#38bdf8", "#ef4444", "#ffffff",
	"#4ade80", "#fb923c", "#a78bfa", "#f472b6",
	"#2dd4bf", "#94a3b8",
}

// TokenColorChoices are the colours offered when recolouring a board token.
// They are a fixed visual palette, independent of the drawing palette the user
// may have edited, so an agent's ring always has more than four choices.
func TokenColorChoices() []string {
	return []string{
		"#facc15", "#38bdf8", "#ef4444", "#ffffff",
		"#4ade80", "#fb923c", "#a78bfa", "#f472b6",
		"#2dd4bf", "#94a3b8", "#a3e635", "#fb7185",
	}
}

// Palette is one named set of #rrggbb stroke colours.
type Palette struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Colors []string `json:"colors"`
}

// IsBuiltin reports whether the palette is one of the built-in palettes.
func (p Palette) IsBuiltin() bool { return IsBuiltinPaletteID(p.ID) }

// Preset is one saved stroke look (kind, v2 style, width, and colour).
type Preset struct {
	ID    string                  `json:"id"`
	Name  string                  `json:"name"`
	Kind  string                  `json:"kind"` // KindArrow | KindPen
	Style session.AnnotationStyle `json:"style"`
	Width float64                 `json:"width,omitempty"`
	Color string                  `json:"color"`
}

// IsBuiltin reports whether the preset is one of the built-in presets.
func (p Preset) IsBuiltin() bool { return IsBuiltinPresetID(p.ID) }

// BuiltinPalettes returns the three built-in colour palettes.
func BuiltinPalettes() []Palette {
	tactical := append([]string(nil), DefaultTacticalColors...)
	return []Palette{
		{ID: PaletteTacticalID, Name: "タクティカル", Colors: tactical},
		{ID: PaletteTeamID, Name: "チーム", Colors: []string{"#1de9b6", "#ff4655", "#f5b642", "#eef3f7"}},
		{ID: PaletteWarroomID, Name: "ウォールーム", Colors: []string{"#f5b642", "#8b98a8", "#ff5468", "#2ce8c8"}},
	}
}

// BuiltinPresets returns the four built-in line presets.
func BuiltinPresets() []Preset {
	return []Preset{
		{
			ID: PresetArrowID, Name: "矢印", Kind: KindArrow,
			Style: session.AnnotationStyle{Dash: session.DashSolid, StartCap: session.CapNone, EndCap: session.CapArrow},
			Color: DefaultTacticalColors[0],
		},
		{
			ID: PresetLineID, Name: "直線", Kind: KindArrow,
			Style: session.AnnotationStyle{Dash: session.DashSolid, StartCap: session.CapNone, EndCap: session.CapNone},
			Color: DefaultTacticalColors[1],
		},
		{
			ID: PresetDashedID, Name: "破線", Kind: KindArrow,
			Style: session.AnnotationStyle{Dash: session.DashDashed, StartCap: session.CapNone, EndCap: session.CapNone},
			Color: DefaultTacticalColors[1],
		},
		{
			ID: PresetEmphasisID, Name: "強調", Kind: KindArrow,
			Style: session.AnnotationStyle{Dash: session.DashSolid, StartCap: session.CapNone, EndCap: session.CapArrow},
			Width: 4.5, Color: DefaultTacticalColors[2],
		},
	}
}

// IsBuiltinPaletteID reports whether id is a built-in palette identifier.
func IsBuiltinPaletteID(id string) bool {
	switch id {
	case PaletteTacticalID, PaletteTeamID, PaletteWarroomID:
		return true
	}
	return false
}

// IsBuiltinPresetID reports whether id is a built-in preset identifier.
func IsBuiltinPresetID(id string) bool {
	switch id {
	case PresetArrowID, PresetLineID, PresetDashedID, PresetEmphasisID:
		return true
	}
	return false
}

// NormalizeHexColor canonicalizes a 6-digit hex colour string into lowercase #rrggbb.
func NormalizeHexColor(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return "", false
		}
	}
	return "#" + strings.ToLower(s), true
}

// NormalizeColorList validates, deduplicates, and caps a palette's colour list.
func NormalizeColorList(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, raw := range in {
		color, ok := NormalizeHexColor(raw)
		if !ok || seen[color] {
			continue
		}
		seen[color] = true
		out = append(out, color)
		if len(out) >= MaxPaletteColors {
			break
		}
	}
	return out
}

// NormalizePalettes ensures the built-ins exist in order and clamps custom palettes.
func NormalizePalettes(in []Palette) []Palette {
	out := make([]Palette, 0, MaxPalettes)
	seen := make(map[string]bool, MaxPalettes)
	for _, def := range BuiltinPalettes() {
		pal := def
		for _, stored := range in {
			if stored.ID != def.ID {
				continue
			}
			colors := NormalizeColorList(stored.Colors)
			// The original タクティカル palette had only its four stroke colours.
			// Upgrade that untouched legacy default to the wider built-in so
			// existing profiles get the visual palette too; any user edit keeps
			// its exact saved colours.
			if len(colors) > 0 && !(def.ID == PaletteTacticalID && isLegacyTacticalPalette(colors)) {
				pal.Colors = colors
			}
			break
		}
		out = append(out, pal)
		seen[def.ID] = true
	}
	for _, stored := range in {
		if len(out) >= MaxPalettes {
			break
		}
		id := strings.TrimSpace(stored.ID)
		if id == "" || seen[id] {
			continue
		}
		colors := NormalizeColorList(stored.Colors)
		if len(colors) == 0 {
			continue
		}
		seen[id] = true
		out = append(out, Palette{
			ID:     id,
			Name:   NormalizeEntryName(stored.Name, "カスタム", MaxPaletteNameRunes),
			Colors: colors,
		})
	}
	return out
}

// isLegacyTacticalPalette reports whether colors is exactly the four-colour
// タクティカル palette shipped before the visual palette expanded.
func isLegacyTacticalPalette(colors []string) bool {
	legacy := []string{"#facc15", "#38bdf8", "#ef4444", "#ffffff"}
	if len(colors) != len(legacy) {
		return false
	}
	for i := range legacy {
		if colors[i] != legacy[i] {
			return false
		}
	}
	return true
}

// NormalizeActivePalette resolves a saved active palette ID against palettes.
func NormalizeActivePalette(id string, palettes []Palette) string {
	want := strings.TrimSpace(id)
	for _, pal := range palettes {
		if pal.ID == want {
			return want
		}
	}
	if len(palettes) > 0 {
		return palettes[0].ID
	}
	return PaletteTacticalID
}

// NormalizePresets validates and clamps user-saved presets.
func NormalizePresets(in []Preset) []Preset {
	builtinCount := len(BuiltinPresets())
	out := make([]Preset, 0, MaxPresets-builtinCount)
	seen := make(map[string]bool, len(in))
	for _, stored := range in {
		preset, ok := NormalizePreset(stored)
		if !ok || seen[preset.ID] {
			continue
		}
		seen[preset.ID] = true
		out = append(out, preset)
		if builtinCount+len(out) >= MaxPresets {
			break
		}
	}
	return out
}

// NormalizePreset validates one user-saved preset and fills its defaults.
func NormalizePreset(in Preset) (Preset, bool) {
	out := Preset{
		ID:    strings.TrimSpace(in.ID),
		Name:  NormalizeEntryName(in.Name, "プリセット", MaxPresetNameRunes),
		Kind:  in.Kind,
		Width: in.Width,
	}
	if out.ID == "" || IsBuiltinPresetID(out.ID) {
		return Preset{}, false
	}
	color, ok := NormalizeHexColor(in.Color)
	if !ok {
		return Preset{}, false
	}
	out.Color = color
	if out.Kind != KindArrow {
		out.Kind = KindPen
	}
	style := in.Style
	mark := session.TacticalAnnotation{Kind: out.Kind, Style: &style, Width: out.Width}
	session.NormalizeAnnotation(&mark)
	out.Style = *mark.Style
	out.Width = mark.Width
	return out, true
}

// NormalizeEntryName trims a palette or preset name, falls back when empty, and caps runes.
func NormalizeEntryName(name, fallback string, max int) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = fallback
	}
	return CapRunes(name, max)
}

// CapRunes truncates s to at most n runes without adding an ellipsis.
func CapRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}
