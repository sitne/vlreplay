package ingest

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"
)

// VLR.gg match pages are fetched and parsed here in pure Go. The selectors and
// normalisation match v2t's src/v2t/ingest/vlr.py, so both report the same data.
const (
	vlrDefaultOrigin = "https://www.vlr.gg"
	vlrUserAgent     = "vlreplay-ingest/0.1 (polite research client)"
	vlrMaxPageBytes  = 2 * 1024 * 1024 // 2 MiB: VLR match pages are ~350 KiB
	vlrFetchTimeout  = 20 * time.Second
)

var (
	vlrMatchIDInURLRe   = regexp.MustCompile(`(?:^|/)(\d+)(?:/|$|\?)`)
	vlrNavLabelRe       = regexp.MustCompile(`^(\d+)\s+(.+)$`)
	vlrMapPickSuffixRe  = regexp.MustCompile(`(?i)\bpick$`)
	vlrMapIndexPrefixRe = regexp.MustCompile(`^\d+\s+`)
	vlrLegacyMapNumRe   = regexp.MustCompile(`(?i)\bmap\s*(\d+)\b`)
	vlrImageExtRe       = regexp.MustCompile(`(?i)\.(?:png|webp|jpg|jpeg|svg)$`)
)

// vlrAgentSlugOverrides mirrors v2t's AGENT_SLUG_OVERRIDES plus its "kay-o"
// alias: VLR spells the agent "KAY/O", rib/valorant-api spell it "kayo".
var vlrAgentSlugOverrides = map[string]string{
	"kay/o": "kayo",
	"kay-o": "kayo",
	"kayo":  "kayo",
}

// vlrTacticalMapSlugs is v2t's TACTICAL_MAP_SLUGS, the maps it can render; any
// other map is offered as "unsupported" instead of being hidden.
var vlrTacticalMapSlugs = map[string]bool{
	"abyss":    true,
	"ascent":   true,
	"bind":     true,
	"breeze":   true,
	"corrode":  true,
	"fracture": true,
	"haven":    true,
	"icebox":   true,
	"lotus":    true,
	"pearl":    true,
	"split":    true,
	"summit":   true,
	"sunset":   true,
}

// VLRRoundOutcome is one completed round in a map's round-by-round strip.
// WinnerTeam is "A" or "B" (match-header order), WinnerSide is "attacker" or
// "defender", and Outcome is "elim", "defuse", "detonate", "time" or "".
type VLRRoundOutcome struct {
	Number     int    `json:"number"`
	WinnerTeam string `json:"winner_team"`
	WinnerSide string `json:"winner_side"`
	Outcome    string `json:"outcome"`
}

// vlrVodEntry is one VOD link found on a match page, before it is attached to
// the map whose label or number it names.
type vlrVodEntry struct {
	URL      string
	MapNum   int
	HasMapNo bool
	Label    string
}

// InspectVLR fetches match metadata, maps, rosters and VOD URLs from VLR.gg.
// It validates the input URL first, so lookalike hosts are rejected.
func (m *Manager) InspectVLR(vlrURL string) (*VLRInspectResult, error) {
	matchURL, err := validateVLRURL(vlrURL)
	if err != nil {
		return nil, err
	}
	body, err := m.fetchVLRMatchPage(matchURL)
	if err != nil {
		return nil, err
	}
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("VLR.gg の HTML を解析できませんでした: %w", err)
	}
	return parseVLRMatchPageHTML(doc, matchURL)
}

// vlrOrigin is the scheme/host match pages are fetched from. Tests point it at
// an httptest server so no test ever reaches vlr.gg.
func (m *Manager) vlrOrigin() string {
	if m != nil {
		if origin := strings.TrimRight(strings.TrimSpace(m.vlrBaseURL), "/"); origin != "" {
			return origin
		}
	}
	return vlrDefaultOrigin
}

// vlrHTTPClient returns the client for VLR.gg page fetches, which keeps its own
// 20 s budget: the v2t API client's longer budget is for extraction jobs.
func (m *Manager) vlrHTTPClient() *http.Client {
	if m != nil && m.vlrClient != nil {
		return m.vlrClient
	}
	return &http.Client{Timeout: vlrFetchTimeout}
}

