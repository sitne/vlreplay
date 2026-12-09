package nativeui

// The picker's 取り込み tab: the four ingest paths of
// src/components/ReplayPickerModal.tsx, the native-only local VOD analysis, and
// the ingest job list.
//
//   (a) VLR.gg URL: 検査 fetches the match (event, teams, maps, VOD URLs) through
//       the replay service, which forwards to the local v2t server; the user
//       picks a map and a VOD URL, then 抽出を開始 queues a v2t extraction job.
//   (b) YouTube / VOD URL: the same job without a VLR.gg match, with its own
//       map, title and rounds fields.
//   (c) .vrf: a native multi-file dialog uploads and parses each chosen file
//       sequentially, and the discovered local .vrf list de-duplicates the
//       scanner's per-source rows, searches, sorts, folds duplicates into one
//       row with merged provenance and offers one 解析 (or 開く) per file.
//   (d) JSON: a native file dialog imports replay JSON, opening the imported
//       replay once every chosen file succeeded.
//   (e) VOD を解析: a VOD URL, a range, a sampling rate and a mandatory map
//       queue internal/ingest's local analysis job (picker_vod.go) instead of
//       the Python v2t server.
//
// Everything slow (the native dialog, reading a 256 MB .vrf, base64 encoding it,
// the HTTP calls) happens in a goroutine started by runAsync; only picking files
// reads with os.ReadFile, and the results are applied on the UI thread through
// deferToUI. Errors become visible Japanese messages in the section that ran the
// operation; the v2t-server-not-running case carries the service's own Japanese
// explanation.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/ingest"
	"github.com/sitne/vlreplay/internal/library"
)

// pickerMaxJSONBytes mirrors internal/service's import limit for the pre-read
// size guard (the service rejects the payload too; this keeps a 100 MB file from
// being read into memory first).
const pickerMaxJSONBytes = 64 * 1024 * 1024

// pickerImportBody is the import tab's scrollable stack of sections.
func (a *App) pickerImportBody(c *ui.Context) {
	t := a.theme
	body := ui.Scroll(c).Grow(1).Scrollbars(true)
	body.TrackScroll(&a.picker.scroll[pickerTabImport])
	body.Children(func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			if a.picker.notice != "" {
				ui.Text(c, a.picker.notice).FontSize(fontSizeMeta).
					TextColor(t.Success).FillWidth()
			}
			a.pickerVLRSection(c)
			a.pickerRIBSection(c)
			a.pickerVODAnalyzeSection(c)
			a.pickerFileSection(c)
			a.pickerJobsSection(c)
		})
	})
}

// pickerSection frames one import path: a title, a hint and the controls.
func (a *App) pickerSection(c *ui.Context, title, hint string, build func()) {
	t := a.theme
	ui.Column(c).FillWidth().Gap(4).Padding(8).Radius(6).
		Background(ui.Hex(colorBGPanel)).
		Border(1, ui.Hex(colorBorderDecorative).Alpha(0.10)).Children(func() {
		ui.Text(c, title).FontSize(fontSizeSmall).Bold().TextColor(t.Accent)
		if hint != "" {
			ui.Text(c, hint).FontSize(fontSizeSmall).TextColor(t.TextMuted)
		}
		build()
	})
}

