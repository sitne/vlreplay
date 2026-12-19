package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/session"
)

// replayView is screen 2: the drawing tool rail on the left, then the top bar,
// the native team HUD, the map canvas with its kill feed and drawings, and the
// playback controls with the round timeline.
func (a *App) replayView(c *ui.Context) {
	p := a.rep
	now := c.Now()

	// The map renderer reads the app-wide display settings every frame, so a
	// layer toggle or an icon-size change in the 設定 dialog shows at once.
	a.applyDisplayPrefs(p)

	// Playback is paused for the duration of a video export: the export worker
	// samples the same bundle's frame state (under App.exportMu), so the
	// interactive screen must not advance the clock or prepare new frames under
	// it. The map keeps drawing the frame it had, behind the export dialog.
	if exporting := a.export.phase.busy(); !exporting {
		if p.advanceZoom(now) || (p.bundle != nil && p.clock.isPlaying()) {
			c.AnimationFrame()
		}
		tMs := p.clock.advance(now)
		a.replayKeys(c, p, now, tMs)
		tMs = p.clock.T()
		p.prepare(tMs)
		a.resolvePlayerDetail()
	} else if p.clock.isPlaying() {
		p.clock.pause(now)
	}

	// Small windows trade chrome for map: the desktop title bar and the screen's
	// bars must not squeeze the canvas below a usable size at the 960×600 floor
	// (the minimum the window can actually take). The threshold takes in the
	// 960×600 window too, where the 44 px primary hit targets (I-06) would
	// otherwise leave the map only just above its 250 px floor.
	_, contentH := c.Size()
	padding, gap := float32(12), float32(8)
	if contentH < 620 {
		padding, gap = 8, 4
	}

	// The drawing rail is the screen's first column, beside everything else the
	// screen shows: it spans the full content height, so the 44 px controls it
	// stacks all fit at the 960×600 floor, and folding it hands the map the 16 px
	// it gives back. It carries no tools while the screen is showing a message
	// instead of a replay — there is nothing to draw on.
	ui.Row(c).Fill().Padding(padding).Gap(gap).AlignItems(ui.Stretch).Children(func() {
		if p.message == "" {
			a.toolRail(c, p)
		}
		ui.Column(c).Grow(1).Gap(gap).Children(func() {
			a.replayTopBar(c, p)
			if p.message != "" {
				ui.Column(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Gap(spaceXS).Children(func() {
					ui.Text(c, p.message).FontSize(fontSizeHeading).Bold().TextColor(a.theme.TextMuted)
					if p.messageDetail != "" {
						ui.Text(c, p.messageDetail).FontSize(fontSizeSmall).TextColor(a.theme.TextMuted)
					}
				})
				return
			}
			a.fileIOBanner(c)
			drawDrawErrorLine(c, p)
			overlay := a.drawerOverlay(c)
			ui.Row(c).Grow(1).FillWidth().Gap(8).AlignItems(ui.Stretch).Children(func() {
				a.teamPanel(c, p)
				// mapBox holds the map canvas, the kill feed and the floating
				// drawer. The canvas is a child of its own rather than mapBox
				// itself, so its HandleInput never swallows a press that lands on
				// the overlay drawer above it.
				//
				// The canvas is a named region a keyboard user can focus (A11Y-3),
				// the way MapStage.tsx's replay-map-region is a tab stop with
				// role="region" and its keys listed as aria-keyshortcuts. The keys
				// themselves are the screen's own shortcuts (the window handles
				// them wherever the focus is); naming them here is what tells a
				// screen-reader user what the region does.
				mapBox := ui.Box(c).Grow(1)
				var canvas ui.Element
				mapBox.Children(func() {
					canvas = ui.Box(c).Fill().
						Role(ui.RoleRegion).
						Label("リプレイマップ").
						// The canvas is painted: the floating ability/door/player
						// card is not an element. Its text is the region's
						// Description, so the same information reaches a screen
						// reader instead of existing only as pixels (I-12).
						Description(a.mapCanvasDescription(p)).
						Focusable().
						Cursor(mapCursor(p)).
						KeyShortcuts(0, ui.KeySpace).
						KeyShortcuts(0, ui.KeyLeft).
						KeyShortcuts(0, ui.KeyRight).
						KeyShortcuts(0, ui.KeyBracketLeft).
						KeyShortcuts(0, ui.KeyBracketRight).
						KeyShortcuts(0, ui.KeyF).
						KeyShortcuts(ui.Shift, ui.KeyF).
						Tooltip("Space 再生 / Esc 戻る")
					canvas.Draw(func(pt *ui.Painter, r ui.Rect) {
						a.drawMapFrame(p, pt, r)
					})
					canvas.HandleInput(func(ev ui.InputEvent) bool { return p.mapInput(ev) })
					a.killFeedOverlay(c, p)
					a.mapFloatingContextOverlay(c, p)
					a.vodPreviewPanel(c, p)
					if menu := p.mapMenuState(); menu.open {
						anchor := ui.Box(c.Key("map-context-anchor")).Absolute().
							Left(menu.x).Top(menu.y).Width(1).Height(1)
						pop := ui.Popover(c, anchor, &menu.open, func() {
							a.mapContextMenuPanel(c, p)
						})
						if pop.Dismissed() {
							c.Invalidate()
						}
					}
					if a.drawer.open && overlay {
						// Narrow window: the drawer floats over the map, which
						// keeps its full width.
						a.drawerPanel(c, p, true)
					}
				})
				if !canvas.Hovered() {
					// The pointer left the map: its hover target goes, and the
					// keyboard inspection's card (HOV-6) comes back if the focused
					// player is the one F last inspected.
					p.clearHover()
					if p.inspectActive && p.focusedSlot == p.inspectSlot {
						p.showInspectionCard()
					}
				} else if !p.dragging && p.draggingTokenID == "" && !p.stratPlacing {
					// Still on the map: re-resolve the hover so its card follows the
					// frame instead of freezing at the values from the last pointer
					// move. Skipped while actively panning/dragging for 0-overhead drags.
					p.refreshHover()
				}
				if a.drawer.open && !overlay {
					a.drawerPanel(c, p, false)
				}
			})
			a.replayControls(c, p, now)
		})
	})
}

type mapContextMenuState struct {
	open         bool
	x, y         float32
	agentTokenID string
}

var replayMapMenus = map[*replaySession]*mapContextMenuState{}

func (p *replaySession) mapMenuState() *mapContextMenuState {
	if menu, ok := replayMapMenus[p]; ok {
		return menu
	}
	menu := &mapContextMenuState{}
	replayMapMenus[p] = menu
	return menu
}

func (p *replaySession) openMapContextMenu(localX, localY float32) {
	menu := p.mapMenuState()
	menu.open = true
	menu.x, menu.y = localX, localY
	menu.agentTokenID = p.stratAgentTokenIDAt(localX, localY)
	if menu.agentTokenID != "" {
		// Right-clicking an agent also selects it, so the colour controls for
		// its ring are already showing while its kit menu is open.
		p.selectSingleStratToken(menu.agentTokenID)
	}
}

func (a *App) mapContextMenuPanel(c *ui.Context, p *replaySession) {
	menu := p.mapMenuState()
	if menu.agentTokenID != "" && a.stratAgentTokenMenu(c, p, menu.agentTokenID) {
		return
	}
	item := func(key, label string, enabled bool, action func()) {
		button := ui.Button(c.Key(key), label).FillWidth().
			Padding(spaceXS, spaceS).Radius(4).Label(label)
		if !enabled {
			button.Disabled(true).TextColor(ui.Hex(colorTextMuted).Alpha(0.55))
		}
		if enabled && button.Clicked() {
			action()
			menu.open = false
			c.Invalidate()
		}
	}
	ui.Column(c).Width(252).Gap(2).Children(func() {
		item("map-menu-tool", "ツール切替（移動 / 線 / 消しゴム）", true, func() {
			switch p.tool {
			case toolPan:
				next := p.lastDrawTool
				if next != toolArrow && next != toolPen && next != toolRuler {
					next = toolPen
				}
				a.selectTool(p, next)
			case toolEraser:
				a.selectTool(p, toolPan)
			default:
				a.selectTool(p, toolEraser)
			}
		})
		item("map-menu-zoom-in", "ズーム拡大 (Ctrl++)", true, func() {
			p.zoomBy(mapKeyboardZoom)
		})
		item("map-menu-zoom-out", "ズーム縮小 (Ctrl+-)", true, func() {
			p.zoomBy(1 / mapKeyboardZoom)
		})
		item("map-menu-reset", "ビューをリセット (Ctrl+0)", true, func() {
			p.resetView()
		})
		item("map-menu-rotate", "マップを90°回転 (R)", true, func() {
			p.rotateMap(1)
		})
		item("map-menu-undo", "元に戻す (Ctrl+Z)", p.canUndo(), func() {
			p.undoDrawing()
		})
		item("map-menu-redo", "やり直し (Ctrl+Y)", p.canRedo(), func() {
			p.redoDrawing()
		})
		item("map-menu-clear", "このラウンドの描画をクリア (Shift+C)", p.hasDrawings(), func() {
			p.clearDrawings()
		})
	})
}

// replayKeys handles the playback, drawing and selection keyboard: Space
// toggles, ← and → seek two seconds (five with Shift), [ and ] step rounds, 1–0
// focus the ten player slots (a second press of the same number clears the
// focus), F and Shift+F inspect the next or previous alive player, V/M/D/A/E
// choose a drawing tool, Delete/Backspace delete the pan tool's selected
// drawing, Shift+C clears the round's drawings and ruler, R turns the map a
// quarter turn, Ctrl+Z and Ctrl+Y (or Ctrl+Shift+Z) undo and redo a drawing
// change, and Escape drops the selection, closes the drawer or returns to the
// library.
//
// A focused widget takes its own keys first, so this listens for what is left,
// as MyGo's window shortcuts do; while a dialog (the help, settings or player
// panel) is open, the screen's shortcuts wait and the dialog owns Escape. While
// the top bar's inline title editor is open it owns every key it takes as text:
// Escape cancels the edit (HUD-2), and the screen's single-key shortcuts step
// aside, as c.FocusTakesText guards them in a palette field.
func (a *App) replayKeys(c *ui.Context, p *replaySession, now time.Time, tMs float64) {
	if p.titleEditing {
		if c.Shortcut(0, ui.KeyEscape) {
			a.cancelReplayTitleEdit(p)
			c.Invalidate()
		}
		return
	}
	if c.Shortcut(0, ui.KeyEscape) {
		if a.drawer.open && (a.drawer.textFocused || c.FocusTakesText()) {
			a.drawer.blurOnEscape = true
			c.Invalidate()
			return
		}
		if menu := p.mapMenuState(); menu.open {
			menu.open = false
			c.Invalidate()
			return
		}
		// Escape cancels one layer at a time, in the order the user's mental
		// model expects (I-05): a gesture first (the in-progress stroke or a
		// pan-tool drag), then the drawing tool itself — Esc with the pen active
		// returns to 移動 instead of jumping to the library — then the pan
		// tool's selection, then an open drawer, and only when nothing is left
		// to cancel does it return to the library. The title editor and the
		// modals built above this screen own Escape before this handler runs.
		if p.drawActive || p.moveActive {
			p.cancelGesture()
			p.clearSelection()
			c.Invalidate()
			return
		}
		if p.stratStepEditing {
			p.stratStepEditing = false
			c.Invalidate()
			return
		}
		if p.stratPlacing || p.stratArmed != nil {
			p.stratPlacing = false
			p.stratArmed = nil
			c.Invalidate()
			return
		}
		if p.tool != toolPan {
			a.selectTool(p, toolPan)
			c.Invalidate()
			return
		}
		if p.hasSelectedStratTokens() {
			p.clearStratTokenSelection()
			c.Invalidate()
			return
		}
		if p.selected.valid() {
			p.cancelSelectionMove()
			p.clearSelection()
			c.Invalidate()
			return
		}
		if a.drawer.open {
			a.drawer.open = false
			a.saveNativeState()
		} else {
			a.pendingClose = true
		}
		c.Invalidate()
		return
	}
	if !c.FocusTakesText() && c.Shortcut(ui.Shift, ui.KeyV) && !c.ShortcutRepeated() {
		if a.workspace.active && a.workspace.match != nil {
			a.toggleWorkspaceVODLayout()
		} else {
			a.toggleVODPreview(p)
		}
		c.Invalidate()
		return
	}
	if !c.FocusTakesText() && c.Shortcut(ui.Alt, ui.KeyLeft) && !c.ShortcutRepeated() {
		a.pendingClose = true
		c.Invalidate()
		return
	}
	if p.bundle != nil {
		if c.Shortcut(0, ui.KeySpace) && !c.ShortcutRepeated() {
			p.clock.toggle(now)
			c.Invalidate()
		}
		if !c.FocusTakesText() {
			g := p.barGeometry()
			if c.Shortcut(0, ui.KeyHome) && !c.ShortcutRepeated() {
				p.seekTo(g.startMs, now, c)
			}
			if c.Shortcut(0, ui.KeyEnd) && !c.ShortcutRepeated() {
				p.seekTo(g.endMs, now, c)
			}
			if c.Shortcut(0, ui.KeyPageUp) && !c.ShortcutRepeated() {
				a.jumpRound(c, p, now, -1)
			}
			if c.Shortcut(0, ui.KeyPageDown) && !c.ShortcutRepeated() {
				a.jumpRound(c, p, now, 1)
			}
		}
		// ← and → seek two seconds, Shift+←/→ five (the WebView's steps).
		switch {
		case c.Shortcut(ui.Shift, ui.KeyLeft):
			p.clock.seek(tMs-seekStepCoarseMs, now)
			c.Invalidate()
		case c.Shortcut(ui.Shift, ui.KeyRight):
			p.clock.seek(tMs+seekStepCoarseMs, now)
			c.Invalidate()
		case c.Shortcut(0, ui.KeyLeft):
			p.clock.seek(tMs-seekStepMs, now)
			c.Invalidate()
		case c.Shortcut(0, ui.KeyRight):
			p.clock.seek(tMs+seekStepMs, now)
			c.Invalidate()
		}
		if c.Shortcut(0, ui.KeyBracketLeft) && !c.ShortcutRepeated() {
			a.jumpRound(c, p, now, -1)
		}
		if c.Shortcut(0, ui.KeyBracketRight) && !c.ShortcutRepeated() {
			a.jumpRound(c, p, now, 1)
		}
		// 1–0 focus the ten player slots, in slot order; the same number again
		// clears the focus. A number also arms the keyboard inspection on that
		// player, so F then continues from where the number keys left off.
		for slot, key := range playerSlotKeys {
			if !c.Shortcut(0, key) || c.ShortcutRepeated() {
				continue
			}
			if p.visual != nil && (slot >= len(p.visual.players) || !p.visual.players[slot].present) {
				continue
			}
			if p.focusedSlot == slot {
				p.pendingFocus = focusNone
			} else {
				p.pendingFocus = slot
			}
			a.armInspection(p, p.pendingFocus)
			c.Invalidate()
		}
		// F cycles the keyboard inspection through the alive players and focuses
		// each, showing the same tooltip card the pointer would (HOV-6 / KEY-14);
		// Shift+F walks back.
		if c.Shortcut(0, ui.KeyF) && !c.ShortcutRepeated() {
			a.inspectNextPlayer(c, p, 1)
		} else if c.Shortcut(ui.Shift, ui.KeyF) && !c.ShortcutRepeated() {
			a.inspectNextPlayer(c, p, -1)
		}
	} else if p.stratBoard != nil {
		// [ and ] step backward/forward through strat board steps.
		if (c.Shortcut(0, ui.KeyBracketLeft) || c.Shortcut(0, ui.KeyQ)) && !c.ShortcutRepeated() {
			a.selectStratStep(p, p.stratStepIdx-1)
			c.Invalidate()
		}
		if (c.Shortcut(0, ui.KeyBracketRight) || c.Shortcut(0, ui.KeyW)) && !c.ShortcutRepeated() {
			a.selectStratStep(p, p.stratStepIdx+1)
			c.Invalidate()
		}
		colors := a.activePalette().Colors
		for i := 0; i < 9 && i < len(colors); i++ {
			if c.Shortcut(0, playerSlotKeys[i]) && !c.ShortcutRepeated() {
				col := colors[i]
				a.selectDrawColor(p, col)
				if selIDs := p.selectedStratTokenIDs(); len(selIDs) > 0 {
					if a.setSelectedStratTokenColor(p, col) {
						p.tokenColorPick = ui.Hex(col)
					}
				}
				c.Invalidate()
			}
		}
		if c.Shortcut(ui.Ctrl, ui.KeyD) && !c.ShortcutRepeated() {
			if p.duplicateSelectedStratTokens() {
				a.saveStratBoard(p)
				c.Invalidate()
			}
		}
		if c.Shortcut(ui.Ctrl, ui.KeyA) && !c.ShortcutRepeated() {
			if p.selectAllStratTokens() {
				c.Invalidate()
			}
		}
	} else {
		return
	}
	if !c.FocusTakesText() {
		switch {
		case c.Shortcut(ui.Cmd|ui.Shift, ui.KeyEqual):
			p.zoomBy(mapKeyboardZoom)
			c.Invalidate()
		case c.Shortcut(ui.Cmd, ui.KeyEqual):
			p.zoomBy(mapKeyboardZoom)
			c.Invalidate()
		case c.Shortcut(ui.Cmd|ui.Shift, ui.KeyMinus):
			p.zoomBy(1 / mapKeyboardZoom)
			c.Invalidate()
		case c.Shortcut(ui.Cmd, ui.KeyMinus):
			p.zoomBy(1 / mapKeyboardZoom)
			c.Invalidate()
		case c.Shortcut(ui.Cmd, ui.Key0):
			p.resetView()
			c.Invalidate()
		}
	}
	if c.Shortcut(ui.Shift, ui.KeyC) && !c.ShortcutRepeated() {
		if p.clearDrawings() {
			c.Invalidate()
		}
	}
	if c.Shortcut(0, ui.KeyR) && !c.ShortcutRepeated() {
		p.rotateMap(1)
		c.Invalidate()
	}
	// The tool keys are the toolbar buttons' own shortcuts (toolKey), so the
	// keyboard and the rail cannot disagree. A second press of the same tool's
	// key within toolDoubleClickWindow is the keyboard form of the rail's
	// double-click escape hatch and returns to 移動 (I-05).
	for _, spec := range tacticalTools {
		if c.Shortcut(0, toolKey(spec.tool)) && !c.ShortcutRepeated() {
			a.pressToolKey(p, spec.tool, now)
			c.Invalidate()
		}
	}
	// Delete and Backspace remove the drawing the pan tool selected, undoably, as
	// the WebView's deleteSelectedDrawing does.
	if c.Shortcut(0, ui.KeyS) && !c.ShortcutRepeated() {
		switch p.tool {
		case toolArrow:
			curSt, curW := p.activeLineStyle()
			a.setAndPersistTool(p, toolPen)
			stCopy := curSt
			p.drawStyle = &stCopy
			p.drawWidth = curW
		case toolPen:
			curSt, curW := p.activeLineStyle()
			a.setAndPersistTool(p, toolArrow)
			stCopy := curSt
			p.drawStyle = &stCopy
			p.drawWidth = curW
		case toolRuler:
			p.rulerFreehand = !p.rulerFreehand
		default:
			target := toolArrow
			if p.lastDrawTool == toolPen {
				target = toolPen
			}
			a.selectTool(p, target)
		}
		c.Invalidate()
	}
	if c.Shortcut(0, ui.KeyG) && !c.ShortcutRepeated() {
		if p.selected.valid() {
			for i := range p.annotations {
				if p.annotations[i].ID == p.selected.id {
					p.pushUndo()
					if p.annotations[i].Label != "" {
						p.annotations[i].Label = ""
					} else {
						p.annotations[i].Label = session.RulerLabelForPoints(p.annotations[i].Points, p.rulerWeapon)
					}
					p.commitDrawing()
					break
				}
			}
		} else if p.tool == toolRuler {
			p.lineShowDist = false
			target := toolArrow
			if p.rulerFreehand {
				target = toolPen
			}
			a.setAndPersistTool(p, target)
		} else if p.tool == toolArrow || p.tool == toolPen {
			p.lineShowDist = !p.lineShowDist
		} else {
			p.lineShowDist = true
			target := toolArrow
			if p.lastDrawTool == toolPen {
				target = toolPen
			}
			a.selectTool(p, target)
		}
		c.Invalidate()
	}
	if c.Shortcut(0, ui.KeyDelete) || c.Shortcut(0, ui.KeyBackspace) || (c.Shortcut(0, ui.KeyX) && !c.ShortcutRepeated()) {
		if p.deleteSelected() || p.deleteSelectedStratToken() {
			a.saveStratBoard(p)
			c.Invalidate()
		}
	}
	if c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyZ) && !c.ShortcutRepeated() {
		if p.redoDrawing() {
			c.Invalidate()
		}
	} else if c.Shortcut(ui.Ctrl, ui.KeyZ) && !c.ShortcutRepeated() {
		if p.undoDrawing() {
			c.Invalidate()
		}
	}
	if c.Shortcut(ui.Ctrl, ui.KeyY) && !c.ShortcutRepeated() {
		if p.redoDrawing() {
			c.Invalidate()
		}
	}
}

