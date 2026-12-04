package replay

import (
	"math"
	"testing"
)

// testPoseBundle is a bundle whose poses come from in-memory snapshot tracks,
// so the frame-state tests can pin every player's position: slots 0 and 1 sit
// still at (7100, 5100) and (7300, 5400), the other slots have no samples and
// therefore invalid poses, as the TypeScript stateAtTime tests set them up.
func testPoseBundle() *Bundle {
	bundle := &Bundle{
		Rounds: []Round{
			{
				Index: 0, RoundNumber: 0, ResetMs: 0, StartMs: 0, BuyEndMs: 30_000,
				PostRoundMs: ptr(int64(85_000)), EndMs: 90_000,
				AttackerStartTeam: "attacker",
				PlantMs:           ptr(int64(55_000)), DefuseMs: ptr(int64(80_000)),
				PlantSite: ptr("A"), PlantPos: []float64{7500, 5600, 0},
				WinningSide: ptr("defender"), Result: ptr("defuse"),
				ScoreDefenderStart: 1, ScoreAttackerStart: 0, MovementFile: "rounds/r0.bin",
			},
			{
				Index: 1, RoundNumber: 1, ResetMs: 90_000, StartMs: 90_000, BuyEndMs: 120_000,
				PostRoundMs: ptr(int64(195_000)), EndMs: 200_000,
				SideSwitch:        true,
				AttackerStartTeam: "defender",
				PlantMs:           ptr(int64(150_000)), ExplodeMs: ptr(int64(195_000)),
				PlantSite: ptr("B"), PlantPos: []float64{2000, 3000, 0},
				WinningSide: ptr("attacker"), Result: ptr("detonate"),
				ScoreDefenderStart: 1, ScoreAttackerStart: 1, MovementFile: "rounds/r1.bin",
			},
		},
		Players: []Player{
			{
				Slot: 0, Subject: "p0", AgentUUID: "omen", AgentName: "Omen",
				DeveloperName: "Wraith", StartTeam: "defender", RawTeam: "Blue",
			},
			{
				Slot: 1, Subject: "p1", AgentUUID: "jett", AgentName: "Jett",
				DeveloperName: "Wushu", StartTeam: "attacker", RawTeam: "Red",
			},
		},
	}
	tracks := make([]roundPoseTracks, len(bundle.Rounds))
	for roundIndex := range tracks {
		tracks[roundIndex].slots[0] = []poseTrack{
			{t: 0, x: 7100, y: 5100, yaw: 0},
			{t: 10_000_000, x: 7100, y: 5100, yaw: 0},
		}
		tracks[roundIndex].slots[1] = []poseTrack{
			{t: 0, x: 7300, y: 5400, yaw: 0},
			{t: 10_000_000, x: 7300, y: 5400, yaw: 0},
		}
	}
	bundle.poseTracks = tracks

	kill := func(t int64, round int, killer, victim int, assisters []int, weapon string, headshot bool, killerPos, victimPos []float64, multikill int) KillEvent {
		return KillEvent{
			T: t, Round: round, KillerSlot: ptr(killer), VictimSlot: victim,
			AssisterSlots: assisters, Weapon: weapon, Headshot: headshot,
			KillerPos: killerPos, VictimPos: victimPos, Multikill: multikill,
		}
	}
	bundle.Kills = []KillEvent{
		kill(58_000, 0, 0, 1, []int{0}, "Vandal", true, []float64{7000, 5000, 0}, []float64{7400, 5500, 0}, 1),
		kill(58_200, 0, 0, 1, nil, "Vandal", false, nil, nil, 2),
		kill(58_300, 0, 0, 1, nil, "Vandal", false, nil, nil, 3),
		kill(58_400, 0, 0, 1, nil, "Vandal", false, nil, nil, 4),
		kill(58_500, 0, 0, 1, nil, "Vandal", false, nil, nil, 5),
		kill(58_600, 0, 0, 1, nil, "Classic", false, nil, nil, 1),
		kill(160_000, 1, 1, 0, nil, "Phantom", false, []float64{2200, 3100, 0}, nil, 1),
	}
	bundle.Shots = []ShotEvent{
		{T: 57_700, Round: 0, Slot: 0, Weapon: "Vandal", Origin: []float64{7000, 5000, 0}, Dir: []float64{1, 0, 0}, Target: []float64{7400, 5500, 0}},
		{T: 57_900, Round: 0, Slot: 0, Weapon: "Vandal", Origin: []float64{7000, 5000, 0}, Dir: []float64{1, 0, 0}, Target: []float64{7400, 5500, 0}},
	}
	bundle.HpTimeline = []HpSnapshot{
		{T: 0, Slot: 0, Hp: 100, Shield: 50, Alive: true},
		{T: 0, Slot: 1, Hp: 100, Shield: 25, Alive: true},
		{T: 58_000, Slot: 1, Hp: 0, Shield: 0, Alive: false},
		{T: 90_000, Slot: 0, Hp: 100, Shield: 0, Overheal: 25, Alive: true},
	}
	bundle.WeaponTimeline = []WeaponChange{
		{T: 1000, Slot: 0, Weapon: "Vandal"},
		{T: 1000, Slot: 1, Weapon: "Phantom"},
	}
	bundle.AmmoTimeline = []AmmoChange{{T: 40_000, Slot: 0, Mag: 21}}
	bundle.EconomyTimeline = []EconomyChange{{T: 1000, Slot: 0, Money: 3900, UltPoints: 4}}
	bundle.AbilityChargeTimeline = []AbilityChargeChange{
		{T: 1000, Slot: 0, Charges: []AbilityCharge{{ID: "smoke", Charges: 2}}},
	}
	bundle.Abilities = []AbilityInstance{
		{
			ID: "ab1", Round: 0, Slot: ptr(0), Team: ptr("defender"),
			ClassPath: "smoke", Name: "Dark Cover", Category: CategorySmoke, Shape: ShapeCircle,
			Color: "#1de9b6", RadiusCm: 400, SpawnMs: 40_000, CloseMs: ptr(int64(55_000)),
			SpawnPos: []float64{6000, 4000, 0},
			Tracks: []AbilityTrackPoint{
				{T: 40_500, X: 6200, Y: 4200, Z: 0, Yaw: ptr(10.0)},
				{T: 41_000, X: 6400, Y: 4400, Z: 0, Yaw: ptr(350.0)},
			},
			WallPoints: []AbilityTrackPoint{
				{T: 40_200, X: 6000, Y: 4000, Z: 0},
				{T: 45_000, X: 6400, Y: 4400, Z: 0},
			},
		},
		{
			ID: "ab_spawn_lerp", Round: 0, Slot: ptr(0), Team: ptr("defender"),
			ClassPath: "flash", Name: "Flash", Category: CategoryFlash, Shape: ShapePoint,
			Color: "#38bdf8", RadiusCm: 350, SpawnMs: 42_000,
			SpawnPos: []float64{1000, 1000, 0},
			Tracks: []AbilityTrackPoint{
				{T: 42_500, X: 2000, Y: 2000, Z: 0},
				{T: 43_000, X: 3000, Y: 2000, Z: 0},
			},
		},
	}
	bundle.GroundVolumes = []GroundVolumeInstance{
		{
			ID: "gv1", Round: 0, Slot: ptr(0), Team: ptr("defender"),
			ClassPath: "snake-bite", Name: "Snake Bite", Category: CategoryMolly,
			Color: "#2dd4bf", SpawnMs: 50_000, CloseMs: ptr(int64(56_000)),
			Snapshots: []GroundVolumeSnapshot{
				{T: 50_500, Polygons: [][][]float64{{{6000, 4000}, {6200, 4000}, {6200, 4200}}}},
			},
		},
	}
	bundle.StatusEffects = []StatusEffectInterval{
		{Slot: 0, Kind: EffectSlow, Label: "Slowed", StartMs: 40_000, EndMs: 52_000},
		{Slot: 0, Kind: EffectSlow, Label: "Duplicate Slow", StartMs: 40_000, EndMs: 52_000},
		{Slot: 1, Kind: EffectBlind, Label: "Blinded After Death", StartMs: 58_000, EndMs: 62_000},
	}
	doorPress := func(t int64, round int, durationMs int64, slot int) DoorPressEvent {
		return DoorPressEvent{
			T: t, Round: round, SwitchID: "sw1", SwitchLabel: "Switch A",
			Pos: []float64{6900, 5000}, Slot: ptr(slot), Team: ptr("defender"),
			Action: "rotate", DurationMs: durationMs,
		}
	}
	bundle.MapDoors = []MapDoor{
		{
			ID: "door-a", Kind: DoorKindRotating, Name: "A Door",
			P1: []float64{7000, 5000}, P2: []float64{7000, 5200},
			InitialState: DoorStateClosed,
			Events: []DoorStateEvent{
				{T: 35_000, State: DoorStateRotating, DurationMs: ptr(int64(10_000)), ActorSlot: ptr(0), ActorTeam: ptr("defender"), SwitchID: ptr("sw1")},
				{T: 45_000, State: DoorStateOpen}, // actor-less open resets the last action
			},
			Presses: []DoorPressEvent{doorPress(35_000, 0, 8000, 0)},
		},
		{
			ID: "shutter-b", Kind: DoorKindShutter, Name: "B Shutter",
			P1: []float64{2000, 2000}, P2: []float64{2200, 2000},
			InitialState: DoorStateOpen, MaxHp: ptr(400.0),
			Events: []DoorStateEvent{
				{T: 42_000, State: DoorStateClosing, DurationMs: ptr(int64(5000)), Hp: ptr(350.0), ActorSlot: ptr(1)},
				{T: 48_000, State: DoorStateOpening, DurationMs: ptr(int64(4000))},
				{T: 54_000, State: DoorStateDestroyed, Hp: ptr(0.0)},
			},
		},
	}
	bundle.Spike = SpikeTimeline{
		CarrierTimeline: []SpikeCarrierPoint{
			{T: 1000, Kind: SpikeCarrierPlayer, Slot: ptr(1), InHand: true, Pos: []float64{100, 200, 0}},
			{T: 100_000, Kind: SpikeCarrierLoose, Pos: []float64{2000, 3000, 0}},
		},
		ProgressTimeline: []SpikeProgressPoint{
			{T: 53_000, Kind: "plant", Slot: ptr(1), Progress: 0.01},  // <= 0.01 ignored
			{T: 54_800, Kind: "plant", Slot: ptr(1), Progress: 0.6},   // active
			{T: 54_950, Kind: "plant", Slot: ptr(1), Progress: 0.995}, // >= 0.995 ignored
		},
	}
	return bundle
}

