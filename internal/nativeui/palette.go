package nativeui

// The command palette: the Zed-style quick action surface opened with
// Ctrl/Cmd+K or Ctrl/Cmd+Shift+P (and by the title bar's single shortcut
// button).
//
// It is a ui.Modal, so it layers above the screen and above an open dialog (the
// modal built last is the one on top, and Escape closes it first), takes the
// keyboard focus to its search field, keeps Tab inside it, and gives the focus
// back to the control that opened it when it closes (docs/ui/overlays.md).
// Opening it is a state change, not a view side effect: the shortcut and the
// buttons call openPalette, and the palette's own actions run on the frame
// after the key that chose them (pendingRun), so a frame never builds half of
// one screen and half of another.
//
// The search field is a ui.TextInput, not a ui.SearchField: a search field
// takes Escape to clear its text while it holds any, and the palette's Escape
// always closes it. The text input is still a search box to assistive
// technology (Search()), its options are a list box whose selected option the
// input points at (ActiveDescendant), and the arrows/Enter are taken by the
// input's OnTextKey so they never move the caret instead.
//
// The actions are built per frame from the app's state (paletteActions): a
// command that does not apply to the current screen is not listed, e.g. 再生 /
// 一時停止 on the library screen. Rows show the shortcut the app really
// handles, in the same words as help.go.

