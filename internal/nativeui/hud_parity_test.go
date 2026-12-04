package nativeui

// Tests for the player inspector rail's parity work (PLR-1, PLR-2): the row's
// agent and weapon art, the magazine ammo, the status-effect chips, the ability
// charge icons and dots, the spike badge, the 詳細 button and row focus, the
// collapsed 28 px rail with its persisted flag, and the narrow layout.

import (
	"image"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

// hudTestSession builds a frame visual with two players: a living defender with
// the spike, two status effects, one ability charge, magazine ammo and money,
// and a dead attacker. It needs no replay, so every row field is deterministic.
func hudTestSession() *replaySession {
	v := &frameVisual{}
	v.players[0] = playerVisual{
		present: true, slot: 0, team: teamDefender,
		agentName: "Sova", agentUUID: "uuid-def", subject: "def", label: "Alpha",
		hp: 100, shield: 50, alive: true,
		weapon: "Vandal", weaponRaw: "Vandal", magAmmo: 25, hasMagAmmo: true,
		money: 800, ult: 3, kills: 2, deaths: 1, assists: 4, hasSpike: true,
		effects: 2, effectLabels: []string{"盲目", "移動不可"},
		charges:   []replay.AbilityCharge{{ID: "Grenade", Charges: 2}},
		poseValid: true,
	}
	v.players[5] = playerVisual{
		present: true, slot: 5, team: teamAttacker,
		agentName: "Omen", agentUUID: "uuid-atk", subject: "atk", label: "Bravo",
		alive: false, weapon: "Ghost", weaponRaw: "Ghost", money: 0, ult: 1,
		kills: 0, deaths: 1, assists: 0,
	}
	v.order = []int{0, 5}
	return &replaySession{
		visual:       v,
		mapAsset:     testMapAsset(),
		focusedSlot:  focusNone,
		pendingFocus: focusKeep,
		hoverSlot:    focusNone,
		tool:         toolPan,
	}
}

// hudTestApp builds an App for the HUD rows alone: the panel's own palettes and
// caches, a throwaway data directory for the persisted collapse flag, and no
// replay service or assets store (the art caches are injected per test).
func hudTestApp(t *testing.T) *App {
	t.Helper()
	return &App{
		paths:             testPaths(t),
		theme:             newTheme(),
		icons:             map[string]*ui.Bitmap{},
		iconMisses:        map[string]bool{},
		abilityIcons:      map[string]*ui.Bitmap{},
		abilityIconMisses: map[string]bool{},
		feedArt:           newKillFeedArt(),
		settings:          defaultDisplaySettings(),
		selected:          -1,
		lastPlayerSlot:    focusNone,
	}
}

// hudPanelTester renders just the team panel in a window of width×height. The
// window is widened to the mid rung of the one responsive scale (F-28) when a
// caller passes a narrower one, because the panel itself is a fixed 304 px
// column: its own narrow-layout tests measure the column, not the window, and
// the ladder's narrow step is covered by hud_ladder_test.go.
func hudPanelTester(a *App, p *replaySession, width, height int) *ui.Tester {
	if width < 1100 {
		width = 1100
	}
	return ui.NewTester(func(c *ui.Context) {
		c.SetTheme(a.theme)
		a.teamPanel(c, p)
	}, width, height)
}

// hudFakeMeta installs an asset metadata with one agent whose Grenade ability has
// an icon path, so the row's charge icon resolves without a real asset store.
func hudFakeMeta(t *testing.T, a *App, agentUUID, iconPath string) {
	t.Helper()
	a.meta = &assets.Metadata{
		AgentsByUuid: map[string]assets.AgentAsset{
			agentUUID: {
				UUID: agentUUID,
				Abilities: map[string]assets.AbilityAsset{
					"Grenade": {Slot: "Grenade", DisplayName: "Grenade", IconPath: &iconPath},
				},
			},
		},
	}
}

// countPixelsWhere counts the pixels of r that match, for the tests' injected
// art colours.
func countPixelsWhere(img *image.RGBA, r image.Rectangle, match func(r, g, b uint8) bool) int {
	if img == nil {
		return 0
	}
	r = r.Intersect(img.Bounds())
	count := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			i := img.PixOffset(x, y)
			if match(img.Pix[i], img.Pix[i+1], img.Pix[i+2]) {
				count++
			}
		}
	}
	return count
}

