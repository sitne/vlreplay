package nativeui

// The ability badge art (MAP-18): the icon bitmap every ability and ground
// volume badge draws, resolved from the bundle's own icon path — or, when the
// bundle carried none, from the caster's agent kit in the asset metadata — and
// decoded once into the app's cache. It mirrors the agent icon cache
// (app.go agentIcon): a decoded bitmap is reused for every frame, and a miss is
// remembered so a missing asset is never re-read per frame.
//
// The export snapshot decodes its own bitmaps on the UI thread
// (preloadAbilityArt), exactly like its agent icons, so the worker never paints
// a ui.Bitmap the interactive screen is painting.

import (
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

// abilityArtKey identifies an ability's badge art for the bitmap cache: the
// bundle's own icon path when it has one (a stable key across frames), else the
// caster's agent, the ability slot and the ability name the metadata resolves
// it from.
func abilityArtKey(iconPath, ownerAgentUUID, abilitySlot, name string) string {
	if path := strings.TrimSpace(iconPath); path != "" {
		return "icon:" + path
	}
	agent := strings.TrimSpace(ownerAgentUUID)
	slot := strings.ToLower(strings.TrimSpace(abilitySlot))
	display := strings.ToLower(strings.TrimSpace(name))
	if agent == "" && slot == "" && display == "" {
		return ""
	}
	return "meta:" + agent + "|" + slot + "|" + display
}

// abilityIconAssetPaths resolves an ability's icon to candidate asset keys, in
// the order they are tried. The bundle's icon path comes first: a v2t bundle
// carries an /assets/ key, a vlrr bundle an /api/assets/image/ URL, which is
// the vlrr cache's own relative key. When the path is absent or its file
// cannot be decoded, the caster's agent kit supplies the ability icon (matched
// by slot, then by display name), then every agent's kit in sorted order, as
// the kill feed's ability icon resolution does.
func (a *App) abilityIconAssetPaths(iconPath, ownerAgentUUID, abilitySlot, name string) []string {
	var out []string
	seen := make(map[string]bool, 4)
	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" || seen[path] {
			return
		}
		seen[path] = true
		out = append(out, path)
	}
	if raw := strings.TrimSpace(iconPath); raw != "" {
		switch {
		case strings.HasPrefix(raw, "/assets/"):
			add(raw)
		case strings.HasPrefix(raw, "/api/assets/image/"):
			suffix := strings.TrimPrefix(raw, "/api/assets/image/")
			add("local/" + suffix)
			add("bundled/" + suffix)
			add("vlrr/" + suffix)
		default:
			// A bundle may carry the cache's relative key directly.
			add(raw)
		}
	}
	if a.meta == nil {
		return out
	}
	slot := strings.TrimSpace(abilitySlot)
	tryAgent := func(agent assets.AgentAsset) {
		if slot != "" {
			keys := make([]string, 0, len(agent.Abilities))
			for key := range agent.Abilities {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				ability := agent.Abilities[key]
				if !strings.EqualFold(key, slot) && !strings.EqualFold(ability.Slot, slot) {
					continue
				}
				if ability.IconPath != nil {
					add(*ability.IconPath)
				}
			}
		}
		if path, ok := abilityIconPath(agent, name); ok {
			add(path)
		}
	}
	if ownerAgentUUID != "" {
		if agent, ok := a.meta.AgentsByUuid[ownerAgentUUID]; ok {
			tryAgent(agent)
		}
	}
	uuids := make([]string, 0, len(a.meta.AgentsByUuid))
	for uuid := range a.meta.AgentsByUuid {
		uuids = append(uuids, uuid)
	}
	sort.Strings(uuids)
	for _, uuid := range uuids {
		tryAgent(a.meta.AgentsByUuid[uuid])
	}
	return out
}