// pickerVLRSection is path (a): VLR.gg URL → 検査 → map + VOD → 抽出を開始.
func (a *App) pickerVLRSection(c *ui.Context) {
	p := &a.picker
	t := a.theme
	a.pickerSection(c,
		"VLR.gg / VOD から追加",
		"VLR.gg の試合 URL からマップ・選手ロスター・VOD を自動取得して抽出します。",
		func() {
			ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				urlInput := ui.TextInput(c, &p.vlrURL).Grow(1).Label("VLR.gg の試合 URL").
					Placeholder("https://www.vlr.gg/511535/...")
				inspectLabel := "検査"
				if p.vlrBusy {
					inspectLabel = "検査中..."
				}
				button := ui.Button(c.Key(pickerKey{"vlr", "inspect"}), inspectLabel).
					Tooltip("VLR.gg の試合情報を取得する（Enter でも検査）").
					Disabled(p.vlrBusy || strings.TrimSpace(p.vlrURL) == "")
				if button.Clicked() || (urlInput.Submitted() && !p.vlrBusy && strings.TrimSpace(p.vlrURL) != "") {
					a.startVLRInspect(c)
				}
			})
			if p.vlrErr != "" {
				ui.Text(c, p.vlrErr).FontSize(fontSizeSmall).TextColor(t.Danger).FillWidth()
			}
			if p.vlr == nil {
				return
			}
			res := p.vlr
			scoreA, scoreB := "", ""
			if res.ScoreA != nil {
				scoreA = fmt.Sprintf("%d", *res.ScoreA)
			}
			if res.ScoreB != nil {
				scoreB = fmt.Sprintf("%d", *res.ScoreB)
			}
			ui.Textf(c, "%s %s - %s %s", res.TeamA, scoreA, scoreB, res.TeamB).
				FontSize(fontSizeBody).Bold()
			event := strings.TrimSpace(res.Event)
			if series := strings.TrimSpace(res.Series); series != "" {
				if event != "" {
					event += " · "
				}
				event += series
			}
			if event != "" {
				ui.Text(c, event).FontSize(fontSizeMeta).TextColor(t.TextMuted)
			}
			if len(res.Maps) > 0 {
				ui.Text(c, "マップを選択").FontSize(fontSizeSmall).TextColor(t.TextMuted)
				ui.Row(c).FillWidth().Gap(4).Wrap().AlignItems(ui.Center).Children(func() {
					for i := range res.Maps {
						m := res.Maps[i]
						label := pickerMapCardLabel(m)
						var button ui.Element
						if i == p.vlrMap {
							button = ui.PrimaryButton(c.Key(pickerKey{"vlr-map", label}), label)
						} else {
							button = ui.Button(c.Key(pickerKey{"vlr-map", label}), label)
						}
						if button.Clicked() {
							a.applyVLRMapSelection(res, i, "")
							c.Invalidate()
						}
					}
				})
			}
			selected := a.pickerSelectedVLRMap()
			if selected == nil {
				return
			}
			if players := pickerVLRPlayers(*selected); players != "" {
				ui.Text(c, players).FontSize(fontSizeMeta).TextColor(t.TextMuted).FillWidth()
			}
			if !selected.Supported {
				ui.Text(c, "このマップは追跡未対応です (抽出できません)").
					FontSize(fontSizeMeta).TextColor(t.Warning).FillWidth()
			}
			ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				ui.TextInput(c, &p.vodURL).Grow(1).Label("VOD URL").
					Placeholder("VOD URL (自動検出、変更可)")
			})
			if urls := pickerVodURLs(res, p.vlrMap); len(urls) > 0 {
				ui.Row(c).FillWidth().Gap(4).Wrap().AlignItems(ui.Center).Children(func() {
					ui.Text(c, "VOD URL").FontSize(fontSizeMeta).TextColor(t.TextMuted)
					for i := range urls {
						label := fmt.Sprintf("VOD %d", i+1)
						if ui.Button(c.Key(pickerKey{"vlr-vod", label}), label).
							Tooltip(urls[i]).Clicked() {
							a.applyVLRMapSelection(res, p.vlrMap, urls[i])
							c.Invalidate()
						}
					}
				})
			}
			ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "抽出区間").FontSize(fontSizeMeta).TextColor(t.TextMuted)
				ui.TextInput(c.Key(pickerKey{"vlr", "start"}), &p.vlrStartTime).Width(96).
					Label("開始時刻").Placeholder("開始 1:25:00").
					Tooltip("配信アーカイブの切り出し開始時刻 (HH:MM:SS / 秒)")
				ui.Text(c, "〜").FontSize(fontSizeMeta).TextColor(t.TextMuted)
				ui.TextInput(c.Key(pickerKey{"vlr", "end"}), &p.vlrEndTime).Width(96).
					Label("終了時刻").Placeholder("終了 2:15:00").
					Tooltip("配信アーカイブの切り出し終了時刻 (HH:MM:SS / 秒)")
				if p.vlrRangeHint != "" {
					ui.Text(c, p.vlrRangeHint).FontSize(fontSizeMeta).TextColor(t.TextMuted).Grow(1)
				}
			})
			ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				extractLabel := "選択マップを抽出開始"
				if p.vlrExtractBusy {
					extractLabel = "開始中..."
				}
				button := ui.PrimaryButton(c.Key(pickerKey{"vlr", "extract"}), extractLabel).
					Tooltip("この VOD の指定区間をローカルで解析してリプレイを作成する").
					Disabled(!selected.Supported || p.vlrExtractBusy)
				if button.Clicked() {
					a.startVODFromVLR(c)
				}
			})
		})
}

