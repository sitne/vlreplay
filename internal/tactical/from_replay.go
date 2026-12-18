package tactical

import (
	"errors"
	"fmt"
	"math"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/session"
)

const (
	defaultWallLengthCm   = 1200.0
	defaultConeLengthCm   = 900.0
	recentAbilityWindowMs = 3000
	plantMergeWindowMs    = 500
	trailWindowMs         = 6000
	trailStepMs           = 1500
	minTrailDistanceCm    = 250.0
	minTrailPointGapCm    = 50.0
	minFormationSpanCm    = 1200.0
	stackSideThresholdCm  = 1000.0
)

var defaultPhaseOffsetsSec = []float64{0, 10, 25}

// ReplayBoardOptions configures automatic StratBoard draft generation from one
// round of a replay.Bundle.
type ReplayBoardOptions struct {
	Title           string
	Side            string    // SideAttack, SideDefense, or SideBoth
	PhaseOffsetsSec []float64 // default {0, 10, 25} seconds after buy phase end
	IncludeTrails   bool      // add arrow annotations showing player movement over prior ~6s
	MapKey          string
	MapName         string
}

// ReplayBoardDraft holds the generated StratBoard together with round metadata
// derived from the replay bundle.
type ReplayBoardDraft struct {
	Board            *StratBoard
	RoundNumber      int
	FormationL2R     string
	StepTimestampsMs []int64
}

type phaseSample struct {
	tMs  int64
	name string
}

// BuildStratBoardFromReplay generates a multi-step StratBoard draft by sampling
// replay frame states at configured offsets after buy phase end (plus the Spike
// Plant moment when the round includes a plant).
func BuildStratBoardFromReplay(b *replay.Bundle, roundNum int, opts ReplayBoardOptions) (*ReplayBoardDraft, error) {
	if b == nil {
		return nil, errors.New("tactical: nil replay bundle")
	}
	if len(b.Rounds) == 0 {
		return nil, errors.New("tactical: replay bundle has no rounds")
	}

	roundIdx, ok := findRoundIndex(b.Rounds, roundNum)
	if !ok {
		return nil, fmt.Errorf("tactical: round %d not found in replay bundle", roundNum)
	}
	round := b.Rounds[roundIdx]

	side := normalizeSide(opts.Side)
	mapKey, mapName := resolveMapMeta(b.MapURL, opts.MapKey, opts.MapName)

	title := strings.TrimSpace(opts.Title)
	if title == "" {
		prefix := mapName
		if prefix == "" {
			prefix = "Replay"
		}
		title = fmt.Sprintf("%s R%d (%s)", prefix, round.RoundNumber, side)
	}

	phases := buildPhaseSamples(round, opts.PhaseOffsetsSec)

	board := NewStratBoard(title, mapKey, mapName, side)
	board.Steps = make([]StratStep, 0, len(phases))

	buyT := roundBuyEndMs(round)
	buyFrame := b.FrameStateAt(buyT)
	if buyFrame != nil {
		board.AttackComp, board.DefenseComp = extractComps(buyFrame.Players)
	}
	formation := formationForSide(buyFrame, side)

	stepTimestamps := make([]int64, 0, len(phases))
	for _, ph := range phases {
		frame := b.FrameStateAt(ph.tMs)
		if frame == nil {
			continue
		}
		step := StratStep{
			ID:          NewBoardID("step"),
			Name:        ph.name,
			Tokens:      []BoardToken{},
			Annotations: []session.TacticalAnnotation{},
		}

		// 1. Alive players.
		for _, p := range frame.Players {
			if !p.Alive || !p.Pose.Valid {
				continue
			}
			label := playerTokenLabel(p.Player)
			step.AddToken(BoardToken{
				Kind:    TokenAgent,
				Team:    p.Team,
				Label:   label,
				AgentID: p.Player.AgentUUID,
				Shape:   ShapePoint,
				X:       p.Pose.X,
				Y:       p.Pose.Y,
				Color:   AgentColor(p.Player.AgentName),
			})
		}

		// 2. Active spike.
		if tok, ok := spikeTokenFromFrame(frame.Spike); ok {
			step.AddToken(tok)
		}

		// 3. Active and recent abilities.
		abilityTokens := abilityTokensAt(b, round, frame, ph.tMs)
		for _, tok := range abilityTokens {
			step.AddToken(tok)
		}

		// 4. Optional movement trails over prior ~6s window.
		if opts.IncludeTrails {
			step.Annotations = buildMovementTrails(b, round, frame, ph.tMs)
		}

		board.Steps = append(board.Steps, step)
		stepTimestamps = append(stepTimestamps, ph.tMs)
	}

	NormalizeBoard(board)

	return &ReplayBoardDraft{
		Board:            board,
		RoundNumber:      round.RoundNumber,
		FormationL2R:     formation,
		StepTimestampsMs: stepTimestamps,
	}, nil
}

