package vodanalyze

import (
	"context"
	"image"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/minimap"
)

// TestAnalyzeWarnsWhenAgentTemplatesAreMissing is the diagnostic for an agent
// the assets cannot template: the analysis still runs with the templates it
// has, and the warning names the agents it will never detect.
func TestAnalyzeWarnsWhenAgentTemplatesAreMissing(t *testing.T) {
	opts := defaultDetectorOptions(
		&sliceSource{frames: []SourceFrame{{TMs: 0, Image: testFrame(600, 600)}}},
		func(image.Image) (minimap.Transform, error) {
			return minimap.Transform{X0: 20, Y0: 20, Size: 400, Score: 0.8}, nil
		},
	)
	opts.AttackAgents = []string{"jett"}
	opts.DefenseAgents = []string{"omen", "neon", "yoru"}
	opts.AgentIcons = map[string]image.Image{"jett": testAgentIcon(0), "omen": testAgentIcon(1)}

	analysis, err := Analyze(context.Background(), opts)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	const want = "2 agent templates are missing: neon, yoru"
	for _, warning := range analysis.Warnings {
		if strings.Contains(warning, want) {
			return
		}
	}
	t.Fatalf("Warnings = %v, want %q", analysis.Warnings, want)
}
