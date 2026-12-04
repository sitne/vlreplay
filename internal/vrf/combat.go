package vrf

import (
	"math"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

// skillSlotNames maps an ability slot code in a class path to the assets
// ability slot key.
var skillSlotNames = map[string]string{
	"4":       "Grenade",
	"Q":       "Ability1",
	"E":       "Ability2",
	"X":       "Ultimate",
	"C":       "Grenade",
	"Passive": "Passive",
}

// prettyEquippableName reproduces vlrr's _pretty_equippable_name: an
// equippable-table hit wins, then the owning agent's ability display name, then
// a humanised class leaf.
func prettyEquippableName(cp string, meta *assets.Metadata) string {
	if cp == "" {
		return ""
	}
	if eq, ok := LookupEquippableWithMeta(cp, meta); ok {
		return eq.Name
	}
	dev := agentDevFromClass(cp)
	if dev != "" && meta != nil {
		if ag, ok := meta.AgentsByDev[dev]; ok {
			if strings.Contains(cp, "/Passive/") || strings.Contains(cp, "_Passive_") {
				if p, ok := ag.Abilities["Passive"]; ok && p.DisplayName != "" {
					return p.DisplayName
				}
			}
			if m := abilitySlotCodeRe.FindStringSubmatch(cp); len(m) == 2 {
				if apiSlot, ok := skillSlotNames[m[1]]; ok {
					if entry, ok := ag.Abilities[apiSlot]; ok && entry.DisplayName != "" {
						return entry.DisplayName
					}
				}
			}
		}
	}
	leaf := cp
	if idx := strings.LastIndex(cp, "/"); idx >= 0 {
		leaf = cp[idx+1:]
	}
	if idx := strings.Index(leaf, "."); idx >= 0 {
		leaf = leaf[:idx]
	}
	for _, prefix := range []string{"Ability_", "Equippable_", "Gun_"} {
		leaf = strings.TrimPrefix(leaf, prefix)
	}
	return strings.TrimSpace(strings.ReplaceAll(leaf, "_", " "))
}

// isAbilityEquippableClass reports whether a class path names an equippable the
// weapon timeline should display (vlrr's filter).
func isAbilityEquippableClass(cp string) bool {
	if cp == "" {
		return false
	}
	if strings.Contains(cp, "Totem") || strings.Contains(cp, "Tactibear") {
		return false
	}
	if _, ok := LookupEquippable(cp); ok {
		return true
	}
	return strings.Contains(cp, "/Ability_") || strings.Contains(cp, "/Gun_") || strings.Contains(cp, "Equippable_")
}

// fieldInt reads a field's integer value, accepting either value_i64 or the
// Unreal packed-integer raw bits.
func fieldInt(f *FieldRow) (int64, bool) {
	if f.ValueI64 != nil {
		return *f.ValueI64, true
	}
	if v, ok := readIntPacked(f.RawBits); ok {
		return v, true
	}
	return 0, false
}

// fieldFloat reads a field's floating value from value_f64.
func fieldFloat(f *FieldRow) (float64, bool) {
	if f.ValueF64 != nil {
		return *f.ValueF64, true
	}
	return 0, false
}

// extractWeaponTimeline ports vlrr's AresInventory NewCurrentEquippable /
// CurrentEquippable walk.
func extractWeaponTimeline(fields []FieldRow, pawnToSlot map[int64]int, actorClass map[int64]string, meta *assets.Metadata) []replay.WeaponChange {
	out := make([]replay.WeaponChange, 0, 1024)
	last := make(map[int]string, 16)
	for i := range fields {
		f := &fields[i]
		if f.FieldName != "NewCurrentEquippable" && f.FieldName != "CurrentEquippable" {
			continue
		}
		slot, ok := pawnToSlot[f.ActorNetGUID]
		if !ok || f.ValueI64 == nil || *f.ValueI64 == 0 {
			continue
		}
		cp := actorClass[*f.ValueI64]
		if !isAbilityEquippableClass(cp) {
			continue
		}
		name := prettyEquippableName(cp, meta)
		if name == "" || last[slot] == name {
			continue
		}
		last[slot] = name
		out = append(out, replay.WeaponChange{T: f.TimeMs, Slot: slot, Weapon: name})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].T < out[j].T })
	return out
}