// pickerSelectedVLRMap is the inspected map the user chose, or nil.
func (a *App) pickerSelectedVLRMap() *ingest.VLRMapInfo {
	p := &a.picker
	if p.vlr == nil || p.vlrMap < 0 || p.vlrMap >= len(p.vlr.Maps) {
		return nil
	}
	return &p.vlr.Maps[p.vlrMap]
}

// pickerMapCardLabel is a map's selection button: name and score, plus whether
// tracking supports it.
func pickerMapCardLabel(m ingest.VLRMapInfo) string {
	label := fmt.Sprintf("%s %d-%d", m.MapName, m.ScoreA, m.ScoreB)
	if m.Supported {
		return label + " ✔"
	}
	return label + " (未対応)"
}

// pickerFileSection is paths (c) and (d): upload .vrf files, import replay JSON
// and parse the discovered local .vrf files. The WebView picker keeps them in
// one section too; the buttons say which kind of file each dialog takes.
func (a *App) pickerFileSection(c *ui.Context) {
	p := &a.picker
	t := a.theme
	a.pickerSection(c,
		".vrf / JSON ファイル",
		".vrf は内蔵パーサーで 2D バンドルへ変換して追加し、変換済みの JSON は直接読み込みます。",
		func() {
			ui.Row(c).FillWidth().Gap(spaceXS).Wrap().AlignItems(ui.Center).Children(func() {
				if ui.Button(c.Key(pickerKey{"vrf", "pick"}), ".vrf ファイルを選択…").
					Tooltip("ネイティブのファイル選択で .vrf を選ぶ").
					Disabled(p.vrfUploading).Clicked() {
					a.pickVRFFiles(c)
				}
				if ui.Button(c.Key(pickerKey{"json", "pick"}), "JSON ファイルを選択…").
					Tooltip("ネイティブのファイル選択で JSON を選ぶ").Clicked() {
					a.pickJSONFiles(c)
				}
				if ui.Button(c.Key(pickerKey{"vrf", "rescan"}), "再スキャン").
					Tooltip("ローカルの .vrf を検出し直す").
					Disabled(p.vrfScanning).Clicked() {
					p.vrfErr = ""
					p.vrfScanPending = true
					c.Invalidate()
				}
				if p.vrfUploading {
					ui.Text(c, "アップロード中...").FontSize(fontSizeSmall).TextColor(t.TextMuted)
				}
			})
			if p.vrfErr != "" {
				ui.Text(c, p.vrfErr).FontSize(fontSizeSmall).TextColor(t.Danger).FillWidth()
			}
			if p.jsonErr != "" {
				ui.Text(c, p.jsonErr).FontSize(fontSizeSmall).TextColor(t.Danger).FillWidth()
			}
			// Local .vrf list: de-duplicate the scanner's per-source rows first,
			// then search, sort and fold to one page — replayList.ts's pipeline
			// and the WebView import tab's order (de-dupe → search → sort →
			// collapse).
			deduped := dedupeVrfs(p.vrfs)
			merged := len(p.vrfs) - len(deduped)
			searching := strings.TrimSpace(p.vrfQuery) != ""
			listed := sortVrfs(filterVrfs(deduped, p.vrfQuery), p.vrfSortField, p.vrfSortDesc)
			visible := collapseVrfs(listed, p.vrfExpanded, searching)

			ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				title := fmt.Sprintf("ローカル自動検出 .vrf (%d件)", len(deduped))
				if merged > 0 {
					title += fmt.Sprintf("・重複%d件を統合", merged)
				}
				ui.Text(c, title).FontSize(fontSizeSmall).TextColor(t.TextMuted).Grow(1)
				if !searching && (len(listed) > pickerVRFPageSize || p.vrfExpanded) {
					label := fmt.Sprintf("すべて表示 (%d件)", len(listed))
					if p.vrfExpanded {
						label = fmt.Sprintf("先頭%d件に戻す", pickerVRFPageSize)
					}
					if ui.Button(c.Key(pickerKey{"vrf", "expand"}), label).Clicked() {
						p.vrfExpanded = !p.vrfExpanded
						c.Invalidate()
					}
				}
			})
			if len(p.vrfs) > 0 {
				ui.Row(c).FillWidth().Gap(4).Wrap().AlignItems(ui.Center).Children(func() {
					ui.SearchField(c, &p.vrfQuery).Label("ローカル .vrf を検索").
						Placeholder("ファイル名・取得元で検索").Grow(1)
					if searching {
						ui.Textf(c, "%d 件一致", len(listed)).FontSize(fontSizeMeta).TextColor(t.TextMuted)
					}
				})
				ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "並び順").FontSize(fontSizeMeta).TextColor(t.TextMuted)
					if !p.vrfSortInit {
						p.vrfSortField = vrfSortFieldUpdated
						p.vrfSortDesc = p.vrfSortField.defaultDescending()
						p.vrfSortInit = true
					}
					p.vrfSortText = vrfSortFieldLabels[p.vrfSortField]
					selectWidget := ui.Select(c.Key(pickerKey{"vrf-sort", "field"}), &p.vrfSortText,
						vrfSortFieldLabels[:]).MinWidth(110).Label("並び順").Tooltip("並び順のキー")
					if selectWidget.Changed() {
						for i, label := range vrfSortFieldLabels {
							if p.vrfSortText == label {
								p.vrfSortField = vrfSortField(i)
								p.vrfSortDesc = p.vrfSortField.defaultDescending()
								break
							}
						}
						c.Invalidate()
					}
					a.sortDirectionToggle(c, "vrf-sort-dir", &p.vrfSortDesc)
					ui.Spacer(c)
				})
			}
			if p.vrfScanning && len(p.vrfs) == 0 {
				ui.Text(c, "スキャン中...").FontSize(fontSizeSmall).TextColor(t.TextMuted)
			}
			if !p.vrfScanning && len(p.vrfs) == 0 {
				ui.Text(c, "ローカル .vrf ファイルが見つかりませんでした。上のボタンから .vrf を選択してください。").
					FontSize(fontSizeSmall).TextColor(t.TextMuted)
			}
			if searching && len(p.vrfs) > 0 && len(listed) == 0 {
				ui.Textf(c, "「%s」に一致する .vrf がありません。", strings.TrimSpace(p.vrfQuery)).
					FontSize(fontSizeSmall).TextColor(t.TextMuted)
			}
			for i := range visible {
				a.pickerVRFRow(c, visible[i])
			}
		})
}

