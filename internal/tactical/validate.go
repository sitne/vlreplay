package tactical

import (
	"fmt"
	"image"
	"math"
	"strings"

	"github.com/sitne/vlreplay/internal/session"
)

// ValidationSeverity classifies the impact of a tactical board validation issue.
type ValidationSeverity string

const (
	SeverityError   ValidationSeverity = "error"
	SeverityWarning ValidationSeverity = "warning"
)

// Suggested remediation actions for ValidationIssue.SuggestedAction.
const (
	ActionDrop          = "drop"
	ActionClampWalkable = "clamp_walkable"
	ActionReview        = "review"
)

// Machine-readable issue codes emitted by ValidateStep / ValidateBoard.
const (
	CodeNonFiniteCoord     = "non_finite_coord"
	CodeOutOfMapVoid       = "out_of_map_void"
	CodeInsideSolidWall    = "inside_solid_wall"
	CodeInvalidRadius      = "invalid_radius"
	CodeDegenerateTwoPoint = "degenerate_two_point"
	CodeOutOfCasterRange   = "out_of_caster_range"
	CodeDuplicateAgentSlot = "duplicate_agent_slot"
	CodeBuyPhaseViolation  = "buy_phase_violation"
)

// Physical and VALORANT game-rule defaults in world centimetres.
const (
	DefaultMaxWorldCoordCm     = 100000.0
	DefaultMaxLocalAbilityCm   = 5500.0
	MaxValidRadiusCm           = 6000.0
	MinDegenerateTwoPointCm    = 1.0
	BuyPhaseEnemyOverlapDistCm = 1200.0
)

// ValidationIssue describes one physical or VALORANT game-rule anomaly found on
// a StratStep or StratBoard.
type ValidationIssue struct {
	StepID          string             `json:"stepId"`
	TokenID         string             `json:"tokenId,omitempty"`
	Code            string             `json:"code"`
	Message         string             `json:"message"`
	Severity        ValidationSeverity `json:"severity"`
	SuggestedAction string             `json:"suggestedAction"`
}

// WorldBounds is an optional axis-aligned bounding box in VALORANT world cm.
type WorldBounds struct {
	MinX float64
	MaxX float64
	MinY float64
	MaxY float64
}

// Contains reports whether (x, y) lies within the closed bounding box.
func (b WorldBounds) Contains(x, y float64) bool {
	return x >= b.MinX && x <= b.MaxX && y >= b.MinY && y <= b.MaxY
}

// ValidateOptions configures map bounds, minimap walkability, buy-phase rules,
// and local ability range checks.
type ValidateOptions struct {
	// MapBounds is an optional world-cm bounding box. When both MapBounds and
	// WorldToUV are nil, coordinates are checked against ±100000 cm.
	MapBounds *WorldBounds

	// WorldToUV maps world cm (x, y) to normalized minimap UV coordinates in
	// [0, 1] x [0, 1]. Required to evaluate WalkableMask.
	WorldToUV func(x, y float64) (u, v float64, ok bool)

	// WalkableMask is an optional map minimap alpha image where alpha == 0
	// indicates out-of-map void or solid wall. Area utility (smokes, walls,
	// mollies) gets a small pixel tolerance for partial wall overlap; agents,
	// spike, and point deployables are checked strictly.
	WalkableMask image.Image

	// IsBuyPhase enables pre-round buy-phase checks (attacker/defender overlap
	// and post-plant tokens such as a planted spike).
	IsBuyPhase bool

	// MaxLocalAbilityRangeCm caps the distance from a caster agent token to its
	// non-global deployables/flashes in the same step. Defaults to 5500 cm when
	// <= 0.
	MaxLocalAbilityRangeCm float64
}

// ValidateBoard validates every step in board and returns all issues in order.
func ValidateBoard(board *StratBoard, opts ValidateOptions) []ValidationIssue {
	if board == nil {
		return nil
	}
	var issues []ValidationIssue
	for _, step := range board.Steps {
		issues = append(issues, ValidateStep(step, opts)...)
	}
	return issues
}

// ValidateStep validates all tokens in a single StratStep against physical
// bounds, minimap walkability, geometry sanity, and VALORANT game rules.
func ValidateStep(step StratStep, opts ValidateOptions) []ValidationIssue {
	issues, _ := validateStepDetailed(step, opts)
	return issues
}

