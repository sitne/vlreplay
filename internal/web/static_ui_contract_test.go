package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// The Web viewer is plain HTML/CSS/JS, so the Go compiler cannot see most of
// its contract. These static checks pin the direct-manipulation fixes from the
// Web design audit (W-01…W-04, W-10) so a later edit cannot silently regress
// them: the tool rail stays icon-first and stateful, 全消去 stays an undoable
// destructive command that also clears the ruler, the canvas keeps following
// the stage box, and the library is a real modal dialog with live feedback.

func readStaticAsset(t *testing.T, name string) string {
	t.Helper()
	raw, err := fs.ReadFile(embeddedStaticFS(), name)
	if err != nil {
		t.Fatalf("read embedded %s: %v", name, err)
	}
	// Normalise CRLF: the repository stores these files as LF, but a Windows
	// checkout with core.autocrlf=true hands go:embed the CRLF worktree bytes,
	// which would make the multi-line CSS rule matchers fail only there.
	return strings.ReplaceAll(string(raw), "\r\n", "\n")
}

// openingTag returns the start tag of the element with the given id.
func openingTag(t *testing.T, html, id string) string {
	t.Helper()
	pattern := regexp.MustCompile(`<[a-z]+[^>]*\bid="` + regexp.QuoteMeta(id) + `"[^>]*>`)
	tag := pattern.FindString(html)
	if tag == "" {
		t.Fatalf("index.html has no element with id=%q", id)
	}
	return tag
}

// elementWithID returns an element with its content, for the cases where the
// content (an inline SVG, a visible label) is part of the contract.
func elementWithID(t *testing.T, html, id string) string {
	t.Helper()
	start := regexp.MustCompile(`<([a-z]+)[^>]*\bid="` + regexp.QuoteMeta(id) + `"[^>]*>`)
	loc := start.FindStringSubmatchIndex(html)
	if loc == nil {
		t.Fatalf("index.html has no element with id=%q", id)
	}
	openTag := html[loc[0]:loc[1]]
	name := html[loc[2]:loc[3]]
	rest := html[loc[1]:]
	closeTag := "</" + name + ">"
	end := strings.Index(rest, closeTag)
	if end < 0 {
		t.Fatalf("index.html: element id=%q has no closing %s", id, closeTag)
	}
	return openTag + rest[:end+len(closeTag)]
}

func TestWebToolRailIsIconFirst(t *testing.T) {
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")
	css := readStaticAsset(t, "styles/web.css")

	for _, want := range []string{
		`role="toolbar"`,
		`aria-label="作戦ツールバー"`,
		`aria-orientation="vertical"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html: the tool rail is missing %s", want)
		}
	}

	// Every tool is an icon button whose accessible name is the native tool
	// label plus its shortcut, with a pressed state. The SVG paths are copied
	// from the native toolbar (internal/nativeui/toolicons.go); pin the path
	// data so the two UIs cannot drift apart.
	tools := map[string]struct {
		label string
		path  string
	}{
		"pan":    {label: "移動 V", path: "M5 3.5 19.5 13l-6.5.7-3.2 6.3z"},
		"ruler":  {label: "定規 M", path: "M4 17 17 4l3 3L7 20l-3-3Z"},
		"pen":    {label: "ペン D", path: "m4 20 4.2-1L20 7.2 16.8 4 5 15.8 4 20Z"},
		"arrow":  {label: "矢印 A", path: "M4 20 20 4"},
		"eraser": {label: "消しゴム E", path: "m5 16 8-8 4 4-8 8H6l-1-4Z"},
	}
	toolPattern := regexp.MustCompile(`(?s)<button[^>]*\bdata-tool="([a-z]+)"[^>]*>.*?</button>`)
	matches := toolPattern.FindAllStringSubmatch(html, -1)
	if len(matches) != len(tools) {
		t.Fatalf("index.html has %d data-tool buttons, want %d (the destructive action must not be a tool)", len(matches), len(tools))
	}
	seen := map[string]bool{}
	pressed := 0
	for _, match := range matches {
		tag, name := match[0], match[1]
		seen[name] = true
		spec, ok := tools[name]
		if !ok {
			t.Errorf("unexpected tool %q in the rail", name)
			continue
		}
		for _, want := range []string{
			`class="pg-toolbtn`,
			`aria-label="` + spec.label + `"`,
			`aria-pressed="`,
			`<svg class="pg-toolicon"`,
			`viewBox="0 0 24 24"`,
		} {
			if !strings.Contains(tag, want) {
				t.Errorf("tool button %q is missing %q", name, want)
			}
		}
		if !strings.Contains(tag, spec.path) {
			t.Errorf("tool button %q does not use the native SVG path %q", name, spec.path)
		}
		if strings.Contains(tag, `aria-pressed="true"`) {
			pressed++
		}
	}
	for name := range tools {
		if !seen[name] {
			t.Errorf("tool rail is missing the %q tool", name)
		}
	}
	if pressed != 1 {
		t.Errorf("%d tools start pressed, want exactly 1", pressed)
	}

	// Selection is a button state, not colour alone.
	if !strings.Contains(js, "setAttribute('aria-pressed'") {
		t.Error("app.js never updates aria-pressed on the tool rail")
	}
	if !strings.Contains(js, "classList.toggle('active'") {
		t.Error("app.js never reflects the selected tool in the .active class")
	}
	if !strings.Contains(css, ".pg-toolicon") || !strings.Contains(css, "width: 16px") {
		t.Error("web.css does not size the tool icons at 16px")
	}

	// The old glyph-as-eraser is gone: the destructive action is a command, and
	// the eraser that remains is the real per-item erase tool (W-05/W-11).
	if strings.Contains(html, `title="全消去 (Shift+C)"`) {
		t.Error("index.html still hides 全消去 inside the tool rail as a tooltip-only command")
	}
	if !strings.Contains(html, `data-tool="eraser"`) {
		t.Error("index.html has no real per-item eraser tool")
	}
	if !strings.Contains(js, "function eraseAt") || !strings.Contains(js, "function hitTestDrawings") {
		t.Error("app.js does not implement the real eraser hit test")
	}
}

