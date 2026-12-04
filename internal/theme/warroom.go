// Package theme is the single source of truth for the War Room colour palette
// shared across the Native UI (internal/nativeui), the Web UI stylesheet
// (internal/web/static/styles/index.css), and the WASM 2D canvas renderer
// (cmd/wasm/main.go).
//
// Keeping every colour constant here prevents the Native and Web surfaces from
// drifting apart: internal/web/theme_sync_test.go asserts that index.css
// matches these tokens verbatim.
package theme

const (
	// Surfaces — near-black blue-grey War Room hierarchy.
	BGDeep       = "#07090c"
	BGPanel      = "#0e131a"
	BGCard       = "#131b24"
	BGHover      = "#18222d"
	DisabledFill = "#1a2430"
	MapWash      = "#101922"

	// Typography — >=4.5:1 against all card/panel surfaces.
	Text      = "#eef3f7"
	TextMuted = "#8b98a8"

	// Brand accent — amber for active chrome, light ice for strong/focus cues.
	Accent       = "#f5b642"
	AccentStrong = "#f2f7fb"

	// Team roles — VALORANT telemetry hues, reserved for sides only.
	Defender = "#1de9b6"
	Attacker = "#ff4655"

	// Borders — control boundaries meet >=3:1; decorative hairlines are subtle.
	BorderDecorative = "#1e2833"
	BorderControl    = "#5f7186"

	// Overlays & tactical selection.
	TooltipBG    = "#0e131a"
	TooltipTitle = "#eef3f7"
	TooltipSub   = "#8b98a8"
	Selection    = "#38bdf8"
)
