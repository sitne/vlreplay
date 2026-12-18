package vodreplay

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/replay"
)

const (
	abilityFusionDropLookbackMs  = int64(500)
	abilityFusionDropLookaheadMs = int64(2500)
	abilityFusionLocalRangeCm    = 4500.0
	abilityFusionMaxPoseGapMs    = int64(5000)
	abilityFusionInterpGapMs     = int64(2000)
)

// PlayerPoseSample is a player's world-space position (cm), facing yaw
// (degrees), and alive state at a point on the replay timeline.
type PlayerPoseSample struct {
	TMs   int64
	Slot  int
	Agent string
	Team  string
	X     float64
	Y     float64
	Yaw   float64
	Alive bool
}

// FusedChargeDrop represents a Side-HUD ability charge decrement event.
type FusedChargeDrop struct {
	TMs         int64
	Slot        int
	Agent       string
	Team        string
	AbilitySlot string
	AbilityID   string
	AbilityName string
	Category    string
	PrevCharges int
	Charges     int
}

// FusedUtilityInput represents a clustered minimap utility observation in
// world centimetres.
type FusedUtilityInput struct {
	StartMs    int64
	EndMs      int64
	X          float64
	Y          float64
	RadiusCm   float64
	Team       string
	Category   string
	Shape      string
	AgentHint  string
	Name       string
	Color      string
	Yaw        *float64
	WallPoints []replay.AbilityTrackPoint
}

