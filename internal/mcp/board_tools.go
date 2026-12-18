package mcp

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/sitne/vlreplay/internal/scouting"
	"github.com/sitne/vlreplay/internal/tactical"
)

const boardMaxWorldCoordCm = 1_000_000.0

// boardToolDefinitions returns MCP tool definitions for agent-bundle export
// and saved StratBoard validation. Phase 2 wires this into toolDefinitions() via
// append(defs, boardToolDefinitions()...).
func boardToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "scouting_export_agent_bundle",
			"description": "Export a versioned, agent-agnostic scouting bundle (manifest.json, per-round rNN/round_facts.json, and rNN/*.png board renders) confined inside the scouting root (<DataDir>/scouting) so external slide/report builders never guess coordinates.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"replayId"},
				"properties": map[string]any{
					"replayId": map[string]any{
						"type":        "string",
						"description": "Replay ID from scouting_list_replays.",
					},
					"rounds": map[string]any{
						"type":        "array",
						"description": "Optional 1-based round numbers to export. Omit to export all rounds.",
						"items":       map[string]any{"type": "integer", "minimum": 1},
					},
					"outDir": map[string]any{
						"type":        "string",
						"description": "Optional simple directory name inside the scouting root. Default: a unique agent-bundle-<timestamp> directory.",
					},
					"vodBaseUrl": map[string]any{
						"type":        "string",
						"description": "Optional http(s) VOD URL used to generate per-round timestamp links (?t=<sec>).",
					},
				},
			},
		},
		{
			"name":        "scouting_validate_board",
			"description": "Load and validate a saved StratBoard by ID from <DataDir>/stratboards, checking step structure, token kinds, finite world coordinates, radii, and team composition sanity.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"boardId"},
				"properties": map[string]any{
					"boardId": map[string]any{
						"type":        "string",
						"minLength":   1,
						"description": "Saved StratBoard ID (filename stem under <DataDir>/stratboards).",
					},
				},
			},
		},
	}
}

// callBoardTool dispatches board-pipeline MCP tools. Phase 2 wires this into
// callTool() as:
//
//	if res, ok, err := s.callBoardTool(p.Name, p.Arguments); ok {
//		return finalizeTool(res, err)
//	}
func (s *Server) callBoardTool(name string, raw json.RawMessage) (any, bool, error) {
	switch name {
	case "scouting_export_agent_bundle":
		res, err := s.toolExportAgentBundle(raw)
		return res, true, err
	case "scouting_validate_board":
		res, err := s.toolValidateBoard(raw)
		return res, true, err
	default:
		return nil, false, nil
	}
}

func (s *Server) toolExportAgentBundle(raw json.RawMessage) (any, error) {
	var args struct {
		ReplayID   string `json:"replayId"`
		Rounds     []int  `json:"rounds"`
		OutDir     string `json:"outDir"`
		VODBaseURL string `json:"vodBaseUrl"`
	}
	if err := decodeToolArguments(raw, &args); err != nil {
		return nil, err
	}
	if err := requireReplayID(args.ReplayID); err != nil {
		return nil, err
	}
	for _, r := range args.Rounds {
		if r < 1 {
			return nil, invalidParams("rounds must contain 1-based round numbers >= 1, got %d", r)
		}
	}
	root := strings.TrimSpace(s.scoutingRoot)
	if root == "" {
		return nil, fmt.Errorf("no scouting export root is configured (set a data directory)")
	}
	outName := strings.TrimSpace(args.OutDir)
	if outName == "" {
		outName = fmt.Sprintf("agent-bundle-%s-%s", time.Now().UTC().Format("20060102-150405"), randomSuffix(4))
	} else if err := validateSimpleOutDir(outName); err != nil {
		return nil, err
	}

	b, err := s.loadBundle(args.ReplayID)
	if err != nil {
		return nil, err
	}
	manifest, boardPNGs, err := scouting.BuildAgentBundleManifest(b, args.Rounds, args.VODBaseURL)
	if err != nil {
		return nil, err
	}
	targetDir := filepath.Join(root, outName)
	manifestPath, err := scouting.WriteAgentBundle(targetDir, manifest, boardPNGs)
	if err != nil {
		return nil, err
	}

	roundNumbers := make([]int, 0, len(manifest.Rounds))
	for _, rf := range manifest.Rounds {
		roundNumbers = append(roundNumbers, rf.RoundNumber)
	}
	return textJSONResult(map[string]any{
		"schemaVersion": manifest.SchemaVersion,
		"replayId":      manifest.ReplayID,
		"mapName":       manifest.MapName,
		"outDir":        filepath.Dir(manifestPath),
		"manifestPath":  manifestPath,
		"roundCount":    len(manifest.Rounds),
		"rounds":        roundNumbers,
		"boardPngCount": len(boardPNGs),
		"root":          root,
		"note":          "Bundle is confined to the scouting root. Open the files on this machine; MCP clients cannot browse host paths.",
	}, 0), nil
}

func (s *Server) toolValidateBoard(raw json.RawMessage) (any, error) {
	var args struct {
		BoardID string `json:"boardId"`
	}
	if err := decodeToolArguments(raw, &args); err != nil {
		return nil, err
	}
	boardID := strings.TrimSpace(args.BoardID)
	if boardID == "" {
		return nil, invalidParams("boardId is required")
	}
	if strings.ContainsAny(boardID, `/\..`) || strings.ContainsRune(boardID, 0) {
		return nil, invalidParams("invalid boardId %q", boardID)
	}
	if strings.TrimSpace(s.paths.DataDir) == "" {
		return nil, fmt.Errorf("no data directory is configured for strat boards")
	}

	store := tactical.NewBoardStore(s.paths.DataDir)
	board, err := store.Load(boardID)
	if err != nil {
		return nil, fmt.Errorf("load strat board %q: %w", boardID, err)
	}

	report := validateStratBoard(board)
	return textJSONResult(report, 0), nil
}

