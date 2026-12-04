package nativeui

// Tests for the kill feed's images (killfeed.go, hud.go): the real replays'
// agent killfeed portraits and kill-stream weapon icons are decoded once and
// cached, the overlay paints them beside the names, the spike and fall and
// missing-art variants fall back as the WebView feed does, the キルフィード表示
// toggle hides them, and the export overlay paints the same pictures from the
// snapshot's own bitmaps.

import (
	"image"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
)

// openFirstKill opens the first vlrr replay and seeks just past its first kill,
// so the kill feed's newest row is that kill. It returns the app, the tester and
// the kill.
func openFirstKill(t *testing.T) (*App, *ui.Tester, *replay.KillEvent) {
	t.Helper()
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	if len(p.bundle.Kills) == 0 {
		t.Skip("the replay has no kills")
	}
	kill := &p.bundle.Kills[0]
	tt := ui.NewTester(a.View, 1280, 860)
	p.clock.seek(float64(kill.T)+100, tt.Now())
	tt.Frame()
	if len(p.visual.feed) == 0 {
		t.Fatalf("kill feed at t=%d is empty", kill.T)
	}
	return a, tt, kill
}

// feedTopRowRect is where the kill feed's newest row is painted on the map: the
// feed column sits 10 DIPs from the map box's top right, its rows are
// feedRowHeight tall.
func feedTopRowRect(p *replaySession) image.Rectangle {
	r := p.mapBounds
	x0 := int(r.X+r.W) - 10 - killFeedWidth
	y0 := int(r.Y) + 10
	return image.Rect(x0, y0, int(r.X+r.W)-10, y0+feedRowHeight+6)
}

// TestKillFeedDrawsPortraitsAndWeaponImage checks a real replay's kill row
// resolves — and paints — the killer's and victim's agent killfeed portraits and
// the kill's weapon icon: clearing the row's art keys changes the feed's pixels
// and drops to the weapon's name.
func TestKillFeedDrawsPortraitsAndWeaponImage(t *testing.T) {
	a, tt, kill := openFirstKill(t)
	p := a.rep
	row := &p.visual.feed[0]
	if row.tMs != kill.T {
		t.Fatalf("newest feed row is t=%d, want the first kill's t=%d", row.tMs, kill.T)
	}
	if row.killerAgentUUID == "" || row.victimAgentUUID == "" {
		t.Skip("the kill's players carry no agent UUID")
	}
	art := a.killFeedArtCache()
	if a.feedPortraitAssetPath(row.killerAgentUUID) == "" ||
		a.feedPortraitAssetPath(row.victimAgentUUID) == "" {
		t.Skip("the local asset cache has no killfeed portraits")
	}

	killerPortrait := art.portraitFor(row.killerAgentUUID)
	victimPortrait := art.portraitFor(row.victimAgentUUID)
	if killerPortrait == nil || victimPortrait == nil {
		t.Fatalf("kill feed portraits = killer %v victim %v, want decoded bitmaps",
			killerPortrait != nil, victimPortrait != nil)
	}
	if w, h := killerPortrait.Size(); w <= 0 || h <= 0 {
		t.Errorf("killer portrait bitmap is %dx%d", w, h)
	}
	weapon := art.equipFor(row.weaponName(), row.killerAgentUUID)
	if weapon.kind != feedCellImage || weapon.bitmap == nil {
		t.Fatalf("weapon cell for %q = kind %d bitmap %v, want a decoded weapon image",
			row.weaponName(), weapon.kind, weapon.bitmap != nil)
	}

	// The overlay paints them: a frame with the row's art and a frame with the
	// row stripped to a miss differ inside the feed, and the second shows the
	// weapon's name instead of its icon.
	after := tt.Image()
	if after == nil {
		t.Fatal("no frame image")
	}
	feedRect := feedTopRowRect(p)
	withArt := image.NewRGBA(after.Bounds())
	copy(withArt.Pix, after.Pix)

	missName := "Missing Gun"
	row.killerAgentUUID = ""
	row.victimAgentUUID = ""
	row.weaponRaw = missName
	row.weapon = missName
	tt.Frame()
	withFallback := tt.Image()
	if diff := diffPixelsIn(withArt, withFallback, feedRect); diff < 200 {
		t.Errorf("removing the row's art changed %d feed pixels, want the portraits and weapon icon painted", diff)
	}
	if !tt.HasText(missName) {
		t.Errorf("a row without art does not show its weapon name %q; texts: %q", missName, tt.Texts())
	}
	for _, name := range []string{truncateRunes(row.killerName, 12), truncateRunes(row.victimName, 12)} {
		if !tt.HasText(name) {
			t.Errorf("a row without art does not show %q; texts: %q", name, tt.Texts())
		}
	}
}