// FuseAbilities combines Side-HUD ability charge drops, clustered minimap
// utilities, and player pose/view-cone samples into replay.AbilityInstance
// records and replay.AbilityChargeChange events.
func FuseAbilities(
	rounds []replay.Round,
	players []replay.Player,
	poses []PlayerPoseSample,
	drops []FusedChargeDrop,
	utils []FusedUtilityInput,
) ([]replay.AbilityInstance, []replay.AbilityChargeChange) {
	instances := []replay.AbilityInstance{}
	chargeChanges := buildAbilityChargeChanges(drops)
	if len(drops) == 0 && len(utils) == 0 {
		return instances, chargeChanges
	}

	playerBySlot := make(map[int]replay.Player, len(players))
	for _, pl := range players {
		playerBySlot[pl.Slot] = pl
	}

	posesBySlot := indexPlayerPoses(poses)
	hasAnyPoses := len(poses) > 0

	sortedDrops := make([]FusedChargeDrop, len(drops))
	copy(sortedDrops, drops)
	sort.SliceStable(sortedDrops, func(i, j int) bool {
		if sortedDrops[i].TMs != sortedDrops[j].TMs {
			return sortedDrops[i].TMs < sortedDrops[j].TMs
		}
		return sortedDrops[i].Slot < sortedDrops[j].Slot
	})

	sortedUtils := make([]FusedUtilityInput, len(utils))
	copy(sortedUtils, utils)
	sort.SliceStable(sortedUtils, func(i, j int) bool {
		return sortedUtils[i].StartMs < sortedUtils[j].StartMs
	})

	usedDrop := make([]bool, len(sortedDrops))

	// Pass 1: Match each minimap utility to the best eligible charge drop.
	for _, util := range sortedUtils {
		rd, hasRound := findRoundForMs(rounds, util.StartMs)
		roundIdx := 0
		if hasRound {
			roundIdx = rd.Index
		}

		utilTeam := normalizeFusionTeam(util.Team)
		utilCat := normalizeFusionCategory(util.Category, util.Name)
		if utilCat == "" {
			utilCat = replay.CategorySmoke
		}
		agentHint := normalizedAgentKey(util.AgentHint)

		bestIdx := -1
		bestScore := math.Inf(1)
		var bestPose PlayerPoseSample
		var bestHasPose bool
		var bestAgent string
		var bestTeam string

		for j, drop := range sortedDrops {
			if usedDrop[j] {
				continue
			}
			// Temporal window: drop.TMs - 500ms <= util.StartMs <= drop.TMs + 2500ms.
			if util.StartMs < drop.TMs-abilityFusionDropLookbackMs || util.StartMs > drop.TMs+abilityFusionDropLookaheadMs {
				continue
			}

			dropCat := normalizeFusionCategory(drop.Category, drop.AbilityName)
			if !fusionCategoriesCompatible(dropCat, utilCat) {
				continue
			}

			pose, hasPose := samplePlayerPose(posesBySlot[drop.Slot], drop.TMs)
			if hasPose && !pose.Alive {
				continue
			}

			dropAgent := resolveDropAgent(drop, pose, hasPose, playerBySlot)
			if agentHint != "" && dropAgent != "" && !fusionAgentMatches(dropAgent, agentHint) {
				continue
			}

			dropTeam := resolveDropTeam(drop, pose, hasPose, playerBySlot, rd, hasRound)
			if utilTeam != "" && dropTeam != "" && utilTeam != dropTeam {
				continue
			}

			globalSmoke := isGlobalSmokeCast(dropAgent, utilCat)
			dist := 0.0
			if !globalSmoke {
				if hasPose {
					dist = math.Hypot(pose.X-util.X, pose.Y-util.Y)
					if dist > abilityFusionLocalRangeCm {
						continue
					}
				} else if hasAnyPoses {
					// Poses were provided for the match, but this caster has no
					// valid pose near the drop time to verify local cast range.
					continue
				}
			}

			dt := util.StartMs - drop.TMs
			score := float64(absI64(dt))
			if dt < 0 {
				score += 200.0
			}
			if !globalSmoke && hasPose {
				score += dist * 0.25
			}
			if dropCat != "" && dropCat == utilCat {
				score -= 500.0
			}
			if agentHint != "" && dropAgent != "" && fusionAgentMatches(dropAgent, agentHint) {
				score -= 300.0
			}

			if score < bestScore {
				bestScore = score
				bestIdx = j
				bestPose = pose
				bestHasPose = hasPose
				bestAgent = dropAgent
				bestTeam = dropTeam
			}
		}

		shape := normalizeFusionShape(util.Shape, utilCat)
		teamStr := utilTeam
		var slotPtr *int
		var abilitySlotPtr *string
		name := strings.TrimSpace(util.Name)
		casterAgent := agentHint

		if bestIdx >= 0 {
			usedDrop[bestIdx] = true
			drop := sortedDrops[bestIdx]
			slotCopy := drop.Slot
			slotPtr = &slotCopy
			if teamStr == "" {
				teamStr = bestTeam
			}
			if bestAgent != "" {
				casterAgent = bestAgent
			}
			if name == "" && strings.TrimSpace(drop.AbilityName) != "" {
				name = strings.TrimSpace(drop.AbilityName)
			}
			if s := strings.TrimSpace(drop.AbilitySlot); s != "" {
				sCopy := s
				abilitySlotPtr = &sCopy
			}
		}

		if name == "" {
			name = defaultCategoryDisplayName(utilCat)
		}

		var teamPtr *string
		if teamStr != "" {
			tCopy := teamStr
			teamPtr = &tCopy
		}

		color := strings.TrimSpace(util.Color)
		if color == "" {
			color = fusionTeamColor(teamStr)
		}

		radiusCm := resolveUtilityRadiusCm(util.RadiusCm, utilCat, name, casterAgent)
		closeMs := resolveCloseMs(util.StartMs, util.EndMs, utilCat, rd, hasRound)

		var yawPtr *float64
		if util.Yaw != nil && isFinite(*util.Yaw) {
			yCopy := *util.Yaw
			yawPtr = &yCopy
		} else if bestHasPose && isDirectionalShape(shape) && isFinite(bestPose.Yaw) {
			yCopy := bestPose.Yaw
			yawPtr = &yCopy
		}

		wallPts := []replay.AbilityTrackPoint{}
		if len(util.WallPoints) > 0 {
			wallPts = make([]replay.AbilityTrackPoint, len(util.WallPoints))
			copy(wallPts, util.WallPoints)
		}

		instances = append(instances, replay.AbilityInstance{
			Round:       roundIdx,
			Slot:        slotPtr,
			Team:        teamPtr,
			Name:        name,
			Category:    utilCat,
			Shape:       shape,
			Color:       color,
			RadiusCm:    radiusCm,
			AbilitySlot: abilitySlotPtr,
			SpawnMs:     util.StartMs,
			CloseMs:     &closeMs,
			SpawnPos:    []float64{util.X, util.Y},
			SpawnYaw:    yawPtr,
			Tracks:      []replay.AbilityTrackPoint{},
			WallPoints:  wallPts,
		})
	}

	// Pass 2: Synthesize directional abilities for unmatched non-minimap
	// directional charge drops (e.g., flashes / recon throws) using caster pose.
	for j, drop := range sortedDrops {
		if usedDrop[j] {
			continue
		}
		dropCat := normalizeFusionCategory(drop.Category, drop.AbilityName)
		if !isDirectionalFallbackCategory(dropCat) {
			continue
		}

		pose, hasPose := samplePlayerPose(posesBySlot[drop.Slot], drop.TMs)
		if !hasPose || !pose.Alive {
			continue
		}

		rd, hasRound := findRoundForMs(rounds, drop.TMs)
		roundIdx := 0
		if hasRound {
			roundIdx = rd.Index
		}

		teamStr := resolveDropTeam(drop, pose, hasPose, playerBySlot, rd, hasRound)
		var teamPtr *string
		if teamStr != "" {
			tCopy := teamStr
			teamPtr = &tCopy
		}

		slotCopy := drop.Slot
		var abilitySlotPtr *string
		if s := strings.TrimSpace(drop.AbilitySlot); s != "" {
			sCopy := s
			abilitySlotPtr = &sCopy
		}

		name := strings.TrimSpace(drop.AbilityName)
		if name == "" {
			name = defaultCategoryDisplayName(dropCat)
		}

		agent := resolveDropAgent(drop, pose, hasPose, playerBySlot)
		radiusCm := resolveUtilityRadiusCm(0, dropCat, name, agent)
		closeMs := resolveCloseMs(drop.TMs, 0, dropCat, rd, hasRound)
		yawCopy := pose.Yaw

		instances = append(instances, replay.AbilityInstance{
			Round:       roundIdx,
			Slot:        &slotCopy,
			Team:        teamPtr,
			Name:        name,
			Category:    dropCat,
			Shape:       replay.ShapeCone,
			Color:       fusionTeamColor(teamStr),
			RadiusCm:    radiusCm,
			AbilitySlot: abilitySlotPtr,
			SpawnMs:     drop.TMs,
			CloseMs:     &closeMs,
			SpawnPos:    []float64{pose.X, pose.Y},
			SpawnYaw:    &yawCopy,
			Tracks:      []replay.AbilityTrackPoint{},
			WallPoints:  []replay.AbilityTrackPoint{},
			Meta: map[string]any{
				"source": "ability_fusion_directional_fallback",
			},
		})
	}

	sort.SliceStable(instances, func(i, j int) bool {
		if instances[i].SpawnMs != instances[j].SpawnMs {
			return instances[i].SpawnMs < instances[j].SpawnMs
		}
		if instances[i].Round != instances[j].Round {
			return instances[i].Round < instances[j].Round
		}
		return instances[i].Category < instances[j].Category
	})
	for i := range instances {
		instances[i].ID = fmt.Sprintf("vod-ability-%d", i+1)
	}

	return instances, chargeChanges
}

