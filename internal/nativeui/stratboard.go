package nativeui

// Standalone Tactical Strat Board (戦術ボード).
//
// Runs on top of the same replaySession map canvas, left vertical tool rail
// (straight/freehand/ruler/eraser/palettes/presets/zoom/rotate/reset), and
// viewport math — without requiring any replay file. Boards are stored as JSON
// via internal/tactical.BoardStore under <DataDir>/stratboards/.

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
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
	query    string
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

// OpenStratBoard opens an existing StratBoard in the workspace. When called
// while a match is open the board becomes a linked document beside the match;
// from the library it is a standalone board with no VOD pane.
func (a *App) OpenStratBoard(board *tactical.StratBoard) {
	if board == nil {
		return
	}
	keepMatch := a.workspace.match != nil && a.screen == screenReplay
	a.openBoardDocument(board, keepMatch)
	if a.rep != nil {
		a.recordReplayOpened(a.rep.id)
	}
}

// newStratBoardSession builds the board document's in-memory session. It has
// no replay bundle, reusing the left tool rail, palettes, presets, and camera.
func (a *App) newStratBoardSession(board *tactical.StratBoard) *replaySession {
	a.migrateStratBoardColors(board)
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
		id:                  board.ID,
		source:              library.SourceImported,
		title:               board.Title,
		mapName:             board.MapName,
		mapAsset:            m,
		bitmap:              a.loadMinimap(m),
		canonicalRotation:   rot,
		rotation:            rot,
		zoom:                1,
		zoomTarget:          1,
		stratBoard:          board,
		stratStepIdx:        0,
		stratStepDelConfirm: -1,
		stratTeam:           defaultTeam,
		stratSelectedAgent:  firstAgent,
		hoverSlot:           focusNone,
		focusedSlot:         focusNone,
		pendingFocus:        focusNone,
		scrubHoverFrac:      -1,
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
	return p
}

// migrateStratBoardColors moves saved boards onto the per-agent colour scheme:
// an agent that still carries its old red/teal default takes its agent accent,
// and an ability that still carries its old per-rule colour follows its agent.
// A colour the user chose themselves is left untouched, and the migration is
// idempotent because migrated colours no longer match the legacy defaults.
func (a *App) migrateStratBoardColors(board *tactical.StratBoard) {
	if board == nil || a.meta == nil {
		return
	}
	for si := range board.Steps {
		for ti := range board.Steps[si].Tokens {
			tok := &board.Steps[si].Tokens[ti]
			ag, ok := a.stratAgentForToken(*tok)
			if !ok {
				continue
			}
			agentCol := tactical.AgentColor(ag.DisplayName)
			if tok.Kind == tactical.TokenAgent {
				legacy := tactical.DefaultTokenColor(tactical.TokenAgent, tok.Team)
				if tok.Color == "" || strings.EqualFold(tok.Color, legacy) {
					tok.Color = agentCol
				}
				continue
			}
			if tok.AgentID == "" {
				continue
			}
			legacy := tactical.LegacyAbilityColor(ag.DisplayName, tok.AbilitySlot, tok.AbilityName)
			if tok.Color == "" || strings.EqualFold(tok.Color, legacy) {
				tok.Color = agentCol
			}
		}
	}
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
	p.clearStratTokenSelection()
	p.stratStepDelConfirm = -1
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
func stratGhostTokenFor(sp stratPlacement, wx, wy float64) tactical.BoardToken {
	tok := tactical.BoardToken{
		Kind:        sp.kind,
		Shape:       sp.shape,
		Team:        sp.team,
		Label:       sp.label,
		AgentID:     sp.agentUUID,
		AbilitySlot: sp.abilitySlot,
		AbilityName: sp.abilityName,
		X:           wx,
		Y:           wy,
		RadiusCm:    sp.radiusCm,
		Color:       sp.color,
		LOSOccluded: sp.losOccluded,
	}
	if sp.isTwoPoint() {
		tok.X = wx - 600
		tok.Y = wy
		tok.EndX = wx + 600
		tok.EndY = wy
	}
	return tok
}

func (p *replaySession) placeStratTokenAtWorld(sp stratPlacement, wx, wy float64) *tactical.BoardToken {
	if p == nil || p.stratBoard == nil {
		return nil
	}
	step := p.currentStratStep()
	if step == nil {
		return nil
	}
	p.pushUndo()
	tok := step.AddToken(stratGhostTokenFor(sp, wx, wy))
	p.selectSingleStratToken(tok.ID)
	p.stratArmed = nil
	p.stratPlacing = false
	if p.tool != toolPan {
		p.setTool(toolPan)
	}
	p.pendingSave = true
	return &tok
}

func (p *replaySession) placeStratTokenAtCenter(sp stratPlacement) *tactical.BoardToken {
	if p == nil || p.stratBoard == nil || p.mapAsset == nil {
		return nil
	}
	cx := p.mapBounds.W / 2
	cy := p.mapBounds.H / 2
	if cx <= 0 || cy <= 0 {
		cx, cy = 400, 300
	}
	angle := float64(p.stratPlaceSeq%8) * (math.Pi / 4)
	rPx := float64((p.stratPlaceSeq/8)%4+1) * 18
	if p.stratPlaceSeq == 0 {
		rPx = 0
	}
	p.stratPlaceSeq++
	world, ok := p.canvasToWorldAt(cx+float32(math.Cos(angle)*rPx), cy+float32(math.Sin(angle)*rPx))
	if !ok {
		world = [2]float64{0, 0}
	}
	return p.placeStratTokenAtWorld(sp, world[0], world[1])
}

func (p *replaySession) beginStratPlacement(localX, localY float32) bool {
	return p.beginStratPlacementWithMods(localX, localY, false)
}

func (p *replaySession) beginStratPlacementWithMods(localX, localY float32, keepArmed bool) bool {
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
	p.pushUndo()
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
		LOSOccluded: sp.losOccluded,
	})
	p.selectSingleStratToken(tok.ID)
	if sp.kind == tactical.TokenAgent && !keepArmed {
		p.stratArmed = nil
	}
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
	p.pushUndo()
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
		LOSOccluded: sp.losOccluded,
	})
	p.selectSingleStratToken(tok.ID)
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

