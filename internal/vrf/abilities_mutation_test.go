package vrf

import "testing"

// TestClassifyAbilityActorAllCategories exercises every generic ability
// classification branch in abilities.go (killing surviving boolean/prefix mutants).
func TestClassifyAbilityActorAllCategories(t *testing.T) {
	// Ignored prefixes must return false.
	for _, cp := range []string{
		"",
		"/Game/Characters/Viper/Ability_PoisonCloud.Ability_PoisonCloud_C",
		"/Game/Characters/Chamber/Gun_Headhunter.Gun_Headhunter_C",
		"/Game/Weapons/GameObject_Smoke.GameObject_Smoke_C", // not under /Characters/
		"/Game/Characters/Omen/UnknownPrefix_Smoke.UnknownPrefix_Smoke_C",
	} {
		if rule, ok := classifyAbilityActor(cp, nil); ok || rule != nil {
			t.Errorf("classifyAbilityActor(%q) = (%+v, %v), want (nil, false)", cp, rule, ok)
		}
	}

	// Each supported actor prefix and keyword category must classify accurately.
	cases := []struct {
		cp           string
		wantCategory string
		wantShape    string
	}{
		{"/Game/Characters/Omen/GameObject_DarkCover_Smoke.GameObject_DarkCover_Smoke_C", "smoke", "circle"},
		{"/Game/Characters/Cypher/GameObject_Cyber_Cage.GameObject_Cyber_Cage_C", "smoke", "circle"},
		{"/Game/Characters/Sage/GameObject_Barrier_Wall.GameObject_Barrier_Wall_C", "wall", "wall"},
		{"/Game/Characters/Deadlock/GameObject_Mesh_Barrier.GameObject_Mesh_Barrier_C", "wall", "wall"},
		{"/Game/Characters/Neon/GameObject_FastLane_Tunnel.GameObject_FastLane_Tunnel_C", "wall", "wall"},
		{"/Game/Characters/Viper/GameObject_Toxic_Screen.GameObject_Toxic_Screen_C", "wall", "wall"},
		{"/Game/Characters/Brimstone/Zone_Incendiary_Molotov.Zone_Incendiary_Molotov_C", "molly", "circle"},
		{"/Game/Characters/Phoenix/Zone_HotHands_Fire.Zone_HotHands_Fire_C", "molly", "circle"},
		{"/Game/Characters/Fade/Zone_Seize_Decay.Zone_Seize_Decay_C", "molly", "circle"},
		{"/Game/Characters/Raze/Actor_PaintShells_Explosion.Actor_PaintShells_Explosion_C", "molly", "circle"},
		{"/Game/Characters/Tejo/Zone_Salvo_Mortar.Zone_Salvo_Mortar_C", "molly", "circle"},
		{"/Game/Characters/Viper/Patch_SnakeBite.Patch_SnakeBite_C", "molly", "circle"},
		{"/Game/Characters/Sage/Zone_Orb_Slow.Zone_Orb_Slow_C", "slow", "circle"},
		{"/Game/Characters/Astra/Zone_Nova_Pull.Zone_Nova_Pull_C", "slow", "circle"},
		{"/Game/Characters/Deadlock/Zone_GravNet.Zone_GravNet_C", "slow", "circle"},
		{"/Game/Characters/Skye/Projectile_GuidingLight_Flash.Projectile_GuidingLight_Flash_C", "flash", "point"},
		{"/Game/Characters/Omen/Projectile_Paranoia_Blind.Projectile_Paranoia_Blind_C", "flash", "point"},
		{"/Game/Characters/Breach/Zone_FaultLine_Concuss.Zone_FaultLine_Concuss_C", "flash", "point"},
		{"/Game/Characters/Sova/Projectile_ShockBolt.Projectile_ShockBolt_C", "flash", "point"},
		{"/Game/Characters/Sova/Projectile_Recon_Dart.Projectile_Recon_Dart_C", "recon", "circle"},
		{"/Game/Characters/Fade/Projectile_Haunt_Reveal.Projectile_Haunt_Reveal_C", "recon", "circle"},
		{"/Game/Characters/Deadlock/GameObject_Sonic_Sonar.GameObject_Sonic_Sonar_C", "recon", "circle"},
		{"/Game/Characters/Cypher/GameObject_Spy_Camera.GameObject_Spy_Camera_C", "recon", "circle"},
		{"/Game/Characters/Killjoy/GameObject_Alarm_Turret.GameObject_Alarm_Turret_C", "turret", "point"},
		{"/Game/Characters/Cypher/GameObject_Trip_Wire.GameObject_Trip_Wire_C", "trap", "point"},
		{"/Game/Characters/Chamber/GameObject_Trademark_Trap.GameObject_Trademark_Trap_C", "trap", "point"},
		{"/Game/Characters/Deadlock/GameObject_Sound_Sensor.GameObject_Sound_Sensor_C", "trap", "point"},
		{"/Game/Characters/Fade/GameObject_Seize_Tether.GameObject_Seize_Tether_C", "trap", "point"},
		{"/Game/Characters/Sova/GameObject_Owl_Drone.GameObject_Owl_Drone_C", "drone", "point"},
		{"/Game/Characters/Skye/Pawn_Trailblazer.Pawn_Trailblazer_C", "drone", "point"},
		{"/Game/Characters/Gekko/AIPawn_Wingman.AIPawn_Wingman_C", "drone", "point"},
		{"/Game/Characters/Kayo/Projectile_ZeroPoint.Projectile_ZeroPoint_C", "projectile", "point"},
		{"/Game/Characters/Yoru/Actor_Gatecrash.Actor_Gatecrash_C", "other", "point"},
	}
	for _, tc := range cases {
		rule, ok := classifyAbilityActor(tc.cp, nil)
		if !ok || rule == nil {
			t.Fatalf("classifyAbilityActor(%q) = (nil, false), want category %q", tc.cp, tc.wantCategory)
		}
		if rule.Category != tc.wantCategory || rule.Shape != tc.wantShape {
			t.Errorf("classifyAbilityActor(%q) = (category=%q, shape=%q), want (%q, %q)",
				tc.cp, rule.Category, rule.Shape, tc.wantCategory, tc.wantShape)
		}
	}
}

