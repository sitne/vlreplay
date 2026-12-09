package nativeui

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// Map interaction: wheel/pinch zoom around the pointer, drag to pan, hover to
// identify the ability, door or player under the pointer (hover.go), and a
// click to focus (or unfocus) the player under it, mirroring the WebView
// renderer's viewport and the HUD's focus ring. With a drawing tool selected
// the pointer draws instead: strokes, arrows and rulers are dragged in world
// coordinates, and the eraser deletes what it touches. With the pan tool a
// press on an existing stroke, arrow or ruler selects it and a drag moves it,
// as the WebView's pan tool does. Zooming always works, whatever the tool.

const (
	mapZoomMin = 0.6
	mapZoomMax = 6
	// mapClickSlop is how far a press may move and still count as a click.
	mapClickSlop     = 4
	mapRightDragSlop = 5
	mapKeyboardZoom  = 1.2
)

// mapInput handles the pointer and scroll input of the map canvas. It reports
// whether the event was taken.
//
// A non-primary mouse button, or the primary button with Alt held, pans the map
// whatever the drawing tool is, as pointerHandlers.ts does (VIEW-3); the primary
// button keeps its meaning: it draws with a drawing tool and pans, or selects a
// drawing, with the pan tool. A completed primary click keeps clicking: it
// focuses (or unfocuses) the player under it and, on empty map, a double click
// resets the view (VIEW-9), as the WebView's canvas double click does with the
// pan tool. A double click on a player still opens their detail dialog, and a
// click on a drawing still selects it, so the two shortcuts never collide.
func (p *replaySession) mapInput(ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputScroll:
		if ev.DY == 0 {
			return false
		}
		// Clamp per-event wheel delta so Windows 3-line scroll notches (±360)
		// produce a gentle ~15% step instead of jumping 1.0x -> 0.6x in one click,
		// and ease smoothly toward the target zoom on subsequent animation frames.
		dy := clampFloat(float64(ev.DY), -120, 120)
		factor := math.Exp(-dy * 0.0012)
		base := p.zoom
		if base <= 0 {
			base = 1
		}
		if p.zoomAnimating && p.zoomTarget > 0 {
			base = p.zoomTarget
		}
		p.zoomTarget = clampFloat(base*factor, mapZoomMin, mapZoomMax)
		p.zoomAnchorX = ev.X
		p.zoomAnchorY = ev.Y
		p.zoomAnimating = true
		p.zoomLastTick = time.Now()
		// Kick off a small immediate first step so responsiveness feels instant.
		p.stepZoomAnim(1.0 / 60.0)
		return true
	case ui.InputZoom:
		if ev.Scale <= 0 {
			return false
		}
		p.zoomAnimating = false
		p.zoomAround(float64(ev.Scale), ev.X, ev.Y)
		p.zoomTarget = p.zoom
		return true
	case ui.InputPointerDown:
		if ev.Button == 1 && p.stratBoard != nil && (p.stratArmed != nil || p.stratPlacing) {
			p.stratArmed = nil
			p.stratPlacing = false
			return true
		}
		if ev.Button == 1 && ev.Mods&ui.Alt == 0 {
			p.rightPending = true
			p.rightPressX, p.rightPressY = ev.X, ev.Y
			return true
		}
		if ev.Button == 0 {
			p.rightPending = false
		}
		if ev.Button != 0 || ev.Mods&ui.Alt != 0 {
			// VIEW-3: middle (2), right (1) or Alt+left press starts a pan drag,
			// and a press with an unknown button is left alone.
			if ev.Button < 0 || ev.Button > 2 {
				return false
			}
			p.startPan(ev.X, ev.Y)
			return true
		}
		if p.tool == toolEraser && p.stratBoard != nil {
			if idx := p.hitTestStratTokenAt(ev.X, ev.Y); idx >= 0 {
				step := p.currentStratStep()
				id := step.Tokens[idx].ID
				p.pushUndo()
				step.DeleteToken(id)
				p.deselectStratToken(id)
				p.pendingSave = true
				return true
			}
		}
		if p.tool != toolPan {
			return p.beginDraw(ev.X, ev.Y)
		}
		if p.stratBoard != nil && p.stratArmed != nil {
			return p.beginStratPlacementWithMods(ev.X, ev.Y, ev.Mods&ui.Shift != 0)
		}
		if p.stratBoard != nil {
			if idx, handle := p.hitTestStratTokenHandleAt(ev.X, ev.Y); idx >= 0 {
				step := p.currentStratStep()
				world, ok := p.canvasToWorldAt(ev.X, ev.Y)
				if ok {
					p.draggingTokenID = step.Tokens[idx].ID
					p.draggingTokenHandle = handle
					p.tokenDragLastWorld = world
					p.tokenDragUndoSnap = p.snapshot()
					p.tokenDragUndoValid = true
					p.tokenDragMoved = false
					p.clearSelection()
					return true
				}
			}
			if idx := p.hitTestStratTokenAt(ev.X, ev.Y); idx >= 0 {
				step := p.currentStratStep()
				id := step.Tokens[idx].ID
				if ev.Mods&ui.Shift != 0 {
					p.toggleStratTokenSelection(id)
				} else if !p.isStratTokenSelected(id) {
					p.selectSingleStratToken(id)
				} else {
					p.selectedTokenID = id
				}
				if world, ok := p.canvasToWorldAt(ev.X, ev.Y); ok {
					p.draggingTokenID = id
					p.draggingTokenHandle = 0
					p.tokenDragLastWorld = world
					p.tokenDragUndoSnap = p.snapshot()
					p.tokenDragUndoValid = true
					p.tokenDragMoved = false
				}
				p.clearSelection()
				return true
			}
			if ev.Mods&ui.Shift != 0 {
				p.marqueeActive = true
				p.marqueeStartX, p.marqueeStartY = ev.X, ev.Y
				p.marqueeEndX, p.marqueeEndY = ev.X, ev.Y
				p.clearSelection()
				return true
			}
			p.clearStratTokenSelection()
		}
		// A press on an existing drawing selects it and starts moving it, as the
		// WebView's pan tool does: the map pans (and the player under the
		// pointer can be focused) only when the press misses every drawing.
		if hit := p.hitTestAt(ev.X, ev.Y); hit.valid() {
			if world, ok := p.canvasToWorldAt(ev.X, ev.Y); ok {
				return p.beginSelectionMove(hit, world)
			}
		}
		p.startPan(ev.X, ev.Y)
		return true
	case ui.InputPointerMove:
		if p.rightPending {
			dx := float64(ev.X - p.rightPressX)
			dy := float64(ev.Y - p.rightPressY)
			if math.Hypot(dx, dy) < mapRightDragSlop {
				return true
			}
			p.rightPending = false
			p.startPan(p.rightPressX, p.rightPressY)
		}
		if p.dragging {
			// A pan drag belongs to the press that started it, whatever button
			// that was: only a move with a button down pans. (-1 is a move with
			// no button, which ends a lost drag rather than panning.)
			if ev.Button < 0 {
				return false
			}
			dx := ev.X - p.dragLastX
			dy := ev.Y - p.dragLastY
			p.dragLastX, p.dragLastY = ev.X, ev.Y
			p.dragMoved += float32(math.Abs(float64(dx))) + float32(math.Abs(float64(dy)))
			p.panX += float64(dx)
			p.panY += float64(dy)
			p.panX, p.panY = clampMapPan(p.mapBounds, p.zoom, p.panX, p.panY)
			return true
		}
		if p.stratPlacing {
			return p.moveStratPlacement(ev.X, ev.Y)
		}
		if p.tool != toolPan {
			return p.moveDraw(ev)
		}
		if p.marqueeActive {
			p.marqueeEndX, p.marqueeEndY = ev.X, ev.Y
			return true
		}
		if p.draggingTokenID != "" {
			world, ok := p.canvasToWorldAt(ev.X, ev.Y)
			if !ok {
				return false
			}
			if step := p.currentStratStep(); step != nil {
				switch p.draggingTokenHandle {
				case 1:
					step.MoveTokenStart(p.draggingTokenID, world[0], world[1])
				case 2:
					step.MoveTokenEnd(p.draggingTokenID, world[0], world[1])
				default:
					dx := world[0] - p.tokenDragLastWorld[0]
					dy := world[1] - p.tokenDragLastWorld[1]
					for _, id := range p.selectedStratTokenIDs() {
						step.MoveTokenBy(id, dx, dy)
					}
				}
				p.tokenDragLastWorld = world
				p.tokenDragMoved = true
			}
			return true
		}
		if p.moveActive {
			world, ok := p.canvasToWorldAt(ev.X, ev.Y)
			if !ok {
				return false
			}
			return p.moveSelectionTo(world)
		}
		p.hoverAt(ev.X, ev.Y)
		return false
	case ui.InputPointerUp:
		if p.rightPending {
			p.rightPending = false
			if p.drawActive || p.moveActive || p.erasing || p.stratPlacing {
				p.cancelGesture()
				p.clearSelection()
			} else {
				p.openMapContextMenu(ev.X, ev.Y)
			}
			return true
		}
		if p.dragging {
			p.dragging = false
			// Only a primary click that did not travel and did not hold Alt
			// clicks; the buttons that start a pan drag do not focus or reset.
			if ev.Button == 0 && ev.Mods&ui.Alt == 0 && p.dragMoved < mapClickSlop {
				p.mapClick(ev)
			}
			return true
		}
		if p.stratPlacing {
			return p.endStratPlacement(ev.Canceled)
		}
		if p.marqueeActive {
			p.marqueeActive = false
			if !ev.Canceled {
				p.selectStratTokensInMarquee()
			}
			return true
		}
		if p.draggingTokenID != "" {
			p.draggingTokenID = ""
			p.draggingTokenHandle = 0
			if p.tokenDragMoved {
				if p.tokenDragUndoValid {
					p.pushUndoWith(p.tokenDragUndoSnap)
				}
				p.tokenDragMoved = false
				p.pendingSave = true
			}
			p.tokenDragUndoValid = false
			return true
		}
		if p.tool != toolPan {
			return p.endDraw(ev)
		}
		if p.moveActive {
			return p.endSelectionMove(ev.Canceled)
		}
		return false
	}
	return false
}