// fetchVLRMatchPage GETs the match page. A non-200 status, a non-HTML content
// type or an empty/oversized body fails with the reason instead of parsing empty.
func (m *Manager) fetchVLRMatchPage(matchURL string) ([]byte, error) {
	pageURL, err := vlrMatchPageURL(m.vlrOrigin(), matchURL)
	if err != nil {
		return nil, fmt.Errorf("VLR.gg のマッチ URL を解釈できませんでした: %w", err)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", vlrUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8")

	resp, err := m.vlrHTTPClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("VLR.gg (%s) への接続に失敗しました: %w", pageURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("VLR.gg にマッチページが見つかりません (HTTP 404): %s", pageURL)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("VLR.gg の取得に失敗しました (HTTP %d): %s", resp.StatusCode, pageURL)
	}
	if ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type"))); ct != "" && !strings.Contains(ct, "text/html") {
		return nil, fmt.Errorf("VLR.gg が HTML 以外のレスポンスを返しました (Content-Type: %s): %s", ct, pageURL)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, vlrMaxPageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("VLR.gg のレスポンス読み取りに失敗しました: %w", err)
	}
	if len(body) > vlrMaxPageBytes {
		return nil, fmt.Errorf("VLR.gg のレスポンスが上限 %d バイトを超えています: %s", vlrMaxPageBytes, pageURL)
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, fmt.Errorf("VLR.gg が空のレスポンスを返しました: %s", pageURL)
	}
	return body, nil
}

// vlrMatchPageURL rebuilds the page URL on origin, keeping the match path and
// query from the validated URL.
func vlrMatchPageURL(origin, matchURL string) (string, error) {
	u, err := url.Parse(matchURL)
	if err != nil {
		return "", err
	}
	target := strings.TrimRight(origin, "/") + u.EscapedPath()
	if target == strings.TrimRight(origin, "/") {
		target += "/"
	}
	if u.RawQuery != "" {
		target += "?" + u.RawQuery
	}
	return target, nil
}

