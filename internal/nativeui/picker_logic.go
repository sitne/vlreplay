package nativeui

// Pure list logic for the picker: search, source filtering, ordering, the meta
// line under a row's title, the local .vrf list's de-duplication / search /
// sorting / collapse pipeline, and the formatting helpers the local .vrf list
// and the ingest job rows read. Mirrors src/lib/replayList.ts and
// src/lib/jobStatus.ts; nothing here touches App state, so the rules are
// unit-testable on plain values.

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
)

// filterPickerReplays keeps the replays matching query — title, custom title,
// map, players or id, case-insensitively — and the source filter ("" for all).
// It returns a new slice and never modifies items.
func filterPickerReplays(items []library.ReplaySummary, query string, source library.ReplaySource) []library.ReplaySummary {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]library.ReplaySummary, 0, len(items))
	for _, item := range items {
		if source != "" && item.Source != source {
			continue
		}
		if q != "" && !replayMatchesQuery(item, q) {
			continue
		}
		out = append(out, item)
	}
	return out
}

// replayMatchesQuery reports whether the lowercase query appears in anything
// the search claims to search: the generated title, the custom title, the map
// name, the players label or the raw id.
func replayMatchesQuery(item library.ReplaySummary, q string) bool {
	for _, field := range []string{item.Title, item.CustomTitle, item.MapName, item.PlayersLabel, item.ID} {
		if strings.Contains(strings.ToLower(field), q) {
			return true
		}
	}
	return false
}

// sortPickerReplays returns items ordered by one key of the sort select and a
// direction, tie-breaking the way the WebView's sortReplays does so equal keys
// never shuffle between frames. The comparison is a lowercase string compare:
// Go has no locale collation here, so Japanese titles order by code point
// rather than kana order (documented deviation from Intl.Collator).
func sortPickerReplays(items []library.ReplaySummary, field pickerSortField, desc bool) []library.ReplaySummary {
	out := make([]library.ReplaySummary, len(items))
	copy(out, items)
	title := func(item library.ReplaySummary) string {
		return strings.ToLower(listTitle(item))
	}
	mapName := func(item library.ReplaySummary) string {
		return strings.ToLower(item.MapName)
	}
	switch field {
	case pickerSortFieldTitle:
		sort.SliceStable(out, func(i, j int) bool {
			if a, b := title(out[i]), title(out[j]); a != b {
				if desc {
					return a > b
				}
				return a < b
			}
			return out[i].ModifiedMs > out[j].ModifiedMs
		})
	case pickerSortFieldMap:
		sort.SliceStable(out, func(i, j int) bool {
			if a, b := mapName(out[i]), mapName(out[j]); a != b {
				if desc {
					return a > b
				}
				return a < b
			}
			return out[i].ModifiedMs > out[j].ModifiedMs
		})
	case pickerSortFieldRounds:
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].RoundCount != out[j].RoundCount {
				if desc {
					return out[i].RoundCount > out[j].RoundCount
				}
				return out[i].RoundCount < out[j].RoundCount
			}
			return out[i].ModifiedMs > out[j].ModifiedMs
		})
	default: // pickerSortFieldUpdated
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].ModifiedMs != out[j].ModifiedMs {
				if desc {
					return out[i].ModifiedMs > out[j].ModifiedMs
				}
				return out[i].ModifiedMs < out[j].ModifiedMs
			}
			return title(out[i]) < title(out[j])
		})
	}
	return out
}

// pickerSourceCounts counts the library by source, for the filter buttons.
func pickerSourceCounts(items []library.ReplaySummary) (all, v2t, vlrr, imported int) {
	for _, item := range items {
		switch item.Source {
		case library.SourceV2T:
			v2t++
		case library.SourceVLRR:
			vlrr++
		default:
			imported++
		}
	}
	return len(items), v2t, vlrr, imported
}

