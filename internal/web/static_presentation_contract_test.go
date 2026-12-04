package web

import (
	"io/fs"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The Web viewer's presentation system (type scale, contrast tokens,
// responsive ladder, native palette/vocabulary) and its direct-manipulation
// semantics (selection, eraser, keyboard canvas, live announcements) are
// HTML/CSS/JS contracts the Go compiler cannot see. These checks pin the Web
// P1 fixes (W-08, W-09, W-10, W-11, W-12, W-14) so a later edit cannot silently
// regress them.

// cssRuleBlock returns the declaration block of the first rule whose selector
// is exactly selector (so ".pg-btn" does not match ".pg-btn:hover").
func cssRuleBlock(t *testing.T, css, selector string) string {
	t.Helper()
	pattern := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(selector) + `\s*\{([^}]*)\}`)
	match := pattern.FindStringSubmatch(css)
	if match == nil {
		t.Fatalf("web.css has no %s rule", selector)
	}
	return match[1]
}

// cssMediaBlock returns the text of one @media block, up to the next @media.
func cssMediaBlock(t *testing.T, css, query string) string {
	t.Helper()
	start := strings.Index(css, "@media ("+query+")")
	if start < 0 {
		t.Fatalf("web.css has no @media (%s) block", query)
	}
	rest := css[start:]
	if next := strings.Index(rest[1:], "@media ("); next >= 0 {
		return rest[:next+1]
	}
	return rest
}

// cssRootValue returns a :root custom property's raw value.
func cssRootValue(t *testing.T, css, property string) string {
	t.Helper()
	pattern := regexp.MustCompile(regexp.QuoteMeta(property) + `:\s*([^;]+);`)
	match := pattern.FindStringSubmatch(css)
	if match == nil {
		t.Fatalf("index.css has no %s token", property)
	}
	return strings.TrimSpace(match[1])
}

func parseHex(t *testing.T, value string) (r, g, b float64) {
	t.Helper()
	hex := strings.TrimPrefix(strings.TrimSpace(value), "#")
	if len(hex) != 6 {
		t.Fatalf("not a 6-digit hex colour: %q", value)
	}
	part := func(i int) float64 {
		n, err := strconv.ParseUint(hex[i:i+2], 16, 8)
		if err != nil {
			t.Fatalf("bad hex colour %q: %v", value, err)
		}
		return float64(n) / 255
	}
	return part(0), part(2), part(4)
}

