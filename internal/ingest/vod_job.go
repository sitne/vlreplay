package ingest

// Local VOD analysis jobs.
//
// A VOD job is the ingest-side wiring of internal/vodpipeline: it owns the
// bundle directory, turns pipeline progress into the job's progress, cancels
// through the context and registers the finished bundle where internal/library
// already looks for a replay (<DataDir>/replays/<id>/bundle). The pipeline
// writes into a staging directory beside the final one and the whole directory
// is swapped in only after success, so a failure or a cancel never leaves a
// half-written replay in the library.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/hudocr"
	"github.com/sitne/vlreplay/internal/infer"
	"github.com/sitne/vlreplay/internal/rounds"
	"github.com/sitne/vlreplay/internal/vod"
	"github.com/sitne/vlreplay/internal/vodanalyze"
	"github.com/sitne/vlreplay/internal/vodpipeline"
	"github.com/sitne/vlreplay/internal/vodreplay"
)

// KindVOD is the IngestJob.Kind of a local VOD analysis job.
const KindVOD = "vod"

const vodPreviewProxyTimeout = 20 * time.Minute

var vodPreviewProxyBuilder = buildVODPreviewProxy

// StartVODJobRequest describes one local VOD analysis.
type StartVODJobRequest struct {
	// VODURL is the YouTube or Twitch VOD page URL.
	VODURL string `json:"vodUrl"`
	// StartSec and EndSec select the analyzed range on the VOD clock.
	StartSec float64 `json:"startSec"`
	EndSec   float64 `json:"endSec"`
	// FPS is the analysis sampling rate. Zero selects the pipeline default.
	FPS float64 `json:"fps"`
	// MapName is the map slug (for example "ascent"). The pipeline cannot
	// resolve a bundle without it, so an empty value is rejected at submit
	// time; auto-detecting the map from the VOD is not implemented yet.
	MapName string `json:"mapName,omitempty"`
	// Players is the roster of the analyzed map, as InspectVLR reports it
	// (VLRMapInfo.Players): one entry per player with the agent slug and the
	// VLR team label ("A" or "B"). The pipeline's detector fails with
	// vodanalyze.ErrNoAgents without them, so a VOD analysis needs the roster.
	Players            []VLRPlayerInfo `json:"players,omitempty"`
	TeamAFirstHalfSide string          `json:"teamAFirstHalfSide,omitempty"`
	// Rounds is the map's round-by-round strip as InspectVLR reports it
	// (VLRMapInfo.Rounds). The pipeline aligns its estimated rounds to it.
	Rounds []VLRRoundOutcome `json:"rounds,omitempty"`
	// Title is the job-tray label. Empty derives one from the map and range.
	Title string `json:"title,omitempty"`
}

// vodPipelineFunc is the internal/vodpipeline.Run seam the tests replace, so
// the job's lifecycle can be exercised without a VOD, a model or a network.
type vodPipelineFunc func(ctx context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error)

// vodJob is one queued analysis and the directories it owns.
type vodJob struct {
	id        string
	key       string
	runner    vodPipelineFunc
	stageDir  string
	targetDir string
	replayID  string
	mapName   string
	req       StartVODJobRequest
}

// vodStageBand is the slice of job progress one pipeline stage may fill, plus
// the message the job tray shows while it runs. StageOCR and StageDetect share
// a band because both run in the same per-frame loop.
func vodStageBand(stage string) (start, end float64, message string, ok bool) {
	switch stage {
	case vodpipeline.StageTools:
		return 0.02, 0.06, "解析ツールを準備しています...", true
	case vodpipeline.StageExtract:
		return 0.06, 0.26, "VOD からフレームを抽出しています...", true
	case vodpipeline.StageOCR, vodpipeline.StageDetect:
		return 0.26, 0.78, "フレームを解析しています（OCR・検出）...", true
	case vodpipeline.StageRounds:
		return 0.78, 0.86, "ラウンド区切りを推定しています...", true
	case vodpipeline.StageWrite:
		return 0.86, 0.97, "リプレイバンドルを書き出しています...", true
	default:
		return 0, 0, "", false
	}
}

