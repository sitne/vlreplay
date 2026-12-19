package cues

const DefaultSideSwapDebounceFrames = 5

type Config struct {
	SideSwapDebounceFrames int
}

func (c Config) normalized() Config {
	if c.SideSwapDebounceFrames <= 0 {
		c.SideSwapDebounceFrames = DefaultSideSwapDebounceFrames
	}
	return c
}

type SideSwapEvent struct {
	TMs                int64
	ConfirmedTMs       int64
	PrevLeftIsAttacker bool
	NewLeftIsAttacker  bool
	StreakFrames       int
}

type DeathWindow struct {
	Slot      int
	DeathTMs  int64
	ReviveTMs int64
	Open      bool
}

func (w DeathWindow) Contains(tMs int64) bool {
	if tMs < w.DeathTMs {
		return false
	}
	if w.Open {
		return true
	}
	return tMs < w.ReviveTMs
}

type AbilityChargeDropEvent struct {
	TMs        int64
	Slot       int
	AbilityIdx int
	Prev       int
	Curr       int
	Delta      int
}

type Timeline struct {
	cfg            Config
	sideHUD        []SideHUDCue
	kills          []KillCue
	spikeUI        []SpikeUICue
	sideSwaps      []SideSwapEvent
	deathWindows   [PlayerCount][]DeathWindow
	openDeathIdx   [PlayerCount]int
	abilityDrops   []AbilityChargeDropEvent
	hasSideState   bool
	currentLeftAtk bool
	flipStreak     int
	flipStartTMs   int64
	hasPrevPlayers bool
	prevPlayers    [PlayerCount]PlayerHUDState
}

func NewTimeline(cfg Config) *Timeline {
	t := &Timeline{cfg: cfg.normalized()}
	for i := range t.openDeathIdx {
		t.openDeathIdx[i] = -1
	}
	return t
}

func (t *Timeline) AddSample(s Sample) {
	if s.SideHUD != nil {
		t.AddSideHUD(*s.SideHUD)
	}
	for _, k := range s.Kills {
		t.AddKill(k)
	}
	if s.SpikeUI != nil {
		t.AddSpikeUI(*s.SpikeUI)
	}
}

func (t *Timeline) AddSideHUD(c SideHUDCue) {
	t.sideHUD = append(t.sideHUD, c)
	if !c.Visible {
		return
	}
	if !t.hasSideState {
		t.hasSideState = true
		t.currentLeftAtk = c.LeftIsAttacker
	} else {
		t.updateSideSwap(c)
	}
	if !t.hasPrevPlayers {
		t.hasPrevPlayers = true
		t.prevPlayers = c.Players
		for slot := 0; slot < PlayerCount; slot++ {
			if !c.Players[slot].Alive {
				t.openDeathWindow(slot, c.TMs)
			}
		}
		return
	}
	for slot := 0; slot < PlayerCount; slot++ {
		prev := t.prevPlayers[slot]
		curr := c.Players[slot]
		switch {
		case prev.Alive && !curr.Alive:
			t.openDeathWindow(slot, c.TMs)
		case !prev.Alive && curr.Alive:
			t.closeDeathWindow(slot, c.TMs)
		}
		if prev.Alive && curr.Alive {
			for idx := 0; idx < AbilitySlotCount; idx++ {
				if prev.AbilityCharges[idx] > 0 && curr.AbilityCharges[idx] < prev.AbilityCharges[idx] {
					t.abilityDrops = append(t.abilityDrops, AbilityChargeDropEvent{
						TMs: c.TMs, Slot: slot, AbilityIdx: idx,
						Prev: prev.AbilityCharges[idx], Curr: curr.AbilityCharges[idx],
						Delta: prev.AbilityCharges[idx] - curr.AbilityCharges[idx],
					})
				}
			}
		}
	}
	t.prevPlayers = c.Players
}

func (t *Timeline) updateSideSwap(c SideHUDCue) {
	if c.LeftIsAttacker == t.currentLeftAtk {
		t.flipStreak = 0
		t.flipStartTMs = 0
		return
	}
	if t.flipStreak == 0 {
		t.flipStartTMs = c.TMs
	}
	t.flipStreak++
	if t.flipStreak >= t.cfg.SideSwapDebounceFrames {
		t.sideSwaps = append(t.sideSwaps, SideSwapEvent{
			TMs: t.flipStartTMs, ConfirmedTMs: c.TMs,
			PrevLeftIsAttacker: t.currentLeftAtk, NewLeftIsAttacker: c.LeftIsAttacker,
			StreakFrames: t.flipStreak,
		})
		t.currentLeftAtk = c.LeftIsAttacker
		t.flipStreak = 0
		t.flipStartTMs = 0
	}
}

func (t *Timeline) openDeathWindow(slot int, tMs int64) {
	if t.openDeathIdx[slot] >= 0 {
		return
	}
	t.deathWindows[slot] = append(t.deathWindows[slot], DeathWindow{Slot: slot, DeathTMs: tMs, Open: true})
	t.openDeathIdx[slot] = len(t.deathWindows[slot]) - 1
}

func (t *Timeline) closeDeathWindow(slot int, tMs int64) {
	idx := t.openDeathIdx[slot]
	if idx < 0 {
		return
	}
	t.deathWindows[slot][idx].ReviveTMs = tMs
	t.deathWindows[slot][idx].Open = false
	t.openDeathIdx[slot] = -1
}

func (t *Timeline) AddKill(c KillCue)       { t.kills = append(t.kills, c) }
func (t *Timeline) AddSpikeUI(c SpikeUICue) { t.spikeUI = append(t.spikeUI, c) }

func (t *Timeline) SideHUD() []SideHUDCue {
	out := make([]SideHUDCue, len(t.sideHUD))
	copy(out, t.sideHUD)
	return out
}
func (t *Timeline) Kills() []KillCue {
	out := make([]KillCue, len(t.kills))
	copy(out, t.kills)
	return out
}
func (t *Timeline) SpikeUI() []SpikeUICue {
	out := make([]SpikeUICue, len(t.spikeUI))
	copy(out, t.spikeUI)
	return out
}
func (t *Timeline) SideSwaps() []SideSwapEvent {
	out := make([]SideSwapEvent, len(t.sideSwaps))
	copy(out, t.sideSwaps)
	return out
}
func (t *Timeline) CurrentLeftIsAttacker() (bool, bool) { return t.currentLeftAtk, t.hasSideState }

func (t *Timeline) DeathWindows(slot int) []DeathWindow {
	if slot < 0 || slot >= PlayerCount || len(t.deathWindows[slot]) == 0 {
		return nil
	}
	out := make([]DeathWindow, len(t.deathWindows[slot]))
	copy(out, t.deathWindows[slot])
	return out
}

func (t *Timeline) IsDeadAt(slot int, tMs int64) bool {
	if slot < 0 || slot >= PlayerCount {
		return false
	}
	for _, w := range t.deathWindows[slot] {
		if w.Contains(tMs) {
			return true
		}
	}
	return false
}

func (t *Timeline) AbilityChargeDrops() []AbilityChargeDropEvent {
	out := make([]AbilityChargeDropEvent, len(t.abilityDrops))
	copy(out, t.abilityDrops)
	return out
}

func (t *Timeline) AbilityChargeDropsForSlot(slot int) []AbilityChargeDropEvent {
	var out []AbilityChargeDropEvent
	for _, ev := range t.abilityDrops {
		if ev.Slot == slot {
			out = append(out, ev)
		}
	}
	return out
}