// playerSlotKeys are the ten keys that focus the ten player slots: 1–9 then 0,
// so the tenth player is the last digit rather than an eleventh key.
var playerSlotKeys = [10]ui.Key{
	ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5,
	ui.Key6, ui.Key7, ui.Key8, ui.Key9, ui.Key0,
}

// toolDoubleClickWindow is how quickly the same drawing tool must be clicked
// again to count as a double click. It is deliberately a little longer than the
// platform's 500 ms double-click interval so a slow double click still resets.
const toolDoubleClickWindow = 600 * time.Millisecond

// clickTool handles a tool-button click. A single click selects the tool; a
// second click on the same non-default tool within toolDoubleClickWindow
// returns to the default pan/select tool, as Valoplant's tool rail does.
// This is tracked explicitly instead of with ui.Button.DoubleClicked because
// selecting a tool changes the button's selected style, and the rebuilt button
// no longer carries the platform click count.
func (a *App) clickTool(p *replaySession, tool tacticalTool) {
	now := time.Now()
	if tool != toolPan && p.lastToolClick == tool && !p.lastToolClickAt.IsZero() &&
		now.Sub(p.lastToolClickAt) <= toolDoubleClickWindow {
		p.lastToolClick = toolPan
		p.lastToolClickAt = time.Time{}
		a.selectTool(p, toolPan)
		return
	}
	p.lastToolClick = tool
	p.lastToolClickAt = now
	a.selectTool(p, tool)
}