// StartVODJob queues one local VOD analysis.
//
// Submitting the same URL, range, FPS and map while that analysis is still
// queued or running returns the active job instead of starting a second one:
// two runners would race the same staging directory and waste the same
// download and OCR work.
func (m *Manager) StartVODJob(req StartVODJobRequest) (*IngestJob, error) {
	req.VODURL = strings.TrimSpace(req.VODURL)
	if req.VODURL == "" {
		return nil, errors.New("VOD URL を指定してください")
	}
	if !finiteNumber(req.StartSec) || !finiteNumber(req.EndSec) ||
		req.StartSec < 0 || req.EndSec <= req.StartSec {
		return nil, errors.New("VOD の区間（開始秒・終了秒）を指定してください")
	}
	mapName := strings.TrimSpace(req.MapName)
	if mapName == "" {
		return nil, errors.New("マップ名を指定してください")
	}
	replaysRoot := m.vodReplaysRoot()
	if replaysRoot == "" {
		return nil, errors.New("データ保存先が構成されていません")
	}
	if err := os.MkdirAll(replaysRoot, 0o755); err != nil {
		return nil, fmt.Errorf("解析結果の保存先を作成できません: %w", err)
	}

	key := vodJobKey(req)
	replayID := vodReplayID(key)
	targetDir := filepath.Join(replaysRoot, replayID)

	m.mu.Lock()
	if m.jobs == nil {
		m.jobs = map[string]*IngestJob{}
	}
	if m.vodActive == nil {
		m.vodActive = map[string]string{}
	}
	if m.vodCancels == nil {
		m.vodCancels = map[string]context.CancelFunc{}
	}
	if activeID := m.vodActive[key]; activeID != "" {
		if current, ok := m.jobs[activeID]; ok &&
			(current.Status == "queued" || current.Status == "running") {
			snapshot := cloneJob(current)
			m.mu.Unlock()
			return snapshot, nil
		}
		delete(m.vodActive, key)
	}
	runner := m.vodRunner
	if runner == nil {
		runner = vodpipeline.Run
	}
	m.seq++
	seq := m.seq
	jobID := fmt.Sprintf("vod_%d_%s", seq, strings.TrimPrefix(replayID, "vod_"))
	ctx, cancel := context.WithCancel(context.Background())
	job := &IngestJob{
		JobID:      jobID,
		Kind:       KindVOD,
		Status:     "queued",
		Progress:   0.02,
		Message:    "VOD 解析キューに登録しました...",
		ReplayID:   replayID,
		Title:      vodJobTitle(req, mapName),
		UpdatedAt:  time.Now().UTC().Format(time.RFC3339),
		createdSeq: seq,
	}
	m.jobs[jobID] = job
	m.vodActive[key] = jobID
	m.vodCancels[jobID] = cancel
	snapshot := cloneJob(job)
	m.mu.Unlock()
	m.notifyJobChange()

	go m.runVODJob(ctx, cancel, &vodJob{
		id:        jobID,
		key:       key,
		runner:    runner,
		stageDir:  targetDir + ".building",
		targetDir: targetDir,
		replayID:  replayID,
		mapName:   mapName,
		req:       req,
	})
	return snapshot, nil
}

// CancelVODJob cancels a queued or running VOD analysis. The pipeline stops at
// its next context check and the job's staging directory is removed before the
// job is marked failed. Cancelling a finished job is a no-op.
func (m *Manager) CancelVODJob(jobID string) error {
	m.mu.Lock()
	job, ok := m.jobs[jobID]
	if !ok {
		m.mu.Unlock()
		return errors.New("ジョブが見つかりません")
	}
	if job.Kind != KindVOD {
		m.mu.Unlock()
		return errors.New("VOD 解析ジョブではありません")
	}
	if job.Status != "queued" && job.Status != "running" {
		m.mu.Unlock()
		return nil
	}
	cancel := m.vodCancels[jobID]
	job.Message = "解析をキャンセルしています..."
	job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.mu.Unlock()
	m.notifyJobChange()

	if cancel == nil {
		return errors.New("VOD 解析をキャンセルできませんでした")
	}
	cancel()
	return nil
}