// ensureAbilityArt resolves the badge art of every ability and ground volume the
// frame draws, decoding each missing bitmap once. It runs on the UI thread (the
// map painter calls it) and fills the session's ability icon map, which is the
// app's cache for the interactive screen and the snapshot's own map for the
// export worker.
func (a *App) ensureAbilityArt(p *replaySession) {
	if p == nil || p.visual == nil {
		return
	}
	cache := p.abilityIcons
	if cache == nil {
		if a.abilityIcons == nil {
			a.abilityIcons = map[string]*ui.Bitmap{}
		}
		cache = a.abilityIcons
		p.abilityIcons = cache
	}
	if a.abilityIconMisses == nil {
		a.abilityIconMisses = map[string]bool{}
	}
	for i := range p.visual.abilities {
		av := &p.visual.abilities[i]
		a.ensureAbilityBitmap(cache, a.abilityIconMisses, av.iconKey,
			av.iconPath, av.ownerAgentUUID, av.abilitySlot, av.name)
	}
	for i := range p.visual.volumes {
		vv := &p.visual.volumes[i]
		a.ensureAbilityBitmap(cache, a.abilityIconMisses, vv.iconKey,
			vv.iconPath, vv.ownerAgentUUID, "", vv.name)
	}
}

// ensureAbilityBitmap decodes one ability's badge art into cache under key,
// remembering a miss. The cache and misses maps are passed in so the export
// preload can fill a snapshot-owned cache with the same resolution.
func (a *App) ensureAbilityBitmap(cache map[string]*ui.Bitmap, misses map[string]bool, key, iconPath, ownerAgentUUID, abilitySlot, name string) {
	if cache == nil || key == "" {
		return
	}
	if _, ok := cache[key]; ok {
		return
	}
	if misses != nil && misses[key] {
		return
	}
	if bm := a.loadAbilityBitmap(iconPath, ownerAgentUUID, abilitySlot, name); bm != nil {
		cache[key] = bm
		return
	}
	if misses != nil {
		misses[key] = true
	}
}

// loadAbilityBitmap decodes an ability's badge art into a bitmap of its own,
// without caching it. The resolution order is abilityIconAssetPaths'.
func (a *App) loadAbilityBitmap(iconPath, ownerAgentUUID, abilitySlot, name string) *ui.Bitmap {
	for _, path := range a.abilityIconAssetPaths(iconPath, ownerAgentUUID, abilitySlot, name) {
		if bm := a.loadAssetBitmap(path); bm != nil {
			return bm
		}
	}
	return nil
}

// preloadAbilityArt decodes every ability and ground volume icon the bundle can
// draw into a bitmap map the export snapshot owns. It runs on the UI thread when
// the snapshot is captured, so the export worker paints its own bitmaps rather
// than the interactive cache's (ui.Bitmap keeps per-renderer state).
func (a *App) preloadAbilityArt(b *replay.Bundle) map[string]*ui.Bitmap {
	cache := map[string]*ui.Bitmap{}
	if b == nil {
		return cache
	}
	bySlot := make(map[int]*replay.Player, len(b.Players))
	for i := range b.Players {
		player := &b.Players[i]
		if player.Slot >= 0 {
			bySlot[player.Slot] = player
		}
	}
	ownerOf := func(slot *int) string {
		if slot == nil {
			return ""
		}
		if player, ok := bySlot[*slot]; ok {
			return player.AgentUUID
		}
		return ""
	}
	slotName := func(slot *string) string {
		if slot == nil {
			return ""
		}
		return strings.TrimSpace(*slot)
	}
	iconPath := func(path *string) string {
		if path == nil {
			return ""
		}
		return strings.TrimSpace(*path)
	}
	tried := map[string]bool{}
	preload := func(path, owner, slot, name string) {
		key := abilityArtKey(path, owner, slot, name)
		if key == "" {
			return
		}
		if _, ok := cache[key]; ok {
			return
		}
		if _, tried := tried[key]; tried {
			return
		}
		tried[key] = true
		if bm := a.loadAbilityBitmap(path, owner, slot, name); bm != nil {
			cache[key] = bm
		}
	}
	for i := range b.Abilities {
		inst := &b.Abilities[i]
		preload(iconPath(inst.IconPath), ownerOf(inst.Slot), slotName(inst.AbilitySlot), strings.TrimSpace(inst.Name))
	}
	for i := range b.GroundVolumes {
		inst := &b.GroundVolumes[i]
		preload(iconPath(inst.IconPath), ownerOf(inst.Slot), slotName(inst.AbilitySlot), strings.TrimSpace(inst.Name))
	}
	return cache
}

// abilityIconFrom returns the decoded badge bitmap of an ability in a
// session's ability icon map, or nil. The painter takes the bitmap from the
// session rather than the App so the export snapshot's own bitmaps are painted
// on its worker.
func abilityIconFrom(icons map[string]*ui.Bitmap, key string) *ui.Bitmap {
	if key == "" || icons == nil {
		return nil
	}
	return icons[key]
}
