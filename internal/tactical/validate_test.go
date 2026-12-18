package tactical

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/sitne/vlreplay/internal/session"
)

func hasIssueCode(issues []ValidationIssue, code string) bool {
	for _, iss := range issues {
		if iss.Code == code {
			return true
		}
	}
	return false
}

func findIssue(issues []ValidationIssue, tokenID, code string) (ValidationIssue, bool) {
	for _, iss := range issues {
		if iss.TokenID == tokenID && iss.Code == code {
			return iss, true
		}
	}
	return ValidationIssue{}, false
}

// makeWalkableMask builds an n x n mask where pixels inside [minPx, maxPx) x [minPx, maxPx)
// are opaque (walkable) and pixels outside are transparent (alpha == 0, solid wall/void).
func makeWalkableMask(n, minPx, maxPx int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	for y := minPx; y < maxPx; y++ {
		for x := minPx; x < maxPx; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 200, G: 200, B: 200, A: 255})
		}
	}
	return img
}

func unitWorldToUV(x, y float64) (float64, float64, bool) {
	return x / 10000.0, y / 10000.0, true
}

func TestValidateStep_NonFiniteCoord(t *testing.T) {
	step := StratStep{
		ID: "step-1",
		Tokens: []BoardToken{
			{ID: "nan-agent", Kind: TokenAgent, X: math.NaN(), Y: 100},
			{ID: "inf-smoke", Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: 450, X: 100, Y: math.Inf(1)},
			{ID: "nan-wall-end", Kind: TokenWall, Shape: ShapeWall, X: 100, Y: 100, EndX: math.NaN(), EndY: 500},
			{ID: "ok-agent", Kind: TokenAgent, Team: "attacker", AgentID: "jett", X: 500, Y: 500},
		},
	}

	issues := ValidateStep(step, ValidateOptions{})
	for _, id := range []string{"nan-agent", "inf-smoke", "nan-wall-end"} {
		iss, ok := findIssue(issues, id, CodeNonFiniteCoord)
		if !ok {
			t.Fatalf("expected %s for token %s, got %+v", CodeNonFiniteCoord, id, issues)
		}
		if iss.Severity != SeverityError || iss.SuggestedAction != ActionDrop {
			t.Fatalf("expected error/drop for %s, got %+v", id, iss)
		}
		if iss.StepID != "step-1" {
			t.Fatalf("expected step-1, got %q", iss.StepID)
		}
	}
	if _, ok := findIssue(issues, "ok-agent", CodeNonFiniteCoord); ok {
		t.Fatalf("unexpected non_finite_coord for ok-agent")
	}
}

func TestValidateStep_OutOfMapVoid(t *testing.T) {
	t.Run("default fallback bounds", func(t *testing.T) {
		step := StratStep{
			ID: "step-default",
			Tokens: []BoardToken{
				{ID: "too-far", Kind: TokenAgent, X: 150000, Y: 0},
				{ID: "wall-end-far", Kind: TokenWall, Shape: ShapeWall, X: 0, Y: 0, EndX: 0, EndY: -100001},
				{ID: "ok", Kind: TokenAgent, X: 50000, Y: -50000},
			},
		}
		issues := ValidateStep(step, ValidateOptions{})
		for _, id := range []string{"too-far", "wall-end-far"} {
			iss, ok := findIssue(issues, id, CodeOutOfMapVoid)
			if !ok || iss.Severity != SeverityError || iss.SuggestedAction != ActionDrop {
				t.Fatalf("expected out_of_map_void error/drop for %s, got %+v", id, issues)
			}
		}
		if _, ok := findIssue(issues, "ok", CodeOutOfMapVoid); ok {
			t.Fatalf("unexpected out_of_map_void for ok token")
		}
	})

	t.Run("custom MapBounds", func(t *testing.T) {
		opts := ValidateOptions{
			MapBounds: &WorldBounds{MinX: -5000, MaxX: 5000, MinY: -5000, MaxY: 5000},
		}
		step := StratStep{
			ID: "step-bounds",
			Tokens: []BoardToken{
				{ID: "oob", Kind: TokenAgent, X: 6000, Y: 0},
				{ID: "inside", Kind: TokenAgent, X: 4000, Y: -4000},
			},
		}
		issues := ValidateStep(step, opts)
		if _, ok := findIssue(issues, "oob", CodeOutOfMapVoid); !ok {
			t.Fatalf("expected out_of_map_void for oob, got %+v", issues)
		}
		if _, ok := findIssue(issues, "inside", CodeOutOfMapVoid); ok {
			t.Fatalf("unexpected issue for inside token")
		}
	})

	t.Run("WorldToUV outside unit square or !ok", func(t *testing.T) {
		opts := ValidateOptions{
			WorldToUV: func(x, y float64) (float64, float64, bool) {
				if x < -1000 {
					return 0, 0, false
				}
				return x / 10000.0, y / 10000.0, true
			},
		}
		step := StratStep{
			ID: "step-uv",
			Tokens: []BoardToken{
				{ID: "not-ok", Kind: TokenAgent, X: -2000, Y: 5000},
				{ID: "uv-gt1", Kind: TokenAgent, X: 12000, Y: 5000},
				{ID: "uv-ok", Kind: TokenAgent, X: 5000, Y: 5000},
			},
		}
		issues := ValidateStep(step, opts)
		if _, ok := findIssue(issues, "not-ok", CodeOutOfMapVoid); !ok {
			t.Fatalf("expected out_of_map_void for not-ok")
		}
		if _, ok := findIssue(issues, "uv-gt1", CodeOutOfMapVoid); !ok {
			t.Fatalf("expected out_of_map_void for uv-gt1")
		}
		if _, ok := findIssue(issues, "uv-ok", CodeOutOfMapVoid); ok {
			t.Fatalf("unexpected out_of_map_void for uv-ok")
		}
	})
}

