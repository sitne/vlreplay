package vrf

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

var agentDevRe = regexp.MustCompile(`/Game/Characters/(\w+)/`)

func readIntPacked(data []byte) (int64, bool) {
	if len(data) == 0 {
		return 0, false
	}
	var val uint64
	var shift uint
	for _, b := range data {
		val |= uint64(b>>1) << shift
		shift += 7
		if (b & 1) == 0 {
			return int64(val), true
		}
	}
	return int64(val), true
}

func resolvePlayers(
	manifest *Manifest,
	actors []ActorRow,
	fields []FieldRow,
	cpFields []FieldRow,
	netGUIDs []NetGUIDRow,
	r0AttackerRaw string,
	meta *assets.Metadata,
) ([]replay.Player, map[int64]int, map[int64]int, int) {
	actorClass := make(map[int64]string, len(actors))
	// inferredTeams counts the players whose side had to be guessed from the
	// manifest order; the pipeline turns a non-zero count into a warning.
	inferredTeams := 0
	for _, a := range actors {
		if a.ActorNetGUID != 0 && a.ClassPath != "" {
			if _, exists := actorClass[a.ActorNetGUID]; !exists {
				actorClass[a.ActorNetGUID] = a.ClassPath
			}
		}
	}
	ngPaths := make(map[int64]string, len(netGUIDs))
	for _, ng := range netGUIDs {
		if ng.Path != nil && *ng.Path != "" {
			ngPaths[ng.NetGUID] = *ng.Path
		}
	}

	// Collect SpawnedCharacter, AssignedTeamState, and agent FGuid (A/B/C/D)
	// on PlayerState actors (matching vlrr's _resolve_players_and_teams).
	psSet := make(map[int64]bool, len(manifest.Players))
	for _, mp := range manifest.Players {
		if mp.ActorNetGUID != nil {
			psSet[*mp.ActorNetGUID] = true
		}
	}
	type psInfo struct {
		teamActor *int64
		fguid     map[string]int64
	}
	psData := make(map[int64]*psInfo, len(psSet))
	psToPawns := make(map[int64][]int64)
	scanPSFields := func(rows []FieldRow) {
		for _, f := range rows {
			if f.FieldName == "SpawnedCharacter" && f.ObjectNetGUID == nil && f.ValueI64 != nil && *f.ValueI64 > 0 {
				psToPawns[f.ActorNetGUID] = append(psToPawns[f.ActorNetGUID], *f.ValueI64)
			}
			if !psSet[f.ActorNetGUID] {
				continue
			}
			info := psData[f.ActorNetGUID]
			if info == nil {
				info = &psInfo{fguid: make(map[string]int64, 4)}
				psData[f.ActorNetGUID] = info
			}
			switch f.FieldName {
			case "AssignedTeamState":
				if v, ok := readIntPacked(f.RawBits); ok {
					info.teamActor = &v
				} else if f.ValueI64 != nil {
					v := *f.ValueI64
					info.teamActor = &v
				}
			case "A", "B", "C", "D":
				if f.ValueI64 != nil {
					info.fguid[f.FieldName] = *f.ValueI64
				}
			}
		}
	}
	scanPSFields(cpFields)
	scanPSFields(fields)

	// Resolve BaseTeamState actors -> "Red" / "Blue" via TeamComponent / InitialRole.
	teamActorSet := make(map[int64]bool)
	for _, info := range psData {
		if info.teamActor != nil {
			teamActorSet[*info.teamActor] = true
		}
	}
	teamActors := make([]int64, 0, len(teamActorSet))
	for ta := range teamActorSet {
		teamActors = append(teamActors, ta)
	}
	sort.Slice(teamActors, func(i, j int) bool { return teamActors[i] < teamActors[j] })

	type teamStateInfo struct {
		compName    string
		initialRole *int64
	}
	teamInfo := make(map[int64]*teamStateInfo, len(teamActors))
	scanTeamFields := func(rows []FieldRow) {
		if len(teamActorSet) == 0 {
			return
		}
		for _, f := range rows {
			if !teamActorSet[f.ActorNetGUID] {
				continue
			}
			ti := teamInfo[f.ActorNetGUID]
			if ti == nil {
				ti = &teamStateInfo{}
				teamInfo[f.ActorNetGUID] = ti
			}
			switch f.FieldName {
			case "TeamComponent":
				if compGUID, ok := readIntPacked(f.RawBits); ok {
					if path := ngPaths[compGUID]; path != "" {
						ti.compName = path
					}
				}
			case "InitialRole", "TeamRole":
				if ti.initialRole == nil {
					if f.ValueI64 != nil {
						v := *f.ValueI64
						ti.initialRole = &v
					} else if v, ok := readIntPacked(f.RawBits); ok {
						ti.initialRole = &v
					}
				}
			}
		}
	}
	scanTeamFields(cpFields)
	scanTeamFields(fields)

	if r0AttackerRaw == "" {
		r0AttackerRaw = "Red"
	}
	r0DefenderRaw := "Blue"
	if r0AttackerRaw == "Blue" {
		r0DefenderRaw = "Red"
	}

	teamActorToRaw := make(map[int64]string, len(teamActors))
	for ta, ti := range teamInfo {
		switch {
		case strings.Contains(ti.compName, "Red"):
			teamActorToRaw[ta] = "Red"
		case strings.Contains(ti.compName, "Blue"):
			teamActorToRaw[ta] = "Blue"
		}
	}
	if len(teamActorToRaw) < 2 && len(teamActors) == 2 {
		for _, ta := range teamActors {
			if ti := teamInfo[ta]; ti != nil && ti.initialRole != nil {
				if *ti.initialRole == 1 {
					teamActorToRaw[ta] = r0AttackerRaw
				} else if *ti.initialRole == 2 {
					teamActorToRaw[ta] = r0DefenderRaw
				}
			}
		}
		if len(teamActorToRaw) < 2 {
			teamActorToRaw[teamActors[0]] = r0AttackerRaw
			teamActorToRaw[teamActors[1]] = r0DefenderRaw
		}
	}

	type candidate struct {
		player replay.Player
		mp     ManifestPlayer
	}
	cands := make([]candidate, 0, len(manifest.Players))

	for i, mp := range manifest.Players {
		hasChar := mp.CharacterNetGUID != nil && *mp.CharacterNetGUID > 0
		if !hasChar && len(mp.CharacterNetGUIDs) > 0 {
			hasChar = true
		}
		if !hasChar && mp.ActorNetGUID != nil && len(psToPawns[*mp.ActorNetGUID]) > 0 {
			hasChar = true
		}
		// Exclude observer/coach PlayerState entries that never spawned a character pawn
		// when more than 10 entries exist (matches vlrr).
		if !hasChar && len(manifest.Players) > 10 {
			continue
		}

		devName := strings.ToLower(strings.TrimSpace(mp.Agent))
		if devName == "" && mp.CharacterNetGUID != nil {
			if m := agentDevRe.FindStringSubmatch(actorClass[*mp.CharacterNetGUID]); len(m) == 2 {
				devName = strings.ToLower(m[1])
			}
		}
		if devName == "" {
			for _, pg := range mp.CharacterNetGUIDs {
				if m := agentDevRe.FindStringSubmatch(actorClass[pg]); len(m) == 2 {
					devName = strings.ToLower(m[1])
					break
				}
			}
		}
		if devName == "" && mp.ActorNetGUID != nil {
			for _, pg := range psToPawns[*mp.ActorNetGUID] {
				if m := agentDevRe.FindStringSubmatch(actorClass[pg]); len(m) == 2 {
					devName = strings.ToLower(m[1])
					break
				}
			}
		}

		var agentEntry *assets.AgentAsset
		if meta != nil && devName != "" {
			if ag, ok := meta.AgentsByDev[devName]; ok {
				agCopy := ag
				agentEntry = &agCopy
			}
		}
		if agentEntry == nil && meta != nil && mp.ActorNetGUID != nil {
			if info := psData[*mp.ActorNetGUID]; info != nil && len(info.fguid) == 4 {
				A := uint32(info.fguid["A"])
				B := uint32(info.fguid["B"])
				C := uint32(info.fguid["C"])
				D := uint32(info.fguid["D"])
				uuidStr := fmt.Sprintf("%08x-%04x-%04x-%04x-%04x%08x",
					A, B>>16, B&0xffff, C>>16, C&0xffff, D)
				if ag, ok := meta.AgentsByUuid[uuidStr]; ok {
					agCopy := ag
					agentEntry = &agCopy
				}
			}
		}

		agentName := devName
		agentUUID := ""
		if agentEntry != nil {
			agentName = agentEntry.DisplayName
			agentUUID = agentEntry.UUID
			if agentEntry.DeveloperName != "" {
				devName = agentEntry.DeveloperName
			}
		}
		if agentName == "" {
			agentName = fmt.Sprintf("Player %d", len(cands)+1)
		}

		rawTeam := mp.Team
		if rawTeam == "" && mp.ActorNetGUID != nil {
			if info := psData[*mp.ActorNetGUID]; info != nil && info.teamActor != nil {
				rawTeam = teamActorToRaw[*info.teamActor]
			}
		}
		if rawTeam == "" {
			// The manifest and the player-state fields both failed to say which
			// side this player is on. The order-based guess keeps the replay
			// usable, but it is a guess: count it so the bundle can say so
			// instead of drawing a roster whose sides may all be inverted.
			inferredTeams++
			if len(cands) >= 5 {
				rawTeam = r0AttackerRaw
			} else {
				rawTeam = r0DefenderRaw
			}
		}
		startTeam := "defender"
		if strings.EqualFold(rawTeam, r0AttackerRaw) || strings.EqualFold(rawTeam, "attacker") {
			startTeam = "attacker"
			if strings.EqualFold(rawTeam, "attacker") {
				rawTeam = r0AttackerRaw
			}
		}

		subj := mp.Subject
		if subj == "" {
			subj = fmt.Sprintf("player-%d", i)
		}
		cands = append(cands, candidate{
			player: replay.Player{
				Subject:            subj,
				AgentUUID:          agentUUID,
				AgentName:          agentName,
				DeveloperName:      devName,
				StartTeam:          startTeam,
				RawTeam:            rawTeam,
				CharacterNetGUID:   mp.CharacterNetGUID,
				PlayerStateNetGUID: mp.ActorNetGUID,
			},
			mp: mp,
		})
	}

	// Order matches in-game replay HUD: defenders first (0..4), attackers second (5..9),
	// sorted by descending playerStateNetGuid within each side.
	var defenders, attackers []candidate
	for _, c := range cands {
		if c.player.StartTeam == "attacker" {
			attackers = append(attackers, c)
		} else {
			defenders = append(defenders, c)
		}
	}
	psGUID := func(c candidate) int64 {
		if c.player.PlayerStateNetGUID != nil {
			return *c.player.PlayerStateNetGUID
		}
		return 0
	}
	sort.SliceStable(defenders, func(i, j int) bool { return psGUID(defenders[i]) > psGUID(defenders[j]) })
	sort.SliceStable(attackers, func(i, j int) bool { return psGUID(attackers[i]) > psGUID(attackers[j]) })
	ordered := append(defenders, attackers...)

	players := make([]replay.Player, 0, len(ordered))
	pawnToSlot := make(map[int64]int)
	psToSlot := make(map[int64]int)
	for slot, c := range ordered {
		c.player.Slot = slot
		players = append(players, c.player)
		if c.mp.ActorNetGUID != nil {
			psToSlot[*c.mp.ActorNetGUID] = slot
			for _, pawn := range psToPawns[*c.mp.ActorNetGUID] {
				pawnToSlot[pawn] = slot
			}
		}
		if c.mp.CharacterNetGUID != nil && *c.mp.CharacterNetGUID > 0 {
			pawnToSlot[*c.mp.CharacterNetGUID] = slot
		}
		for _, pawn := range c.mp.CharacterNetGUIDs {
			if pawn > 0 {
				pawnToSlot[pawn] = slot
			}
		}
	}
	return players, pawnToSlot, psToSlot, inferredTeams
}
