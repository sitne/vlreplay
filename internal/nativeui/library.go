package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/library"
)

func (a *App) libraryView(c *ui.Context) {
	t := a.theme
	p := &a.picker
	ui.Column(c).Fill().Padding(spaceL).Gap(spaceS).Children(func() {
		ui.Row(c).FillWidth().Gap(8).Wrap().AlignItems(ui.Center).
			Role(ui.RoleToolbar).Label("ライブラリ操作").Children(func() {
			ui.Text(c, "vlreplay").FontSize(fontSizeDisplay).Bold().TextColor(t.Accent)
			ui.Textf(c, "%d 件", len(a.items)).FontSize(fontSizeSmall).TextColor(t.TextMuted)
			if ui.Button(c.Key("picker-import"), "取り込み").
				Tooltip("VLR.gg / VOD・.vrf・JSON を取り込む（Ctrl+O で JSON を直接取り込み）").Clicked() {
				a.openPicker(c, pickerTabImport)
			}
			if ui.Button(c.Key("strat-board-open"), "戦術ボード").
				Tooltip("リプレイなしでマップ上に駒や作戦を描ける戦術ボードを開く").Clicked() {
				a.openStratPicker(c)
			}
			if ui.Button(c.Key("library-help"), "？").
				Label("ショートカット一覧を開く").
				Tooltip("キーボードショートカット (? キー)").Clicked() {
				a.toggleHelp(c)
			}
			if ui.Button(c.Key("library-settings"), "⚙").
				Label("表示設定を開く").
				Tooltip("表示設定 (レイヤー・アイコンサイズ)").Clicked() {
				a.SetSettingsOpen(true)
				c.Invalidate()
			}
			a.jobTray(c)
			ui.Spacer(c)
			if a.update.info != nil && a.update.info.HasUpdate {
				label := a.updateButtonLabel()
				if ui.PrimaryButton(c.Key("app-update"), label).
					Disabled(a.update.downloading).
					Tooltip("最新版をダウンロードして自動で再起動・更新").Clicked() {
					a.installAppUpdate()
					c.Invalidate()
				}
			} else {
				chkLabel := "アプリ更新を確認"
				if a.update.checking {
					chkLabel = "確認中..."
				}
				if ui.Button(c.Key("app-update-check"), chkLabel).
					Disabled(a.update.checking).
					Tooltip("GitHub Releases でアプリの新しいバージョンを確認").Clicked() {
					a.checkAppUpdate(true)
					c.Invalidate()
				}
			}
			dataLabel := "ゲームデータ更新"
			if a.update.syncingData {
				dataLabel = "同期中..."
			}
			if ui.Button(c.Key("sync-game-data"), dataLabel).
				Disabled(a.update.syncingData).
				Tooltip("valorant-api.com から最新マップ・エージェント画像を取得").Clicked() {
				a.syncGameDataNow()
				c.Invalidate()
			}
			reloadLabel := "再読込"
			if a.reloading {
				reloadLabel = "読込中..."
			}
			if ui.Button(c.Key("reload"), reloadLabel).Disabled(a.reloading).
				Tooltip("ライブラリを読み直す").Clicked() {
				a.pendingReload = true
				c.Invalidate()
			}
		})
		a.updateStatusBanner(c)
		a.fileIOBanner(c)
		if a.errMsg != "" {
			ui.Text(c, a.errMsg).FontSize(fontSizeSmall).TextColor(t.Danger)
		}
		if p.err != "" {
			ui.Text(c, p.err).FontSize(fontSizeMeta).TextColor(t.Danger).FillWidth()
		}

		visible := a.pickerVisibleItems()
		if len(a.items) > 0 {
			a.libraryFilterBar(c, len(visible), a.focusSearchRequested && !p.open)
		}

		if len(a.items) == 0 {
			ui.Column(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "リプレイがありません").FontSize(fontSizeTitle).TextColor(t.TextMuted)
				ui.Text(c, "「取り込み」から VLR.gg / VOD・.vrf・JSON を追加できます").FontSize(fontSizeMeta).TextColor(t.TextMuted)
			})
		} else if len(visible) == 0 {
			ui.Column(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "一致するリプレイがありません").FontSize(fontSizeTitle).TextColor(t.TextMuted)
				ui.Text(c, "検索条件やフィルターを変更してください").FontSize(fontSizeMeta).TextColor(t.TextMuted)
			})
		} else {
			if a.selected >= len(visible) {
				a.selected = len(visible) - 1
			}
			a.list.Key = func(i int) any { return visible[i].ID }
			a.list.Label = func(i int) string { return listTitle(visible[i]) }
			a.list.Selected = &a.selected
			list := ui.List(c, &a.list, len(visible)).Grow(1).
				Label("リプレイ一覧").Scrollbars(true)
			list.Rows(func(row ui.ListRow) {
				a.libraryRow(row, visible[row.Index])
			})
			if list.Submitted() {
				a.openSelectedFrom(c, visible)
			}
		}
	})
}