// ComputeFormationL2R classifies player X coordinates into three left-to-right
// lanes (left / mid / right) and returns an "L-M-R" formation string (e.g.
// "2-1-2", "1-3-1"). Returns "" when xs is empty.
func ComputeFormationL2R(xs []float64) string {
	valid := make([]float64, 0, len(xs))
	for _, x := range xs {
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			valid = append(valid, x)
		}
	}
	n := len(valid)
	if n == 0 {
		return ""
	}
	if n == 1 {
		switch {
		case valid[0] < -stackSideThresholdCm:
			return "1-0-0"
		case valid[0] > stackSideThresholdCm:
			return "0-0-1"
		default:
			return "0-1-0"
		}
	}

	minX, maxX := valid[0], valid[0]
	sum := 0.0
	for _, x := range valid {
		if x < minX {
			minX = x
		}
		if x > maxX {
			maxX = x
		}
		sum += x
	}

	span := maxX - minX
	if span < minFormationSpanCm {
		mean := sum / float64(n)
		switch {
		case mean < -stackSideThresholdCm:
			return fmt.Sprintf("%d-0-0", n)
		case mean > stackSideThresholdCm:
			return fmt.Sprintf("0-0-%d", n)
		default:
			return fmt.Sprintf("0-%d-0", n)
		}
	}

	leftCut := minX + span/3.0
	rightCut := minX + 2.0*span/3.0

	var left, mid, right int
	for _, x := range valid {
		switch {
		case x <= leftCut:
			left++
		case x <= rightCut:
			mid++
		default:
			right++
		}
	}
	return fmt.Sprintf("%d-%d-%d", left, mid, right)
}

func findRoundIndex(rounds []replay.Round, roundNum int) (int, bool) {
	for i := range rounds {
		if rounds[i].RoundNumber == roundNum {
			return i, true
		}
	}
	return -1, false
}

func resolveMapMeta(mapURL, mapKey, mapName string) (string, string) {
	key := strings.TrimSpace(mapKey)
	name := strings.TrimSpace(mapName)
	if key == "" && strings.TrimSpace(mapURL) != "" {
		base := path.Base(strings.ReplaceAll(strings.TrimSpace(mapURL), "\\", "/"))
		if base != "." && base != "/" {
			key = strings.ToLower(base)
		}
	}
	if name == "" && key != "" {
		name = strings.ToUpper(key[:1]) + key[1:]
	}
	return key, name
}

func roundBuyEndMs(r replay.Round) int64 {
	if r.BuyEndMs > 0 {
		return r.BuyEndMs
	}
	if r.StartMs > 0 {
		return r.StartMs
	}
	return r.ResetMs
}

func buildPhaseSamples(round replay.Round, offsets []float64) []phaseSample {
	if len(offsets) == 0 {
		offsets = defaultPhaseOffsetsSec
	}
	baseT := roundBuyEndMs(round)
	phases := make([]phaseSample, 0, len(offsets)+1)

	for _, sec := range offsets {
		if math.IsNaN(sec) || math.IsInf(sec, 0) {
			continue
		}
		tMs := baseT + int64(math.Round(sec*1000))
		if tMs < round.ResetMs {
			tMs = round.ResetMs
		}
		if round.EndMs > 0 && tMs > round.EndMs {
			if sec == 0 {
				tMs = round.EndMs
			} else {
				continue
			}
		}
		phases = append(phases, phaseSample{
			tMs:  tMs,
			name: formatOffsetPhaseName(sec),
		})
	}

	if round.PlantMs != nil {
		plantT := *round.PlantMs
		if plantT >= round.ResetMs && (round.EndMs <= 0 || plantT <= round.EndMs) {
			plantName := "Spike Plant"
			if round.PlantSite != nil && strings.TrimSpace(*round.PlantSite) != "" {
				plantName = fmt.Sprintf("Spike Plant (%s)", strings.TrimSpace(*round.PlantSite))
			}
			merged := false
			for i := range phases {
				diff := phases[i].tMs - plantT
				if diff < 0 {
					diff = -diff
				}
				if diff <= plantMergeWindowMs {
					phases[i].tMs = plantT
					phases[i].name = plantName
					merged = true
					break
				}
			}
			if !merged {
				phases = append(phases, phaseSample{
					tMs:  plantT,
					name: plantName,
				})
			}
		}
	}

	if len(phases) == 0 {
		phases = append(phases, phaseSample{tMs: baseT, name: "Buy End (0s)"})
	}

	sort.SliceStable(phases, func(i, j int) bool {
		return phases[i].tMs < phases[j].tMs
	})

	// Deduplicate identical timestamps while keeping the later/more specific name.
	dedup := phases[:0]
	for _, ph := range phases {
		if len(dedup) > 0 && dedup[len(dedup)-1].tMs == ph.tMs {
			if strings.HasPrefix(ph.name, "Spike Plant") {
				dedup[len(dedup)-1].name = ph.name
			}
			continue
		}
		dedup = append(dedup, ph)
	}
	return dedup
}