// runVODJob is the job goroutine: run the pipeline, publish its progress, then
// either swap the staging directory into the library or remove it.
func (m *Manager) runVODJob(ctx context.Context, cancel context.CancelFunc, j *vodJob) {
	defer cancel()
	defer func() {
		m.mu.Lock()
		delete(m.vodCancels, j.id)
		if m.vodActive[j.key] == j.id {
			delete(m.vodActive, j.key)
		}
		m.mu.Unlock()
	}()

	m.updateVODJob(j.id, "running", 0.02, "解析ツールを準備しています...", "")
	if err := os.RemoveAll(j.stageDir); err != nil {
		m.failVODJob(j.id, fmt.Errorf("一時ディレクトリを準備できませんでした: %w", err))
		return
	}

	attackAgents, defenseAgents := vodAgentLists(j.req.Players)
	var teamAAgents, teamBAgents []string
	var rosterPlayers []vodreplay.RosterPlayer
	for _, p := range j.req.Players {
		slug := normalizeVLRAgentSlug(p.Agent)
		team := strings.ToUpper(strings.TrimSpace(p.Team))
		if team == "A" && slug != "" {
			teamAAgents = append(teamAAgents, slug)
		} else if team == "B" && slug != "" {
			teamBAgents = append(teamBAgents, slug)
		}
		if slug != "" {
			rosterPlayers = append(rosterPlayers, vodreplay.RosterPlayer{Name: p.Name, Team: team, Agent: slug})
		}
	}
	opts := vodpipeline.Options{
		URL:                j.req.VODURL,
		StartSec:           j.req.StartSec,
		EndSec:             j.req.EndSec,
		FPS:                j.req.FPS,
		MaxWindowSeconds:   vodpipeline.DefaultWindowSeconds,
		MapName:            j.mapName,
		DataDir:            m.paths.DataDir,
		BundleDir:          filepath.Join(j.stageDir, "bundle"),
		ReplayID:           j.replayID,
		TimestampUTC:       time.Now().UTC().Format(time.RFC3339),
		Store:              assets.NewStore(m.paths),
		AttackAgents:       attackAgents,
		DefenseAgents:      defenseAgents,
		TeamAAgents:        teamAAgents,
		TeamBAgents:        teamBAgents,
		TeamAFirstHalfSide: j.req.TeamAFirstHalfSide,
		RosterPlayers:      rosterPlayers,
		VLRRounds:          VLRRoundTruths(j.req.Rounds),
		Progress: func(stage string, done, total int) {
			m.applyVODProgress(j.id, stage, done, total)
		},
	}

	result, err := j.runner(ctx, opts)
	if err != nil {
		_ = os.RemoveAll(j.stageDir)
		if ctx.Err() != nil {
			m.cancelVODJob(j.id)
			return
		}
		m.failVODJob(j.id, err)
		return
	}
	if ctx.Err() != nil {
		_ = os.RemoveAll(j.stageDir)
		m.cancelVODJob(j.id)
		return
	}
	if result == nil {
		_ = os.RemoveAll(j.stageDir)
		m.failVODJob(j.id, errors.New("vodpipeline returned no result"))
		return
	}
	if err := commitVODDir(j.stageDir, j.targetDir); err != nil {
		_ = os.RemoveAll(j.stageDir)
		m.failVODJob(j.id, fmt.Errorf("解析結果をライブラリに登録できませんでした: %w", err))
		return
	}
	m.beginVODPreviewTask()
	m.completeVODJob(j.id, result)
	go m.runVODPreviewProxy(context.WithoutCancel(ctx), j)
}

type vodPreviewTasks struct {
	mu     sync.Mutex
	active int
	idle   chan struct{}
}

func newVODPreviewTasks() *vodPreviewTasks {
	return &vodPreviewTasks{idle: make(chan struct{})}
}

func (t *vodPreviewTasks) begin() {
	t.mu.Lock()
	if t.active == 0 {
		t.idle = make(chan struct{})
	}
	t.active++
	t.mu.Unlock()
}

func (t *vodPreviewTasks) end() {
	t.mu.Lock()
	t.active--
	if t.active == 0 {
		close(t.idle)
	}
	t.mu.Unlock()
}