func TestValidateStep_InsideSolidWall(t *testing.T) {
	// 128x128 mask with walkable floor in [32, 96) x [32, 96).
	// Tolerance for smokes/walls on 128x128 is 128/64 = 2 px.
	mask := makeWalkableMask(128, 32, 96)
	opts := ValidateOptions{
		WorldToUV:    unitWorldToUV,
		WalkableMask: mask,
	}

	pxToWorld := func(px int) float64 {
		return (float64(px) + 0.5) / 128.0 * 10000.0
	}

	step := StratStep{
		ID: "step-wall",
		Tokens: []BoardToken{
			// Agent strictly on walkable floor -> OK.
			{ID: "agent-ok", Kind: TokenAgent, X: pxToWorld(64), Y: pxToWorld(64)},
			// Agent 1 px outside walkable floor -> flagged (strict).
			{ID: "agent-wall", Kind: TokenAgent, X: pxToWorld(31), Y: pxToWorld(64)},
			// Deployable 1 px outside walkable floor -> flagged (strict).
			{ID: "deploy-wall", Kind: TokenAbility, Shape: ShapePoint, X: pxToWorld(31), Y: pxToWorld(64)},
			// Smoke 1 px outside walkable floor -> allowed by tolerance.
			{ID: "smoke-edge-ok", Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: 450, X: pxToWorld(31), Y: pxToWorld(64)},
			// Smoke deep inside solid wall -> flagged.
			{ID: "smoke-deep-wall", Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: 450, X: pxToWorld(10), Y: pxToWorld(10)},
			// Wall starting & ending in solid wall, crossing walkable middle -> allowed.
			{ID: "wall-cross-ok", Kind: TokenWall, Shape: ShapeWall, X: pxToWorld(10), Y: pxToWorld(64), EndX: pxToWorld(118), EndY: pxToWorld(64)},
			// Wall completely buried in solid wall -> flagged.
			{ID: "wall-buried", Kind: TokenWall, Shape: ShapeWall, X: pxToWorld(5), Y: pxToWorld(5), EndX: pxToWorld(20), EndY: pxToWorld(5)},
		},
	}

	issues := ValidateStep(step, opts)

	for _, id := range []string{"agent-wall", "deploy-wall", "smoke-deep-wall", "wall-buried"} {
		iss, ok := findIssue(issues, id, CodeInsideSolidWall)
		if !ok {
			t.Fatalf("expected %s for %s, got %+v", CodeInsideSolidWall, id, issues)
		}
		if iss.Severity != SeverityWarning || iss.SuggestedAction != ActionClampWalkable {
			t.Fatalf("expected warning/clamp_walkable for %s, got %+v", id, iss)
		}
	}
	for _, id := range []string{"agent-ok", "smoke-edge-ok", "wall-cross-ok"} {
		if _, ok := findIssue(issues, id, CodeInsideSolidWall); ok {
			t.Fatalf("unexpected %s for %s", CodeInsideSolidWall, id)
		}
	}
}