// TestFrameStateAtBuyAndLive ports the buy/live assertions of
// stateAtTime.test.ts: phase, clock, score, spike carrier, doors, weapon,
// money, ult points and ability charges.
func TestFrameStateAtBuyAndLive(t *testing.T) {
	bundle := testPoseBundle()

	buy := bundle.FrameStateAt(15_000)
	if buy == nil {
		t.Fatal("nil frame state in the buy phase")
	}
	if buy.RoundPhase != PhaseBuy || buy.ClockText != "0:15" {
		t.Errorf("buy frame = %s %q, want buy 0:15", buy.RoundPhase, buy.ClockText)
	}
	if buy.ScoreDefender != 0 || buy.ScoreAttacker != 0 {
		t.Errorf("buy score = %d-%d, want 0-0", buy.ScoreDefender, buy.ScoreAttacker)
	}
	if buy.Spike.Status != SpikeStatusCarried {
		t.Errorf("spike status = %q, want carried", buy.Spike.Status)
	}
	if want := []float64{7300, 5400, 0}; !equalFloats(buy.Spike.Pos, want) {
		t.Errorf("spike pos = %v, want %v (the carrier's pose)", buy.Spike.Pos, want)
	}
	carrier := buy.Players[1]
	if !carrier.HasSpike || !carrier.SpikeInHand {
		t.Errorf("player 1 hasSpike/spikeInHand = %v/%v, want true/true", carrier.HasSpike, carrier.SpikeInHand)
	}
	if !buy.ActiveDoors[0].BlocksVision {
		t.Error("a closed rotating door should block vision")
	}
	if buy.Players[0].Weapon != "Vandal" {
		t.Errorf("player 0 weapon = %q, want Vandal", buy.Players[0].Weapon)
	}
	if buy.Players[0].Money != 3900 || buy.Players[0].UltPoints != 4 {
		t.Errorf("player 0 money/ult = %d/%d, want 3900/4", buy.Players[0].Money, buy.Players[0].UltPoints)
	}
	if got := buy.Players[0].AbilityCharges; len(got) != 1 || got[0].ID != "smoke" || got[0].Charges != 2 {
		t.Errorf("player 0 charges = %+v, want smoke x2", got)
	}

	live := bundle.FrameStateAt(125_000)
	if live.RoundPhase != PhaseLive || live.ClockText != "1:35" {
		t.Errorf("round 2 start = %s %q, want live 1:35", live.RoundPhase, live.ClockText)
	}
	if live.Spike.Status != SpikeStatusDropped {
		t.Errorf("round 2 spike = %q, want dropped", live.Spike.Status)
	}
	if live.Players[0].Overheal != 25 {
		t.Errorf("player 0 overheal = %d, want 25", live.Players[0].Overheal)
	}
	if live.Players[0].MagAmmo != nil {
		t.Errorf("player 0 magAmmo = %v, want nil (the only ammo entry is from round 1)", *live.Players[0].MagAmmo)
	}
	if len(live.Players[0].AbilityCharges) != 0 {
		t.Errorf("player 0 charges = %+v, want none (round 1 only)", live.Players[0].AbilityCharges)
	}
	if pose := live.Players[0].Pose; !pose.Valid || pose.X != 7100 || pose.Y != 5100 {
		t.Errorf("player 0 pose = %+v, want the still track at 7100,5100", pose)
	}
}

