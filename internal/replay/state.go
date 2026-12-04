package replay

import "math"

// LiveSpikeState.Status values, as LiveSpikeState in src/lib/stateAtTime.ts.
const (
	SpikeStatusCarried  = "carried"
	SpikeStatusDropped  = "dropped"
	SpikeStatusPlanted  = "planted"
	SpikeStatusDefused  = "defused"
	SpikeStatusExploded = "exploded"
)

// PlayerLiveState mirrors PlayerLiveState in src/lib/stateAtTime.ts: one
// player's state for the frame. Hp, Shield and Overheal are the latest values
// at or before the frame time; MagAmmo is nil until the bundle reports a
// magazine.
type PlayerLiveState struct {
	Player         Player                 `json:"player"`
	Team           string                 `json:"team"`
	Pose           Pose                   `json:"pose"`
	Hp             int                    `json:"hp"`
	Shield         int                    `json:"shield"`
	Overheal       int                    `json:"overheal"`
	Alive          bool                   `json:"alive"`
	Weapon         string                 `json:"weapon"`
	MagAmmo        *int                   `json:"magAmmo"`
	Money          int                    `json:"money"`
	UltPoints      int                    `json:"ultPoints"`
	AbilityCharges []AbilityCharge        `json:"abilityCharges"`
	Kills          int                    `json:"kills"`
	Deaths         int                    `json:"deaths"`
	Assists        int                    `json:"assists"`
	HasSpike       bool                   `json:"hasSpike"`
	SpikeInHand    bool                   `json:"spikeInHand"`
	Effects        []StatusEffectInterval `json:"effects"`
	DeathPos       []float64              `json:"deathPos"`
}

// ActiveAbilityState mirrors ActiveAbilityState in src/lib/stateAtTime.ts: an
// ability instance that is live at the frame time, with its interpolated
// position, yaw and remaining lifetime.
type ActiveAbilityState struct {
	Instance      AbilityInstance `json:"instance"`
	Pos           []float64       `json:"pos"`
	Yaw           *float64        `json:"yaw"`
	WallPoints    [][]float64     `json:"wallPoints"`
	RemainingFrac float64         `json:"remainingFrac"`
}

// ActiveGroundVolumeState mirrors ActiveGroundVolumeState in
// src/lib/stateAtTime.ts.
type ActiveGroundVolumeState struct {
	Instance GroundVolumeInstance `json:"instance"`
	Polygons [][][]float64        `json:"polygons"`
}

