package web

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The Web F contract (library management, 44 px targets, canvas type floor,
// no dead tabs, the remaining W-05/W-11/W-13/W-15/W-18/W-23/W-25 gaps). Like
// the other static_*_contract tests this pins behaviour the Go compiler cannot
// see; the browser-side equivalent is tools/webui-check.mjs.

// TestWebLibraryManagementSurface pins W-22: source filter chips with counts,
// a result count, inline rename (Enter/blur saves, Escape cancels), a
// two-step delete with danger styling, focus restoration, and an empty state
// for a filtered list.
func TestWebLibraryManagementSurface(t *testing.T) {
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")
	css := readStaticAsset(t, "styles/web.css")

	// The chips are static markup: four sources, each a pressed-state button
	// with a count element, inside a labelled group.
	filters := elementWithID(t, html, "pickerFilters")
	for _, want := range []string{`role="group"`, `aria-label="ソースで絞り込む"`} {
		if !strings.Contains(filters, want) {
			t.Errorf("#pickerFilters is missing %s", want)
		}
	}
	chipPattern := regexp.MustCompile(`<button[^>]*class="pg-chip[^"]*"[^>]*data-source="([^"]*)"[^>]*aria-pressed="(true|false)"[^>]*>`)
	chips := chipPattern.FindAllStringSubmatch(filters, -1)
	if len(chips) != 4 {
		t.Fatalf("#pickerFilters has %d chips, want 4 (all/vlrr/v2t/imported)", len(chips))
	}
	wantSources := []string{"", "vlrr", "v2t", "imported"}
	for i, chip := range chips {
		if chip[1] != wantSources[i] {
			t.Errorf("chip %d has data-source=%q, want %q", i, chip[1], wantSources[i])
		}
		if got := chip[2]; (i == 0) != (got == "true") {
			t.Errorf("chip %q aria-pressed=%q: only すべて starts pressed", chip[1], got)
		}
	}
	if !strings.Contains(filters, `class="pg-chip-count" data-count=`) {
		t.Error("the filter chips do not carry their counts")
	}
	if !strings.Contains(html, `id="pickerCount"`) {
		t.Error("the library has no result count")
	}

	for _, want := range []string{
		"function setPickerFilter",
		"function renderPickerFilters",
		"function visiblePickerItems",
		"function startPickerRename",
		"function commitPickerRename",
		"function cancelPickerRename",
		"function startPickerDelete",
		"function cancelPickerDelete",
		"function confirmPickerDelete",
		"function renderPickerDeleteConfirm",
		"function focusPickerTarget",
		"function resetViewerAfterDelete",
		"state.pickerFilter",
		"state.pickerRenaming",
		"state.pickerConfirmDelete",
		"state.pickerFocus",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js is missing %q (library management contract)", want)
		}
	}

	// Rename saves the inline edit through the existing title API; delete is a
	// real DELETE, not a local-only removal.
	for _, want := range []string{
		"/title",
		"body: JSON.stringify({ title })",
		"method: 'DELETE'",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js is missing %q (rename/delete API contract)", want)
		}
	}
	// Enter saves, Escape cancels, blur saves unless 取消 was the blur target.
	for _, want := range []string{"'Enter'", "'Escape'", "'blur'", "relatedTarget", "rename-cancel"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js is missing %q (inline-rename keyboard contract)", want)
		}
	}
	// Focus is restored after a re-render instead of falling to BODY.
	if !strings.Contains(js, ".focus()") || !strings.Contains(js, "action: 'rename-input'") || !strings.Contains(js, "action: 'delete-confirm'") {
		t.Error("app.js does not restore keyboard focus through the rename/delete states")
	}
	// A filtered-empty list explains itself instead of going blank.
	if !strings.Contains(js, "一致するリプレイがありません") {
		t.Error("app.js has no filtered-empty state")
	}
	// Two-step delete: the second step exists, uses danger styling, and the
	// first step never deletes.
	for _, want := range []string{"削除しますか？", "削除する", "pickerRowAction('削除する', 'delete-confirm'", "'delete-confirm'"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js is missing %q (two-step delete contract)", want)
		}
	}
	for _, want := range []string{".pg-rowbtn.danger", ".pg-rowbtn.confirm", ".pg-replay-delete-confirm"} {
		if !strings.Contains(css, want) {
			t.Errorf("web.css is missing %q (danger delete styling)", want)
		}
	}
	// Rows stay buttons and still mark the open replay.
	if strings.Count(js, "row = document.createElement('button')") < 2 {
		t.Error("library/notes rows are no longer buttons")
	}
	if !strings.Contains(js, "row.setAttribute('aria-current', 'true')") {
		t.Error("the open library row lost its aria-current marker")
	}
}

