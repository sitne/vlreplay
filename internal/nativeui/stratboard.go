package nativeui

// Standalone Tactical Strat Board (戦術ボード).
//
// Runs on top of the same replaySession map canvas, left vertical tool rail
// (straight/freehand/ruler/eraser/palettes/presets/zoom/rotate/reset), and
// viewport math — without requiring any replay file. Boards are stored as JSON
// via internal/tactical.BoardStore under <DataDir>/stratboards/.

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/tactical"
)

// stratPickerState holds the transient state of the "戦術ボード" modal.
type stratPickerState struct {
	open     bool
	title    string
	mapKey   string
	side     string
	boards   []tactical.StratBoardSummary
	err      string
	scroll   ui.ScrollState
	deleteID string
}

func (a *App) stratBoardStore() *tactical.BoardStore {
	if a.boards == nil {
		a.boards = tactical.NewBoardStore(a.paths.DataDir)
	}
	return a.boards
}

func (a *App) openStratPicker(c *ui.Context) {
	a.stratPicker.open = true
	a.stratPicker.err = ""
	a.stratPicker.deleteID = ""
	if a.stratPicker.side == "" {
		a.stratPicker.side = tactical.SideAttack
	}
	maps := a.availableMaps()
	if a.stratPicker.mapKey == "" && len(maps) > 0 {
		a.stratPicker.mapKey = maps[0].key
	}
	a.refreshStratBoards()
	if c != nil {
		c.Invalidate()
	}
}

func (a *App) refreshStratBoards() {
	list, err := a.stratBoardStore().List()
	if err != nil {
		a.stratPicker.err = err.Error()
		return
	}
	a.stratPicker.boards = list
}

// CreateAndOpenStratBoard creates a new tactical strat board, persists it, and
// opens it immediately on the board screen.
func (a *App) CreateAndOpenStratBoard(title, mapKey, side string) (*tactical.StratBoard, error) {
	mapName := mapKey
	for _, m := range a.availableMaps() {
		if m.key == mapKey || strings.EqualFold(m.name, mapKey) {
			mapKey = m.key
			mapName = m.name
			break
		}
	}
	board := tactical.NewStratBoard(title, mapKey, mapName, side)
	if err := a.stratBoardStore().Save(board); err != nil {
		return nil, err
	}
	a.OpenStratBoard(board)
	return board, nil
}

// OpenStratBoard opens an existing StratBoard in the replay canvas without any
// replay bundle, reusing the left tool rail, palettes, presets, and camera.
func (a *App) OpenStratBoard(board *tactical.StratBoard) {
	if board == nil {
		return
	}
	tactical.NormalizeBoard(board)
	m := a.resolveMap(board.MapKey, board.MapName)
	if m == nil {
		// Synthetic fallback map asset so drawing, ruler, and token placement
		// still work cleanly even when valorant-api metadata is not cached yet.
		m = &assets.MapAsset{
			DisplayName:  board.MapName,
			MapURL:       board.MapKey,
			XMultiplier:  8e-5,
			YMultiplier:  -8e-5,
			XScalarToAdd: 0.5,
			YScalarToAdd: 0.5,
		}
	}
	rot := canonicalRotation(m)
	defaultTeam := "attacker"
	if board.Side == tactical.SideDefense {
		defaultTeam = "defender"
	}
	firstAgent := ""
	if agents := a.stratRosterAgents(""); len(agents) > 0 {
		firstAgent = agents[0].UUID
	}
	p := &replaySession{
		id:                 board.ID,
		source:             library.SourceImported,
		title:              board.Title,
		mapName:            board.MapName,
		mapAsset:           m,
		bitmap:             a.loadMinimap(m),
		canonicalRotation:  rot,
		rotation:           rot,
		zoom:               1,
		zoomTarget:         1,
		stratBoard:         board,
		stratStepIdx:       0,
		stratTeam:          defaultTeam,
		stratSelectedAgent: firstAgent,
		hoverSlot:          focusNone,
		focusedSlot:        focusNone,
		pendingFocus:       focusNone,
		scrubHoverFrac:     -1,
	}
	p.tool = a.settings.tool
	p.drawColor = a.settings.drawColor
	if p.drawColor == "" {
		p.drawColor = defaultDrawColor
	}
	p.drawRound = 0
	p.annotations = cloneAnnotations(board.Steps[0].Annotations)
	// The share loop diffs a commit against the round's previously committed
	// marks; a strat board keeps that baseline in the session map even though it
	// persists the board itself.
	p.sess.Drawings = map[string]session.RoundDrawing{
		p.shareRoundKey(): {Annotations: cloneAnnotations(p.annotations)},
	}
	a.attachShare(p)
	a.applyDisplayPrefs(p)

	a.rep = p
	a.screen = screenReplay
	a.stratPicker.open = false
	a.errMsg = ""
	a.announce("戦術ボードを開きました: " + board.Title)
	a.publishShare(p)
}

