package ingest

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/sitne/vlreplay/internal/vod"
)

// VODRangeSource explains how a VOD time slice was inferred.
const (
	VODRangeNone          = ""
	VODRangeNextMap       = "next_map"
	VODRangeScoreEstimate = "score_estimate"
	VODRangeManualNeeded  = "manual_needed"
)

// VODRangeEstimate is the inferred [StartSec, EndSec] clip window for a single
// map inside a multi-hour tournament broadcast archive.
type VODRangeEstimate struct {
	SelectedURL  string
	VideoID      string
	HasTimestamp bool
	StartSec     *int
	EndSec       *int
	Source       string
	TotalRounds  int
	// Warnings are recoverable notes about the estimate, such as the end being
	// clamped to internal/vod's maximum window. They are not errors: the range
	// is usable, the caller only has to tell the user what was trimmed.
	Warnings []string
}

const (
	vodStartLeadInSec   = 30  // start 30s before VLR timestamp so round-1 buy phase isn't clipped
	vodSecPerRound      = 160 // ~2m40s/round average including pauses
	vodEndBufferSec     = 600 // +10m safety buffer for tech pauses / OT
	vodDefaultRounds    = 24
	vodMinClipWindowSec = 300 // ignore next-map timestamps <=5m after start (likely bad metadata)
)

var (
	hmsTokenRe = regexp.MustCompile(`(?i)(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s?)?`)
	ytIDPathRe = regexp.MustCompile(`^/(?:live|shorts|embed)/([A-Za-z0-9_-]{6,})`)
	twIDPathRe = regexp.MustCompile(`^/videos/(\d+)`)
)

// ParseVODTimestamp extracts a canonical platform video identifier and start
// timestamp (in seconds) from a YouTube or Twitch VOD URL.
func ParseVODTimestamp(rawURL string) (videoID string, startSec int, hasTimestamp bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return "", 0, false
	}
	host := strings.ToLower(strings.TrimPrefix(u.Hostname(), "www."))
	host = strings.TrimPrefix(host, "m.")

	switch host {
	case "youtube.com":
		if v := strings.TrimSpace(u.Query().Get("v")); v != "" {
			videoID = "yt:" + v
		} else if m := ytIDPathRe.FindStringSubmatch(u.Path); len(m) == 2 {
			videoID = "yt:" + m[1]
		}
	case "youtu.be":
		id := strings.Trim(u.Path, "/")
		if id != "" {
			videoID = "yt:" + strings.Split(id, "/")[0]
		}
	case "twitch.tv":
		if m := twIDPathRe.FindStringSubmatch(u.Path); len(m) == 2 {
			videoID = "tw:" + m[1]
		}
	}

	rawT := u.Query().Get("t")
	if rawT == "" {
		rawT = u.Query().Get("start")
	}
	if rawT == "" && strings.HasPrefix(u.Fragment, "t=") {
		rawT = strings.TrimPrefix(u.Fragment, "t=")
	}
	if sec, ok := parseTimestampParam(rawT); ok {
		return videoID, sec, true
	}
	return videoID, 0, false
}