func TestWebClearAllIsUndoableDestructiveCommand(t *testing.T) {
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")
	css := readStaticAsset(t, "styles/web.css")

	clear := elementWithID(t, html, "btnClearAll")
	for _, want := range []string{
		`class="pg-toolbtn pg-actionbtn danger"`,
		`aria-label="定規と描画をすべて消去"`,
		"Shift+C",
		"disabled",
		"<svg",
	} {
		if !strings.Contains(clear, want) {
			t.Errorf("btnClearAll is missing %q", want)
		}
	}
	if !strings.Contains(css, ".pg-toolbtn.danger") {
		t.Error("web.css has no danger style for the 全消去 command")
	}
	if !strings.Contains(css, ".pg-toolbtn:disabled") {
		t.Error("web.css does not style the disabled destructive command")
	}

	for _, want := range []string{
		"MAX_DRAW_HISTORY = 50",       // native maxDrawHistory, per round
		"function pushDrawingHistory", // pre-mutation snapshot
		"function undoDrawing",
		"function redoDrawing",
		"function clearRoundDrawings",
		"function snapshotDrawings",
		"delete state.drawingsByRound[key]",
		"delete state.rulersByRound[key]",
		"function afterDrawingChange",
		"btnRedo",
		"KeyZ",
		"KeyY",
		"KeyC",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js is missing %q (undo / clear-all contract)", want)
		}
	}
	// A ruler must be part of the undo snapshot, not only the pen strokes.
	if !strings.Contains(js, "ruler: cloneRuler") {
		t.Error("app.js undo snapshots do not include the ruler")
	}
	// Ctrl+Shift+Z is the redo path; Ctrl+Z alone is undo.
	if !strings.Contains(js, "e.shiftKey") || !strings.Contains(js, "redoDrawing(); else undoDrawing();") {
		t.Error("app.js does not map Ctrl+Shift+Z to redo and Ctrl+Z to undo")
	}
}

func TestWebCanvasFollowsTheStageBox(t *testing.T) {
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")

	for _, id := range []string{"mapStage", "replayCanvas"} {
		openingTag(t, html, id)
	}
	for _, want := range []string{
		"function resizeCanvas",
		"getBoundingClientRect",
		"devicePixelRatio",
		"ResizeObserver",
		"observe(stage)",
		"screenToWorld(",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js is missing %q (canvas resize / coordinate contract)", want)
		}
	}
	// resizeCanvas must run on panel toggles as well as from the observer: the
	// constructor call plus the explicit calls after the inspector and drawer
	// change add up to several call sites.
	if got := strings.Count(js, "resizeCanvas()"); got < 4 {
		t.Errorf("resizeCanvas() appears %d times, want at least 4 (initial + observer + panel toggles)", got)
	}
}