// pickerVRFRow is one discovered .vrf after de-duplication: its merged source
// provenance, filename, size, modified date, parsed state, how many duplicates
// it merged and its 解析 (or 開く, when cached) button. The row is keyed by the
// representative VRFKey, so a file the scanner reported once per source can be
// opened or parsed exactly once.
func (a *App) pickerVRFRow(c *ui.Context, item vrfListItem) {
	p := &a.picker
	t := a.theme
	cached := item.Cached && item.ReplayID != ""
	state := "未解析"
	if cached {
		state = "解析済み"
	}
	ui.Row(c).Key(pickerKey{item.VRFKey, "vrf"}).FillWidth().Gap(spaceXS).
		AlignItems(ui.Center).Padding(spaceXS, spaceS).Radius(4).
		Background(ui.Hex(colorBGCard)).Children(func() {
		ui.Text(c, vrfSourceLabels(item.Sources)).FontSize(fontSizeMeta).Bold().TextColor(t.Accent)
		ui.Text(c, item.Filename).FontSize(fontSizeMeta).Grow(1).Tooltip(item.Filename)
		ui.Text(c, formatBytes(item.SizeBytes)).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		ui.Text(c, formatUpdatedAt(item.ModifiedMs)).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		if item.Merged > 0 {
			ui.Textf(c, "重複%d件を統合", item.Merged).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		}
		ui.Text(c, state).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		label := "解析"
		if cached {
			label = "開く"
		}
		if p.startVRFBusyKey == item.VRFKey {
			label = "開始中..."
		}
		if ui.Button(c.Key(pickerKey{item.VRFKey, "parse"}), label).
			Tooltip("この .vrf を解析してライブラリに追加する").
			Disabled(p.startVRFBusyKey != "" && p.startVRFBusyKey != item.VRFKey).
			Clicked() {
			a.startLocalVRF(c, item.LocalVRFItem)
		}
	})
}