func parseTimestampParam(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	// Plain integer seconds or "<N>s".
	trimmedS := strings.TrimSuffix(strings.ToLower(s), "s")
	if n, err := strconv.Atoi(trimmedS); err == nil && n >= 0 {
		return n, true
	}
	// Clock format HH:MM:SS or MM:SS.
	if strings.Contains(s, ":") {
		return ParseClockSec(s)
	}
	// Go/YouTube/Twitch h/m/s format (e.g. "1h25m20s", "01h25m20s", "85m20s").
	low := strings.ToLower(s)
	if !strings.ContainsAny(low, "hms") {
		return 0, false
	}
	m := hmsTokenRe.FindStringSubmatch(low)
	if len(m) != 4 || (m[1] == "" && m[2] == "" && m[3] == "") {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	se, _ := strconv.Atoi(m[3])
	return h*3600 + mi*60 + se, true
}

// FormatClockSec formats seconds as H:MM:SS (or M:SS when under an hour).
func FormatClockSec(sec int) string {
	if sec < 0 {
		sec = 0
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// ParseClockSec parses "H:MM:SS", "MM:SS", or plain seconds into seconds.
func ParseClockSec(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	if !strings.Contains(s, ":") {
		n, err := strconv.Atoi(strings.TrimSuffix(strings.ToLower(s), "s"))
		if err != nil || n < 0 {
			return 0, false
		}
		return n, true
	}
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	vals := make([]int, len(parts))
	for i, part := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || n < 0 {
			return 0, false
		}
		vals[i] = n
	}
	if len(vals) == 2 {
		return vals[0]*60 + vals[1], true
	}
	return vals[0]*3600 + vals[1]*60 + vals[2], true
}

// PickPreferredVODURL selects the best VOD URL from a list: preferring
// YouTube URLs with an explicit timestamp, then any timestamped VOD, then
// YouTube without timestamp, then the first URL.
func PickPreferredVODURL(urls []string) string {
	best := ""
	bestRank := -1
	for _, raw := range urls {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		vid, _, hasTS := ParseVODTimestamp(s)
		isYT := strings.HasPrefix(vid, "yt:")
		rank := 0
		switch {
		case isYT && hasTS:
			rank = 4
		case hasTS:
			rank = 3
		case isYT:
			rank = 2
		default:
			rank = 1
		}
		if rank > bestRank {
			bestRank = rank
			best = s
		}
	}
	return best
}

// EstimateVLRMapVODRange infers the [StartSec, EndSec] clip window for map
// targetIdx in a VLR.gg match result.
//
// When the selected VOD URL carries a ?t= timestamp:
//   - StartSec is rawStart - 30s (clamped to 0) to preserve round-1 buy phase.
//   - If a later map in the same match shares the same video ID with a later
//     timestamp (>5m after rawStart), EndSec uses that next map's timestamp.
//   - Otherwise EndSec is estimated from (ScoreA+ScoreB)*160s + 600s so a
//     7-hour broadcast archive never downloads in full.
//
// The inferred window never exceeds vod.MaxRangeSeconds: an end past the cap is
// trimmed to start + MaxRangeSeconds and the trim is reported in Warnings, so
// the caller can show it instead of failing the extraction with
// vod.ErrRangeTooLong.
func EstimateVLRMapVODRange(maps []VLRMapInfo, targetIdx int, allVodURLs []string, overrideURL string) VODRangeEstimate {
	if targetIdx < 0 || targetIdx >= len(maps) {
		return VODRangeEstimate{}
	}
	target := maps[targetIdx]
	chosen := strings.TrimSpace(overrideURL)
	if chosen == "" {
		candidates := target.VodURLs
		if len(candidates) == 0 {
			candidates = allVodURLs
		}
		chosen = PickPreferredVODURL(candidates)
	}
	if chosen == "" {
		return VODRangeEstimate{}
	}

	vid, rawStart, hasTS := ParseVODTimestamp(chosen)
	est := VODRangeEstimate{
		SelectedURL:  chosen,
		VideoID:      vid,
		HasTimestamp: hasTS,
		TotalRounds:  target.ScoreA + target.ScoreB,
	}
	if !hasTS {
		if vid != "" {
			est.Source = VODRangeManualNeeded
		}
		return est
	}

	start := rawStart - vodStartLeadInSec
	if start < 0 {
		start = 0
	}
	est.StartSec = &start

	// Prefer the next map's timestamp on the same broadcast video as an exact upper bound.
	if vid != "" {
		bestNext := 0
		for i := targetIdx + 1; i < len(maps); i++ {
			for _, u := range maps[i].VodURLs {
				nvid, nstart, nhas := ParseVODTimestamp(u)
				if nhas && nvid == vid && nstart-rawStart > vodMinClipWindowSec {
					if bestNext == 0 || nstart < bestNext {
						bestNext = nstart
					}
				}
			}
		}
		if bestNext > 0 {
			end := clampVODRangeEnd(&est, start, bestNext)
			est.EndSec = &end
			est.Source = VODRangeNextMap
			return est
		}
	}

	rounds := est.TotalRounds
	if rounds <= 0 {
		rounds = vodDefaultRounds
	}
	end := clampVODRangeEnd(&est, start, rawStart+rounds*vodSecPerRound+vodEndBufferSec)
	est.EndSec = &end
	est.Source = VODRangeScoreEstimate
	return est
}

// clampVODRangeEnd caps the inferred end at vod.MaxRangeSeconds after start and
// records why. A broadcast whose maps are further apart than the cap (long
// analysis desks between maps) has no exact upper bound the extractor accepts,
// so trimming it to the cap is better than failing the whole run with
// ErrRangeTooLong — as long as the trim is visible to the caller.
func clampVODRangeEnd(est *VODRangeEstimate, start, end int) int {
	limit := start + vod.MaxRangeSeconds
	if end <= limit {
		return end
	}
	est.Warnings = append(est.Warnings, fmt.Sprintf(
		"推定区間が上限 %s を超えるため、終了を %s に切り詰めました（推定 %s）",
		FormatClockSec(vod.MaxRangeSeconds), FormatClockSec(limit), FormatClockSec(end)))
	return limit
}
