package vodanalyze

import (
	"context"
	"fmt"
	"testing"

	"github.com/sitne/vlreplay/internal/minimap"
)

func fixedSlotTestRosters() ([]string, []string) {
	return []string{"jett", "omen", "sova", "viper", "raze"},
		[]string{"jett", "omen", "sova", "viper", "cypher"}
}

func TestNewFixedSlotTrackerAllocatesExactlyTenSlots(t *testing.T) {
	attack, defense := fixedSlotTestRosters()
	tracker := newFixedSlotTracker(attack, defense, 2, nil, "ascent")
	if tracker == nil {
		t.Fatal("newFixedSlotTracker returned nil for a complete roster")
	}
	if len(tracker.slots) != 10 {
		t.Fatalf("slots = %d, want 10", len(tracker.slots))
	}
	for i, agent := range attack {
		slot := tracker.slots[i]
		if want := fixedSlotID("atk", i); slot.id != want || slot.agent != agent || slot.role != fixedSlotRoleAttack {
			t.Fatalf("slot %d = %+v, want id %q agent %q role attack", i, slot, want, agent)
		}
	}
	for i, agent := range defense {
		slot := tracker.slots[5+i]
		if want := fixedSlotID("def", i); slot.id != want || slot.agent != agent || slot.role != fixedSlotRoleDefense {
			t.Fatalf("slot %d = %+v, want id %q agent %q role defense", 5+i, slot, want, agent)
		}
	}
	if partial := newFixedSlotTracker(attack[:4], defense, 2, nil, "ascent"); partial != nil {
		t.Fatal("newFixedSlotTracker accepted a four-agent attack roster")
	}
	if duplicate := newFixedSlotTracker(attack, []string{"jett", "jett", "sova", "viper", "cypher"}, 2, nil, "ascent"); duplicate != nil {
		t.Fatalf("newFixedSlotTracker accepted duplicate defense agents: %d slots", len(duplicate.slots))
	}
}

func TestNewFixedSlotTrackerNormalizesAgentCase(t *testing.T) {
	attack := []string{"Jett", "Omen", "Sova", "Viper", "Raze"}
	defense := []string{"Jett", "Omen", "Sova", "Viper", "Cypher"}
	tracker := newFixedSlotTracker(attack, defense, 2, nil, "ascent")
	if tracker == nil {
		t.Fatal("newFixedSlotTracker rejected a roster that only differs in case")
	}
	for i, want := range []string{"jett", "omen", "sova", "viper", "raze", "jett", "omen", "sova", "viper", "cypher"} {
		if got := tracker.slots[i].agent; got != want {
			t.Fatalf("slot %d agent = %q, want %q", i, got, want)
		}
	}
}

func fixedSlotID(prefix string, index int) string {
	return fmt.Sprintf("%s_%d", prefix, index)
}

func fixedSlotCandidates(frame int, attack, defense []string, occluded map[int]bool) []minimap.Candidate {
	agents := append(append([]string{}, attack...), defense...)
	roles := make([]string, 0, len(agents))
	for range attack {
		roles = append(roles, minimap.RoleAttack)
	}
	for range defense {
		roles = append(roles, minimap.RoleDefense)
	}
	xs := []float64{60, 115, 170, 225, 280, 60, 115, 170, 225, 280}
	ys := []float64{70, 95, 120, 145, 170, 310, 285, 260, 235, 210}
	dxs := []float64{4, 3, 4, 3, 4, -4, 3, -4, 3, -4}
	out := make([]minimap.Candidate, 0, len(agents))
	for i, agent := range agents {
		if occluded[i] {
			continue
		}
		scores := make(map[string]float64, len(agents))
		for _, other := range agents {
			scores[other] = 0.04
		}
		scores[agent] = 0.92
		candidate := minimap.Candidate{
			PX:          xs[i] + dxs[i]*float64(frame),
			PY:          ys[i],
			Role:        roles[i],
			RingScore:   0.30,
			AgentScore:  0.92,
			Agent:       agent,
			AgentScores: scores,
		}
		if frame == 7 && agent == "cypher" {
			candidate.Role = minimap.RoleAttack
			candidate.RingScore = 0.04
			candidate.WhiteRingScore = 0.55
		}
		out = append(out, candidate)
	}
	if len(out) > 0 {
		offset := (frame * 3) % len(out)
		rotated := append(append([]minimap.Candidate{}, out[offset:]...), out[:offset]...)
		return rotated
	}
	return out
}