// pickerJobsSection is the ジョブ一覧: the ingest jobs with a manual 更新.
func (a *App) pickerJobsSection(c *ui.Context) {
	t := a.theme
	a.pickerSection(c,
		"ジョブ一覧",
		"取り込みが完了するとライブラリに追加され、再読込の対象になります。",
		func() {
			ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				ui.Textf(c, "%d 件", len(a.jobs)).FontSize(fontSizeMeta).TextColor(t.TextMuted).Grow(1)
				if ui.Button(c.Key(pickerKey{"jobs", "refresh"}), "ジョブを更新").
					Tooltip("取り込みジョブの状態を今すぐ取得する").Clicked() {
					a.requestJobRefresh(c)
				}
			})
			if len(a.jobs) == 0 {
				ui.Text(c, "ジョブはありません").FontSize(fontSizeSmall).TextColor(t.TextMuted)
				return
			}
			for i := 0; i < len(a.jobs) && i < pickerJobPageSize; i++ {
				a.pickerJobRow(c, a.jobs[i])
			}
		})
}

// startVLRInspect fetches the VLR.gg match in the background.
func (a *App) startVLRInspect(c *ui.Context) {
	p := &a.picker
	url := strings.TrimSpace(p.vlrURL)
	if url == "" {
		p.vlrErr = "VLR.gg の試合 URL を入力してください"
		c.Invalidate()
		return
	}
	if p.vlrBusy {
		return
	}
	p.vlrBusy = true
	p.vlrErr = ""
	c.Invalidate()
	a.runAsync(func() {
		result, err := a.api.inspectVLR(url)
		a.deferToUI(func() {
			p := &a.picker
			p.vlrBusy = false
			if err != nil {
				p.vlrErr = "VLR.gg 情報の取得に失敗しました: " + err.Error()
				a.notifyError("VLR.gg 情報の取得に失敗しました", err.Error())
				return
			}
			p.vlr = result
			bestIdx := 0
			for i := range result.Maps {
				if result.Maps[i].Supported {
					bestIdx = i
					break
				}
			}
			a.applyVLRMapSelection(result, bestIdx, "")
			p.vlrErr = ""
		})
	})
}

// startVODFromVLR queues a local VOD analysis job for the inspected VLR.gg map.
func (a *App) startVODFromVLR(c *ui.Context) {
	p := &a.picker
	res := p.vlr
	if res == nil || p.vlrExtractBusy {
		return
	}
	if a.api.startVOD == nil {
		p.vlrErr = "VOD 解析はこの環境で利用できません"
		c.Invalidate()
		return
	}
	selected := a.pickerSelectedVLRMap()
	if selected == nil {
		p.vlrErr = "抽出するマップを選択してください"
		c.Invalidate()
		return
	}
	vodURL := strings.TrimSpace(p.vodURL)
	if vodURL == "" {
		p.vlrErr = "VOD URL を入力してください"
		c.Invalidate()
		return
	}
	startSec, endSec, rangeErr := parseVODAnalyzeRange(p.vlrStartTime, p.vlrEndTime)
	if rangeErr != "" {
		p.vlrErr = rangeErr
		c.Invalidate()
		return
	}
	req := ingest.StartVODJobRequest{
		VODURL:   vodURL,
		StartSec: startSec,
		EndSec:   endSec,
		MapName:  pickerMapSlug(*selected),
		Players:  selected.Players,
		Rounds:   selected.Rounds,
		Title:    pickerVLRTitle(res, *selected),
	}
	p.vlrExtractBusy = true
	p.vlrErr = ""
	c.Invalidate()
	a.runAsync(func() {
		job, err := a.api.startVOD(req)
		a.deferToUI(func() {
			p := &a.picker
			p.vlrExtractBusy = false
			if err != nil {
				p.vlrErr = "VOD 解析の開始に失敗しました: " + err.Error()
				a.notifyError("VOD 解析の開始に失敗しました", err.Error())
				return
			}
			p.vodAnalyzeJobID = job.JobID
			a.upsertJob(job)
			p.notice = "VOD 解析を開始しました: " + jobDisplayTitle(*job)
			a.notifyInfo("VOD 解析を開始しました: "+jobDisplayTitle(*job), "")
		})
	})
}