// parseVLRMatchPageHTML turns a VLR.gg match page into the shape the web API
// has always returned. A page that no longer matches the known structure fails
// loudly rather than returning empty maps.
func parseVLRMatchPageHTML(doc *html.Node, requestedURL string) (*VLRInspectResult, error) {
	if doc == nil {
		return nil, fmt.Errorf("VLR.gg の HTML が空です: %s", requestedURL)
	}

	canonical := ""
	for _, link := range findElements(doc, "link") {
		if strings.EqualFold(strings.TrimSpace(vlrAttr(link, "rel")), "canonical") {
			canonical = strings.TrimSpace(vlrAttr(link, "href"))
			break
		}
	}
	matchURL := canonical
	if matchURL == "" {
		matchURL = requestedURL
	}
	matchID := ""
	if m := vlrMatchIDInURLRe.FindStringSubmatch(matchURL); len(m) == 2 {
		matchID = m[1]
	}

	header := findElement(doc, "div", "match-header")
	if header == nil {
		return nil, fmt.Errorf("VLR.gg のマッチページ構造が想定と異なります（div.match-header が見つかりません）: %s", matchURL)
	}

	event, series := "", ""
	if evLink := findElement(header, "a", "match-header-event"); evLink != nil {
		if seriesNode := findElement(evLink, "div", "match-header-event-series"); seriesNode != nil {
			series = elementText(seriesNode)
		}
		event = elementText(evLink, "match-header-event-series")
	}

	teamA := vlrHeaderTeamName(header, "mod-1")
	teamB := vlrHeaderTeamName(header, "mod-2")
	if teamA == "" || teamB == "" {
		return nil, fmt.Errorf("VLR.gg のマッチページ構造が想定と異なります（チーム名を抽出できませんでした）: %s", matchURL)
	}

	var scoreA, scoreB *int
	if scoreBox := findElement(header, "div", "match-header-vs-score"); scoreBox != nil {
		var nums []int
		for _, sp := range findElements(scoreBox, "span") {
			if hasVLRClass(sp, "match-header-vs-score-colon") {
				continue
			}
			if v, ok := vlrParseInt(elementText(sp)); ok {
				nums = append(nums, v)
			}
		}
		if len(nums) >= 2 {
			a, b := nums[0], nums[1]
			scoreA, scoreB = &a, &b
		}
	}

	type navItem struct {
		gameID  string
		index   int
		display string
	}
	var nav []navItem
	navDisabled := map[string]bool{}
	for _, item := range findElements(doc, "a", "vm-stats-gamesnav-item") {
		gid := strings.TrimSpace(vlrAttr(item, "data-game-id"))
		if gid == "" || gid == "all" {
			continue
		}
		if strings.TrimSpace(vlrAttr(item, "data-disabled")) == "1" {
			navDisabled[gid] = true
			continue
		}
		raw := elementText(item)
		index, display := len(nav)+1, raw
		if m := vlrNavLabelRe.FindStringSubmatch(raw); len(m) == 3 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				index = n
			}
			display = strings.TrimSpace(m[2])
		}
		nav = append(nav, navItem{gameID: gid, index: index, display: display})
	}

	blocksByID := map[string]*html.Node{}
	var blockOrder []*html.Node
	for _, block := range findElements(doc, "div", "vm-stats-game") {
		gid := strings.TrimSpace(vlrAttr(block, "data-game-id"))
		if gid == "all" {
			continue
		}
		blockOrder = append(blockOrder, block)
		if gid != "" {
			blocksByID[gid] = block
		}
	}
	if len(blockOrder) == 0 {
		return nil, fmt.Errorf("VLR.gg のマッチページ構造が想定と異なります（div.vm-stats-game が見つかりません）: %s", matchURL)
	}

	maps := make([]VLRMapInfo, 0, len(blockOrder))
	if len(nav) > 0 {
		for _, item := range nav {
			block := blocksByID[item.gameID]
			if block == nil {
				continue
			}
			maps = append(maps, parseVLRMapBlock(block, item.index, item.display, teamA, teamB))
		}
	} else {
		next := 0
		for _, block := range blockOrder {
			gid := strings.TrimSpace(vlrAttr(block, "data-game-id"))
			if gid != "" && navDisabled[gid] {
				continue
			}
			next++
			maps = append(maps, parseVLRMapBlock(block, next, "", teamA, teamB))
		}
	}
	if len(maps) == 0 {
		return nil, fmt.Errorf("VLR.gg のマッチページからマップを抽出できませんでした: %s", matchURL)
	}
	for i := range maps {
		if maps[i].MapSlug == "" {
			return nil, fmt.Errorf("VLR.gg のマッチページ構造が想定と異なります（マップ %d の名前を抽出できませんでした）: %s", maps[i].MapIndex, matchURL)
		}
		maps[i].Supported = vlrTacticalMapSlugs[maps[i].MapSlug]
	}

	vodEntries := extractVLRVodEntries(doc)
	attachVLRVodsToMaps(maps, vodEntries)
	allVodURLs := make([]string, 0, len(vodEntries))
	for _, entry := range vodEntries {
		if !containsVLRString(allVodURLs, entry.URL) {
			allVodURLs = append(allVodURLs, entry.URL)
		}
	}

	return &VLRInspectResult{
		MatchID:   matchID,
		URL:       matchURL,
		Event:     event,
		Series:    series,
		TeamA:     teamA,
		TeamB:     teamB,
		ScoreA:    scoreA,
		ScoreB:    scoreB,
		AllVodURL: allVodURLs,
		Maps:      maps,
	}, nil
}

// vlrHeaderTeamName reads a match header team's display name ("Team A" / "Team B").
func vlrHeaderTeamName(header *html.Node, modClass string) string {
	node := findElement(header, "div", "match-header-link-name", modClass)
	if node == nil {
		return ""
	}
	if title := findElement(node, "div", "wf-title-med"); title != nil {
		return elementText(title)
	}
	return elementText(node)
}

