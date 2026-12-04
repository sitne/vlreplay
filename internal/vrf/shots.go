package vrf

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/sitne/vlreplay/internal/replay"
)

// shotRPCPrefixes are the continuous-effect RPCs vrfkit exports for every
// bullet. vrfkit 0.7.0 has no ServerFire/MulticastFire fields; vlrr builds
// shots from these effect invocations (see
// backend/vrf_pipeline.py:_extract_shots_and_equippables).
var shotRPCPrefixes = []string{
	"ReplayPlayContinuousEffectAtLocation.",
	"MulticastPlayContinuousEffectFromClient.",
	"MulticastPlayOneShotEffectFromClient.",
}

// fieldExportTags is the NetworkGameplayTagNodeIndex handle -> tag name map
// from manifest.json.
type fieldExportTags map[int64]string

// parseFieldExportTags builds the tag map. vrfkit 0.7.0's ghost tag handles
// (517-526 AttackVector, 558 Character, ...) never move within a build, but the
// manifest declares them per replay, so they are read rather than hard-coded.
func parseFieldExportTags(manifest *Manifest) fieldExportTags {
	if manifest == nil {
		return nil
	}
	for _, g := range manifest.NetFieldExportGroups {
		if g.Path != "NetworkGameplayTagNodeIndex" {
			continue
		}
		tags := make(fieldExportTags, len(g.Fields))
		for _, f := range g.Fields {
			if f.Name != "" {
				tags[f.Handle] = f.Name
			}
		}
		return tags
	}
	return nil
}

// tagHandle parses a JSON "tag" value, which the export writes as a number.
func tagHandle(raw json.RawMessage) (int64, bool) {
	var asInt int64
	if err := json.Unmarshal(raw, &asInt); err == nil {
		return asInt, true
	}
	var asFloat float64
	if err := json.Unmarshal(raw, &asFloat); err == nil {
		return int64(asFloat), true
	}
	return 0, false
}

// shotObject is one ObjectValues[] / VectorValues[] element.
type shotObject struct {
	Tag   json.RawMessage `json:"tag"`
	Value json.RawMessage `json:"value"`
}

func parseShotObjects(raw string) []shotObject {
	var out []shotObject
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

// shotTagNames is the subset of the field-export tag table shots need.
type shotTagNames struct {
	attack map[int64]bool
	ps     map[int64]bool
	fs     map[int64]bool
	char   map[int64]bool
}

func newShotTagNames(tags fieldExportTags) shotTagNames {
	out := shotTagNames{
		attack: map[int64]bool{},
		ps:     map[int64]bool{},
		fs:     map[int64]bool{},
		char:   map[int64]bool{},
	}
	for h, name := range tags {
		switch {
		case strings.HasPrefix(name, "FiringState.AttackVector."):
			out.attack[h] = true
		case name == "FiringState.FiringPlayerState":
			out.ps[h] = true
		case name == "FiringState.FiringState":
			out.fs[h] = true
		}
		if strings.Contains(name, "Character") || h == 558 {
			out.char[h] = true
		}
	}
	return out
}

// numValue parses a JSON number-ish value (tag handles arrive as numbers and
// are occasionally re-encoded as strings).
func numValue(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err == nil {
		return int64(f), true
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
			return v, true
		}
	}
	return 0, false
}

// vec3Value parses {"x":..,"y":..,"z":..}.
func vec3Value(raw json.RawMessage) ([]float64, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var v struct {
		X *float64 `json:"x"`
		Y *float64 `json:"y"`
		Z *float64 `json:"z"`
	}
	if err := json.Unmarshal(raw, &v); err != nil || v.X == nil || v.Y == nil {
		return nil, false
	}
	z := 0.0
	if v.Z != nil {
		z = *v.Z
	}
	return []float64{*v.X, *v.Y, z}, true
}

// resolveShotGun walks the outer-NetGUID chain from an object GUID to the
// equippable class that names the weapon.
func resolveShotGun(guid int64, actorClass map[int64]string, outerOf map[int64]int64, pathOf map[int64]string) string {
	cur := guid
	for depth := 0; depth < 8 && cur > 0; depth++ {
		if cp := actorClass[cur]; cp != "" {
			if eq, ok := LookupEquippable(cp); ok {
				return eq.Name
			}
		}
		if p := pathOf[cur]; p != "" {
			if eq, ok := LookupEquippable(p); ok {
				return eq.Name
			}
		}
		next, ok := outerOf[cur]
		if !ok || next == cur {
			break
		}
		cur = next
	}
	return ""
}

// shotEntry is one grouped effect invocation.
type shotEntry struct {
	t       int64
	actor   int64
	packet  int64
	object  int64
	vector  string
	objects string
	origin  string
}