// startPan starts a map pan drag at a map-local pointer position: the button's
// drag state and the hover under the pointer.
func (p *replaySession) startPan(localX, localY float32) {
	p.dragging = true
	p.dragMoved = 0
	p.dragLastX, p.dragLastY = localX, localY
	p.hoverAt(localX, localY)
}

// mapClick applies a completed primary click on the map, after the click's
// press and release: it clears the pan tool's selection, focuses or unfocuses
// the player under the pointer, opens a double-clicked player's detail dialog
// (the existing shortcut), and resets the view on a double click over empty map
// when the pan tool is active (VIEW-9, React's useCanvasPointer semantics). A
// click that landed on a drawing never gets here: the press selected or moved
// it instead.
func (p *replaySession) mapClick(ev ui.InputEvent) {
	p.clearSelection()
	slot := p.hitTestPlayer(ev.X, ev.Y)
	switch {
	case slot != focusNone && ev.Clicks >= 2:
		// A double click on a player icon opens their detail dialog, as a
		// double click in the WebView's inspector list would, and focuses them.
		p.pendingFocus = slot
		p.pendingDetail = true
		p.pendingDetailSlot = slot
	case slot == focusNone && ev.Clicks >= 2 && p.tool == toolPan:
		// A double click on empty map resets the fitted view, as the WebView's
		// useCanvasPointer does with the pan tool; the player and drawing
		// double clicks above and in the press take precedence.
		p.resetView()
	case slot == focusNone:
		// A click on empty map clears the focus, like the HUD's rows.
		p.pendingFocus = focusNone
	case slot == p.focusedSlot:
		p.pendingFocus = focusNone
	default:
		p.pendingFocus = slot
	}
}

