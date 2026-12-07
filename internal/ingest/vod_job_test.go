package ingest

// Tests for the local VOD analysis job. Every test injects the pipeline
// through Manager.vodRunner, so none of them needs a VOD, yt-dlp, ffmpeg, a
// model or a network.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/rounds"
	"github.com/sitne/vlreplay/internal/vod"
	"github.com/sitne/vlreplay/internal/vodanalyze"
	"github.com/sitne/vlreplay/internal/vodpipeline"
)

// testVODRequest is a complete request; the fake runner ignores the URL.
func testVODRequest() StartVODJobRequest {
	return StartVODJobRequest{
		VODURL:   "https://www.youtube.com/watch?v=abc123",
		StartSec: 60,
		EndSec:   180,
		FPS:      2,
		MapName:  "ascent",
	}
}

// writeVODTestBundle writes the minimum a library scan needs: replay.json with
// a mapUrl and at least one round, plus the summary.json vodreplay emits.
func writeVODTestBundle(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	const replay = `{
  "version": 7,
  "replayId": "vod-test",
  "mapUrl": "/Game/Maps/Ascent/Ascent",
  "durationMs": 90000,
  "players": [],
  "rounds": [
    {
      "index": 0,
      "roundNumber": 0,
      "resetMs": 0,
      "startMs": 0,
      "buyEndMs": 30000,
      "endMs": 90000,
      "scoreAttackerStart": 0,
      "scoreDefenderStart": 0
    }
  ]
}`
	const summary = `{
  "version": 7,
  "replayId": "vod-test",
  "mapUrl": "/Game/Maps/Ascent/Ascent",
  "mapName": "Ascent",
  "durationMs": 90000,
  "roundCount": 1,
  "playerCount": 0
}`
	if err := os.WriteFile(filepath.Join(dir, "replay.json"), []byte(replay), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "summary.json"), []byte(summary), 0o644)
}