// colorBounds returns the bounding box of the pixels of r that match, and whether
// any matched.
func colorBounds(img *image.RGBA, r image.Rectangle, match func(r, g, b uint8) bool) (image.Rectangle, bool) {
	if img == nil {
		return image.Rectangle{}, false
	}
	r = r.Intersect(img.Bounds())
	minX, minY, maxX, maxY := r.Max.X, r.Max.Y, r.Min.X, r.Min.Y
	found := false
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			i := img.PixOffset(x, y)
			if !match(img.Pix[i], img.Pix[i+1], img.Pix[i+2]) {
				continue
			}
			found = true
			minX, minY = min(minX, x), min(minY, y)
			maxX, maxY = max(maxX, x+1), max(maxY, y+1)
		}
	}
	return image.Rect(minX, minY, maxX, maxY), found
}

// blueArt, greenArt and magentaArt are the injected art colours' predicates: each
// is a hue the panel's own palette never uses, so its bounding box is the bitmap.
func blueArt(r, g, b uint8) bool    { return b > 200 && r < 80 && g < 80 }
func greenArt(r, g, b uint8) bool   { return g > 200 && r < 80 && b < 80 }
func magentaArt(r, g, b uint8) bool { return r > 200 && b > 200 && g < 80 }

// TestHUDRowShowsArtAmmoEffectsAndCharges checks one row shows every piece the
// WebView inspector row has: the agent tile (the cached bitmap is painted), the
// weapon icon, the magazine ammo, the effect chips, the charge icon and dots, the
// spike badge on the tile, the HP/KDA/ULT/money read-outs and the 詳細 button.
// The spike is not also printed as a word (design audit F-40).
func TestHUDRowShowsArtAmmoEffectsAndCharges(t *testing.T) {
	a := hudTestApp(t)
	p := hudTestSession()
	a.icons["uuid-def"] = solidTestBitmap(10, 10, color.RGBA{R: 20, G: 20, B: 240, A: 255})
	a.feedArt.equips[feedEquipKeyOf("Vandal", "uuid-def")] =
		feedCell{kind: feedCellImage, bitmap: solidTestBitmap(20, 8, color.RGBA{R: 20, G: 240, B: 20, A: 255})}
	const chargePath = "/assets/test/grenade.png"
	hudFakeMeta(t, a, "uuid-def", chargePath)
	chargeKey := abilityArtKey(chargePath, "uuid-def", "", "Grenade")
	a.abilityIcons[chargeKey] = solidTestBitmap(8, 8, color.RGBA{R: 240, G: 20, B: 240, A: 255})

	tt := hudPanelTester(a, p, 340, 1000)
	tt.Frame()
	for _, want := range []string{
		"Alpha", "Sova", "Vandal", "(25)", "HP 100+50",
		"2/1/4", "U3", "$800", "盲目", "移動不可", "脱落", "Bravo",
	} {
		if !tt.HasText(want) {
			t.Errorf("the HUD row does not show %q; texts: %q", want, tt.Texts())
		}
	}
	if tt.HasText("SPIKE") {
		t.Errorf("the HUD row still prints the SPIKE word beside its badge; texts: %q", tt.Texts())
	}

	panel := image.Rect(0, 0, teamPanelWidth, 1000)
	img := tt.Image()
	name, ok := tt.Find("Alpha")
	if !ok {
		t.Fatalf("the row's name is not laid out; texts: %q", tt.Texts())
	}
	// The cached agent bitmap is painted as the row's 26 px tile: the blue art's
	// bounding box is that tile.
	tile, ok := colorBounds(img, panel, blueArt)
	if !ok {
		t.Fatalf("the agent icon tile painted no blue pixels; name at %+v", name)
	}
	if tile.Dx() < hudAgentIconSize-4 || tile.Dx() > hudAgentIconSize+2 ||
		tile.Dy() < hudAgentIconSize-4 || tile.Dy() > hudAgentIconSize+2 {
		t.Errorf("the agent icon tile is %v, want about %d px square", tile, hudAgentIconSize)
	}
	if tile.Min.X <= 0 || tile.Min.X > teamPanelWidth/2 {
		t.Errorf("the agent icon tile is at x=%d, want it at the row's left", tile.Min.X)
	}

	// The weapon icon is painted as the small art strip left of the weapon name.
	weaponIcon, ok := colorBounds(img, image.Rect(0, 0, teamPanelWidth, 1000), greenArt)
	if !ok {
		t.Fatalf("the weapon icon painted no green pixels; weapon label at %+v", name)
	}
	if weaponIcon.Dy() < hudWeaponIconHeight-3 || weaponIcon.Dy() > hudWeaponIconHeight+3 {
		t.Errorf("the weapon icon is %d px high, want about %d", weaponIcon.Dy(), hudWeaponIconHeight)
	}
	if weaponIcon.Min.X < tile.Max.X {
		t.Errorf("the weapon icon at %v is left of the agent tile %v", weaponIcon, tile)
	}

	// The charge icon is the only magenta art on the panel, and it sits below the
	// weapon line.
	chargeIcon, ok := colorBounds(img, panel, magentaArt)
	if !ok {
		t.Fatal("the ability charge icon painted no magenta pixels")
	}
	if chargeIcon.Min.Y <= weaponIcon.Max.Y {
		t.Errorf("the charge icon at %v is not below the weapon line %v", chargeIcon, weaponIcon)
	}

	// The spike badge's pale ring and glyph are painted on the agent tile's
	// top-left corner, as PlayerInspector.tsx pins the badge.
	badge := image.Rect(tile.Min.X-8, tile.Min.Y-8, tile.Min.X+14, tile.Min.Y+14)
	spikePale := countPixelsWhere(img, badge, func(r, g, b uint8) bool {
		return r > 180 && g > 180 && b > 200
	})
	if spikePale == 0 {
		t.Errorf("the spike badge painted no pale glyph pixels inside %v", badge)
	}
	// Without the spike the same corner has no such badge pixels.
	noSpike := hudTestSession()
	noSpike.visual.players[0].hasSpike = false
	plainTester := hudPanelTester(a, noSpike, 340, 1000)
	plainTester.Frame()
	plain, ok := colorBounds(plainTester.Image(), panel, blueArt)
	if !ok {
		t.Fatal("the control frame has no agent tile")
	}
	plainBadge := image.Rect(plain.Min.X-8, plain.Min.Y-8, plain.Min.X+14, plain.Min.Y+14)
	plainPale := countPixelsWhere(plainTester.Image(), plainBadge, func(r, g, b uint8) bool {
		return r > 180 && g > 180 && b > 200
	})
	if plainPale >= spikePale {
		t.Errorf("the spike badge did not add pale pixels: %d with the spike, %d without",
			spikePale, plainPale)
	}
}

