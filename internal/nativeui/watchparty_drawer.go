package nativeui

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/watchparty"
)

type watchpartyState struct {
	loaded   bool
	tracks   []*watchparty.TrackIndex
	rounds   []*watchparty.RoundIndex
	trackErr string
	roundErr string
	query    string
	hits     []watchparty.RoundSearchHit
	hitsErr  string
}

type roundJump struct {
	replayID string
	round    int
}

func validateExternalURL(rawURL string) (string, error) {
	if rawURL == "" {
		return "", fmt.Errorf("URL が空です")
	}
	if strings.TrimSpace(rawURL) != rawURL {
		return "", fmt.Errorf("URL の前後に空白があります")
	}
	for _, r := range rawURL {
		if r <= 0x20 || r == 0x7f {
			return "", fmt.Errorf("URL に空白または制御文字が含まれています")
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("http:// または https:// の URL のみ開けます: %q", rawURL)
	}
	if u.Host == "" {
		return "", fmt.Errorf("URL にホスト名がありません: %q", rawURL)
	}
	u.Scheme = scheme
	return u.String(), nil
}

func openExternalURL(rawURL string) error {
	target, err := validateExternalURL(rawURL)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	case "darwin":
		cmd = exec.Command("open", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	return cmd.Start()
}

func (a *App) launchExternalURL(rawURL string) error {
	target, err := validateExternalURL(rawURL)
	if err != nil {
		return err
	}
	if a.openURL != nil {
		return a.openURL(target)
	}
	return openExternalURL(target)
}

func (a *App) watchpartyDir() string {
	return filepath.Join(dataDirOf(a.paths), "watchparty")
}

func (a *App) ensureWatchpartyLoaded() {
	if a.watchparty.loaded {
		return
	}
	a.watchparty.loaded = true
	dir := a.watchpartyDir()
	if tracks, err := watchparty.LoadTrackDir(dir); err != nil {
		if !os.IsNotExist(err) {
			a.watchparty.trackErr = err.Error()
		}
	} else {
		a.watchparty.tracks = tracks
	}
	if rounds, err := watchparty.LoadRoundDir(dir); err != nil {
		if !os.IsNotExist(err) {
			a.watchparty.roundErr = err.Error()
		}
	} else {
		a.watchparty.rounds = rounds
	}
}

func (a *App) reloadWatchparty() {
	query := a.watchparty.query
	a.watchparty = watchpartyState{query: query}
	a.ensureWatchpartyLoaded()
}

func watchpartyPlatformFor(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "youtube"
	}
	host := strings.ToLower(u.Hostname())
	if host == "twitch.tv" || strings.HasSuffix(host, ".twitch.tv") {
		return "twitch"
	}
	return "youtube"
}

func watchpartyPlatformLabel(platform string) string {
	if platform == "twitch" {
		return "Twitch"
	}
	return "YouTube"
}

func (a *App) watchpartyVODURL(p *replaySession) (string, int, bool) {
	if p == nil || p.extras == nil || p.extras.Timing == nil {
		return "", 0, false
	}
	raw := strings.TrimSpace(p.extras.Timing.Video)
	if raw == "" {
		return "", 0, false
	}
	target, err := validateExternalURL(raw)
	if err != nil {
		return "", 0, false
	}
	return target, p.vodOffsetSeconds(), true
}

func (p *replaySession) vodOffsetSeconds() int {
	if p.extras != nil && p.extras.Timing != nil && p.bundle != nil &&
		p.roundIndex >= 0 && p.roundIndex < len(p.bundle.Rounds) {
		if tr, ok := p.extras.Timing.Rounds[strconv.Itoa(p.roundNumber)]; ok {
			localMs := p.tMs - float64(p.bundle.Rounds[p.roundIndex].ResetMs)
			offset := tr.StartSec + localMs/1000
			if offset < 0 {
				return 0
			}
			return int(offset)
		}
	}
	if p.tMs <= 0 {
		return 0
	}
	return int(p.tMs / 1000)
}

func (a *App) drawerWatchparty(c *ui.Context, p *replaySession) {
	a.ensureWatchpartyLoaded()
	a.drawerWatchpartyVOD(c, p)
	a.drawerWatchpartySegments(c, p)
	a.drawerWatchpartySearch(c, p)
}

func (a *App) drawerWatchpartyVOD(c *ui.Context, p *replaySession) {
	t := a.theme
	ui.Text(c, "元 VOD 動画リンク").FontSize(fontSizeSmall).Bold().TextColor(t.Accent)
	raw, offset, ok := a.watchpartyVODURL(p)
	if !ok {
		ui.Text(c, "このリプレイには元 VOD の URL が保存されていません。").
			FontSize(fontSizeSmall).TextColor(t.TextMuted)
		return
	}
	platform := watchpartyPlatformFor(raw)
	link := watchparty.BuildDeepLink(platform, raw, offset)
	ui.Textf(c, "%s · %s", watchpartyPlatformLabel(platform), formatDrawerClock(int64(offset)*1000)).
		FontSize(fontSizeMeta).TextColor(t.TextMuted).SingleLine()
	if ui.Button(c.Key("watchparty-vod-open"), "この時点の VOD を開く").Clicked() {
		if err := a.launchExternalURL(link); err != nil {
			a.notifyWarning("VOD を開けませんでした", err.Error())
		}
		c.Invalidate()
	}
}

func (a *App) drawerWatchpartySegments(c *ui.Context, p *replaySession) {
	t := a.theme
	decorativeRule(c)
	ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "ウォチパ同期解説").FontSize(fontSizeSmall).Bold().TextColor(t.Accent).Grow(1)
		if ui.Button(c.Key("watchparty-reload"), "再読込").FontSize(fontSizeMeta).Clicked() {
			a.reloadWatchparty()
			c.Invalidate()
		}
	})
	if a.watchparty.trackErr != "" {
		statusErrorLine(c, "ウォチパ索引の読み込みに失敗しました: "+a.watchparty.trackErr)
		return
	}
	if !p.canRecord() {
		ui.Text(c, "ラウンドが読み込まれていないため、解説を表示できません。").
			FontSize(fontSizeSmall).TextColor(t.TextMuted)
		return
	}
	shown := 0
	for _, track := range a.watchparty.tracks {
		if track == nil {
			continue
		}
		for _, seg := range track.Segments {
			if seg.RoundNum != p.roundNumber {
				continue
			}
			shown++
			a.drawerWatchpartySegmentCard(c, track, seg)
		}
	}
	if shown == 0 {
		ui.Textf(c, "ラウンド %d のウォチパ解説セグメントはありません。", p.roundNumber).
			FontSize(fontSizeSmall).TextColor(t.TextMuted)
	}
}

