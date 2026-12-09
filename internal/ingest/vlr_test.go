package ingest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sitne/vlreplay/internal/config"
	"golang.org/x/net/html"
)

const (
	vlrFixtureMatchURL     = "https://www.vlr.gg/773435/gentle-mates-gc-vs-shopify-rebellion-gold-ubf"
	vlrFixtureCanonicalURL = "https://www.vlr.gg/773435/gentle-mates-gc-vs-shopify-rebellion-gold-game-changers-2026-championship-s-o-paulo-ubf"
)

func readVLRFixture(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return body
}

// newVLRTestManager serves handler for VLR.gg page fetches. V2TServerURL points
// at a closed port on purpose: inspecting a match must not need the v2t server.
func newVLRTestManager(t *testing.T, handler http.HandlerFunc) *Manager {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	mgr := NewManager(config.Paths{DataDir: t.TempDir()})
	mgr.vlrBaseURL = srv.URL
	mgr.vlrClient = &http.Client{Timeout: 5 * time.Second}
	return mgr
}

// serveVLRFixture returns a manager whose VLR.gg fetch answers with a testdata
// page.
func serveVLRFixture(t *testing.T, fixture string) *Manager {
	t.Helper()
	body := readVLRFixture(t, fixture)
	return newVLRTestManager(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		_, _ = w.Write(body)
	})
}

// TestParseVLRMapBlockRoundOutcomes covers a full regulation map plus overtime:
// each column carries the winning team, its side, and the round's win type.
func TestParseVLRMapBlockRoundOutcomes(t *testing.T) {
	icons := []string{"elim", "defuse", "boom", "time"}
	var columns strings.Builder
	scoreA, scoreB := 0, 0
	for number := 1; number <= 26; number++ {
		winnerA := number%2 == 1 || number >= 25
		if winnerA {
			scoreA++
		} else {
			scoreB++
		}
		side := "mod-t"
		if number%2 == 0 {
			side = "mod-ct"
		}
		icon := fmt.Sprintf(`<img src="/img/vlr/game/round/%s.webp" alt="">`, icons[(number-1)%len(icons)])
		squareA := `<div class="rnd-sq "></div>`
		squareB := `<div class="rnd-sq "></div>`
		if winnerA {
			squareA = fmt.Sprintf(`<div class="rnd-sq mod-win %s">%s</div>`, side, icon)
		} else {
			squareB = fmt.Sprintf(`<div class="rnd-sq mod-win %s">%s</div>`, side, icon)
		}
		columns.WriteString(fmt.Sprintf(
			`<div class="vlr-rounds-row-col " title="%d-%d"><div class="rnd-num">%d</div>%s%s</div>`,
			scoreA, scoreB, number, squareA, squareB))
	}
	page := `<html><body><div class="vm-stats-game" data-game-id="1">
		<div class="vm-stats-game-header">
			<div class="team"><div class="score">14</div><div class="team-name">Alpha</div></div>
			<div class="map"><div class="map-name">Ascent</div></div>
			<div class="team mod-right"><div class="score">12</div><div class="team-name">Beta</div></div>
		</div>
		<div class="vlr-rounds"><div class="vlr-rounds-row">
			<div class="vlr-rounds-row-col mod-teams"><div class="vlr-rounds-head"></div></div>` +
		columns.String() + `
		</div></div>
	</div></body></html>`
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	block := findElement(doc, "div", "vm-stats-game")
	if block == nil {
		t.Fatal("vm-stats-game block not found")
	}

	got := parseVLRMapBlock(block, 1, "", "Alpha", "Beta")
	if got.ScoreA != 14 || got.ScoreB != 12 {
		t.Fatalf("score = %d-%d, want 14-12", got.ScoreA, got.ScoreB)
	}
	if len(got.Rounds) != 26 {
		t.Fatalf("rounds = %d, want 26 (24 regulation + 2 overtime)", len(got.Rounds))
	}
	for i, round := range got.Rounds {
		number := i + 1
		wantTeam := "A"
		if number <= 24 && number%2 == 0 {
			wantTeam = "B"
		}
		wantSide := "attacker"
		if number%2 == 0 {
			wantSide = "defender"
		}
		wantOutcome := icons[(number-1)%len(icons)]
		if wantOutcome == "boom" {
			wantOutcome = "detonate"
		}
		if round.Number != number {
			t.Errorf("round %d Number = %d", i, round.Number)
		}
		if round.WinnerTeam != wantTeam {
			t.Errorf("round %d WinnerTeam = %q, want %q", number, round.WinnerTeam, wantTeam)
		}
		if round.WinnerSide != wantSide {
			t.Errorf("round %d WinnerSide = %q, want %q", number, round.WinnerSide, wantSide)
		}
		if round.Outcome != wantOutcome {
			t.Errorf("round %d Outcome = %q, want %q", number, round.Outcome, wantOutcome)
		}
	}
}