func (p *replaySession) clearStratTokenSelection() {
	p.selectedTokenID = ""
	p.selectedTokenIDs = nil
	p.draggingTokenID = ""
	p.draggingTokenHandle = 0
}

func (p *replaySession) selectSingleStratToken(id string) {
	p.selectedTokenID = id
	if id == "" {
		p.selectedTokenIDs = nil
		return
	}
	p.selectedTokenIDs = map[string]bool{id: true}
}

func (p *replaySession) toggleStratTokenSelection(id string) {
	if id == "" {
		return
	}
	if p.selectedTokenIDs == nil {
		p.selectedTokenIDs = map[string]bool{}
	}
	if p.selectedTokenIDs[id] {
		delete(p.selectedTokenIDs, id)
		if p.selectedTokenID == id {
			p.selectedTokenID = ""
			for k := range p.selectedTokenIDs {
				p.selectedTokenID = k
				break
			}
		}
		return
	}
	p.selectedTokenIDs[id] = true
	p.selectedTokenID = id
}

func (p *replaySession) deselectStratToken(id string) {
	if p.selectedTokenIDs != nil {
		delete(p.selectedTokenIDs, id)
	}
	if p.selectedTokenID == id {
		p.selectedTokenID = ""
		for k := range p.selectedTokenIDs {
			p.selectedTokenID = k
			break
		}
	}
}

func (p *replaySession) isStratTokenSelected(id string) bool {
	if id == "" {
		return false
	}
	if p.selectedTokenID == id {
		return true
	}
	return p.selectedTokenIDs != nil && p.selectedTokenIDs[id]
}

func (p *replaySession) hasSelectedStratTokens() bool {
	return p.selectedTokenID != "" || len(p.selectedTokenIDs) > 0
}

func (p *replaySession) selectedStratTokenIDs() []string {
	step := p.currentStratStep()
	if step == nil {
		return nil
	}
	var out []string
	for _, tok := range step.Tokens {
		if p.isStratTokenSelected(tok.ID) {
			out = append(out, tok.ID)
		}
	}
	return out
}

func (p *replaySession) selectAllStratTokens() bool {
	step := p.currentStratStep()
	if step == nil || len(step.Tokens) == 0 {
		return false
	}
	p.selectedTokenIDs = make(map[string]bool, len(step.Tokens))
	for _, tok := range step.Tokens {
		p.selectedTokenIDs[tok.ID] = true
	}
	p.selectedTokenID = step.Tokens[len(step.Tokens)-1].ID
	return true
}