func TestFixedSlotTrackerKeepsTenStableSlotsAcrossOcclusions(t *testing.T) {
	attack, defense := fixedSlotTestRosters()
	tracker := newFixedSlotTracker(attack, defense, 2, nil, "ascent")
	if tracker == nil {
		t.Fatal("newFixedSlotTracker returned nil")
	}
	transform := minimap.Transform{Size: 400}
	expectedIDs := make(map[string]bool, 10)
	for i, agent := range attack {
		expectedIDs[fixedSlotID("atk", i)] = true
		if tracker.slots[i].agent != agent {
			t.Fatalf("atk slot %d agent = %q, want %q", i, tracker.slots[i].agent, agent)
		}
	}
	for i, agent := range defense {
		expectedIDs[fixedSlotID("def", i)] = true
		if tracker.slots[5+i].agent != agent {
			t.Fatalf("def slot %d agent = %q, want %q", i, tracker.slots[5+i].agent, agent)
		}
	}
	occluded := map[int]bool{2: true, 6: true}
	seenIDs := make(map[string]bool, 10)
	for frame := 0; frame < 12; frame++ {
		candidates := fixedSlotCandidates(frame, attack, defense, nil)
		if frame == 4 || frame == 5 {
			candidates = fixedSlotCandidates(frame, attack, defense, occluded)
		}
		got := tracker.updateAt(frame, testTMs(frame, 2), candidates, transform)
		if len(got) != len(candidates) {
			t.Fatalf("frame %d agents = %d, want %d", frame, len(got), len(candidates))
		}
		perFrame := make(map[string]bool, len(got))
		perRoleAgents := make(map[string]bool, len(got))
		for _, agent := range got {
			if !expectedIDs[agent.ID] {
				t.Fatalf("frame %d emitted unknown slot ID %q", frame, agent.ID)
			}
			if perFrame[agent.ID] {
				t.Fatalf("frame %d emitted duplicate slot ID %q", frame, agent.ID)
			}
			perFrame[agent.ID] = true
			seenIDs[agent.ID] = true
			key := agent.Role + "\x00" + agent.Agent
			if perRoleAgents[key] {
				t.Fatalf("frame %d emitted duplicate agent %q for role %q", frame, agent.Agent, agent.Role)
			}
			perRoleAgents[key] = true
			wantRole, wantAgent := fixedSlotExpectation(agent.ID, attack, defense)
			if agent.Role != wantRole || agent.Agent != wantAgent {
				t.Fatalf("frame %d slot %q = (%q, %q), want (%q, %q)",
					frame, agent.ID, agent.Agent, agent.Role, wantAgent, wantRole)
			}
		}
		if (frame == 4 || frame == 5) && len(got) != 8 {
			t.Fatalf("occluded frame %d agents = %d, want 8", frame, len(got))
		}
		if frame != 4 && frame != 5 && len(got) != 10 {
			t.Fatalf("frame %d agents = %d, want 10", frame, len(got))
		}
	}
	if len(seenIDs) != 10 {
		t.Fatalf("unique slot IDs over the match = %d, want 10 (%v)", len(seenIDs), seenIDs)
	}
}

func fixedSlotExpectation(id string, attack, defense []string) (string, string) {
	for i, agent := range attack {
		if id == fixedSlotID("atk", i) {
			return fixedSlotRoleAttack, agent
		}
	}
	for i, agent := range defense {
		if id == fixedSlotID("def", i) {
			return fixedSlotRoleDefense, agent
		}
	}
	return "", ""
}