// extractAmmoTimeline ports vlrr's AmmoComponent auth-resource walk.
func extractAmmoTimeline(fields []FieldRow, pawnToSlot, psToSlot map[int64]int, netGUIDs []NetGUIDRow) []replay.AmmoChange {
	pathOf := make(map[int64]string, len(netGUIDs))
	for _, ng := range netGUIDs {
		if ng.Path != nil && *ng.Path != "" {
			pathOf[ng.NetGUID] = *ng.Path
		}
	}
	// Gun owner: the gun actor's Owner write names its holder's pawn.
	gunOwners := make(map[int64]int, 256)
	for i := range fields {
		f := &fields[i]
		if f.FieldName != "Owner" {
			continue
		}
		v, ok := fieldInt(f)
		if !ok || v == 0 {
			continue
		}
		if _, exists := gunOwners[f.ActorNetGUID]; exists {
			continue
		}
		if slot, ok := pawnToSlot[v]; ok {
			gunOwners[f.ActorNetGUID] = slot
		} else if slot, ok := psToSlot[v]; ok {
			gunOwners[f.ActorNetGUID] = slot
		}
	}

	out := make([]replay.AmmoChange, 0, 1024)
	last := make(map[int]int, 16)
	for i := range fields {
		f := &fields[i]
		if f.FieldName != "AuthResourceAmount" {
			continue
		}
		if f.GroupPath == nil || !strings.Contains(*f.GroupPath, "AmmoComponent") {
			continue
		}
		if f.ObjectNetGUID != nil && strings.Contains(pathOf[*f.ObjectNetGUID], "Reserve") {
			continue
		}
		slot, ok := gunOwners[f.ActorNetGUID]
		if !ok || f.ValueI64 == nil {
			continue
		}
		val := int(*f.ValueI64)
		if val < 0 || val > 150 {
			continue
		}
		if last[slot] == val {
			continue
		}
		last[slot] = val
		out = append(out, replay.AmmoChange{T: f.TimeMs, Slot: slot, Mag: val})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].T < out[j].T })
	return out
}

// extractEconomyTimeline ports vlrr's Money / NumUltimatePoints walk. Like
// vlrr, a slot starts at 800 credits and 0 ultimate points.
func extractEconomyTimeline(fields []FieldRow, psToSlot map[int64]int) []replay.EconomyChange {
	type econState struct {
		money int
		ult   int
	}
	states := make(map[int]*econState, 16)
	out := make([]replay.EconomyChange, 0, 256)
	for i := range fields {
		f := &fields[i]
		if f.FieldName != "Money" && f.FieldName != "NumUltimatePoints" {
			continue
		}
		slot, ok := psToSlot[f.ActorNetGUID]
		if !ok || f.ValueI64 == nil {
			continue
		}
		st := states[slot]
		if st == nil {
			st = &econState{money: 800}
			states[slot] = st
		}
		val := int(*f.ValueI64)
		changed := false
		if f.FieldName == "Money" {
			if val != st.money {
				st.money = val
				changed = true
			}
		} else if val != st.ult {
			st.ult = val
			changed = true
		}
		if changed {
			out = append(out, replay.EconomyChange{T: f.TimeMs, Slot: slot, Money: st.money, UltPoints: st.ult})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].T < out[j].T })
	return out
}

// extractCrouchTimeline ports vlrr's bCrouchHeld timeline (the only crouch
// field vrfkit 0.7.0 exports on pawns).
func extractCrouchTimeline(fields []FieldRow, pawnToSlot map[int64]int) map[int][]crouchEvent {
	out := make(map[int][]crouchEvent)
	for i := range fields {
		f := &fields[i]
		if f.FieldName != "bCrouchHeld" || f.ValueBool == nil {
			continue
		}
		slot, ok := pawnToSlot[f.ActorNetGUID]
		if !ok {
			continue
		}
		out[slot] = append(out[slot], crouchEvent{t: f.TimeMs, crouched: *f.ValueBool})
	}
	for slot := range out {
		sort.Slice(out[slot], func(i, j int) bool { return out[slot][i].t < out[slot][j].t })
	}
	return out
}

type crouchEvent struct {
	t        int64
	crouched bool
}

// damageInvocation is one MulticastNotifyDamage_{Point,Base} invocation.
type damageInvocation struct {
	t         int64
	packet    int64
	channel   int64
	actor     int64
	object    int64
	function  string
	params    map[string]*FieldRow
	paramSeen int
}

// splitDamageFunction splits a damage RPC field name into function and
// parameter.
func splitDamageFunction(fieldName string) (fn, param string, ok bool) {
	if strings.HasPrefix(fieldName, "MulticastNotifyDamage_Point.") {
		return "MulticastNotifyDamage_Point", strings.TrimPrefix(fieldName, "MulticastNotifyDamage_Point."), true
	}
	if strings.HasPrefix(fieldName, "MulticastNotifyDamage_Base.") {
		return "MulticastNotifyDamage_Base", strings.TrimPrefix(fieldName, "MulticastNotifyDamage_Base."), true
	}
	return "", "", false
}

