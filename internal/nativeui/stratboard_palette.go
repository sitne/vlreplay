package nativeui

// Strat Board v2 Palette & Dedicated Header (Icarus / ValoPlant / Tactival style).
//
// Left-side Strat Palette replaces the replay Team HUD on strat boards:
//   - ATK / DEF team toggle
//   - Role filter pills (全 / D / I / C / S)
//   - Real cached agent portraits grid (with clean initials fallback)
//   - Selected agent's 4-ability palette with real cached ability icons and
//     real-scale tactical shape badges (煙 / 壁 / 帯 / 閃 / 索)
//   - Quick universal utility row (Smoke / Wall / Molly / Flash / Spike)
//
// Dedicated Strat Board Top Bar removes replay-only chrome (import badge,
// player modal, browser viewer, MP4 export, analytics drawer) and surfaces
// 1-click ATK/DEF 180° flip, callout toggle, board switcher, share, and PNG save.

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/tactical"
)

// stratPlacement describes the token currently armed for click or 2-point drag
// placement on the map canvas.
type stratPlacement struct {
	kind        string // tactical.Token*
	shape       string // tactical.Shape*
	team        string // "attacker" | "defender" | ""
	label       string
	agentUUID   string
	abilitySlot string
	abilityName string
	iconPath    string
	radiusCm    float64
	color       string
	losOccluded bool
}

func (sp *stratPlacement) isTwoPoint() bool {
	if sp == nil {
		return false
	}
	return sp.shape == tactical.ShapeWall || sp.shape == tactical.ShapeCone ||
		sp.kind == tactical.TokenWall || sp.kind == tactical.TokenCone
}

func (sp *stratPlacement) bannerText() string {
	if sp == nil {
		return ""
	}
	mode := "クリックで配置"
	if sp.isTwoPoint() {
		mode = "ドラッグで2点配置"
	}
	name := sp.abilityName
	if name == "" {
		name = sp.label
	}
	if name == "" {
		name = sp.kind
	}
	return fmt.Sprintf("配置中: %s（%s / Esc解除）", name, mode)
}

// stratAbilityBitmap resolves and caches a decoded ability icon bitmap for
// strat board palette buttons and placed tokens.
func (a *App) stratAbilityBitmap(agentUUID, slot, name, iconPath string) *ui.Bitmap {
	key := abilityArtKey(iconPath, agentUUID, slot, name)
	if key == "" {
		return nil
	}
	if a.abilityIcons == nil {
		a.abilityIcons = map[string]*ui.Bitmap{}
	}
	if a.abilityIconMisses == nil {
		a.abilityIconMisses = map[string]bool{}
	}
	a.ensureAbilityBitmap(a.abilityIcons, a.abilityIconMisses, key, iconPath, agentUUID, slot, name)
	return a.abilityIcons[key]
}

func (a *App) stratRoleBitmap(role string) *ui.Bitmap {
	if role == "" || a.meta == nil {
		return nil
	}
	if a.roleIcons == nil {
		a.roleIcons = map[string]*ui.Bitmap{}
	}
	if a.roleIconMisses == nil {
		a.roleIconMisses = map[string]bool{}
	}
	if bm, ok := a.roleIcons[role]; ok {
		return bm
	}
	if a.roleIconMisses[role] {
		return nil
	}
	for _, ag := range a.meta.AgentsByUuid {
		if strings.EqualFold(ag.Role, role) && ag.RoleIconPath != nil && strings.HasPrefix(*ag.RoleIconPath, "/assets/") {
			if bm := a.loadAssetBitmap(*ag.RoleIconPath); bm != nil {
				a.roleIcons[role] = bm
				return bm
			}
		}
	}
	a.roleIconMisses[role] = true
	return nil
}

// stratTokenGlyphKind resolves the symbol a token draws when it has no cached
// ability bitmap (quick utilities, old boards, or metadata-free test runs). The
// symbol always comes from the token's geometry, never from a tiny kanji label.
func stratTokenGlyphKind(tok tactical.BoardToken) string {
	switch tok.Kind {
	case tactical.TokenSmoke, tactical.TokenMolly, tactical.TokenFlash,
		tactical.TokenWall, tactical.TokenSpike:
		return tok.Kind
	case tactical.TokenCone:
		return "cone"
	}
	switch tok.Label {
	case "索":
		return "recon"
	case "罠":
		return "trap"
	}
	return "ability"
}