// pickerMetaLine is the line under a row's title: map · score · rounds ·
// duration · players. The map is left out when the title already starts with it
// (the generated titles do), as the WebView's shouldShowMapInMeta decides.
func pickerMetaLine(item library.ReplaySummary) string {
	parts := make([]string, 0, 5)
	display := strings.TrimSpace(listTitle(item))
	mapName := strings.TrimSpace(item.MapName)
	if mapName != "" && !strings.HasPrefix(strings.ToLower(display), strings.ToLower(mapName)) {
		parts = append(parts, mapName)
	}
	if item.ScoreText != "" {
		parts = append(parts, item.ScoreText)
	}
	parts = append(parts, fmt.Sprintf("%dR", item.RoundCount))
	parts = append(parts, pickerDuration(item.DurationMs))
	if item.PlayersLabel != "" {
		parts = append(parts, item.PlayersLabel)
	}
	return strings.Join(parts, " · ")
}

// pickerDuration formats milliseconds as m:ss, or "--:--" when the replay
// carries no duration, as the WebView does.
func pickerDuration(ms int64) string {
	if ms <= 0 {
		return "--:--"
	}
	return formatDuration(ms)
}

// formatUpdatedAt renders an epoch as "MM/DD HH:mm" in local time, or "—" when
// the timestamp cannot be trusted, as src/lib/replayList.ts does.
func formatUpdatedAt(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return time.UnixMilli(ms).Local().Format("01/02 15:04")
}

// formatBytes renders a byte count as "12 KB" / "1.5 MB", as the WebView's
// formatBytes does.
func formatBytes(bytes int64) string {
	if bytes < 0 {
		bytes = 0
	}
	if bytes < 1024*1024 {
		kb := (bytes + 1023) / 1024
		if kb < 1 {
			kb = 1
		}
		return fmt.Sprintf("%d KB", kb)
	}
	return fmt.Sprintf("%.1f MB", float64(bytes)/(1024*1024))
}

// vrfSourceLabel names where a discovered local .vrf came from.
func vrfSourceLabel(source string) string {
	switch source {
	case "demos":
		return "Demos"
	case "vlrr":
		return "vlrr"
	case "upload":
		return "Upload"
	default:
		return source
	}
}

// ---- local .vrf list pipeline ---------------------------------------------

// vrfListItem is one row of the local .vrf list after de-duplication. It
// embeds the API item so the parse/open handler keeps working unchanged, and
// adds the merged provenance:
//
//   - Sources is every source that reported this exact file, in first-seen
//     order, so a merged row renders "Demos + vlrr" instead of hiding where
//     the file came from.
//   - Merged is how many duplicate rows were folded into this one; the list
//     header sums them into "重複N件を統合" and a merged row shows its own
//     count.
//
// When a duplicate is already parsed (Cached) and the kept copy is not, the
// merged row adopts the cached copy's VRFKey and ReplayID — otherwise its
// 開く would resolve a replay that was never ingested, as replayList.ts's
// dedupeVrfs documents.
type vrfListItem struct {
	ingest.LocalVRFItem
	Sources []string
	Merged  int
}

// vrfDedupeKey is the collapse key: the same filename and size are the same
// physical file, as replayList.ts's vrfDedupeKey. Different sizes under the
// same name stay separate rows.
func vrfDedupeKey(item ingest.LocalVRFItem) string {
	return item.Filename + "\x00" + strconv.FormatInt(item.SizeBytes, 10)
}

// dedupeVrfs merges the rows the local scanner reports once per source
// directory: equal filename and size become one row that keeps the first-seen
// item, lists every source that reported it, counts the duplicates merged away
// and adopts a cached copy's keys.
func dedupeVrfs(items []ingest.LocalVRFItem) []vrfListItem {
	rows := make([]vrfListItem, 0, len(items))
	byKey := make(map[string]int, len(items))
	for _, item := range items {
		key := vrfDedupeKey(item)
		if i, ok := byKey[key]; ok {
			row := &rows[i]
			row.Merged++
			if !vrfHasSource(row.Sources, item.Source) {
				row.Sources = append(row.Sources, item.Source)
			}
			if item.Cached && !row.Cached {
				row.VRFKey = item.VRFKey
				row.ReplayID = item.ReplayID
				row.Cached = true
			}
			continue
		}
		byKey[key] = len(rows)
		rows = append(rows, vrfListItem{LocalVRFItem: item, Sources: []string{item.Source}})
	}
	return rows
}

// vrfHasSource reports whether sources already names source.
func vrfHasSource(sources []string, source string) bool {
	for _, s := range sources {
		if s == source {
			return true
		}
	}
	return false
}