func buildAbilityChargeChanges(drops []FusedChargeDrop) []replay.AbilityChargeChange {
	out := []replay.AbilityChargeChange{}
	if len(drops) == 0 {
		return out
	}

	type chargeKey struct {
		tMs  int64
		slot int
	}
	indexByKey := make(map[chargeKey]int, len(drops))
	for _, drop := range drops {
		charges := drop.Charges
		if charges < 0 {
			charges = 0
		}
		id := resolveChargeID(drop)
		key := chargeKey{tMs: drop.TMs, slot: drop.Slot}
		if idx, exists := indexByKey[key]; exists {
			updated := false
			for k := range out[idx].Charges {
				if out[idx].Charges[k].ID == id {
					out[idx].Charges[k].Charges = charges
					updated = true
					break
				}
			}
			if !updated {
				out[idx].Charges = append(out[idx].Charges, replay.AbilityCharge{
					ID:      id,
					Charges: charges,
				})
			}
			continue
		}
		indexByKey[key] = len(out)
		out = append(out, replay.AbilityChargeChange{
			T:    drop.TMs,
			Slot: drop.Slot,
			Charges: []replay.AbilityCharge{
				{
					ID:      id,
					Charges: charges,
				},
			},
		})
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].T != out[j].T {
			return out[i].T < out[j].T
		}
		return out[i].Slot < out[j].Slot
	})
	return out
}

