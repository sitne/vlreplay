package cues

const PlayerCount = 10
const AbilitySlotCount = 4

type WeaponCategory string

const (
	WeaponUnknown    WeaponCategory = ""
	WeaponSidearm    WeaponCategory = "sidearm"
	WeaponSMG        WeaponCategory = "smg"
	WeaponShotgun    WeaponCategory = "shotgun"
	WeaponRifle      WeaponCategory = "rifle"
	WeaponSniper     WeaponCategory = "sniper"
	WeaponMachineGun WeaponCategory = "machine_gun"
	WeaponMelee      WeaponCategory = "melee"
	WeaponAbility    WeaponCategory = "ability"
)

type PlayerHUDState struct {
	Alive          bool
	HP             int
	WeaponCategory WeaponCategory
	UltPoints      int
	AbilityCharges [AbilitySlotCount]int
}

type SideHUDCue struct {
	TMs            int64
	Visible        bool
	LeftIsAttacker bool
	SpectatedSlot  int
	Players        [PlayerCount]PlayerHUDState
}

type KillCue struct {
	TMs             int64
	KillerSlot      int
	VictimSlot      int
	WeaponOrAbility string
	Confidence      float64
}

type SpikeState string

const (
	SpikeCarried   SpikeState = "carried"
	SpikeDropped   SpikeState = "dropped"
	SpikePlanted   SpikeState = "planted"
	SpikeDefusing  SpikeState = "defusing"
	SpikeDetonated SpikeState = "detonated"
	SpikeDefused   SpikeState = "defused"
)

func (s SpikeState) Valid() bool {
	switch s {
	case SpikeCarried, SpikeDropped, SpikePlanted, SpikeDefusing, SpikeDetonated, SpikeDefused:
		return true
	default:
		return false
	}
}

type SpikeUICue struct {
	TMs   int64
	State SpikeState
}

type Sample struct {
	TMs     int64
	SideHUD *SideHUDCue
	Kills   []KillCue
	SpikeUI *SpikeUICue
}

type Extractor interface {
	Extract(tMs int64, frame any) (Sample, error)
}