// TestKillFeedAbilityIconResolves checks an ability kill resolves the killing
// ability's icon from its agent's kit, as resolveEquippableIcon does, rather than
// a gun icon: a real replay's Headhunter / Blade Storm kills have no weapon
// entry.
func TestKillFeedAbilityIconResolves(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	bySlot := map[int]string{}
	for i := range a.rep.bundle.Players {
		bySlot[a.rep.bundle.Players[i].Slot] = a.rep.bundle.Players[i].AgentUUID
	}
	found, ability := 0, 0
	for i := range a.rep.bundle.Kills {
		kill := &a.rep.bundle.Kills[i]
		agent := ""
		if kill.KillerSlot != nil {
			agent = bySlot[*kill.KillerSlot]
		}
		cell := a.resolveFeedEquip(kill.Weapon, agent)
		switch cell.kind {
		case feedCellImage:
			found++
			if cell.isAbility {
				ability++
				if cell.bitmap == nil {
					t.Errorf("%q resolved as an ability icon with no bitmap", kill.Weapon)
				}
				if strings.EqualFold(kill.Weapon, "headhunter") && !cell.isAbility {
					t.Errorf("%q did not resolve as an ability icon", kill.Weapon)
				}
			}
		case feedCellNone:
			// A missed icon is fine for a bundle-specific weapon, and the row
			// shows the weapon's name instead.
		}
	}
	if found == 0 {
		t.Skip("the replay's kills resolved no weapon or ability icons")
	}
	if ability == 0 {
		t.Skip("the replay has no ability kill to resolve")
	}
	if cell := a.resolveFeedEquip("No Such Ability At All", ""); cell.kind != feedCellNone {
		t.Errorf("an unknown weapon resolved as kind %d, want the name fallback", cell.kind)
	}
}

// TestKillFeedSpikeKillDrawsSpikeTile checks a spike kill (a kill with no killer
// slot): the row is named スパイク in gold, its killer cell is the spike tile (not
// a portrait) and its weapon cell is the spike glyph.
func TestKillFeedSpikeKillDrawsSpikeTile(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	var spikeKill *replay.KillEvent
	for i := range p.bundle.Kills {
		if p.bundle.Kills[i].KillerSlot == nil {
			spikeKill = &p.bundle.Kills[i]
			break
		}
	}
	if spikeKill == nil {
		t.Skip("the replay has no killer-less (spike) kill")
	}
	tt := ui.NewTester(a.View, 1280, 860)
	p.clock.seek(float64(spikeKill.T)+100, tt.Now())
	tt.Frame()
	var row *feedRow
	for i := range p.visual.feed {
		if p.visual.feed[i].tMs == spikeKill.T {
			row = &p.visual.feed[i]
			break
		}
	}
	if row == nil {
		t.Skipf("the spike kill at t=%d is not in the feed window", spikeKill.T)
	}
	if !row.spikeKill {
		t.Fatalf("spike kill row = %+v, want spikeKill", row)
	}
	if row.killerName != "スパイク" {
		t.Errorf("spike kill killer name = %q, want スパイク", row.killerName)
	}
	if !strings.EqualFold(row.weaponName(), "spike") {
		t.Errorf("spike kill weapon = %q, want spike", row.weaponName())
	}
	art := a.killFeedArtCache()
	if cell := art.killerCell(row); cell.kind != feedCellSpike {
		t.Errorf("spike kill killer cell = kind %d, want the spike tile", cell.kind)
	}
	if cell := art.equipFor(row.weaponName(), row.killerAgentUUID); cell.kind != feedCellSpike {
		t.Errorf("spike weapon cell = kind %d, want the spike glyph", cell.kind)
	}
	if !tt.HasText("スパイク") {
		t.Errorf("the kill feed does not name the spike; texts: %q", tt.Texts())
	}
}