// waitVODStatus polls until the job reaches status, returning the snapshot.
func waitVODStatus(t *testing.T, mgr *Manager, jobID, status string) *IngestJob {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		job, err := mgr.GetJob(jobID)
		if err != nil {
			t.Fatalf("GetJob(%s): %v", jobID, err)
		}
		if job.Status == status {
			return job
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s: status=%q message=%q error=%q",
				status, job.Status, job.Message, job.Error)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestStartVODJobCompletesAndRegistersBundle covers the success path: the
// pipeline runs with the request as its options, the staged bundle is moved to
// the directory internal/library scans, and the job reports completion.
func TestStartVODJobCompletesAndRegistersBundle(t *testing.T) {
	dataDir := t.TempDir()
	mgr := NewManager(config.Paths{DataDir: dataDir})
	req := testVODRequest()

	var calls int32
	options := make(chan vodpipeline.Options, 1)
	mgr.vodRunner = func(ctx context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
		atomic.AddInt32(&calls, 1)
		options <- opts
		opts.Progress(vodpipeline.StageTools, 1, 1)
		opts.Progress(vodpipeline.StageExtract, 100, 100)
		opts.Progress(vodpipeline.StageOCR, 1, 2)
		opts.Progress(vodpipeline.StageDetect, 2, 2)
		opts.Progress(vodpipeline.StageRounds, 1, 1)
		opts.Progress(vodpipeline.StageWrite, 1, 1)
		if err := writeVODTestBundle(opts.BundleDir); err != nil {
			return nil, err
		}
		return &vodpipeline.Result{
			BundleDir: opts.BundleDir,
			Rounds:    make([]rounds.Round, 2),
			Warnings:  []string{"one warning"},
		}, nil
	}

	job, err := mgr.StartVODJob(req)
	if err != nil {
		t.Fatalf("StartVODJob: %v", err)
	}
	if job.Kind != KindVOD || job.ReplayID == "" || job.Status != "queued" {
		t.Fatalf("unexpected queued job: %+v", job)
	}

	done := waitVODStatus(t, mgr, job.JobID, "completed")
	if done.Progress != 1 {
		t.Errorf("progress = %v, want 1", done.Progress)
	}
	if done.Rounds != 2 {
		t.Errorf("rounds = %d, want 2", done.Rounds)
	}
	if len(done.Warnings) != 1 {
		t.Errorf("warnings = %v, want the pipeline warning", done.Warnings)
	}
	if done.ReplayID != job.ReplayID {
		t.Errorf("replay ID changed from %q to %q", job.ReplayID, done.ReplayID)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("pipeline ran %d times, want 1", got)
	}

	opts := <-options
	if opts.URL != req.VODURL || opts.StartSec != req.StartSec ||
		opts.EndSec != req.EndSec || opts.FPS != req.FPS || opts.MapName != req.MapName {
		t.Errorf("pipeline options do not carry the request: %+v", opts)
	}
	if opts.MaxWindowSeconds != vodpipeline.DefaultWindowSeconds {
		t.Errorf("MaxWindowSeconds = %v, want the long-range default %v", opts.MaxWindowSeconds, vodpipeline.DefaultWindowSeconds)
	}
	if opts.ReplayID != job.ReplayID {
		t.Errorf("pipeline ReplayID = %q, want %q", opts.ReplayID, job.ReplayID)
	}
	if !strings.Contains(opts.BundleDir, job.ReplayID+".building") {
		t.Errorf("pipeline BundleDir = %q, want the job's staging directory", opts.BundleDir)
	}
	if opts.Store == nil {
		t.Error("pipeline options carry no asset store")
	}

	bundleDir := filepath.Join(dataDir, "replays", job.ReplayID, "bundle")
	if _, err := os.Stat(filepath.Join(bundleDir, "replay.json")); err != nil {
		t.Fatalf("finished bundle missing from the library directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "replays", job.ReplayID+".building")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("staging directory was left behind: %v", err)
	}

	items, err := library.NewStore(config.Paths{DataDir: dataDir}).ListReplays()
	if err != nil {
		t.Fatalf("ListReplays: %v", err)
	}
	found := false
	for _, item := range items {
		if item.ID == job.ReplayID {
			found = true
			if item.Source != library.SourceVLRR || item.RoundCount != 1 {
				t.Errorf("library item = %+v, want a one-round vlrr bundle", item)
			}
		}
	}
	if !found {
		t.Fatalf("library does not list the finished VOD bundle %q: %+v", job.ReplayID, items)
	}
}

// TestVODJobReportsTheEffectiveFPS checks the completion message and the job
// warnings when the extraction lowered the rate to fit its frame budget.
func TestVODJobReportsTheEffectiveFPS(t *testing.T) {
	dataDir := t.TempDir()
	mgr := NewManager(config.Paths{DataDir: dataDir})
	const warning = "the 4500s range at 2 fps would need 9000 frames (limit 6000); sampling at 1 fps instead"
	mgr.vodRunner = func(ctx context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
		if err := writeVODTestBundle(opts.BundleDir); err != nil {
			return nil, err
		}
		return &vodpipeline.Result{
			BundleDir:    opts.BundleDir,
			Rounds:       make([]rounds.Round, 2),
			Warnings:     []string{warning},
			EffectiveFPS: 1,
		}, nil
	}

	job, err := mgr.StartVODJob(testVODRequest())
	if err != nil {
		t.Fatalf("StartVODJob: %v", err)
	}
	done := waitVODStatus(t, mgr, job.JobID, "completed")
	if !strings.Contains(done.Message, "fps 1 で実行") {
		t.Errorf("message = %q, want the effective rate", done.Message)
	}
	if !strings.Contains(done.Message, "警告 1 件") {
		t.Errorf("message = %q, want the warning count", done.Message)
	}
	if len(done.Warnings) != 1 || done.Warnings[0] != warning {
		t.Errorf("warnings = %v, want the fps note", done.Warnings)
	}
}

// TestVODAgentListsBuildsTheDetectorLists checks the roster translation: every
// agent of the map is listed for both ring colours, duplicates are collapsed
// and an absent roster stays absent so the pipeline's ErrNoAgents is visible.
func TestVODAgentListsBuildsTheDetectorLists(t *testing.T) {
	attack, defense := vodAgentLists([]VLRPlayerInfo{
		{Name: "a1", Team: "A", Agent: "jett"},
		{Name: "a2", Team: "A", Agent: " Omen "},
		{Name: "a3", Team: "A", Agent: "KAY/O"},
		{Name: "b1", Team: "B", Agent: "sova"},
		{Name: "b2", Team: "B", Agent: "jett"}, // both teams play Jett
		{Name: "b3", Team: "B", Agent: ""},
	})
	want := []string{"jett", "omen", "kayo", "sova"}
	if !reflect.DeepEqual(attack, want) {
		t.Errorf("attack = %v, want %v", attack, want)
	}
	if !reflect.DeepEqual(defense, want) {
		t.Errorf("defense = %v, want %v", defense, want)
	}

	for name, players := range map[string][]VLRPlayerInfo{
		"no roster": nil,
		"empty":     {},
		"no agents": {{Name: "a1", Team: "A"}, {Name: "b1", Team: "B", Agent: "  "}},
	} {
		if attack, defense := vodAgentLists(players); attack != nil || defense != nil {
			t.Errorf("%s: lists = (%v, %v), want nil so the pipeline reports ErrNoAgents", name, attack, defense)
		}
	}
}

// TestVODAgentListsForMapResolvesTheRoster covers the lookup a caller with a
// user-supplied map uses (the CLI's --vlr): the map is found by slug or display
// name, and ok is false when the map is absent or has no roster.
func TestVODAgentListsForMapResolvesTheRoster(t *testing.T) {
	res := &VLRInspectResult{Maps: []VLRMapInfo{
		{MapIndex: 1, MapSlug: "lotus", MapName: "Lotus", Players: []VLRPlayerInfo{{Agent: "omen"}}},
		{MapIndex: 2, MapSlug: "ascent", MapName: "Ascent", Players: []VLRPlayerInfo{
			{Team: "A", Agent: "jett"},
			{Team: "B", Agent: "sova"},
		}},
		{MapIndex: 3, MapSlug: "bind", MapName: "Bind"},
	}}
	want := []string{"jett", "sova"}
	attack, defense, ok := VODAgentListsForMap(res, "ascent")
	if !ok || !reflect.DeepEqual(attack, want) || !reflect.DeepEqual(defense, want) {
		t.Fatalf("ascent = (%v, %v, %v), want the roster in both lists", attack, defense, ok)
	}
	if _, _, ok := VODAgentListsForMap(res, "ASCENT"); !ok {
		t.Error("the display name did not resolve the map")
	}
	if _, _, ok := VODAgentListsForMap(res, "bind"); ok {
		t.Error("a map without a roster must not report ok")
	}
	if _, _, ok := VODAgentListsForMap(res, "haven"); ok {
		t.Error("a map that is not in the match must not report ok")
	}
	if _, _, ok := VODAgentListsForMap(nil, "ascent"); ok {
		t.Error("a nil match must not report ok")
	}
	if _, _, ok := VODAgentListsForMap(res, "  "); ok {
		t.Error("an empty map must not report ok")
	}
}

// TestVLRRosterForMapKeepsTheTeamsApart is the V5 baseline: Team A and Team B
// arrive as separate lists, not one flat roster.
func TestVLRRosterForMapKeepsTheTeamsApart(t *testing.T) {
	res := &VLRInspectResult{Maps: []VLRMapInfo{
		{MapIndex: 1, MapSlug: "ascent", MapName: "Ascent", TeamAFirstHalfSide: "attacker", Players: []VLRPlayerInfo{
			{Name: "a1", Team: "A", Agent: "jett"},
			{Name: "a2", Team: "A", Agent: " Omen "},
			{Name: "a3", Team: "A", Agent: "KAY/O"},
			{Name: "b1", Team: "B", Agent: "sova"},
			{Name: "b2", Team: "B", Agent: "killjoy"},
			{Name: "c1", Agent: "sage"},
		}},
	}}

	roster, ok := VLRRosterForMap(res, "ascent")
	if !ok {
		t.Fatal("VLRRosterForMap = false, want the map")
	}
	if roster.TeamAFirstHalfSide != "attacker" {
		t.Errorf("TeamAFirstHalfSide = %q, want attacker", roster.TeamAFirstHalfSide)
	}
	if want := []string{"jett", "omen", "kayo"}; !reflect.DeepEqual(agentSlugs(roster.TeamA), want) {
		t.Errorf("TeamA agents = %v, want %v", agentSlugs(roster.TeamA), want)
	}
	if want := []string{"sova", "killjoy"}; !reflect.DeepEqual(agentSlugs(roster.TeamB), want) {
		t.Errorf("TeamB agents = %v, want %v", agentSlugs(roster.TeamB), want)
	}
	if roster.TeamA[0].Name != "a1" {
		t.Errorf("TeamA[0].Name = %q, want a1", roster.TeamA[0].Name)
	}
	for _, player := range append(append([]VLRPlayerInfo(nil), roster.TeamA...), roster.TeamB...) {
		if player.Name == "c1" {
			t.Error("a player without a VLR team leaked into the team rosters")
		}
	}
}

// TestStartVODJobPassesTheVLRRosterToThePipeline is the fix for the real VOD
// run that always failed with vodanalyze.ErrNoAgents: the request's VLR roster
// reaches the pipeline options as the detector's agent lists.
func TestStartVODJobPassesTheVLRRosterToThePipeline(t *testing.T) {
	dataDir := t.TempDir()
	mgr := NewManager(config.Paths{DataDir: dataDir})
	req := testVODRequest()
	req.Players = []VLRPlayerInfo{
		{Name: "a1", Team: "A", Agent: "jett"},
		{Name: "a2", Team: "A", Agent: "omen"},
		{Name: "b1", Team: "B", Agent: "sova"},
		{Name: "b2", Team: "B", Agent: "omen"},
	}

	options := make(chan vodpipeline.Options, 1)
	mgr.vodRunner = func(ctx context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
		options <- opts
		if err := writeVODTestBundle(opts.BundleDir); err != nil {
			return nil, err
		}
		return &vodpipeline.Result{BundleDir: opts.BundleDir, Rounds: make([]rounds.Round, 1)}, nil
	}

	job, err := mgr.StartVODJob(req)
	if err != nil {
		t.Fatalf("StartVODJob: %v", err)
	}
	waitVODStatus(t, mgr, job.JobID, "completed")

	opts := <-options
	want := []string{"jett", "omen", "sova"}
	if !reflect.DeepEqual(opts.AttackAgents, want) {
		t.Errorf("AttackAgents = %v, want %v", opts.AttackAgents, want)
	}
	if !reflect.DeepEqual(opts.DefenseAgents, want) {
		t.Errorf("DefenseAgents = %v, want %v", opts.DefenseAgents, want)
	}
}

// TestStartVODJobClassifiesFailures pins the four documented pipeline failure
// stages to a message the job tray can show while the full error stays on the
// job's error field.
func TestStartVODJobClassifiesFailures(t *testing.T) {
	cases := []struct {
		name        string
		err         error
		wantMessage string
		wantDetail  string
	}{
		{
			name:        "tools",
			err:         fmt.Errorf("vodpipeline: resolve VOD tools: %w", vod.ErrToolNotFound),
			wantMessage: "解析ツール",
			wantDetail:  "external tool not found",
		},
		{
			name:        "no frames",
			err:         fmt.Errorf("%w: the range produced no frames", vodpipeline.ErrNoFrames),
			wantMessage: "フレームを抽出できませんでした",
			wantDetail:  "no frames",
		},
		{
			name:        "no agents",
			err:         fmt.Errorf("vodpipeline: analyze VOD frames: %w", vodanalyze.ErrNoAgents),
			wantMessage: "エージェント",
			wantDetail:  "agent",
		},
		{
			name:        "alignment",
			err:         fmt.Errorf("vodpipeline: analyze VOD frames: %w", vodanalyze.ErrAlignment),
			wantMessage: "位置合わせ",
			wantDetail:  "alignment failed",
		},
		{
			name:        "no rounds",
			err:         fmt.Errorf("%w: 0 HUD observations", vodpipeline.ErrNoRounds),
			wantMessage: "ラウンドを推定できませんでした",
			wantDetail:  "no rounds",
		},
		{
			name:        "fps below minimum",
			err:         fmt.Errorf("vodpipeline: extract VOD frames: %w", vod.ErrFPSBelowMinimum),
			wantMessage: "fps は 1 以上",
			wantDetail:  "below the minimum",
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			dataDir := t.TempDir()
			mgr := NewManager(config.Paths{DataDir: dataDir})
			mgr.vodRunner = func(context.Context, vodpipeline.Options) (*vodpipeline.Result, error) {
				return nil, test.err
			}

			job, err := mgr.StartVODJob(testVODRequest())
			if err != nil {
				t.Fatalf("StartVODJob: %v", err)
			}
			failed := waitVODStatus(t, mgr, job.JobID, "failed")
			if !strings.Contains(failed.Message, test.wantMessage) {
				t.Errorf("message = %q, want it to contain %q", failed.Message, test.wantMessage)
			}
			if !strings.Contains(failed.Error, test.wantDetail) {
				t.Errorf("error = %q, want it to contain %q", failed.Error, test.wantDetail)
			}
			if _, err := os.Stat(filepath.Join(dataDir, "replays", job.ReplayID+".building")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("failed job left its staging directory behind: %v", err)
			}
			if _, err := os.Stat(filepath.Join(dataDir, "replays", job.ReplayID)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("failed job published a bundle: %v", err)
			}
		})
	}
}

// TestCancelVODJobStopsAndRemovesPartialBundle cancels a running analysis and
// checks the job stops, reports the cancellation and leaves neither the staging
// directory nor a library entry.
func TestCancelVODJobStopsAndRemovesPartialBundle(t *testing.T) {
	dataDir := t.TempDir()
	mgr := NewManager(config.Paths{DataDir: dataDir})
	started := make(chan struct{})

	mgr.vodRunner = func(ctx context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
		if err := os.MkdirAll(opts.BundleDir, 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(opts.BundleDir, "replay.json"), []byte(`{"partial":true}`), 0o644); err != nil {
			return nil, err
		}
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}

	job, err := mgr.StartVODJob(testVODRequest())
	if err != nil {
		t.Fatalf("StartVODJob: %v", err)
	}
	<-started
	if err := mgr.CancelVODJob(job.JobID); err != nil {
		t.Fatalf("CancelVODJob: %v", err)
	}

	failed := waitVODStatus(t, mgr, job.JobID, "failed")
	if !strings.Contains(failed.Message, "キャンセル") {
		t.Errorf("message = %q, want a cancellation message", failed.Message)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "replays", job.ReplayID+".building")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("cancelled job left its staging directory behind: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "replays", job.ReplayID)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("cancelled job published a bundle: %v", err)
	}
	if items, err := library.NewStore(config.Paths{DataDir: dataDir}).ListReplays(); err == nil {
		for _, item := range items {
			if item.ID == job.ReplayID {
				t.Errorf("cancelled job is listed in the library: %+v", item)
			}
		}
	}

	// Cancelling a finished job is a no-op, not an error.
	if err := mgr.CancelVODJob(job.JobID); err != nil {
		t.Errorf("CancelVODJob on a finished job = %v, want nil", err)
	}
}

// TestVODJobProgressIsMonotonic feeds the job out-of-order stage reports and
// checks its published progress never decreases.
func TestVODJobProgressIsMonotonic(t *testing.T) {
	dataDir := t.TempDir()
	mgr := NewManager(config.Paths{DataDir: dataDir})

	steps := []struct {
		stage string
		done  int
		total int
	}{
		{vodpipeline.StageTools, 0, 0},
		{vodpipeline.StageTools, 1, 1},
		{vodpipeline.StageExtract, 50, 100},
		{vodpipeline.StageDetect, 2, 10},
		{vodpipeline.StageExtract, 10, 100}, // a late, smaller extract report
		{vodpipeline.StageOCR, 3, 10},
		{vodpipeline.StageRounds, 0, 1},
		{vodpipeline.StageDetect, 10, 10},
		{vodpipeline.StageWrite, 0, 1},
		{vodpipeline.StageWrite, 1, 1},
	}
	stepReady := make(chan struct{})
	stepAck := make(chan struct{})
	mgr.vodRunner = func(ctx context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
		for _, step := range steps {
			opts.Progress(step.stage, step.done, step.total)
			stepReady <- struct{}{}
			<-stepAck
		}
		if err := writeVODTestBundle(opts.BundleDir); err != nil {
			return nil, err
		}
		return &vodpipeline.Result{BundleDir: opts.BundleDir, Rounds: make([]rounds.Round, 1)}, nil
	}

	job, err := mgr.StartVODJob(testVODRequest())
	if err != nil {
		t.Fatalf("StartVODJob: %v", err)
	}
	last := job.Progress
	for i := range steps {
		<-stepReady
		current, err := mgr.GetJob(job.JobID)
		if err != nil {
			t.Fatalf("GetJob: %v", err)
		}
		if current.Progress < last {
			t.Fatalf("progress went backwards at step %d: %v -> %v", i, last, current.Progress)
		}
		last = current.Progress
		stepAck <- struct{}{}
	}

	done := waitVODStatus(t, mgr, job.JobID, "completed")
	if done.Progress != 1 {
		t.Errorf("completed progress = %v, want 1", done.Progress)
	}
}

// TestStartVODJobValidatesInput pins the synchronous validation: a job is
// never queued without a URL, a usable range, a map name or a data directory.
func TestStartVODJobValidatesInput(t *testing.T) {
	cases := []struct {
		name  string
		paths config.Paths
		req   StartVODJobRequest
	}{
		{
			name:  "missing URL",
			paths: config.Paths{DataDir: t.TempDir()},
			req:   StartVODJobRequest{StartSec: 0, EndSec: 60, MapName: "ascent"},
		},
		{
			name:  "empty range",
			paths: config.Paths{DataDir: t.TempDir()},
			req:   StartVODJobRequest{VODURL: "https://youtu.be/abc123", StartSec: 60, EndSec: 60, MapName: "ascent"},
		},
		{
			name:  "missing map",
			paths: config.Paths{DataDir: t.TempDir()},
			req:   StartVODJobRequest{VODURL: "https://youtu.be/abc123", StartSec: 0, EndSec: 60},
		},
		{
			name:  "missing data directory",
			paths: config.Paths{},
			req:   testVODRequest(),
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			mgr := NewManager(test.paths)
			var calls int32
			mgr.vodRunner = func(context.Context, vodpipeline.Options) (*vodpipeline.Result, error) {
				atomic.AddInt32(&calls, 1)
				return nil, errors.New("must not run")
			}
			if _, err := mgr.StartVODJob(test.req); err == nil {
				t.Fatal("StartVODJob accepted an invalid request")
			}
			if got := atomic.LoadInt32(&calls); got != 0 {
				t.Errorf("pipeline ran %d times for an invalid request", got)
			}
		})
	}
}