func TestValidateStep_InvalidRadius(t *testing.T) {
	step := StratStep{
		ID: "step-rad",
		Tokens: []BoardToken{
			{ID: "zero-smoke", Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: 0, X: 100, Y: 100},
			{ID: "neg-molly", Kind: TokenMolly, Shape: ShapeCircle, RadiusCm: -50, X: 200, Y: 200},
			{ID: "huge-circle", Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: 9999, X: 300, Y: 300},
			{ID: "nan-radius", Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: math.NaN(), X: 400, Y: 400},
			{ID: "ok-smoke", Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: 450, X: 500, Y: 500},
			{ID: "ok-agent", Kind: TokenAgent, X: 600, Y: 600},
		},
	}

	issues := ValidateStep(step, ValidateOptions{})
	for _, id := range []string{"zero-smoke", "neg-molly", "huge-circle"} {
		iss, ok := findIssue(issues, id, CodeInvalidRadius)
		if !ok || iss.Severity != SeverityWarning {
			t.Fatalf("expected warning invalid_radius for %s, got %+v", id, issues)
		}
	}
	if iss, ok := findIssue(issues, "nan-radius", CodeInvalidRadius); !ok || iss.Severity != SeverityError {
		t.Fatalf("expected error invalid_radius for nan-radius, got %+v", issues)
	}
	for _, id := range []string{"ok-smoke", "ok-agent"} {
		if _, ok := findIssue(issues, id, CodeInvalidRadius); ok {
			t.Fatalf("unexpected invalid_radius for %s", id)
		}
	}
}

func TestValidateStep_DegenerateTwoPoint(t *testing.T) {
	step := StratStep{
		ID: "step-2pt",
		Tokens: []BoardToken{
			{ID: "degen-wall", Kind: TokenWall, Shape: ShapeWall, X: 1000, Y: 2000, EndX: 1000, EndY: 2000},
			{ID: "degen-cone", Kind: TokenCone, Shape: ShapeCone, X: 500, Y: 500, EndX: 500.2, EndY: 500.2},
			{ID: "ok-wall", Kind: TokenWall, Shape: ShapeWall, X: 1000, Y: 2000, EndX: 2500, EndY: 2000},
		},
	}

	issues := ValidateStep(step, ValidateOptions{})
	for _, id := range []string{"degen-wall", "degen-cone"} {
		iss, ok := findIssue(issues, id, CodeDegenerateTwoPoint)
		if !ok || iss.Severity != SeverityWarning || iss.SuggestedAction != ActionReview {
			t.Fatalf("expected degenerate_two_point warning/review for %s, got %+v", id, issues)
		}
	}
	if _, ok := findIssue(issues, "ok-wall", CodeDegenerateTwoPoint); ok {
		t.Fatalf("unexpected degenerate_two_point for ok-wall")
	}
}

func TestValidateStep_OutOfCasterRange(t *testing.T) {
	step := StratStep{
		ID: "step-range",
		Tokens: []BoardToken{
			{ID: "kj", Kind: TokenAgent, Team: "defender", AgentID: "killjoy", X: 0, Y: 0},
			{ID: "astra", Kind: TokenAgent, Team: "defender", AgentID: "astra", X: 0, Y: 0},
			{ID: "omen", Kind: TokenAgent, Team: "attacker", AgentID: "omen", X: 0, Y: 0},
			// Non-global deployable 6000 cm away (> default 5500 cm) -> flagged.
			{ID: "alarm-far", Kind: TokenAbility, Team: "defender", AgentID: "killjoy", AbilityName: "Alarmbot", X: 6000, Y: 0},
			// Non-global deployable 3000 cm away -> OK.
			{ID: "alarm-near", Kind: TokenAbility, Team: "defender", AgentID: "killjoy", AbilityName: "Alarmbot", X: 3000, Y: 0},
			// Global ability (Astra Nebula) 9000 cm away -> OK.
			{ID: "astra-smoke", Kind: TokenSmoke, Team: "defender", AgentID: "astra", AbilityName: "Nebula", Shape: ShapeCircle, RadiusCm: 415, X: 9000, Y: 0},
			// Global ability (Omen Dark Cover) 8000 cm away -> OK.
			{ID: "omen-smoke", Kind: TokenSmoke, Team: "attacker", AgentID: "omen", AbilityName: "Dark Cover", Shape: ShapeCircle, RadiusCm: 410, X: 8000, Y: 0},
			// Ability whose caster is not in the step -> OK.
			{ID: "orphan-flash", Kind: TokenFlash, Team: "attacker", AgentID: "skye", AbilityName: "Guiding Light", X: 9000, Y: 9000},
		},
	}

	issues := ValidateStep(step, ValidateOptions{})
	if iss, ok := findIssue(issues, "alarm-far", CodeOutOfCasterRange); !ok || iss.Severity != SeverityWarning {
		t.Fatalf("expected out_of_caster_range for alarm-far, got %+v", issues)
	}
	for _, id := range []string{"alarm-near", "astra-smoke", "omen-smoke", "orphan-flash"} {
		if _, ok := findIssue(issues, id, CodeOutOfCasterRange); ok {
			t.Fatalf("unexpected out_of_caster_range for %s", id)
		}
	}

	// Tighter custom range flags alarm-near as well.
	tightIssues := ValidateStep(step, ValidateOptions{MaxLocalAbilityRangeCm: 2000})
	if _, ok := findIssue(tightIssues, "alarm-near", CodeOutOfCasterRange); !ok {
		t.Fatalf("expected out_of_caster_range for alarm-near under 2000 cm limit")
	}
}

