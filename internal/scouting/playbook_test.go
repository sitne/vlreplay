package scouting

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func validPlaybookJSON() string {
	return `{
  "schemaVersion": "1",
  "title": "OZE Report",
  "targetTeam": "OZE",
  "mapName": "Lotus",
  "summary": ["Fade Op"],
  "patterns": [
    {"side": "ATK", "name": "A5", "rounds": [1, 2], "wins": 1, "losses": 1,
     "description": "Fast A", "counterCall": "Fade Op 確認"},
    {"side": "DEF", "name": "A セット", "rounds": [1], "wins": 1, "losses": 0,
     "description": "2-1-2 setup"}
  ]
}`
}

func TestPlaybookSchemaAndExampleAreValid(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal([]byte(PlaybookJSONSchema), &schema); err != nil {
		t.Fatalf("published schema is not valid JSON: %v", err)
	}
	if schema["$id"] == "" {
		t.Error("published schema has no $id")
	}
	var example map[string]any
	if err := json.Unmarshal([]byte(PlaybookExampleJSON), &example); err != nil {
		t.Fatalf("published example is not valid JSON: %v", err)
	}
	if _, err := ValidatePlaybookWithOptions([]byte(PlaybookExampleJSON), PlaybookOptions{Strict: true}); err != nil {
		t.Fatalf("published example does not validate: %v", err)
	}
}

func TestValidatePlaybookValid(t *testing.T) {
	pb, err := ValidatePlaybookWithOptions([]byte(validPlaybookJSON()), PlaybookOptions{
		Strict:   true,
		Analysis: Analyze(testBundle()),
	})
	if err != nil {
		t.Fatalf("ValidatePlaybookWithOptions: %v", err)
	}
	if pb.SchemaVersion != "1" || len(pb.Patterns) != 2 {
		t.Fatalf("unexpected playbook: %+v", pb)
	}
	md := RenderPlaybookMarkdown(pb)
	for _, want := range []string{"# OZE Report", "## DEF", "## ATK", "### ● A5", "1W-1L", "**★ Fade Op 確認**"} {
		if !strings.Contains(md, want) {
			t.Errorf("rendered markdown missing %q:\n%s", want, md)
		}
	}
}

func TestValidatePlaybookRejectsBadDocuments(t *testing.T) {
	analysis := Analyze(testBundle())
	cases := []struct {
		name   string
		raw    string
		strict bool
		opts   PlaybookOptions
	}{
		{
			name:   "missing schema version in strict mode",
			raw:    `{"title":"T","patterns":[{"side":"DEF","name":"P","rounds":[1],"wins":1,"losses":0,"description":"d"}]}`,
			strict: true,
		},
		{
			name: "unsupported schema version",
			raw:  `{"schemaVersion":"2","title":"T","patterns":[{"side":"DEF","name":"P","rounds":[1],"wins":1,"losses":0,"description":"d"}]}`,
		},
		{
			name: "duplicate pattern names",
			raw:  `{"schemaVersion":"1","title":"T","patterns":[{"side":"DEF","name":"P","rounds":[1],"wins":1,"losses":0,"description":"d"},{"side":"DEF","name":"p","rounds":[2],"wins":0,"losses":1,"description":"d"}]}`,
		},
		{
			name: "wins losses mismatch",
			raw:  `{"schemaVersion":"1","title":"T","patterns":[{"side":"DEF","name":"P","rounds":[1,2],"wins":1,"losses":0,"description":"d"}]}`,
		},
		{
			name: "round out of range",
			raw:  `{"schemaVersion":"1","title":"T","patterns":[{"side":"DEF","name":"P","rounds":[3],"wins":1,"losses":0,"description":"d"}]}`,
			opts: PlaybookOptions{Analysis: analysis},
		},
		{
			name: "empty description",
			raw:  `{"schemaVersion":"1","title":"T","patterns":[{"side":"DEF","name":"P","rounds":[1],"wins":1,"losses":0,"description":"  "}]}`,
		},
		{
			name: "bad side",
			raw:  `{"schemaVersion":"1","title":"T","patterns":[{"side":"MID","name":"P","rounds":[1],"wins":1,"losses":0,"description":"d"}]}`,
		},
		{
			name: "empty title",
			raw:  `{"schemaVersion":"1","title":"  ","patterns":[{"side":"DEF","name":"P","rounds":[1],"wins":1,"losses":0,"description":"d"}]}`,
		},
		{
			name: "no patterns",
			raw:  `{"schemaVersion":"1","title":"T","patterns":[]}`,
		},
		{
			name: "absolute image path",
			raw:  `{"schemaVersion":"1","title":"T","patterns":[{"side":"DEF","name":"P","rounds":[1],"wins":1,"losses":0,"description":"d","imagePath":"C:\\Windows\\win.ini"}]}`,
		},
		{
			name: "traversing image path",
			raw:  `{"schemaVersion":"1","title":"T","patterns":[{"side":"DEF","name":"P","rounds":[1],"wins":1,"losses":0,"description":"d","imagePath":"../secret.png"}]}`,
		},
		{
			name: "non-image extension",
			raw:  `{"schemaVersion":"1","title":"T","patterns":[{"side":"DEF","name":"P","rounds":[1],"wins":1,"losses":0,"description":"d","imagePath":"notes.txt"}]}`,
		},
		{
			name:   "unknown field in strict mode",
			raw:    `{"schemaVersion":"1","title":"T","patterns":[{"side":"DEF","name":"P","rounds":[1],"wins":1,"losses":0,"description":"d"}],"extra":true}`,
			strict: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts
			opts.Strict = tc.strict
			if _, err := ValidatePlaybookWithOptions([]byte(tc.raw), opts); err == nil {
				t.Fatalf("expected an error for %s", tc.name)
			}
		})
	}
}

func TestValidatePlaybookLenientCompatibility(t *testing.T) {
	// The CLI-compatible validator keeps accepting legacy payloads without a
	// schemaVersion and ignores unknown fields.
	legacy := `{"title":"T","foo":"bar","patterns":[{"side":"DEF","name":"P","rounds":[1],"wins":1,"losses":0,"description":"d"}]}`
	if _, err := ValidatePlaybook([]byte(legacy)); err != nil {
		t.Fatalf("legacy payload must still validate: %v", err)
	}
}

func TestValidatePlaybookImageRootContainment(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "img"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "img", "ok.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	base := `{"schemaVersion":"1","title":"T","patterns":[{"side":"DEF","name":"P","rounds":[1],"wins":1,"losses":0,"description":"d","imagePath":"%s"}]}`
	ok := strings.Replace(base, "%s", "img/ok.png", 1)
	if _, err := ValidatePlaybookWithOptions([]byte(ok), PlaybookOptions{Strict: true, Root: root}); err != nil {
		t.Fatalf("existing image inside root must validate: %v", err)
	}
	missing := strings.Replace(base, "%s", "img/missing.png", 1)
	if _, err := ValidatePlaybookWithOptions([]byte(missing), PlaybookOptions{Strict: true, Root: root}); err == nil {
		t.Fatal("missing image must fail validation")
	}
	if _, err := ValidatePlaybookWithOptions([]byte(missing), PlaybookOptions{Strict: true}); err != nil {
		t.Fatalf("without a root the existence check is skipped: %v", err)
	}
}