func (a *App) drawerWatchpartySegmentCard(c *ui.Context, track *watchparty.TrackIndex, seg watchparty.Segment) {
	t := a.theme
	ui.Column(c).FillWidth().Gap(spaceXS).Padding(spaceXS, spaceS).Radius(5).
		Background(ui.Hex(colorBGCard)).Children(func() {
		ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			name := strings.TrimSpace(track.Streamer)
			if name == "" {
				name = strings.TrimSpace(track.MatchLabel)
			}
			if name == "" {
				name = "ウォッチパーティ"
			}
			ui.Text(c, name).FontSize(fontSizeMeta).Bold().TextColor(t.Text).Grow(1).SingleLine()
			if seg.IsExtendedBreakdown {
				ui.Text(c, "[延長解説]").FontSize(fontSizeMeta).Bold().TextColor(t.Accent)
			}
		})
		ui.Text(c, watchpartySegmentSnippet(seg)).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		link := watchpartySegmentLink(track, seg)
		if link == "" {
			return
		}
		if ui.Button(c.Key("watchparty-open-"+track.Streamer+"-"+seg.ID), "動画を開く").
			FontSize(fontSizeMeta).Label("動画を開く: " + track.Streamer).Clicked() {
			if err := a.launchExternalURL(link); err != nil {
				a.notifyWarning("動画を開けませんでした", err.Error())
			}
			c.Invalidate()
		}
	})
}

func watchpartySegmentSnippet(seg watchparty.Segment) string {
	if text := strings.TrimSpace(seg.Topic); text != "" {
		return text
	}
	return "解説セグメント"
}

func watchpartySegmentLink(track *watchparty.TrackIndex, seg watchparty.Segment) string {
	if link := strings.TrimSpace(seg.DeepLinkURL); link != "" {
		if _, err := validateExternalURL(link); err == nil {
			return link
		}
	}
	base := strings.TrimSpace(track.SourceURL)
	if base == "" {
		return ""
	}
	if _, err := validateExternalURL(base); err != nil {
		return ""
	}
	return watchparty.BuildDeepLink(track.Platform, base, seg.VODOffsetSec)
}