// TestHUDRowFocusAndDetailGesture checks clicking a row focuses the player (and,
// once the focus is applied, a second click clears it), and that double-clicking
// the row opens the player detail dialog (F-14: the ten 詳細 buttons are gone and
// the row itself is the affordance).
func TestHUDRowFocusAndDetailGesture(t *testing.T) {
	a := hudTestApp(t)
	p := hudTestSession()
	a.rep = p
	tt := hudPanelTester(a, p, 340, 1000)
	tt.Frame()

	if err := tt.Click("Alpha"); err != nil {
		t.Fatalf("click the row's name: %v", err)
	}
	tt.Frame()
	if p.pendingFocus != 0 {
		t.Errorf("pending focus after clicking slot 0's row = %d, want 0", p.pendingFocus)
	}
	// The app applies the pending focus before the next frame's rows are built;
	// the test does that here so the second click sees the focused row.
	p.focusedSlot = p.pendingFocus
	p.pendingFocus = focusKeep
	tt.Frame()
	if err := tt.Click("Alpha"); err != nil {
		t.Fatalf("click the row's name again: %v", err)
	}
	tt.Frame()
	if p.pendingFocus != focusNone {
		t.Errorf("pending focus after clicking the focused row = %d, want none", p.pendingFocus)
	}

	// Two clicks on the row without a frame between them are one double click,
	// and open the player detail.
	p.focusedSlot = focusNone
	p.pendingFocus = focusKeep
	tt.Frame()
	if err := tt.Click("Alpha"); err != nil {
		t.Fatalf("first click on the row: %v", err)
	}
	if err := tt.Click("Alpha"); err != nil {
		t.Fatalf("double click on the row: %v", err)
	}
	tt.Frame()
	if !a.player.open || a.player.slot != 0 {
		t.Errorf("the row's double click did not open the player detail for slot 0: open=%v slot=%d",
			a.player.open, a.player.slot)
	}
	if _, ok := tt.Find("詳細"); ok {
		t.Errorf("the panel still paints a per-row 詳細 word; texts: %q", tt.Texts())
	}
}

