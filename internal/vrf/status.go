package vrf

import (
	"strings"

	"github.com/sitne/vlreplay/internal/replay"
)

const (
	blindManagerGroup  = "/Script/ShooterGame.BlindManagerComponent"
	effectManagerGroup = "/Script/ShooterGame.EffectManagerComponent_ClassNetCache"
)

// statusExcludeTokens drop effect containers that are cosmetics/plumbing, not
// gameplay debuffs (ported from vlrr's status-extraction exclude list).
var statusExcludeTokens = []string{
	"wallblind", "tunnel_blind", "smokenearsight", "smokescreen_blind",
	"global_smokenearsight", "windup", "_cast", "inprojectilepath", "_equip",
	"_idle", "chargemarker", "worldmap", "flashtrap_", "flashactivatehud",
	"wall_weakened", "wall_equipped", "wall_recalling", "audloop",
	"cooldown", "deployready", "postprocessfadeout",
}

// statusDebuffRules maps a lower-cased effect container path to a bundle
// status-effect kind and label.
var statusDebuffRules = []struct {
	kind   string
	label  string
	tokens []string
}{
	{"nearsight", "Nearsight", []string{"nearsight", "paranoia"}},
	{"blind", "Flashed", []string{"blinded", "flashed", "_blind", "_flash"}},
	{"concuss", "Concussed", []string{"concuss", "stun", "daze"}},
	{"suppress", "Suppressed", []string{"suppress"}},
	{"detain", "Detained", []string{"detain"}},
	{"slow", "Slowed", []string{"slowdebuff", "slowed", "trap_slow", "movinginslowfield"}},
	{"revealed", "Revealed", []string{"losreveal", "revealtarget"}},
	{"tethered", "Tethered", []string{"tethervictim"}},
	{"fragile", "Fragile", []string{"fragileapplied", "vulnerable"}},
	{"fragile", "Decayed", []string{"decay"}},
}

// effectRecord is one continuous-start/stop invocation.
type effectRecord struct {
	kind   string
	source string
	t      int64
	actor  int64
	values map[string]int64
}

// extractStatusEffects ports vlrr's status-effect interval extraction: pair
// MulticastPlayContinuousEffect / MulticastStopContinuousEffect invocations by
// EffectID, filter to gameplay debuff containers, and emit blind/stun/slow/...
// intervals per slot.
func extractStatusEffects(fields []FieldRow, netGUIDs []NetGUIDRow, pawnToSlot map[int64]int) []replay.StatusEffectInterval {
	pathOf := make(map[int64]string, len(netGUIDs))
	for _, ng := range netGUIDs {
		if ng.Path != nil && *ng.Path != "" {
			pathOf[ng.NetGUID] = *ng.Path
		}
	}

	var records []effectRecord
	var pending *effectRecord
	type ctx struct {
		t       int64
		packet  int64
		channel int64
		actor   int64
		object  int64
	}
	var pendingCtx ctx
	flush := func() {
		if pending != nil {
			records = append(records, *pending)
			pending = nil
		}
	}
	for i := range fields {
		f := &fields[i]
		group := ""
		if f.GroupPath != nil {
			group = *f.GroupPath
		}
		if group != blindManagerGroup && group != effectManagerGroup {
			continue
		}
		source, member, hasMember := strings.Cut(f.FieldName, ".")
		kind := ""
		if group == effectManagerGroup {
			switch source {
			case "MulticastPlayContinuousEffect":
				kind = "continuous_start"
			case "MulticastStopContinuousEffect":
				kind = "continuous_stop"
			}
		} else {
			// BlindManager ActiveBlinds[] updates are replicated blind state;
			// the interval timeline is built from starts/stops only, so they
			// only delimit a pending invocation.
			kind = "blind_update"
			if strings.HasPrefix(f.FieldName, "ActiveBlinds[") && strings.Contains(f.FieldName, "].") {
				source = f.FieldName[:strings.LastIndex(f.FieldName, "].")+1]
				member = f.FieldName[strings.LastIndex(f.FieldName, "].")+2:]
			} else {
				flush()
				continue
			}
			_ = hasMember
		}
		if kind != "blind_update" && (!hasMember || member == "") {
			flush()
			continue
		}
		c := ctx{t: f.TimeMs, packet: ptrInt(f.PacketID), channel: ptrInt(f.ChannelIndex), actor: f.ActorNetGUID, object: ptrInt(f.ObjectNetGUID)}
		if pending != nil {
			repeat := pending.kind == kind && pending.source == source &&
				pending.t == c.t && pending.actor == c.actor
			if !repeat {
				flush()
			} else if _, exists := pending.values[member]; exists {
				flush()
			}
		}
		if pending == nil {
			pendingCtx = c
			pending = &effectRecord{kind: kind, source: source, t: c.t, actor: c.actor, values: map[string]int64{}}
		}
		_ = pendingCtx
		if f.ValueI64 != nil {
			pending.values[member] = *f.ValueI64
		}
	}
	flush()

	active := make(map[[2]int]struct {
		t     int64
		kind  string
		label string
	}, 64)
	out := make([]replay.StatusEffectInterval, 0, 64)
	for _, rec := range records {
		slot, ok := pawnToSlot[rec.actor]
		if !ok {
			continue
		}
		eid, hasEID := rec.values["EffectID"]
		if !hasEID {
			continue
		}
		switch rec.kind {
		case "continuous_start":
			container := pathOf[rec.values["EffectContainer"]]
			low := strings.ToLower(container)
			excluded := false
			for _, tok := range statusExcludeTokens {
				if strings.Contains(low, tok) {
					excluded = true
					break
				}
			}
			if excluded {
				continue
			}
			for _, rule := range statusDebuffRules {
				matched := false
				for _, tok := range rule.tokens {
					if strings.Contains(low, tok) {
						matched = true
						break
					}
				}
				if !matched {
					continue
				}
				if rule.kind == "blind" && (strings.Contains(low, "wall") || strings.Contains(low, "tunnel") ||
					strings.Contains(low, "smoke") || strings.Contains(low, "projectile")) {
					continue
				}
				active[[2]int{slot, int(eid)}] = struct {
					t     int64
					kind  string
					label string
				}{rec.t, rule.kind, rule.label}
				break
			}
		case "continuous_stop":
			key := [2]int{slot, int(eid)}
			item, ok := active[key]
			if !ok {
				continue
			}
			delete(active, key)
			if rec.t > item.t {
				out = append(out, replay.StatusEffectInterval{
					Slot: slot, Kind: item.kind, Label: item.label, StartMs: item.t, EndMs: rec.t,
				})
			}
		}
	}
	return out
}

func ptrInt(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}
