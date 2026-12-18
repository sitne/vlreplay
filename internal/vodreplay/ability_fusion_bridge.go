package vodreplay

import (
	"math"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

func abilitySlotLabel(idx int) string {
	switch idx {
	case 0:
		return "C"
	case 1:
		return "Q"
	case 2:
		return "E"
	default:
		return ""
	}
}

func fuseVODUtilities(
	analysis *vodanalyze.Analysis,
	bundleRounds []replay.Round,
	players []replay.Player,
	tracks [][]trackPoint,
	mapAsset *assets.MapAsset,
) ([]replay.AbilityInstance, []replay.AbilityChargeChange) {
	if analysis == nil || mapAsset == nil {
		return nil, nil
	}
	poses := make([]PlayerPoseSample, 0, len(tracks)*64)
	for slot, pts := range tracks {
		if slot >= len(players) {
			break
		}
		p := players[slot]
		for _, pt := range pts {
			wx, wy, ok := normToWorld(pt.u, pt.v, mapAsset)
			if !ok {
				continue
			}
			yaw := 0.0
			if pt.viewConf > 0 && (pt.viewDX != 0 || pt.viewDY != 0) {
				yaw = math.Atan2(pt.viewDY, pt.viewDX) * 180.0 / math.Pi
			}
			poses = append(poses, PlayerPoseSample{
				TMs:   pt.tMs,
				Slot:  slot,
				Agent: p.AgentName,
				Team:  p.StartTeam,
				X:     wx,
				Y:     wy,
				Yaw:   yaw,
				Alive: true,
			})
		}
	}
	drops := make([]FusedChargeDrop, 0, len(analysis.AbilityChargeDrops))
	for _, d := range analysis.AbilityChargeDrops {
		if d.Card < 0 || d.Card >= len(players) {
			continue
		}
		p := players[d.Card]
		drops = append(drops, FusedChargeDrop{
			TMs:         d.TMs,
			Slot:        d.Card,
			Agent:       p.AgentName,
			Team:        p.StartTeam,
			AbilitySlot: abilitySlotLabel(d.AbilitySlot),
			PrevCharges: d.PrevCharges,
			Charges:     d.NewCharges,
		})
	}
	utils := make([]FusedUtilityInput, 0, len(analysis.Utilities))
	for _, u := range analysis.Utilities {
		wx, wy, ok := normToWorld(u.U, u.V, mapAsset)
		if !ok {
			continue
		}
		in := FusedUtilityInput{
			StartMs:   u.StartMs,
			EndMs:     u.EndMs,
			X:         wx,
			Y:         wy,
			Category:  u.Kind,
			Name:      u.Slug,
			Team:      u.Team,
			AgentHint: u.AgentHint,
		}
		if u.EndU != 0 || u.EndV != 0 {
			if ex, ey, ok2 := normToWorld(u.EndU, u.EndV, mapAsset); ok2 {
				in.WallPoints = []replay.AbilityTrackPoint{
					{T: u.StartMs, X: wx, Y: wy},
					{T: u.StartMs, X: ex, Y: ey},
				}
			}
		}
		utils = append(utils, in)
	}
	return FuseAbilities(bundleRounds, players, poses, drops, utils)
}

func mergeFusedAndSmokeAbilities(fused, smokes []replay.AbilityInstance) []replay.AbilityInstance {
	out := make([]replay.AbilityInstance, 0, len(fused)+len(smokes))
	out = append(out, fused...)
	for _, sm := range smokes {
		dup := false
		for _, f := range fused {
			if f.Round != sm.Round || f.Category != replay.CategorySmoke {
				continue
			}
			if math.Abs(float64(f.SpawnMs-sm.SpawnMs)) <= 4000 && len(f.SpawnPos) >= 2 && len(sm.SpawnPos) >= 2 {
				if math.Hypot(f.SpawnPos[0]-sm.SpawnPos[0], f.SpawnPos[1]-sm.SpawnPos[1]) <= 600 {
					dup = true
					break
				}
			}
		}
		if !dup {
			out = append(out, sm)
		}
	}
	return out
}