func TestFixedSlotTrackerKeepsSlotsWhenRingRolesFlipAtHalftime(t *testing.T) {
	attack, defense := fixedSlotTestRosters()
	tracker := newFixedSlotTracker(attack, defense, 2, nil, "ascent")
	if tracker == nil {
		t.Fatal("newFixedSlotTracker returned nil")
	}
	transform := minimap.Transform{Size: 400}
	agentOf := make(map[string]string, 10)
	roles := make(map[string]string, 10)
	for frame := 0; frame < 7; frame++ {
		candidates := fixedSlotCandidates(frame, attack, defense, nil)
		if frame >= 4 {
			for i := range candidates {
				if candidates[i].Role == minimap.RoleAttack {
					candidates[i].Role = minimap.RoleDefense
				} else {
					candidates[i].Role = minimap.RoleAttack
				}
			}
		}
		got := tracker.updateAt(frame, testTMs(frame, 2), candidates, transform)
		if len(got) != 10 {
			t.Fatalf("frame %d agents = %d, want all 10 slots kept across the side flip", frame, len(got))
		}
		for _, agent := range got {
			if prior, ok := agentOf[agent.ID]; ok && prior != agent.Agent {
				t.Fatalf("frame %d slot %q agent = %q, want stable %q", frame, agent.ID, agent.Agent, prior)
			}
			agentOf[agent.ID] = agent.Agent
			if frame == 0 {
				roles[agent.ID] = agent.Role
			}
			if frame >= 4 && agent.Role == roles[agent.ID] {
				t.Fatalf("frame %d slot %q role = %q, want the flipped side", frame, agent.ID, agent.Role)
			}
		}
	}
	if len(agentOf) != 10 {
		t.Fatalf("unique slot IDs = %d, want 10", len(agentOf))
	}
}

func TestAnalyzeUsesFixedSlotsForCompleteRoster(t *testing.T) {
	attack, defense := fixedSlotTestRosters()
	agents := append(append([]string{}, attack...), defense...)
	candidates := make([]minimap.Candidate, 0, len(agents))
	for i, agent := range agents {
		role := minimap.RoleAttack
		if i >= len(attack) {
			role = minimap.RoleDefense
		}
		candidates = append(candidates, minimap.Candidate{
			PX:          50 + float64(i)*30,
			PY:          80 + float64(i)*20,
			Role:        role,
			Agent:       agent,
			AgentScore:  0.9,
			RingScore:   0.3,
			AgentScores: map[string]float64{agent: 0.9},
		})
	}
	opts := testOptions(
		&sliceSource{frames: []SourceFrame{{TMs: 0, Image: testFrame(8, 8)}}},
		&sequenceDetector{frames: [][]minimap.Candidate{candidates}},
	)
	opts.AttackAgents = attack
	opts.DefenseAgents = defense
	analysis, err := Analyze(context.Background(), opts)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(analysis.Frames) != 1 {
		t.Fatalf("frames = %d, want 1", len(analysis.Frames))
	}
	got := analysis.Frames[0].Agents
	if len(got) != 10 {
		t.Fatalf("agents = %d, want 10", len(got))
	}
	byID := make(map[string]TrackedAgent, len(got))
	agentSeen := make(map[string]bool, len(got))
	for _, agent := range got {
		if _, dup := byID[agent.ID]; dup {
			t.Fatalf("duplicate slot ID %q", agent.ID)
		}
		key := agent.Role + "\x00" + agent.Agent
		if agentSeen[key] {
			t.Fatalf("duplicate agent %q for role %q", agent.Agent, agent.Role)
		}
		byID[agent.ID] = agent
		agentSeen[key] = true
	}
	for i, agent := range attack {
		slot, ok := byID[fixedSlotID("atk", i)]
		if !ok || slot.Agent != agent || slot.Role != fixedSlotRoleAttack {
			t.Fatalf("atk_%d = %+v, want agent %q role attack", i, slot, agent)
		}
	}
	for i, agent := range defense {
		slot, ok := byID[fixedSlotID("def", i)]
		if !ok || slot.Agent != agent || slot.Role != fixedSlotRoleDefense {
			t.Fatalf("def_%d = %+v, want agent %q role defense", i, slot, agent)
		}
	}
	if analysis.RosterStats != nil {
		t.Fatalf("RosterStats = %+v, want nil for a fixed ten-slot roster", analysis.RosterStats)
	}
}