// TestFrameStateAtAbilitiesAndVolumes ports the ability, wall point, ground
// volume and door assertions of stateAtTime.test.ts.
func TestFrameStateAtAbilitiesAndVolumes(t *testing.T) {
	bundle := testPoseBundle()

	if progress := bundle.FrameStateAt(53_000).Spike.ActiveProgress; progress != nil {
		t.Errorf("plant progress 0.01 should be hidden, got %+v", progress)
	}
	progress := bundle.FrameStateAt(54_900).Spike.ActiveProgress
	if progress == nil || progress.Kind != "plant" || progress.Progress != 0.6 || progress.Slot == nil || *progress.Slot != 1 {
		t.Errorf("active plant progress = %+v, want plant slot 1 0.6", progress)
	}
	if bundle.FrameStateAt(54_950).Spike.ActiveProgress != nil {
		t.Error("plant progress 0.995 should be hidden")
	}
	if bundle.FrameStateAt(54_800+451).Spike.ActiveProgress != nil {
		t.Error("plant progress older than 450 ms should be hidden")
	}

	prePlant := bundle.FrameStateAt(54_950)
	if prePlant.RoundPhase != PhaseLive {
		t.Errorf("phase before plant = %q, want live", prePlant.RoundPhase)
	}
	if len(prePlant.ActiveGroundVolumes) != 1 {
		t.Fatalf("activeGroundVolumes = %d, want 1", len(prePlant.ActiveGroundVolumes))
	}
	if polygons := prePlant.ActiveGroundVolumes[0].Polygons; len(polygons) != 1 || len(polygons[0]) != 3 {
		t.Errorf("ground volume polygons = %v, want one triangle", polygons)
	}
	if prePlant.ActiveDoors[0].LastActionSlot != nil {
		t.Errorf("rotating door lastActionSlot = %v, want nil after the actor-less open",
			*prePlant.ActiveDoors[0].LastActionSlot)
	}
	if !prePlant.ActiveDoors[1].SwitchOnCooldown {
		t.Error("a destroyed shutter should keep its switch on cooldown")
	}
	if prePlant.ActiveDoors[1].BlocksVision {
		t.Error("a destroyed shutter should not block vision")
	}

	opening := bundle.FrameStateAt(49_000)
	if opening.ActiveDoors[1].State != DoorStateOpening {
		t.Errorf("shutter state at 49 s = %q, want opening", opening.ActiveDoors[1].State)
	}
	if !opening.ActiveDoors[1].BlocksVision || !opening.ActiveDoors[1].SwitchOnCooldown {
		t.Error("shutter opening at 25% should block vision and cool down the switch")
	}
	if bundle.FrameStateAt(51_000).ActiveDoors[1].BlocksVision {
		t.Error("shutter opening at 75% should not block vision")
	}

	// Spawn-point interpolation and derived heading for the second ability.
	spawnLerp := bundle.FrameStateAt(42_250)
	ability := findAbility(t, spawnLerp, "ab_spawn_lerp")
	if ability.Pos == nil || math.Abs(ability.Pos[0]-1500) > 0.01 || math.Abs(ability.Pos[1]-1500) > 0.01 {
		t.Errorf("spawn lerp pos = %v, want ~[1500 1500]", ability.Pos)
	}
	heading := findAbility(t, bundle.FrameStateAt(42_750), "ab_spawn_lerp")
	if heading.Yaw == nil || math.Abs(*heading.Yaw) > 0.01 {
		t.Errorf("derived heading = %v, want 0", heading.Yaw)
	}
	pastTrack := findAbility(t, bundle.FrameStateAt(43_500), "ab_spawn_lerp")
	if pastTrack.Yaw == nil || math.Abs(*pastTrack.Yaw) > 0.01 {
		t.Errorf("past-track heading = %v, want 0", pastTrack.Yaw)
	}

	// Rotating door progress below 0.1 blocks vision.
	if !bundle.FrameStateAt(35_500).ActiveDoors[0].BlocksVision {
		t.Error("a rotating door at 5% progress should block vision")
	}

	// Track interpolation, wall-point cutoff, status effect dedupe and ammo.
	midAbility := bundle.FrameStateAt(40_750)
	if len(midAbility.ActiveAbilities) != 1 {
		t.Fatalf("activeAbilities at 40.75 s = %d, want 1", len(midAbility.ActiveAbilities))
	}
	darkCover := midAbility.ActiveAbilities[0]
	if darkCover.Pos == nil || math.Abs(darkCover.Pos[0]-6300) > 0.01 {
		t.Errorf("interpolated ability x = %v, want 6300", darkCover.Pos)
	}
	if darkCover.Yaw == nil || math.Abs(*darkCover.Yaw) > 0.01 {
		t.Errorf("interpolated ability yaw = %v, want 0", darkCover.Yaw)
	}
	if len(darkCover.WallPoints) != 1 {
		t.Errorf("wall points at 40.75 s = %d, want 1", len(darkCover.WallPoints))
	}
	if kinds := effectKinds(midAbility.Players[0].Effects); len(kinds) != 1 || kinds[0] != EffectSlow {
		t.Errorf("player 0 effects = %v, want one slow", kinds)
	}
	if !midAbility.ActiveDoors[0].SwitchOnCooldown {
		t.Error("rotating switch should be on cooldown 5.75 s into its 8 s rotation")
	}
	if midAbility.ActiveDoors[0].BlocksVision {
		t.Error("a rotating door at 57.5% progress should not block vision")
	}
	if midAbility.Players[0].MagAmmo == nil || *midAbility.Players[0].MagAmmo != 21 {
		t.Errorf("player 0 magAmmo = %v, want 21", midAbility.Players[0].MagAmmo)
	}
}

