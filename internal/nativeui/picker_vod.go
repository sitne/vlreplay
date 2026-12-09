package nativeui

// The picker's 取り込み tab, path (e): analyse a VOD range locally.
//
// Paths (a) and (b) hand the extraction to the Python v2t server. This form
// instead drives internal/ingest's local VOD job (internal/vodpipeline): pinned
// yt-dlp/ffmpeg extract the range, the HUD is read with the ONNX OCR model, the
// minimap is tracked, round boundaries are estimated and a replay bundle is
// written into the same library the .vrf path feeds. The job shows up in the
// shared ジョブ一覧 with a VOD 解析 badge, and its progress and stage message are
// shown right under the form with a キャンセル action.
//
// The map is mandatory: the pipeline resolves the bundle's calibration from the
// asset catalogue and fails without it (vodpipeline.ErrNoMapName), so an empty
// choice is an inline error and never a submit.

import (
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/ingest"
)

// defaultVODAnalyzeFPS is the rate the form starts at. The pipeline's own
// default is 2 as well; spelling it out in the field shows the user the rate the
// job will use, and an empty field still means "pipeline default".
const defaultVODAnalyzeFPS = "2"

// The sampling rates the form accepts, in frames per second (vodpipeline
// clamps to this range; refusing instead of silently clamping is what the form
// promises).
const (
	vodAnalyzeFPSMin = 1
	vodAnalyzeFPSMax = 5
)

// pickerVODAnalyzeSection is path (e): a VOD URL, a range, a sampling rate, a
// map and an optional title → 解析を開始 → a local VOD analysis job.
func (a *App) pickerVODAnalyzeSection(c *ui.Context) {
	p := &a.picker
	t := a.theme
	maps := a.availableMaps()
	a.pickerSection(c,
		"VOD を解析",
		"VOD の指定区間を HUD OCR とミニマップ追跡で解析し、リプレイとしてライブラリに追加します（初回は yt-dlp / ffmpeg / OCR モデルを導入します）。",
		func() {
			urlInput := ui.TextInput(c, &p.vodAnalyzeURL).FillWidth().
				Label("VOD URL").
				Placeholder("https://www.youtube.com/watch?v=...")
			submitted := urlInput.Submitted()
			ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				startInput := ui.TextInput(c.Key(pickerKey{"vod-analyze", "start"}), &p.vodAnalyzeStart).
					Width(112).Label("開始").Placeholder("開始 (M:SS)").
					Tooltip("解析する区間の開始 (M:SS または秒)")
				ui.Text(c, "〜").FontSize(fontSizeMeta).TextColor(t.TextMuted)
				endInput := ui.TextInput(c.Key(pickerKey{"vod-analyze", "end"}), &p.vodAnalyzeEnd).
					Width(112).Label("終了").Placeholder("終了 (M:SS)").
					Tooltip("解析する区間の終了 (M:SS または秒)")
				fpsInput := ui.TextInput(c.Key(pickerKey{"vod-analyze", "fps"}), &p.vodAnalyzeFPS).
					Width(72).Label("fps").Placeholder(defaultVODAnalyzeFPS).
					Tooltip("1 秒あたりの解析フレーム数（1〜5、既定 2）")
				titleInput := ui.TextInput(c.Key(pickerKey{"vod-analyze", "title"}), &p.vodAnalyzeTitle).
					Grow(1).Label("タイトル (任意)").Placeholder("タイトル (任意)")
				submitted = submitted || startInput.Submitted() || endInput.Submitted() ||
					fpsInput.Submitted() || titleInput.Submitted()
			})
			ui.Text(c, "マップ（必須）").FontSize(fontSizeSmall).TextColor(t.TextMuted)
			mapChoiceRow(c, "vod-analyze-map-", maps, p.vodAnalyzeMap, func(m mapChoice) {
				p.vodAnalyzeMap = m.key
			})
			if submitted && !p.vodAnalyzeBusy {
				if _, errMsg := a.vodAnalyzeRequest(); errMsg == "" {
					a.startVODAnalyze(c)
				}
			}
			if p.vodAnalyzeErr != "" {
				ui.Text(c, p.vodAnalyzeErr).FontSize(fontSizeSmall).
					TextColor(t.Danger).FillWidth()
			}
			ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				label := "解析を開始"
				if p.vodAnalyzeBusy {
					label = "解析を開始中..."
				}
				button := ui.Button(c.Key(pickerKey{"vod-analyze", "submit"}), label).
					Tooltip("この VOD の区間をローカルで解析してリプレイを作成する（Enter でも開始）").
					Disabled(p.vodAnalyzeBusy)
				if button.Clicked() {
					a.startVODAnalyze(c)
				}
				ui.Text(c, "進行状況は下とジョブ一覧に表示されます").
					FontSize(fontSizeMeta).TextColor(t.TextMuted).Grow(1)
			})
			if job := a.vodAnalyzeActiveJob(); job != nil {
				a.vodAnalyzeProgress(c, job)
			}
		},
	)
}