func linearChannel(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func relativeLuminance(t *testing.T, hex string) float64 {
	r, g, b := parseHex(t, hex)
	return 0.2126*linearChannel(r) + 0.7152*linearChannel(g) + 0.0722*linearChannel(b)
}

func contrastRatio(t *testing.T, a, b string) float64 {
	la := relativeLuminance(t, a)
	lb := relativeLuminance(t, b)
	hi, lo := math.Max(la, lb), math.Min(la, lb)
	return (hi + 0.05) / (lo + 0.05)
}

// TestWebTypeScaleAndContrastTokens pins W-08/W-09: one rem type scale with a
// 12 px floor, body/UI at 14–16 px, and control borders/text that actually pass
// their WCAG ratios on the surfaces they are painted over.
func TestWebTypeScaleAndContrastTokens(t *testing.T) {
	tokens := readStaticAsset(t, "styles/index.css")
	css := readStaticAsset(t, "styles/web.css")
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")

	scale := map[string]string{
		"--fs-12": "0.75rem",  // 12px
		"--fs-14": "0.875rem", // 14px
		"--fs-16": "1rem",     // 16px
		"--fs-20": "1.25rem",  // 20px
		"--fs-24": "1.5rem",   // 24px
	}
	for property, want := range scale {
		if got := cssRootValue(t, tokens, property); got != want {
			t.Errorf("%s = %q, want %q (Web type scale 12/14/16/20/24)", property, got, want)
		}
	}

	// Prose/UI sizes: the shell defaults to 14 px chrome, the document base is
	// 16 px prose, and the floor for visible text is 12 px — no 10/11 px tier.
	base := cssRuleBlock(t, tokens, "html,\nbody,\n#root")
	if !strings.Contains(base, "font-size: var(--fs-16)") {
		t.Error("index.css base font-size is not var(--fs-16): prose must be 16px")
	}
	shell := cssRuleBlock(t, css, ".pg-shell")
	if !strings.Contains(shell, "font-size: var(--fs-14)") {
		t.Error(".pg-shell does not default to the 14px chrome size")
	}

	// No visible font-size below 12 px (badges/glyphs included: they are 12 px).
	fontSize := regexp.MustCompile(`font-size:\s*([^;}"']+)`)
	for name, text := range map[string]string{
		"styles/web.css": css,
		"index.html":     html,
		"app.js":         js,
	} {
		for _, match := range fontSize.FindAllStringSubmatch(text, -1) {
			value := strings.TrimSpace(match[1])
			switch {
			case strings.HasPrefix(value, "var("):
				// a scale token, checked above
			case strings.HasSuffix(value, "px"):
				px, err := strconv.ParseFloat(strings.TrimSuffix(value, "px"), 64)
				if err != nil || px < 12 {
					t.Errorf("%s: font-size %q is below the 12px floor", name, value)
				}
			case strings.HasSuffix(value, "rem"):
				rem, err := strconv.ParseFloat(strings.TrimSuffix(value, "rem"), 64)
				if err != nil || rem < 0.75 {
					t.Errorf("%s: font-size %q is below the 0.75rem (12px) floor", name, value)
				}
			default:
				t.Errorf("%s: unrecognised font-size %q", name, value)
			}
		}
	}

	// Control boundaries: --border-ui must be >=3:1 against every surface a
	// control sits on, and the controls must actually consume it.
	borderUI := cssRootValue(t, tokens, "--border-ui")
	for _, surface := range []string{"--bg-card", "--bg-panel", "--bg-deep", "--surface-control", "--bg-hover"} {
		surfaceValue := cssRootValue(t, tokens, surface)
		if ratio := contrastRatio(t, borderUI, surfaceValue); ratio < 3.0 {
			t.Errorf("--border-ui %s vs %s %s = %.2f:1, want >=3.0:1 (W-09)", borderUI, surface, surfaceValue, ratio)
		}
	}
	for _, selector := range []string{".pg-btn", ".pg-toolbtn", ".pg-input", ".pg-rtile", ".pg-pcard", ".pg-swatch", ".pg-replay-row", ".pg-scrub-wrap"} {
		block := cssRuleBlock(t, css, selector)
		if !strings.Contains(block, "var(--border-ui)") {
			t.Errorf("%s does not use the >=3:1 control boundary token --border-ui", selector)
		}
	}

	// Text contrast: main/muted/faint are >=4.5:1 on the card and control
	// surfaces they are used on.
	for _, textToken := range []string{"--text-main", "--text-muted", "--text-faint"} {
		value := cssRootValue(t, tokens, textToken)
		for _, surface := range []string{"--bg-card", "--surface-control", "--bg-panel"} {
			surfaceValue := cssRootValue(t, tokens, surface)
			if ratio := contrastRatio(t, value, surfaceValue); ratio < 4.5 {
				t.Errorf("%s %s vs %s %s = %.2f:1, want >=4.5:1", textToken, value, surface, surfaceValue, ratio)
			}
		}
	}

	// Colour is never the sole cue for the state the audit named (W-09):
	// tool selection has aria-pressed plus a marker bar, swatches a check mark,
	// round tiles a side shape, HUD cards DEF/ATK text, kill markers a shape.
	for _, want := range []string{
		".pg-toolbtn.active::before",
		".pg-swatch.active .pg-swatch-check",
		".pg-outcome.def",
		".pg-outcome.atk",
		".pg-marker.def",
		".pg-marker.atk",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("web.css is missing the non-colour state cue %q", want)
		}
	}
	for _, want := range []string{`aria-pressed="true"`, "pg-side", "pg-outcome", "pg-marker"} {
		if !strings.Contains(html+js, want) {
			t.Errorf("the DOM/code is missing %q, a non-colour state cue", want)
		}
	}
}