func (p *replaySession) hitTestStratTokenHandleAt(localX, localY float32) (int, int) {
	step := p.currentStratStep()
	if step == nil || p.mapAsset == nil || p.selectedTokenID == "" {
		return -1, 0
	}
	vp := p.viewport()
	if vp.size <= 0 {
		return -1, 0
	}
	absX := float64(p.mapBounds.X + localX)
	absY := float64(p.mapBounds.Y + localY)
	return tactical.HitTestTokenHandle(step.Tokens, p.selectedTokenID, func(wx, wy float64) (float64, float64) {
		return vp.worldToCanvas(p.mapAsset, p.rotation, wx, wy)
	}, absX, absY, 12)
}

func (p *replaySession) selectStratTokensInMarquee() {
	step := p.currentStratStep()
	if step == nil || p.mapAsset == nil {
		return
	}
	vp := p.viewport()
	if vp.size <= 0 {
		return
	}
	x1 := float64(p.mapBounds.X + p.marqueeStartX)
	y1 := float64(p.mapBounds.Y + p.marqueeStartY)
	x2 := float64(p.mapBounds.X + p.marqueeEndX)
	y2 := float64(p.mapBounds.Y + p.marqueeEndY)
	ids := tactical.HitTestTokensInRect(step.Tokens, func(wx, wy float64) (float64, float64) {
		return vp.worldToCanvas(p.mapAsset, p.rotation, wx, wy)
	}, x1, y1, x2, y2)
	p.clearStratTokenSelection()
	if len(ids) == 0 {
		return
	}
	p.selectedTokenIDs = make(map[string]bool, len(ids))
	for _, id := range ids {
		p.selectedTokenIDs[id] = true
	}
	p.selectedTokenID = ids[len(ids)-1]
}

func (p *replaySession) duplicateSelectedStratTokens() bool {
	step := p.currentStratStep()
	ids := p.selectedStratTokenIDs()
	if step == nil || len(ids) == 0 {
		return false
	}
	p.pushUndo()
	added := step.DuplicateTokens(ids, 300)
	if len(added) == 0 {
		return false
	}
	p.selectedTokenIDs = make(map[string]bool, len(added))
	for _, id := range added {
		p.selectedTokenIDs[id] = true
	}
	p.selectedTokenID = added[len(added)-1]
	p.pendingSave = true
	return true
}