// parseVLRMapBlock reads one map's scoreboard: map name, both scores and both
// rosters. When VLR lists the teams opposite to the match header, the scores and
// rosters are swapped back so team A stays the header's team A.
func parseVLRMapBlock(block *html.Node, mapIndex int, fallbackName, headerTeamA, headerTeamB string) VLRMapInfo {
	display := fallbackName
	scoreA, scoreB := 0, 0
	swapped := false
	teamAFirstHalfSide := ""

	if header := findElement(block, "div", "vm-stats-game-header"); header != nil {
		if nameNode := findElement(header, "div", "map-name"); nameNode != nil {
			if name := elementText(nameNode, "picked"); name != "" {
				display = name
			}
		}

		var left, right *html.Node
		for _, teamDiv := range findElements(header, "div", "team") {
			if hasVLRClass(teamDiv, "mod-right") {
				right = teamDiv
			} else if left == nil {
				left = teamDiv
			}
		}
		scoreA = vlrTeamScore(left)
		scoreB = vlrTeamScore(right)

		if left != nil && right != nil && headerTeamA != "" {
			leftName := strings.ToLower(elementText(findElement(left, "div", "team-name")))
			rightName := strings.ToLower(elementText(findElement(right, "div", "team-name")))
			if leftName != "" && rightName != "" &&
				leftName == strings.ToLower(headerTeamB) && rightName == strings.ToLower(headerTeamA) {
				swapped = true
				scoreA, scoreB = scoreB, scoreA
			}
		}

		if swapped {
			teamAFirstHalfSide = vlrFirstHalfSide(right)
		} else {
			teamAFirstHalfSide = vlrFirstHalfSide(left)
		}
	}

	teamOrder := [2]string{"A", "B"}
	if swapped {
		teamOrder = [2]string{"B", "A"}
	}
	players := make([]VLRPlayerInfo, 0, 10)
	if tables := findElements(block, "div", "ovw-table"); len(tables) >= 2 {
		players = append(players, parseVLROVWPlayers(tables[0], teamOrder[0])...)
		players = append(players, parseVLROVWPlayers(tables[1], teamOrder[1])...)
	} else if tables := findElements(block, "table", "wf-table-inset", "mod-overview"); len(tables) >= 2 {
		players = append(players, parseVLRLegacyPlayers(tables[0], teamOrder[0])...)
		players = append(players, parseVLRLegacyPlayers(tables[1], teamOrder[1])...)
	}

	return VLRMapInfo{
		MapIndex:           mapIndex,
		MapSlug:            normalizeVLRMapName(display),
		MapName:            display,
		ScoreA:             scoreA,
		ScoreB:             scoreB,
		VodURLs:            make([]string, 0, 1),
		Players:            players,
		TeamAFirstHalfSide: teamAFirstHalfSide,
		Rounds:             parseVLRRoundOutcomes(block, swapped, scoreA, scoreB),
	}
}

// parseVLRRoundOutcomes reads the per-round strip: each column is one round,
// with one square per team and the winning square carrying mod-win plus the
// side (mod-t/mod-ct) and outcome icon.
func parseVLRRoundOutcomes(block *html.Node, swapped bool, scoreA, scoreB int) []VLRRoundOutcome {
	rounds := make([]VLRRoundOutcome, 0, 24)
	root := findElement(block, "div", "vlr-rounds")
	if root == nil {
		return rounds
	}

	type column struct {
		number    int
		scoreOne  int
		scoreTwo  int
		hasScore  bool
		winnerIdx int
		square    *html.Node
	}
	columns := make([]column, 0, 24)
	for _, col := range findElements(root, "div", "vlr-rounds-row-col") {
		if hasVLRClass(col, "mod-teams") || hasVLRClass(col, "mod-spacing") {
			continue
		}
		number := len(columns) + 1
		if numNode := findElement(col, "div", "rnd-num"); numNode != nil {
			if parsed, ok := vlrParseInt(elementText(numNode)); ok && parsed > 0 {
				number = parsed
			}
		}
		one, two, hasScore := vlrParseRoundScoreTitle(vlrAttr(col, "title"))
		current := column{number: number, scoreOne: one, scoreTwo: two, hasScore: hasScore, winnerIdx: -1}
		for index, square := range findElements(col, "div", "rnd-sq") {
			if hasVLRClass(square, "mod-win") {
				current.winnerIdx = index
				current.square = square
				break
			}
		}
		columns = append(columns, current)
	}
	if len(columns) == 0 {
		return rounds
	}

	firstTeam := "A"
	if swapped {
		firstTeam = "B"
	}
	if len(columns) > 0 && columns[len(columns)-1].hasScore {
		last := columns[len(columns)-1]
		switch {
		case last.scoreOne == scoreA && last.scoreTwo == scoreB:
			firstTeam = "A"
		case last.scoreOne == scoreB && last.scoreTwo == scoreA:
			firstTeam = "B"
		}
	}

	for _, current := range columns {
		outcome := VLRRoundOutcome{Number: current.number}
		if current.winnerIdx == 0 {
			outcome.WinnerTeam = firstTeam
		} else if current.winnerIdx == 1 {
			if firstTeam == "A" {
				outcome.WinnerTeam = "B"
			} else {
				outcome.WinnerTeam = "A"
			}
		}
		if current.square != nil {
			switch {
			case hasVLRClass(current.square, "mod-t"):
				outcome.WinnerSide = "attacker"
			case hasVLRClass(current.square, "mod-ct"):
				outcome.WinnerSide = "defender"
			}
			outcome.Outcome = vlrRoundOutcomeIcon(current.square)
		}
		rounds = append(rounds, outcome)
	}
	return rounds
}

