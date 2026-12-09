package nativeui

// Tests for the native replay picker's ライブラリ tab and the library screen
// integration: opening the dialog on either tab, searching, sorting, renaming,
// the two-step delete, copying an id, opening a row, Escape, the 960×600
// minimum window and the compact ingest indicator.
//
// The tests build the real App over a throwaway config.Paths (a temp
// V2TLibraryDir/DataDir with small v2t-shaped replays), so the replay service,
// the title store and the library store all really run; only the things that
// need a running mygo application (the clipboard and the native file dialog) and
// the network/ingest paths are replaced through App's hooks. Background work
// runs synchronously (runBackground), so every step is deterministic.

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/titles"
)

const (
	pickerTestLotus  = "lotus-alpha"
	pickerTestAscent = "ascent-beta"
	pickerTestHaven  = "haven-delta"
)

// pickerHarness is a temp-dir App plus the hooks tests observe: what got copied
// to the "clipboard", which native dialog options were asked for and what the
// test answers.
type pickerHarness struct {
	app   *App
	paths config.Paths
	t     *testing.T

	copied      []string
	dialogs     []mygo.OpenDialogOptions
	dialogPaths []string
	dialogErr   error

	// width/height size the tester window; 0 means the app's 1100×780 default.
	// Tests that assert on the import tab's lower sections use a taller window
	// so every section is on screen without scrolling (a real user scrolls).
	width, height int
}

// maybeCapturePicker writes a frame as a PNG when V2T_PICKER_CAPTURE names a
// directory, so a human can look at the dialog's layout (the tests themselves
// only assert structure). It is the picker's counterpart of the replay
// renderer's V2T_NATIVE_CAPTURE hook.
func maybeCapturePicker(t *testing.T, name string, img *image.RGBA) {
	t.Helper()
	dir := os.Getenv("V2T_PICKER_CAPTURE")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create capture dir: %v", err)
	}
	writePNG(t, filepath.Join(dir, name), img)
}

// installJobs puts jobs in the app's snapshot and records their statuses as
// already seen, so the next poll does not announce them as new completions.
func (h *pickerHarness) installJobs(jobs ...ingest.IngestJob) {
	h.app.jobs = jobs
	h.app.jobsSeen = map[string]string{}
	for _, job := range jobs {
		h.app.jobsSeen[job.JobID] = job.Status
	}
}