// pressToolKey handles a drawing tool's keyboard shortcut. It mirrors
// clickTool exactly (I-05): a single press selects the tool; the same key
// pressed again on the same non-default tool within toolDoubleClickWindow
// returns to 移動, the keyboard form of the rail's double-click escape hatch.
// It uses the frame clock rather than time.Now, so a tester can step the time
// and the window between the two presses, and it keeps its own last-key state:
// a pointer double-click and a key double-press are two gestures, not one.
func (a *App) pressToolKey(p *replaySession, tool tacticalTool, now time.Time) {
	if tool == toolPen && (p.tool == toolPen || p.tool == toolArrow) {
		p.lastToolKey = toolPan
		p.lastToolKeyAt = time.Time{}
		a.selectTool(p, toolPan)
		return
	}
	if tool != toolPan && p.tool == tool {
		p.lastToolKey = toolPan
		p.lastToolKeyAt = time.Time{}
		a.selectTool(p, toolPan)
		return
	}
	target := tool
	if tool == toolPen && p.tool == toolPan && p.lastDrawTool == toolArrow {
		target = toolArrow
	}
	p.lastToolKey = target
	p.lastToolKeyAt = now
	a.selectTool(p, target)
}

// selectTool chooses a drawing tool and remembers it as the app state, so the
// next replay and the next launch start with the same tool. A change is also
// announced for screen readers: the buttons' checked state is read when the
// focus is on the rail, but a tool chosen with its key moves no focus.
//
// Switching to a different drawing tool also drops the applied preset's look:
// a preset names its own kind (a dashed arrow is not a dashed freehand), so the
// new tool starts from that kind's default rather than inheriting a style that
// was saved for another one. Applying a preset writes the look after it selects
// the tool, so this clears nothing it has just set.
func (a *App) selectTool(p *replaySession, tool tacticalTool) {
	changed := p.tool != tool
	p.setTool(tool)
	if changed {
		p.clearMarkStyle()
	}
	a.settings.tool = tool
	a.saveNativeState()
	if changed {
		for _, spec := range tacticalTools {
			if spec.tool == tool {
				a.announce("ツール: " + spec.label)
				break
			}
		}
	}
}

