package scouting

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// PlaybookSchemaVersion is the version of the canonical playbook.json contract
// this package validates and renders.
const PlaybookSchemaVersion = "1"

// Playbook is the structured canonical source of truth for scouting reports.
// schemaVersion must be "1" in strict (MCP) mode; legacy payloads without it
// are accepted by the CLI-compatible ValidatePlaybook and treated as v1.
type Playbook struct {
	SchemaVersion string            `json:"schemaVersion,omitempty"`
	Title         string            `json:"title"`
	TargetTeam    string            `json:"targetTeam,omitempty"`
	MapName       string            `json:"mapName,omitempty"`
	Summary       []string          `json:"summary,omitempty"`
	Patterns      []PlaybookPattern `json:"patterns"`
}

type PlaybookPattern struct {
	Side        string `json:"side"` // "DEF" or "ATK"
	Name        string `json:"name"`
	Rounds      []int  `json:"rounds"`
	Wins        int    `json:"wins"`
	Losses      int    `json:"losses"`
	Description string `json:"description"`
	CounterCall string `json:"counterCall,omitempty"`
	ImagePath   string `json:"imagePath,omitempty"`
}

// PlaybookOptions configures playbook validation.
type PlaybookOptions struct {
	// Strict requires schemaVersion "1" and rejects unknown fields.
	Strict bool
	// Analysis, when set, bounds pattern rounds to the analysed replay.
	Analysis *Analysis
	// Root, when set, confines and verifies local imagePath references.
	Root string
}

