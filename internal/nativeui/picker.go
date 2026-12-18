package nativeui

// The unified replay library picker: a ui.Modal with a ライブラリ tab (the
// searchable, sortable replay list with per-row actions) and a 取り込み tab (the
// VLR.gg / VOD, .vrf, JSON and job ingest paths, see picker_import.go). The
// WebView counterpart is src/components/ReplayPickerModal.tsx.
//
// The dialog is sized by the window: its content is as wide as the window minus
// the modal's own margins (up to pickerMaxWidth) and its scroll area takes the
// remaining height, so it stays usable at the 960×600 minimum window and at
// 1100×780. Every action that changes the library stays deferred to the next
// frame's applyPending (see pickerApplyOps), like the rest of the app's input
// handling.

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/library"
)

// pickerModal builds the dialog while the picker is open. ui.Modal dismisses it
// on Escape or a click on the dimmed window; Dismissed tells us so the transient
// state resets the same way the 閉じる button resets it.
func (a *App) pickerModal(c *ui.Context) {
	if !a.picker.open {
		return
	}
	p := &a.picker
	if a.focusSearchRequested && p.tab != pickerTabLibrary {
		p.tab = pickerTabLibrary
		c.Invalidate()
	}
	modal := appModal(c, &p.open, func() {
		w, h := c.Size()
		panelW := float32(math.Min(float64(w)-88, pickerMaxWidth))
		if panelW < 260 {
			panelW = w - 48
		}
		bodyH := h - pickerChromeHeight
		if bodyH < pickerMinBodyHeight {
			bodyH = pickerMinBodyHeight
		}
		ui.Column(c).Width(panelW).Gap(spaceS).Children(func() {
			a.pickerHeader(c)
			body := ui.Column(c).FillWidth().Height(bodyH).Gap(spaceS)
			body.Children(func() {
				if p.tab == pickerTabImport {
					a.pickerImportBody(c)
				} else {
					a.pickerLibraryBody(c)
				}
			})
		})
	})
	if modal.Dismissed() {
		a.pickerDismissed()
	}
}

// pickerHeader is the dialog title, subtitle, the 閉じる button and the tabs.
func (a *App) pickerHeader(c *ui.Context) {
	p := &a.picker
	t := a.theme
	ui.Row(c).FillWidth().Gap(spaceS).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Gap(2).Grow(1).Children(func() {
			ui.Text(c, "統合リプレイライブラリ").FontSize(fontSizeHeading).Bold().TextColor(t.Text)
		})
		closeButton(c, "picker-close", "", false, func() { a.dismissPicker(c) })
	})
	tabs := ui.Tabs(c, &p.tab,
		fmt.Sprintf("ライブラリ (%d)", len(a.items)),
		"取り込み",
	)
	if tabs.Changed() && p.tab == pickerTabImport {
		// Opening the import tab rescans the local .vrf list, as the WebView
		// picker does when its import tab mounts.
		p.vrfScanPending = true
	}
	decorativeRule(c)
}