// selectDrawColor chooses the drawing colour and remembers it as the app state.
// The applied preset's style survives a colour change — the palette and the
// line's shape are independent — but the mark is no longer exactly that preset,
// so its ID is dropped rather than stamped on the next stroke.
func (a *App) selectDrawColor(p *replaySession, color string) {
	changed := p.drawColor != color
	p.drawColor = color
	if changed {
		p.drawPreset = ""
	}
	a.settings.drawColor = color
	a.saveNativeState()
	if changed {
		a.announce("描画色: " + drawColorName(color))
	}
}

// labelLadder is the size-driven label ladder of RESP-3 (the native form of
// src/styles/index.css's HUD ladder) and the app's one responsive scale:
// 960×600 is the shipped floor, 1100 and 1280 are the ladder's other rungs, and
// the dead 720×480 assumption is gone (F-28). A wide window shows every label
// and read-out, a middling one drops what is secondary, and a narrow one keeps
// the controls but drops the words, which their tooltips and accessible labels
// still carry.
type labelLadder int

const (
	// labelFull is a content width of 1280 DIPs or more: everything shows.
	labelFull labelLadder = iota
	// labelMid is 1100–1279 DIPs: the secondary read-outs go — the dock's
	// whole-replay time — and the title is capped shorter.
	labelMid
	// labelNarrow is below 1100 DIPs, down to the 960×600 floor: the top bar
	// drops the DEF/ATK words, and the HUD rows drop their agent name, weapon
	// name, ult and money, keeping names, HP and the row's own actions.
	// Tooltips and accessible labels still carry what goes.
	labelNarrow
)

// labelLadderAt returns the ladder step for a content width.
func labelLadderAt(width float32) labelLadder {
	switch {
	case width < 1100:
		return labelNarrow
	case width < 1280:
		return labelMid
	}
	return labelFull
}

// topBarLadder is the ladder step for the window's content width.
func topBarLadder(c *ui.Context) labelLadder {
	width, _ := c.Size()
	return labelLadderAt(width)
}

