package mcp

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/scouting"
)

// promptDefinitions returns the prompts/list payload with the arguments each
// prompt accepts.
func promptDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "scouting_report",
			"description": "Step-by-step workflow for generating a deterministic scouting report for one replay.",
			"arguments": []map[string]any{
				{"name": "replayId", "description": "Replay ID from scouting_list_replays.", "required": true},
			},
		},
		{
			"name":        "playbook_review",
			"description": "Validate a canonical playbook.json (schemaVersion 1) and review the rendered coach Markdown.",
			"arguments": []map[string]any{
				{"name": "playbookJson", "description": "The playbook.json document as a string.", "required": true},
				{"name": "replayId", "description": "Optional replay ID for round-range fact checks.", "required": false},
			},
		},
	}
}

// getPrompt implements prompts/get: it validates the requested name and
// arguments and returns a workflow message for that prompt. Unknown prompts and
// arguments are -32602 errors.
func (s *Server) getPrompt(rawParams json.RawMessage) (any, error) {
	var p struct {
		Name      string                     `json:"name"`
		Arguments map[string]json.RawMessage `json:"arguments"`
	}
	if len(strings.TrimSpace(string(rawParams))) == 0 {
		return nil, invalidParams("prompts/get requires a name")
	}
	if err := json.Unmarshal(rawParams, &p); err != nil {
		return nil, invalidParams("prompts/get params must be an object: %v", err)
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return nil, invalidParams("prompts/get requires a name")
	}
	switch name {
	case "scouting_report":
		return s.promptScoutingReport(p.Arguments)
	case "playbook_review":
		return s.promptPlaybookReview(p.Arguments)
	default:
		return nil, invalidParams("unknown prompt %q", name)
	}
}

func (s *Server) promptScoutingReport(args map[string]json.RawMessage) (any, error) {
	if err := rejectUnknownArguments(args, "replayId"); err != nil {
		return nil, err
	}
	replayID, err := requiredStringArgument(args, "replayId", true)
	if err != nil {
		return nil, err
	}
	if err := library.ValidateID(replayID); err != nil {
		return nil, invalidParams("invalid replayId: %v", err)
	}
	text := strings.Join([]string{
		fmt.Sprintf("Create a verified VALORANT scouting report for replay %q using the vlreplay MCP tools.", replayID),
		"",
		"1. scouting_analyze(replayId=" + fmt.Sprintf("%q", replayID) + ") for round summaries, both rosters (startTeam), Op buy-window usage and opening routines.",
		"2. scouting_inspect(replayId, round, fromSec, toSec) for every key pattern and swing round: confirm exact ability timing, kills and the spike state. Keep limit at 100 or lower.",
		"3. scouting_render(replayId, round, atSec) if a positional schematic helps. It returns an inline PNG (dots, slot numbers, team colours, spike). It is NOT a map render: no artwork, walls, callouts or icons.",
		"4. Write playbook.json with schemaVersion \"1\": title, targetTeam, mapName, summary, patterns[] (side DEF/ATK, name, rounds, wins, losses, description, counterCall). wins+losses must equal the number of rounds; rounds must exist in this replay. Resources: vlreplay://schema/playbook and vlreplay://examples/playbook.",
		"5. scouting_validate_playbook(playbookJson, replayId) and fix every validation error. Use its markdown as the report body.",
		"6. scouting_lint(markdown, replayId) and fix every issue until count is 0. A bad replayId is an error: it never silently skips the round/fact checks.",
		"7. scouting_export(markdown) writes report_standalone.md and report_notion.zip under the scouting root (<DataDir>/scouting). Local image links in the Markdown must be relative .png/.jpg/.jpeg/.webp files under that root; MCP clients cannot browse host paths, so report the returned paths for the human.",
		"",
		"Rules: Japanese report, no simplified-Chinese characters, no hedging phrases. Only write facts the tools returned. Do not claim map renders or multi-replay aggregation: the engine is single-replay and text-first.",
	}, "\n")
	return promptResult("Scouting report workflow", text), nil
}

func (s *Server) promptPlaybookReview(args map[string]json.RawMessage) (any, error) {
	if err := rejectUnknownArguments(args, "playbookJson", "replayId"); err != nil {
		return nil, err
	}
	playbookJSON, err := requiredStringArgument(args, "playbookJson", true)
	if err != nil {
		return nil, err
	}
	if _, err := scouting.ValidatePlaybookWithOptions([]byte(playbookJSON), scouting.PlaybookOptions{Strict: true}); err != nil {
		return nil, invalidParams("playbookJson is not a valid v1 playbook: %v", err)
	}
	replayID, err := requiredStringArgument(args, "replayId", false)
	if err != nil {
		return nil, err
	}
	if replayID != "" {
		if err := library.ValidateID(replayID); err != nil {
			return nil, invalidParams("invalid replayId: %v", err)
		}
	}
	var b strings.Builder
	b.WriteString("Review this canonical playbook (schemaVersion 1) with the vlreplay MCP tools.\n\n")
	b.WriteString("1. Call scouting_validate_playbook(playbookJson, ")
	if replayID != "" {
		fmt.Fprintf(&b, "replayId=%q", replayID)
	} else {
		b.WriteString("replayId=<optional replay for round checks>")
	}
	b.WriteString(") and fix structural errors: duplicate pattern names, wins+losses vs the listed rounds, out-of-range rounds, empty fields, image paths outside the scouting root.\n")
	b.WriteString("2. Review the rendered markdown for Japanese language purity (no simplified-Chinese characters), no hedging phrases, and no facts that contradict scouting_analyze/scouting_inspect.\n")
	b.WriteString("3. If a report is requested, run scouting_lint(markdown, replayId) until count is 0, then scouting_export(markdown).\n\n")
	b.WriteString("Useful resources: vlreplay://schema/playbook, vlreplay://examples/playbook, vlreplay://templates/scouting-report.")
	return promptResult("Playbook review workflow", b.String()), nil
}

func promptResult(description, text string) map[string]any {
	return map[string]any{
		"description": description,
		"messages": []map[string]any{
			{
				"role":    "user",
				"content": map[string]any{"type": "text", "text": text},
			},
		},
	}
}

// rejectUnknownArguments rejects argument names the prompt does not declare.
func rejectUnknownArguments(args map[string]json.RawMessage, allowed ...string) error {
	if len(args) == 0 {
		return nil
	}
	ok := make(map[string]bool, len(allowed))
	for _, name := range allowed {
		ok[name] = true
	}
	for name := range args {
		if !ok[name] {
			return invalidParams("unknown prompt argument %q", name)
		}
	}
	return nil
}

// requiredStringArgument reads a string argument and trims it. A non-string
// value is an invalid parameter even when the argument is optional.
func requiredStringArgument(args map[string]json.RawMessage, name string, required bool) (string, error) {
	raw, present := args[name]
	if !present || len(strings.TrimSpace(string(raw))) == 0 || strings.TrimSpace(string(raw)) == "null" {
		if required {
			return "", invalidParams("missing required argument %q", name)
		}
		return "", nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", invalidParams("argument %q must be a string", name)
	}
	value = strings.TrimSpace(value)
	if required && value == "" {
		return "", invalidParams("argument %q must not be empty", name)
	}
	return value, nil
}