// PlaybookJSONSchema is the published JSON Schema (draft 2020-12) for a
// canonical v1 playbook. It is exposed as the vlreplay://schema/playbook MCP
// resource and by scouting_get_playbook.
const PlaybookJSONSchema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "$id": "https://vlreplay.dev/schemas/scouting-playbook-v1.json",
  "title": "vlreplay scouting playbook",
  "description": "Versioned canonical playbook for a VALORANT scouting report. Rounds must exist in the analysed replay, wins+losses must equal the number of rounds, pattern names must be unique, and imagePath must be a relative image path inside the allowed scouting root.",
  "type": "object",
  "additionalProperties": false,
  "required": ["schemaVersion", "title", "patterns"],
  "properties": {
    "schemaVersion": { "const": "1" },
    "title": { "type": "string", "minLength": 1, "maxLength": 120 },
    "targetTeam": { "type": "string", "maxLength": 80 },
    "mapName": { "type": "string", "maxLength": 80 },
    "summary": {
      "type": "array",
      "maxItems": 12,
      "items": { "type": "string", "minLength": 1, "maxLength": 400 }
    },
    "patterns": {
      "type": "array",
      "minItems": 1,
      "maxItems": 30,
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["side", "name", "rounds", "wins", "losses", "description"],
        "properties": {
          "side": { "enum": ["DEF", "ATK"] },
          "name": { "type": "string", "minLength": 1, "maxLength": 120 },
          "rounds": {
            "type": "array",
            "minItems": 1,
            "maxItems": 40,
            "items": { "type": "integer", "minimum": 1 }
          },
          "wins": { "type": "integer", "minimum": 0 },
          "losses": { "type": "integer", "minimum": 0 },
          "description": { "type": "string", "minLength": 1, "maxLength": 2000 },
          "counterCall": { "type": "string", "maxLength": 1000 },
          "imagePath": {
            "type": "string",
            "maxLength": 300,
            "description": "Relative path to a .png/.jpg/.jpeg/.webp image inside the scouting root; absolute paths and '..' are rejected."
          }
        }
      }
    }
  }
}`

// PlaybookExampleJSON is a valid v1 example published as the
// vlreplay://examples/playbook resource.
const PlaybookExampleJSON = `{
  "schemaVersion": "1",
  "title": "OZE Scouting Report (Lotus)",
  "targetTeam": "OZE",
  "mapName": "Lotus",
  "summary": ["Fade の Haunt が DEF の定番。Op は Chamber が購入。", "ATK は R3/R5 で A スプリットのフェイク。"],
  "patterns": [
    {
      "side": "DEF",
      "name": "A サイト 2-1-2 セットアップ",
      "rounds": [1, 4, 7],
      "wins": 2,
      "losses": 1,
      "description": "Fade の Haunt を A メインに投げ、Omen のスモークで A ラフを切る。",
      "counterCall": "Haunt の着弾音を確認したら B へローテートを早める。"
    },
    {
      "side": "ATK",
      "name": "A スプリット フェイク",
      "rounds": [3, 5],
      "wins": 2,
      "losses": 0,
      "description": "C に 2 人で圧をかけ、3 人で A へ展開する。",
      "counterCall": "C のコンタクト人数を数え、5 人 rotete しない。"
    }
  ]
}`

// ValidatePlaybook validates a structured Playbook JSON payload. It keeps the
// CLI-compatible lenient behavior: schemaVersion may be omitted and unknown
// fields are ignored. The MCP tool uses ValidatePlaybookWithOptions(Strict).
func ValidatePlaybook(raw []byte) (*Playbook, error) {
	return ValidatePlaybookWithOptions(raw, PlaybookOptions{})
}

// ValidatePlaybookWithOptions validates a playbook JSON payload and returns the
// typed document. Structural checks always run; Analysis adds round bounds and
// Root adds image containment/existence checks.
func ValidatePlaybookWithOptions(raw []byte, opts PlaybookOptions) (*Playbook, error) {
	var pb Playbook
	dec := json.NewDecoder(bytes.NewReader(raw))
	if opts.Strict {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(&pb); err != nil {
		return nil, fmt.Errorf("invalid playbook JSON: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("invalid playbook JSON: unexpected data after the playbook object")
	}
	if opts.Strict && strings.TrimSpace(pb.SchemaVersion) == "" {
		return nil, fmt.Errorf("playbook.schemaVersion is required (%q)", PlaybookSchemaVersion)
	}
	if v := strings.TrimSpace(pb.SchemaVersion); v != "" && v != PlaybookSchemaVersion {
		return nil, fmt.Errorf("playbook.schemaVersion %q is not supported (want %q)", v, PlaybookSchemaVersion)
	}
	pb.Title = strings.TrimSpace(pb.Title)
	if pb.Title == "" {
		return nil, fmt.Errorf("playbook.title is required")
	}
	if len([]rune(pb.Title)) > 120 {
		return nil, fmt.Errorf("playbook.title is longer than 120 characters")
	}
	if len(pb.Patterns) == 0 {
		return nil, fmt.Errorf("playbook.patterns must have at least one pattern")
	}
	if len(pb.Patterns) > 30 {
		return nil, fmt.Errorf("playbook.patterns has %d entries (maximum 30)", len(pb.Patterns))
	}
	if len(pb.Summary) > 12 {
		return nil, fmt.Errorf("playbook.summary has %d entries (maximum 12)", len(pb.Summary))
	}
	for i, s := range pb.Summary {
		if strings.TrimSpace(s) == "" {
			return nil, fmt.Errorf("playbook.summary[%d] is empty", i)
		}
	}

	names := make(map[string]int, len(pb.Patterns))
	for i := range pb.Patterns {
		p := &pb.Patterns[i]
		label := fmt.Sprintf("pattern[%d]", i)
		p.Side = strings.ToUpper(strings.TrimSpace(p.Side))
		if p.Side != "DEF" && p.Side != "ATK" {
			return nil, fmt.Errorf("%s.side must be DEF or ATK, got %q", label, p.Side)
		}
		p.Name = strings.TrimSpace(p.Name)
		if p.Name == "" {
			return nil, fmt.Errorf("%s.name is required", label)
		}
		if len([]rune(p.Name)) > 120 {
			return nil, fmt.Errorf("%s.name is longer than 120 characters", label)
		}
		key := strings.ToLower(p.Name)
		if prev, ok := names[key]; ok {
			return nil, fmt.Errorf("%s.name %q duplicates pattern[%d].name", label, p.Name, prev)
		}
		names[key] = i
		if len(p.Rounds) == 0 {
			return nil, fmt.Errorf("%s.rounds must list at least one round", label)
		}
		if len(p.Rounds) > 40 {
			return nil, fmt.Errorf("%s.rounds has %d entries (maximum 40)", label, len(p.Rounds))
		}
		seenRounds := make(map[int]bool, len(p.Rounds))
		for _, r := range p.Rounds {
			if r < 1 {
				return nil, fmt.Errorf("%s.rounds contains %d; round numbers are 1-based", label, r)
			}
			if seenRounds[r] {
				return nil, fmt.Errorf("%s.rounds contains round %d more than once", label, r)
			}
			seenRounds[r] = true
			if opts.Analysis != nil && r > opts.Analysis.TotalRounds {
				return nil, fmt.Errorf("%s.rounds contains R%d but the replay has %d rounds", label, r, opts.Analysis.TotalRounds)
			}
		}
		if p.Wins < 0 || p.Losses < 0 {
			return nil, fmt.Errorf("%s.wins and %s.losses must not be negative", label, label)
		}
		if p.Wins+p.Losses != len(p.Rounds) {
			return nil, fmt.Errorf("%s.wins+losses=%d does not match the %d listed rounds",
				label, p.Wins+p.Losses, len(p.Rounds))
		}
		p.Description = strings.TrimSpace(p.Description)
		if p.Description == "" {
			return nil, fmt.Errorf("%s.description is required", label)
		}
		if len([]rune(p.Description)) > 2000 {
			return nil, fmt.Errorf("%s.description is longer than 2000 characters", label)
		}
		if len([]rune(p.CounterCall)) > 1000 {
			return nil, fmt.Errorf("%s.counterCall is longer than 1000 characters", label)
		}
		if p.ImagePath != "" {
			if msg := validatePlaybookImagePath(p.ImagePath, opts.Root); msg != "" {
				return nil, fmt.Errorf("%s.imagePath: %s", label, msg)
			}
		}
	}
	return &pb, nil
}

// validatePlaybookImagePath checks a playbook image reference. Remote and data
// URIs pass; local paths must be relative, have an allowed image extension and,
// when root is set, stay inside it and exist.
func validatePlaybookImagePath(ref, root string) string {
	if isRemoteOrDataRef(ref) {
		return ""
	}
	if msg := unsafeImageRef(ref); msg != "" {
		return msg
	}
	if root != "" {
		if _, err := resolveImageRef(root, ref); err != nil {
			return err.Error()
		}
	}
	return ""
}

// RenderPlaybookMarkdown renders a canonical Playbook into concise coach
// Markdown.
func RenderPlaybookMarkdown(pb *Playbook) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "# %s\n\n", pb.Title)
	if pb.TargetTeam != "" || pb.MapName != "" {
		fmt.Fprintf(&sb, "**対象:** %s | **マップ:** %s\n\n", pb.TargetTeam, pb.MapName)
	}
	for _, s := range pb.Summary {
		fmt.Fprintf(&sb, "- %s\n", s)
	}
	sb.WriteString("\n")
	for _, side := range []string{"DEF", "ATK"} {
		wroteHeader := false
		for _, p := range pb.Patterns {
			if p.Side != side {
				continue
			}
			if !wroteHeader {
				fmt.Fprintf(&sb, "## %s\n\n", side)
				wroteHeader = true
			}
			rLabels := make([]string, 0, len(p.Rounds))
			for _, r := range p.Rounds {
				rLabels = append(rLabels, fmt.Sprintf("R%d", r))
			}
			fmt.Fprintf(&sb, "### ● %s (%s · %dW-%dL)\n\n%s\n\n", p.Name, strings.Join(rLabels, ", "), p.Wins, p.Losses, p.Description)
			if p.ImagePath != "" {
				fmt.Fprintf(&sb, "![%s](%s)\n\n", p.Name, p.ImagePath)
			}
			if p.CounterCall != "" {
				fmt.Fprintf(&sb, "**★ %s**\n\n", p.CounterCall)
			}
		}
	}
	return sb.String()
}