// replayTopBar is the replay screen's header, laid out as three groups on one
// 32-DIP line: the replay's identity (back, source badge, title, rename pencil),
// the match state (rotation, view reset and the DEF/ATK score in one capsule),
// and the actions (player, replay picker, browser viewer, export, analysis,
// help, settings). The groups read apart because every control is the same
// 32-high pill, the state group has a fill, and the amber accent marks only a
// current state — the open analysis drawer and a turned map — never a normal
// icon button. Its labels follow the size-driven ladder (RESP-3) and every
// control is named for assistive technology (A11Y-2).
func (a *App) replayTopBar(c *ui.Context, p *replaySession) {
	ladder := topBarLadder(c)
	if p != nil && p.stratBoard != nil {
		a.stratBoardTopBar(c, p, ladder)
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(spaceS).AlignItems(ui.Center).
		Role(ui.RoleToolbar).Label("リプレイ操作").Children(func() {
		topBarGroup(c, func() {
			// Back is the chevron, not the word ライブラリ: the picker trigger that
			// opens a replay is the only control that says リプレイを開く… (F-12).
			back := topBarIconButton(c, "back", uiIconBack, "ライブラリに戻る",
				"ライブラリに戻る（Esc: 描画ツール → 選択 → ドロワーを閉じてから）").
				KeyShortcuts(0, ui.KeyEscape)
			if back.Clicked() {
				a.pendingClose = true
				c.Invalidate()
			}
			a.replayTitleBlock(c, p, ladder)
		})
		ui.Spacer(c)
		a.replayStateGroup(c, p, ladder)
		ui.Spacer(c)
		topBarGroup(c, func() {
			a.replayActions(c, p, ladder)
		})
	})
}

// replayStateGroup is the bar's middle group: the controls that change what the
// map shows (rotate, view reset) and the DEF/ATK score, gathered into one
// 32-high capsule with the same gap between every item, so the rotation and the
// score read as a single state segment instead of loose chips. The read-outs
// keep the size-driven ladder's one drop: below 1100 DIPs the DEF and ATK words
// go and the numbers' accessible Label still names both sides.
func (a *App) replayStateGroup(c *ui.Context, p *replaySession, ladder labelLadder) {
	ui.Row(c).Height(topBarControlHeight).PaddingX(topBarControlGap).
		Gap(topBarControlGap).Radius(topBarControlRadius).
		Background(ui.Hex(colorBGCard)).AlignItems(ui.Center).Children(func() {
		a.rotateControl(c, p)
		if p.bundle == nil {
			return
		}
		a.scoreReadout(c, p, ladder)
		if n := len(p.bundle.Warnings); n > 0 {
			a.warningsBadge(c, n)
		}
	})
}

// scoreReadout is the state group's score: the DEF/ATK words in their teams'
// colours around the live score, with the score line's accessible Label naming
// both sides so the meaning survives the narrow ladder, which drops the words.
func (a *App) scoreReadout(c *ui.Context, p *replaySession, ladder labelLadder) {
	ui.Row(c).Height(topBarControlHeight).Gap(spaceXS).
		AlignItems(ui.Center).Children(func() {
		if ladder != labelNarrow {
			ui.Text(c, "DEF").FontSize(fontSizeMeta).Bold().TextColor(defenderColor)
		}
		ui.Textf(c, "%d - %d", p.defScore, p.atkScore).FontSize(fontSizeHeading).Bold().
			Label(fmt.Sprintf("スコア DEF %d - ATK %d", p.defScore, p.atkScore))
		if ladder != labelNarrow {
			ui.Text(c, "ATK").FontSize(fontSizeMeta).Bold().TextColor(attackerColor)
		}
	})
}

// warningsBadge is the load-warning count the replay carries: a small warning
// icon and the number inside the state group, its amber face the current state
// the count reports (not a primary action's). The accessible name starts with
// the number it paints and adds what the number means (WCAG 2.5.3, I-02).
func (a *App) warningsBadge(c *ui.Context, n int) {
	badge := ui.Button(c.Key("warnings-open"), "").
		Height(topBarControlHeight).
		Padding(0, topBarControlGap+2).
		Gap(spaceXS).
		Radius(topBarControlRadius).
		Background(ui.Hex(colorWarn).Alpha(0.16)).
		Border(1, ui.Hex(colorWarn).Alpha(0.45)).
		Label(fmt.Sprintf("⚠ %d 件の読み込み警告", n)).
		Tooltip("読み込み時の警告を表示します")
	badge.Children(func() {
		ui.Icon(c, uiIconWarning).Size(14, 14).TextColor(ui.Hex(colorWarn))
		ui.Textf(c, "%d", n).FontSize(fontSizeSmall).Bold().TextColor(ui.Hex(colorWarn))
	})
	if badge.Clicked() {
		a.warningsOpen = true
		c.Invalidate()
	}
}

// replayActions is the bar's right group: the screen's actions as icon-only
// controls named in their Labels and tooltips, but for 書き出し and 分析, whose
// words are painted because the actions need them; those two are the same pill
// as the icons. The order runs from opening things (player, replay, browser) to
// taking things out of the screen (export, analysis) to the two dialogs that
// explain and configure it (help, settings).
func (a *App) replayActions(c *ui.Context, p *replaySession, ladder labelLadder) {
	// プレイヤー opens the detail dialog on the last focused player, or the
	// first alive one.
	if topBarIconButton(c, "player-open", uiIconPlayer, "プレイヤー",
		"選手の詳細を開く (最後にフォーカスした選手、いなければ最初の生存者)").Clicked() {
		a.openPlayerDetail(focusNone)
		c.Invalidate()
	}
	// The picker opens a replay; it is the only control whose words name that
	// verb-object, so it cannot be confused with the back chevron.
	if topBarIconButton(c, "picker-open", uiIconList, "リプレイを開く…",
		"リプレイライブラリを開く (.vrf / JSON)").Clicked() {
		a.openPicker(c, pickerTabLibrary)
	}
	// 共有 publishes the board read-only to a loopback URL (share.go): a
	// second browser follows the host's marks without being able to edit them.
	a.shareControl(c, p)
	a.vodPreviewControl(c, p)
	// 書き出し opens the video-export dialog; it stays disabled while an export
	// runs so the same replay cannot start a second one.
	var exportButton ui.Element
	if a.export.phase.busy() {
		// Disabled while an export runs: a flat neutral face and the reason in
		// the tooltip, not only the theme's half-opacity (F-27).
		exportButton = topBarTextPill(c, "export-open", "書き出し",
			"書き出し中です（進捗は書き出しダイアログ）", false).
			Disabled(true).
			Background(ui.Hex(colorDisabledFill)).
			Border(1, decorativeBorder(0.18))
	} else {
		exportButton = topBarTextPill(c, "export-open", "書き出し",
			"リプレイのマップ画面を MP4 に書き出す", false)
	}
	if exportButton.Clicked() {
		a.SetExportOpen(true)
		c.Invalidate()
	}
	// The accent face marks the open drawer; only one of the two buttons is
	// built, so both are not given the same key. It is a toggle button to
	// assistive technology, pressed while the drawer shows, and its face is the
	// accent outline with the selected fill, never the primary fill that
	// competes with 書き出し (F-41) — the one place the bar uses the accent for a
	// selected control (the rotate icon's accent is a state, not a choice).
	var toggle ui.Element
	if a.drawer.open {
		toggle = topBarTextPill(c, "drawer-toggle", "分析",
			"コーチング分析ドロワーを閉じる", true).
			Role(ui.RoleToggleButton).Checked(true)
	} else {
		toggle = topBarTextPill(c, "drawer-toggle", "分析",
			"コーチング分析ドロワー (仮説・メモ / 戦術分析 / スライド)", false).
			Role(ui.RoleToggleButton).Checked(false)
	}
	if toggle.Clicked() {
		a.drawer.open = !a.drawer.open
		a.saveNativeState()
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
}

// replayTitleBlock is the top bar's title: the coloured source badge, then the
// display title (HUD-1: the user's custom title, else the library's, else
// "map · ラウンド n/N") with the pencil that starts the inline rename (HUD-2).
func (a *App) replayTitleBlock(c *ui.Context, p *replaySession, ladder labelLadder) {
	t := a.theme
	ui.Column(c).Gap(1).Children(func() {
		ui.Row(c).Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			a.sessionSourceBadgeView(c, p)
			if p.titleEditing {
				a.replayTitleEditor(c, p, ladder)
				return
			}
			title := a.replayTitleText(p)
			ui.Text(c, title).FontSize(fontSizeTitle).Bold().TextColor(t.Text).
				SingleLine().Ellipsis("…").MaxWidth(titleMaxWidth(ladder)).
				Tooltip(title)
			// The pencil is the SVG icon set's edit glyph, not the ✎ character
			// whose weight follows the platform font (F-39), in the bar's one
			// icon-only pill.
			edit := topBarIconButton(c, "title-edit", uiIconEdit, "タイトルを変更",
				"タイトルを変更（120 文字まで・Enter で保存・空にすると既定に戻る）")
			if edit.Clicked() {
				a.startReplayTitleEdit(p)
				c.Invalidate()
			}
		})
	})
}