// pickVRFFiles picks .vrf files with the native dialog, then uploads and parses
// them one after another in the background. Several files are allowed.
func (a *App) pickVRFFiles(c *ui.Context) {
	p := &a.picker
	if p.vrfUploading {
		return
	}
	opts := mygo.OpenDialogOptions{
		Parent:   a.windowHandle(),
		Title:    ".vrf リプレイを選択",
		Filters:  []mygo.FileFilter{{Name: "VALORANT リプレイ (.vrf)", Extensions: []string{"vrf"}}},
		Multiple: true,
	}
	p.vrfUploading = true
	p.vrfErr = ""
	c.Invalidate()
	a.runAsync(func() {
		paths, err := a.openFileDialog(opts)
		if err != nil {
			a.deferToUI(func() {
				a.picker.vrfUploading = false
				a.picker.vrfErr = ".vrf ファイルの選択に失敗しました: " + err.Error()
				a.notifyError(".vrf ファイルの選択に失敗しました", err.Error())
			})
			return
		}
		failures := make([]string, 0)
		for _, path := range paths {
			name := filepath.Base(path)
			job, importErr := a.importVRFPath(path)
			if importErr != nil {
				failures = append(failures, importErr.Error())
				continue
			}
			a.deferToUI(func() {
				a.upsertJob(job)
				a.picker.notice = fmt.Sprintf(".vrf の解析を開始しました: %s", name)
				a.notifyInfo(".vrf の解析を開始しました: "+name, "")
			})
		}
		a.deferToUI(func() {
			a.picker.vrfUploading = false
			if len(failures) > 0 {
				a.picker.vrfErr = fmt.Sprintf("%d件の .vrf を取り込めませんでした: %s",
					len(failures), strings.Join(failures, " / "))
				a.notifyError(fmt.Sprintf("%d件の .vrf を取り込めませんでした", len(failures)),
					strings.Join(failures, " / "))
			}
		})
	})
}

// pickJSONFiles imports replay JSON files with the native dialog, opening the
// first imported replay when every chosen file succeeded.
func (a *App) pickJSONFiles(c *ui.Context) {
	p := &a.picker
	opts := mygo.OpenDialogOptions{
		Parent:   a.windowHandle(),
		Title:    "リプレイ JSON を選択",
		Filters:  []mygo.FileFilter{{Name: "リプレイ JSON (.json)", Extensions: []string{"json"}}},
		Multiple: true,
	}
	p.jsonErr = ""
	c.Invalidate()
	a.runAsync(func() {
		paths, err := a.openFileDialog(opts)
		if err != nil {
			a.deferToUI(func() {
				a.picker.jsonErr = "JSON ファイルの選択に失敗しました: " + err.Error()
				a.notifyError("JSON ファイルの選択に失敗しました", err.Error())
			})
			return
		}
		imported := make([]string, 0, len(paths))
		failures := make([]string, 0)
		for _, path := range paths {
			summary, importErr := a.importJSONPath(path)
			if importErr != nil {
				failures = append(failures, importErr.Error())
				continue
			}
			imported = append(imported, summary.ID)
		}
		a.deferToUI(func() {
			p := &a.picker
			if len(failures) > 0 {
				// Some or all failed: keep the dialog open so the message is
				// readable, and leave opening to the library row. The Ctrl/Cmd+O
				// shortcut imports without the dialog, so the error goes to the
				// library screen's message line instead.
				p.jsonErr = fmt.Sprintf("%d件の JSON を取り込めませんでした: %s",
					len(failures), strings.Join(failures, " / "))
				a.notifyError(fmt.Sprintf("%d件の JSON を取り込めませんでした", len(failures)),
					strings.Join(failures, " / "))
				if !p.open {
					a.errMsg = p.jsonErr
				}
			}
			if len(imported) == 0 {
				return
			}
			a.pendingReload = true
			if len(failures) == 0 {
				p.open = false
				a.pickerDismissed()
				a.pendingOpen = imported[0]
				a.notifySuccess(fmt.Sprintf("%d件の JSON を取り込みました", len(imported)), "")
			} else {
				p.notice = fmt.Sprintf("%d件の JSON を取り込みました", len(imported))
				a.notifySuccess(fmt.Sprintf("%d件の JSON を取り込みました", len(imported)), "")
			}
		})
	})
}

