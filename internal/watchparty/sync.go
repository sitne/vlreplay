package watchparty

import (
	"context"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/sitne/vlreplay/internal/hudocr"
	"github.com/sitne/vlreplay/internal/scouting"
)

// RoundAnchor maps a 1-based round number to its pre-round score (left/right) and duration.
type RoundAnchor struct {
	RoundNumber int     `json:"round_number"`
	ScoreA      int     `json:"score_a"`
	ScoreB      int     `json:"score_b"`
	DurationSec float64 `json:"duration_sec"`
}

// ScoreSample is one OCR observation from a watch-party video frame at VODOffsetSec.
type ScoreSample struct {
	VODOffsetSec int  `json:"vod_offset_sec"`
	LeftScore    int  `json:"left_score"`
	RightScore   int  `json:"right_score"`
	TimerSec     int  `json:"timer_sec,omitempty"`
	Valid        bool `json:"valid"`
}

// BuildRoundAnchors derives the cumulative score progression for every round from a scouting.Analysis.
func BuildRoundAnchors(a *scouting.Analysis) []RoundAnchor {
	if a == nil || len(a.RoundSummary) == 0 {
		return nil
	}
	anchors := make([]RoundAnchor, 0, len(a.RoundSummary))
	// Team A = start defender roster, Team B = start attacker roster.
	scoreA, scoreB := 0, 0
	for _, r := range a.RoundSummary {
		anchors = append(anchors, RoundAnchor{
			RoundNumber: r.RoundNumber,
			ScoreA:      scoreA,
			ScoreB:      scoreB,
			DurationSec: r.DurationSec,
		})
		// Sides swap after round 12 in standard VALORANT (rounds 1..12 vs 13..24).
		firstHalf := r.RoundNumber <= 12
		win := strings.ToLower(r.WinningSide)
		if firstHalf {
			if win == "defender" || win == "def" {
				scoreA++
			} else if win == "attacker" || win == "atk" {
				scoreB++
			}
		} else {
			if win == "attacker" || win == "atk" {
				scoreA++
			} else if win == "defender" || win == "def" {
				scoreB++
			}
		}
	}
	return anchors
}

// RoundVideoLink is one synced watch-party commentary segment attributed to a replay round.
// Text carries the segment excerpt when the index has one and otherwise the tactical topic label.
type RoundVideoLink struct {
	Streamer            string `json:"streamer"`
	Platform            string `json:"platform"`
	Language            string `json:"language"`
	VODOffsetSec        int    `json:"vod_offset_sec"`
	DeepLinkURL         string `json:"deep_link_url"`
	Text                string `json:"text"`
	IsExtendedBreakdown bool   `json:"is_extended_breakdown,omitempty"`
}

// RoundVODLinks groups every synced segment (RoundNum > 0) by round number,
// with each round's links sorted by VOD offset.
func RoundVODLinks(tracks []TrackIndex) map[int][]RoundVideoLink {
	byRound := map[int][]RoundVideoLink{}
	for _, t := range tracks {
		for _, s := range t.Segments {
			if s.RoundNum <= 0 {
				continue
			}
			text := s.Text
			if text == "" {
				text = s.Topic
			}
			byRound[s.RoundNum] = append(byRound[s.RoundNum], RoundVideoLink{
				Streamer:            t.Streamer,
				Platform:            t.Platform,
				Language:            t.Language,
				VODOffsetSec:        s.VODOffsetSec,
				DeepLinkURL:         s.DeepLinkURL,
				Text:                text,
				IsExtendedBreakdown: s.IsExtendedBreakdown,
			})
		}
	}
	for _, links := range byRound {
		sort.SliceStable(links, func(i, j int) bool { return links[i].VODOffsetSec < links[j].VODOffsetSec })
	}
	return byRound
}

