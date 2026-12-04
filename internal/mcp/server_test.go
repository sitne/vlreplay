package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/scouting"
)

// testResponse is one decoded JSON-RPC response. ID stays raw so null can be
// distinguished from a number/string.
type testResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

func newTestServer(t *testing.T) *Server {
	t.Helper()
	return NewServerWithOptions(ServerOptions{
		Paths:   config.Paths{DataDir: t.TempDir()},
		Version: "test-1.0",
	})
}

func rpcLine(id int, method string, params any) string {
	raw, err := json.Marshal(params)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, id, method, raw)
}

func initLine(id int) string {
	return rpcLine(id, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "1"},
	})
}

const initializedLine = `{"jsonrpc":"2.0","method":"notifications/initialized"}`

func runSession(t *testing.T, srv *Server, lines ...string) []testResponse {
	t.Helper()
	return runSessionRaw(t, srv, strings.Join(lines, "\n")+"\n")
}

func runSessionRaw(t *testing.T, srv *Server, input string) []testResponse {
	t.Helper()
	var out bytes.Buffer
	if err := srv.ServeStdio(strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	resps := make([]testResponse, 0)
	dec := json.NewDecoder(&out)
	for {
		var resp testResponse
		if err := dec.Decode(&resp); err != nil {
			break
		}
		resps = append(resps, resp)
	}
	return resps
}

func mustNoError(t *testing.T, resp testResponse) {
	t.Helper()
	if resp.Error != nil {
		t.Fatalf("unexpected JSON-RPC error: %+v", resp.Error)
	}
}

func wantError(t *testing.T, resp testResponse, code int) {
	t.Helper()
	if resp.Error == nil {
		t.Fatalf("expected error code %d, got result %s", code, resp.Result)
	}
	if resp.Error.Code != code {
		t.Fatalf("error code = %d, want %d (%s)", resp.Error.Code, code, resp.Error.Message)
	}
}

// toolResult decodes a tools/call result and returns its combined text plus the
// isError flag.
func toolResult(t *testing.T, resp testResponse) (string, bool) {
	t.Helper()
	mustNoError(t, resp)
	var result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		t.Fatalf("decode tool result %s: %v", resp.Result, err)
	}
	var text strings.Builder
	for _, c := range result.Content {
		if c.Type == "text" {
			text.WriteString(c.Text)
		}
	}
	return text.String(), result.IsError
}

func callToolLine(id int, name string, args any) string {
	return rpcLine(id, "tools/call", map[string]any{"name": name, "arguments": args})
}

// fixtureBundle is a valid 2-round vlrr bundle that imports cleanly and has
// kills, abilities and weapon changes for the analysis/inspect tools.
func fixtureBundle() *replay.Bundle {
	atk := "attacker"
	def := "defender"
	return &replay.Bundle{
		Version:  replay.BundleVersion,
		ReplayID: "fixture",
		MapURL:   "/Game/Maps/Jam/Jam",
		Players: []replay.Player{
			{Slot: 0, Subject: "p0", AgentName: "Fade", StartTeam: "attacker"},
			{Slot: 1, Subject: "p1", AgentName: "Omen", StartTeam: "attacker"},
			{Slot: 2, Subject: "p2", AgentName: "Viper", StartTeam: "defender"},
			{Slot: 3, Subject: "p3", AgentName: "Cypher", StartTeam: "defender"},
		},
		Rounds: []replay.Round{
			{Index: 0, RoundNumber: 0, ResetMs: 0, StartMs: 0, BuyEndMs: 1000, EndMs: 20000, AttackerStartTeam: "attacker", WinningSide: &atk, ScoreDefenderStart: 0, ScoreAttackerStart: 1},
			{Index: 1, RoundNumber: 1, ResetMs: 20000, StartMs: 20000, BuyEndMs: 21000, EndMs: 40000, AttackerStartTeam: "attacker", WinningSide: &def, ScoreDefenderStart: 1, ScoreAttackerStart: 1},
		},
		WeaponTimeline: []replay.WeaponChange{
			{T: 1500, Slot: 0, Weapon: "Operator"},
		},
		Abilities: []replay.AbilityInstance{
			{ID: "a1", Name: "Haunt", Category: replay.CategoryRecon, Team: &atk, Slot: ptrInt(0), SpawnMs: 2500},
			{ID: "a2", Name: "Haunt", Category: replay.CategoryRecon, Team: &atk, Slot: ptrInt(0), SpawnMs: 22500},
		},
		Kills: []replay.KillEvent{
			{T: 2000, Round: 0, VictimSlot: 2},
		},
	}
}