// iterDamageInvocations groups damage parameter rows the way vrfkit's
// extract_damage_events.py does: a run of rows sharing packet, channel, actor,
// object and function is one invocation; a repeated parameter starts the next.
func iterDamageInvocations(fields []FieldRow, yield func(*damageInvocation)) {
	var cur *damageInvocation
	var key struct {
		packet, channel, actor, object int64
		function                       string
	}
	flush := func() {
		if cur != nil {
			yield(cur)
			cur = nil
		}
	}
	for i := range fields {
		f := &fields[i]
		fn, param, ok := splitDamageFunction(f.FieldName)
		if !ok {
			continue
		}
		var pkt, ch, obj int64
		if f.PacketID != nil {
			pkt = *f.PacketID
		}
		if f.ChannelIndex != nil {
			ch = *f.ChannelIndex
		}
		if f.ObjectNetGUID != nil {
			obj = *f.ObjectNetGUID
		}
		k := struct {
			packet, channel, actor, object int64
			function                       string
		}{pkt, ch, f.ActorNetGUID, obj, fn}
		if cur == nil || k != key || cur.params[param] != nil {
			flush()
			key = k
			cur = &damageInvocation{
				t: f.TimeMs, packet: pkt, channel: ch, actor: f.ActorNetGUID,
				object: obj, function: fn, params: make(map[string]*FieldRow, 16),
			}
		}
		cur.params[param] = f
	}
	flush()
}

// damageFromInvocation converts one invocation into a bundle DamageEvent using
// DamageDealt (not DamageTaken: shields make them differ) plus the
// DamageOrigin/DamageImpactLocation vectors.
func damageFromInvocation(inv *damageInvocation, rounds []replay.Round, pawnToSlot, psToSlot map[int64]int, actorClass map[int64]string, meta *assets.Metadata) (replay.DamageEvent, bool, bool) {
	victimSlot, hasVictim := pawnToSlot[inv.actor]
	var attackerSlot *int
	if f := inv.params["DamagerPlayerState"]; f != nil {
		if v, ok := fieldInt(f); ok && v > 0 {
			if slot, ok := psToSlot[v]; ok {
				s := slot
				attackerSlot = &s
			}
		}
	}
	weapon := ""
	if f := inv.params["EquippableUsed"]; f != nil {
		if v, ok := fieldInt(f); ok && v > 0 {
			weapon = prettyEquippableName(actorClass[v], meta)
		}
	}
	if weapon == "" {
		// DamagerPlayerState fallback weapon resolution happens at kill time.
	}
	amount := 0.0
	if f := inv.params["DamageDealt"]; f != nil {
		if v, ok := fieldFloat(f); ok {
			amount = math.Round(v*10) / 10
		}
	}
	region := int64(0)
	if f := inv.params["RegionalDamage"]; f != nil {
		if v, ok := fieldInt(f); ok {
			region = v
		}
	}
	killed := false
	if f := inv.params["bDamageKilledTarget"]; f != nil && f.ValueBool != nil {
		killed = *f.ValueBool
	}
	wallbang := false
	if f := inv.params["bIsWallPenetration"]; f != nil && f.ValueBool != nil {
		wallbang = *f.ValueBool
	}
	var origin, impact []float64
	if f := inv.params["DamageOrigin"]; f != nil {
		if v, ok := parseVec3(f.ValueStr); ok {
			origin = v
		}
	}
	if f := inv.params["DamageImpactLocation"]; f != nil {
		if v, ok := parseVec3(f.ValueStr); ok {
			impact = v
		}
	}
	reg := "body"
	switch region {
	case 1:
		reg = "head"
	case 2:
		reg = "leg"
	}
	d := replay.DamageEvent{
		T:            inv.t,
		Round:        roundIndexForTime(rounds, inv.t),
		AttackerSlot: attackerSlot,
		Damage:       amount,
		Weapon:       weapon,
		Region:       reg,
		Wallbang:     wallbang,
		Origin:       origin,
		Impact:       impact,
	}
	if hasVictim {
		vs := victimSlot
		d.VictimSlot = &vs
	}
	return d, killed, hasVictim
}

// killFromDamage is a killing blow candidate, paired later against
// events.parquet characterDeath.
type killFromDamage struct {
	t        int64
	round    int
	killer   *int
	victim   int
	weapon   string
	headshot bool
	wallbang bool
	origin   []float64
	impact   []float64
	used     bool
}