// TestHUDRowCollapseRailPersists checks the inspector folds into the 28 px rail
// with a vertical 詳細 tab, that expanding it again works, and that the flag is
// written to native_state.json and restored.
func TestHUDRowCollapseRailPersists(t *testing.T) {
	a := hudTestApp(t)
	p := hudTestSession()
	tt := hudPanelTester(a, p, 340, 700)
	tt.Frame()
	if !tt.HasText("Alpha") || !tt.HasText("プレイヤー詳細") {
		t.Fatalf("the expanded panel is missing its rows; texts: %q", tt.Texts())
	}

	a.setHUDCollapsed(true)
	tt.Frame()
	for _, want := range []string{"詳", "細"} {
		if !tt.HasText(want) {
			t.Errorf("the collapsed rail does not show %q; texts: %q", want, tt.Texts())
		}
	}
	if tt.HasText("Alpha") || tt.HasText("DEF") {
		t.Errorf("the collapsed rail still renders the player rows; texts: %q", tt.Texts())
	}
	if doc := readNativeState(t, a.paths); !doc.HUDCollapsed {
		t.Error("the collapsed flag was not saved to native_state.json")
	}

	// Clicking the rail expands it again, and the state follows.
	glyph, ok := tt.Find("詳")
	if !ok {
		t.Fatalf("the vertical 詳細 tab is not laid out; texts: %q", tt.Texts())
	}
	tt.ClickAt(glyph.X+glyph.W/2, glyph.Y+glyph.H/2)
	tt.Frame()
	if a.settings.hudCollapsed {
		t.Fatal("clicking the rail did not expand the player panel")
	}
	if !tt.HasText("Alpha") {
		t.Errorf("the expanded panel does not show its rows again; texts: %q", tt.Texts())
	}
	if doc := readNativeState(t, a.paths); doc.HUDCollapsed {
		t.Error("the expanded flag was not saved to native_state.json")
	}

	// A fresh App over the same data directory restores the value.
	a.setHUDCollapsed(true)
	restored := &App{paths: a.paths, settings: defaultDisplaySettings()}
	restored.loadNativeState()
	if !restored.settings.hudCollapsed {
		t.Error("a restarted app did not restore the collapsed inspector")
	}
	if got := defaultDisplaySettings().hudCollapsed; got {
		t.Error("the default display settings fold the inspector")
	}
}