// mapCursor is the pointer shape over the map canvas (VIEW-8). With the pan
// tool it also names what is under the pointer.
func mapCursor(p *replaySession) ui.Cursor {
	if p == nil {
		return ui.CursorDefault
	}
	switch {
	case p.tool == toolEraser:
		return ui.CursorCell
	case p.tool != toolPan || p.stratArmed != nil:
		return ui.CursorCrosshair
	case p.dragging:
		return ui.CursorGrabbing
	}
	if p.mapBounds.W <= 1 || p.mapBounds.H <= 1 {
		return ui.CursorGrab
	}
	if p.hoverSlot >= 0 {
		return ui.CursorPointer
	}
	localX := p.hoverX - p.mapBounds.X
	localY := p.hoverY - p.mapBounds.Y
	if p.hitTestAt(localX, localY).valid() {
		return ui.CursorMove
	}
	if p.stratBoard != nil && p.hitTestStratTokenAt(localX, localY) >= 0 {
		return ui.CursorMove
	}
	return ui.CursorGrab
}

// zoomBy zooms the map around its centre, the keyboard form of the wheel.
func (p *replaySession) zoomBy(factor float64) {
	if p.mapBounds.W <= 1 || p.mapBounds.H <= 1 || factor <= 0 {
		return
	}
	p.zoomAnimating = false
	p.zoomAround(factor, p.mapBounds.W/2, p.mapBounds.H/2)
	p.zoomTarget = p.zoom
}