func resolveChargeID(drop FusedChargeDrop) string {
	if id := strings.TrimSpace(drop.AbilityID); id != "" {
		return id
	}
	if slot := strings.TrimSpace(drop.AbilitySlot); slot != "" {
		return strings.ToLower(slot)
	}
	if name := strings.TrimSpace(drop.AbilityName); name != "" {
		return strings.ToLower(strings.ReplaceAll(name, " ", "_"))
	}
	if cat := normalizeFusionCategory(drop.Category, drop.AbilityName); cat != "" {
		return cat
	}
	return "ability"
}

func indexPlayerPoses(poses []PlayerPoseSample) map[int][]PlayerPoseSample {
	bySlot := make(map[int][]PlayerPoseSample)
	for _, p := range poses {
		bySlot[p.Slot] = append(bySlot[p.Slot], p)
	}
	for slot := range bySlot {
		pts := bySlot[slot]
		sort.SliceStable(pts, func(i, j int) bool {
			return pts[i].TMs < pts[j].TMs
		})
		bySlot[slot] = pts
	}
	return bySlot
}

func samplePlayerPose(pts []PlayerPoseSample, tMs int64) (PlayerPoseSample, bool) {
	if len(pts) == 0 {
		return PlayerPoseSample{}, false
	}

	idx := sort.Search(len(pts), func(i int) bool {
		return pts[i].TMs >= tMs
	})

	if idx < len(pts) && pts[idx].TMs == tMs {
		return pts[idx], true
	}

	hasPrev := idx > 0
	hasNext := idx < len(pts)

	if hasPrev && hasNext {
		prev := pts[idx-1]
		next := pts[idx]
		dtPrev := tMs - prev.TMs
		dtNext := next.TMs - tMs

		if !prev.Alive {
			if dtPrev <= abilityFusionMaxPoseGapMs {
				return prev, true
			}
			return PlayerPoseSample{}, false
		}
		if next.Alive && (next.TMs-prev.TMs) <= abilityFusionInterpGapMs && next.TMs > prev.TMs {
			alpha := float64(tMs-prev.TMs) / float64(next.TMs-prev.TMs)
			out := prev
			out.TMs = tMs
			out.X = prev.X + (next.X-prev.X)*alpha
			out.Y = prev.Y + (next.Y-prev.Y)*alpha
			out.Yaw = lerpAngleDeg(prev.Yaw, next.Yaw, alpha)
			out.Alive = true
			return out, true
		}
		if dtPrev <= dtNext && dtPrev <= abilityFusionMaxPoseGapMs {
			return prev, true
		}
		if dtNext <= abilityFusionMaxPoseGapMs {
			return next, true
		}
		return PlayerPoseSample{}, false
	}

	if hasPrev {
		prev := pts[idx-1]
		if tMs-prev.TMs <= abilityFusionMaxPoseGapMs {
			return prev, true
		}
		return PlayerPoseSample{}, false
	}

	next := pts[idx]
	if next.TMs-tMs <= abilityFusionMaxPoseGapMs {
		return next, true
	}
	return PlayerPoseSample{}, false
}

func lerpAngleDeg(a, b, alpha float64) float64 {
	diff := math.Mod(b-a+540.0, 360.0) - 180.0
	return a + diff*alpha
}

func findRoundForMs(rounds []replay.Round, tMs int64) (replay.Round, bool) {
	for _, rd := range rounds {
		if tMs >= rd.ResetMs && tMs <= rd.EndMs {
			return rd, true
		}
	}
	return replay.Round{}, false
}

func normalizeFusionTeam(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "attacker", "attack", "atk":
		return "attacker"
	case "defender", "defense", "defence", "def":
		return "defender"
	default:
		return ""
	}
}

func resolveDropAgent(drop FusedChargeDrop, pose PlayerPoseSample, hasPose bool, playerBySlot map[int]replay.Player) string {
	if a := normalizedAgentKey(drop.Agent); a != "" {
		return a
	}
	if hasPose {
		if a := normalizedAgentKey(pose.Agent); a != "" {
			return a
		}
	}
	if pl, ok := playerBySlot[drop.Slot]; ok {
		if a := normalizedAgentKey(pl.AgentName); a != "" {
			return a
		}
		if a := normalizedAgentKey(pl.DeveloperName); a != "" {
			return a
		}
	}
	return ""
}

