package mcp

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/scouting"
)

const (
	defaultReplayListLimit = 50
	maxReplayListLimit     = 200
	defaultInspectLimit    = 100
	maxInspectLimit        = 1000
	defaultAnalyzeMaxChars = 128 * 1024
	maxAnalyzeMaxChars     = 1024 * 1024
)

// toolDefinitions returns the tools/list payload. Schemas are honest about the
// engine's scope: analysis is single-replay, rendering is schematic, and
// export is confined to the scouting root.
func toolDefinitions() []map[string]any {
	defs := []map[string]any{
		{
			"name":        "scouting_list_replays",
			"description": "List replays in the local vlreplay library. Paged: pass limit (default 50, maximum 200) and the nextCursor from the previous page.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": maxReplayListLimit},
					"cursor": map[string]any{"type": "string", "description": "Opaque nextCursor from a previous scouting_list_replays result."},
				},
			},
		},
		{
			"name":        "scouting_analyze",
			"description": "Compute deterministic scouting analysis for ONE replay. Both rosters are separated by their round-1 side (startTeam); opening routines exclude non-agent pickups such as Ult Orbs. No multi-replay aggregation, map callouts or compositions.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"replayId"},
				"properties": map[string]any{
					"replayId": map[string]any{"type": "string"},
					"maxChars": map[string]any{
						"type": "integer", "minimum": 1000, "maximum": maxAnalyzeMaxChars,
						"description": "Truncate the JSON text above this many characters (default 131072). The result then reports truncated=true.",
					},
				},
			},
		},
		{
			"name":        "scouting_inspect",
			"description": "Inspect one round and time window (seconds after the buy phase ends). Kills/abilities are round-scoped and limited; the sample frame is a compact projection (phase, clock, score, spike, players), not the full replay state.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"replayId", "round"},
				"properties": map[string]any{
					"replayId":           map[string]any{"type": "string"},
					"round":              map[string]any{"type": "integer", "minimum": 1},
					"fromSec":            map[string]any{"type": "number", "minimum": -60, "maximum": 600},
					"toSec":              map[string]any{"type": "number", "minimum": -60, "maximum": 600},
					"limit":              map[string]any{"type": "integer", "minimum": 0, "maximum": maxInspectLimit, "description": "Maximum kills and abilities each (default 100, 0 means default)."},
					"includeSampleFrame": map[string]any{"type": "boolean", "description": "Include the compact frame snapshot (default true)."},
				},
			},
		},
		{
			"name":        "scouting_lint",
			"description": "Lint scouting-report Markdown: curated simplified-Chinese leaks (ordinary Japanese kanji are not flagged), banned hedge phrases, out-of-range rounds, heading backticks, unsafe/duplicate images, and (when replayId is given) agents that did not play in the replay. A bad replayId is an error, not a silent skip.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"markdown"},
				"properties": map[string]any{
					"markdown": map[string]any{"type": "string", "minLength": 1},
					"replayId": map[string]any{"type": "string", "description": "Optional replay for round bounds and agent fact checks; it must load or the tool returns isError."},
				},
			},
		},
		{
			"name":        "scouting_validate_playbook",
			"description": "Validate a versioned canonical playbook.json (schemaVersion \"1\") and render it to coach Markdown. Checks schema, duplicate patterns, wins+losses vs listed rounds, round range against replayId when given, empty fields, and image path containment.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"playbookJson"},
				"properties": map[string]any{
					"playbookJson": map[string]any{"type": "string", "minLength": 2},
					"replayId":     map[string]any{"type": "string", "description": "Optional replay for round-range fact checks."},
				},
			},
		},
		{
			"name":        "scouting_get_playbook",
			"description": "Return the current playbook JSON Schema (v1) and a valid example document.",
			"inputSchema": map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{}},
		},
		{
			"name":        "scouting_export",
			"description": "Export Markdown to report_standalone.md (Base64 images) and report_notion.zip. Reads and writes only inside the scouting root (<DataDir>/scouting). Local images must be relative .png/.jpg/.jpeg/.webp files under the root, at most 16 MiB each; existing outputs are not overwritten.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"markdown"},
				"properties": map[string]any{
					"markdown": map[string]any{"type": "string", "minLength": 1},
					"baseDir":  map[string]any{"type": "string", "description": "Optional relative directory inside the scouting root that image references resolve from."},
					"outDir":   map[string]any{"type": "string", "description": "Optional simple directory name inside the scouting root. Default: a unique export-<timestamp> directory."},
				},
			},
		},
		{
			"name":        "scouting_render",
			"description": "Render a MINIMAL schematic PNG of player positions for one round (top-down dots with slot numbers, team colours and the spike). No map artwork, walls, callouts, formations or agent/weapon icons are drawn.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"replayId", "round"},
				"properties": map[string]any{
					"replayId": map[string]any{"type": "string"},
					"round":    map[string]any{"type": "integer", "minimum": 1},
					"atSec":    map[string]any{"type": "number", "minimum": -60, "maximum": 600, "description": "Seconds after the buy phase ends (default 0)."},
				},
			},
		},
	}
	return append(defs, boardToolDefinitions()...)
}

