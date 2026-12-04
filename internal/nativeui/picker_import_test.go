package nativeui

// Tests for the picker's 取り込み tab and the ingest job list: importing JSON
// (opening the replay, surfacing invalid JSON), uploading .vrf files, the VLR.gg
// inspect → map/VOD → extract flow, the bare VOD form, the discovered local .vrf
// list, the job rows, and the job poll throttle.
//
// No network is involved: the operations that would call the v2t server or run
// vlrr are the pickerAPI function fields, replaced here with deterministic fakes.
// The file-reading and library-import code paths are the real ones.

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
)

// queuedJob is a fresh ingest job for the fakes to return.
func queuedJob(id, kind string) *ingest.IngestJob {
	return &ingest.IngestJob{
		JobID:     id,
		Kind:      kind,
		Status:    ingestStatusQueued,
		Progress:  0.05,
		Message:   "キューに登録しました...",
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
}

// TestImportJSONFileOpensReplay imports a replay JSON through the native dialog
// hook and checks the row appears, the dialog filters .json, and the imported
// replay opens with the dialog closed.
func TestImportJSONFileOpensReplay(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1400
	path := filepath.Join(t.TempDir(), "split-import.json")
	if err := os.WriteFile(path, []byte(v2tReplayJSON("split", "Imported", 5, 60_000)), 0o644); err != nil {
		t.Fatalf("write import fixture: %v", err)
	}
	h.dialogPaths = []string{path}
	tt := h.openPicker("取り込み")
	if err := tt.Click("JSON ファイルを選択…"); err != nil {
		t.Fatalf("click JSON ファイルを選択…: %v", err)
	}
	tt.Frame()

	if len(h.dialogs) != 1 {
		t.Fatalf("the native dialog was asked %d times, want 1", len(h.dialogs))
	}
	opts := h.dialogs[0]
	if !opts.Multiple {
		t.Error("the JSON dialog does not allow several files")
	}
	if len(opts.Filters) != 1 || !strings.Contains(strings.Join(opts.Filters[0].Extensions, ","), "json") {
		t.Errorf("the JSON dialog filters are %+v, want .json", opts.Filters)
	}
	if h.app.picker.open {
		t.Error("the picker stayed open after a successful JSON import")
	}
	if h.app.screen != screenReplay || h.app.rep == nil {
		t.Fatalf("screen = %v, replay = %+v after the import", h.app.screen, h.app.rep)
	}
	var imported library.ReplaySummary
	count := 0
	for _, item := range h.app.items {
		if item.Source == library.SourceImported {
			imported = item
			count++
		}
	}
	if count != 1 {
		t.Fatalf("library has %d imported replays, want 1", count)
	}
	if h.app.rep.id != imported.ID || h.app.rep.source != library.SourceImported {
		t.Fatalf("opened replay %q (%s), want the import %q", h.app.rep.id, h.app.rep.source, imported.ID)
	}
}

// TestImportJSONInvalidShowsError imports an invalid JSON file and checks the
// Japanese error is visible and the library is unchanged.
func TestImportJSONInvalidShowsError(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1400
	path := filepath.Join(t.TempDir(), "broken.json")
	if err := os.WriteFile(path, []byte("this is not a replay"), 0o644); err != nil {
		t.Fatalf("write bad fixture: %v", err)
	}
	h.dialogPaths = []string{path}
	tt := h.openPicker("取り込み")
	if err := tt.Click("JSON ファイルを選択…"); err != nil {
		t.Fatalf("click JSON ファイルを選択…: %v", err)
	}
	tt.Frame()
	if !h.app.picker.open || h.app.picker.tab != pickerTabImport {
		t.Fatalf("the picker closed on a failed import (open=%v tab=%d)",
			h.app.picker.open, h.app.picker.tab)
	}
	if !tt.HasText("取り込めませんでした") {
		t.Errorf("the JSON error is not visible; texts: %q", tt.Texts())
	}
	if got := len(h.app.items); got != 3 {
		t.Fatalf("library has %d replays after a failed import, want 3", got)
	}
}

// TestImportVRFFilesUploadsAndQueues checks the .vrf dialog is asked for .vrf
// files, the file's bytes reach the service base64-encoded, and the queued job
// shows up in the job list.
func TestImportVRFFilesUploadsAndQueues(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1400
	path := filepath.Join(t.TempDir(), "match.v1.vrf")
	content := []byte("pretend this is a VALORANT replay")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write .vrf fixture: %v", err)
	}
	h.dialogPaths = []string{path}
	var gotName, gotBase64 string
	h.app.api.importVRF = func(filename, contentBase64 string) (*ingest.IngestJob, error) {
		gotName, gotBase64 = filename, contentBase64
		return queuedJob("vrf_7", "vrf"), nil
	}
	tt := h.openPicker("取り込み")
	if err := tt.Click(".vrf ファイルを選択…"); err != nil {
		t.Fatalf("click .vrf ファイルを選択…: %v", err)
	}
	tt.Frame()

	if len(h.dialogs) != 1 {
		t.Fatalf("the native dialog was asked %d times, want 1", len(h.dialogs))
	}
	opts := h.dialogs[0]
	if !opts.Multiple {
		t.Error("the .vrf dialog does not allow several files")
	}
	if len(opts.Filters) != 1 || strings.Join(opts.Filters[0].Extensions, ",") != "vrf" {
		t.Errorf("the .vrf dialog filters are %+v, want vrf", opts.Filters)
	}
	if gotName != "match.v1.vrf" {
		t.Errorf("imported file name = %q, want match.v1.vrf", gotName)
	}
	decoded, err := base64.StdEncoding.DecodeString(gotBase64)
	if err != nil || string(decoded) != string(content) {
		t.Errorf("uploaded payload = %q (err %v), want the file's bytes", decoded, err)
	}
	if len(h.app.jobs) != 1 || h.app.jobs[0].JobID != "vrf_7" {
		t.Fatalf("jobs = %+v after the upload, want the queued vrf job", h.app.jobs)
	}
	if !tt.HasText(".VRF") || !tt.HasText("待機中") {
		t.Errorf("the queued job is not rendered; texts: %q", tt.Texts())
	}
	if !tt.HasText(".vrf の解析を開始しました") {
		t.Errorf("the upload notice is missing; texts: %q", tt.Texts())
	}
}

