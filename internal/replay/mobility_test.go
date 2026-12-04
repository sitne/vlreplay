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
	if !rBindTP.Plausible || rBindTP.Reason == "base" {
		t.Fatalf("Bind teleporter should be plausible for Sage: %+v", rBindTP)
	}
}