// textContentResult wraps text as an MCP CallToolResult.
func textContentResult(text string) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
	}
}

// toolErrorResult is an MCP tool execution error (isError:true), not a
// JSON-RPC protocol error.
func toolErrorResult(err error) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": "error: " + err.Error()}},
		"isError": true,
	}
}

// textJSONResult marshals v and caps the text. When the cap is exceeded the
// result stays valid JSON but carries truncated=true and a prefix of the
// original document.
func textJSONResult(v any, maxChars int) map[string]any {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return toolErrorResult(fmt.Errorf("encode tool result: %w", err))
	}
	if maxChars > 0 && len(raw) > maxChars {
		cut := maxChars
		for cut > 0 && !utf8.RuneStart(raw[cut]) {
			cut--
		}
		capped := map[string]any{
			"truncated":  true,
			"totalChars": len(raw),
			"text":       string(raw[:cut]),
		}
		cappedRaw, err := json.MarshalIndent(capped, "", "  ")
		if err != nil {
			return toolErrorResult(fmt.Errorf("encode capped tool result: %w", err))
		}
		return textContentResult(string(cappedRaw))
	}
	return textContentResult(string(raw))
}

// decodeToolArguments decodes a tool's arguments strictly: unknown keys are
// rejected so a typo in a model's call is visible instead of silently ignored.
func decodeToolArguments(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		trimmed = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return invalidParams("invalid arguments: %v", err)
	}
	return nil
}

// finalizeTool converts a tool error into either a -32602 params error or an
// isError tool result. Runtime failures must not look like protocol failures.
func finalizeTool(res any, err error) (any, error) {
	if err == nil {
		return res, nil
	}
	var bp *badParamsError
	if errors.As(err, &bp) {
		return nil, err
	}
	return toolErrorResult(err), nil
}

func (s *Server) callTool(rawParams json.RawMessage) (any, error) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	trimmed := bytes.TrimSpace(rawParams)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, invalidParams("tools/call requires a name")
	}
	if err := json.Unmarshal(trimmed, &p); err != nil {
		return nil, invalidParams("tools/call params must be an object: %v", err)
	}
	if strings.TrimSpace(p.Name) == "" {
		return nil, invalidParams("tools/call requires a tool name")
	}
	switch p.Name {
	case "scouting_list_replays":
		res, err := s.toolListReplays(p.Arguments)
		return finalizeTool(res, err)
	case "scouting_analyze":
		res, err := s.toolAnalyze(p.Arguments)
		return finalizeTool(res, err)
	case "scouting_inspect":
		res, err := s.toolInspect(p.Arguments)
		return finalizeTool(res, err)
	case "scouting_lint":
		res, err := s.toolLint(p.Arguments)
		return finalizeTool(res, err)
	case "scouting_validate_playbook":
		res, err := s.toolValidatePlaybook(p.Arguments)
		return finalizeTool(res, err)
	case "scouting_get_playbook":
		return s.toolGetPlaybook(p.Arguments)
	case "scouting_export":
		res, err := s.toolExport(p.Arguments)
		return finalizeTool(res, err)
	case "scouting_render":
		res, err := s.toolRender(p.Arguments)
		return finalizeTool(res, err)
	default:
		if res, handled, err := s.callBoardTool(p.Name, p.Arguments); handled {
			return finalizeTool(res, err)
		}
		return nil, invalidParams("unknown tool %q", p.Name)
	}
}