// extractDamagesAndKills ports vlrr's damage + kill pipeline:
//   - one DamageEvent per MulticastNotifyDamage invocation (DamageDealt),
//   - kills from events.parquet characterDeath (victim = word1, killer =
//     word0), each paired with its killing blow within [-20, +100] ms,
//   - Spike (within 1.5 s of the explosion) and Fall (self-kill without a
//     weapon) post-processing.
func extractDamagesAndKills(
	fields []FieldRow,
	events []EventRow,
	rounds []replay.Round,
	pawnToSlot, psToSlot map[int64]int,
	actorClass map[int64]string,
	meta *assets.Metadata,
) ([]replay.DamageEvent, []replay.KillEvent) {
	damages := make([]replay.DamageEvent, 0, 1024)
	killCandidates := make([]killFromDamage, 0, 256)

	iterDamageInvocations(fields, func(inv *damageInvocation) {
		d, killed, hasVictim := damageFromInvocation(inv, rounds, pawnToSlot, psToSlot, actorClass, meta)
		damages = append(damages, d)
		if killed && hasVictim {
			killCandidates = append(killCandidates, killFromDamage{
				t:        inv.t,
				round:    d.Round,
				killer:   d.AttackerSlot,
				victim:   *d.VictimSlot,
				weapon:   d.Weapon,
				headshot: d.Region == "head",
				wallbang: d.Wallbang,
				origin:   d.Origin,
				impact:   d.Impact,
			})
		}
	})
	sort.SliceStable(damages, func(i, j int) bool { return damages[i].T < damages[j].T })

	// characterDeath events, in time order.
	deaths := make([]EventRow, 0, 256)
	for _, ev := range events {
		if ev.Group == "characterDeath" {
			deaths = append(deaths, ev)
		}
	}
	sort.SliceStable(deaths, func(i, j int) bool { return deaths[i].Time1 < deaths[j].Time1 })

	kills := make([]replay.KillEvent, 0, len(deaths))
	if len(deaths) > 0 {
		for i := range deaths {
			de := &deaths[i]
			if de.Word1 == nil {
				continue
			}
			victimSlot, ok := pawnToSlot[*de.Word1]
			if !ok {
				continue
			}
			var killCand *killFromDamage
			for ci := range killCandidates {
				kc := &killCandidates[ci]
				if kc.used || kc.victim != victimSlot {
					continue
				}
				if dt := kc.t - de.Time1; dt >= -20 && dt <= 100 {
					killCand = kc
					kc.used = true
					break
				}
			}
			var killerSlot *int
			if de.Word0 != nil {
				if slot, ok := pawnToSlot[*de.Word0]; ok {
					s := slot
					killerSlot = &s
				}
			}
			k := replay.KillEvent{
				T:             de.Time1,
				Round:         roundIndexForTime(rounds, de.Time1),
				VictimSlot:    victimSlot,
				AssisterSlots: []int{},
				Multikill:     1,
			}
			if killCand != nil {
				k.KillerSlot = killCand.killer
				k.Weapon = killCand.weapon
				k.Headshot = killCand.headshot
				k.Wallbang = killCand.wallbang
				k.KillerPos = killCand.origin
				k.VictimPos = killCand.impact
				if k.KillerSlot == nil {
					k.KillerSlot = killerSlot
				}
			} else {
				k.KillerSlot = killerSlot
			}
			if k.Weapon == "" {
				if rIdx := k.Round; rIdx >= 0 && rIdx < len(rounds) && rounds[rIdx].ExplodeMs != nil {
					if diff := k.T - *rounds[rIdx].ExplodeMs; diff <= 1500 && diff >= -1500 {
						k.Weapon = "Spike"
						k.KillerSlot = nil
					}
				}
			}
			if k.Weapon == "" && k.KillerSlot != nil && *k.KillerSlot == k.VictimSlot {
				k.Weapon = "Fall"
			}
			kills = append(kills, k)
		}
	} else {
		// No characterDeath stream (fixtures/other builds): fall back to the
		// killing blows themselves.
		for ci := range killCandidates {
			kc := &killCandidates[ci]
			k := replay.KillEvent{
				T:             kc.t,
				Round:         kc.round,
				KillerSlot:    kc.killer,
				VictimSlot:    kc.victim,
				AssisterSlots: []int{},
				Weapon:        kc.weapon,
				Headshot:      kc.headshot,
				Wallbang:      kc.wallbang,
				KillerPos:     kc.origin,
				VictimPos:     kc.impact,
				Multikill:     1,
			}
			if k.Weapon == "" && k.KillerSlot != nil && *k.KillerSlot == k.VictimSlot {
				k.Weapon = "Fall"
			}
			kills = append(kills, k)
		}
	}
	sort.SliceStable(kills, func(i, j int) bool { return kills[i].T < kills[j].T })
	return damages, kills
}

// activeWeaponAt returns the last weapon the slot equipped at or before tMs.
func activeWeaponAt(weap []replay.WeaponChange, slot int, tMs int64) string {
	idx := sort.Search(len(weap), func(i int) bool { return weap[i].T > tMs }) - 1
	for i := idx; i >= 0; i-- {
		if weap[i].Slot == slot && weap[i].Weapon != "" {
			return weap[i].Weapon
		}
	}
	return "Unknown"
}