func (a *App) drawerWatchpartySearch(c *ui.Context, p *replaySession) {
	t := a.theme
	decorativeRule(c)
	ui.Text(c, "AI 類似盤面検索 & ラウンド検索").FontSize(fontSizeSmall).Bold().TextColor(t.Accent)
	if a.watchparty.roundErr != "" {
		statusErrorLine(c, "ラウンド索引の読み込みに失敗しました: "+a.watchparty.roundErr)
		return
	}
	if len(a.watchparty.rounds) == 0 {
		ui.Text(c, "ウォッチパーティのラウンド索引がまだありません。").
			FontSize(fontSizeSmall).TextColor(t.TextMuted)
		ui.Text(c, "CLI で索引を作成してください。").FontSize(fontSizeMeta).TextColor(t.TextMuted)
		ui.Text(c, `vlreplay watchparty index-rounds -replay <リプレイID> -label "<試合名>"`).
			FontSize(fontSizeSmall).TextColor(t.Text)
		return
	}
	if !p.canRecord() {
		ui.Text(c, "ラウンドが読み込まれていないため、類似検索を実行できません。").
			FontSize(fontSizeSmall).TextColor(t.TextMuted)
		return
	}
	ui.Textf(c, "%d 件のラウンド索引を読み込み済み", len(a.watchparty.rounds)).
		FontSize(fontSizeMeta).TextColor(t.TextMuted)
	if ui.Button(c.Key("watchparty-similar"), "このラウンドに似た盤面を検索").Clicked() {
		a.searchSimilarRounds(p)
		c.Invalidate()
	}
	if a.watchparty.hitsErr != "" {
		statusErrorLine(c, "類似検索に失敗しました: "+a.watchparty.hitsErr)
	}
	for _, hit := range a.watchparty.hits {
		a.drawerRoundHit(c, p, hit, "類似")
	}
	input := ui.TextInput(c, &a.watchparty.query)
	input.FillWidth().Placeholder("キーワードでラウンドを絞り込む").
		Label("ラウンド検索")
	if input.Focused() {
		a.drawer.textFocused = true
	}
	if input.Changed() {
		c.Invalidate()
	}
	query := strings.TrimSpace(a.watchparty.query)
	if query == "" {
		return
	}
	filtered := filterRoundIndexes(a.watchparty.rounds, query)
	if len(filtered) == 0 {
		ui.Textf(c, "%q に一致するラウンドはありません。", query).
			FontSize(fontSizeSmall).TextColor(t.TextMuted)
		return
	}
	ui.Textf(c, "キーワード一致: %d 件", len(filtered)).
		FontSize(fontSizeMeta).TextColor(t.TextMuted)
	for _, hit := range filtered {
		a.drawerRoundHit(c, p, hit, "一致")
	}
}