func (a *App) libraryFilterBar(c *ui.Context, matchCount int, focusSearch bool) {
	p := &a.picker
	t := a.theme
	if !p.sortInit {
		p.sortField = pickerSortFieldUpdated
		p.sortDesc = p.sortField.defaultDescending()
		p.sortInit = true
	}
	all, v2t, vlrr, imported := pickerSourceCounts(a.items)

	ui.Row(c).FillWidth().Gap(spaceS).Wrap().AlignItems(ui.Center).Children(func() {
		search := ui.SearchField(c.Key("lib-search"), &p.search).Label("リプレイを検索").
			Tooltip("マップ・ID・選手名で検索 (Ctrl+F / /)").
			Placeholder("マップ・ID・選手名で検索").MinWidth(180).Grow(1)
		if focusSearch {
			search.Focus()
			a.focusSearchRequested = false
		}
		if strings.TrimSpace(p.search) != "" {
			ui.Textf(c, "%d 件", matchCount).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		}
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			a.libraryFilterChip(c, "", fmt.Sprintf("すべて (%d)", all))
			a.libraryFilterChip(c, library.SourceV2T, fmt.Sprintf("VOD (%d)", v2t))
			a.libraryFilterChip(c, library.SourceVLRR, fmt.Sprintf("VRF (%d)", vlrr))
			a.libraryFilterChip(c, library.SourceImported, fmt.Sprintf("インポート (%d)", imported))
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "並び順").FontSize(fontSizeMeta).TextColor(t.TextMuted)
			p.sortText = pickerSortFieldLabels[p.sortField]
			selectWidget := ui.Select(c.Key("lib-sort"), &p.sortText, pickerSortFieldLabels[:]).
				MinWidth(112).Label("並び順").Tooltip("並び順のキー")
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
			a.sortDirectionToggle(c, "lib-sort-dir", &p.sortDesc)
		})
	})
}

func (a *App) libraryFilterChip(c *ui.Context, source library.ReplaySource, label string) {
	p := &a.picker
	var button ui.Element
	if p.filter == source {
		button = ui.PrimaryButton(c.Key(pickerKey{"lib-filter", string(source)}), label)
	} else {
		button = ui.Button(c.Key(pickerKey{"lib-filter", string(source)}), label)
	}
	if button.Clicked() {
		p.filter = source
		c.Invalidate()
	}
}

func (a *App) libraryRow(row ui.ListRow, item library.ReplaySummary) {
	rc := row.Context
	t := a.theme
	p := &a.picker
	renaming := !p.open && p.renamingID == item.ID
	confirming := !p.open && p.confirmDeleteID == item.ID
	actionClicked := false

	background := ui.Hex(colorBGCard)
	border := ui.Hex(colorBorderDecorative)
	titleColor := t.Text
	chevronColor := t.TextMuted
	selected := row.Selected()
	hovered := row.Hovered()
	switch {
	case selected && hovered:
		background = ui.Hex("#332139")
		border = t.Accent
		titleColor = ui.Hex(colorAccentStrong)
		chevronColor = ui.Hex(colorAccentStrong)
	case selected:
		background = ui.Hex("#2a1b30")
		border = t.Accent.Alpha(0.85)
		titleColor = ui.Hex(colorAccentStrong)
		chevronColor = t.Accent
	case hovered:
		background = ui.Hex(colorBGHover)
		border = t.Accent.Alpha(0.65)
		chevronColor = t.Accent
	}

	badge, badgeColor := sourceBadge(item.Source)
	content := ui.Row(rc).FillWidth().Padding(spaceS, spaceM).Gap(spaceM).AlignItems(ui.Center).
		Background(background).Border(1, border).Radius(t.Radius).Cursor(ui.CursorPointer).Children(func() {
		if selected {
			ui.Box(rc).Width(3).Height(28).Radius(2).Background(t.Accent)
		}
		ui.Text(rc, badge).FontSize(fontSizeMeta).Bold().TextColor(badgeColor)
		if renaming {
			input := ui.TextInput(rc.Key(pickerKey{item.ID, "lib-rename-input"}), &p.renameDraft).Grow(1).MaxLength(120).AutoFocus().
				Label(fmt.Sprintf("%s の新しい名前", listTitle(item))).
				Placeholder(listTitle(item)).
				Tooltip("Enter またはフォーカスを外すと保存 / Esc で取消（空にすると既定のタイトルに戻ります）")
			switch {
			case input.Shortcut(0, ui.KeyEscape):
				p.renamingID, p.renameDraft = "", ""
				rc.Invalidate()
			case input.Submitted(), input.FocusLeft():
				a.commitRename(item.ID)
				rc.Invalidate()
			}
			return
		}
		ui.Column(rc).Gap(2).Grow(1).Children(func() {
			ui.Row(rc).Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				ui.Text(rc, listTitle(item)).FontSize(fontSizeTitle).TextColor(titleColor).
					SingleLine().Ellipsis("…")
				if companions := pickerCompanionLabels(item); len(companions) > 0 {
					names := strings.Join(companions, "・")
					ui.Textf(rc, "+%d", len(companions)).FontSize(fontSizeMeta).
						TextColor(t.TextMuted).
						Label(fmt.Sprintf("+%d（%s付き）", len(companions), names)).
						Tooltip(names + " 付きのリプレイ")
				}
			})
			meta := item.MapName
			if meta == "" {
				meta = "マップ不明"
			}
			ui.Textf(rc, "%s · %dR · %s", meta, item.RoundCount, formatDuration(item.DurationMs)).
				FontSize(fontSizeMeta).TextColor(t.TextMuted)
		})
		actionClicked = a.libraryRowActions(rc, item, hovered || selected, confirming)
		if !confirming {
			ui.Icon(rc, uiIconChevron).Size(14, 14).TextColor(chevronColor)
		}
	})
	content.ContextMenu(func(m *ui.Menu) {
		if m.Item("開く").Chosen() {
			a.selected = row.Index
			a.pendingOpen = item.ID
			rc.Invalidate()
		}
		if m.Item("名前を変更").Chosen() {
			p.renamingID = item.ID
			p.renameDraft = item.CustomTitle
			rc.Invalidate()
		}
		if m.Item("リプレイ ID をコピー").Chosen() {
			a.copyReplayID(rc, item.ID)
		}
		m.Separator()
		if m.Item("削除").Chosen() {
			p.confirmDeleteID = item.ID
			rc.Invalidate()
		}
	})
	if !renaming && !confirming && !actionClicked && content.RowClicked() {
		a.selected = row.Index
		a.pendingOpen = item.ID
		rc.Invalidate()
	}
}