// TestFrameStateAtPlantedAndPost ports the planted, shot-window, defused and
// exploded assertions of stateAtTime.test.ts.
func TestFrameStateAtPlantedAndPost(t *testing.T) {
	bundle := testPoseBundle()

	planted := bundle.FrameStateAt(58_700)
	if planted.RoundPhase != PhasePlanted {
		t.Errorf("phase after plant = %q, want planted", planted.RoundPhase)
	}
	if planted.Spike.Status != SpikeStatusPlanted {
		t.Errorf("spike status = %q, want planted", planted.Spike.Status)
	}
	if planted.Spike.TimeRemainingSec == nil || math.Abs(*planted.Spike.TimeRemainingSec-41.3) > 0.01 {
		t.Errorf("spike countdown = %v, want ~41.3", planted.Spike.TimeRemainingSec)
	}
	if planted.ClockText != "0:42" {
		t.Errorf("planted clock = %q, want 0:42", planted.ClockText)
	}
	if len(planted.RecentKills) != 5 {
		t.Fatalf("recentKills = %d, want the 5 newest", len(planted.RecentKills))
	}
	if planted.RecentKills[0].Weapon != "Classic" {
		t.Errorf("newest recent kill weapon = %q, want Classic (newest first)", planted.RecentKills[0].Weapon)
	}
	if len(planted.RecentShots) != 0 {
		t.Errorf("recentShots = %d, want none older than 260 ms", len(planted.RecentShots))
	}
	if planted.Players[0].Kills != 6 || planted.Players[0].Assists != 1 {
		t.Errorf("player 0 kills/assists = %d/%d, want 6/1", planted.Players[0].Kills, planted.Players[0].Assists)
	}
	if planted.Players[1].Alive {
		t.Error("player 1 should be dead")
	}
	if planted.Players[1].Deaths != 6 {
		t.Errorf("player 1 deaths = %d, want 6", planted.Players[1].Deaths)
	}
	if len(planted.Players[1].Effects) != 0 {
		t.Errorf("dead player 1 effects = %+v, want none", planted.Players[1].Effects)
	}
	if len(planted.RoundDeaths) != 6 {
		t.Errorf("roundDeaths = %d, want 6", len(planted.RoundDeaths))
	}

	shots := bundle.FrameStateAt(58_000)
	if len(shots.RecentShots) != 1 || shots.RecentShots[0].T != 57_900 {
		t.Errorf("recentShots at 58 s = %+v, want only the 57900 shot", shots.RecentShots)
	}

	defused := bundle.FrameStateAt(86_000)
	if defused.RoundPhase != PhasePost || defused.ClockText != "0:00" {
		t.Errorf("defused frame = %s %q, want post 0:00", defused.RoundPhase, defused.ClockText)
	}
	if defused.Spike.Status != SpikeStatusDefused {
		t.Errorf("spike status = %q, want defused", defused.Spike.Status)
	}
	if defused.ScoreDefender != 1 {
		t.Errorf("post-round defender score = %d, want 1", defused.ScoreDefender)
	}

	exploded := bundle.FrameStateAt(196_000)
	if exploded.Spike.Status != SpikeStatusExploded {
		t.Errorf("spike status in round 2 = %q, want exploded", exploded.Spike.Status)
	}
	if want := []float64{7100, 5100, 0}; !equalFloats(exploded.Players[0].DeathPos, want) {
		t.Errorf("player 0 deathPos = %v, want %v (from the pose, victimPos is null)",
			exploded.Players[0].DeathPos, want)
	}
	if exploded.Players[0].Overheal != 25 {
		t.Errorf("player 0 overheal = %d, want 25", exploded.Players[0].Overheal)
	}
}