type boardValidationReport struct {
	Valid      bool     `json:"valid"`
	BoardID    string   `json:"boardId"`
	Title      string   `json:"title"`
	MapKey     string   `json:"mapKey"`
	MapName    string   `json:"mapName"`
	Side       string   `json:"side"`
	StepCount  int      `json:"stepCount"`
	TokenCount int      `json:"tokenCount"`
	Errors     []string `json:"errors"`
	Warnings   []string `json:"warnings"`
}

func validateStratBoard(b *tactical.StratBoard) boardValidationReport {
	rep := boardValidationReport{
		Errors:   []string{},
		Warnings: []string{},
	}
	if b == nil {
		rep.Errors = append(rep.Errors, "strat board is nil")
		return rep
	}
	rep.BoardID = b.ID
	rep.Title = b.Title
	rep.MapKey = b.MapKey
	rep.MapName = b.MapName
	rep.Side = b.Side
	rep.StepCount = len(b.Steps)

	if strings.TrimSpace(b.Title) == "" {
		rep.Errors = append(rep.Errors, "board title is empty")
	}
	if strings.TrimSpace(b.MapKey) == "" && strings.TrimSpace(b.MapName) == "" {
		rep.Errors = append(rep.Errors, "board mapKey and mapName are both empty")
	}
	if len(b.Steps) == 0 {
		rep.Errors = append(rep.Errors, "board has no steps")
	}

	seenSteps := make(map[string]bool, len(b.Steps))
	for i, step := range b.Steps {
		stepLabel := fmt.Sprintf("step[%d]", i)
		if strings.TrimSpace(step.ID) == "" {
			rep.Errors = append(rep.Errors, stepLabel+": missing step id")
		} else if seenSteps[step.ID] {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: duplicate step id %q", stepLabel, step.ID))
		} else {
			seenSteps[step.ID] = true
		}
		if strings.TrimSpace(step.Name) == "" {
			rep.Warnings = append(rep.Warnings, stepLabel+": step name is empty")
		}

		seenTokens := make(map[string]bool, len(step.Tokens))
		teamAgents := make(map[string]int)
		seenTeamAgent := make(map[string]bool)

		for j, tok := range step.Tokens {
			rep.TokenCount++
			tokLabel := fmt.Sprintf("%s.token[%d]", stepLabel, j)
			if strings.TrimSpace(tok.ID) == "" {
				rep.Errors = append(rep.Errors, tokLabel+": missing token id")
			} else if seenTokens[tok.ID] {
				rep.Errors = append(rep.Errors, fmt.Sprintf("%s: duplicate token id %q", tokLabel, tok.ID))
			} else {
				seenTokens[tok.ID] = true
			}
			if !isValidBoardTokenKind(tok.Kind) {
				rep.Errors = append(rep.Errors, fmt.Sprintf("%s: unsupported token kind %q", tokLabel, tok.Kind))
			}
			if !isValidBoardCoord(tok.X) || !isValidBoardCoord(tok.Y) {
				rep.Errors = append(rep.Errors, fmt.Sprintf("%s: invalid coordinates (%v, %v)", tokLabel, tok.X, tok.Y))
			}
			if tok.IsTwoPoint() {
				if !isValidBoardCoord(tok.EndX) || !isValidBoardCoord(tok.EndY) {
					rep.Errors = append(rep.Errors, fmt.Sprintf("%s: invalid end coordinates (%v, %v)", tokLabel, tok.EndX, tok.EndY))
				} else if tok.X == tok.EndX && tok.Y == tok.EndY {
					rep.Warnings = append(rep.Warnings, tokLabel+": two-point token has zero length")
				}
			}
			if (tok.Kind == tactical.TokenSmoke || tok.Kind == tactical.TokenMolly) && tok.RadiusCm <= 0 {
				rep.Errors = append(rep.Errors, fmt.Sprintf("%s: %s token requires positive radiusCm", tokLabel, tok.Kind))
			}
			if tok.Kind == tactical.TokenAgent {
				teamKey := strings.ToLower(strings.TrimSpace(tok.Team))
				teamAgents[teamKey]++
				agentKey := strings.ToLower(strings.TrimSpace(tok.AgentID))
				if agentKey == "" {
					agentKey = strings.ToLower(strings.TrimSpace(tok.Label))
				}
				if agentKey == "" {
					rep.Warnings = append(rep.Warnings, tokLabel+": agent token missing both agentId and label")
				} else {
					dupKey := teamKey + ":" + agentKey
					if seenTeamAgent[dupKey] {
						rep.Warnings = append(rep.Warnings, fmt.Sprintf("%s: duplicate agent %q on team %q", tokLabel, agentKey, teamKey))
					}
					seenTeamAgent[dupKey] = true
				}
			}
		}
		for team, count := range teamAgents {
			if count > 5 {
				rep.Warnings = append(rep.Warnings, fmt.Sprintf("%s: team %q has %d agent tokens (expected <= 5)", stepLabel, team, count))
			}
		}
	}

	rep.Valid = len(rep.Errors) == 0
	return rep
}

func isValidBoardTokenKind(kind string) bool {
	switch kind {
	case tactical.TokenAgent, tactical.TokenSmoke, tactical.TokenMolly,
		tactical.TokenFlash, tactical.TokenSpike, tactical.TokenWall,
		tactical.TokenCone, tactical.TokenAbility:
		return true
	default:
		return false
	}
}

func isValidBoardCoord(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= boardMaxWorldCoordCm
}
