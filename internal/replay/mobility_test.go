package replay

import "testing"

func TestCheckPhysicalMove(t *testing.T) {
	spec := DefaultMobilitySpec()

	// Normal 1-second knife run (~6.73m) is plausible for any agent.
	r := CheckPhysicalMove(spec, MoveCheckInput{
		AgentName: "Sage", FromCm: [2]float64{0, 0}, ToCm: [2]float64{650, 0}, DtMs: 1000,
	})
	if !r.Plausible || r.Reason != "base" {
		t.Fatalf("normal run rejected: %+v", r)
	}

	// 14m instant jump for Omen WITHOUT charge spent must be rejected!
	rNoCharge := CheckPhysicalMove(spec, MoveCheckInput{
		AgentName: "Omen", FromCm: [2]float64{0, 0}, ToCm: [2]float64{1400, 0}, DtMs: 500, ChargeSpent: false,
	})
	if rNoCharge.Plausible {
		t.Fatalf("Omen 14m jump without charge should be implausible: %+v", rNoCharge)
	}

	// 14m jump for Omen WITH charge spent matches Shrouded Step (15m max).
	rStep := CheckPhysicalMove(spec, MoveCheckInput{
		AgentName: "Omen", FromCm: [2]float64{0, 0}, ToCm: [2]float64{1400, 0}, DtMs: 1000, ChargeSpent: true,
	})
	if !rStep.Plausible || rStep.Reason != "ability:shrouded-step" {
		t.Fatalf("Omen Shrouded Step should be plausible: %+v", rStep)
	}

	// 80m global TP for Omen requires UltSpent.
	rGlobalNoUlt := CheckPhysicalMove(spec, MoveCheckInput{
		AgentName: "Omen", FromCm: [2]float64{0, 0}, ToCm: [2]float64{8000, 0}, DtMs: 2500, ChargeSpent: true, UltSpent: false,
	})
	if rGlobalNoUlt.Plausible {
		t.Fatalf("Omen global TP without ult should be implausible: %+v", rGlobalNoUlt)
	}
	rGlobalUlt := CheckPhysicalMove(spec, MoveCheckInput{
		AgentName: "Omen", FromCm: [2]float64{0, 0}, ToCm: [2]float64{8000, 0}, DtMs: 2500, UltSpent: true,
	})
	if !rGlobalUlt.Plausible || rGlobalUlt.Reason != "ability:from-the-shadows" {
		t.Fatalf("Omen From the Shadows with ult should be plausible: %+v", rGlobalUlt)
	}

	// Neon sprint (9.11 m/s) over 1s without needing charge.
	rNeon := CheckPhysicalMove(spec, MoveCheckInput{
		AgentName: "Neon", FromCm: [2]float64{0, 0}, ToCm: [2]float64{900, 0}, DtMs: 1000,
	})
	if !rNeon.Plausible || rNeon.Reason != "ability:high-gear" {
		t.Fatalf("Neon High Gear sprint should be plausible: %+v", rNeon)
	}

	// Map link (Bind A Short -> B Short TP) works even for non-mobility Sage.
	rBindTP := CheckPhysicalMove(spec, MoveCheckInput{
		AgentName: "Sage", MapSlug: "bind",
		FromCm: [2]float64{7600, -3150}, ToCm: [2]float64{3120, 4920}, DtMs: 500,
	})
	if !rBindTP.Plausible || rBindTP.Reason == "base" || !rBindTP.IsTeleport {
		t.Fatalf("Bind teleporter should be plausible teleport for Sage: %+v", rBindTP)
	}
}

