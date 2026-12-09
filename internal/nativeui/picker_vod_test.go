package nativeui

// Tests for the 取り込み tab's local VOD analysis form (picker_vod.go): the
// submit path reaching StartVODJob, the inline validation that keeps a bad form
// from submitting, the progress/stage/cancel block, and the layout at the
// shipped 960×600 floor.
//
// The pipeline itself never runs: the job operations are pickerAPI function
// fields, replaced here with deterministic fakes, and background work runs
// synchronously (runBackground is set by newPickerHarness).

import (
	"errors"
	"math"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/vod"
)

// vodAnalyzeTestURL is the VOD URL the form tests type in.
const vodAnalyzeTestURL = "https://www.youtube.com/watch?v=abc123"

// vodControlRect returns the laid-out bounds of a form control, by accessible
// name (inputs, buttons) and then by exact text (section titles, hints).
func vodControlRect(tt *ui.Tester, name string) (ui.Rect, bool) {
	if info, ok := tt.Access(name); ok {
		return info.Bounds, true
	}
	return tt.Find(name)
}

// TestVODAnalyzeFormStartsJob walks the form: fill the fields, pick a map, submit,
// and check the request reaches StartVODJob, the job lands in ジョブ一覧 with its
// VOD 解析 badge and the app announces it.
func TestVODAnalyzeFormStartsJob(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1600
	maps := h.app.availableMaps()
	if len(maps) == 0 {
		t.Fatal("the app offers no maps to pick from")
	}
	var got ingest.StartVODJobRequest
	calls := 0
	h.app.api.startVOD = func(req ingest.StartVODJobRequest) (*ingest.IngestJob, error) {
		calls++
		got = req
		job := queuedJob("vod_1_abc", ingest.KindVOD)
		job.Title = req.Title
		return job, nil
	}

	tt := h.openPicker("取り込み")
	h.app.picker.vodAnalyzeURL = vodAnalyzeTestURL
	h.app.picker.vodAnalyzeStart = "1:30"
	h.app.picker.vodAnalyzeEnd = "5:00"
	h.app.picker.vodAnalyzeTitle = "決勝 Lotus"
	tt.Frame()

	if err := tt.Click(maps[0].name); err != nil {
		t.Fatalf("click the %q map chip: %v", maps[0].name, err)
	}
	tt.Frame()
	if gotKey := h.app.picker.vodAnalyzeMap; gotKey != maps[0].key {
		t.Fatalf("selected map = %q, want %q", gotKey, maps[0].key)
	}

	if err := tt.Click("解析を開始"); err != nil {
		t.Fatalf("click 解析を開始: %v", err)
	}
	tt.Frame()

	want := ingest.StartVODJobRequest{
		VODURL:   vodAnalyzeTestURL,
		StartSec: 90,
		EndSec:   300,
		FPS:      2, // the form's default
		MapName:  maps[0].name,
		Title:    "決勝 Lotus",
	}
	if calls != 1 {
		t.Fatalf("StartVODJob ran %d times, want 1", calls)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("StartVODJob request = %+v, want %+v", got, want)
	}
	if len(h.app.jobs) != 1 || h.app.jobs[0].JobID != "vod_1_abc" {
		t.Fatalf("jobs = %+v, want the queued VOD job", h.app.jobs)
	}
	if !tt.HasText("VOD 解析") {
		t.Errorf("the job list does not badge the job VOD 解析; texts: %q", tt.Texts())
	}
	if !tt.HasText("VOD 解析を開始しました") {
		t.Errorf("the submit notice is missing; texts: %q", tt.Texts())
	}
	maybeCapturePicker(t, "picker-vod-analyze-submitted.png", tt.Image())
}

