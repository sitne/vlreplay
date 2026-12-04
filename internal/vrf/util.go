package vrf

import (
	"regexp"
	"strings"
)

// abilitySlotCodeRe finds the ability slot code in a VALORANT class path,
// e.g. ".../Ability_Q/..." or "Ability_Wraith_Q_NearsightMissile".
var abilitySlotCodeRe = regexp.MustCompile(`Ability_(?:\w+_)?([4QEXC])[./_]`)

// agentDevFromClass returns the lower-case agent code in
// /Game/Characters/<Code>/ (wraith, hunter, ...), matching vlrr's
// _agent_dev_from_class.
func agentDevFromClass(classPath string) string {
	if classPath == "" {
		return ""
	}
	if m := agentDevRe.FindStringSubmatch(classPath); len(m) == 2 {
		return strings.ToLower(m[1])
	}
	return ""
}

// leafOf returns the class leaf of a UE object path (last path segment, class
// name only: "GameObject_X.GameObject_X_C" -> "GameObject_X_C").
func leafOf(classPath string) string {
	leaf := classPath
	if idx := strings.LastIndex(leaf, "/"); idx >= 0 {
		leaf = leaf[idx+1:]
	}
	if idx := strings.LastIndex(leaf, "."); idx >= 0 {
		leaf = leaf[idx+1:]
	}
	return leaf
}