// titleMaxWidth is how wide the top bar's title text may grow at a ladder step:
// the WebView caps .hud-title at min(260px, 24vw) and min(240px, 26vw) at its
// two narrow steps.
func titleMaxWidth(ladder labelLadder) float32 {
	switch ladder {
	case labelMid:
		return 220
	case labelNarrow:
		return 180
	}
	return 260
}

// sourceBadgeView is the replay's source as a coloured badge (HUD-1): the same
// label and colour the library rows use (sourceBadge), named for assistive
// technology and explained in its tooltip.
func (a *App) sessionSourceBadgeView(c *ui.Context, p *replaySession) {
	if p != nil && p.bundle != nil && p.bundle.Provenance.BadgeLabel != "" {
		prov := p.bundle.Provenance
		color := ui.Hex(prov.BadgeColorHex)
		ui.Text(c, prov.BadgeLabel).FontSize(fontSizeMeta).Bold().TextColor(color).
			Padding(2, spaceS).Radius(4).
			Background(color.Alpha(0.14)).Border(1, color.Alpha(0.35)).
			Label("ソース: " + prov.BadgeLabel).
			Tooltip(prov.TooltipJP())
		return
	}
	a.sourceBadgeView(c, p.source)
}

func (a *App) sourceBadgeView(c *ui.Context, source library.ReplaySource) {
	label, color := sourceBadge(source)
	ui.Text(c, label).FontSize(fontSizeMeta).Bold().TextColor(color).
		Padding(2, spaceS).Radius(4).
		Background(color.Alpha(0.14)).Border(1, color.Alpha(0.35)).
		Label("ソース: " + label).
		Tooltip(sourceBadgeDescription(source))
}

// rotateControl is the visible map-rotation control (HUD-14): the ↻ 回転 button
// that turns the map a quarter turn like R. Saying 回転 (rather than 90°)
// keeps it from looking like a piece of match data beside the score. The map shows the rotation,
// so there is no degree read-out painted beside it (F-10); instead the icon
// takes the accent while the map sits off its canonical orientation, and the
// tooltip names the angle it is currently at.
func (a *App) rotateControl(c *ui.Context, p *replaySession) {
	button := topBarIconPill(c, "rotate-map", uiIconRotate, "回転", "マップを 90° 回転",
		rotateTooltip(p), p.userRotation%360 != 0).
		KeyShortcuts(0, ui.KeyR)
	if button.Clicked() {
		p.rotateMap(1)
		c.Invalidate()
	}
}

// rotateTooltip names the rotate control's action and, when the map is turned,
// the angle it is currently at: the value lives in the description rather than
// as a painted read-out, so the state is perceivable without the read-out the
// design audit deleted (F-10).
func rotateTooltip(p *replaySession) string {
	tooltip := "マップを 90° 回転 (R)"
	if deg := p.userRotation % 360; deg != 0 {
		tooltip += fmt.Sprintf("・現在 %d°", deg)
	}
	return tooltip
}

// viewResetControl used to reset zoom, pan and rotation from the top bar's
// state group (F-09). The left tool rail now carries the zoom read-out the
// control resets, so the control lives under that number as toolRailView's
// 表示リセット: one icon, one Label and one tooltip, and no second copy in the
// top bar.

// transportButton builds one fixed-geometry icon transport button: the face is
// the same size whatever the clock or round state, and the words live in the
// Label and tooltip (F-06). disabled keeps the reason in the tooltip, as the
// round steppers did.
func transportButton(c *ui.Context, key any, icon *ui.SVG, label, tooltip, reason string, disabled bool) ui.Element {
	button := ui.Button(c.Key(key), "").
		Size(transportHitSize, transportHitSize).
		Padding(0).
		TextColor(ui.Hex(colorTextMuted)).
		Label(label)
	// A disabled transport step keeps the reason in its tooltip and gains the
	// neutral face, so "at the end of the match" is not carried by half-opacity
	// alone (F-27).
	button = disabledControl(button, disabled, tooltip, reason)
	button.Children(func() {
		ui.Icon(c, icon).Size(16, 16)
	})
	return button
}

// replayTitleText is the title the replay top bar shows, HUD-1's ladder: the
// user's custom title, else the library's generated title, else the
// "map · ラウンド n/N" fallback that always names where the playhead is.
func (a *App) replayTitleText(p *replaySession) string {
	if p == nil {
		return ""
	}
	if summary := a.summary(p.id); summary != nil {
		if custom := strings.TrimSpace(summary.CustomTitle); custom != "" {
			return custom
		}
		if title := strings.TrimSpace(summary.Title); title != "" {
			return title
		}
	}
	if title := strings.TrimSpace(p.title); title != "" && title != p.id {
		return title
	}
	return replayFallbackTitle(p)
}

// replayFallbackTitle is the title HUD-1 falls back to when the replay has no
// custom or library title: the map's name (or リプレイ when the replay has none)
// and the round showing out of how many, as TopHud.tsx's fallbackTitle does.
func replayFallbackTitle(p *replaySession) string {
	name := strings.TrimSpace(p.mapName)
	if name == "" {
		name = "リプレイ"
	}
	round := p.roundNumber
	if round < 1 {
		round = 1
	}
	if p.roundCount > 0 {
		return fmt.Sprintf("%s · ラウンド %d/%d", name, round, p.roundCount)
	}
	return fmt.Sprintf("%s · ラウンド %d", name, round)
}

// replayTitleMaxLen is the inline title editor's character cap, as
// TopHud.tsx's title input has maxLength={120}. The editor enforces it while
// typing and the commit trims a longer draft, so no path writes more.
const replayTitleMaxLen = 120