func TestWebLibraryDialogAccessibility(t *testing.T) {
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")

	modal := openingTag(t, html, "pickerModal")
	for _, want := range []string{
		`role="dialog"`,
		`aria-modal="true"`,
		`aria-labelledby="pickerTitle"`,
	} {
		if !strings.Contains(modal, want) {
			t.Errorf("pickerModal is missing %s", want)
		}
	}
	openingTag(t, html, "pickerTitle")
	openingTag(t, html, "pickerSearch")

	// The file input is keyboard reachable: a real button forwards the click and
	// the input is sr-only, never display:none.
	input := openingTag(t, html, "jsonFileInput")
	if strings.Contains(input, "display:none") || strings.Contains(input, `type="hidden"`) {
		t.Error("jsonFileInput is removed from the tab order; import is unreachable by keyboard")
	}
	if !strings.Contains(input, "sr-only") {
		t.Error("jsonFileInput is not sr-only; the hidden style must stay focusable")
	}
	importBtn := openingTag(t, html, "btnImportJson")
	if !strings.Contains(importBtn, "JSON") && !strings.Contains(importBtn, "aria-label") {
		t.Error("btnImportJson has no accessible name")
	}

	for _, want := range []string{
		"function openPicker",
		"function closePicker",
		"function trapPickerFocus",
		"Escape",
		"pickerReturnFocus",
		".focus()",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js is missing %q (dialog focus contract)", want)
		}
	}

	// Feedback is announced: toast is a polite status, the parse warning is an alert.
	toast := openingTag(t, html, "toast")
	for _, want := range []string{`role="status"`, `aria-live="polite"`} {
		if !strings.Contains(toast, want) {
			t.Errorf("#toast is missing %s", want)
		}
	}
	banner := openingTag(t, html, "warnBanner")
	for _, want := range []string{`role="alert"`, `aria-live="assertive"`} {
		if !strings.Contains(banner, want) {
			t.Errorf("#warnBanner is missing %s", want)
		}
	}

	// The scrub bar exposes the playhead as a slider, not a bare div.
	scrub := openingTag(t, html, "scrubBar")
	for _, want := range []string{
		`role="slider"`,
		`aria-label="再生位置"`,
		`aria-valuemin="0"`,
		`aria-valuemax="100"`,
		`aria-valuenow=`,
		`aria-valuetext=`,
	} {
		if !strings.Contains(scrub, want) {
			t.Errorf("#scrubBar is missing %s", want)
		}
	}
	if !strings.Contains(js, "setAttribute('aria-valuenow'") {
		t.Error("app.js never updates the scrub slider's aria-valuenow")
	}
}

func TestWebPromiseDebtRemoved(t *testing.T) {
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")

	// 仮説 has no Web surface yet, so the drawer header must not promise one.
	if strings.Contains(html, "仮説") {
		t.Error("index.html still advertises the missing 仮説 surface")
	}
	// The old 1:1 reset glyph was not a zoom readout; the rail now shows the
	// actual magnification and a truthful 表示リセット label.
	if strings.Contains(html, ">1:1<") {
		t.Error("index.html still shows the ambiguous 1:1 label")
	}
	if !strings.Contains(html, `id="zoomReadout"`) {
		t.Error("index.html has no zoom readout")
	}
	if !strings.Contains(js, "function updateZoomReadout") {
		t.Error("app.js does not keep the zoom readout in step with state.zoom")
	}
	// Ctrl+Z and Shift+C are named in tooltips, so they must be bound; the
	// bindings are asserted by the clear-all test above. The drawer button now
	// says what it opens (notes), not "分析".
	if strings.Contains(html, ">分析</button>") {
		t.Error("index.html still labels the notes drawer as 分析")
	}
	coach := elementWithID(t, html, "btnCoach")
	if !strings.Contains(coach, "メモ") {
		t.Error("btnCoach does not name the memo drawer")
	}
}