// drawStratGlyph paints one symbolic tactical glyph centred at (cx, cy) inside
// a square of extent size. It is shared by the palette buttons and the badges
// on the map so a shape means the same thing in both places.
func drawStratGlyph(pt *ui.Painter, cx, cy, size float32, kind string, col ui.Color) {
	if size < 8 {
		size = 8
	}
	r := size / 2
	switch kind {
	case tactical.TokenSmoke:
		// A cloud: three puffs over a flat base.
		fillCircle(pt, cx-r*0.42, cy+r*0.14, r*0.42, col.Alpha(0.92))
		fillCircle(pt, cx+r*0.42, cy+r*0.14, r*0.42, col.Alpha(0.92))
		fillCircle(pt, cx, cy-r*0.14, r*0.52, col.Alpha(0.92))
		pt.Fill(ui.Rect{X: cx - r*0.84, Y: cy + r*0.12, W: r * 1.68, H: r * 0.44}, col.Alpha(0.92), r*0.2)
	case tactical.TokenWall:
		// A brick wall.
		w, h := r*0.8, r*0.56
		rect := ui.Rect{X: cx - w, Y: cy - h, W: w * 2, H: h * 2}
		pt.Fill(rect, col.Alpha(0.22), 2)
		pt.Stroke(rect, col, 2, 1.7)
		pt.StrokePath((&ui.Path{}).MoveTo(cx-w, cy).LineTo(cx+w, cy), 1.5, col)
		pt.StrokePath((&ui.Path{}).MoveTo(cx-w*0.3, cy-h).LineTo(cx-w*0.3, cy), 1.3, col)
		pt.StrokePath((&ui.Path{}).MoveTo(cx+w*0.3, cy).LineTo(cx+w*0.3, cy+h), 1.3, col)
	case tactical.TokenMolly:
		// A flame.
		flame := (&ui.Path{}).
			MoveTo(cx, cy+r*0.92).
			CubeTo(cx-r*0.78, cy+r*0.72, cx-r*0.72, cy-r*0.06, cx-r*0.16, cy-r*0.8).
			CubeTo(cx-r*0.06, cy-r*0.36, cx+r*0.15, cy-r*0.26, cx+r*0.28, cy-r*0.94).
			CubeTo(cx+r*0.86, cy-r*0.36, cx+r*0.8, cy+r*0.46, cx, cy+r*0.92).
			Close()
		pt.FillPath(flame, col.Alpha(0.9))
		fillCircle(pt, cx, cy+r*0.34, r*0.26, ui.Hex(colorBGDeep).Alpha(0.55))
	case tactical.TokenFlash:
		// A four-point flash star.
		star := (&ui.Path{}).
			MoveTo(cx, cy-r).
			LineTo(cx+r*0.28, cy-r*0.28).
			LineTo(cx+r, cy).
			LineTo(cx+r*0.28, cy+r*0.28).
			LineTo(cx, cy+r).
			LineTo(cx-r*0.28, cy+r*0.28).
			LineTo(cx-r, cy).
			LineTo(cx-r*0.28, cy-r*0.28).
			Close()
		pt.FillPath(star, col.Alpha(0.95))
	case tactical.TokenSpike:
		drawSpikeGlyph(pt, cx, cy, r*0.92, col, ui.Hex(colorBGDeep))
	case "recon":
		eye := (&ui.Path{}).
			MoveTo(cx-r*0.95, cy).
			QuadTo(cx, cy-r*1.15, cx+r*0.95, cy).
			QuadTo(cx, cy+r*1.15, cx-r*0.95, cy).
			Close()
		pt.FillPath(eye, col.Alpha(0.2))
		pt.StrokePath(eye, 1.7, col)
		fillCircle(pt, cx, cy, r*0.32, col)
	case "trap":
		tri := (&ui.Path{}).
			MoveTo(cx, cy-r*0.9).
			LineTo(cx+r*0.9, cy+r*0.75).
			LineTo(cx-r*0.9, cy+r*0.75).
			Close()
		pt.FillPath(tri, col.Alpha(0.18))
		pt.StrokePath(tri, 1.7, col)
		fillCircle(pt, cx, cy+r*0.28, r*0.18, col)
	case "cone":
		wedge := (&ui.Path{}).
			MoveTo(cx-r*0.85, cy).
			LineTo(cx+r*0.9, cy-r*0.62).
			LineTo(cx+r*0.9, cy+r*0.62).
			Close()
		pt.FillPath(wedge, col.Alpha(0.35))
		pt.StrokePath(wedge, 1.6, col)
	default:
		// A compact diamond sparkle for generic abilities.
		diamond := (&ui.Path{}).
			MoveTo(cx, cy-r).
			LineTo(cx+r*0.72, cy).
			LineTo(cx, cy+r).
			LineTo(cx-r*0.72, cy).
			Close()
		pt.FillPath(diamond, col.Alpha(0.85))
		fillCircle(pt, cx, cy, r*0.22, ui.Hex(colorBGDeep).Alpha(0.55))
	}
}

// stratRosterAgents returns all cached agents sorted by role then display name,
// optionally filtered by roleFilter ("" for all).
func (a *App) stratRosterAgents(roleFilter string) []assets.AgentAsset {
	if a.meta == nil || len(a.meta.AgentsByUuid) == 0 {
		return nil
	}
	if a.stratRosterMeta == a.meta && a.stratRosterCache != nil {
		if cached, ok := a.stratRosterCache[roleFilter]; ok {
			return cached
		}
	} else {
		a.stratRosterMeta = a.meta
		a.stratRosterCache = map[string][]assets.AgentAsset{}
	}
	roleRank := map[string]int{
		"Duelist":    0,
		"Initiator":  1,
		"Controller": 2,
		"Sentinel":   3,
	}
	out := make([]assets.AgentAsset, 0, len(a.meta.AgentsByUuid))
	for _, ag := range a.meta.AgentsByUuid {
		if strings.TrimSpace(ag.DisplayName) == "" {
			continue
		}
		if roleFilter != "" && !strings.EqualFold(ag.Role, roleFilter) {
			continue
		}
		out = append(out, ag)
	}
	sort.Slice(out, func(i, j int) bool {
		ri, oki := roleRank[out[i].Role]
		if !oki {
			ri = 9
		}
		rj, okj := roleRank[out[j].Role]
		if !okj {
			rj = 9
		}
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(out[i].DisplayName) < strings.ToLower(out[j].DisplayName)
	})
	a.stratRosterCache[roleFilter] = out
	return out
}

