package nativeui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/watchparty"
)

func TestWatchPartyUIValidateExternalURL(t *testing.T) {
	for _, bad := range []string{
		"",
		"  ",
		" file:///C:/Windows/calc.exe",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"data:text/html,<b>x</b>",
		"ftp://example.com/file",
		"https://example.com/a b",
		"https://example.com/\npath",
		"https://",
	} {
		if got, err := validateExternalURL(bad); err == nil {
			t.Errorf("validateExternalURL(%q) = %q, want an error", bad, got)
		}
	}
	for _, good := range []string{
		"https://www.youtube.com/watch?v=abc123",
		"http://example.com/path?q=1",
		"https://www.twitch.tv/videos/123?t=0h10m00s",
	} {
		got, err := validateExternalURL(good)
		if err != nil || got == "" {
			t.Errorf("validateExternalURL(%q) = (%q, %v), want it accepted", good, got, err)
		}
	}
}

func newWatchPartyUIApp(t *testing.T) (*App, config.Paths, *replaySession) {
	t.Helper()
	a, paths := portableCorpusApp(t)
	item := portableVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	if p == nil || p.bundle == nil || len(p.bundle.Rounds) == 0 {
		t.Fatal("the opened replay has no rounds")
	}
	if len(p.bundle.Rounds) < 2 {
		extra := p.bundle.Rounds[0]
		extra.Index = 1
		extra.RoundNumber = 1
		extra.ResetMs = 60000
		extra.StartMs = 60000
		extra.BuyEndMs = 90000
		extra.EndMs = 115000
		p.bundle.Rounds = append(p.bundle.Rounds, extra)
		if p.bundle.DurationMs < 180000 {
			p.bundle.DurationMs = 180000
			p.clock.setDuration(float64(p.bundle.DurationMs))
		}
	}
	a.SeekTo(0)
	a.SetDrawerOpen(true)
	a.drawer.tab = drawerTabWatchparty
	return a, paths, p
}

func writeWatchPartyUIFixtures(t *testing.T, paths config.Paths, p *replaySession) {
	t.Helper()
	dir := filepath.Join(paths.DataDir, "watchparty")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create watchparty dir: %v", err)
	}
	track := &watchparty.TrackIndex{
		Version:    1,
		MatchID:    "match-1",
		MatchLabel: "テストマッチ",
		Streamer:   "解説太郎",
		Platform:   "twitch",
		SourceURL:  "https://www.twitch.tv/videos/123",
		Segments: []watchparty.Segment{
			{
				ID:                  "seg-1",
				VODOffsetSec:        600,
				RoundNum:            1,
				IsExtendedBreakdown: true,
				Topic:               "Bサイトのリテイク解説",
			},
			{
				ID:           "seg-2",
				VODOffsetSec: 1200,
				RoundNum:     2,
				Topic:        "R2の延長戦",
			},
		},
	}
	if err := watchparty.SaveTrackIndex(filepath.Join(dir, "track_test.json"), track); err != nil {
		t.Fatalf("save track: %v", err)
	}
	replayID := replaySearchID(p)
	rounds := &watchparty.RoundIndex{
		Version:    1,
		ReplayID:   replayID,
		MatchLabel: "テストマッチ",
		MapCode:    "Lotus",
		Rounds: []watchparty.IndexedRound{
			{
				ReplayID:    replayID,
				MatchLabel:  "テストマッチ",
				MapCode:     "Lotus",
				RoundNumber: 1,
				SummaryText: "対象ラウンド",
				Embedding:   []float32{1, 0, 0},
			},
			{
				ReplayID:    replayID,
				MatchLabel:  "テストマッチ",
				MapCode:     "Lotus",
				RoundNumber: 2,
				SummaryText: "類似した盤面のラウンド",
				AttackStyle: "fast",
				Embedding:   []float32{1, 0, 0},
			},
			{
				ReplayID:    "other-replay",
				MatchLabel:  "別試合",
				MapCode:     "Lotus",
				RoundNumber: 3,
				SummaryText: "別試合のラウンド",
				Embedding:   []float32{0, 1, 0},
			},
		},
	}
	if err := watchparty.SaveRoundIndex(filepath.Join(dir, "rounds_"+replayID+".json"), rounds); err != nil {
		t.Fatalf("save round index: %v", err)
	}
}

