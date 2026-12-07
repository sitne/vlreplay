package vodreplay

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

func fuseSideHUDEvents(
	analysis *vodanalyze.Analysis,
	bundleRounds []replay.Round,
	players []replay.Player,
	tracks [][]trackPoint,
	mapAsset *assets.MapAsset,
) (
	hpTimeline []replay.HpSnapshot,
	kills []replay.KillEvent,
	planted []replay.SpikePlantedEvent,
	deathByRound []map[int]int64,
) {
	hpTimeline = []replay.HpSnapshot{}
	kills = []replay.KillEvent{}
	planted = []replay.SpikePlantedEvent{}
	deathByRound = make([]map[int]int64, len(bundleRounds))
	if analysis == nil || len(analysis.SideHUD) == 0 {
		return
	}

	cardToSlot := mapSideHUDCardsToSlots(analysis.SideHUDAgents, players)

	for rIdx, rd := range bundleRounds {
		deathMs := make(map[int]int64)
		deathByRound[rIdx] = deathMs
		var lastHP [10]int
		var seenAlive [10]bool
		var zeroStreak [10]int
		for i := range lastHP {
			lastHP[i] = 100
		}

		spikeStreak := 0
		spikeEmitted := false

		for idx, sh := range analysis.SideHUD {
			if sh.TMs < rd.ResetMs || sh.TMs > rd.EndMs {
				continue
			}
			if sh.SpikePlanted {
				spikeStreak++
				if spikeStreak == 2 && !spikeEmitted {
					spikeEmitted = true
					px, py, pslot := findPlantPosition(analysis.SpikeSamples, players, tracks, sh.TMs, deathMs, mapAsset)
					var psPtr *int
					if pslot >= 0 {
						psCopy := pslot
						psPtr = &psCopy
					}
					ev := replay.SpikePlantedEvent{
						Round:       rd.Index,
						T:           sh.TMs,
						Pos:         []float64{px, py},
						PlanterSlot: psPtr,
					}
					if rd.WinningSide != nil {
						w := strings.ToLower(*rd.WinningSide)
						rem := rd.EndMs - sh.TMs
						if (w == "defender" || w == "def") && rem > 4000 && rem < 44500 {
							endCopy := rd.EndMs
							ev.DefuseMs = &endCopy
						} else if (w == "attacker" || w == "atk") && rem >= 43500 {
							endCopy := rd.EndMs
							ev.ExplodeMs = &endCopy
						}
					}
					planted = append(planted, ev)
				}
			} else {
				spikeStreak = 0
			}

			if !sh.Visible {
				continue
			}
			for card := 0; card < 10; card++ {
				slot, ok := cardToSlot[card]
				if !ok {
					continue
				}
				if _, dead := deathMs[slot]; dead {
					continue
				}
				hp := sh.HP[card]
				if hp > 0 {
					seenAlive[card] = true
					zeroStreak[card] = 0
					if idx+1 < len(analysis.SideHUD) && analysis.SideHUD[idx+1].Visible && analysis.SideHUD[idx+1].TMs <= rd.EndMs {
						nxtHP := analysis.SideHUD[idx+1].HP[card]
						if nxtHP > 0 && absInt(nxtHP-hp) > 12 {
							continue
						}
					}
					if absInt(hp-lastHP[card]) >= 5 {
						lastHP[card] = hp
						hpTimeline = append(hpTimeline, replay.HpSnapshot{
							T:     sh.TMs,
							Slot:  slot,
							Hp:    hp,
							Alive: true,
						})
					}
				} else if seenAlive[card] {
					zeroStreak[card]++
					if zeroStreak[card] == 3 {
						dMs := sh.TMs - 1000
						if dMs < rd.ResetMs {
							dMs = sh.TMs
						}
						deathMs[slot] = dMs
						lastHP[card] = 0
						hpTimeline = append(hpTimeline, replay.HpSnapshot{
							T:     dMs,
							Slot:  slot,
							Hp:    0,
							Alive: false,
						})
						vx, vy := lastTrackWorldPos(tracks[slot], dMs, mapAsset)
						kSlot, kx, ky := nearestAliveOpponent(players, tracks, slot, dMs, deathMs, mapAsset)
						var kPtr *int
						var kPos []float64
						if kSlot >= 0 {
							kc := kSlot
							kPtr = &kc
							kPos = []float64{kx, ky}
						}
						kills = append(kills, replay.KillEvent{
							T:          dMs,
							Round:      rd.Index,
							KillerSlot: kPtr,
							VictimSlot: slot,
							KillerPos:  kPos,
							VictimPos:  []float64{vx, vy},
						})
					}
				}
			}
		}

		for slot, dMs := range deathMs {
			if slot < 0 || slot >= len(tracks) {
				continue
			}
			kept := tracks[slot][:0]
			for _, pt := range tracks[slot] {
				if pt.tMs > dMs+250 && pt.tMs <= rd.EndMs {
					continue
				}
				kept = append(kept, pt)
			}
			tracks[slot] = kept
		}
	}
	return
}