// TestFrameStateAtDefaults checks the fallbacks when the bundle has no
// timelines, as stateAtTime.test.ts does with an emptied bundle.
func TestFrameStateAtDefaults(t *testing.T) {
	bundle := testPoseBundle()
	bundle.Kills = nil
	bundle.Shots = nil
	bundle.HpTimeline = nil
	bundle.WeaponTimeline = nil
	bundle.AmmoTimeline = nil
	bundle.EconomyTimeline = nil
	bundle.AbilityChargeTimeline = nil
	bundle.Abilities = nil
	bundle.GroundVolumes = nil
	bundle.StatusEffects = nil
	bundle.MapDoors = nil
	bundle.Spike = SpikeTimeline{}

	frame := bundle.FrameStateAt(35_000)
	player := frame.Players[0]
	if player.Hp != 100 || player.Shield != 0 || player.Overheal != 0 || !player.Alive {
		t.Errorf("default health = %d/%d/%d/%v, want 100/0/0/true", player.Hp, player.Shield, player.Overheal, player.Alive)
	}
	if player.Weapon != "Classic" || player.MagAmmo != nil || player.Money != 800 || player.UltPoints != 0 {
		t.Errorf("default loadout = %q/%v/%d/%d, want Classic/nil/800/0",
			player.Weapon, player.MagAmmo, player.Money, player.UltPoints)
	}
	if len(player.AbilityCharges) != 0 {
		t.Errorf("default charges = %+v, want none", player.AbilityCharges)
	}
	if player.Kills != 0 || player.Deaths != 0 || player.Assists != 0 {
		t.Errorf("default counts = %d/%d/%d, want 0/0/0", player.Kills, player.Deaths, player.Assists)
	}
	if frame.ClockText != "1:35" {
		t.Errorf("clock = %q, want 1:35", frame.ClockText)
	}

	// HP timeline boundary at t=0 and the post-round boundary exactly at
	// postRoundMs.
	atZero := testPoseBundle().FrameStateAt(0)
	if atZero.Players[0].Hp != 100 || atZero.Players[0].Shield != 50 {
		t.Errorf("at 0 ms hp/shield = %d/%d, want 100/50", atZero.Players[0].Hp, atZero.Players[0].Shield)
	}
	atPost := testPoseBundle().FrameStateAt(85_000)
	if atPost.RoundPhase != PhasePost || atPost.ScoreDefender != 1 {
		t.Errorf("at postRoundMs = %s def %d, want post 1", atPost.RoundPhase, atPost.ScoreDefender)
	}
}