func TestInspectVLRParsesRealMatchPage(t *testing.T) {
	body := readVLRFixture(t, "vlr_match_773435.html")
	var gotPath, gotUA string
	mgr := newVLRTestManager(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotUA = r.URL.Path, r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		_, _ = w.Write(body)
	})

	res, err := mgr.InspectVLR(vlrFixtureMatchURL)
	if err != nil {
		t.Fatalf("InspectVLR failed: %v", err)
	}
	if gotPath != "/773435/gentle-mates-gc-vs-shopify-rebellion-gold-ubf" {
		t.Errorf("requested path = %q, want the match path", gotPath)
	}
	if gotUA != vlrUserAgent {
		t.Errorf("User-Agent = %q, want %q", gotUA, vlrUserAgent)
	}

	if res.MatchID != "773435" {
		t.Errorf("MatchID = %q, want %q", res.MatchID, "773435")
	}
	if res.URL != vlrFixtureCanonicalURL {
		t.Errorf("URL = %q, want the page's canonical %q", res.URL, vlrFixtureCanonicalURL)
	}
	if res.Event != "Game Changers 2026: Championship São Paulo" {
		t.Errorf("Event = %q", res.Event)
	}
	if res.Series != "Main Event: Upper Final" {
		t.Errorf("Series = %q", res.Series)
	}
	if res.TeamA != "Gentle Mates GC" || res.TeamB != "Shopify Rebellion Gold" {
		t.Errorf("teams = %q vs %q", res.TeamA, res.TeamB)
	}
	if res.ScoreA == nil || res.ScoreB == nil || *res.ScoreA != 2 || *res.ScoreB != 1 {
		t.Fatalf("match score = %v-%v, want 2-1", res.ScoreA, res.ScoreB)
	}

	wantMaps := []struct {
		index         int
		name          string
		slug          string
		scoreA        int
		scoreB        int
		supported     bool
		firstHalfSide string
	}{
		{1, "Split", "split", 11, 13, true, "defender"},
		{2, "Sunset", "sunset", 13, 11, true, "defender"},
		{3, "Summit", "summit", 13, 10, true, "defender"},
	}
	if len(res.Maps) != len(wantMaps) {
		t.Fatalf("maps = %d, want %d: %+v", len(res.Maps), len(wantMaps), res.Maps)
	}
	for i, want := range wantMaps {
		got := res.Maps[i]
		if got.MapIndex != want.index || got.MapName != want.name || got.MapSlug != want.slug {
			t.Errorf("map %d = {index:%d name:%q slug:%q}, want {index:%d name:%q slug:%q}",
				i, got.MapIndex, got.MapName, got.MapSlug, want.index, want.name, want.slug)
		}
		if got.ScoreA != want.scoreA || got.ScoreB != want.scoreB {
			t.Errorf("map %q score = %d-%d, want %d-%d", got.MapName, got.ScoreA, got.ScoreB, want.scoreA, want.scoreB)
		}
		if got.Supported != want.supported {
			t.Errorf("map %q supported = %v, want %v", got.MapName, got.Supported, want.supported)
		}
		if got.TeamAFirstHalfSide != want.firstHalfSide {
			t.Errorf("map %q TeamAFirstHalfSide = %q, want %q", got.MapName, got.TeamAFirstHalfSide, want.firstHalfSide)
		}
	}

	wantPlayers := []VLRPlayerInfo{
		{Name: "Marti", Team: "A", Agent: "yoru"},
		{Name: "berryx", Team: "A", Agent: "neon"},
		{Name: "Nami", Team: "A", Agent: "omen"},
		{Name: "Wens", Team: "A", Agent: "viper"},
		{Name: "safiaa", Team: "A", Agent: "fade"},
		{Name: "Noia", Team: "B", Agent: "viper"},
		{Name: "glowstick", Team: "B", Agent: "omen"},
		{Name: "vanitas", Team: "B", Agent: "neon"},
		{Name: "dodonut", Team: "B", Agent: "yoru"},
		{Name: "alexis", Team: "B", Agent: "fade"},
	}
	if !reflect.DeepEqual(res.Maps[0].Players, wantPlayers) {
		t.Errorf("Split roster = %+v, want %+v", res.Maps[0].Players, wantPlayers)
	}

	wantVods := []string{
		"https://youtu.be/xh0fDH1Xf5A?t=2235",
		"https://youtu.be/xh0fDH1Xf5A?t=6082",
		"https://youtu.be/xh0fDH1Xf5A?t=9919",
	}
	if !reflect.DeepEqual(res.AllVodURL, wantVods) {
		t.Errorf("AllVodURL = %v, want %v", res.AllVodURL, wantVods)
	}
	for i, want := range wantVods {
		if !reflect.DeepEqual(res.Maps[i].VodURLs, []string{want}) {
			t.Errorf("map %d VODs = %v, want [%s]", i+1, res.Maps[i].VodURLs, want)
		}
	}
}

