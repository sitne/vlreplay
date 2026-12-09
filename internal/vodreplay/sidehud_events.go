package vodreplay

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/rounds"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

type pendingDeath struct {
	card int
	slot int
	dMs  int64
}

const (
	massFadeClusterMs     = int64(2000)
	massFadeMinCluster    = 4
	massFadeKillFeedMs    = int64(3000)
	massFadeExplodeMs     = int64(3000)
	reviveFrameStreak     = 3
	spikeHUDStreak        = 2
	maxSmokeGridCells     = 192
	videoStartLateEventMs = int64(20_000)
)

func normalizedAgentKey(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.Index(s, " ("); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func inferTeamSides(players []replay.Player, roster []RosterPlayer, teamAFirstHalfSide string) map[string]string {
	rosterAgents := map[string]map[string]bool{"A": {}, "B": {}}
	teamOfAgent := map[string]string{}
	agentTeams := map[string]int{}
	for _, rp := range roster {
		team := strings.ToUpper(strings.TrimSpace(rp.Team))
		if team != "A" && team != "B" {
			continue
		}
		slug := normalizedAgentKey(rp.Agent)
		if slug == "" || rosterAgents[team][slug] {
			continue
		}
		rosterAgents[team][slug] = true
		agentTeams[slug]++
		if agentTeams[slug] == 1 {
			teamOfAgent[slug] = team
		} else {
			delete(teamOfAgent, slug)
		}
	}

	tracked := map[string]map[string]bool{"attacker": {}, "defender": {}}
	for i := range players {
		side := startTeamOf(players[i].StartTeam)
		if side == "" {
			continue
		}
		if tracked[side] == nil {
			tracked[side] = map[string]bool{}
		}
		if slug := normalizedAgentKey(players[i].AgentName); slug != "" {
			tracked[side][slug] = true
		}
		if slug := normalizedAgentKey(players[i].DeveloperName); slug != "" {
			tracked[side][slug] = true
		}
	}

	score := func(aSide, bSide string) int {
		total := 0
		for slug, team := range teamOfAgent {
			side := aSide
			if team == "B" {
				side = bSide
			}
			if tracked[side][slug] {
				total++
			}
		}
		return total
	}
	ab := score("attacker", "defender")
	ba := score("defender", "attacker")
	if ab > ba {
		return map[string]string{"A": "attacker", "B": "defender"}
	}
	if ba > ab {
		return map[string]string{"A": "defender", "B": "attacker"}
	}

	switch strings.ToLower(strings.TrimSpace(teamAFirstHalfSide)) {
	case "attacker", "attack", "atk":
		return map[string]string{"A": "attacker", "B": "defender"}
	case "defender", "defense", "defence", "def":
		return map[string]string{"A": "defender", "B": "attacker"}
	}
	return nil
}

func applyVLRPlayerNames(players []replay.Player, roster []RosterPlayer, teamAFirstHalfSide string) map[string]string {
	if len(players) == 0 || len(roster) == 0 {
		return nil
	}
	teamSide := inferTeamSides(players, roster, teamAFirstHalfSide)
	rosterAgentTeams := make(map[string]map[string]bool, len(roster))
	for _, rp := range roster {
		team := strings.ToUpper(strings.TrimSpace(rp.Team))
		if team != "A" && team != "B" {
			continue
		}
		slug := normalizedAgentKey(rp.Agent)
		if slug == "" {
			continue
		}
		if rosterAgentTeams[slug] == nil {
			rosterAgentTeams[slug] = make(map[string]bool, 2)
		}
		rosterAgentTeams[slug][team] = true
	}
	used := make([]bool, len(roster))
	names := make(map[string]string, len(players))
	sideKnown := len(teamSide) != 0
	for i := range players {
		pl := &players[i]
		for j, rp := range roster {
			if used[j] || strings.TrimSpace(rp.Name) == "" {
				continue
			}
			team := strings.ToUpper(strings.TrimSpace(rp.Team))
			wantSide := teamSide[team]
			if !sideKnown && len(rosterAgentTeams[normalizedAgentKey(rp.Agent)]) > 1 {
				continue
			}
			if wantSide != "" && pl.StartTeam != "" && wantSide != pl.StartTeam {
				continue
			}
			if agentSlugMatches(pl, rp.Agent) {
				name := strings.TrimSpace(rp.Name)
				pl.Subject = name
				names[name] = name
				used[j] = true
				break
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	return names
}

func agentSlugMatches(pl *replay.Player, slug string) bool {
	slug = strings.ToLower(strings.TrimSpace(slug))
	if pl == nil || slug == "" {
		return false
	}
	if strings.EqualFold(pl.AgentName, slug) || strings.EqualFold(pl.DeveloperName, slug) {
		return true
	}
	cleanAgent := strings.ToLower(strings.TrimSpace(pl.AgentName))
	if idx := strings.Index(cleanAgent, " ("); idx > 0 {
		cleanAgent = cleanAgent[:idx]
	}
	return cleanAgent == slug
}

type ultRoundTelemetry struct {
	observed     int
	consumptions []int64
}

func buildUltTelemetry(analysis *vodanalyze.Analysis, bundleRounds []replay.Round, players []replay.Player) []map[int]*ultRoundTelemetry {
	if analysis == nil || len(analysis.SideHUD) == 0 || len(bundleRounds) == 0 || len(players) == 0 {
		return nil
	}
	leftTeam, rightTeam := resolveSideHUDCardTeams(analysis.SideHUD, bundleRounds)
	cardToSlot := mapSideHUDCardsToSlots(analysis.SideHUDAgents, players, leftTeam, rightTeam)
	playerBySlot := make(map[int]*replay.Player, len(players))
	for i := range players {
		playerBySlot[players[i].Slot] = &players[i]
	}
	cardSlot := make(map[int]int, replay.RosterSize)
	for card, slot := range cardToSlot {
		player, ok := playerBySlot[slot]
		if !ok {
			continue
		}
		slug := normalizedAgentKey(analysis.SideHUDAgents[card])
		if slug == "" || !agentSlugMatches(player, slug) {
			continue
		}
		cardSlot[card] = slot
	}
	if len(cardSlot) == 0 {
		return nil
	}
	consumptions := vodanalyze.UltConsumptions(analysis.SideHUD)
	out := make([]map[int]*ultRoundTelemetry, len(bundleRounds))
	for rIdx := range bundleRounds {
		rd := bundleRounds[rIdx]
		slots := make(map[int]*ultRoundTelemetry)
		for _, frame := range analysis.SideHUD {
			if frame.TMs < rd.ResetMs || frame.TMs > rd.EndMs {
				continue
			}
			for card, slot := range cardSlot {
				if !frame.UltObserved[card] {
					continue
				}
				st := slots[slot]
				if st == nil {
					st = &ultRoundTelemetry{}
					slots[slot] = st
				}
				st.observed++
			}
		}
		for _, spent := range consumptions {
			slot, ok := cardSlot[spent.Card]
			if !ok || spent.TMs < rd.ResetMs || spent.TMs > rd.EndMs {
				continue
			}
			st := slots[slot]
			if st == nil {
				st = &ultRoundTelemetry{}
				slots[slot] = st
			}
			st.consumptions = append(st.consumptions, spent.TMs)
		}
		if len(slots) > 0 {
			out[rIdx] = slots
		}
	}
	return out
}

func roundAttackerTeam(rd replay.Round) string {
	if rd.AttackerStartTeam != "" {
		return rd.AttackerStartTeam
	}
	return "attacker"
}

func slotRoleInRound(pl replay.Player, rd replay.Round) string {
	if pl.StartTeam == roundAttackerTeam(rd) {
		return "attack"
	}
	return "defense"
}

func fuseSideHUDEvents(
	analysis *vodanalyze.Analysis,
	bundleRounds []replay.Round,
	players []replay.Player,
	tracks [][]trackPoint,
	mapAsset *assets.MapAsset,
	buyPhaseMs int64,
	startKinds []rounds.StartKind,
	warnings *warningList,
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

	leftStartTeam, rightStartTeam := resolveSideHUDCardTeams(analysis.SideHUD, bundleRounds)
	cardToSlot := mapSideHUDCardsToSlots(analysis.SideHUDAgents, players, leftStartTeam, rightStartTeam)
	cardToSlotInverse := make(map[int]int, len(cardToSlot))
	for card, slot := range cardToSlot {
		cardToSlotInverse[slot] = card
	}
	usedKF := make([]bool, len(analysis.KillFeed))

	for rIdx := range bundleRounds {
		rd := &bundleRounds[rIdx]
		deathMs := make(map[int]int64)
		deathByRound[rIdx] = deathMs
		var lastHP [replay.RosterSize]int
		var aliveStreak [replay.RosterSize]int
		var seenAlive [replay.RosterSize]bool
		var zeroStreak [replay.RosterSize]int
		var firstZeroMs [replay.RosterSize]int64
		var deathQueued [replay.RosterSize]bool
		for i := range lastHP {
			lastHP[i] = replay.DefaultReviveHp
		}

		var candidates []pendingDeath
		spikeStreak := 0
		var plantT int64
		hasPlant := false

		for idx, sh := range analysis.SideHUD {
			if sh.TMs < rd.ResetMs || sh.TMs > rd.EndMs {
				continue
			}
			if sh.SpikePlanted {
				spikeStreak++
				if spikeStreak == spikeHUDStreak && !hasPlant {
					hasPlant = true
					plantT = sh.TMs
				}
			} else {
				spikeStreak = 0
			}

			if !sh.Visible {
				continue
			}
			for card := 0; card < replay.RosterSize; card++ {
				slot, ok := cardToSlot[card]
				if !ok || deathQueued[card] {
					continue
				}
				hp := sh.HP[card]
				if hp > 0 {
					zeroStreak[card] = 0
					firstZeroMs[card] = 0
					if hp >= 20 {
						aliveStreak[card]++
						if aliveStreak[card] >= 2 {
							seenAlive[card] = true
						}
					}
					if !seenAlive[card] {
						continue
					}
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
					if zeroStreak[card] == 0 {
						firstZeroMs[card] = sh.TMs
					}
					zeroStreak[card]++
					if zeroStreak[card] == 3 {
						dMs := firstZeroMs[card]
						if dMs < rd.ResetMs {
							dMs = sh.TMs
						}
						deathQueued[card] = true
						candidates = append(candidates, pendingDeath{card: card, slot: slot, dMs: dMs})
					}
				}
			}
		}

		confirmed := make([]bool, len(candidates))
		for i, c := range candidates {
			confirmed[i] = deathInKillFeed(analysis.KillFeed, players, *rd, c.slot, c.dMs)
		}
		outcome := spikeOutcome(*rd, analysis.SideHUD, hasPlant, plantT, analysis.FPS)
		explosionMs, hasExplosion := spikeExplosionMs(*rd, outcome)
		acceptedDeaths := filterMassFadeDeaths(candidates, confirmed, explosionMs, hasExplosion)
		for _, cd := range acceptedDeaths {
			deathMs[cd.slot] = cd.dMs
			hpTimeline = append(hpTimeline, replay.HpSnapshot{
				T:     cd.dMs,
				Slot:  cd.slot,
				Hp:    0,
				Alive: false,
			})
			vx, vy := lastTrackWorldPos(tracks[cd.slot], cd.dMs, mapAsset)
			kSlot, kx, ky := matchKillFeedKiller(analysis.KillFeed, usedKF, players, tracks, *rd, cd.slot, cd.dMs, deathMs, mapAsset)
			if kSlot < 0 {
				kSlot, kx, ky = nearestAliveOpponent(players, tracks, cd.slot, cd.dMs, deathMs, mapAsset)
			}
			var kPtr *int
			var kPos []float64
			if kSlot >= 0 {
				kc := kSlot
				kPtr = &kc
				kPos = []float64{kx, ky}
			}
			kills = append(kills, replay.KillEvent{
				T:          cd.dMs,
				Round:      rd.Index,
				KillerSlot: kPtr,
				VictimSlot: cd.slot,
				KillerPos:  kPos,
				VictimPos:  []float64{vx, vy},
			})
		}

		revives := resolveRevives(analysis.SideHUD, *rd, players, cardToSlotInverse, deathMs)

		for slot, dMs := range deathMs {
			if slot < 0 || slot >= len(tracks) {
				continue
			}
			reviveMs, revived := revives[slot]
			kept := tracks[slot][:0]
			for _, pt := range tracks[slot] {
				if pt.tMs > dMs+250 {
					if revived {
						if pt.tMs < reviveMs {
							continue
						}
					} else if pt.tMs <= rd.EndMs {
						continue
					}
				}
				kept = append(kept, pt)
			}
			tracks[slot] = kept
			if revived {
				hpTimeline = append(hpTimeline, replay.HpSnapshot{
					T:     reviveMs,
					Slot:  slot,
					Hp:    reviveHpAt(analysis.SideHUD, reviveMs, cardToSlotInverse[slot]),
					Alive: true,
				})
			}
		}

		if hasPlant {
			px, py, pslot := findPlantPosition(analysis.SpikeSamples, players, tracks, *rd, plantT, deathMs, mapAsset)
			var psPtr *int
			if pslot >= 0 {
				psCopy := pslot
				psPtr = &psCopy
			}
			ev := replay.SpikePlantedEvent{
				Round:       rd.Index,
				T:           plantT,
				Pos:         []float64{px, py},
				PlanterSlot: psPtr,
				DefuseMs:    outcome.defuseMs,
				ExplodeMs:   outcome.explodeMs,
			}
			if ev.DefuseMs == nil {
				ev.DefuseMs = rd.DefuseMs
			}
			if ev.ExplodeMs == nil {
				ev.ExplodeMs = rd.ExplodeMs
			}
			planted = append(planted, ev)
			ptCopy := plantT
			rd.PlantMs = &ptCopy
			rd.PlantPos = []float64{px, py}
			rd.DefuseMs = ev.DefuseMs
			rd.ExplodeMs = ev.ExplodeMs
		}

		firstLiveMs, hasLive := int64(0), false
		for _, cd := range acceptedDeaths {
			if !hasLive || cd.dMs < firstLiveMs {
				firstLiveMs, hasLive = cd.dMs, true
			}
		}
		if hasPlant && (!hasLive || plantT < firstLiveMs) {
			firstLiveMs, hasLive = plantT, true
		}
		if rIdx < len(startKinds) && startKinds[rIdx] == rounds.StartStream {
			lateRound := rd.EndMs-rd.ResetMs > replay.DefaultRoundMs
			lateEvent := hasLive && firstLiveMs >= rd.ResetMs+videoStartLateEventMs
			if rd.BuyEndMs == rd.ResetMs && (lateRound || lateEvent) {
				if buyPhaseMs <= 0 {
					buyPhaseMs = DefaultBuyPhaseMs
				}
				end := rd.ResetMs + buyPhaseMs
				if hasLive && firstLiveMs < end {
					end = firstLiveMs
				}
				if end > rd.EndMs {
					end = rd.EndMs
				}
				if end > rd.ResetMs {
					rd.BuyEndMs = end
					if warnings != nil {
						warnings.add("round %d: the video-start round began behind the buy barrier; its buy phase was estimated as %d ms",
							rd.RoundNumber+1, end-rd.ResetMs)
					}
				}
			} else if rd.BuyEndMs > rd.ResetMs && hasLive && firstLiveMs < rd.BuyEndMs {
				rd.BuyEndMs = rd.ResetMs
				if firstLiveMs > rd.ResetMs {
					rd.BuyEndMs = firstLiveMs
				}
			}
		}
		if rd.BuyEndMs > rd.StartMs && eventBeforeBuy(*rd, acceptedDeaths, hasPlant, plantT) {
			rd.BuyEndMs = rd.StartMs
		}
	}
	return
}

func eventBeforeBuy(rd replay.Round, deaths []pendingDeath, hasPlant bool, plantT int64) bool {
	for _, death := range deaths {
		if death.dMs < rd.BuyEndMs {
			return true
		}
	}
	return hasPlant && plantT < rd.BuyEndMs
}

func filterMassFadeDeaths(candidates []pendingDeath, killFeedConfirmed []bool, explosionMs int64, hasExplosion bool) []pendingDeath {
	if len(candidates) == 0 {
		return nil
	}
	protected := make([]bool, len(candidates))
	for i := range candidates {
		if i < len(killFeedConfirmed) && killFeedConfirmed[i] {
			protected[i] = true
			continue
		}
		if hasExplosion && absI64(candidates[i].dMs-explosionMs) <= massFadeExplodeMs {
			protected[i] = true
		}
	}
	drop := make([]bool, len(candidates))
	for i := range candidates {
		if protected[i] {
			continue
		}
		burst := 0
		for j := range candidates {
			if protected[j] {
				continue
			}
			if absI64(candidates[i].dMs-candidates[j].dMs) <= massFadeClusterMs {
				burst++
			}
		}
		if burst >= massFadeMinCluster {
			drop[i] = true
		}
	}
	out := make([]pendingDeath, 0, len(candidates))
	for i, c := range candidates {
		if !drop[i] {
			out = append(out, c)
		}
	}
	return out
}

func deathInKillFeed(kf []vodanalyze.KillFeedObservation, players []replay.Player, rd replay.Round, victimSlot int, dMs int64) bool {
	if len(kf) == 0 {
		return false
	}
	var victim replay.Player
	found := false
	for i := range players {
		if players[i].Slot == victimSlot {
			victim = players[i]
			found = true
			break
		}
	}
	if !found {
		return false
	}
	role := slotRoleInRound(victim, rd)
	for _, obs := range kf {
		if obs.VictimRole != role || !agentSlugMatches(&victim, obs.VictimAgent) {
			continue
		}
		if absI64(obs.TMs-dMs) <= massFadeKillFeedMs {
			return true
		}
	}
	return false
}

type spikeResult struct {
	defuseMs  *int64
	explodeMs *int64
}

func hudFrameMs(fps float64) int64 {
	if !isFinite(fps) || fps <= 0 {
		fps = vodanalyze.DefaultFPS
	}
	frameMs := int64(math.Ceil(1000.0 / fps))
	if frameMs < 1 {
		frameMs = 1
	}
	return frameMs
}

func spikeOutcome(rd replay.Round, frames []vodanalyze.SideHUDFrame, hasPlant bool, plantT int64, fps float64) spikeResult {
	var out spikeResult
	if !hasPlant || rd.WinningSide == nil {
		return out
	}
	fuseMs := rd.SpikeTimerMs()
	toleranceMs := hudFrameMs(fps)
	elapsedMs := rd.EndMs - plantT
	win := strings.ToLower(strings.TrimSpace(*rd.WinningSide))
	if win == "attacker" || win == "atk" {
		if elapsedMs >= fuseMs-toleranceMs {
			endMs := rd.EndMs
			out.explodeMs = &endMs
		}
		return out
	}
	if defuseT, ok := observedDefuseMs(frames, rd, plantT, fuseMs); ok &&
		defuseT-plantT >= replay.DefaultDefuseMs {
		out.defuseMs = &defuseT
		return out
	}
	if (win == "defender" || win == "def") &&
		elapsedMs >= replay.DefaultDefuseMs && elapsedMs <= fuseMs+toleranceMs {
		endMs := rd.EndMs
		out.defuseMs = &endMs
	}
	return out
}

func observedDefuseMs(frames []vodanalyze.SideHUDFrame, rd replay.Round, plantT, fuseMs int64) (int64, bool) {
	deadlineMs := plantT + fuseMs
	streak := 0
	var startT int64
	for _, sh := range frames {
		if sh.TMs <= plantT || sh.TMs >= deadlineMs || sh.TMs > rd.EndMs {
			continue
		}
		if !sh.Visible || sh.SpikePlanted {
			streak = 0
			continue
		}
		if streak == 0 {
			startT = sh.TMs
		}
		streak++
		if streak >= spikeHUDStreak {
			return startT, true
		}
	}
	return 0, false
}

func spikeExplosionMs(rd replay.Round, outcome spikeResult) (int64, bool) {
	if outcome.explodeMs != nil && *outcome.explodeMs > 0 {
		return *outcome.explodeMs, true
	}
	if rd.ExplodeMs != nil && *rd.ExplodeMs > 0 {
		return *rd.ExplodeMs, true
	}
	return 0, false
}

func resolveSideHUDCardTeams(frames []vodanalyze.SideHUDFrame, bundleRounds []replay.Round) (leftStartTeam, rightStartTeam string) {
	leftAtkVotes, leftDefVotes := 0, 0
	for _, sh := range frames {
		if !sh.Visible {
			continue
		}
		roundAtk := "attacker"
		for _, rd := range bundleRounds {
			if sh.TMs >= rd.ResetMs && sh.TMs <= rd.EndMs {
				roundAtk = roundAttackerTeam(rd)
				break
			}
		}
		leftTeam := "defender"
		if sh.LeftIsAttacker {
			leftTeam = roundAtk
		} else if roundAtk == "defender" {
			leftTeam = "attacker"
		}
		if leftTeam == "attacker" {
			leftAtkVotes++
		} else {
			leftDefVotes++
		}
	}
	if leftAtkVotes > leftDefVotes {
		return "attacker", "defender"
	}
	return "defender", "attacker"
}

func mapSideHUDCardsToSlots(sideHUDAgents [replay.RosterSize]string, players []replay.Player, leftTeam, rightTeam string) map[int]int {
	if leftTeam == "" {
		leftTeam = "defender"
	}
	if rightTeam == "" {
		rightTeam = "attacker"
	}
	cardToSlot := make(map[int]int, replay.RosterSize)
	usedSlot := make(map[int]bool, replay.RosterSize)
	for card := 0; card < replay.RosterSize; card++ {
		slug := strings.ToLower(strings.TrimSpace(sideHUDAgents[card]))
		wantTeam := leftTeam
		if card >= replay.TeamSize {
			wantTeam = rightTeam
		}
		if slug == "" {
			continue
		}
		for i := range players {
			pl := &players[i]
			if usedSlot[pl.Slot] || pl.StartTeam != wantTeam {
				continue
			}
			if agentSlugMatches(pl, slug) {
				cardToSlot[card] = pl.Slot
				usedSlot[pl.Slot] = true
				break
			}
		}
	}
	for card := 0; card < replay.RosterSize; card++ {
		if _, ok := cardToSlot[card]; ok {
			continue
		}
		wantTeam := leftTeam
		if card >= replay.TeamSize {
			wantTeam = rightTeam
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

func matchKillFeedKiller(
	kf []vodanalyze.KillFeedObservation,
	usedKF []bool,
	players []replay.Player,
	tracks [][]trackPoint,
	rd replay.Round,
	victimSlot int,
	dMs int64,
	deathMs map[int]int64,
	m *assets.MapAsset,
) (int, float64, float64) {
	if len(kf) == 0 || victimSlot < 0 || victimSlot >= len(players) {
		return -1, 0, 0
	}
	var victim replay.Player
	foundVictim := false
	for _, pl := range players {
		if pl.Slot == victimSlot {
			victim = pl
			foundVictim = true
			break
		}
	}
	if !foundVictim {
		return -1, 0, 0
	}
	victimRole := slotRoleInRound(victim, rd)
	bestIdx := -1
	bestDt := massFadeKillFeedMs + 1
	for i, obs := range kf {
		if i < len(usedKF) && usedKF[i] {
			continue
		}
		if obs.VictimRole != victimRole || !agentSlugMatches(&victim, obs.VictimAgent) {
			continue
		}
		dt := absI64(obs.TMs - dMs)
		if dt < bestDt {
			bestDt = dt
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return -1, 0, 0
	}
	obs := kf[bestIdx]
	for i := range players {
		pl := &players[i]
		if pl.Slot < 0 || pl.Slot >= len(tracks) || pl.Slot == victimSlot {
			continue
		}
		if slotRoleInRound(*pl, rd) != obs.KillerRole {
			continue
		}
		if !agentSlugMatches(pl, obs.KillerAgent) {
			continue
		}
		if km, dead := deathMs[pl.Slot]; dead && km < dMs-1000 {
			continue
		}
		if bestIdx < len(usedKF) {
			usedKF[bestIdx] = true
		}
		kx, ky := lastTrackWorldPos(tracks[pl.Slot], dMs, m)
		return pl.Slot, kx, ky
	}
	return -1, 0, 0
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
		atkStart := roundAttackerTeam(rd)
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
			cSlot := nearestAliveTeamPlayer(players, tracks, atkStart, wx, wy, sp.TMs, deathMs, m, 750.0)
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
	players []replay.Player,
	durationMs int64,
	m *assets.MapAsset,
) []replay.AbilityInstance {
	out := []replay.AbilityInstance{}
	if analysis == nil || len(analysis.Smokes) == 0 || m == nil {
		return out
	}
	minSmokeMs, _ := replay.SmokeDurationRangeMs()
	frameMs := hudFrameMs(analysis.FPS)
	minObservedMs := minSmokeMs - frameMs
	if minObservedMs < frameMs {
		minObservedMs = frameMs
	}
	for i, sm := range analysis.Smokes {
		startMs := sm.StartMs
		endMs := sm.EndMs
		if startMs < 0 {
			startMs = 0
		}
		if durationMs > 0 && startMs >= durationMs {
			continue
		}
		if durationMs > 0 && endMs > durationMs {
			endMs = durationMs
		}
		roundIdx := 0
		inBuyPhase := false
		matchedRound := false
		atkStart := "attacker"
		var roundEndMs int64
		for _, rd := range bundleRounds {
			if startMs >= rd.ResetMs && startMs <= rd.EndMs {
				roundIdx = rd.Index
				matchedRound = true
				atkStart = roundAttackerTeam(rd)
				roundEndMs = rd.EndMs
				if rd.BuyEndMs > rd.ResetMs && startMs < rd.BuyEndMs {
					inBuyPhase = true
				}
				break
			}
		}
		if inBuyPhase || (len(bundleRounds) > 0 && !matchedRound) {
			continue
		}
		clippedEnd := (durationMs > 0 && sm.EndMs >= durationMs) || (matchedRound && sm.EndMs >= roundEndMs)
		if !clippedEnd && endMs-startMs < minObservedMs {
			continue
		}
		if endMs-startMs < frameMs {
			continue
		}
		wx, wy, ok := normToWorld(sm.X, sm.Y, m)
		if !ok {
			continue
		}
		team := "attacker"
		color := "#f87171"
		teamStart := atkStart
		if sm.Team == "def" {
			team = "defender"
			color = "#2dd4bf"
			teamStart = oppositeStartTeam(atkStart)
		}
		observedCm, hasObserved := smokeObservedRadiusCm(sm.AvgArea, analysis.Transform, m)
		radiusCm := smokeRadiusForTeam(players, teamStart, observedCm, hasObserved)
		out = append(out, replay.AbilityInstance{
			ID:         fmt.Sprintf("vod-smoke-%d", i+1),
			Round:      roundIdx,
			Team:       &team,
			Name:       "Smoke",
			Category:   replay.CategorySmoke,
			Shape:      replay.ShapeCircle,
			Color:      color,
			RadiusCm:   radiusCm,
			SpawnMs:    startMs,
			CloseMs:    &endMs,
			SpawnPos:   []float64{wx, wy},
			Tracks:     []replay.AbilityTrackPoint{},
			WallPoints: []replay.AbilityTrackPoint{},
		})
	}
	return out
}

func smokeObservedRadiusCm(avgArea float64, transform vodanalyze.Transform, m *assets.MapAsset) (float64, bool) {
	if avgArea <= 0 || m == nil || transform.Size <= 0 {
		return 0, false
	}
	xm := math.Abs(m.XMultiplier)
	ym := math.Abs(m.YMultiplier)
	if xm == 0 || ym == 0 || math.IsNaN(xm) || math.IsNaN(ym) || math.IsInf(xm, 0) || math.IsInf(ym, 0) {
		return 0, false
	}
	gridCells := transform.Size
	if gridCells > maxSmokeGridCells {
		gridCells = maxSmokeGridCells
	}
	cellAreaCm2 := 1.0 / (float64(gridCells) * float64(gridCells) * xm * ym)
	radiusCm := math.Sqrt(avgArea * cellAreaCm2 / math.Pi)
	if !isFinite(radiusCm) || radiusCm <= 0 {
		return 0, false
	}
	return radiusCm, true
}

func teamHasReviveAgent(players []replay.Player, startTeam string) bool {
	agents := make([]string, 0, replay.TeamSize)
	for i := range players {
		pl := &players[i]
		if startTeam != "" && pl.StartTeam != startTeam {
			continue
		}
		agents = append(agents, pl.DeveloperName)
	}
	return replay.TeamHasReviveAgent(agents)
}

func smokeRadiusForTeam(players []replay.Player, startTeam string, observedCm float64, hasObserved bool) float64 {
	genericCm := replay.SmokeRadiusCmForAgent("")
	bestCm := 0.0
	bestDelta := math.Inf(1)
	for i := range players {
		pl := &players[i]
		if startTeam != "" && pl.StartTeam != startTeam {
			continue
		}
		agentCm := replay.SmokeRadiusCmForAgent(pl.DeveloperName)
		if agentCm <= 0 || agentCm == genericCm {
			continue
		}
		if bestCm == 0 {
			bestCm = agentCm
		}
		if hasObserved {
			if delta := math.Abs(agentCm - observedCm); delta < bestDelta {
				bestCm = agentCm
				bestDelta = delta
			}
		}
	}
	if bestCm > 0 {
		return bestCm
	}
	if hasObserved {
		return observedCm
	}
	return genericCm
}

func nearestAliveTeamPlayer(players []replay.Player, tracks [][]trackPoint, wantStartTeam string, wx, wy float64, tMs int64, deathMs map[int]int64, m *assets.MapAsset, maxDist float64) int {
	bestSlot := -1
	bestDist := maxDist
	for _, pl := range players {
		if pl.StartTeam != wantStartTeam || pl.Slot < 0 || pl.Slot >= len(tracks) {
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

func findPlantPosition(spikes []vodanalyze.SpikeSample, players []replay.Player, tracks [][]trackPoint, rd replay.Round, tMs int64, deathMs map[int]int64, m *assets.MapAsset) (float64, float64, int) {
	atkStart := roundAttackerTeam(rd)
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
			pSlot := nearestAliveTeamPlayer(players, tracks, atkStart, wx, wy, tMs, deathMs, m, 1500.0)
			return wx, wy, pSlot
		}
	}
	for _, pl := range players {
		if pl.StartTeam != atkStart || pl.Slot < 0 || pl.Slot >= len(tracks) {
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

func fuseCardEconomy(
	samples []CardEconomySample,
	analysis *vodanalyze.Analysis,
	bundleRounds []replay.Round,
	players []replay.Player,
	deathByRound []map[int]int64,
	hpTimeline *[]replay.HpSnapshot,
) []replay.EconomyChange {
	out := []replay.EconomyChange{}
	if len(samples) == 0 || analysis == nil {
		return out
	}
	leftTeam, rightTeam := resolveSideHUDCardTeams(analysis.SideHUD, bundleRounds)
	cardToSlot := mapSideHUDCardsToSlots(analysis.SideHUDAgents, players, leftTeam, rightTeam)
	lastMoney := make(map[int]int, replay.RosterSize)
	hasMoney := make(map[int]bool, replay.RosterSize)
	for _, sample := range samples {
		tMs := sample.TMs
		if tMs < 0 {
			tMs = 0
		}
		rIdx := -1
		var sinceMs int64
		for i, rd := range bundleRounds {
			if tMs >= rd.ResetMs && tMs <= rd.EndMs {
				rIdx = i
				sinceMs = rd.ResetMs
				break
			}
		}
		for card := 0; card < replay.RosterSize; card++ {
			slot, ok := cardToSlot[card]
			if !ok {
				continue
			}
			if m := sample.Money[card]; m >= 0 {
				if !hasMoney[slot] || lastMoney[slot] != m {
					out = append(out, replay.EconomyChange{
						T:     tMs,
						Slot:  slot,
						Money: m,
					})
					lastMoney[slot] = m
					hasMoney[slot] = true
				}
			}
			if sh := sample.Shield[card]; sh > 0 && hpTimeline != nil {
				dead := false
				if rIdx >= 0 && rIdx < len(deathByRound) {
					if dMs, ok := deathByRound[rIdx][slot]; ok && dMs <= tMs {
						dead = true
					}
				}
				if dead {
					continue
				}
				hp, alive := latestObservedHp(*hpTimeline, slot, sinceMs, tMs)
				if !alive {
					continue
				}
				*hpTimeline = append(*hpTimeline, replay.HpSnapshot{
					T:      tMs,
					Slot:   slot,
					Hp:     hp,
					Shield: sh,
					Alive:  true,
				})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].T < out[j].T })
	if hpTimeline != nil {
		hp := *hpTimeline
		sort.SliceStable(hp, func(i, j int) bool { return hp[i].T < hp[j].T })
		*hpTimeline = hp
	}
	return out
}

func resolveRevives(
	frames []vodanalyze.SideHUDFrame,
	rd replay.Round,
	players []replay.Player,
	slotOfCard map[int]int,
	deathMs map[int]int64,
) map[int]int64 {
	out := map[int]int64{}
	reviveTeams := map[string]bool{}
	teamOf := map[int]string{}
	for i := range players {
		pl := &players[i]
		teamOf[pl.Slot] = pl.StartTeam
	}
	for _, team := range teamOf {
		if _, done := reviveTeams[team]; done {
			continue
		}
		reviveTeams[team] = teamHasReviveAgent(players, team)
	}
	for slot, dMs := range deathMs {
		card, ok := slotOfCard[slot]
		if !ok || !reviveTeams[teamOf[slot]] {
			continue
		}
		streak := 0
		var startT int64
		for _, sh := range frames {
			if sh.TMs <= dMs || sh.TMs > rd.EndMs || !sh.Visible {
				continue
			}
			if sh.HP[card] >= replay.DefaultReviveHp {
				if streak == 0 {
					startT = sh.TMs
				}
				streak++
				if streak >= reviveFrameStreak {
					out[slot] = startT
					break
				}
				continue
			}
			streak = 0
		}
	}
	return out
}

func reviveHpAt(frames []vodanalyze.SideHUDFrame, tMs int64, card int) int {
	if card >= 0 {
		for _, sh := range frames {
			if sh.TMs != tMs || !sh.Visible {
				continue
			}
			if hp := sh.HP[card]; hp > 0 {
				return hp
			}
			break
		}
	}
	return replay.DefaultReviveHp
}

func latestObservedHp(timeline []replay.HpSnapshot, slot int, sinceMs, tMs int64) (int, bool) {
	best := -1
	for i := range timeline {
		e := &timeline[i]
		if e.Slot != slot || e.T > tMs || e.T < sinceMs {
			continue
		}
		if best < 0 || e.T >= timeline[best].T {
			best = i
		}
	}
	if best < 0 {
		return replay.DefaultReviveHp, true
	}
	if !timeline[best].Alive {
		return 0, false
	}
	return timeline[best].Hp, true
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