func formatOffsetPhaseName(sec float64) string {
	if sec == 0 {
		return "Buy End (0s)"
	}
	formatted := strconv.FormatFloat(sec, 'f', -1, 64)
	if sec > 0 {
		return "+" + formatted + "s"
	}
	return formatted + "s"
}

func extractComps(players []replay.PlayerLiveState) (attack, defense []string) {
	sorted := append([]replay.PlayerLiveState(nil), players...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Player.Slot < sorted[j].Player.Slot
	})
	for _, p := range sorted {
		name := strings.TrimSpace(p.Player.AgentName)
		if name == "" {
			continue
		}
		if p.Team == "attacker" {
			attack = append(attack, name)
		} else if p.Team == "defender" {
			defense = append(defense, name)
		}
	}
	return attack, defense
}

func formationForSide(frame *replay.FrameState, side string) string {
	if frame == nil {
		return ""
	}
	collect := func(wantTeam string) []float64 {
		xs := make([]float64, 0, 5)
		for _, p := range frame.Players {
			if !p.Alive || !p.Pose.Valid {
				continue
			}
			if p.Team == wantTeam {
				xs = append(xs, p.Pose.X)
			}
		}
		return xs
	}

	switch side {
	case SideAttack:
		return ComputeFormationL2R(collect("attacker"))
	case SideDefense:
		return ComputeFormationL2R(collect("defender"))
	default:
		if xs := collect("defender"); len(xs) > 0 {
			return ComputeFormationL2R(xs)
		}
		return ComputeFormationL2R(collect("attacker"))
	}
}

func playerTokenLabel(p replay.Player) string {
	if s := strings.TrimSpace(p.AgentName); s != "" {
		return s
	}
	if s := strings.TrimSpace(p.DeveloperName); s != "" {
		return s
	}
	if s := strings.TrimSpace(p.Subject); s != "" {
		return s
	}
	return fmt.Sprintf("P%d", p.Slot+1)
}

func spikeTokenFromFrame(spike replay.LiveSpikeState) (BoardToken, bool) {
	if len(spike.Pos) < 2 {
		return BoardToken{}, false
	}
	if spike.Status == replay.SpikeStatusDefused || spike.Status == replay.SpikeStatusExploded {
		return BoardToken{}, false
	}
	label := "Spike"
	if spike.Status == replay.SpikeStatusPlanted && spike.Site != nil && strings.TrimSpace(*spike.Site) != "" {
		label = fmt.Sprintf("Spike (%s)", strings.TrimSpace(*spike.Site))
	}
	return BoardToken{
		Kind:  TokenSpike,
		Shape: ShapePoint,
		Label: label,
		X:     spike.Pos[0],
		Y:     spike.Pos[1],
		Color: DefaultTokenColor(TokenSpike, ""),
	}, true
}

func abilityTokensAt(b *replay.Bundle, round replay.Round, frame *replay.FrameState, tMs int64) []BoardToken {
	playersBySlot := make(map[int]replay.PlayerLiveState, len(frame.Players))
	for _, p := range frame.Players {
		playersBySlot[p.Player.Slot] = p
	}

	seen := make(map[string]struct{}, len(frame.ActiveAbilities))
	out := make([]BoardToken, 0, len(frame.ActiveAbilities))

	// Active abilities from FrameState.
	for _, aa := range frame.ActiveAbilities {
		if aa.Instance.ID != "" {
			seen[aa.Instance.ID] = struct{}{}
		}
		if tok, ok := abilityToToken(aa.Instance, aa.Pos, aa.Yaw, aa.WallPoints, playersBySlot); ok {
			out = append(out, tok)
		}
	}

	// Recent abilities that closed within recentAbilityWindowMs before tMs.
	for i := range b.Abilities {
		ab := &b.Abilities[i]
		if ab.Round != round.Index || ab.SpawnMs > tMs || ab.CloseMs == nil {
			continue
		}
		if *ab.CloseMs >= tMs || tMs-*ab.CloseMs > recentAbilityWindowMs {
			continue
		}
		if ab.ID != "" {
			if _, dup := seen[ab.ID]; dup {
				continue
			}
			seen[ab.ID] = struct{}{}
		}
		pos, yaw, wallPts := recentAbilityGeometry(ab)
		if tok, ok := abilityToToken(*ab, pos, yaw, wallPts, playersBySlot); ok {
			out = append(out, tok)
		}
	}

	return out
}