func (p *replaySession) deleteSelectedStratToken() bool {
	ids := p.selectedStratTokenIDs()
	step := p.currentStratStep()
	if p == nil || step == nil || len(ids) == 0 {
		return false
	}
	p.pushUndo()
	deleted := false
	for _, id := range ids {
		if step.DeleteToken(id) {
			deleted = true
		}
	}
	if !deleted {
		return false
	}
	p.clearStratTokenSelection()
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
	if p.stratShowGhost && p.stratStepIdx > 0 && p.stratStepIdx < len(p.stratBoard.Steps) {
		prevStep := p.stratBoard.Steps[p.stratStepIdx-1]
		for _, prevTok := range prevStep.Tokens {
			if prevTok.Kind != tactical.TokenAgent {
				continue
			}
			a.drawOneStratToken(p, pt, vp, prevTok, false, true)
			for _, curTok := range step.Tokens {
				if curTok.Kind == tactical.TokenAgent && curTok.Team == prevTok.Team &&
					((prevTok.AgentID != "" && curTok.AgentID == prevTok.AgentID) ||
						(prevTok.AgentID == "" && curTok.Label == prevTok.Label)) {
					x1, y1 := vp.worldToCanvas(p.mapAsset, p.rotation, prevTok.X, prevTok.Y)
					x2, y2 := vp.worldToCanvas(p.mapAsset, p.rotation, curTok.X, curTok.Y)
					if math.Hypot(x2-x1, y2-y1) > 10 {
						col := ui.Hex(curTok.Color).Alpha(0.55)
						pt.StrokePath((&ui.Path{}).MoveTo(float32(x1), float32(y1)).LineTo(float32(x2), float32(y2)).Dash(0, 6, 4), 2.0, col)
					}
					break
				}
			}
		}
	}
	for _, tok := range step.Tokens {
		a.drawOneStratToken(p, pt, vp, tok, p.isStratTokenSelected(tok.ID), false)
	}
	if p.marqueeActive {
		x1 := p.mapBounds.X + min(p.marqueeStartX, p.marqueeEndX)
		y1 := p.mapBounds.Y + min(p.marqueeStartY, p.marqueeEndY)
		w := float32(math.Abs(float64(p.marqueeEndX - p.marqueeStartX)))
		h := float32(math.Abs(float64(p.marqueeEndY - p.marqueeStartY)))
		rect := ui.Rect{X: x1, Y: y1, W: w, H: h}
		pt.Fill(rect, ui.Hex(colorSelection).Alpha(0.14), 2)
		pt.Stroke(rect, ui.Hex(colorSelection).Alpha(0.85), 2, 1.4)
	}

	if p.stratDragActive && p.stratDragOverMap && p.stratDragItem != nil {
		sp := p.stratDragItem
		ghost := stratGhostTokenFor(*sp, p.stratDragWorld[0], p.stratDragWorld[1])
		a.drawOneStratToken(p, pt, vp, ghost, false, true)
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
		wallPath := (&ui.Path{}).MoveTo(x, y).LineTo(x2, y2)
		if selected {
			pt.StrokePath(wallPath, 11, ui.Hex(colorSelection).Alpha(0.55))
		}
		// Outer tactical barrier glow + dark contrast core + bright wall beam.
		pt.StrokePath(wallPath, 9, col.Alpha(0.26*alphaScale))
		pt.StrokePath(wallPath, 4.5, ui.Hex(colorBGDeep).Alpha(0.75*alphaScale))
		pt.StrokePath(wallPath, 2.6, col.Alpha(0.95*alphaScale))
		// Endpoint caps.
		if selected && !ghost {
			fillCircle(pt, x, y, 6, ui.Hex(colorSelection))
			strokeCircle(pt, x, y, 6, 1.5, ui.Hex(colorBGDeep))
			fillCircle(pt, x2, y2, 6, ui.Hex(colorSelection))
			strokeCircle(pt, x2, y2, 6, 1.5, ui.Hex(colorBGDeep))
		} else {
			fillCircle(pt, x, y, 4, col.Alpha(alphaScale))
			fillCircle(pt, x2, y2, 4, col.Alpha(alphaScale))
		}
		// Midpoint ability icon badge.
		mx, my := (x+x2)/2, (y+y2)/2
		a.drawStratAbilityBadge(pt, mx, my, 16, tok, col, selected, alphaScale)

	case tok.Shape == tactical.ShapeCone || tok.Kind == tactical.TokenCone:
		ex, ey := vp.worldToCanvas(p.mapAsset, p.rotation, tok.EndX, tok.EndY)
		x2, y2 := float32(ex), float32(ey)
		if tok.RangeVisible() {
			dx, dy := float64(x2-x), float64(y2-y)
			dist := math.Hypot(dx, dy)
			if dist < 16 {
				dist = 42
				dx, dy = dist, 0
				x2, y2 = x+float32(dist), y
			}
			ang := math.Atan2(dy, dx)
			spread := 0.36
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
			pt.StrokePath((&ui.Path{}).MoveTo(x, y).LineTo(x2, y2), 1.6, col.Alpha(0.9*alphaScale))
			if selected && !ghost {
				fillCircle(pt, x2, y2, 6, ui.Hex(colorSelection))
				strokeCircle(pt, x2, y2, 6, 1.5, ui.Hex(colorBGDeep))
			}
		}
		a.drawStratAbilityBadge(pt, x, y, 16, tok, col, selected, alphaScale)

	case tok.Shape == tactical.ShapeCircle || tok.Kind == tactical.TokenSmoke || tok.Kind == tactical.TokenMolly:
		if tok.RangeVisible() {
			fillAlpha := float32(0.26)
			if tok.Kind == tactical.TokenAbility {
				fillAlpha = 0.16
			}
			drewLOS := false
			if tok.LOSOccluded && p.wallMask != nil && !p.display.ignoreWalls && tok.RadiusCm >= 400 {
				rangeUv := cmToUvRadius(tok.RadiusCm, p.mapAsset)
				origin := worldToRawUV(tok.X, tok.Y, p.mapAsset)
				if poly := computeRadialLosUV(origin.u, origin.v, rangeUv, p.wallMask, nil, losRayCount); len(poly) >= 3 {
					path := &ui.Path{}
					for i := range poly {
						ruv := rotateUV(poly[i], p.rotation)
						px := float32(vp.originX + ruv.u*vp.size)
						py := float32(vp.originY + ruv.v*vp.size)
						if i == 0 {
							path.MoveTo(px, py)
						} else {
							path.LineTo(px, py)
						}
					}
					path.Close()
					pt.FillPath(path, col.Alpha(fillAlpha*alphaScale))
					if selected {
						pt.StrokePath(path, 2.8, ui.Hex(colorSelection))
					} else {
						pt.StrokePath(path, 1.6, col.Alpha(0.85*alphaScale))
					}
					drewLOS = true
				}
			}
			if !drewLOS {
				rPx := float32(cmToUvRadius(tok.RadiusCm, p.mapAsset) * vp.size)
				if rPx < 14 {
					rPx = 14
				}
				fillCircle(pt, x, y, rPx, col.Alpha(fillAlpha*alphaScale))
				if selected {
					strokeCircle(pt, x, y, rPx, 3.0, ui.Hex(colorSelection))
				} else {
					strokeCircle(pt, x, y, rPx, 1.8, col.Alpha(0.9*alphaScale))
				}
			}
		}
		a.drawStratAbilityBadge(pt, x, y, 16, tok, col, selected, alphaScale)

	case tok.Kind == tactical.TokenSpike:
		r := float32(13)
		if selected {
			strokeCircle(pt, x, y, r+3.5, 2.6, ui.Hex(colorSelection))
		}
		fillCircle(pt, x, y, r, ui.Hex(colorBGDeep).Alpha(0.92))
		strokeCircle(pt, x, y, r, 2.2, col)
		drawSpikeGlyph(pt, x, y, r*0.58, col, ui.Hex(colorBGDeep))

	case tok.Kind == tactical.TokenAgent:
		r := float32(16)
		if selected {
			strokeCircle(pt, x, y, r+3.5, 2.8, ui.Hex(colorSelection))
		}
		// Subtle dark outer halo for contrast on bright map areas.
		fillCircle(pt, x, y, r+1.5, ui.Hex(colorBGDeep).Alpha(0.85))
		bm := a.agentIcon(tok.AgentID)
		if bm != nil {
			rect := ui.Rect{X: x - r + 1.5, Y: y - r + 1.5, W: (r - 1.5) * 2, H: (r - 1.5) * 2}
			pt.Clip(rect, r-1.5, func() {
				pt.Image(bm, rect, ui.FillBox)
			})
		} else {
			fillCircle(pt, x, y, r, ui.Hex(colorBGPanel))
			lbl := tok.Label
			if lbl == "" {
				lbl = "A"
			} else if len([]rune(lbl)) > 3 {
				lbl = agentInitials(lbl)
			}
			pt.Text(x-labelWidth(lbl, 10)/2, y-5, lbl, 10, ui.Hex(colorText))
		}
		strokeCircle(pt, x, y, r, 2.4, col)
		// The ring carries the agent's own colour; the side stays visible as
		// a small team dot instead of colouring every agent the same red/teal.
		if tok.Team == "attacker" || tok.Team == "defender" {
			teamCol := attackerColor
			if tok.Team == "defender" {
				teamCol = defenderColor
			}
			dotX, dotY := x+r*0.74, y+r*0.74
			fillCircle(pt, dotX, dotY, 5.2, ui.Hex(colorBGDeep))
			fillCircle(pt, dotX, dotY, 3.6, teamCol)
		}

	default:
		// Generic point ability / flash badge.
		a.drawStratAbilityBadge(pt, x, y, 16, tok, col, selected, alphaScale)
	}
}

