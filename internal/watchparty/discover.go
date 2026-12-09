package watchparty

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DiscoverOptions configures auto-discovery of Twitch & YouTube watch parties.
type DiscoverOptions struct {
	YTDLPPath       string
	Channels        []Channel
	MaxPerChannel   int
	YouTubeFallback bool
	MinDurationSec  int
}

// Discover finds candidate Twitch & YouTube watch-party VODs matching a VCT match.
func Discover(ctx context.Context, q MatchQuery, opts DiscoverOptions) ([]CandidateVOD, error) {
	ytdlp := opts.YTDLPPath
	if ytdlp == "" {
		ytdlp = "yt-dlp"
	}
	channels := opts.Channels
	if len(channels) == 0 {
		channels = DefaultChannels()
	}
	maxPer := opts.MaxPerChannel
	if maxPer <= 0 {
		maxPer = 8
	}
	minDur := opts.MinDurationSec
	if minDur <= 0 {
		minDur = 1200 // >= 20 min to filter out short clips
	}

	seen := map[string]bool{}
	var out []CandidateVOD

	// Layer 1: Registered coach/analyst channels (handles Twitch titles without team names).
	for _, ch := range channels {
		items, err := listPlaylistFlat(ctx, ytdlp, ch.URL, maxPer)
		if err != nil {
			continue
		}
		for _, it := range items {
			if it.DurationSec > 0 && it.DurationSec < minDur {
				continue
			}
			score := scoreTitle(it.Title, q)
			// If timestamp is missing on flat-playlist, probe only title-matched or top candidates.
			if score == 0 && !q.MatchStartUTC.IsZero() {
				// Keep top 2 recent archives per channel for UTC-window check if desired.
				continue
			}
			it.Platform = ch.Platform
			it.Channel = ch.Name
			it.Language = ch.Language
			it.MatchScore = score
			it.DiscoveryMode = "channel_date"
			if it.Platform == "twitch" && !strings.HasPrefix(it.URL, "http") {
				id := strings.TrimPrefix(it.ID, "v")
				it.URL = "https://www.twitch.tv/videos/" + id
			} else if it.Platform == "youtube" && !strings.HasPrefix(it.URL, "http") {
				it.URL = "https://www.youtube.com/watch?v=" + it.ID
			}
			if !seen[it.URL] {
				seen[it.URL] = true
				out = append(out, it)
			}
		}
	}

	// Layer 2: Open YouTube search fallback.
	if opts.YouTubeFallback && q.TeamA != "" && q.TeamB != "" {
		searchExpr := fmt.Sprintf("ytsearch6:%s vs %s VALORANT watch party", q.TeamA, q.TeamB)
		items, err := listPlaylistFlat(ctx, ytdlp, searchExpr, 6)
		if err == nil {
			for _, it := range items {
				if it.DurationSec > 0 && it.DurationSec < minDur {
					continue
				}
				it.Platform = "youtube"
				if it.Channel == "" || it.Channel == "NA" {
					it.Channel = "YouTube"
				}
				if !strings.HasPrefix(it.URL, "http") {
					it.URL = "https://www.youtube.com/watch?v=" + it.ID
				}
				it.MatchScore = scoreTitle(it.Title, q)
				it.DiscoveryMode = "youtube_search"
				if !seen[it.URL] {
					seen[it.URL] = true
					out = append(out, it)
				}
			}
		}
	}

	// Probe exact UTC start timestamp for top candidates to compute EstOffsetSec.
	for i := range out {
		if !q.MatchStartUTC.IsZero() && out[i].StartedAtUTC.IsZero() && i < 6 {
			if ts, subOnly, err := probeVODStart(ctx, ytdlp, out[i].URL); err == nil {
				out[i].SubOnly = subOnly
				if !ts.IsZero() {
					out[i].StartedAtUTC = ts
					diff := int(q.MatchStartUTC.Sub(ts).Seconds())
					if diff >= -600 && diff <= out[i].DurationSec {
						if diff < 0 {
							diff = 0
						}
						out[i].EstOffsetSec = diff
						out[i].MatchScore += 2.0
					}
				}
			}
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].MatchScore != out[j].MatchScore {
			return out[i].MatchScore > out[j].MatchScore
		}
		return out[i].DurationSec > out[j].DurationSec
	})
	return out, nil
}

func listPlaylistFlat(ctx context.Context, ytdlp, target string, maxItems int) ([]CandidateVOD, error) {
	args := []string{
		"--no-update", "--quiet", "--no-warnings",
		"--flat-playlist",
		"--playlist-end", strconv.Itoa(maxItems),
		"--print", "%(id)s\t%(duration)s\t%(uploader)s\t%(url)s\t%(title)s",
		target,
	}
	cmd := exec.CommandContext(ctx, ytdlp, args...)
	b, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var out []CandidateVOD
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 5)
		if len(parts) < 5 {
			continue
		}
		durFloat, _ := strconv.ParseFloat(parts[1], 64)
		out = append(out, CandidateVOD{
			ID:          parts[0],
			DurationSec: int(durFloat),
			Channel:     parts[2],
			URL:         parts[3],
			Title:       parts[4],
		})
	}
	return out, nil
}

func probeVODStart(ctx context.Context, ytdlp, vodURL string) (time.Time, bool, error) {
	cmd := exec.CommandContext(ctx, ytdlp,
		"--no-update", "--quiet", "--no-warnings", "--skip-download",
		"--print", "%(timestamp)s\t%(availability)s",
		vodURL,
	)
	b, err := cmd.Output()
	if err != nil {
		msg := strings.ToLower(err.Error())
		return time.Time{}, strings.Contains(msg, "subscriber"), err
	}
	parts := strings.SplitN(strings.TrimSpace(string(b)), "\t", 2)
	if len(parts) == 0 {
		return time.Time{}, false, nil
	}
	subOnly := len(parts) > 1 && strings.Contains(strings.ToLower(parts[1]), "subscriber")
	sec, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || sec <= 0 {
		return time.Time{}, subOnly, nil
	}
	return time.Unix(sec, 0).UTC(), subOnly, nil
}

func scoreTitle(title string, q MatchQuery) float64 {
	lo := strings.ToLower(title)
	score := 0.0
	if q.TeamA != "" && strings.Contains(lo, strings.ToLower(q.TeamA)) {
		score += 3.0
	}
	if q.TeamB != "" && strings.Contains(lo, strings.ToLower(q.TeamB)) {
		score += 3.0
	}
	if q.Event != "" && strings.Contains(lo, strings.ToLower(q.Event)) {
		score += 1.5
	}
	for _, kw := range []string{"watch party", "watchparty", "vct", "同時視聴", "解説", "vod review", "kickoff", "masters", "champions"} {
		if strings.Contains(lo, kw) {
			score += 0.5
			break
		}
	}
	return score
}

// BuildDeepLink formats a platform-specific timestamp link (Twitch ?t=1h06m00s / YouTube &t=3960s).
func BuildDeepLink(platform, baseURL string, offsetSec int) string {
	if offsetSec < 0 {
		offsetSec = 0
	}
	if platform == "twitch" {
		h := offsetSec / 3600
		m := (offsetSec % 3600) / 60
		s := offsetSec % 60
		sep := "?"
		if strings.Contains(baseURL, "?") {
			sep = "&"
		}
		return fmt.Sprintf("%s%st=%dh%02dm%02ds", baseURL, sep, h, m, s)
	}
	sep := "?"
	if strings.Contains(baseURL, "?") {
		sep = "&"
	}
	return fmt.Sprintf("%s%st=%ds", baseURL, sep, offsetSec)
}