func recentAbilityGeometry(ab *replay.AbilityInstance) (pos []float64, yaw *float64, wallPts [][]float64) {
	pos = ab.SpawnPos
	yaw = ab.SpawnYaw
	if len(ab.Tracks) > 0 {
		last := ab.Tracks[len(ab.Tracks)-1]
		pos = []float64{last.X, last.Y, last.Z}
		if last.Yaw != nil {
			yaw = last.Yaw
		}
	}
	if len(ab.WallPoints) > 0 {
		wallPts = make([][]float64, 0, len(ab.WallPoints))
		for _, wp := range ab.WallPoints {
			wallPts = append(wallPts, []float64{wp.X, wp.Y})
		}
	}
	return pos, yaw, wallPts
}

func abilityToToken(
	ab replay.AbilityInstance,
	pos []float64,
	yaw *float64,
	wallPts [][]float64,
	playersBySlot map[int]replay.PlayerLiveState,
) (BoardToken, bool) {
	var agentName, agentID, team string
	if ab.Slot != nil {
		if pl, ok := playersBySlot[*ab.Slot]; ok {
			agentName = pl.Player.AgentName
			agentID = pl.Player.AgentUUID
			team = pl.Team
		}
	}
	if team == "" && ab.Team != nil {
		team = *ab.Team
	}
	abilitySlot := ""
	if ab.AbilitySlot != nil {
		abilitySlot = *ab.AbilitySlot
	}

	spec := ResolveAbilitySpec(agentName, abilitySlot, ab.Name)
	kind := spec.Kind
	shape := spec.Shape

	// Refine from replay.AbilityInstance category/shape when ResolveAbilitySpec
	// fell back to the generic point badge or when explicit wall points exist.
	if kind == TokenAbility && shape == ShapePoint {
		switch strings.ToLower(strings.TrimSpace(ab.Category)) {
		case replay.CategorySmoke:
			kind = TokenSmoke
			shape = ShapeCircle
		case replay.CategoryWall:
			kind = TokenWall
			shape = ShapeWall
		case replay.CategoryMolly, replay.CategorySlow:
			kind = TokenMolly
			shape = ShapeCircle
		case replay.CategoryFlash:
			kind = TokenFlash
			shape = ShapeCone
		}
	}

	switch strings.ToLower(strings.TrimSpace(ab.Shape)) {
	case replay.ShapeWall, replay.ShapePolyline, replay.ShapeWave, replay.ShapeRect:
		shape = ShapeWall
		if kind == TokenAbility {
			kind = TokenWall
		}
	case replay.ShapeCone:
		shape = ShapeCone
		if kind == TokenAbility {
			kind = TokenCone
		}
	case replay.ShapeCircle, replay.ShapePulse:
		if shape == ShapePoint {
			shape = ShapeCircle
		}
	}
	if len(wallPts) >= 2 {
		shape = ShapeWall
		if kind == TokenAbility {
			kind = TokenWall
		}
	}

	// Starting coordinates.
	var x, y float64
	switch {
	case len(pos) >= 2:
		x, y = pos[0], pos[1]
	case len(wallPts) >= 1 && len(wallPts[0]) >= 2:
		x, y = wallPts[0][0], wallPts[0][1]
	default:
		return BoardToken{}, false
	}

	var endX, endY float64
	isTwoPt := shape == ShapeWall || shape == ShapeCone || kind == TokenWall || kind == TokenCone
	if isTwoPt {
		if len(wallPts) >= 2 && len(wallPts[0]) >= 2 && len(wallPts[len(wallPts)-1]) >= 2 {
			x, y = wallPts[0][0], wallPts[0][1]
			endX, endY = wallPts[len(wallPts)-1][0], wallPts[len(wallPts)-1][1]
		} else {
			lengthCm := ab.RadiusCm
			if lengthCm <= 0 {
				if shape == ShapeWall || kind == TokenWall {
					lengthCm = defaultWallLengthCm
				} else {
					lengthCm = defaultConeLengthCm
				}
			}
			dirYaw := yaw
			if dirYaw == nil {
				dirYaw = ab.SpawnYaw
			}
			if dirYaw != nil {
				rad := *dirYaw * math.Pi / 180.0
				endX = x + math.Cos(rad)*lengthCm
				endY = y + math.Sin(rad)*lengthCm
			} else if len(ab.Tracks) >= 2 {
				first := ab.Tracks[0]
				last := ab.Tracks[len(ab.Tracks)-1]
				dx, dy := last.X-first.X, last.Y-first.Y
				if d := math.Hypot(dx, dy); d > 1 {
					endX = x + (dx/d)*lengthCm
					endY = y + (dy/d)*lengthCm
				} else {
					endX = x + lengthCm
					endY = y
				}
			} else {
				endX = x + lengthCm
				endY = y
			}
		}
	}

	radiusCm := 0.0
	if shape == ShapeCircle || kind == TokenSmoke || kind == TokenMolly {
		radiusCm = ab.RadiusCm
		if radiusCm <= 0 {
			radiusCm = spec.RadiusCm
		}
		if radiusCm <= 0 && kind == TokenSmoke {
			radiusCm = DefaultSmokeRadiusCm
		}
		if radiusCm <= 0 && kind == TokenMolly {
			radiusCm = DefaultMollyRadiusCm
		}
	}

	color := ""
	if agentName != "" {
		color = AgentColor(agentName)
	} else if strings.TrimSpace(ab.Color) != "" {
		color = strings.TrimSpace(ab.Color)
	} else if spec.Color != "" {
		color = spec.Color
	} else {
		color = DefaultTokenColor(kind, team)
	}

	label := strings.TrimSpace(ab.Name)
	if label == "" {
		label = spec.ShortBadge
	}

	return BoardToken{
		Kind:        kind,
		Team:        team,
		Label:       label,
		AgentID:     agentID,
		AbilitySlot: abilitySlot,
		AbilityName: ab.Name,
		Shape:       shape,
		X:           x,
		Y:           y,
		EndX:        endX,
		EndY:        endY,
		RadiusCm:    radiusCm,
		Color:       color,
		LOSOccluded: ab.LOSOccluded || spec.LOSOccluded,
	}, true
}