func (t *vodPreviewTasks) wait() {
	t.mu.Lock()
	idle, active := t.idle, t.active
	t.mu.Unlock()
	if active > 0 {
		<-idle
	}
}

var vodPreviewTaskRegistry = struct {
	mu sync.Mutex
	m  map[*Manager]*vodPreviewTasks
}{m: map[*Manager]*vodPreviewTasks{}}

func (m *Manager) vodPreviewTracker() *vodPreviewTasks {
	vodPreviewTaskRegistry.mu.Lock()
	defer vodPreviewTaskRegistry.mu.Unlock()
	if tracker := vodPreviewTaskRegistry.m[m]; tracker != nil {
		return tracker
	}
	tracker := newVODPreviewTasks()
	vodPreviewTaskRegistry.m[m] = tracker
	return tracker
}

func (m *Manager) beginVODPreviewTask() {
	m.vodPreviewTracker().begin()
}

func (m *Manager) waitVODPreviewTasks() {
	m.vodPreviewTracker().wait()
}

func (m *Manager) runVODPreviewProxy(ctx context.Context, j *vodJob) {
	defer m.vodPreviewTracker().end()
	if proxyPath, ok := m.ensureVODPreviewProxy(ctx, j); ok {
		bundleDir := filepath.Join(j.targetDir, "bundle")
		if err := recordVODPreviewProxy(bundleDir, proxyPath); err != nil {
			log.Printf("vod job %s: record preview proxy: %v", j.id, err)
		}
	}
}

// applyVODProgress maps one pipeline progress event onto the job's progress.
// The job's progress only ever grows: a stage that reports a smaller fraction
// after a later one (OCR and detection interleave per frame, for example) must
// not move the bar backwards.
func (m *Manager) applyVODProgress(jobID, stage string, done, total int) {
	start, end, message, ok := vodStageBand(stage)
	if !ok {
		return
	}
	progress := start
	if total > 0 {
		fraction := float64(done) / float64(total)
		switch {
		case math.IsNaN(fraction), fraction < 0:
			fraction = 0
		case fraction > 1:
			fraction = 1
		}
		progress = start + (end-start)*fraction
	}

	m.mu.Lock()
	current, ok := m.jobs[jobID]
	if !ok || current.Status == "completed" || current.Status == "failed" {
		m.mu.Unlock()
		return
	}
	if progress > current.Progress {
		current.Progress = progress
	}
	current.Message = message
	current.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.mu.Unlock()
	m.notifyJobChange()
}

// updateVODJob moves a running job to status without lowering its progress.
func (m *Manager) updateVODJob(jobID, status string, progress float64, message, errText string) {
	m.mu.Lock()
	current, ok := m.jobs[jobID]
	if !ok {
		m.mu.Unlock()
		return
	}
	current.Status = status
	if progress > current.Progress {
		current.Progress = progress
	}
	current.Message = message
	current.Error = errText
	current.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.mu.Unlock()
	m.notifyJobChange()
}

// failVODJob ends a job with the classified message the tray shows and the
// pipeline's full error as the detail. Progress is left where it stopped, so a
// long analysis that failed near the end does not snap back to zero.
func (m *Manager) failVODJob(jobID string, err error) {
	detail := ""
	if err != nil {
		detail = err.Error()
	}
	m.updateVODJob(jobID, "failed", 0, classifyVODError(err), detail)
}

// cancelVODJob ends a job that was stopped through its context. The detail is
// intentionally empty: the tray shows the message, and "context canceled" is
// not a failure explanation.
func (m *Manager) cancelVODJob(jobID string) {
	m.updateVODJob(jobID, "failed", 0, "解析をキャンセルしました（一時ファイルを削除しました）", "")
}

// completeVODJob publishes a finished bundle as the job's result.
func (m *Manager) completeVODJob(jobID string, result *vodpipeline.Result) {
	details := []string{fmt.Sprintf("%d ラウンド", len(result.Rounds))}
	if result.EffectiveFPS > 0 {
		details = append(details, fmt.Sprintf("fps %g で実行", result.EffectiveFPS))
	}
	if warnings := len(result.Warnings); warnings > 0 {
		details = append(details, fmt.Sprintf("警告 %d 件", warnings))
	}
	message := "解析完了（" + strings.Join(details, "・") + "）"

	m.mu.Lock()
	current, ok := m.jobs[jobID]
	if !ok {
		m.mu.Unlock()
		return
	}
	current.Status = "completed"
	current.Progress = 1
	current.Message = message
	current.Error = ""
	current.Rounds = len(result.Rounds)
	current.Warnings = append([]string(nil), result.Warnings...)
	current.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.mu.Unlock()
	m.notifyJobChange()
}

