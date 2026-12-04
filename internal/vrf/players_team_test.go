package vrf

import (
	"fmt"
	"testing"
)

// TestResolvePlayersCountsInferredTeams pins the fallback that used to be silent:
// with no team data anywhere, the sides are guessed from the manifest order, and
// the count is what the pipeline turns into a bundle warning.
func TestResolvePlayersCountsInferredTeams(t *testing.T) {
	manifest := &Manifest{Players: make([]ManifestPlayer, 10)}
	for i := range manifest.Players {
		manifest.Players[i] = ManifestPlayer{Subject: fmt.Sprintf("player-%d", i)}
	}

	players, _, _, inferred := resolvePlayers(manifest, nil, nil, nil, nil, "Red", nil)
	if len(players) != 10 {
		t.Fatalf("players = %d, want 10", len(players))
	}
	if inferred != 10 {
		t.Errorf("inferredTeams = %d, want 10 (no team data at all)", inferred)
	}
	for i := range players {
		if players[i].StartTeam != "attacker" && players[i].StartTeam != "defender" {
			t.Errorf("player %d has start team %q", i, players[i].StartTeam)
		}
	}
}

// TestResolvePlayersKeepsKnownTeams checks the count stays zero when the manifest
// does say which side each player is on.
func TestResolvePlayersKeepsKnownTeams(t *testing.T) {
	manifest := &Manifest{Players: make([]ManifestPlayer, 10)}
	for i := range manifest.Players {
		team := "Blue"
		if i >= 5 {
			team = "Red"
		}
		manifest.Players[i] = ManifestPlayer{Subject: fmt.Sprintf("player-%d", i), Team: team}
	}

	_, _, _, inferred := resolvePlayers(manifest, nil, nil, nil, nil, "Red", nil)
	if inferred != 0 {
		t.Errorf("inferredTeams = %d, want 0 for a manifest that names the teams", inferred)
	}
}