func ptrInt(v int) *int { return &v }

// importFixture writes the fixture into the server's library and returns its
// replay ID.
func importFixture(t *testing.T, srv *Server) string {
	t.Helper()
	raw, err := json.Marshal(fixtureBundle())
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	summary, err := srv.lib.ImportReplayBytes("fixture.json", raw)
	if err != nil {
		t.Fatalf("import fixture: %v", err)
	}
	return summary.ID
}

func TestInitializePingListings(t *testing.T) {
	srv := newTestServer(t)
	resps := runSession(t, srv,
		initLine(1),
		initializedLine,
		rpcLine(2, "ping", map[string]any{}),
		rpcLine(3, "tools/list", map[string]any{}),
		rpcLine(4, "resources/list", map[string]any{}),
		rpcLine(5, "prompts/list", map[string]any{}),
	)
	if len(resps) != 5 {
		t.Fatalf("expected 5 responses (notification silent), got %d: %+v", len(resps), resps)
	}

	mustNoError(t, resps[0])
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
		Instructions    string `json:"instructions"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
		Capabilities map[string]any `json:"capabilities"`
	}
	if err := json.Unmarshal(resps[0].Result, &init); err != nil {
		t.Fatalf("decode initialize: %v", err)
	}
	if init.ProtocolVersion != protocolVersion || init.ServerInfo.Name != "vlreplay" || init.ServerInfo.Version != "test-1.0" {
		t.Fatalf("unexpected initialize result: %+v", init)
	}
	if init.Instructions == "" {
		t.Error("initialize must carry instructions")
	}
	for _, capability := range []string{"tools", "resources", "prompts"} {
		if _, ok := init.Capabilities[capability]; !ok {
			t.Errorf("initialize missing capability %q", capability)
		}
	}

	mustNoError(t, resps[1])
	if string(bytes.TrimSpace(resps[1].Result)) != "{}" {
		t.Errorf("ping result = %s, want {}", resps[1].Result)
	}

	mustNoError(t, resps[2])
	toolsText := string(resps[2].Result)
	for _, name := range []string{"scouting_list_replays", "scouting_analyze", "scouting_inspect", "scouting_lint", "scouting_validate_playbook", "scouting_export", "scouting_render", "scouting_get_playbook"} {
		if !strings.Contains(toolsText, `"`+name+`"`) {
			t.Errorf("tools/list missing %s", name)
		}
	}
	if !strings.Contains(toolsText, `"additionalProperties":false`) {
		t.Error("tool schemas must set additionalProperties:false")
	}

	mustNoError(t, resps[3])
	if !strings.Contains(string(resps[3].Result), "vlreplay://schema/playbook") {
		t.Error("resources/list missing playbook schema")
	}
	mustNoError(t, resps[4])
	if !strings.Contains(string(resps[4].Result), `"replayId"`) {
		t.Error("prompts/list missing prompt arguments")
	}
}

func TestRequestsBeforeInitializeRejectedButPingAllowed(t *testing.T) {
	srv := newTestServer(t)
	resps := runSession(t, srv,
		rpcLine(1, "tools/list", map[string]any{}),
		rpcLine(2, "ping", map[string]any{}),
		initLine(3),
		rpcLine(4, "tools/list", map[string]any{}),
	)
	if len(resps) != 4 {
		t.Fatalf("responses = %d, want 4", len(resps))
	}
	wantError(t, resps[0], codeServerNotInitialized)
	mustNoError(t, resps[1])
	mustNoError(t, resps[2])
	mustNoError(t, resps[3])
}

func TestParseAndRequestErrorsAreRecoverable(t *testing.T) {
	srv := newTestServer(t)
	resps := runSession(t, srv,
		`{not json`,
		`[]`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/list"}`,
		initLine(1),
		`{"jsonrpc":"1.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3}`,
		rpcLine(4, "ping", map[string]any{}),
	)
	if len(resps) != 7 {
		t.Fatalf("responses = %d, want 7: %+v", len(resps), resps)
	}
	wantError(t, resps[0], codeParseError)
	if string(resps[0].ID) != "null" {
		t.Fatalf("parse error response id = %s, want null", resps[0].ID)
	}
	wantError(t, resps[1], codeInvalidRequest)
	wantError(t, resps[2], codeServerNotInitialized)
	mustNoError(t, resps[3])
	wantError(t, resps[4], codeInvalidRequest)
	wantError(t, resps[5], codeInvalidRequest)
	mustNoError(t, resps[6])
	// The server is still alive after all the bad frames.
	mustNoError(t, runSession(t, srv, initLine(5), rpcLine(6, "ping", map[string]any{}))[1])
}