// vodAnalyzeProgress is the running job's block under the form: which analysis,
// its status and stage message, the percentage, the bar and キャンセル.
func (a *App) vodAnalyzeProgress(c *ui.Context, job *ingest.IngestJob) {
	p := &a.picker
	t := a.theme
	color := a.jobStatusColor(job.Status)
	ui.Column(c).Key(pickerKey{"vod-analyze", "progress"}).FillWidth().
		Gap(spaceXS).Padding(6, 8).Radius(6).
		Background(ui.Hex(colorBGCard)).Children(func() {
		ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			ui.Text(c, jobDisplayTitle(*job)).FontSize(fontSizeMeta).Bold().Grow(1)
			ui.Text(c, jobStatusLabel(job.Status)).FontSize(fontSizeMeta).Bold().
				TextColor(color)
			ui.Textf(c, "%d%%", jobProgressPct(job.Progress)).
				FontSize(fontSizeMeta).TextColor(color)
		})
		ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			ui.Text(c, jobDetail(*job)).FontSize(fontSizeMeta).
				TextColor(t.TextMuted).Grow(1)
			label := "キャンセル"
			if p.vodCancelBusy {
				label = "キャンセル中..."
			}
			if ui.Button(c.Key(pickerKey{"vod-analyze", "cancel"}), label).
				Tooltip("実行中の VOD 解析を中止し、未完成の一時ファイルを削除する").
				Disabled(p.vodCancelBusy).Clicked() {
				a.cancelVODAnalyze(c)
			}
		})
		progress := job.Progress
		if progress < 0 {
			progress = 0
		}
		if progress > 1 {
			progress = 1
		}
		ui.Progress(c, progress).FillWidth().Height(3)
	})
}

// vodAnalyzeActiveJob is the job the form reports on: the analysis it started,
// else the newest queued or running VOD analysis (started before the dialog was
// reopened, for example). It returns nil once that job is finished.
func (a *App) vodAnalyzeActiveJob() *ingest.IngestJob {
	if id := strings.TrimSpace(a.picker.vodAnalyzeJobID); id != "" {
		for i := range a.jobs {
			if a.jobs[i].JobID == id && jobActive(a.jobs[i].Status) {
				return &a.jobs[i]
			}
		}
	}
	for i := range a.jobs {
		if a.jobs[i].Kind == ingest.KindVOD && jobActive(a.jobs[i].Status) {
			return &a.jobs[i]
		}
	}
	return nil
}

// vodAnalyzeRequest validates the form and builds the job request. The returned
// message is the inline error; a request is only built when it is empty.
func (a *App) vodAnalyzeRequest() (ingest.StartVODJobRequest, string) {
	p := &a.picker
	url := strings.TrimSpace(p.vodAnalyzeURL)
	if url == "" {
		return ingest.StartVODJobRequest{}, "VOD URL を入力してください"
	}
	start, end, rangeErr := parseVODAnalyzeRange(p.vodAnalyzeStart, p.vodAnalyzeEnd)
	if rangeErr != "" {
		return ingest.StartVODJobRequest{}, rangeErr
	}
	fps, fpsOK := parseVODAnalyzeFPS(p.vodAnalyzeFPS)
	if !fpsOK {
		return ingest.StartVODJobRequest{}, "fps は 1〜5 の数値で入力してください"
	}
	key := strings.TrimSpace(p.vodAnalyzeMap)
	if key == "" {
		return ingest.StartVODJobRequest{}, "マップを選択してください（VOD 解析では必須です）"
	}
	mapName := mapChoiceName(a.availableMaps(), key)
	var players []ingest.VLRPlayerInfo
	var vlrRounds []ingest.VLRRoundOutcome
	var teamAFirstHalfSide string
	if vlrMap, ok := a.vodAnalyzeVLRMap(mapName); ok {
		players = vlrMap.Players
		vlrRounds = vlrMap.Rounds
		teamAFirstHalfSide = vlrMap.TeamAFirstHalfSide
	}
	return ingest.StartVODJobRequest{
		VODURL:             url,
		StartSec:           start,
		EndSec:             end,
		FPS:                fps,
		MapName:            mapName,
		Players:            players,
		Rounds:             vlrRounds,
		TeamAFirstHalfSide: teamAFirstHalfSide,
		Title:              strings.TrimSpace(p.vodAnalyzeTitle),
	}, ""
}