// TestVODJobDoubleStartJoinsActiveJob submits the same analysis twice and
// requires the second call to join the active job rather than start a second
// runner.
func TestVODJobDoubleStartJoinsActiveJob(t *testing.T) {
	dataDir := t.TempDir()
	mgr := NewManager(config.Paths{DataDir: dataDir})
	started := make(chan struct{})
	release := make(chan struct{})
	var calls int32

	mgr.vodRunner = func(ctx context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
		atomic.AddInt32(&calls, 1)
		close(started)
		<-release
		if err := writeVODTestBundle(opts.BundleDir); err != nil {
			return nil, err
		}
		return &vodpipeline.Result{BundleDir: opts.BundleDir, Rounds: make([]rounds.Round, 1)}, nil
	}

	first, err := mgr.StartVODJob(testVODRequest())
	if err != nil {
		t.Fatalf("first StartVODJob: %v", err)
	}
	<-started
	second, err := mgr.StartVODJob(testVODRequest())
	if err != nil {
		t.Fatalf("second StartVODJob: %v", err)
	}
	if second.JobID != first.JobID {
		t.Errorf("second submit started job %q, want the active job %q", second.JobID, first.JobID)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("pipeline ran %d times for a double submit, want 1", got)
	}

	close(release)
	waitVODStatus(t, mgr, first.JobID, "completed")
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("pipeline ran %d times, want 1", got)
	}

	// Once the job finished, the same request may run again; it reuses the
	// library ID rather than creating a second entry.
	var secondCalls int32
	mgr.vodRunner = func(ctx context.Context, opts vodpipeline.Options) (*vodpipeline.Result, error) {
		atomic.AddInt32(&secondCalls, 1)
		if err := writeVODTestBundle(opts.BundleDir); err != nil {
			return nil, err
		}
		return &vodpipeline.Result{BundleDir: opts.BundleDir, Rounds: make([]rounds.Round, 1)}, nil
	}
	third, err := mgr.StartVODJob(testVODRequest())
	if err != nil {
		t.Fatalf("third StartVODJob: %v", err)
	}
	if third.JobID == first.JobID {
		t.Errorf("a finished job ID was reused: %q", third.JobID)
	}
	if third.ReplayID != first.ReplayID {
		t.Errorf("replay ID = %q, want the same library entry %q", third.ReplayID, first.ReplayID)
	}
	finished := waitVODStatus(t, mgr, third.JobID, "completed")
	items, err := library.NewStore(config.Paths{DataDir: dataDir}).ListReplays()
	if err != nil {
		t.Fatalf("ListReplays: %v", err)
	}
	matches := 0
	for _, item := range items {
		if item.ID == finished.ReplayID {
			matches++
		}
	}
	if matches != 1 {
		t.Errorf("library lists %d entries for %q, want 1", matches, finished.ReplayID)
	}
}