func TestCheckPhysicalMoveEnvelope(t *testing.T) {
	spec := DefaultMobilitySpec()

	if r := CheckPhysicalMoveEnvelope(spec, MoveCheckInput{
		AgentName: "Sova", FromCm: [2]float64{0, 0}, ToCm: [2]float64{1500, 0}, DtMs: 500,
	}, false); r.Plausible {
		t.Fatalf("Sova 15m/0.5s jump must be implausible: %+v", r)
	}

	if r := CheckPhysicalMoveEnvelope(spec, MoveCheckInput{
		AgentName: "Omen", FromCm: [2]float64{0, 0}, ToCm: [2]float64{1400, 0}, DtMs: 500,
	}, false); !r.Plausible || r.Reason != "ability:shrouded-step" || !r.IsTeleport {
		t.Fatalf("Omen 14m envelope should match shrouded-step teleport: %+v", r)
	}

	if r := CheckPhysicalMoveEnvelope(spec, MoveCheckInput{
		AgentName: "Omen", FromCm: [2]float64{0, 0}, ToCm: [2]float64{7000, 0}, DtMs: 1000,
	}, false); !r.Plausible || r.Reason != "ability:from-the-shadows" || !r.IsTeleport {
		t.Fatalf("Omen 70m envelope should match global ult: %+v", r)
	}

	if r := CheckPhysicalMoveEnvelope(spec, MoveCheckInput{
		AgentName: "Yoru", FromCm: [2]float64{0, 0}, ToCm: [2]float64{4500, 0}, DtMs: 500,
	}, false); !r.Plausible || r.Reason != "ability:gatecrash" || !r.IsTeleport {
		t.Fatalf("Yoru 45m envelope should match gatecrash teleport: %+v", r)
	}

	if r := CheckPhysicalMoveEnvelope(spec, MoveCheckInput{
		AgentName: "Jett", FromCm: [2]float64{0, 0}, ToCm: [2]float64{1300, 0}, DtMs: 500,
	}, false); !r.Plausible || r.Reason != "ability:tailwind" || r.IsTeleport {
		t.Fatalf("Jett 13m envelope should match tailwind dash (non-teleport): %+v", r)
	}

	if r := CheckPhysicalMoveEnvelope(spec, MoveCheckInput{
		AgentName: "Sova", MapSlug: "/Game/Maps/Duality/Duality",
		FromCm: [2]float64{7600, -3150}, ToCm: [2]float64{3120, 4920}, DtMs: 500,
	}, false); !r.Plausible || !r.IsTeleport {
		t.Fatalf("Bind teleporter by MapURL should be plausible for Sova: %+v", r)
	}

	if r := CheckPhysicalMoveEnvelope(spec, MoveCheckInput{
		AgentName: "Wraith", FromCm: [2]float64{0, 0}, ToCm: [2]float64{1400, 0}, DtMs: 500,
	}, false); !r.Plausible || r.Reason != "ability:shrouded-step" {
		t.Fatalf("Wraith (Omen dev name) Shrouded Step should match: %+v", r)
	}
}

func TestSmokeRadiusCmForAgentMatchesCatalog(t *testing.T) {
	for agent, slug := range agentSmokeAbilitySlug {
		def, ok := smokeDefaults[slug]
		if !ok {
			t.Errorf("agent %q points at missing smoke %q", agent, slug)
			continue
		}
		if got := SmokeRadiusCmForAgent(agent); got != def.radiusCm {
			t.Errorf("SmokeRadiusCmForAgent(%q) = %v, want catalog %v", agent, got, def.radiusCm)
		}
	}
	for devName, canonical := range agentDevNameToSlug {
		if _, ok := agentSmokeAbilitySlug[canonical]; !ok {
			continue
		}
		if got, want := SmokeRadiusCmForAgent(devName), SmokeRadiusCmForAgent(canonical); got != want {
			t.Errorf("dev name %q radius = %v, want alias %q radius %v", devName, got, canonical, want)
		}
	}
	if got, want := SmokeRadiusCmForAgent("no-such-agent"), smokeDefaults["smoke"].radiusCm; got != want {
		t.Errorf("unknown agent radius = %v, want generic smoke %v", got, want)
	}
}