// vlrParseRoundScoreTitle reads the cumulative "a-b" score a round column
// carries in its title attribute.
func vlrParseRoundScoreTitle(raw string) (int, int, bool) {
	parts := strings.Split(strings.TrimSpace(raw), "-")
	if len(parts) != 2 {
		return 0, 0, false
	}
	one, okOne := vlrParseInt(parts[0])
	two, okTwo := vlrParseInt(parts[1])
	if !okOne || !okTwo {
		return 0, 0, false
	}
	return one, two, true
}

// vlrRoundOutcomeIcon maps the winning square's round icon to a win type.
func vlrRoundOutcomeIcon(square *html.Node) string {
	img := findElement(square, "img")
	raw := ""
	if img != nil {
		raw = strings.TrimSpace(vlrAttr(img, "src"))
		if raw == "" {
			raw = strings.TrimSpace(vlrAttr(img, "alt"))
		}
	}
	if raw == "" {
		return ""
	}
	cleaned := path.Base(strings.ReplaceAll(raw, `\`, "/"))
	cleaned = strings.TrimSuffix(cleaned, path.Ext(cleaned))
	switch strings.ToLower(strings.TrimSpace(cleaned)) {
	case "elim":
		return "elim"
	case "defuse":
		return "defuse"
	case "boom", "detonate":
		return "detonate"
	case "time":
		return "time"
	}
	return ""
}

func vlrFirstHalfSide(teamDiv *html.Node) string {
	side := ""
	if teamDiv == nil {
		return side
	}
	forEachElement(teamDiv, func(n *html.Node) {
		if side != "" {
			return
		}
		switch {
		case hasVLRClass(n, "mod-t"):
			side = "attacker"
		case hasVLRClass(n, "mod-ct"):
			side = "defender"
		}
	})
	return side
}

// vlrTeamScore reads the score inside one map header team block. A missing score
// is 0, matching the int fields the JSON contract has always exposed.
func vlrTeamScore(teamDiv *html.Node) int {
	if teamDiv == nil {
		return 0
	}
	if scoreNode := findElement(teamDiv, "div", "score"); scoreNode != nil {
		if score, ok := vlrParseInt(elementText(scoreNode)); ok {
			return score
		}
	}
	return 0
}

// parseVLROVWPlayers reads the modern VLR scoreboard table rows.
func parseVLROVWPlayers(table *html.Node, team string) []VLRPlayerInfo {
	players := make([]VLRPlayerInfo, 0, 5)
	for _, row := range findElements(table, "div", "ovw-row") {
		if hasVLRClass(row, "mod-head") {
			continue
		}
		nameNode := findElement(row, "div", "ovw-player-name")
		if nameNode == nil {
			continue
		}
		name := elementText(nameNode)
		if name == "" {
			continue
		}
		agent := ""
		if agentsCell := findElement(row, "div", "mod-agents"); agentsCell != nil {
			if img := findElement(agentsCell, "img"); img != nil {
				agent = vlrAgentFromImage(img)
			}
		}
		players = append(players, VLRPlayerInfo{Name: name, Team: team, Agent: agent})
	}
	return players
}

// parseVLRLegacyPlayers reads the older table-based scoreboard still served for
// some matches.
func parseVLRLegacyPlayers(table *html.Node, team string) []VLRPlayerInfo {
	players := make([]VLRPlayerInfo, 0, 5)
	root := table
	if tbody := findElement(table, "tbody"); tbody != nil {
		root = tbody
	}
	for _, tr := range findElements(root, "tr") {
		playerCell := findElement(tr, "td", "mod-player")
		if playerCell == nil {
			continue
		}
		nameNode := findElement(playerCell, "div", "text-of")
		if nameNode == nil {
			continue
		}
		name := elementText(nameNode)
		if name == "" {
			continue
		}
		agent := ""
		if agentsCell := findElement(tr, "td", "mod-agents"); agentsCell != nil {
			if img := findElement(agentsCell, "img"); img != nil {
				agent = vlrAgentFromImage(img)
			}
		}
		players = append(players, VLRPlayerInfo{Name: name, Team: team, Agent: agent})
	}
	return players
}

// extractVLRVodEntries collects VOD links from the modern VOD pane and the
// legacy match-vods container, keeping the map number and label the page states
// so the links can be attached to the right map afterwards.
func extractVLRVodEntries(doc *html.Node) []vlrVodEntry {
	entries := make([]vlrVodEntry, 0, 4)
	seen := map[string]bool{}
	add := func(rawURL string, mapNum int, hasMapNo bool, label string) {
		link := strings.TrimSpace(rawURL)
		if !isVLRVodURL(link) {
			return
		}
		key := link + "\x00" + strconv.Itoa(mapNum) + "\x00" + strings.ToLower(label)
		if seen[key] {
			return
		}
		seen[key] = true
		entries = append(entries, vlrVodEntry{URL: link, MapNum: mapNum, HasMapNo: hasMapNo, Label: label})
	}

	for _, pane := range findElements(doc, "div", "sm-pane-vods") {
		for _, vod := range findElements(pane, "div", "sm-vod") {
			mapNum, hasMapNo := 0, false
			if numNode := findElement(vod, "span", "sm-vod-num"); numNode != nil {
				if n, ok := vlrParseInt(elementText(numNode)); ok {
					mapNum, hasMapNo = n, true
				}
			}
			label := ""
			if nameNode := findElement(vod, "span", "sm-vod-name"); nameNode != nil {
				label = elementText(nameNode)
			}

			link := ""
			for _, anchor := range findElements(vod, "a") {
				if href := strings.TrimSpace(vlrAttr(anchor, "href")); isVLRVodURL(href) {
					link = href
					break
				}
			}
			if link == "" {
				if body := findElement(vod, "div", "sm-body"); body != nil {
					site := strings.ToLower(strings.TrimSpace(vlrAttr(body, "data-embed-site")))
					siteID := strings.TrimSpace(vlrAttr(body, "data-site-id"))
					start := strings.TrimSpace(vlrAttr(body, "data-embed-start"))
					switch {
					case site == "youtube" && siteID != "":
						link = "https://youtu.be/" + siteID
						if isVLRDigits(start) {
							link += "?t=" + start
						}
					case site == "twitch" && isVLRDigits(siteID):
						link = "https://www.twitch.tv/videos/" + siteID
					}
				}
			}
			if link != "" {
				add(link, mapNum, hasMapNo, label)
			}
		}
	}

	for _, container := range findElements(doc, "div", "match-vods") {
		for _, anchor := range findElements(container, "a") {
			href := strings.TrimSpace(vlrAttr(anchor, "href"))
			if !isVLRVodURL(href) {
				continue
			}
			label := elementText(anchor)
			mapNum, hasMapNo := 0, false
			if m := vlrLegacyMapNumRe.FindStringSubmatch(label); len(m) == 2 {
				if n, err := strconv.Atoi(m[1]); err == nil {
					mapNum, hasMapNo = n, true
				}
			}
			add(href, mapNum, hasMapNo, label)
		}
	}
	return entries
}

// attachVLRVodsToMaps assigns each VOD link to its map by numbered VOD slot, or
// by the map name in the label, or to the only map when the link is the match's.
func attachVLRVodsToMaps(maps []VLRMapInfo, entries []vlrVodEntry) {
	if len(maps) == 0 || len(entries) == 0 {
		return
	}
	byIndex := map[int]int{}
	for i := range maps {
		byIndex[maps[i].MapIndex] = i
	}
	byName := map[string][]int{}
	for i := range maps {
		name := normalizeVLRMapName(maps[i].MapName)
		if name != "" {
			byName[name] = append(byName[name], i)
		}
	}

	for _, entry := range entries {
		target := -1
		if entry.HasMapNo {
			if i, ok := byIndex[entry.MapNum]; ok {
				target = i
			}
		}
		if target < 0 && entry.Label != "" {
			normalized := normalizeVLRMapName(entry.Label)
			if indexes := byName[normalized]; len(indexes) == 1 {
				target = indexes[0]
			} else {
				lowLabel := strings.ToLower(entry.Label)
				// Walk the maps in page order (not map iteration order) so a
				// label that names a map matches the same entry every time.
				for i := range maps {
					name := normalizeVLRMapName(maps[i].MapName)
					if name == "" || len(byName[name]) != 1 {
						continue
					}
					if vlrContainsWord(lowLabel, name) {
						target = i
						break
					}
				}
			}
		}
		if target < 0 && len(maps) == 1 && !entry.HasMapNo {
			target = 0
		}
		if target < 0 {
			continue
		}
		if !containsVLRString(maps[target].VodURLs, entry.URL) {
			maps[target].VodURLs = append(maps[target].VodURLs, entry.URL)
		}
	}
}

// normalizeVLRMapName mirrors v2t's normalize_map_name: drop a trailing "PICK"
// marker and a leading map number, then slugify ("SUNSET" → "sunset").
func normalizeVLRMapName(name string) string {
	cleaned := collapseVLRWhitespace(name)
	cleaned = strings.TrimSpace(vlrMapPickSuffixRe.ReplaceAllString(cleaned, ""))
	cleaned = strings.TrimSpace(vlrMapIndexPrefixRe.ReplaceAllString(cleaned, ""))
	return vlrSlugify(cleaned)
}

// normalizeVLRAgentSlug mirrors v2t's normalize_agent_slug: accept a display
// name ("KAY/O"), an icon file name ("kayo.png"), or an icon path
// ("/img/vlr/game/agents/kayo.png") and return the valorant-api slug.
func normalizeVLRAgentSlug(raw string) string {
	name := strings.TrimSpace(raw)
	if vlrImageExtRe.MatchString(name) {
		name = path.Base(strings.ReplaceAll(name, `\`, "/"))
		name = strings.TrimSuffix(name, path.Ext(name))
	}
	if override, ok := vlrAgentSlugOverrides[strings.ToLower(strings.TrimSpace(name))]; ok {
		return override
	}
	return vlrSlugify(name)
}

// vlrSlugify mirrors valorant_api.slugify_name: lowercase, runs of whitespace
// and "/" become "-", everything outside [a-z0-9'-] is dropped, then trim "-".
func vlrSlugify(name string) string {
	low := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	b.Grow(len(low))
	pendingDash := false
	for _, r := range low {
		if unicode.IsSpace(r) || r == '/' {
			if b.Len() > 0 {
				pendingDash = true
			}
			continue
		}
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '\'' || r == '-') {
			continue
		}
		if pendingDash {
			b.WriteByte('-')
			pendingDash = false
		}
		b.WriteRune(r)
	}
	return strings.Trim(b.String(), "-")
}

// vlrAgentFromImage takes the first usable attribute of an agent icon. VLR sets
// title to the display name ("KAY/O"), alt/src to the icon ("kayo.png").
func vlrAgentFromImage(img *html.Node) string {
	for _, name := range []string{"title", "alt", "src"} {
		if value := strings.TrimSpace(vlrAttr(img, name)); value != "" {
			if slug := normalizeVLRAgentSlug(value); slug != "" {
				return slug
			}
		}
	}
	return ""
}

// isVLRVodURL reports whether raw is a YouTube or Twitch VOD link — not a bare
// channel or live page, which VLR also links from a match page.
func isVLRVodURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	cleanPath := strings.TrimRight(u.Path, "/")
	switch host {
	case "youtu.be":
		return strings.TrimPrefix(cleanPath, "/") != ""
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com":
		if cleanPath == "/live" || strings.HasPrefix(cleanPath, "/@") {
			return false
		}
		switch {
		case cleanPath == "/watch":
			return u.Query().Get("v") != ""
		case strings.HasPrefix(cleanPath, "/embed/"),
			strings.HasPrefix(cleanPath, "/live/"),
			strings.HasPrefix(cleanPath, "/shorts/"):
			return true
		}
		return false
	case "twitch.tv", "www.twitch.tv", "m.twitch.tv":
		segments := strings.Split(strings.Trim(cleanPath, "/"), "/")
		if len(segments) == 2 && segments[0] == "videos" && isVLRDigits(segments[1]) {
			return true
		}
		return len(segments) == 3 && segments[1] == "v" && isVLRDigits(segments[2])
	case "clips.twitch.tv":
		slug := strings.Trim(cleanPath, "/")
		return slug != "" && !strings.Contains(slug, "/")
	}
	return false
}

func isVLRDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// vlrParseInt parses a digits-only cell (v2t's _parse_optional_int).
func vlrParseInt(raw string) (int, bool) {
	cleaned := collapseVLRWhitespace(raw)
	if !isVLRDigits(cleaned) {
		return 0, false
	}
	value, err := strconv.Atoi(cleaned)
	if err != nil {
		return 0, false
	}
	return value, true
}

// vlrContainsWord matches word in text on word boundaries, like v2t's
// \bmap-name\b label check.
func vlrContainsWord(text, word string) bool {
	if word == "" {
		return false
	}
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(word) + `\b`)
	return re.MatchString(text)
}

func containsVLRString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// --- minimal DOM helpers -------------------------------------------------

// forEachElement visits every element below root in document order, skipping
// script/style so their source never leaks into extracted text.
func forEachElement(root *html.Node, visit func(*html.Node)) {
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			if child.Type != html.ElementNode || child.Data == "script" || child.Data == "style" {
				continue
			}
			visit(child)
			walk(child)
		}
	}
	walk(root)
}

// findElements returns the elements below root matching tag (empty: any) and
// all the given classes.
func findElements(root *html.Node, tag string, classes ...string) []*html.Node {
	var out []*html.Node
	if root == nil {
		return out
	}
	forEachElement(root, func(n *html.Node) {
		if matchesVLRSelector(n, tag, classes) {
			out = append(out, n)
		}
	})
	return out
}

// findElement returns the first element below root matching the selector.
func findElement(root *html.Node, tag string, classes ...string) *html.Node {
	if root == nil {
		return nil
	}
	var found *html.Node
	forEachElement(root, func(n *html.Node) {
		if found == nil && matchesVLRSelector(n, tag, classes) {
			found = n
		}
	})
	return found
}

func matchesVLRSelector(n *html.Node, tag string, classes []string) bool {
	if tag != "" && n.Data != tag {
		return false
	}
	for _, class := range classes {
		if !hasVLRClass(n, class) {
			return false
		}
	}
	return true
}

func hasVLRClass(n *html.Node, class string) bool {
	if class == "" || n == nil {
		return false
	}
	for _, candidate := range strings.Fields(vlrAttr(n, "class")) {
		if candidate == class {
			return true
		}
	}
	return false
}

func vlrAttr(n *html.Node, name string) string {
	if n == nil {
		return ""
	}
	for _, attr := range n.Attr {
		if attr.Key == name {
			return attr.Val
		}
	}
	return ""
}

// elementText is the visible text of a subtree with whitespace collapsed, the
// way v2t's _Node.text() returns it. Subtrees carrying any excludeClasses class
// are skipped (e.g. the "PICK" marker inside a map name).
func elementText(n *html.Node, excludeClasses ...string) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			switch child.Type {
			case html.TextNode:
				b.WriteString(child.Data)
			case html.ElementNode:
				if child.Data == "script" || child.Data == "style" {
					continue
				}
				excluded := false
				for _, class := range excludeClasses {
					if hasVLRClass(child, class) {
						excluded = true
						break
					}
				}
				if excluded {
					continue
				}
				walk(child)
			}
		}
	}
	walk(n)
	return collapseVLRWhitespace(b.String())
}

// collapseVLRWhitespace mirrors v2t's _clean_ws.
func collapseVLRWhitespace(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
