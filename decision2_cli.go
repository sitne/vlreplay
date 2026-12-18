package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sitne/vlreplay/internal/decision2"
)

// runDecision2CLI exposes the Gemini Decision 2 HUD probe as a local command:
// it extracts top-center HUD crops from a local video with ffmpeg, asks the
// Decisions API for scores/timer/phase, and prints inferred round boundaries.
// It is a measurement path for the round detector; the normal VOD pipeline
// remains unchanged until the result is validated on a VOD.
func runDecision2CLI(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Println("usage: vlreplay decision2 scan --video <path> [--step 75] [--start 0] [--end 0] [--json out.json]")
		return nil
	}
	if args[0] != "scan" {
		return fmt.Errorf("unknown decision2 subcommand %q; try: vlreplay decision2 scan --video <path>", args[0])
	}
	fs := flag.NewFlagSet("decision2 scan", flag.ContinueOnError)
	video := fs.String("video", "", "local video file (mp4/mkv/webm)")
	step := fs.Float64("step", 75, "coarse sample interval in seconds")
	start := fs.Float64("start", 0, "first sample timestamp in seconds")
	end := fs.Float64("end", 0, "last sample timestamp (0 = video duration)")
	minConf := fs.Float64("min-confidence", decision2.DefaultMinConfidence, "minimum score confidence to accept an observation")
	jsonOut := fs.String("json", "", "optional path for observations, rounds, and usage")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if strings.TrimSpace(*video) == "" {
		return errors.New("decision2 scan: --video is required")
	}
	if *step <= 0 {
		return errors.New("decision2 scan: --step must be positive")
	}
	key := decision2.APIKeyFromEnv()
	if key == "" {
		if dir, err := os.UserConfigDir(); err == nil {
			if raw, readErr := os.ReadFile(filepath.Join(dir, "vlreplay", "gemini_key.txt")); readErr == nil {
				key = strings.TrimSpace(string(raw))
			}
		}
	}
	if key == "" {
		return errors.New("decision2 scan: GEMINI_API_KEY is not configured")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errors.New("decision2 scan: ffmpeg is not on PATH")
	}
	duration := *end
	if duration <= 0 {
		duration, err = probeVideoDuration(*video)
		if err != nil {
			return err
		}
	}
	if duration <= *start {
		return fmt.Errorf("decision2 scan: end %.1fs is not after start %.1fs", duration, *start)
	}
	tmpDir, err := os.MkdirTemp("", "vlreplay-decision2-scan-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	client := decision2.NewClient(key)
	client.ImageResolution = "medium"
	type sample struct {
		T        float64                 `json:"t"`
		Decision decision2.FrameDecision `json:"decision,omitempty"`
		Error    string                  `json:"error,omitempty"`
	}
	var observations []decision2.FrameDecision
	var samples []sample
	var totalTokens int
	var totalLatency float64
	for t := *start; t <= duration+0.001; t += *step {
		out := filepath.Join(tmpDir, fmt.Sprintf("hud-%06d.png", int(t*1000)))
		cmd := exec.Command(ffmpeg, "-y", "-loglevel", "error", "-ss", strconv.FormatFloat(t, 'f', 3, 64),
			"-i", *video, "-frames:v", "1", "-vf", "crop=iw*0.44:ih*0.16:iw*0.28:0", out)
		if err := cmd.Run(); err != nil {
			fmt.Printf("t=%6.1f  ffmpeg failed: %v\n", t, err)
			samples = append(samples, sample{T: t, Error: "ffmpeg failed"})
			continue
		}
		img, err := os.ReadFile(out)
		_ = os.Remove(out)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		decision, err := client.EvaluateHUD(ctx, img, "image/png", t)
		cancel()
		if err != nil {
			fmt.Printf("t=%6.1f  ERROR %v\n", t, err)
			samples = append(samples, sample{T: t, Error: err.Error()})
			continue
		}
		observations = append(observations, decision)
		samples = append(samples, sample{T: t, Decision: decision})
		totalTokens += decision.InputTokens
		totalLatency += decision.LatencyMs
		l, r, timer := "?", "?", "?"
		if decision.LeftScore != nil {
			l = strconv.Itoa(*decision.LeftScore)
		}
		if decision.RightScore != nil {
			r = strconv.Itoa(*decision.RightScore)
		}
		if decision.TimerSec != nil {
			timer = strconv.Itoa(*decision.TimerSec)
		}
		fmt.Printf("t=%6.1f  live=%.2f phase=%-17s %s-%s timer=%-3s spike=%.2f tokens=%d %.0fms\n",
			t, decision.LiveProb, decision.Phase, l, r, timer, decision.SpikePlantedProb, decision.InputTokens, decision.LatencyMs)
	}
	rounds := decision2.BuildRoundsFromObservations(observations, duration, *minConf)
	avgLatency := 0.0
	if len(observations) > 0 {
		avgLatency = totalLatency / float64(len(observations))
	}
	fmt.Printf("\nSUMMARY samples=%d live=%d non_live=%d rounds=%d tokens=%d cost=$%.5f avg_decision=%.0fms\n",
		len(samples), countLive(observations), len(samples)-countLive(observations), len(rounds), totalTokens,
		decision2.EstimateCostUSD(totalTokens), avgLatency)
	for _, round := range rounds {
		endText := "?"
		if round.EndSec != nil {
			endText = fmt.Sprintf("%.1f", *round.EndSec)
		}
		fmt.Printf("ROUND  n=%-2d  %s  start=%7.1fs end=%7ss spike=%v conf=%.2f\n",
			round.RoundNumber, scoreText(round.LeftScore, round.RightScore), round.StartSec, endText, round.SpikePlanted, round.Confidence)
	}
	if *jsonOut != "" {
		payload := map[string]any{
			"video":        *video,
			"duration_sec": duration,
			"step_sec":     *step,
			"observations": observations,
			"samples":      samples,
			"rounds":       rounds,
			"usage": map[string]any{
				"input_tokens":   totalTokens,
				"cost_usd":       decision2.EstimateCostUSD(totalTokens),
				"avg_latency_ms": avgLatency,
			},
		}
		raw, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(*jsonOut, raw, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func probeVideoDuration(path string) (float64, error) {
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return 0, errors.New("decision2 scan: ffprobe is not on PATH; pass --end explicitly")
	}
	out, err := exec.Command(ffprobe, "-v", "error", "-show_entries", "format=duration", "-of", "default=nw=1:nk=1", path).Output()
	if err != nil {
		return 0, fmt.Errorf("decision2 scan: ffprobe duration: %w", err)
	}
	duration, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil {
		return 0, fmt.Errorf("decision2 scan: parse duration %q: %w", strings.TrimSpace(string(out)), err)
	}
	return duration, nil
}

func countLive(observations []decision2.FrameDecision) int {
	n := 0
	for _, o := range observations {
		if o.IsLiveMatch {
			n++
		}
	}
	return n
}

func scoreText(left, right int) string {
	return fmt.Sprintf("%2d-%-2d", left, right)
}