func TestInspectVLRParsesModernScoreboardVariants(t *testing.T) {
	// The synthetic page covers what the real fixture does not: VOD URLs built
	// from data-embed attributes, a Twitch VOD, a disabled map tab, a map the
	// extraction pipeline does not support, and a roster-less map.
	res, err := serveVLRFixture(t, "vlr_match_synthetic.html").InspectVLR(vlrFixtureMatchURL)
	if err != nil {
		t.Fatalf("InspectVLR failed: %v", err)
	}

	if res.MatchID != "900001" {
		t.Errorf("MatchID = %q, want %q", res.MatchID, "900001")
	}
	if res.ScoreA == nil || res.ScoreB == nil || *res.ScoreA != 2 || *res.ScoreB != 1 {
		t.Fatalf("match score = %v-%v, want 2-1", res.ScoreA, res.ScoreB)
	}

	if len(res.Maps) != 3 {
		t.Fatalf("maps = %d, want 3 (the disabled Haven tab must be skipped): %+v", len(res.Maps), res.Maps)
	}
	if res.Maps[2].MapName != "Vesta" || res.Maps[2].Supported {
		t.Errorf("Vesta = {name:%q supported:%v}, want an unsupported map", res.Maps[2].MapName, res.Maps[2].Supported)
	}
	if res.Maps[1].MapName != "Sunset" || res.Maps[1].ScoreA != 13 || res.Maps[1].ScoreB != 11 {
		t.Errorf("Sunset = {name:%q score:%d-%d}", res.Maps[1].MapName, res.Maps[1].ScoreA, res.Maps[1].ScoreB)
	}

	wantPlayers := []VLRPlayerInfo{
		{Name: "Marti", Team: "A", Agent: "kayo"},
		{Name: "Nami", Team: "A", Agent: "omen"},
		{Name: "Noia", Team: "B", Agent: "viper"},
		{Name: "dodonut", Team: "B", Agent: "yoru"},
	}
	if !reflect.DeepEqual(res.Maps[0].Players, wantPlayers) {
		t.Errorf("Split roster = %+v, want %+v", res.Maps[0].Players, wantPlayers)
	}
	for _, mapInfo := range res.Maps {
		for _, player := range mapInfo.Players {
			if player.Name == "Ghost" {
				t.Fatalf("disabled Haven tab leaked player %q into the result", player.Name)
			}
		}
	}

	wantVods := []string{
		"https://youtu.be/xh0fDH1Xf5A?t=2235",
		"https://www.youtube.com/watch?v=abc123XYZ&t=120s",
		"https://www.twitch.tv/videos/123456789",
	}
	if !reflect.DeepEqual(res.AllVodURL, wantVods) {
		t.Errorf("AllVodURL = %v, want %v", res.AllVodURL, wantVods)
	}
	wantSplitVods := []string{wantVods[0], wantVods[2]}
	if !reflect.DeepEqual(res.Maps[0].VodURLs, wantSplitVods) {
		t.Errorf("Split VODs = %v, want %v", res.Maps[0].VodURLs, wantSplitVods)
	}
	if !reflect.DeepEqual(res.Maps[1].VodURLs, []string{wantVods[1]}) {
		t.Errorf("Sunset VODs = %v, want [%s]", res.Maps[1].VodURLs, wantVods[1])
	}
	if res.Maps[2].VodURLs == nil || len(res.Maps[2].VodURLs) != 0 {
		t.Errorf("Vesta VODs = %v, want an empty non-nil list", res.Maps[2].VodURLs)
	}
}