func (p *replaySession) currentStratStep() *tactical.StratStep {
	if p == nil || p.stratBoard == nil || len(p.stratBoard.Steps) == 0 {
		return nil
	}
	if p.stratStepIdx < 0 || p.stratStepIdx >= len(p.stratBoard.Steps) {
		p.stratStepIdx = 0
	}
	return &p.stratBoard.Steps[p.stratStepIdx]
}

func (p *replaySession) syncStratAnnotations() {
	if step := p.currentStratStep(); step != nil {
		step.Annotations = p.cloneAnnotations()
	}
}

func (a *App) saveStratBoard(p *replaySession) {
	if p == nil || p.stratBoard == nil {
		return
	}
	p.syncStratAnnotations()
	// A shared room follows the board whether or not the save succeeds: the
	// spectator shows what the host is looking at, not what is on disk.
	a.publishShare(p)
	if err := a.stratBoardStore().Save(p.stratBoard); err != nil {
		p.saveErr = "戦術ボードの保存に失敗しました: " + err.Error()
		a.enqueueToast(toastError, "", "戦術ボードの保存に失敗しました", err.Error(), false)
		return
	}
	p.saveErr = ""
}

func (a *App) selectStratStep(p *replaySession, idx int) {
	if p == nil || p.stratBoard == nil || idx < 0 || idx >= len(p.stratBoard.Steps) || idx == p.stratStepIdx {
		return
	}
	p.syncStratAnnotations()
	p.stratStepIdx = idx
	p.stratStepEditing = false
	p.cancelGesture()
	p.clearSelection()
	p.selectedTokenID = ""
	p.draggingTokenID = ""
	p.stratPlacing = false
	p.undo = nil
	p.redo = nil
	p.annotations = cloneAnnotations(p.stratBoard.Steps[idx].Annotations)
	if p.sess.Drawings == nil {
		p.sess.Drawings = map[string]session.RoundDrawing{}
	}
	p.sess.Drawings[p.shareRoundKey()] = session.RoundDrawing{Annotations: cloneAnnotations(p.annotations)}
	a.saveStratBoard(p)
}

// beginStratPlacement handles a left-click on the map canvas when a strat
// placement tool is armed. Single-point tokens commit immediately at the click
// point; 2-point walls and directional cones start an interactive drag preview.
func (p *replaySession) beginStratPlacement(localX, localY float32) bool {
	if p == nil || p.stratBoard == nil || p.stratArmed == nil {
		return false
	}
	world, ok := p.canvasToWorldAt(localX, localY)
	if !ok {
		return false
	}
	sp := p.stratArmed
	if sp.isTwoPoint() {
		p.stratPlacing = true
		p.stratPlaceStart = world
		p.stratPlaceEnd = world
		return true
	}
	step := p.currentStratStep()
	if step == nil {
		return false
	}
	tok := step.AddToken(tactical.BoardToken{
		Kind:        sp.kind,
		Shape:       sp.shape,
		Team:        sp.team,
		Label:       sp.label,
		AgentID:     sp.agentUUID,
		AbilitySlot: sp.abilitySlot,
		AbilityName: sp.abilityName,
		X:           world[0],
		Y:           world[1],
		RadiusCm:    sp.radiusCm,
		Color:       sp.color,
	})
	p.selectedTokenID = tok.ID
	p.pendingSave = true
	return true
}

