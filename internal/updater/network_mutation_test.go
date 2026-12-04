package updater

import (
	"context"
	"testing"
)

// TestResolveAndScrubGitHubTokenBoundaries covers env-var precedence and
// scrubbing of both normal KEY=VAL and malformed entries without '='.
func TestResolveAndScrubGitHubTokenBoundaries(t *testing.T) {
	t.Setenv("VLREPLAY_GITHUB_TOKEN", "tok-primary")
	t.Setenv("GITHUB_TOKEN", "tok-secondary")
	t.Setenv("GH_TOKEN", "tok-tertiary")

	if got := resolveGitHubToken(context.Background()); got != "tok-primary" {
		t.Fatalf("resolveGitHubToken = %q, want tok-primary", got)
	}

	t.Setenv("VLREPLAY_GITHUB_TOKEN", "")
	if got := resolveGitHubToken(context.Background()); got != "tok-secondary" {
		t.Fatalf("resolveGitHubToken fallback = %q, want tok-secondary", got)
	}

	env := []string{
		"PATH=/usr/bin",
		"VLREPLAY_GITHUB_TOKEN=secret1",
		"github_token=secret2",
		"GH_TOKEN=secret3",
		"=orphan",
		"NO_EQUALS_ENTRY",
	}
	cleaned := scrubTokenEnv(env)
	if len(cleaned) != 3 {
		t.Fatalf("scrubTokenEnv = %v, want 3 surviving entries", cleaned)
	}
}