// commitVODDir swaps the finished staging directory into the library, keeping
// the previous bundle until the new one is in place and restoring it if the
// swap fails.
func commitVODDir(stageDir, targetDir string) error {
	old := targetDir + ".old"
	if err := os.RemoveAll(old); err != nil {
		return err
	}
	if _, err := os.Stat(targetDir); err == nil {
		if err := os.Rename(targetDir, old); err != nil {
			return err
		}
	}
	if err := os.Rename(stageDir, targetDir); err != nil {
		_ = os.Rename(old, targetDir)
		return err
	}
	_ = os.RemoveAll(old)
	return nil
}

// classifyVODError turns a pipeline error into the one-line message the job
// tray shows. The classified cases are the pipeline's documented failure
// stages; everything else keeps its detail in IngestJob.Error.
func classifyVODError(err error) string {
	switch {
	case err == nil:
		return "VOD の解析に失敗しました"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "解析をキャンセルしました"
	case errors.Is(err, vodpipeline.ErrNoFrames), errors.Is(err, vod.ErrNoFrames):
		return "フレームを抽出できませんでした（区間が VOD の範囲外の可能性があります）"
	case errors.Is(err, vodanalyze.ErrNoAgents):
		return "選手（エージェント）情報がありません（VLR.gg の試合ページから取り込むと渡されます）"
	case errors.Is(err, vodanalyze.ErrAlignment):
		return "ミニマップの位置合わせに失敗しました"
	case errors.Is(err, vodpipeline.ErrNoRounds):
		return "ラウンドを推定できませんでした（HUD を読み取れませんでした）"
	case errors.Is(err, vod.ErrToolNotFound),
		errors.Is(err, vod.ErrPinMissing),
		errors.Is(err, vod.ErrChecksumMismatch):
		return "解析ツール（yt-dlp / ffmpeg）の準備に失敗しました"
	case errors.Is(err, hudocr.ErrModelMissing),
		errors.Is(err, hudocr.ErrModelPinMissing),
		errors.Is(err, hudocr.ErrCharsetMissing),
		errors.Is(err, hudocr.ErrCharsetInvalid),
		errors.Is(err, infer.ErrRuntimeMissing),
		errors.Is(err, infer.ErrRuntimePinMissing),
		errors.Is(err, infer.ErrUnsupported):
		return "HUD OCR（モデル / ONNX Runtime）の準備に失敗しました"
	case errors.Is(err, vodpipeline.ErrNoMapName),
		errors.Is(err, vodreplay.ErrUnknownMap),
		errors.Is(err, vodpipeline.ErrNoMetadata):
		return "マップ情報を解決できませんでした"
	case errors.Is(err, vod.ErrInvalidURL):
		return "VOD URL が正しくありません（YouTube / Twitch の URL を指定してください）"
	case errors.Is(err, vod.ErrInvalidRange),
		errors.Is(err, vod.ErrRangeTooLong),
		errors.Is(err, vod.ErrTooManyFrames),
		errors.Is(err, vod.ErrOutputTooLarge):
		return "VOD の区間設定が正しくありません"
	case errors.Is(err, vod.ErrFPSBelowMinimum):
		return "fps は 1 以上を指定してください"
	default:
		return "VOD の解析に失敗しました"
	}
}