func mapSideHUDCardsToSlots(sideHUDAgents [10]string, players []replay.Player) map[int]int {
	cardToSlot := make(map[int]int, 10)
	usedSlot := make(map[int]bool, 10)
	for card := 0; card < 10; card++ {
		slug := strings.ToLower(strings.TrimSpace(sideHUDAgents[card]))
		wantTeam := "defender"
		if card >= 5 {
			wantTeam = "attacker"
		}
		if slug == "" {
			continue
		}
		for _, pl := range players {
			if usedSlot[pl.Slot] || pl.StartTeam != wantTeam {
				continue
			}
			if strings.EqualFold(pl.AgentName, slug) || strings.EqualFold(pl.DeveloperName, slug) {
				cardToSlot[card] = pl.Slot
				usedSlot[pl.Slot] = true
				break
			}
		}
	}
	for card := 0; card < 10; card++ {
		if _, ok := cardToSlot[card]; ok {
			continue
		}
		wantTeam := "defender"
		if card >= 5 {
			wantTeam = "attacker"
		}
		for _, pl := range players {
			if !usedSlot[pl.Slot] && pl.StartTeam == wantTeam {
				cardToSlot[card] = pl.Slot
				usedSlot[pl.Slot] = true
				break
			}
		}
	}
	return cardToSlot
}

func buildSpikeCarrierTimeline(
	analysis *vodanalyze.Analysis,
	bundleRounds []replay.Round,
	players []replay.Player,
	tracks [][]trackPoint,
	planted []replay.SpikePlantedEvent,
	deathByRound []map[int]int64,
	m *assets.MapAsset,
) []replay.SpikeCarrierPoint {
	out := []replay.SpikeCarrierPoint{}
	if analysis == nil || len(analysis.SpikeSamples) == 0 || m == nil {
		return out
	}
	plantByRound := make(map[int]int64, len(planted))
	for _, ev := range planted {
		plantByRound[ev.Round] = ev.T
	}
	for rIdx, rd := range bundleRounds {
		plantT, hasPlant := plantByRound[rd.Index]
		var deathMs map[int]int64
		if rIdx < len(deathByRound) {
			deathMs = deathByRound[rIdx]
		}
		lastSlot := -2
		var lastEmitT int64 = -100000
		for _, sp := range analysis.SpikeSamples {
			if sp.TMs < rd.ResetMs || sp.TMs > rd.EndMs {
				continue
			}
			if hasPlant && sp.TMs >= plantT {
				break
			}
			wx, wy, ok := normToWorld(sp.X, sp.Y, m)
			if !ok {
				continue
			}
			cSlot := nearestAliveAttacker(players, tracks, wx, wy, sp.TMs, deathMs, m, 750.0)
			if cSlot >= 0 {
				if cSlot != lastSlot || sp.TMs-lastEmitT >= 1500 {
					sc := cSlot
					out = append(out, replay.SpikeCarrierPoint{
						T:    sp.TMs,
						Kind: replay.SpikeCarrierPlayer,
						Slot: &sc,
						Pos:  []float64{wx, wy},
					})
					lastSlot = cSlot
					lastEmitT = sp.TMs
				}
			} else if lastSlot != -1 || sp.TMs-lastEmitT >= 1500 {
				out = append(out, replay.SpikeCarrierPoint{
					T:    sp.TMs,
					Kind: replay.SpikeCarrierLoose,
					Pos:  []float64{wx, wy},
				})
				lastSlot = -1
				lastEmitT = sp.TMs
			}
		}
	}
	return out
}