func (s *Server) toolListReplays(raw json.RawMessage) (any, error) {
	var args struct {
		Limit  int    `json:"limit"`
		Cursor string `json:"cursor"`
	}
	if err := decodeToolArguments(raw, &args); err != nil {
		return nil, err
	}
	if args.Limit < 0 || args.Limit > maxReplayListLimit {
		return nil, invalidParams("limit must be between 1 and %d", maxReplayListLimit)
	}
	items, err := s.lib.ListReplays()
	if err != nil {
		return nil, fmt.Errorf("list replays: %w", err)
	}
	page, err := paginateReplays(items, args.Limit, args.Cursor)
	if err != nil {
		return nil, err
	}
	return textJSONResult(page, 0), nil
}

// replayListPage is the bounded replay listing returned by the tool and the
// resource.
type replayListPage struct {
	Items      []library.ReplaySummary `json:"items"`
	Total      int                     `json:"total"`
	NextCursor string                  `json:"nextCursor,omitempty"`
}

func paginateReplays(items []library.ReplaySummary, limit int, cursor string) (*replayListPage, error) {
	if limit <= 0 {
		limit = defaultReplayListLimit
	}
	if limit > maxReplayListLimit {
		limit = maxReplayListLimit
	}
	offset := 0
	if cursor != "" {
		parsed, err := decodeCursor(cursor)
		if err != nil {
			return nil, invalidParams("invalid cursor: %v", err)
		}
		offset = parsed
	}
	total := len(items)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := &replayListPage{
		Items: make([]library.ReplaySummary, 0, end-offset),
		Total: total,
	}
	page.Items = append(page.Items, items[offset:end]...)
	if end < total {
		page.NextCursor = encodeCursor(end)
	}
	return page, nil
}

func encodeCursor(offset int) string { return "v1:" + strconv.Itoa(offset) }

func decodeCursor(cursor string) (int, error) {
	const prefix = "v1:"
	if !strings.HasPrefix(cursor, prefix) {
		return 0, fmt.Errorf("unrecognized cursor %q", cursor)
	}
	offset, err := strconv.Atoi(strings.TrimPrefix(cursor, prefix))
	if err != nil || offset < 0 {
		return 0, fmt.Errorf("malformed cursor %q", cursor)
	}
	return offset, nil
}

func requireReplayID(id string) error {
	if strings.TrimSpace(id) == "" {
		return invalidParams("replayId is required")
	}
	if err := library.ValidateID(id); err != nil {
		return invalidParams("invalid replayId: %v", err)
	}
	return nil
}

func (s *Server) toolAnalyze(raw json.RawMessage) (any, error) {
	var args struct {
		ReplayID string `json:"replayId"`
		MaxChars int    `json:"maxChars"`
	}
	if err := decodeToolArguments(raw, &args); err != nil {
		return nil, err
	}
	if err := requireReplayID(args.ReplayID); err != nil {
		return nil, err
	}
	if args.MaxChars != 0 && (args.MaxChars < 1000 || args.MaxChars > maxAnalyzeMaxChars) {
		return nil, invalidParams("maxChars must be between 1000 and %d", maxAnalyzeMaxChars)
	}
	b, err := s.loadBundle(args.ReplayID)
	if err != nil {
		return nil, err
	}
	analysis := scouting.Analyze(b)
	maxChars := args.MaxChars
	if maxChars == 0 {
		maxChars = defaultAnalyzeMaxChars
	}
	return textJSONResult(analysis, maxChars), nil
}

