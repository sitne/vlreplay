package vodpipeline

import (
	"context"
	"fmt"
	"testing"

	"github.com/sitne/vlreplay/internal/minimap"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

// rosterCandidate puts one marker at a normalised minimap position using the
// injected test transform (200 px at 900,520), so a fixture can choose the
// distances the tracker gate and the roster remap measure.
func rosterCandidate(agent, role string, u, v float64) minimap.Candidate {
	transform := testTransform()
	return minimap.Candidate{
		Agent:      agent,
		Role:       role,
		PX:         float64(transform.X0) + u*float64(transform.Size),
		PY:         float64(transform.Y0) + v*float64(transform.Size),
		AgentScore: 0.9,
		RingScore:  0.5,
	}
}

// rosterCandidates is a twelve-marker frame: the ten-player roster plus one
// stray marker per side standing in a corner. A broadcast really can produce a
// detection that belongs to nobody, and the per-window bound is what keeps it
// out of the merged roster.
func rosterCandidates() []minimap.Candidate {
	attack := []string{"jett", "omen", "raze", "sage", "sova", "neon"}
	defense := []string{"viper", "cypher", "reyna", "breach", "chamber", "killjoy"}
	out := make([]minimap.Candidate, 0, len(attack)+len(defense))
	for i, agent := range attack {
		out = append(out, rosterCandidate(agent, minimap.RoleAttack, 0.10+float64(i)*0.08, 0.20))
	}
	for i, agent := range defense {
		out = append(out, rosterCandidate(agent, minimap.RoleDefense, 0.10+float64(i)*0.08, 0.55))
	}
	// The sixth of each side is the stray: far from every kept same-role player,
	// so the bound has to drop its observations instead of remapping them.
	out[5] = rosterCandidate(attack[5], minimap.RoleAttack, 0.90, 0.90)
	out[11] = rosterCandidate(defense[5], minimap.RoleDefense, 0.90, 0.05)
	return out
}

// capturedWindow is one window the pipeline analyzed, as its seam saw it.
type capturedWindow struct {
	window   frameWindow
	options  vodanalyze.Options
	analysis *vodanalyze.Analysis
}

// windowedRun is one Run over the three-window roster fixture plus the windows
// it analyzed.
type windowedRun struct {
	result  *Result
	windows []capturedWindow
}

// runWindowedRosterFixture runs a 36 s range as three 12 s windows with the
// twelve-marker fixture: each window has to bound its own roster before the
// windows are merged.
func runWindowedRosterFixture(t *testing.T) windowedRun {
	t.Helper()
	hud := longHUD(36, 2)
	opts := testOptions(t, hud, &scriptedDetector{fixed: rosterCandidates()})
	opts.MaxWindowSeconds = 12

	var run windowedRun
	opts.analyze = func(ctx context.Context, options vodanalyze.Options, window frameWindow) (*vodanalyze.Analysis, error) {
		analysis, err := vodanalyze.Analyze(ctx, options)
		if err != nil {
			return nil, err
		}
		run.windows = append(run.windows, capturedWindow{window: window, options: options, analysis: analysis})
		return analysis, nil
	}
	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	run.result = result
	return run
}

// rosterIDs returns the distinct track IDs the frames carry.
func rosterIDs(frames []vodanalyze.Frame) map[string]bool {
	ids := make(map[string]bool)
	for _, frame := range frames {
		for _, agent := range frame.Agents {
			ids[agent.ID] = true
		}
	}
	return ids
}

// rosterObservationCount counts every per-frame agent entry.
func rosterObservationCount(frames []vodanalyze.Frame) int {
	count := 0
	for _, frame := range frames {
		count += len(frame.Agents)
	}
	return count
}

// TestRunBoundsEveryWindowToTenPlayers is the window-roster contract: the bound
// runs inside each window, so a window never hands the merge more than its ten
// players, and the merged bundle still holds ten players.
func TestRunBoundsEveryWindowToTenPlayers(t *testing.T) {
	run := runWindowedRosterFixture(t)
	if got, want := run.result.Windows, 3; got != want {
		t.Errorf("Windows = %d, want %d", got, want)
	}
	if got, want := run.result.Players, 10; got != want {
		t.Errorf("Players = %d, want %d", got, want)
	}
	if len(run.windows) != 3 {
		t.Fatalf("the pipeline analyzed %d windows, want 3", len(run.windows))
	}
	for i, window := range run.windows {
		if window.options.MaxRoster < 0 {
			t.Errorf("window %d disabled the roster bound (MaxRoster = %d)", i, window.options.MaxRoster)
		}
		if ids := rosterIDs(window.analysis.Frames); len(ids) != vodanalyze.DefaultMaxRoster {
			t.Errorf("window %d kept %d track IDs (%v), want the ten the bound keeps", i, len(ids), ids)
		}
		for frameIndex, frame := range window.analysis.Frames {
			if len(frame.Agents) != vodanalyze.DefaultMaxRoster {
				t.Fatalf("window %d frame %d has %d agents, want %d", i, frameIndex, len(frame.Agents), vodanalyze.DefaultMaxRoster)
			}
		}
	}

	loaded := loadBundle(t, run.result.BundleDir, testMetadata())
	if warnings := replay.Validate(loaded); len(warnings) != 0 {
		t.Errorf("replay.Validate rejected the windowed bundle: %v", warnings)
	}
	if got, want := len(loaded.Players), 10; got != want {
		t.Errorf("loaded players = %d, want %d", got, want)
	}
}

// TestMergedRosterKeepsEachWindowBound is the regression test for the merged
// remap: because every window arrives with its own ten-player roster, the
// merged analysis already holds the ten players and the merged bound has no
// observation left to drop.
func TestMergedRosterKeepsEachWindowBound(t *testing.T) {
	run := runWindowedRosterFixture(t)
	parts := make([]windowAnalysis, 0, len(run.windows))
	for _, window := range run.windows {
		parts = append(parts, windowAnalysis{window: window.window, analysis: window.analysis})
	}
	merged := mergeWindowAnalyses(parts, 0)
	if got := len(rosterIDs(merged.Frames)); got != vodanalyze.DefaultMaxRoster {
		t.Fatalf("merged analysis holds %d track IDs, want the ten every window kept", got)
	}

	before := rosterObservationCount(merged.Frames)
	finalizeMergedRoster(merged, true, 18_000)
	if after := rosterObservationCount(merged.Frames); after != before {
		t.Errorf("the merged bound removed %d of %d observations, want none: each window was already bounded",
			before-after, before)
	}
	for i, frame := range merged.Frames {
		if len(frame.Agents) != vodanalyze.DefaultMaxRoster {
			t.Fatalf("merged frame %d has %d agents, want %d", i, len(frame.Agents), vodanalyze.DefaultMaxRoster)
		}
	}

	dropped, observed := 0, 0
	for _, window := range run.windows {
		observed += len(window.analysis.Frames) * len(rosterCandidates())
		if stats := window.analysis.RosterStats; stats != nil {
			dropped += stats.DroppedObservations
		}
	}
	if dropped == 0 {
		t.Fatalf("the fixture's stray markers were not dropped by any window bound; the ratio below is vacuous")
	}
	if ratio := float64(dropped) / float64(observed); ratio >= 0.30 {
		t.Errorf("the roster bound dropped %.1f%% of the observations (%d of %d), want under 30%%",
			ratio*100, dropped, observed)
	}
}

// duplicateLabelParts builds two contiguous ten-second windows of one roster
// whose five attackers all report the same agent. profilesPerWindow supplies the
// template scores the tracker records for each window-local ID.
func duplicateLabelParts(profilesPerWindow [2]vodanalyze.AgentProfiles) []windowAnalysis {
	const (
		fps             = 2.0
		framesPerWindow = 20
		windowSeconds   = 10.0
	)
	attackAgents := []string{"omen", "omen", "omen", "omen", "omen"}
	defenseAgents := []string{"viper", "cypher", "reyna", "breach", "chamber"}
	parts := make([]windowAnalysis, 0, len(profilesPerWindow))
	for w, profiles := range profilesPerWindow {
		start := float64(w) * windowSeconds
		part := windowAnalysis{
			window: frameWindow{index: w, startSec: start, endSec: start + windowSeconds},
			analysis: &vodanalyze.Analysis{
				MapName:  "ascent",
				FPS:      fps,
				Profiles: profiles,
			},
		}
		for f := 0; f < framesPerWindow; f++ {
			frame := vodanalyze.Frame{TMs: int64(f) * 1000 / int64(fps)}
			for i, agent := range attackAgents {
				frame.Agents = append(frame.Agents, vodanalyze.TrackedAgent{
					ID:    fmt.Sprintf("w%dp%d", w, i+1),
					Role:  minimap.RoleAttack,
					Agent: agent,
					X:     0.10 + float64(i)*0.08,
					Y:     0.20,
					Score: 0.9,
				})
			}
			for i, agent := range defenseAgents {
				frame.Agents = append(frame.Agents, vodanalyze.TrackedAgent{
					ID:    fmt.Sprintf("w%dp%d", w, i+6),
					Role:  minimap.RoleDefense,
					Agent: agent,
					X:     0.10 + float64(i)*0.08,
					Y:     0.55,
					Score: 0.9,
				})
			}
			part.analysis.Frames = append(part.analysis.Frames, frame)
		}
		parts = append(parts, part)
	}
	return parts
}

// sideAgents returns, per role, the agent label of every kept player.
func sideAgents(frames []vodanalyze.Frame) map[string]map[string]bool {
	seen := make(map[string]map[string]bool, 2)
	for _, frame := range frames {
		for _, agent := range frame.Agents {
			if seen[agent.Role] == nil {
				seen[agent.Role] = make(map[string]bool, 2)
			}
			seen[agent.Role][agent.Agent] = true
		}
	}
	return seen
}

// TestMergedRosterRebalancesDuplicateAgentLabels covers the label repair on the
// merged roster: all five attackers report Omen, so the four whose own template
// scored higher on an unused agent are renamed, and one Omen stays. The second
// case has no unused template above the duplicate label and only warns.
func TestMergedRosterRebalancesDuplicateAgentLabels(t *testing.T) {
	t.Run("reassigns from unused templates", func(t *testing.T) {
		trueAgents := []string{"omen", "jett", "raze", "sage", "sova"}
		scores := func(w int) vodanalyze.AgentProfiles {
			profiles := make(vodanalyze.AgentProfiles, 10)
			for i, agent := range trueAgents {
				id := fmt.Sprintf("w%dp%d", w, i+1)
				profiles[id] = map[string]float64{"omen": 0.40, agent: 0.80}
			}
			return profiles
		}
		// The first attacker matches Omen best and keeps the label.
		first := scores(0)
		first["w0p1"] = map[string]float64{"omen": 0.55, "jett": 0.40}

		merged := mergeWindowAnalyses(duplicateLabelParts([2]vodanalyze.AgentProfiles{
			first,
			scores(1),
		}), 0)
		finalizeMergedRoster(merged, true, 18_000)

		agents := sideAgents(merged.Frames)
		if got, want := len(agents[minimap.RoleAttack]), len(trueAgents); got != want {
			t.Fatalf("attack side reports %d distinct agents (%v), want %d", got, agents[minimap.RoleAttack], want)
		}
		if !agents[minimap.RoleAttack]["omen"] {
			t.Errorf("attack agents = %v, want the best Omen match to keep its label", agents[minimap.RoleAttack])
		}
		if !containsWarning(merged.Warnings, "reassigned to") {
			t.Errorf("warnings = %v, want the reassignment notes", merged.Warnings)
		}
	})

	t.Run("warns when no unused template wins", func(t *testing.T) {
		profilesFor := func(w int) vodanalyze.AgentProfiles {
			profiles := make(vodanalyze.AgentProfiles, 10)
			for i := 0; i < 5; i++ {
				profiles[fmt.Sprintf("w%dp%d", w, i+1)] = map[string]float64{"omen": 0.40}
			}
			return profiles
		}
		merged := mergeWindowAnalyses(duplicateLabelParts([2]vodanalyze.AgentProfiles{
			profilesFor(0),
			profilesFor(1),
		}), 0)
		finalizeMergedRoster(merged, true, 18_000)

		if !containsWarning(merged.Warnings, "did not justify a change") {
			t.Errorf("warnings = %v, want the duplicate-label warning", merged.Warnings)
		}
	})
}