func TestOversizedRequestLineDoesNotTerminateServer(t *testing.T) {
	srv := NewServerWithOptions(ServerOptions{
		Paths:          config.Paths{DataDir: t.TempDir()},
		MaxRequestLine: 256,
	})
	long := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"` + strings.Repeat("x", 400) + `"}}`
	resps := runSession(t, srv, long, initLine(2), rpcLine(3, "ping", map[string]any{}))
	if len(resps) != 3 {
		t.Fatalf("responses = %d, want 3: %+v", len(resps), resps)
	}
	wantError(t, resps[0], codeInvalidRequest)
	if string(resps[0].ID) != "null" {
		t.Errorf("oversize error id = %s, want null", resps[0].ID)
	}
	mustNoError(t, resps[1])
	mustNoError(t, resps[2])
}

func TestNotificationShapedToolCallIsNotExecuted(t *testing.T) {
	srv := newTestServer(t)
	// A notification-shaped scouting_export must be ignored: the previous bug
	// executed the tool and discarded the result (a write primitive with no id).
	notification := `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"scouting_export","arguments":{"markdown":"![x](C:\\Windows\\win.ini)"}}}`
	resps := runSession(t, srv, notification, initLine(1), rpcLine(2, "ping", map[string]any{}))
	if len(resps) != 2 {
		t.Fatalf("notification must produce no response, got %d responses: %+v", len(resps), resps)
	}
	if _, err := os.Stat(filepath.Join(srv.scoutingRoot)); err == nil {
		t.Fatal("notification-shaped export must not create the export root")
	}
}

func TestMissingAndUnknownArgumentsAreInvalidParams(t *testing.T) {
	srv := newTestServer(t)
	resps := runSession(t, srv,
		initLine(1),
		callToolLine(2, "scouting_lint", map[string]any{}),
		callToolLine(3, "scouting_lint", map[string]any{"markdown": "  "}),
		callToolLine(4, "scouting_analyze", map[string]any{}),
		callToolLine(5, "scouting_inspect", map[string]any{"replayId": "abc"}),
		callToolLine(6, "scouting_inspect", map[string]any{"replayId": "abc", "round": 0}),
		callToolLine(7, "scouting_nope", map[string]any{}),
		callToolLine(8, "scouting_lint", map[string]any{"markdown": "x", "typo": true}),
		rpcLine(9, "tools/call", map[string]any{}),
	)
	if len(resps) != 9 {
		t.Fatalf("responses = %d, want 9", len(resps))
	}
	for i := 1; i < len(resps); i++ {
		wantError(t, resps[i], codeInvalidParams)
	}
}

func TestToolExecutionErrorsUseIsErrorResults(t *testing.T) {
	srv := newTestServer(t)
	resps := runSession(t, srv,
		initLine(1),
		callToolLine(2, "scouting_analyze", map[string]any{"replayId": "no-such-replay"}),
	)
	if len(resps) != 2 {
		t.Fatalf("responses = %d, want 2", len(resps))
	}
	text, isError := toolResult(t, resps[1])
	if !isError {
		t.Fatalf("tool runtime error must set isError: %s", text)
	}
	if !strings.Contains(text, "no-such-replay") {
		t.Errorf("error text does not name the replay: %s", text)
	}
}

func TestLintReplayLoadErrorIsExplicit(t *testing.T) {
	srv := newTestServer(t)
	resps := runSession(t, srv,
		initLine(1),
		callToolLine(2, "scouting_lint", map[string]any{"markdown": "# ok", "replayId": "missing-replay"}),
	)
	text, isError := toolResult(t, resps[1])
	if !isError || !strings.Contains(text, "cannot load replay") {
		t.Fatalf("lint with a bad replayId must be an explicit error, got isError=%v text=%s", isError, text)
	}
}

func TestLintToolJapaneseAndSimplified(t *testing.T) {
	srv := newTestServer(t)
	japanese := "# Report\n\nR1 は会議で実践。来場者は拠点へ。機材と番号を確認。\n"
	simplified := "# Report\n\n我们在这边用烟雾闪光胜了。\n"
	resps := runSession(t, srv,
		initLine(1),
		callToolLine(2, "scouting_lint", map[string]any{"markdown": japanese}),
		callToolLine(3, "scouting_lint", map[string]any{"markdown": simplified}),
	)
	text, isError := toolResult(t, resps[1])
	if isError {
		t.Fatalf("Japanese lint failed: %s", text)
	}
	if !strings.Contains(text, `"count": 0`) {
		t.Errorf("ordinary Japanese must lint clean: %s", text)
	}
	text, isError = toolResult(t, resps[2])
	if isError {
		t.Fatalf("simplified lint errored: %s", text)
	}
	if strings.Contains(text, `"count": 0`) || !strings.Contains(text, "CHINESE_LEAK") {
		t.Errorf("simplified Chinese must be flagged: %s", text)
	}
}

func TestAnalyzeInspectAndRenderTools(t *testing.T) {
	srv := newTestServer(t)
	replayID := importFixture(t, srv)
	resps := runSession(t, srv,
		initLine(1),
		callToolLine(2, "scouting_analyze", map[string]any{"replayId": replayID}),
		callToolLine(3, "scouting_analyze", map[string]any{"replayId": replayID, "maxChars": 1000}),
		callToolLine(4, "scouting_inspect", map[string]any{"replayId": replayID, "round": 1, "fromSec": 0, "toSec": 20}),
		callToolLine(5, "scouting_inspect", map[string]any{"replayId": replayID, "round": 1, "fromSec": 0, "toSec": 400}),
		callToolLine(6, "scouting_inspect", map[string]any{"replayId": replayID, "round": 99}),
		callToolLine(7, "scouting_render", map[string]any{"replayId": replayID, "round": 1}),
	)
	if len(resps) != 7 {
		t.Fatalf("responses = %d, want 7", len(resps))
	}
	text, isError := toolResult(t, resps[1])
	if isError || !strings.Contains(text, `"coreRoutines"`) || !strings.Contains(text, `"teams"`) {
		t.Fatalf("analyze result unexpected: isError=%v %s", isError, text)
	}
	text, isError = toolResult(t, resps[2])
	if isError || !strings.Contains(text, `"truncated": true`) {
		t.Fatalf("small maxChars must truncate: isError=%v %s", isError, text)
	}
	text, isError = toolResult(t, resps[3])
	if isError || !strings.Contains(text, `"sampleFrame"`) || !strings.Contains(text, `"roundPhase"`) {
		t.Fatalf("inspect result unexpected: isError=%v %s", isError, text)
	}
	wantError(t, resps[4], codeInvalidParams)
	text, isError = toolResult(t, resps[5])
	if !isError || !strings.Contains(text, "out of range") {
		t.Fatalf("out-of-range round must be an isError tool result: isError=%v %s", isError, text)
	}
	text, isError = toolResult(t, resps[6])
	if !isError || !strings.Contains(text, "position data") {
		t.Fatalf("render without movement data must be an explicit error: isError=%v %s", isError, text)
	}
}

func TestPlaybookAndSchemaTools(t *testing.T) {
	srv := newTestServer(t)
	replayID := importFixture(t, srv)
	valid := `{"schemaVersion":"1","title":"T","patterns":[{"side":"DEF","name":"P","rounds":[1],"wins":1,"losses":0,"description":"d"}]}`
	missingVersion := `{"title":"T","patterns":[{"side":"DEF","name":"P","rounds":[1],"wins":1,"losses":0,"description":"d"}]}`
	outOfRange := `{"schemaVersion":"1","title":"T","patterns":[{"side":"DEF","name":"P","rounds":[5],"wins":1,"losses":0,"description":"d"}]}`
	resps := runSession(t, srv,
		initLine(1),
		callToolLine(2, "scouting_get_playbook", map[string]any{}),
		callToolLine(3, "scouting_validate_playbook", map[string]any{"playbookJson": valid}),
		callToolLine(4, "scouting_validate_playbook", map[string]any{"playbookJson": missingVersion}),
		callToolLine(5, "scouting_validate_playbook", map[string]any{"playbookJson": outOfRange, "replayId": replayID}),
		callToolLine(6, "scouting_validate_playbook", map[string]any{"playbookJson": valid, "replayId": "no-such"}),
	)
	text, isError := toolResult(t, resps[1])
	if isError || !strings.Contains(text, `"$id"`) || !strings.Contains(text, `"schemaVersion"`) {
		t.Fatalf("get_playbook unexpected: isError=%v %s", isError, text)
	}
	text, isError = toolResult(t, resps[2])
	if isError || !strings.Contains(text, `"valid": true`) || !strings.Contains(text, "### ● P") {
		t.Fatalf("valid playbook unexpected: isError=%v %s", isError, text)
	}
	if _, isError = toolResult(t, resps[3]); !isError {
		t.Fatal("strict validation must reject a missing schemaVersion")
	}
	if _, isError = toolResult(t, resps[4]); !isError {
		t.Fatal("round outside the replay must be rejected")
	}
	if _, isError = toolResult(t, resps[5]); !isError {
		t.Fatal("an unloadable replayId must be an explicit error")
	}
}

func TestExportToolSecurityAndSuccess(t *testing.T) {
	srv := newTestServer(t)
	resps := runSession(t, srv,
		initLine(1),
		callToolLine(2, "scouting_export", map[string]any{"markdown": `![secret](C:\Windows\win.ini)`}),
		callToolLine(3, "scouting_export", map[string]any{"markdown": "# ok"}),
		callToolLine(4, "scouting_export", map[string]any{"markdown": "# ok", "outDir": "../escape"}),
		callToolLine(5, "scouting_export", map[string]any{"markdown": "# ok", "outDir": "bad/name"}),
	)
	text, isError := toolResult(t, resps[1])
	if !isError {
		t.Fatalf("win.ini export must be refused: %s", text)
	}
	text, isError = toolResult(t, resps[2])
	if isError {
		t.Fatalf("plain text export failed: %s", text)
	}
	root := srv.scoutingRoot
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("resolve scouting root: %v", err)
	}
	var result struct {
		StandaloneMarkdown string `json:"standaloneMarkdown"`
		NotionZip          string `json:"notionZip"`
		OutDir             string `json:"outDir"`
		Root               string `json:"root"`
	}
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("decode export result: %v\n%s", err, text)
	}
	for _, path := range []string{result.StandaloneMarkdown, result.NotionZip} {
		if !strings.HasPrefix(path, canonicalRoot) {
			t.Fatalf("export path %q is outside root %q", path, canonicalRoot)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("exported file missing: %v", err)
		}
	}
	wantError(t, resps[3], codeInvalidParams)
	wantError(t, resps[4], codeInvalidParams)
}

func TestResources(t *testing.T) {
	srv := newTestServer(t)
	resps := runSession(t, srv,
		initLine(1),
		rpcLine(2, "resources/read", map[string]any{"uri": "vlreplay://replays"}),
		rpcLine(3, "resources/read", map[string]any{"uri": "vlreplay://schema/playbook"}),
		rpcLine(4, "resources/read", map[string]any{"uri": "vlreplay://examples/playbook"}),
		rpcLine(5, "resources/read", map[string]any{"uri": "vlreplay://templates/scouting-report"}),
		rpcLine(6, "resources/read", map[string]any{"uri": "vlreplay://nope"}),
		rpcLine(7, "resources/read", map[string]any{}),
	)
	resourceText := func(resp testResponse) string {
		t.Helper()
		mustNoError(t, resp)
		var result struct {
			Contents []struct {
				Text     string `json:"text"`
				MimeType string `json:"mimeType"`
			} `json:"contents"`
		}
		if err := json.Unmarshal(resp.Result, &result); err != nil || len(result.Contents) != 1 {
			t.Fatalf("decode resource contents %s: %v", resp.Result, err)
		}
		return result.Contents[0].Text
	}
	replays := resourceText(resps[1])
	if !strings.Contains(replays, `"total": 0`) || !strings.Contains(replays, `"items": []`) {
		t.Errorf("replays resource = %s", replays)
	}
	schema := resourceText(resps[2])
	var schemaDoc map[string]any
	if err := json.Unmarshal([]byte(schema), &schemaDoc); err != nil || schemaDoc["$id"] == "" {
		t.Errorf("schema resource invalid: %v", err)
	}
	example := resourceText(resps[3])
	if _, err := scouting.ValidatePlaybookWithOptions([]byte(example), scouting.PlaybookOptions{Strict: true}); err != nil {
		t.Errorf("example resource does not validate: %v", err)
	}
	template := resourceText(resps[4])
	for _, want := range []string{"scouting_export", "簡体字", "playbook"} {
		if !strings.Contains(template, want) {
			t.Errorf("template missing %q", want)
		}
	}
	wantError(t, resps[5], codeResourceNotFound)
	wantError(t, resps[6], codeInvalidParams)
}

func TestPromptsGetValidatesNameAndArguments(t *testing.T) {
	srv := newTestServer(t)
	playbook := `{"schemaVersion":"1","title":"T","patterns":[{"side":"DEF","name":"P","rounds":[1],"wins":1,"losses":0,"description":"d"}]}`
	resps := runSession(t, srv,
		initLine(1),
		rpcLine(2, "prompts/get", map[string]any{"name": "scouting_report", "arguments": map[string]any{"replayId": "abc123"}}),
		rpcLine(3, "prompts/get", map[string]any{"name": "scouting_report", "arguments": map[string]any{}}),
		rpcLine(4, "prompts/get", map[string]any{"name": "scouting_report", "arguments": map[string]any{"replayId": "../etc/passwd"}}),
		rpcLine(5, "prompts/get", map[string]any{"name": "scouting_report", "arguments": map[string]any{"replayId": "abc", "extra": "x"}}),
		rpcLine(6, "prompts/get", map[string]any{"name": "unknown_prompt"}),
		rpcLine(7, "prompts/get", map[string]any{"name": "playbook_review", "arguments": map[string]any{"playbookJson": playbook}}),
		rpcLine(8, "prompts/get", map[string]any{"name": "playbook_review", "arguments": map[string]any{"playbookJson": "{}"}}),
		rpcLine(9, "prompts/get", map[string]any{"name": "playbook_review", "arguments": map[string]any{"playbookJson": playbook, "replayId": "bad/id"}}),
	)
	promptText := func(resp testResponse) string {
		t.Helper()
		mustNoError(t, resp)
		var result struct {
			Messages []struct {
				Content struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(resp.Result, &result); err != nil || len(result.Messages) == 0 {
			t.Fatalf("decode prompt %s: %v", resp.Result, err)
		}
		return result.Messages[0].Content.Text
	}
	text := promptText(resps[1])
	if !strings.Contains(text, "abc123") || !strings.Contains(text, "scouting_analyze") {
		t.Errorf("scouting_report prompt does not use the argument: %s", text)
	}
	wantError(t, resps[2], codeInvalidParams)
	wantError(t, resps[3], codeInvalidParams)
	wantError(t, resps[4], codeInvalidParams)
	wantError(t, resps[5], codeInvalidParams)
	text = promptText(resps[6])
	if !strings.Contains(text, "scouting_validate_playbook") {
		t.Errorf("playbook_review prompt unexpected: %s", text)
	}
	wantError(t, resps[7], codeInvalidParams)
	wantError(t, resps[8], codeInvalidParams)
}

func TestPaginationHelpers(t *testing.T) {
	items := make([]library.ReplaySummary, 5)
	for i := range items {
		items[i] = library.ReplaySummary{ID: fmt.Sprintf("r%d", i)}
	}
	page, err := paginateReplays(items, 2, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.Total != 5 || page.NextCursor != "v1:2" {
		t.Fatalf("first page = %+v", page)
	}
	second, err := paginateReplays(items, 2, page.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 2 || second.Items[0].ID != "r2" || second.NextCursor != "v1:4" {
		t.Fatalf("second page = %+v", second)
	}
	last, err := paginateReplays(items, 2, second.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(last.Items) != 1 || last.NextCursor != "" {
		t.Fatalf("last page = %+v", last)
	}
	if _, err := paginateReplays(items, 2, "bogus"); err == nil {
		t.Fatal("invalid cursor must fail")
	}
	if page, err := paginateReplays(nil, 0, ""); err != nil || page.Items == nil || page.Total != 0 {
		t.Fatalf("empty library page = %+v err=%v", page, err)
	}
	if got := decodeCursorOrPanic(t, "v1:7"); got != 7 {
		t.Fatalf("decode cursor = %d", got)
	}
}

func decodeCursorOrPanic(t *testing.T, cursor string) int {
	t.Helper()
	offset, err := decodeCursor(cursor)
	if err != nil {
		t.Fatal(err)
	}
	return offset
}

func TestIDsAreEchoedAndNullIDIsNotificationShaped(t *testing.T) {
	srv := newTestServer(t)
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":"string-id","method":"ping"}`,
		`{"jsonrpc":"2.0","id":123,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":null,"method":"ping"}`,
		initLine(1),
	}, "\n") + "\n"
	resps := runSessionRaw(t, srv, input)
	// null-id ping is notification-shaped and produces no result of its own.
	if len(resps) != 3 {
		t.Fatalf("responses = %d, want 3: %+v", len(resps), resps)
	}
	if string(resps[0].ID) != `"string-id"` || string(resps[1].ID) != "123" {
		t.Fatalf("ids not echoed: %s / %s", resps[0].ID, resps[1].ID)
	}
}

func TestInitializeBadParamsIsInvalidParams(t *testing.T) {
	srv := newTestServer(t)
	resps := runSession(t, srv, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":[]}`)
	wantError(t, resps[0], codeInvalidParams)
}

func TestUnknownMethodAndResourceURI(t *testing.T) {
	srv := newTestServer(t)
	resps := runSession(t, srv,
		initLine(1),
		rpcLine(2, "nope/nope", map[string]any{}),
		rpcLine(3, "resources/read", map[string]any{"uri": "vlreplay://unknown"}),
	)
	wantError(t, resps[1], codeMethodNotFound)
	wantError(t, resps[2], codeResourceNotFound)
}