func TestInspectVLRParsesLegacyScoreboard(t *testing.T) {
	res, err := serveVLRFixture(t, "vlr_match_legacy.html").
		InspectVLR("https://www.vlr.gg/55501/legacy-match")
	if err != nil {
		t.Fatalf("InspectVLR failed: %v", err)
	}

	if res.MatchID != "55501" {
		t.Errorf("MatchID = %q, want 55501", res.MatchID)
	}
	if res.URL != "https://www.vlr.gg/55501/legacy-match" {
		t.Errorf("URL = %q, want the request URL when the page has no canonical link", res.URL)
	}
	if res.TeamA != "Team Alpha" || res.TeamB != "Team Beta" {
		t.Errorf("teams = %q vs %q", res.TeamA, res.TeamB)
	}
	// An unfinished/legacy header may not carry a match score: keep null, not 0.
	if res.ScoreA != nil || res.ScoreB != nil {
		t.Errorf("match score = %v-%v, want nil-nil", res.ScoreA, res.ScoreB)
	}
	if len(res.Maps) != 1 {
		t.Fatalf("maps = %d, want 1", len(res.Maps))
	}
	mapInfo := res.Maps[0]
	if mapInfo.MapName != "Ascent" || mapInfo.MapSlug != "ascent" || mapInfo.ScoreA != 13 || mapInfo.ScoreB != 7 {
		t.Errorf("map = %+v, want Ascent 13-7", mapInfo)
	}
	wantPlayers := []VLRPlayerInfo{
		{Name: "Alpha1", Team: "A", Agent: "kayo"},
		{Name: "Beta1", Team: "B", Agent: "jett"},
	}
	if !reflect.DeepEqual(mapInfo.Players, wantPlayers) {
		t.Errorf("roster = %+v, want %+v", mapInfo.Players, wantPlayers)
	}
	wantVod := "https://www.youtube.com/watch?v=dQw4w9WgXcQ&t=45s"
	if !reflect.DeepEqual(mapInfo.VodURLs, []string{wantVod}) {
		t.Errorf("map VODs = %v, want [%s]", mapInfo.VodURLs, wantVod)
	}
	if !reflect.DeepEqual(res.AllVodURL, []string{wantVod}) {
		t.Errorf("AllVodURL = %v, want [%s]", res.AllVodURL, wantVod)
	}
}

func TestInspectVLRHTTPFailures(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		contentType string
		body        []byte
		want        []string
	}{
		{name: "not found", status: http.StatusNotFound, contentType: "text/html", want: []string{"404"}},
		{name: "server error", status: http.StatusInternalServerError, contentType: "text/html", want: []string{"HTTP 500"}},
		{name: "not html", status: http.StatusOK, contentType: "application/json", body: []byte(`{"ok":true}`), want: []string{"HTML 以外", "application/json"}},
		{name: "empty", status: http.StatusOK, contentType: "text/html", body: nil, want: []string{"空のレスポンス"}},
		{
			name: "oversized", status: http.StatusOK, contentType: "text/html",
			body: bytes.Repeat([]byte("a"), vlrMaxPageBytes+1), want: []string{"上限"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mgr := newVLRTestManager(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(tc.status)
				_, _ = w.Write(tc.body)
			})
			res, err := mgr.InspectVLR(vlrFixtureMatchURL)
			if err == nil {
				t.Fatalf("InspectVLR succeeded unexpectedly: %+v", res)
			}
			if res != nil {
				t.Fatalf("InspectVLR returned a result alongside an error: %+v", res)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not mention %q", err.Error(), want)
				}
			}
		})
	}
}

func TestInspectVLRRejectsChangedPageStructure(t *testing.T) {
	const header = `<div class="match-header">
		<div class="match-header-link-name mod-1"><div class="wf-title-med">Alpha</div></div>
		<div class="match-header-link-name mod-2"><div class="wf-title-med">Beta</div></div>
	</div>`
	tests := []struct {
		name string
		page string
		want string
	}{
		{
			name: "no match header",
			page: `<html><body><h1>Forbidden</h1></body></html>`,
			want: "match-header",
		},
		{
			name: "no map scoreboards",
			page: `<html><body>` + header + `</body></html>`,
			want: "vm-stats-game",
		},
		{
			name: "no map names",
			page: `<html><body>` + header + `
				<div class="vm-stats-game" data-game-id="1">
					<div class="vm-stats-game-header"><div class="team"><div class="score">13</div></div></div>
				</div></body></html>`,
			want: "名前を抽出できませんでした",
		},
		{
			name: "no team names",
			page: `<html><body>
				<div class="match-header"><div class="match-header-link-name mod-1"></div></div>
				<div class="vm-stats-game" data-game-id="1"><div class="vm-stats-game-header"></div></div>
			</body></html>`,
			want: "チーム名を抽出できませんでした",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			page := []byte(tc.page)
			mgr := newVLRTestManager(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=UTF-8")
				_, _ = w.Write(page)
			})
			res, err := mgr.InspectVLR(vlrFixtureMatchURL)
			if err == nil {
				t.Fatalf("InspectVLR succeeded on a changed page: %+v", res)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not mention %q", err.Error(), tc.want)
			}
			if res != nil {
				t.Fatalf("InspectVLR returned a result alongside an error: %+v", res)
			}
		})
	}
}