// stratAgentAbilities returns an agent's abilities in canonical slot order
// (Ability1, Ability2, Grenade, Ultimate).
func stratAgentAbilities(ag assets.AgentAsset) []assets.AbilityAsset {
	order := []string{"Ability1", "Ability2", "Grenade", "Ultimate"}
	var out []assets.AbilityAsset
	used := map[string]bool{}
	for _, slot := range order {
		for k, ab := range ag.Abilities {
			if strings.EqualFold(ab.Slot, slot) || strings.EqualFold(k, slot) {
				if ab.Slot == "" {
					ab.Slot = slot
				}
				out = append(out, ab)
				used[k] = true
				break
			}
		}
	}
	// Include any non-standard ability slots deterministically.
	var extra []string
	for k := range ag.Abilities {
		if !used[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	for _, k := range extra {
		ab := ag.Abilities[k]
		if strings.EqualFold(ab.Slot, "Passive") {
			continue
		}
		out = append(out, ab)
	}
	return out
}

// stratAgentColorFor returns the colour an agent's new abilities should take:
// the colour of a token of that agent already on the board when there is one,
// otherwise the agent's own accent colour. This is what keeps an agent and its
// kit one colour without asking the user to repeat the choice for every skill.
func (a *App) stratAgentColorFor(p *replaySession, ag assets.AgentAsset) string {
	if p != nil && p.stratBoard != nil {
		for si := range p.stratBoard.Steps {
			for ti := range p.stratBoard.Steps[si].Tokens {
				tok := p.stratBoard.Steps[si].Tokens[ti]
				if tok.Kind != tactical.TokenAgent {
					continue
				}
				if tok.AgentID == ag.UUID ||
					(tok.AgentID == "" && strings.EqualFold(tok.Label, ag.DisplayName)) {
					if tok.Color != "" {
						return tok.Color
					}
				}
			}
		}
	}
	return tactical.AgentColor(ag.DisplayName)
}

// stratAbilityPlacement builds the placement for one agent ability, using the
// supplied colour (the agent's current colour) so the token and the agent token
// match.
func stratAbilityPlacement(ag assets.AgentAsset, ab assets.AbilityAsset, team, color string) stratPlacement {
	spec := tactical.ResolveAbilitySpec(ag.DisplayName, ab.Slot, ab.DisplayName)
	iconPath := ""
	if ab.IconPath != nil {
		iconPath = *ab.IconPath
	}
	if color == "" {
		color = tactical.AgentColor(ag.DisplayName)
	}
	return stratPlacement{
		kind:        spec.Kind,
		shape:       spec.Shape,
		team:        team,
		label:       spec.ShortBadge,
		agentUUID:   ag.UUID,
		abilitySlot: ab.Slot,
		abilityName: ab.DisplayName,
		iconPath:    iconPath,
		radiusCm:    spec.RadiusCm,
		color:       color,
		losOccluded: spec.LOSOccluded,
	}
}

// fitLabelText truncates s with an ellipsis until it fits maxWidth at the
// painter's font size, so a tile label never paints outside its tile.
func fitLabelText(s string, size, maxWidth float32) string {
	if maxWidth <= 0 || labelWidth(s, size) <= maxWidth {
		return s
	}
	runes := []rune(s)
	for len(runes) > 0 {
		runes = runes[:len(runes)-1]
		candidate := string(runes) + "…"
		if labelWidth(candidate, size) <= maxWidth {
			return candidate
		}
	}
	return "…"
}

// drawStratAbilityTile paints one large ability tile: the cached ability icon
// (or its symbolic glyph) over the ability's name, framed by the agent colour.
// The palette tray and the map agent menu use it so both surfaces match.
func drawStratAbilityTile(pt *ui.Painter, r ui.Rect, name, glyphKind, agentCol string, bm *ui.Bitmap, armed bool) {
	col := ui.Hex(agentCol)
	bg := ui.Hex(colorBGDeep)
	borderCol := col.Alpha(0.5)
	if armed {
		bg = col.Alpha(0.24)
		borderCol = col
	}
	pt.Fill(r, bg, 6)
	pt.Stroke(r, borderCol, 6, 1.4)
	if bm != nil {
		sz := min(r.W-12, r.H-fontSizeSmall-14)
		if sz < 20 {
			sz = 20
		}
		if sz > 40 {
			sz = 40
		}
		ir := ui.Rect{X: r.X + (r.W-sz)/2, Y: r.Y + 5, W: sz, H: sz}
		pt.Image(bm, ir, ui.Contain)
	} else {
		g := min(r.W-18, 30)
		drawStratGlyph(pt, r.X+r.W/2, r.Y+5+g/2, g, glyphKind, col)
	}
	label := fitLabelText(name, fontSizeSmall, r.W-8)
	pt.Text(r.X+(r.W-labelWidth(label, fontSizeSmall))/2,
		r.Y+r.H-fontSizeSmall-4, label, fontSizeSmall, ui.Hex(colorTextMuted))
}

// drawStratAbilityIconTile is the compact single-row form of the ability tile:
// the icon fills the tile without a name line (the accessible label and tooltip
// still carry the name), keeping large icons readable when height is scarce.
func drawStratAbilityIconTile(pt *ui.Painter, r ui.Rect, glyphKind, agentCol string, bm *ui.Bitmap, armed bool) {
	col := ui.Hex(agentCol)
	bg := ui.Hex(colorBGDeep)
	borderCol := col.Alpha(0.5)
	if armed {
		bg = col.Alpha(0.24)
		borderCol = col
	}
	pt.Fill(r, bg, 6)
	pt.Stroke(r, borderCol, 6, 1.4)
	if bm != nil {
		sz := min(r.W-12, r.H-12)
		if sz < 20 {
			sz = 20
		}
		if sz > 36 {
			sz = 36
		}
		ir := ui.Rect{X: r.X + (r.W-sz)/2, Y: r.Y + (r.H-sz)/2, W: sz, H: sz}
		pt.Image(bm, ir, ui.Contain)
	} else {
		g := min(r.W-14, r.H-14)
		drawStratGlyph(pt, r.X+r.W/2, r.Y+r.H/2, g, glyphKind, col)
	}
}

// stratPalettePanel renders the left-side Strat Board palette (agents, abilities,
// and quick utilities) in place of the replay Team HUD.
func (a *App) stratPalettePanel(c *ui.Context, p *replaySession) {
	if p == nil || p.stratBoard == nil {
		return
	}
	if p.stratPaletteCollapsed {
		rail := ui.Column(c).Width(28).FillHeight().
			Background(ui.Hex(colorBGPanel)).Radius(6).
			Border(1, ui.Hex(colorBorderDecorative)).
			Padding(4, 2).AlignItems(ui.Center)
		rail.Children(func() {
			if ui.Button(c.Key("strat-pal-expand"), "»").
				Width(22).Height(28).Padding(0, 0).
				Label("戦術パレットを開く").Tooltip("戦術パレットを開く").Clicked() {
				p.stratPaletteCollapsed = false
				c.Invalidate()
			}
		})
		return
	}

	_, h := c.Size()
	compact := h < 720
	panelW := float32(236)
	cols := 4
	tileSize := float32(48)
	teamH := float32(26)
	roleH := float32(28)
	panelGap := float32(6)
	panelPad := float32(8)
	if compact {
		teamH = 24
		roleH = 26
		panelGap = 4
		panelPad = 6
	}

	panel := ui.Column(c).Width(panelW).FillHeight().Gap(panelGap).Padding(panelPad).
		Background(ui.Hex(colorBGPanel)).Radius(6).
		Border(1, ui.Hex(colorBorderDecorative)).
		Role(ui.RoleRegion).Label("戦術パレット")

	panel.Children(func() {
		// 1. Header + ATK/DEF team toggle + collapse button.
		ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
			if p.stratTeam == "" {
				p.stratTeam = "attacker"
			}
			for _, team := range []struct {
				id, label string
				col       ui.Color
			}{
				{"attacker", "ATK", attackerColor},
				{"defender", "DEF", defenderColor},
			} {
				active := p.stratTeam == team.id
				btn := ui.Button(c.Key("strat-team-"+team.id), team.label).
					Grow(1).Height(teamH).Padding(0, 6).
					Label("配置チーム: " + team.label)
				if active {
					btn.Background(team.col.Alpha(0.24)).
						Border(1, team.col).
						TextColor(team.col)
				}
				if btn.Clicked() {
					p.stratTeam = team.id
					if p.stratArmed != nil && p.stratArmed.kind == tactical.TokenAgent {
						p.stratArmed.team = team.id
						if p.stratArmed.agentUUID == "" {
							p.stratArmed.color = tactical.DefaultTokenColor(tactical.TokenAgent, team.id)
						}
					}
					c.Invalidate()
				}
			}
			if ui.Button(c.Key("strat-pal-collapse"), "«").
				Width(24).Height(teamH).Padding(0, 0).
				Label("戦術パレットを折りたたむ").Tooltip("パレットを折りたたむ").Clicked() {
				p.stratPaletteCollapsed = true
				c.Invalidate()
			}
		})

		// 2. Role filter pills.
		ui.Row(c).FillWidth().Gap(3).AlignItems(ui.Center).Children(func() {
			for _, rf := range []struct {
				role, label, tip string
			}{
				{"", "全", "全エージェント"},
				{"Duelist", "D", "デュエリスト"},
				{"Initiator", "I", "イニシエーター"},
				{"Controller", "C", "コントローラー"},
				{"Sentinel", "S", "センチネル"},
			} {
				active := p.stratRoleFilter == rf.role
				rbm := a.stratRoleBitmap(rf.role)
				textLbl := rf.label
				if rbm != nil {
					textLbl = ""
				}
				btn := ui.Button(c.Key("strat-role-"+rf.label), textLbl).
					Grow(1).Height(roleH).Padding(0, 2).
					Tooltip(rf.tip).Label("ロール絞り込み: " + rf.tip)
				if active {
					btn.Background(ui.Hex(colorAccent).Alpha(0.22)).
						Border(1, ui.Hex(colorAccent)).
						TextColor(ui.Hex(colorAccentStrong))
				}
				if rbm != nil {
					btn.Draw(func(pt *ui.Painter, r ui.Rect) {
						bg := ui.Hex(colorBGCard)
						borderCol := ui.Hex(colorBorderDecorative)
						if active {
							bg = ui.Hex(colorAccent).Alpha(0.22)
							borderCol = ui.Hex(colorAccent)
						}
						pt.Fill(r, bg, 5)
						pt.Stroke(r, borderCol, 5, 1)
						sz := float32(16)
						ir := ui.Rect{X: r.X + (r.W-sz)/2, Y: r.Y + (r.H-sz)/2, W: sz, H: sz}
						pt.Image(rbm, ir, ui.Contain)
					})
				}
				if btn.Clicked() {
					p.stratRoleFilter = rf.role
					c.Invalidate()
				}
			}
		})

		compPtr := &p.stratBoard.AttackComp
		if p.stratTeam == "defender" {
			compPtr = &p.stratBoard.DefenseComp
		}
		ui.Column(c).FillWidth().Gap(3).Padding(4, 5).Radius(5).
			Background(ui.Hex(colorBGCard)).Border(1, ui.Hex(colorBorderDecorative)).Children(func() {
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Textf(c, "編成 (%d/5)", len(*compPtr)).FontSize(fontSizeMeta).Bold().
					TextColor(ui.Hex(colorTextMuted)).Grow(1)
				if p.stratSelectedAgent != "" {
					inComp := false
					for _, id := range *compPtr {
						if id == p.stratSelectedAgent {
							inComp = true
							break
						}
					}
					if inComp {
						if ui.Button(c.Key("strat-comp-rm"), "− 編成から外す").Height(22).Padding(0, 6).Clicked() {
							kept := make([]string, 0, len(*compPtr))
							for _, id := range *compPtr {
								if id != p.stratSelectedAgent {
									kept = append(kept, id)
								}
							}
							*compPtr = kept
							a.saveStratBoard(p)
							c.Invalidate()
						}
					} else if len(*compPtr) < 5 {
						if ui.Button(c.Key("strat-comp-add"), "＋ 編成に追加").Height(22).Padding(0, 6).Clicked() {
							*compPtr = append(*compPtr, p.stratSelectedAgent)
							a.saveStratBoard(p)
							c.Invalidate()
						}
					}
				}
			})
			if len(*compPtr) > 0 && a.meta != nil {
				ui.Row(c).FillWidth().Gap(3).AlignItems(ui.Center).Children(func() {
					for _, uuid := range *compPtr {
						ag, ok := a.meta.AgentsByUuid[uuid]
						if !ok {
							continue
						}
						bm := a.agentIcon(ag.UUID)
						sel := p.stratSelectedAgent == ag.UUID
						btn := ui.Button(c.Key("strat-comp-ag-"+ag.UUID), "").Width(38).Height(38).Padding(0, 0).
							Tooltip(ag.DisplayName + "（編成スロット）")
						compSP := stratPlacement{
							kind:      tactical.TokenAgent,
							shape:     tactical.ShapePoint,
							team:      p.stratTeam,
							label:     ag.DisplayName,
							agentUUID: ag.UUID,
							color:     a.stratAgentColorFor(p, ag),
						}
						a.wireStratPaletteTile(c, btn, p, compSP, func() {
							p.stratSelectedAgent = ag.UUID
						}, func(pt *ui.Painter, r ui.Rect) {
							pt.Fill(r, ui.Hex(colorBGDeep), 5)
							if bm != nil {
								inner := ui.Rect{X: r.X + 2, Y: r.Y + 2, W: r.W - 4, H: r.H - 4}
								pt.Clip(inner, 4, func() { pt.Image(bm, inner, ui.FillBox) })
							} else {
								initText := agentInitials(ag.DisplayName)
								pt.Text(r.X+(r.W-labelWidth(initText, 10))/2, r.Y+(r.H-10)/2, initText, 10, ui.Hex(colorText))
							}
							col := ui.Hex(colorBorderDecorative)
							if sel {
								col = ui.Hex(colorAccentStrong)
							}
							pt.Stroke(r, col, 5, 1.5)
						})
					}
				})
			}
		})

		// 3. Scrollable real agent portrait grid.
		agents := a.stratRosterAgents(p.stratRoleFilter)
		if len(agents) > 0 {
			scroll := ui.Scroll(c).Grow(1).FillWidth()
			scroll.TrackScroll(&p.stratPaletteScroll)
			scroll.Children(func() {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					for i := 0; i < len(agents); i += cols {
						end := i + cols
						if end > len(agents) {
							end = len(agents)
						}
						rowAgents := agents[i:end]
						ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
							for _, ag := range rowAgents {
								ag := ag
								selected := p.stratSelectedAgent == ag.UUID
								armedThis := p.stratArmed != nil &&
									p.stratArmed.kind == tactical.TokenAgent &&
									p.stratArmed.agentUUID == ag.UUID
								bm := a.agentIcon(ag.UUID)
								agentCol := a.stratAgentColorFor(p, ag)
								ring := ui.Hex(agentCol).Alpha(0.75)
								if selected || armedThis {
									ring = ui.Hex(colorAccentStrong)
								}
								tile := ui.Button(c.Key("strat-ag-"+ag.UUID), "").
									Width(tileSize).Height(tileSize).Padding(0, 0).
									Label("エージェントを選択: " + ag.DisplayName).
									Tooltip(ag.DisplayName + "（クリックまたはドラッグで配置）")
								agSP := stratPlacement{
									kind:      tactical.TokenAgent,
									shape:     tactical.ShapePoint,
									team:      p.stratTeam,
									label:     ag.DisplayName,
									agentUUID: ag.UUID,
									color:     agentCol,
								}
								a.wireStratPaletteTile(c, tile, p, agSP, func() {
									p.stratSelectedAgent = ag.UUID
								}, func(pt *ui.Painter, r ui.Rect) {
									bg := ui.Hex(colorBGCard)
									if armedThis {
										bg = ui.Hex(colorAccent).Alpha(0.28)
									} else if selected {
										bg = ui.Hex(colorBGHover)
									}
									pt.Fill(r, bg, 6)
									inner := ui.Rect{X: r.X + 2, Y: r.Y + 2, W: r.W - 4, H: r.H - 4}
									if bm != nil {
										pt.Clip(inner, 4, func() {
											pt.Image(bm, inner, ui.FillBox)
										})
									} else {
										initText := agentInitials(ag.DisplayName)
										pt.Text(r.X+(r.W-labelWidth(initText, 11))/2, r.Y+(r.H-11)/2,
											initText, 11, ui.Hex(colorText))
									}
									strokeW := float32(1)
									if armedThis || selected {
										strokeW = 2
									}
									pt.Stroke(r, ring, 6, strokeW)
								})
							}
						})
					}
				})
			})
		} else {
			// Offline / synthetic fallback when valorant-api agent metadata is not cached yet.
			ui.Row(c).FillWidth().Gap(4).Children(func() {
				for _, team := range []struct{ id, label string }{
					{"attacker", "＋ ATK"},
					{"defender", "＋ DEF"},
				} {
					btn := ui.Button(c.Key("strat-fallback-"+team.id), team.label).
						Grow(1).Height(30).Padding(0, 6)
					if btn.Clicked() {
						a.armStratPlacement(p, &stratPlacement{
							kind:  tactical.TokenAgent,
							shape: tactical.ShapePoint,
							team:  team.id,
							label: team.label[len("＋ "):],
							color: tactical.DefaultTokenColor(tactical.TokenAgent, team.id),
						})
						c.Invalidate()
					}
				}
			})
		}

		// 4. Selected agent's ability tray: two columns of large, labelled icon
		// tiles. The agent's accent colour frames the tray and every tile, so
		// the kit and its owner read as one thing.
		if p.stratSelectedAgent != "" && a.meta != nil {
			if ag, ok := a.meta.AgentsByUuid[p.stratSelectedAgent]; ok {
				abilities := stratAgentAbilities(ag)
				agentCol := a.stratAgentColorFor(p, ag)
				perRow := 2
				trayTileH := float32(64)
				trayPad := float32(8)
				trayRowGap := float32(4)
				if compact {
					// A short window keeps every section on screen by using one
					// row of icon-only tiles instead of two labelled rows.
					perRow = 4
					trayTileH = 48
					trayPad = 6
					trayRowGap = 3
				}
				tray := ui.Column(c).FillWidth().Gap(trayRowGap).Padding(trayPad).
					Background(ui.Hex(colorBGCard)).Radius(6).
					Border(1, ui.Hex(agentCol).Alpha(0.55))
				tray.Children(func() {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Width(4).Height(18).Radius(2).Background(ui.Hex(agentCol))
						ui.Text(c, ag.DisplayName).FontSize(fontSizeSmall).Bold().
							TextColor(ui.Hex(colorText)).Grow(1)
						arm := ui.Button(c.Key("strat-arm-agent"), "配置").
							Height(22).Padding(0, 8).
							Label("エージェントを配置: " + ag.DisplayName).
							Tooltip(ag.DisplayName + " をマップに配置")
						if arm.Clicked() {
							p.placeStratTokenAtCenter(stratPlacement{
								kind:      tactical.TokenAgent,
								shape:     tactical.ShapePoint,
								team:      p.stratTeam,
								label:     ag.DisplayName,
								agentUUID: ag.UUID,
								color:     agentCol,
							})
							a.saveStratBoard(p)
							c.Invalidate()
						}
					})
					for start := 0; start < len(abilities); start += perRow {
						end := start + perRow
						if end > len(abilities) {
							end = len(abilities)
						}
						ui.Row(c).FillWidth().Gap(4).Children(func() {
							for _, ab := range abilities[start:end] {
								ab := ab
								spec := tactical.ResolveAbilitySpec(ag.DisplayName, ab.Slot, ab.DisplayName)
								iconPath := ""
								if ab.IconPath != nil {
									iconPath = *ab.IconPath
								}
								bm := a.stratAbilityBitmap(ag.UUID, ab.Slot, ab.DisplayName, iconPath)
								armedAb := p.stratArmed != nil &&
									p.stratArmed.agentUUID == ag.UUID &&
									p.stratArmed.abilitySlot == ab.Slot &&
									p.stratArmed.kind != tactical.TokenAgent
								tip := ab.DisplayName
								if spec.Shape == tactical.ShapeWall || spec.Shape == tactical.ShapeCone {
									tip += "（マップ上をドラッグして2点配置）"
								} else {
									tip += "（マップをクリックして配置）"
								}
								btn := ui.Button(c.Key("strat-ab-"+ag.UUID+"-"+ab.Slot), "").
									Grow(1).Height(trayTileH).Padding(0, 0).
									Label(ag.DisplayName + " " + ab.DisplayName).
									Tooltip(tip)
								abSP := stratAbilityPlacement(ag, ab, p.stratTeam, agentCol)
								a.wireStratPaletteTile(c, btn, p, abSP, nil, func(pt *ui.Painter, r ui.Rect) {
									glyph := stratTokenGlyphKind(tactical.BoardToken{
										Kind: spec.Kind, Shape: spec.Shape, Label: spec.ShortBadge,
									})
									if compact {
										drawStratAbilityIconTile(pt, r, glyph, agentCol, bm, armedAb)
									} else {
										drawStratAbilityTile(pt, r, ab.DisplayName, glyph, agentCol, bm, armedAb)
									}
								})
							}
							for i := end - start; i < perRow; i++ {
								ui.Box(c).Grow(1)
							}
						})
					}
				})
			}
		}

		// 5. Quick universal utilities: a glyph plus its readable name, never
		// an unlabeled symbol or a tiny kanji badge.
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Text(c, "クイックユーティリティ").FontSize(fontSizeMeta).Bold().TextColor(ui.Hex(colorTextMuted))
			utilW := float32(68)
			utilH := float32(52)
			utilIcon := float32(22)
			utilIconY := float32(17)
			if compact {
				utilH = 46
				utilIcon = 18
				utilIconY = 15
			}
			ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
				for _, util := range []struct {
					key, label, name, kind, shape, col, tip string
					radiusCm                                float64
				}{
					{"u-smoke", "煙", "スモーク", tactical.TokenSmoke, tactical.ShapeCircle, "#94a3b8", "汎用スモーク (4.5m・クリック配置)", tactical.DefaultSmokeRadiusCm},
					{"u-wall", "壁", "ウォール", tactical.TokenWall, tactical.ShapeWall, "#22c55e", "汎用ウォール (2点ドラッグ配置)", 0},
					{"u-molly", "炎", "モロトフ", tactical.TokenMolly, tactical.ShapeCircle, "#f97316", "汎用モロトフ (4.0m・クリック配置)", tactical.DefaultMollyRadiusCm},
					{"u-flash", "閃", "フラッシュ", tactical.TokenFlash, tactical.ShapeCone, "#fde047", "フラッシュ方向 (2点ドラッグ配置)", 0},
					{"u-spike", "SP", "スパイク", tactical.TokenSpike, tactical.ShapePoint, "#ef4444", "スパイク設置位置 (クリック配置)", 0},
				} {
					util := util
					armed := p.stratArmed != nil && p.stratArmed.agentUUID == "" && p.stratArmed.kind == util.kind
					btn := ui.Button(c.Key("strat-"+util.key), "").
						Width(utilW).Height(utilH).Padding(0, 0).
						Label("ユーティリティを配置: " + util.name).
						Tooltip(util.tip)
					uSP := stratPlacement{
						kind:        util.kind,
						shape:       util.shape,
						label:       util.label,
						abilityName: util.name,
						radiusCm:    util.radiusCm,
						color:       util.col,
					}
					a.wireStratPaletteTile(c, btn, p, uSP, nil, func(pt *ui.Painter, r ui.Rect) {
						bg := ui.Hex(colorBGCard)
						borderCol := ui.Hex(colorBorderDecorative)
						if armed {
							bg = ui.Hex(util.col).Alpha(0.24)
							borderCol = ui.Hex(util.col)
						}
						pt.Fill(r, bg, 6)
						pt.Stroke(r, borderCol, 6, 1.2)
						drawStratGlyph(pt, r.X+r.W/2, r.Y+utilIconY, utilIcon, util.kind, ui.Hex(util.col))
						name := fitLabelText(util.name, fontSizeSmall, r.W-4)
						pt.Text(r.X+(r.W-labelWidth(name, fontSizeSmall))/2,
							r.Y+r.H-fontSizeSmall-4, name, fontSizeSmall, ui.Hex(colorText))
					})
				}
			})
		})
	})
}