// TestFrameStateAtOutOfRange checks out-of-range times clamp instead of
// panicking, and an empty bundle returns nil.
func TestFrameStateAtOutOfRange(t *testing.T) {
	bundle := testPoseBundle()
	for _, tMs := range []int64{-100_000, -1, 0, 1 << 40} {
		frame := bundle.FrameStateAt(tMs)
		if frame == nil {
			t.Fatalf("FrameStateAt(%d) = nil", tMs)
		}
		if len(frame.Players) != len(bundle.Players) {
			t.Errorf("FrameStateAt(%d) players = %d, want %d", tMs, len(frame.Players), len(bundle.Players))
		}
	}
	if empty := (&Bundle{}).FrameStateAt(0); empty != nil {
		t.Error("an empty bundle should return a nil frame state")
	}
	var nilBundle *Bundle
	if state := nilBundle.FrameStateAt(0); state != nil {
		t.Error("a nil bundle should return a nil frame state")
	}
}

// TestFrameStateJSONShape checks the frame state marshals with the field names
// the TypeScript renderer uses, so a future renderer (or a golden test) reads
// the same shape.
func TestFrameStateJSONShape(t *testing.T) {
	frame := testPoseBundle().FrameStateAt(15_000)
	doc := jsonRoundTrip(t, frame)
	for _, key := range []string{
		"tMs", "round", "roundPhase", "clockText", "scoreDefender", "scoreAttacker",
		"players", "activeAbilities", "activeGroundVolumes", "activeDoors",
		"recentShots", "recentKills", "roundDeaths", "spike",
	} {
		if _, ok := doc[key]; !ok {
			t.Errorf("frame state JSON has no %q field", key)
		}
	}
	spike, ok := doc["spike"].(map[string]any)
	if !ok {
		t.Fatalf("spike = %T, want an object", doc["spike"])
	}
	for _, key := range []string{"status", "carrierSlot", "inHand", "pos", "site", "plantMs", "timeRemainingSec", "activeProgress"} {
		if _, ok := spike[key]; !ok {
			t.Errorf("spike JSON has no %q field", key)
		}
	}
	players, ok := doc["players"].([]any)
	if !ok || len(players) != 2 {
		t.Fatalf("players = %v, want an array of 2", doc["players"])
	}
	player, ok := players[0].(map[string]any)
	if !ok {
		t.Fatalf("player = %T, want an object", players[0])
	}
	for _, key := range []string{
		"player", "team", "pose", "hp", "shield", "overheal", "alive", "weapon",
		"magAmmo", "money", "ultPoints", "abilityCharges", "kills", "deaths",
		"assists", "hasSpike", "spikeInHand", "effects", "deathPos",
	} {
		if _, ok := player[key]; !ok {
			t.Errorf("player JSON has no %q field", key)
		}
	}
}

