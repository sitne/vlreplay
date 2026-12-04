package web

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/theme"
)

// TestThemeTokensStaySyncedWithCSS enforces that the Web UI stylesheet
// (static/styles/index.css) stays aligned with the single-source War Room
// palette in internal/theme so Native and Web UI surfaces never drift apart.
func TestThemeTokensStaySyncedWithCSS(t *testing.T) {
	raw, err := os.ReadFile("static/styles/index.css")
	if err != nil {
		t.Fatalf("read static/styles/index.css: %v", err)
	}
	css := string(raw)

	want := map[string]string{
		"--bg-deep":        theme.BGDeep,
		"--bg-panel":       theme.BGPanel,
		"--bg-card":        theme.BGCard,
		"--bg-hover":       theme.BGHover,
		"--border-ui":      theme.BorderControl,
		"--text-main":      theme.Text,
		"--text-muted":     theme.TextMuted,
		"--role-def":       theme.Defender,
		"--role-atk":       theme.Attacker,
		"--accent":         theme.Accent,
		"--accent-strong":  theme.AccentStrong,
		"--draw-selection": theme.Selection,
	}

	re := regexp.MustCompile(`(--[a-z0-9-]+)\s*:\s*(#[0-9a-fA-F]{6})\s*;`)
	found := map[string]string{}
	for _, m := range re.FindAllStringSubmatch(css, -1) {
		found[m[1]] = strings.ToLower(m[2])
	}

	for token, wantHex := range want {
		gotHex, ok := found[token]
		if !ok {
			t.Errorf("index.css missing token %s (want %s)", token, wantHex)
			continue
		}
		if gotHex != strings.ToLower(wantHex) {
			t.Errorf("index.css token %s = %s, want %s (from internal/theme)", token, gotHex, wantHex)
		}
	}
}