// SyncSegmentsToRounds aligns watch-party commentary segments to 2D replay rounds using OCR score samples.
// When a streamer pauses or rewinds to explain a play for longer than a normal round,
// subsequent segments staying on the same score are flagged as IsExtendedBreakdown on that round.
func SyncSegmentsToRounds(anchors []RoundAnchor, samples []ScoreSample, segments []Segment) []Segment {
	out := make([]Segment, len(segments))
	copy(out, segments)
	if len(anchors) == 0 || len(samples) == 0 {
		return out
	}

	// Build score-pair -> round lookup (handles swapped left/right HUD orientation).
	scoreToRound := make(map[[2]int]int, len(anchors)*2)
	for _, a := range anchors {
		scoreToRound[[2]int{a.ScoreA, a.ScoreB}] = a.RoundNumber
		if _, exists := scoreToRound[[2]int{a.ScoreB, a.ScoreA}]; !exists {
			scoreToRound[[2]int{a.ScoreB, a.ScoreA}] = a.RoundNumber
		}
	}

	// Filter valid samples and sort by VODOffsetSec.
	var valid []ScoreSample
	for _, s := range samples {
		if s.Valid {
			valid = append(valid, s)
		}
	}
	if len(valid) == 0 {
		return out
	}
	sort.Slice(valid, func(i, j int) bool { return valid[i].VODOffsetSec < valid[j].VODOffsetSec })

	// Track first VOD offset where each round appeared so we can detect extended pause breakdowns.
	roundFirstSeen := map[int]int{}
	roundDur := map[int]float64{}
	for _, a := range anchors {
		roundDur[a.RoundNumber] = a.DurationSec
	}

	lastRound := 0
	for i := range out {
		midSec := out[i].VODOffsetSec + out[i].DurationSec/2
		// Find closest valid sample within +-90s.
		bestIdx := -1
		bestDist := 91
		for j, s := range valid {
			d := s.VODOffsetSec - midSec
			if d < 0 {
				d = -d
			}
			if d < bestDist {
				bestDist = d
				bestIdx = j
			}
		}

		matchedRound := 0
		if bestIdx >= 0 {
			s := valid[bestIdx]
			if r, ok := scoreToRound[[2]int{s.LeftScore, s.RightScore}]; ok {
				matchedRound = r
			}
		}

		// If OCR missed (e.g. streamer zoomed into tactical board or paused on replay),
		// inherit the previous round as an extended breakdown if tactical speech continues.
		if matchedRound == 0 && lastRound > 0 && out[i].DowntimeProb < 0.65 {
			out[i].RoundNum = lastRound
			out[i].IsExtendedBreakdown = true
			continue
		}

		if matchedRound > 0 {
			out[i].RoundNum = matchedRound
			first, seen := roundFirstSeen[matchedRound]
			if !seen {
				roundFirstSeen[matchedRound] = out[i].VODOffsetSec
			} else {
				normalDur := roundDur[matchedRound]
				if normalDur <= 0 {
					normalDur = 100
				}
				// Streamer stayed on the same round longer than normal duration -> pause/rewind breakdown.
				if float64(out[i].VODOffsetSec-first) > normalDur+30 {
					out[i].IsExtendedBreakdown = true
				}
			}
			lastRound = matchedRound
		}
	}
	return out
}

// ProbeWatchPartyScores samples low-FPS frames from a Twitch/YouTube VOD via yt-dlp + ffmpeg
// and runs vlreplay's bundled hudocr.Reader on the top scoreboard ROI to extract ScoreSamples.
func ProbeWatchPartyScores(ctx context.Context, ytdlpPath, ffmpegPath string, reader *hudocr.Reader, vodURL, workDir string, startSec, durationSec, stepSec int) ([]ScoreSample, error) {
	if reader == nil {
		return nil, fmt.Errorf("hudocr reader is nil")
	}
	if ytdlpPath == "" {
		ytdlpPath = "yt-dlp"
	}
	if ffmpegPath == "" {
		ffmpegPath = "ffmpeg"
	}
	if stepSec <= 0 {
		stepSec = 15
	}

	cmdURL := exec.CommandContext(ctx, ytdlpPath,
		"--no-update", "--quiet", "--no-warnings",
		"-f", "best[height<=720]/best", "-g", vodURL,
	)
	urlBytes, err := cmdURL.Output()
	if err != nil {
		return nil, fmt.Errorf("yt-dlp -g video failed: %w", err)
	}
	streamURL := strings.TrimSpace(strings.Split(string(urlBytes), "\n")[0])
	if streamURL == "" {
		return nil, fmt.Errorf("empty video stream URL")
	}

	frameDir := filepath.Join(workDir, "sync_frames")
	_ = os.RemoveAll(frameDir)
	if err := os.MkdirAll(frameDir, 0o755); err != nil {
		return nil, err
	}

	fpsExpr := fmt.Sprintf("fps=1/%d", stepSec)
	cmdFF := exec.CommandContext(ctx, ffmpegPath,
		"-hide_banner", "-loglevel", "error", "-y",
		"-ss", formatHHMMSS(startSec),
		"-t", formatHHMMSS(durationSec),
		"-i", streamURL,
		"-vf", fpsExpr,
		"-q:v", "4",
		filepath.Join(frameDir, "f_%04d.jpg"),
	)
	if out, err := cmdFF.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg sync frames failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	entries, err := os.ReadDir(frameDir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".jpg") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	var samples []ScoreSample
	for i, name := range names {
		f, err := os.Open(filepath.Join(frameDir, name))
		if err != nil {
			continue
		}
		img, _, err := image.Decode(f)
		_ = f.Close()
		if err != nil {
			continue
		}
		// Top-center HUD scoreboard band (normalized 16:9 broadcast layout).
		b := img.Bounds()
		w, h := b.Dx(), b.Dy()
		roi := cropSubImage(img, image.Rect(
			b.Min.X+int(float64(w)*0.38),
			b.Min.Y,
			b.Min.X+int(float64(w)*0.62),
			b.Min.Y+int(float64(h)*0.10),
		))
		raw, err := reader.Read(ctx, roi)
		if err != nil {
			continue
		}
		left, right, ok := hudocr.ParseScore(raw.Text)
		samples = append(samples, ScoreSample{
			VODOffsetSec: startSec + i*stepSec,
			LeftScore:    left,
			RightScore:   right,
			Valid:        ok,
		})
	}
	return samples, nil
}

func cropSubImage(src image.Image, r image.Rectangle) image.Image {
	type subImager interface {
		SubImage(r image.Rectangle) image.Image
	}
	if si, ok := src.(subImager); ok {
		return si.SubImage(r)
	}
	dst := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			dst.Set(x-r.Min.X, y-r.Min.Y, src.At(x, y))
		}
	}
	return dst
}

func parseIntSafe(s string) int {
	v, _ := strconv.Atoi(strings.TrimSpace(s))
	return v
}