func TestValidateStep_DuplicateAgentSlot(t *testing.T) {
	step := StratStep{
		ID: "step-dup",
		Tokens: []BoardToken{
			{ID: "atk-jett-1", Kind: TokenAgent, Team: "attacker", AgentID: "Jett", X: 100, Y: 100},
			{ID: "atk-jett-2", Kind: TokenAgent, Team: "attacker", AgentID: "jett", X: 200, Y: 200},
			{ID: "def-jett", Kind: TokenAgent, Team: "defender", AgentID: "Jett", X: 5000, Y: 5000},
			{ID: "atk-kayo-1", Kind: TokenAgent, Team: "attacker", Label: "KAY/O", X: 300, Y: 300},
			{ID: "atk-kayo-2", Kind: TokenAgent, Team: "attacker", AgentID: "kayo", X: 400, Y: 400},
		},
	}

	issues := ValidateStep(step, ValidateOptions{})
	if iss, ok := findIssue(issues, "atk-jett-2", CodeDuplicateAgentSlot); !ok || iss.Severity != SeverityWarning {
		t.Fatalf("expected duplicate_agent_slot for atk-jett-2, got %+v", issues)
	}
	if _, ok := findIssue(issues, "atk-kayo-2", CodeDuplicateAgentSlot); !ok {
		t.Fatalf("expected duplicate_agent_slot for atk-kayo-2, got %+v", issues)
	}
	for _, id := range []string{"atk-jett-1", "def-jett", "atk-kayo-1"} {
		if _, ok := findIssue(issues, id, CodeDuplicateAgentSlot); ok {
			t.Fatalf("unexpected duplicate_agent_slot for %s", id)
		}
	}
}

func TestValidateStep_BuyPhaseViolation(t *testing.T) {
	step := StratStep{
		ID: "step-buy",
		Tokens: []BoardToken{
			{ID: "atk-1", Kind: TokenAgent, Team: "attacker", AgentID: "jett", X: 1000, Y: 1000},
			{ID: "def-1", Kind: TokenAgent, Team: "defender", AgentID: "omen", X: 1200, Y: 1000},
			{ID: "def-far", Kind: TokenAgent, Team: "defender", AgentID: "sova", X: 8000, Y: 8000},
			{ID: "planted-spike", Kind: TokenSpike, X: 4000, Y: 4000},
		},
	}

	// Off during normal phase -> no buy_phase_violation.
	if issues := ValidateStep(step, ValidateOptions{IsBuyPhase: false}); hasIssueCode(issues, CodeBuyPhaseViolation) {
		t.Fatalf("unexpected buy_phase_violation when IsBuyPhase is false: %+v", issues)
	}

	// Enabled during buy phase -> flags spike and overlapping attacker/defender pair.
	issues := ValidateStep(step, ValidateOptions{IsBuyPhase: true})
	for _, id := range []string{"planted-spike", "atk-1", "def-1"} {
		iss, ok := findIssue(issues, id, CodeBuyPhaseViolation)
		if !ok || iss.Severity != SeverityWarning || iss.SuggestedAction != ActionReview {
			t.Fatalf("expected buy_phase_violation warning/review for %s, got %+v", id, issues)
		}
	}
	if _, ok := findIssue(issues, "def-far", CodeBuyPhaseViolation); ok {
		t.Fatalf("unexpected buy_phase_violation for def-far")
	}
}

