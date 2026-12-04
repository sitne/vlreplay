// Package scouting implements a deterministic VALORANT scouting engine
// (analyze, inspect, lint, playbook, render, export) shared by the
// `vlreplay scouting` CLI and the `vlreplay mcp` server.
//
// It is a focused subset of the vlrr Python scouting stack, not a port: it
// analyses one replay and separates the two rosters by their round-1 side
// ("start team"), but it has no multi-replay aggregation, map display
// names/callouts/formations, compositions, buy classification or agent
// profiles. See docs/skills/scouting-report/references/parity-gaps.md.
//
// Security note: ExportBundle refuses to read images or write output outside
// an explicit root, and the renderer draws a schematic position plot only.
package scouting

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/replay"
)

// Analysis is the deterministic structured JSON produced by Analyze.
//
// Teams are kept apart by their round-1 side ("attacker"/"defender" roster),
// so a routine listed with StartTeam "defender" belongs to the five players
// who started on defence, not to whichever team happened to defend that round.
type Analysis struct {
	ReplayID     string             `json:"replayId"`
	MapURL       string             `json:"mapUrl"`
	MapCode      string             `json:"mapCode,omitempty"`
	TotalRounds  int                `json:"totalRounds"`
	ScoreDef     int                `json:"scoreDef"`
	ScoreAtk     int                `json:"scoreAtk"`
	Teams        []TeamInfo         `json:"teams"`
	AgentCatalog []AgentInfo        `json:"agentCatalog"`
	OpUsage      []OpRoundUsage     `json:"opUsage"`
	OpRounds     []int              `json:"opRounds"`
	CoreRoutines []OpeningRoutine   `json:"coreRoutines"`
	RoundSummary []RoundSummaryItem `json:"roundSummary"`
	Facts        []string           `json:"facts"`
}

// TeamInfo describes one roster as identified by its round-1 side.
type TeamInfo struct {
	StartTeam       string   `json:"startTeam"`
	Agents          []string `json:"agents"`
	RoundsOnAttack  int      `json:"roundsOnAttack"`
	RoundsOnDefense int      `json:"roundsOnDefense"`
}

type AgentInfo struct {
	Slot      int    `json:"slot"`
	Subject   string `json:"subject"`
	AgentName string `json:"agentName"`
	StartTeam string `json:"startTeam"`
}

// OpRoundUsage is one buy-window Operator/Outlaw purchase (not a mid-round
// pickup). One entry per round, player slot and weapon.
type OpRoundUsage struct {
	RoundNumber int    `json:"roundNumber"`
	Side        string `json:"side"`
	Slot        int    `json:"slot"`
	AgentName   string `json:"agentName"`
	Weapon      string `json:"weapon"`
}

// OpeningRoutine is an agent ability used within 8 seconds of the buy phase
// ending, in enough rounds on one side of one roster to count as a routine.
type OpeningRoutine struct {
	StartTeam   string  `json:"startTeam"`
	Side        string  `json:"side"`
	AgentName   string  `json:"agentName,omitempty"`
	AbilityName string  `json:"abilityName"`
	Category    string  `json:"category"`
	Count       int     `json:"count"`
	SideRounds  int     `json:"sideRounds"`
	AvgDelaySec float64 `json:"avgDelaySec"`
	Rounds      []int   `json:"rounds"`
}

type RoundSummaryItem struct {
	RoundNumber int     `json:"roundNumber"`
	WinningSide string  `json:"winningSide,omitempty"`
	Result      string  `json:"result,omitempty"`
	PlantSite   string  `json:"plantSite,omitempty"`
	Kills       int     `json:"kills"`
	DurationSec float64 `json:"durationSec"`
}

// analyzeOpBuyWindowSec is how far past BuyEndMs a weapon change still counts
// as a buy. The extra second absorbs producers that timestamp the purchase a
// moment after the barrier drop.
const analyzeOpBuyWindowSec = 1

// routineWindowSec is the maximum delay after the buy phase for an ability to
// count as an opening routine.
const routineWindowSec = 8.0

// routineFraction is the share of a team's rounds on a side an ability must
// appear in to count as a routine (with a floor of two rounds).
const routineFraction = 0.45