// importJSONPath reads one replay JSON file and imports it through the replay
// service, returning the imported library entry or an error naming the file. It
// runs off the UI thread: the picker's JSON dialog and the window-wide drop
// import share it (drop.go), so both go through the same size guard, service
// call and Japanese error text.
func (a *App) importJSONPath(path string) (library.ReplaySummary, error) {
	name := filepath.Base(path)
	defer a.deferToUI(func() { a.fileIO.active = false })
	return a.importJSONPathWithProgress(path, func(stage string, readBytes, totalBytes int64) {
		a.setFileIOProgress(name, stage, readBytes, totalBytes, 1, 1)
	})
}

func (a *App) importJSONPathWithProgress(path string, onProgress func(stage string, readBytes, totalBytes int64)) (library.ReplaySummary, error) {
	name := filepath.Base(path)
	raw, err := readFileWithProgress(path, pickerMaxJSONBytes, "64MB 上限を超えています", onProgress)
	if err != nil {
		return library.ReplaySummary{}, err
	}
	if onProgress != nil {
		onProgress("importing", int64(len(raw)), int64(len(raw)))
	}
	summary, err := a.api.importText(name, string(raw))
	if err != nil {
		return library.ReplaySummary{}, fmt.Errorf("%s: %v", name, err)
	}
	return summary, nil
}

// importVRFPath reads one .vrf file, checks the service's upload limit and
// uploads it base64-encoded, returning the ingest job the service queued. It
// runs off the UI thread and is shared by the picker's .vrf dialog and the
// window-wide drop import (drop.go), so both apply the same limit and errors.
func (a *App) importVRFPath(path string) (*ingest.IngestJob, error) {
	name := filepath.Base(path)
	defer a.deferToUI(func() { a.fileIO.active = false })
	return a.importVRFPathWithProgress(path, func(stage string, readBytes, totalBytes int64) {
		a.setFileIOProgress(name, stage, readBytes, totalBytes, 1, 1)
	})
}

func (a *App) importVRFPathWithProgress(path string, onProgress func(stage string, readBytes, totalBytes int64)) (*ingest.IngestJob, error) {
	name := filepath.Base(path)
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", name, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s: ディレクトリは取り込めません", name)
	}
	if info.Size() > ingest.MaxVRFUploadBytes {
		return nil, fmt.Errorf("%s: 256MB 上限を超えています", name)
	}
	if onProgress != nil {
		onProgress("importing", info.Size(), info.Size())
	}
	job, err := a.api.startVRFFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", name, err)
	}
	return job, nil
}

// startLocalVRF parses a discovered local .vrf (or opens it when its bundle is
// already cached) in the background.
func (a *App) startLocalVRF(c *ui.Context, item ingest.LocalVRFItem) {
	if item.Cached && item.ReplayID != "" {
		a.openFromPicker(c, item.ReplayID)
		return
	}
	p := &a.picker
	if p.startVRFBusyKey != "" {
		return
	}
	p.startVRFBusyKey = item.VRFKey
	p.vrfErr = ""
	c.Invalidate()
	name := item.Filename
	a.runAsync(func() {
		job, err := a.api.startVRF(item.VRFKey)
		a.deferToUI(func() {
			p := &a.picker
			p.startVRFBusyKey = ""
			if err != nil {
				p.vrfErr = ".vrf の解析開始に失敗しました: " + err.Error()
				a.notifyError(".vrf の解析開始に失敗しました", err.Error())
				return
			}
			a.upsertJob(job)
			p.notice = fmt.Sprintf(".vrf の解析を開始しました: %s", name)
			a.notifyInfo(".vrf の解析を開始しました: "+name, "")
		})
	})
}

// scanVRFs loads the discovered local .vrf list in the background. The import
// tab asks for it when it opens and 再スキャン asks again.
func (a *App) scanVRFs() {
	p := &a.picker
	if p.vrfScanning {
		return
	}
	p.vrfScanning = true
	a.runAsync(func() {
		items, err := a.api.listVRFs()
		a.deferToUI(func() {
			p := &a.picker
			p.vrfScanning = false
			if err != nil {
				p.vrfErr = "ローカル .vrf の検出に失敗しました: " + err.Error()
				return
			}
			p.vrfs = items
			p.vrfErr = ""
		})
	})
}