func (a *App) wireStratPaletteTile(c *ui.Context, el ui.Element, p *replaySession, sp stratPlacement, onSelect func(), drawFn func(*ui.Painter, ui.Rect)) {
	var tileRect ui.Rect
	el.Draw(func(pt *ui.Painter, r ui.Rect) {
		tileRect = r
		drawFn(pt, r)
	})
	el.HandleInput(func(ev ui.InputEvent) bool {
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button != 0 {
				return false
			}
			spCopy := sp
			p.stratDragItem = &spCopy
			p.stratDragStartWin = [2]float32{tileRect.X + ev.X, tileRect.Y + ev.Y}
			p.stratDragActive = false
			p.stratDragOverMap = false
			p.stratDragHandled = false
			return true
		case ui.InputPointerMove:
			if p.stratDragItem == nil {
				return false
			}
			wx, wy := tileRect.X+ev.X, tileRect.Y+ev.Y
			if !p.stratDragActive {
				if math.Hypot(float64(wx-p.stratDragStartWin[0]), float64(wy-p.stratDragStartWin[1])) >= 5 {
					p.stratDragActive = true
				}
			}
			if p.stratDragActive {
				mb := p.mapBounds
				if mb.W > 1 && mb.H > 1 && wx >= mb.X && wx <= mb.X+mb.W && wy >= mb.Y && wy <= mb.Y+mb.H {
					if world, ok := p.canvasToWorldAt(wx-mb.X, wy-mb.Y); ok {
						p.stratDragOverMap = true
						p.stratDragWorld = world
					} else {
						p.stratDragOverMap = false
					}
				} else {
					p.stratDragOverMap = false
				}
			}
			return true
		case ui.InputPointerUp:
			if p.stratDragItem == nil {
				return false
			}
			item := *p.stratDragItem
			wasDrag := p.stratDragActive
			overMap := p.stratDragOverMap
			world := p.stratDragWorld
			p.stratDragItem = nil
			p.stratDragActive = false
			p.stratDragOverMap = false
			p.stratDragHandled = true
			if ev.Canceled {
				return true
			}
			if onSelect != nil {
				onSelect()
			}
			if wasDrag {
				if overMap {
					p.placeStratTokenAtWorld(item, world[0], world[1])
					a.saveStratBoard(p)
				}
			} else {
				p.placeStratTokenAtCenter(item)
				a.saveStratBoard(p)
			}
			return true
		}
		return false
	})
	if el.Clicked() {
		if p.stratDragHandled {
			p.stratDragHandled = false
			return
		}
		if onSelect != nil {
			onSelect()
		}
		p.placeStratTokenAtCenter(sp)
		a.saveStratBoard(p)
		c.Invalidate()
	}
}