// replayTitleEditor is the top bar's inline rename field (HUD-2), as
// TopHud.tsx's title input: at most 120 characters, Enter or a blur commits the
// draft, Escape cancels it (replayKeys), and an empty draft clears the custom
// title, restoring the default one.
func (a *App) replayTitleEditor(c *ui.Context, p *replaySession, ladder labelLadder) {
	input := ui.TextInput(c.Key("title-editor"), &p.titleDraft).
		Width(titleMaxWidth(ladder) + 40).MaxLength(replayTitleMaxLen).AutoFocus().
		Label("リプレイのタイトル").
		Placeholder(replayFallbackTitle(p)).
		Tooltip("Enter で保存 / Esc で取消（空にすると既定のタイトルに戻ります）")
	switch {
	case input.Submitted():
		a.commitReplayTitle(p)
		c.Invalidate()
	case input.FocusLeft():
		// A click or Tab away from the field commits, as the WebView input's
		// onBlur does; only an Escape cancels.
		a.commitReplayTitle(p)
		c.Invalidate()
	}
}

// startReplayTitleEdit opens the inline title editor on the custom title in
// force, as TopHud.tsx's pencil starts editing from it.
func (a *App) startReplayTitleEdit(p *replaySession) {
	p.titleEditing = true
	p.titleDraft = ""
	if summary := a.summary(p.id); summary != nil {
		p.titleDraft = summary.CustomTitle
	}
}

// commitReplayTitle closes the editor and asks for the rename the draft names
// when it differs from the custom title in force: the picker's deferred rename
// writes it through pickerAPI.setTitle, patches the library entry and the open
// session's title (which the window title follows), and raises the failure
// toast. An unchanged draft only closes the editor; an empty one clears the
// custom title.
func (a *App) commitReplayTitle(p *replaySession) {
	if !p.titleEditing {
		return
	}
	p.titleEditing = false
	draft := strings.TrimSpace(p.titleDraft)
	if runes := []rune(draft); len(runes) > replayTitleMaxLen {
		// A draft longer than the cap can only come from outside the editor
		// (a stored title another tool wrote); the service never sees it.
		draft = string(runes[:replayTitleMaxLen])
	}
	p.titleDraft = ""
	current := ""
	if summary := a.summary(p.id); summary != nil {
		current = strings.TrimSpace(summary.CustomTitle)
	}
	if draft == current {
		return
	}
	a.picker.pendingRename = &pickerRename{id: p.id, title: draft}
	// The picker's inline notice and error line belong to its dialog; a rename
	// asked for from the replay top bar must not greet the next open with them
	// (applyPending clears them once the rename has applied).
	a.titleRenameFromTopBar = true
}

// cancelReplayTitleEdit closes the editor without touching the title.
func (a *App) cancelReplayTitleEdit(p *replaySession) {
	p.titleEditing = false
	p.titleDraft = ""
}

// armInspection points the keyboard inspection at slot (or disarms it for
// focusNone), so a later F continues from the player the number keys or the HUD
// focused.
func (a *App) armInspection(p *replaySession, slot int) {
	if slot == focusNone {
		p.inspectActive = false
		return
	}
	p.inspectActive, p.inspectSlot = true, slot
}

// inspectNextPlayer moves the keyboard player inspection to the next alive
// player in slot order — forward for dir 1, backward for -1, wrapping at the
// ends — focuses them and shows their tooltip card (HOV-6 / KEY-14), announcing
// the change for screen readers. With nothing inspected yet it starts at the
// first alive player going forward and the last going backward, as
// useHoverTargets.ts's focusNextPlayer does; a player who died since leaves the
// cycle starting over at the first alive one, which is the deliberate native
// difference the audit records.
func (a *App) inspectNextPlayer(c *ui.Context, p *replaySession, dir int) bool {
	slots := p.inspectableSlots()
	if len(slots) == 0 {
		return false
	}
	index := -1
	if p.inspectActive {
		for i, slot := range slots {
			if slot == p.inspectSlot {
				index = i
				break
			}
		}
	}
	var next int
	switch {
	case index >= 0:
		next = (index + dir + len(slots)) % len(slots)
	case dir < 0:
		next = len(slots) - 1
	default:
		next = 0
	}
	slot := slots[next]
	p.inspectActive, p.inspectSlot = true, slot
	p.pendingFocus = slot
	a.lastPlayerSlot = slot
	p.showInspectionCard()
	a.announcePlayerInspection(p, slot)
	c.Invalidate()
	return true
}

// inspectableSlots returns the players the keyboard inspection can reach, in
// slot order: the alive ones, as useHoverTargets.ts's focusNextPlayer filters
// them.
func (p *replaySession) inspectableSlots() []int {
	if p.visual == nil {
		return nil
	}
	slots := make([]int, 0, len(p.visual.order))
	for slot := range p.visual.players {
		pv := &p.visual.players[slot]
		if pv.present && pv.alive {
			slots = append(slots, slot)
		}
	}
	return slots
}

// inspectionTarget is the tooltip card the keyboard inspection shows for slot:
// the same player card the pointer's hover builds (hover.go), anchored at the
// player's current canvas position so the card follows them while the replay
// plays.
func (p *replaySession) inspectionTarget(slot int) (mapHoverTarget, bool) {
	if p.visual == nil || slot < 0 || slot >= len(p.visual.players) {
		return mapHoverTarget{}, false
	}
	pv := &p.visual.players[slot]
	if !pv.present || !pv.alive {
		return mapHoverTarget{}, false
	}
	target := playerHoverTarget(pv)
	if p.mapAsset != nil && p.mapBounds.W > 1 && p.mapBounds.H > 1 {
		vp := newMapViewportZoom(p.mapBounds, p.zoom, p.panX, p.panY)
		if x, y := vp.worldToCanvas(p.mapAsset, p.rotation, pv.x, pv.y); finite(x) && finite(y) {
			target.x, target.y = float32(x), float32(y)
		}
	}
	return target, true
}

// showInspectionCard puts the keyboard-inspected player's card on the map. The
// frame calls it after clearHover when the pointer has left the map, so F's card
// survives the pointer going away and follows the player as the replay plays.
func (p *replaySession) showInspectionCard() {
	if !p.inspectActive {
		return
	}
	target, ok := p.inspectionTarget(p.inspectSlot)
	if !ok {
		return
	}
	p.hover = target
	p.hoverX, p.hoverY = target.x, target.y
	p.hoverSlot = p.inspectSlot
}

