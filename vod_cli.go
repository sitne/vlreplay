package main

// `vlreplay vod` — the fail-loud command-line front end for local VOD analysis.
//
// The command is deliberately not a thin wrapper around internal/vodpipeline's
// Go API: it exists so an operator can see, after a failure, which stage broke,
// why, what yt-dlp or ffmpeg said, and where the diagnostic log is. Every
// failure therefore has a classified exit code, a one-line "FAILED at <stage>"
// on stderr, the tail of the child tool output, and a log file that survives the
// process.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/hudocr"
	"github.com/sitne/vlreplay/internal/infer"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/minimap"
	"github.com/sitne/vlreplay/internal/rounds"
	"github.com/sitne/vlreplay/internal/vod"
	"github.com/sitne/vlreplay/internal/vodanalyze"
	"github.com/sitne/vlreplay/internal/vodpipeline"
	"github.com/sitne/vlreplay/internal/vodreplay"
)

// Exit codes. The pipeline's failures are classified with errors.Is/errors.As,
// never by matching message text. 1 is reserved for failures the classification
// does not know (network errors, a broken bundle directory, inspection errors).
const (
	vodExitOK        = 0
	vodExitFailure   = 1
	vodExitUsage     = 2
	vodExitTools     = 3
	vodExitExtract   = 4
	vodExitAlign     = 5
	vodExitRounds    = 6
	vodExitWrite     = 7
	vodDefaultFPS    = 2.0
	vodMaxFPS        = 5.0
	vodMinFPS        = 1.0
	vodDiagTailLines = 20
)

const vodUsage = `vlreplay vod — local VOD analysis

Usage:
  vlreplay vod inspect <vlr-url> [--json]
  vlreplay vod analyze --url <vod-url> --map <name> --start <M:SS|seconds> --end <M:SS|seconds> [--vlr <vlr-url>] [--fps 1-5] [--window <seconds>] [--title <label>] [--out DIR] [--json]
  vlreplay vod help

Commands:
  inspect   Fetch a VLR.gg match page and print its maps, scores, VOD URLs and
            the inferred analysis range for each map.
  analyze   Extract, OCR, detect, estimate rounds and write a replay bundle.

analyze flags:
  --url     YouTube or Twitch VOD URL (required)
  --map     Map slug, for example "ascent" (required)
  --start   Range start on the VOD clock: 90, 1:30 or 1:02:03 (required)
  --end     Range end, same format as --start (required)
  --vlr     VLR.gg match URL whose roster for --map supplies the agents the
            minimap detector looks for
  --fps     Sampling rate, 1-5 (default 2)
  --window  Longest analysis window in seconds (default 1800); a longer range
            is split into contiguous windows, 0 analyzes it as one window
  --title   Label shown in the diagnostic log and summary
  --out     Bundle directory (default <DataDir>/replays/<replayId>); an
            existing directory must be empty
  --json    Print exactly one JSON object on stdout

inspect flags:
  --json    Print exactly one JSON object on stdout

Exit codes:
  0  success
  1  unclassified failure (including inspect fetch/parse errors)
  2  usage / invalid arguments
  3  tool preparation failed (yt-dlp, ffmpeg, OCR model / ONNX Runtime)
  4  frame extraction failed (invalid range, no frames, budget or timeout exceeded)
  5  minimap alignment failed
  6  round estimation failed (no rounds / unreadable HUD)
  7  bundle write failed (empty roster, unknown map, filesystem)
`

const vodInspectUsage = `vlreplay vod inspect — print a VLR.gg match's maps, scores, VOD URLs and ranges

Usage:
  vlreplay vod inspect <vlr-url> [--json]

Exit codes: 0 success, 1 fetch/parse failure, 2 usage.
`

const vodAnalyzeUsage = `vlreplay vod analyze — analyze a VOD range and write a replay bundle

Usage:
  vlreplay vod analyze --url <vod-url> --map <name> --start <M:SS|seconds> --end <M:SS|seconds> [--vlr <vlr-url>] [--fps 1-5] [--window <seconds>] [--title <label>] [--out DIR] [--json]

Required:
  --url     YouTube or Twitch VOD URL
  --map     Map slug, for example "ascent"
  --start   Range start on the VOD clock: 90, 1:30 or 1:02:03
  --end     Range end, same format as --start

Optional:
  --vlr     VLR.gg match URL; its roster for --map supplies the agents the
            minimap detector looks for. Without it the analysis stops at the
            missing agent list (exit 5).
  --fps     Sampling rate, 1-5 (default 2)
  --window  Longest analysis window in seconds (default 1800); a longer range
            is split into contiguous windows, 0 analyzes it as one window
  --title   Label shown in the diagnostic log and summary
  --out     Bundle directory (default <DataDir>/replays/<replayId>); an
            existing directory must be empty
  --json    Print exactly one JSON object on stdout

Every stage line, failure reason and the diagnostic log path go to stderr.
`

// vodCLIDeps are the seams the tests replace. The zero value is completed by
// withDefaults so a test only has to override what it exercises.
type vodCLIDeps struct {
	resolvePaths func() config.Paths
	inspectVLR   func(config.Paths, string) (*ingest.VLRInspectResult, error)
	runPipeline  func(context.Context, vodpipeline.Options) (*vodpipeline.Result, error)
	now          func() time.Time
	stdout       io.Writer
	stderr       io.Writer
}

// defaultVODCLIDeps is the production wiring used by main.
func defaultVODCLIDeps() vodCLIDeps {
	return vodCLIDeps{
		resolvePaths: bootstrapPaths,
		inspectVLR: func(_ config.Paths, rawURL string) (*ingest.VLRInspectResult, error) {
			return ingest.NewManager(config.Paths{}).InspectVLR(rawURL)
		},
		runPipeline: vodpipeline.Run,
		now:         time.Now,
		stdout:      os.Stdout,
		stderr:      os.Stderr,
	}
}