// SanitizeStep drops tokens that triggered SeverityError issues (such as
// non-finite coordinates or out-of-map void positions) and returns a cleaned
// copy of the step alongside the remaining warnings.
func SanitizeStep(step StratStep, opts ValidateOptions) (StratStep, []ValidationIssue) {
	_, dropIdx := validateStepDetailed(step, opts)

	kept := make([]BoardToken, 0, len(step.Tokens))
	for i, tok := range step.Tokens {
		if dropIdx[i] {
			continue
		}
		kept = append(kept, tok)
	}

	out := StratStep{
		ID:     step.ID,
		Name:   step.Name,
		Notes:  step.Notes,
		Tokens: CloneTokens(kept),
	}
	if step.Annotations != nil {
		out.Annotations = make([]session.TacticalAnnotation, len(step.Annotations))
		for i, a := range step.Annotations {
			cp := a
			if a.Points != nil {
				cp.Points = append([][2]float64(nil), a.Points...)
			}
			if a.Style != nil {
				st := *a.Style
				cp.Style = &st
			}
			out.Annotations[i] = cp
		}
	}

	remainingIssues, _ := validateStepDetailed(out, opts)
	warnings := make([]ValidationIssue, 0, len(remainingIssues))
	for _, iss := range remainingIssues {
		if iss.Severity == SeverityWarning {
			warnings = append(warnings, iss)
		}
	}
	return out, warnings
}

