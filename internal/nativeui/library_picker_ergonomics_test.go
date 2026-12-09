package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/ingest"
)

func TestLibraryPickerErgonomicsLibrarySearchFocus(t *testing.T) {
	a, _ := newLibraryApp(t)
	tt := ui.NewTester(a.View, 1100, 780)
	tt.Frame()
	tt.Key(0, ui.KeySlash)
	tt.Frame()
	if a.focusSearchRequested {
		t.Fatal("the library did not consume focusSearchRequested")
	}
	if !tt.Focused("リプレイを検索") {
		t.Fatal("the library search field did not take the focus from /")
	}
}

func TestLibraryPickerErgonomicsPickerRowKeyboard(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.filterTo("lotus")
	tt.Frame()
	if !tt.Focused("リプレイを検索") {
		t.Fatal("opening the picker did not focus its search field")
	}
	title := listTitle(h.findItem(pickerTestLotus))
	focused := false
	for i := 0; i < 16; i++ {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if tt.Focused(title) {
			focused = true
			break
		}
	}
	if !focused {
		t.Fatalf("tabbing never reached the picker row %q", title)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if h.app.picker.open {
		t.Fatal("Enter on the focused picker row left the picker open")
	}
	if h.app.screen != screenReplay || h.app.rep == nil || h.app.rep.id != pickerTestLotus {
		t.Fatalf("Enter opened screen=%v replay=%+v, want %s", h.app.screen, h.app.rep, pickerTestLotus)
	}
}

func TestLibraryPickerErgonomicsVLRURLEnter(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1400
	const vlrURL = "https://www.vlr.gg/12345/alpha-vs-beta"
	h.app.picker.vlrURL = vlrURL
	calls := 0
	h.app.api.inspectVLR = func(url string) (*ingest.VLRInspectResult, error) {
		calls++
		if url != vlrURL {
			t.Errorf("InspectVLR(%q), want %q", url, vlrURL)
		}
		return &ingest.VLRInspectResult{
			URL:   vlrURL,
			TeamA: "Alpha",
			TeamB: "Beta",
			Maps: []ingest.VLRMapInfo{{
				MapIndex: 0, MapSlug: "lotus", MapName: "Lotus",
				ScoreA: 13, ScoreB: 7, Supported: true,
			}},
		}, nil
	}
	tt := h.openPicker("取り込み")
	info, ok := tt.Access("VLR.gg の試合 URL")
	if !ok {
		t.Fatalf("the VLR URL field is not accessible: %+v", tt.AccessAll())
	}
	tt.ClickAt(info.Bounds.X+10, info.Bounds.Y+info.Bounds.H/2)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if calls != 1 {
		t.Fatalf("Enter in the VLR URL field inspected %d times, want 1", calls)
	}
	if h.app.picker.vlr == nil || h.app.picker.vlr.TeamA != "Alpha" {
		t.Fatalf("the inspection result is %+v", h.app.picker.vlr)
	}
}

func TestLibraryPickerErgonomicsVODURLEnter(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1600
	maps := h.app.availableMaps()
	if len(maps) == 0 {
		t.Fatal("the app offers no maps")
	}
	calls := 0
	h.app.api.startVOD = func(req ingest.StartVODJobRequest) (*ingest.IngestJob, error) {
		calls++
		if req.VODURL != vodAnalyzeTestURL {
			t.Errorf("StartVOD URL = %q, want %q", req.VODURL, vodAnalyzeTestURL)
		}
		return queuedJob("vod_ergonomics", ingest.KindVOD), nil
	}
	tt := h.openPicker("取り込み")
	h.app.picker.vodAnalyzeURL = vodAnalyzeTestURL
	h.app.picker.vodAnalyzeStart = "0"
	h.app.picker.vodAnalyzeEnd = "5:00"
	h.app.picker.vodAnalyzeMap = maps[0].key
	tt.Frame()
	info, ok := tt.Access("VOD URL")
	if !ok {
		t.Fatalf("the VOD URL field is not accessible: %+v", tt.AccessAll())
	}
	tt.ClickAt(info.Bounds.X+10, info.Bounds.Y+info.Bounds.H/2)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if calls != 1 {
		t.Fatalf("Enter in the VOD URL field started %d analyses, want 1", calls)
	}
	if len(h.app.jobs) != 1 || h.app.jobs[0].JobID != "vod_ergonomics" {
		t.Fatalf("jobs = %+v, want the queued analysis", h.app.jobs)
	}
}

func TestLibraryPickerErgonomicsLibraryContextMenu(t *testing.T) {
	h := newPickerHarness(t)
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	title := listTitle(h.findItem(pickerTestLotus))
	if err := tt.RightClick(title); err != nil {
		t.Fatalf("right-click the library row: %v", err)
	}
	tt.Frame()
	menu := tt.Menu()
	for _, want := range []string{"開く", "名前を変更", "リプレイ ID をコピー", "-", "削除"} {
		if !containsString(menu, want) {
			t.Fatalf("library context menu = %q, missing %q", menu, want)
		}
	}
	if err := tt.ChooseMenuItem("名前を変更"); err != nil {
		t.Fatalf("choose 名前を変更: %v", err)
	}
	tt.Frame()
	if h.app.picker.renamingID != pickerTestLotus {
		t.Fatalf("context rename armed %q, want %s", h.app.picker.renamingID, pickerTestLotus)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if h.app.picker.renamingID != "" {
		t.Fatal("Escape did not cancel the context rename")
	}

	if err := tt.RightClick(title); err != nil {
		t.Fatalf("right-click the library row again: %v", err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("削除"); err != nil {
		t.Fatalf("choose 削除: %v", err)
	}
	tt.Frame()
	if h.app.picker.confirmDeleteID != pickerTestLotus {
		t.Fatalf("context delete armed %q, want %s", h.app.picker.confirmDeleteID, pickerTestLotus)
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click 取消: %v", err)
	}
	tt.Frame()
	if h.app.picker.confirmDeleteID != "" {
		t.Fatal("取消 did not disarm the context delete")
	}

	if err := tt.RightClick(title); err != nil {
		t.Fatalf("right-click the library row for copy: %v", err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("リプレイ ID をコピー"); err != nil {
		t.Fatalf("choose リプレイ ID をコピー: %v", err)
	}
	tt.Frame()
	if len(h.copied) != 1 || h.copied[0] != pickerTestLotus {
		t.Fatalf("copied = %v, want [%s]", h.copied, pickerTestLotus)
	}

	if err := tt.RightClick(title); err != nil {
		t.Fatalf("right-click the library row for open: %v", err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("開く"); err != nil {
		t.Fatalf("choose 開く: %v", err)
	}
	tt.Frame()
	if h.app.rep == nil || h.app.rep.id != pickerTestLotus {
		t.Fatalf("context 開く opened %+v", h.app.rep)
	}
}

func TestLibraryPickerErgonomicsPickerContextMenu(t *testing.T) {
	h := newPickerHarness(t)
	tt := h.filterTo("lotus")
	title := listTitle(h.findItem(pickerTestLotus))
	if err := tt.RightClick(title); err != nil {
		t.Fatalf("right-click the picker row: %v", err)
	}
	tt.Frame()
	menu := tt.Menu()
	for _, want := range []string{"開く", "名前を変更", "リプレイ ID をコピー", "-", "削除"} {
		if !containsString(menu, want) {
			t.Fatalf("picker context menu = %q, missing %q", menu, want)
		}
	}
	if err := tt.ChooseMenuItem("削除"); err != nil {
		t.Fatalf("choose 削除: %v", err)
	}
	tt.Frame()
	if h.app.picker.confirmDeleteID != pickerTestLotus {
		t.Fatalf("picker context delete armed %q", h.app.picker.confirmDeleteID)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if len(h.app.items) != 2 {
		t.Fatalf("library has %d replays after Enter confirmed the delete, want 2", len(h.app.items))
	}
	for _, item := range h.app.items {
		if item.ID == pickerTestLotus {
			t.Fatalf("%s is still in the library after the context delete", pickerTestLotus)
		}
	}

	openHarness := newPickerHarness(t)
	openTester := openHarness.filterTo("lotus")
	openTitle := listTitle(openHarness.findItem(pickerTestLotus))
	if err := openTester.RightClick(openTitle); err != nil {
		t.Fatalf("right-click the picker row for open: %v", err)
	}
	openTester.Frame()
	if err := openTester.ChooseMenuItem("開く"); err != nil {
		t.Fatalf("choose 開く: %v", err)
	}
	openTester.Frame()
	if openHarness.app.picker.open {
		t.Fatal("context 開く left the picker open")
	}
	if openHarness.app.rep == nil || openHarness.app.rep.id != pickerTestLotus {
		t.Fatalf("picker context 開く opened %+v", openHarness.app.rep)
	}
}

func TestLibraryPickerErgonomicsExportCtrlEnter(t *testing.T) {
	h := newExportHarness(t)
	if err := h.app.Open(exportTestReplay); err != nil {
		t.Fatalf("Open(%q): %v", exportTestReplay, err)
	}
	h.app.export.caps = fakeCaps(true)
	h.app.exportAPI = &fakeExportBackend{caps: fakeCaps(true), dirPath: t.TempDir()}
	h.app.SetExportOpen(true)
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	st := &h.app.export
	if st.phase == exportIdle {
		t.Fatalf("Ctrl+Enter left the export idle (pending=%v)", st.pendingStart)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
