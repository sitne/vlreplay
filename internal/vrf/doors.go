package vrf

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/replay"
)

// extractMapDoors ports vlrr/backend/map_doors.py: permanent interactive map
// doors (shutters, rotating drawbridges, breakable wall plates) and their
// switch press events, from the persistent-level actors and their replicated
// channel fields.
func extractMapDoors(
	exportDir, mapURL string,
	actors []ActorRow,
	rounds []replay.Round,
	netGUIDs []NetGUIDRow,
	slotSamples [][]movementSample,
	pawnToSlot, psToSlot map[int64]int,
	players []replay.Player,
) []replay.MapDoor {
	specs := replay.KnownMapDoors(mapURL)
	if len(specs) == 0 {
		return nil
	}
	pathOf := make(map[int64]string, len(netGUIDs))
	outerOf := make(map[int64]int64, len(netGUIDs))
	for _, ng := range netGUIDs {
		if ng.Path != nil && *ng.Path != "" {
			pathOf[ng.NetGUID] = *ng.Path
		}
		if ng.OuterNetGUID != nil {
			outerOf[ng.NetGUID] = *ng.OuterNetGUID
		}
	}
	isPersistent := func(guid int64) bool {
		cur := guid
		seen := map[int64]bool{}
		for cur != 0 && !seen[cur] {
			seen[cur] = true
			if pathOf[cur] == "PersistentLevel" {
				return true
			}
			next, ok := outerOf[cur]
			if !ok {
				return false
			}
			cur = next
		}
		return false
	}

	type doorActor struct {
		leaf    string
		kind    string
		channel int64
		guid    int64
		spec    replay.KnownDoorSpec
	}
	doorActors := make(map[string]*doorActor)
	switchActors := make(map[string]int64) // leaf -> channel
	for _, a := range actors {
		leaf := pathOf[a.ActorNetGUID]
		if leaf == "" || !isPersistent(a.ActorNetGUID) {
			continue
		}
		ch := int64(0)
		if a.ChannelIndex != nil {
			ch = *a.ChannelIndex
		}
		switch {
		case strings.Contains(leaf, "WindowShield"):
			if _, ok := doorActors[leaf]; !ok {
				doorActors[leaf] = &doorActor{leaf: leaf, kind: "shutter", channel: ch, guid: a.ActorNetGUID}
			}
		case strings.Contains(leaf, "Drawbridge") && !strings.Contains(leaf, "MinimapObject"):
			if _, ok := doorActors[leaf]; !ok {
				doorActors[leaf] = &doorActor{leaf: leaf, kind: "rotating", channel: ch, guid: a.ActorNetGUID}
			}
		case strings.Contains(leaf, "RespawningWallPlate"):
			if _, ok := doorActors[leaf]; !ok {
				doorActors[leaf] = &doorActor{leaf: leaf, kind: "breakable", channel: ch, guid: a.ActorNetGUID}
			}
		case strings.HasPrefix(leaf, "Switch_"):
			if _, ok := switchActors[leaf]; !ok {
				switchActors[leaf] = ch
			}
		}
	}
	if len(doorActors) == 0 {
		return nil
	}
	// Attach the known geometry/switch config by leaf name and resolve the
	// switch channels named by that config.
	for leaf, da := range doorActors {
		if spec, ok := specs[leaf]; ok {
			da.spec = spec
		}
	}
	channels := map[int64]bool{}
	for _, da := range doorActors {
		channels[da.channel] = true
	}
	for _, swCh := range switchActors {
		channels[swCh] = true
	}
	rows, err := readFieldsByChannels(filepath.Join(exportDir, "fields.parquet"), channels)
	if err != nil {
		return nil
	}
	fieldsByCh := make(map[int64][]*FieldRow, len(channels))
	for i := range rows {
		ch := ptrInt(rows[i].ChannelIndex)
		fieldsByCh[ch] = append(fieldsByCh[ch], &rows[i])
	}
	for _, list := range fieldsByCh {
		sort.SliceStable(list, func(i, j int) bool { return list[i].TimeMs < list[j].TimeMs })
	}

	slotStartTeam := make(map[int]string, len(players))
	for _, p := range players {
		slotStartTeam[p.Slot] = p.StartTeam
	}
	teamAt := func(slot *int, rIdx int) *string {
		if slot == nil {
			return nil
		}
		start, ok := slotStartTeam[*slot]
		if !ok {
			return nil
		}
		if rIdx >= 0 && rIdx < len(rounds) {
			team := "defender"
			if start == rounds[rIdx].AttackerStartTeam {
				team = "attacker"
			}
			return &team
		}
		return &start
	}
	nearestPlayer := func(tMs int64, tx, ty float64, maxDist float64) *int {
		var best *int
		bestDist := maxDist
		for slot, samples := range slotSamples {
			if len(samples) == 0 {
				continue
			}
			idx := sort.Search(len(samples), func(i int) bool { return samples[i].t > tMs }) - 1
			if idx < 0 {
				if absI64(samples[0].t-tMs) > 1500 {
					continue
				}
				idx = 0
			}
			if absI64(samples[idx].t-tMs) > 3000 {
				continue
			}
			d := math.Hypot(samples[idx].x-tx, samples[idx].y-ty)
			if d <= bestDist {
				bestDist = d
				s := slot
				best = &s
			}
		}
		return best
	}
	playerFromDamageRow := func(r *FieldRow) *int {
		gid, ok := fieldInt(r)
		if !ok || gid == 0 {
			return nil
		}
		if strings.Contains(r.FieldName, "Pawn") {
			if s, ok := pawnToSlot[gid]; ok {
				return &s
			}
		}
		if s, ok := pawnToSlot[gid]; ok {
			return &s
		}
		if s, ok := psToSlot[gid]; ok {
			return &s
		}
		return nil
	}

	out := make([]replay.MapDoor, 0, len(doorActors))
	leaves := make([]string, 0, len(doorActors))
	for leaf := range doorActors {
		leaves = append(leaves, leaf)
	}
	sort.Strings(leaves)
	for _, leaf := range leaves {
		da := doorActors[leaf]
		rows := fieldsByCh[da.channel]
		doorID := "door_" + leaf
		name := da.spec.Name
		if name == "" {
			name = leaf
		}
		p1, p2 := da.spec.P1, da.spec.P2
		if len(p1) < 2 || len(p2) < 2 {
			continue
		}
		centerX := (p1[0] + p2[0]) / 2
		centerY := (p1[1] + p2[1]) / 2
		maxHp := da.spec.DefaultMaxHp
		if maxHp == nil && (da.kind == "shutter" || da.kind == "breakable") {
			for _, r := range rows {
				switch r.FieldName {
				case "MaximumLife", "MulticastNotifyHeal.HealTaken", "MulticastNotifyHeal.LifeChangeBySection[0].LifeResult":
					if r.ValueF64 != nil && *r.ValueF64 > 0 {
						v := *r.ValueF64
						maxHp = &v
					}
				}
				if maxHp != nil {
					break
				}
			}
		}
		if maxHp == nil {
			v := 0.0
			maxHp = &v
		}

		switchesMeta := make([]replay.DoorSwitchDef, 0, len(da.spec.Switches))
		switchByCh := make(map[int64]*replay.DoorSwitchDef, len(da.spec.Switches))
		for idx, sc := range da.spec.Switches {
			id := sc.ID
			if id == "" {
				id = fmt.Sprintf("%s_sw_%d", doorID, idx)
			}
			label := sc.Label
			if label == "" {
				label = sc.ActorName
			}
			sw := replay.DoorSwitchDef{ID: id, Label: label, Pos: sc.Pos}
			switchesMeta = append(switchesMeta, sw)
			if ch, ok := switchActors[sc.ActorName]; ok {
				switchesMeta[len(switchesMeta)-1] = sw
				switchByCh[ch] = &switchesMeta[len(switchesMeta)-1]
			}
		}

		initialState := "closed"
		if da.kind == "shutter" {
			initialState = "open"
		}
		var events []replay.DoorStateEvent
		var presses []replay.DoorPressEvent

		switch da.kind {
		case "shutter":
			events, presses, switchesMeta = shutterEvents(rows, rounds, maxHp, switchesMeta, switchByCh, nearestPlayer, teamAt, playerFromDamageRow, centerX, centerY)
		case "rotating":
			events, presses, switchesMeta = rotatingEvents(rows, rounds, switchesMeta, switchByCh, fieldsByCh, nearestPlayer, teamAt, centerX, centerY)
		case "breakable":
			events, presses = breakableEvents(rows, rounds, maxHp, nearestPlayer, teamAt, playerFromDamageRow)
		}
		if events == nil {
			events = []replay.DoorStateEvent{}
		}
		if presses == nil {
			presses = []replay.DoorPressEvent{}
		}
		out = append(out, replay.MapDoor{
			ID:           doorID,
			Kind:         da.kind,
			Name:         name,
			P1:           []float64{round1(p1[0]), round1(p1[1])},
			P2:           []float64{round1(p2[0]), round1(p2[1])},
			InitialState: initialState,
			MaxHp:        maxHp,
			Switches:     switchesMeta,
			Events:       events,
			Presses:      presses,
		})
	}
	return out
}