func buildMovementTrails(b *replay.Bundle, round replay.Round, frame *replay.FrameState, tMs int64) []session.TacticalAnnotation {
	startT := tMs - trailWindowMs
	if startT < round.ResetMs {
		startT = round.ResetMs
	}
	if startT >= tMs {
		return []session.TacticalAnnotation{}
	}

	// Build sample timestamps from startT to tMs inclusive.
	var times []int64
	for ts := startT; ts < tMs; ts += trailStepMs {
		times = append(times, ts)
	}
	times = append(times, tMs)

	sampled := make([][]replay.Pose, len(times))
	for i, ts := range times {
		sampled[i] = b.PoseAtMs(round.Index, ts)
	}

	anns := make([]session.TacticalAnnotation, 0, len(frame.Players))
	for _, p := range frame.Players {
		if !p.Alive || !p.Pose.Valid || p.Player.Slot < 0 || p.Player.Slot >= 10 {
			continue
		}
		pts := make([][2]float64, 0, len(times))
		for _, poses := range sampled {
			pose := poses[p.Player.Slot]
			if !pose.Valid {
				continue
			}
			pt := [2]float64{pose.X, pose.Y}
			if len(pts) > 0 {
				prev := pts[len(pts)-1]
				if math.Hypot(pt[0]-prev[0], pt[1]-prev[1]) < minTrailPointGapCm {
					continue
				}
			}
			pts = append(pts, pt)
		}
		if len(pts) < 2 {
			continue
		}
		first, last := pts[0], pts[len(pts)-1]
		if math.Hypot(last[0]-first[0], last[1]-first[1]) < minTrailDistanceCm {
			continue
		}
		ann := session.TacticalAnnotation{
			ID:     NewBoardID("ann"),
			Kind:   KindArrow,
			Color:  AgentColor(p.Player.AgentName),
			Points: pts,
			V:      session.AnnotationVersion,
			Width:  float64(ArrowWidth),
			Style: &session.AnnotationStyle{
				Dash:     session.DashDashed,
				StartCap: session.CapNone,
				EndCap:   session.CapArrow,
			},
		}
		session.NormalizeAnnotation(&ann)
		anns = append(anns, ann)
	}
	return anns
}