// vrfSourceLabels renders a row's merged provenance: ["demos", "vlrr"] becomes
// "Demos + vlrr". A row with no source falls back to Upload, as the WebView's
// vrfSourceLabel does.
func vrfSourceLabels(sources []string) string {
	if len(sources) == 0 {
		return vrfSourceLabel("upload")
	}
	labels := make([]string, 0, len(sources))
	for _, source := range sources {
		labels = append(labels, vrfSourceLabel(source))
	}
	return strings.Join(labels, " + ")
}

// filterVrfs keeps the local .vrf rows matching query, case-insensitively and
// whitespace-tolerantly, and returns a new slice. The haystack is the filename
// (the row's title), the source ids and their labels, and the replay id of an
// already-parsed row: replayList.ts's filterVrfs fields plus the replay id,
// which the native list exposes and a user may paste.
func filterVrfs(items []vrfListItem, query string) []vrfListItem {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]vrfListItem, 0, len(items))
	if q == "" {
		return append(out, items...)
	}
	for _, item := range items {
		if vrfMatchesQuery(item, q) {
			out = append(out, item)
		}
	}
	return out
}

// vrfMatchesQuery reports whether the lowercase query appears in what the
// local .vrf search claims to cover.
func vrfMatchesQuery(item vrfListItem, q string) bool {
	if strings.Contains(strings.ToLower(item.Filename), q) ||
		strings.Contains(strings.ToLower(item.Source), q) ||
		strings.Contains(strings.ToLower(item.ReplayID), q) {
		return true
	}
	for _, source := range item.Sources {
		if strings.Contains(strings.ToLower(source), q) ||
			strings.Contains(strings.ToLower(vrfSourceLabel(source)), q) {
			return true
		}
	}
	return false
}

// sortVrfs returns the local .vrf rows ordered by one key of the import tab's
// sort select and a direction, tie-breaking as replayList.ts's sortVrfs does so
// equal rows never shuffle between frames. The text comparison is a lowercase
// string compare: Go has no locale collation here, the deviation from
// Intl.Collator the library sorts already document.
func sortVrfs(items []vrfListItem, field vrfSortField, desc bool) []vrfListItem {
	out := make([]vrfListItem, len(items))
	copy(out, items)
	filename := func(item vrfListItem) string { return strings.ToLower(item.Filename) }
	source := func(item vrfListItem) string { return strings.ToLower(item.Source) }
	switch field {
	case vrfSortFieldName:
		sort.SliceStable(out, func(i, j int) bool {
			if a, b := filename(out[i]), filename(out[j]); a != b {
				if desc {
					return a > b
				}
				return a < b
			}
			if a, b := source(out[i]), source(out[j]); a != b {
				if desc {
					return a > b
				}
				return a < b
			}
			if desc {
				return out[i].SizeBytes > out[j].SizeBytes
			}
			return out[i].SizeBytes < out[j].SizeBytes
		})
	default: // vrfSortFieldUpdated
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].ModifiedMs != out[j].ModifiedMs {
				if desc {
					return out[i].ModifiedMs > out[j].ModifiedMs
				}
				return out[i].ModifiedMs < out[j].ModifiedMs
			}
			return filename(out[i]) < filename(out[j])
		})
	}
	return out
}

// collapseVrfs returns the first page unless expanded. An active search always
// shows every match, so a query can never be silently truncated by the
// collapse threshold, as replayList.ts's collapseVrfs guarantees.
func collapseVrfs(items []vrfListItem, expanded, searching bool) []vrfListItem {
	out := make([]vrfListItem, 0, len(items))
	out = append(out, items...)
	if expanded || searching {
		return out
	}
	if len(out) > pickerVRFPageSize {
		out = out[:pickerVRFPageSize]
	}
	return out
}

// jobKindLabel is the badge of an ingest job: which ingest path made it.
func jobKindLabel(kind string) string {
	switch kind {
	case "v2t":
		return "VLR / VOD"
	case "vrf":
		return ".VRF"
	case ingest.KindVOD:
		return "VOD 解析"
	default:
		return kind
	}
}

// jobActive reports whether a job is still queued or running.
func jobActive(status string) bool {
	return status == ingestStatusQueued || status == ingestStatusRunning
}