// TestVODAnalyzeRequestCarriesTheInspectedVLRRoster pins the fix for the real
// VOD run that stopped at vodanalyze.ErrNoAgents: when a VLR.gg match page has
// been inspected in the same import tab, the roster of the matching map is
// attached to the job request so the pipeline's detector knows the agents.
func TestVODAnalyzeRequestCarriesTheInspectedVLRRoster(t *testing.T) {
	h := newPickerHarness(t)
	maps := h.app.availableMaps()
	if len(maps) == 0 {
		t.Fatal("the app offers no maps to pick from")
	}
	roster := []ingest.VLRPlayerInfo{
		{Name: "a1", Team: "A", Agent: "jett"},
		{Name: "b1", Team: "B", Agent: "sova"},
	}
	h.app.picker.vlr = &ingest.VLRInspectResult{
		TeamA: "Alpha", TeamB: "Bravo",
		Maps: []ingest.VLRMapInfo{
			{MapIndex: 1, MapName: "Lotus", Players: []ingest.VLRPlayerInfo{{Name: "x", Agent: "omen"}}},
			{MapIndex: 2, MapName: maps[0].name, Players: roster, TeamAFirstHalfSide: "atk"},
		},
	}
	h.app.picker.vodAnalyzeURL = vodAnalyzeTestURL
	h.app.picker.vodAnalyzeStart = "1:30"
	h.app.picker.vodAnalyzeEnd = "5:00"
	h.app.picker.vodAnalyzeMap = maps[0].key

	req, errMsg := h.app.vodAnalyzeRequest()
	if errMsg != "" {
		t.Fatalf("vodAnalyzeRequest: %s", errMsg)
	}
	if !reflect.DeepEqual(req.Players, roster) {
		t.Fatalf("Players = %+v, want the inspected map's roster %+v", req.Players, roster)
	}
	if req.TeamAFirstHalfSide != "atk" {
		t.Fatalf("TeamAFirstHalfSide = %q, want %q", req.TeamAFirstHalfSide, "atk")
	}

	// Without an inspection there is no roster to attach; the job reports the
	// missing agents instead of the form inventing them.
	h.app.picker.vlr = nil
	req, errMsg = h.app.vodAnalyzeRequest()
	if errMsg != "" {
		t.Fatalf("vodAnalyzeRequest without a VLR inspection: %s", errMsg)
	}
	if req.Players != nil {
		t.Errorf("Players = %+v, want nil without an inspected match", req.Players)
	}
	if req.TeamAFirstHalfSide != "" {
		t.Errorf("TeamAFirstHalfSide = %q, want empty without an inspected match", req.TeamAFirstHalfSide)
	}
}

// TestVODAnalyzeRequestCarriesACompleteFiveVersusFiveRoster pins Stage 1's
// replay.TeamSize: an inspected map's roster reaches the job request as two
// complete teams of five, each player with their own agent slug.
func TestVODAnalyzeRequestCarriesACompleteFiveVersusFiveRoster(t *testing.T) {
	h := newPickerHarness(t)
	maps := h.app.availableMaps()
	if len(maps) == 0 {
		t.Fatal("the app offers no maps to pick from")
	}
	agents := []string{"jett", "omen", "sova", "sage", "raze", "viper", "cypher", "reyna", "neon", "breach"}
	roster := make([]ingest.VLRPlayerInfo, 0, replay.RosterSize)
	for i := 0; i < replay.RosterSize; i++ {
		team := "A"
		if i >= replay.TeamSize {
			team = "B"
		}
		roster = append(roster, ingest.VLRPlayerInfo{
			Name:  "p" + strconv.Itoa(i+1),
			Team:  team,
			Agent: agents[i],
		})
	}
	h.app.picker.vlr = &ingest.VLRInspectResult{
		TeamA: "Alpha", TeamB: "Bravo",
		Maps: []ingest.VLRMapInfo{{
			MapIndex: 1, MapName: maps[0].name,
			Players: roster, TeamAFirstHalfSide: "atk",
		}},
	}
	h.app.picker.vodAnalyzeURL = vodAnalyzeTestURL
	h.app.picker.vodAnalyzeStart = "0"
	h.app.picker.vodAnalyzeEnd = "60"
	h.app.picker.vodAnalyzeMap = maps[0].key

	req, errMsg := h.app.vodAnalyzeRequest()
	if errMsg != "" {
		t.Fatalf("vodAnalyzeRequest: %s", errMsg)
	}
	if len(req.Players) != replay.RosterSize {
		t.Fatalf("Players = %d, want a complete %d-player roster", len(req.Players), replay.RosterSize)
	}
	teams := map[string]int{}
	for i, player := range req.Players {
		teams[player.Team]++
		if player.Name != roster[i].Name || player.Agent != roster[i].Agent {
			t.Errorf("player %d = %+v, want %+v", i, player, roster[i])
		}
	}
	if teams["A"] != replay.TeamSize || teams["B"] != replay.TeamSize {
		t.Errorf("roster teams = %d A / %d B, want %d each", teams["A"], teams["B"], replay.TeamSize)
	}

	resolved, ok := ingest.VLRRosterForMap(h.app.picker.vlr, maps[0].name)
	if !ok {
		t.Fatal("VLRRosterForMap did not resolve the inspected map")
	}
	if len(resolved.TeamA) != replay.TeamSize || len(resolved.TeamB) != replay.TeamSize {
		t.Errorf("resolved roster = %d A / %d B, want %d each",
			len(resolved.TeamA), len(resolved.TeamB), replay.TeamSize)
	}
}

