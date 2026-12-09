package vodanalyze

import (
	"context"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/minimap"
)

func TestBackfillAgentLabelsUsesTheTrackMajority(t *testing.T) {
	frames := []Frame{
		{Agents: []TrackedAgent{{ID: "a1", Role: "atk"}}},
		{Agents: []TrackedAgent{{ID: "a1", Role: "atk", Agent: "omen"}}},
		{Agents: []TrackedAgent{{ID: "a1", Role: "atk"}}},
		{Agents: []TrackedAgent{{ID: "a1", Role: "atk", Agent: "omen"}}},
		{Agents: []TrackedAgent{{ID: "a2", Role: "atk"}}},
	}
	if filled := backfillAgentLabels(frames); filled != 2 {
		t.Fatalf("filled %d observations, want the two empty a1 frames", filled)
	}
	for i, want := range []string{"omen", "omen", "omen", "omen", ""} {
		if got := frames[i].Agents[0].Agent; got != want {
			t.Errorf("frame %d agent = %q, want %q", i, got, want)
		}
	}
}

// TestAnalyzeBackfillsEmptyLabels is the end-to-end half: a track starts with
// frames the margin check refused and gets its later, confident label applied
// backwards, so the JSON does not alternate between named and nameless frames.
func TestAnalyzeBackfillsEmptyLabels(t *testing.T) {
	frames := make([]SourceFrame, 5)
	detections := make([][]minimap.Candidate, 5)
	for i := range frames {
		frames[i] = SourceFrame{TMs: int64(i) * 500, Image: testFrame(8, 8)}
		agent := ""
		if i%2 == 1 {
			agent = "jett"
		}
		detections[i] = []minimap.Candidate{{
			Agent: agent, Role: minimap.RoleAttack, PX: 100, PY: 100, AgentScore: 0.6,
		}}
	}
	analysis, err := Analyze(context.Background(), testOptions(
		&sliceSource{frames: frames},
		&sequenceDetector{frames: detections},
	))
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	for i, frame := range analysis.Frames {
		if len(frame.Agents) != 1 || frame.Agents[0].Agent != "jett" {
			t.Fatalf("frame %d agents = %+v, want the backfilled jett", i, frame.Agents)
		}
	}
}

// duplicateOmenFrames renders three simultaneously visible markers that the
// detector labelled Omen, plus the per-template profiles a re-match sees.
func duplicateOmenFrames() []Frame {
	frames := make([]Frame, 4)
	for i := range frames {
		frames[i] = Frame{TMs: int64(i) * 500, Agents: []TrackedAgent{
			{ID: "a1", Role: minimap.RoleAttack, Agent: "omen", X: 0.1, Y: 0.2, Score: 0.6},
			{ID: "a2", Role: minimap.RoleAttack, Agent: "omen", X: 0.5, Y: 0.2, Score: 0.6},
			{ID: "a3", Role: minimap.RoleAttack, Agent: "omen", X: 0.8, Y: 0.2, Score: 0.6},
		}}
	}
	return frames
}

func TestRebalanceAgentLabelsReassignsImpossibleDuplicates(t *testing.T) {
	frames := duplicateOmenFrames()
	profiles := agentProfiles{
		"a1": {"omen": 0.90, "yoru": 0.20},
		"a2": {"omen": 0.70, "neon": 0.80},
		"a3": {"omen": 0.60, "yoru": 0.75},
	}
	warnings, count := rebalanceAgentLabels(frames, profiles)
	if count != 2 {
		t.Fatalf("reassigned %d players, want 2: %v", count, warnings)
	}
	want := map[string]string{"a1": "omen", "a2": "neon", "a3": "yoru"}
	for id, agent := range want {
		for i, frame := range frames {
			for _, tracked := range frame.Agents {
				if tracked.ID == id && tracked.Agent != agent {
					t.Fatalf("frame %d %s agent = %q, want %q", i, id, tracked.Agent, agent)
				}
			}
		}
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings = %v, want one per reassignment", warnings)
	}
	for _, warning := range warnings {
		if !strings.Contains(warning, "reassigned") {
			t.Fatalf("warning = %q, want the reassignment report", warning)
		}
	}
}