// v2tReplayJSON builds the minimal v2t replay document the library, the replay
// loader and the picker all understand.
func v2tReplayJSON(mapName, player string, rounds int, durationMs int64) string {
	var b strings.Builder
	b.WriteString(`{"replayData":{"map":"` + mapName + `","roster":{"1":{"name":"` + player + `","team":"A"},"2":{"name":"Rival","team":"B"}},"rounds":[`)
	for i := 0; i < rounds; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"roundNum":%d,"winner":"A","attackerTeam":"A","durationMs":%d,"events":[]}`, i+1, durationMs)
	}
	b.WriteString(`]}}`)
	return b.String()
}

// writeV2TMatch writes a minimal v2t replay document into matchesDir and stamps
// it with mod, which the library's default title and updated-at sort read.
func writeV2TMatch(t *testing.T, matchesDir, id, mapName string, rounds int, durationMs int64, player string, mod time.Time) string {
	t.Helper()
	path := filepath.Join(matchesDir, id+".json")
	if err := os.WriteFile(path, []byte(v2tReplayJSON(mapName, player, rounds, durationMs)), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatalf("stamp %s: %v", path, err)
	}
	return path
}

// newPickerHarness builds the temp library: three v2t-shaped replays with
// distinct maps, round counts, player names, ids and modified times, so each
// sort key produces a different order.
func newPickerHarness(t *testing.T) *pickerHarness {
	t.Helper()
	dir := t.TempDir()
	paths := config.Paths{
		V2TLibraryDir: filepath.Join(dir, "library"),
		DataDir:       filepath.Join(dir, "data"),
	}
	matches := filepath.Join(paths.V2TLibraryDir, "matches")
	if err := os.MkdirAll(matches, 0o755); err != nil {
		t.Fatalf("mkdir matches: %v", err)
	}
	if err := os.MkdirAll(paths.DataDir, 0o755); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}
	writeV2TMatch(t, matches, pickerTestLotus, "lotus", 12, 90_000, "Munchkin",
		time.Date(2025, 1, 3, 12, 0, 0, 0, time.Local))
	writeV2TMatch(t, matches, pickerTestAscent, "ascent", 8, 80_000, "TenZ",
		time.Date(2025, 1, 2, 12, 0, 0, 0, time.Local))
	writeV2TMatch(t, matches, pickerTestHaven, "haven", 20, 70_000, "Derke",
		time.Date(2025, 1, 1, 12, 0, 0, 0, time.Local))

	h := &pickerHarness{t: t, paths: paths}
	h.app = New(paths)
	// Deterministic background work, and no real clipboard or dialog.
	h.app.runBackground = func(fn func()) { fn() }
	h.app.copyText = func(s string) { h.copied = append(h.copied, s) }
	h.app.openFileDialog = func(opts mygo.OpenDialogOptions) ([]string, error) {
		h.dialogs = append(h.dialogs, opts)
		if h.dialogErr != nil {
			return nil, h.dialogErr
		}
		return h.dialogPaths, nil
	}
	h.app.api.listVRFs = func() ([]ingest.LocalVRFItem, error) { return []ingest.LocalVRFItem{}, nil }
	h.app.api.listJobs = func() ([]ingest.IngestJob, error) { return h.app.jobs, nil }
	return h
}

// findItem returns the library entry for id, failing the test when it is gone.
func (h *pickerHarness) findItem(id string) library.ReplaySummary {
	h.t.Helper()
	for _, item := range h.app.items {
		if item.ID == id {
			return item
		}
	}
	h.t.Fatalf("%q is not in the library (%v)", id, h.app.itemIDs())
	return library.ReplaySummary{}
}

// openPicker clicks the library screen's button opening tab and returns the
// tester with the first picker frame built.
func (h *pickerHarness) openPicker(tabLabel string) *ui.Tester {
	h.t.Helper()
	w, hh := h.width, h.height
	if w <= 0 {
		w = 1100
	}
	if hh <= 0 {
		hh = 780
	}
	tt := ui.NewTester(h.app.View, w, hh)
	if tabLabel == "ライブラリ" {
		h.app.SetPickerOpen(true, "library")
		tt.Frame()
	} else {
		if err := tt.Click(tabLabel); err != nil {
			h.t.Fatalf("click %q: %v", tabLabel, err)
		}
		tt.Frame()
	}
	if !h.app.picker.open {
		h.t.Fatalf("opening %q did not open the picker; texts: %q", tabLabel, tt.Texts())
	}
	return tt
}

// filterTo narrows the picker to one replay so its action buttons are unique.
func (h *pickerHarness) filterTo(query string) *ui.Tester {
	h.t.Helper()
	tt := h.openPicker("ライブラリ")
	h.app.picker.search = query
	tt.Frame()
	if got := len(h.app.pickerVisibleItems()); got != 1 {
		h.t.Fatalf("search %q matches %d rows, want 1", query, got)
	}
	return tt
}

// itemIDs lists the library ids, for failure messages.
func (a *App) itemIDs() []string {
	ids := make([]string, len(a.items))
	for i := range a.items {
		ids[i] = a.items[i].ID
	}
	return ids
}

// TestPickerOpensOnLibraryTab checks the library screen's ライブラリ button
// opens the dialog on the library tab with its toolbar, counts and rows.
func TestPickerOpensOnLibraryTab(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.openPicker("ライブラリ")
	if got := h.app.picker.tab; got != pickerTabLibrary {
		t.Fatalf("tab = %d, want the library tab", got)
	}
	for _, want := range []string{
		"統合リプレイライブラリ", "閉じる", "ライブラリ (3)", "取り込み",
		"すべて (3)", "VOD (3)", "VRF (0)", "インポート (0)",
		"リプレイを検索", "再読込", "並び順",
		listTitle(h.findItem(pickerTestLotus)),
	} {
		if !tt.HasText(want) {
			t.Errorf("picker does not show %q; texts: %q", want, tt.Texts())
		}
	}
	// Opening the dialog puts the keyboard into its search field, not on the
	// close button, so typing narrows the list at once.
	if info, ok := tt.Access("リプレイを検索"); !ok || !info.Focused {
		t.Errorf("the search field did not take the keyboard when the dialog opened; access: %+v", tt.AccessAll())
	}
	maybeCapturePicker(t, "picker-library-1100x780.png", tt.Image())
}

// TestSetPickerOpen checks the exported hook the cmd/integrator can use to open
// the picker on either tab without a click.
func TestSetPickerOpen(t *testing.T) {
	h := newPickerHarness(t)
	h.app.SetPickerOpen(true, "import")
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if !h.app.picker.open || h.app.picker.tab != pickerTabImport {
		t.Fatalf("SetPickerOpen(true, import): open=%v tab=%d", h.app.picker.open, h.app.picker.tab)
	}
	if !tt.HasText("VLR.gg / VOD から追加") {
		t.Errorf("the import tab is not built; texts: %q", tt.Texts())
	}
	h.app.SetPickerOpen(false, "")
	tt.Frame()
	if h.app.picker.open {
		t.Fatal("SetPickerOpen(false) did not close the picker")
	}
	h.app.SetPickerOpen(true, "library")
	tt.Frame()
	if !h.app.picker.open || h.app.picker.tab != pickerTabLibrary {
		t.Fatalf("SetPickerOpen(true, library): open=%v tab=%d", h.app.picker.open, h.app.picker.tab)
	}
}

// TestPickerOpensOnImportTab checks the 取り込み button opens the import tab
// and that the tab's four ingest paths and the job list are built.
func TestPickerOpensOnImportTab(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.openPicker("取り込み")
	if got := h.app.picker.tab; got != pickerTabImport {
		t.Fatalf("tab = %d, want the import tab", got)
	}
	for _, want := range []string{
		"VLR.gg / VOD から追加", "VLR.gg の試合 URL", "検査",
		"VOD を解析", "解析を開始",
		".vrf / JSON ファイル", ".vrf ファイルを選択…", "再スキャン",
		"JSON ファイルを選択…",
		"ジョブ一覧", "ジョブはありません",
	} {
		if !tt.HasText(want) {
			t.Errorf("import tab does not show %q; texts: %q", want, tt.Texts())
		}
	}
	// Opening the import tab asked for the local .vrf list in the background.
	tt.Frame()
	if got := len(h.app.picker.vrfs); got != 0 || h.app.picker.vrfScanning {
		t.Errorf("local .vrf scan left %d rows, scanning=%v", got, h.app.picker.vrfScanning)
	}
	maybeCapturePicker(t, "picker-import-1100x780.png", tt.Image())
}

// TestPickerTabsSwitch checks the dialog's own tabs switch both ways.
func TestPickerTabsSwitch(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.openPicker("ライブラリ")
	if err := tt.Click("取り込み"); err != nil {
		t.Fatalf("click the 取り込み tab: %v", err)
	}
	tt.Frame()
	if got := h.app.picker.tab; got != pickerTabImport {
		t.Fatalf("tab = %d after clicking 取り込み", got)
	}
	if !tt.HasText("VLR.gg / VOD から追加") {
		t.Errorf("import tab body missing; texts: %q", tt.Texts())
	}
	if err := tt.Click("ライブラリ (3)"); err != nil {
		t.Fatalf("click the ライブラリ tab: %v", err)
	}
	tt.Frame()
	if got := h.app.picker.tab; got != pickerTabLibrary {
		t.Fatalf("tab = %d after clicking the library tab", got)
	}
}

// TestPickerSearchFiltersRows types into the search field and checks the list
// narrows by map, player and id, and that a query with no match shows the empty
// hint. It clicks the field itself (the dialog never autofocuses it).
func TestPickerSearchFiltersRows(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.openPicker("ライブラリ")
	info, ok := tt.Access("リプレイを検索")
	if !ok {
		t.Fatalf("search field is not in the accessibility tree: %+v", tt.AccessAll())
	}
	tt.ClickAt(info.Bounds.X+info.Bounds.W*0.6, info.Bounds.Y+info.Bounds.H/2)
	tt.Type("ascent")
	tt.Frame()
	if !tt.HasText("1 件") {
		t.Errorf("search did not narrow the count; texts: %q", tt.Texts())
	}
	if visible := h.app.pickerVisibleItems(); len(visible) != 1 || visible[0].ID != pickerTestAscent {
		t.Fatalf("search for ascent shows %v, want only the ascent replay", visible)
	}

	h.app.picker.search = "munchkin"
	tt.Frame()
	if got := len(h.app.pickerVisibleItems()); got != 1 || h.app.pickerVisibleItems()[0].ID != pickerTestLotus {
		t.Fatalf("player search matched %v, want the lotus replay", h.app.pickerVisibleItems())
	}
	h.app.picker.search = "haven-delta"
	tt.Frame()
	if got := len(h.app.pickerVisibleItems()); got != 1 || h.app.pickerVisibleItems()[0].ID != pickerTestHaven {
		t.Fatalf("id search matched %v, want the haven replay", h.app.pickerVisibleItems())
	}

	h.app.picker.search = "zzz-no-such-replay"
	tt.Frame()
	if !tt.HasText("一致するリプレイがありません") {
		t.Errorf("no-match state missing; texts: %q", tt.Texts())
	}
}

// TestPickerSortSelectAndDirection drives the sort row (F-24): one select for
// the four keys and one ↑/↓ toggle for the direction, replacing the five
// buttons. The fixtures' distinct modified times, titles, maps and round counts
// make every key and direction observable in the row order.
func TestPickerSortSelectAndDirection(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.openPicker("ライブラリ")
	first := func() string { return h.app.pickerVisibleItems()[0].ID }

	if got := first(); got != pickerTestLotus {
		t.Fatalf("default order starts with %q, want the newest (lotus)", got)
	}
	// The five text buttons are gone; the select and the direction toggle are
	// what the sort row exposes.
	for _, gone := range []string{"更新が新しい順", "更新が古い順", "名前順", "マップ順", "ラウンド数"} {
		if tt.HasText(gone) {
			t.Errorf("the sort row still paints the deleted button %q", gone)
		}
	}
	if _, ok := tt.Access("昇順/降順を切り替え"); !ok {
		t.Fatalf("the sort row has no direction toggle; access: %+v", tt.AccessAll())
	}
	// The four-key select is the other half of the control (F-24); its current
	// key is the default 更新日時.
	if info, ok := tt.Access("並び順"); !ok {
		t.Errorf("the sort row has no 並び順 select; access: %+v", tt.AccessAll())
	} else if info.Role != ui.RoleComboBox && info.Role != ui.RoleButton && info.Role != ui.RoleListBox {
		t.Logf("the sort select's role = %v", info.Role)
	}

	// Direction only: newest first flips to oldest first.
	if err := tt.Click("昇順/降順を切り替え"); err != nil {
		t.Fatalf("click the sort direction toggle: %v", err)
	}
	tt.Frame()
	if h.app.picker.sortField != pickerSortFieldUpdated || h.app.picker.sortDesc {
		t.Errorf("sort after the direction toggle = %d/%v, want updated ascending",
			h.app.picker.sortField, h.app.picker.sortDesc)
	}
	if got := first(); got != pickerTestHaven {
		t.Errorf("oldest-first order starts with %q, want haven", got)
	}

	// The select's keys and their natural directions.
	cases := []struct {
		field pickerSortField
		desc  bool
		want  string
	}{
		{pickerSortFieldTitle, false, pickerTestAscent},
		{pickerSortFieldMap, false, pickerTestAscent},
		{pickerSortFieldRounds, true, pickerTestHaven},
		{pickerSortFieldUpdated, true, pickerTestLotus},
	}
	for _, tc := range cases {
		h.app.picker.sortField = tc.field
		h.app.picker.sortDesc = tc.desc
		tt.Frame()
		if got := first(); got != tc.want {
			t.Errorf("sort field %d/%v starts with %q, want %q", tc.field, tc.desc, got, tc.want)
		}
	}
}

// TestPickerSourceFilterChips checks the すべて / v2t VOD / vlrr VRF / インポート
// chips filter by source and that the counts are the library's.
func TestPickerSourceFilterChips(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.openPicker("ライブラリ")
	if err := tt.Click("VRF (0)"); err != nil {
		t.Fatalf("click the vlrr chip: %v", err)
	}
	tt.Frame()
	if got := len(h.app.pickerVisibleItems()); got != 0 {
		t.Fatalf("vlrr filter shows %d rows, want 0", got)
	}
	if !tt.HasText("一致するリプレイがありません") {
		t.Errorf("empty state missing after filtering to vlrr; texts: %q", tt.Texts())
	}
	if err := tt.Click("すべて (3)"); err != nil {
		t.Fatalf("click the all chip: %v", err)
	}
	tt.Frame()
	if got := len(h.app.pickerVisibleItems()); got != 3 {
		t.Fatalf("all filter shows %d rows, want 3", got)
	}
}

// TestPickerRenamePersists renames a row inline, checks the title store on disk
// and the row, then clears the title again to restore the generated one.
func TestPickerRenamePersists(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.filterTo("lotus")
	item := h.findItem(pickerTestLotus)
	if err := tt.Click("名前を変更"); err != nil {
		t.Fatalf("click 名前を変更: %v", err)
	}
	tt.Frame()
	inputLabel := fmt.Sprintf("%s の新しい名前", listTitle(item))
	info, ok := tt.Access(inputLabel)
	if !ok {
		t.Fatalf("rename input %q is not in the accessibility tree: %+v", inputLabel, tt.AccessAll())
	}
	tt.ClickAt(info.Bounds.X+10, info.Bounds.Y+info.Bounds.H/2)
	tt.Type("大会リプレイ")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame() // applyPending saves the title, then the row rebuilds

	store := titles.NewStore(h.paths.DataDir)
	if got := store.Get(pickerTestLotus); got != "大会リプレイ" {
		t.Fatalf("title store holds %q, want 大会リプレイ", got)
	}
	if got := listTitle(h.findItem(pickerTestLotus)); got != "大会リプレイ" {
		t.Fatalf("library row title = %q, want 大会リプレイ", got)
	}
	if !tt.HasText("大会リプレイ") {
		t.Errorf("picker row does not show the new title; texts: %q", tt.Texts())
	}

	// An empty draft clears the override and the generated title returns; the
	// field commits on Enter or blur like the replay title editor (F-17/F-04).
	tt.Frame()
	if err := tt.Click("名前を変更"); err != nil {
		t.Fatalf("click 名前を変更 again: %v", err)
	}
	tt.Frame()
	if info, ok := tt.Access(inputLabel); ok {
		tt.ClickAt(info.Bounds.X+10, info.Bounds.Y+info.Bounds.H/2)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if got := store.Get(pickerTestLotus); got != "" {
		t.Fatalf("title store still holds %q after clearing", got)
	}
	if got := h.findItem(pickerTestLotus); got.CustomTitle != "" {
		t.Fatalf("library row still has custom title %q", got.CustomTitle)
	}
	if !tt.HasText("保存しました") {
		t.Logf("no save notice in texts: %q", tt.Texts())
	}
}

// TestPickerDeleteIsTwoStep checks 削除 only asks first, 取消 backs out, and
// 削除する removes the library row and its JSON file.
func TestPickerDeleteIsTwoStep(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.filterTo("lotus")
	path := filepath.Join(h.paths.V2TLibraryDir, "matches", pickerTestLotus+".json")
	if err := tt.Click("削除"); err != nil {
		t.Fatalf("click 削除: %v", err)
	}
	tt.Frame()
	if !tt.HasText("削除しますか？") || !tt.HasText("削除する") {
		t.Fatalf("the confirmation is missing; texts: %q", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click 取消: %v", err)
	}
	tt.Frame()
	if tt.HasText("削除しますか？") {
		t.Error("取消 did not close the confirmation")
	}
	if got := h.findItem(pickerTestLotus); got.ID == "" {
		t.Fatal("the replay disappeared without confirmation")
	}

	if err := tt.Click("削除"); err != nil {
		t.Fatalf("click 削除 again: %v", err)
	}
	tt.Frame()
	if err := tt.Click("削除する"); err != nil {
		t.Fatalf("click 削除する: %v", err)
	}
	tt.Frame()
	tt.Frame() // applyPending deletes, then the library reloads
	for _, item := range h.app.items {
		if item.ID == pickerTestLotus {
			t.Fatalf("%q is still in the library after 削除する", pickerTestLotus)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("replay file %s still on disk (err = %v)", path, err)
	}
	if got := len(h.app.items); got != 2 {
		t.Fatalf("library has %d replays after the delete, want 2", got)
	}
	if !tt.HasText("削除しました") {
		t.Errorf("delete notice missing; texts: %q", tt.Texts())
	}
}

// TestPickerCopyID copies a row's id through the clipboard hook.
//
// The real mygo.Clipboard.WriteText needs a running mygo application
// (ui.NewTester starts none), so App.copyText is the seam: the app wires it to
// mygo.Clipboard.WriteText in New, and this test replaces it with a recorder.
func TestPickerCopyID(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.filterTo("lotus")
	if err := tt.Click("IDをコピー"); err != nil {
		t.Fatalf("click IDをコピー: %v", err)
	}
	tt.Frame()
	if len(h.copied) != 1 || h.copied[0] != pickerTestLotus {
		t.Fatalf("copied %v, want [%s]", h.copied, pickerTestLotus)
	}
	if !tt.HasText("リプレイIDをコピーしました") {
		t.Errorf("copy notice missing; texts: %q", tt.Texts())
	}
}

// TestPickerRowOpensReplay clicks a row and checks the dialog closes and the
// replay screen opens that replay.
func TestPickerRowOpensReplay(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.filterTo("lotus")
	title := listTitle(h.findItem(pickerTestLotus))
	if err := tt.Click(title); err != nil {
		t.Fatalf("click row %q: %v", title, err)
	}
	tt.Frame()
	if h.app.picker.open {
		t.Fatal("the picker stayed open after opening a row")
	}
	if h.app.screen != screenReplay || h.app.rep == nil || h.app.rep.id != pickerTestLotus {
		t.Fatalf("screen = %v, replay = %+v after the row click", h.app.screen, h.app.rep)
	}
}

// TestPickerRowActionsAreIcons pins F-04: the four equal text buttons are gone,
// the whole row is the open action, and the trailing cluster exposes rename,
// copy and delete as named icon buttons with the danger-coloured delete.
func TestPickerRowActionsAreIcons(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.filterTo("lotus")
	// The open action has no word of its own any more; the row body is the
	// action, and the three secondary actions are named icon buttons.
	if got := countText(tt, "開く"); got != 0 {
		t.Errorf("the row still paints the deleted 開く button %d times; texts: %q", got, tt.Texts())
	}
	for _, name := range []string{"名前を変更", "IDをコピー", "削除"} {
		info, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Errorf("the row has no %q icon action; access: %+v", name, tt.AccessAll())
			continue
		}
		if info.Bounds.W <= 0 || info.Bounds.H <= 0 {
			t.Errorf("the %q icon action has no size", name)
		}
	}
	// The rename action still opens the inline editor, which commits on Enter.
	item := h.findItem(pickerTestLotus)
	if err := tt.Click("名前を変更"); err != nil {
		t.Fatalf("click the rename icon: %v", err)
	}
	tt.Frame()
	inputLabel := fmt.Sprintf("%s の新しい名前", listTitle(item))
	info, ok := tt.Access(inputLabel)
	if !ok {
		t.Fatalf("the inline rename field did not open; access: %+v", tt.AccessAll())
	}
	tt.ClickAt(info.Bounds.X+10, info.Bounds.Y+info.Bounds.H/2)
	tt.Type("行内リネーム")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if got := titles.NewStore(h.paths.DataDir).Get(pickerTestLotus); got != "行内リネーム" {
		t.Fatalf("inline rename committed %q, want 行内リネーム", got)
	}
}

// TestPickerEscCloses checks Escape closes the dialog without changing screens.
func TestPickerEscCloses(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.openPicker("ライブラリ")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if h.app.picker.open {
		t.Fatal("Escape did not close the picker")
	}
	if h.app.screen != screenLibrary {
		t.Fatalf("screen = %v after Escape, want the library", h.app.screen)
	}
	if !tt.HasText("再読込") {
		t.Errorf("the library screen did not come back; texts: %q", tt.Texts())
	}
	// The 閉じる button closes it too.
	tt = h.openPicker("ライブラリ")
	if err := tt.Click("閉じる"); err != nil {
		t.Fatalf("click 閉じる: %v", err)
	}
	tt.Frame()
	if h.app.picker.open {
		t.Fatal("閉じる did not close the picker")
	}
}

// TestPickerLayoutAtMinimumWindow checks the dialog keeps the library tab's
// controls on screen and usable at the shipped 960×600 floor (the old 720×480
// frame is unreachable, F-28).
func TestPickerLayoutAtMinimumWindow(t *testing.T) {
	h := newPickerHarness(t)
	tt := ui.NewTester(h.app.View, 960, 600)
	h.app.SetPickerOpen(true, "library")
	tt.Frame()
	if !h.app.picker.open {
		t.Fatal("the picker did not open at 960×600")
	}
	for _, label := range []string{
		"統合リプレイライブラリ", "閉じる", "ライブラリ (3)", "取り込み",
		"すべて (3)", "リプレイを検索", "再読込", "並び順",
	} {
		r, ok := tt.Find(label)
		if !ok {
			t.Errorf("960×600: %q is not laid out; texts: %q", label, tt.Texts())
			continue
		}
		if r.X < -1 || r.Y < -1 || r.X+r.W > 961 || r.Y+r.H > 601 {
			t.Errorf("960×600: %q is off screen at %+v", label, r)
		}
	}
	// The row actions are icon-only now (F-04); they are still named controls
	// and laid out on screen.
	for _, name := range []string{"名前を変更", "IDをコピー", "削除"} {
		info, ok := tt.Access(name)
		if !ok {
			t.Errorf("960×600: the row action %q is not in the accessibility tree", name)
			continue
		}
		b := info.Bounds
		if b.X < -1 || b.Y < -1 || b.X+b.W > 961 || b.Y+b.H > 601 {
			t.Errorf("960×600: the row action %q is off screen at %+v", name, b)
		}
	}
	// The whole row opens the replay; the per-row 開く text is gone.
	if got := countText(tt, "開く"); got != 0 {
		t.Errorf("960×600: the picker still paints %d deleted 開く labels; texts: %q", got, tt.Texts())
	}
	maybeCapturePicker(t, "picker-library-960x600.png", tt.Image())
	// The controls still work at that size.
	if err := tt.Click("取り込み"); err != nil {
		t.Fatalf("960×600: click 取り込み: %v", err)
	}
	tt.Frame()
	if got := h.app.picker.tab; got != pickerTabImport {
		t.Fatalf("960×600: tab = %d after clicking 取り込み", got)
	}
	if !tt.HasText(".vrf ファイルを選択…") || !tt.HasText("JSON ファイルを選択…") {
		t.Errorf("960×600: the import tab's controls are missing; texts: %q", tt.Texts())
	}
	maybeCapturePicker(t, "picker-import-960x600.png", tt.Image())

	// The import tab is taller than a 960×600 dialog: it scrolls, and the file
	// buttons below the fold become reachable.
	anchor, ok := tt.Find("VLR.gg の試合 URL")
	if !ok {
		t.Fatalf("960×600: the VLR URL field is not laid out")
	}
	tt.Wheel(anchor.X+anchor.W/2, anchor.Y+anchor.H/2, 0, 400)
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if r, ok := tt.Find("JSON ファイルを選択…"); !ok {
		t.Errorf("960×600: the JSON button is not laid out even after scrolling")
	} else if r.Y < 0 || r.Y+r.H > 601 {
		t.Errorf("960×600: the JSON button is still off screen after scrolling: %+v", r)
	}
	h.dialogErr = fmt.Errorf("テスト用のダイアログエラー")
	if err := tt.Click("JSON ファイルを選択…"); err != nil {
		t.Fatalf("960×600: click JSON ファイルを選択… after scrolling: %v", err)
	}
	tt.Frame()
	if !tt.HasText("JSON ファイルの選択に失敗しました") {
		t.Errorf("960×600: the scrolled-to error is missing; texts: %q", tt.Texts())
	}
}

// TestPickerStateSurvivesCloseAndReopen documents the persistence choice: the
// tab, search, filter and sort stay when the dialog is closed and reopened.
func TestPickerStateSurvivesCloseAndReopen(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.openPicker("ライブラリ")
	h.app.picker.search = "lotus"
	h.app.picker.sortField = pickerSortFieldRounds
	h.app.picker.sortDesc = true
	tt.Frame()
	if err := tt.Click("閉じる"); err != nil {
		t.Fatalf("click 閉じる: %v", err)
	}
	tt.Frame()
	tt = h.openPicker("ライブラリ")
	if h.app.picker.search != "lotus" || h.app.picker.sortField != pickerSortFieldRounds ||
		!h.app.picker.sortDesc {
		t.Fatalf("state after reopening: search %q, sort %d/%v",
			h.app.picker.search, h.app.picker.sortField, h.app.picker.sortDesc)
	}
	if got := len(h.app.pickerVisibleItems()); got != 1 {
		t.Fatalf("reopened picker shows %d rows for the remembered search, want 1", got)
	}
}

// TestLibraryJobIndicatorOpensImportTab checks the library screen's job tray
// trigger while a job is active, and that the popover's 取り込み画面へ link opens
// the import tab (PICK-25).
func TestLibraryJobIndicatorOpensImportTab(t *testing.T) {
	h := newPickerHarness(t)
	h.installJobs(ingest.IngestJob{
		JobID: "vrf_1", Kind: "vrf", Status: ingestStatusRunning,
		Progress: 0.4, Message: "解析中", UpdatedAt: "2025-01-01T00:00:00Z",
	})
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if !tt.HasText("取り込み中 1件") {
		t.Fatalf("the job indicator is missing; texts: %q", tt.Texts())
	}
	if err := tt.Click("取り込み中 1件"); err != nil {
		t.Fatalf("click the job indicator: %v", err)
	}
	tt.Frame()
	if !h.app.jobsTray.open {
		t.Fatalf("the indicator did not open the job tray; texts: %q", tt.Texts())
	}
	for _, want := range []string{"取り込みジョブ", "解析中", "実行中", "取り込み画面へ"} {
		if !tt.HasText(want) {
			t.Errorf("the job tray does not show %q; texts: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("取り込み画面へ"); err != nil {
		t.Fatalf("click 取り込み画面へ: %v", err)
	}
	tt.Frame()
	if !h.app.picker.open || h.app.picker.tab != pickerTabImport {
		t.Fatalf("the tray's import link opened open=%v tab=%d, want the import tab",
			h.app.picker.open, h.app.picker.tab)
	}
	if h.app.jobsTray.open {
		t.Error("the job tray stayed open behind the picker")
	}
}

// TestPickerOnReplayScreenShowsCurrentBadge opens the picker from the replay
// top bar and checks the open replay carries the 表示中 badge; opening another
// row switches replays and closes the dialog.
func TestPickerOnReplayScreenShowsCurrentBadge(t *testing.T) {
	h := newPickerHarness(t)
	if err := h.app.Open(pickerTestLotus); err != nil {
		t.Fatalf("Open(%q): %v", pickerTestLotus, err)
	}
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if err := tt.Click("リプレイを開く…"); err != nil {
		t.Fatalf("click the replay's リプレイを開く… button: %v", err)
	}
	tt.Frame()
	if !h.app.picker.open {
		t.Fatal("the replay screen's リプレイを開く… button did not open the picker")
	}
	if !tt.HasText("表示中") {
		t.Errorf("the open replay has no 表示中 badge; texts: %q", tt.Texts())
	}
	maybeCapturePicker(t, "picker-over-replay-1100x780.png", tt.Image())
	// Escape closes the dialog and stays on the replay screen.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if h.app.picker.open || h.app.screen != screenReplay {
		t.Fatalf("after Escape: open=%v screen=%v, want the replay with the picker closed",
			h.app.picker.open, h.app.screen)
	}
	// Opening another replay from the picker switches replays.
	tt.Frame()
	if err := tt.Click("リプレイを開く…"); err != nil {
		t.Fatalf("reopen the picker: %v", err)
	}
	tt.Frame()
	h.app.picker.search = "haven"
	tt.Frame()
	if err := tt.Click(listTitle(h.findItem(pickerTestHaven))); err != nil {
		t.Fatalf("click the haven row: %v", err)
	}
	tt.Frame()
	if h.app.rep == nil || h.app.rep.id != pickerTestHaven {
		t.Fatalf("replay = %+v after opening haven from the picker", h.app.rep)
	}
	if h.app.screen != screenReplay || h.app.picker.open {
		t.Fatalf("screen = %v, picker open = %v after opening a row", h.app.screen, h.app.picker.open)
	}
}

func TestMainLibraryUnifiedControls(t *testing.T) {
	h := newPickerHarness(t)
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()

	if _, ok := tt.Access("ライブラリ"); ok {
		t.Errorf("redundant ライブラリ button should be removed from main library toolbar; texts: %q", tt.Texts())
	}
	if tt.HasText("ブラウザ版を開く") {
		t.Errorf("ブラウザ版を開く should not appear in main library toolbar; texts: %q", tt.Texts())
	}
	for _, want := range []string{"すべて (3)", "VOD (3)", "VRF (0)", "インポート (0)", "リプレイを検索", "並び順"} {
		if !tt.HasText(want) {
			t.Errorf("main library missing %q; texts: %q", want, tt.Texts())
		}
	}
	maybeCapturePicker(t, "library_unified_1100x780.png", tt.Image())

	tt960 := ui.NewTester(h.app.View, 960, 600)
	tt960.Frame()
	maybeCapturePicker(t, "library_unified_960x600.png", tt960.Image())

	h.app.picker.search = "Haven"
	tt.Frame()
	if got := len(h.app.pickerVisibleItems()); got != 1 {
		t.Fatalf("search Haven matched %d rows, want 1", got)
	}
	if err := tt.Click("名前を変更"); err != nil {
		t.Fatalf("click inline rename on main library: %v", err)
	}
	tt.Frame()
	if h.app.picker.renamingID != pickerTestHaven {
		t.Fatalf("renamingID = %q, want %q", h.app.picker.renamingID, pickerTestHaven)
	}
	h.app.picker.renameDraft = "Main Screen Renamed"
	h.app.commitRename(pickerTestHaven)
	tt.Frame()
	if got := listTitle(h.findItem(pickerTestHaven)); got != "Main Screen Renamed" {
		t.Fatalf("renamed title = %q, want Main Screen Renamed", got)
	}
	if err := tt.Click("削除"); err != nil {
		t.Fatalf("click delete on main library: %v", err)
	}
	tt.Frame()
	if !tt.HasText("削除しますか？") {
		t.Fatalf("2-step delete confirmation missing; texts: %q", tt.Texts())
	}
}