// TestVLRInspectThenExtract walks path (a): 検査 renders the match, the first
// supported map is preselected, and 選択マップを抽出開始 submits the service
// request with that map's slug, VOD URL, title and rounds.
func TestVLRInspectThenExtract(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1400
	const vlrURL = "https://www.vlr.gg/12345/alpha-vs-beta"
	h.app.picker.vlrURL = vlrURL
	scoreA, scoreB := 2, 1
	h.app.api.inspectVLR = func(url string) (*ingest.VLRInspectResult, error) {
		if url != vlrURL {
			t.Errorf("InspectVLR(%q), want %q", url, vlrURL)
		}
		return &ingest.VLRInspectResult{
			MatchID:   "12345",
			URL:       vlrURL,
			Event:     "VCT 2025",
			Series:    "グループA",
			TeamA:     "Alpha",
			TeamB:     "Beta",
			ScoreA:    &scoreA,
			ScoreB:    &scoreB,
			AllVodURL: []string{"https://youtu.be/all"},
			Maps: []ingest.VLRMapInfo{
				{MapIndex: 0, MapSlug: "lotus", MapName: "Lotus", ScoreA: 13, ScoreB: 9,
					VodURLs: []string{"https://youtu.be/lotus"}, Supported: false},
				{MapIndex: 1, MapSlug: "haven", MapName: "Haven", ScoreA: 13, ScoreB: 7,
					VodURLs: []string{"https://youtu.be/haven"}, Supported: true,
					Players: []ingest.VLRPlayerInfo{{Name: "TenZ", Agent: "Jett"}}},
			},
		}, nil
	}
	var gotReq ingest.StartVODJobRequest
	h.app.api.startVOD = func(req ingest.StartVODJobRequest) (*ingest.IngestJob, error) {
		gotReq = req
		return queuedJob("vod_1", ingest.KindVOD), nil
	}
	tt := h.openPicker("取り込み")
	if err := tt.Click("検査"); err != nil {
		t.Fatalf("click 検査: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"VCT 2025", "グループA", "Alpha", "Beta",
		"Lotus 13-9 (未対応)", "Haven 13-7 ✔", "選手: TenZ(Jett)"} {
		if !tt.HasText(want) {
			t.Errorf("inspection result does not show %q; texts: %q", want, tt.Texts())
		}
	}
	// The first supported map (Haven) is preselected, with its VOD URL.
	if got := h.app.picker.vlrMap; got != 1 {
		t.Fatalf("selected map = %d, want the first supported one (1)", got)
	}
	if info, ok := tt.Access("VOD URL"); !ok || info.Value != "https://youtu.be/haven" {
		t.Errorf("VOD URL field = %+v (found %v), want https://youtu.be/haven", info, ok)
	}
	h.app.picker.vlrStartTime = "0:00"
	h.app.picker.vlrEndTime = "35:00"
	tt.Frame()
	if err := tt.Click("選択マップを抽出開始"); err != nil {
		t.Fatalf("click 選択マップを抽出開始: %v", err)
	}
	tt.Frame()
	if gotReq.VODURL != "https://youtu.be/haven" || gotReq.MapName != "haven" ||
		gotReq.Title != "Alpha vs Beta — Haven" || gotReq.StartSec != 0 || gotReq.EndSec != 2100 ||
		len(gotReq.Players) != 1 || gotReq.Players[0].Name != "TenZ" {
		t.Fatalf("StartVODJob request = %+v", gotReq)
	}
	if len(h.app.jobs) != 1 || h.app.jobs[0].JobID != "vod_1" {
		t.Fatalf("jobs = %+v, want the vod job", h.app.jobs)
	}
	if !tt.HasText("VOD 解析") {
		t.Errorf("the vod job row is missing; texts: %q", tt.Texts())
	}

	// An unsupported map disables the extraction button.
	if err := tt.Click("Lotus 13-9 (未対応)"); err != nil {
		t.Fatalf("click the unsupported map: %v", err)
	}
	tt.Frame()
	if info, ok := tt.Access("選択マップを抽出開始"); !ok || !info.Disabled {
		t.Errorf("抽出 button on an unsupported map: %+v (found %v), want disabled", info, ok)
	}
}

// TestVLRInspectErrorShowsMessage checks a failed 検査 leaves a visible
// Japanese message, as the milestone asks when the v2t server is down.
func TestVLRInspectErrorShowsMessage(t *testing.T) {
	h := newPickerHarness(t)
	h.app.picker.vlrURL = "https://www.vlr.gg/999/x"
	h.app.api.inspectVLR = func(string) (*ingest.VLRInspectResult, error) {
		return nil, errors.New("v2t サーバー (http://127.0.0.1:8000) に接続できません")
	}
	tt := h.openPicker("取り込み")
	if err := tt.Click("検査"); err != nil {
		t.Fatalf("click 検査: %v", err)
	}
	tt.Frame()
	if !tt.HasText("VLR.gg 情報の取得に失敗しました") {
		t.Fatalf("inspect error is not visible; texts: %q", tt.Texts())
	}
	if h.app.picker.vlr != nil {
		t.Fatal("a failed inspection left a result")
	}
}

// TestLocalVRFListAndParse checks the discovered local .vrf list renders
// filename/source/size/state, 解析 starts a job, and a cached row opens its
// replay.
func TestLocalVRFListAndParse(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1400
	h.app.api.listVRFs = func() ([]ingest.LocalVRFItem, error) {
		return []ingest.LocalVRFItem{
			{VRFKey: "k1", Filename: "match-one.vrf", Source: "demos", SizeBytes: 1_500_000},
			{VRFKey: "k2", Filename: "match-two.vrf", Source: "vlrr", SizeBytes: 2048,
				Cached: true, ReplayID: pickerTestHaven},
		}, nil
	}
	var started []string
	h.app.api.startVRF = func(key string) (*ingest.IngestJob, error) {
		started = append(started, key)
		job := queuedJob("vrf_3", "vrf")
		job.ReplayID = "match-one"
		return job, nil
	}
	tt := h.openPicker("取り込み")
	tt.Frame() // apply the local .vrf scan result
	for _, want := range []string{"match-one.vrf", "match-two.vrf", "Demos", "vlrr",
		"1.4 MB", "2 KB", "未解析", "解析済み"} {
		if !tt.HasText(want) {
			t.Errorf("local .vrf list does not show %q; texts: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("解析"); err != nil {
		t.Fatalf("click 解析: %v", err)
	}
	tt.Frame()
	if len(started) != 1 || started[0] != "k1" {
		t.Fatalf("StartLocalVRF called with %v, want [k1]", started)
	}
	if len(h.app.jobs) != 1 || h.app.jobs[0].JobID != "vrf_3" {
		t.Fatalf("jobs = %+v, want the local parse job", h.app.jobs)
	}

	// The cached row's 開く opens the library replay without a job.
	if err := tt.Click("開く"); err != nil {
		t.Fatalf("click the cached row's 開く: %v", err)
	}
	tt.Frame()
	if h.app.rep == nil || h.app.rep.id != pickerTestHaven {
		t.Fatalf("replay = %+v after opening the cached .vrf, want %q", h.app.rep, pickerTestHaven)
	}
	if h.app.picker.open {
		t.Error("the picker stayed open after opening the cached .vrf")
	}
}

// TestJobsRenderedAndOpened checks the ジョブ一覧 rows carry the kind, state,
// progress and detail, and that a completed job's 開く opens its replay.
func TestJobsRenderedAndOpened(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1600
	completed := ingest.IngestJob{
		JobID: "v2t_9", Kind: "v2t", Status: ingestStatusCompleted, Progress: 1,
		Message: "解析完了", Title: "決勝 Lotus", ReplayID: pickerTestLotus,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	running := ingest.IngestJob{
		JobID: "vrf_8", Kind: "vrf", Status: ingestStatusRunning, Progress: 0.35,
		Message: "フレームを抽出しています", UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	failed := ingest.IngestJob{
		JobID: "vrf_9", Kind: "vrf", Status: ingestStatusFailed,
		Error: "vlrr が見つかりません", UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	h.installJobs(running, completed, failed)
	tt := h.openPicker("取り込み")
	tt.Frame()
	for _, want := range []string{
		"VLR / VOD", ".VRF", "実行中", "35%", "完了", "決勝 Lotus", "失敗",
		"vlrr が見つかりません", "解析完了",
		"フレームを抽出しています",
	} {
		if !tt.HasText(want) {
			t.Errorf("job list does not show %q; texts: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("開く"); err != nil {
		t.Fatalf("click the completed job's 開く: %v", err)
	}
	tt.Frame()
	if h.app.rep == nil || h.app.rep.id != pickerTestLotus {
		t.Fatalf("replay = %+v after the job's 開く, want %q", h.app.rep, pickerTestLotus)
	}
	if h.app.picker.open {
		t.Error("the picker stayed open after opening a completed job's replay")
	}
}

// TestJobsPollThrottleAndReload checks the poll loop: it asks at most once per
// jobPollInterval, stops once no job is active, and refreshes the library when a
// job completes.
func TestJobsPollThrottleAndReload(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1400
	var calls int
	status := ingestStatusRunning
	h.app.api.listJobs = func() ([]ingest.IngestJob, error) {
		calls++
		return []ingest.IngestJob{{
			JobID: "vrf_1", Kind: "vrf", Status: status, Progress: 0.5,
			Message: "解析中", UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		}}, nil
	}
	h.installJobs(ingest.IngestJob{
		JobID: "vrf_1", Kind: "vrf", Status: ingestStatusQueued, Progress: 0.04,
		Message: "登録しました", UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	})
	tt := newPickerTesterRaw(h)
	tt.Frame()
	if calls != 1 {
		t.Fatalf("first frame polled the jobs %d times, want 1", calls)
	}
	tt.Frame()
	if calls != 1 {
		t.Fatalf("a frame with no time passing polled again (%d calls), want the throttle to hold", calls)
	}
	if !tt.HasText("取り込み中 1件") {
		t.Errorf("the running job's indicator is missing; texts: %q", tt.Texts())
	}

	// The job completes while the poll is throttled: the next due poll picks the
	// completion up and refreshes the library (the ascent file is deleted on
	// disk to prove the reload really ran).
	ascentPath := filepath.Join(h.paths.V2TLibraryDir, "matches", pickerTestAscent+".json")
	if err := os.Remove(ascentPath); err != nil {
		t.Fatalf("remove %s: %v", ascentPath, err)
	}
	status = ingestStatusCompleted
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if calls != 2 {
		t.Fatalf("after %v the poll ran %d times, want 2", 300*time.Millisecond, calls)
	}
	if len(h.app.jobs) != 1 || h.app.jobs[0].Status != ingestStatusCompleted {
		t.Fatalf("jobs = %+v after completion, want the completed job", h.app.jobs)
	}
	if got := len(h.app.items); got != 2 {
		t.Fatalf("library has %d replays after the completion reload, want 2", got)
	}
	if tt.HasText("取り込み中 1件") {
		t.Error("the indicator still claims a running job after completion")
	}
	// No job is active any more, so further frames stop polling.
	tt.Advance(time.Second)
	tt.Frame()
	if calls != 2 {
		t.Fatalf("polling continued after every job finished (%d calls)", calls)
	}
}

// newPickerTesterRaw builds a tester without opening the picker: the job poll
// loop runs from the library screen too, which is what this test measures.
func newPickerTesterRaw(h *pickerHarness) *ui.Tester {
	w, hh := h.width, h.height
	if w <= 0 {
		w = 1100
	}
	if hh <= 0 {
		hh = 780
	}
	return ui.NewTester(h.app.View, w, hh)
}

// TestJobIndicatorWhileFailed checks a failed job shows the failure indicator
// on the library screen, opens the job tray's list (which acknowledges it), and
// stops nagging once that list has shown the job.
func TestJobIndicatorWhileFailed(t *testing.T) {
	h := newPickerHarness(t)
	h.installJobs(ingest.IngestJob{
		JobID: "vrf_5", Kind: "vrf", Status: ingestStatusFailed,
		Error: "解析に失敗しました", UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	})
	tt := ui.NewTester(h.app.View, 1100, 780)
	tt.Frame()
	if !tt.HasText("取り込み失敗 1件") {
		t.Fatalf("the failed-job indicator is missing; texts: %q", tt.Texts())
	}
	if err := tt.Click("取り込み失敗 1件"); err != nil {
		t.Fatalf("click the failed-job indicator: %v", err)
	}
	tt.Frame()
	if !h.app.jobsTray.open {
		t.Fatalf("the failed-job indicator did not open the job tray; texts: %q", tt.Texts())
	}
	if !tt.HasText("解析に失敗しました") {
		t.Errorf("the failed job row is missing from the tray; texts: %q", tt.Texts())
	}
	// Seeing the list acknowledges the failure; the import tab's list still
	// shows it and still acknowledges too.
	if err := tt.Click("取り込み画面へ"); err != nil {
		t.Fatalf("click 取り込み画面へ: %v", err)
	}
	tt.Frame()
	if !h.app.picker.open || h.app.picker.tab != pickerTabImport {
		t.Fatalf("the failure list opened open=%v tab=%d, want the import tab",
			h.app.picker.open, h.app.picker.tab)
	}
	if !tt.HasText("解析に失敗しました") {
		t.Errorf("the failed job row is missing; texts: %q", tt.Texts())
	}
	if err := tt.Click("閉じる"); err != nil {
		t.Fatalf("click 閉じる: %v", err)
	}
	tt.Frame()
	if tt.HasText("取り込み失敗 1件") {
		t.Error("the failure indicator still shows after the job list showed the failure")
	}
}

// TestVRFDialogErrorShowsMessage checks a native dialog failure is reported in
// Japanese inside the .vrf / JSON section instead of being swallowed.
func TestVRFDialogErrorShowsMessage(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1400
	h.dialogErr = errors.New("ダイアログを開けませんでした")
	tt := h.openPicker("取り込み")
	if err := tt.Click(".vrf ファイルを選択…"); err != nil {
		t.Fatalf("click .vrf ファイルを選択…: %v", err)
	}
	tt.Frame()
	if !tt.HasText(".vrf ファイルの選択に失敗しました") {
		t.Fatalf("the dialog error is not visible; texts: %q", tt.Texts())
	}
	if len(h.app.jobs) != 0 {
		t.Fatalf("a failed dialog queued jobs: %+v", h.app.jobs)
	}
}

// TestPickerFormattingHelpers covers the pure formatting and lookup helpers the
// picker rows and tests above rely on.
func TestPickerFormattingHelpers(t *testing.T) {
	if got := formatBytes(1024); got != "1 KB" {
		t.Errorf("formatBytes(1024) = %q, want 1 KB", got)
	}
	if got := formatBytes(1_500_000); got != "1.4 MB" {
		t.Errorf("formatBytes(1500000) = %q, want 1.4 MB", got)
	}
	if got := formatBytes(0); got != "1 KB" {
		t.Errorf("formatBytes(0) = %q, want 1 KB", got)
	}
	if got := pickerDuration(0); got != "--:--" {
		t.Errorf("pickerDuration(0) = %q, want --:--", got)
	}
	if got := pickerDuration(90_000); got != "1:30" {
		t.Errorf("pickerDuration(90000) = %q, want 1:30", got)
	}
	if got := formatUpdatedAt(0); got != "—" {
		t.Errorf("formatUpdatedAt(0) = %q, want —", got)
	}
	checks := []struct{ got, want string }{
		{vrfSourceLabel("demos"), "Demos"},
		{vrfSourceLabel("vlrr"), "vlrr"},
		{vrfSourceLabel("upload"), "Upload"},
		{jobKindLabel("v2t"), "VLR / VOD"},
		{jobKindLabel("vrf"), ".VRF"},
		{jobStatusLabel(ingestStatusQueued), "待機中"},
		{jobStatusLabel(ingestStatusRunning), "実行中"},
		{jobStatusLabel(ingestStatusCompleted), "完了"},
		{jobStatusLabel(ingestStatusFailed), "失敗"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("label = %q, want %q", c.got, c.want)
		}
	}
	if got := jobProgressPct(0.356); got != 36 {
		t.Errorf("jobProgressPct(0.356) = %d, want 36", got)
	}
	if got := jobProgressPct(2); got != 100 {
		t.Errorf("jobProgressPct(2) = %d, want 100", got)
	}
	if got := jobDisplayTitle(ingest.IngestJob{JobID: "job_1"}); got != "job_1" {
		t.Errorf("jobDisplayTitle without a title = %q, want the id", got)
	}
	if got := jobDisplayTitle(ingest.IngestJob{JobID: "job_1", Title: "Lotus"}); got != "Lotus" {
		t.Errorf("jobDisplayTitle = %q, want Lotus", got)
	}
	if jobActionable(ingest.IngestJob{Status: ingestStatusCompleted}) {
		t.Error("a completed job without a replay id is actionable")
	}
	if !jobActionable(ingest.IngestJob{Status: ingestStatusCompleted, ReplayID: "x"}) {
		t.Error("a completed job with a replay id is not actionable")
	}
	if got := jobDetail(ingest.IngestJob{Status: ingestStatusRunning}); got != "処理中..." {
		t.Errorf("jobDetail(running) = %q", got)
	}
}

// TestPickerPollDue covers the throttle predicate on its own.
func TestPickerPollDue(t *testing.T) {
	now := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		last   time.Time
		busy   bool
		active bool
		want   bool
	}{
		{"first poll with active jobs", time.Time{}, false, true, true},
		{"too soon", now.Add(-jobPollInterval / 2), false, true, false},
		{"due", now.Add(-jobPollInterval), false, true, true},
		{"busy", time.Time{}, true, true, false},
		{"no active jobs", time.Time{}, false, false, false},
	}
	for _, c := range cases {
		if got := jobPollDue(now, c.last, c.busy, c.active); got != c.want {
			t.Errorf("%s: jobPollDue = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestPickerListHelpers covers filtering, ordering and counting on plain
// summaries, independent of the App.
func TestPickerListHelpers(t *testing.T) {
	items := []library.ReplaySummary{
		{ID: "a", Source: library.SourceV2T, Title: "Lotus · 01/03", MapName: "Lotus",
			RoundCount: 12, DurationMs: 90_000, ModifiedMs: 300, PlayersLabel: "Munchkin"},
		{ID: "b", Source: library.SourceVLRR, Title: "Ascent · 01/02", MapName: "Ascent",
			RoundCount: 8, DurationMs: 80_000, ModifiedMs: 200},
		{ID: "c", Source: library.SourceImported, Title: "決勝", CustomTitle: "決勝",
			MapName: "Haven", RoundCount: 20, DurationMs: 70_000, ModifiedMs: 100},
	}
	all, v2t, vlrr, imported := pickerSourceCounts(items)
	if all != 3 || v2t != 1 || vlrr != 1 || imported != 1 {
		t.Errorf("counts = %d/%d/%d/%d, want 3/1/1/1", all, v2t, vlrr, imported)
	}
	if got := filterPickerReplays(items, "LOTUS", ""); len(got) != 1 || got[0].ID != "a" {
		t.Errorf("query LOTUS matched %v", got)
	}
	if got := filterPickerReplays(items, "munchkin", ""); len(got) != 1 || got[0].ID != "a" {
		t.Errorf("players query matched %v", got)
	}
	if got := filterPickerReplays(items, "", library.SourceVLRR); len(got) != 1 || got[0].ID != "b" {
		t.Errorf("vlrr filter matched %v", got)
	}
	order := func(field pickerSortField, desc bool) []string {
		var ids []string
		for _, item := range sortPickerReplays(items, field, desc) {
			ids = append(ids, item.ID)
		}
		return ids
	}
	if got := strings.Join(order(pickerSortFieldUpdated, true), ","); got != "a,b,c" {
		t.Errorf("updated desc = %s", got)
	}
	if got := strings.Join(order(pickerSortFieldUpdated, false), ","); got != "c,b,a" {
		t.Errorf("updated asc = %s", got)
	}
	if got := strings.Join(order(pickerSortFieldTitle, false), ","); got != "b,a,c" {
		t.Errorf("title asc = %s", got)
	}
	if got := strings.Join(order(pickerSortFieldTitle, true), ","); got != "c,a,b" {
		t.Errorf("title desc = %s", got)
	}
	if got := strings.Join(order(pickerSortFieldMap, false), ","); got != "b,c,a" {
		t.Errorf("map asc = %s", got)
	}
	if got := strings.Join(order(pickerSortFieldRounds, true), ","); got != "c,a,b" {
		t.Errorf("rounds desc = %s", got)
	}
	if got := strings.Join(order(pickerSortFieldRounds, false), ","); got != "b,a,c" {
		t.Errorf("rounds asc = %s", got)
	}
	// The generated title starts with the map, so the meta line does not repeat
	// it; a custom title does not, so the map stays.
	if got := pickerMetaLine(items[0]); strings.HasPrefix(got, "Lotus") {
		t.Errorf("generated-title meta repeats the map: %q", got)
	}
	if got := pickerMetaLine(items[2]); !strings.HasPrefix(got, "Haven") {
		t.Errorf("custom-title meta hides the map: %q", got)
	}
	for _, want := range []string{"12R", "1:30", "Munchkin"} {
		if !strings.Contains(pickerMetaLine(items[0]), want) {
			t.Errorf("meta line %q lacks %q", pickerMetaLine(items[0]), want)
		}
	}
}

// TestPickerVLRHelpers covers the VLR.gg result helpers: the VOD URL fallback,
// the map slug, the job title and the roster line.
func TestPickerVLRHelpers(t *testing.T) {
	result := &ingest.VLRInspectResult{
		TeamA: "Alpha", TeamB: "Beta",
		AllVodURL: []string{"https://youtu.be/all"},
		Maps: []ingest.VLRMapInfo{
			{MapSlug: "Lotus", MapName: "Lotus", VodURLs: []string{"https://youtu.be/lotus"}},
			{MapSlug: "", MapName: "Haven"},
		},
	}
	if got := pickerVodURLs(result, 0); len(got) != 1 || got[0] != "https://youtu.be/lotus" {
		t.Errorf("map VOD URLs = %v", got)
	}
	if got := pickerVodURLs(result, 1); len(got) != 1 || got[0] != "https://youtu.be/all" {
		t.Errorf("VOD URL fallback = %v, want the match-wide URL", got)
	}
	if got := pickerMapSlug(result.Maps[0]); got != "lotus" {
		t.Errorf("map slug = %q, want lotus", got)
	}
	if got := pickerMapSlug(result.Maps[1]); got != "haven" {
		t.Errorf("map slug without a slug = %q, want haven", got)
	}
	if got := pickerVLRTitle(result, result.Maps[0]); got != "Alpha vs Beta — Lotus" {
		t.Errorf("VLR job title = %q", got)
	}
	withPlayers := ingest.VLRMapInfo{Players: []ingest.VLRPlayerInfo{
		{Name: "A", Agent: "Jett"}, {Name: "B", Agent: "Omen"},
		{Name: "C", Agent: "Sova"}, {Name: "D", Agent: "Raze"},
		{Name: "E", Agent: "Killjoy"}, {Name: "F", Agent: "Viper"},
		{Name: "G", Agent: "Cypher"},
	}}
	line := pickerVLRPlayers(withPlayers)
	if !strings.HasPrefix(line, "選手: A(Jett)") || !strings.HasSuffix(line, "...") {
		t.Errorf("roster line = %q, want six players and an ellipsis", line)
	}
	if got := pickerVLRPlayers(ingest.VLRMapInfo{}); got != "" {
		t.Errorf("empty roster line = %q, want empty", got)
	}
	if got := fmt.Sprint(pickerMapCardLabel(ingest.VLRMapInfo{MapName: "Haven", ScoreA: 13, ScoreB: 7, Supported: true})); got != "Haven 13-7 ✔" {
		t.Errorf("map card label = %q", got)
	}
}

// ---- local .vrf list (PICK-22) ---------------------------------------------

// vrfTestItem builds one discovered .vrf with the fields the list pipeline
// reads, keeping the fixtures below short.
func vrfTestItem(key, filename, source string, size, modified int64) ingest.LocalVRFItem {
	return ingest.LocalVRFItem{
		VRFKey: key, Filename: filename, Source: source,
		SizeBytes: size, ModifiedMs: modified,
	}
}

// vrfTestKeys joins rows' VRFKeys, for order assertions.
func vrfTestKeys(items []vrfListItem) string {
	keys := make([]string, len(items))
	for i := range items {
		keys[i] = items[i].VRFKey
	}
	return strings.Join(keys, ",")
}

// vrfTestFilenames joins rows' filenames, for order and filter assertions.
func vrfTestFilenames(items []vrfListItem) string {
	names := make([]string, len(items))
	for i := range items {
		names[i] = items[i].Filename
	}
	return strings.Join(names, ",")
}

// TestVRFDedupeMergesSameFile covers the merge key, the merged provenance, the
// cached-copy adoption and the separation of same-name files of different
// sizes, as replayList.ts's dedupeVrfs.
func TestVRFDedupeMergesSameFile(t *testing.T) {
	raw := []ingest.LocalVRFItem{
		vrfTestItem("demos-1", "match.vrf", "demos", 100, 300),
		{VRFKey: "vlrr-1", Filename: "match.vrf", Source: "vlrr", SizeBytes: 100,
			ModifiedMs: 200, Cached: true, ReplayID: "replay-1"},
		vrfTestItem("upload-1", "match.vrf", "upload", 100, 100),
		vrfTestItem("vlrr-2", "other.vrf", "vlrr", 100, 50),
		vrfTestItem("demos-2", "same-name.vrf", "demos", 10, 0),
		vrfTestItem("demos-3", "same-name.vrf", "demos", 11, 0),
	}
	rows := dedupeVrfs(raw)
	if len(rows) != 4 {
		t.Fatalf("dedupe of %d rows produced %d rows, want 4: %v",
			len(raw), len(rows), vrfTestFilenames(rows))
	}
	merged := rows[0]
	if merged.Filename != "match.vrf" || merged.SizeBytes != 100 {
		t.Errorf("merged row = %s/%d, want match.vrf/100", merged.Filename, merged.SizeBytes)
	}
	if merged.Merged != 2 {
		t.Errorf("merged row counts %d duplicates, want 2", merged.Merged)
	}
	if got := strings.Join(merged.Sources, ","); got != "demos,vlrr,upload" {
		t.Errorf("merged sources = %q, want demos,vlrr,upload (first-seen order)", got)
	}
	if got := vrfSourceLabels(merged.Sources); got != "Demos + vlrr + Upload" {
		t.Errorf("merged source label = %q, want Demos + vlrr + Upload", got)
	}
	// The already-parsed copy wins the representative keys, so 開く resolves
	// the replay that really exists, while the representative's own date stays.
	if !merged.Cached || merged.ReplayID != "replay-1" || merged.VRFKey != "vlrr-1" {
		t.Errorf("merged row did not adopt the cached copy: %+v", merged.LocalVRFItem)
	}
	if merged.ModifiedMs != 300 {
		t.Errorf("merged row modified = %d, want the first-seen 300", merged.ModifiedMs)
	}
	// Same filename, different size: two physical files, never merged.
	if rows[2].Filename != "same-name.vrf" || rows[2].SizeBytes != 10 ||
		rows[3].Filename != "same-name.vrf" || rows[3].SizeBytes != 11 {
		t.Errorf("same-name different-size rows = %v", vrfTestFilenames(rows))
	}
	if len(rows[2].Sources) != 1 || rows[2].Merged != 0 {
		t.Errorf("an unmerged row carries merged provenance: %+v", rows[2])
	}
	// A cached representative is not replaced by a later unparsed duplicate.
	kept := dedupeVrfs([]ingest.LocalVRFItem{
		{VRFKey: "cached", Filename: "x.vrf", Source: "vlrr", SizeBytes: 1,
			ModifiedMs: 2, Cached: true, ReplayID: "r"},
		vrfTestItem("later", "x.vrf", "demos", 1, 3),
	})
	if len(kept) != 1 || !kept[0].Cached || kept[0].ReplayID != "r" || kept[0].VRFKey != "cached" {
		t.Errorf("cached representative was replaced: %+v", kept)
	}
	if got := dedupeVrfs(nil); len(got) != 0 {
		t.Errorf("dedupe of nothing = %v, want no rows", got)
	}
}

// TestVRFFilterMatchesFilenameSourceReplayID checks the search covers the
// filename, the source ids and labels, the already-parsed replay id, and the
// trimmed case-insensitive query, as replayList.ts's filterVrfs does plus the
// replay id the native list exposes.
func TestVRFFilterMatchesFilenameSourceReplayID(t *testing.T) {
	raw := []ingest.LocalVRFItem{
		vrfTestItem("k1", "alpha-2025.vrf", "demos", 1, 10),
		{VRFKey: "k2", Filename: "beta.vrf", Source: "vlrr", SizeBytes: 2, ModifiedMs: 20,
			ReplayID: "replay-xyz"},
		vrfTestItem("k3", "gamma.vrf", "upload", 3, 30),
	}
	rows := dedupeVrfs(raw)
	cases := []struct{ name, query, want string }{
		{"filename, case-insensitive", "ALPHA", "alpha-2025.vrf"},
		{"source id", "vlrr", "beta.vrf"},
		{"source label", "Upload", "gamma.vrf"},
		{"replay id", "REPLAY-xyz", "beta.vrf"},
		{"trimmed", "  beta  ", "beta.vrf"},
		{"no match", "zzz-nothing", ""},
	}
	for _, tc := range cases {
		if got := vrfTestFilenames(filterVrfs(rows, tc.query)); got != tc.want {
			t.Errorf("%s: filter %q = %q, want %q", tc.name, tc.query, got, tc.want)
		}
	}
	if got := len(filterVrfs(rows, "   ")); got != len(rows) {
		t.Errorf("blank query kept %d rows, want all %d", got, len(rows))
	}
	// The result is a copy: filtering never reorders or mutates the input.
	copied := filterVrfs(rows, "")
	copied[0].Filename = "mutated"
	if rows[0].Filename != "alpha-2025.vrf" {
		t.Errorf("filterVrfs returned an alias of its input: %q", rows[0].Filename)
	}
}

// TestVRFSortKeysAndTieBreaks covers the two sort keys and both directions with
// their tie-breaks: equal timestamps order by filename, equal filenames order by
// source then size (name), and fully equal rows keep their input order (F-24:
// a select plus a direction toggle, not two buttons per key).
func TestVRFSortKeysAndTieBreaks(t *testing.T) {
	rows := []vrfListItem{
		{LocalVRFItem: vrfTestItem("a", "file-b.vrf", "upload", 10, 200)},
		{LocalVRFItem: vrfTestItem("b", "file-a.vrf", "upload", 20, 200)},
		{LocalVRFItem: vrfTestItem("c", "file-c.vrf", "upload", 30, 100)},
		{LocalVRFItem: vrfTestItem("d", "file-d.vrf", "upload", 40, 300)},
	}
	cases := []struct {
		name  string
		field vrfSortField
		desc  bool
		want  string
	}{
		{"newest first", vrfSortFieldUpdated, true, "d,b,a,c"},
		{"oldest first", vrfSortFieldUpdated, false, "c,b,a,d"},
		{"name ascending", vrfSortFieldName, false, "b,a,c,d"},
		{"name descending", vrfSortFieldName, true, "d,c,a,b"},
	}
	for _, tc := range cases {
		if got := vrfTestKeys(sortVrfs(rows, tc.field, tc.desc)); got != tc.want {
			t.Errorf("%s: order = %q, want %q", tc.name, got, tc.want)
		}
	}
	if rows[0].VRFKey != "a" || rows[1].VRFKey != "b" {
		t.Errorf("sortVrfs reordered its input: %v", vrfTestKeys(rows))
	}

	// The name key tie-breaks on source, then size, as replayList.ts compares
	// filename || source || sizeBytes.
	tied := []vrfListItem{
		{LocalVRFItem: vrfTestItem("e", "dup.vrf", "demos", 20, 1)},
		{LocalVRFItem: vrfTestItem("f", "dup.vrf", "vlrr", 10, 2)},
		{LocalVRFItem: vrfTestItem("g", "dup.vrf", "demos", 10, 3)},
	}
	if got := vrfTestKeys(sortVrfs(tied, vrfSortFieldName, false)); got != "g,e,f" {
		t.Errorf("name tie-break order = %q, want g,e,f (demos before vlrr, smaller first)", got)
	}

	// Full ties keep the input order, so rows never shuffle between frames.
	first := vrfListItem{LocalVRFItem: vrfTestItem("h", "tie.vrf", "demos", 100, 500)}
	second := vrfListItem{LocalVRFItem: vrfTestItem("i", "tie.vrf", "demos", 100, 500)}
	for _, key := range []struct {
		field vrfSortField
		desc  bool
	}{{vrfSortFieldUpdated, true}, {vrfSortFieldUpdated, false},
		{vrfSortFieldName, false}, {vrfSortFieldName, true}} {
		if got := vrfTestKeys(sortVrfs([]vrfListItem{first, second}, key.field, key.desc)); got != "h,i" {
			t.Errorf("sort %+v reordered equal rows: %q, want h,i", key, got)
		}
		if got := vrfTestKeys(sortVrfs([]vrfListItem{second, first}, key.field, key.desc)); got != "i,h" {
			t.Errorf("sort %+v reordered equal rows: %q, want i,h", key, got)
		}
	}
}

// TestVRFCollapseYieldsToSearch checks the 20-row page, that すべて表示 lifts
// it, and that an active search always shows every match, as
// replayList.ts's collapseVrfs.
func TestVRFCollapseYieldsToSearch(t *testing.T) {
	items := make([]vrfListItem, 25)
	for i := range items {
		items[i] = vrfListItem{
			LocalVRFItem: vrfTestItem(fmt.Sprintf("k%02d", i), fmt.Sprintf("file-%02d.vrf", i+1), "demos", 1, int64(i)),
		}
	}
	collapsed := collapseVrfs(items, false, false)
	if len(collapsed) != pickerVRFPageSize {
		t.Fatalf("collapsed list has %d rows, want %d", len(collapsed), pickerVRFPageSize)
	}
	if collapsed[0].Filename != "file-01.vrf" || collapsed[len(collapsed)-1].Filename != "file-20.vrf" {
		t.Errorf("collapsed rows = %q", vrfTestFilenames(collapsed))
	}
	if got := len(collapseVrfs(items, true, false)); got != len(items) {
		t.Errorf("expanded list has %d rows, want %d", got, len(items))
	}
	if got := len(collapseVrfs(items, false, true)); got != len(items) {
		t.Errorf("searched list has %d rows, want every match (%d)", got, len(items))
	}
	short := items[:pickerVRFPageSize]
	if got := len(collapseVrfs(short, false, false)); got != pickerVRFPageSize {
		t.Errorf("a full but not overflowing page shrank to %d rows", got)
	}
	// A copy comes back, so toggling the page never aliases the scan result.
	copied := collapseVrfs(items[:2], true, false)
	copied[0].Filename = "mutated"
	if items[0].Filename != "file-01.vrf" {
		t.Errorf("collapseVrfs returned an alias of its input: %q", items[0].Filename)
	}
}

// TestVRFSourceLabelsAndModifiedDate covers the merged source label and the
// local modified-date format the rows show.
func TestVRFSourceLabelsAndModifiedDate(t *testing.T) {
	labels := []struct {
		sources []string
		want    string
	}{
		{nil, "Upload"},
		{[]string{"demos"}, "Demos"},
		{[]string{"vlrr"}, "vlrr"},
		{[]string{"upload"}, "Upload"},
		{[]string{"demos", "vlrr"}, "Demos + vlrr"},
		{[]string{"demos", "vlrr", "upload"}, "Demos + vlrr + Upload"},
		{[]string{"weird"}, "weird"},
	}
	for _, c := range labels {
		if got := vrfSourceLabels(c.sources); got != c.want {
			t.Errorf("vrfSourceLabels(%v) = %q, want %q", c.sources, got, c.want)
		}
	}
	dates := []struct {
		ms   int64
		want string
	}{
		{time.Date(2025, 1, 3, 12, 5, 0, 0, time.Local).UnixMilli(), "01/03 12:05"},
		{time.Date(2025, 12, 31, 23, 59, 0, 0, time.Local).UnixMilli(), "12/31 23:59"},
		{0, "—"},
		{-1, "—"},
	}
	for _, c := range dates {
		if got := formatUpdatedAt(c.ms); got != c.want {
			t.Errorf("formatUpdatedAt(%d) = %q, want %q", c.ms, got, c.want)
		}
	}
}

// TestLocalVRFListMergesAndOpensCached checks the rendered local .vrf list:
// duplicates across sources fold into one row with the merged label and the
// 重複N件を統合 indicators, the modified date shows, and a merged row whose
// duplicate is cached opens that replay without parsing anything.
func TestLocalVRFListMergesAndOpensCached(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1400
	modified := time.Date(2025, 1, 3, 12, 5, 0, 0, time.Local).UnixMilli()
	h.app.api.listVRFs = func() ([]ingest.LocalVRFItem, error) {
		return []ingest.LocalVRFItem{
			vrfTestItem("demos-k", "alpha.vrf", "demos", 100, modified),
			{VRFKey: "vlrr-k", Filename: "alpha.vrf", Source: "vlrr", SizeBytes: 100,
				ModifiedMs: modified, Cached: true, ReplayID: pickerTestHaven},
			vrfTestItem("upload-k", "beta.vrf", "upload", 2048, 0),
		}, nil
	}
	var started []string
	h.app.api.startVRF = func(key string) (*ingest.IngestJob, error) {
		started = append(started, key)
		return queuedJob("vrf_merge", "vrf"), nil
	}
	tt := h.openPicker("取り込み")
	tt.Frame() // apply the local .vrf scan result

	for _, want := range []string{
		"ローカル自動検出 .vrf (2件)・重複1件を統合",
		"Demos + vlrr", "重複1件を統合", "解析済み", "01/03 12:05",
		"alpha.vrf", "beta.vrf", "—",
	} {
		if !tt.HasText(want) {
			t.Errorf("the merged local .vrf list does not show %q; texts: %q", want, tt.Texts())
		}
	}
	// Two physical files, so two rows; the duplicate is not a second row.
	rows := dedupeVrfs(h.app.picker.vrfs)
	if len(rows) != 2 {
		t.Fatalf("local .vrf list holds %d rows, want 2", len(rows))
	}
	if count := countText(tt, "alpha.vrf"); count != 1 {
		t.Errorf("alpha.vrf is rendered %d times, want one merged row", count)
	}
	maybeCapturePicker(t, "picker-import-vrf-merged.png", tt.Image())

	// The cached duplicate's key was adopted: 開く opens the parsed replay and
	// no parse job is started.
	if err := tt.Click("開く"); err != nil {
		t.Fatalf("click the merged row's 開く: %v", err)
	}
	tt.Frame()
	if h.app.rep == nil || h.app.rep.id != pickerTestHaven {
		t.Fatalf("replay = %+v after the merged row's 開く, want %q", h.app.rep, pickerTestHaven)
	}
	if len(started) != 0 {
		t.Fatalf("opening the cached merged row parsed %v", started)
	}
	if h.app.picker.open {
		t.Error("the picker stayed open after opening the cached merged row")
	}
}

// TestLocalVRFParseMergedRowOnce checks clicking 解析 on a merged row starts
// exactly one parse job — not one per duplicate the scanner reported — and the
// job shows up in the list.
func TestLocalVRFParseMergedRowOnce(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1400
	h.app.api.listVRFs = func() ([]ingest.LocalVRFItem, error) {
		return []ingest.LocalVRFItem{
			vrfTestItem("demos-k", "alpha.vrf", "demos", 100, 10),
			vrfTestItem("vlrr-k", "alpha.vrf", "vlrr", 100, 20),
		}, nil
	}
	var started []string
	h.app.api.startVRF = func(key string) (*ingest.IngestJob, error) {
		started = append(started, key)
		return queuedJob("vrf_once", "vrf"), nil
	}
	tt := h.openPicker("取り込み")
	tt.Frame()
	if count := countText(tt, "alpha.vrf"); count != 1 {
		t.Fatalf("the duplicate file is rendered %d times, want one row", count)
	}
	if !tt.HasText("Demos + vlrr") {
		t.Errorf("the merged source label is missing; texts: %q", tt.Texts())
	}
	if err := tt.Click("解析"); err != nil {
		t.Fatalf("click 解析 on the merged row: %v", err)
	}
	tt.Frame()
	if len(started) != 1 || started[0] != "demos-k" {
		t.Fatalf("StartLocalVRF called with %v, want one call for the first-seen key demos-k", started)
	}
	if len(h.app.jobs) != 1 || h.app.jobs[0].JobID != "vrf_once" {
		t.Fatalf("jobs = %+v, want the one merged-row parse job", h.app.jobs)
	}
	if !tt.HasText(".vrf の解析を開始しました") {
		t.Errorf("the parse notice is missing; texts: %q", tt.Texts())
	}
}

// TestLocalVRFSearchSortAndCollapse walks the rendered list tools: the default
// newest-first order, the 20-row collapse with its すべて表示 footer, a search
// that overrides the collapse and hides the footer, the one sort select plus its
// direction toggle (F-24), and the tools surviving close/reopen.
func TestLocalVRFSearchSortAndCollapse(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1600
	h.app.api.listVRFs = func() ([]ingest.LocalVRFItem, error) {
		items := make([]ingest.LocalVRFItem, 25)
		for i := range items {
			items[i] = vrfTestItem(
				fmt.Sprintf("k%02d", i),
				fmt.Sprintf("file-%02d.vrf", i+1),
				"demos", int64(100+i), int64(1000-i), // file-01 is the newest
			)
		}
		return items, nil
	}
	tt := h.openPicker("取り込み")
	tt.Frame()
	if h.app.picker.vrfSortField != vrfSortFieldUpdated || !h.app.picker.vrfSortDesc {
		t.Fatalf("default local .vrf sort = %d/%v, want updated descending",
			h.app.picker.vrfSortField, h.app.picker.vrfSortDesc)
	}
	for _, want := range []string{"並び順", "ローカル .vrf を検索",
		"すべて表示 (25件)", "file-01.vrf", "file-20.vrf"} {
		if !tt.HasText(want) {
			t.Errorf("the local .vrf tools/list do not show %q; texts: %q", want, tt.Texts())
		}
	}
	// One select and one direction toggle, not three buttons for two keys.
	if _, ok := tt.Access("昇順/降順を切り替え"); !ok {
		t.Errorf("the local .vrf sort has no direction toggle; access: %+v", tt.AccessAll())
	}
	for _, gone := range []string{"更新が新しい順", "更新が古い順", "名前順"} {
		if tt.HasText(gone) {
			t.Errorf("the local .vrf sort still paints the deleted button %q", gone)
		}
	}
	for _, hidden := range []string{"file-21.vrf", "file-25.vrf"} {
		if tt.HasText(hidden) {
			t.Errorf("the collapsed list shows %q (row 21+); want only 20 rows", hidden)
		}
	}

	// Searching overrides the collapse and hides the footer: every match shows.
	info, ok := tt.Access("ローカル .vrf を検索")
	if !ok {
		t.Fatalf("the local .vrf search field is not in the accessibility tree: %+v", tt.AccessAll())
	}
	tt.ClickAt(info.Bounds.X+info.Bounds.W*0.6, info.Bounds.Y+info.Bounds.H/2)
	tt.Type("file-25")
	tt.Frame()
	if h.app.picker.vrfQuery != "file-25" {
		t.Fatalf("search field holds %q, want file-25", h.app.picker.vrfQuery)
	}
	if !tt.HasText("1 件一致") || !tt.HasText("file-25.vrf") {
		t.Errorf("the search does not show the hidden match; texts: %q", tt.Texts())
	}
	if tt.HasText("file-01.vrf") {
		t.Errorf("a non-matching row survived the search; texts: %q", tt.Texts())
	}
	if _, ok := tt.Find("すべて表示 (25件)"); ok {
		t.Error("the collapse footer is still offered while a search is active")
	}

	// Clearing the search brings the page back; すべて表示 then shows all 25.
	h.app.picker.vrfQuery = ""
	tt.Frame()
	if err := tt.Click("すべて表示 (25件)"); err != nil {
		t.Fatalf("click すべて表示: %v", err)
	}
	tt.Frame()
	if !h.app.picker.vrfExpanded || !tt.HasText("file-25.vrf") {
		t.Errorf("すべて表示 did not expand the list (expanded=%v); texts: %q",
			h.app.picker.vrfExpanded, tt.Texts())
	}
	if err := tt.Click("先頭20件に戻す"); err != nil {
		t.Fatalf("click 先頭20件に戻す: %v", err)
	}
	tt.Frame()
	if h.app.picker.vrfExpanded || tt.HasText("file-25.vrf") {
		t.Errorf("先頭20件に戻す did not collapse the list (expanded=%v)", h.app.picker.vrfExpanded)
	}

	// Flipping the direction to ascending puts the oldest file (file-25) first.
	if err := tt.Click("昇順/降順を切り替え"); err != nil {
		t.Fatalf("click the .vrf direction toggle: %v", err)
	}
	tt.Frame()
	if h.app.picker.vrfSortField != vrfSortFieldUpdated || h.app.picker.vrfSortDesc {
		t.Errorf("direction toggle left %d/%v, want updated ascending",
			h.app.picker.vrfSortField, h.app.picker.vrfSortDesc)
	}
	if !tt.HasText("file-25.vrf") || tt.HasText("file-01.vrf") {
		t.Errorf("oldest-first order is wrong; texts: %q", tt.Texts())
	}
	// The select's 名前 key with ascending direction puts file-01 first.
	h.app.picker.vrfSortField = vrfSortFieldName
	h.app.picker.vrfSortDesc = false
	tt.Frame()
	if !tt.HasText("file-01.vrf") || tt.HasText("file-25.vrf") {
		t.Errorf("name sort is wrong; texts: %q", tt.Texts())
	}
	// Back to the default key and direction.
	h.app.picker.vrfSortField = vrfSortFieldUpdated
	h.app.picker.vrfSortDesc = true
	tt.Frame()

	// The search and the sort survive closing and reopening the dialog.
	h.app.picker.vrfQuery = "file-07"
	h.app.picker.vrfSortField = vrfSortFieldName
	tt.Frame()
	if err := tt.Click("閉じる"); err != nil {
		t.Fatalf("close the picker: %v", err)
	}
	tt.Frame()
	if h.app.picker.open {
		t.Fatal("閉じる did not close the picker")
	}
	tt = h.openPicker("取り込み")
	if h.app.picker.vrfQuery != "file-07" || h.app.picker.vrfSortField != vrfSortFieldName {
		t.Fatalf("local .vrf tools after reopening: query %q, sort %d",
			h.app.picker.vrfQuery, h.app.picker.vrfSortField)
	}
	if info, ok := tt.Access("ローカル .vrf を検索"); !ok || info.Value != "file-07" {
		t.Errorf("reopened search field = %+v (found %v), want file-07", info, ok)
	}
}

func TestPickerVLRAutoEstimatesBroadcastArchiveRange(t *testing.T) {
	h := newPickerHarness(t)
	a := h.app
	a.api.inspectVLR = func(url string) (*ingest.VLRInspectResult, error) {
		return &ingest.VLRInspectResult{
			URL:   url,
			TeamA: "DFM",
			TeamB: "FL",
			Maps: []ingest.VLRMapInfo{
				{
					MapIndex: 0, MapSlug: "ascent", MapName: "Ascent",
					ScoreA: 13, ScoreB: 9, Supported: true,
					VodURLs: []string{"https://www.youtube.com/watch?v=0xw0Jb5pZP4&t=5120s"},
				},
				{
					MapIndex: 1, MapSlug: "lotus", MapName: "Lotus",
					ScoreA: 13, ScoreB: 11, Supported: true,
					VodURLs: []string{"https://www.youtube.com/watch?v=0xw0Jb5pZP4&t=8900s"},
				},
			},
		}, nil
	}
	var gotReq ingest.StartVODJobRequest
	a.api.startVOD = func(req ingest.StartVODJobRequest) (*ingest.IngestJob, error) {
		gotReq = req
		return queuedJob("job-range-1", ingest.KindVOD), nil
	}

	a.picker.vlrURL = "https://www.vlr.gg/999999/dfm-vs-fl"
	tt := h.openPicker("取り込み")
	if err := tt.Click("検査"); err != nil {
		t.Fatalf("click 検査: %v", err)
	}
	tt.Frame()

	if a.picker.vlrStartTime != "1:24:50" || a.picker.vlrEndTime != "2:28:20" {
		t.Fatalf("prefilled range = %q .. %q, want 1:24:50 .. 2:28:20", a.picker.vlrStartTime, a.picker.vlrEndTime)
	}
	if err := tt.Click("選択マップを抽出開始"); err != nil {
		t.Fatalf("click extract: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if gotReq.StartSec != 5090 || gotReq.EndSec != 8900 {
		t.Fatalf("StartVODJobRequest range = (%v, %v), want (5090, 8900)", gotReq.StartSec, gotReq.EndSec)
	}
}