func (a *App) drawStratAbilityBadge(pt *ui.Painter, x, y, r float32, tok tactical.BoardToken, col ui.Color, selected bool, alphaScale float32) {
	if selected {
		strokeCircle(pt, x, y, r+3, 2.4, ui.Hex(colorSelection))
	}
	fillCircle(pt, x, y, r, ui.Hex(colorBGDeep).Alpha(0.88*alphaScale))
	strokeCircle(pt, x, y, r, 1.6, col.Alpha(0.95*alphaScale))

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
	// No cached art: draw the same symbolic glyph the palette shows instead
	// of a tiny kanji that cannot be read at map scale.
	glyph := stratTokenGlyphKind(tok)
	drawStratGlyph(pt, x, y, r*1.35, glyph, col.Alpha(alphaScale))
}

// stratAgentTokenIDAt returns the id of the agent token under a map-local
// point, or "" when nothing (or a non-agent token) is there.
func (p *replaySession) stratAgentTokenIDAt(localX, localY float32) string {
	if p == nil || p.stratBoard == nil {
		return ""
	}
	idx := p.hitTestStratTokenAt(localX, localY)
	if idx < 0 {
		return ""
	}
	step := p.currentStratStep()
	if step == nil || idx >= len(step.Tokens) {
		return ""
	}
	tok := step.Tokens[idx]
	if tok.Kind != tactical.TokenAgent {
		return ""
	}
	return tok.ID
}