// armStratPlacement activates click/drag placement mode on the map canvas and
// switches away from drawing tools back to pan/placement so clicks place tokens.
func (a *App) armStratPlacement(p *replaySession, sp *stratPlacement) {
	if p == nil {
		return
	}
	p.stratArmed = sp
	p.stratPlacing = false
	p.selectedTokenID = ""
	if p.tool != toolPan {
		p.tool = toolPan
		p.cancelGesture()
	}
}

// setSelectedStratTokenColor recolours the selected tokens. When an agent token
// is recoloured, that agent's abilities on every step follow it, so the agent
// and its kit stay one colour without the user repeating the pick.
func (a *App) setSelectedStratTokenColor(p *replaySession, color string) bool {
	if p == nil || p.stratBoard == nil {
		return false
	}
	color, ok := tactical.NormalizeHexColor(color)
	if !ok {
		return false
	}
	step := p.currentStratStep()
	if step == nil {
		return false
	}
	ids := p.selectedStratTokenIDs()
	if len(ids) == 0 {
		return false
	}
	snap := p.snapshot()
	changed := false
	for _, id := range ids {
		tok := step.FindToken(id)
		if tok == nil {
			continue
		}
		if tok.Kind == tactical.TokenAgent && tok.AgentID != "" {
			for si := range p.stratBoard.Steps {
				stepTokens := p.stratBoard.Steps[si].Tokens
				for ti := range stepTokens {
					if stepTokens[ti].AgentID != tok.AgentID {
						continue
					}
					if stepTokens[ti].Color != color {
						stepTokens[ti].Color = color
						changed = true
					}
				}
			}
			continue
		}
		if tok.Color != color {
			tok.Color = color
			changed = true
		}
	}
	if !changed {
		return false
	}
	p.pushUndoWith(snap)
	p.pendingSave = true
	a.saveStratBoard(p)
	return true
}

