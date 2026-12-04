package nativeui

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestAgentIconRequests pins what the map asks the App to decode before it
// paints: every present player's portrait, once each, and nothing already
// cached. The map used to depend on the HUD rows having built first (they were
// the only caller of agentIcon), so with the HUD collapsed it drew initials.
func TestAgentIconRequests(t *testing.T) {
	p := &replaySession{icons: map[string]*ui.Bitmap{"jett": nil}}
	p.visual = &frameVisual{order: []int{0, 1, 2, 3, 9, 42}}
	p.visual.players[0] = playerVisual{present: true, agentUUID: "omen"}
	p.visual.players[1] = playerVisual{present: true, agentUUID: "jett"}  // already cached
	p.visual.players[2] = playerVisual{present: false, agentUUID: "sova"} // not in the frame
	p.visual.players[3] = playerVisual{present: true, agentUUID: "omen"}  // duplicate
	p.visual.players[9] = playerVisual{present: true, agentUUID: ""}      // no asset key

	got := agentIconRequests(p)
	if !slices.Equal(got, []string{"omen"}) {
		t.Fatalf("agentIconRequests = %v, want [omen]", got)
	}
}

// TestAgentIconRequestsWithoutSession checks the nil shapes the painters can be
// handed mid-load: nothing to request, nothing to load.
func TestAgentIconRequestsWithoutSession(t *testing.T) {
	if got := agentIconRequests(nil); got != nil {
		t.Errorf("agentIconRequests(nil) = %v, want nil", got)
	}
	if got := agentIconRequests(&replaySession{}); got != nil {
		t.Errorf("agentIconRequests(empty) = %v, want nil", got)
	}
}