// TestWebUIReplaySwitchIsSequenced pins the guards that keep a slow open for a
// replay the user has already switched away from from installing itself over the
// newer one: every await in openReplay re-checks the request sequence, the
// movement bytes verify the replay they were fetched for, and session saves are
// serialised so an older snapshot cannot land last.
func TestWebUIReplaySwitchIsSequenced(t *testing.T) {
	js := readStaticAsset(t, "app.js")
	for _, want := range []string{
		"let openSeq = 0;",
		"const seq = ++openSeq;",
		"let saveChain = Promise.resolve();",
		"state.replayItem.id !== replayId",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js is missing %q", want)
		}
	}
	// One guard per await in openReplay: the replay fetch, its body, the session
	// fetch, its body and the pre-render check.
	if got := strings.Count(js, "if (seq !== openSeq) return;"); got < 4 {
		t.Errorf("openReplay has %d sequence guards, want at least 4", got)
	}
	// A failed movement fetch must clear the marker, or the round stays empty
	// for the rest of the session.
	if !strings.Contains(js, "state.loadedMovements.delete(roundIdx);") {
		t.Error("app.js never clears a failed movement load")
	}
}

// TestWebVODFormUsesTheIngestJobAPI pins the request shape the VOD form sends
// to the #123 route: the six StartVODJobRequest keys, a POST with a JSON body,
// and a 1–5 fps field defaulting to 2. The API is plain JSON, so a typo here
// would otherwise only show up as a 400 in a browser.
func TestWebVODFormUsesTheIngestJobAPI(t *testing.T) {
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")

	form := openingTag(t, html, "vodForm")
	if !strings.Contains(form, "novalidate") {
		t.Error("vodForm is not novalidate; the inline Japanese errors must own validation")
	}
	url := openingTag(t, html, "vodUrl")
	for _, want := range []string{`name="vodUrl"`, `type="url"`} {
		if !strings.Contains(url, want) {
			t.Errorf("#vodUrl is missing %q", want)
		}
	}
	if !strings.Contains(html, `for="vodUrl"`) {
		t.Error("#vodUrl has no associated label")
	}
	for _, id := range []string{"vodStart", "vodEnd"} {
		tag := openingTag(t, html, id)
		if !strings.Contains(tag, "M:SS または秒") {
			t.Errorf("#%s does not promise the M:SS / seconds range format", id)
		}
	}
	fps := openingTag(t, html, "vodFps")
	for _, want := range []string{
		`type="number"`,
		`min="1"`,
		`max="5"`,
		`value="2"`,
		`step="0.5"`,
	} {
		if !strings.Contains(fps, want) {
			t.Errorf("#vodFps is missing %s (1–5, default 2)", want)
		}
	}
	if !strings.Contains(js, "const VOD_DEFAULT_FPS = 2;") {
		t.Error("app.js does not define the default fps as 2")
	}
	title := openingTag(t, html, "vodTitle")
	if !strings.Contains(title, `maxlength="120"`) {
		t.Error("#vodTitle has no maxlength")
	}
	openingTag(t, html, "btnVodAnalyze")

	start := strings.Index(js, "fetch('/api/ingest/vod/jobs'")
	if start < 0 {
		t.Fatal("app.js never posts to /api/ingest/vod/jobs")
	}
	call := js[start:]
	if end := strings.Index(call, "});"); end >= 0 {
		call = call[:end]
	}
	for _, want := range []string{
		"method: 'POST'",
		"'Content-Type': 'application/json'",
		"JSON.stringify({",
		"vodUrl:",
		"startSec:",
		"endSec:",
		"fps:",
		"mapName:",
		"title:",
	} {
		if !strings.Contains(call, want) {
			t.Errorf("the VOD POST is missing %q (StartVODJobRequest JSON shape)", want)
		}
	}
	if !strings.Contains(js, "function parseVodClock") || !strings.Contains(js, "split(':')") {
		t.Error("app.js has no M:SS / seconds parser for the range fields")
	}
}