// pickerLibraryBody is the ライブラリ tab: the source filters, the search field,
// the sort buttons, the counts and the scrollable replay rows.
func (a *App) pickerLibraryBody(c *ui.Context) {
	p := &a.picker
	t := a.theme
	all, v2t, vlrr, imported := pickerSourceCounts(a.items)
	visible := a.pickerVisibleItems()

	// Source filter buttons, as the WebView's chips: すべて / v2t VOD / vlrr VRF
	// / インポート, each with its count.
	ui.Row(c).FillWidth().Gap(4).Wrap().AlignItems(ui.Center).Children(func() {
		a.pickerFilterChip(c, "", fmt.Sprintf("すべて (%d)", all))
		a.pickerFilterChip(c, library.SourceV2T, fmt.Sprintf("VOD (%d)", v2t))
		a.pickerFilterChip(c, library.SourceVLRR, fmt.Sprintf("VRF (%d)", vlrr))
		a.pickerFilterChip(c, library.SourceImported, fmt.Sprintf("インポート (%d)", imported))
	})

	// Search, the 再読込 action and — only while a query is typed — how many rows
	// the search matched. With no query the filter chips' counts already say how
	// many replays there are.
	ui.Row(c).FillWidth().Gap(spaceS).AlignItems(ui.Center).Children(func() {
		search := ui.SearchField(c, &p.search).Label("リプレイを検索").
			Tooltip("マップ・ID・選手名で検索 (Ctrl+F / /)").
			Placeholder("マップ・ID・選手名で検索").AutoFocus().Grow(1)
		if a.focusSearchRequested {
			search.Focus()
			a.focusSearchRequested = false
		}
		if strings.TrimSpace(p.search) != "" {
			ui.Textf(c, "%d 件", len(visible)).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		}
		if ui.Button(c.Key("picker-reload"), "再読込").Tooltip("ライブラリを読み直す").Clicked() {
			a.pendingReload = true
			c.Invalidate()
		}
	})

	// One sort select and one direction toggle instead of five buttons for a
	// four-key × two-direction space (F-24).
	a.pickerSortControls(c)

	if p.err != "" {
		ui.Text(c, p.err).FontSize(fontSizeMeta).TextColor(t.Danger).FillWidth()
	}
	if p.notice != "" {
		ui.Text(c, p.notice).FontSize(fontSizeMeta).TextColor(t.Success).FillWidth()
	}

	list := ui.Scroll(c).Grow(1).Scrollbars(true)
	list.TrackScroll(&p.scroll[pickerTabLibrary])
	list.Children(func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			if len(visible) == 0 {
				ui.Text(c, "一致するリプレイがありません。「取り込み」タブから VLR.gg / VOD・.vrf・JSON を追加できます。").
					FontSize(fontSizeMeta).TextColor(t.TextMuted)
				return
			}
			for i := range visible {
				a.pickerRow(c, visible[i])
			}
		})
	})
}

// pickerFilterChip is one source filter button; the chosen one is prominent.
func (a *App) pickerFilterChip(c *ui.Context, source library.ReplaySource, label string) {
	p := &a.picker
	var button ui.Element
	if p.filter == source {
		button = ui.PrimaryButton(c.Key(pickerKey{"filter", string(source)}), label)
	} else {
		button = ui.Button(c.Key(pickerKey{"filter", string(source)}), label)
	}
	if button.Clicked() {
		p.filter = source
		c.Invalidate()
	}
}

// pickerSortControls is the library list's sort row (F-24): one select for the
// four keys and one ↑/↓ toggle for the direction. The selected key's natural
// direction (newest/most first, names ascending) is restored when the key
// changes; the toggle then flips it. The row is icon+select, not five text
// buttons.
func (a *App) pickerSortControls(c *ui.Context) {
	p := &a.picker
	t := a.theme
	if !p.sortInit {
		p.sortField = pickerSortFieldUpdated
		p.sortDesc = p.sortField.defaultDescending()
		p.sortInit = true
	}
	ui.Row(c).FillWidth().Gap(spaceS).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "並び順").FontSize(fontSizeMeta).TextColor(t.TextMuted)
		p.sortText = pickerSortFieldLabels[p.sortField]
		selectWidget := ui.Select(c.Key("picker-sort"), &p.sortText, pickerSortFieldLabels[:]).
			MinWidth(120).Label("並び順").Tooltip("並び順のキー")
		if selectWidget.Changed() {
			for i, label := range pickerSortFieldLabels {
				if p.sortText == label {
					p.sortField = pickerSortField(i)
					p.sortDesc = p.sortField.defaultDescending()
					break
				}
			}
			c.Invalidate()
		}
		a.sortDirectionToggle(c, "picker-sort-dir", &p.sortDesc)
		ui.Spacer(c)
	})
}

// sortDirectionToggle is the one direction control the two sorts share: an ↑/↓
// arrow whose Label names the toggle and whose tooltip names the state, instead
// of a second set of buttons per sort key (F-24).
func (a *App) sortDirectionToggle(c *ui.Context, key string, desc *bool) {
	icon := uiIconSortAsc
	state := "昇順"
	next := "降順"
	if *desc {
		icon = uiIconSortDesc
		state, next = "降順", "昇順"
	}
	button := ui.Button(c.Key(key), "").Size(hitSize, hitSize).Padding(0).
		Label("昇順/降順を切り替え").
		Tooltip("現在: " + state + "（クリックで" + next + "）")
	button.Children(func() {
		ui.Icon(c, icon).Size(15, 15)
	})
	if button.Clicked() {
		*desc = !*desc
		c.Invalidate()
	}
}