// stratBoardTopBar renders the dedicated Strat Board header without replay-only
// chrome (no import badge, no player modal, no video export, no analytics drawer).
func (a *App) stratBoardTopBar(c *ui.Context, p *replaySession, ladder labelLadder) {
	b := p.stratBoard
	t := a.theme
	ui.Row(c).FillWidth().Wrap().Gap(spaceS).AlignItems(ui.Center).
		Role(ui.RoleToolbar).Label("戦術ボード操作").Children(func() {
		// Left group: Back + 戦術 badge + Title/Map + clickable Side badge.
		topBarGroup(c, func() {
			if topBarIconButton(c, "back", uiIconBack, "ライブラリに戻る",
				"ライブラリに戻る（Esc）").KeyShortcuts(0, ui.KeyEscape).Clicked() {
				a.pendingClose = true
				c.Invalidate()
			}
			// Clean 戦術 accent badge (replaces replay インポート badge).
			ui.Box(c).Height(22).Padding(0, 8).Radius(4).
				Background(ui.Hex(colorAccent).Alpha(0.20)).
				Border(1, ui.Hex(colorAccent).Alpha(0.5)).
				AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Text(c, "戦術").FontSize(fontSizeMeta).Bold().TextColor(ui.Hex(colorAccentStrong))
			})
			ui.Column(c).Gap(0).Children(func() {
				title := b.Title
				if title == "" {
					title = b.MapName
				}
				ui.Text(c, title).FontSize(fontSizeTitle).Bold().TextColor(t.Text).
					SingleLine().Ellipsis("…").MaxWidth(titleMaxWidth(ladder))
				if b.MapName != "" {
					ui.Text(c, b.MapName).FontSize(fontSizeMeta).TextColor(t.TextMuted)
				}
			})
			// Clickable ATK / DEF / 両側 side tag.
			sideLabel, sideCol := "両側", ui.Hex(colorTextMuted)
			switch b.Side {
			case tactical.SideAttack:
				sideLabel, sideCol = "ATK", attackerColor
			case tactical.SideDefense:
				sideLabel, sideCol = "DEF", defenderColor
			}
			sideBtn := ui.Button(c.Key("strat-side-cycle"), sideLabel).
				Height(24).Padding(0, 8).Radius(4).
				Background(sideCol.Alpha(0.18)).Border(1, sideCol.Alpha(0.6)).
				TextColor(sideCol).Tooltip("ボードの想定サイドを切替（ATK / DEF / 両側）")
			if sideBtn.Clicked() {
				switch b.Side {
				case tactical.SideAttack:
					b.Side = tactical.SideDefense
				case tactical.SideDefense:
					b.Side = tactical.SideBoth
				default:
					b.Side = tactical.SideAttack
				}
				a.saveStratBoard(p)
				c.Invalidate()
			}
		})

		ui.Spacer(c)

		// Middle group: 1-click 180° flip + 90° rotate + Callout toggle.
		ui.Row(c).Height(topBarControlHeight).PaddingX(topBarControlGap).
			Gap(topBarControlGap).Radius(topBarControlRadius).
			Background(ui.Hex(colorBGCard)).AlignItems(ui.Center).Children(func() {
			if topBarTextPill(c, "strat-flip-180", "180°反転",
				"マップを 180° 回転（攻守の視点を反転）", false).Clicked() {
				p.rotateMap(2)
				c.Invalidate()
			}
			a.rotateControl(c, p)
			calloutsOn := a.settings.layers.showCallouts
			if topBarTextPill(c, "strat-callouts", "コールアウト",
				"マップのコールアウト表示を切替 (C)", calloutsOn).Clicked() {
				a.settings.layers.showCallouts = !calloutsOn
				a.applyDisplayPrefs(p)
				a.saveNativeState()
				c.Invalidate()
			}
			themeLabel := "地図: 標準"
			switch b.MapTheme {
			case "dim":
				themeLabel = "地図: 暗め"
			case "dark":
				themeLabel = "地図: 極暗"
			}
			if topBarTextPill(c, "strat-map-theme", themeLabel,
				"ミニマップの暗さを切替（スキルを見やすく調整）", b.MapTheme != "").Clicked() {
				switch b.MapTheme {
				case "":
					b.MapTheme = "dim"
				case "dim":
					b.MapTheme = "dark"
				default:
					b.MapTheme = ""
				}
				a.saveStratBoard(p)
				c.Invalidate()
			}
		})

		ui.Spacer(c)

		// Right group: Board switcher + Share + PNG Save + Help + Settings.
		topBarGroup(c, func() {
			if topBarTextPill(c, "strat-boards-open", "ボード一覧",
				"戦術ボードの作成・切替", false).Clicked() {
				a.openStratPicker(c)
			}
			a.shareControl(c, p)
			if topBarTextPill(c, "strat-export-json", "JSON保存",
				"現在の戦術ボードを JSON として書き出し", false).Clicked() {
				a.exportStratBoardJSON(p)
				c.Invalidate()
			}
			if topBarTextPill(c, "strat-export-png", "PNG保存",
				"現在の戦術ボードを PNG 画像として保存", false).Clicked() {
				a.exportStratBoardPNG(p)
				c.Invalidate()
			}
			if topBarIconButton(c, "help-open", uiIconHelp, "ショートカット一覧を開く",
				"キーボードショートカット (? キー)").Clicked() {
				a.toggleHelp(c)
			}
			if topBarIconButton(c, "settings-open", uiIconSettings, "表示設定を開く",
				"表示設定 (レイヤー・アイコンサイズ)").Clicked() {
				a.toggleSettings(c)
			}
		})
	})
}