// TestWebVODMapIsRequiredAndBlocksSubmit pins the form's one mandatory choice:
// the pipeline cannot resolve a bundle without a map, so an empty select is an
// inline error and the submit path returns before the fetch. It also pins the
// 400 translation: the server's English validation text must not reach the UI.
func TestWebVODMapIsRequiredAndBlocksSubmit(t *testing.T) {
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")

	mapTag := openingTag(t, html, "vodMap")
	for _, want := range []string{`name="mapName"`, "required"} {
		if !strings.Contains(mapTag, want) {
			t.Errorf("#vodMap is missing %q", want)
		}
	}
	if !strings.Contains(html, `for="vodMap"`) || !strings.Contains(html, "マップ（必須）") {
		t.Error("#vodMap has no visible マップ（必須） label")
	}
	if !strings.Contains(html, `<option value="">マップを選択…</option>`) {
		t.Error("#vodMap has no empty choice for the inline required-map error")
	}
	errorTag := openingTag(t, html, "vodError")
	for _, want := range []string{`role="alert"`, `aria-live="assertive"`, "hidden"} {
		if !strings.Contains(errorTag, want) {
			t.Errorf("#vodError is missing %q (the inline error must be announced)", want)
		}
	}

	validateStart := strings.Index(js, "function validateVodForm()")
	validateEnd := strings.Index(js, "function vodAPIErrorMessage")
	if validateStart < 0 || validateEnd <= validateStart {
		t.Fatal("app.js has no validateVodForm / vodAPIErrorMessage pair")
	}
	validate := js[validateStart:validateEnd]
	if !strings.Contains(validate, "const mapName = $('vodMap').value;") {
		t.Error("validateVodForm does not read the map select")
	}
	if !strings.Contains(validate, "if (!mapName) return { error: 'マップを選択してください（VOD 解析では必須です）' };") {
		t.Error("validateVodForm has no inline required-map error")
	}

	submitStart := strings.Index(js, "async function submitVodAnalysis")
	submitEnd := strings.Index(js, "async function cancelVodJob")
	if submitStart < 0 || submitEnd <= submitStart {
		t.Fatal("app.js has no submitVodAnalysis / cancelVodJob pair")
	}
	submit := js[submitStart:submitEnd]
	validateAt := strings.Index(submit, "const result = validateVodForm();")
	fetchAt := strings.Index(submit, "fetch('/api/ingest/vod/jobs'")
	if validateAt < 0 || fetchAt < 0 || validateAt > fetchAt {
		t.Error("submitVodAnalysis does not validate before it calls the VOD API")
	}
	if !strings.Contains(submit, "if (result.error)") || !strings.Contains(submit, "showVodError(result.error)") {
		t.Error("the submit path can reach the API without showing the inline validation error")
	}

	// The server's 400 strings are mapped to Japanese; the raw error is only
	// an argument to the mapper, never assigned to the visible element.
	for _, want := range []string{
		"VOD URL を入力してください",
		"終了は開始より後を指定してください",
		"fps は 1〜5 の数値で入力してください",
		"マップを選択してください（VOD 解析では必須です）",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js is missing the Japanese validation message %q", want)
		}
	}
	if !strings.Contains(submit, "vodAPIErrorMessage(resp.status, data && data.error)") {
		t.Error("the VOD form does not route its 400 through the Japanese error mapper")
	}
	if strings.Contains(submit, "showVodError(data.error") || strings.Contains(submit, "showVodError(data && data.error)") {
		t.Error("the VOD form displays the server's raw error instead of the mapped message")
	}
	for _, marker := range []string{
		"vodUrl is required",
		"startSec and endSec",
		"fps must be between 1 and 5",
		"mapName is required",
		"invalid VOD job JSON",
	} {
		if !strings.Contains(js, marker) {
			t.Errorf("the 400 mapper does not recognise the server marker %q", marker)
		}
	}
}