func (p *replaySession) moveStratPlacement(localX, localY float32) bool {
	if !p.stratPlacing {
		return false
	}
	world, ok := p.canvasToWorldAt(localX, localY)
	if !ok {
		return false
	}
	p.stratPlaceEnd = world
	return true
}

func (p *replaySession) endStratPlacement(canceled bool) bool {
	if !p.stratPlacing {
		return false
	}
	p.stratPlacing = false
	if canceled || p.stratArmed == nil {
		return true
	}
	step := p.currentStratStep()
	if step == nil {
		return true
	}
	sp := p.stratArmed
	sx, sy := p.stratPlaceStart[0], p.stratPlaceStart[1]
	ex, ey := p.stratPlaceEnd[0], p.stratPlaceEnd[1]
	// If the user simply clicked without dragging, give the wall/cone a clean
	// default length (12m) so it is immediately visible and draggable.
	if math.Hypot(ex-sx, ey-sy) < 120 {
		ex = sx + 1200
		ey = sy
	}
	tok := step.AddToken(tactical.BoardToken{
		Kind:        sp.kind,
		Shape:       sp.shape,
		Team:        sp.team,
		Label:       sp.label,
		AgentID:     sp.agentUUID,
		AbilitySlot: sp.abilitySlot,
		AbilityName: sp.abilityName,
		X:           sx,
		Y:           sy,
		EndX:        ex,
		EndY:        ey,
		RadiusCm:    sp.radiusCm,
		Color:       sp.color,
	})
	p.selectedTokenID = tok.ID
	p.pendingSave = true
	return true
}

func (p *replaySession) hitTestStratTokenAt(localX, localY float32) int {
	step := p.currentStratStep()
	if step == nil || p.mapAsset == nil || len(step.Tokens) == 0 {
		return -1
	}
	vp := p.viewport()
	if vp.size <= 0 {
		return -1
	}
	absX := float64(p.mapBounds.X + localX)
	absY := float64(p.mapBounds.Y + localY)
	return tactical.HitTestTokens(step.Tokens, func(wx, wy float64) (float64, float64) {
		return vp.worldToCanvas(p.mapAsset, p.rotation, wx, wy)
	}, absX, absY, tactical.DefaultTokenHitDIP)
}

func (p *replaySession) deleteSelectedStratToken() bool {
	if p == nil || p.selectedTokenID == "" {
		return false
	}
	step := p.currentStratStep()
	if step == nil || !step.DeleteToken(p.selectedTokenID) {
		return false
	}
	p.selectedTokenID = ""
	p.draggingTokenID = ""
	p.pendingSave = true
	return true
}

// drawStratTokens paints all movable tactical board tokens (real agent
// portraits, real-scale smoke/molly/recon circles, 2-point walls, directional
// flash/recon cones, spike) plus any active 2-point placement ghost.
func (a *App) drawStratTokens(p *replaySession, pt *ui.Painter, vp mapViewport) {
	step := p.currentStratStep()
	if step == nil || p.mapAsset == nil {
		return
	}
	// Draw area utilities (circles, walls, cones) first so agent portraits
	// always remain crisp and readable on top.
	for _, tok := range step.Tokens {
		if tok.Kind == tactical.TokenAgent || tok.Kind == tactical.TokenSpike {
			continue
		}
		a.drawOneStratToken(p, pt, vp, tok, tok.ID == p.selectedTokenID, false)
	}
	for _, tok := range step.Tokens {
		if tok.Kind != tactical.TokenAgent && tok.Kind != tactical.TokenSpike {
			continue
		}
		a.drawOneStratToken(p, pt, vp, tok, tok.ID == p.selectedTokenID, false)
	}

	// Live 2-point placement ghost while dragging a wall or cone.
	if p.stratPlacing && p.stratArmed != nil {
		sp := p.stratArmed
		ghost := tactical.BoardToken{
			Kind:        sp.kind,
			Shape:       sp.shape,
			Team:        sp.team,
			Label:       sp.label,
			AgentID:     sp.agentUUID,
			AbilitySlot: sp.abilitySlot,
			AbilityName: sp.abilityName,
			X:           p.stratPlaceStart[0],
			Y:           p.stratPlaceStart[1],
			EndX:        p.stratPlaceEnd[0],
			EndY:        p.stratPlaceEnd[1],
			RadiusCm:    sp.radiusCm,
			Color:       sp.color,
		}
		a.drawOneStratToken(p, pt, vp, ghost, false, true)
	}
}