func validateStepDetailed(step StratStep, opts ValidateOptions) ([]ValidationIssue, map[int]bool) {
	var issues []ValidationIssue
	dropIdx := make(map[int]bool)

	maxRange := opts.MaxLocalAbilityRangeCm
	if maxRange <= 0 {
		maxRange = DefaultMaxLocalAbilityCm
	}

	type casterPos struct {
		team     string
		agentKey string
		x, y     float64
	}
	var casters []casterPos
	for _, tok := range step.Tokens {
		if tok.Kind != TokenAgent {
			continue
		}
		if !isFinite(tok.X) || !isFinite(tok.Y) {
			continue
		}
		key := canonicalAgentKey(tok)
		if key == "" {
			continue
		}
		casters = append(casters, casterPos{
			team:     normalizeTeamKey(tok.Team),
			agentKey: key,
			x:        tok.X,
			y:        tok.Y,
		})
	}

	seenAgentSlots := make(map[string]bool)

	// Per-token physical and rule checks.
	for i, tok := range step.Tokens {
		// 1. Finite coordinate check.
		coordsFinite := isFinite(tok.X) && isFinite(tok.Y)
		if tok.IsTwoPoint() {
			coordsFinite = coordsFinite && isFinite(tok.EndX) && isFinite(tok.EndY)
		}
		if !coordsFinite {
			issues = append(issues, ValidationIssue{
				StepID:          step.ID,
				TokenID:         tok.ID,
				Code:            CodeNonFiniteCoord,
				Message:         fmt.Sprintf("token %q has non-finite coordinates", tok.ID),
				Severity:        SeverityError,
				SuggestedAction: ActionDrop,
			})
			dropIdx[i] = true
			continue
		}

		// 2. Radius sanity check.
		if iss, isErr, bad := checkTokenRadius(step.ID, tok); bad {
			issues = append(issues, iss)
			if isErr {
				dropIdx[i] = true
			}
		}

		// 3. Degenerate two-point check (wall / cone with start == end).
		if tok.IsTwoPoint() {
			if math.Hypot(tok.EndX-tok.X, tok.EndY-tok.Y) < MinDegenerateTwoPointCm {
				issues = append(issues, ValidationIssue{
					StepID:          step.ID,
					TokenID:         tok.ID,
					Code:            CodeDegenerateTwoPoint,
					Message:         fmt.Sprintf("two-point token %q (%s) has identical start and end points", tok.ID, tok.Kind),
					Severity:        SeverityWarning,
					SuggestedAction: ActionReview,
				})
			}
		}

		// 4. Map bounds / out-of-map void check.
		u, v, eu, ev, hasUV, outOfBounds := checkTokenBounds(tok, opts)
		if outOfBounds {
			issues = append(issues, ValidationIssue{
				StepID:          step.ID,
				TokenID:         tok.ID,
				Code:            CodeOutOfMapVoid,
				Message:         fmt.Sprintf("token %q at (%.1f, %.1f) is outside valid map bounds", tok.ID, tok.X, tok.Y),
				Severity:        SeverityError,
				SuggestedAction: ActionDrop,
			})
			dropIdx[i] = true
			continue
		}

		// 5. Walkable mask / solid wall check.
		if opts.WalkableMask != nil && hasUV {
			if !isTokenWalkable(opts.WalkableMask, tok, u, v, eu, ev) {
				issues = append(issues, ValidationIssue{
					StepID:          step.ID,
					TokenID:         tok.ID,
					Code:            CodeInsideSolidWall,
					Message:         fmt.Sprintf("token %q (%s) lies inside a solid wall or unwalkable void", tok.ID, tok.Kind),
					Severity:        SeverityWarning,
					SuggestedAction: ActionClampWalkable,
				})
			}
		}

		// 6. Duplicate agent slot check (same team + same agent).
		if tok.Kind == TokenAgent {
			if key := canonicalAgentKey(tok); key != "" {
				slotKey := normalizeTeamKey(tok.Team) + "|" + key
				if seenAgentSlots[slotKey] {
					issues = append(issues, ValidationIssue{
						StepID:          step.ID,
						TokenID:         tok.ID,
						Code:            CodeDuplicateAgentSlot,
						Message:         fmt.Sprintf("duplicate agent slot %q on team %q", key, normalizeTeamKey(tok.Team)),
						Severity:        SeverityWarning,
						SuggestedAction: ActionReview,
					})
				} else {
					seenAgentSlots[slotKey] = true
				}
			}
		}

		// 7. Caster range check for non-global deployables/flashes/local abilities.
		if tok.Kind != TokenAgent && tok.Kind != TokenSpike && !isGlobalAbility(tok) {
			if agentKey := canonicalAbilityCasterKey(tok); agentKey != "" {
				tokTeam := normalizeTeamKey(tok.Team)
				minDist := math.Inf(1)
				matchedCaster := false
				for _, c := range casters {
					if c.agentKey != agentKey {
						continue
					}
					if tokTeam != "" && c.team != "" && tokTeam != c.team {
						continue
					}
					d := math.Hypot(tok.X-c.x, tok.Y-c.y)
					if d < minDist {
						minDist = d
						matchedCaster = true
					}
				}
				if matchedCaster && minDist > maxRange {
					issues = append(issues, ValidationIssue{
						StepID:          step.ID,
						TokenID:         tok.ID,
						Code:            CodeOutOfCasterRange,
						Message:         fmt.Sprintf("ability token %q is %.0f cm from caster %q (max %.0f cm)", tok.ID, minDist, agentKey, maxRange),
						Severity:        SeverityWarning,
						SuggestedAction: ActionReview,
					})
				}
			}
		}

		// 8a. Buy-phase post-plant token check (spike).
		if opts.IsBuyPhase && tok.Kind == TokenSpike {
			issues = append(issues, ValidationIssue{
				StepID:          step.ID,
				TokenID:         tok.ID,
				Code:            CodeBuyPhaseViolation,
				Message:         fmt.Sprintf("spike token %q cannot be planted during buy phase", tok.ID),
				Severity:        SeverityWarning,
				SuggestedAction: ActionReview,
			})
		}
	}

	// 8b. Buy-phase attacker/defender overlap check.
	if opts.IsBuyPhase {
		flaggedOverlap := make(map[int]bool)
		for i := 0; i < len(step.Tokens); i++ {
			if dropIdx[i] || step.Tokens[i].Kind != TokenAgent {
				continue
			}
			teamI := normalizeTeamKey(step.Tokens[i].Team)
			if teamI != "attacker" && teamI != "defender" {
				continue
			}
			for j := i + 1; j < len(step.Tokens); j++ {
				if dropIdx[j] || step.Tokens[j].Kind != TokenAgent {
					continue
				}
				teamJ := normalizeTeamKey(step.Tokens[j].Team)
				if teamJ != "attacker" && teamJ != "defender" || teamI == teamJ {
					continue
				}
				dist := math.Hypot(step.Tokens[i].X-step.Tokens[j].X, step.Tokens[i].Y-step.Tokens[j].Y)
				if dist < BuyPhaseEnemyOverlapDistCm {
					for _, idx := range []int{i, j} {
						if flaggedOverlap[idx] {
							continue
						}
						flaggedOverlap[idx] = true
						issues = append(issues, ValidationIssue{
							StepID:          step.ID,
							TokenID:         step.Tokens[idx].ID,
							Code:            CodeBuyPhaseViolation,
							Message:         fmt.Sprintf("agent token %q overlaps opposing team during buy phase (%.0f cm apart)", step.Tokens[idx].ID, dist),
							Severity:        SeverityWarning,
							SuggestedAction: ActionReview,
						})
					}
				}
			}
		}
	}

	return issues, dropIdx
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func checkTokenRadius(stepID string, tok BoardToken) (ValidationIssue, bool, bool) {
	if !isFinite(tok.RadiusCm) {
		return ValidationIssue{
			StepID:          stepID,
			TokenID:         tok.ID,
			Code:            CodeInvalidRadius,
			Message:         fmt.Sprintf("token %q has non-finite radius", tok.ID),
			Severity:        SeverityError,
			SuggestedAction: ActionDrop,
		}, true, true
	}
	if tok.RadiusCm < 0 {
		return ValidationIssue{
			StepID:          stepID,
			TokenID:         tok.ID,
			Code:            CodeInvalidRadius,
			Message:         fmt.Sprintf("token %q has negative radius %.1f cm", tok.ID, tok.RadiusCm),
			Severity:        SeverityWarning,
			SuggestedAction: ActionReview,
		}, false, true
	}
	isArea := tok.Shape == ShapeCircle || tok.Kind == TokenSmoke || tok.Kind == TokenMolly
	if isArea && tok.RadiusCm <= 0 {
		return ValidationIssue{
			StepID:          stepID,
			TokenID:         tok.ID,
			Code:            CodeInvalidRadius,
			Message:         fmt.Sprintf("area token %q (%s) must have positive radius", tok.ID, tok.Kind),
			Severity:        SeverityWarning,
			SuggestedAction: ActionReview,
		}, false, true
	}
	if tok.RadiusCm > MaxValidRadiusCm {
		return ValidationIssue{
			StepID:          stepID,
			TokenID:         tok.ID,
			Code:            CodeInvalidRadius,
			Message:         fmt.Sprintf("token %q radius %.1f cm exceeds max valid radius %.0f cm", tok.ID, tok.RadiusCm, MaxValidRadiusCm),
			Severity:        SeverityWarning,
			SuggestedAction: ActionReview,
		}, false, true
	}
	return ValidationIssue{}, false, false
}

func checkTokenBounds(tok BoardToken, opts ValidateOptions) (u, v, eu, ev float64, hasUV, outOfBounds bool) {
	if opts.WorldToUV != nil {
		var ok bool
		u, v, ok = opts.WorldToUV(tok.X, tok.Y)
		if !ok || !isFinite(u) || !isFinite(v) || u < 0 || u > 1 || v < 0 || v > 1 {
			return 0, 0, 0, 0, false, true
		}
		if tok.IsTwoPoint() {
			var eok bool
			eu, ev, eok = opts.WorldToUV(tok.EndX, tok.EndY)
			if !eok || !isFinite(eu) || !isFinite(ev) || eu < 0 || eu > 1 || ev < 0 || ev > 1 {
				return 0, 0, 0, 0, false, true
			}
		}
		hasUV = true
	}

	if opts.MapBounds != nil {
		if !opts.MapBounds.Contains(tok.X, tok.Y) {
			return u, v, eu, ev, hasUV, true
		}
		if tok.IsTwoPoint() && !opts.MapBounds.Contains(tok.EndX, tok.EndY) {
			return u, v, eu, ev, hasUV, true
		}
	}

	if opts.WorldToUV == nil && opts.MapBounds == nil {
		if math.Abs(tok.X) > DefaultMaxWorldCoordCm || math.Abs(tok.Y) > DefaultMaxWorldCoordCm {
			return 0, 0, 0, 0, false, true
		}
		if tok.IsTwoPoint() && (math.Abs(tok.EndX) > DefaultMaxWorldCoordCm || math.Abs(tok.EndY) > DefaultMaxWorldCoordCm) {
			return 0, 0, 0, 0, false, true
		}
	}

	return u, v, eu, ev, hasUV, false
}

func isTokenWalkable(mask image.Image, tok BoardToken, u, v, eu, ev float64) bool {
	bounds := mask.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return true
	}

	// Area utility (smokes, walls, mollies) may legitimately clip into walls;
	// agents, spike, and point deployables are evaluated strictly.
	allowsWallOverlap := tok.Kind == TokenSmoke || tok.Kind == TokenWall ||
		tok.Kind == TokenMolly || tok.Shape == ShapeWall

	tolPx := 0
	if allowsWallOverlap {
		minDim := w
		if h < minDim {
			minDim = h
		}
		tolPx = minDim / 64
		if tolPx < 1 {
			tolPx = 1
		}
		if tolPx > 6 {
			tolPx = 6
		}
	}

	if tok.IsTwoPoint() && allowsWallOverlap {
		// A wall is valid as long as at least one sample along its span touches
		// walkable space (walls routinely start or terminate inside solid geometry).
		const samples = 5
		for s := 0; s < samples; s++ {
			t := float64(s) / float64(samples-1)
			su := u + (eu-u)*t
			sv := v + (ev-v)*t
			if uvWalkableWithTolerance(mask, su, sv, tolPx) {
				return true
			}
		}
		return false
	}

	return uvWalkableWithTolerance(mask, u, v, tolPx)
}