// vodAgentLists builds the detector's attack and defense agent slugs from the
// VLR roster of the analyzed map. Both ring colours get the same roster: one
// detector covers the whole range and the sides swap at halftime, so trusting the
// first-half side would look for the wrong five agents after it and lose
// detections (vodreplay.ErrNoPlayers). The role of a candidate comes from the ring
// colour it was found on (see minimap.ClassicalDetector), so listing every roster
// agent for both colours keeps the labels correct at the cost of extra passes.
func vodAgentLists(players []VLRPlayerInfo) (attack, defense []string) {
	seen := make(map[string]bool, len(players))
	agents := make([]string, 0, len(players))
	for _, player := range players {
		slug := normalizeVLRAgentSlug(player.Agent)
		if slug == "" || seen[slug] {
			continue
		}
		seen[slug] = true
		agents = append(agents, slug)
	}
	if len(agents) == 0 {
		return nil, nil
	}
	return append([]string(nil), agents...), append([]string(nil), agents...)
}

// VODAgentListsForMap resolves the detector's agent lists for one map of an
// inspected VLR.gg match. mapName is a slug ("ascent") or the page's display
// name ("Ascent"). ok is false when the match has no such map or the map has no
// agent roster, so a caller with a user-supplied map can report that instead of
// starting an analysis the default detector cannot run.
func VODAgentListsForMap(res *VLRInspectResult, mapName string) (attack, defense []string, ok bool) {
	if res == nil || strings.TrimSpace(mapName) == "" {
		return nil, nil, false
	}
	want := normalizeVLRMapName(mapName)
	for i := range res.Maps {
		entry := &res.Maps[i]
		if normalizeVLRMapName(entry.MapName) != want && normalizeVLRMapName(entry.MapSlug) != want {
			continue
		}
		attack, defense = vodAgentLists(entry.Players)
		if len(attack) == 0 {
			return nil, nil, false
		}
		return attack, defense, true
	}
	return nil, nil, false
}

// VLRRoundTruths converts a VLR.gg round strip into the authoritative table the
// pipeline aligns its estimated rounds to. Number and Outcome are kept as-is;
// WinnerSide maps onto rounds.VLRRoundTruth's "attacker"/"defender" vocabulary.
func VLRRoundTruths(outcomes []VLRRoundOutcome) []rounds.VLRRoundTruth {
	if len(outcomes) == 0 {
		return nil
	}
	truths := make([]rounds.VLRRoundTruth, 0, len(outcomes))
	for _, outcome := range outcomes {
		truths = append(truths, rounds.VLRRoundTruth{
			Number:     outcome.Number,
			WinnerSide: outcome.WinnerSide,
			Outcome:    outcome.Outcome,
		})
	}
	return truths
}

// VLRRoundsForMap returns one map's round strip. mapName is a slug ("ascent") or
// a display name ("Ascent").
func VLRRoundsForMap(res *VLRInspectResult, mapName string) []VLRRoundOutcome {
	if res == nil || strings.TrimSpace(mapName) == "" {
		return nil
	}
	want := normalizeVLRMapName(mapName)
	for i := range res.Maps {
		entry := &res.Maps[i]
		if normalizeVLRMapName(entry.MapName) != want && normalizeVLRMapName(entry.MapSlug) != want {
			continue
		}
		return entry.Rounds
	}
	return nil
}

// VLRRosterForMap resolves one map's Team A / Team B rosters with normalised
// agent slugs. mapName is a slug ("ascent") or a display name ("Ascent").
func VLRRosterForMap(res *VLRInspectResult, mapName string) (VLRMapRoster, bool) {
	if res == nil || strings.TrimSpace(mapName) == "" {
		return VLRMapRoster{}, false
	}
	want := normalizeVLRMapName(mapName)
	for i := range res.Maps {
		entry := &res.Maps[i]
		if normalizeVLRMapName(entry.MapName) != want && normalizeVLRMapName(entry.MapSlug) != want {
			continue
		}
		roster := VLRMapRoster{
			TeamA:              make([]VLRPlayerInfo, 0, 5),
			TeamB:              make([]VLRPlayerInfo, 0, 5),
			TeamAFirstHalfSide: entry.TeamAFirstHalfSide,
		}
		for _, player := range entry.Players {
			normalized := VLRPlayerInfo{
				Name:  player.Name,
				Team:  player.Team,
				Agent: normalizeVLRAgentSlug(player.Agent),
			}
			switch player.Team {
			case "A":
				roster.TeamA = append(roster.TeamA, normalized)
			case "B":
				roster.TeamB = append(roster.TeamB, normalized)
			}
		}
		if len(roster.TeamA) == 0 && len(roster.TeamB) == 0 {
			return VLRMapRoster{}, false
		}
		return roster, true
	}
	return VLRMapRoster{}, false
}