func (s *Server) toolInspect(raw json.RawMessage) (any, error) {
	var args struct {
		ReplayID           string  `json:"replayId"`
		Round              int     `json:"round"`
		FromSec            float64 `json:"fromSec"`
		ToSec              float64 `json:"toSec"`
		Limit              int     `json:"limit"`
		IncludeSampleFrame *bool   `json:"includeSampleFrame"`
	}
	if err := decodeToolArguments(raw, &args); err != nil {
		return nil, err
	}
	if err := requireReplayID(args.ReplayID); err != nil {
		return nil, err
	}
	if args.Round < 1 {
		return nil, invalidParams("round must be 1 or greater")
	}
	if args.FromSec < -60 || args.FromSec > 600 || args.ToSec < -60 || args.ToSec > 600 {
		return nil, invalidParams("fromSec/toSec must be between -60 and 600")
	}
	if args.ToSec != 0 && args.ToSec <= args.FromSec {
		return nil, invalidParams("toSec must be greater than fromSec")
	}
	if args.ToSec-args.FromSec > scouting.MaxInspectWindowSec {
		return nil, invalidParams("inspect window must be at most %.0fs", scouting.MaxInspectWindowSec)
	}
	limit := args.Limit
	if limit == 0 {
		limit = defaultInspectLimit
	}
	if limit < 0 || limit > maxInspectLimit {
		return nil, invalidParams("limit must be between 1 and %d", maxInspectLimit)
	}
	includeFrame := true
	if args.IncludeSampleFrame != nil {
		includeFrame = *args.IncludeSampleFrame
	}
	b, err := s.loadBundle(args.ReplayID)
	if err != nil {
		return nil, err
	}
	res, err := scouting.InspectRoundWithOptions(b, args.Round, scouting.InspectOptions{
		FromSec:            args.FromSec,
		ToSec:              args.ToSec,
		Limit:              limit,
		IncludeSampleFrame: includeFrame,
	})
	if err != nil {
		return nil, err
	}
	return textJSONResult(res, 0), nil
}

func (s *Server) toolLint(raw json.RawMessage) (any, error) {
	var args struct {
		Markdown string `json:"markdown"`
		ReplayID string `json:"replayId"`
	}
	if err := decodeToolArguments(raw, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Markdown) == "" {
		return nil, invalidParams("markdown is required")
	}
	var analysis *scouting.Analysis
	if strings.TrimSpace(args.ReplayID) != "" {
		if err := requireReplayID(args.ReplayID); err != nil {
			return nil, err
		}
		b, err := s.loadBundle(args.ReplayID)
		if err != nil {
			return nil, fmt.Errorf("cannot load replay %q for round/fact checks: %w", args.ReplayID, err)
		}
		analysis = scouting.Analyze(b)
	}
	issues := scouting.LintReportWithOptions(args.Markdown, scouting.LintOptions{
		Analysis:    analysis,
		Root:        s.scoutingRoot,
		KnownAgents: s.knownAgentNames(),
	})
	res := map[string]any{
		"count":           len(issues),
		"issues":          issues,
		"analysisApplied": analysis != nil,
	}
	if args.ReplayID != "" {
		res["replayId"] = args.ReplayID
	} else {
		res["warning"] = "no replayId: round-range and agent fact checks were skipped"
	}
	return textJSONResult(res, 0), nil
}

func (s *Server) toolValidatePlaybook(raw json.RawMessage) (any, error) {
	var args struct {
		PlaybookJSON string `json:"playbookJson"`
		ReplayID     string `json:"replayId"`
	}
	if err := decodeToolArguments(raw, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.PlaybookJSON) == "" {
		return nil, invalidParams("playbookJson is required")
	}
	var analysis *scouting.Analysis
	if strings.TrimSpace(args.ReplayID) != "" {
		if err := requireReplayID(args.ReplayID); err != nil {
			return nil, err
		}
		b, err := s.loadBundle(args.ReplayID)
		if err != nil {
			return nil, fmt.Errorf("cannot load replay %q for round checks: %w", args.ReplayID, err)
		}
		analysis = scouting.Analyze(b)
	}
	pb, err := scouting.ValidatePlaybookWithOptions([]byte(args.PlaybookJSON), scouting.PlaybookOptions{
		Strict:   true,
		Analysis: analysis,
		Root:     s.scoutingRoot,
	})
	if err != nil {
		return nil, err
	}
	res := map[string]any{
		"valid":         true,
		"schemaVersion": pb.SchemaVersion,
		"patternCount":  len(pb.Patterns),
		"markdown":      scouting.RenderPlaybookMarkdown(pb),
	}
	return textJSONResult(res, 0), nil
}