func (a *App) drawOneStratToken(p *replaySession, pt *ui.Painter, vp mapViewport, tok tactical.BoardToken, selected, ghost bool) {
	cx, cy := vp.worldToCanvas(p.mapAsset, p.rotation, tok.X, tok.Y)
	x, y := float32(cx), float32(cy)
	col := ui.Hex(tok.Color)
	alphaScale := float32(1.0)
	if ghost {
		alphaScale = 0.72
	}

	switch {
	case tok.Shape == tactical.ShapeWall || tok.Kind == tactical.TokenWall:
		ex, ey := vp.worldToCanvas(p.mapAsset, p.rotation, tok.EndX, tok.EndY)
		x2, y2 := float32(ex), float32(ey)
		line := (&ui.Path{}).MoveTo(x, y).LineTo(x2, y2)
		if selected {
			pt.StrokePath(line, 11, ui.Hex(colorSelection).Alpha(0.55))
		}
		// Outer tactical barrier glow + dark contrast core + bright wall beam.
		pt.StrokePath(line, 9, col.Alpha(0.26*alphaScale))
		pt.StrokePath(line, 4.5, ui.Hex(colorBGDeep).Alpha(0.75*alphaScale))
		pt.StrokePath(line, 2.6, col.Alpha(0.95*alphaScale))
		// Endpoint caps.
		pt.FillPath((&ui.Path{}).Circle(x, y, 4), col.Alpha(alphaScale))
		pt.FillPath((&ui.Path{}).Circle(x2, y2, 4), col.Alpha(alphaScale))
		// Midpoint ability icon badge.
		mx, my := (x+x2)/2, (y+y2)/2
		a.drawStratAbilityBadge(pt, mx, my, 11, tok, col, selected, alphaScale)

	case tok.Shape == tactical.ShapeCone || tok.Kind == tactical.TokenCone:
		ex, ey := vp.worldToCanvas(p.mapAsset, p.rotation, tok.EndX, tok.EndY)
		x2, y2 := float32(ex), float32(ey)
		dx, dy := float64(x2-x), float64(y2-y)
		dist := math.Hypot(dx, dy)
		if dist < 16 {
			dist = 42
			dx, dy = dist, 0
			x2, y2 = x+float32(dist), y
		}
		ang := math.Atan2(dy, dx)
		spread := 0.36 // ~41° total tactical cone
		lx := x + float32(math.Cos(ang-spread)*dist)
		ly := y + float32(math.Sin(ang-spread)*dist)
		rx := x + float32(math.Cos(ang+spread)*dist)
		ry := y + float32(math.Sin(ang+spread)*dist)
		cone := (&ui.Path{}).MoveTo(x, y).LineTo(lx, ly).LineTo(x2, y2).LineTo(rx, ry).Close()
		pt.FillPath(cone, col.Alpha(0.22*alphaScale))
		if selected {
			pt.StrokePath(cone, 2.5, ui.Hex(colorSelection))
		} else {
			pt.StrokePath(cone, 1.4, col.Alpha(0.85*alphaScale))
		}
		// Center direction vector.
		pt.StrokePath((&ui.Path{}).MoveTo(x, y).LineTo(x2, y2), 1.6, col.Alpha(0.9*alphaScale))
		a.drawStratAbilityBadge(pt, x, y, 11, tok, col, selected, alphaScale)

	case tok.Shape == tactical.ShapeCircle || tok.Kind == tactical.TokenSmoke || tok.Kind == tactical.TokenMolly:
		rPx := float32(cmToUvRadius(tok.RadiusCm, p.mapAsset) * vp.size)
		if rPx < 14 {
			rPx = 14
		}
		circle := (&ui.Path{}).Circle(x, y, rPx)
		fillAlpha := float32(0.26)
		if tok.Kind == tactical.TokenAbility {
			fillAlpha = 0.14 // recon / alarmbot scan ring stays airy
		}
		pt.FillPath(circle, col.Alpha(fillAlpha*alphaScale))
		if selected {
			pt.StrokePath(circle, 3.0, ui.Hex(colorSelection))
		} else {
			pt.StrokePath(circle, 1.8, col.Alpha(0.9*alphaScale))
		}
		a.drawStratAbilityBadge(pt, x, y, 11, tok, col, selected, alphaScale)

	case tok.Kind == tactical.TokenSpike:
		r := float32(13)
		disc := (&ui.Path{}).Circle(x, y, r)
		if selected {
			pt.StrokePath((&ui.Path{}).Circle(x, y, r+3.5), 2.6, ui.Hex(colorSelection))
		}
		pt.FillPath(disc, ui.Hex(colorBGDeep).Alpha(0.92))
		pt.StrokePath(disc, 2.2, col)
		drawSpikeGlyph(pt, x, y, r*0.58, col, ui.Hex(colorBGDeep))

	case tok.Kind == tactical.TokenAgent:
		r := float32(16)
		if selected {
			pt.StrokePath((&ui.Path{}).Circle(x, y, r+3.5), 2.8, ui.Hex(colorSelection))
		}
		// Subtle dark outer halo for contrast on bright map areas.
		pt.FillPath((&ui.Path{}).Circle(x, y, r+1.5), ui.Hex(colorBGDeep).Alpha(0.85))
		bm := a.agentIcon(tok.AgentID)
		if bm != nil {
			rect := ui.Rect{X: x - r + 1.5, Y: y - r + 1.5, W: (r - 1.5) * 2, H: (r - 1.5) * 2}
			pt.Clip(rect, r-1.5, func() {
				pt.Image(bm, rect, ui.FillBox)
			})
		} else {
			pt.FillPath((&ui.Path{}).Circle(x, y, r), ui.Hex(colorBGPanel))
			lbl := tok.Label
			if lbl == "" {
				lbl = "A"
			} else if len([]rune(lbl)) > 3 {
				lbl = agentInitials(lbl)
			}
			pt.Text(x-labelWidth(lbl, 10)/2, y-5, lbl, 10, ui.Hex(colorText))
		}
		pt.StrokePath((&ui.Path{}).Circle(x, y, r), 2.4, col)
		if selected && tok.Label != "" {
			lw := labelWidth(tok.Label, 9) + 8
			pill := ui.Rect{X: x - lw/2, Y: y + r + 3, W: lw, H: 15}
			pt.Fill(pill, ui.Hex(colorBGDeep).Alpha(0.88), 3)
			pt.Text(pill.X+4, pill.Y+2.5, tok.Label, 9, ui.Hex(colorText))
		}

	default:
		// Generic point ability / flash badge.
		a.drawStratAbilityBadge(pt, x, y, 12, tok, col, selected, alphaScale)
	}
}

