// Package theme is the single source of truth for the Plum War Room colour
// palette shared across the Native UI (internal/nativeui), the Web UI
// stylesheet (internal/web/static/styles/index.css), and the WASM 2D canvas
// renderer (cmd/wasm/main.go).
package theme

const (
	// Surfaces — deep plum-tinted dark hierarchy built around #72446A.
	BGDeep       = "#0a070b"
	BGPanel      = "#120d15"
	BGCard       = "#19121d"
	BGHover      = "#24192a"
	DisabledFill = "#1d1621"
	MapWash      = "#140e18"

	// Typography — >=4.5:1 against all card/panel surfaces.
	Text      = "#f3eef5"
	TextMuted = "#a493ab"

	// Brand accent — high-contrast mauve-plum (#c484b9, tuned from #72446A)
	// for active chrome, light lilac-white for strong/focus cues.
	Accent       = "#c484b9"
	AccentStrong = "#f5eaf3"

	// Team roles — VALORANT telemetry hues, reserved for sides only.
	Defender = "#1de9b6"
	Attacker = "#ff4655"

	// Borders — control boundaries meet >=3:1; decorative hairlines are subtle.
	BorderDecorative = "#2b2030"
	BorderControl    = "#945f8b"

	// Overlays & tactical selection.
	TooltipBG    = "#120d15"
	TooltipTitle = "#f3eef5"
	TooltipSub   = "#a493ab"
	Selection    = "#38bdf8"
)