// exportStratBoardPNG renders the current Strat Board map canvas (map, callouts,
// tokens, and tactical drawings) to a crisp 1024×1024 PNG in <DataDir>/exports/.
func (a *App) exportStratBoardPNG(p *replaySession) {
	if p == nil || p.stratBoard == nil {
		return
	}
	exportsDir := filepath.Join(a.paths.DataDir, "exports")
	if err := os.MkdirAll(exportsDir, 0o755); err != nil {
		a.notifyError("PNG 保存に失敗しました", err.Error())
		return
	}
	step := p.currentStratStep()
	stepSlug := fmt.Sprintf("step%d", p.stratStepIdx+1)
	if step != nil && strings.TrimSpace(step.Name) != "" {
		stepSlug = sanitizeFilenamePart(step.Name)
	}
	titleSlug := sanitizeFilenamePart(p.stratBoard.Title)
	if titleSlug == "" {
		titleSlug = "stratboard"
	}
	filename := fmt.Sprintf("strat-%s-%s-%s.png", titleSlug, stepSlug, time.Now().Format("20060102-150405"))
	outPath := filepath.Join(exportsDir, filename)
	if a.interactive && a.saveDialog != nil {
		dest, derr := a.saveDialog(mygo.SaveDialogOptions{
			Parent:      a.win,
			Title:       "戦術ボードを PNG 保存",
			DefaultPath: outPath,
			Filters:     []mygo.FileFilter{{Name: "PNG 画像", Extensions: []string{"png"}}},
		})
		if derr != nil || strings.TrimSpace(dest) == "" {
			return
		}
		outPath = dest
	}

	// Render the map canvas cleanly at 1024×1024 without disturbing live pan/zoom.
	snap := *p
	snap.zoom = 1
	snap.panX = 0
	snap.panY = 0
	snap.selectedTokenID = ""
	snap.stratPlacing = false
	tt := ui.NewTester(func(c *ui.Context) {
		box := ui.Box(c).Fill()
		box.Draw(func(pt *ui.Painter, r ui.Rect) {
			a.drawMapFrame(&snap, pt, r)
			header := p.stratBoard.Title
			if step != nil && step.Name != "" {
				header += " — " + step.Name
			}
			pt.Fill(ui.Rect{X: 0, Y: 0, W: r.W, H: 36}, ui.Hex(colorBGDeep).Alpha(0.78), 0)
			pt.Text(14, 10, header, 15, ui.Hex(colorText))
			if step != nil && strings.TrimSpace(step.Notes) != "" {
				pt.Fill(ui.Rect{X: 0, Y: r.H - 34, W: r.W, H: 34}, ui.Hex(colorBGDeep).Alpha(0.78), 0)
				pt.Text(14, r.H-24, strings.TrimSpace(step.Notes), 13, ui.Hex(colorTextMuted))
			}
		})
	}, 1024, 1024)
	tt.Frame()
	img := tt.Image()
	f, err := os.Create(outPath)
	if err != nil {
		a.notifyError("PNG 保存に失敗しました", err.Error())
		return
	}
	encErr := png.Encode(f, img)
	closeErr := f.Close()
	if encErr != nil {
		a.notifyError("PNG 保存に失敗しました", encErr.Error())
		return
	}
	if closeErr != nil {
		a.notifyError("PNG 保存に失敗しました", closeErr.Error())
		return
	}
	p.stratLastPNGPath = outPath
	a.notifyInfo("戦術ボードを PNG 保存しました", outPath)
}

func sanitizeFilenamePart(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '/' || r == '\\':
			b.WriteByte('_')
		}
		if b.Len() >= 40 {
			break
		}
	}
	return strings.Trim(b.String(), "_-")
}