// stratAgentForToken resolves cached agent metadata for a placed token, by
// UUID first and by display name as a fallback for synthetic/offline tokens.
func (a *App) stratAgentForToken(tok tactical.BoardToken) (assets.AgentAsset, bool) {
	if a.meta == nil {
		return assets.AgentAsset{}, false
	}
	if ag, ok := a.meta.AgentsByUuid[tok.AgentID]; ok {
		return ag, true
	}
	if tok.Label == "" {
		return assets.AgentAsset{}, false
	}
	for _, ag := range a.meta.AgentsByUuid {
		if strings.EqualFold(ag.DisplayName, tok.Label) ||
			strings.EqualFold(ag.DeveloperName, tok.Label) {
			return ag, true
		}
	}
	return assets.AgentAsset{}, false
}

// stratAgentTokenMenu renders the right-click menu of a placed agent token:
// its own abilities, placed at the agent's position with one click. It reports
// whether it drew the agent menu; false falls back to the generic map menu.
func (a *App) stratAgentTokenMenu(c *ui.Context, p *replaySession, tokenID string) bool {
	step := p.currentStratStep()
	if step == nil {
		return false
	}
	tok := step.FindToken(tokenID)
	if tok == nil || tok.Kind != tactical.TokenAgent {
		return false
	}
	ag, ok := a.stratAgentForToken(*tok)
	if !ok {
		return false
	}
	abilities := stratAgentAbilities(ag)
	if len(abilities) == 0 {
		name := tok.Label
		if name == "" {
			name = tok.AgentID
		}
		ui.Column(c).Width(220).Gap(6).Children(func() {
			ui.Text(c, name+" のスキル").FontSize(fontSizeSmall).Bold().
				TextColor(ui.Hex(colorText))
			ui.Text(c, "このエージェントのスキルデータがありません。").
				FontSize(fontSizeMeta).TextColor(ui.Hex(colorTextMuted))
		})
		return true
	}
	team := tok.Team
	if team == "" {
		team = p.stratTeam
	}
	color := tok.Color
	if color == "" {
		color = a.stratAgentColorFor(p, ag)
	}
	wx, wy := tok.X, tok.Y
	menu := p.mapMenuState()
	ui.Column(c).Width(232).Gap(6).Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(4).Height(16).Radius(2).Background(ui.Hex(color))
			ui.Text(c, ag.DisplayName+" のスキル").FontSize(fontSizeSmall).Bold().
				TextColor(ui.Hex(colorText)).Grow(1)
		})
		ui.Text(c, "クリックでこの位置に配置").FontSize(fontSizeMeta).
			TextColor(ui.Hex(colorTextMuted))
		for start := 0; start < len(abilities); start += 2 {
			end := start + 2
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
					btn := ui.Button(c.Key("agent-menu-ab-"+tokenID+"-"+ab.Slot), "").
						Grow(1).Height(64).Padding(0, 0).
						Label(ag.DisplayName + " " + ab.DisplayName + " を配置").
						Tooltip(ab.DisplayName + " をこのエージェントの位置に配置")
					btn.Draw(func(pt *ui.Painter, r ui.Rect) {
						glyph := stratTokenGlyphKind(tactical.BoardToken{
							Kind: spec.Kind, Shape: spec.Shape, Label: spec.ShortBadge,
						})
						drawStratAbilityTile(pt, r, ab.DisplayName, glyph, color, bm, false)
					})
					if btn.Clicked() {
						sp := stratAbilityPlacement(ag, ab, team, color)
						// Place the ability just up-right of the agent so its
						// badge does not cover the portrait the user just
						// right-clicked.
						dropX, dropY := p.stratAbilityDropPointNear(wx, wy)
						p.placeStratTokenAtWorld(sp, dropX, dropY)
						a.saveStratBoard(p)
						menu.open = false
						menu.agentTokenID = ""
						c.Invalidate()
					}
				}
				if end-start == 1 {
					ui.Box(c).Grow(1)
				}
			})
		}
	})
	return true
}