// TestVODAnalyzeRequestFrameBudgetAcrossFPS pins that the form forwards the
// requested rate unchanged at 1, 2 and 5 fps and that the implied frame count is
// exactly duration*fps, so the extraction's vod.MaxFrames budget is the only
// deterministic ceiling.
func TestVODAnalyzeRequestFrameBudgetAcrossFPS(t *testing.T) {
	h := newPickerHarness(t)
	maps := h.app.availableMaps()
	if len(maps) == 0 {
		t.Fatal("the app offers no maps to pick from")
	}
	for _, fps := range []int{1, 2, 5} {
		t.Run(strconv.Itoa(fps)+"fps", func(t *testing.T) {
			// The longest range whose frames still fit the budget at this rate.
			atBudgetSec := vod.MaxFrames / fps
			cases := []struct {
				durationSec int
				wantFrames  int
				fits        bool
			}{
				{atBudgetSec, atBudgetSec * fps, true},
				{atBudgetSec + 1, (atBudgetSec + 1) * fps, false},
			}
			for _, tc := range cases {
				p := &h.app.picker
				p.vodAnalyzeURL = vodAnalyzeTestURL
				p.vodAnalyzeStart = "0"
				p.vodAnalyzeEnd = strconv.Itoa(tc.durationSec)
				p.vodAnalyzeFPS = strconv.Itoa(fps)
				p.vodAnalyzeMap = maps[0].key

				req, errMsg := h.app.vodAnalyzeRequest()
				if errMsg != "" {
					t.Fatalf("%ds: vodAnalyzeRequest: %s", tc.durationSec, errMsg)
				}
				if req.FPS != float64(fps) {
					t.Fatalf("FPS = %g, want the form's %d", req.FPS, fps)
				}
				duration := req.EndSec - req.StartSec
				if duration != float64(tc.durationSec) {
					t.Fatalf("range = %g s, want %d s", duration, tc.durationSec)
				}
				if frames := int(math.Ceil(duration * req.FPS)); frames != tc.wantFrames {
					t.Errorf("%d fps, %d s: frames = %d, want %d", fps, tc.durationSec, frames, tc.wantFrames)
				}
				fits := tc.wantFrames <= vod.MaxFrames
				if fits != tc.fits {
					t.Errorf("%d fps, %d s: fits %d-frame budget = %v, want %v",
						fps, tc.durationSec, vod.MaxFrames, fits, tc.fits)
				}
				// The same form fields always build the same request.
				again, errMsg := h.app.vodAnalyzeRequest()
				if errMsg != "" || !reflect.DeepEqual(req, again) {
					t.Errorf("%d fps, %d s: second request = %+v (%q), want %+v",
						fps, tc.durationSec, again, errMsg, req)
				}
			}
		})
	}
}

// TestVODAnalyzeRequiresMap pins the mandatory map: submitting without one is an
// inline error and never reaches the service.
func TestVODAnalyzeRequiresMap(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1600
	called := false
	h.app.api.startVOD = func(ingest.StartVODJobRequest) (*ingest.IngestJob, error) {
		called = true
		return queuedJob("vod_1_abc", ingest.KindVOD), nil
	}
	tt := h.openPicker("取り込み")
	h.app.picker.vodAnalyzeURL = vodAnalyzeTestURL
	h.app.picker.vodAnalyzeStart = "0"
	h.app.picker.vodAnalyzeEnd = "60"
	tt.Frame()

	if err := tt.Click("解析を開始"); err != nil {
		t.Fatalf("click 解析を開始: %v", err)
	}
	tt.Frame()

	if called {
		t.Fatal("an empty map still submitted the job")
	}
	if !tt.HasText("マップを選択してください") {
		t.Errorf("the map error is not visible; texts: %q", tt.Texts())
	}
	if len(h.app.jobs) != 0 {
		t.Errorf("jobs = %+v, want none", h.app.jobs)
	}
}