// TestFeedCellPaintersDrawArt renders each kill feed cell painter directly and
// checks it paints pixels: the portrait with its image, the weapon image, the
// spike glyph and the 落下 fall label.
func TestFeedCellPaintersDrawArt(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	art := a.killFeedArtCache()
	var agentUUID string
	for i := range a.rep.bundle.Players {
		if path := a.feedPortraitAssetPath(a.rep.bundle.Players[i].AgentUUID); path != "" {
			agentUUID = a.rep.bundle.Players[i].AgentUUID
			break
		}
	}
	if agentUUID == "" {
		t.Skip("the local asset cache has no killfeed portraits")
	}
	a.ensureFeedPortrait(art, agentUUID)
	portrait := art.portraitFor(agentUUID)
	if portrait == nil {
		t.Fatal("no decoded portrait for a player with a killfeed path")
	}
	cases := []struct {
		name  string
		paint func(pt *ui.Painter, box ui.Rect)
	}{
		{"portrait", func(pt *ui.Painter, box ui.Rect) {
			paintFeedPortrait(pt, box, portrait, teamColor(teamDefender), false, 1)
		}},
		{"mirrored portrait", func(pt *ui.Painter, box ui.Rect) {
			paintFeedPortrait(pt, box, portrait, teamColor(teamAttacker), true, 1)
		}},
		{"spike tile", func(pt *ui.Painter, box ui.Rect) { paintFeedSpikeTile(pt, box, 1) }},
		{"spike weapon", func(pt *ui.Painter, box ui.Rect) {
			paintFeedEquipCell(pt, box, feedCell{kind: feedCellSpike}, 1)
		}},
		{"fall label", func(pt *ui.Painter, box ui.Rect) {
			paintFeedEquipCell(pt, box, feedCell{kind: feedCellFall}, 1)
		}},
		{"missing cell", func(pt *ui.Painter, box ui.Rect) {
			paintFeedEquipCell(pt, box, feedCell{}, 1)
		}},
	}
	for _, tc := range cases {
		img := renderPaint(t, 40, 40, func(pt *ui.Painter, r ui.Rect) {
			tc.paint(pt, ui.Rect{X: 9, Y: 9, W: feedPortraitSize, H: feedPortraitSize})
		})
		got := paintedPixels(img)
		if tc.name == "missing cell" {
			if got != 0 {
				t.Errorf("%s painted %d pixels, want none", tc.name, got)
			}
			continue
		}
		if got == 0 {
			t.Errorf("%s painted no pixels", tc.name)
		}
	}
}

// TestKillFeedArtCacheReused checks the decoded art is cached: a second frame at
// the same moment keeps the same bitmap pointers and map sizes, so the feed
// decodes nothing per frame.
func TestKillFeedArtCacheReused(t *testing.T) {
	a, tt, _ := openFirstKill(t)
	row := a.rep.visual.feed[0]
	art := a.killFeedArtCache()
	if len(art.portraits) == 0 {
		t.Skip("no portrait was decoded for this replay")
	}
	portraits := len(art.portraits)
	equips := len(art.equips)
	var killerBefore, victimBefore *ui.Bitmap
	if row.killerAgentUUID != "" {
		killerBefore = art.portraitFor(row.killerAgentUUID)
	}
	victimBefore = art.portraitFor(row.victimAgentUUID)
	weaponBefore := art.equipFor(row.weaponName(), row.killerAgentUUID).bitmap

	tt.Frame()
	if got := len(art.portraits); got != portraits {
		t.Errorf("portrait cache grew from %d to %d across a frame", portraits, got)
	}
	if got := len(art.equips); got != equips {
		t.Errorf("weapon cache grew from %d to %d across a frame", equips, got)
	}
	if row.killerAgentUUID != "" && art.portraitFor(row.killerAgentUUID) != killerBefore {
		t.Error("the killer portrait was decoded again")
	}
	if art.portraitFor(row.victimAgentUUID) != victimBefore {
		t.Error("the victim portrait was decoded again")
	}
	if got := art.equipFor(row.weaponName(), row.killerAgentUUID).bitmap; got != weaponBefore {
		t.Error("the weapon icon was decoded again")
	}
}