// pickerVisibleItems is the list the ライブラリ tab shows: filtered then sorted.
func (a *App) pickerVisibleItems() []library.ReplaySummary {
	if !a.picker.sortInit {
		a.picker.sortField = pickerSortFieldUpdated
		a.picker.sortDesc = a.picker.sortField.defaultDescending()
		a.picker.sortInit = true
	}
	return sortPickerReplays(
		filterPickerReplays(a.items, a.picker.search, a.picker.filter),
		a.picker.sortField,
		a.picker.sortDesc,
	)
}

// pickerRow is one replay row (F-04): the row itself is the noun and the open
// action — a click anywhere on it opens the replay — while the four equal text
// buttons are gone. A hover/focus cluster of three icons at the trailing edge
// carries the secondary actions: ✎ rename inline, ⧉ copy the ID, 🗑 delete in
// the danger colour. Delete keeps the picker's two-step confirmation (F-19).
func (a *App) pickerRow(c *ui.Context, item library.ReplaySummary) {
	p := &a.picker
	t := a.theme
	renaming := p.renamingID == item.ID
	confirming := p.confirmDeleteID == item.ID

	row := ui.Column(c).Key(pickerKey{item.ID, "row"}).FillWidth().Gap(spaceXS).
		Padding(spaceXS, spaceS).Radius(6).Background(ui.Hex(colorBGCard)).
		Border(1, ui.Hex(colorBorderDecorative).Alpha(0.10)).
		Cursor(ui.CursorPointer).Focusable().Role(ui.RoleRow).Label(listTitle(item))
	hovered := row.Hovered() || row.Focused()
	if hovered {
		// A row that opens on click is a control when it is live: its boundary
		// uses the 3:1 control token, the resting row stays a faint card (F-26).
		row.Border(1, controlBorder())
	}
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			badge, badgeColor := sourceBadge(item.Source)
			ui.Text(c, badge).FontSize(fontSizeMeta).Bold().TextColor(badgeColor)
			if renaming {
				input := ui.TextInput(c, &p.renameDraft).Grow(1).MaxLength(120).AutoFocus().
					Label(fmt.Sprintf("%s の新しい名前", listTitle(item))).
					Placeholder(listTitle(item)).
					Tooltip("Enter またはフォーカスを外すと保存 / Esc で取消（空にすると既定のタイトルに戻ります）")
				switch {
				case input.Shortcut(0, ui.KeyEscape):
					p.renamingID, p.renameDraft = "", ""
					c.Invalidate()
				case input.Submitted():
					a.commitRename(item.ID)
					c.Invalidate()
				case input.FocusLeft():
					// A click or Tab away commits, as the replay title editor
					// does (F-17/F-04): one rename rule for both surfaces.
					a.commitRename(item.ID)
					c.Invalidate()
				}
				return
			}
			ui.Text(c, listTitle(item)).FontSize(fontSizeBody).TextColor(t.Text).
				SingleLine().Ellipsis("…").Grow(1)
			if a.currentReplayID() == item.ID {
				ui.Badge(c, "表示中")
			}
			// Companion flags, as the WebView row records them, but as one
			// compact count chip instead of three 11 px words per row (F-44):
			// the tooltip and accessible name list what the count stands for.
			if companions := pickerCompanionLabels(item); len(companions) > 0 {
				names := strings.Join(companions, "・")
				ui.Textf(c, "+%d", len(companions)).FontSize(fontSizeMeta).
					TextColor(t.TextMuted).
					Label(fmt.Sprintf("+%d（%s付き）", len(companions), names)).
					Tooltip(names + " 付きのリプレイ")
			}
			a.pickerRowActions(c, item, hovered, confirming)
		})
		if !renaming {
			ui.Text(c, pickerMetaLine(item)).FontSize(fontSizeMeta).TextColor(t.TextMuted).FillWidth()
		}
	})
	row.ContextMenu(func(m *ui.Menu) {
		if m.Item("開く").Chosen() {
			a.openFromPicker(c, item.ID)
		}
		if m.Item("名前を変更").Chosen() {
			p.renamingID = item.ID
			p.renameDraft = item.CustomTitle
			c.Invalidate()
		}
		if m.Item("リプレイ ID をコピー").Chosen() {
			a.copyReplayID(c, item.ID)
		}
		m.Separator()
		if m.Item("削除").Chosen() {
			p.confirmDeleteID = item.ID
			c.Invalidate()
		}
	})
	// The whole row opens the replay; the action cluster's own buttons take
	// their clicks first, and an armed delete confirmation or an open rename
	// field does not also open the replay.
	if !renaming && !confirming {
		if row.Focused() && (row.Shortcut(0, ui.KeyEnter) || row.Shortcut(0, ui.KeySpace)) {
			a.openFromPicker(c, item.ID)
		} else if row.Clicked() {
			a.openFromPicker(c, item.ID)
		}
	}
}