// TestFrameStateAtVLRRPoseSource checks the frame state reads the movement
// binaries for a vlrr bundle (the existing PoseAt path), not the v2t tracks.
func TestFrameStateAtVLRRPoseSource(t *testing.T) {
	bundle := testPoseBundle()
	bundle.poseTracks = nil // force the movement-binary path
	// No directory is set, so every pose is invalid but the state still builds.
	frame := bundle.FrameStateAt(15_000)
	if frame == nil || len(frame.Players) != 2 {
		t.Fatalf("frame state = %+v, want 2 players", frame)
	}
	for _, player := range frame.Players {
		if player.Pose.Valid {
			t.Errorf("slot %d has a valid pose without a movement directory", player.Player.Slot)
		}
	}
}

func findAbility(t *testing.T, frame *FrameState, id string) *ActiveAbilityState {
	t.Helper()
	for i := range frame.ActiveAbilities {
		if frame.ActiveAbilities[i].Instance.ID == id {
			return &frame.ActiveAbilities[i]
		}
	}
	t.Fatalf("no active ability %q", id)
	return nil
}

func effectKinds(effects []StatusEffectInterval) []string {
	kinds := make([]string, len(effects))
	for i, effect := range effects {
		kinds[i] = effect.Kind
	}
	return kinds
}

func equalFloats(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.Abs(a[i]-b[i]) > 1e-9 {
			return false
		}
	}
	return true
}
