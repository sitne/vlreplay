package replay

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/library"
)

// LoadV2T decodes a v2t ReplayDocument (a VOD replay: the JSON with a
// "replayData" object holding map, agents, roster and rounds) and adapts it
// into the unified ReplayBundle shape, porting adaptV2tReplay in
// src/lib/v2tAdapter.ts.
//
// The returned bundle carries per-round snapshot pose tracks in memory, so
// PoseAt and FrameStateAt work without any movement files. meta resolves the
// map ("lotus" -> /Game/Maps/Jam/Jam) and the agents' names and ability icons;
// it may be nil, in which case the document's own slugs are used.
//
// The replay id is left empty; use LoadV2TReplay when the library knows it.
func LoadV2T(raw []byte, source library.ReplaySource, meta *assets.Metadata) (*Bundle, error) {
	return LoadV2TReplay("", raw, source, meta)
}

// LoadV2TReplay is LoadV2T with the library replay id recorded as the bundle's
// ReplayID and MatchID, as adaptV2tReplay takes replayId.
//
// The adapted bundle is validated like a vlrr one: recoverable anomalies go to
// Bundle.Warnings (the adapted bundle is always structurally usable, so the
// hardening checks here never fail a load).
func LoadV2TReplay(replayID string, raw []byte, source library.ReplaySource, meta *assets.Metadata) (*Bundle, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty replay JSON")
	}
	var doc v2tDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("decode v2t replay: %w", err)
	}
	if doc.ReplayData == nil {
		return nil, fmt.Errorf("%w: not a v2t ReplayDocument: no replayData", ErrInvalidReplay)
	}
	bundle, err := adaptV2T(replayID, doc.ReplayData, source, meta)
	if err != nil {
		return nil, err
	}
	bundle.normalize()
	bundle.Provenance = inferProvenance(bundle, doc.ReplayData.Source)
	appendWarnings(bundle, Validate(bundle))
	return bundle, nil
}