func uvWalkableWithTolerance(mask image.Image, u, v float64, tolPx int) bool {
	bounds := mask.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return true
	}
	px := bounds.Min.X + int(math.Floor(u*float64(w)))
	py := bounds.Min.Y + int(math.Floor(v*float64(h)))
	if px >= bounds.Max.X {
		px = bounds.Max.X - 1
	}
	if py >= bounds.Max.Y {
		py = bounds.Max.Y - 1
	}
	if px < bounds.Min.X {
		px = bounds.Min.X
	}
	if py < bounds.Min.Y {
		py = bounds.Min.Y
	}

	if tolPx <= 0 {
		return pixelWalkable(mask, px, py)
	}

	tolSq := tolPx * tolPx
	for dy := -tolPx; dy <= tolPx; dy++ {
		ny := py + dy
		if ny < bounds.Min.Y || ny >= bounds.Max.Y {
			continue
		}
		for dx := -tolPx; dx <= tolPx; dx++ {
			if dx*dx+dy*dy > tolSq {
				continue
			}
			nx := px + dx
			if nx < bounds.Min.X || nx >= bounds.Max.X {
				continue
			}
			if pixelWalkable(mask, nx, ny) {
				return true
			}
		}
	}
	return false
}

func pixelWalkable(mask image.Image, x, y int) bool {
	_, _, _, a := mask.At(x, y).RGBA()
	return a > 0
}