func filterRoundIndexes(indexes []*watchparty.RoundIndex, query string) []watchparty.RoundSearchHit {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	var out []watchparty.RoundSearchHit
	for _, idx := range indexes {
		if idx == nil {
			continue
		}
		for _, r := range idx.Rounds {
			hay := strings.ToLower(strings.Join([]string{
				r.SummaryText, r.AttackStyle, r.DefenseStyle, r.PlantSite, r.WinningSide,
			}, "\n"))
			if strings.Contains(hay, q) {
				out = append(out, watchparty.RoundSearchHit{Round: r})
			}
		}
	}
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

func (a *App) drawerRoundHit(c *ui.Context, p *replaySession, hit watchparty.RoundSearchHit, kind string) {
	t := a.theme
	r := hit.Round
	label := strings.TrimSpace(r.MatchLabel)
	if label == "" {
		label = strings.TrimSpace(r.ReplayID)
	}
	if label == "" {
		label = "リプレイ"
	}
	ui.Column(c).FillWidth().Gap(2).Padding(spaceXS, spaceS).Radius(5).
		Background(ui.Hex(colorBGCard)).Children(func() {
		if kind == "類似" {
			ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				ui.Textf(c, "%s · R%d", label, r.RoundNumber).FontSize(fontSizeMeta).Bold().
					TextColor(t.Text).Grow(1).SingleLine()
				ui.Textf(c, "%.0f%%", hit.Similarity*100).FontSize(fontSizeMeta).Bold().
					TextColor(t.Accent)
			})
		} else {
			ui.Textf(c, "%s · R%d · %s", label, r.RoundNumber, dashIfEmpty(r.MapCode)).
				FontSize(fontSizeMeta).Bold().TextColor(t.Text).SingleLine()
		}
		if summary := strings.TrimSpace(r.SummaryText); summary != "" {
			ui.Text(c, summary).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		}
		tags := []string{}
		for _, tag := range []string{r.AttackStyle, r.DefenseStyle, r.PlantSite, r.WinningSide} {
			if tag = strings.TrimSpace(tag); tag != "" {
				tags = append(tags, tag)
			}
		}
		if len(tags) > 0 {
			ui.Text(c, strings.Join(tags, " · ")).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		}
		buttonLabel := fmt.Sprintf("類似ラウンド R%d へ移動", r.RoundNumber)
		if kind != "類似" {
			buttonLabel = fmt.Sprintf("ラウンド R%d を開く", r.RoundNumber)
		}
		key := fmt.Sprintf("watchparty-jump-%s-%s-%d", kind, r.ReplayID, r.RoundNumber)
		if ui.Button(c.Key(key), buttonLabel).FontSize(fontSizeMeta).Label(buttonLabel).Clicked() {
			a.jumpToIndexedRound(c, p, r)
			c.Invalidate()
		}
	})
}

func (a *App) searchSimilarRounds(p *replaySession) {
	a.watchparty.hits = nil
	a.watchparty.hitsErr = ""
	if !p.canRecord() {
		a.watchparty.hitsErr = "現在のラウンドを特定できません"
		return
	}
	hits, err := watchparty.FindSimilarRounds(a.watchparty.rounds, replaySearchID(p), p.roundNumber,
		watchparty.RoundSearchFilter{TopK: 5})
	if err != nil {
		a.watchparty.hitsErr = err.Error()
		return
	}
	a.watchparty.hits = hits
}

func replaySearchID(p *replaySession) string {
	if p == nil {
		return ""
	}
	if p.bundle != nil {
		if id := strings.TrimSpace(p.bundle.ReplayID); id != "" {
			return id
		}
	}
	return p.id
}

func (a *App) jumpToIndexedRound(c *ui.Context, p *replaySession, round watchparty.IndexedRound) {
	replayID := strings.TrimSpace(round.ReplayID)
	if replayID == "" {
		replayID = p.id
	}
	if a.indexedRoundOnCurrent(p, replayID) {
		a.seekToRoundNumber(c, p, round.RoundNumber)
		return
	}
	if a.summary(replayID) == nil {
		a.notifyWarning("リプレイが見つかりません",
			fmt.Sprintf("%q はライブラリにありません", replayID))
		return
	}
	a.pendingJump = roundJump{replayID: replayID, round: round.RoundNumber}
	a.openReplayAsync(replayID)
}

func (a *App) indexedRoundOnCurrent(p *replaySession, replayID string) bool {
	if p == nil || replayID == "" {
		return false
	}
	if p.id == replayID {
		return true
	}
	return p.bundle != nil && p.bundle.ReplayID == replayID
}

func (a *App) seekToRoundNumber(c *ui.Context, p *replaySession, roundNum int) {
	if p.bundle == nil || roundNum < 1 || roundNum > len(p.bundle.Rounds) {
		a.notifyWarning("ラウンドが見つかりません",
			fmt.Sprintf("R%d はこのリプレイにありません", roundNum))
		return
	}
	a.seekGlobal(c, p, float64(p.bundle.Rounds[roundNum-1].ResetMs))
	a.announceRoundSeek(p)
}

func (a *App) applyPendingRoundJump() {
	j := a.pendingJump
	if j.round <= 0 || a.rep == nil || a.rep.bundle == nil {
		return
	}
	if !a.indexedRoundOnCurrent(a.rep, j.replayID) {
		return
	}
	if j.round > len(a.rep.bundle.Rounds) {
		a.pendingJump = roundJump{}
		return
	}
	a.rep.clock.seek(float64(a.rep.bundle.Rounds[j.round-1].ResetMs), time.Now())
	a.rep.prepare(a.rep.clock.T())
	a.pendingJump = roundJump{}
}
