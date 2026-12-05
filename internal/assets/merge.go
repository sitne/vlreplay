package assets

import "strings"

// mergeSyncedMetadata overlays a freshly synced valorant-api catalog on top of
// the local vlrr/v2t caches.
//
// The synced JSON is the authority for names, roles, callouts and transforms,
// but its image fields are remote media URLs: local vlrr/v2t artwork must win so
// the desktop app (which decodes files from disk) keeps working. Entries that
// only exist in the synced catalog are added as-is.
func mergeSyncedMetadata(meta, synced *Metadata) {
	if meta == nil || synced == nil {
		return
	}
	for url, local := range synced.MapsByUrl {
		existing, ok := meta.MapsByUrl[url]
		if !ok {
			meta.MapsByUrl[url] = local
			continue
		}
		existing.UUID = local.UUID
		existing.DisplayName = local.DisplayName
		// The upstream catalog really does carry `"callouts": null` for the
		// modes it has no regions for (the range, TDM, skirmish maps). Replacing
		// the local list with null dropped every callout the bundled catalogue
		// had, so only a non-empty synced list may replace it.
		if len(local.Callouts) > 0 {
			existing.Callouts = local.Callouts
		}
		existing.XMultiplier = local.XMultiplier
		existing.YMultiplier = local.YMultiplier
		existing.XScalarToAdd = local.XScalarToAdd
		existing.YScalarToAdd = local.YScalarToAdd
		// Keep the locally decoded images; only take the remote fallback when
		// there is nothing local to show.
		if shouldReplaceAsset(existing.DisplayIconPath, local.DisplayIconPath) {
			existing.DisplayIconPath = local.DisplayIconPath
		}
		if shouldReplaceAsset(existing.ListViewIconPath, local.ListViewIconPath) {
			existing.ListViewIconPath = local.ListViewIconPath
		}
		meta.MapsByUrl[url] = existing
	}
	for uuid, local := range synced.AgentsByUuid {
		existing, ok := meta.AgentsByUuid[uuid]
		if !ok {
			meta.AgentsByUuid[uuid] = local
			if local.DeveloperName != "" {
				meta.AgentsByDev[strings.ToLower(local.DeveloperName)] = local
			}
			continue
		}
		existing.DisplayName = local.DisplayName
		existing.DeveloperName = local.DeveloperName
		existing.Role = local.Role
		existing.RoleColor = local.RoleColor
		if shouldReplaceAsset(existing.RoleIconPath, local.RoleIconPath) {
			existing.RoleIconPath = local.RoleIconPath
		}
		if shouldReplaceAsset(existing.IconPath, local.IconPath) {
			existing.IconPath = local.IconPath
		}
		if shouldReplaceAsset(existing.KillfeedPath, local.KillfeedPath) {
			existing.KillfeedPath = local.KillfeedPath
		}
		for slot, localAbility := range local.Abilities {
			existingAbility, ok := existing.Abilities[slot]
			if !ok {
				existing.Abilities[slot] = localAbility
				continue
			}
			existingAbility.DisplayName = localAbility.DisplayName
			if shouldReplaceAsset(existingAbility.IconPath, localAbility.IconPath) {
				existingAbility.IconPath = localAbility.IconPath
			}
			existing.Abilities[slot] = existingAbility
		}
		meta.AgentsByUuid[uuid] = existing
		if existing.DeveloperName != "" {
			meta.AgentsByDev[strings.ToLower(existing.DeveloperName)] = existing
		}
	}
	for name, local := range synced.WeaponsByName {
		existing, ok := meta.WeaponsByName[name]
		if !ok {
			meta.WeaponsByName[name] = local
			continue
		}
		existing.UUID = local.UUID
		existing.DisplayName = local.DisplayName
		existing.Category = local.Category
		if local.AssetPath != "" {
			existing.AssetPath = local.AssetPath
		}
		if shouldReplaceAsset(existing.DisplayIconPath, local.DisplayIconPath) {
			existing.DisplayIconPath = local.DisplayIconPath
		}
		if shouldReplaceAsset(existing.KillStreamIconPath, local.KillStreamIconPath) {
			existing.KillStreamIconPath = local.KillStreamIconPath
		}
		meta.WeaponsByName[name] = existing
	}
}

func shouldReplaceAsset(existing, incoming *string) bool {
	if incoming == nil || strings.TrimSpace(*incoming) == "" {
		return false
	}
	if existing == nil || remoteAssetURL(existing) {
		return true
	}
	return strings.HasPrefix(*existing, "/assets/bundled/") && strings.HasPrefix(*incoming, "/assets/local/")
}

func remoteAssetURL(path *string) bool {
	if path == nil {
		return false
	}
	return strings.HasPrefix(*path, "http://") || strings.HasPrefix(*path, "https://")
}