func (a *App) drawStratAbilityBadge(pt *ui.Painter, x, y, r float32, tok tactical.BoardToken, col ui.Color, selected bool, alphaScale float32) {
	if selected {
		pt.StrokePath((&ui.Path{}).Circle(x, y, r+3), 2.4, ui.Hex(colorSelection))
	}
	disc := (&ui.Path{}).Circle(x, y, r)
	pt.FillPath(disc, ui.Hex(colorBGDeep).Alpha(0.88*alphaScale))
	pt.StrokePath(disc, 1.6, col.Alpha(0.95*alphaScale))

	var bm *ui.Bitmap
	if tok.AgentID != "" || tok.AbilityName != "" {
		bm = a.stratAbilityBitmap(tok.AgentID, tok.AbilitySlot, tok.AbilityName, "")
	}
	if bm != nil {
		sz := (r - 2.5) * 2
		rect := ui.Rect{X: x - sz/2, Y: y - sz/2, W: sz, H: sz}
		pt.Image(bm, rect, ui.Contain)
		return
	}
	lbl := tok.Label
	if lbl == "" {
		lbl = "技"
	}
	pt.Text(x-labelWidth(lbl, 9)/2, y-4.5, lbl, 9, col.Alpha(alphaScale))
}

// stratBoardControls renders the compact bottom dock for strat board mode:
//   - Optional 1-line active placement banner when armed
//   - Single crisp step bar: step tabs + inline rename + clone/new/delete +
//     inline step notes + delete selected token
func (a *App) stratBoardControls(c *ui.Context, p *replaySession) {
	b := p.stratBoard
	if b == nil {
		return
	}
	dock := ui.Column(c).FillWidth().Gap(4).Padding(6, spaceS).
		Background(ui.Hex(colorBGPanel)).Radius(6).
		Border(1, ui.Hex(colorBorderDecorative))
	dock.Draw(func(pt *ui.Painter, r ui.Rect) { p.dockBounds = r })
	dock.Children(func() {
		if p.stratArmed != nil {
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).
				Padding(3, 8).Radius(4).
				Background(ui.Hex(colorAccent).Alpha(0.14)).
				Border(1, ui.Hex(colorAccent).Alpha(0.4)).Children(func() {
				ui.Text(c, p.stratArmed.bannerText()).FontSize(fontSizeMeta).Bold().
					TextColor(ui.Hex(colorAccentStrong)).Grow(1)
				if ui.Button(c.Key("strat-disarm"), "解除").
					Height(22).Padding(0, 8).
					Tooltip("配置モードを解除 (Esc)").Clicked() {
					p.stratArmed = nil
					p.stratPlacing = false
					c.Invalidate()
				}
			})
		}

		// Single compact step & notes row.
		ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).
			Role(ui.RoleToolbar).Label("戦術ステップ").Children(func() {
			for i := range b.Steps {
				step := b.Steps[i]
				active := i == p.stratStepIdx
				if active && p.stratStepEditing {
					ed := ui.TextInput(c.Key("strat-step-rename"), &p.stratStepDraft).
						Width(110).Label("ステップ名").Placeholder("ステップ名")
					if ed.Submitted() {
						if name := strings.TrimSpace(p.stratStepDraft); name != "" {
							b.Steps[i].Name = name
							a.saveStratBoard(p)
						}
						p.stratStepEditing = false
						c.Invalidate()
					}
					continue
				}
				btn := ui.Button(c.Key(fmt.Sprintf("strat-step-%d", i)), step.Name).
					Height(28).Padding(0, 10)
				if active {
					btn.Background(ui.Hex(colorAccent).Alpha(0.22)).
						Border(1, ui.Hex(colorAccent)).
						TextColor(ui.Hex(colorAccentStrong))
				}
				if btn.Clicked() {
					if active {
						p.stratStepEditing = true
						p.stratStepDraft = step.Name
					} else {
						a.selectStratStep(p, i)
					}
					c.Invalidate()
				}
			}
			if ui.Button(c.Key("strat-step-clone"), "＋複製").
				Height(28).Padding(0, 8).
				Label("＋ ステップ複製").
				Tooltip("現在の駒と描画を引き継いで次のステップを追加").Clicked() {
				p.syncStratAnnotations()
				nextIdx := b.AddStep("", p.stratStepIdx)
				p.stratStepIdx = nextIdx
				p.stratStepEditing = false
				p.annotations = cloneAnnotations(b.Steps[nextIdx].Annotations)
				p.sess.Drawings[p.shareRoundKey()] = session.RoundDrawing{Annotations: cloneAnnotations(p.annotations)}
				p.selectedTokenID = ""
				a.saveStratBoard(p)
				c.Invalidate()
			}
			if ui.Button(c.Key("strat-step-new"), "＋空").
				Height(28).Padding(0, 8).
				Tooltip("空の新しいステップを追加").Clicked() {
				p.syncStratAnnotations()
				nextIdx := b.AddStep("", -1)
				p.stratStepIdx = nextIdx
				p.stratStepEditing = false
				p.annotations = nil
				p.sess.Drawings[p.shareRoundKey()] = session.RoundDrawing{}
				p.selectedTokenID = ""
				a.saveStratBoard(p)
				c.Invalidate()
			}
			if len(b.Steps) > 1 {
				if ui.Button(c.Key("strat-step-del"), "削除").
					Height(28).Padding(0, 8).
					Label("ステップ削除").
					Tooltip("表示中のステップを削除").Clicked() {
					if b.DeleteStep(p.stratStepIdx) {
						if p.stratStepIdx >= len(b.Steps) {
							p.stratStepIdx = len(b.Steps) - 1
						}
						p.stratStepEditing = false
						p.annotations = cloneAnnotations(b.Steps[p.stratStepIdx].Annotations)
						p.sess.Drawings[p.shareRoundKey()] = session.RoundDrawing{Annotations: cloneAnnotations(p.annotations)}
						p.selectedTokenID = ""
						a.saveStratBoard(p)
						c.Invalidate()
					}
				}
			}

			// Inline step notes input.
			if step := p.currentStratStep(); step != nil {
				prevNotes := step.Notes
				noteInput := ui.TextInput(c.Key(fmt.Sprintf("strat-notes-%d", p.stratStepIdx)), &step.Notes).
					Grow(1).Label("ステップメモ").Placeholder("このステップのメモ…")
				if step.Notes != prevNotes || noteInput.Submitted() {
					p.pendingSave = true
				}
			}

			if p.selectedTokenID != "" {
				if ui.Button(c.Key("tok-del"), "駒削除").
					Height(28).Padding(0, 8).
					Label("選択駒を削除").
					Tooltip("選択中の駒を削除 (Delete)").Clicked() {
					p.deleteSelectedStratToken()
					a.saveStratBoard(p)
					c.Invalidate()
				}
			}
		})
	})
}