func (a *App) libraryRowActions(c *ui.Context, item library.ReplaySummary, active, confirming bool) bool {
	p := &a.picker
	t := a.theme
	if confirming {
		ui.Text(c, "削除しますか？").FontSize(fontSizeMeta).TextColor(t.TextMuted)
		yes := ui.Button(c.Key(pickerKey{item.ID, "lib-delete-yes"}), "削除する").AutoFocus()
		no := ui.Button(c.Key(pickerKey{item.ID, "lib-delete-no"}), "取消")
		if yes.Clicked() || (c.Shortcut(0, ui.KeyEnter) && !c.FocusTakesText() && !no.Focused()) {
			a.requestDelete(item)
			return true
		}
		if no.Clicked() {
			p.confirmDeleteID = ""
			c.Invalidate()
			return true
		}
		return false
	}
	color := ui.Hex(colorTextMuted)
	if active {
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
	if action("lib-rename", uiIconEdit, "名前を変更",
		"名前を変更（Enter で保存 / Esc で取消）", color).Clicked() {
		p.renamingID = item.ID
		p.renameDraft = item.CustomTitle
		c.Invalidate()
		return true
	}
	if action("lib-copy", uiIconCopy, "IDをコピー",
		"リプレイIDをクリップボードにコピーする", color).Clicked() {
		a.copyReplayID(c, item.ID)
		return true
	}
	if action("lib-delete", uiIconTrash, "削除",
		"このリプレイを削除（確認あり）", ui.Hex(colorDanger)).Clicked() {
		p.confirmDeleteID = item.ID
		c.Invalidate()
		return true
	}
	return false
}

func (a *App) openSelectedFrom(c *ui.Context, items []library.ReplaySummary) {
	if a.selected < 0 || a.selected >= len(items) {
		return
	}
	a.pendingOpen = items[a.selected].ID
	c.Invalidate()
}

func listTitle(item library.ReplaySummary) string {
	if item.CustomTitle != "" {
		return item.CustomTitle
	}
	return item.Title
}

func sourceBadge(source library.ReplaySource) (string, ui.Color) {
	switch source {
	case library.SourceVLRR:
		return "VRF", ui.Hex("#7dd3fc")
	case library.SourceV2T:
		return "VOD", ui.Hex("#c4b5fd")
	default:
		return "インポート", ui.Hex("#fcd34d")
	}
}

func sourceBadgeDescription(source library.ReplaySource) string {
	switch source {
	case library.SourceVLRR:
		return ".vrf リプレイバンドル"
	case library.SourceV2T:
		return "VLR.gg の試合情報と VOD から抽出したリプレイ"
	default:
		return "手動で取り込んだ JSON リプレイ"
	}
}