func TestWatchPartyUIDrawerLoadsSegmentsAndOpensLink(t *testing.T) {
	a, paths, p := newWatchPartyUIApp(t)
	var opened []string
	a.openURL = func(raw string) error {
		opened = append(opened, raw)
		return nil
	}
	writeWatchPartyUIFixtures(t, paths, p)
	tt := ui.NewTester(a.View, 1280, 900)
	tt.Frame()

	for _, want := range []string{"元 VOD 動画リンク", "ウォチパ同期解説", "解説太郎", "[延長解説]", "Bサイトのリテイク解説"} {
		if !tt.HasText(want) {
			t.Errorf("動画・検索 does not show %q; texts: %q", want, tt.Texts())
		}
	}
	clickLabel(t, tt, "動画を開く: 解説太郎")
	if len(opened) != 1 {
		t.Fatalf("動画を開く opened %d URLs, want one: %v", len(opened), opened)
	}
	if want := "https://www.twitch.tv/videos/123?t=0h10m00s"; opened[0] != want {
		t.Fatalf("動画を開く opened %q, want %q", opened[0], want)
	}
}

func TestWatchPartyUIVODDeepLink(t *testing.T) {
	a, paths, p := newWatchPartyUIApp(t)
	var opened []string
	a.openURL = func(raw string) error {
		opened = append(opened, raw)
		return nil
	}
	writeWatchPartyUIFixtures(t, paths, p)
	p.extras = &replay.Extras{Timing: &replay.TimingDocument{
		Video:  "https://www.youtube.com/watch?v=abc123",
		Rounds: map[string]replay.TimingRound{"1": {StartSec: 100, EndSec: 200}},
	}}
	a.SeekTo(float64(p.bundle.Rounds[0].ResetMs) + 15000)
	tt := ui.NewTester(a.View, 1280, 900)
	tt.Frame()
	if !tt.HasText("この時点の VOD を開く") {
		t.Fatalf("動画・検索 does not show the VOD button; texts: %q", tt.Texts())
	}
	if err := tt.Click("この時点の VOD を開く"); err != nil {
		t.Fatalf("click VOD button: %v", err)
	}
	tt.Frame()
	if len(opened) != 1 {
		t.Fatalf("the VOD button opened %d URLs, want one: %v", len(opened), opened)
	}
	if want := "https://www.youtube.com/watch?v=abc123&t=115s"; opened[0] != want {
		t.Fatalf("VOD link = %q, want %q", opened[0], want)
	}
}

func TestWatchPartyUISimilarSearchJumpsToRound(t *testing.T) {
	a, paths, p := newWatchPartyUIApp(t)
	writeWatchPartyUIFixtures(t, paths, p)
	tt := ui.NewTester(a.View, 1280, 900)
	tt.Frame()
	if err := tt.Click("このラウンドに似た盤面を検索"); err != nil {
		t.Fatalf("click similar search: %v", err)
	}
	tt.Frame()
	if !tt.HasText("類似した盤面のラウンド") {
		t.Fatalf("similar search did not show the matched round; texts: %q", tt.Texts())
	}
	clickLabel(t, tt, "類似ラウンド R2 へ移動")
	if p.roundNumber != 2 {
		t.Fatalf("jump left the replay on round %d, want 2", p.roundNumber)
	}
	if p.tMs != float64(p.bundle.Rounds[1].ResetMs) {
		t.Fatalf("jump seeked to %v, want round 2 reset %d", p.tMs, p.bundle.Rounds[1].ResetMs)
	}
}

func TestWatchPartyUIKeywordFilter(t *testing.T) {
	a, paths, p := newWatchPartyUIApp(t)
	writeWatchPartyUIFixtures(t, paths, p)
	a.watchparty.query = "fast"
	tt := ui.NewTester(a.View, 1280, 900)
	tt.Frame()
	if !tt.HasText("キーワード一致: 1 件") {
		t.Fatalf("keyword filter did not match the attack style; texts: %q", tt.Texts())
	}
	if !tt.HasText("類似した盤面のラウンド") {
		t.Fatalf("keyword filter did not show the matched summary; texts: %q", tt.Texts())
	}
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "別試合のラウンド") {
		t.Fatal("keyword filter also showed a non-matching round")
	}
}