func buildMinimapSmokes(
	analysis *vodanalyze.Analysis,
	bundleRounds []replay.Round,
	m *assets.MapAsset,
) []replay.AbilityInstance {
	out := []replay.AbilityInstance{}
	if analysis == nil || len(analysis.Smokes) == 0 || m == nil {
		return out
	}
	for i, sm := range analysis.Smokes {
		wx, wy, ok := normToWorld(sm.X, sm.Y, m)
		if !ok {
			continue
		}
		roundIdx := 0
		inBuyPhase := false
		for _, rd := range bundleRounds {
			if sm.StartMs >= rd.ResetMs && sm.StartMs <= rd.EndMs {
				roundIdx = rd.Index
				if rd.BuyEndMs > rd.ResetMs && sm.StartMs < rd.BuyEndMs {
					inBuyPhase = true
				}
				break
			}
		}
		if inBuyPhase {
			continue
		}
		team := "attacker"
		color := "#f87171"
		if sm.Team == "def" {
			team = "defender"
			color = "#2dd4bf"
		}
		endMs := sm.EndMs
		out = append(out, replay.AbilityInstance{
			ID:         fmt.Sprintf("vod-smoke-%d", i+1),
			Round:      roundIdx,
			Team:       &team,
			Name:       "Smoke",
			Category:   replay.CategorySmoke,
			Shape:      replay.ShapeCircle,
			Color:      color,
			RadiusCm:   410,
			SpawnMs:    sm.StartMs,
			CloseMs:    &endMs,
			SpawnPos:   []float64{wx, wy},
			Tracks:     []replay.AbilityTrackPoint{},
			WallPoints: []replay.AbilityTrackPoint{},
		})
	}
	return out
}

func nearestAliveAttacker(players []replay.Player, tracks [][]trackPoint, wx, wy float64, tMs int64, deathMs map[int]int64, m *assets.MapAsset, maxDist float64) int {
	bestSlot := -1
	bestDist := maxDist
	for _, pl := range players {
		if pl.StartTeam != "attacker" || pl.Slot < 0 || pl.Slot >= len(tracks) {
			continue
		}
		if dMs, dead := deathMs[pl.Slot]; dead && dMs < tMs {
			continue
		}
		px, py := lastTrackWorldPos(tracks[pl.Slot], tMs, m)
		if px == 0 && py == 0 {
			continue
		}
		d := math.Hypot(px-wx, py-wy)
		if d < bestDist {
			bestDist = d
			bestSlot = pl.Slot
		}
	}
	return bestSlot
}

func nearestAliveOpponent(players []replay.Player, tracks [][]trackPoint, victimSlot int, tMs int64, deathMs map[int]int64, m *assets.MapAsset) (int, float64, float64) {
	victimTeam := ""
	for _, pl := range players {
		if pl.Slot == victimSlot {
			victimTeam = pl.StartTeam
			break
		}
	}
	vx, vy := lastTrackWorldPos(tracks[victimSlot], tMs, m)
	bestSlot := -1
	bestDist := math.Inf(1)
	var bx, by float64
	for _, pl := range players {
		if pl.StartTeam == victimTeam || pl.Slot < 0 || pl.Slot >= len(tracks) {
			continue
		}
		if dMs, dead := deathMs[pl.Slot]; dead && dMs < tMs-500 {
			continue
		}
		ox, oy := lastTrackWorldPos(tracks[pl.Slot], tMs, m)
		if ox == 0 && oy == 0 {
			continue
		}
		d := math.Hypot(ox-vx, oy-vy)
		if d < bestDist {
			bestDist = d
			bestSlot = pl.Slot
			bx, by = ox, oy
		}
	}
	return bestSlot, bx, by
}

func lastTrackWorldPos(pts []trackPoint, tMs int64, m *assets.MapAsset) (float64, float64) {
	if len(pts) == 0 {
		return 0, 0
	}
	best := pts[0]
	for _, pt := range pts {
		if pt.tMs <= tMs+500 {
			best = pt
		} else {
			break
		}
	}
	x, y, ok := normToWorld(best.u, best.v, m)
	if !ok {
		return 0, 0
	}
	return x, y
}

func findPlantPosition(spikes []vodanalyze.SpikeSample, players []replay.Player, tracks [][]trackPoint, tMs int64, deathMs map[int]int64, m *assets.MapAsset) (float64, float64, int) {
	var us, vs []float64
	for _, sp := range spikes {
		if sp.TMs >= tMs-2500 && sp.TMs <= tMs+5000 {
			us = append(us, sp.X)
			vs = append(vs, sp.Y)
		}
	}
	if len(us) > 0 {
		sort.Float64s(us)
		sort.Float64s(vs)
		if wx, wy, ok := normToWorld(us[len(us)/2], vs[len(vs)/2], m); ok {
			pSlot := nearestAliveAttacker(players, tracks, wx, wy, tMs, deathMs, m, 1500.0)
			return wx, wy, pSlot
		}
	}
	for _, pl := range players {
		if pl.StartTeam != "attacker" || pl.Slot < 0 || pl.Slot >= len(tracks) {
			continue
		}
		if dMs, dead := deathMs[pl.Slot]; dead && dMs < tMs {
			continue
		}
		if len(tracks[pl.Slot]) > 0 {
			x, y := lastTrackWorldPos(tracks[pl.Slot], tMs, m)
			if x != 0 || y != 0 {
				return x, y, pl.Slot
			}
		}
	}
	return 0, 0, -1
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