// jobStatusLabel is the state of an ingest job in Japanese.
func jobStatusLabel(status string) string {
	switch status {
	case ingestStatusQueued:
		return "待機中"
	case ingestStatusRunning:
		return "実行中"
	case ingestStatusCompleted:
		return "完了"
	case ingestStatusFailed:
		return "失敗"
	default:
		return status
	}
}

// jobProgressPct is a job's progress as 0-100 for the bar and the label.
func jobProgressPct(progress float64) int {
	if progress < 0 {
		progress = 0
	}
	if progress > 1 {
		progress = 1
	}
	return int(progress*100 + 0.5)
}

// jobDisplayTitle names a job: its title, else its job id.
func jobDisplayTitle(job ingest.IngestJob) string {
	if title := strings.TrimSpace(job.Title); title != "" {
		return title
	}
	return job.JobID
}

// jobDetail is the line under a job's row: its error, else what it is doing,
// else whether the library has it.
func jobDetail(job ingest.IngestJob) string {
	if detail := strings.TrimSpace(job.Error); detail != "" {
		return detail
	}
	if detail := strings.TrimSpace(job.Message); detail != "" {
		return detail
	}
	switch job.Status {
	case ingestStatusCompleted:
		return "ライブラリから開けます"
	case ingestStatusFailed:
		return "取り込みに失敗しました"
	case ingestStatusRunning:
		return "処理中..."
	default:
		return "待機中..."
	}
}

// jobActionable reports whether a job row offers 開く: the job finished and the
// library holds the replay it produced.
func jobActionable(job ingest.IngestJob) bool {
	return job.Status == ingestStatusCompleted && strings.TrimSpace(job.ReplayID) != ""
}

// activeJobCount counts the jobs queued or running.
func activeJobCount(jobs []ingest.IngestJob) int {
	n := 0
	for i := range jobs {
		if jobActive(jobs[i].Status) {
			n++
		}
	}
	return n
}

// jobPollDue reports whether a background job poll should start now: jobs are
// active, no poll is running and the last one is at least jobPollInterval old.
// It is a pure function so the throttle is testable without a window.
func jobPollDue(now, last time.Time, busy, active bool) bool {
	if busy || !active {
		return false
	}
	return now.Sub(last) >= jobPollInterval
}

// pickerVodURLs is the VOD URLs to offer for the selected map of a VLR.gg
// inspection: the map's own URLs, else the match's, as the WebView falls back.
func pickerVodURLs(result *ingest.VLRInspectResult, mapIndex int) []string {
	if result == nil {
		return nil
	}
	if mapIndex >= 0 && mapIndex < len(result.Maps) {
		if urls := result.Maps[mapIndex].VodURLs; len(urls) > 0 {
			return urls
		}
	}
	return result.AllVodURL
}

// pickerMapSlug is the map slug StartV2TJob needs for a VLR.gg map entry.
func pickerMapSlug(m ingest.VLRMapInfo) string {
	if slug := strings.TrimSpace(m.MapSlug); slug != "" {
		return strings.ToLower(slug)
	}
	return strings.ToLower(strings.TrimSpace(m.MapName))
}

// pickerVLRTitle is the job title the WebView gives a VLR.gg extraction:
// "Team A vs Team B — Map".
func pickerVLRTitle(result *ingest.VLRInspectResult, m ingest.VLRMapInfo) string {
	if result == nil {
		return m.MapName
	}
	return fmt.Sprintf("%s vs %s — %s", result.TeamA, result.TeamB, m.MapName)
}

// pickerVLRPlayers is the roster line of a VLR.gg map: up to six
// "name(agent)" entries.
func pickerVLRPlayers(m ingest.VLRMapInfo) string {
	if len(m.Players) == 0 {
		return ""
	}
	limit := len(m.Players)
	if limit > 6 {
		limit = 6
	}
	names := make([]string, 0, limit+1)
	for _, p := range m.Players[:limit] {
		names = append(names, fmt.Sprintf("%s(%s)", p.Name, p.Agent))
	}
	line := "選手: " + strings.Join(names, ", ")
	if len(m.Players) > limit {
		line += " ..."
	}
	return line
}