// stratBoardModal renders the create/open Strat Board modal dialog.
func (a *App) stratBoardModal(c *ui.Context) {
	if !a.stratPicker.open {
		return
	}
	maps := a.availableMaps()
	if a.stratPicker.mapKey == "" && len(maps) > 0 {
		a.stratPicker.mapKey = maps[0].key
	}

	appModal(c, &a.stratPicker.open, func() {
		ui.Column(c).FillWidth().Gap(spaceM).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, "戦術ボード").FontSize(fontSizeHeading).Bold().TextColor(ui.Hex(colorText))
				ui.Spacer(c)
				if ui.Button(c.Key("strat-modal-close"), "閉じる").MinHeight(hitSize).Clicked() {
					a.stratPicker.open = false
					c.Invalidate()
				}
			})
			ui.Text(c, "リプレイなしでマップ上にエージェント・アビリティ・矢印を配置し、複数ステップで戦術を整理できます。").
				FontSize(fontSizeMeta).TextColor(ui.Hex(colorTextMuted))

			if a.stratPicker.err != "" {
				ui.Text(c, a.stratPicker.err).FontSize(fontSizeMeta).TextColor(ui.Hex(colorDanger))
			}

			// Create new strat board card.
			createCard := ui.Column(c).FillWidth().Gap(8).Padding(spaceS).
				Background(ui.Hex(colorBGCard)).Radius(6).
				Border(1, ui.Hex(colorBorderDecorative))
			createCard.Children(func() {
				ui.Text(c, "新規作成").FontSize(fontSizeBody).Bold().TextColor(ui.Hex(colorAccentStrong))
				ui.Row(c).FillWidth().Gap(spaceS).AlignItems(ui.Center).Children(func() {
					ui.TextInput(c.Key("strat-title"), &a.stratPicker.title).
						Grow(1).Label("ボード名").Placeholder("例: Ascent A Execute / Default")
					for _, side := range []struct{ id, label string }{
						{tactical.SideAttack, "ATK"},
						{tactical.SideDefense, "DEF"},
						{tactical.SideBoth, "両側"},
					} {
						active := a.stratPicker.side == side.id
						btn := ui.Button(c.Key("strat-side-"+side.id), side.label).
							MinHeight(hitSize).Padding(4, 10)
						if active {
							btn.Background(ui.Hex(colorAccent).Alpha(0.22)).
								Border(1, ui.Hex(colorAccent)).
								TextColor(ui.Hex(colorAccentStrong))
						}
						if btn.Clicked() {
							a.stratPicker.side = side.id
							c.Invalidate()
						}
					}
				})
				ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "マップ").FontSize(fontSizeMeta).TextColor(ui.Hex(colorTextMuted))
					for _, m := range maps {
						active := a.stratPicker.mapKey == m.key
						btn := ui.Button(c.Key("strat-map-"+m.key), m.name).
							MinHeight(hitSize).Padding(4, 10)
						if active {
							btn.Background(ui.Hex(colorAccent).Alpha(0.22)).
								Border(1, ui.Hex(colorAccent)).
								TextColor(ui.Hex(colorAccentStrong))
						}
						if btn.Clicked() {
							a.stratPicker.mapKey = m.key
							c.Invalidate()
						}
					}
				})
				ui.Row(c).FillWidth().Children(func() {
					ui.Spacer(c)
					if ui.PrimaryButton(c.Key("strat-create-go"), "ボードを作成して開く").
						MinHeight(hitSize).Padding(6, 14).Clicked() {
						if _, err := a.CreateAndOpenStratBoard(a.stratPicker.title, a.stratPicker.mapKey, a.stratPicker.side); err != nil {
							a.stratPicker.err = err.Error()
						} else {
							a.stratPicker.title = ""
						}
						c.Invalidate()
					}
				})
			})

			// Saved boards list.
			ui.Textf(c, "保存済みの戦術ボード (%d)", len(a.stratPicker.boards)).
				FontSize(fontSizeBody).Bold().TextColor(ui.Hex(colorText))
			if len(a.stratPicker.boards) == 0 {
				ui.Text(c, "保存済みの戦術ボードはまだありません。").
					FontSize(fontSizeMeta).TextColor(ui.Hex(colorTextMuted))
				return
			}
			scroll := ui.Scroll(c).FillWidth().Height(220)
			scroll.TrackScroll(&a.stratPicker.scroll)
			scroll.Children(func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, sb := range a.stratPicker.boards {
						sb := sb
						ui.Row(c).FillWidth().Gap(8).Padding(6, 10).
							Background(ui.Hex(colorBGCard)).Radius(6).
							Border(1, ui.Hex(colorBorderDecorative)).
							AlignItems(ui.Center).Children(func() {
							openBtn := ui.Button(c.Key("strat-open-"+sb.ID), "").
								Grow(1).MinHeight(hitSize).Padding(4, 8).
								Label("戦術ボードを開く: " + sb.Title)
							openBtn.Children(func() {
								ui.Row(c).FillWidth().Gap(spaceS).AlignItems(ui.Center).Children(func() {
									ui.Text(c, sb.Title).FontSize(fontSizeBody).Bold().TextColor(ui.Hex(colorText))
									ui.Textf(c, "%s · %d ステップ", sb.MapName, sb.StepCount).
										FontSize(fontSizeMeta).TextColor(ui.Hex(colorTextMuted))
								})
							})
							if openBtn.Clicked() {
								loaded, err := a.stratBoardStore().Load(sb.ID)
								if err != nil {
									a.stratPicker.err = err.Error()
								} else {
									a.OpenStratBoard(loaded)
								}
								c.Invalidate()
							}
							if ui.Button(c.Key("strat-del-"+sb.ID), "削除").
								MinHeight(hitSize).Label("戦術ボードを削除: " + sb.Title).Clicked() {
								if err := a.stratBoardStore().Delete(sb.ID); err != nil {
									a.stratPicker.err = err.Error()
								} else {
									a.refreshStratBoards()
								}
								c.Invalidate()
							}
						})
					}
				})
			})
		})
	})
}