// extractShots ports vlrr's _extract_shots_and_equippables: each
// ReplayPlayContinuousEffect* invocation that carries a FiringState.AttackVector
// becomes one shot with its world origin and direction, its weapon resolved from
// the ObjectValues gun handle and its impact matched from the damage events.
func extractShots(
	fields []FieldRow,
	manifest *Manifest,
	netGUIDs []NetGUIDRow,
	actorClass map[int64]string,
	pawnToSlot, psToSlot map[int64]int,
	rounds []replay.Round,
	damages []replay.DamageEvent,
) []replay.ShotEvent {
	tags := newShotTagNames(parseFieldExportTags(manifest))

	outerOf := make(map[int64]int64, len(netGUIDs))
	pathOf := make(map[int64]string, len(netGUIDs))
	for _, ng := range netGUIDs {
		if ng.OuterNetGUID != nil {
			outerOf[ng.NetGUID] = *ng.OuterNetGUID
		}
		if ng.Path != nil && *ng.Path != "" {
			pathOf[ng.NetGUID] = *ng.Path
		}
	}

	type shotKey struct {
		packet int64
		actor  int64
		object int64
		rpc    string
	}
	grouped := make(map[shotKey]*shotEntry, 4096)
	var order []shotKey
	for i := range fields {
		f := &fields[i]
		rpc, param, ok := splitShotRPC(f.FieldName)
		if !ok {
			continue
		}
		switch param {
		case "VectorValues", "ObjectValues", "248":
		default:
			continue
		}
		var pkt, obj int64
		if f.PacketID != nil {
			pkt = *f.PacketID
		}
		if f.ObjectNetGUID != nil {
			obj = *f.ObjectNetGUID
		}
		k := shotKey{packet: pkt, actor: f.ActorNetGUID, object: obj, rpc: rpc}
		e := grouped[k]
		if e == nil {
			e = &shotEntry{t: f.TimeMs, actor: f.ActorNetGUID, packet: pkt, object: obj}
			grouped[k] = e
			order = append(order, k)
		}
		if f.ValueStr == nil || *f.ValueStr == "" {
			continue
		}
		switch param {
		case "VectorValues":
			e.vector = *f.ValueStr
		case "ObjectValues":
			e.objects = *f.ValueStr
		case "248":
			e.origin = *f.ValueStr
		}
	}

	// Damage impacts by attacker slot for target matching (vlrr matches the
	// nearest impact within 45 ms of the shot).
	dmgBySlot := make(map[int][]int, 16)
	for i := range damages {
		d := &damages[i]
		if d.AttackerSlot != nil && len(d.Impact) > 0 {
			dmgBySlot[*d.AttackerSlot] = append(dmgBySlot[*d.AttackerSlot], i)
		}
	}

	shots := make([]replay.ShotEvent, 0, len(grouped))
	for _, k := range order {
		e := grouped[k]
		if e.vector == "" {
			continue
		}
		var attackVec []float64
		for _, item := range parseShotObjects(e.vector) {
			h, ok := tagHandle(item.Tag)
			if !ok || !tags.attack[h] {
				continue
			}
			if v, ok := vec3Value(item.Value); ok {
				attackVec = v
				break
			}
		}
		if attackVec == nil {
			continue
		}
		origin, ok := parseVec3(ptrOf(e.origin))
		if !ok {
			continue
		}

		slot, hasSlot := pawnToSlot[e.actor]
		weapon := ""
		for _, item := range parseShotObjects(e.objects) {
			h, ok := tagHandle(item.Tag)
			if !ok {
				continue
			}
			val, ok := numValue(item.Value)
			if !ok {
				continue
			}
			if !hasSlot && tags.ps[h] {
				if s, ok := psToSlot[val]; ok {
					slot, hasSlot = s, true
				}
			}
			if !hasSlot && tags.char[h] {
				if s, ok := pawnToSlot[val]; ok {
					slot, hasSlot = s, true
				}
			}
			if weapon == "" && tags.fs[h] {
				weapon = resolveShotGun(val, actorClass, outerOf, pathOf)
			}
			if !hasSlot {
				if s, ok := pawnToSlot[val]; ok {
					slot, hasSlot = s, true
				}
			}
			if weapon == "" {
				if g := resolveShotGun(val, actorClass, outerOf, pathOf); g != "" {
					weapon = g
				}
			}
		}
		if !hasSlot {
			continue
		}
		var target []float64
		for _, idx := range dmgBySlot[slot] {
			d := &damages[idx]
			dt := d.T - e.t
			if dt < 0 {
				dt = -dt
			}
			if dt <= 45 {
				target = d.Impact
				if weapon == "" {
					weapon = d.Weapon
				}
				break
			}
		}
		shots = append(shots, replay.ShotEvent{
			T:      e.t,
			Round:  roundIndexForTime(rounds, e.t),
			Slot:   slot,
			Weapon: weapon,
			Origin: origin,
			Dir:    attackVec,
			Target: target,
		})
	}
	sort.SliceStable(shots, func(i, j int) bool {
		if shots[i].T != shots[j].T {
			return shots[i].T < shots[j].T
		}
		return shots[i].Slot < shots[j].Slot
	})
	return shots
}

// splitShotRPC splits a continuous-effect field name into its RPC and parameter.
func splitShotRPC(fieldName string) (rpc, param string, ok bool) {
	for _, prefix := range shotRPCPrefixes {
		if strings.HasPrefix(fieldName, prefix) {
			return strings.TrimSuffix(prefix, "."), strings.TrimPrefix(fieldName, prefix), true
		}
	}
	return "", "", false
}

// parseVec3 parses an Unreal "(x,y,z)" vector string as vrfkit writes value_str.
func parseVec3(s *string) ([]float64, bool) {
	if s == nil {
		return nil, false
	}
	v := strings.TrimSpace(*s)
	v = strings.TrimPrefix(v, "(")
	v = strings.TrimSuffix(v, ")")
	parts := strings.Split(v, ",")
	if len(parts) != 3 {
		return nil, false
	}
	out := make([]float64, 3)
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return nil, false
		}
		out[i] = f
	}
	return out, true
}

func ptrOf(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