func TestCheckPhysicalMoveBoundary(t *testing.T) {
	spec := DefaultMobilitySpec()
	baseMax := spec.BaseSpeedCmPerSec.KnifeRun + spec.TrackerMarginCm
	omen := spec.Agents["omen"].Abilities[0]
	abilityMax := omen.MaxRangeCm + spec.TrackerMarginCm
	cases := []struct {
		name   string
		in     MoveCheckInput
		plaus  bool
		reason string
	}{
		{
			name:   "base one centimetre inside",
			in:     MoveCheckInput{AgentName: "Sova", FromCm: [2]float64{0, 0}, ToCm: [2]float64{baseMax - 1, 0}, DtMs: 1000},
			plaus:  true,
			reason: "base",
		},
		{
			name:   "base exactly at the envelope",
			in:     MoveCheckInput{AgentName: "Sova", FromCm: [2]float64{0, 0}, ToCm: [2]float64{baseMax, 0}, DtMs: 1000},
			plaus:  true,
			reason: "base",
		},
		{
			name:   "base one centimetre past",
			in:     MoveCheckInput{AgentName: "Sova", FromCm: [2]float64{0, 0}, ToCm: [2]float64{baseMax + 1, 0}, DtMs: 1000},
			plaus:  false,
			reason: "implausible",
		},
		{
			name:   "ability one centimetre inside",
			in:     MoveCheckInput{AgentName: "Omen", FromCm: [2]float64{0, 0}, ToCm: [2]float64{abilityMax - 1, 0}, DtMs: 1000, ChargeSpent: true},
			plaus:  true,
			reason: "ability:shrouded-step",
		},
		{
			name:   "ability exactly at the envelope",
			in:     MoveCheckInput{AgentName: "Omen", FromCm: [2]float64{0, 0}, ToCm: [2]float64{abilityMax, 0}, DtMs: 1000, ChargeSpent: true},
			plaus:  true,
			reason: "ability:shrouded-step",
		},
		{
			name:   "ability one centimetre past",
			in:     MoveCheckInput{AgentName: "Omen", FromCm: [2]float64{0, 0}, ToCm: [2]float64{abilityMax + 1, 0}, DtMs: 1000, ChargeSpent: true},
			plaus:  false,
			reason: "implausible",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := CheckPhysicalMove(spec, tc.in)
			if r.Plausible != tc.plaus || r.Reason != tc.reason {
				t.Fatalf("CheckPhysicalMove = %+v, want plausible=%v reason=%q", r, tc.plaus, tc.reason)
			}
		})
	}
}

func TestTeamHasReviveAgentFromMobilityJSON(t *testing.T) {
	spec := DefaultMobilitySpec()
	if am, ok := spec.Agents["sage"]; !ok || !am.Revive {
		t.Fatalf("mobility.json sage = %+v, want revive", am)
	}
	if am, ok := spec.Agents["clove"]; !ok || !am.Revive {
		t.Fatalf("mobility.json clove = %+v, want revive", am)
	}
	phoenix, ok := spec.Agents["phoenix"]
	if !ok {
		t.Fatal("mobility.json has no phoenix")
	}
	reviveAbility := false
	for _, ability := range phoenix.Abilities {
		if ability.ID == "run-it-back" && ability.Revive {
			reviveAbility = true
		}
	}
	if !reviveAbility {
		t.Fatalf("mobility.json phoenix = %+v, want run-it-back revive", phoenix)
	}
	for _, team := range [][]string{
		{"Sage"}, {"Thorne"}, {"Clove"}, {"Smonk"}, {"Phoenix"}, {"phoenix"},
	} {
		if !TeamHasReviveAgent(team) {
			t.Errorf("TeamHasReviveAgent(%v) = false, want true", team)
		}
	}
	if TeamHasReviveAgent([]string{"Sova", "Jett"}) {
		t.Error("a team without a revive agent must not be reported as one")
	}

	custom := MobilitySpec{Agents: map[string]AgentMobilitySpec{
		"test-reviver": {Abilities: []MobilityAbilitySpec{{ID: "test", Revive: true}}},
	}}
	if !teamHasReviveAgent(custom, []string{"test-reviver"}) {
		t.Error("teamHasReviveAgent must derive an ability revive from the supplied spec")
	}
	if teamHasReviveAgent(custom, []string{"sage"}) {
		t.Error("teamHasReviveAgent must not keep a hardcoded sage revive")
	}
}
