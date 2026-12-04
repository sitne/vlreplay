package nativeui

import (
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/library"
)

// libraryView is screen 1: the replay library, as a native list.
func (a *App) libraryView(c *ui.Context) {
	t := a.theme
	ui.Column(c).Fill().Padding(spaceL).Gap(spaceS).Children(func() {
		ui.Row(c).FillWidth().Gap(8).Wrap().AlignItems(ui.Center).
			Role(ui.RoleToolbar).Label("ライブラリ操作").Children(func() {
			// The version belongs in the title bar's tooltip/about, not in the
			// primary toolbar row where it competes with the actions (F-54).
			ui.Text(c, "vlreplay").FontSize(fontSizeDisplay).Bold().TextColor(t.Accent)
			ui.Textf(c, "%d 件", len(a.items)).FontSize(fontSizeSmall).TextColor(t.TextMuted)
			// The picker is the full replay library (search, sort, rename,
			// delete, and every ingest path); the screen below keeps the plain
			// list for quick opening.
			if ui.Button(c.Key("picker-library"), "ライブラリ").
				Tooltip("統合リプレイライブラリを開く (検索・並び替え・名前変更・削除)").Clicked() {
				a.openPicker(c, pickerTabLibrary)
			}
			if ui.Button(c.Key("picker-import"), "取り込み").
				Tooltip("VLR.gg / VOD・.vrf・JSON を取り込む").Clicked() {
				a.openPicker(c, pickerTabImport)
			}
			if ui.Button(c.Key("strat-board-open"), "戦術ボード").
				Tooltip("リプレイなしでマップ上に駒や作戦を描ける戦術ボードを開く").Clicked() {
				a.openStratPicker(c)
			}
			// The help and display settings are reachable from the library too,
			// as the WebView's header buttons are, and the settings apply to the
			// replay opened next.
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
					Tooltip("最新版のインストーラーをダウンロードして起動").Clicked() {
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
			// As on the replay screen (UI-1), the shared viewer is a wide-window
			// action: at 960 the header already wraps, and the button costs a row
			// the list would rather have. The command palette offers it
			// everywhere. One name for the action everywhere: ブラウザ版を開く
			// (F-38).
			if topBarLadder(c) == labelFull {
				if ui.Button(c.Key("open-webui"), "ブラウザ版を開く").
					Tooltip("現在のリプレイを Astral Drift のブラウザ版で開く").Clicked() {
					a.openWebUI()
					c.Invalidate()
				}
			}
			reloadLabel := "再読込"
			if a.reloading {
				reloadLabel = "読込中..."
			}
			if ui.Button(c.Key("reload"), reloadLabel).Disabled(a.reloading).Clicked() {
				a.pendingReload = true
				c.Invalidate()
			}
		})
		a.updateStatusBanner(c)
		a.fileIOBanner(c)
		if a.errMsg != "" {
			ui.Text(c, a.errMsg).FontSize(fontSizeSmall).TextColor(t.Danger)
		}

		if len(a.items) == 0 {
			ui.Column(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "リプレイがありません").FontSize(fontSizeTitle).TextColor(t.TextMuted)
				ui.Text(c, "「再読込」でライブラリを読み直せます").FontSize(fontSizeMeta).TextColor(t.TextMuted)
			})
		} else {
			a.list.Key = func(i int) any { return a.items[i].ID }
			a.list.Label = func(i int) string { return listTitle(a.items[i]) }
			a.list.Selected = &a.selected
			list := ui.List(c, &a.list, len(a.items)).Grow(1).
				Label("リプレイ一覧")
			list.Rows(a.libraryRow)
			if list.Submitted() {
				a.openSelected(c)
			}
		}
	})
}

func (a *App) libraryRow(row ui.ListRow) {
	rc := row.Context
	t := a.theme
	item := a.items[row.Index]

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
		ui.Column(rc).Gap(2).Grow(1).Children(func() {
			ui.Text(rc, listTitle(item)).FontSize(fontSizeTitle).TextColor(titleColor)
			meta := item.MapName
			if meta == "" {
				meta = "マップ不明"
			}
			ui.Textf(rc, "%s · %dR · %s", meta, item.RoundCount, formatDuration(item.DurationMs)).
				FontSize(fontSizeMeta).TextColor(t.TextMuted)
		})
		ui.Icon(rc, uiIconChevron).Size(14, 14).TextColor(chevronColor)
	})
	if content.RowClicked() {
		a.selected = row.Index
		a.pendingOpen = item.ID
		rc.Invalidate()
	}
}

// openSelected opens the row chosen in the list.
func (a *App) openSelected(c *ui.Context) {
	if a.selected < 0 || a.selected >= len(a.items) {
		return
	}
	a.pendingOpen = a.items[a.selected].ID
	c.Invalidate()
}

// listTitle is the title shown for a library entry: the user's custom title
// when set, else the generated one.
func listTitle(item library.ReplaySummary) string {
	if item.CustomTitle != "" {
		return item.CustomTitle
	}
	return item.Title
}

// sourceBadge is the short source label and its color: the stored vlrr source
// reads VRF (steel), the stored v2t source reads VOD (violet), and imports are
// amber, as in src/lib/terminology.ts and the Web viewer's badges (app.js).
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

// sourceBadgeDescription is the one-line explanation of a source, shown as the
// badge's tooltip: src/lib/terminology.ts's SOURCE_DESCRIPTIONS.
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
