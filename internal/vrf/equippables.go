package vrf

import (
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
)

// EquippableInfo maps a VALORANT UE equippable class path to its display name
// and category, ported from vrfkit/tools/equippable_table.py.
type EquippableInfo struct {
	Name     string
	Category string
}

var equippableByPath map[string]EquippableInfo

func init() {
	type def struct {
		path     string
		name     string
		category string
		aliases  []string
	}
	defs := []def{
		{"/Game/Characters/_Core/Equippable_Unarmed.Equippable_Unarmed_C", "Unarmed", "unarmed", nil},
		{"/Game/Equippables/Melee/Ability_Melee_Base.Ability_Melee_Base_C", "Melee", "melee", nil},
		{"/Game/Equippables/Bomb/BombEquippable.BombEquippable_C", "Spike", "bomb", nil},
		{"/Game/Equippables/Guns/Sidearms/BasePistol/BasePistol.BasePistol_C", "Classic", "sidearm", nil},
		{"/Game/Equippables/Guns/Sidearms/Slim/SawedOffShotgun.SawedOffShotgun_C", "Shorty", "sidearm", nil},
		{"/Game/Equippables/Guns/Sidearms/AutoPistol/AutomaticPistol.AutomaticPistol_C", "Frenzy", "sidearm", nil},
		{"/Game/Equippables/Guns/Sidearms/Luger/LugerPistol.LugerPistol_C", "Ghost", "sidearm", nil},
		{"/Game/Equippables/Guns/Sidearms/Compact/CompactPistol.CompactPistol_C", "Compact Pistol", "sidearm", nil},
		{"/Game/Equippables/Guns/Sidearms/Revolver/RevolverPistol.RevolverPistol_C", "Sheriff", "sidearm", nil},
		{"/Game/Equippables/Guns/SubMachineGuns/Vector/Vector.Vector_C", "Stinger", "smg", nil},
		{"/Game/Equippables/Guns/SubMachineGuns/MP5/SubMachineGun_MP5.SubMachineGun_MP5_C", "Spectre", "smg", nil},
		{"/Game/Equippables/Guns/Shotguns/PumpShotgun/PumpShotgun.PumpShotgun_C", "Bucky", "shotgun", nil},
		{"/Game/Equippables/Guns/Shotguns/AutoShotgun/AutomaticShotgun.AutomaticShotgun_C", "Judge", "shotgun", nil},
		{"/Game/Equippables/Guns/Rifles/Burst/AssaultRifle_Burst.AssaultRifle_Burst_C", "Bulldog", "rifle", nil},
		{"/Game/Equippables/Guns/Rifles/BattleRifle/BattleRifle.BattleRifle_C", "Warden", "rifle", nil},
		{"/Game/Equippables/Guns/SniperRifles/Dmr/DMR.DMR_C", "Guardian", "rifle", []string{"/Game/Equippables/Guns/SniperRifles/DMR/DMR.DMR_C"}},
		{"/Game/Equippables/Guns/Rifles/Carbine/AssaultRifle_ACR.AssaultRifle_ACR_C", "Phantom", "rifle", nil},
		{"/Game/Equippables/Guns/Rifles/AK/AssaultRifle_AK.AssaultRifle_AK_C", "Vandal", "rifle", nil},
		{"/Game/Equippables/Guns/SniperRifles/Leversniper/LeverSniperRifle.LeverSniperRifle_C", "Marshal", "sniper_rifle", nil},
		{"/Game/Equippables/Guns/SniperRifles/Boltsniper/BoltSniper.BoltSniper_C", "Operator", "sniper_rifle", nil},
		{"/Game/Equippables/Guns/SniperRifles/Doublesniper/DS_Gun.DS_Gun_C", "Outlaw", "sniper_rifle", nil},
		{"/Game/Equippables/Guns/HvyMachineGuns/LMG/LightMachineGun.LightMachineGun_C", "Ares", "machine_gun", nil},
		{"/Game/Equippables/Guns/HvyMachineGuns/HMG/HeavyMachineGun.HeavyMachineGun_C", "Odin", "machine_gun", nil},
		{"/Game/Characters/Deadeye/S0/Ability_Q/Gun/Gun_Deadeye_Q_Pistol.Gun_Deadeye_Q_Pistol_C", "Headhunter", "ability", nil},
		{"/Game/Characters/Deadeye/S0/Ability_X/Gun_Giantslayer/Gun_Deadeye_X_Giantslayer_Prototype_FIreRatePrototype.Gun_Deadeye_X_Giantslayer_Prototype_FireRatePrototype_C", "Tour de Force", "ability", nil},
	}

	equippableByPath = make(map[string]EquippableInfo, len(defs)*3)
	for _, d := range defs {
		info := EquippableInfo{Name: d.name, Category: d.category}
		paths := append([]string{d.path}, d.aliases...)
		for _, p := range paths {
			equippableByPath[p] = info
			if idx := strings.LastIndex(p, "."); idx != -1 {
				pkg := p[:idx]
				cls := p[idx+1:]
				equippableByPath[pkg] = info
				equippableByPath["Default__"+cls] = info
			}
		}
	}
}

// LookupEquippable resolves a class path or archetype name to its weapon name.
func LookupEquippable(path string) (EquippableInfo, bool) {
	if path == "" {
		return EquippableInfo{}, false
	}
	if info, ok := equippableByPath[path]; ok {
		return info, true
	}
	if idx := strings.LastIndex(path, "."); idx != -1 {
		if info, ok := equippableByPath["Default__"+path[idx+1:]]; ok {
			return info, true
		}
	}
	return EquippableInfo{}, false
}

// LookupEquippableWithMeta resolves a weapon class path via the static table
// first, then falls back to valorant-api.com/v1/weapons assetPath directory
// matching (ShooterGame/Content/... -> /Game/...) so newly added VALORANT
// weapons resolve automatically with zero code changes.
func LookupEquippableWithMeta(path string, meta *assets.Metadata) (EquippableInfo, bool) {
	if info, ok := LookupEquippable(path); ok {
		return info, true
	}
	if path == "" || meta == nil || len(meta.WeaponsByName) == 0 {
		return EquippableInfo{}, false
	}
	lowPath := strings.ToLower(path)
	for _, w := range meta.WeaponsByName {
		dir := weaponAssetDir(w.AssetPath)
		if dir != "" && strings.HasPrefix(lowPath, dir) {
			return EquippableInfo{Name: w.DisplayName, Category: strings.ToLower(w.Category)}, true
		}
	}
	return EquippableInfo{}, false
}

func weaponAssetDir(assetPath string) string {
	ap := strings.TrimSpace(assetPath)
	if ap == "" {
		return ""
	}
	ap = strings.ReplaceAll(ap, "\\", "/")
	low := strings.ToLower(ap)
	if strings.HasPrefix(low, "shootergame/content/") {
		low = "/game/" + low[len("shootergame/content/"):]
	} else if !strings.HasPrefix(low, "/game/") {
		return ""
	}
	idx := strings.LastIndex(low, "/")
	if idx <= len("/game/") {
		return ""
	}
	return low[:idx+1]
}
