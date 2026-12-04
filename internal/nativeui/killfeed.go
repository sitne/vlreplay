package nativeui

// The kill feed's art, ported from src/components/KillFeed.tsx and
// src/lib/equippableIcons.ts: each row draws the killer's agent killfeed
// portrait, the weapon (or ability, or spike, or fall) icon of the kill, and the
// victim's agent portrait beside their names.
//
// The portraits come from the asset metadata's KillfeedPath; the weapon cell is
// resolved like resolveEquippableIcon — a gun's KillStreamIconPath (or its
// DisplayIconPath when the kill-stream art is missing), the killing ability's
// icon from its agent's kit, the spike glyph for a spike kill, and a 落下 label
// for a fall. Every key is resolved once and cached (a miss too), so the feed
// never reads or decodes an image per frame; the painters take the cached cell
// and paint it, which keeps the interactive feed and the export overlay on the
// same code path.

import (
	"math"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

// Kill feed cell sizes, in DIPs, from KillFeed.tsx: a 22 px portrait with a 3 px
// radius, a 16 px ability icon, and a 14 px-high gun icon up to 52 px wide. A
// spike kill's killer tile holds a 15 px spike glyph, and the 落下 fall cell a
// 13 px glyph with its label.
const (
	feedPortraitSize     = 22
	feedPortraitRadius   = 3
	feedAbilityIconSize  = 16
	feedWeaponIconHeight = 14
	feedWeaponIconMaxW   = 52
	feedSpikeGlyphSize   = 15
	feedFallGlyphSize    = 13
	feedFallCellWidth    = 42
	feedFallFontSize     = 10
	// feedRowHeight and feedNameMaxWidth size a row: the portrait plus its
	// padding, and the WebView's NAME_CLAMP maxWidth of 96 px, narrowed so a row
	// keeps the feed panel's width. feedWeaponLabelMaxW keeps a weapon whose art
	// is missing from widening the row past the panel.
	feedRowHeight       = feedPortraitSize + 8
	feedNameMaxWidth    = 70
	feedWeaponLabelMaxW = 70
)

// feedCellKind is what a kill feed cell paints.
type feedCellKind uint8

const (
	// feedCellNone paints nothing: the caller shows the weapon's name instead,
	// so a row without art is never blank.
	feedCellNone feedCellKind = iota
	feedCellImage
	feedCellSpike
	feedCellFall
)

// feedCell is one picture of a kill feed row: a decoded image bitmap, the spike
// glyph or the 落下 fall label. isAbility marks an ability icon, which draws at
// 16 px rather than as a 14 px gun strip.
type feedCell struct {
	kind      feedCellKind
	bitmap    *ui.Bitmap
	isAbility bool
}

// feedEquipKey identifies a resolved weapon cell: the weapon name with the agent
// that got the kill, because an ability icon belongs to that agent's kit. The
// name is lower-cased and trimmed, so a bundle's casing does not split the
// cache.
type feedEquipKey struct{ weapon, agent string }

// feedEquipKeyOf builds the cache key of a kill's weapon cell.
func feedEquipKeyOf(weapon, agentUUID string) feedEquipKey {
	return feedEquipKey{weapon: strings.ToLower(strings.TrimSpace(weapon)), agent: agentUUID}
}

// killFeedArt is the decoded art of the kill feed: the agent killfeed portraits
// by UUID and the resolved weapon cells by kill. The interactive screen owns one
// in App (shared by every replay, like the agent-icon cache) and the video
// export builds its own, with its own bitmaps, so the export worker never paints
// a bitmap the UI thread is painting.
type killFeedArt struct {
	portraits      map[string]*ui.Bitmap
	portraitMisses map[string]bool
	equips         map[feedEquipKey]feedCell
}

// newKillFeedArt builds an empty kill feed art cache.
func newKillFeedArt() *killFeedArt {
	return &killFeedArt{
		portraits:      map[string]*ui.Bitmap{},
		portraitMisses: map[string]bool{},
		equips:         map[feedEquipKey]feedCell{},
	}
}

// killFeedArtCache returns the app's kill feed art cache, building it on first
// use (a hand-built App in a test may not have one).
func (a *App) killFeedArtCache() *killFeedArt {
	if a.feedArt == nil {
		a.feedArt = newKillFeedArt()
	}
	return a.feedArt
}

// feedPortraitAssetPath resolves an agent's killfeed portrait asset path, or ""
// when the metadata has no art for it.
func (a *App) feedPortraitAssetPath(agentUUID string) string {
	if agentUUID == "" || a.meta == nil {
		return ""
	}
	agent, ok := a.meta.AgentsByUuid[agentUUID]
	if !ok || agent.KillfeedPath == nil {
		return ""
	}
	return *agent.KillfeedPath
}

// ensureFeedPortrait decodes an agent's killfeed portrait into art, once: a
// missing asset is remembered, so the portrait is not read per frame.
func (a *App) ensureFeedPortrait(art *killFeedArt, agentUUID string) {
	if art == nil || agentUUID == "" {
		return
	}
	if _, ok := art.portraits[agentUUID]; ok {
		return
	}
	if art.portraitMisses[agentUUID] {
		return
	}
	path := a.feedPortraitAssetPath(agentUUID)
	if path == "" {
		art.portraitMisses[agentUUID] = true
		return
	}
	bm := a.loadAssetBitmap(path)
	if bm == nil {
		art.portraitMisses[agentUUID] = true
		return
	}
	art.portraits[agentUUID] = bm
}

// normEquipName normalizes a weapon or ability name for matching, as normName in
// src/lib/equippableIcons.ts does: trimmed, lower-cased, quotes and slashes to
// spaces, dashes and underscores to spaces, runs of spaces collapsed.
func normEquipName(raw string) string {
	low := strings.ToLower(strings.TrimSpace(raw))
	if low == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(low))
	for _, r := range low {
		switch r {
		case '\'', '’', '/', '-', '_':
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// abilityIconPath finds an ability icon in an agent's kit by name, as
// findAbilityIconInAgent does: a normalized exact match first (or the display
// name as written, lower-cased), then a containment match either way. The slots
// are visited in sorted order so one name always resolves to one icon.
func abilityIconPath(agent assets.AgentAsset, lowName string) (string, bool) {
	target := normEquipName(lowName)
	if target == "" || len(agent.Abilities) == 0 {
		return "", false
	}
	slots := make([]string, 0, len(agent.Abilities))
	for slot := range agent.Abilities {
		slots = append(slots, slot)
	}
	sort.Strings(slots)
	for _, slot := range slots {
		ab := agent.Abilities[slot]
		if ab.IconPath == nil {
			continue
		}
		display := strings.ToLower(strings.TrimSpace(ab.DisplayName))
		norm := normEquipName(ab.DisplayName)
		if norm == "" {
			continue
		}
		if norm == target || display == lowName {
			return *ab.IconPath, true
		}
	}
	for _, slot := range slots {
		ab := agent.Abilities[slot]
		if ab.IconPath == nil {
			continue
		}
		norm := normEquipName(ab.DisplayName)
		if norm != "" && (strings.Contains(target, norm) || strings.Contains(norm, target)) {
			return *ab.IconPath, true
		}
	}
	return "", false
}

// feedWeaponIconPath resolves a gun's icon path from the weapons metadata: the
// kill-stream art the feed draws, or the display icon when the kill-stream one
// is missing, as resolveEquippableIcon falls back.
func (a *App) feedWeaponIconPath(low string) string {
	if a.meta == nil || low == "" {
		return ""
	}
	keys := []string{low}
	if norm := normEquipName(low); norm != "" && norm != low {
		keys = append(keys, norm)
	}
	for _, key := range keys {
		weapon, ok := a.meta.WeaponsByName[key]
		if !ok {
			continue
		}
		if weapon.KillStreamIconPath != nil && *weapon.KillStreamIconPath != "" {
			return *weapon.KillStreamIconPath
		}
		if weapon.DisplayIconPath != nil && *weapon.DisplayIconPath != "" {
			return *weapon.DisplayIconPath
		}
	}
	return ""
}

// resolveFeedEquip resolves a kill's weapon cell like resolveEquippableIcon: the
// spike glyph, the 落下 fall label, a gun's weapon icon, or the killing ability's
// icon (the killer's own kit first, then every agent's). It returns feedCellNone
// when nothing matches, which the row shows as the weapon's name.
func (a *App) resolveFeedEquip(weapon, agentUUID string) feedCell {
	low := strings.ToLower(strings.TrimSpace(weapon))
	switch low {
	case "":
		return feedCell{}
	case "spike":
		return feedCell{kind: feedCellSpike}
	case "fall":
		return feedCell{kind: feedCellFall}
	}
	if a.meta == nil {
		return feedCell{}
	}
	if path := a.feedWeaponIconPath(low); path != "" {
		if bm := a.loadAssetBitmap(path); bm != nil {
			return feedCell{kind: feedCellImage, bitmap: bm}
		}
	}
	// An ability kill (Blade Storm, Headhunter, Showstopper, ...) has no weapon
	// entry: its icon is the killing agent's ability icon.
	ability := func(agent assets.AgentAsset) (feedCell, bool) {
		path, ok := abilityIconPath(agent, low)
		if !ok {
			return feedCell{}, false
		}
		bm := a.loadAssetBitmap(path)
		if bm == nil {
			return feedCell{}, false
		}
		return feedCell{kind: feedCellImage, bitmap: bm, isAbility: true}, true
	}
	if agentUUID != "" {
		if agent, ok := a.meta.AgentsByUuid[agentUUID]; ok {
			if cell, ok := ability(agent); ok {
				return cell
			}
		}
	}
	uuids := make([]string, 0, len(a.meta.AgentsByUuid))
	for uuid := range a.meta.AgentsByUuid {
		uuids = append(uuids, uuid)
	}
	sort.Strings(uuids)
	for _, uuid := range uuids {
		if cell, ok := ability(a.meta.AgentsByUuid[uuid]); ok {
			return cell
		}
	}
	return feedCell{}
}

// ensureFeedEquip resolves a kill's weapon cell into art, once. A resolved miss
// stays cached as feedCellNone, so the row's text fallback costs no lookup.
func (a *App) ensureFeedEquip(art *killFeedArt, weapon, agentUUID string) {
	if art == nil {
		return
	}
	key := feedEquipKeyOf(weapon, agentUUID)
	if _, ok := art.equips[key]; ok {
		return
	}
	art.equips[key] = a.resolveFeedEquip(weapon, agentUUID)
}

// ensureFeedRow resolves every picture a frame's kill feed row draws: the
// killer's portrait (unless the spike got the kill), the weapon cell and the
// victim's portrait. The row's text is left alone, so a row whose art is
// missing still names its killer, weapon and victim.
func (a *App) ensureFeedRow(art *killFeedArt, row *feedRow) {
	if art == nil || row == nil {
		return
	}
	if !row.spikeKill {
		a.ensureFeedPortrait(art, row.killerAgentUUID)
	}
	a.ensureFeedEquip(art, row.weaponName(), row.killerAgentUUID)
	a.ensureFeedPortrait(art, row.victimAgentUUID)
}

// preloadFeedArt decodes every kill feed picture an export of the bundle can
// draw — each player's agent killfeed portrait and each kill's weapon or ability
// icon, resolved with the killer's agent — into a cache the snapshot owns. It
// runs on the UI thread when the snapshot is captured, so the export worker only
// paints bitmaps of its own rather than the interactive cache's.
func (a *App) preloadFeedArt(b *replay.Bundle) *killFeedArt {
	art := newKillFeedArt()
	if b == nil {
		return art
	}
	bySlot := map[int]*replay.Player{}
	for i := range b.Players {
		player := &b.Players[i]
		if player.Slot >= 0 {
			bySlot[player.Slot] = player
		}
		a.ensureFeedPortrait(art, player.AgentUUID)
	}
	for i := range b.Kills {
		kill := &b.Kills[i]
		killerAgent := ""
		if kill.KillerSlot != nil {
			if player, ok := bySlot[*kill.KillerSlot]; ok {
				killerAgent = player.AgentUUID
			}
		}
		a.ensureFeedEquip(art, kill.Weapon, killerAgent)
	}
	return art
}

// portraitFor returns the cached killfeed portrait of an agent, or nil.
func (art *killFeedArt) portraitFor(agentUUID string) *ui.Bitmap {
	if art == nil || agentUUID == "" {
		return nil
	}
	return art.portraits[agentUUID]
}

// equipFor returns the cached weapon cell of a kill, or feedCellNone when the
// weapon has no art.
func (art *killFeedArt) equipFor(weapon, agentUUID string) feedCell {
	if art == nil {
		return feedCell{}
	}
	return art.equips[feedEquipKeyOf(weapon, agentUUID)]
}

// killerCell returns the cell left of the killer's name: the killer's portrait,
// or the spike tile when the spike got the kill (or when the portrait is
// missing and the weapon is the spike, as the WebView's isSpikeKill fallback).
func (art *killFeedArt) killerCell(row *feedRow) feedCell {
	if bm := art.portraitFor(row.killerAgentUUID); bm != nil {
		return feedCell{kind: feedCellImage, bitmap: bm}
	}
	if row.spikeKill || strings.EqualFold(strings.TrimSpace(row.weaponName()), "spike") {
		return feedCell{kind: feedCellSpike}
	}
	return feedCell{}
}

// paintFeedCover draws bm filling box as CSS object-fit: cover: the centered
// square of a wide or tall image, stretched over the box. flip mirrors it, as
// the WebView's victim portrait is mirrored with scaleX(-1).
func paintFeedCover(pt *ui.Painter, box ui.Rect, bm *ui.Bitmap, flip bool) {
	if bm == nil || box.W <= 0 || box.H <= 0 {
		return
	}
	w, h := bm.Size()
	if w <= 0 || h <= 0 {
		return
	}
	side := float32(w)
	if h < w {
		side = float32(h)
	}
	src := ui.Rect{X: (float32(w) - side) / 2, Y: (float32(h) - side) / 2, W: side, H: side}
	pt.ImageRegion(bm, src, box, ui.ImageOptions{FlipX: flip})
}

// paintFeedPortrait paints a kill feed portrait in box: the dark tile behind a
// missing image, the image itself as object-fit: cover, and its border in the
// owner's team colour, as KillFeed.tsx draws its 22 px portrait.
func paintFeedPortrait(pt *ui.Painter, box ui.Rect, bm *ui.Bitmap, border ui.Color, flip bool, scale float32) {
	radius := feedPortraitRadius * scale
	pt.Fill(box, ui.Hex(colorBGHover), radius)
	if bm != nil {
		pt.Clip(box, radius, func() { paintFeedCover(pt, box, bm, flip) })
	}
	pt.Stroke(box, border, radius, 1)
}

// paintFeedSpikeTile paints the square tile a spike kill stands in for the
// killer's portrait: the WebView's --bg-hover box with a half-opacity text
// border and the spike glyph.
func paintFeedSpikeTile(pt *ui.Painter, box ui.Rect, scale float32) {
	pt.Fill(box, ui.Hex(colorBGHover), feedPortraitRadius*scale)
	pt.Stroke(box, ui.Hex(colorText).Alpha(0.5), feedPortraitRadius*scale, 1)
	r := feedSpikeGlyphSize * scale / 2
	drawSpikeGlyph(pt, box.X+box.W/2, box.Y+box.H/2, r, ui.Hex(colorText), ui.Hex(colorBGDeep))
}

// paintFeedFallGlyph draws the down-arrow-to-line fall glyph of FallIconSvg in
// box: the shaft, its chevron and the ground line.
func paintFeedFallGlyph(pt *ui.Painter, box ui.Rect, c ui.Color) {
	if box.W <= 1 {
		return
	}
	w := box.W
	cx := box.X + w/2
	top := box.Y + w*0.10
	bottom := box.Y + w*0.64
	stroke := float32(math.Max(1, float64(w*0.18)))
	pt.Line(cx, top, cx, bottom, stroke, c)
	pt.Line(cx, bottom, cx-w*0.30, bottom-w*0.30, stroke, c)
	pt.Line(cx, bottom, cx+w*0.30, bottom-w*0.30, stroke, c)
	pt.Line(box.X+w*0.06, box.Y+w*0.90, box.X+w*0.94, box.Y+w*0.90, stroke, c)
}

// paintFeedFallCell paints the 落下 label a fall kill's weapon cell shows: the
// fall glyph and its text, as the WebView's fall variant.
func paintFeedFallCell(pt *ui.Painter, box ui.Rect, scale float32) {
	glyph := feedFallGlyphSize * scale
	muted := ui.Hex(colorTextMuted)
	paintFeedFallGlyph(pt, ui.Rect{X: box.X, Y: box.Y + (box.H-glyph)/2, W: glyph, H: glyph}, muted)
	fontSize := feedFallFontSize * scale
	pt.Text(box.X+glyph+2*scale, box.Y+(box.H-fontSize)/2, "落下", fontSize, muted)
}

// paintFeedEquipCell paints a kill's weapon cell in box: the gun or ability icon
// as object-fit: contain, the spike glyph, or the 落下 fall label. An unknown
// weapon paints nothing; the row's text fallback names it.
func paintFeedEquipCell(pt *ui.Painter, box ui.Rect, cell feedCell, scale float32) {
	switch cell.kind {
	case feedCellImage:
		if cell.bitmap != nil {
			pt.Image(cell.bitmap, box, ui.Contain)
		}
	case feedCellSpike:
		r := feedSpikeGlyphSize * scale / 2
		drawSpikeGlyph(pt, box.X+box.W/2, box.Y+box.H/2, r, ui.Hex(colorText), ui.Hex(colorBGDeep))
	case feedCellFall:
		paintFeedFallCell(pt, box, scale)
	}
}

// feedEquipBoxSize is the box an equippable icon draws in at scale 1: a square
// for an ability icon (the WebView's 16×16), otherwise a 14 px-high strip as
// wide as the icon's aspect ratio, capped at 52 px, like object-fit: contain
// with a max width.
func feedEquipBoxSize(bm *ui.Bitmap, isAbility bool) (width, height float32) {
	if isAbility {
		return feedAbilityIconSize, feedAbilityIconSize
	}
	if bm == nil {
		return 0, 0
	}
	w, h := bm.Size()
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	height = feedWeaponIconHeight
	width = height * float32(w) / float32(h)
	if width > feedWeaponIconMaxW {
		width = feedWeaponIconMaxW
	}
	return width, height
}

// feedCellWidth is the width a cell takes in a row at scale 1: the portrait for
// a portrait cell, the icon box for a weapon cell and nothing for a missing one.
func feedCellWidth(cell feedCell) float32 {
	switch cell.kind {
	case feedCellImage:
		if cell.bitmap == nil {
			return 0
		}
		w, _ := feedEquipBoxSize(cell.bitmap, cell.isAbility)
		return w
	case feedCellSpike:
		return feedSpikeGlyphSize
	case feedCellFall:
		return feedFallCellWidth
	}
	return 0
}