func normalizeTeamKey(team string) string {
	switch strings.ToLower(strings.TrimSpace(team)) {
	case "attacker", "attack", "atk", "red":
		return "attacker"
	case "defender", "defense", "def", "blue":
		return "defender"
	default:
		return strings.ToLower(strings.TrimSpace(team))
	}
}

func canonicalAgentKey(tok BoardToken) string {
	if k := normalizeAgentColorKey(tok.AgentID); k != "" {
		return k
	}
	return normalizeAgentColorKey(tok.Label)
}

func canonicalAbilityCasterKey(tok BoardToken) string {
	return normalizeAgentColorKey(tok.AgentID)
}

func isGlobalAbility(tok BoardToken) bool {
	ab := strings.ToLower(strings.TrimSpace(tok.AbilityName))
	ag := normalizeAgentColorKey(tok.AgentID)
	sl := strings.ToLower(strings.TrimSpace(tok.AbilitySlot))

	// Astra places stars and activates abilities globally from Astral Form.
	if ag == "astra" {
		return true
	}

	// Known global or cross-map abilities.
	switch {
	case containsAny(ab,
		"nebula", "ネビュラ",
		"gravity well", "グラビティウェル",
		"nova pulse", "ノヴァパルス",
		"cosmic divide", "コズミックディバイド",
		"dark cover", "ダークカヴァー",
		"from the shadows", "フロム・ザ・シャドウズ",
		"sky smoke", "スカイスモーク",
		"orbital strike", "オービタルストライク",
		"toxic screen", "トキシックスクリーン",
		"high tide", "ハイタイド",
		"recon bolt", "リコンボルト",
		"hunter's fury", "ハンターズフューリー",
		"guided salvo", "ガイデッドサルヴォ",
		"armageddon", "アルマゲドン",
	):
		return true
	case ag == "omen" && (sl == "ability2" || sl == "ultimate"):
		return true
	case ag == "brimstone" && (sl == "ability2" || sl == "ultimate"):
		return true
	case ag == "viper" && sl == "ability2":
		return true
	case ag == "harbor" && sl == "ability2":
		return true
	}
	return false
}