// withDefaults fills every nil seam. It keeps a test focused on one behaviour
// from panicking on the others.
func (d vodCLIDeps) withDefaults() vodCLIDeps {
	if d.resolvePaths == nil {
		d.resolvePaths = bootstrapPaths
	}
	if d.inspectVLR == nil {
		d.inspectVLR = func(_ config.Paths, rawURL string) (*ingest.VLRInspectResult, error) {
			return ingest.NewManager(config.Paths{}).InspectVLR(rawURL)
		}
	}
	if d.runPipeline == nil {
		d.runPipeline = vodpipeline.Run
	}
	if d.now == nil {
		d.now = time.Now
	}
	if d.stdout == nil {
		d.stdout = os.Stdout
	}
	if d.stderr == nil {
		d.stderr = os.Stderr
	}
	return d
}

// runVODCLI dispatches the `vod` subcommands and returns the process exit code.
func runVODCLI(args []string, deps vodCLIDeps) int {
	deps = deps.withDefaults()
	if len(args) == 0 {
		fmt.Fprint(deps.stderr, vodUsage)
		return vodExitUsage
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprint(deps.stdout, vodUsage)
		return vodExitOK
	case "inspect":
		return runVODInspect(args[1:], deps)
	case "analyze":
		return runVODAnalyze(args[1:], deps)
	default:
		fmt.Fprintf(deps.stderr, "FAILED at usage: unknown vod subcommand %q\n\n", args[0])
		fmt.Fprint(deps.stderr, vodUsage)
		return vodExitUsage
	}
}

// runVODInspect prints one VLR.gg match. A parse failure is loud and non-zero;
// a map without a VOD URL is a warning, because that is a valid match page.
func runVODInspect(args []string, deps vodCLIDeps) int {
	jsonOut := vodJSONRequested(args)
	fs := flag.NewFlagSet("vlreplay vod inspect", flag.ContinueOnError)
	fs.SetOutput(deps.stderr)
	fs.Usage = func() { fmt.Fprint(deps.stderr, vodInspectUsage) }
	asJSON := fs.Bool("json", false, "print one JSON object on stdout")
	// Go's flag package stops at the first positional argument, but the
	// documented form is `inspect <vlr-url> [--json]`. Separate the one
	// positional URL from the boolean flags so both orders work.
	flagArgs, positional := splitVODInspectArgs(args)
	if err := fs.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return vodExitOK
		}
		return vodUsageFailure(deps, jsonOut, "invalid inspect flags: %v", err)
	}
	if len(positional) != 1 {
		fmt.Fprint(deps.stderr, vodInspectUsage)
		return vodUsageFailure(deps, jsonOut, "inspect needs exactly one VLR.gg match URL")
	}
	if strings.TrimSpace(positional[0]) == "" {
		return vodUsageFailure(deps, jsonOut, "the VLR.gg match URL is empty")
	}

	rawURL := strings.TrimSpace(positional[0])
	fmt.Fprintf(deps.stderr, "[inspect] start %s\n", rawURL)
	started := deps.now()
	result, err := deps.inspectVLR(config.Paths{}, rawURL)
	elapsed := deps.now().Sub(started).Seconds()
	if err != nil {
		fmt.Fprintf(deps.stderr, "[inspect] failed %.1fs\n", elapsed)
		fmt.Fprintf(deps.stderr, "FAILED at inspect: %v\n", err)
		if jsonOut {
			writeVODFailureJSON(deps.stdout, "inspect", err.Error(), "")
		}
		return vodExitFailure
	}
	if result == nil {
		fmt.Fprintf(deps.stderr, "[inspect] failed %.1fs\n", elapsed)
		err := errors.New("VLR.gg inspection returned no result")
		fmt.Fprintf(deps.stderr, "FAILED at inspect: %v\n", err)
		if jsonOut {
			writeVODFailureJSON(deps.stdout, "inspect", err.Error(), "")
		}
		return vodExitFailure
	}
	fmt.Fprintf(deps.stderr, "[inspect] done %.1fs (%d maps)\n", elapsed, len(result.Maps))

	out := buildVODInspectOutput(result)
	for _, m := range out.Maps {
		if m.VODURL == "" {
			fmt.Fprintf(deps.stderr, "[inspect] warning: map %d %q has no VOD URL\n", m.MapIndex, m.MapName)
		}
	}
	if *asJSON {
		writeVODJSON(deps.stdout, out)
		return vodExitOK
	}
	writeVODInspectText(deps.stdout, out)
	return vodExitOK
}

// splitVODInspectArgs separates inspect's positional URL from its boolean
// flags. inspect has no value-taking flags today; if one is added, this helper
// must learn its arity.
func splitVODInspectArgs(args []string) (flagArgs, positional []string) {
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			flagArgs = append(flagArgs, arg)
		} else {
			positional = append(positional, arg)
		}
	}
	return flagArgs, positional
}

// vodInspectOutput is the stable JSON/text shape of `vod inspect`. It extends
// the ingest payload with the inferred range, which is the part an operator
// needs before running analyze.
type vodInspectOutput struct {
	MatchID string          `json:"matchId"`
	URL     string          `json:"url"`
	Event   string          `json:"event"`
	Series  string          `json:"series"`
	TeamA   string          `json:"teamA"`
	TeamB   string          `json:"teamB"`
	ScoreA  *int            `json:"scoreA"`
	ScoreB  *int            `json:"scoreB"`
	Maps    []vodInspectMap `json:"maps"`
}

// vodInspectMap is one map of a VLR.gg match plus the range inferred for it.
type vodInspectMap struct {
	MapIndex    int      `json:"mapIndex"`
	MapSlug     string   `json:"mapSlug"`
	MapName     string   `json:"mapName"`
	ScoreA      int      `json:"scoreA"`
	ScoreB      int      `json:"scoreB"`
	Supported   bool     `json:"supported"`
	VODURL      string   `json:"vodUrl"`
	VODURLs     []string `json:"vodUrls"`
	StartSec    *int     `json:"startSec,omitempty"`
	EndSec      *int     `json:"endSec,omitempty"`
	RangeSource string   `json:"rangeSource,omitempty"`
}