// pickerCompanionLabels names the companion data a replay carries, in the
// order the WebView row's three badges did: analysis, slides, timing. The row
// paints one +N count chip; these words are its accessible name and tooltip
// (F-44).
func pickerCompanionLabels(item library.ReplaySummary) []string {
	var labels []string
	if item.HasAnalytics {
		labels = append(labels, "分析")
	}
	if item.HasSlides {
		labels = append(labels, "スライド")
	}
	if item.HasTiming {
		labels = append(labels, "タイミング")
	}
	return labels
}

// pickerRowActions is a row's trailing action cluster: rename, copy the ID and
// delete, always present for keyboard and screen-reader users and drawn muted
// until the row is hovered or focused. The destructive delete is danger-coloured
// like the drawing rail's (F-04). An armed delete shows the same
// 削除しますか？ / 削除する / 取消 step the row always had (F-19, §4).
func (a *App) pickerRowActions(c *ui.Context, item library.ReplaySummary, hovered, confirming bool) {
	p := &a.picker
	t := a.theme
	if confirming {
		ui.Text(c, "削除しますか？").FontSize(fontSizeMeta).TextColor(t.TextMuted)
		yes := ui.Button(c.Key(pickerKey{item.ID, "delete-yes"}), "削除する").AutoFocus()
		no := ui.Button(c.Key(pickerKey{item.ID, "delete-no"}), "取消")
		if yes.Clicked() || (c.Shortcut(0, ui.KeyEnter) && !c.FocusTakesText() && !no.Focused()) {
			a.requestDelete(item)
		}
		if no.Clicked() {
			p.confirmDeleteID = ""
			c.Invalidate()
		}
		return
	}
	color := ui.Hex(colorTextMuted)
	if hovered {
		color = ui.Hex(colorText)
	}
	action := func(key string, icon *ui.SVG, label, tooltip string, textColor ui.Color) ui.Element {
		button := ui.Button(c.Key(pickerKey{item.ID, key}), "").
			Size(hitSize, hitSize).Padding(0).TextColor(textColor).
			Label(label).Tooltip(tooltip)
		button.Children(func() {
			ui.Icon(c, icon).Size(15, 15)
		})
		return button
	}
	if action("rename", uiIconEdit, "名前を変更",
		"名前を変更（Enter で保存 / Esc で取消）", color).Clicked() {
		p.renamingID = item.ID
		p.renameDraft = item.CustomTitle
		c.Invalidate()
	}
	if action("copy", uiIconCopy, "IDをコピー",
		"リプレイIDをクリップボードにコピーする", color).Clicked() {
		a.copyReplayID(c, item.ID)
	}
	if action("delete", uiIconTrash, "削除",
		"このリプレイを削除（確認あり）", ui.Hex(colorDanger)).Clicked() {
		p.confirmDeleteID = item.ID
		c.Invalidate()
	}
}

// openFromPicker closes the dialog and defers opening id, so the frame that
// handled the click never shows a replay screen built from stale state.
func (a *App) openFromPicker(c *ui.Context, id string) {
	if strings.TrimSpace(id) == "" {
		return
	}
	a.picker.open = false
	a.pickerDismissed()
	a.pendingReload = true
	a.pendingOpen = id
	c.Invalidate()
}