// TestVODAnalyzeValidation checks every other bad field is an inline error too,
// and that nothing is submitted.
func TestVODAnalyzeValidation(t *testing.T) {
	cases := []struct {
		name                 string
		url, start, end, fps string
		want                 string
	}{
		{"empty URL", "", "1:30", "5:00", "", "VOD URL を入力してください"},
		{"bad start", vodAnalyzeTestURL, "abc", "5:00", "", "開始は M:SS または秒で入力してください"},
		{"missing end", vodAnalyzeTestURL, "1:30", "", "", "終了は M:SS または秒で入力してください"},
		{"end before start", vodAnalyzeTestURL, "5:00", "1:30", "", "終了は開始より後を指定してください"},
		{"empty range", vodAnalyzeTestURL, "2:00", "2:00", "", "終了は開始より後を指定してください"},
		{"fps too high", vodAnalyzeTestURL, "1:30", "5:00", "9", "fps は 1〜5 の数値で入力してください"},
		{"fps not a number", vodAnalyzeTestURL, "1:30", "5:00", "fast", "fps は 1〜5 の数値で入力してください"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newPickerHarness(t)
			h.height = 1600
			called := false
			h.app.api.startVOD = func(ingest.StartVODJobRequest) (*ingest.IngestJob, error) {
				called = true
				return queuedJob("vod_1_abc", ingest.KindVOD), nil
			}
			tt := h.openPicker("取り込み")
			p := &h.app.picker
			p.vodAnalyzeURL = tc.url
			p.vodAnalyzeStart = tc.start
			p.vodAnalyzeEnd = tc.end
			p.vodAnalyzeFPS = tc.fps
			p.vodAnalyzeMap = h.app.availableMaps()[0].key
			tt.Frame()

			if err := tt.Click("解析を開始"); err != nil {
				t.Fatalf("click 解析を開始: %v", err)
			}
			tt.Frame()

			if called {
				t.Fatal("an invalid form still submitted the job")
			}
			if !tt.HasText(tc.want) {
				t.Errorf("the inline error %q is missing; texts: %q", tc.want, tt.Texts())
			}
			if len(h.app.jobs) != 0 {
				t.Errorf("jobs = %+v, want none", h.app.jobs)
			}
		})
	}
}

