package nativeui

import (
	"testing"

	"github.com/sitne/vlreplay/internal/replay"
)

// TestDescribeRoundTimelineTimeUsesTheBudgets pins the timeline's hover clock to
// the bundle's derived rules. The function hard-coded the 45 s spike and 100 s
// round clock, so a bundle whose own rounds prove different budgets showed the
// derived clock in the HUD and the built-in one on the timeline.
func TestDescribeRoundTimelineTimeUsesTheBudgets(t *testing.T) {
	raw := []byte(`{"version":7,"branch":"test","mapUrl":"/Game/Maps/Jam/Jam","durationMs":300000,` +
		`"players":[{"slot":0,"agentName":"Omen"}],"rounds":[` +
		`{"index":0,"roundNumber":0,"resetMs":0,"buyEndMs":10000,"endMs":130000,"plantMs":30000,"explodeMs":70000},` +
		`{"index":1,"roundNumber":1,"resetMs":130000,"buyEndMs":140000,"postRoundMs":260000,"endMs":270000}]}`)
	b, err := replay.LoadVLRR(raw)
	if err != nil {
		t.Fatalf("LoadVLRR: %v", err)
	}
	if len(b.Rounds) != 2 {
		t.Fatalf("rounds = %d, want 2", len(b.Rounds))
	}

	planted := &b.Rounds[0]
	if got := planted.SpikeTimerMs(); got != 40_000 {
		t.Fatalf("SpikeTimerMs = %d, want the derived 40000", got)
	}
	// Ten seconds after the plant the hover clock must show 40-10.
	if _, clock := describeRoundTimelineTime(planted, 40_000); clock != "0:30" {
		t.Errorf("planted clock at plant+10s = %q, want 0:30", clock)
	}

	live := &b.Rounds[1]
	if got := live.RoundTimerMs(); got != 120_000 {
		t.Fatalf("RoundTimerMs = %d, want the derived 120000", got)
	}
	// Ten seconds into the live phase of a 120 s clock.
	if _, clock := describeRoundTimelineTime(live, 150_000); clock != "1:50" {
		t.Errorf("live clock at buyEnd+10s = %q, want 1:50", clock)
	}
}