func resolveDropTeam(drop FusedChargeDrop, pose PlayerPoseSample, hasPose bool, playerBySlot map[int]replay.Player, rd replay.Round, hasRound bool) string {
	if t := normalizeFusionTeam(drop.Team); t != "" {
		return t
	}
	if hasPose {
		if t := normalizeFusionTeam(pose.Team); t != "" {
			return t
		}
	}
	if pl, ok := playerBySlot[drop.Slot]; ok {
		if hasRound {
			if pl.StartTeam == roundAttackerTeam(rd) {
				return "attacker"
			}
			return "defender"
		}
		return normalizeFusionTeam(pl.StartTeam)
	}
	return ""
}

func fusionAgentMatches(a, b string) bool {
	na := normalizedAgentKey(a)
	nb := normalizedAgentKey(b)
	if na == "" || nb == "" {
		return false
	}
	return na == nb
}

func isGlobalSmokeCast(agent, category string) bool {
	if category != replay.CategorySmoke && category != replay.CategoryStar {
		return false
	}
	switch normalizedAgentKey(agent) {
	case "omen", "astra", "brimstone", "clove":
		return true
	default:
		return false
	}
}

func normalizeFusionCategory(raw, abilityName string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case replay.CategorySmoke, "cloud", "orb_smoke":
		return replay.CategorySmoke
	case replay.CategoryWall, "barrier", "screen":
		return replay.CategoryWall
	case replay.CategoryMolly, "incendiary", "molotov", "nade":
		return replay.CategoryMolly
	case replay.CategorySlow:
		return replay.CategorySlow
	case replay.CategoryFlash, "blind", "nearsight":
		return replay.CategoryFlash
	case replay.CategoryRecon, "scan", "dart", "reveal":
		return replay.CategoryRecon
	case replay.CategoryTrap, "trip", "alarmbot", "sensor":
		return replay.CategoryTrap
	case replay.CategoryStar:
		return replay.CategoryStar
	case replay.CategoryTurret:
		return replay.CategoryTurret
	case replay.CategoryDrone, "dog", "prowler":
		return replay.CategoryDrone
	case replay.CategoryProjectile, "throwable":
		return replay.CategoryProjectile
	case replay.CategoryUlt, "ultimate":
		return replay.CategoryUlt
	case replay.CategoryOrb:
		return replay.CategoryOrb
	case replay.CategoryOther:
		return replay.CategoryOther
	}

	name := strings.ToLower(strings.TrimSpace(abilityName))
	if name == "" {
		return ""
	}
	if rule, ok := replay.LookupAbilityByName(name); ok && rule.Category != "" {
		return rule.Category
	}
	switch {
	case strings.Contains(name, "flash"), strings.Contains(name, "blind"), strings.Contains(name, "paranoia"),
		strings.Contains(name, "leer"), strings.Contains(name, "dizzy"), strings.Contains(name, "curveball"),
		strings.Contains(name, "guiding light"):
		return replay.CategoryFlash
	case strings.Contains(name, "recon"), strings.Contains(name, "haunt"), strings.Contains(name, "zero/point"),
		strings.Contains(name, "bolt"), strings.Contains(name, "dart"), strings.Contains(name, "scan"):
		return replay.CategoryRecon
	case strings.Contains(name, "smoke"), strings.Contains(name, "dark cover"), strings.Contains(name, "sky smoke"),
		strings.Contains(name, "ruse"), strings.Contains(name, "nebula"), strings.Contains(name, "cloudburst"):
		return replay.CategorySmoke
	case strings.Contains(name, "wall"), strings.Contains(name, "barrier"), strings.Contains(name, "screen"),
		strings.Contains(name, "high tide"):
		return replay.CategoryWall
	case strings.Contains(name, "molly"), strings.Contains(name, "incendiary"), strings.Contains(name, "snake bite"),
		strings.Contains(name, "nanoswarm"), strings.Contains(name, "hot hands"), strings.Contains(name, "paint shells"):
		return replay.CategoryMolly
	case strings.Contains(name, "turret"):
		return replay.CategoryTurret
	case strings.Contains(name, "trap"), strings.Contains(name, "trip"), strings.Contains(name, "alarmbot"):
		return replay.CategoryTrap
	case strings.Contains(name, "drone"), strings.Contains(name, "prowler"), strings.Contains(name, "trailblazer"):
		return replay.CategoryDrone
	default:
		return ""
	}
}