func TestInspectVLRKeepsEmptyCollectionsAsArrays(t *testing.T) {
	// A page whose map has no stats still has to marshal to [] rather than
	// null: the web UI reads .players/.vod_urls without a null check.
	const page = `<html><body>
		<div class="match-header">
			<div class="match-header-link-name mod-1"><div class="wf-title-med">Alpha</div></div>
			<div class="match-header-link-name mod-2"><div class="wf-title-med">Beta</div></div>
			<div class="match-header-vs-score"><span>1</span><span class="match-header-vs-score-colon">:</span><span>0</span></div>
		</div>
		<div class="vm-stats-game" data-game-id="7">
			<div class="vm-stats-game-header">
				<div class="team"><div class="score">13</div><div class="team-name">Alpha</div></div>
				<div class="map"><div class="map-name">Ascent</div></div>
				<div class="team mod-right"><div class="score">7</div><div class="team-name">Beta</div></div>
			</div>
		</div>
	</body></html>`
	mgr := newVLRTestManager(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		_, _ = w.Write([]byte(page))
	})
	res, err := mgr.InspectVLR("https://www.vlr.gg/777/minimal")
	if err != nil {
		t.Fatalf("InspectVLR failed: %v", err)
	}
	if len(res.Maps) != 1 {
		t.Fatalf("maps = %d, want 1", len(res.Maps))
	}
	if res.AllVodURL == nil || res.Maps[0].VodURLs == nil || res.Maps[0].Players == nil {
		t.Fatalf("empty collections must be non-nil: %+v", res.Maps[0])
	}

	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{`"all_vod_urls":[]`, `"vod_urls":[]`, `"players":[]`} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Errorf("marshaled result does not contain %s: %s", want, raw)
		}
	}
}

func TestNewManagerSetsVLRFetchDefaults(t *testing.T) {
	mgr := NewManager(config.Paths{})
	if mgr.vlrBaseURL != vlrDefaultOrigin {
		t.Errorf("vlrBaseURL = %q, want %q", mgr.vlrBaseURL, vlrDefaultOrigin)
	}
	if mgr.vlrClient == nil || mgr.vlrClient.Timeout != vlrFetchTimeout {
		t.Fatalf("vlrClient = %+v, want a client with a %s timeout", mgr.vlrClient, vlrFetchTimeout)
	}
}

func TestVLRMatchPageURL(t *testing.T) {
	tests := []struct {
		name    string
		origin  string
		match   string
		want    string
		wantErr bool
	}{
		{
			name:   "match path on the default origin",
			origin: "https://www.vlr.gg",
			match:  "https://www.vlr.gg/773435/slug",
			want:   "https://www.vlr.gg/773435/slug",
		},
		{
			name:   "trailing slash on the origin",
			origin: "https://www.vlr.gg/",
			match:  "http://vlr.gg/42/other",
			want:   "https://www.vlr.gg/42/other",
		},
		{
			name:   "query string is kept",
			origin: "https://www.vlr.gg",
			match:  "https://www.vlr.gg/42?game=1",
			want:   "https://www.vlr.gg/42?game=1",
		},
		{
			name:    "unparsable URL",
			origin:  "https://www.vlr.gg",
			match:   "://bad",
			wantErr: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := vlrMatchPageURL(tc.origin, tc.match)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("vlrMatchPageURL(%q) = %q, want an error", tc.match, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("vlrMatchPageURL(%q): %v", tc.match, err)
			}
			if got != tc.want {
				t.Errorf("vlrMatchPageURL(%q) = %q, want %q", tc.match, got, tc.want)
			}
		})
	}
}