func TestValidateBoard(t *testing.T) {
	if issues := ValidateBoard(nil, ValidateOptions{}); len(issues) != 0 {
		t.Fatalf("expected nil/empty issues for nil board, got %+v", issues)
	}

	board := &StratBoard{
		ID: "board-1",
		Steps: []StratStep{
			{
				ID: "s1",
				Tokens: []BoardToken{
					{ID: "bad-1", Kind: TokenAgent, X: math.NaN(), Y: 0},
				},
			},
			{
				ID: "s2",
				Tokens: []BoardToken{
					{ID: "bad-2", Kind: TokenWall, Shape: ShapeWall, X: 100, Y: 100, EndX: 100, EndY: 100},
				},
			},
		},
	}

	issues := ValidateBoard(board, ValidateOptions{})
	if len(issues) != 2 {
		t.Fatalf("expected 2 issues across 2 steps, got %d: %+v", len(issues), issues)
	}
	if issues[0].StepID != "s1" || issues[0].Code != CodeNonFiniteCoord {
		t.Fatalf("unexpected first issue: %+v", issues[0])
	}
	if issues[1].StepID != "s2" || issues[1].Code != CodeDegenerateTwoPoint {
		t.Fatalf("unexpected second issue: %+v", issues[1])
	}
}

func TestSanitizeStep(t *testing.T) {
	mask := makeWalkableMask(128, 32, 96)
	opts := ValidateOptions{
		WorldToUV:    unitWorldToUV,
		WalkableMask: mask,
	}

	orig := StratStep{
		ID:   "step-sanitize",
		Name: "Execute",
		Tokens: []BoardToken{
			{ID: "drop-nan", Kind: TokenAgent, X: math.NaN(), Y: 5000},
			{ID: "drop-oob", Kind: TokenAgent, X: 20000, Y: 5000},
			{ID: "keep-ok", Kind: TokenAgent, Team: "attacker", AgentID: "jett", X: 5000, Y: 5000},
			{ID: "keep-warn-wall", Kind: TokenAgent, Team: "defender", AgentID: "omen", X: 500, Y: 500},
			{ID: "keep-warn-degen", Kind: TokenWall, Shape: ShapeWall, X: 5000, Y: 5000, EndX: 5000, EndY: 5000},
		},
		Annotations: []session.TacticalAnnotation{
			{ID: "ann-1", Points: [][2]float64{{100, 100}, {200, 200}}},
		},
	}

	cleaned, warnings := SanitizeStep(orig, opts)

	// Input step must not be mutated.
	if len(orig.Tokens) != 5 {
		t.Fatalf("SanitizeStep mutated original step tokens: len=%d", len(orig.Tokens))
	}

	// Only the 2 SeverityError tokens should be dropped.
	if len(cleaned.Tokens) != 3 {
		t.Fatalf("expected 3 remaining tokens, got %d: %+v", len(cleaned.Tokens), cleaned.Tokens)
	}
	gotIDs := map[string]bool{}
	for _, tok := range cleaned.Tokens {
		gotIDs[tok.ID] = true
	}
	for _, want := range []string{"keep-ok", "keep-warn-wall", "keep-warn-degen"} {
		if !gotIDs[want] {
			t.Fatalf("expected token %s to remain after SanitizeStep", want)
		}
	}
	for _, dropped := range []string{"drop-nan", "drop-oob"} {
		if gotIDs[dropped] {
			t.Fatalf("expected token %s to be dropped by SanitizeStep", dropped)
		}
	}

	// Annotations preserved and deep-copied.
	if len(cleaned.Annotations) != 1 || cleaned.Annotations[0].ID != "ann-1" {
		t.Fatalf("expected annotations to be preserved, got %+v", cleaned.Annotations)
	}

	// Remaining issues should contain only warnings (no errors).
	for _, w := range warnings {
		if w.Severity != SeverityWarning {
			t.Fatalf("SanitizeStep returned non-warning issue: %+v", w)
		}
	}
	if _, ok := findIssue(warnings, "keep-warn-wall", CodeInsideSolidWall); !ok {
		t.Fatalf("expected inside_solid_wall warning for keep-warn-wall, got %+v", warnings)
	}
	if _, ok := findIssue(warnings, "keep-warn-degen", CodeDegenerateTwoPoint); !ok {
		t.Fatalf("expected degenerate_two_point warning for keep-warn-degen, got %+v", warnings)
	}
}