// buildVODInspectOutput infers each map's range with the same helper the UI
// uses, so `inspect` and the UI never disagree about a map's clock window.
func buildVODInspectOutput(result *ingest.VLRInspectResult) vodInspectOutput {
	out := vodInspectOutput{
		MatchID: result.MatchID,
		URL:     result.URL,
		Event:   result.Event,
		Series:  result.Series,
		TeamA:   result.TeamA,
		TeamB:   result.TeamB,
		ScoreA:  result.ScoreA,
		ScoreB:  result.ScoreB,
		Maps:    make([]vodInspectMap, 0, len(result.Maps)),
	}
	for i := range result.Maps {
		m := result.Maps[i]
		estimate := ingest.EstimateVLRMapVODRange(result.Maps, i, result.AllVodURL, "")
		urls := append([]string(nil), m.VodURLs...)
		if urls == nil {
			urls = []string{}
		}
		out.Maps = append(out.Maps, vodInspectMap{
			MapIndex:    m.MapIndex,
			MapSlug:     m.MapSlug,
			MapName:     m.MapName,
			ScoreA:      m.ScoreA,
			ScoreB:      m.ScoreB,
			Supported:   m.Supported,
			VODURL:      estimate.SelectedURL,
			VODURLs:     urls,
			StartSec:    estimate.StartSec,
			EndSec:      estimate.EndSec,
			RangeSource: estimate.Source,
		})
	}
	return out
}