// TestWebResponsiveBreakpoints pins W-12: one documented ladder at 1100/900/
// 768/600 px, with the HUD stacking at 900 (the 768 px clipping bug), 40 px rail
// targets at 768, and reduced motion covering live selectors only.
func TestWebResponsiveBreakpoints(t *testing.T) {
	css := readStaticAsset(t, "styles/web.css")

	if !strings.Contains(css, "Responsive ladder") {
		t.Error("web.css has no documented responsive ladder comment")
	}
	for _, query := range []string{"max-width: 1700px", "max-width: 1100px", "max-width: 900px", "max-width: 768px", "max-width: 600px"} {
		if !strings.Contains(css, "@media ("+query+")") {
			t.Errorf("web.css is missing the breakpoint @media (%s)", query)
		}
	}

	compact := cssMediaBlock(t, css, "max-width: 1700px")
	if !strings.Contains(compact, ".pg-pweapon") {
		t.Error("the 1700px step does not drop the weapon text from the player cards")
	}
	stacked := cssMediaBlock(t, css, "max-width: 900px")
	for _, want := range []string{
		".pg-hud-strip", "grid-template-columns: 1fr", ".pg-actions",
		".pg-toolrail", "width: 44px", ".pg-toolbtn", "width: 40px",
		".pg-actionbtn", ".pg-swatch", "mask-image",
	} {
		if !strings.Contains(stacked, want) {
			t.Errorf("the 900px step is missing %q: the HUD must stack one team per row and the rail must keep all commands visible", want)
		}
	}
	narrow := cssMediaBlock(t, css, "max-width: 768px")
	for _, want := range []string{".pg-toolicon", "width: 18px", ".pg-rtile", ".pg-scrub-wrap"} {
		if !strings.Contains(narrow, want) {
			t.Errorf("the 768px step is missing %q (44px rail with 40px targets, larger icons)", want)
		}
	}
	dense := cssMediaBlock(t, css, "max-width: 600px")
	for _, want := range []string{".pg-drawer", "min(280px, 72vw)"} {
		if !strings.Contains(dense, want) {
			t.Errorf("the 600px step is missing %q", want)
		}
	}

	reduced := cssMediaBlock(t, css, "prefers-reduced-motion: reduce")
	for _, want := range []string{".pg-btn", ".pg-toolbtn", ".pg-swatch", ".pg-swatch.active"} {
		if !strings.Contains(reduced, want) {
			t.Errorf("the reduced-motion block does not cover the live selector %q", want)
		}
	}
	for _, dead := range []string{".toast__", ".job-tray", ".hud-bar__", ".job-row__"} {
		if strings.Contains(reduced, dead) {
			t.Errorf("the reduced-motion block still names the deleted selector %q", dead)
		}
	}
}

// stripCSSComments removes /* ... */ blocks so selector scans do not read the
// prose in comments (file names like "web.css" would otherwise look like a
// ".css" class selector).
func stripCSSComments(css string) string {
	return regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(css, "")
}

// TestWebNoDeadStylesheetsOrSelectors pins W-08: only the two live sheets are
// linked and shipped, and every class selector in the live sheet is used by the
// markup or by app.js (the three src-* badge classes are built from a template).
func TestWebNoDeadStylesheetsOrSelectors(t *testing.T) {
	entries, err := fs.ReadDir(embeddedStaticFS(), "styles")
	if err != nil {
		t.Fatalf("read embedded styles dir: %v", err)
	}
	var sheets []string
	for _, entry := range entries {
		if !entry.IsDir() {
			sheets = append(sheets, entry.Name())
		}
	}
	wantSheets := map[string]bool{"index.css": true, "web.css": true}
	if len(sheets) != len(wantSheets) {
		t.Fatalf("embedded styles has %v, want exactly index.css and web.css", sheets)
	}
	for _, name := range sheets {
		if !wantSheets[name] {
			t.Errorf("dead stylesheet %q is still shipped", name)
		}
	}

	html := readStaticAsset(t, "index.html")
	linkPattern := regexp.MustCompile(`<link[^>]*rel="stylesheet"[^>]*href="([^"]+)"`)
	var links []string
	for _, match := range linkPattern.FindAllStringSubmatch(html, -1) {
		links = append(links, match[1])
	}
	wantLinks := []string{"/styles/index.css", "/styles/web.css"}
	if strings.Join(links, ",") != strings.Join(wantLinks, ",") {
		t.Errorf("index.html links %v, want %v", links, wantLinks)
	}
	for _, link := range links {
		name := strings.TrimPrefix(link, "/styles/")
		if _, err := fs.ReadFile(embeddedStaticFS(), "styles/"+name); err != nil {
			t.Errorf("index.html links %q but it is not embedded: %v", link, err)
		}
	}

	js := readStaticAsset(t, "app.js")
	source := html + "\n" + js
	css := stripCSSComments(readStaticAsset(t, "styles/web.css"))
	classPattern := regexp.MustCompile(`\.([A-Za-z][A-Za-z0-9_-]*)`)
	seen := map[string]bool{}
	for _, match := range classPattern.FindAllStringSubmatch(css, -1) {
		name := match[1]
		if seen[name] {
			continue
		}
		seen[name] = true
		boundary := regexp.MustCompile(`(^|[^A-Za-z0-9_-])` + regexp.QuoteMeta(name) + `([^A-Za-z0-9_-]|$)`)
		if boundary.MatchString(source) {
			continue
		}
		// The badge classes are built at runtime as `src-${source}`; the source
		// values themselves are not literals in the markup.
		if strings.HasPrefix(name, "src-") && strings.Contains(js, "src-${") {
			continue
		}
		t.Errorf("web.css selector .%s is not used by index.html or app.js (dead CSS)", name)
	}

	// index.css is pruned to tokens, the base reset, focus and .sr-only: no
	// React component headers or selectors.
	tokens := readStaticAsset(t, "styles/index.css")
	for _, dead := range []string{"CoachingDrawer.tsx", "PlayerInspector", "TimelineBar", "JobTray.tsx", ".toast", ".hud-bar__", ".boot-screen"} {
		if strings.Contains(tokens, dead) {
			t.Errorf("index.css still contains the deleted component artefact %q", dead)
		}
	}
	for _, match := range classPattern.FindAllStringSubmatch(stripCSSComments(tokens), -1) {
		switch match[1] {
		case "sr-only", "no-select":
		default:
			t.Errorf("index.css still defines the component class .%s", match[1])
		}
	}
}