// commitRename defers saving the inline title edit. An empty draft clears the
// custom title, restoring the generated one.
func (a *App) commitRename(id string) {
	title := strings.TrimSpace(a.picker.renameDraft)
	a.picker.renamingID = ""
	a.picker.renameDraft = ""
	a.picker.pendingRename = &pickerRename{id: id, title: title}
	a.picker.err = ""
	a.picker.notice = ""
}

// requestDelete asks for id's deletion; the row has already asked "削除する？"
// through its two-step confirmation.
func (a *App) requestDelete(item library.ReplaySummary) {
	a.picker.pendingDelete = item.ID
	a.picker.confirmDeleteID = ""
	a.picker.err = ""
	a.picker.notice = ""
}

// copyReplayID copies id to the clipboard and reports it. copyText is
// mygo.Clipboard.WriteText in the app; tests replace it (the real clipboard
// needs a running mygo application, which ui.NewTester does not start).
func (a *App) copyReplayID(c *ui.Context, id string) {
	if a.copyText == nil {
		a.picker.err = "クリップボードが利用できません"
		a.notifyError("IDをコピーできませんでした", "クリップボードが利用できません")
		c.Invalidate()
		return
	}
	a.copyText(id)
	a.picker.notice = "リプレイIDをコピーしました: " + id
	a.picker.err = ""
	a.notifySuccess("IDをコピーしました", id)
	c.Invalidate()
}

// pickerApplyOps runs the library changes the picker rows asked for, at the
// start of a frame: the rename and the two-step delete. Both go through the
// replay service, which persists the title override and removes every on-disk
// artifact of the replay. The inline notice stays for the dialog; the toast is
// what the user sees when the dialog is not what they are looking at.
func (a *App) pickerApplyOps() {
	if op := a.picker.pendingRename; op != nil {
		a.picker.pendingRename = nil
		result, err := a.api.setTitle(op.id, op.title)
		if err != nil {
			a.picker.err = "タイトルを保存できませんでした: " + err.Error()
			a.notifyError("タイトルを保存できませんでした", err.Error())
		} else {
			for i := range a.items {
				if a.items[i].ID == op.id {
					a.items[i].CustomTitle = result.CustomTitle
				}
			}
			if a.rep != nil && a.rep.id == op.id {
				a.rep.title = fallbackTitle(result.CustomTitle, op.id)
				if result.CustomTitle == "" {
					if summary := a.summary(op.id); summary != nil {
						a.rep.title = fallbackTitle(summary.Title, op.id)
					}
				}
			}
			a.picker.notice = "タイトルを保存しました"
			a.picker.err = ""
			description := strings.TrimSpace(result.CustomTitle)
			if description == "" {
				description = "既定のタイトルに戻しました"
			}
			a.notifySuccess("名前を変更しました", description)
		}
	}
	if id := a.picker.pendingDelete; id != "" {
		a.picker.pendingDelete = ""
		title := id
		if summary := a.summary(id); summary != nil {
			title = listTitle(*summary)
		}
		if _, err := a.api.deleteReplay(id); err != nil {
			a.picker.err = "リプレイを削除できませんでした: " + err.Error()
			a.notifyError("リプレイを削除できませんでした", err.Error())
		} else {
			a.picker.notice = fmt.Sprintf("リプレイを削除しました: %s", title)
			a.picker.err = ""
			if a.rep != nil && a.rep.id == id {
				a.resetWorkspace()
				a.rep = nil
				a.screen = screenLibrary
			}
			a.pendingReload = true
			a.notifySuccess("リプレイを削除しました", title)
		}
	}
	// Opening the import tab (or 再スキャン) asks for the local .vrf list; the
	// scan itself runs in the background so opening the tab is instant.
	if a.picker.open && a.picker.tab == pickerTabImport {
		if a.picker.vrfScanPending {
			a.picker.vrfScanPending = false
			a.scanVRFs()
		}
		a.acknowledgeJobFailures()
	}
}