// TestHUDRowNarrowLayout checks the row still lays out inside the fixed 304 px
// panel at a small window: its texts are present and the right edge stays inside
// the panel.
func TestHUDRowNarrowLayout(t *testing.T) {
	a := hudTestApp(t)
	p := hudTestSession()
	tt := hudPanelTester(a, p, 340, 520)
	tt.Frame()
	for _, want := range []string{"Alpha", "HP 100+50", "Vandal", "$800"} {
		if !tt.HasText(want) {
			t.Errorf("the narrow panel does not show %q; texts: %q", want, tt.Texts())
		}
	}
	for _, label := range []string{"$800", "(25)"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Errorf("the narrow panel does not lay out %q", label)
			continue
		}
		if r.X+r.W > teamPanelWidth+1 {
			t.Errorf("%q ends at %v, past the %d px panel", label, r.X+r.W, teamPanelWidth)
		}
	}
	if img := tt.Image(); img == nil {
		t.Fatal("the narrow panel rendered no frame")
	}
}

// TestHUDRowHoverDetailHint pins F-14's optional affordance: the row prints no
// 詳細 word, but a hover/focus ⓘ carrying the same accessible name appears on
// the row that opens the dialog.
func TestHUDRowHoverDetailHint(t *testing.T) {
	a := hudTestApp(t)
	p := hudTestSession()
	a.rep = p
	tt := hudPanelTester(a, p, 340, 1000)
	tt.Frame()
	if _, ok := tt.Access("P1 の詳細"); ok {
		t.Error("the detail hint is shown before the row is hovered or focused")
	}
	name, ok := tt.Find("Alpha")
	if !ok {
		t.Fatalf("the row is not laid out; texts: %q", tt.Texts())
	}
	tt.Move(name.X+name.W/2, name.Y+name.H/2)
	tt.Frame()
	info, ok := tt.Access("P1 の詳細")
	if !ok {
		t.Errorf("hovering the row did not reveal the 詳細 hint; access: %+v", tt.AccessAll())
	} else if info.Role != ui.RoleImage {
		t.Errorf("the hover hint's role = %v, want an image/description", info.Role)
	}
	// The dialog entry is the row's own gesture (double click), not the hint.
	if err := tt.Click("Alpha"); err != nil {
		t.Fatalf("click the row: %v", err)
	}
	if err := tt.Click("Alpha"); err != nil {
		t.Fatalf("double-click the row: %v", err)
	}
	tt.Frame()
	if !a.player.open || a.player.slot != 0 {
		t.Errorf("the row's double click did not open the detail dialog: open=%v slot=%d",
			a.player.open, a.player.slot)
	}
}