// hoverAt records the pointer in window coordinates and resolves the entity
// under it: the tooltip target the abilities, doors and players race for
// (hover.go), and the player under the pointer, which the native hover ring
// marks.
func (p *replaySession) hoverAt(localX, localY float32) {
	p.hoverX = p.mapBounds.X + localX
	p.hoverY = p.mapBounds.Y + localY
	p.hover = p.hoverTargetAt(localX, localY)
	p.hoverAbilityID = ""
	p.hoverDoorID = ""
	switch p.hover.kind {
	case hoverAbility:
		p.hoverAbilityID = p.hover.abilityID
	case hoverDoor:
		p.hoverDoorID = p.hover.doorID
	}
	// The hover ring stays the native extra it was: the player icon under the
	// pointer is marked whether or not its tooltip won the closest-target race.
	p.hoverSlot = p.hitTestPlayer(localX, localY)
}

// refreshHover re-resolves the entity under the pointer for the current frame.
// hoverAt only runs when the pointer moves, but the hover target carries live
// values (hp, weapon, ability progress, door state), so a still pointer over a
// playing replay left the card frozen on the values it had when it last moved —
// a player who died kept showing their health.
func (p *replaySession) refreshHover() {
	if p.mapBounds.W <= 1 || p.mapBounds.H <= 1 {
		return
	}
	if p.hover.kind == hoverNone && p.hoverSlot == focusNone {
		return
	}
	p.hoverAt(p.hoverX-p.mapBounds.X, p.hoverY-p.mapBounds.Y)
}

// clearHover forgets the hovered entity when the pointer leaves the map, and
// the eraser's highlight with it.
func (p *replaySession) clearHover() {
	p.hoverSlot = focusNone
	p.hover = mapHoverTarget{}
	p.hoverAbilityID = ""
	p.hoverDoorID = ""
	p.eraseHover = drawHit{}
}

// hitTestPlayer returns the slot of the player icon under a map-local point,
// or focusNone. Only players whose pose is known can be hit.
func (p *replaySession) hitTestPlayer(localX, localY float32) int {
	if p.mapAsset == nil || p.visual == nil || p.mapBounds.W <= 1 || p.mapBounds.H <= 1 {
		return focusNone
	}
	vp := newMapViewportZoom(p.mapBounds, p.zoom, p.panX, p.panY)
	// The hit radius follows the drawn icon radius, so the アイコン拡大 setting
	// keeps the pointer target the size of the icon.
	radius := float64(p.iconRadius(vp))
	best := focusNone
	bestDist := radius + 8
	absX := float64(p.mapBounds.X) + float64(localX)
	absY := float64(p.mapBounds.Y) + float64(localY)
	for slot := range p.visual.players {
		pv := &p.visual.players[slot]
		if !pv.present || !pv.poseValid {
			continue
		}
		// A player who fell this round is drawn as the death cross, not as an
		// icon, so the icon's old spot must not stay clickable: it stole the
		// double-click reset and opened the dead player's detail.
		if !pv.alive && pv.hasDeath {
			continue
		}
		cx, cy := vp.worldToCanvas(p.mapAsset, p.rotation, pv.x, pv.y)
		dist := math.Hypot(absX-cx, absY-cy)
		if dist < bestDist {
			best, bestDist = slot, dist
		}
	}
	return best
}

// mapIconRadius is the icon radius the renderer draws at a viewport's scale.
func mapIconRadius(vp mapViewport) float64 {
	return math.Max(7, math.Min(16, vp.size*0.017))
}

// iconRadius is the icon radius this session draws at: mapIconRadius scaled by
// the session's iconScale (1 for the interactive screen, larger for an export
// snapshot so a 1080p frame keeps the icons readable).
func (p *replaySession) iconRadius(vp mapViewport) float32 {
	scale := p.iconScale
	if scale <= 0 {
		scale = 1
	}
	return float32(mapIconRadius(vp) * scale)
}