// RoundDeath is one entry of ReplayFrameState.roundDeaths: where and when a
// player died in the current round.
type RoundDeath struct {
	Slot int     `json:"slot"`
	Team string  `json:"team"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	T    int64   `json:"t"`
}

// SpikeProgress is LiveSpikeState.activeProgress: an in-flight plant or defuse.
type SpikeProgress struct {
	Kind     string  `json:"kind"`
	Slot     *int    `json:"slot"`
	Progress float64 `json:"progress"`
}

// LiveSpikeState mirrors LiveSpikeState in src/lib/stateAtTime.ts.
type LiveSpikeState struct {
	Status           string         `json:"status"`
	CarrierSlot      *int           `json:"carrierSlot"`
	InHand           bool           `json:"inHand"`
	Pos              []float64      `json:"pos"`
	Site             *string        `json:"site"`
	PlantMs          *int64         `json:"plantMs"`
	TimeRemainingSec *float64       `json:"timeRemainingSec"`
	ActiveProgress   *SpikeProgress `json:"activeProgress"`
}

// LiveDoorState mirrors LiveDoorState in src/lib/stateAtTime.ts.
type LiveDoorState struct {
	ID                   string          `json:"id"`
	Kind                 string          `json:"kind"`
	Name                 string          `json:"name"`
	P1                   []float64       `json:"p1"`
	P2                   []float64       `json:"p2"`
	State                string          `json:"state"`
	Progress             float64         `json:"progress"`
	Hp                   *float64        `json:"hp"`
	MaxHp                *float64        `json:"maxHp"`
	BlocksVision         bool            `json:"blocksVision"`
	Switches             []DoorSwitchDef `json:"switches"`
	LastActionSlot       *int            `json:"lastActionSlot"`
	LastActionTeam       *string         `json:"lastActionTeam"`
	LastActionSwitchID   *string         `json:"lastActionSwitchId"`
	LastActionMs         *int64          `json:"lastActionMs"`
	RecentPress          *DoorPressEvent `json:"recentPress"`
	RecentPressAgeMs     *float64        `json:"recentPressAgeMs"`
	SwitchOnCooldown     bool            `json:"switchOnCooldown"`
	CooldownRemainingSec *float64        `json:"cooldownRemainingSec"`
}

// FrameState mirrors ReplayFrameState in src/lib/stateAtTime.ts: everything a
// renderer draws at one moment of the replay.
type FrameState struct {
	TMs                 int64                     `json:"tMs"`
	Round               Round                     `json:"round"`
	RoundPhase          Phase                     `json:"roundPhase"`
	ClockText           string                    `json:"clockText"`
	ScoreDefender       int                       `json:"scoreDefender"`
	ScoreAttacker       int                       `json:"scoreAttacker"`
	Players             []PlayerLiveState         `json:"players"`
	ActiveAbilities     []ActiveAbilityState      `json:"activeAbilities"`
	ActiveGroundVolumes []ActiveGroundVolumeState `json:"activeGroundVolumes"`
	ActiveDoors         []LiveDoorState           `json:"activeDoors"`
	RecentShots         []ShotEvent               `json:"recentShots"`
	RecentKills         []KillEvent               `json:"recentKills"`
	RoundDeaths         []RoundDeath              `json:"roundDeaths"`
	Spike               LiveSpikeState            `json:"spike"`
}

// hpState is PlayerLiveState's hp/shield/overheal/alive tuple while it is
// being resolved per slot.
type hpState struct {
	hp       int
	shield   int
	overheal int
	alive    bool
}

// Shared empty slices for "no entries" values: the TypeScript state always
// returns arrays, so the frame state does too. They are never appended to.
var (
	emptyCharges = []AbilityCharge{}
	emptyEffects = []StatusEffectInterval{}
)

// stateIndex groups the per-slot timelines so the per-frame state can find each
// player's latest value with a binary search instead of the backward scans
// computeFrameState runs over the whole bundle arrays. The result is identical:
// the latest entry at or before the frame time, in the same slot.
type stateIndex struct {
	hp      [10][]HpSnapshot
	weapon  [10][]WeaponChange
	ammo    [10][]AmmoChange
	economy [10][]EconomyChange
	charges [10][]AbilityChargeChange
}

// buildStateIndex buckets the timelines by player slot, keeping each bucket
// sorted by time so a binary search finds the latest entry.
func buildStateIndex(b *Bundle) *stateIndex {
	index := &stateIndex{}
	for i := range b.HpTimeline {
		entry := &b.HpTimeline[i]
		if entry.Slot >= 0 && entry.Slot < 10 {
			index.hp[entry.Slot] = append(index.hp[entry.Slot], *entry)
		}
	}
	for i := range b.WeaponTimeline {
		entry := &b.WeaponTimeline[i]
		if entry.Slot >= 0 && entry.Slot < 10 {
			index.weapon[entry.Slot] = append(index.weapon[entry.Slot], *entry)
		}
	}
	for i := range b.AmmoTimeline {
		entry := &b.AmmoTimeline[i]
		if entry.Slot >= 0 && entry.Slot < 10 {
			index.ammo[entry.Slot] = append(index.ammo[entry.Slot], *entry)
		}
	}
	for i := range b.EconomyTimeline {
		entry := &b.EconomyTimeline[i]
		if entry.Slot >= 0 && entry.Slot < 10 {
			index.economy[entry.Slot] = append(index.economy[entry.Slot], *entry)
		}
	}
	for i := range b.AbilityChargeTimeline {
		entry := &b.AbilityChargeTimeline[i]
		if entry.Slot >= 0 && entry.Slot < 10 {
			index.charges[entry.Slot] = append(index.charges[entry.Slot], *entry)
		}
	}
	for slot := 0; slot < 10; slot++ {
		sortStableByTime(index.hp[slot], func(e *HpSnapshot) int64 { return e.T })
		sortStableByTime(index.weapon[slot], func(e *WeaponChange) int64 { return e.T })
		sortStableByTime(index.ammo[slot], func(e *AmmoChange) int64 { return e.T })
		sortStableByTime(index.economy[slot], func(e *EconomyChange) int64 { return e.T })
		sortStableByTime(index.charges[slot], func(e *AbilityChargeChange) int64 { return e.T })
	}
	return index
}

// stateIndexFor returns the bundle's per-slot index, building it once.
func (b *Bundle) stateIndexFor() *stateIndex {
	b.indexOnce.Do(func() {
		b.index = buildStateIndex(b)
	})
	return b.index
}

// FrameStateAt computes the frame state at tMs (milliseconds on the replay's
// global timeline), porting computeFrameState in src/lib/stateAtTime.ts: the
// round, phase and clock, the score, every player's hp/shield/overheal/alive/
// weapon/ammo/money/ult/ability charges/kills/deaths/assists/spike/status
// effects/death position, the live abilities and ground volumes, the map
// doors, the recent shots and kills, the round's deaths and the spike state.
//
// Poses come from the bundle's own pose source (v2t snapshot tracks, or the
// vlrr movement files), so the caller does not pass them. Times outside the
// replay clamp to the first or last round, as findRoundIndexAtTime does; it
// returns nil only when the bundle has no rounds.
func (b *Bundle) FrameStateAt(tMs int64) *FrameState {
	if b == nil || len(b.Rounds) == 0 {
		return nil
	}
	index := b.stateIndexFor()
	tFloat := float64(tMs)
	roundIndex := FindRoundIndexAtTime(b.Rounds, tFloat)
	round := b.Rounds[roundIndex]
	roundReset := round.ResetMs
	poses := b.PoseAt(roundIndex, tFloat)

	playerBySlot := make(map[int]*Player, len(b.Players))
	for i := range b.Players {
		playerBySlot[b.Players[i].Slot] = &b.Players[i]
	}
	roleOf := func(player *Player) string {
		if player != nil && player.StartTeam == round.AttackerStartTeam {
			return "attacker"
		}
		return "defender"
	}

	scoreDefender, scoreAttacker := b.ScoreAt(roundIndex, tFloat)

	// Latest hp per slot: the newest snapshot at or before tMs, but never from
	// before this round started.
	var latestHp [10]hpState
	for slot := 0; slot < 10; slot++ {
		latestHp[slot] = hpState{hp: 100, alive: true}
	}
	for slot := 0; slot < 10; slot++ {
		arr := index.hp[slot]
		i := upperBoundTime(arr, tMs, hpTime)
		if i < 0 || arr[i].T < roundReset {
			continue
		}
		latestHp[slot] = hpState{hp: arr[i].Hp, shield: arr[i].Shield, overheal: arr[i].Overheal, alive: arr[i].Alive}
	}

	var latestWeapon [10]string
	for slot := range latestWeapon {
		latestWeapon[slot] = "Classic"
	}
	for slot := 0; slot < 10; slot++ {
		arr := index.weapon[slot]
		if i := upperBoundTime(arr, tMs, weaponTime); i >= 0 {
			latestWeapon[slot] = arr[i].Weapon
		}
	}

	var latestAmmo [10]*int
	for slot := 0; slot < 10; slot++ {
		arr := index.ammo[slot]
		i := upperBoundTime(arr, tMs, ammoTime)
		if i < 0 || arr[i].T < roundReset {
			continue
		}
		mag := arr[i].Mag
		latestAmmo[slot] = &mag
	}

	var latestMoney, latestUlt [10]int
	for slot := range latestMoney {
		latestMoney[slot] = 800
	}
	for slot := 0; slot < 10; slot++ {
		arr := index.economy[slot]
		if i := upperBoundTime(arr, tMs, economyTime); i >= 0 {
			latestMoney[slot] = arr[i].Money
			latestUlt[slot] = arr[i].UltPoints
		}
	}

	var latestCharges [10][]AbilityCharge
	for slot := 0; slot < 10; slot++ {
		arr := index.charges[slot]
		i := upperBoundTime(arr, tMs, chargeTime)
		if i < 0 || arr[i].T < roundReset || len(arr[i].Charges) == 0 {
			latestCharges[slot] = emptyCharges
			continue
		}
		latestCharges[slot] = append([]AbilityCharge(nil), arr[i].Charges...)
	}

	// Kills drive the scoreboard counts, the recent-kill feed and the round's
	// death markers. Kills are sorted by time, so the loop can stop at tMs.
	var kCount, dCount, aCount [10]int
	recentKills := make([]KillEvent, 0, 8)
	roundDeaths := make([]RoundDeath, 0, 10)
	var deathPosBySlot [10][]float64
	for i := range b.Kills {
		kill := &b.Kills[i]
		if kill.T > tMs {
			break
		}
		if kill.KillerSlot != nil && *kill.KillerSlot >= 0 && *kill.KillerSlot < 10 {
			kCount[*kill.KillerSlot]++
		}
		if kill.VictimSlot >= 0 && kill.VictimSlot < 10 {
			dCount[kill.VictimSlot]++
		}
		for _, assister := range kill.AssisterSlots {
			if assister >= 0 && assister < 10 {
				aCount[assister]++
			}
		}
		if tMs-kill.T <= 6500 && kill.T >= roundReset {
			recentKills = append(recentKills, *kill)
		}
		if kill.Round != roundIndex || kill.VictimSlot < 0 || kill.VictimSlot >= 10 {
			continue
		}
		victim := playerBySlot[kill.VictimSlot]
		if victim == nil {
			continue
		}
		pose := poses[kill.VictimSlot]
		x, y, z := 0.0, 0.0, 0.0
		haveXY := false
		switch {
		case len(kill.VictimPos) >= 2:
			x, y = kill.VictimPos[0], kill.VictimPos[1]
			if len(kill.VictimPos) >= 3 {
				z = kill.VictimPos[2]
			}
			haveXY = true
		case pose.Valid:
			x, y, z = pose.X, pose.Y, pose.Z
			haveXY = true
		}
		if !haveXY {
			continue
		}
		deathPosBySlot[kill.VictimSlot] = []float64{x, y, z}
		roundDeaths = append(roundDeaths, RoundDeath{
			Slot: kill.VictimSlot,
			Team: roleOf(victim),
			X:    x,
			Y:    y,
			T:    kill.T,
		})
	}

	// Spike carrier, then the plant/defuse/explode overrides.
	spikeKind := SpikeCarrierLoose
	var spikeCarrierSlot *int
	spikeInHand := false
	if cIdx := upperBoundTime(b.Spike.CarrierTimeline, tMs, carrierTime); cIdx >= 0 {
		carrier := &b.Spike.CarrierTimeline[cIdx]
		if carrier.T >= roundReset {
			spikeKind = carrier.Kind
			if carrier.Slot != nil {
				slot := *carrier.Slot
				spikeCarrierSlot = &slot
			}
			spikeInHand = carrier.InHand
		}
	}
	spikeStatus := SpikeStatusDropped
	if spikeKind == SpikeCarrierPlayer || spikeKind == SpikeCarrierProxy {
		spikeStatus = SpikeStatusCarried
	}
	var spikePos []float64
	if spikeCarrierSlot != nil && *spikeCarrierSlot >= 0 && *spikeCarrierSlot < 10 {
		if pose := poses[*spikeCarrierSlot]; pose.Valid {
			spikePos = []float64{pose.X, pose.Y, pose.Z}
		}
	}
	if round.PlantMs != nil && tMs >= *round.PlantMs {
		switch {
		case round.DefuseMs != nil && tMs >= *round.DefuseMs:
			spikeStatus = SpikeStatusDefused
		case round.ExplodeMs != nil && tMs >= *round.ExplodeMs:
			spikeStatus = SpikeStatusExploded
		default:
			spikeStatus = SpikeStatusPlanted
		}
		spikePos = copyFloats(round.PlantPos)
		spikeCarrierSlot = nil
	}

	var activeProgress *SpikeProgress
	if pIdx := upperBoundTime(b.Spike.ProgressTimeline, tMs, progressTime); pIdx >= 0 {
		progress := &b.Spike.ProgressTimeline[pIdx]
		if progress.T >= roundReset && tMs-progress.T <= 450 && progress.Progress > 0.01 && progress.Progress < 0.995 {
			activeProgress = &SpikeProgress{Kind: progress.Kind, Progress: progress.Progress}
			if progress.Slot != nil {
				slot := *progress.Slot
				activeProgress.Slot = &slot
			}
		}
	}

	phase := round.PhaseAt(tFloat)
	var timeRemainingSec *float64
	if phase.Phase == PhasePlanted {
		remaining := phase.RemainingSec
		timeRemainingSec = &remaining
	}

	// Status effects: active intervals on players that are still alive,
	// deduplicated by kind.
	var effectsBySlot [10][]StatusEffectInterval
	for i := range b.StatusEffects {
		effect := &b.StatusEffects[i]
		if effect.StartMs > tMs || tMs > effect.EndMs {
			continue
		}
		if effect.Slot < 0 || effect.Slot >= 10 || !latestHp[effect.Slot].alive {
			continue
		}
		duplicate := false
		for _, existing := range effectsBySlot[effect.Slot] {
			if existing.Kind == effect.Kind {
				duplicate = true
				break
			}
		}
		if !duplicate {
			effectsBySlot[effect.Slot] = append(effectsBySlot[effect.Slot], *effect)
		}
	}
	for slot := range effectsBySlot {
		if effectsBySlot[slot] == nil {
			effectsBySlot[slot] = emptyEffects
		}
	}

	players := make([]PlayerLiveState, 0, len(b.Players))
	for i := range b.Players {
		player := b.Players[i]
		slot := player.Slot
		state := hpState{hp: 100, alive: true}
		pose := Pose{}
		weapon := "Classic"
		ammo := (*int)(nil)
		money, ult := 800, 0
		charges := emptyCharges
		kills, deaths, assists := 0, 0, 0
		effects := emptyEffects
		var deathPos []float64
		if slot >= 0 && slot < 10 {
			state = latestHp[slot]
			pose = poses[slot]
			weapon = latestWeapon[slot]
			ammo = latestAmmo[slot]
			money = latestMoney[slot]
			ult = latestUlt[slot]
			charges = latestCharges[slot]
			kills, deaths, assists = kCount[slot], dCount[slot], aCount[slot]
			effects = effectsBySlot[slot]
			deathPos = deathPosBySlot[slot]
		}
		hasSpike := spikeStatus == SpikeStatusCarried && spikeCarrierSlot != nil && *spikeCarrierSlot == slot
		players = append(players, PlayerLiveState{
			Player:         player,
			Team:           roleOf(&player),
			Pose:           pose,
			Hp:             state.hp,
			Shield:         state.shield,
			Overheal:       state.overheal,
			Alive:          state.alive,
			Weapon:         weapon,
			MagAmmo:        ammo,
			Money:          money,
			UltPoints:      ult,
			AbilityCharges: charges,
			Kills:          kills,
			Deaths:         deaths,
			Assists:        assists,
			HasSpike:       hasSpike,
			SpikeInHand:    hasSpike && spikeInHand,
			Effects:        effects,
			DeathPos:       deathPos,
		})
	}

	activeAbilities := make([]ActiveAbilityState, 0)
	for i := range b.Abilities {
		ability := &b.Abilities[i]
		if ability.SpawnMs > tMs {
			continue
		}
		end := round.EndMs
		if ability.CloseMs != nil {
			end = *ability.CloseMs
		}
		if tMs > end {
			continue
		}
		if ability.Round != roundIndex && tMs >= roundReset {
			continue
		}
		pos, yaw := abilityPose(ability, tMs)
		var wallPoints [][]float64
		if len(ability.WallPoints) > 0 {
			wallPoints = make([][]float64, 0, len(ability.WallPoints))
			for _, wallPoint := range ability.WallPoints {
				if wallPoint.T <= tMs {
					wallPoints = append(wallPoints, []float64{wallPoint.X, wallPoint.Y})
				}
			}
		}
		totalDur := math.Max(1, float64(end-ability.SpawnMs))
		remainingFrac := math.Max(0, math.Min(1, float64(end-tMs)/totalDur))
		activeAbilities = append(activeAbilities, ActiveAbilityState{
			Instance:      *ability,
			Pos:           pos,
			Yaw:           yaw,
			WallPoints:    wallPoints,
			RemainingFrac: remainingFrac,
		})
	}

	activeGroundVolumes := make([]ActiveGroundVolumeState, 0)
	for i := range b.GroundVolumes {
		volume := &b.GroundVolumes[i]
		if volume.SpawnMs > tMs {
			continue
		}
		end := round.EndMs
		if volume.CloseMs != nil {
			end = *volume.CloseMs
		}
		if tMs > end || len(volume.Snapshots) == 0 {
			continue
		}
		// The same round guard the abilities use: a volume whose CloseMs is nil
		// kept painting through every later round.
		if volume.Round != roundIndex && tMs >= roundReset {
			continue
		}
		snapshotIndex := upperBoundTime(volume.Snapshots, tMs, groundVolumeTime)
		var snapshot *GroundVolumeSnapshot
		if snapshotIndex >= 0 {
			snapshot = &volume.Snapshots[snapshotIndex]
		} else {
			snapshot = &volume.Snapshots[0]
		}
		if len(snapshot.Polygons) > 0 {
			activeGroundVolumes = append(activeGroundVolumes, ActiveGroundVolumeState{
				Instance: *volume,
				Polygons: snapshot.Polygons,
			})
		}
	}

	// Shots stay on screen for 260 ms, newest first.
	recentShots := make([]ShotEvent, 0, 4)
	if shotEnd := upperBoundTime(b.Shots, tMs, shotTime); shotEnd >= 0 {
		for i := shotEnd; i >= 0; i-- {
			shot := &b.Shots[i]
			if tMs-shot.T > 260 {
				break
			}
			if shot.T >= roundReset {
				recentShots = append(recentShots, *shot)
			}
		}
	}

	activeDoors := make([]LiveDoorState, 0, len(b.MapDoors))
	for i := range b.MapDoors {
		activeDoors = append(activeDoors, doorStateAt(&b.MapDoors[i], &round, roundIndex, tMs))
	}

	recent := recentKills
	if len(recent) > 5 {
		recent = recent[len(recent)-5:]
	}
	reversed := make([]KillEvent, len(recent))
	for i := range recent {
		reversed[len(recent)-1-i] = recent[i]
	}

	return &FrameState{
		TMs:                 tMs,
		Round:               round,
		RoundPhase:          phase.Phase,
		ClockText:           phase.Clock,
		ScoreDefender:       scoreDefender,
		ScoreAttacker:       scoreAttacker,
		Players:             players,
		ActiveAbilities:     activeAbilities,
		ActiveGroundVolumes: activeGroundVolumes,
		ActiveDoors:         activeDoors,
		RecentShots:         recentShots,
		RecentKills:         reversed,
		RoundDeaths:         roundDeaths,
		Spike: LiveSpikeState{
			Status:           spikeStatus,
			CarrierSlot:      spikeCarrierSlot,
			InHand:           spikeInHand,
			Pos:              spikePos,
			Site:             round.PlantSite,
			PlantMs:          round.PlantMs,
			TimeRemainingSec: timeRemainingSec,
			ActiveProgress:   activeProgress,
		},
	}
}

// abilityPose resolves an ability's position and yaw at tMs from its spawn
// point, wall points and flight track, copying the interpolation in
// computeFrameState: the track's two surrounding points are interpolated when
// they are close enough in time (1500 ms), the spawn point is walked towards
// the first track point over the first second, and a track point without a
// yaw gets its heading from the movement direction.
func abilityPose(ability *AbilityInstance, tMs int64) ([]float64, *float64) {
	pos := copyFloats(ability.SpawnPos)
	var yaw *float64
	if ability.SpawnYaw != nil {
		value := *ability.SpawnYaw
		yaw = &value
	}
	if len(ability.Tracks) == 0 {
		return pos, yaw
	}

	trackIndex := upperBoundTime(ability.Tracks, tMs, trackPointTime)
	if trackIndex < 0 {
		first := &ability.Tracks[0]
		if len(ability.SpawnPos) >= 3 && first.T > ability.SpawnMs && first.T-ability.SpawnMs < 1000 {
			alpha := math.Max(0, math.Min(1,
				float64(tMs-ability.SpawnMs)/float64(first.T-ability.SpawnMs)))
			pos = []float64{
				ability.SpawnPos[0] + (first.X-ability.SpawnPos[0])*alpha,
				ability.SpawnPos[1] + (first.Y-ability.SpawnPos[1])*alpha,
				ability.SpawnPos[2] + (first.Z-ability.SpawnPos[2])*alpha,
			}
		}
		if yaw == nil && first.Yaw != nil {
			value := *first.Yaw
			yaw = &value
		}
		return pos, yaw
	}

	current := &ability.Tracks[trackIndex]
	var next *AbilityTrackPoint
	if trackIndex+1 < len(ability.Tracks) {
		next = &ability.Tracks[trackIndex+1]
	}
	interpolate := next != nil && next.T > current.T && next.T-current.T < 1500
	if interpolate {
		alpha := float64(tMs-current.T) / float64(next.T-current.T)
		pos = []float64{
			current.X + (next.X-current.X)*alpha,
			current.Y + (next.Y-current.Y)*alpha,
			current.Z + (next.Z-current.Z)*alpha,
		}
	} else {
		pos = []float64{current.X, current.Y, current.Z}
	}

	switch {
	case current.Yaw != nil && interpolate && next.Yaw != nil:
		alpha := float64(tMs-current.T) / float64(next.T-current.T)
		deltaYaw := math.Mod(*next.Yaw-*current.Yaw+540, 360) - 180
		value := mod360(*current.Yaw + deltaYaw*alpha + 360)
		yaw = &value
	case current.Yaw != nil:
		value := *current.Yaw
		yaw = &value
	default:
		var reference *AbilityTrackPoint
		if next != nil {
			reference = next
		} else if trackIndex > 0 {
			reference = &ability.Tracks[trackIndex-1]
		}
		if reference != nil {
			var dx, dy float64
			if next != nil {
				dx = next.X - current.X
				dy = next.Y - current.Y
			} else {
				dx = current.X - reference.X
				dy = current.Y - reference.Y
			}
			if math.Hypot(dx, dy) > 1 {
				value := math.Atan2(dy, dx) * 180 / math.Pi
				yaw = &value
			}
		}
	}
	return pos, yaw
}

// doorStateAt ports the per-door part of computeFrameState: replay the door's
// state events up to tMs, then derive the open/close progress, the vision
// blocking, the last actor/switch action and the switch cooldown.
func doorStateAt(door *MapDoor, round *Round, roundIndex int, tMs int64) LiveDoorState {
	state := door.InitialState
	hp := copyFloat(door.MaxHp)
	stateStartMs := round.ResetMs
	stateDurationMs := int64(5000)
	if door.Kind == DoorKindRotating {
		stateDurationMs = 10000
	}
	var lastActionSlot *int
	var lastActionTeam *string
	var lastActionSwitchID *string
	var lastActionMs *int64

	for i := range door.Events {
		event := &door.Events[i]
		if event.T < round.ResetMs {
			continue
		}
		if event.T > tMs {
			break
		}
		isTransition := event.State != state || event.State == DoorKindRotating
		state = event.State
		if event.Hp != nil {
			hp = copyFloat(event.Hp)
		}
		if isTransition {
			stateStartMs = event.T
			if event.DurationMs != nil {
				stateDurationMs = *event.DurationMs
			}
			hpAtMax := (hp == nil && door.MaxHp == nil) || (hp != nil && door.MaxHp != nil && *hp == *door.MaxHp)
			actorlessReset := (event.State == DoorStateOpen ||
				(door.Kind != DoorKindShutter && event.State == DoorStateClosed && hpAtMax)) &&
				event.ActorSlot == nil && event.SwitchID == nil
			if actorlessReset {
				lastActionSlot, lastActionTeam, lastActionSwitchID, lastActionMs = nil, nil, nil, nil
			}
		}
		if event.ActorSlot != nil || event.SwitchID != nil {
			lastActionSlot = copyInt(event.ActorSlot)
			lastActionTeam = copyString(event.ActorTeam)
			lastActionSwitchID = copyString(event.SwitchID)
			lastActionMs = copyInt64(&event.T)
		}
	}

	progress := 0.0
	switch state {
	case DoorStateClosed:
		progress = 1
	case DoorStateClosing, DoorStateOpening, DoorKindRotating:
		progress = math.Max(0, math.Min(1, float64(tMs-stateStartMs)/float64(max(1, stateDurationMs))))
	}

	var blocksVision bool
	switch state {
	case DoorStateClosed:
		blocksVision = true
	case DoorStateClosing:
		blocksVision = progress >= 0.45
	case DoorStateOpening:
		blocksVision = progress <= 0.55
	case DoorKindRotating:
		blocksVision = progress < 0.1 || progress > 0.78
	}

	var recentPress *DoorPressEvent
	for i := range door.Presses {
		press := &door.Presses[i]
		if press.T < round.ResetMs {
			continue
		}
		if press.T > tMs {
			break
		}
		if press.Round == roundIndex {
			copied := *press
			recentPress = &copied
		}
	}
	var recentPressAgeMs *float64
	if recentPress != nil {
		age := math.Max(0, float64(tMs-recentPress.T))
		recentPressAgeMs = &age
	}

	switchOnCooldown := false
	var cooldownRemainingSec *float64
	switch door.Kind {
	case DoorKindRotating:
		if recentPress != nil && recentPressAgeMs != nil && *recentPressAgeMs < float64(recentPress.DurationMs) {
			switchOnCooldown = true
			remaining := math.Max(0, (float64(recentPress.DurationMs)-*recentPressAgeMs)/1000)
			cooldownRemainingSec = &remaining
		}
	case DoorKindShutter:
		switch state {
		case DoorStateClosing, DoorStateOpening:
			switchOnCooldown = true
			remaining := math.Max(0, float64(stateDurationMs-(tMs-stateStartMs))/1000)
			cooldownRemainingSec = &remaining
		case DoorStateDestroyed:
			switchOnCooldown = true
		}
	}

	return LiveDoorState{
		ID:                   door.ID,
		Kind:                 door.Kind,
		Name:                 door.Name,
		P1:                   door.P1,
		P2:                   door.P2,
		State:                state,
		Progress:             progress,
		Hp:                   hp,
		MaxHp:                copyFloat(door.MaxHp),
		BlocksVision:         blocksVision,
		Switches:             door.Switches,
		LastActionSlot:       lastActionSlot,
		LastActionTeam:       lastActionTeam,
		LastActionSwitchID:   lastActionSwitchID,
		LastActionMs:         lastActionMs,
		RecentPress:          recentPress,
		RecentPressAgeMs:     recentPressAgeMs,
		SwitchOnCooldown:     switchOnCooldown,
		CooldownRemainingSec: cooldownRemainingSec,
	}
}

// upperBoundTime returns the index of the last element whose time is <= tMs,
// or -1 when every element is later. It is stateAtTime's upperBoundIndex.
func upperBoundTime[T any](arr []T, tMs int64, timeOf func(T) int64) int {
	lo, hi := 0, len(arr)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if timeOf(arr[mid]) <= tMs {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo - 1
}

func hpTime(e HpSnapshot) int64                     { return e.T }
func weaponTime(e WeaponChange) int64               { return e.T }
func ammoTime(e AmmoChange) int64                   { return e.T }
func economyTime(e EconomyChange) int64             { return e.T }
func chargeTime(e AbilityChargeChange) int64        { return e.T }
func shotTime(e ShotEvent) int64                    { return e.T }
func carrierTime(e SpikeCarrierPoint) int64         { return e.T }
func progressTime(e SpikeProgressPoint) int64       { return e.T }
func groundVolumeTime(e GroundVolumeSnapshot) int64 { return e.T }
func trackPointTime(e AbilityTrackPoint) int64      { return e.T }

// copyFloats copies a nullable position array so a frame state never aliases
// the bundle's slices.
func copyFloats(values []float64) []float64 {
	if values == nil {
		return nil
	}
	return append([]float64(nil), values...)
}

func copyInt(value *int) *int {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func copyFloat(value *float64) *float64 {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func copyInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func copyString(value *string) *string {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