func (s *Server) toolGetPlaybook(raw json.RawMessage) (any, error) {
	var args struct{}
	if err := decodeToolArguments(raw, &args); err != nil {
		return nil, err
	}
	res := map[string]any{
		"schemaVersion": scouting.PlaybookSchemaVersion,
		"schema":        json.RawMessage(scouting.PlaybookJSONSchema),
		"example":       json.RawMessage(scouting.PlaybookExampleJSON),
		"howTo":         "Write playbook.json from the analysis, validate with scouting_validate_playbook (pass replayId for round checks), then lint the rendered markdown and export it.",
	}
	return textJSONResult(res, 0), nil
}

func (s *Server) toolExport(raw json.RawMessage) (any, error) {
	var args struct {
		Markdown string `json:"markdown"`
		BaseDir  string `json:"baseDir"`
		OutDir   string `json:"outDir"`
	}
	if err := decodeToolArguments(raw, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Markdown) == "" {
		return nil, invalidParams("markdown is required")
	}
	if len(args.Markdown) > scouting.MaxExportMarkdownBytes {
		return nil, invalidParams("markdown is larger than %d bytes", scouting.MaxExportMarkdownBytes)
	}
	root := s.scoutingRoot
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("no scouting export root is configured (set a data directory)")
	}
	if args.BaseDir != "" {
		if err := validateRelativeDirArg("baseDir", args.BaseDir); err != nil {
			return nil, err
		}
	}
	outDir := strings.TrimSpace(args.OutDir)
	if outDir == "" {
		outDir = fmt.Sprintf("export-%s-%s", time.Now().UTC().Format("20060102-150405"), randomSuffix(4))
	} else if err := validateSimpleOutDir(outDir); err != nil {
		return nil, err
	}
	res, err := scouting.ExportBundleWithOptions(scouting.ExportOptions{
		Markdown: args.Markdown,
		Root:     root,
		BaseDir:  args.BaseDir,
		OutDir:   outDir,
	})
	if err != nil {
		return nil, err
	}
	return textJSONResult(map[string]any{
		"standaloneMarkdown": res.StandaloneMarkdown,
		"notionZip":          res.NotionZip,
		"outDir":             res.OutDir,
		"embeddedImages":     res.EmbeddedImages,
		"imageFiles":         res.ImageFiles,
		"root":               root,
		"note":               "Export is confined to the scouting root. Open the files on this machine; MCP clients cannot browse host paths.",
	}, 0), nil
}

// validateRelativeDirArg rejects absolute or traversing relative directory
// arguments. The export engine enforces containment too; this is the early,
// clearer error.
func validateRelativeDirArg(field, value string) error {
	value = strings.TrimSpace(value)
	if filepath.IsAbs(value) || filepath.VolumeName(value) != "" {
		return invalidParams("%s must be relative to the scouting root", field)
	}
	parts := strings.Split(strings.ReplaceAll(value, "\\", "/"), "/")
	if len(parts) == 0 || len(parts) > 3 {
		return invalidParams("%s must be 1-3 relative path segments", field)
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return invalidParams("%s contains an empty or traversing segment", field)
		}
	}
	return nil
}

// validateSimpleOutDir requires a single safe directory name.
func validateSimpleOutDir(value string) error {
	if len(value) > 64 {
		return invalidParams("outDir must be at most 64 characters")
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
		default:
			return invalidParams("outDir may only contain letters, digits, '.', '-' and '_'")
		}
	}
	if value == "." || value == ".." || strings.HasPrefix(value, ".") {
		return invalidParams("outDir must be a plain directory name")
	}
	return nil
}