// zoomAround changes the zoom so the map point under (localX, localY) stays
// there, as the WebView's wheel zoom does.
func (p *replaySession) zoomAround(factor float64, localX, localY float32) {
	if p.mapBounds.W <= 1 || p.mapBounds.H <= 1 || factor <= 0 || math.IsNaN(factor) {
		return
	}
	r := p.mapBounds
	old := newMapViewportZoom(r, p.zoom, p.panX, p.panY)
	absX := float64(r.X) + float64(localX)
	absY := float64(r.Y) + float64(localY)
	u := (absX - old.originX) / old.size
	v := (absY - old.originY) / old.size

	zoom := clampFloat(p.zoom*factor, mapZoomMin, mapZoomMax)
	w, h := float64(r.W), float64(r.H)
	size := math.Min(w, h) * 0.88 * zoom
	// The viewport places the square at r + (w-size)/2 + pan; solve the pan
	// that keeps the normalized point under the pointer.
	panX := absX - u*size - float64(r.X) - (w-size)/2
	panY := absY - v*size - float64(r.Y) - (h-size)/2
	p.zoom = zoom
	p.panX, p.panY = clampMapPan(r, zoom, panX, panY)
}

// resetView restores the fitted, unzoomed, unpanned view and the canonical
// orientation of the map, which the R key's turns add to (the 表示リセット
// button).
func (p *replaySession) resetView() {
	p.zoom = 1
	p.zoomTarget = 1
	p.zoomAnimating = false
	p.panX = 0
	p.panY = 0
	p.userRotation = 0
	p.rotation = p.canonicalRotation
}

// clampMapPan clamps a pan the way clampPan in src/lib/renderer.ts does: at
// least a quarter of the map, or 30% of the canvas, stays in view.
func clampMapPan(r ui.Rect, zoom, panX, panY float64) (float64, float64) {
	w, h := float64(r.W), float64(r.H)
	base := math.Min(w, h) * 0.88
	size := base * zoom
	minVisible := math.Min(size*0.25, math.Min(w, h)*0.3)
	baseOX := (w - size) / 2
	baseOY := (h - size) / 2
	loX := -size + minVisible - baseOX
	hiX := w - minVisible - baseOX
	loY := -size + minVisible - baseOY
	hiY := h - minVisible - baseOY
	return clampFloat(panX, loX, hiX), clampFloat(panY, loY, hiY)
}

// hasValidPoses reports whether the frame places at least one player, i.e.
// the replay has movement data for this round.
func (p *replaySession) hasValidPoses() bool {
	if p.visual == nil {
		return false
	}
	for i := range p.visual.players {
		pv := &p.visual.players[i]
		if pv.present && pv.poseValid {
			return true
		}
	}
	return false
}

// hasPoses reports whether the frame has any position at all: a valid pose, or
// the frozen spawn coordinates a vlrr movement stream carries before its first
// live sample.
func (p *replaySession) hasPoses() bool {
	if p.visual == nil {
		return false
	}
	for i := range p.visual.players {
		pv := &p.visual.players[i]
		if pv.present && (pv.poseValid || pv.x != 0 || pv.y != 0) {
			return true
		}
	}
	return false
}

// drawHoverRing marks the icon under the pointer, unless it is already focused.
func drawHoverRing(p *replaySession, pt *ui.Painter, cx, cy, r float32, slot int) {
	if p.hoverSlot != slot || p.focusedSlot == slot {
		return
	}
	strokeCircle(pt, cx, cy, r+2.8, 1.6, ui.Hex(colorAccent).Alpha(0.95))
}

// advanceZoom eases p.zoom toward p.zoomTarget around the pointer anchor on
// each animation frame. It reports whether more frames are needed.
func (p *replaySession) advanceZoom(now time.Time) bool {
	if !p.zoomAnimating {
		return false
	}
	dt := now.Sub(p.zoomLastTick).Seconds()
	p.zoomLastTick = now
	if dt <= 0 {
		dt = 1.0 / 60.0
	}
	if dt > 0.05 {
		dt = 0.05
	}
	return p.stepZoomAnim(dt)
}

func (p *replaySession) stepZoomAnim(dt float64) bool {
	if !p.zoomAnimating || p.zoom <= 0 || p.zoomTarget <= 0 {
		p.zoomAnimating = false
		return false
	}
	diff := math.Abs(p.zoomTarget - p.zoom)
	if diff < 0.001 {
		p.zoomAround(p.zoomTarget/p.zoom, p.zoomAnchorX, p.zoomAnchorY)
		p.zoomAnimating = false
		return false
	}
	// Critically damped exponential ease (~130 ms settle at 60 fps).
	alpha := 1 - math.Exp(-dt*18)
	nextZoom := p.zoom + (p.zoomTarget-p.zoom)*alpha
	p.zoomAround(nextZoom/p.zoom, p.zoomAnchorX, p.zoomAnchorY)
	return true
}