// writeVODInspectText renders the human form of inspect. The JSON form is the
// same data; keeping one DTO means the two cannot drift.
func writeVODInspectText(w io.Writer, out vodInspectOutput) {
	fmt.Fprintf(w, "match: %s\n", orNone(out.MatchID))
	fmt.Fprintf(w, "url: %s\n", orNone(out.URL))
	if out.Event != "" || out.Series != "" {
		fmt.Fprintf(w, "event: %s", out.Event)
		if out.Series != "" {
			fmt.Fprintf(w, " (%s)", out.Series)
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintf(w, "teams: %s vs %s  score %s\n", orNone(out.TeamA), orNone(out.TeamB), formatVODScore(out.ScoreA, out.ScoreB))
	for _, m := range out.Maps {
		fmt.Fprintf(w, "map %d: %s (%s)  score %d-%d  supported=%s\n",
			m.MapIndex, orNone(m.MapName), orNone(m.MapSlug), m.ScoreA, m.ScoreB, yesNo(m.Supported))
		if m.VODURL != "" {
			fmt.Fprintf(w, "  vod: %s\n", m.VODURL)
		} else {
			fmt.Fprintln(w, "  vod: (none)")
		}
		for _, extra := range m.VODURLs {
			if extra != m.VODURL {
				fmt.Fprintf(w, "  vod_alt: %s\n", extra)
			}
		}
		switch {
		case m.StartSec != nil && m.EndSec != nil:
			fmt.Fprintf(w, "  range: %s - %s (%s)\n",
				formatVODClock(float64(*m.StartSec)), formatVODClock(float64(*m.EndSec)), orNone(m.RangeSource))
		case m.StartSec != nil:
			fmt.Fprintf(w, "  range: %s - (unknown) (%s)\n", formatVODClock(float64(*m.StartSec)), orNone(m.RangeSource))
		default:
			fmt.Fprintln(w, "  range: (manual input required)")
		}
	}
}

// runVODAnalyze is the fail-loud pipeline front end. It creates the diagnostic
// log before doing any work, prints a start/done line per stage, classifies
// every failure, shows the child tools' last 20 stderr lines, and refuses to
// call an empty result a success.
func runVODAnalyze(args []string, deps vodCLIDeps) int {
	jsonOut := vodJSONRequested(args)
	fs := flag.NewFlagSet("vlreplay vod analyze", flag.ContinueOnError)
	fs.SetOutput(deps.stderr)
	fs.Usage = func() { fmt.Fprint(deps.stderr, vodAnalyzeUsage) }
	urlFlag := fs.String("url", "", "YouTube or Twitch VOD URL")
	mapFlag := fs.String("map", "", "map slug, for example ascent")
	startFlag := fs.String("start", "", "range start (90, 1:30 or 1:02:03)")
	endFlag := fs.String("end", "", "range end (90, 1:30 or 1:02:03)")
	fpsFlag := fs.Float64("fps", 0, "sampling rate, 1-5 (default 2)")
	windowFlag := fs.Float64("window", vodpipeline.DefaultWindowSeconds, "longest analysis window in seconds (0 disables windowing)")
	titleFlag := fs.String("title", "", "label for the log and summary")
	outFlag := fs.String("out", "", "bundle directory")
	vlrFlag := fs.String("vlr", "", "VLR.gg match URL whose roster supplies the detector's agents")
	asJSON := fs.Bool("json", false, "print one JSON object on stdout")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return vodExitOK
		}
		return vodUsageFailure(deps, jsonOut, "invalid analyze flags: %v", err)
	}
	if fs.NArg() > 0 {
		fmt.Fprint(deps.stderr, vodAnalyzeUsage)
		return vodUsageFailure(deps, jsonOut, "unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}

	vodURL := strings.TrimSpace(*urlFlag)
	mapName := strings.TrimSpace(*mapFlag)
	title := strings.TrimSpace(*titleFlag)
	if vodURL == "" {
		return vodUsageFailure(deps, jsonOut, "--url is required")
	}
	if err := validateVODURLArgument(vodURL); err != nil {
		return vodUsageFailure(deps, jsonOut, "--url: %v", err)
	}
	if mapName == "" {
		return vodUsageFailure(deps, jsonOut, "--map is required")
	}
	startSec, err := parseVODClock(*startFlag)
	if err != nil {
		return vodUsageFailure(deps, jsonOut, "--start: %v", err)
	}
	endSec, err := parseVODClock(*endFlag)
	if err != nil {
		return vodUsageFailure(deps, jsonOut, "--end: %v", err)
	}
	if endSec <= startSec {
		return vodUsageFailure(deps, jsonOut, "--end (%s) must be after --start (%s)", *endFlag, *startFlag)
	}
	fps := *fpsFlag
	if fps != 0 {
		if math.IsNaN(fps) || math.IsInf(fps, 0) || fps < vodMinFPS || fps > vodMaxFPS {
			return vodUsageFailure(deps, jsonOut, "--fps must be between 1 and 5")
		}
	}
	if fps == 0 {
		fps = vodDefaultFPS
	}
	windowSec := *windowFlag
	if math.IsNaN(windowSec) || math.IsInf(windowSec, 0) || windowSec < 0 {
		return vodUsageFailure(deps, jsonOut, "--window must be 0 or a positive number of seconds")
	}

	outDir, err := normalizeVODOutFlag(*outFlag)
	if err != nil {
		return vodUsageFailure(deps, jsonOut, "%v", err)
	}

	paths := deps.resolvePaths()
	if strings.TrimSpace(paths.DataDir) == "" {
		fmt.Fprintln(deps.stderr, "FAILED at write: the data directory is not configured")
		if jsonOut {
			writeVODFailureJSON(deps.stdout, "write", "the data directory is not configured", "")
		}
		return vodExitWrite
	}

	// A full-map extraction can keep yt-dlp busy for over an hour. Say so
	// before the run goes quiet, so the wait reads as expected rather than as
	// a hang. The same note is added to the result's warnings below.
	longExtractionWarning := vod.DownloadBudgetWarning(startSec, endSec)
	if longExtractionWarning != "" {
		fmt.Fprintf(deps.stderr, "WARNING: %s\n", longExtractionWarning)
	}

	// The default detector has to know the map's agents; --vlr is how a
	// terminal run gets them from the same page the app's import tab inspects.
	var attackAgents, defenseAgents []string
	var teamAAgents, teamBAgents []string
	var teamAFirstHalfSide string
	var rosterPlayers []vodreplay.RosterPlayer
	var vlrRounds []rounds.VLRRoundTruth
	if vlrURL := strings.TrimSpace(*vlrFlag); vlrURL != "" {
		inspected, err := deps.inspectVLR(paths, vlrURL)
		if err != nil {
			return vodUsageFailure(deps, jsonOut, "--vlr: %v", err)
		}
		attack, defense, ok := ingest.VODAgentListsForMap(inspected, mapName)
		if !ok {
			return vodUsageFailure(deps, jsonOut,
				"--vlr: the match has no agent roster for map %q (check --map against the maps the page lists)", mapName)
		}
		attackAgents, defenseAgents = attack, defense
		if roster, ok := ingest.VLRRosterForMap(inspected, mapName); ok {
			teamAFirstHalfSide = roster.TeamAFirstHalfSide
			vlrRounds = ingest.VLRRoundTruths(ingest.VLRRoundsForMap(inspected, mapName))
			for _, p := range roster.TeamA {
				if p.Agent != "" {
					teamAAgents = append(teamAAgents, p.Agent)
				}
				rosterPlayers = append(rosterPlayers, vodreplay.RosterPlayer{Name: p.Name, Team: "A", Agent: p.Agent})
			}
			for _, p := range roster.TeamB {
				if p.Agent != "" {
					teamBAgents = append(teamBAgents, p.Agent)
				}
				rosterPlayers = append(rosterPlayers, vodreplay.RosterPlayer{Name: p.Name, Team: "B", Agent: p.Agent})
			}
		}
	}
	diag, err := newVODDiag(paths.DataDir, deps.now)
	if err != nil {
		fmt.Fprintf(deps.stderr, "FAILED at write: cannot create the diagnostic log: %v\n", err)
		if jsonOut {
			writeVODFailureJSON(deps.stdout, "write", "cannot create the diagnostic log: "+err.Error(), "")
		}
		return vodExitWrite
	}
	defer diag.Close()

	replayID := vodCLIReplayID(vodURL, mapName, startSec, endSec, fps)
	finalDir, stageDir := vodBundleDirs(paths, outDir, replayID)
	if err := prepareVODBundleDir(stageDir, finalDir, outDir != ""); err != nil {
		fmt.Fprintf(deps.stderr, "FAILED at write: %v\n", err)
		diag.failure("write", vodExitWrite, err, "", nil, nil)
		fmt.Fprintf(deps.stderr, "[diag] %s\n", diag.Path())
		if jsonOut {
			writeVODFailureJSON(deps.stdout, "write", err.Error(), diag.Path())
		}
		return vodExitWrite
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(stageDir)
		}
	}()

	diag.WriteHeader(vodDiagHeader{
		Version:   versionString(),
		Args:      append([]string{"vod", "analyze"}, args...),
		DataDir:   paths.DataDir,
		URL:       vodURL,
		MapName:   mapName,
		Title:     title,
		StartSec:  startSec,
		EndSec:    endSec,
		FPS:       fps,
		ReplayID:  replayID,
		StageDir:  stageDir,
		FinalDir:  finalDir,
		StartedAt: deps.now(),
	})

	stderrCapture := &vodStderrCapture{}
	expectedFrames := int(math.Ceil((endSec - startSec) * fps))
	tracker := newVODStageTracker(deps.stderr, diag, deps.now, expectedFrames)
	opts := vodpipeline.Options{
		URL:                vodURL,
		StartSec:           startSec,
		EndSec:             endSec,
		FPS:                fps,
		MaxWindowSeconds:   windowSec,
		MapName:            mapName,
		DataDir:            paths.DataDir,
		BundleDir:          stageDir,
		ReplayID:           replayID,
		Branch:             "cli",
		TimestampUTC:       deps.now().UTC().Format(time.RFC3339),
		Store:              assets.NewStore(paths),
		AttackAgents:       attackAgents,
		DefenseAgents:      defenseAgents,
		TeamAAgents:        teamAAgents,
		TeamBAgents:        teamBAgents,
		TeamAFirstHalfSide: teamAFirstHalfSide,
		RosterPlayers:      rosterPlayers,
		VLRRounds:          vlrRounds,
		Progress:           tracker.Observe,
		ToolStderr:         stderrCapture,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	result, runErr := deps.runPipeline(ctx, opts)
	if runErr != nil {
		fallbackStage := tracker.CurrentStage()
		if errors.Is(runErr, context.DeadlineExceeded) {
			// Only an open stage can own a deadline. CurrentStage falls back
			// to the last stage that ran, and after a finished extraction that
			// would turn an analyze-phase deadline into exit 4.
			fallbackStage = tracker.OpenStage()
		}
		stage, code := classifyVODFailure(runErr, fallbackStage)
		tracker.Abort()
		diag.failure(stage, code, runErr, stderrCapture.String(), tracker, nil)
		return reportVODFailure(deps, jsonOut, diag, stderrCapture, stage, code, runErr)
	}
	tracker.FinishAll()

	if stage, code, err := validateVODResult(result, stageDir); err != nil {
		diag.failure(stage, code, err, stderrCapture.String(), tracker, result)
		return reportVODFailure(deps, jsonOut, diag, stderrCapture, stage, code, err)
	}

	warnings := append([]string(nil), result.Warnings...)
	if longExtractionWarning != "" {
		warnings = appendUniqueVODWarning(warnings, longExtractionWarning)
	}
	if result.Stats.FrameCount > 0 {
		missRate := float64(result.Stats.DetectMisses) / float64(result.Stats.FrameCount)
		if missRate > 0.5 {
			message := fmt.Sprintf("detection missed %d of %d frames (%.1f%%): the bundle's tracked positions may be wrong",
				result.Stats.DetectMisses, result.Stats.FrameCount, missRate*100)
			warnings = append(warnings, message)
			fmt.Fprintf(deps.stderr, "WARNING: %s\n", message)
		}
	}

	if err := commitVODBundle(stageDir, finalDir); err != nil {
		diag.failure("write", vodExitWrite, err, stderrCapture.String(), tracker, result)
		return reportVODFailure(deps, jsonOut, diag, stderrCapture, "write", vodExitWrite, err)
	}
	committed = true

	diag.success(result, finalDir, warnings, stderrCapture.String(), tracker)
	fmt.Fprintf(deps.stderr, "[diag] %s\n", diag.Path())
	if *asJSON {
		writeVODAnalyzeSuccessJSON(deps.stdout, result, finalDir, warnings, diag.Path())
		return vodExitOK
	}
	writeVODAnalyzeText(deps.stdout, result, finalDir, warnings)
	return vodExitOK
}

// vodAnalyzeSuccessJSON is the success document of `--json`. It is one object,
// so a caller can pipe stdout into a JSON parser without stripping stage lines
// (those are on stderr).
type vodAnalyzeSuccessJSON struct {
	BundleDir      string         `json:"bundleDir"`
	ReplayID       string         `json:"replayId"`
	RoundCount     int            `json:"roundCount"`
	Rounds         []rounds.Round `json:"rounds"`
	PlayerCount    int            `json:"playerCount"`
	AlignScore     float64        `json:"alignScore"`
	DetectMissRate float64        `json:"detectMissRate"`
	Stats          vodStatsJSON   `json:"stats"`
	Warnings       []string       `json:"warnings"`
	Log            string         `json:"log"`
}

// vodStatsJSON is the Stats block with camelCase keys, matching the rest of the
// app's JSON (the Go struct tags in internal/vodpipeline are not a wire format).
type vodStatsJSON struct {
	FrameCount   int `json:"frameCount"`
	OCRFailures  int `json:"ocrFailures"`
	DetectMisses int `json:"detectMisses"`
}

// vodFailureJSON is the failure document of `--json`, printed on stdout.
type vodFailureJSON struct {
	Stage string `json:"stage"`
	Error string `json:"error"`
	Log   string `json:"log"`
}

// writeVODAnalyzeSuccessJSON prints exactly one JSON object to stdout.
func writeVODAnalyzeSuccessJSON(w io.Writer, result *vodpipeline.Result, bundleDir string, warnings []string, logPath string) {
	if warnings == nil {
		warnings = []string{}
	}
	doc := vodAnalyzeSuccessJSON{
		BundleDir:   bundleDir,
		ReplayID:    replayIDFromBundle(result, bundleDir),
		RoundCount:  len(result.Rounds),
		Rounds:      result.Rounds,
		PlayerCount: result.Players,
		AlignScore:  result.AlignScore,
		Stats: vodStatsJSON{
			FrameCount:   result.Stats.FrameCount,
			OCRFailures:  result.Stats.OCRFailures,
			DetectMisses: result.Stats.DetectMisses,
		},
		Warnings: warnings,
		Log:      logPath,
	}
	if result.Stats.FrameCount > 0 {
		doc.DetectMissRate = float64(result.Stats.DetectMisses) / float64(result.Stats.FrameCount)
	}
	writeVODJSON(w, doc)
}

// replayIDFromBundle reads the ID from the written manifest, because the
// pipeline's Result does not carry it. A missing manifest is already a write
// failure, so an empty value here only feeds the display.
func replayIDFromBundle(result *vodpipeline.Result, bundleDir string) string {
	raw, err := os.ReadFile(filepath.Join(bundleDir, "replay.json"))
	if err != nil {
		return ""
	}
	var doc struct {
		ReplayID string `json:"replayId"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	return doc.ReplayID
}

// writeVODAnalyzeText is the human success summary on stdout.
func writeVODAnalyzeText(w io.Writer, result *vodpipeline.Result, bundleDir string, warnings []string) {
	fmt.Fprintf(w, "bundle: %s\n", bundleDir)
	fmt.Fprintf(w, "replay: %s\n", orNone(replayIDFromBundle(result, bundleDir)))
	fmt.Fprintf(w, "rounds: %d\n", len(result.Rounds))
	fmt.Fprintf(w, "players: %d\n", result.Players)
	fmt.Fprintf(w, "frames: %d\n", result.Stats.FrameCount)
	fmt.Fprintf(w, "ocr failures: %d\n", result.Stats.OCRFailures)
	fmt.Fprintf(w, "detect misses: %d", result.Stats.DetectMisses)
	if result.Stats.FrameCount > 0 {
		fmt.Fprintf(w, " (%.1f%%)", float64(result.Stats.DetectMisses)/float64(result.Stats.FrameCount)*100)
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "align score: %.3f\n", result.AlignScore)
	if len(warnings) == 0 {
		fmt.Fprintln(w, "warnings: (none)")
		return
	}
	fmt.Fprintln(w, "warnings:")
	for _, warning := range warnings {
		fmt.Fprintf(w, "  - %s\n", warning)
	}
}

// appendUniqueVODWarning adds warning unless the pipeline already reported the
// same text, so the long-extraction note appears once in JSON and in the
// summary even though the CLI also printed it on stderr.
func appendUniqueVODWarning(warnings []string, warning string) []string {
	for _, existing := range warnings {
		if existing == warning {
			return warnings
		}
	}
	return append(warnings, warning)
}

// reportVODFailure prints the failure block on stderr and, when requested, the
// failure JSON on stdout. The exit code is chosen by the caller.
func reportVODFailure(deps vodCLIDeps, jsonOut bool, diag *vodDiag, capture *vodStderrCapture, stage string, code int, err error) int {
	fmt.Fprintf(deps.stderr, "FAILED at %s: %v\n", stage, err)
	tail := lastVODLines(capture.String(), vodDiagTailLines)
	if tail == "" {
		fmt.Fprintln(deps.stderr, "tool stderr (last 20 lines): (none captured)")
	} else {
		fmt.Fprintln(deps.stderr, "tool stderr (last 20 lines):")
		for _, line := range strings.Split(tail, "\n") {
			fmt.Fprintf(deps.stderr, "  %s\n", line)
		}
	}
	logPath := ""
	if diag != nil {
		logPath = diag.Path()
		fmt.Fprintf(deps.stderr, "[diag] %s\n", logPath)
	}
	if jsonOut {
		writeVODFailureJSON(deps.stdout, stage, err.Error(), logPath)
	}
	return code
}

// vodUsageFailure prints and optionally serialises a usage error. Usage errors
// happen before a diagnostic log exists, so its path is empty.
func vodUsageFailure(deps vodCLIDeps, jsonOut bool, format string, args ...any) int {
	message := fmt.Sprintf(format, args...)
	fmt.Fprintf(deps.stderr, "FAILED at usage: %s\n", message)
	if jsonOut {
		writeVODFailureJSON(deps.stdout, "usage", message, "")
	}
	return vodExitUsage
}

// writeVODFailureJSON prints exactly one JSON object to stdout.
func writeVODFailureJSON(w io.Writer, stage, message, logPath string) {
	writeVODJSON(w, vodFailureJSON{Stage: stage, Error: message, Log: logPath})
}

// writeVODJSON writes one indented JSON document plus a newline.
func writeVODJSON(w io.Writer, value any) {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		fmt.Fprintf(w, `{"stage":"write","error":"encode JSON: %s","log":""}`+"\n", strconv.Quote(err.Error()))
		return
	}
	_, _ = fmt.Fprintf(w, "%s\n", raw)
}

// vodJSONRequested detects --json in the raw arguments, so a usage failure that
// happens while parsing still honours the requested output contract.
func vodJSONRequested(args []string) bool {
	for _, arg := range args {
		switch {
		case arg == "--json" || arg == "-json":
			return true
		case strings.HasPrefix(arg, "--json="), strings.HasPrefix(arg, "-json="):
			value := arg[strings.IndexByte(arg, '=')+1:]
			if parsed, err := strconv.ParseBool(value); err == nil && parsed {
				return true
			}
		}
	}
	return false
}

// parseVODClock accepts seconds ("90", "90.5"), M:SS ("1:30") and H:MM:SS
// ("1:02:03"). A malformed value is a usage error rather than a silent zero.
func parseVODClock(raw string) (float64, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, errors.New("a time is required (90, 1:30 or 1:02:03)")
	}
	parts := strings.Split(value, ":")
	if len(parts) > 3 {
		return 0, fmt.Errorf("%q is not a valid time", raw)
	}
	if len(parts) == 1 {
		sec, err := parseVODSeconds(parts[0])
		if err != nil {
			return 0, fmt.Errorf("%q is not a valid number of seconds", raw)
		}
		return sec, nil
	}
	last := len(parts) - 1
	total := 0.0
	for i, part := range parts {
		sec, err := parseVODSeconds(part)
		if err != nil {
			return 0, fmt.Errorf("%q is not a valid time", raw)
		}
		if i != last {
			if sec != math.Trunc(sec) {
				return 0, fmt.Errorf("%q has a fractional minute/hour", raw)
			}
			if i > 0 && sec >= 60 {
				return 0, fmt.Errorf("%q has a minutes value outside 0-59", raw)
			}
		} else if sec >= 60 && len(parts) > 1 {
			return 0, fmt.Errorf("%q has a seconds value outside 0-59", raw)
		}
		total = total*60 + sec
	}
	if math.IsNaN(total) || math.IsInf(total, 0) {
		return 0, fmt.Errorf("%q is not a finite time", raw)
	}
	if total < 0 {
		return 0, fmt.Errorf("%q is negative", raw)
	}
	return total, nil
}

// parseVODSeconds parses one clock component. strconv.ParseFloat accepts "NaN"
// and "Inf", so both are rejected here; a negative component is rejected too.
func parseVODSeconds(raw string) (float64, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, errors.New("empty time component")
	}
	sec, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 {
		return 0, fmt.Errorf("%q is not a finite non-negative time", raw)
	}
	return sec, nil
}

// validateVODURLArgument catches the obvious shape errors at usage time, where
// they belong; internal/vod still owns the YouTube/Twitch host policy.
func validateVODURLArgument(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("not a valid URL: %v", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return errors.New("the URL must be http(s)")
	}
	if strings.TrimSpace(u.Host) == "" {
		return errors.New("the URL has no host")
	}
	return nil
}

// normalizeVODOutFlag turns --out into an absolute path. An existing output
// directory must be empty: a bundle written over unrelated files is the kind of
// mistake this command must refuse loudly.
func normalizeVODOutFlag(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}
	abs, err := filepath.Abs(value)
	if err != nil {
		return "", fmt.Errorf("--out: %v", err)
	}
	info, err := os.Stat(abs)
	if errors.Is(err, os.ErrNotExist) {
		return abs, nil
	}
	if err != nil {
		return "", fmt.Errorf("--out: %v", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("--out %s is a file, not a directory", abs)
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return "", fmt.Errorf("--out: %v", err)
	}
	if len(entries) > 0 {
		return "", fmt.Errorf("--out %s is not empty; choose an empty or new directory", abs)
	}
	return abs, nil
}

// vodBundleDirs returns the final directory and the staging directory beside
// it. An explicit --out is used verbatim; the default is the same deterministic
// library path the UI's VOD job uses, so the CLI result is visible in the app.
func vodBundleDirs(paths config.Paths, outDir, replayID string) (finalDir, stageDir string) {
	if outDir != "" {
		finalDir = outDir
	} else {
		finalDir = filepath.Join(paths.DataDir, "replays", replayID)
	}
	parent := filepath.Dir(finalDir)
	stageDir = filepath.Join(parent, "."+filepath.Base(finalDir)+".building")
	return finalDir, stageDir
}

// prepareVODBundleDir creates the parent, removes a stale staging directory and
// checks that an explicit output directory is empty. The pipeline writes into
// stageDir; commitVODBundle swaps it into finalDir only after every check.
func prepareVODBundleDir(stageDir, finalDir string, explicitOut bool) error {
	if explicitOut {
		if _, err := os.Stat(finalDir); err == nil {
			entries, readErr := os.ReadDir(finalDir)
			if readErr != nil {
				return fmt.Errorf("read --out directory: %w", readErr)
			}
			if len(entries) > 0 {
				return fmt.Errorf("--out %s is not empty", finalDir)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("stat --out directory: %w", err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(stageDir), 0o755); err != nil {
		return fmt.Errorf("create the bundle parent directory: %w", err)
	}
	if err := os.RemoveAll(stageDir); err != nil {
		return fmt.Errorf("clear the staging directory: %w", err)
	}
	return nil
}

// commitVODBundle renames the staging directory into place, keeping the
// previous bundle until the new one is there. A failed rename restores it.
func commitVODBundle(stageDir, finalDir string) error {
	old := finalDir + ".old"
	if err := os.RemoveAll(old); err != nil {
		return fmt.Errorf("clear the previous bundle backup: %w", err)
	}
	if _, err := os.Stat(finalDir); err == nil {
		if err := os.Rename(finalDir, old); err != nil {
			return fmt.Errorf("move the previous bundle aside: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat the bundle directory: %w", err)
	}
	if err := os.Rename(stageDir, finalDir); err != nil {
		_ = os.Rename(old, finalDir)
		return fmt.Errorf("move the finished bundle into place: %w", err)
	}
	_ = os.RemoveAll(old)
	return nil
}

// validateVODResult refuses a "successful" run that produced nothing usable.
// The three empty cases are different failures, so they keep different exit
// codes and stages.
func validateVODResult(result *vodpipeline.Result, stageDir string) (string, int, error) {
	if result == nil {
		return "write", vodExitWrite, errors.New("empty success: vodpipeline returned no result")
	}
	if result.Stats.FrameCount <= 0 {
		return "extract", vodExitExtract, errors.New("empty success: the pipeline reported 0 analyzed frames")
	}
	if len(result.Rounds) == 0 {
		return "rounds", vodExitRounds, errors.New("empty success: the pipeline reported 0 rounds")
	}
	if result.Players <= 0 {
		return "write", vodExitWrite, errors.New("empty success: the pipeline reported 0 tracked players")
	}
	if strings.TrimSpace(result.BundleDir) == "" {
		return "write", vodExitWrite, errors.New("empty success: the pipeline returned no bundle directory")
	}
	manifest := filepath.Join(stageDir, "replay.json")
	if _, err := os.Stat(manifest); err != nil {
		return "write", vodExitWrite, fmt.Errorf("the pipeline reported success but wrote no replay.json: %w", err)
	}
	return "", vodExitOK, nil
}

// classifyVODFailure maps a pipeline error to the documented exit code using
// the sentinels the pipeline wraps. fallbackStage is the last progress stage,
// used only for errors that carry no sentinel.
func classifyVODFailure(err error, fallbackStage string) (string, int) {
	switch {
	case err == nil:
		return "analyze", vodExitFailure
	case errors.Is(err, context.Canceled):
		// An interruption (Ctrl-C / SIGTERM) is not a stage failure.
		return "analyze", vodExitFailure
	case errors.Is(err, context.DeadlineExceeded):
		// A deadline while extract is the open stage is the section timeout,
		// which is an extraction failure (exit 4). A deadline anywhere else
		// keeps the generic analyze classification it always had. Matching the
		// deadline before the sentinel list below is deliberate: a tool timeout
		// must not be reported as a broken toolchain or an invalid range.
		if fallbackStage == vodpipeline.StageExtract {
			return "extract", vodExitExtract
		}
		return "analyze", vodExitFailure

	// Tool acquisition and the OCR runtime/model are environment failures.
	case errors.Is(err, vod.ErrToolNotFound),
		errors.Is(err, vod.ErrPinMissing),
		errors.Is(err, vod.ErrChecksumMismatch),
		errors.Is(err, hudocr.ErrModelMissing),
		errors.Is(err, hudocr.ErrModelPinMissing),
		errors.Is(err, hudocr.ErrCharsetMissing),
		errors.Is(err, hudocr.ErrCharsetInvalid),
		errors.Is(err, infer.ErrRuntimeMissing),
		errors.Is(err, infer.ErrRuntimePinMissing),
		errors.Is(err, infer.ErrUnsupported):
		return "tools", vodExitTools

	// Alignment cannot run without the map image / agent icons.
	case errors.Is(err, vodanalyze.ErrAlignment),
		errors.Is(err, minimap.ErrAlign),
		errors.Is(err, vodanalyze.ErrNoMapImage),
		errors.Is(err, vodanalyze.ErrNoAgentIcons),
		errors.Is(err, vodanalyze.ErrNoAgents):
		return "align", vodExitAlign

	case errors.Is(err, vodpipeline.ErrNoRounds), errors.Is(err, vodreplay.ErrNoRounds):
		return "rounds", vodExitRounds

	// Range, budget and no-frame failures belong to extraction.
	case errors.Is(err, vodpipeline.ErrNoFrames),
		errors.Is(err, vod.ErrNoFrames),
		errors.Is(err, vodanalyze.ErrNoFrames),
		errors.Is(err, vod.ErrRangeTooLong),
		errors.Is(err, vodanalyze.ErrRangeTooLong),
		errors.Is(err, vod.ErrTooManyFrames),
		errors.Is(err, vod.ErrOutputTooLarge),
		errors.Is(err, vodanalyze.ErrEmptyFrame):
		return "extract", vodExitExtract

	// Bundle construction and asset resolution.
	case errors.Is(err, vodpipeline.ErrNoMetadata),
		errors.Is(err, vodreplay.ErrNoMetadata),
		errors.Is(err, vodreplay.ErrUnknownMap),
		errors.Is(err, vodreplay.ErrNoOutputDir),
		errors.Is(err, vodreplay.ErrNoPlayers),
		errors.Is(err, vodreplay.ErrTooManyPlayers),
		errors.Is(err, vodreplay.ErrEmptyAnalysis),
		errors.Is(err, vodreplay.ErrRoundTooLong):
		return "write", vodExitWrite

	// Argument-level errors that reached the pipeline still mean usage.
	case errors.Is(err, vod.ErrInvalidURL),
		errors.Is(err, vod.ErrInvalidRange),
		errors.Is(err, vod.ErrFPSBelowMinimum),
		errors.Is(err, vodanalyze.ErrInvalidRange),
		errors.Is(err, vodanalyze.ErrInvalidMap),
		errors.Is(err, vodanalyze.ErrMissingURL),
		errors.Is(err, vodanalyze.ErrInvalidTracking),
		errors.Is(err, vodanalyze.ErrMissingTransform),
		errors.Is(err, vodpipeline.ErrNoMapName),
		errors.Is(err, vodpipeline.ErrNoBundleDir),
		errors.Is(err, rounds.ErrVoteWindow),
		errors.Is(err, rounds.ErrObservationOrder):
		return "usage", vodExitUsage
	}

	switch fallbackStage {
	case vodpipeline.StageTools:
		return "tools", vodExitTools
	case vodpipeline.StageExtract:
		return "extract", vodExitExtract
	case vodpipeline.StageRounds:
		return "rounds", vodExitRounds
	case vodpipeline.StageWrite:
		return "write", vodExitWrite
	}
	return "analyze", vodExitFailure
}

// vodStderrCapture collects the complete child-tool stderr. It is written from
// the process-copy goroutines, so every method locks.
type vodStderrCapture struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (c *vodStderrCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.Write(p)
}

func (c *vodStderrCapture) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

// lastVODLines returns at most n trailing non-empty lines.
func lastVODLines(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\r\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// formatVODClock renders a position as H:MM:SS or MM:SS.
func formatVODClock(sec float64) string {
	if math.IsNaN(sec) || math.IsInf(sec, 0) {
		return "?"
	}
	total := int(math.Round(sec))
	hours := total / 3600
	minutes := (total % 3600) / 60
	seconds := total % 60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	}
	return fmt.Sprintf("%02d:%02d", minutes, seconds)
}

// formatVODScore renders the optional match score.
func formatVODScore(a, b *int) string {
	if a == nil || b == nil {
		return "(unknown)"
	}
	return fmt.Sprintf("%d-%d", *a, *b)
}

func orNone(value string) string {
	if strings.TrimSpace(value) == "" {
		return "(none)"
	}
	return value
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

// vodCLIReplayID is the deterministic library ID the UI's VOD job also uses
// (same request key, same SHA-256 prefix), so running analyze here and from the
// app targets the same replay.
func vodCLIReplayID(vodURL, mapName string, startSec, endSec, fps float64) string {
	key := strings.Join([]string{
		strings.TrimSpace(vodURL),
		strconv.FormatFloat(startSec, 'g', -1, 64),
		strconv.FormatFloat(endSec, 'g', -1, 64),
		strconv.FormatFloat(fps, 'g', -1, 64),
		strings.ToLower(strings.TrimSpace(mapName)),
	}, "|")
	sum := sha256.Sum256([]byte(key))
	return "vod_" + hex.EncodeToString(sum[:8])
}