// vodAnalyzeVLRMap returns the inspected VLR.gg map entry matching mapName,
// coupling Players and TeamAFirstHalfSide so callers cannot pass one without
// the other.
func (a *App) vodAnalyzeVLRMap(mapName string) (*ingest.VLRMapInfo, bool) {
	p := &a.picker
	if p.vlr == nil || strings.TrimSpace(mapName) == "" {
		return nil, false
	}
	for i := range p.vlr.Maps {
		if strings.EqualFold(strings.TrimSpace(p.vlr.Maps[i].MapName), strings.TrimSpace(mapName)) {
			return &p.vlr.Maps[i], true
		}
	}
	return nil, false
}

// parseVODAnalyzeRange turns the form's two time fields into seconds. Both are
// required: an analysis needs a closed range, and an empty field would silently
// start at 0.
func parseVODAnalyzeRange(startRaw, endRaw string) (start, end float64, errMsg string) {
	startSec, ok := ingest.ParseClockSec(startRaw)
	if !ok {
		return 0, 0, "開始は M:SS または秒で入力してください"
	}
	endSec, ok := ingest.ParseClockSec(endRaw)
	if !ok {
		return 0, 0, "終了は M:SS または秒で入力してください"
	}
	if endSec <= startSec {
		return 0, 0, "終了は開始より後を指定してください"
	}
	return float64(startSec), float64(endSec), ""
}

// parseVODAnalyzeFPS reads the sampling rate field: empty keeps the pipeline
// default (zero), otherwise the rate must be a real number in [1, 5].
func parseVODAnalyzeFPS(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, true
	}
	v, err := strconv.ParseFloat(strings.TrimSuffix(strings.ToLower(s), "fps"), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	if v < vodAnalyzeFPSMin || v > vodAnalyzeFPSMax {
		return 0, false
	}
	return v, true
}

// startVODAnalyze validates the form and queues the local analysis.
func (a *App) startVODAnalyze(c *ui.Context) {
	p := &a.picker
	if p.vodAnalyzeBusy {
		return
	}
	if a.api.startVOD == nil {
		p.vodAnalyzeErr = "VOD 解析はこの環境で利用できません"
		c.Invalidate()
		return
	}
	req, errMsg := a.vodAnalyzeRequest()
	if errMsg != "" {
		p.vodAnalyzeErr = errMsg
		c.Invalidate()
		return
	}
	p.vodAnalyzeBusy = true
	p.vodAnalyzeErr = ""
	c.Invalidate()
	start := a.api.startVOD
	a.runAsync(func() {
		job, err := start(req)
		a.deferToUI(func() {
			p := &a.picker
			p.vodAnalyzeBusy = false
			if err != nil {
				p.vodAnalyzeErr = "VOD 解析の開始に失敗しました: " + err.Error()
				a.notifyError("VOD 解析の開始に失敗しました", err.Error())
				return
			}
			a.upsertJob(job)
			p.vodAnalyzeJobID = job.JobID
			p.notice = "VOD 解析を開始しました: " + jobDisplayTitle(*job)
			a.notifyInfo("VOD 解析を開始しました: "+jobDisplayTitle(*job), "")
		})
	})
}

// cancelVODAnalyze stops the running analysis the form reports on.
func (a *App) cancelVODAnalyze(c *ui.Context) {
	p := &a.picker
	job := a.vodAnalyzeActiveJob()
	if job == nil || p.vodCancelBusy {
		return
	}
	if a.api.cancelVOD == nil {
		p.vodAnalyzeErr = "VOD 解析のキャンセルはこの環境で利用できません"
		c.Invalidate()
		return
	}
	jobID := job.JobID
	cancel := a.api.cancelVOD
	p.vodCancelBusy = true
	p.vodAnalyzeErr = ""
	c.Invalidate()
	a.runAsync(func() {
		err := cancel(jobID)
		a.deferToUI(func() {
			a.picker.vodCancelBusy = false
			if err != nil {
				a.picker.vodAnalyzeErr = "VOD 解析のキャンセルに失敗しました: " + err.Error()
				a.notifyError("VOD 解析のキャンセルに失敗しました", err.Error())
			}
		})
	})
}