// pickerRIBSection imports a RIB.GG replay-data API URL directly into the
// unified library, making clear that RIB provides event-timestamp snapshots
// while VOD CV fills in continuous movement and facing.
func (a *App) pickerRIBSection(c *ui.Context) {
	p := &a.picker
	t := a.theme
	a.pickerSection(c,
		"RIB.GG から直接取り込む",
		"RIB.GG の replay-data URL からキル・設置時点の座標スナップショットと装備・HPを取り込みます。",
		func() {
			ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				ui.TextInput(c, &p.ribURL).Grow(1).Label("RIB.GG replay-data URL").
					Placeholder("https://rib.gg/api/matches/1836/replay-data?mapId=map-...")
				lbl := "取り込む"
				if p.ribBusy {
					lbl = "取得中..."
				}
				btn := ui.Button(c.Key(pickerKey{"rib", "import"}), lbl).
					Tooltip("RIB.GG の replay-data JSON を取得してライブラリに追加する").
					Disabled(p.ribBusy || strings.TrimSpace(p.ribURL) == "")
				if btn.Clicked() {
					a.startRIBImport(c)
				}
			})
			if p.ribErr != "" {
				ui.Text(c, p.ribErr).FontSize(fontSizeSmall).TextColor(t.Danger).FillWidth()
			}
		},
	)
}

func (a *App) startRIBImport(c *ui.Context) {
	p := &a.picker
	rawURL := strings.TrimSpace(p.ribURL)
	if rawURL == "" || p.ribBusy {
		return
	}
	if a.api.importRIB == nil {
		p.ribErr = "RIB.GG インポート機能はこの環境で利用できません"
		c.Invalidate()
		return
	}
	p.ribBusy = true
	p.ribErr = ""
	c.Invalidate()
	importFn := a.api.importRIB
	a.runAsync(func() {
		sum, err := importFn(context.Background(), rawURL)
		a.deferToUI(func() {
			a.picker.ribBusy = false
			if err != nil {
				a.picker.ribErr = err.Error()
				a.notifyError("RIB.GG の取り込みに失敗しました", err.Error())
				return
			}
			a.picker.ribURL = ""
			a.picker.notice = fmt.Sprintf("RIB.GG リプレイ「%s」を取り込みました", listTitle(sum))
			a.reloadAsync()
		})
	})
}

// applyVLRMapSelection selects map index i on an inspected VLR match, picks
// the best timestamped VOD URL, and prefills the start/end clip window when
// the VOD URL carries a ?t= timestamp.
func (a *App) applyVLRMapSelection(res *ingest.VLRInspectResult, idx int, overrideURL string) {
	p := &a.picker
	p.vlrMap = idx
	p.vlrStartTime = ""
	p.vlrEndTime = ""
	p.vlrRangeHint = ""
	if res == nil {
		p.vodURL = ""
		return
	}
	est := ingest.EstimateVLRMapVODRange(res.Maps, idx, res.AllVodURL, overrideURL)
	p.vodURL = est.SelectedURL
	if p.vodURL == "" {
		if urls := pickerVodURLs(res, idx); len(urls) > 0 {
			p.vodURL = urls[0]
		}
	}
	if est.StartSec != nil {
		p.vlrStartTime = ingest.FormatClockSec(*est.StartSec)
	}
	if est.EndSec != nil {
		p.vlrEndTime = ingest.FormatClockSec(*est.EndSec)
	}
	hints := make([]string, 0, 1)
	switch est.Source {
	case ingest.VODRangeNextMap:
		hints = append(hints, "次マップ開始時刻から自動設定")
	case ingest.VODRangeScoreEstimate:
		if est.TotalRounds > 0 {
			hints = append(hints, fmt.Sprintf("総ラウンド数 (%dR) から自動推定", est.TotalRounds))
		} else {
			hints = append(hints, "開始時刻から自動推定")
		}
	case ingest.VODRangeManualNeeded:
		hints = append(hints, "時刻未指定 (長時間配信なら区間を入力)")
	}
	p.vlrRangeHint = strings.Join(hints, " / ")
}