// TestVODAnalyzeShowsProgressAndCancels checks the running job's block: its
// title, status, stage message and percentage under the form, and that
// キャンセル reaches CancelVODJob. A cancel failure is shown inline.
func TestVODAnalyzeShowsProgressAndCancels(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1600
	job := trayTestJob("vod_1_abc", ingest.KindVOD, ingestStatusRunning, "Lotus 1:30–5:00")
	job.Message = "フレームを解析しています（OCR・検出）..."
	job.Progress = 0.45
	h.installJobs(job)
	h.app.picker.vodAnalyzeJobID = job.JobID

	var cancelled []string
	h.app.api.cancelVOD = func(id string) error {
		cancelled = append(cancelled, id)
		return nil
	}

	tt := h.openPicker("取り込み")
	for _, want := range []string{job.Title, "45%", job.Message, "実行中", "VOD 解析"} {
		if !tt.HasText(want) {
			t.Errorf("the running VOD job does not show %q; texts: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("キャンセル"); err != nil {
		t.Fatalf("click キャンセル: %v", err)
	}
	tt.Frame()
	if len(cancelled) != 1 || cancelled[0] != job.JobID {
		t.Fatalf("CancelVODJob called with %v, want [%q]", cancelled, job.JobID)
	}

	// A failing cancel is reported in the section.
	h.app.api.cancelVOD = func(string) error { return errors.New("テスト用のキャンセル失敗") }
	tt.Frame()
	if err := tt.Click("キャンセル"); err != nil {
		t.Fatalf("click キャンセル again: %v", err)
	}
	tt.Frame()
	if !tt.HasText("VOD 解析のキャンセルに失敗しました") {
		t.Errorf("the cancel failure is not visible; texts: %q", tt.Texts())
	}
}

// TestVODAnalyzeProgressClearsWhenFinished checks the block disappears once the
// job is no longer queued or running.
func TestVODAnalyzeProgressClearsWhenFinished(t *testing.T) {
	h := newPickerHarness(t)
	h.height = 1600
	job := trayTestJob("vod_1_abc", ingest.KindVOD, ingestStatusCompleted, "Lotus 1:30–5:00")
	h.installJobs(job)
	h.app.picker.vodAnalyzeJobID = job.JobID
	tt := h.openPicker("取り込み")
	if _, ok := tt.Access("キャンセル"); ok {
		t.Errorf("a finished job still offers キャンセル; texts: %q", tt.Texts())
	}
	if h.app.vodAnalyzeActiveJob() != nil {
		t.Error("vodAnalyzeActiveJob returned a finished job")
	}
}

// TestVODAnalyzeLayoutAtMinimumWindow guards the shipped 960×600 floor: the
// section's controls lay out inside the dialog (no horizontal overflow) and the
// dialog scrolls far enough to reach them, then the form still submits and shows
// its progress block at that size.
func TestVODAnalyzeLayoutAtMinimumWindow(t *testing.T) {
	const w, h = 960, 600
	harness := newPickerHarness(t)
	maps := harness.app.availableMaps()
	if len(maps) == 0 {
		t.Fatal("the app offers no maps to pick from")
	}
	var got ingest.StartVODJobRequest
	harness.app.api.startVOD = func(req ingest.StartVODJobRequest) (*ingest.IngestJob, error) {
		got = req
		job := queuedJob("vod_9_abc", ingest.KindVOD)
		job.Title = req.Title
		job.Message = "フレームを解析しています（OCR・検出）..."
		job.Status = ingestStatusRunning
		job.Progress = 0.3
		return job, nil
	}
	tt := ui.NewTester(harness.app.View, w, h)
	if err := tt.Click("取り込み"); err != nil {
		t.Fatalf("click 取り込み: %v", err)
	}
	tt.Frame()

	controls := []string{
		"VOD を解析", "VOD URL", "開始", "終了", "fps", "タイトル (任意)",
		"マップ（必須）", maps[0].name, "解析を開始",
	}
	// A control counts as reachable when it is laid out wholly inside the
	// window and clear of the dialog's bottom edge: the modal body clips there,
	// so a rect that is merely inside the window (the accessibility bounds
	// ignore the clip) can still be cut in half on screen.
	const bottomMargin = 60
	onScreen := func(r ui.Rect) bool {
		return r.W > 0 && r.H > 0 && r.X >= -1 && r.Y >= -1 &&
			r.X+r.W <= w+1 && r.Y+r.H <= h-bottomMargin
	}
	// Every control is laid out, and none of them overflows the window
	// horizontally: the section's rows wrap or shrink at 960, never spill.
	for _, name := range controls {
		r, ok := vodControlRect(tt, name)
		if !ok {
			t.Fatalf("960×600: %q is not laid out; texts: %q", name, tt.Texts())
		}
		if r.X < -1 || r.X+r.W > w+1 {
			t.Errorf("960×600: %q overflows horizontally at %+v", name, r)
		}
	}

	// The section is below the v2t paths, so reaching it means scrolling; the
	// scroll must get there, and the whole form must pass through the viewport.
	seen := map[string]bool{}
	reached := false
	for i := 0; i < 30 && (!reached || len(seen) < len(controls)); i++ {
		for _, name := range controls {
			if seen[name] {
				continue
			}
			if r, ok := vodControlRect(tt, name); ok && onScreen(r) {
				seen[name] = true
			}
		}
		if r, ok := vodControlRect(tt, "解析を開始"); ok && onScreen(r) {
			reached = true
		}
		if reached && len(seen) == len(controls) {
			break
		}
		anchor, ok := tt.Find("VOD を解析")
		if !ok {
			t.Fatalf("960×600: the VOD section title is not laid out; texts: %q", tt.Texts())
		}
		tt.Wheel(anchor.X+anchor.W/2, h/2, 0, 120)
		tt.Advance(80 * time.Millisecond)
		tt.Frame()
	}
	if !reached {
		t.Fatalf("960×600: the form's submit button never reached the viewport; texts: %q", tt.Texts())
	}
	for _, name := range controls {
		if !seen[name] {
			t.Errorf("960×600: %q never came into the viewport while scrolling", name)
		}
	}
	maybeCapturePicker(t, "picker-vod-analyze-960x600.png", tt.Image())

	// At this size the form is still usable: pick a map and submit.
	harness.app.picker.vodAnalyzeURL = vodAnalyzeTestURL
	harness.app.picker.vodAnalyzeStart = "0"
	harness.app.picker.vodAnalyzeEnd = "60"
	harness.app.picker.vodAnalyzeMap = maps[0].key
	harness.app.picker.vodAnalyzeTitle = "決勝 Lotus"
	tt.Frame()
	if err := tt.Click("解析を開始"); err != nil {
		t.Fatalf("960×600: click 解析を開始: %v", err)
	}
	tt.Frame()
	if got.MapName != maps[0].name {
		t.Errorf("960×600: submitted map = %q, want %q", got.MapName, maps[0].name)
	}
	if !tt.HasText("VOD 解析を開始しました") {
		t.Errorf("960×600: the submit notice is missing; texts: %q", tt.Texts())
	}
	// The progress block is appended below the form, so it takes another scroll
	// to reach; its キャンセル must be reachable at this size as well.
	for i := 0; i < 30; i++ {
		if info, ok := tt.Access("キャンセル"); ok && onScreen(info.Bounds) {
			break
		}
		tt.Wheel(w/2, h/2, 0, 60)
		tt.Advance(60 * time.Millisecond)
		tt.Frame()
	}
	info, ok := tt.Access("キャンセル")
	if !ok {
		t.Fatalf("960×600: the running job has no キャンセル control; texts: %q", tt.Texts())
	}
	if !onScreen(info.Bounds) {
		t.Errorf("960×600: the running job's キャンセル is off screen at %+v", info.Bounds)
	}
	for _, want := range []string{"決勝 Lotus", "30%", "実行中"} {
		if !tt.HasText(want) {
			t.Errorf("960×600: the progress block does not show %q; texts: %q", want, tt.Texts())
		}
	}
	// Let the harness's boot notice expire: it floats over the dialog's
	// bottom-right corner, where the block's キャンセル sits.
	tt.Advance(8 * time.Second)
	tt.Frame()
	maybeCapturePicker(t, "picker-vod-analyze-running-960x600.png", tt.Image())
}

// TestVODAnalyzeParsers pins the two field parsers on plain values.
func TestVODAnalyzeParsers(t *testing.T) {
	ranges := []struct {
		start, end string
		wantStart  float64
		wantEnd    float64
		wantErr    bool
	}{
		{"1:30", "5:00", 90, 300, false},
		{"90", "300", 90, 300, false},
		{"0:00", "0:59", 0, 59, false},
		{"1:00:00", "1:30:00", 3600, 5400, false},
		{"", "5:00", 0, 0, true},
		{"1:30", "", 0, 0, true},
		{"1:30", "1:30", 0, 0, true},
		{"5:00", "1:30", 0, 0, true},
		{"-5", "10", 0, 0, true},
	}
	for _, tc := range ranges {
		start, end, errMsg := parseVODAnalyzeRange(tc.start, tc.end)
		if (errMsg != "") != tc.wantErr {
			t.Errorf("parseVODAnalyzeRange(%q, %q) error = %q, want error=%v",
				tc.start, tc.end, errMsg, tc.wantErr)
			continue
		}
		if !tc.wantErr && (start != tc.wantStart || end != tc.wantEnd) {
			t.Errorf("parseVODAnalyzeRange(%q, %q) = %v, %v, want %v, %v",
				tc.start, tc.end, start, end, tc.wantStart, tc.wantEnd)
		}
	}

	fps := []struct {
		raw  string
		want float64
		ok   bool
	}{
		{"", 0, true},
		{"2", 2, true},
		{"2.5", 2.5, true},
		{"1", 1, true},
		{"5", 5, true},
		{"0", 0, false},
		{"0.5", 0, false},
		{"6", 0, false},
		{"-1", 0, false},
		{"x", 0, false},
	}
	for _, tc := range fps {
		got, ok := parseVODAnalyzeFPS(tc.raw)
		if ok != tc.ok || got != tc.want {
			t.Errorf("parseVODAnalyzeFPS(%q) = %v, %v, want %v, %v",
				tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

// TestJobKindBadge pins the job badge labels and the amber rule: only a running
// job's badge is amber; every other state stays on the muted War Room token.
func TestJobKindBadge(t *testing.T) {
	a := newPickerHarness(t).app
	cases := []struct{ kind, want string }{
		{ingest.KindVOD, "VOD 解析"},
		{"vrf", ".VRF"},
		{"v2t", "VLR / VOD"},
		{"future", "future"},
	}
	for _, tc := range cases {
		if got := jobKindLabel(tc.kind); got != tc.want {
			t.Errorf("jobKindLabel(%q) = %q, want %q", tc.kind, got, tc.want)
		}
	}
	if got := a.jobBadgeColor(ingestStatusRunning); got != a.theme.Accent {
		t.Errorf("running badge colour = %v, want the accent amber", got)
	}
	for _, status := range []string{ingestStatusQueued, ingestStatusCompleted, ingestStatusFailed} {
		if got := a.jobBadgeColor(status); got == a.theme.Accent {
			t.Errorf("%s badge is amber; amber is reserved for 実行中", status)
		}
		if got := a.jobBadgeColor(status); got != a.theme.TextMuted {
			t.Errorf("%s badge colour = %v, want the muted text token", status, got)
		}
	}
}