// Analyze produces a deterministic scouting Analysis from a loaded Bundle.
func Analyze(b *replay.Bundle) *Analysis {
	out := &Analysis{
		ReplayID:     "",
		AgentCatalog: make([]AgentInfo, 0),
		Teams:        make([]TeamInfo, 0, 2),
		OpUsage:      make([]OpRoundUsage, 0),
		OpRounds:     make([]int, 0),
		CoreRoutines: make([]OpeningRoutine, 0),
		RoundSummary: make([]RoundSummaryItem, 0),
		Facts:        make([]string, 0),
	}
	if b == nil {
		out.Facts = append(out.Facts, "No replay bundle was loaded.")
		return out
	}
	out.ReplayID = b.ReplayID
	out.MapURL = b.MapURL
	out.MapCode = mapCode(b.MapURL)
	out.TotalRounds = len(b.Rounds)

	playersBySlot := make(map[int]*replay.Player, len(b.Players))
	teamAgents := make(map[string][]string, 2)
	for i := range b.Players {
		p := &b.Players[i]
		playersBySlot[p.Slot] = p
		out.AgentCatalog = append(out.AgentCatalog, AgentInfo{
			Slot:      p.Slot,
			Subject:   p.Subject,
			AgentName: p.AgentName,
			StartTeam: p.StartTeam,
		})
		if p.StartTeam != "" {
			teamAgents[p.StartTeam] = append(teamAgents[p.StartTeam], p.AgentName)
		}
	}
	teamKeys := make([]string, 0, len(teamAgents))
	for team := range teamAgents {
		teamKeys = append(teamKeys, team)
	}
	sort.Strings(teamKeys)

	roundsOnAttack := make(map[string]int, len(teamKeys))
	roundsOnDefense := make(map[string]int, len(teamKeys))
	for i := range b.Rounds {
		r := &b.Rounds[i]
		for _, team := range teamKeys {
			if team == r.AttackerStartTeam {
				roundsOnAttack[team]++
			} else {
				roundsOnDefense[team]++
			}
		}
	}
	for _, team := range teamKeys {
		agents := append([]string(nil), teamAgents[team]...)
		sort.Strings(agents)
		out.Teams = append(out.Teams, TeamInfo{
			StartTeam:       team,
			Agents:          agents,
			RoundsOnAttack:  roundsOnAttack[team],
			RoundsOnDefense: roundsOnDefense[team],
		})
	}

	killsByRound := make(map[int]int, len(b.Rounds))
	for _, k := range b.Kills {
		killsByRound[k.Round]++
	}
	for i := range b.Rounds {
		r := &b.Rounds[i]
		item := RoundSummaryItem{
			RoundNumber: r.RoundNumber + 1,
			Kills:       killsByRound[i],
			DurationSec: math.Round(float64(r.EndMs-r.ResetMs)/100.0) / 10.0,
		}
		if r.WinningSide != nil {
			item.WinningSide = *r.WinningSide
		}
		if r.Result != nil {
			item.Result = *r.Result
		}
		if r.PlantSite != nil {
			item.PlantSite = *r.PlantSite
		}
		out.RoundSummary = append(out.RoundSummary, item)
		if i == len(b.Rounds)-1 {
			out.ScoreDef = r.ScoreDefenderStart
			out.ScoreAtk = r.ScoreAttackerStart
		}
	}

	out.OpUsage, out.OpRounds = collectOpUsage(b, playersBySlot)
	out.CoreRoutines = collectOpeningRoutines(b, playersBySlot, teamKeys, roundsOnAttack, roundsOnDefense, &out.Facts)

	out.Facts = append([]string{
		fmt.Sprintf("Total rounds: %d (final recorded score: defender-start %d - attacker-start %d; these are sides, not team names)",
			out.TotalRounds, out.ScoreDef, out.ScoreAtk),
		fmt.Sprintf("Rounds with a buy-window Operator/Outlaw purchase: %d (%d player-round entries)",
			len(out.OpRounds), len(out.OpUsage)),
		fmt.Sprintf("Recurring opening routines: %d (threshold max(2, ceil(45%% of that roster's rounds on the side)); non-agent pickups such as Ult Orbs are excluded)",
			len(out.CoreRoutines)),
	}, out.Facts...)
	for _, team := range out.Teams {
		out.Facts = append(out.Facts, fmt.Sprintf(
			"Start-%s roster: %s (ATK %dR / DEF %dR)",
			team.StartTeam, strings.Join(team.Agents, ", "), team.RoundsOnAttack, team.RoundsOnDefense))
	}
	return out
}

