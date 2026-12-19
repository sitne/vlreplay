package cues

import "testing"

func allAlivePlayers() [PlayerCount]PlayerHUDState {
	var ps [PlayerCount]PlayerHUDState
	for i := range ps {
		ps[i] = PlayerHUDState{Alive: true, HP: 100, WeaponCategory: WeaponRifle}
	}
	return ps
}

func TestHalftimeSideSwapDebounce(t *testing.T) {
	tl := NewTimeline(Config{SideSwapDebounceFrames: 3})
	players := allAlivePlayers()
	tl.AddSideHUD(SideHUDCue{TMs: 0, Visible: true, LeftIsAttacker: true, Players: players})
	tl.AddSideHUD(SideHUDCue{TMs: 100, Visible: true, LeftIsAttacker: true, Players: players})
	tl.AddSideHUD(SideHUDCue{TMs: 200, Visible: true, LeftIsAttacker: false, Players: players})
	tl.AddSideHUD(SideHUDCue{TMs: 300, Visible: true, LeftIsAttacker: false, Players: players})
	tl.AddSideHUD(SideHUDCue{TMs: 400, Visible: true, LeftIsAttacker: true, Players: players})
	if len(tl.SideSwaps()) != 0 {
		t.Fatalf("unexpected swap on flicker")
	}
	tl.AddSideHUD(SideHUDCue{TMs: 500, Visible: true, LeftIsAttacker: false, Players: players})
	tl.AddSideHUD(SideHUDCue{TMs: 600, Visible: false, LeftIsAttacker: true, Players: players})
	tl.AddSideHUD(SideHUDCue{TMs: 700, Visible: true, LeftIsAttacker: false, Players: players})
	tl.AddSideHUD(SideHUDCue{TMs: 800, Visible: true, LeftIsAttacker: false, Players: players})
	swaps := tl.SideSwaps()
	if len(swaps) != 1 || swaps[0].TMs != 500 || swaps[0].ConfirmedTMs != 800 {
		t.Fatalf("unexpected swaps: %+v", swaps)
	}
}

func TestDeathAndReviveWindowLookup(t *testing.T) {
	tl := NewTimeline(Config{})
	p := allAlivePlayers()
	tl.AddSideHUD(SideHUDCue{TMs: 0, Visible: true, LeftIsAttacker: true, Players: p})
	p[2].Alive, p[2].HP = false, 0
	tl.AddSideHUD(SideHUDCue{TMs: 1000, Visible: true, LeftIsAttacker: true, Players: p})
	tl.AddSideHUD(SideHUDCue{TMs: 2000, Visible: false, LeftIsAttacker: true, Players: allAlivePlayers()})
	p[2].Alive, p[2].HP = true, 100
	tl.AddSideHUD(SideHUDCue{TMs: 3500, Visible: true, LeftIsAttacker: true, Players: p})
	p[2].Alive, p[2].HP = false, 0
	tl.AddSideHUD(SideHUDCue{TMs: 5000, Visible: true, LeftIsAttacker: true, Players: p})
	if !tl.IsDeadAt(2, 1000) || !tl.IsDeadAt(2, 2000) || tl.IsDeadAt(2, 3500) || !tl.IsDeadAt(2, 9000) {
		t.Fatalf("death window lookup failed: %+v", tl.DeathWindows(2))
	}
}

func TestAbilityChargeDropEmission(t *testing.T) {
	tl := NewTimeline(Config{})
	p := allAlivePlayers()
	p[4].AbilityCharges = [AbilitySlotCount]int{2, 1, 1, 0}
	tl.AddSideHUD(SideHUDCue{TMs: 100, Visible: true, LeftIsAttacker: true, Players: p})
	p[4].AbilityCharges = [AbilitySlotCount]int{1, 1, 2, 0}
	tl.AddSideHUD(SideHUDCue{TMs: 200, Visible: true, LeftIsAttacker: true, Players: p})
	p[4].Alive, p[4].HP, p[4].AbilityCharges = false, 0, [AbilitySlotCount]int{0, 0, 0, 0}
	tl.AddSideHUD(SideHUDCue{TMs: 300, Visible: true, LeftIsAttacker: true, Players: p})
	p[4].Alive, p[4].HP, p[4].AbilityCharges = true, 100, [AbilitySlotCount]int{0, 2, 0, 0}
	tl.AddSideHUD(SideHUDCue{TMs: 400, Visible: true, LeftIsAttacker: true, Players: p})
	p[4].AbilityCharges = [AbilitySlotCount]int{0, 0, 0, 0}
	tl.AddSideHUD(SideHUDCue{TMs: 500, Visible: true, LeftIsAttacker: true, Players: p})
	drops := tl.AbilityChargeDropsForSlot(4)
	if len(drops) != 2 || drops[0].Delta != 1 || drops[1].Delta != 2 {
		t.Fatalf("unexpected ability drops: %+v", drops)
	}
}