func TestNormalizeVLRMapName(t *testing.T) {
	tests := map[string]string{
		"Split":        "split",
		"  SPLIT  ":    "split",
		"Split PICK":   "split",
		"Split pick":   "split",
		"1 Sunset":     "sunset",
		"2  Sunset":    "sunset",
		"Lotus":        "lotus",
		" Haven ":      "haven",
		"Vesta":        "vesta",
		"":             "",
		"   ":          "",
		"PICK":         "",
		"3 Vesta PICK": "vesta",
	}
	for input, want := range tests {
		if got := normalizeVLRMapName(input); got != want {
			t.Errorf("normalizeVLRMapName(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestNormalizeVLRAgentSlug(t *testing.T) {
	tests := map[string]string{
		"KAY/O":                           "kayo",
		"kay/o":                           "kayo",
		"kay-o":                           "kayo",
		"Kayo":                            "kayo",
		"KAYO":                            "kayo",
		"yoru":                            "yoru",
		"Neon":                            "neon",
		"VYSE":                            "vyse",
		"Killjoy":                         "killjoy",
		"kayo.png":                        "kayo",
		"/img/vlr/game/agents/kayo.png":   "kayo",
		"https://owcdn.net/img/sage.webp": "sage",
		"":                                "",
	}
	for input, want := range tests {
		if got := normalizeVLRAgentSlug(input); got != want {
			t.Errorf("normalizeVLRAgentSlug(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestIsVLRVodURL(t *testing.T) {
	valid := []string{
		"https://youtu.be/xh0fDH1Xf5A",
		"https://youtu.be/xh0fDH1Xf5A?t=2235",
		"https://www.youtube.com/watch?v=abc123XYZ&t=120s",
		"https://m.youtube.com/watch?v=abc123XYZ",
		"https://www.youtube.com/embed/abc123XYZ",
		"https://www.youtube.com/live/abc123XYZ",
		"https://www.youtube.com/shorts/abc123XYZ",
		"https://www.twitch.tv/videos/123456789",
		"https://twitch.tv/somechannel/v/123456789",
		"https://clips.twitch.tv/SomeClipSlug",
	}
	for _, raw := range valid {
		if !isVLRVodURL(raw) {
			t.Errorf("isVLRVodURL(%q) = false, want true", raw)
		}
	}

	invalid := []string{
		"",
		"not a url",
		"https://youtu.be/",
		"https://www.youtube.com/@somechannel",
		"https://www.youtube.com/live",
		"https://www.youtube.com/watch",
		"https://www.youtube.com/watch?v=",
		"https://www.youtube.com/c/somechannel",
		"https://www.twitch.tv/somechannel",
		"https://www.twitch.tv/videos/notanumber",
		"https://example.com/watch?v=abc123XYZ",
	}
	for _, raw := range invalid {
		if isVLRVodURL(raw) {
			t.Errorf("isVLRVodURL(%q) = true, want false", raw)
		}
	}
}

func TestAttachVLRVodsToMaps(t *testing.T) {
	t.Run("label names the map", func(t *testing.T) {
		maps := []VLRMapInfo{
			{MapIndex: 1, MapName: "Split", VodURLs: []string{}},
			{MapIndex: 2, MapName: "Haven", VodURLs: []string{}},
		}
		attachVLRVodsToMaps(maps, []vlrVodEntry{
			{URL: "https://youtu.be/a", Label: "Full match"},
			{URL: "https://youtu.be/b", Label: "Map 2 - Haven"},
		})
		if len(maps[0].VodURLs) != 0 {
			t.Errorf("Split VODs = %v, want none", maps[0].VodURLs)
		}
		if !reflect.DeepEqual(maps[1].VodURLs, []string{"https://youtu.be/b"}) {
			t.Errorf("Haven VODs = %v, want the labelled VOD", maps[1].VodURLs)
		}
	})

	t.Run("single map gets an unnumbered VOD", func(t *testing.T) {
		maps := []VLRMapInfo{{MapIndex: 1, MapName: "Ascent", VodURLs: []string{}}}
		attachVLRVodsToMaps(maps, []vlrVodEntry{{URL: "https://youtu.be/only", Label: "Full match"}})
		if !reflect.DeepEqual(maps[0].VodURLs, []string{"https://youtu.be/only"}) {
			t.Errorf("Ascent VODs = %v, want the match VOD", maps[0].VodURLs)
		}
	})

	t.Run("numbered VODs win and duplicates are ignored", func(t *testing.T) {
		maps := []VLRMapInfo{
			{MapIndex: 1, MapName: "Split", VodURLs: []string{}},
			{MapIndex: 2, MapName: "Haven", VodURLs: []string{}},
		}
		attachVLRVodsToMaps(maps, []vlrVodEntry{
			{URL: "https://youtu.be/one", MapNum: 2, HasMapNo: true, Label: "Split"},
			{URL: "https://youtu.be/one", MapNum: 2, HasMapNo: true, Label: "Split"},
			{URL: "https://youtu.be/two", MapNum: 1, HasMapNo: true, Label: "Split"},
		})
		if !reflect.DeepEqual(maps[1].VodURLs, []string{"https://youtu.be/one"}) {
			t.Errorf("Haven VODs = %v, want the numbered VOD only once", maps[1].VodURLs)
		}
		if !reflect.DeepEqual(maps[0].VodURLs, []string{"https://youtu.be/two"}) {
			t.Errorf("Split VODs = %v", maps[0].VodURLs)
		}
	})
}

// TestVLRInspectResultJSONContract pins the JSON shape the web API has always
// exposed: field names, the match_id string, and the map/player nesting.
func TestVLRInspectResultJSONContract(t *testing.T) {
	assertJSONFields(t, reflect.TypeOf(VLRInspectResult{}), map[string]string{
		"MatchID":   "match_id",
		"URL":       "url",
		"Event":     "event",
		"Series":    "series",
		"TeamA":     "team_a",
		"TeamB":     "team_b",
		"ScoreA":    "score_a",
		"ScoreB":    "score_b",
		"AllVodURL": "all_vod_urls",
		"Maps":      "maps",
	})
	assertJSONFields(t, reflect.TypeOf(VLRMapInfo{}), map[string]string{
		"MapIndex":           "map_index",
		"MapSlug":            "map_slug",
		"MapName":            "map_name",
		"ScoreA":             "score_a",
		"ScoreB":             "score_b",
		"VodURLs":            "vod_urls",
		"Supported":          "supported",
		"Players":            "players",
		"TeamAFirstHalfSide": "teamAFirstHalfSide,omitempty",
		"Rounds":             "rounds",
	})
	assertJSONFields(t, reflect.TypeOf(VLRPlayerInfo{}), map[string]string{
		"Name":  "name",
		"Team":  "team",
		"Agent": "agent",
	})

	scoreA, scoreB := 2, 1
	payload, err := json.Marshal(&VLRInspectResult{
		MatchID:   "773435",
		URL:       vlrFixtureMatchURL,
		Event:     "Event",
		Series:    "Series",
		TeamA:     "Alpha",
		TeamB:     "Beta",
		ScoreA:    &scoreA,
		ScoreB:    &scoreB,
		AllVodURL: []string{"https://youtu.be/a"},
		Maps: []VLRMapInfo{{
			MapIndex: 1, MapSlug: "split", MapName: "Split", ScoreA: 11, ScoreB: 13,
			VodURLs: []string{"https://youtu.be/a"}, Supported: true,
			Players: []VLRPlayerInfo{{Name: "Marti", Team: "A", Agent: "yoru"}},
		}},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	assertJSONKeys(t, "VLRInspectResult", decoded, []string{
		"match_id", "url", "event", "series", "team_a", "team_b",
		"score_a", "score_b", "all_vod_urls", "maps",
	})
	if _, ok := decoded["match_id"].(string); !ok {
		t.Errorf("match_id is %T, want a JSON string", decoded["match_id"])
	}
	for _, key := range []string{"score_a", "score_b"} {
		if _, ok := decoded[key].(float64); !ok {
			t.Errorf("%s is %T, want a JSON number", key, decoded[key])
		}
	}
	maps, ok := decoded["maps"].([]any)
	if !ok || len(maps) != 1 {
		t.Fatalf("maps = %T %v, want one object", decoded["maps"], decoded["maps"])
	}
	mapObject := maps[0].(map[string]any)
	assertJSONKeys(t, "VLRMapInfo", mapObject, []string{
		"map_index", "map_slug", "map_name", "score_a", "score_b",
		"vod_urls", "supported", "players", "rounds",
	})
	players, ok := mapObject["players"].([]any)
	if !ok || len(players) != 1 {
		t.Fatalf("players = %T %v, want one object", mapObject["players"], mapObject["players"])
	}
	assertJSONKeys(t, "VLRPlayerInfo", players[0].(map[string]any), []string{"name", "team", "agent"})

	withSide, err := json.Marshal(VLRMapInfo{TeamAFirstHalfSide: "attacker"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !bytes.Contains(withSide, []byte(`"teamAFirstHalfSide":"attacker"`)) {
		t.Errorf("map with a first-half side = %s, want the field serialized", withSide)
	}
	withoutSide, err := json.Marshal(VLRMapInfo{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if bytes.Contains(withoutSide, []byte("teamAFirstHalfSide")) {
		t.Errorf("map without a first-half side = %s, want the field omitted", withoutSide)
	}
}

// TestParseVLRMapBlockFirstHalfSide pins the mod-t/mod-ct detection in a team
// block: the first class printed is the side that team started on, and a
// swapped team order must still label match-header team A.
func TestParseVLRMapBlockFirstHalfSide(t *testing.T) {
	block := func(header string) *html.Node {
		t.Helper()
		doc, err := html.Parse(strings.NewReader(`<html><body><div class="vm-stats-game" data-game-id="1"><div class="vm-stats-game-header">` + header + `</div></div></body></html>`))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		found := findElement(doc, "div", "vm-stats-game")
		if found == nil {
			t.Fatal("vm-stats-game block not found")
		}
		return found
	}
	const teams = `<div class="map"><div class="map-name">Ascent</div></div>`

	cases := []struct {
		name   string
		header string
		want   string
	}{
		{
			name: "team A starts attacking",
			header: teams + `
				<div class="team"><div class="score">13</div><div class="team-name">Alpha</div>
					<span class="mod-t">9</span> / <span class="mod-ct">4</span></div>
				<div class="team mod-right"><div class="team-name">Beta</div><div class="score">7</div>
					<span class="mod-ct">3</span> / <span class="mod-t">4</span></div>`,
			want: "attacker",
		},
		{
			name: "team A starts defending",
			header: teams + `
				<div class="team"><div class="score">7</div><div class="team-name">Alpha</div>
					<span class="mod-ct">2</span> / <span class="mod-t">5</span></div>
				<div class="team mod-right"><div class="team-name">Beta</div><div class="score">13</div>
					<span class="mod-t">10</span> / <span class="mod-ct">3</span></div>`,
			want: "defender",
		},
		{
			name: "swapped team order follows match-header team A",
			header: teams + `
				<div class="team"><div class="score">13</div><div class="team-name">Beta</div>
					<span class="mod-ct">7</span> / <span class="mod-t">6</span></div>
				<div class="team mod-right"><div class="team-name">Alpha</div><div class="score">11</div>
					<span class="mod-t">10</span> / <span class="mod-ct">1</span></div>`,
			want: "attacker",
		},
		{
			name: "missing side markers",
			header: teams + `
				<div class="team"><div class="score">13</div><div class="team-name">Alpha</div></div>
				<div class="team mod-right"><div class="team-name">Beta</div><div class="score">7</div></div>`,
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseVLRMapBlock(block(tc.header), 1, "", "Alpha", "Beta")
			if got.TeamAFirstHalfSide != tc.want {
				t.Errorf("TeamAFirstHalfSide = %q, want %q", got.TeamAFirstHalfSide, tc.want)
			}
			if tc.name == "swapped team order follows match-header team A" {
				if got.ScoreA != 11 || got.ScoreB != 13 {
					t.Errorf("swapped scores = %d-%d, want 11-13", got.ScoreA, got.ScoreB)
				}
			}
		})
	}
}

// TestVLRRosterForMapSplitsTheTeams checks the Team A / Team B hand-off: each
// side keeps its own players with normalised agent slugs.
func TestVLRRosterForMapSplitsTheTeams(t *testing.T) {
	res := &VLRInspectResult{Maps: []VLRMapInfo{
		{MapIndex: 1, MapSlug: "lotus", MapName: "Lotus", Players: []VLRPlayerInfo{
			{Name: "a1", Team: "A", Agent: "jett"},
		}},
		{MapIndex: 2, MapSlug: "ascent", MapName: "Ascent", TeamAFirstHalfSide: "attacker", Players: []VLRPlayerInfo{
			{Name: "a1", Team: "A", Agent: "jett"},
			{Name: "a2", Team: "A", Agent: " Omen "},
			{Name: "a3", Team: "A", Agent: "KAY/O"},
			{Name: "b1", Team: "B", Agent: "sova"},
			{Name: "b2", Team: "B", Agent: "killjoy"},
			{Name: "c1", Agent: "sage"},
		}},
	}}

	roster, ok := VLRRosterForMap(res, "ASCENT")
	if !ok {
		t.Fatal("VLRRosterForMap did not resolve the map")
	}
	if roster.TeamAFirstHalfSide != "attacker" {
		t.Errorf("TeamAFirstHalfSide = %q, want attacker", roster.TeamAFirstHalfSide)
	}
	wantA := []VLRPlayerInfo{
		{Name: "a1", Team: "A", Agent: "jett"},
		{Name: "a2", Team: "A", Agent: "omen"},
		{Name: "a3", Team: "A", Agent: "kayo"},
	}
	wantB := []VLRPlayerInfo{
		{Name: "b1", Team: "B", Agent: "sova"},
		{Name: "b2", Team: "B", Agent: "killjoy"},
	}
	if !reflect.DeepEqual(roster.TeamA, wantA) {
		t.Errorf("TeamA = %+v, want %+v", roster.TeamA, wantA)
	}
	if !reflect.DeepEqual(roster.TeamB, wantB) {
		t.Errorf("TeamB = %+v, want %+v", roster.TeamB, wantB)
	}

	if _, ok := VLRRosterForMap(res, "bind"); ok {
		t.Error("a map that is not in the match must not report ok")
	}
	if _, ok := VLRRosterForMap(res, "  "); ok {
		t.Error("an empty map must not report ok")
	}
	if _, ok := VLRRosterForMap(nil, "ascent"); ok {
		t.Error("a nil match must not report ok")
	}
	if _, ok := VLRRosterForMap(&VLRInspectResult{Maps: []VLRMapInfo{{MapSlug: "bind", MapName: "Bind"}}}, "bind"); ok {
		t.Error("a map without a roster must not report ok")
	}
}

func agentSlugs(players []VLRPlayerInfo) []string {
	slugs := make([]string, 0, len(players))
	for _, player := range players {
		slugs = append(slugs, player.Agent)
	}
	return slugs
}

func assertJSONFields(t *testing.T, typ reflect.Type, want map[string]string) {
	t.Helper()
	got := make(map[string]string, typ.NumField())
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		got[field.Name] = field.Tag.Get("json")
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s JSON fields changed:\n got %#v\nwant %#v", typ.Name(), got, want)
	}
}

func assertJSONKeys(t *testing.T, label string, object map[string]any, want []string) {
	t.Helper()
	got := make([]string, 0, len(object))
	for key := range object {
		got = append(got, key)
	}
	if len(got) != len(want) {
		t.Fatalf("%s keys = %v, want %v", label, got, want)
	}
	for _, key := range want {
		if _, ok := object[key]; !ok {
			t.Errorf("%s is missing JSON key %q (has %v)", label, key, got)
		}
	}
}
