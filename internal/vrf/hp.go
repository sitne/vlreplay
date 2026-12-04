package vrf

import (
	"math"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/replay"
)

// Armor item shield values, ported from vlrr's _build_hp_timeline.
const (
	heavyArmorShield  = 50
	lightArmorShield  = 25
	plasmaArmorShield = 25
)

// lifeItem is one LifeChangeEvents[N] entry replicated on a damageable
// component.
type lifeItem struct {
	comp      int64
	hasComp   bool
	result    float64
	hasResult bool
	hasAlive  bool
	alive     bool
}

// hpOp is one timeline operation, ordered by (t, priority, slot) like vlrr.
type hpOp struct {
	t     int64
	prio  int
	slot  int
	kind  int // 0 reset, 1 armor, 2 life change, 3 death
	guid  int64
	value int
	open  bool
	items []lifeItem
}

const (
	hpOpReset = iota
	hpOpArmor
	hpOpLife
	hpOpDeath
)

type hpState struct {
	hp       int
	shield   int
	overheal int
	alive    bool
}

// buildHpTimeline ports vlrr's _build_hp_timeline. Health, shields, overheal
// and alive-state come from replicated LifeChangeEvents on the
// DamageableComponent class net cache plus armour-item lifetimes; a
// 100-minus-damage approximation is not used because shields, overheal and
// revives make it wrong.
func buildHpTimeline(
	fields []FieldRow,
	actors []ActorRow,
	rounds []replay.Round,
	netGUIDs []NetGUIDRow,
	pawnToSlot, psToSlot map[int64]int,
	kills []replay.KillEvent,
	numPlayers int,
) []replay.HpSnapshot {
	if numPlayers < 1 {
		numPlayers = 10
	}
	pathOf := make(map[int64]string, len(netGUIDs))
	for _, ng := range netGUIDs {
		if ng.Path != nil && *ng.Path != "" {
			pathOf[ng.NetGUID] = *ng.Path
		}
	}

	type armorEvent struct {
		t    int64
		guid int64
		open bool
	}
	armorValue := make(map[int64]int)
	var armorEvents []armorEvent
	for _, a := range actors {
		if a.Event != "open" && a.Event != "close" {
			continue
		}
		switch {
		case strings.Contains(a.ClassPath, "HeavyArmorItem"):
			armorValue[a.ActorNetGUID] = heavyArmorShield
			armorEvents = append(armorEvents, armorEvent{a.TimeMs, a.ActorNetGUID, a.Event == "open"})
		case strings.Contains(a.ClassPath, "LightArmorItem"), strings.Contains(a.ClassPath, "PlasmaArmorItem"):
			armorValue[a.ActorNetGUID] = lightArmorShield
			armorEvents = append(armorEvents, armorEvent{a.TimeMs, a.ActorNetGUID, a.Event == "open"})
		}
	}

	armorOwners := make(map[int64]int, len(armorValue))
	if len(armorValue) > 0 {
		for i := range fields {
			f := &fields[i]
			if _, ok := armorValue[f.ActorNetGUID]; !ok {
				continue
			}
			if f.FieldName != "Owner" && f.FieldName != "PurchasingPlayerState" && f.FieldName != "Instigator" {
				continue
			}
			if _, exists := armorOwners[f.ActorNetGUID]; exists {
				continue
			}
			v, ok := fieldInt(f)
			if !ok || v == 0 {
				continue
			}
			var slot int
			var found bool
			if f.FieldName == "PurchasingPlayerState" {
				slot, found = psToSlot[v]
			} else {
				slot, found = pawnToSlot[v]
			}
			if found {
				armorOwners[f.ActorNetGUID] = slot
			}
		}
	}

	// LifeChange items grouped by (time, packet, slot, array prefix).
	type lcKey struct {
		t      int64
		packet int64
		slot   int
		prefix string
	}
	lcItems := make(map[lcKey]*lifeItem, 1024)
	var lcOrder []lcKey
	for i := range fields {
		f := &fields[i]
		if f.GroupPath == nil || !strings.Contains(*f.GroupPath, "DamageableComponent_ClassNetCache") {
			continue
		}
		if !strings.Contains(f.FieldName, "LifeChange") || !strings.Contains(f.FieldName, "].") {
			continue
		}
		slot, ok := pawnToSlot[f.ActorNetGUID]
		if !ok {
			continue
		}
		prefix, member, ok := strings.Cut(f.FieldName, "].")
		if !ok {
			continue
		}
		var pkt int64
		if f.PacketID != nil {
			pkt = *f.PacketID
		}
		key := lcKey{t: f.TimeMs, packet: pkt, slot: slot, prefix: prefix}
		it := lcItems[key]
		if it == nil {
			it = &lifeItem{}
			lcItems[key] = it
			lcOrder = append(lcOrder, key)
		}
		switch member {
		case "ChangedComponent":
			if v, ok := fieldInt(f); ok {
				it.comp, it.hasComp = v, true
			}
		case "LifeResult":
			if v, ok := fieldFloat(f); ok {
				it.result = v
				it.hasResult = true
			}
		case "bAliveAfterChange":
			if f.ValueBool != nil {
				it.alive, it.hasAlive = *f.ValueBool, true
			}
		}
	}
	byEvent := make(map[[3]int64][]lifeItem, 256)
	var eventOrder [][3]int64
	// Group in row order (vlrr appends in item-creation order, which is wire
	// order). Only items that carry a LifeResult participate.
	for _, key := range lcOrder {
		it := lcItems[key]
		if !it.hasResult {
			continue
		}
		evKey := [3]int64{key.t, key.packet, int64(key.slot)}
		if _, exists := byEvent[evKey]; !exists {
			eventOrder = append(eventOrder, evKey)
		}
		byEvent[evKey] = append(byEvent[evKey], *it)
	}

	ops := make([]hpOp, 0, len(rounds)*numPlayers+len(armorEvents)+len(byEvent)+len(kills))
	for _, r := range rounds {
		for slot := 0; slot < numPlayers; slot++ {
			ops = append(ops, hpOp{t: r.ResetMs, prio: 0, slot: slot, kind: hpOpReset})
		}
	}
	for _, ev := range armorEvents {
		slot, ok := armorOwners[ev.guid]
		if !ok {
			continue
		}
		ops = append(ops, hpOp{t: ev.t, prio: 1, slot: slot, kind: hpOpArmor, guid: ev.guid, value: armorValue[ev.guid], open: ev.open})
	}
	for _, key := range eventOrder {
		ops = append(ops, hpOp{t: key[0], prio: 2, slot: int(key[2]), kind: hpOpLife, items: byEvent[key]})
	}
	for _, k := range kills {
		if k.VictimSlot < 0 || k.VictimSlot >= numPlayers {
			continue
		}
		ops = append(ops, hpOp{t: k.T, prio: 3, slot: k.VictimSlot, kind: hpOpDeath})
	}
	sort.SliceStable(ops, func(i, j int) bool {
		if ops[i].t != ops[j].t {
			return ops[i].t < ops[j].t
		}
		if ops[i].prio != ops[j].prio {
			return ops[i].prio < ops[j].prio
		}
		return ops[i].slot < ops[j].slot
	})

	state := make([]hpState, numPlayers)
	activeArmors := make([]map[int64]int, numPlayers)
	for i := range activeArmors {
		activeArmors[i] = map[int64]int{}
	}
	for i := range state {
		state[i] = hpState{hp: 100, alive: true}
	}
	snapshots := make([]replay.HpSnapshot, 0, len(ops))
	emit := func(t int64, slot int) {
		if slot < 0 || slot >= numPlayers {
			return
		}
		st := state[slot]
		if n := len(snapshots); n > 0 && snapshots[n-1].T == t && snapshots[n-1].Slot == slot {
			snapshots[n-1].Hp = st.hp
			snapshots[n-1].Shield = st.shield
			snapshots[n-1].Overheal = st.overheal
			snapshots[n-1].Alive = st.alive
			return
		}
		snapshots = append(snapshots, replay.HpSnapshot{
			T: t, Slot: slot, Hp: st.hp, Shield: st.shield, Overheal: st.overheal, Alive: st.alive,
		})
	}
	inBuy := func(t int64) bool {
		for _, r := range rounds {
			if r.ResetMs <= t && t < r.BuyEndMs {
				return true
			}
		}
		return false
	}

	for _, op := range ops {
		if op.slot < 0 || op.slot >= numPlayers {
			continue
		}
		st := &state[op.slot]
		switch op.kind {
		case hpOpReset:
			activeArmors[op.slot] = map[int64]int{}
			*st = hpState{hp: 100, alive: true}
			emit(op.t, op.slot)
		case hpOpArmor:
			if op.open {
				activeArmors[op.slot][op.guid] = op.value
			} else {
				delete(activeArmors[op.slot], op.guid)
			}
			newShield := 0
			for _, v := range activeArmors[op.slot] {
				if v > newShield {
					newShield = v
				}
			}
			if (op.open && newShield > st.shield) || (!op.open && inBuy(op.t) && newShield != st.shield) {
				st.shield = newShield
				emit(op.t, op.slot)
			}
		case hpOpLife:
			changed := false
			for _, it := range op.items {
				compName := ""
				if it.hasComp {
					compName = strings.ToLower(pathOf[it.comp])
				}
				// Round and bound before converting: Ceil turned 100.4 into
				// 101 hp, and int(math.Round(1e300)) is implementation-defined
				// (MinInt64 on amd64), which read as a negative hp while the
				// player stayed alive.
				resVal := 0
				if isFinite(it.result) {
					switch v := math.Round(it.result); {
					case v <= 0:
						resVal = 0
					case v >= 200:
						resVal = 200
					default:
						resVal = int(v)
					}
				}
				switch {
				case strings.Contains(compName, "shield") || strings.Contains(compName, "attacheddamagesection"):
					if st.shield != resVal {
						st.shield = resVal
						changed = true
					}
				case strings.Contains(compName, "overheal") || strings.Contains(compName, "bloodarmor"):
					if st.overheal != resVal {
						st.overheal = resVal
						changed = true
					}
				case strings.Contains(compName, "health") || compName == "":
					if st.hp != resVal {
						st.hp = resVal
						changed = true
					}
					if it.hasAlive {
						alive := it.alive && resVal > 0
						if st.alive != alive {
							st.alive = alive
							changed = true
						}
					}
				}
			}
			if changed {
				emit(op.t, op.slot)
			}
		case hpOpDeath:
			if st.alive || st.hp > 0 {
				st.alive = false
				st.hp = 0
				st.shield = 0
				st.overheal = 0
				emit(op.t, op.slot)
			}
		}
	}
	return snapshots
}