// TestClassifyAstraStarUsesPassiveSlot ensures Astra's placed Star actors under
// /Characters/Rift/.../Ability_X/... resolve to the Passive (Astral Form) slot
// rather than Ultimate (Cosmic Divide).
func TestClassifyAstraStarUsesPassiveSlot(t *testing.T) {
	for _, cp := range []string{
		"/Game/Characters/Rift/S0/Ability_X/GameObject_Rift_X_TargetedPoint.GameObject_Rift_X_TargetedPoint_C",
		"/Game/Characters/Rift/S0/Ability_X/GameObject_Rift_X_AstralPoint.GameObject_Rift_X_AstralPoint_C",
		"/Game/Characters/Rift/S0/Ability_X/GameObject_Rift_Star.GameObject_Rift_Star_C",
	} {
		rule, ok := classifyAbilityActor(cp, nil)
		if !ok || rule == nil {
			t.Fatalf("classifyAbilityActor(%q) = (nil, false), want Astra Star", cp)
		}
		if rule.Name != "Astra Star" || rule.Category != "star" {
			t.Errorf("classifyAbilityActor(%q) = (%q, %q), want (Astra Star, star)", cp, rule.Name, rule.Category)
		}
		if rule.AbilitySlot == nil || *rule.AbilitySlot != "Passive" {
			t.Errorf("classifyAbilityActor(%q).AbilitySlot = %v, want Passive", cp, rule.AbilitySlot)
		}
	}
	// Cosmic Divide must still resolve to Ultimate wall.
	ult, ok := classifyAbilityActor("/Game/Characters/Rift/S0/Ability_X/GameObject_Rift_X_CosmicDivide.GameObject_Rift_X_CosmicDivide_C", nil)
	if !ok || ult == nil || ult.AbilitySlot == nil || *ult.AbilitySlot != "Ultimate" {
		t.Fatalf("CosmicDivide = %+v (ok=%v), want Ultimate", ult, ok)
	}
}