// TestWebNativePaletteAndVocabulary pins W-14: the drawing palette, badge
// colours and user-facing words follow the native UI (internal/nativeui).
func TestWebNativePaletteAndVocabulary(t *testing.T) {
	tokens := readStaticAsset(t, "styles/index.css")
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")

	// Draw palette: #facc15 黄 / #38bdf8 シアン / #ff4655 赤 / #f8fafc 白, default
	// #facc15 (native drawing.go drawColors/defaultDrawColor).
	palette := map[string]string{
		"--draw-yellow": "#facc15",
		"--draw-cyan":   "#38bdf8",
		"--draw-red":    "#ff4655",
		"--draw-white":  "#f8fafc",
	}
	for property, want := range palette {
		if got := cssRootValue(t, tokens, property); got != want {
			t.Errorf("%s = %q, want native %q (W-14)", property, got, want)
		}
	}
	swatchPattern := regexp.MustCompile(`data-color="(#[0-9a-f]{6})"`)
	var swatches []string
	for _, match := range swatchPattern.FindAllStringSubmatch(html, -1) {
		swatches = append(swatches, match[1])
	}
	wantSwatches := []string{"#facc15", "#38bdf8", "#ff4655", "#f8fafc"}
	if strings.Join(swatches, ",") != strings.Join(wantSwatches, ",") {
		t.Errorf("swatch colours = %v, want native %v", swatches, wantSwatches)
	}
	if !strings.Contains(js, "drawColor: '#facc15'") {
		t.Error("app.js does not default the draw colour to the native #facc15")
	}
	if strings.Contains(js, "#f87171") || strings.Contains(js, "#fbbf24") {
		t.Error("app.js still contains the old web draw colours (#f87171 / #fbbf24)")
	}
	if strings.Contains(js, "color: '#f87171'") || strings.Contains(html, `data-color="#f87171"`) {
		t.Error("the state-danger red is still used as drawing ink")
	}

	// Source badges: native library.go colours.
	badges := map[string]string{
		"--src-vlrr":     "#7dd3fc",
		"--src-v2t":      "#c4b5fd",
		"--src-imported": "#fcd34d",
	}
	for property, want := range badges {
		if got := cssRootValue(t, tokens, property); got != want {
			t.Errorf("%s = %q, want native %q", property, got, want)
		}
	}

	// Vocabulary: native words for the same operations.
	if strings.Contains(html+js, "アセット同期") || strings.Contains(html, "JSON インポート") {
		t.Error("the Web UI still uses the old アセット同期 / JSON インポート vocabulary")
	}
	for _, want := range []string{"データ更新", "同期中...", "ゲームデータを更新しました", "取り込み", "JSON を取り込みました"} {
		if !strings.Contains(html+js, want) {
			t.Errorf("the Web UI is missing the native word %q (W-14)", want)
		}
	}
	if strings.Contains(html+js, "¤") {
		t.Error("the Web UI still formats money with ¤; native prints $ (W-14)")
	}
	if !strings.Contains(js, `所持金: <strong>$${pl.money}</strong>`) {
		t.Error("the inspector does not print money as $<amount>")
	}
	for _, want := range []string{`aria-label="移動 V"`, `aria-label="定規 M"`, `aria-label="ペン D"`, `aria-label="矢印 A"`, `aria-label="消しゴム E"`} {
		if !strings.Contains(html, want) {
			t.Errorf("the tool rail is missing the native accessible label %s", want)
		}
	}
	// Side labels carry the team in text, not only hue (W-06/W-09).
	for _, want := range []string{`>DEF<`, `>ATK<`, `aria-label="スコア: 防衛 0、攻撃 0"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html is missing the non-colour score cue %q", want)
		}
	}
}

// TestWebDirectManipulationSemantics pins W-05/W-11: real hit-tested selection,
// drag and delete, the real eraser, player cards and library rows as buttons,
// a focusable canvas image with keyboard pan/zoom and an accessible summary,
// round-tile outcomes, and the announce() live queue.
func TestWebDirectManipulationSemantics(t *testing.T) {
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")

	canvasTag := openingTag(t, html, "replayCanvas")
	for _, want := range []string{`role="img"`, `tabindex="0"`, `aria-label="ミニマップ`, `aria-describedby="canvasHelp"`} {
		if !strings.Contains(canvasTag, want) {
			t.Errorf("#replayCanvas is missing %s (W-11)", want)
		}
	}
	openingTag(t, html, "canvasHelp")

	for _, want := range []string{
		"function hitTestDrawings",
		"DRAW_TOLERANCE_PX = 11",
		"SELECTION_MOVE_MIN_CM = 10",
		"function viewportTransform",
		"function beginSelectionMove",
		"function moveSelectionTo",
		"function endSelectionMove",
		"function deleteSelectedDrawing",
		"function eraseAt",
		"function drawSelectionOverlay",
		"function updateCanvasSummary",
		"function announce",
		"function selectRound",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js is missing %q (direct-manipulation contract)", want)
		}
	}
	// The eraser and the pan tool's delete are real key bindings, not labels.
	for _, want := range []string{"KeyE", "'Delete'", "'Backspace'", "btnDeleteSelected"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js is missing %q (selection/eraser key contract)", want)
		}
	}
	// Player cards and library rows are real buttons with keyboard semantics,
	// not divs with onclick.
	if !strings.Contains(js, "card = document.createElement('button')") {
		t.Error("player cards are not created as <button> elements")
	}
	if !strings.Contains(js, "card.setAttribute('aria-pressed'") {
		t.Error("player cards do not expose their inspected state with aria-pressed")
	}
	if strings.Count(js, "row = document.createElement('button')") < 2 {
		t.Error("the library rows and note rows are not created as <button> elements")
	}
	// Round tiles carry an outcome shape and aria-current (W-07/W-09).
	for _, want := range []string{"pg-outcome", "aria-current", "守備勝利", "攻め勝利", "スパイク解除"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js is missing the round-outcome cue %q", want)
		}
	}
	// The announce region exists and state changes actually use it.
	announcer := openingTag(t, html, "srAnnouncer")
	for _, want := range []string{`role="status"`, `aria-live="polite"`, `aria-atomic="true"`} {
		if !strings.Contains(announcer, want) {
			t.Errorf("#srAnnouncer is missing %s", want)
		}
	}
	if strings.Count(js, "announce(") < 10 {
		t.Errorf("announce() is called only %d times: state changes are not announced", strings.Count(js, "announce("))
	}
}

