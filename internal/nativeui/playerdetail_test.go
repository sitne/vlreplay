package nativeui

// The player detail dialog's tests: opening it from the HUD row's own gesture, by
// double-clicking an icon on the map and from the top bar's プレイヤー button, the
// fields it shows for a real replay, switching players, the custom display-name
// editor (Enter/blur commit, Escape cancels, the ✕ clears, the session store, the
// HUD label and persistence across a restart) and the death read-out of a dead
// player.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
)

// firstAliveSlot returns the first alive player's slot of the frame, or the first
// present slot, or -1.
func firstAliveSlot(p *replaySession) int {
	if p == nil || p.visual == nil {
		return -1
	}
	for _, slot := range p.visual.order {
		if p.visual.players[slot].alive {
			return slot
		}
	}
	if len(p.visual.order) > 0 {
		return p.visual.order[0]
	}
	return -1
}

// openPlayerDetailRow double-clicks a HUD player row (F-14: the per-row 詳細
// buttons are gone and the row itself is the affordance) and returns with the
// dialog built.
func openPlayerDetailRow(t *testing.T, tt *ui.Tester, pv *playerVisual) {
	t.Helper()
	name := playerRowLabel(pv)
	if err := tt.Click(name); err != nil {
		t.Fatalf("first click on the HUD row %q: %v", name, err)
	}
	if err := tt.Click(name); err != nil {
		t.Fatalf("double click on the HUD row %q: %v", name, err)
	}
	tt.Frame()
}

// TestPlayerDetailOpensFromHUDButtonAndShowsFields double-clicks the first
// alive player's HUD row and checks the dialog's fields against the frame's
// player state.
func TestPlayerDetailOpensFromHUDButtonAndShowsFields(t *testing.T) {
	h := newDialogHarness(t, 1280, 900)
	p := h.app.rep
	slot := firstAliveSlot(p)
	if slot < 0 {
		t.Skip("the frame has no players")
	}
	openPlayerDetailRow(t, h.tt, &p.visual.players[slot])
	if !h.app.player.open {
		t.Fatalf("the HUD row's double click did not open the player dialog; texts: %q", h.tt.Texts())
	}
	if got := h.app.player.slot; got != slot {
		t.Fatalf("player dialog slot = %d, want %d", got, slot)
	}
	pv := &p.visual.players[slot]
	for _, want := range []string{
		"プレイヤー詳細", pv.label, "エージェント: ", "武器", "所持金", "ULT ポイント",
		"K/D/A ", "アビリティ残数", "状態異常", "プレイヤーを切り替え",
		"守り (DEF)", "攻め (ATK)", "表示名 (カスタム名)",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("player dialog does not show %q; texts: %q", want, h.tt.Texts())
		}
	}
	// The read-outs are the frame's live values.
	if got := weaponDetailLabel(pv); !h.tt.HasText(got) {
		t.Errorf("player dialog does not show the weapon line %q", got)
	}
	if got := formatMoney(pv.money); !h.tt.HasText(got) {
		t.Errorf("player dialog does not show the money %q", got)
	}
	if pv.alive {
		if got := "HP " + hpNumbers(pv); !h.tt.HasText(got) {
			t.Errorf("player dialog does not show the hp read-out %q", got)
		}
		if !h.tt.HasText(fmt.Sprintf("%d/%d/%d", pv.kills, pv.deaths, pv.assists)) {
			t.Errorf("player dialog does not show the K/D/A read-out; texts: %q", h.tt.Texts())
		}
	} else if !hasExactText(h.tt, "脱落") {
		t.Errorf("a dead player's dialog does not read 脱落; texts: %q", h.tt.Texts())
	}
	// The ability charges and status effects the frame reports are listed.
	for _, charge := range pv.charges {
		want := fmt.Sprintf("%s ×%d", charge.ID, charge.Charges)
		if !h.tt.HasText(want) {
			t.Errorf("player dialog does not list the ability charge %q", want)
		}
	}
	for _, label := range pv.effectLabels {
		if !h.tt.HasText(label) {
			t.Errorf("player dialog does not list the status effect %q", label)
		}
	}

	// Escape closes it and leaves the replay screen showing.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.player.open {
		t.Fatal("Escape did not close the player dialog")
	}
	if h.app.screen != screenReplay {
		t.Errorf("closing the player dialog left the replay screen (screen = %v)", h.app.screen)
	}
	if err := h.tt.Click("プレイヤー"); err != nil {
		t.Fatalf("click プレイヤー: %v", err)
	}
	h.tt.Frame()
	if !h.app.player.open {
		t.Fatal("the プレイヤー button did not open the dialog")
	}
	if err := h.tt.Click("閉じる"); err != nil {
		t.Fatalf("click 閉じる: %v", err)
	}
	h.tt.Frame()
	if h.app.player.open {
		t.Error("閉じる did not close the player dialog")
	}
}