// TestKillFeedMissingArtShowsNames checks a row whose agent and weapon art is
// missing still draws its killer, weapon and victim as text, with the decode
// misses remembered.
func TestKillFeedMissingArtShowsNames(t *testing.T) {
	a, tt, _ := openFirstKill(t)
	p := a.rep
	tt.Frame()
	// Same moment, so prepare keeps the substituted visual for this frame.
	p.visual.feed = []feedRow{{
		killerName:      "Ghostly",
		victimName:      "Victimly",
		weapon:          "Mystery Gun",
		weaponRaw:       "Mystery Gun",
		killerAgentUUID: "no-such-agent-1",
		victimAgentUUID: "no-such-agent-2",
		tMs:             1,
	}}
	tt.Frame()
	for _, want := range []string{"Ghostly", "Victimly", "Mystery Gun"} {
		if !tt.HasText(want) {
			t.Errorf("a row with no art does not show %q; texts: %q", want, tt.Texts())
		}
	}
	art := a.killFeedArtCache()
	if art.portraitFor("no-such-agent-1") != nil || !art.portraitMisses["no-such-agent-1"] {
		t.Errorf("a missing portrait is not remembered as a miss")
	}
	if !art.portraitMisses["no-such-agent-2"] {
		t.Errorf("the victim's missing portrait is not remembered as a miss")
	}
	if cell := art.equipFor("Mystery Gun", ""); cell.kind != feedCellNone {
		t.Errorf("a missing weapon resolved as kind %d, want the name fallback", cell.kind)
	}
}

// TestKillFeedSettingHidesImages checks the キルフィード表示 layer hides the
// portraits and icons with the rest of the feed: the feed's pixels change.
func TestKillFeedSettingHidesImages(t *testing.T) {
	a, tt, _ := openFirstKill(t)
	p := a.rep
	feedRect := feedTopRowRect(p)
	on := tt.Image()
	if on == nil {
		t.Fatal("no frame image")
	}
	if a.settings.layers.showKillFeed == false {
		t.Fatal("the kill feed starts hidden")
	}
	a.settings.layers.showKillFeed = false
	tt.Frame()
	off := tt.Image()
	if diff := diffPixelsIn(on, off, feedRect); diff < 100 {
		t.Errorf("hiding the kill feed changed %d pixels in its row, want the portraits and rows gone", diff)
	}
	a.settings.layers.showKillFeed = true
	tt.Frame()
	if !hasExactText(tt, "→") {
		t.Errorf("the kill feed did not come back; texts: %q", tt.Texts())
	}
}

// TestExportKillFeedDrawsImages checks the export overlay paints the kill feed's
// portraits and weapon icon when the snapshot carries their art, and falls back
// to the text row when it does not.
func TestExportKillFeedDrawsImages(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	var kill *replay.KillEvent
	for i := range p.bundle.Kills {
		if p.bundle.Kills[i].KillerSlot != nil {
			kill = &p.bundle.Kills[i]
			break
		}
	}
	if kill == nil {
		t.Skip("the replay has no player kill")
	}
	opts := exportSettings{width: 1280, height: 720, fps: 30, includeKillFeed: true}
	span := normalizeSpan(float64(kill.T)-1000, float64(kill.T)+1000, 0, 0)
	snap, err := a.buildExportSnapshotSpan(p, opts, span)
	if err != nil {
		t.Fatalf("buildExportSnapshotSpan: %v", err)
	}
	if snap.feedArt == nil || len(snap.feedArt.portraits) == 0 {
		t.Fatal("the export snapshot carries no kill feed portraits")
	}
	if len(snap.feedArt.equips) == 0 {
		t.Fatal("the export snapshot carries no weapon cells")
	}

	// A frame whose kill feed row is the first kill, painted with the snapshot's
	// art and without it.
	visual := buildFrameVisual(p.bundle.FrameStateAt(kill.T+50), p.frameNames())
	var row *feedRow
	for i := range visual.feed {
		if visual.feed[i].tMs == kill.T {
			row = &visual.feed[i]
			break
		}
	}
	if row == nil || row.killerAgentUUID == "" {
		t.Skip("the kill's row carries no killer agent")
	}
	frame := &exportFrame{tMs: float64(kill.T), roundIndex: 0, roundNumber: 1, roundCount: 1, visual: visual}
	withArt := renderExportFrame(snap, frame)
	noArtSnap := *snap
	noArtSnap.feedArt = newKillFeedArt()
	withoutArt := renderExportFrame(&noArtSnap, frame)
	if diff := countDifferentPixels(withArt, withoutArt); diff < 200 {
		t.Errorf("export kill feed with art differs from the text fallback in %d pixels, want the portraits and icon painted", diff)
	}
	// The picture is in the feed's top right, not somewhere else.
	feedBand := image.Rect(1280-20-380, 96, 1280-20, 96+34)
	if diff := diffPixelsIn(withArt, withoutArt, feedBand); diff < 150 {
		t.Errorf("only %d of the art/text difference lies in the kill feed band", diff)
	}
}