// mapCode returns the last path segment of a map URL (e.g.
// "/Game/Maps/Jam/Jam" -> "Jam"). It is the internal map codename, not a
// display name.
func mapCode(mapURL string) string {
	s := strings.TrimSuffix(strings.TrimSpace(mapURL), "/")
	if s == "" {
		return ""
	}
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// sideForTeam reports the side team startTeam played in round r.
func sideForTeam(startTeam string, r *replay.Round) string {
	if r.AttackerStartTeam == startTeam {
		return "ATK"
	}
	return "DEF"
}

// collectOpUsage finds Operator/Outlaw buys inside each round's buy window.
// Mid-round pickups (dropped weapons) are ignored: they say nothing about the
// team's buy.
func collectOpUsage(b *replay.Bundle, playersBySlot map[int]*replay.Player) ([]OpRoundUsage, []int) {
	type opKey struct {
		round  int
		slot   int
		weapon string
	}
	seen := make(map[opKey]bool)
	usage := make([]OpRoundUsage, 0)
	roundSet := make(map[int]bool)
	for i := range b.WeaponTimeline {
		wc := &b.WeaponTimeline[i]
		weapon := strings.ToLower(strings.TrimSpace(wc.Weapon))
		if weapon != "operator" && weapon != "outlaw" {
			continue
		}
		rIdx := replay.FindRoundIndexAtTime(b.Rounds, float64(wc.T))
		if rIdx < 0 || rIdx >= len(b.Rounds) {
			continue
		}
		r := &b.Rounds[rIdx]
		buyEnd := r.BuyEndMs + int64(analyzeOpBuyWindowSec)*1000
		if r.EndMs > 0 && buyEnd > r.EndMs {
			buyEnd = r.EndMs
		}
		if wc.T < r.ResetMs || wc.T > buyEnd {
			continue
		}
		player := playersBySlot[wc.Slot]
		if player == nil {
			continue
		}
		key := opKey{round: rIdx, slot: wc.Slot, weapon: weapon}
		if seen[key] {
			continue
		}
		seen[key] = true
		rNum := r.RoundNumber + 1
		roundSet[rNum] = true
		usage = append(usage, OpRoundUsage{
			RoundNumber: rNum,
			Side:        sideForTeam(player.StartTeam, r),
			Slot:        wc.Slot,
			AgentName:   player.AgentName,
			Weapon:      wc.Weapon,
		})
	}
	sort.Slice(usage, func(i, j int) bool {
		if usage[i].RoundNumber != usage[j].RoundNumber {
			return usage[i].RoundNumber < usage[j].RoundNumber
		}
		return usage[i].Slot < usage[j].Slot
	})
	rounds := make([]int, 0, len(roundSet))
	for r := range roundSet {
		rounds = append(rounds, r)
	}
	sort.Ints(rounds)
	return usage, rounds
}

// abilityAttribution resolves which round-1 roster and which side an ability
// belongs to. It prefers the caster's slot, then the ability team; abilities
// with neither cannot be attributed and are counted but not aggregated.
func abilityAttribution(ab *replay.AbilityInstance, r *replay.Round, playersBySlot map[int]*replay.Player, teamKeys []string) (startTeam, side, agentName string, ok bool) {
	if ab.Slot != nil {
		if p := playersBySlot[*ab.Slot]; p != nil && p.StartTeam != "" {
			return p.StartTeam, sideForTeam(p.StartTeam, r), p.AgentName, true
		}
	}
	if ab.Team != nil {
		switch *ab.Team {
		case "attacker":
			if r.AttackerStartTeam != "" {
				return r.AttackerStartTeam, "ATK", "", true
			}
		case "defender":
			for _, team := range teamKeys {
				if team != r.AttackerStartTeam {
					return team, "DEF", "", true
				}
			}
		}
	}
	return "", "", "", false
}

// isAgentOpeningAbility filters out non-agent world actors that share the
// ability timeline, most notably "Ult Orb" pickups.
func isAgentOpeningAbility(ab *replay.AbilityInstance) bool {
	if ab == nil {
		return false
	}
	if ab.Category == replay.CategoryOrb || strings.EqualFold(ab.Name, "Ult Orb") {
		return false
	}
	if ab.AbilitySlot != nil && strings.EqualFold(*ab.AbilitySlot, "Passive") {
		return false
	}
	return true
}

// collectOpeningRoutines aggregates agent abilities used within
// routineWindowSec of the buy phase ending, per roster and side, and keeps the
// ones used in at least max(2, ceil(45% of that roster's rounds on the side)).
func collectOpeningRoutines(b *replay.Bundle, playersBySlot map[int]*replay.Player, teamKeys []string, roundsOnAttack, roundsOnDefense map[string]int, skipped *[]string) []OpeningRoutine {
	type routineAgg struct {
		startTeam string
		side      string
		agent     string
		name      string
		category  string
		delays    []float64
		rounds    []int
		seenR     map[int]bool
	}
	aggs := make(map[string]*routineAgg)
	unattributed := 0
	for i := range b.Abilities {
		ab := &b.Abilities[i]
		if !isAgentOpeningAbility(ab) {
			continue
		}
		rIdx := replay.FindRoundIndexAtTime(b.Rounds, float64(ab.SpawnMs))
		if rIdx < 0 || rIdx >= len(b.Rounds) {
			continue
		}
		r := &b.Rounds[rIdx]
		delaySec := float64(ab.SpawnMs-r.BuyEndMs) / 1000.0
		if delaySec < -1.0 || delaySec > routineWindowSec {
			continue
		}
		startTeam, side, agentName, ok := abilityAttribution(ab, r, playersBySlot, teamKeys)
		if !ok {
			unattributed++
			continue
		}
		key := startTeam + "|" + side + "|" + agentName + "|" + ab.Name
		agg := aggs[key]
		if agg == nil {
			agg = &routineAgg{
				startTeam: startTeam,
				side:      side,
				agent:     agentName,
				name:      ab.Name,
				category:  ab.Category,
				seenR:     map[int]bool{},
			}
			aggs[key] = agg
		}
		rNum := r.RoundNumber + 1
		if agg.seenR[rNum] {
			continue
		}
		agg.seenR[rNum] = true
		agg.delays = append(agg.delays, math.Max(0, delaySec))
		agg.rounds = append(agg.rounds, rNum)
	}

	out := make([]OpeningRoutine, 0, len(aggs))
	for _, agg := range aggs {
		sideRounds := roundsOnAttack[agg.startTeam]
		if agg.side == "DEF" {
			sideRounds = roundsOnDefense[agg.startTeam]
		}
		threshold := 2
		if want := int(math.Ceil(routineFraction * float64(sideRounds))); want > threshold {
			threshold = want
		}
		if len(agg.rounds) < threshold {
			continue
		}
		sum := 0.0
		for _, d := range agg.delays {
			sum += d
		}
		sort.Ints(agg.rounds)
		out = append(out, OpeningRoutine{
			StartTeam:   agg.startTeam,
			Side:        agg.side,
			AgentName:   agg.agent,
			AbilityName: agg.name,
			Category:    agg.category,
			Count:       len(agg.rounds),
			SideRounds:  sideRounds,
			AvgDelaySec: math.Round((sum/float64(len(agg.delays)))*10) / 10,
			Rounds:      agg.rounds,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartTeam != out[j].StartTeam {
			return out[i].StartTeam < out[j].StartTeam
		}
		if out[i].Side != out[j].Side {
			return out[i].Side < out[j].Side
		}
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].AbilityName < out[j].AbilityName
	})
	if unattributed > 0 {
		*skipped = append(*skipped, fmt.Sprintf(
			"Agent abilities skipped because their roster/side could not be resolved from the bundle (no slot or team): %d",
			unattributed))
	}
	return out
}