func TestRebalanceAgentLabelsWarnsWhenNoTemplateWins(t *testing.T) {
	frames := duplicateOmenFrames()
	profiles := agentProfiles{
		"a1": {"omen": 0.90},
		"a2": {"omen": 0.70},
		"a3": {"omen": 0.60},
	}
	warnings, count := rebalanceAgentLabels(frames, profiles)
	if count != 0 {
		t.Fatalf("reassigned %d players without a better unused template", count)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "did not justify a change") {
		t.Fatalf("warnings = %v, want the duplicate-label warning", warnings)
	}
	for _, frame := range frames {
		for _, tracked := range frame.Agents {
			if tracked.Agent != "omen" {
				t.Fatalf("frame agent = %q, want the label kept without evidence", tracked.Agent)
			}
		}
	}
}

// TestAnalyzeReassignsDuplicateRosterLabels runs the whole path: three tracks
// named Omen survive roster selection because they overlap, and the profiles
// show Yoru and Neon templates fit two of them better.
func TestAnalyzeReassignsDuplicateRosterLabels(t *testing.T) {
	const frameCount = 4
	frames := make([]SourceFrame, frameCount)
	detections := make([][]minimap.Candidate, frameCount)
	for i := range frames {
		frames[i] = SourceFrame{TMs: int64(i) * 500, Image: testFrame(8, 8)}
		cands := make([]minimap.Candidate, 0, 3)
		for j := 0; j < 3; j++ {
			x := 100.0 + 100*float64(j)
			scores := map[string]float64{"omen": 0.9 - 0.1*float64(j)}
			switch j {
			case 1:
				scores["neon"] = 0.85
			case 2:
				scores["yoru"] = 0.95
			}
			cands = append(cands, minimap.Candidate{
				Agent: "omen", Role: minimap.RoleAttack, PX: x, PY: 100,
				AgentScore: 0.6, AgentScores: scores,
			})
		}
		detections[i] = cands
	}
	analysis, err := Analyze(context.Background(), testOptions(
		&sliceSource{frames: frames},
		&sequenceDetector{frames: detections},
	))
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	labels := make(map[string]bool)
	for _, frame := range analysis.Frames {
		perAgent := map[string]int{}
		for _, agent := range frame.Agents {
			perAgent[agent.Agent]++
			labels[agent.Agent] = true
		}
		for agent, n := range perAgent {
			if n > 1 && agent != "" {
				t.Fatalf("frame %d still labels %d attack players %q", frame.TMs, n, agent)
			}
		}
	}
	for _, want := range []string{"omen", "yoru", "neon"} {
		if !labels[want] {
			t.Fatalf("labels = %v, want %q among them", labels, want)
		}
	}
	if !strings.Contains(strings.Join(analysis.Warnings, "\n"), "reassigned") {
		t.Fatalf("Warnings = %v, want the re-match report", analysis.Warnings)
	}
}

// TestTrackerReacquiresUnlabelledCandidate pins the track continuity half of
// the margin change: an empty agent is unknown, so it may continue a live track
// outside the association gate instead of starting a second ID.
func TestTrackerReacquiresUnlabelledCandidate(t *testing.T) {
	transform := minimap.Transform{Size: 400}
	gate := trackerGatePx(2, transform.Size)
	tr := newTracker(TrackingOptions{MaxAge: 2}, 2, testTrackingMap())
	tr.updateAt(0, 0, detectOne("jett", minimap.RoleAttack, 100, 100), transform)
	got := tr.updateAt(1, testTMs(1, 2), []minimap.Candidate{{
		Role: minimap.RoleAttack, PX: 100 + gate*1.8, PY: 100, AgentScore: 0.2,
	}}, transform)
	if len(got) != 1 || got[0].ID != "a1" || got[0].Agent != "jett" {
		t.Fatalf("unlabelled step = %+v, want the continued a1 labelled jett", got)
	}
	if tr.nextID != 1 {
		t.Fatalf("issued IDs = %d, want 1", tr.nextID)
	}
}

