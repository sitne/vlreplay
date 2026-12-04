package assets

import "testing"

// TestMergeKeepsCalloutsWhenTheSyncedCatalogHasNone pins the null merge: the
// upstream catalog carries `"callouts": null` for maps without regions, and the
// merge used to overwrite the bundled list with it.
func TestMergeKeepsCalloutsWhenTheSyncedCatalogHasNone(t *testing.T) {
	const mapURL = "/Game/Maps/Jam/Jam"
	local := MapAsset{
		UUID: "u1", DisplayName: "Lotus", MapURL: mapURL,
		Callouts: []MapCallout{{RegionName: "A Site", SuperRegionName: "A"}},
	}
	meta := &Metadata{
		MapsByUrl:     map[string]MapAsset{mapURL: local},
		AgentsByUuid:  map[string]AgentAsset{},
		AgentsByDev:   map[string]AgentAsset{},
		WeaponsByName: map[string]WeaponAsset{},
	}
	synced := &Metadata{
		MapsByUrl: map[string]MapAsset{mapURL: {
			UUID: "u1", DisplayName: "Lotus", MapURL: mapURL,
			Callouts: nil,
		}},
		AgentsByUuid:  map[string]AgentAsset{},
		AgentsByDev:   map[string]AgentAsset{},
		WeaponsByName: map[string]WeaponAsset{},
	}

	mergeSyncedMetadata(meta, synced)

	if got := len(meta.MapsByUrl[mapURL].Callouts); got != 1 {
		t.Fatalf("callouts after merge = %d, want the local one kept", got)
	}
	if got := meta.MapsByUrl[mapURL].DisplayName; got != "Lotus" {
		t.Errorf("display name = %q, want the synced name", got)
	}
}

// TestMergeTakesSyncedCalloutsWhenPresent keeps the other direction: a synced
// catalog with regions is still the authority.
func TestMergeTakesSyncedCalloutsWhenPresent(t *testing.T) {
	const mapURL = "/Game/Maps/Jam/Jam"
	meta := &Metadata{
		MapsByUrl: map[string]MapAsset{mapURL: {
			UUID: "u1", DisplayName: "Lotus", MapURL: mapURL,
			Callouts: []MapCallout{{RegionName: "old"}},
		}},
		AgentsByUuid:  map[string]AgentAsset{},
		AgentsByDev:   map[string]AgentAsset{},
		WeaponsByName: map[string]WeaponAsset{},
	}
	synced := &Metadata{
		MapsByUrl: map[string]MapAsset{mapURL: {
			UUID: "u1", DisplayName: "Lotus", MapURL: mapURL,
			Callouts: []MapCallout{{RegionName: "A Site"}, {RegionName: "B Site"}},
		}},
		AgentsByUuid:  map[string]AgentAsset{},
		AgentsByDev:   map[string]AgentAsset{},
		WeaponsByName: map[string]WeaponAsset{},
	}

	mergeSyncedMetadata(meta, synced)

	if got := len(meta.MapsByUrl[mapURL].Callouts); got != 2 {
		t.Fatalf("callouts after merge = %d, want the synced 2", got)
	}
}