// V2TIsDocument reports whether raw looks like a v2t ReplayDocument: its top
// level has a non-null "replayData" object. It ignores other decode errors so a
// dispatcher can label a malformed payload as a v2t document and report the
// adapter's own error.
func V2TIsDocument(raw []byte) bool {
	var probe struct {
		ReplayData json.RawMessage `json:"replayData"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return false
	}
	return len(probe.ReplayData) > 0 && string(probe.ReplayData) != "null"
}

// ---- v2t source JSON contracts, mirroring src/types/replay.ts ----

type v2tDocument struct {
	ReplayData *v2tReplayData `json:"replayData"`
}

type v2tReplayData struct {
	Source string            `json:"source"`
	Map    string            `json:"map"`
	Agents map[string]string `json:"agents"`
	Roster v2tRoster         `json:"roster"`
	Rounds []v2tRound        `json:"rounds"`
}

type v2tRound struct {
	RoundNum     *int     `json:"roundNum"`
	Winner       *string  `json:"winner"`
	WinType      *string  `json:"winType"`
	AttackerTeam string   `json:"attackerTeam"`
	DurationMs   *float64 `json:"durationMs"`
	// FreezetimeEndT is milliseconds from the round's start to the end of the
	// buy phase, i.e. round-local, unlike the bundle's global buyEndMs.
	FreezetimeEndT      *float64               `json:"freezetimeEndT"`
	Events              []v2tEvent             `json:"events"`
	PlayerStates        map[string][]v2tSample `json:"playerStates"`
	UtilityVisuals      []v2tUtilityVisual     `json:"utilityVisuals"`
	UtilityTrajectories []v2tUtilityTrajectory `json:"utilityTrajectories"`
}

type v2tVec2 struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// v2tID is an actor id: the producers write it as a JSON string ("115"), but
// the TypeScript code runs String() over it, so a numeric id is accepted too.
type v2tID string

func (id *v2tID) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || string(data) == "null" {
		*id = ""
		return nil
	}
	if data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*id = v2tID(s)
		return nil
	}
	var f float64
	if err := json.Unmarshal(data, &f); err == nil {
		*id = v2tID(strconv.FormatFloat(f, 'f', -1, 64))
		return nil
	}
	return fmt.Errorf("v2t actor id: unsupported JSON value %s", data)
}

func (id v2tID) String() string { return string(id) }

type v2tEvent struct {
	T          float64  `json:"t"`
	Type       string   `json:"type"`
	ActorID    v2tID    `json:"actorId"`
	TargetID   v2tID    `json:"targetId"`
	Pos        *v2tVec2 `json:"pos"`
	TargetPos  *v2tVec2 `json:"targetPos"`
	ViewVector *v2tVec2 `json:"viewVector"`
	Ability    *string  `json:"ability"`
	Weapon     *string  `json:"weapon"`
	Site       *string  `json:"site"`
	Headshot   bool     `json:"headshot"`
	Wallbang   bool     `json:"wallbang"`
}

type v2tAbilityCharge struct {
	ID      string `json:"id"`
	Charges int    `json:"charges"`
}

type v2tSample struct {
	T            float64            `json:"t"`
	Alive        bool               `json:"alive"`
	Health       *float64           `json:"health"`
	MaxHealth    *float64           `json:"maxHealth"`
	Armor        *float64           `json:"armor"`
	Money        *float64           `json:"money"`
	Weapon       *string            `json:"weapon"`
	LoadoutValue *float64           `json:"loadoutValue"`
	Abilities    []v2tAbilityCharge `json:"abilities"`
}

type v2tUtilityVisual struct {
	TStart  float64  `json:"tStart"`
	TEnd    *float64 `json:"tEnd"`
	ActorID v2tID    `json:"actorId"`
	Team    *string  `json:"team"`
	Ability string   `json:"ability"`
	Shape   string   `json:"shape"`
	Pos     v2tVec2  `json:"pos"`
	EndPos  *v2tVec2 `json:"endPos"`
	Radius  *float64 `json:"radius"`
}

type v2tUtilityTrajectory struct {
	ActorID v2tID                `json:"actorId"`
	Team    *string              `json:"team"`
	Ability string               `json:"ability"`
	Points  []v2tTrajectoryPoint `json:"points"`
}

type v2tTrajectoryPoint struct {
	T          float64  `json:"t"`
	Pos        v2tVec2  `json:"pos"`
	Facing     *v2tVec2 `json:"facing"`
	Confidence *float64 `json:"confidence"`
}

// v2tRosterEntry is one roster value: the player's name and their team label
// ("A"/"B").
type v2tRosterEntry struct {
	Name string `json:"name"`
	Team string `json:"team"`
}

// v2tRoster decodes the roster object while preserving the document's key
// order, so the player-to-slot assignment matches JavaScript's Object.keys:
// integer-like ids first in ascending numeric order, then the rest in document
// order. A plain Go map would scramble the order and move players between
// slots.
type v2tRoster struct {
	order []string
	byID  map[string]v2tRosterEntry
}

func (r *v2tRoster) UnmarshalJSON(data []byte) error {
	r.byID = make(map[string]v2tRosterEntry)
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	open, err := dec.Token()
	if err != nil {
		return err
	}
	if delim, ok := open.(json.Delim); !ok || delim != '{' {
		return errors.New("v2t roster: expected a JSON object")
	}
	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := keyToken.(string)
		if !ok {
			return errors.New("v2t roster: object key is not a string")
		}
		var entry v2tRosterEntry
		if err := dec.Decode(&entry); err != nil {
			return err
		}
		if _, exists := r.byID[key]; !exists {
			r.order = append(r.order, key)
		}
		r.byID[key] = entry
	}
	_, err = dec.Token() // the closing '}'
	return err
}

// orderedKeys returns the roster's actor ids in JavaScript Object.keys order.
func (r *v2tRoster) orderedKeys() []string {
	if r == nil || len(r.order) == 0 {
		return nil
	}
	type indexedKey struct {
		value uint64
		key   string
	}
	indexed := make([]indexedKey, 0, len(r.order))
	rest := make([]string, 0, len(r.order))
	for _, key := range r.order {
		if v, ok := jsArrayIndex(key); ok {
			indexed = append(indexed, indexedKey{value: v, key: key})
		} else {
			rest = append(rest, key)
		}
	}
	sort.SliceStable(indexed, func(i, j int) bool { return indexed[i].value < indexed[j].value })
	out := make([]string, 0, len(r.order))
	for _, item := range indexed {
		out = append(out, item.key)
	}
	return append(out, rest...)
}

// jsArrayIndex reports whether key is a JavaScript array-index key, which is
// what Object.keys sorts numerically before the other keys: the canonical
// decimal form of an integer below 2^32-1.
func jsArrayIndex(key string) (uint64, bool) {
	if key == "" || len(key) > 10 {
		return 0, false
	}
	if key[0] == '0' && len(key) > 1 {
		return 0, false
	}
	for i := 0; i < len(key); i++ {
		if key[i] < '0' || key[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseUint(key, 10, 64)
	if err != nil || v >= 1<<32-1 {
		return 0, false
	}
	return v, true
}

// adaptV2T ports adaptV2tReplay: the players, rounds, kills, hp/weapon/ammo/
// economy/ability-charge timelines, abilities (from utilityVisuals and
// utilityTrajectories) and planted-spike events, with the pose tracks the
// adapter's V2tPoseStore would otherwise hold.
//
// It records the anomalies it can read past in Bundle.Warnings: parts of a
// document the adapter does not draw (unknown event types, unknown ability
// slugs), references to actors that are not in the roster, an unresolvable map,
// a roster that is not a 10 player match, and degenerate documents whose keys
// may have been renamed. The adapted replay stays usable either way.
func adaptV2T(replayID string, rd *v2tReplayData, source library.ReplaySource, meta *assets.Metadata) (*Bundle, error) {
	if rd == nil {
		return nil, fmt.Errorf("%w: not a v2t ReplayDocument: replayData is null", ErrInvalidReplay)
	}
	if len(rd.Rounds) == 0 {
		return nil, fmt.Errorf("%w: not a v2t replay: no rounds", ErrInvalidReplay)
	}
	w := &warningList{}
	if strings.TrimSpace(rd.Map) == "" {
		w.add("v2t document has no map slug; the map cannot be resolved")
	}

	mapAsset := resolveMapAsset(rd.Map, meta)
	mapURL := ""
	if mapAsset != nil {
		mapURL = mapAsset.MapURL
	}
	if mapURL == "" {
		// Fall back to the level path adaptV2tReplay builds from the map slug.
		title := titleCase(rd.Map)
		mapURL = "/Game/Maps/" + title + "/" + title
		if rd.Map != "" && meta != nil {
			w.add("map %q is not in the asset metadata; using the derived level path %q", rd.Map, mapURL)
		}
	}

	// The team that attacks round 1 fixes every player's startTeam: first round
	// attackerTeam 'A' means team A is the attacking start team, and the
	// players whose roles swap later keep their round-1 side. An absent or
	// empty label defaults to 'A', like `rd.rounds[0]?.attackerTeam ?? 'A'`.
	firstAtkTeam := "A"
	if rd.Rounds[0].AttackerTeam != "" {
		firstAtkTeam = rd.Rounds[0].AttackerTeam
	}
	defLabel := "A"
	if firstAtkTeam == "A" {
		defLabel = "B"
	}

	rosterKeys := rd.Roster.orderedKeys()
	switch {
	case len(rosterKeys) == 0:
		w.add("v2t document has no roster: no players are drawn (the roster key may be missing or renamed)")
	case len(rosterKeys) > 10:
		w.add("v2t roster has %d entries; only 10 player slots are drawn", len(rosterKeys))
	case len(rosterKeys) < 10:
		w.add("v2t roster has %d entries, want 10; the missing slots are drawn as empty", len(rosterKeys))
	}
	defIDs := make([]string, 0, len(rosterKeys))
	atkIDs := make([]string, 0, len(rosterKeys))
	for _, id := range rosterKeys {
		switch rd.Roster.byID[id].Team {
		case defLabel:
			defIDs = append(defIDs, id)
		case firstAtkTeam:
			atkIDs = append(atkIDs, id)
		}
	}
	orderedIDs := make([]string, 0, 10)
	orderedIDs = append(orderedIDs, defIDs[:min(5, len(defIDs))]...)
	orderedIDs = append(orderedIDs, atkIDs[:min(5, len(atkIDs))]...)
	if len(orderedIDs) < 10 {
		// A roster that is not an even 5+5 split: fill the remaining slots
		// deterministically in roster order, as adaptV2tReplay does.
		seen := make(map[string]bool, len(orderedIDs))
		for _, id := range orderedIDs {
			seen[id] = true
		}
		for _, id := range rosterKeys {
			if len(orderedIDs) >= 10 {
				break
			}
			if !seen[id] {
				seen[id] = true
				orderedIDs = append(orderedIDs, id)
			}
		}
	}

	players := make([]Player, 0, len(orderedIDs))
	actorToSlot := make(map[string]int, len(orderedIDs))
	customNames := make(map[string]string)
	for slot, actorID := range orderedIDs {
		startTeam := "defender"
		if rd.Roster.byID[actorID].Team == firstAtkTeam {
			startTeam = "attacker"
		}
		rawAgent, ok := rd.Agents[actorID]
		if !ok {
			rawAgent = "Unknown"
		}
		agent := resolveAgentAsset(rawAgent, meta)
		rawTeam := "Blue"
		if startTeam == "attacker" {
			rawTeam = "Red"
		}
		player := Player{
			Slot:               slot,
			Subject:            "v2t_" + actorID,
			CharacterNetGUID:   nil,
			PlayerStateNetGUID: nil,
			StartTeam:          startTeam,
			RawTeam:            rawTeam,
		}
		switch {
		case agent != nil && agent.UUID != "":
			player.AgentUUID = agent.UUID
		default:
			player.AgentUUID = normalizeSlug(rawAgent)
		}
		if agent != nil && agent.DisplayName != "" {
			player.AgentName = agent.DisplayName
		} else {
			player.AgentName = titleCase(rawAgent)
		}
		if agent != nil && agent.DeveloperName != "" {
			player.DeveloperName = agent.DeveloperName
		} else {
			player.DeveloperName = rawAgent
		}
		players = append(players, player)
		actorToSlot[actorID] = slot
		if name := strings.TrimSpace(rd.Roster.byID[actorID].Name); name != "" {
			customNames[player.Subject] = name
		}
	}

	agentAssetBySlot := make(map[int]*assets.AgentAsset, len(players))
	for i := range players {
		player := &players[i]
		name := player.DeveloperName
		if name == "" {
			name = player.AgentName
		}
		agentAssetBySlot[player.Slot] = resolveAgentAsset(name, meta)
	}
	playerBySlot := make(map[int]*Player, len(players))
	for i := range players {
		playerBySlot[players[i].Slot] = &players[i]
	}

	rounds := make([]Round, 0, len(rd.Rounds))
	kills := make([]KillEvent, 0)
	hpTimeline := make([]HpSnapshot, 0)
	weaponTimeline := make([]WeaponChange, 0)
	economyTimeline := make([]EconomyChange, 0)
	abilityChargeTimeline := make([]AbilityChargeChange, 0)
	abilities := make([]AbilityInstance, 0)
	spikePlanted := make([]SpikePlantedEvent, 0)
	tracks := make([]roundPoseTracks, len(rd.Rounds))

	var offsetMs int64
	scoreStartDef, scoreStartAtk := 0, 0

	// Anomaly counters, aggregated into Bundle.Warnings at the end: a VOD
	// document can carry parts this adapter does not model (unknown event and
	// ability slugs, references to actors outside the roster) and drawing on
	// without them is how a silently wrong replay happens.
	unknownEventTypes := make(map[string]int, 4)
	unknownEventTotal := 0
	unknownActorRefs := 0
	snapshotsWithoutPos := 0
	invalidTimes := 0
	roundsWithoutEvents := 0
	roundsWithoutStates := 0

	for rIdx := range rd.Rounds {
		rr := &rd.Rounds[rIdx]
		if len(rr.Events) == 0 {
			roundsWithoutEvents++
		}
		if len(rr.PlayerStates) == 0 {
			roundsWithoutStates++
		}
		roundDur := int64(100_000)
		if rr.DurationMs != nil && *rr.DurationMs != 0 {
			if finiteRoundTime(*rr.DurationMs) {
				roundDur = roundToMs(*rr.DurationMs)
			} else {
				invalidTimes++
			}
			if roundDur <= 0 {
				w.add("round %d: durationMs %v is not positive; the round length falls back to the 2000 ms floor", rIdx, *rr.DurationMs)
			}
		}
		if roundDur < 2000 {
			roundDur = 2000
		}
		resetMs := offsetMs
		buyEndMs := resetMs
		if rr.FreezetimeEndT != nil {
			if finiteRoundTime(*rr.FreezetimeEndT) {
				buyEndMs += roundToMs(*rr.FreezetimeEndT)
			} else {
				invalidTimes++
			}
		}
		endMs := resetMs + roundDur

		attackerStartTeam := "defender"
		if rr.AttackerTeam == firstAtkTeam {
			attackerStartTeam = "attacker"
		}
		winnerStartTeam := ""
		if rr.Winner != nil && *rr.Winner != "" {
			if *rr.Winner == firstAtkTeam {
				winnerStartTeam = "attacker"
			} else {
				winnerStartTeam = "defender"
			}
		}
		switch winnerStartTeam {
		case "defender":
			scoreStartDef++
		case "attacker":
			scoreStartAtk++
		}
		var winningSide *string
		if winnerStartTeam != "" {
			side := "defender"
			if winnerStartTeam == attackerStartTeam {
				side = "attacker"
			}
			winningSide = &side
		}

		slotsTracks := &tracks[rIdx]
		var plantMs, defuseMs, explodeMs *int64
		var plantPos []float64
		var plantSite *string
		var planterSlot, defuserSlot *int

		for eIdx := range rr.Events {
			ev := &rr.Events[eIdx]
			if !finiteRoundTime(ev.T) {
				invalidTimes++
				continue
			}
			tGlobal := resetMs + roundToMs(ev.T)
			var actorSlot *int
			if id := ev.ActorID.String(); id != "" {
				if slot, ok := actorToSlot[id]; ok {
					slot := slot
					actorSlot = &slot
				} else {
					unknownActorRefs++
				}
			}
			var targetSlot *int
			if id := ev.TargetID.String(); id != "" {
				if slot, ok := actorToSlot[id]; ok {
					slot := slot
					targetSlot = &slot
				} else {
					unknownActorRefs++
				}
			}

			switch ev.Type {
			case "snapshot":
				if actorSlot == nil || ev.Pos == nil {
					if ev.Pos == nil {
						snapshotsWithoutPos++
					}
					continue
				}
				vx, vy := 1.0, 0.0
				if ev.ViewVector != nil {
					vx, vy = ev.ViewVector.X, ev.ViewVector.Y
				}
				yaw := math.Atan2(vy, vx) * 180 / math.Pi
				slotsTracks.slots[*actorSlot] = append(slotsTracks.slots[*actorSlot], poseTrack{
					t:   tGlobal,
					x:   ev.Pos.X,
					y:   ev.Pos.Y,
					yaw: mod360(yaw + 360),
				})
			case "kill":
				if targetSlot == nil {
					continue
				}
				weapon := "Unknown"
				if ev.Weapon != nil && *ev.Weapon != "" {
					weapon = titleCase(*ev.Weapon)
				}
				var killerPos, victimPos []float64
				if ev.Pos != nil {
					killerPos = []float64{ev.Pos.X, ev.Pos.Y, 0}
				}
				if ev.TargetPos != nil {
					victimPos = []float64{ev.TargetPos.X, ev.TargetPos.Y, 0}
				}
				kills = append(kills, KillEvent{
					T:             tGlobal,
					Round:         rIdx,
					KillerSlot:    actorSlot,
					VictimSlot:    *targetSlot,
					AssisterSlots: []int{},
					Weapon:        weapon,
					Headshot:      ev.Headshot,
					Wallbang:      ev.Wallbang,
					KillerPos:     killerPos,
					VictimPos:     victimPos,
					Multikill:     1,
				})
				// A kill is also a health snapshot: the victim is at 0 hp from
				// this moment on.
				hpTimeline = append(hpTimeline, HpSnapshot{
					T: tGlobal, Slot: *targetSlot, Hp: 0, Shield: 0, Overheal: 0, Alive: false,
				})
			case "plant":
				plantedAt := tGlobal
				plantMs = &plantedAt
				planterSlot = actorSlot
				if ev.Pos != nil {
					plantPos = []float64{ev.Pos.X, ev.Pos.Y, 0}
				}
				if ev.Site != nil && *ev.Site != "" {
					site := *ev.Site
					plantSite = &site
				} else {
					plantSite = inferPlantSite(plantPos, mapAsset)
				}
			case "defuse":
				defusedAt := tGlobal
				defuseMs = &defusedAt
				defuserSlot = actorSlot
			case "explode":
				explodedAt := tGlobal
				explodeMs = &explodedAt
			default:
				// The producers can add event kinds (real v2t documents already
				// carry "ability" events) that this adapter does not draw. Count
				// them so the loss is visible instead of silent.
				unknownEventTypes[ev.Type]++
				unknownEventTotal++
			}
		}

		if plantMs != nil {
			spikePlanted = append(spikePlanted, SpikePlantedEvent{
				Round:       rIdx,
				T:           *plantMs,
				Site:        plantSite,
				Pos:         plantPos,
				PlanterSlot: planterSlot,
				DefuseMs:    defuseMs,
				DefuserSlot: defuserSlot,
				ExplodeMs:   explodeMs,
			})
		}

		// Round-start alive snapshots, so a round always starts at 100 hp even
		// when the document's playerStates start later.
		for i := range players {
			hpTimeline = append(hpTimeline, HpSnapshot{
				T: resetMs, Slot: players[i].Slot, Hp: 100, Shield: 0, Overheal: 0, Alive: true,
			})
		}

		for actorID, samples := range rr.PlayerStates {
			slot, ok := actorToSlot[actorID]
			if !ok {
				unknownActorRefs++
				continue
			}
			for sIdx := range samples {
				st := &samples[sIdx]
				if !finiteRoundTime(st.T) {
					invalidTimes++
					continue
				}
				tGlobal := resetMs + roundToMs(st.T)
				hp, shield := 0, 0
				if st.Alive {
					hp = clampDocInt(orFloat(st.Health, 100), 0, 200)
					shield = clampDocInt(orFloat(st.Armor, 0), 0, 200)
				}
				hpTimeline = append(hpTimeline, HpSnapshot{
					T: tGlobal, Slot: slot, Hp: hp, Shield: shield, Overheal: 0, Alive: st.Alive,
				})
				if st.Weapon != nil && *st.Weapon != "" {
					weaponTimeline = append(weaponTimeline, WeaponChange{
						T: tGlobal, Slot: slot, Weapon: titleCase(*st.Weapon),
					})
				}
				if st.Money != nil || st.LoadoutValue != nil {
					money := 0.0
					if st.Money != nil {
						money = *st.Money
					} else if st.LoadoutValue != nil {
						money = *st.LoadoutValue
					}
					economyTimeline = append(economyTimeline, EconomyChange{
						T: tGlobal, Slot: slot, Money: clampDocInt(money, 0, 1_000_000), UltPoints: 0,
					})
				}
				if len(st.Abilities) > 0 {
					charges := make([]AbilityCharge, len(st.Abilities))
					for aIdx := range st.Abilities {
						charges[aIdx] = AbilityCharge{
							ID:      st.Abilities[aIdx].ID,
							Charges: st.Abilities[aIdx].Charges,
						}
					}
					abilityChargeTimeline = append(abilityChargeTimeline, AbilityChargeChange{
						T: tGlobal, Slot: slot, Charges: charges,
					})
				}
			}
		}

		// UtilityVisual -> AbilityInstance, as adaptV2tReplay converts the
		// pre-classified utility a VOD producer emits.
		for uIdx := range rr.UtilityVisuals {
			uv := &rr.UtilityVisuals[uIdx]
			if !finiteRoundTime(uv.TStart) || (uv.TEnd != nil && !finiteRoundTime(*uv.TEnd)) {
				invalidTimes++
				continue
			}
			var slot *int
			if id := uv.ActorID.String(); id != "" {
				if actorSlot, ok := actorToSlot[id]; ok {
					actorSlot := actorSlot
					slot = &actorSlot
				} else {
					unknownActorRefs++
				}
			}
			side := utilitySide(uv.Team, slot, firstAtkTeam, attackerStartTeam, playerBySlot)
			cls := classifyUtility(uv.Ability, uv.Shape)
			var casterAsset *assets.AgentAsset
			if slot != nil {
				casterAsset = agentAssetBySlot[*slot]
			}
			icon := resolveAbilityIcon(uv.Ability, casterAsset, meta)
			spawnMs := resetMs + roundToMs(uv.TStart)
			rawEnd := spawnMs + cls.defaultDurMs
			if uv.TEnd != nil {
				rawEnd = resetMs + roundToMs(*uv.TEnd)
			}
			closeMs := rawEnd
			if rawEnd <= spawnMs+250 {
				closeMs = spawnMs + cls.defaultDurMs
			}
			if closeMs > endMs {
				closeMs = endMs
			}

			var wallPoints []AbilityTrackPoint
			if uv.Shape == "line" && uv.EndPos != nil {
				wallPoints = []AbilityTrackPoint{
					{T: spawnMs, X: uv.Pos.X, Y: uv.Pos.Y, Z: 0},
					{T: spawnMs, X: uv.EndPos.X, Y: uv.EndPos.Y, Z: 0},
				}
			}
			var spawnYaw *float64
			if uv.EndPos != nil && (uv.EndPos.X != uv.Pos.X || uv.EndPos.Y != uv.Pos.Y) {
				yaw := mod360(math.Atan2(uv.EndPos.Y-uv.Pos.Y, uv.EndPos.X-uv.Pos.X)*180/math.Pi + 360)
				spawnYaw = &yaw
			}
			radius := cls.defaultRadiusCm
			if uv.Radius != nil && *uv.Radius > 0 {
				radius = *uv.Radius
			}
			shape := ShapeCircle
			switch {
			case uv.Shape == "line":
				shape = ShapeWall
			case cls.category == CategoryRecon:
				shape = ShapePulse
			}
			abilities = append(abilities, AbilityInstance{
				ID:          fmt.Sprintf("v2t_uv_%d_%d", rIdx, uIdx),
				Round:       rIdx,
				Slot:        slot,
				Team:        side,
				ClassPath:   "v2t/" + normalizeSlug(uv.Ability),
				Name:        icon.displayName,
				Category:    cls.category,
				Shape:       shape,
				Color:       teamColorHex(side, cls.category),
				RadiusCm:    radius,
				AbilitySlot: icon.slot,
				IconPath:    icon.iconPath,
				LOSOccluded: cls.losOccluded,
				SubtleRing:  cls.subtleRing,
				SpawnMs:     spawnMs,
				CloseMs:     &closeMs,
				SpawnPos:    []float64{uv.Pos.X, uv.Pos.Y, 0},
				SpawnYaw:    spawnYaw,
				WallPoints:  wallPoints,
			})
		}

		// UtilityTrajectory -> a projectile AbilityInstance whose tracks the
		// renderer draws as a dashed flight path.
		for tIdx := range rr.UtilityTrajectories {
			tr := &rr.UtilityTrajectories[tIdx]
			if len(tr.Points) < 2 {
				continue
			}
			validTimes := true
			for pIdx := range tr.Points {
				if !finiteRoundTime(tr.Points[pIdx].T) {
					validTimes = false
					break
				}
			}
			if !validTimes {
				invalidTimes++
				continue
			}
			var slot *int
			if id := tr.ActorID.String(); id != "" {
				if actorSlot, ok := actorToSlot[id]; ok {
					actorSlot := actorSlot
					slot = &actorSlot
				} else {
					unknownActorRefs++
				}
			}
			side := utilitySide(tr.Team, slot, firstAtkTeam, attackerStartTeam, playerBySlot)
			var casterAsset *assets.AgentAsset
			if slot != nil {
				casterAsset = agentAssetBySlot[*slot]
			}
			icon := resolveAbilityIcon(tr.Ability, casterAsset, meta)
			points := make([]AbilityTrackPoint, len(tr.Points))
			for pIdx := range tr.Points {
				pt := &tr.Points[pIdx]
				var yaw *float64
				if pt.Facing != nil {
					v := mod360(math.Atan2(pt.Facing.Y, pt.Facing.X)*180/math.Pi + 360)
					yaw = &v
				}
				points[pIdx] = AbilityTrackPoint{
					T: resetMs + roundToMs(pt.T), X: pt.Pos.X, Y: pt.Pos.Y, Z: 0, Yaw: yaw,
				}
			}
			spawnMs := points[0].T
			closeMs := points[len(points)-1].T + 1600
			if closeMs > endMs {
				closeMs = endMs
			}
			flightPath := make([][]float64, len(points))
			for pIdx := range points {
				flightPath[pIdx] = []float64{points[pIdx].X, points[pIdx].Y}
			}
			abilities = append(abilities, AbilityInstance{
				ID:          fmt.Sprintf("v2t_traj_%d_%d", rIdx, tIdx),
				Round:       rIdx,
				Slot:        slot,
				Team:        side,
				ClassPath:   "v2t_traj/" + normalizeSlug(tr.Ability),
				Name:        icon.displayName,
				Category:    CategoryProjectile,
				Shape:       ShapePoint,
				Color:       teamColorHex(side, CategoryProjectile),
				RadiusCm:    120,
				AbilitySlot: icon.slot,
				IconPath:    icon.iconPath,
				SpawnMs:     spawnMs,
				CloseMs:     &closeMs,
				SpawnPos:    []float64{points[0].X, points[0].Y, 0},
				SpawnYaw:    points[0].Yaw,
				Tracks:      points,
				Meta: map[string]any{
					"hideBadge":   true,
					"flightPath":  flightPath,
					"flightEndMs": points[len(points)-1].T,
				},
			})
		}

		prevAtkStart := attackerStartTeam
		if rIdx > 0 {
			prevAtkStart = rounds[rIdx-1].AttackerStartTeam
		}
		roundNum := rIdx + 1
		if rr.RoundNum != nil {
			roundNum = *rr.RoundNum
		}
		postRoundMs := endMs
		rounds = append(rounds, Round{
			Index:              rIdx,
			RoundNumber:        max(0, roundNum-1),
			ResetMs:            resetMs,
			StartMs:            resetMs,
			BuyEndMs:           buyEndMs,
			PostRoundMs:        &postRoundMs,
			EndMs:              endMs,
			SideSwitch:         rIdx > 0 && attackerStartTeam != prevAtkStart,
			AttackerStartTeam:  attackerStartTeam,
			PlantMs:            plantMs,
			DefuseMs:           defuseMs,
			ExplodeMs:          explodeMs,
			PlantSite:          plantSite,
			PlantPos:           plantPos,
			WinningSide:        winningSide,
			Result:             mapWinType(rr.WinType),
			ScoreDefenderStart: scoreStartDef,
			ScoreAttackerStart: scoreStartAtk,
			MovementFile:       "",
		})
		offsetMs = endMs
	}

	recordV2TWarnings(w, len(rd.Rounds), roundsWithoutEvents, roundsWithoutStates,
		unknownEventTotal, unknownEventTypes, unknownActorRefs, snapshotsWithoutPos, invalidTimes)

	return &Bundle{
		Version:      7,
		ReplayID:     replayID,
		MatchID:      replayID,
		Branch:       "v2t",
		MapURL:       mapURL,
		DurationMs:   offsetMs,
		TimestampUTC: "",
		Players:      players,
		Rounds:       rounds,

		Kills:                 kills,
		Damages:               []DamageEvent{},
		Shots:                 []ShotEvent{},
		HpTimeline:            hpTimeline,
		WeaponTimeline:        weaponTimeline,
		AmmoTimeline:          []AmmoChange{},
		EconomyTimeline:       economyTimeline,
		AbilityChargeTimeline: abilityChargeTimeline,
		Abilities:             abilities,
		GroundVolumes:         []GroundVolumeInstance{},
		StatusEffects:         []StatusEffectInterval{},
		Spike: SpikeTimeline{
			CarrierTimeline:  []SpikeCarrierPoint{},
			ProgressTimeline: []SpikeProgressPoint{},
			PlantedEvents:    spikePlanted,
		},

		Source:             source,
		DefaultCustomNames: customNames,
		Warnings:           w.list(),
		poseTracks:         tracks,
	}, nil
}

// recordV2TWarnings turns the adapter's anomaly counters into Bundle.Warnings
// entries. Each counter is aggregated into at most one message so a document
// with thousands of unmodelled events does not flood the list.
func recordV2TWarnings(w *warningList, totalRounds, roundsWithoutEvents, roundsWithoutStates,
	unknownEventTotal int, unknownEventTypes map[string]int, unknownActorRefs, snapshotsWithoutPos, invalidTimes int) {
	switch {
	case roundsWithoutEvents == totalRounds:
		w.add("v2t document has no events in any of its %d rounds; the events key may be missing or renamed", totalRounds)
	case roundsWithoutEvents > 0:
		w.add("%d of %d rounds have no events", roundsWithoutEvents, totalRounds)
	}
	if roundsWithoutStates > 0 {
		w.add("%d of %d rounds have no playerStates: hp, money and weapon changes come only from kills and round starts",
			roundsWithoutStates, totalRounds)
	}
	if unknownEventTotal > 0 {
		w.add("%d events have a type the adapter does not draw (%s)", unknownEventTotal, summarizeCounts(unknownEventTypes))
	}
	if unknownActorRefs > 0 {
		w.add("%d events reference an actor that is not in the roster; those references were skipped", unknownActorRefs)
	}
	if snapshotsWithoutPos > 0 {
		w.add("%d snapshot events have no position and were skipped", snapshotsWithoutPos)
	}
	if invalidTimes > 0 {
		w.add("%d document timestamps were not finite numbers and were skipped", invalidTimes)
	}
}

// summarizeCounts renders a name->count map as "name xN, ...", sorted by name
// and capped so a document full of one-off unknown types stays readable.
func summarizeCounts(counts map[string]int) string {
	names := make([]string, 0, len(counts))
	for name := range counts {
		if name == "" {
			names = append(names, "(empty)")
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	const maxNames = 5
	parts := make([]string, 0, min(len(names), maxNames)+1)
	for i, name := range names {
		if i >= maxNames {
			parts = append(parts, fmt.Sprintf("... and %d more", len(names)-maxNames))
			break
		}
		if name == "(empty)" {
			parts = append(parts, fmt.Sprintf("(empty) x%d", counts[""]))
			continue
		}
		parts = append(parts, fmt.Sprintf("%s x%d", name, counts[name]))
	}
	return strings.Join(parts, ", ")
}

// utilitySide resolves which side a utility entry belonged to, as
// adaptV2tReplay's inline expression does: the document's team label wins when
// present (translated through the round's attacker start team), then the
// caster's start team, then unknown.
func utilitySide(team *string, slot *int, firstAtkTeam, attackerStartTeam string, playerBySlot map[int]*Player) *string {
	var side string
	if team != nil && *team != "" {
		teamIsRound1Attacker := *team == firstAtkTeam
		roundStartsAttacking := attackerStartTeam == "attacker"
		if teamIsRound1Attacker == roundStartsAttacking {
			side = "attacker"
		} else {
			side = "defender"
		}
	} else if slot != nil {
		if caster := playerBySlot[*slot]; caster != nil {
			if caster.StartTeam == attackerStartTeam {
				side = "attacker"
			} else {
				side = "defender"
			}
		}
	}
	if side == "" {
		return nil
	}
	return &side
}

// roundToMs converts a v2t timestamp to the bundle's whole-millisecond
// timeline. The producers emit integer milliseconds; anything finer is rounded
// to the nearest millisecond, which is the only lossy step of the adapter. A
// non-finite timestamp cannot be placed on the timeline at all, so it becomes
// 0; callers that care check finiteRoundTime first and warn.
// maxDocumentMs bounds a document timestamp: a replay lasts hours, not aeons. The
// conversion of an out-of-range float to int64 is implementation-defined (Go on
// amd64 yields MinInt64), so an absurd duration turned every later time
// negative and the whole timeline with it.
const maxDocumentMs int64 = 24 * 60 * 60 * 1000

func roundToMs(v float64) int64 {
	if !finiteRoundTime(v) {
		return 0
	}
	if v >= float64(maxDocumentMs) {
		return maxDocumentMs
	}
	if v <= -float64(maxDocumentMs) {
		return -maxDocumentMs
	}
	return int64(math.Round(v))
}

// clampDocInt converts a number from a replay document to an int in [lo, hi].
// It exists for the same reason as roundToMs: a huge or non-finite value would
// otherwise convert to MinInt64 and read as a negative hp, shield or balance.
func clampDocInt(v float64, lo, hi int) int {
	if !finiteRoundTime(v) {
		return lo
	}
	if v <= float64(lo) {
		return lo
	}
	if v >= float64(hi) {
		return hi
	}
	return int(math.Round(v))
}

// finiteRoundTime reports whether a document timestamp is a number the timeline
// can hold. JSON cannot encode NaN or an infinity, but a value decoded from a
// future binary path (or built by hand) can, and int64(NaN) is
// implementation-defined.
func finiteRoundTime(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// orFloat returns *p, or def when p is nil (the v2t "undefined ?? default"
// pattern).
func orFloat(p *float64, def float64) float64 {
	if p == nil {
		return def
	}
	return *p
}