// TestHUDRowFocusedEnterOpensDetail pins F-14's keyboard route: a focused HUD
// row opens the player detail with Enter.
func TestHUDRowFocusedEnterOpensDetail(t *testing.T) {
	a := hudTestApp(t)
	p := hudTestSession()
	a.rep = p
	tt := hudPanelTester(a, p, 340, 1000)
	tt.Frame()
	// Focus the row through its own pointer focus, then send Enter.
	name, ok := tt.Find("Alpha")
	if !ok {
		t.Fatalf("the row is not laid out; texts: %q", tt.Texts())
	}
	tt.ClickAt(name.X+name.W/2, name.Y+name.H/2)
	tt.Frame()
	if !tt.Focused(playerRowLabel(&p.visual.players[0])) {
		t.Fatalf("clicking the row did not focus it; texts: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !a.player.open || a.player.slot != 0 {
		t.Errorf("Enter on the focused row did not open the detail dialog: open=%v slot=%d",
			a.player.open, a.player.slot)
	}
}

// TestHUDRowDoesNotDecodeArtPerFrame checks the row's art decoding is cached: a
// second and third frame add nothing to the agent, ability and weapon caches.
func TestHUDRowDoesNotDecodeArtPerFrame(t *testing.T) {
	a := hudTestApp(t)
	p := hudTestSession()
	const chargePath = "/assets/test/grenade.png"
	hudFakeMeta(t, a, "uuid-def", chargePath)
	tt := hudPanelTester(a, p, 340, 1000)
	tt.Frame()
	agents := len(a.icons)
	ability := len(a.abilityIcons)
	weapons := len(a.feedArt.equips)
	if weapons == 0 {
		t.Fatalf("the first frame resolved no weapon art (equips=%d)", weapons)
	}
	for i := 0; i < 2; i++ {
		tt.Frame()
	}
	if got := len(a.icons); got != agents {
		t.Errorf("agent art cache grew from %d to %d across frames", agents, got)
	}
	if got := len(a.abilityIcons); got != ability {
		t.Errorf("ability art cache grew from %d to %d across frames", ability, got)
	}
	if got := len(a.feedArt.equips); got != weapons {
		t.Errorf("weapon art cache grew from %d to %d across frames", weapons, got)
	}
}

// TestHUDRowChargeIconCached checks the charge icon resolution caches a miss, so
// a missing ability art file is not re-read every frame.
func TestHUDRowChargeIconCached(t *testing.T) {
	a := hudTestApp(t)
	a.assets = assets.NewStore(testPaths(t))
	const path = "/assets/missing/grenade.png"
	hudFakeMeta(t, a, "uuid-def", path)
	if got := a.hudChargeIcon("uuid-def", "Grenade"); got != nil {
		t.Fatalf("a missing charge art file decoded to %v", got)
	}
	key := abilityArtKey(path, "uuid-def", "", "Grenade")
	if !a.abilityIconMisses[key] {
		t.Errorf("the missing charge art %q was not remembered as a miss", key)
	}
	if got := a.hudChargeIcon("uuid-def", "Grenade"); got != nil {
		t.Errorf("the second lookup returned %v, want the cached miss", got)
	}
	// An unknown agent or charge id resolves nothing without touching the cache.
	if got := a.hudChargeIcon("no-such-agent", "Grenade"); got != nil {
		t.Errorf("an unknown agent resolved charge art %v", got)
	}
	if got := a.hudChargeIcon("uuid-def", "NoSuchAbility"); got != nil {
		t.Errorf("an unknown charge id resolved art %v", got)
	}
}

// TestHUDRealReplayResolvesRowArt opens a real replay and renders only the team
// panel: the rows decode their agents' icons and their weapons' icons through the
// app's caches. It skips when no art is installed for the replay's agents.
func TestHUDRealReplayResolvesRowArt(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	round := p.bundle.Rounds[0]
	p.prepare(float64(round.ResetMs+round.EndMs) / 2)
	if p.visual == nil || len(p.visual.order) == 0 {
		t.Skip("the replay has no frame players at mid-round")
	}
	// Isolate the panel: the map's icons read the session's own map, which the
	// app shares; clearing the app cache first shows what the rows decode.
	a.icons = map[string]*ui.Bitmap{}
	a.iconMisses = map[string]bool{}
	a.feedArt = newKillFeedArt()
	tt := hudPanelTester(a, p, 340, 1000)
	tt.Frame()

	agents, weapons, chargeArt := 0, 0, 0
	for _, slot := range p.visual.order {
		pv := &p.visual.players[slot]
		if a.icons[pv.agentUUID] != nil {
			agents++
		}
		if cell := a.feedArt.equipFor(pv.weaponRaw, pv.agentUUID); cell.kind == feedCellImage {
			weapons++
		}
		for i := range pv.charges {
			if a.hudChargeIcon(pv.agentUUID, pv.charges[i].ID) != nil {
				chargeArt++
			}
		}
	}
	if agents == 0 && weapons == 0 && chargeArt == 0 {
		t.Skip("the local asset cache has no agent, weapon or charge art for this replay")
	}
	if agents == 0 {
		t.Error("the HUD rows resolved no agent icons on a real replay")
	}
	if weapons == 0 && p.visual.players[p.visual.order[0]].weaponRaw != "" {
		t.Log("no weapon art resolved for the replay's weapons (art may be absent)")
	}
}