func fusionCategoriesCompatible(dropCat, utilCat string) bool {
	if dropCat == "" || utilCat == "" {
		return true
	}
	if dropCat == utilCat {
		return true
	}
	if (dropCat == replay.CategoryStar && utilCat == replay.CategorySmoke) ||
		(dropCat == replay.CategorySmoke && utilCat == replay.CategoryStar) {
		return true
	}
	return false
}

func isDirectionalFallbackCategory(cat string) bool {
	switch cat {
	case replay.CategoryFlash, replay.CategoryRecon, replay.CategoryProjectile:
		return true
	default:
		return false
	}
}

func normalizeFusionShape(raw, cat string) string {
	if s := strings.ToLower(strings.TrimSpace(raw)); s != "" {
		return s
	}
	switch cat {
	case replay.CategorySmoke, replay.CategoryMolly, replay.CategorySlow, replay.CategoryOrb, replay.CategoryUlt:
		return replay.ShapeCircle
	case replay.CategoryWall:
		return replay.ShapeWall
	case replay.CategoryFlash, replay.CategoryRecon, replay.CategoryProjectile:
		return replay.ShapeCone
	case replay.CategoryTrap, replay.CategoryTurret, replay.CategoryStar, replay.CategoryDrone:
		return replay.ShapePoint
	default:
		return replay.ShapeCircle
	}
}

func isDirectionalShape(shape string) bool {
	switch shape {
	case replay.ShapeCone, replay.ShapeWall, replay.ShapeWave, replay.ShapeRect:
		return true
	default:
		return false
	}
}

func fusionTeamColor(team string) string {
	switch team {
	case "attacker":
		return "#f87171"
	case "defender":
		return "#2dd4bf"
	default:
		return "#94a3b8"
	}
}

func defaultCategoryDisplayName(cat string) string {
	switch cat {
	case replay.CategorySmoke:
		return "Smoke"
	case replay.CategoryWall:
		return "Wall"
	case replay.CategoryMolly:
		return "Molly"
	case replay.CategorySlow:
		return "Slow"
	case replay.CategoryFlash:
		return "Flash"
	case replay.CategoryRecon:
		return "Recon"
	case replay.CategoryTrap:
		return "Trap"
	case replay.CategoryStar:
		return "Star"
	case replay.CategoryTurret:
		return "Turret"
	case replay.CategoryDrone:
		return "Drone"
	case replay.CategoryProjectile:
		return "Projectile"
	case replay.CategoryUlt:
		return "Ultimate"
	case replay.CategoryOrb:
		return "Orb"
	default:
		return "Ability"
	}
}

func resolveUtilityRadiusCm(observedCm float64, cat, name, agent string) float64 {
	if isFinite(observedCm) && observedCm > 0 {
		return observedCm
	}
	if cat == replay.CategorySmoke {
		if r := replay.SmokeRadiusCmForAgent(agent); r > 0 {
			return r
		}
	}
	if name != "" {
		if rule, ok := replay.LookupAbilityByName(name); ok && rule.RadiusCm > 0 {
			return rule.RadiusCm
		}
	}
	switch cat {
	case replay.CategorySmoke:
		return 450
	case replay.CategoryWall:
		return 1200
	case replay.CategoryMolly:
		return 450
	case replay.CategorySlow:
		return 600
	case replay.CategoryFlash:
		return 1200
	case replay.CategoryRecon:
		return 2200
	case replay.CategoryProjectile:
		return 1500
	case replay.CategoryTrap:
		return 350
	case replay.CategoryTurret:
		return 300
	default:
		return 400
	}
}

func resolveCloseMs(startMs, endMs int64, cat string, rd replay.Round, hasRound bool) int64 {
	if endMs > startMs {
		return endMs
	}
	var durMs int64
	switch cat {
	case replay.CategorySmoke, replay.CategoryWall:
		durMs = 15000
	case replay.CategoryMolly, replay.CategorySlow:
		durMs = 5000
	case replay.CategoryFlash:
		durMs = 1500
	case replay.CategoryRecon:
		durMs = 3500
	case replay.CategoryProjectile:
		durMs = 2000
	default:
		durMs = 4000
	}
	closeMs := startMs + durMs
	if hasRound && rd.EndMs > startMs && closeMs > rd.EndMs {
		closeMs = rd.EndMs
	}
	return closeMs
}