// TestWebTouchTargets pins W-24: a desktop stage and a roomy coarse pointer get
// 44 px tool/command/chrome targets, the narrower ladder keeps the documented
// 40 px floor, and the two compact exceptions are described in the sheet.
func TestWebTouchTargets(t *testing.T) {
	css := readStaticAsset(t, "styles/web.css")

	if !strings.Contains(css, "@media (min-width: 901px) and (min-height: 840px)") {
		t.Fatal("web.css has no desktop 44px target step")
	}
	desktop := cssMediaBlock(t, css, "min-width: 901px")
	for _, want := range []string{
		".pg-toolbtn", "width: 44px", "height: 44px",
		".pg-btn", "min-height: 44px",
		".pg-input", "min-height: 44px",
	} {
		if !strings.Contains(desktop, want) {
			t.Errorf("the desktop 44px step is missing %q", want)
		}
	}

	if !strings.Contains(css, "@media (pointer: coarse) and (min-width: 760px) and (min-height: 1000px)") {
		t.Fatal("web.css has no coarse-pointer 44px step")
	}
	coarse := cssMediaBlock(t, css, "pointer: coarse")
	for _, want := range []string{".pg-toolbtn, .pg-actionbtn", "width: 44px", ".pg-btn, .pg-input", "min-height: 44px"} {
		if !strings.Contains(coarse, want) {
			t.Errorf("the coarse-pointer 44px step is missing %q", want)
		}
	}

	// The exceptions have to be written down where the next editor reads them.
	header := css[:strings.Index(css, ".pg-shell")]
	for _, want := range []string{"documented exceptions", "28 px face", "36x32", "40 px rail tools"} {
		if !strings.Contains(header, want) {
			t.Errorf("the web.css target-size comment does not document %q", want)
		}
	}

	// No interactive control falls below the WCAG 2.5.8 24 px minimum.
	for _, selector := range []string{".pg-toolbtn", ".pg-btn", ".pg-input", ".pg-swatch", ".pg-rtile", ".pg-chip", ".pg-rowbtn", ".pg-note-delete"} {
		block := cssRuleBlock(t, css, selector)
		if selector == ".pg-toolbtn" || selector == ".pg-btn" || selector == ".pg-input" {
			continue // covered by the 44/40 px ladder above
		}
		width := regexp.MustCompile(`(?:width|min-width|height|min-height):\s*(\d+)px`).FindAllStringSubmatch(block, -1)
		large := false
		for _, match := range width {
			if match[1] == "24" || match[1] == "28" || match[1] == "32" || match[1] == "36" || match[1] == "44" || match[1] == "999" {
				large = true
			}
		}
		if !large {
			t.Errorf("%s does not declare an explicit >=24px target size", selector)
		}
	}
}

// TestWebNoDeadTabsOrHypothesisPromise pins the "仮説/extra layers" rule: no
// dead tab strip and no label promising a hypothesis or analysis surface the Web
// viewer does not have. The drawer is a memo surface and it manages its notes.
func TestWebNoDeadTabsOrHypothesisPromise(t *testing.T) {
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")
	css := readStaticAsset(t, "styles/web.css")

	for _, dead := range []string{"仮説", "コーチングメモ", "戦術分析", "スライド"} {
		if strings.Contains(html+js, dead) {
			t.Errorf("the Web UI still shows the unimplemented surface label %q", dead)
		}
	}
	for _, dead := range []string{`role="tab"`, `role="tablist"`, "data-tab", "pg-tab"} {
		if strings.Contains(html+js+css, dead) {
			t.Errorf("the Web UI still renders a dead tab affordance %q", dead)
		}
	}
	// The memo drawer is real: record, jump and delete.
	for _, want := range []string{"btnAddNote", "noteInput", "renderNotes", "pg-note-delete", "メモを削除しました"} {
		if !strings.Contains(html+js, want) {
			t.Errorf("the memo surface is missing %q", want)
		}
	}
	if !strings.Contains(css, ".pg-note-delete") {
		t.Error("web.css has no memo delete control style")
	}
	if !strings.Contains(html, `id="noteInput"`) {
		t.Error("the memo drawer has no input")
	}
}

