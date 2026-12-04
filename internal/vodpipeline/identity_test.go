package vodpipeline

import (
	"context"
	"fmt"
	"testing"

	"github.com/sitne/vlreplay/internal/minimap"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

// identityAgents are the ten distinct (role, agent) pairs the cross-window
// fixtures track: five attackers and five defenders, as a real line-up has.
var identityAgents = []struct {
	role  string
	agent string
}{
	{minimap.RoleAttack, "jett"},
	{minimap.RoleAttack, "omen"},
	{minimap.RoleAttack, "raze"},
	{minimap.RoleAttack, "sage"},
	{minimap.RoleAttack, "sova"},
	{minimap.RoleDefense, "viper"},
	{minimap.RoleDefense, "cypher"},
	{minimap.RoleDefense, "reyna"},
	{minimap.RoleDefense, "breach"},
	{minimap.RoleDefense, "neon"},
}

// identityIDs returns one window's ten track IDs with the given prefix.
func identityIDs(prefix string) []string {
	ids := make([]string, len(identityAgents))
	for i := range ids {
		ids[i] = fmt.Sprintf("%s%d", prefix, i+1)
	}
	return ids
}

// identityPosition is the known trajectory: player p walks a short diagonal
// across the whole range, so the last sample of one window and the first of the
// next are within the tracker gate.
func identityPosition(player int, globalSec float64) (float64, float64) {
	return 0.10 + float64(player)*0.03 + 0.001*globalSec, 0.20 + float64(player)*0.02
}

// identityParts builds three contiguous ten-second windows at 2 fps. ids[w][p]
// is the ID window w's tracker gave player p; the fixtures deliberately give
// each window its own ID strings so a merge that copies IDs instead of unifying
// them leaves thirty players behind.
func identityParts(ids [][]string) []windowAnalysis {
	const (
		fps             = 2.0
		framesPerWindow = 20
		windowSeconds   = 10.0
	)
	parts := make([]windowAnalysis, len(ids))
	for w := range ids {
		start := float64(w) * windowSeconds
		part := windowAnalysis{
			window:   frameWindow{index: w, startSec: start, endSec: start + windowSeconds},
			analysis: &vodanalyze.Analysis{MapName: "ascent", FPS: fps},
		}
		for f := 0; f < framesPerWindow; f++ {
			tMs := int64(f) * 1000 / int64(fps)
			globalSec := start + float64(tMs)/1000
			frame := vodanalyze.Frame{TMs: tMs}
			for p := range ids[w] {
				x, y := identityPosition(p, globalSec)
				frame.Agents = append(frame.Agents, vodanalyze.TrackedAgent{
					ID:    ids[w][p],
					Role:  identityAgents[p].role,
					Agent: identityAgents[p].agent,
					X:     x,
					Y:     y,
					Score: 0.9,
				})
			}
			part.analysis.Frames = append(part.analysis.Frames, frame)
		}
		parts[w] = part
	}
	return parts
}

// TestMergeWindowAnalysesUnifiesThreeWindowsIntoOneIDPerPlayer is the identity
// contract: the same ten players keep a single track ID from the first window
// they appear in, whatever ID each window's tracker issued.
func TestMergeWindowAnalysesUnifiesThreeWindowsIntoOneIDPerPlayer(t *testing.T) {
	parts := identityParts([][]string{
		identityIDs("a"),
		identityIDs("b"),
		identityIDs("c"),
	})
	merged := mergeWindowAnalyses(parts, 0)
	if merged == nil {
		t.Fatal("mergeWindowAnalyses returned nil")
	}

	observed := make(map[string]int)
	for _, frame := range merged.Frames {
		if len(frame.Agents) != len(identityAgents) {
			t.Fatalf("frame %d has %d agents, want %d", frame.TMs, len(frame.Agents), len(identityAgents))
		}
		for _, agent := range frame.Agents {
			observed[agent.ID]++
		}
	}
	if len(observed) != len(identityAgents) {
		t.Fatalf("merged analysis has %d track IDs (%v), want one per player", len(observed), observed)
	}
	for p := 0; p < len(identityAgents); p++ {
		rep := fmt.Sprintf("a%d", p+1)
		if got, want := observed[rep], 3*20; got != want {
			t.Errorf("representative %q covers %d observations, want %d", rep, got, want)
		}
	}
}

// TestUnifyWindowTracksKeepsOverlappingTracksSeparate is the other side of the
// rule: two tracks with the same role and agent seen at the same time are two
// players, and only the one near the boundary continues into the next window.
func TestUnifyWindowTracksKeepsOverlappingTracksSeparate(t *testing.T) {
	type testTrack struct {
		id   string
		x, y float64
	}
	part := func(index int, tracks []testTrack) windowAnalysis {
		start := float64(index) * 10
		analysis := &vodanalyze.Analysis{MapName: "ascent", FPS: 2}
		for f := 0; f < 20; f++ {
			frame := vodanalyze.Frame{TMs: int64(f) * 500}
			for _, track := range tracks {
				frame.Agents = append(frame.Agents, vodanalyze.TrackedAgent{
					ID: track.id, Role: minimap.RoleAttack, Agent: "jett",
					X: track.x, Y: track.y, Score: 0.9,
				})
			}
			analysis.Frames = append(analysis.Frames, frame)
		}
		return windowAnalysis{
			window:   frameWindow{index: index, startSec: start, endSec: start + 10},
			analysis: analysis,
		}
	}
	parts := []windowAnalysis{
		part(0, []testTrack{{"a1", 0.2, 0.5}, {"a2", 0.8, 0.5}}),
		part(1, []testTrack{{"b1", 0.2, 0.5}}),
	}

	merged := mergeWindowAnalyses(parts, 0)
	seen := make(map[string]bool)
	for i, frame := range merged.Frames {
		for _, agent := range frame.Agents {
			seen[agent.ID] = true
			if i >= 20 && agent.ID != "a1" {
				t.Errorf("second-window frame %d ID = %q, want the boundary continuation a1", i, agent.ID)
			}
		}
	}
	if len(seen) != 2 || !seen["a1"] || !seen["a2"] {
		t.Fatalf("track IDs = %v, want the overlapping tracks a1 and a2", seen)
	}
}

// TestMergeWindowAnalysesKeepsCollidingRepresentativesDistinct covers two
// players whose first appearances in different windows both used the string a1:
// the earlier player keeps the name and the later one gets a suffix, so the
// bundle never assigns one subject to two players.
func TestMergeWindowAnalysesKeepsCollidingRepresentativesDistinct(t *testing.T) {
	part := func(index int, role, agent string, x float64) windowAnalysis {
		start := float64(index) * 10
		analysis := &vodanalyze.Analysis{MapName: "ascent", FPS: 2}
		for f := 0; f < 20; f++ {
			analysis.Frames = append(analysis.Frames, vodanalyze.Frame{
				TMs: int64(f) * 500,
				Agents: []vodanalyze.TrackedAgent{{
					ID: "a1", Role: role, Agent: agent, X: x, Y: 0.5, Score: 0.9,
				}},
			})
		}
		return windowAnalysis{
			window:   frameWindow{index: index, startSec: start, endSec: start + 10},
			analysis: analysis,
		}
	}
	parts := []windowAnalysis{
		part(0, minimap.RoleAttack, "jett", 0.2),
		part(1, minimap.RoleDefense, "cypher", 0.8),
	}

	merged := mergeWindowAnalyses(parts, 0)
	seen := make(map[string]bool)
	for i, frame := range merged.Frames {
		for _, agent := range frame.Agents {
			seen[agent.ID] = true
			if i >= 20 && agent.ID != "a1-2" {
				t.Errorf("second player frame %d ID = %q, want the suffixed a1-2", i, agent.ID)
			}
		}
	}
	if len(seen) != 2 || !seen["a1"] || !seen["a1-2"] {
		t.Fatalf("track IDs = %v, want a1 and a1-2", seen)
	}
}

// TestMergeWindowAnalysesUnifiesDifferentAgentLabels covers the measured
// failure: every window's detector labels the same player differently, so
// requiring the labels to agree left each player split into one ID per window
// and the merged roster overflowed. Role and the boundary position are what
// decide; the label only votes.
func TestMergeWindowAnalysesUnifiesDifferentAgentLabels(t *testing.T) {
	parts := identityParts([][]string{
		identityIDs("a"),
		identityIDs("b"),
		identityIDs("c"),
	})
	for w := range parts {
		for fi := range parts[w].analysis.Frames {
			for ai := range parts[w].analysis.Frames[fi].Agents {
				parts[w].analysis.Frames[fi].Agents[ai].Agent =
					fmt.Sprintf("%s-w%d", identityAgents[ai].agent, w)
			}
		}
	}
	merged := mergeWindowAnalyses(parts, 0)
	if merged == nil {
		t.Fatal("mergeWindowAnalyses returned nil")
	}

	observed := make(map[string]int)
	for _, frame := range merged.Frames {
		if len(frame.Agents) != len(identityAgents) {
			t.Fatalf("frame %d has %d agents, want %d", frame.TMs, len(frame.Agents), len(identityAgents))
		}
		for _, agent := range frame.Agents {
			observed[agent.ID]++
		}
	}
	if len(observed) != len(identityAgents) {
		t.Fatalf("merged analysis has %d track IDs (%v), want one per player", len(observed), observed)
	}
	for p := 0; p < len(identityAgents); p++ {
		rep := fmt.Sprintf("a%d", p+1)
		if got, want := observed[rep], 3*20; got != want {
			t.Errorf("representative %q covers %d observations, want %d", rep, got, want)
		}
	}
}

// TestClusterWindowTracksAdoptsTheWindowMajorityAgent pins the label vote: a
// window's label is one vote, the cluster follows the majority, and a tie keeps
// the label it already had, so the merge never depends on window order.
func TestClusterWindowTracksAdoptsTheWindowMajorityAgent(t *testing.T) {
	parts := identityParts([][]string{
		identityIDs("a"),
		identityIDs("b"),
		identityIDs("c"),
	})
	labels := []string{"alpha", "jett", "jett"}
	for w := range parts {
		parts[w].analysis.Frames[0].Agents[0].Agent = labels[w]
	}
	tracks := collectWindowTracks(parts, 0)
	clusters := clusterWindowTracks(tracks, windowTrackGate(parts))
	var found *windowTrackCluster
	for _, cluster := range clusters {
		if cluster.rep == "a1" {
			found = cluster
			break
		}
	}
	if found == nil {
		t.Fatal("no cluster for the first player")
	}
	if len(found.members) != 3 {
		t.Fatalf("cluster members = %v, want the three windows", found.members)
	}
	if got, want := found.agent, "jett"; got != want {
		t.Errorf("cluster agent = %q, want the majority %q", got, want)
	}
}

// TestMergedWindowsKeepRosterCoverage is the bug's acceptance target: three
// windows of a known ten-player trajectory merge into ten players and every
// frame still carries all ten markers, so the roster bound never has to drop a
// player whose ID changed between windows.
func TestMergedWindowsKeepRosterCoverage(t *testing.T) {
	parts := identityParts([][]string{
		identityIDs("a"),
		identityIDs("b"),
		identityIDs("c"),
	})
	merged := mergeWindowAnalyses(parts, 0)
	frames, _ := vodanalyze.TrimRoster(merged.Frames, vodanalyze.DefaultMaxRoster, merged.FPS)

	players := make(map[string]bool)
	full := 0
	for _, frame := range frames {
		if len(frame.Agents) == len(identityAgents) {
			full++
		}
		for _, agent := range frame.Agents {
			players[agent.ID] = true
		}
	}
	if len(players) != len(identityAgents) {
		t.Fatalf("roster has %d players (%v), want %d", len(players), players, len(identityAgents))
	}
	coverage := float64(full) / float64(len(frames))
	if coverage <= 0.90 {
		t.Fatalf("roster coverage = %.2f%%, want more than 90%%", coverage*100)
	}
}

// TestRunWithWindowsWritesTenPlayerBundle runs the windowed path end to end:
// each window's tracker names the players in a rotated order, so only the
// cross-window identity pass can keep the bundle at ten players.
func TestRunWithWindowsWritesTenPlayerBundle(t *testing.T) {
	hud := twoRoundHUD()
	base := testCandidates()
	perFrame := make([][]minimap.Candidate, len(hud))
	for i := range perFrame {
		offset := 0
		switch {
		case i >= 12 && i < 24:
			offset = 3
		case i >= 24:
			offset = 6
		}
		perFrame[i] = rotatedCandidates(base, offset)
	}
	opts := testOptions(t, hud, &scriptedDetector{perFrame: perFrame})
	opts.MaxWindowSeconds = 6

	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Windows != 3 {
		t.Errorf("Windows = %d, want 3", result.Windows)
	}
	if result.Players != 10 {
		t.Errorf("Players = %d, want 10", result.Players)
	}
	loaded := loadBundle(t, result.BundleDir, testMetadata())
	if warnings := replay.Validate(loaded); len(warnings) != 0 {
		t.Errorf("replay.Validate rejected the windowed bundle: %v", warnings)
	}
	if len(loaded.Players) != 10 {
		t.Fatalf("loaded players = %d, want 10", len(loaded.Players))
	}
	for slot := range loaded.Players {
		if got := loaded.Players[slot].Slot; got != slot {
			t.Errorf("player %d slot = %d, want %d", slot, got, slot)
		}
	}
}

// rotatedCandidates returns base rotated left by offset, simulating a window
// whose tracker happens to assign a1..aN to a different player order.
func rotatedCandidates(base []minimap.Candidate, offset int) []minimap.Candidate {
	out := make([]minimap.Candidate, len(base))
	for i := range out {
		out[i] = base[(i+offset)%len(base)]
	}
	return out
}