// TestWebVODJobListShowsStageProgressAndCancel pins the job list contract: the
// VOD 解析 badge, the pipeline's stage message, a progress bar, and a cancel
// button that posts to the per-job cancel route. Completed jobs disappear from
// the cancel path but stay in the list.
func TestWebVODJobListShowsStageProgressAndCancel(t *testing.T) {
	html := readStaticAsset(t, "index.html")
	js := readStaticAsset(t, "app.js")

	for _, id := range []string{"vodJobs", "vodJobList", "vodJobCount"} {
		openingTag(t, html, id)
	}
	for _, want := range []string{
		"const VOD_KIND_LABELS = { vod: 'VOD 解析'",
		"pg-job-badge pg-job-vod",
		"stage.textContent = jobDetail(job)",
		"document.createElement('progress')",
		"bar.className = 'pg-job-bar'",
		"bar.value = jobProgressPct(job)",
		"function renderIngestJobs",
		"function refreshIngestJobs",
		"fetch('/api/ingest/jobs')",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js is missing %q (VOD job row contract)", want)
		}
	}
	// Stage detail comes from the job's pipeline message.
	if !strings.Contains(js, "if (job.message) return job.message;") {
		t.Error("the job row does not show the pipeline stage message")
	}

	start := strings.Index(js, "async function cancelVodJob")
	end := strings.Index(js, "function buildRenderOpts")
	if start < 0 || end <= start {
		t.Fatal("app.js has no cancelVodJob / buildRenderOpts pair")
	}
	cancel := js[start:end]
	for _, want := range []string{
		"fetch(`/api/ingest/vod/jobs/${encodeURIComponent(jobId)}/cancel`",
		"method: 'POST'",
		"vodCancelErrorMessage",
		"VOD 解析をキャンセルしました",
	} {
		if !strings.Contains(cancel, want) {
			t.Errorf("cancelVodJob is missing %q", want)
		}
	}
	if !strings.Contains(js, "job.kind === 'vod' && jobActive(job)") {
		t.Error("the job list offers キャンセル for a job that is not an active VOD analysis")
	}
	if !strings.Contains(js, "cancel.textContent = state.vodCancelling === job.jobId ? 'キャンセル中...' : 'キャンセル';") {
		t.Error("the cancel button has no busy state")
	}
}

// TestWebVODFormFitsThe960pxWindow is the DOM/CSS contract for the shipped
// 960 px Web floor: the four-column form grid uses minmax(0, 1fr) (a long URL
// cannot widen the dialog), drops to two columns at 960 px, and the job row's
// cancel action moves under the row instead of overflowing it.
func TestWebVODFormFitsThe960pxWindow(t *testing.T) {
	html := readStaticAsset(t, "index.html")
	css := readStaticAsset(t, "styles/web.css")

	openingTag(t, html, "vodPanel")
	form := elementWithID(t, html, "vodForm")
	for _, id := range []string{"vodUrl", "vodStart", "vodEnd", "vodFps", "vodMap", "vodTitle"} {
		if !strings.Contains(form, `id="`+id+`"`) {
			t.Errorf("the 960 px form markup is missing #%s", id)
		}
	}
	if !strings.Contains(form, `class="pg-vod-grid"`) {
		t.Error("the VOD fields are not in the responsive .pg-vod-grid")
	}

	grid := cssRuleBlock(t, css, ".pg-vod-grid")
	if !strings.Contains(grid, "grid-template-columns: repeat(4, minmax(0, 1fr))") {
		t.Errorf(".pg-vod-grid does not use four minmax(0, 1fr) columns: %s", grid)
	}
	if !strings.Contains(cssRuleBlock(t, css, ".pg-vod-field"), "min-width: 0") {
		t.Error(".pg-vod-field can grow past its grid track")
	}

	at960 := cssMediaBlock(t, css, "max-width: 960px")
	for _, want := range []string{
		".pg-vod-grid",
		"grid-template-columns: repeat(2, minmax(0, 1fr))",
		".pg-job",
		"grid-template-columns: minmax(0, 1fr)",
		".pg-job-actions",
	} {
		if !strings.Contains(at960, want) {
			t.Errorf("the 960 px VOD layout is missing %q", want)
		}
	}
	if !strings.Contains(cssMediaBlock(t, css, "max-width: 600px"), ".pg-vod-grid { grid-template-columns: 1fr; }") {
		t.Error("the 600 px step does not stack the VOD fields")
	}

	// The dialog itself never exceeds the viewport; the form adds no fixed
	// pixel width that could defeat that rule.
	modal := cssRuleBlock(t, css, ".pg-modal")
	if !strings.Contains(modal, "width: min(760px, 92vw)") {
		t.Error(".pg-modal no longer clamps its width to the viewport")
	}
	if strings.Contains(grid, "width:") {
		t.Error(".pg-vod-grid has a fixed width; the modal's viewport clamp must own the width")
	}
}