// diffPixelsIn counts the pixels two same-sized images disagree on inside r.
func diffPixelsIn(a, b *image.RGBA, r image.Rectangle) int {
	if a == nil || b == nil {
		return 0
	}
	r = r.Intersect(a.Bounds()).Intersect(b.Bounds())
	count := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			i := a.PixOffset(x, y)
			j := b.PixOffset(x, y)
			if a.Pix[i] != b.Pix[j] || a.Pix[i+1] != b.Pix[j+1] || a.Pix[i+2] != b.Pix[j+2] {
				count++
			}
		}
	}
	return count
}

// replayByID finds the library entry with this ID (or starting with it, for a v2t
// replay whose ID an import appends a timestamp to).
func replayByID(a *App, id string) *library.ReplaySummary {
	for i := range a.items {
		if a.items[i].ID == id || strings.HasPrefix(a.items[i].ID, id) {
			return &a.items[i]
		}
	}
	return nil
}

// TestKillFeedV2TReplayArt checks the v2t replay 94dbf607c284 — the replay the
// WebView kill feed was smoke-tested with — resolves and paints its rows' agent
// killfeed portraits and weapon icons, so the v2t asset tree (WebP) works as well
// as the vlrr one (PNG).
func TestKillFeedV2TReplayArt(t *testing.T) {
	a := newTestApp(t)
	item := replayByID(a, "94dbf607c284")
	if item == nil {
		t.Skip("the v2t replay 94dbf607c284 is not in the local library")
	}
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	bySlot := map[int]string{}
	for i := range p.bundle.Players {
		bySlot[p.bundle.Players[i].Slot] = p.bundle.Players[i].AgentUUID
	}
	var kill *replay.KillEvent
	for i := range p.bundle.Kills {
		candidate := &p.bundle.Kills[i]
		if candidate.KillerSlot == nil {
			continue
		}
		// The v2t adapter falls back to "Unknown" for a weapon the document does
		// not name; pick a kill whose weapon resolves to an icon.
		if cell := a.resolveFeedEquip(candidate.Weapon, bySlot[*candidate.KillerSlot]); cell.kind == feedCellImage {
			kill = candidate
			break
		}
	}
	if kill == nil {
		t.Skip("the v2t replay has no kill with a resolvable weapon icon")
	}
	tt := ui.NewTester(a.View, 1280, 860)
	p.clock.seek(float64(kill.T)+100, tt.Now())
	tt.Frame()
	var row *feedRow
	for i := range p.visual.feed {
		candidate := &p.visual.feed[i]
		// Two v2t kills can share a millisecond, so match the weapon too.
		if candidate.tMs == kill.T && candidate.weaponName() == kill.Weapon && candidate.killerAgentUUID != "" {
			row = candidate
			break
		}
	}
	if row == nil {
		t.Skipf("the v2t kill at t=%d is not in the feed window", kill.T)
	}
	art := a.killFeedArtCache()
	if art.portraitFor(row.killerAgentUUID) == nil {
		t.Errorf("the v2t killer's agent portrait (%s) did not decode", row.killerAgentUUID)
	}
	if art.portraitFor(row.victimAgentUUID) == nil {
		t.Errorf("the v2t victim's agent portrait (%s) did not decode", row.victimAgentUUID)
	}
	if cell := art.equipFor(row.weaponName(), row.killerAgentUUID); cell.kind != feedCellImage || cell.bitmap == nil {
		t.Errorf("the v2t kill's weapon %q did not decode (kind %d)", row.weaponName(), cell.kind)
	}

	// The row paints its art on the v2t replay too: strip every row's art and
	// compare the feed's pixels.
	before := tt.Image()
	feedRect := feedTopRowRect(p)
	if rows := len(p.visual.feed); rows > 1 {
		feedRect.Max.Y += (rows - 1) * (feedRowHeight + 3)
	}
	for i := range p.visual.feed {
		stripped := &p.visual.feed[i]
		stripped.killerAgentUUID = ""
		stripped.victimAgentUUID = ""
		stripped.weaponRaw = "Zz Unknown"
		stripped.weapon = "Zz Unknown"
	}
	tt.Frame()
	after := tt.Image()
	if diff := diffPixelsIn(before, after, feedRect); diff < 200 {
		t.Errorf("the v2t feed row's art changed %d pixels, want the portraits and icon painted", diff)
	}
	if !tt.HasText("Zz Unknown") {
		t.Errorf("the v2t row's weapon fallback is missing; texts: %q", tt.Texts())
	}
}