// TestWebPromiseDebtStaysTruthful pins W-10: every visible shortcut/behaviour
// label names something the code implements, and the unimplemented surfaces
// (仮説, 分析, a 1:1 zoom label) have no visible label.
func TestWebPromiseDebtStaysTruthful(t *testing.T) {
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")

	for _, unbound := range []string{"仮説", ">1:1<", ">分析</button>", "移動 / 選択 (V)"} {
		if strings.Contains(html, unbound) {
			t.Errorf("index.html still advertises the unimplemented label %q", unbound)
		}
	}
	// A shortcut may only be named if the handler exists.
	shortcuts := map[string][]string{
		"V":            {"KeyV"},
		"M":            {"KeyM"},
		"D":            {"KeyD"},
		"A":            {"KeyA"},
		"E":            {"KeyE"},
		"R":            {"KeyR"},
		"Ctrl+Z":       {"KeyZ"},
		"Ctrl+Y":       {"KeyY"},
		"Ctrl+Shift+Z": {"KeyZ", "shiftKey"},
		"Shift+C":      {"KeyC"},
		"Delete":       {"'Delete'"},
		"Backspace":    {"'Backspace'"},
	}
	titlePattern := regexp.MustCompile(`(?:title|aria-label)="([^"]+)"`)
	var labels []string
	for _, match := range titlePattern.FindAllStringSubmatch(html, -1) {
		labels = append(labels, match[1])
	}
	for shortcut, bindings := range shortcuts {
		mentioned := false
		for _, label := range labels {
			if strings.Contains(label, shortcut) {
				mentioned = true
				break
			}
		}
		if !mentioned {
			continue
		}
		for _, binding := range bindings {
			if !strings.Contains(js, binding) {
				t.Errorf("the UI names the %q shortcut but app.js has no %q binding", shortcut, binding)
			}
		}
	}
}