func randomSuffix(n int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "x"
	}
	for i := range buf {
		buf[i] = alphabet[int(buf[i])%len(alphabet)]
	}
	return string(buf)
}

func (s *Server) toolRender(raw json.RawMessage) (any, error) {
	var args struct {
		ReplayID string  `json:"replayId"`
		Round    int     `json:"round"`
		AtSec    float64 `json:"atSec"`
	}
	if err := decodeToolArguments(raw, &args); err != nil {
		return nil, err
	}
	if err := requireReplayID(args.ReplayID); err != nil {
		return nil, err
	}
	if args.Round < 1 {
		return nil, invalidParams("round must be 1 or greater")
	}
	if args.AtSec < -60 || args.AtSec > 600 {
		return nil, invalidParams("atSec must be between -60 and 600")
	}
	b, err := s.loadBundle(args.ReplayID)
	if err != nil {
		return nil, err
	}
	diagram, err := scouting.RenderRoundDiagram(b, args.Round, args.AtSec)
	if err != nil {
		return nil, err
	}
	meta := map[string]any{
		"replayId":    diagram.ReplayID,
		"roundNumber": diagram.RoundNumber,
		"atSec":       diagram.AtSec,
		"tMs":         diagram.TMs,
		"width":       diagram.Width,
		"height":      diagram.Height,
		"points":      diagram.Points,
		"spike":       diagram.Spike,
		"note":        diagram.Note,
	}
	metaRaw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode render metadata: %w", err)
	}
	return map[string]any{
		"content": []map[string]any{
			{
				"type":     "image",
				"data":     base64.StdEncoding.EncodeToString(diagram.PNG),
				"mimeType": "image/png",
			},
			{"type": "text", "text": string(metaRaw)},
		},
	}, nil
}

// loadBundle loads a replay and points VLRR bundles at their movement
// binaries, so pose-based tools (inspect sample frame, render) work.
func (s *Server) loadBundle(replayID string) (*replay.Bundle, error) {
	loaded, err := s.lib.LoadReplay(replayID)
	if err != nil {
		return nil, fmt.Errorf("replay %q: %w", replayID, err)
	}
	b, err := replay.Load(loaded, s.metadata())
	if err != nil {
		return nil, fmt.Errorf("replay %q: %w", replayID, err)
	}
	for _, dir := range s.movementDirs(replayID) {
		if info, statErr := os.Stat(filepath.Join(dir, "replay.json")); statErr == nil && !info.IsDir() {
			b.SetDir(dir)
			break
		}
	}
	return b, nil
}

func (s *Server) movementDirs(replayID string) []string {
	dirs := make([]string, 0, 2)
	if s.paths.DataDir != "" {
		dirs = append(dirs, filepath.Join(s.paths.DataDir, "replays", replayID, "bundle"))
	}
	if s.paths.VLRRReplaysDir != "" {
		dirs = append(dirs, filepath.Join(s.paths.VLRRReplaysDir, replayID, "bundle"))
	}
	return dirs
}

func (s *Server) metadata() *assets.Metadata {
	s.metaOnce.Do(func() {
		if meta, err := s.assets.GetMetadata(); err == nil {
			s.meta = meta
		}
	})
	return s.meta
}

// knownAgentNames returns the agent display names from the local asset
// metadata (best effort; empty without assets). Lint uses them only to flag
// agents that did not play in the analysed replay.
func (s *Server) knownAgentNames() []string {
	s.agentsOnce.Do(func() {
		meta := s.metadata()
		if meta == nil {
			return
		}
		names := make([]string, 0, len(meta.AgentsByUuid))
		for _, agent := range meta.AgentsByUuid {
			if name := strings.TrimSpace(agent.DisplayName); name != "" {
				names = append(names, name)
			}
		}
		s.knownAgents = names
	})
	return s.knownAgents
}