import (
	"runtime"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

const (
	// paletteMaxWidth is the widest the panel grows; the modal itself keeps it
	// clear of the window's edges.
	paletteMaxWidth = 560
	// paletteRowHeight is one command row's height, in DIPs.
	paletteRowHeight = 30
	// paletteMaxListHeight caps the scrolling list, and paletteMinListHeight
	// keeps it usable in a very short window.
	paletteMaxListHeight = 360
	paletteMinListHeight = 120
	// paletteSearchRowHeight is the search field's row in the layout.
	paletteSearchRowHeight = 34
	// paletteListReserve is the room the panel's padding, the search row, its
	// chip, the footer and the gaps take from the window height, so the list is
	// as tall as what is left.
	paletteListReserve = 220
)

// paletteState is the command palette's state: whether it is open, what has
// been typed, which row the arrows are on, its scroll position, and the
// changes a key asked for between frames, applied at the start of the next
// build (OnTextKey runs where the frame's elements are no longer valid).
type paletteState struct {
	open bool
	// query is the search text; opening the palette clears it.
	query string
	// selected is the index into the filtered action list the arrows moved
	// to, and Enter runs.
	selected int
	// scroll keeps the list's position across frames (TrackScroll).
	scroll ui.ScrollState
	// selectionMoved has the next build scroll the selected row into view,
	// without fighting the user's own wheel scrolling on other frames.
	selectionMoved bool
	// pendingRun is the id of the action a key chose; pendingClose is an
	// Escape (or a close) a key asked for.
	pendingRun   string
	pendingClose bool
}

// paletteAction is one command the palette lists and runs.
type paletteAction struct {
	// id names the action across frames (pendingRun).
	id string
	// label is the row's text, and what the search matches.
	label string
	// keys is the shortcut the app handles for the action, in the help's
	// words, or "" when it has none.
	keys string
	// keywords are extra search words (English, romaji) so "export" finds
	// 書き出し and "layer" レイヤー.
	keywords string
	// run performs the action, with the frame's context for Invalidate and
	// the dialog helpers that take it.
	run func(a *App, c *ui.Context)
}

// paletteKeyHint formats one shortcut chord for the palette's rows the way the
// desktop writes it: ⌘O on macOS, Ctrl+O elsewhere.
func paletteKeyHint(key string) string {
	if runtime.GOOS == "darwin" {
		return "⌘" + key
	}
	return "Ctrl+" + key
}

// SetPaletteOpen opens or closes the command palette without a click, for
// tests and the desktop integration. Opening it leaves every other dialog as
// it is: the palette is built above them (see View), so the screen keeps them
// behind its dimmed backdrop, and Escape closes the palette before them.
func (a *App) SetPaletteOpen(open bool) {
	p := &a.palette
	if open {
		if !p.open {
			p.query = ""
			p.selected = 0
			p.scroll = ui.ScrollState{}
			p.selectionMoved = true
		}
		p.pendingRun, p.pendingClose = "", false
		p.open = true
		return
	}
	a.closePalette()
}

// openPalette opens the palette from a button or shortcut, and asks for a
// frame. It is idempotent: the palette is already open, nothing changes.
func (a *App) openPalette(c *ui.Context) {
	if a.palette.open {
		return
	}
	a.SetPaletteOpen(true)
	c.Invalidate()
}

// closePalette clears the palette and what only makes sense while it shows.
func (a *App) closePalette() {
	p := &a.palette
	p.open = false
	p.query = ""
	p.selected = 0
	p.scroll = ui.ScrollState{}
	p.selectionMoved = false
	p.pendingRun = ""
	p.pendingClose = false
}

// paletteModal builds the palette above every screen and dialog. It runs the
// action a key chose before building, so the frame that follows the key shows
// the result rather than the palette.
func (a *App) paletteModal(c *ui.Context) {
	p := &a.palette
	if p.pendingClose {
		a.closePalette()
	}
	if p.pendingRun != "" {
		id := p.pendingRun
		a.closePalette()
		a.runPaletteAction(c, id)
		c.Invalidate()
		return
	}
	if !p.open {
		return
	}
	w, h := c.Size()
	panelW := w - 48
	if panelW > paletteMaxWidth {
		panelW = paletteMaxWidth
	}
	if panelW < 280 {
		panelW = 280
	}
	actions := a.filteredPaletteActions()
	// The list is as tall as its rows up to a cap, so a filtered palette
	// shrinks to what it shows instead of keeping an empty page; it keeps a
	// minimum room for the "no command" message and never outgrows the window.
	listH := float32(len(actions))*paletteRowHeight + 2
	if listH > paletteMaxListHeight {
		listH = paletteMaxListHeight
	}
	minH := float32(paletteMinListHeight)
	if len(actions) > 0 {
		minH = 3 * paletteRowHeight
	}
	if listH < minH {
		listH = minH
	}
	if available := h - paletteListReserve; listH > available {
		listH = available
	}
	if listH < 80 {
		listH = 80
	}
	if len(actions) == 0 {
		p.selected = -1
	} else {
		if p.selected < 0 {
			p.selected = 0
		}
		if p.selected >= len(actions) {
			p.selected = len(actions) - 1
		}
	}
	if p.selectionMoved {
		p.selectionMoved = false
		a.scrollPaletteSelectionIntoView(listH)
	}

	panel := appModal(c, &p.open, func() {
		t := a.theme
		ui.Column(c).Width(panelW).Gap(spaceS).Padding(spaceS).
			Background(ui.Hex(colorPalettePanel)).Radius(10).
			Border(1, ui.Hex(colorBorderDecorative).Alpha(0.22)).Children(func() {
			// The search row, with the Escape chip the palette's own Escape
			// takes before the text input's clear.
			search := ui.Row(c).FillWidth().Height(paletteSearchRowHeight).
				Padding(0, spaceS).Gap(spaceXS).AlignItems(ui.Center).
				Background(ui.Hex(colorBGCard)).Radius(6).
				Border(1, ui.Hex(colorBorderDecorative).Alpha(0.16))
			var searchInput, selectedRow ui.Element
			hasSelectedRow := false
			search.Children(func() {
				// No AutoFocus: ui.Modal moves the keyboard into the palette on
				// its first focusable element (this input) after it has recorded
				// the control the focus returns to, while an AutoFocus here would
				// make the palette itself the recorded opener and the button that
				// opened it would not get the focus back (see dialogHeader's note).
				searchInput = ui.TextInput(c, &p.query).Grow(1).
					Placeholder("コマンドを検索…").Label("コマンド検索").Search()
				searchInput.OnTextKey(func(k ui.TextKey) bool { return a.paletteTextKey(k) })
				if searchInput.Changed() {
					p.selected = 0
					p.selectionMoved = true
					p.scroll.Y = 0
				}
				ui.Text(c, "Esc").FontSize(fontSizeMeta).TextColor(t.TextMuted).
					Padding(2, spaceS).Radius(4).
					Background(ui.Hex(colorBGPanel)).
					Border(1, ui.Hex(colorBorderDecorative).Alpha(0.20)).
					AccessHidden(true)
			})
			// The scrolling list of matching commands.
			if len(actions) == 0 {
				ui.Column(c).FillWidth().Height(listH).
					Justify(ui.Center).AlignItems(ui.Center).Gap(4).
					Role(ui.RoleStatus).Children(func() {
					ui.Text(c, "一致するコマンドがありません").FontSize(fontSizeSmall).
						TextColor(t.TextMuted)
					ui.Text(c, "別の言葉で検索するか、Esc で閉じます").FontSize(fontSizeSmall).
						TextColor(t.TextMuted)
				})
			} else {
				area := ui.Scroll(c).FillWidth().Height(listH).TrackScroll(&p.scroll)
				area.Children(func() {
					ui.Column(c).FillWidth().Gap(1).Role(ui.RoleListBox).Label("コマンド").
						Children(func() {
							for i := range actions {
								action := actions[i]
								selected := i == p.selected
								row := ui.Row(c).FillWidth().Height(paletteRowHeight).
									Padding(0, spaceS).Gap(spaceS).AlignItems(ui.Center).
									Radius(4).Role(ui.RoleOption).Checked(selected)
								hovered := row.Hovered()
								switch {
								case selected:
									row.Background(ui.Hex(colorPaletteSelected)).
										Border(1, ui.Hex(colorAccent).Alpha(0.45))
								case hovered:
									row.Background(ui.Hex(colorBGHover))
								}
								row.Children(func() {
									ui.Text(c, action.label).FontSize(fontSizeSmall).
										TextColor(t.Text).SingleLine().Grow(1)
									if action.keys != "" {
										ui.Text(c, action.keys).FontSize(fontSizeMeta).
											TextColor(t.TextMuted).Padding(2, spaceS).Radius(4).
											Background(ui.Hex(colorBGCard)).
											Border(1, ui.Hex(colorBorderDecorative).Alpha(0.20))
									}
								})
								if selected {
									selectedRow, hasSelectedRow = row, true
								}
								if row.Clicked() {
									p.selected = i
									a.paletteRunClicked(c, action.id)
								}
							}
						})
				})
			}
			// The rows exist now: name the highlighted one to the input, as a
			// list box's active descendant.
			if hasSelectedRow {
				searchInput.ActiveDescendant(selectedRow)
			}
		})
	})
	// Name the dialog for assistive technology: it is the topmost modal, and a
	// screen reader reads "コマンドパレット, dialog" as it takes the focus.
	panel.Label("コマンドパレット")
	// The backdrop click and the Escape ui.Modal handles itself close it
	// without the search field seeing them: reset the transient state for the
	// next open, after the modal's build.
	if !p.open {
		a.closePalette()
	}
}

// paletteRunClicked runs a command the pointer chose. It runs at once, like
// every other button in the app: the dialog or screen the command opens is
// built on the next frame, which Invalidate asks for.
func (a *App) paletteRunClicked(c *ui.Context, id string) {
	a.closePalette()
	a.runPaletteAction(c, id)
	c.Invalidate()
}

// runPaletteAction performs one action by id, if the current state still has
// it (a screen change can drop a command between the key and the frame).
func (a *App) runPaletteAction(c *ui.Context, id string) {
	for _, action := range a.paletteActions() {
		if action.id == id {
			action.run(a, c)
			return
		}
	}
}

// paletteTextKey handles the keys the palette takes before its search field:
// the arrows move the highlighted command, Enter runs it, and Escape closes
// the palette (a ui.SearchField's Escape would only clear the query). Typing,
// Tab and the caret keys are left to the input.
func (a *App) paletteTextKey(k ui.TextKey) bool {
	p := &a.palette
	switch k.Key {
	case ui.KeyEscape:
		p.pendingClose = true
		return true
	case ui.KeyEnter:
		if id := a.paletteSelectedActionID(); id != "" {
			p.pendingRun = id
		}
		return true
	case ui.KeyUp:
		a.movePaletteSelection(-1)
		return true
	case ui.KeyDown:
		a.movePaletteSelection(1)
		return true
	case ui.KeyPageUp:
		a.movePaletteSelection(-5)
		return true
	case ui.KeyPageDown:
		a.movePaletteSelection(5)
		return true
	}
	return false
}

// movePaletteSelection moves the highlighted row by delta, clamped to the
// filtered list, and has the next build keep it in view.
func (a *App) movePaletteSelection(delta int) {
	p := &a.palette
	actions := a.filteredPaletteActions()
	if len(actions) == 0 {
		p.selected = -1
		return
	}
	next := p.selected + delta
	if next < 0 {
		next = 0
	}
	if next >= len(actions) {
		next = len(actions) - 1
	}
	p.selected = next
	p.selectionMoved = true
}

// paletteSelectedActionID is the id of the highlighted command, or "" when the
// filter matched none.
func (a *App) paletteSelectedActionID() string {
	actions := a.filteredPaletteActions()
	p := &a.palette
	if p.selected < 0 || p.selected >= len(actions) {
		return ""
	}
	return actions[p.selected].id
}

// scrollPaletteSelectionIntoView sets the list's offset so the highlighted row
// shows, called only after the keyboard moved the selection.
func (a *App) scrollPaletteSelectionIntoView(listH float32) {
	p := &a.palette
	if p.selected < 0 {
		return
	}
	top := float32(p.selected) * paletteRowHeight
	bottom := top + paletteRowHeight
	y := p.scroll.Y
	if top < y {
		y = top
	}
	if bottom > y+listH {
		y = bottom - listH
	}
	if y < 0 {
		y = 0
	}
	p.scroll.Y = y
}

// filteredPaletteActions is the command list the palette shows now: every
// command the current state has, filtered by the query's words (all of them
// must appear in the label or its keywords).
func (a *App) filteredPaletteActions() []paletteAction {
	actions := a.paletteActions()
	query := strings.TrimSpace(strings.ToLower(a.palette.query))
	if query == "" {
		return actions
	}
	tokens := strings.Fields(query)
	out := make([]paletteAction, 0, len(actions))
	for _, action := range actions {
		if paletteActionMatches(action, tokens) {
			out = append(out, action)
		}
	}
	return out
}

// paletteActionMatches reports whether every word of the query appears in the
// action's label or keywords.
func paletteActionMatches(action paletteAction, tokens []string) bool {
	haystack := strings.ToLower(action.label + " " + action.keywords)
	for _, token := range tokens {
		if !strings.Contains(haystack, token) {
			return false
		}
	}
	return true
}

// paletteActions is every command the palette offers in the current state, in
// the order it lists them: the app-wide ones first, then the replay's, then
// the display toggles.
func (a *App) paletteActions() []paletteAction {
	actions := []paletteAction{
		{
			id:       "open-library",
			label:    "ライブラリを開く",
			keywords: "library replays picker 一覧 検索",
			run: func(a *App, c *ui.Context) {
				a.openPicker(c, pickerTabLibrary)
			},
		},
		{
			id:       "import-json",
			label:    "JSON を取り込む",
			keys:     paletteKeyHint("O"),
			keywords: "import json 読み込み 取込",
			run: func(a *App, c *ui.Context) {
				if a.importJSON != nil {
					a.importJSON(c)
				}
			},
		},
		{
			id:       "open-import",
			label:    "取り込み画面を開く",
			keywords: "import 取り込み vrf vlr vod json",
			run: func(a *App, c *ui.Context) {
				a.openPicker(c, pickerTabImport)
			},
		},
		{
			id:       "open-recent",
			label:    "最近のリプレイを開く",
			keywords: "open recent last replay 最近 現在 開く",
			run: func(a *App, _ *ui.Context) {
				if id := a.mostRecentReplayID(); id != "" {
					a.pendingOpen = id
				}
			},
		},
		{
			// The replay and library screens build their browser-viewer button
			// only on the wide ladder, where the wrapping top bar has room
			// (UI-1); the palette is how the action stays reachable at 960.
			id:       "open-web-ui",
			label:    "ブラウザ版を開く",
			keywords: "web ui browser wasm ブラウザ 共有 share ブラウザ版",
			run: func(a *App, _ *ui.Context) {
				a.openWebUI()
			},
		},
		{
			id:       "settings",
			label:    "設定を開く",
			keywords: "settings preferences 設定 環境 レイヤー アイコン",
			run: func(a *App, _ *ui.Context) {
				a.SetSettingsOpen(true)
			},
		},
		{
			id:       "help",
			label:    "ヘルプを開く",
			keys:     "?",
			keywords: "help shortcuts ヘルプ ショートカット キーボード keys",
			run: func(a *App, _ *ui.Context) {
				a.SetHelpOpen(true)
			},
		},
	}
	if a.screen == screenReplay && a.rep != nil {
		actions = append(actions, a.replayPaletteActions()...)
	}
	actions = append(actions, a.layerPaletteActions()...)
	actions = append(actions, a.iconSizePaletteActions()...)
	return actions
}

// replayPaletteActions is the replay screen's commands: playback, rounds, the
// view, the panels and the clipboard.
func (a *App) replayPaletteActions() []paletteAction {
	p := a.rep
	actions := make([]paletteAction, 0, 12)
	if p.bundle != nil {
		playing := p.clock.isPlaying()
		label := "再生"
		if playing {
			label = "一時停止"
		}
		actions = append(actions, paletteAction{
			id:       "play-pause",
			label:    label,
			keys:     "Space",
			keywords: "play pause playback 再生 一時停止",
			run: func(a *App, c *ui.Context) {
				if rep := a.rep; rep != nil {
					rep.clock.toggle(c.Now())
				}
			},
		})
		actions = append(actions,
			paletteAction{
				id:       "prev-round",
				label:    "前のラウンドへ",
				keys:     "[",
				keywords: "prev previous round 前 ラウンド",
				run: func(a *App, c *ui.Context) {
					if rep := a.rep; rep != nil {
						a.jumpRound(c, rep, c.Now(), -1)
					}
				},
			},
			paletteAction{
				id:       "next-round",
				label:    "次のラウンドへ",
				keys:     "]",
				keywords: "next round 次 ラウンド",
				run: func(a *App, c *ui.Context) {
					if rep := a.rep; rep != nil {
						a.jumpRound(c, rep, c.Now(), 1)
					}
				},
			})
	}
	actions = append(actions,
		paletteAction{
			id:       "reset-view",
			label:    "表示をリセット",
			keywords: "reset view zoom pan rotation 表示 リセット ズーム パン 回転",
			run: func(a *App, c *ui.Context) {
				if rep := a.rep; rep != nil {
					rep.resetView()
					c.Invalidate()
				}
			},
		},
		paletteAction{
			id:       "rotate-map",
			label:    "マップを 90° 回転",
			keys:     "R",
			keywords: "rotate map 回転",
			run: func(a *App, c *ui.Context) {
				if rep := a.rep; rep != nil {
					rep.rotateMap(1)
					c.Invalidate()
				}
			},
		},
		paletteAction{
			id:       "player-detail",
			label:    "プレイヤー詳細を開く",
			keywords: "player detail 選手 プレイヤー",
			run: func(a *App, _ *ui.Context) {
				a.openPlayerDetail(focusNone)
			},
		},
	)
	drawerLabel := "分析ドロワーを開く"
	if a.drawer.open {
		drawerLabel = "分析ドロワーを閉じる"
	}
	actions = append(actions, paletteAction{
		id:       "drawer-toggle",
		label:    drawerLabel,
		keywords: "drawer coach analysis 分析 ドロワー 仮説",
		run: func(a *App, _ *ui.Context) {
			a.drawer.open = !a.drawer.open
			a.saveNativeState()
		},
	})
	if !a.export.phase.busy() {
		actions = append(actions, paletteAction{
			id:       "export",
			label:    "書き出し…",
			keywords: "export video mp4 書き出し 動画",
			run: func(a *App, _ *ui.Context) {
				a.SetExportOpen(true)
			},
		})
	}
	if p.bundle != nil && len(p.bundle.Warnings) > 0 {
		actions = append(actions, paletteAction{
			id:       "warnings",
			label:    "読み込み警告を表示（" + strconv.Itoa(len(p.bundle.Warnings)) + "）",
			keywords: "warnings 警告",
			run: func(a *App, _ *ui.Context) {
				a.warningsOpen = true
			},
		})
	}
	actions = append(actions,
		paletteAction{
			id:       "copy-replay-id",
			label:    "現在のリプレイIDをコピー",
			keywords: "copy id clipboard コピー ID",
			run: func(a *App, _ *ui.Context) {
				rep := a.rep
				if rep == nil {
					return
				}
				if a.copyText != nil {
					a.copyText(rep.id)
				}
				a.notifyInfo("リプレイIDをコピーしました", rep.id)
			},
		},
		paletteAction{
			id:       "close-replay",
			label:    "ライブラリに戻る",
			keys:     "Esc",
			keywords: "close back library 閉じる 戻る ライブラリ",
			run: func(a *App, _ *ui.Context) {
				a.pendingClose = true
			},
		},
	)
	return actions
}

// layerPaletteActions is the display layer toggles as commands, named after
// the timeline dock's layer toggles (settings.go), each showing whether it turns
// the layer on or off.
func (a *App) layerPaletteActions() []paletteAction {
	type layer struct {
		id       string
		name     string
		keywords string
		value    *bool
	}
	layers := []layer{
		{"layer-vision", "視界コーン", "vision cone 視界", &a.settings.layers.showVision},
		{"layer-walls", "壁遮蔽", "walls occlusion 壁 遮蔽", &a.settings.layers.wallOcclusion},
		{"layer-abilities", "アビリティ・地面効果・ドア", "abilities doors アビリティ ドア", &a.settings.layers.showAbilities},
		{"layer-tracers", "トレーサー", "tracers 弾道", &a.settings.layers.showTracers},
		{"layer-trails", "移動トレイル", "trails 軌跡", &a.settings.layers.showTrails},
		{"layer-callouts", "コールアウト", "callouts 地名", &a.settings.layers.showCallouts},
		{"layer-killfeed", "キルフィード", "killfeed キルフィード", &a.settings.layers.showKillFeed},
		{"layer-hpbars", "HP表示", "hp bars HP bar arc HP表示", &a.settings.layers.showHPBars},
	}
	actions := make([]paletteAction, 0, len(layers))
	for _, spec := range layers {
		value := spec.value
		name := spec.name
		label := "レイヤー: " + name + "を表示"
		if *value {
			label = "レイヤー: " + name + "を非表示"
		}
		actions = append(actions, paletteAction{
			id:       spec.id,
			label:    label,
			keywords: "layer toggle " + spec.keywords,
			run: func(a *App, c *ui.Context) {
				*value = !*value
				a.displaySettingsChanged()
				c.Invalidate()
			},
		})
	}
	return actions
}

// iconSizePaletteActions is the icon-scale commands: one step up or down for
// each scale, and the reset to 100 %.
func (a *App) iconSizePaletteActions() []paletteAction {
	step := func(delta float64) func(a *App, c *ui.Context) {
		return func(a *App, c *ui.Context) {
			a.setPlayerIconScale(a.playerIconScale() + delta)
			c.Invalidate()
		}
	}
	abilityStep := func(delta float64) func(a *App, c *ui.Context) {
		return func(a *App, c *ui.Context) {
			a.setAbilityIconScale(a.abilityIconScale() + delta)
			c.Invalidate()
		}
	}
	return []paletteAction{
		{
			id:       "icon-player-bigger",
			label:    "プレイヤーアイコンを拡大",
			keywords: "icon size bigger player アイコン サイズ 拡大",
			run:      step(iconScaleStep),
		},
		{
			id:       "icon-player-smaller",
			label:    "プレイヤーアイコンを縮小",
			keywords: "icon size smaller player アイコン サイズ 縮小",
			run:      step(-iconScaleStep),
		},
		{
			id:       "icon-ability-bigger",
			label:    "アビリティアイコンを拡大",
			keywords: "icon size bigger ability アイコン サイズ 拡大",
			run:      abilityStep(iconScaleStep),
		},
		{
			id:       "icon-ability-smaller",
			label:    "アビリティアイコンを縮小",
			keywords: "icon size smaller ability アイコン サイズ 縮小",
			run:      abilityStep(-iconScaleStep),
		},
		{
			id:       "icon-reset",
			label:    "アイコンサイズをリセット（100%）",
			keywords: "icon size reset アイコン サイズ リセット",
			run: func(a *App, c *ui.Context) {
				a.setPlayerIconScale(1)
				a.setAbilityIconScale(1)
				c.Invalidate()
			},
		},
	}
}

// mostRecentReplayID is the replay 最近のリプレイを開く opens: the last one the
// app had open when the library still has it, else the library's first row.
func (a *App) mostRecentReplayID() string {
	if id := strings.TrimSpace(a.lastReplayID); id != "" && a.summary(id) != nil {
		return id
	}
	if len(a.items) > 0 {
		return a.items[0].ID
	}
	return ""
}