// stratAbilityDropPointNear returns a world point a little up-right of the
// agent's position (in screen pixels, so it tracks zoom), used when an ability
// is placed from the agent's menu.
func (p *replaySession) stratAbilityDropPointNear(wx, wy float64) (float64, float64) {
	if p == nil || p.mapAsset == nil {
		return wx, wy
	}
	vp := p.viewport()
	if vp.size <= 0 {
		return wx, wy
	}
	cx, cy := vp.worldToCanvas(p.mapAsset, p.rotation, wx, wy)
	lx := float32(cx-float64(p.mapBounds.X)) + 26
	ly := float32(cy-float64(p.mapBounds.Y)) - 26
	if world, ok := p.canvasToWorldAt(lx, ly); ok {
		return world[0], world[1]
	}
	return wx, wy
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
				if p.stratStepIdx > 0 {
					if ui.Button(c.Key("strat-step-left"), "←").Height(28).Padding(0, 6).Tooltip("ステップを左へ移動").Clicked() {
						p.syncStratAnnotations()
						if b.MoveStep(p.stratStepIdx, p.stratStepIdx-1) {
							p.stratStepIdx--
							p.stratStepDelConfirm = -1
							a.saveStratBoard(p)
							c.Invalidate()
						}
					}
				}
				if p.stratStepIdx < len(b.Steps)-1 {
					if ui.Button(c.Key("strat-step-right"), "→").Height(28).Padding(0, 6).Tooltip("ステップを右へ移動").Clicked() {
						p.syncStratAnnotations()
						if b.MoveStep(p.stratStepIdx, p.stratStepIdx+1) {
							p.stratStepIdx++
							p.stratStepDelConfirm = -1
							a.saveStratBoard(p)
							c.Invalidate()
						}
					}
				}
				ghostBtn := ui.Button(c.Key("strat-ghost"), "前影").Height(28).Padding(0, 7).
					Tooltip("前ステップのエージェント位置と移動線を重ね表示")
				if p.stratShowGhost {
					ghostBtn.Background(ui.Hex(colorAccent).Alpha(0.22)).
						Border(1, ui.Hex(colorAccent)).TextColor(ui.Hex(colorAccentStrong))
				}
				if ghostBtn.Clicked() {
					p.stratShowGhost = !p.stratShowGhost
					c.Invalidate()
				}
				if p.stratStepDelConfirm == p.stratStepIdx {
					if ui.Button(c.Key("strat-step-del-ok"), "本当に削除").
						Height(28).Padding(0, 8).
						Background(ui.Hex(colorDanger).Alpha(0.22)).
						Border(1, ui.Hex(colorDanger)).TextColor(ui.Hex(colorDanger)).Clicked() {
						if b.DeleteStep(p.stratStepIdx) {
							if p.stratStepIdx >= len(b.Steps) {
								p.stratStepIdx = len(b.Steps) - 1
							}
							p.stratStepEditing = false
							p.stratStepDelConfirm = -1
							p.annotations = cloneAnnotations(b.Steps[p.stratStepIdx].Annotations)
							p.sess.Drawings[p.shareRoundKey()] = session.RoundDrawing{Annotations: cloneAnnotations(p.annotations)}
							p.clearStratTokenSelection()
							a.saveStratBoard(p)
							c.Invalidate()
						}
					}
					if ui.Button(c.Key("strat-step-del-cancel"), "取消").Height(28).Padding(0, 6).Clicked() {
						p.stratStepDelConfirm = -1
						c.Invalidate()
					}
				} else if ui.Button(c.Key("strat-step-del"), "削除").
					Height(28).Padding(0, 8).
					Label("ステップ削除").
					Tooltip("表示中のステップを削除").Clicked() {
					p.stratStepDelConfirm = p.stratStepIdx
					c.Invalidate()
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
			ui.Row(c).FillWidth().Gap(spaceS).AlignItems(ui.Center).Children(func() {
				ui.Textf(c, "保存済みの戦術ボード (%d)", len(a.stratPicker.boards)).
					FontSize(fontSizeBody).Bold().TextColor(ui.Hex(colorText))
				ui.TextInput(c.Key("strat-search"), &a.stratPicker.query).
					Grow(1).Label("ボード検索").Placeholder("タイトル・マップ名で絞り込み…")
				if ui.Button(c.Key("strat-json-import"), "JSON読込").MinHeight(hitSize).Padding(4, 10).Clicked() {
					a.importStratBoardJSON()
					c.Invalidate()
				}
			})
			if len(a.stratPicker.boards) == 0 {
				ui.Text(c, "保存済みの戦術ボードはまだありません。").
					FontSize(fontSizeMeta).TextColor(ui.Hex(colorTextMuted))
				return
			}
			scroll := ui.Scroll(c).FillWidth().Height(220)
			scroll.TrackScroll(&a.stratPicker.scroll)
			scroll.Children(func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					q := strings.ToLower(strings.TrimSpace(a.stratPicker.query))
					for _, sb := range a.stratPicker.boards {
						sb := sb
						if q != "" && !strings.Contains(strings.ToLower(sb.Title), q) &&
							!strings.Contains(strings.ToLower(sb.MapName), q) {
							continue
						}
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
							if ui.Button(c.Key("strat-dup-"+sb.ID), "複製").
								MinHeight(hitSize).Label("戦術ボードを複製: " + sb.Title).Clicked() {
								if loaded, err := a.stratBoardStore().Load(sb.ID); err != nil {
									a.stratPicker.err = err.Error()
								} else {
									loaded.ID = tactical.NewBoardID("board")
									loaded.Title = loaded.Title + " (コピー)"
									if err := a.stratBoardStore().Save(loaded); err != nil {
										a.stratPicker.err = err.Error()
									} else {
										a.refreshStratBoards()
									}
								}
								c.Invalidate()
							}
							if a.stratPicker.deleteID == sb.ID {
								confirm := "削除しますか？（元に戻せません）"
								if a.stratBoardOpenInWorkspace(sb.ID) {
									confirm = "開いているタブも閉じます（元に戻せません）"
								}
								ui.Text(c, confirm).FontSize(fontSizeMeta).
									TextColor(ui.Hex(colorDanger))
								if ui.Button(c.Key("strat-del-ok-"+sb.ID), "本当に削除").
									MinHeight(hitSize).
									Background(ui.Hex(colorDanger).Alpha(0.22)).
									Border(1, ui.Hex(colorDanger)).TextColor(ui.Hex(colorDanger)).Clicked() {
									if err := a.deleteStratBoard(c, sb.ID); err != nil {
										a.stratPicker.err = err.Error()
										a.notifyError("戦術ボードを削除できませんでした", err.Error())
									} else {
										a.stratPicker.deleteID = ""
										a.stratPicker.err = ""
										a.refreshStratBoards()
										a.notifySuccess("戦術ボードを削除しました", sb.Title)
									}
									c.Invalidate()
								}
								if ui.Button(c.Key("strat-del-cancel-"+sb.ID), "取消").
									MinHeight(hitSize).Clicked() {
									a.stratPicker.deleteID = ""
									c.Invalidate()
								}
							} else if ui.Button(c.Key("strat-del-"+sb.ID), "削除").
								MinHeight(hitSize).Label("戦術ボードを削除: " + sb.Title).Clicked() {
								a.stratPicker.deleteID = sb.ID
								c.Invalidate()
							}
						})
					}
				})
			})
		})
	})
}