// TestKillFeedDecodesPNGAndWebPAssets checks the decode helper behind the feed
// art reads both asset trees: a vlrr PNG and a v2t WebP portrait decode to
// bitmaps.
func TestKillFeedDecodesPNGAndWebPAssets(t *testing.T) {
	a := newTestApp(t)
	paths := []struct {
		name string
		path string
	}{
		{"v2t WebP killfeed", "/assets/v2t/agents/astra_killfeed.webp"},
	}
	if meta, err := a.assets.GetMetadata(); err == nil {
		for _, agent := range meta.AgentsByUuid {
			if agent.KillfeedPath != nil && strings.HasPrefix(*agent.KillfeedPath, "/assets/vlrr/") {
				paths = append(paths, struct {
					name string
					path string
				}{"vlrr PNG killfeed", *agent.KillfeedPath})
				break
			}
		}
	}
	decoded := 0
	for _, tc := range paths {
		rel := strings.TrimPrefix(tc.path, "/assets/")
		if _, err := a.assets.ResolveImagePath(rel); err != nil {
			t.Logf("%s: %s is not in the local asset cache", tc.name, tc.path)
			continue
		}
		bm := a.loadAssetBitmap(tc.path)
		if bm == nil {
			t.Errorf("%s (%s) did not decode to a bitmap", tc.name, tc.path)
			continue
		}
		if w, h := bm.Size(); w <= 0 || h <= 0 {
			t.Errorf("%s decoded to a %dx%d bitmap", tc.name, w, h)
		}
		decoded++
	}
	if decoded == 0 {
		t.Skip("neither a v2t WebP nor a vlrr PNG portrait is cached locally")
	}
}

// TestKillFeedUsesCustomNames checks the feed names follow the HUD's resolution:
// the session's custom display name overrides the agent name for the killer and
// the victim.
func TestKillFeedUsesCustomNames(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	p := a.rep
	var kill *replay.KillEvent
	for i := range p.bundle.Kills {
		if p.bundle.Kills[i].KillerSlot == nil {
			continue
		}
		slot := *p.bundle.Kills[i].KillerSlot
		if slot >= 0 && slot < len(p.playerAt) && p.playerAt[slot] != nil && p.playerAt[slot].Subject != "" {
			kill = &p.bundle.Kills[i]
			break
		}
	}
	if kill == nil {
		t.Skip("no kill's killer carries a subject to rename")
	}
	player := p.playerAt[*kill.KillerSlot]
	p.sess.CustomNames = map[string]string{player.Subject: "カスタムキラー"}
	p.refreshNames()
	p.invalidateFrame()
	tt := ui.NewTester(a.View, 1280, 860)
	p.clock.seek(float64(kill.T)+100, tt.Now())
	tt.Frame()
	if len(p.visual.feed) == 0 {
		t.Fatalf("no kill feed row at the kill t=%d", kill.T)
	}
	if got := p.visual.feed[0].killerName; got != "カスタムキラー" {
		t.Errorf("kill feed killer name = %q, want the custom name", got)
	}
	if !tt.HasText("カスタムキラー") {
		t.Errorf("the kill feed does not show the custom name; texts: %q", tt.Texts())
	}
}