// TestRebalanceAgentLabelsWithUniverseFillsTheMissingAgent pins the V11 Sunset
// 1st regression: the defense VLR line-up is {sage, neon, chamber, sova, omen},
// but a fifth track carried a second, noisy Neon label. Neon is already taken by
// a stronger track, so the duplicate must become the only unused agent, Omen,
// even though no Omen template ever fired on it.
func TestRebalanceAgentLabelsWithUniverseFillsTheMissingAgent(t *testing.T) {
	frames := []Frame{{
		TMs: 0,
		Agents: []TrackedAgent{
			{ID: "a1", Role: "def", Agent: "sage", X: 0.1, Y: 0.1},
			{ID: "a2", Role: "def", Agent: "neon", X: 0.2, Y: 0.2},
			{ID: "a3", Role: "def", Agent: "chamber", X: 0.3, Y: 0.3},
			{ID: "a4", Role: "def", Agent: "sova", X: 0.4, Y: 0.4},
			{ID: "a5", Role: "def", Agent: "neon", X: 0.5, Y: 0.5},
		},
	}}
	profiles := newAgentProfiles()
	profiles.observe("a1", map[string]float64{"sage": 0.85})
	profiles.observe("a2", map[string]float64{"neon": 0.90})
	profiles.observe("a3", map[string]float64{"chamber": 0.88})
	profiles.observe("a4", map[string]float64{"sova": 0.80})
	// The second Neon is the weak, noisy track: no Omen template fired on it.
	profiles.observe("a5", map[string]float64{"neon": 0.35, "jett": 0.31})

	universe := []string{"sage", "neon", "chamber", "sova", "omen"}
	warnings, n := rebalanceAgentLabelsWithUniverse(frames, profiles, nil, universe)
	if n != 1 {
		t.Fatalf("reassigned = %d, want the one duplicate reassigned: %v", n, warnings)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "reassigned") {
		t.Fatalf("warnings = %v, want one reassignment report", warnings)
	}
	got := make(map[string]int, len(universe))
	for _, agent := range frames[0].Agents {
		got[agent.Agent]++
	}
	for _, want := range universe {
		if got[want] != 1 {
			t.Fatalf("agent %q appears %d times, want once; labels = %v", want, got[want], got)
		}
	}
	if len(got) != len(universe) {
		t.Fatalf("labels = %v, want the five unique defender agents", got)
	}
}

func TestRebalanceAgentLabelsWithUniverseReassignsOutOfTeamAgent(t *testing.T) {
	frames := []Frame{
		{
			TMs: 0,
			Agents: []TrackedAgent{
				{ID: "a1", Role: "def", Agent: "fade", X: 0.2, Y: 0.2},
				{ID: "a2", Role: "def", Agent: "sova", X: 0.3, Y: 0.3},
				{ID: "a3", Role: "def", Agent: "omen", X: 0.4, Y: 0.4},
				{ID: "a4", Role: "def", Agent: "sage", X: 0.5, Y: 0.5},
				{ID: "a5", Role: "def", Agent: "neon", X: 0.6, Y: 0.6},
			},
		},
	}
	profiles := newAgentProfiles()
	profiles.observe("a1", map[string]float64{"fade": 0.6})
	profiles.observe("a2", map[string]float64{"sova": 0.8})
	profiles.observe("a3", map[string]float64{"omen": 0.8})
	profiles.observe("a4", map[string]float64{"sage": 0.8})
	profiles.observe("a5", map[string]float64{"neon": 0.8})

	defTeam := []string{"chamber", "sova", "omen", "sage", "neon"}
	_, n := rebalanceAgentLabelsWithUniverse(frames, profiles, nil, defTeam)
	if n != 1 {
		t.Fatalf("reassigned = %d, want 1", n)
	}
	if got := frames[0].Agents[0].Agent; got != "chamber" {
		t.Fatalf("a1 agent = %q, want chamber (only unused agent in def team)", got)
	}
}