// replayControls is the timeline dock: the round outcome tile row (with the six
// display-layer toggles at its right edge), the round's one scrub bar between
// its two end labels, and the transport row with the phase chip, the round
// and clock read-outs and the round, seek and speed controls. The rows share a
// tighter gap than the screen's, and a short window shrinks the smaller rows,
// so the map keeps its room at 960×600.
func (a *App) replayControls(c *ui.Context, p *replaySession, now time.Time) {
	if p.stratBoard != nil {
		a.stratBoardControls(c, p)
		return
	}
	t := a.theme
	hasRounds := p.bundle != nil && len(p.bundle.Rounds) > 0
	// A replay with no rounds (an unreadable bundle) still draws the controls;
	// its readouts show placeholders rather than an empty phase and clock.
	clockText := p.phase.Clock
	if !hasRounds {
		clockText = "--:--"
	}
	dock := ui.Column(c).FillWidth().Gap(4)
	dock.Draw(func(pt *ui.Painter, r ui.Rect) { p.dockBounds = r })
	dock.Children(func() {
		a.roundTiles(c, p, now)
		a.timelineScrub(c, p, now)
		ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			// The phase chip leads the row: the one read-out that is not a
			// time, kept from the read-out row the scrub bar's end labels and
			// playhead clock replaced.
			if hasRounds {
				a.roundPhaseChip(c, p)
			}
			// Round numbers carry no letter prefix: the tiles carry the same
			// numbers, and R is also the rotate key (F-36).
			ui.Textf(c, "%d / %d", p.roundNumber, p.roundCount).FontSize(fontSizeBody).Bold()
			// A replay with rounds shows its phase in the coloured chip of the
			// read-out row below; one without says so here.
			if !hasRounds {
				ui.Text(c, "—").FontSize(fontSizeMeta).TextColor(t.TextMuted)
			}
			ui.Text(c, clockText).FontSize(fontSizeDisplay).Bold().TextColor(t.Accent)
			if label, color := spikeHUDLabel(p); label != "" {
				ui.Text(c, "◈").FontSize(fontSizeSmall).TextColor(color)
				ui.Text(c, label).FontSize(fontSizeMeta).Bold().TextColor(color)
			}
			ui.Spacer(c)
			// The transport is icon-first (F-06): play/pause has one stable
			// face instead of flipping between 再生 and 一時停止, and the round
			// and ±5 s steps are the conventional ⏮/⏭/⏪/⏩ glyphs. The words
			// live in Label and the tooltip, and the disabled reasons stay in
			// the tooltip as before.
			var prevButton, nextButton ui.Element
			if p.bundle != nil && p.roundIndex <= 0 {
				prevButton = transportButton(c, "prev-round", uiIconPrevRound,
					"前のラウンド", "前のラウンドの開始へ", "最初のラウンドです", true)
			} else {
				prevButton = transportButton(c, "prev-round", uiIconPrevRound,
					"前のラウンド", "前のラウンドの開始へ", "", false)
			}
			if p.bundle != nil && p.roundIndex >= len(p.bundle.Rounds)-1 {
				nextButton = transportButton(c, "next-round", uiIconNextRound,
					"次のラウンド", "次のラウンドの開始へ", "最後のラウンドです", true)
			} else {
				nextButton = transportButton(c, "next-round", uiIconNextRound,
					"次のラウンド", "次のラウンドの開始へ", "", false)
			}
			if prevButton.Clicked() {
				a.jumpRound(c, p, now, -1)
			}
			if nextButton.Clicked() {
				a.jumpRound(c, p, now, 1)
			}
			if transportButton(c, "seek-back", uiIconSeekBack,
				"5秒戻る", "5秒戻る (Shift+←)", "", false).Clicked() {
				p.clock.seek(p.clock.T()-seekStepCoarseMs, now)
				p.prepare(p.clock.T())
				c.Invalidate()
			}
			if p.clock.isPlaying() {
				if transportButton(c, "play", uiIconPause, "一時停止", "一時停止 (Space)", "", false).Clicked() {
					p.clock.toggle(now)
					c.Invalidate()
				}
			} else if transportButton(c, "play", uiIconPlay, "再生", "再生 (Space)", "", false).Clicked() {
				p.clock.toggle(now)
				c.Invalidate()
			}
			if transportButton(c, "seek-fwd", uiIconSeekForward,
				"5秒進む", "5秒進む (Shift+→)", "", false).Clicked() {
				p.clock.seek(p.clock.T()+seekStepCoarseMs, now)
				p.prepare(p.clock.T())
				c.Invalidate()
			}
			// Playback speed. The frame-preview timeline offers 0.25x–4x;
			// YouTube's iframe only supports up to 2x, so hide 4x there
			// rather than letting it fight the embed.
			speedLabels := playbackSpeedLabels
			speedTip := "再生速度 (0.25x–4x)"
			if a.vodWebReady(p) {
				speedLabels = webPlaybackSpeedLabels
				speedTip = "再生速度 (0.25x–2x・YouTube)"
				if p.speedText == "4x" {
					p.speedText = "2x"
					p.clock.setSpeed(2, now)
				}
			}
			speedSelect := ui.Select(c.Key("speed"), &p.speedText, speedLabels).
				MinWidth(74).Tooltip(speedTip)
			if speedSelect.Changed() {
				if speed, ok := parseSpeedLabel(p.speedText); ok {
					p.clock.setSpeed(speed, now)
					c.Invalidate()
				}
			}
		})
	})
}

// roundPhaseChip is the WebView timeline's phase chip (TML-15,
// TimelineBar.tsx:1140-1151), in its PHASE_SHORT wording: 購入 / ラウンド中 /
// 設置 / ポスト. It is not a time read-out, so it stays beside the round number
// and the clock now that the scrub bar carries the elapsed time itself.
func (a *App) roundPhaseChip(c *ui.Context, p *replaySession) {
	phase := roundPhaseShortLabel(p.phase.Phase)
	phaseColor := ui.Hex(roundPhaseColorHex(p.phase.Phase))
	ui.Text(c, phase).FontSize(fontSizeMeta).Bold().Padding(2, spaceS).Radius(4).
		TextColor(phaseColor).Background(phaseColor.Alpha(0.14)).
		Border(1, phaseColor.Alpha(0.35)).
		Tooltip("現在のフェーズ")
}

// spikeHUDLabel is the spike readout beside the clock: the plant site while
// the spike ticks, or how the round's spike ended.
func spikeHUDLabel(p *replaySession) (string, ui.Color) {
	if p.visual == nil {
		return "", ui.Color{}
	}
	sp := &p.visual.spike
	switch sp.status {
	case replay.SpikeStatusPlanted:
		label := "スパイク"
		if sp.site != "" {
			label += " " + sp.site
		}
		return label, ui.Hex(colorDanger)
	case replay.SpikeStatusDefused:
		return "スパイク解除", ui.Hex(colorSpikeDefused)
	case replay.SpikeStatusExploded:
		return "スパイク爆発", ui.Hex(colorSpikeExploded)
	}
	return "", ui.Color{}
}

// jumpRound seeks to the reset of the round delta rounds away from the one
// showing, so 前R and 次R step round by round. The [ and ] keys and the
// palette's round commands go through it too, so they all arrive at the same
// place; an explicit jump announces where it landed (shell_a11y.go), while
// playback crossing a round boundary does not.
func (a *App) jumpRound(c *ui.Context, p *replaySession, now time.Time, delta int) {
	if p.bundle == nil || len(p.bundle.Rounds) == 0 {
		return
	}
	index := p.roundIndex + delta
	if index < 0 {
		index = 0
	}
	if index >= len(p.bundle.Rounds) {
		index = len(p.bundle.Rounds) - 1
	}
	before := p.roundIndex
	p.clock.seek(float64(p.bundle.Rounds[index].ResetMs), now)
	p.prepare(p.clock.T())
	if p.roundIndex != before {
		a.announceRoundSeek(p)
	}
	c.Invalidate()
}