// TestPlayerDetailOpensFromMapDoubleClick double-clicks a player icon on the map
// and checks the dialog opens for that player, who is also focused.
func TestPlayerDetailOpensFromMapDoubleClick(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	p := h.app.rep
	slot, x, y := firstPlayerOnMap(t, p)
	h.tt.ClickAt(float32(x), float32(y))
	h.tt.ClickAt(float32(x), float32(y))
	h.tt.Frame()
	if !h.app.player.open {
		t.Fatalf("a double click on the map did not open the player dialog; texts: %q", h.tt.Texts())
	}
	if got := h.app.player.slot; got != slot {
		t.Fatalf("player dialog slot = %d after double-clicking slot %d", got, slot)
	}
	if p.focusedSlot != slot {
		t.Errorf("focusedSlot = %d after double-clicking slot %d, want it focused", p.focusedSlot, slot)
	}
	if !h.tt.HasText("プレイヤー詳細") {
		t.Errorf("the player dialog is not showing; texts: %q", h.tt.Texts())
	}
}

// TestPlayerDetailPlayerButtonUsesLastFocused checks the top bar's プレイヤー
// button opens the last focused player, and the first alive one when none was
// focused.
func TestPlayerDetailPlayerButtonUsesLastFocused(t *testing.T) {
	h := newDialogHarness(t, 1280, 900)
	p := h.app.rep
	p.pendingFocus = focusNone
	h.tt.Frame()
	if err := h.tt.Click("プレイヤー"); err != nil {
		t.Fatalf("click プレイヤー: %v", err)
	}
	h.tt.Frame()
	if got, want := h.app.player.slot, firstAliveSlot(p); got != want {
		t.Fatalf("プレイヤー opened slot %d, want the first alive one (%d)", got, want)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()

	// Focus another player through the frame's deferred focus, then the button
	// opens that one.
	target := p.visual.order[len(p.visual.order)-1]
	p.pendingFocus = target
	h.tt.Frame()
	if p.focusedSlot != target {
		t.Fatalf("focusedSlot = %d, want %d", p.focusedSlot, target)
	}
	if err := h.tt.Click("プレイヤー"); err != nil {
		t.Fatalf("click プレイヤー again: %v", err)
	}
	h.tt.Frame()
	if got := h.app.player.slot; got != target {
		t.Errorf("プレイヤー opened slot %d, want the last focused slot %d", got, target)
	}
}

// TestPlayerDetailSwitchesPlayers clicks another player's button in the team
// switch row and checks the dialog follows.
func TestPlayerDetailSwitchesPlayers(t *testing.T) {
	h := newDialogHarness(t, 1280, 900)
	p := h.app.rep
	first := firstAliveSlot(p)
	if first < 0 {
		t.Skip("the frame has no players")
	}
	openPlayerDetailRow(t, h.tt, &p.visual.players[first])
	other := -1
	for _, slot := range p.visual.order {
		if slot != first {
			other = slot
			break
		}
	}
	if other < 0 {
		t.Skip("the frame has only one player")
	}
	// The switch button's accessible name starts with the player's visible
	// label (WCAG 2.5.3, I-02) and adds the slot.
	switchLabel := fmt.Sprintf("%s の詳細 (P%d)",
		truncateRunes(p.visual.players[other].label, 10), other+1)
	clickLabel(t, h.tt, switchLabel)
	if !h.app.player.open {
		t.Fatal("switching players closed the dialog")
	}
	if got := h.app.player.slot; got != other {
		t.Fatalf("player dialog slot = %d after switching, want %d", got, other)
	}
	otherLabel := truncateRunes(p.visual.players[other].label, 15)
	if !h.tt.HasText(otherLabel) {
		t.Errorf("the dialog does not show the switched-to player %q", otherLabel)
	}
}

// TestPlayerDetailCustomNameSaveResetAndPersist edits the display name inline:
// Enter (or a blur) commits SessionData.CustomNames, the HUD row and the dialog
// show it, a second app over the same data directory restores it, and the ✕
// clears it back to the agent name (F-17, matching the replay title editor).
func TestPlayerDetailCustomNameSaveResetAndPersist(t *testing.T) {
	h := newDialogHarness(t, 1280, 900)
	p := h.app.rep
	slot := firstAliveSlot(p)
	if slot < 0 {
		t.Skip("the frame has no players")
	}
	pv := &p.visual.players[slot]
	openPlayerDetailRow(t, h.tt, pv)
	if pv.subject == "" {
		t.Skip("the replay's players have no subject to key a custom name on")
	}
	subject := pv.subject
	agentLabel := pv.agentName

	// Type a name into the inline field and commit it with Enter.
	info, ok := h.tt.Access("表示名")
	if !ok {
		t.Fatalf("the custom-name field is not in the accessibility tree; texts: %q", h.tt.Texts())
	}
	h.tt.ClickAt(info.Bounds.X+12, info.Bounds.Y+info.Bounds.H/2)
	h.tt.Type("Alpha")
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	h.tt.Frame()
	if got := p.sess.CustomNames[subject]; got != "Alpha" {
		t.Fatalf("session custom name = %q, want Alpha", got)
	}
	if !h.tt.HasText("表示名を保存しました") {
		t.Errorf("no save notice in the dialog; texts: %q", h.tt.Texts())
	}
	if !h.tt.HasText("Alpha") {
		t.Errorf("the HUD label did not switch to the custom name; texts: %q", h.tt.Texts())
	}
	data, err := h.app.sessions.Get(h.item.ID)
	if err != nil {
		t.Fatalf("read session: %v", err)
	}
	if got := data.CustomNames[subject]; got != "Alpha" {
		t.Fatalf("stored custom name = %q, want Alpha", got)
	}

	// A second app over the same data directory restores the name into the HUD.
	a2 := New(h.paths)
	if err := a2.Open(h.item.ID); err != nil {
		t.Fatalf("reopen the replay: %v", err)
	}
	tt2 := ui.NewTester(a2.View, 1280, 900)
	tt2.Frame()
	if !tt2.HasText("Alpha") {
		t.Errorf("the reopened replay's HUD does not show the custom name; texts: %q", tt2.Texts())
	}
	if got := a2.rep.sess.CustomNames[subject]; got != "Alpha" {
		t.Errorf("reopened session custom name = %q, want Alpha", got)
	}

	// The ✕ clears it and the agent name is back.
	if err := h.tt.Click("カスタム名を消してエージェント名に戻す"); err != nil {
		t.Fatalf("click the custom-name clear action: %v", err)
	}
	h.tt.Frame()
	h.tt.Frame()
	if _, ok := p.sess.CustomNames[subject]; ok {
		t.Fatalf("the custom name is still set after clearing it: %+v", p.sess.CustomNames)
	}
	if h.tt.HasText("Alpha") {
		t.Errorf("the HUD still shows the cleared custom name; texts: %q", h.tt.Texts())
	}
	if agentLabel != "" && !h.tt.HasText(truncateRunes(agentLabel, 15)) {
		t.Errorf("the agent name %q did not come back; texts: %q", agentLabel, h.tt.Texts())
	}
	data, err = h.app.sessions.Get(h.item.ID)
	if err != nil {
		t.Fatalf("read session after reset: %v", err)
	}
	if _, ok := data.CustomNames[subject]; ok {
		t.Errorf("the stored custom name survived リセット: %+v", data.CustomNames)
	}
}

// TestPlayerCustomNameFallsBackToBundleName checks the display name chain: the
// session's custom name wins, and without one the bundle's DefaultCustomNames
// (v2t rosters) still name the player, as the HUD and the map labels show.
func TestPlayerCustomNameFallsBackToBundleName(t *testing.T) {
	a, _ := newLibraryApp(t)
	var v2t *library.ReplaySummary
	for i := range a.items {
		if a.items[i].Source == library.SourceV2T {
			v2t = &a.items[i]
			break
		}
	}
	if v2t == nil {
		t.Skip("no v2t replays in the local library")
	}
	if err := a.Open(v2t.ID); err != nil {
		t.Fatalf("Open(%q): %v", v2t.ID, err)
	}
	p := a.rep
	if p.bundle == nil || len(p.bundle.DefaultCustomNames) == 0 {
		t.Skip("the replay bundle has no DefaultCustomNames")
	}
	tt := ui.NewTester(a.View, 1280, 900)
	p.clock.seek(float64(p.bundle.Rounds[0].ResetMs)+5_000, tt.Now())
	tt.Frame()
	// Find a player whose subject the bundle names.
	subject, bundleName, slot := "", "", -1
	for i := range p.bundle.Players {
		candidate := &p.bundle.Players[i]
		if name, ok := p.bundle.DefaultCustomNames[candidate.Subject]; ok && candidate.Slot >= 0 {
			subject, bundleName, slot = candidate.Subject, name, candidate.Slot
			break
		}
	}
	if slot < 0 {
		t.Skip("no player of the bundle has a DefaultCustomNames entry")
	}
	if got := p.visual.players[slot].label; got != bundleName {
		t.Fatalf("HUD label = %q, want the bundle's default name %q", got, bundleName)
	}
	// A session custom name wins over the bundle name.
	a.setPlayerCustomName(p, subject, "Alpha")
	tt.Frame()
	tt.Frame()
	if got := p.visual.players[slot].label; got != "Alpha" {
		t.Fatalf("HUD label = %q after a custom name, want Alpha", got)
	}
	if !tt.HasText("Alpha") {
		t.Errorf("the HUD does not show the custom name; texts: %q", tt.Texts())
	}
	// Clearing it falls back to the bundle's name again.
	a.setPlayerCustomName(p, subject, "")
	tt.Frame()
	tt.Frame()
	if got := p.visual.players[slot].label; got != bundleName {
		t.Errorf("HUD label = %q after clearing the custom name, want %q", got, bundleName)
	}
}

// TestPlayerDetailShowsDeathInfo seeks to a moment the first round has a death and
// checks the dead player's dialog reports it: DEAD, the death time and the death
// position.
func TestPlayerDetailShowsDeathInfo(t *testing.T) {
	h := newDialogHarness(t, 1280, 900)
	p := h.app.rep
	round := p.bundle.Rounds[0]
	var kill *replay.KillEvent
	for i := range p.bundle.Kills {
		candidate := &p.bundle.Kills[i]
		if candidate.T >= round.ResetMs && candidate.T <= round.EndMs {
			kill = candidate
			break
		}
	}
	if kill == nil {
		t.Skip("the first round has no kill")
	}
	p.clock.seek(float64(kill.T)+500, h.tt.Now())
	h.tt.Frame()
	dead := -1
	for _, slot := range p.visual.order {
		if !p.visual.players[slot].alive {
			dead = slot
			break
		}
	}
	if dead < 0 {
		t.Skip("no player is dead after the round's first kill")
	}
	openPlayerDetailRow(t, h.tt, &p.visual.players[dead])
	if !hasExactText(h.tt, "脱落") {
		t.Errorf("the dead player's dialog does not read 脱落; texts: %q", h.tt.Texts())
	}
	for _, want := range []string{"死亡時刻", "死亡位置"} {
		if !h.tt.HasText(want) {
			t.Errorf("the dead player's dialog does not show %q; texts: %q", want, h.tt.Texts())
		}
	}
	if got := h.app.player.slot; got != dead {
		t.Errorf("player dialog slot = %d, want the dead player %d", got, dead)
	}
}

// TestPlayerDetailInlineRenameBlurAndEscape pins F-17: the display-name field
// commits on blur and cancels on Escape like the replay title editor, and Escape
// does not close the dialog while the field is editing.
func TestPlayerDetailInlineRenameBlurAndEscape(t *testing.T) {
	h := newDialogHarness(t, 1280, 900)
	p := h.app.rep
	slot := firstAliveSlot(p)
	if slot < 0 {
		t.Skip("the frame has no players")
	}
	pv := &p.visual.players[slot]
	if pv.subject == "" {
		t.Skip("the replay's players have no subject to key a custom name on")
	}
	openPlayerDetailRow(t, h.tt, pv)
	subject := pv.subject
	saved := p.sess.CustomNames[subject]

	fieldInfo, ok := h.tt.Access("表示名")
	if !ok {
		t.Fatalf("the custom-name field is not in the accessibility tree; texts: %q", h.tt.Texts())
	}
	// Escape cancels the draft and leaves the dialog open.
	h.tt.ClickAt(fieldInfo.Bounds.X+12, fieldInfo.Bounds.Y+fieldInfo.Bounds.H/2)
	h.tt.Type("破棄される名前")
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if !h.app.player.open {
		t.Fatal("Escape in the name field closed the whole player dialog")
	}
	if got := strings.TrimSpace(h.app.player.nameDraft); got != saved {
		t.Errorf("Escape left the draft %q, want the saved name %q", got, saved)
	}
	if got := p.sess.CustomNames[subject]; got != saved {
		t.Errorf("Escape wrote a custom name: %q", got)
	}
	// Blur commits the draft.
	fieldInfo, _ = h.tt.Access("表示名")
	h.tt.ClickAt(fieldInfo.Bounds.X+12, fieldInfo.Bounds.Y+fieldInfo.Bounds.H/2)
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Key(0, ui.KeyBackspace)
	h.tt.Type("ブラー保存")
	h.tt.Key(0, ui.KeyTab)
	h.tt.Frame()
	h.tt.Frame()
	if got := p.sess.CustomNames[subject]; got != "ブラー保存" {
		t.Errorf("blur committed %q, want ブラー保存", got)
	}
}