// switchPress appends a press event for a resolved switch.
func switchPress(presses []replay.DoorPressEvent, sw *replay.DoorSwitchDef, t int64, rIdx int,
	slot *int, team *string, action string, duration int64) []replay.DoorPressEvent {
	if sw == nil {
		return presses
	}
	return append(presses, replay.DoorPressEvent{
		T: t, Round: rIdx, SwitchID: sw.ID, SwitchLabel: sw.Label, Pos: sw.Pos,
		Slot: slot, Team: team, Action: action, DurationMs: duration,
	})
}

func shutterEvents(
	rows []*FieldRow,
	rounds []replay.Round,
	maxHp *float64,
	switchesMeta []replay.DoorSwitchDef,
	switchByCh map[int64]*replay.DoorSwitchDef,
	nearestPlayer func(int64, float64, float64, float64) *int,
	teamAt func(*int, int) *string,
	playerFromDamageRow func(*FieldRow) *int,
	centerX, centerY float64,
) ([]replay.DoorStateEvent, []replay.DoorPressEvent, []replay.DoorSwitchDef) {
	type rawEv struct {
		t    int64
		prio int
		kind string
		ev   replay.DoorStateEvent
	}
	var raw []rawEv
	var presses []replay.DoorPressEvent
	seenStates := map[[2]int64]bool{}
	seenDestroyed := map[int64]bool{}
	destroyTimes := map[int64]bool{}
	dmgByPkt := make(map[[2]int64]*dmgRec)
	for _, r := range rows {
		if r.FieldName == "HandleDoorDestroyed" {
			destroyTimes[r.TimeMs] = true
		}
		if r.FieldName == "MulticastNotifyDamage_Point.LifeChangeEvents[0].LifeResult" ||
			r.FieldName == "MulticastNotifyDamage_Point.LifeChangeEvents[1].LifeResult" ||
			r.FieldName == "MulticastNotifyDamage_Point.EventInstigatorPawn" ||
			r.FieldName == "MulticastNotifyDamage_Point.DamagerPlayerState" {
			pkt := [2]int64{r.TimeMs, ptrInt(r.PacketID)}
			rec := dmgByPkt[pkt]
			if rec == nil {
				rec = &dmgRec{}
				dmgByPkt[pkt] = rec
			}
			switch r.FieldName {
			case "MulticastNotifyDamage_Point.LifeChangeEvents[1].LifeResult":
				if r.ValueF64 != nil {
					rec.hp1 = r.ValueF64
				}
			case "MulticastNotifyDamage_Point.LifeChangeEvents[0].LifeResult":
				if r.ValueF64 != nil {
					rec.hp0 = r.ValueF64
				}
			default:
				if slot := playerFromDamageRow(r); slot != nil && (strings.Contains(r.FieldName, "Pawn") || rec.slot == nil) {
					rec.slot = slot
				}
			}
		}
	}
	for _, r := range rows {
		t := r.TimeMs
		switch {
		case r.FieldName == "MulticastRoundBegin":
			raw = append(raw, rawEv{t, 0, "reset", replay.DoorStateEvent{T: t, State: "open", Hp: maxHp}})
		case r.FieldName == "PlayDoorSounds.New State" || r.FieldName == "UpdateNavLinks.NewState":
			if r.RawBits == nil || len(r.RawBits) == 0 {
				continue
			}
			code := int64(r.RawBits[0] & 0x07)
			key := [2]int64{t, code}
			if seenStates[key] {
				continue
			}
			seenStates[key] = true
			stateMap := map[int64]string{0: "open", 1: "opening", 2: "closing", 3: "closed"}
			st, ok := stateMap[code]
			if !ok {
				continue
			}
			ev := replay.DoorStateEvent{T: t, State: st}
			if st == "opening" || st == "closing" {
				dur := int64(5000)
				ev.DurationMs = &dur
				sw := firstSwitch(switchesMeta)
				sx, sy := centerX, centerY
				if sw != nil && len(sw.Pos) >= 2 {
					sx, sy = sw.Pos[0], sw.Pos[1]
				}
				slot := nearestPlayer(t, sx, sy, 450)
				rIdx := roundIndexForTime(rounds, t)
				ev.ActorSlot = slot
				ev.ActorTeam = teamAt(slot, rIdx)
				if sw != nil {
					ev.SwitchID = &sw.ID
					presses = switchPress(presses, sw, t, rIdx, slot, ev.ActorTeam,
						map[bool]string{true: "open", false: "close"}[st == "opening"], 5000)
				}
			}
			raw = append(raw, rawEv{t, 1, "state", ev})
		case r.FieldName == "HandleDoorDestroyed":
			if seenDestroyed[t] {
				continue
			}
			seenDestroyed[t] = true
			var slot *int
			for pkt, rec := range dmgByPkt {
				if absI64(pkt[0]-t) <= 50 && rec.slot != nil {
					slot = rec.slot
					break
				}
			}
			rIdx := roundIndexForTime(rounds, t)
			ev := replay.DoorStateEvent{T: t, State: "destroyed", Hp: float64Ptr(0), ActorSlot: slot, ActorTeam: teamAt(slot, rIdx)}
			raw = append(raw, rawEv{t, 3, "destroy", ev})
		}
	}
	for pkt, rec := range dmgByPkt {
		hp := rec.hp1
		if hp == nil {
			hp = rec.hp0
		}
		if hp == nil {
			continue
		}
		t := pkt[0]
		if *hp <= 0 {
			continue
		}
		skip := false
		for dt := range destroyTimes {
			if absI64(t-dt) <= 30 {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		v := math.Round(*hp*10) / 10
		raw = append(raw, rawEv{t, 2, "damage", replay.DoorStateEvent{T: t, Hp: &v}})
	}
	sort.SliceStable(raw, func(i, j int) bool {
		if raw[i].t != raw[j].t {
			return raw[i].t < raw[j].t
		}
		return raw[i].prio < raw[j].prio
	})
	curHp := *maxHp
	curState := "open"
	events := make([]replay.DoorStateEvent, 0, len(raw))
	for _, ev := range raw {
		switch ev.kind {
		case "reset":
			curState = "open"
			curHp = *maxHp
			e := ev.ev
			e.State, e.Hp = curState, &curHp
			events = append(events, e)
		case "state":
			curState = ev.ev.State
			e := ev.ev
			e.Hp = &curHp
			events = append(events, e)
		case "damage":
			if curState == "destroyed" || curHp == *ev.ev.Hp {
				continue
			}
			curHp = *ev.ev.Hp
			e := ev.ev
			e.State = curState
			events = append(events, e)
		case "destroy":
			curState = "destroyed"
			curHp = 0
			events = append(events, ev.ev)
		}
	}
	return events, presses, switchesMeta
}

type dmgRec struct {
	hp0  *float64
	hp1  *float64
	slot *int
}

func firstSwitch(sw []replay.DoorSwitchDef) *replay.DoorSwitchDef {
	if len(sw) == 0 {
		return nil
	}
	return &sw[0]
}

func rotatingEvents(
	rows []*FieldRow,
	rounds []replay.Round,
	switchesMeta []replay.DoorSwitchDef,
	switchByCh map[int64]*replay.DoorSwitchDef,
	fieldsByCh map[int64][]*FieldRow,
	nearestPlayer func(int64, float64, float64, float64) *int,
	teamAt func(*int, int) *string,
	centerX, centerY float64,
) ([]replay.DoorStateEvent, []replay.DoorPressEvent, []replay.DoorSwitchDef) {
	var rotStarts []int64
	seenBucket := map[int64]bool{}
	for _, r := range rows {
		if r.Handle != nil && *r.Handle == 17 && r.RawBits != nil && len(r.RawBits) > 0 &&
			(r.RawBits[0] == 1 || r.RawBits[0] == 2) {
			bucket := r.TimeMs / 100
			if !seenBucket[bucket] {
				seenBucket[bucket] = true
				rotStarts = append(rotStarts, r.TimeMs)
			}
		}
	}
	if len(rotStarts) == 0 {
		for _, r := range rows {
			if r.FieldName == "IsActivated" && r.ValueBool != nil && *r.ValueBool {
				bucket := r.TimeMs / 100
				if !seenBucket[bucket] {
					seenBucket[bucket] = true
					rotStarts = append(rotStarts, r.TimeMs)
				}
			}
		}
	}
	sort.Slice(rotStarts, func(i, j int) bool { return rotStarts[i] < rotStarts[j] })

	type swAnim struct {
		t  int64
		sw *replay.DoorSwitchDef
	}
	var swAnimEvents []swAnim
	var swLightOn []int64
	for ch, sw := range switchByCh {
		for _, sr := range fieldsByCh[ch] {
			if strings.Contains(sr.FieldName, "MulticastPlayAnimation") {
				swAnimEvents = append(swAnimEvents, swAnim{sr.TimeMs, sw})
			} else if sr.FieldName == "ToggleLightOn" {
				swLightOn = append(swLightOn, sr.TimeMs)
			}
		}
	}
	sort.Slice(swLightOn, func(i, j int) bool { return swLightOn[i] < swLightOn[j] })

	events := make([]replay.DoorStateEvent, 0, len(rounds)+len(rotStarts)*2)
	var presses []replay.DoorPressEvent
	for _, r := range rounds {
		events = append(events, replay.DoorStateEvent{T: r.ResetMs, State: "closed"})
	}
	for _, tStart := range rotStarts {
		rIdx := roundIndexForTime(rounds, tStart)
		rEnd := tStart + 10000
		if rIdx >= 0 && rIdx < len(rounds) {
			rEnd = rounds[rIdx].EndMs
		}
		dur := int64(10000)
		for _, tOn := range swLightOn {
			if tOn >= tStart+7000 && tOn <= tStart+12500 {
				if d := tOn - tStart; d < dur {
					dur = d
				}
				break
			}
		}
		var pressed *replay.DoorSwitchDef
		bestDT := int64(200)
		for _, anim := range swAnimEvents {
			if d := absI64(anim.t - tStart); d < bestDT {
				bestDT = d
				pressed = anim.sw
			}
		}
		var slot *int
		if pressed != nil && len(pressed.Pos) >= 2 {
			slot = nearestPlayer(tStart, pressed.Pos[0], pressed.Pos[1], 750)
		}
		if slot == nil {
			slot = nearestPlayer(tStart, centerX, centerY, 900)
		}
		team := teamAt(slot, rIdx)
		tFinish := tStart + dur
		if rEnd < tFinish {
			tFinish = rEnd
		}
		durPtr := dur
		startEv := replay.DoorStateEvent{T: tStart, State: "rotating", DurationMs: &durPtr, ActorSlot: slot, ActorTeam: team}
		if pressed != nil {
			startEv.SwitchID = &pressed.ID
			presses = switchPress(presses, pressed, tStart, rIdx, slot, team, "rotate", dur)
		}
		events = append(events, startEv)
		if tFinish > tStart {
			events = append(events, replay.DoorStateEvent{T: tFinish, State: "closed"})
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].T < events[j].T })
	return events, presses, switchesMeta
}

func breakableEvents(
	rows []*FieldRow,
	rounds []replay.Round,
	maxHp *float64,
	nearestPlayer func(int64, float64, float64, float64) *int,
	teamAt func(*int, int) *string,
	playerFromDamageRow func(*FieldRow) *int,
) ([]replay.DoorStateEvent, []replay.DoorPressEvent) {
	resetTimes := map[int64]bool{}
	for _, r := range rounds {
		resetTimes[r.ResetMs] = true
	}
	dieTimes := map[int64]bool{}
	dmgByPkt := make(map[[2]int64]*dmgRec)
	for _, r := range rows {
		switch r.FieldName {
		case "RoundBeginBroadcast":
			resetTimes[r.TimeMs] = true
		case "OnDie":
			dieTimes[r.TimeMs] = true
		case "MulticastNotifyDamage_Point.LifeChangeEvents[0].LifeResult":
			if r.ValueF64 == nil {
				continue
			}
			pkt := [2]int64{r.TimeMs, ptrInt(r.PacketID)}
			rec := dmgByPkt[pkt]
			if rec == nil {
				rec = &dmgRec{}
				dmgByPkt[pkt] = rec
			}
			v := *r.ValueF64
			if rec.hp0 == nil || v < *rec.hp0 {
				rec.hp0 = &v
			}
		case "MulticastNotifyDamage_Point.EventInstigatorPawn", "MulticastNotifyDamage_Point.DamagerPlayerState":
			pkt := [2]int64{r.TimeMs, ptrInt(r.PacketID)}
			rec := dmgByPkt[pkt]
			if rec == nil {
				rec = &dmgRec{}
				dmgByPkt[pkt] = rec
			}
			if slot := playerFromDamageRow(r); slot != nil && (strings.Contains(r.FieldName, "Pawn") || rec.slot == nil) {
				rec.slot = slot
			}
		}
	}
	type rawEv struct {
		t    int64
		prio int
		kind string
		ev   replay.DoorStateEvent
	}
	var raw []rawEv
	curHp := *maxHp
	for rt := range resetTimes {
		raw = append(raw, rawEv{rt, 0, "reset", replay.DoorStateEvent{T: rt, State: "closed", Hp: &curHp}})
	}
	hpByTs := map[int64]float64{}
	for pkt, rec := range dmgByPkt {
		if rec.hp0 == nil {
			continue
		}
		t := pkt[0]
		if cur, ok := hpByTs[t]; !ok || *rec.hp0 < cur {
			hpByTs[t] = *rec.hp0
		}
	}
	tsList := make([]int64, 0, len(hpByTs))
	for t := range hpByTs {
		tsList = append(tsList, t)
	}
	sort.Slice(tsList, func(i, j int) bool { return tsList[i] < tsList[j] })
	for _, t := range tsList {
		hpVal := hpByTs[t]
		if hpVal <= 0 {
			continue
		}
		skip := false
		for dt := range dieTimes {
			if absI64(t-dt) <= 20 {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		v := math.Round(hpVal*10) / 10
		raw = append(raw, rawEv{t, 1, "damage", replay.DoorStateEvent{T: t, Hp: &v}})
	}
	dieList := make([]int64, 0, len(dieTimes))
	for t := range dieTimes {
		dieList = append(dieList, t)
	}
	sort.Slice(dieList, func(i, j int) bool { return dieList[i] < dieList[j] })
	for _, dt := range dieList {
		var slot *int
		for pkt, rec := range dmgByPkt {
			if absI64(pkt[0]-dt) <= 40 && rec.slot != nil {
				slot = rec.slot
				break
			}
		}
		rIdx := roundIndexForTime(rounds, dt)
		raw = append(raw, rawEv{dt, 2, "destroy", replay.DoorStateEvent{T: dt, State: "destroyed", Hp: float64Ptr(0), ActorSlot: slot, ActorTeam: teamAt(slot, rIdx)}})
	}
	sort.SliceStable(raw, func(i, j int) bool {
		if raw[i].t != raw[j].t {
			return raw[i].t < raw[j].t
		}
		return raw[i].prio < raw[j].prio
	})
	curState := "closed"
	hp := *maxHp
	events := make([]replay.DoorStateEvent, 0, len(raw))
	for _, ev := range raw {
		switch ev.kind {
		case "reset":
			curState = "closed"
			hp = *maxHp
			e := ev.ev
			e.Hp = &hp
			events = append(events, e)
		case "damage":
			if curState == "destroyed" || hp == *ev.ev.Hp {
				continue
			}
			hp = *ev.ev.Hp
			e := ev.ev
			e.State = curState
			events = append(events, e)
		case "destroy":
			curState = "destroyed"
			hp = 0
			events = append(events, ev.ev)
		}
	}
	return events, nil
}

func float64Ptr(v float64) *float64 { return &v }