// TestWebCanvasTypeFloorAndDeathShape pins the canvas half of W-08/W-09/W-24 in
// the renderer source: label sizes come from internal/webcanvas (which is
// unit-tested on the host), the old 10/11 px Inter literals are gone, and the
// death marker is shape-encoded and instrumented for the browser check.
func TestWebCanvasTypeFloorAndDeathShape(t *testing.T) {
	raw, err := os.ReadFile("../../cmd/wasm/main.go")
	if err != nil {
		t.Fatalf("read cmd/wasm/main.go: %v", err)
	}
	src := string(raw)
	for _, want := range []string{
		"webcanvas.Labels(",
		"webcanvas.Font(",
		"webcanvas.HPText(",
		"webcanvas.MarkerShape(",
		"webcanvas.SpikeLabel(",
		"webcanvas.ClampTextCenter(",
		"webcanvas.ClampTextTop(",
		"drawPlayerLabels(",
		"drawSpikeLabel(",
		"drawDeathShape(",
		"drawRulerLabel(",
		"jsCanvasMetrics",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("cmd/wasm/main.go is missing %q (canvas type/shape contract)", want)
		}
	}
	for _, dead := range []string{"Inter", "10px", "11px"} {
		if strings.Contains(src, dead) {
			t.Errorf("cmd/wasm/main.go still contains %q: canvas text must use the >=12px webcanvas scale and the delivered font stack", dead)
		}
	}
	if !strings.Contains(src, "dpr := js.Global().Get(\"devicePixelRatio\")") {
		t.Error("the canvas renderer no longer reads devicePixelRatio for high-DPI scaling")
	}
	if !strings.Contains(src, "setTransform\", dpr, 0, 0, dpr, 0, 0") {
		t.Error("the canvas renderer does not scale its context by the device pixel ratio")
	}
}

// TestWebRemainingPolishGaps pins the re-checked items: hover/active feedback
// for every control people touch (W-18), the toast staying above the dock
// (W-15), no undelivered webfont (W-23), and reduced motion covering the live
// selectors including the new library controls (W-25).
func TestWebRemainingPolishGaps(t *testing.T) {
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")
	css := readStaticAsset(t, "styles/web.css")
	tokens := readStaticAsset(t, "styles/index.css")

	for _, selector := range []string{
		".pg-rtile:hover", ".pg-rtile:active",
		".pg-pcard:hover", ".pg-pcard:active",
		".pg-swatch:hover", ".pg-swatch:active",
		".pg-replay-row:hover", ".pg-replay-row:active",
		".pg-rowbtn:hover", ".pg-rowbtn:active",
		".pg-chip:hover", ".pg-chip:active",
		".pg-note-delete:hover", ".pg-note-delete:active",
	} {
		if !strings.Contains(css, selector) {
			t.Errorf("web.css has no %s rule (W-18 feedback)", selector)
		}
	}

	// Toast anchored above the measured dock height, never over the transport.
	if !strings.Contains(css, "bottom: calc(var(--dock-h, 96px) + 12px)") {
		t.Error("the toast is no longer anchored above the dock (W-15)")
	}
	if !strings.Contains(js, "--dock-h") {
		t.Error("app.js no longer publishes the dock height for the toast")
	}

	// W-23: no undelivered webfont anywhere in the shell.
	for name, text := range map[string]string{"index.html": html, "app.js": js, "web.css": css, "index.css": tokens} {
		if strings.Contains(text, "Inter") {
			t.Errorf("%s still names the undelivered Inter webfont (W-23)", name)
		}
	}
	if !strings.Contains(tokens, "--font-ui: 'Segoe UI'") {
		t.Error("index.css does not name the delivered UI font stack")
	}

	// W-25: reduced motion covers the live selectors, including the library and
	// memo controls added in this pass, and still names no deleted component.
	reduced := cssMediaBlock(t, css, "prefers-reduced-motion: reduce")
	for _, want := range []string{".pg-btn", ".pg-toolbtn", ".pg-swatch", ".pg-rtile", ".pg-rowbtn", ".pg-chip", ".pg-note-delete", ".pg-swatch.active"} {
		if !strings.Contains(reduced, want) {
			t.Errorf("the reduced-motion block does not cover %q", want)
		}
	}
	for _, dead := range []string{".toast__", ".job-tray", ".hud-bar__", ".job-row__"} {
		if strings.Contains(reduced, dead) {
			t.Errorf("the reduced-motion block still names the deleted selector %q", dead)
		}
	}

	// W-05: feedback stays announced; the library operations must use the
	// announce queue too, not toast-only.
	for _, want := range []string{"タイトルを「", "削除しました。", "のリプレイを表示しました"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js does not announce the library operation %q (W-05)", want)
		}
	}
}

// TestWebMemoFormAndDrawerFit pins W-13: the drawer form does not wrap its
// primary button, has an empty state, and every memo row carries its time.
func TestWebMemoFormAndDrawerFit(t *testing.T) {
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")
	css := readStaticAsset(t, "styles/web.css")

	if !strings.Contains(html, `id="btnAddNote"`) || !strings.Contains(html, "記録") {
		t.Error("the memo drawer lost its 記録 button")
	}
	if !strings.Contains(css, ".pg-note-input { width: auto; flex: 1; min-width: 0; }") {
		t.Error("the memo input no longer flexes, so 記録 can wrap")
	}
	if !strings.Contains(js, "メモはまだありません") {
		t.Error("the memo list has no empty state")
	}
	if !strings.Contains(js, "メモ ") && !strings.Contains(js, "aria-label', `メモ") {
		t.Error("memo rows do not name their time")
	}
}