// vodJobTitle is the job-tray label: the caller's title, or the map and range.
func vodJobTitle(req StartVODJobRequest, mapName string) string {
	if title := strings.TrimSpace(req.Title); title != "" {
		return title
	}
	return fmt.Sprintf("%s %s–%s", mapName,
		FormatClockSec(int(req.StartSec)), FormatClockSec(int(req.EndSec)))
}

// vodJobKey is the identity of one analysis request. The same request while a
// job is active reuses that job, and across runs it reuses one library entry.
func vodJobKey(req StartVODJobRequest) string {
	fps := req.FPS
	if !finiteNumber(fps) || fps <= 0 {
		fps = 0
	}
	return strings.Join([]string{
		strings.TrimSpace(req.VODURL),
		strconv.FormatFloat(req.StartSec, 'g', -1, 64),
		strconv.FormatFloat(req.EndSec, 'g', -1, 64),
		strconv.FormatFloat(fps, 'g', -1, 64),
		strings.ToLower(strings.TrimSpace(req.MapName)),
	}, "|")
}

// vodReplayID is the deterministic library ID of one analysis request.
func vodReplayID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "vod_" + hex.EncodeToString(sum[:8])
}

// vodReplaysRoot is the directory internal/library scans for vlrr-style
// bundles, matching the local .vrf ingest path.
func (m *Manager) vodReplaysRoot() string {
	if dir := strings.TrimSpace(m.paths.DataDir); dir != "" {
		return filepath.Join(dir, "replays")
	}
	if dir := strings.TrimSpace(m.paths.VLRRReplaysDir); dir != "" {
		return dir
	}
	return ""
}

// finiteNumber reports whether v is a real number, not NaN or an infinity.
func finiteNumber(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func buildVODPreviewProxy(ctx context.Context, dataDir, rawURL, outputPath string, startSec, endSec float64) (string, error) {
	tools, err := vod.EnsureTools(ctx, dataDir)
	if err != nil {
		return "", err
	}
	if err := vod.BuildPreviewProxyFromURL(ctx, tools.YTDLP, tools.FFmpeg, rawURL, outputPath, startSec, endSec-startSec); err != nil {
		return "", err
	}
	return outputPath, nil
}

func (m *Manager) ensureVODPreviewProxy(ctx context.Context, j *vodJob) (string, bool) {
	if j == nil {
		return "", false
	}
	dataDir := strings.TrimSpace(m.paths.DataDir)
	if dataDir == "" || strings.TrimSpace(j.req.VODURL) == "" {
		return "", false
	}
	dir := filepath.Join(dataDir, "vod_previews")
	out := filepath.Join(dir, vodPreviewKey(j.replayID)+".mp4")
	if info, err := os.Stat(out); err == nil && !info.IsDir() && info.Size() > 0 {
		return out, true
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("vod job %s: preview proxy directory: %v", j.id, err)
		return "", false
	}
	buildCtx, cancel := context.WithTimeout(ctx, vodPreviewProxyTimeout)
	defer cancel()
	if _, err := vodPreviewProxyBuilder(buildCtx, dataDir, j.req.VODURL, out, j.req.StartSec, j.req.EndSec); err != nil {
		log.Printf("vod job %s: preview proxy not generated: %v", j.id, err)
		return "", false
	}
	info, err := os.Stat(out)
	if err != nil || info.IsDir() || info.Size() == 0 {
		log.Printf("vod job %s: preview proxy was not written to %s", j.id, out)
		return "", false
	}
	return out, true
}

func vodPreviewKey(id string) string {
	key := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
			return r
		default:
			return '_'
		}
	}, strings.TrimSpace(id))
	if key == "" {
		return "preview"
	}
	return key
}

func recordVODPreviewProxy(bundleDir, proxyPath string) error {
	path := filepath.Join(bundleDir, "replay.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	doc := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	value, err := json.Marshal(proxyPath)
	if err != nil {
		return err
	}
	doc["sourceVodProxyFile"] = value
	updated, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, updated, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