func (a *App) exportStratBoardJSON(p *replaySession) {
	if p == nil || p.stratBoard == nil {
		return
	}
	p.syncStratAnnotations()
	raw, err := json.MarshalIndent(p.stratBoard, "", "  ")
	if err != nil {
		a.notifyError("JSON 書き出しに失敗しました", err.Error())
		return
	}
	name := sanitizeFilenamePart(p.stratBoard.Title)
	if name == "" {
		name = "stratboard"
	}
	var outPath string
	if a.interactive && a.saveDialog != nil {
		dest, derr := a.saveDialog(mygo.SaveDialogOptions{
			Parent:      a.win,
			Title:       "戦術ボードを JSON 保存",
			DefaultPath: filepath.Join(a.paths.DataDir, "exports", name+".json"),
			Filters:     []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}},
		})
		if derr != nil || strings.TrimSpace(dest) == "" {
			return
		}
		outPath = dest
	} else {
		exportsDir := filepath.Join(a.paths.DataDir, "exports")
		_ = os.MkdirAll(exportsDir, 0o755)
		outPath = filepath.Join(exportsDir, name+".json")
	}
	if err := os.WriteFile(outPath, raw, 0o644); err != nil {
		a.notifyError("JSON 保存に失敗しました", err.Error())
		return
	}
	a.notifyInfo("戦術ボードを JSON 保存しました", outPath)
}

func (a *App) importStratBoardJSON() {
	if a.openFileDialog == nil {
		return
	}
	paths, oerr := a.openFileDialog(mygo.OpenDialogOptions{
		Parent:  a.win,
		Title:   "戦術ボード JSON を開く",
		Filters: []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}},
	})
	if oerr != nil || len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
		return
	}
	path := paths[0]
	raw, err := os.ReadFile(path)
	if err != nil {
		a.stratPicker.err = "JSON を読み込めませんでした: " + err.Error()
		return
	}
	var board tactical.StratBoard
	if err := json.Unmarshal(raw, &board); err != nil {
		a.stratPicker.err = "戦術ボード JSON の形式が不正です: " + err.Error()
		return
	}
	board.ID = tactical.NewBoardID("board")
	tactical.NormalizeBoard(&board)
	if err := a.stratBoardStore().Save(&board); err != nil {
		a.stratPicker.err = err.Error()
		return
	}
	a.refreshStratBoards()
	a.OpenStratBoard(&board)
}
