package nativeui

// The video-export dialog's view: the 範囲/解像度/FPS/品質 choices, the overlay
// options, the ffmpeg availability note, the progress read-out with its
// キャンセル button, and the finished export's path/size with 保存 and
// 書き出しフォルダを開く. The WebView counterpart is
// src/components/VideoExportOverlay.tsx's settings panel.

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// Export dialog layout constants.
const (
	// exportMaxWidth is the widest the dialog grows on a big window.
	exportMaxWidth = 560
	// exportMinBodyHeight keeps the scroll area usable in a very short window.
	exportMinBodyHeight = 220
	// exportChromeHeight is the room the modal's padding, the header and the
	// footer take from the content height.
	exportChromeHeight = 190
	// exportStatusReserve is the room the progress/result block takes above the
	// settings when an export is running or finished.
	exportStatusReserve = 190

	// The live preview's room (EXP-2). The preview is fitted between the
	// dialog's chrome, a usable settings area and the transport row, and capped
	// so a tall window does not turn the dialog into a cinema screen.
	exportPreviewTransportHeight = 36
	exportPreviewMinSettings     = 120
	exportPreviewMinHeight       = 96
	exportPreviewMaxHeight       = 360
	exportPreviewHeightShare     = 0.35
)

// exportModalLayout is the dialog's measured layout for one frame: the panel's
// width, the live preview's box and the height the settings scroll gets. The
// dialog keeps the preview and the settings usable together at 1100×780 and
// 960×600 (and still scrolls its settings in a shorter window), so every height
// is derived from the window rather than fixed.
type exportModalLayout struct {
	panelW float32
	// previewW/previewH are the preview box's size; 0 means the preview does not
	// show (an export runs, or there is no replay).
	previewW, previewH float32
	// bodyH is the settings scroll's maximum height.
	bodyH float32
}

// showPreview reports whether the dialog shows the live preview: while an export
// is not running (the worker owns the bundle then) and a replay with rounds is
// open. The progress and result read-outs take the room during and after an
// export, so the preview returns when the dialog is idle again.
func (a *App) showPreview(p *replaySession) bool {
	if a.export.phase != exportIdle || p == nil || p.bundle == nil || len(p.bundle.Rounds) == 0 {
		return false
	}
	return true
}

// exportPreviewAspect is the preview box's width/height ratio: the configured
// export resolution's, so a 1080×1080 export previews square, as React's
// preview canvas takes the export size's aspect (:167,644).
func (a *App) exportPreviewAspect() float32 {
	size := exportSizes[0]
	if st := &a.export; st.size >= 0 && st.size < len(exportSizes) {
		size = exportSizes[st.size]
	}
	if size.height <= 0 {
		return 16.0 / 9.0
	}
	return float32(size.width) / float32(size.height)
}

// exportModalLayout measures the dialog for the current window and settings. It
// is a method on App because the preview's size depends on whether the preview
// shows and on the chosen resolution's aspect.
func (a *App) exportModalLayout(c *ui.Context) exportModalLayout {
	st := &a.export
	w, h := c.Size()
	panelW := float32(math.Min(float64(w)-88, exportMaxWidth))
	if panelW < 320 {
		panelW = w - 48
	}
	lay := exportModalLayout{panelW: panelW}
	aspect := a.exportPreviewAspect()
	preview := a.showPreview(a.rep)
	if preview {
		// The preview takes what is left after the dialog's chrome, the
		// transport and a usable settings area, but no more than a share of a
		// tall window; the width then caps it for a narrow one.
		maxH := float32(h) * exportPreviewHeightShare
		if avail := h - exportChromeHeight - exportPreviewTransportHeight - exportPreviewMinSettings; avail < maxH {
			maxH = avail
		}
		if byWidth := panelW / aspect; byWidth < maxH {
			maxH = byWidth
		}
		if st.preview.hideUI {
			// The settings are hidden (H), so the preview may take their room.
			maxH = float32(h) * 0.5
			if avail := h - exportChromeHeight - exportPreviewTransportHeight - 8; avail < maxH {
				maxH = avail
			}
			if byWidth := panelW / aspect; byWidth < maxH {
				maxH = byWidth
			}
		}
		lay.previewH = float32(math.Round(float64(clampExportFloat(maxH, exportPreviewMinHeight, exportPreviewMaxHeight))))
		lay.previewW = float32(math.Round(float64(lay.previewH * aspect)))
		if lay.previewW > panelW {
			lay.previewW = panelW
			lay.previewH = float32(math.Round(float64(lay.previewW / aspect)))
		}
	}
	lay.bodyH = h - exportChromeHeight
	if st.phase != exportIdle {
		lay.bodyH -= exportStatusReserve
	}
	if preview {
		lay.bodyH -= lay.previewH + exportPreviewTransportHeight
		if lay.bodyH < exportPreviewMinSettings {
			// The settings area may be short, but it stays usable: it scrolls,
			// and the dialog never grows past the window.
			lay.bodyH = exportPreviewMinSettings
		}
	} else if lay.bodyH < exportMinBodyHeight {
		lay.bodyH = exportMinBodyHeight
	}
	return lay
}

// clampExportFloat clamps v into [lo, hi].
func clampExportFloat(v, lo, hi float32) float32 {
	if hi < lo {
		hi = lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// exportModal builds the dialog while the export state is open. ui.Modal
// dismisses it on Escape or a click on the dimmed window; dismissing a running
// export cancels it, as the WebView overlay's ← 通常表示に戻る does (EXP-16).
func (a *App) exportModal(c *ui.Context) {
	st := &a.export
	if !st.open {
		return
	}
	lay := a.exportModalLayout(c)
	st.preview.layout = lay
	modal := appModal(c, &st.open, func() {
		ui.Column(c).Width(lay.panelW).Gap(spaceS).Children(func() {
			// The dialog owns the preview transport's keys while it shows
			// (EXP-19).
			a.exportPreviewKeys(c)
			a.exportHeader(c)
			if lay.previewW > 0 {
				a.exportPreviewPanel(c, lay)
			}
			// The progress/result read-out sits above the scrolling settings so
			// the running export's percent and キャンセル are reachable without
			// scrolling; it renders nothing while the dialog is idle.
			//
			// While the preview is hidden because an export is running, the
			// progress area itself takes the focus: it is a visible, ringed
			// surface, unlike the old 1×1 focus sink that made the dialog open
			// with no visible focus at all (WCAG 2.4.7, I-01). Space still
			// belongs to the preview keys, so it cannot press whichever button
			// happened to take the focus. A finished or failed export needs no
			// sink: its result is the content and the dialog's close button is
			// the natural first focus, with its own visible ring.
			if lay.previewW <= 0 && st.phase.busy() {
				var status ui.Element
				status = ui.Box(c).FillWidth().Radius(6).
					Focusable().AutoFocus().
					Role(ui.RoleGroup).
					Label("書き出しの状態").
					Description("書き出しの進捗。キャンセルは Tab でキャンセルボタンへ。").
					Draw(func(pt *ui.Painter, r ui.Rect) {
						// The programmatic focus needs the ring drawn for it,
						// as the preview's does (I-01).
						paintDialogFocusRing(pt, r, c.Theme().Focus, status.Focused())
					}).
					Children(func() {
						a.exportStatusBody(c)
					})
			} else {
				a.exportStatusBody(c)
			}
			// The settings are content-sized, capped to the window: the dialog
			// stays compact for the idle choices and scrolls when the window is
			// short or the preview takes the room.
			if !st.preview.hideUI {
				ui.Scroll(c).FillWidth().MaxHeight(lay.bodyH).Scrollbars(true).Children(func() {
					ui.Column(c).FillWidth().Gap(spaceS).Children(func() {
						a.exportSettingsBody(c)
					})
				})
			}
			a.exportFooter(c)
		})
	})
	if modal.Dismissed() {
		a.clearExportPreview()
		if st.phase.busy() {
			// Closing cancels a running export (EXP-16): the worker notices
			// between frames and tears its encoder session down.
			a.requestExportCancel()
			return
		}
		st.errMsg = ""
	}
}

// exportPreviewPanel is the dialog's live preview (EXP-2): the frame the current
// settings, range and preview cursor paint, and the transport under it. The
// preview uses the export renderer's own painters (paintExportFrame), so what it
// shows is the export frame — the burned-in HUD, kill feed, spike, drawings and
// the buy-mode timeline included — scaled to the dialog.
//
// The box is focusable and takes the focus as the dialog opens, so Space plays
// the preview rather than pressing whichever button happened to hold the focus
// (React's overlay blurs the focused element for the same reason). It keeps
// MyGo's focus ring: the dialog must open with a visible keyboard focus
// (WCAG 2.4.7, I-01), and its Description tells an AT user what the keys do
// there without printing another line on the dialog.
func (a *App) exportPreviewPanel(c *ui.Context, lay exportModalLayout) {
	if lay.previewW < 2 || lay.previewH < 2 {
		return
	}
	st := &a.export
	var preview ui.Element
	preview = ui.Box(c).FillWidth().Height(lay.previewH).Background(ui.Hex(colorBGDeep)).
		Focusable().AutoFocus().
		Role(ui.RoleGroup).Label("プレビュー").
		Description("Space で再生 / 一時停止、←→ で 1 秒シーク、H で設定の表示を切り替え。").
		Draw(func(pt *ui.Painter, r ui.Rect) {
			box := exportPreviewFitRect(r, lay.previewW, lay.previewH)
			st.preview.rect = box
			a.exportPreviewPaint(pt, box)
			// MyGo rings keyboard-originated focus, but the dialog focuses the
			// preview programmatically as it opens; paint the theme's focus
			// colour just outside the preview box so the dialog never opens with
			// an invisible focus target (WCAG 2.4.7, I-01). The ring sits
			// outside the painted frame, so it never alters the preview pixels
			// the export pixel tests compare.
			paintDialogFocusRing(pt, r, c.Theme().Focus, preview.Focused())
		})
	a.exportPreviewTransport(c)
}

// paintDialogFocusRing paints the theme's focus ring around r, two DIPs outside
// the box and two wide, when focused. The export dialog focuses its preview and
// progress area programmatically when it opens, which MyGo does not ring (its
// ring follows keyboard-originated focus); the dialog still must open with a
// visible focus target (WCAG 2.4.7, I-01). The four bars are strictly outside
// the box, so the ring never alters the preview's pixels.
func paintDialogFocusRing(pt *ui.Painter, r ui.Rect, color ui.Color, focused bool) {
	if !focused || r.W <= 4 || r.H <= 4 {
		return
	}
	const width float32 = 2
	// Top and bottom, including the corners; then the side bars.
	pt.Fill(ui.Rect{X: r.X - width, Y: r.Y - width, W: r.W + 2*width, H: width}, color, 0)
	pt.Fill(ui.Rect{X: r.X - width, Y: r.Y + r.H, W: r.W + 2*width, H: width}, color, 0)
	pt.Fill(ui.Rect{X: r.X - width, Y: r.Y, W: width, H: r.H}, color, 0)
	pt.Fill(ui.Rect{X: r.X + r.W, Y: r.Y, W: width, H: r.H}, color, 0)
}

// exportPreviewFitRect centres a w×h preview inside r, rounded to whole pixels so
// the painted frame lands on the pixel grid: a fractional origin would antialias
// the whole preview and make it differ from the frame the export writes.
func exportPreviewFitRect(r ui.Rect, w, h float32) ui.Rect {
	fw := float32(math.Round(float64(w)))
	fh := float32(math.Round(float64(h)))
	if fw > r.W {
		fw = float32(math.Floor(float64(r.W)))
	}
	if fh > r.H {
		fh = float32(math.Floor(float64(r.H)))
	}
	x := float32(math.Round(float64(r.X + (r.W-fw)/2)))
	y := float32(math.Round(float64(r.Y + (r.H-fh)/2)))
	return ui.Rect{X: x, Y: y, W: fw, H: fh}
}

// exportPreviewPaint paints the preview's frame into box: the export renderer's
// own painter at the preview's size, with the preview's scene (the open
// session's bitmaps, painted on the UI thread). A frame the dialog cannot resolve
// (no rounds, a running export) shows the dialog's background instead of a stale
// image.
func (a *App) exportPreviewPaint(pt *ui.Painter, box ui.Rect) {
	st := &a.export
	p := a.rep
	width := int(math.Round(float64(box.W)))
	height := int(math.Round(float64(box.H)))
	snap, frame := a.exportPreviewFrameState(p, st, width, height)
	if snap == nil || frame == nil {
		pt.Fill(box, ui.Hex(colorBGDeep), 0)
		return
	}
	// The ability badges the frame draws are decoded on the UI thread, exactly
	// as the interactive map painter warms them (draw.go's ensureAbilityArt).
	snap.scene.visual = frame.visual
	a.ensureAbilityArt(snap.scene)
	paintExportPreview(snap, frame, pt, box)
}

// exportPreviewTransport is the preview's toolbar: play/pause, previous/next
// round, the round and time read-out and the round-local seek slider, as
// VideoExportOverlay.tsx's preview toolbar (:565-623) — with the replay dock's
// icon-first transport faces (F-06). It is the dialog's preview clock: the main
// replay stays paused while the dialog is open.
func (a *App) exportPreviewTransport(c *ui.Context) {
	t := a.theme
	st := &a.export
	pr := &st.preview
	p := a.rep
	settings := st.currentSettings()
	span := a.exportSpanFor(p, settings)
	if !span.ok {
		return
	}
	ri, roundNumber, roundCount := exportPreviewRound(p.bundle, pr, pr.ms)
	roundStart, roundEnd := span.startMs, span.endMs
	if ri >= 0 && ri < len(p.bundle.Rounds) {
		round := &p.bundle.Rounds[ri]
		roundStart = math.Max(roundStart, float64(round.ResetMs))
		roundEnd = math.Min(roundEnd, float64(round.EndMs))
	}
	if roundEnd <= roundStart {
		roundEnd = roundStart + 1
	}
	// The 前R/次R limits: 現在のラウンド browses the whole replay (its range
	// follows the cursor); 全体 and 範囲指定 stay inside their rounds.
	lo, hi := 0, len(p.bundle.Rounds)-1
	if settings.rangeMode != exportRangeCurrent {
		lo, hi = span.firstRound, span.lastRound
	}
	atStart, atEnd := ri <= lo, ri >= hi
	elapsed := pr.point.tMs - span.startMs
	if !pr.pointOK {
		elapsed = pr.ms - span.startMs
	}
	elapsed = math.Max(0, math.Min(elapsed, span.endMs-span.startMs))
	total := span.endMs - span.startMs
	ui.Row(c).FillWidth().Wrap().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
		// The preview uses the same icon transport as the replay dock (F-06):
		// play/pause has one stable face, the round steps are the conventional
		// skip glyphs, and the words live in Label/tooltip.
		if pr.playing {
			if transportButton(c, "export-preview-play", uiIconPause,
				"一時停止", "プレビューを一時停止 (Space)", "", false).Clicked() {
				a.previewTogglePlaying()
				c.Invalidate()
			}
		} else if transportButton(c, "export-preview-play", uiIconPlay,
			"再生", "プレビューを再生 (Space)", "", false).Clicked() {
			a.previewTogglePlaying()
			c.Invalidate()
		}
		prev := transportButton(c, "export-preview-prev", uiIconPrevRound,
			"前のラウンド", "前のラウンドの開始へ", "最初のラウンドです", atStart)
		if prev.Clicked() {
			a.previewStepRound(-1)
			c.Invalidate()
		}
		ui.Textf(c, "%d / %d", roundNumber, roundCount).FontSize(fontSizeSmall).Bold()
		next := transportButton(c, "export-preview-next", uiIconNextRound,
			"次のラウンド", "次のラウンドの開始へ", "最後のラウンドです", atEnd)
		if next.Clicked() {
			a.previewStepRound(1)
			c.Invalidate()
		}
		ui.Textf(c, "%s / %s", formatExportDuration(elapsed/1000), formatExportDuration(total/1000)).
			FontSize(fontSizeMeta).TextColor(t.TextMuted)
		// The seek slider is round-local, as React's range input is bounded by
		// the current round's reset and end (:602-611).
		ui.Slider(c, &pr.ms, roundStart, roundEnd).
			Grow(1).MinWidth(120).Label("プレビューのシーク").
			Tooltip("ラウンド内をシーク")
		// H hides the settings half; once hidden the header owns the way back,
		// so the button is not shown again.
		if !pr.hideUI {
			hide := ui.Button(c.Key("export-preview-hide"), "UIを隠す (H)").
				Tooltip("設定を隠してプレビューを広げる (H)")
			if hide.Clicked() {
				pr.hideUI = true
				c.Invalidate()
			}
		}
	})
}

// exportPreviewKeys handles the preview's keyboard while the dialog shows
// (EXP-19, VideoExportOverlay.tsx:306-338): Space toggles the preview clock, H
// hides the settings half, and ←/→ seek a second (five with Shift) inside the
// configured range. Escape stays the modal's close, as it is in React. The keys
// are polled during the dialog's build, where Shortcut only reports the keys of
// the dialog on top; a focused text field keeps its own keys, as it does for
// React's typing guard.
func (a *App) exportPreviewKeys(c *ui.Context) {
	st := &a.export
	if c.Shortcut(0, ui.KeySpace) && !c.ShortcutRepeated() {
		a.previewTogglePlaying()
		c.Invalidate()
	}
	if c.Shortcut(0, ui.KeyH) && !c.ShortcutRepeated() {
		st.preview.hideUI = !st.preview.hideUI
		c.Invalidate()
	}
	if st.phase.busy() {
		return
	}
	const (
		step      = 1000.0
		shiftStep = 5000.0
	)
	switch {
	case c.Shortcut(ui.Shift, ui.KeyLeft):
		a.previewSeekBy(-shiftStep)
		c.Invalidate()
	case c.Shortcut(ui.Shift, ui.KeyRight):
		a.previewSeekBy(shiftStep)
		c.Invalidate()
	case c.Shortcut(0, ui.KeyLeft):
		a.previewSeekBy(-step)
		c.Invalidate()
	case c.Shortcut(0, ui.KeyRight):
		a.previewSeekBy(step)
		c.Invalidate()
	}
}

// exportHeader is the dialog's title and 閉じる button.
func (a *App) exportHeader(c *ui.Context) {
	t := a.theme
	st := &a.export
	ui.Row(c).FillWidth().Gap(spaceS).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Gap(2).Grow(1).Children(func() {
			ui.Text(c, "動画書き出し").FontSize(fontSizeHeading).Bold().TextColor(t.Text)
		})
		// H hides the settings half; the header keeps the way back (EXP-19).
		if st.preview.hideUI {
			if ui.Button(c.Key("export-show-ui"), "設定を表示 (H)").
				Tooltip("書き出し設定をもう一度表示する (H)").Clicked() {
				st.preview.hideUI = false
				c.Invalidate()
			}
		}
		// The one close affordance (F-35): ✕ icon, Label("閉じる"), Esc.
		tooltip := "ダイアログを閉じる (Esc)"
		if st.phase.busy() {
			// Closing cancels the running export, as React's overlay does
			// (EXP-16), rather than trapping the user in the dialog.
			tooltip = "書き出しをキャンセルして閉じる (Esc)"
		}
		closeButton(c, "export-close", tooltip, false, func() {
			if st.phase.busy() {
				a.requestExportCancel()
			}
			st.open = false
			st.errMsg = ""
			a.clearExportPreview()
		})
	})
	decorativeRule(c)
}

// exportSettingsBody is the choices half of the dialog: range (現在/全体/
// 範囲指定), the 購入フェーズ and 再生速度 timeline choices, resolution, FPS,
// quality, the team names the burned-in HUD prints, the overlay options and the
// output file name. The WebView counterpart is VideoExportOverlay.tsx's
// settings panel.
func (a *App) exportSettingsBody(c *ui.Context) {
	t := a.theme
	st := &a.export
	settings := st.currentSettings()
	p := a.rep
	busy := st.phase.busy()
	if busy {
		// Every choice in the settings half is disabled while the export runs;
		// name why once, so the dimming and the neutral faces are not the only
		// cue (F-27).
		ui.Text(c, "書き出し中は設定を変更できません").FontSize(fontSizeSmall).
			TextColor(t.TextMuted)
	}

	span := exportSpan{}
	lastRound := 0
	if p != nil && p.bundle != nil && len(p.bundle.Rounds) > 0 {
		// The estimate resolves at the preview's round for 現在のラウンド, so it
		// describes exactly what starting the export would export (EXP-2/EXP-3).
		span = a.exportSpanFor(p, settings)
		lastRound = len(p.bundle.Rounds) - 1
	}
	frames := 0
	if span.ok {
		frames = exportTimelineCount(p.bundle, span, settings, exportTimelineCountLimit)
	}

	// ffmpeg availability: only a missing ffmpeg is shown, as an error with its
	// cause and action. The resolved executable's path is developer diagnostics,
	// not a setting, so it is not printed.
	if !st.caps.Available {
		ui.Text(c, "ffmpeg が見つかりません。PATH に追加してから再起動してください。").
			FontSize(fontSizeMeta).Bold().TextColor(ui.Hex(colorDanger)).FillWidth()
	}

	// 範囲: 現在のラウンド / 全体 / 範囲指定, as VideoExportOverlay's range
	// radios (EXP-3). The custom choice shows React's two round number inputs.
	ui.Text(c, "範囲").FontSize(fontSizeMeta).Bold().TextColor(t.TextMuted)
	ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Wrap().Children(func() {
		if exportChoice(c, "export-range-current", "現在のラウンド",
			"プレビュー中のラウンドだけを書き出す（先頭から）",
			settings.rangeMode == exportRangeCurrent, busy) {
			st.rangeMode = exportRangeCurrent
			c.Invalidate()
		}
		if exportChoice(c, "export-range-all", "全体", "全ラウンドを書き出す",
			settings.rangeMode == exportRangeAll, busy) {
			st.rangeMode = exportRangeAll
			c.Invalidate()
		}
		if exportChoice(c, "export-range-custom", "範囲指定", "開始と終了のラウンドを指定して書き出す",
			settings.rangeMode == exportRangeCustom, busy) {
			st.rangeMode = exportRangeCustom
			c.Invalidate()
		}
		if span.ok {
			// Rounds read as plain numbers, matching the dock and the tiles; R
			// already means "rotate" on this screen (F-36).
			label := fmt.Sprintf("%d", span.firstRound+1)
			if span.firstRound != span.lastRound {
				label = fmt.Sprintf("%d〜%d", span.firstRound+1, span.lastRound+1)
			}
			ui.Text(c, label).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		}
	})
	if settings.rangeMode == exportRangeCustom {
		hi := float64(lastRound + 1)
		if hi < 1 {
			hi = 1
		}
		ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			ui.NumberInput(c, &st.fromRound, 1, hi, 1).Width(84).Disabled(busy).
				Label("開始ラウンド").
				Tooltip("開始ラウンド（1〜" + fmt.Sprintf("%d", lastRound+1) + "）")
			ui.Text(c, "〜").FontSize(fontSizeMeta).TextColor(t.TextMuted)
			ui.NumberInput(c, &st.toRound, 1, hi, 1).Width(84).Disabled(busy).
				Label("終了ラウンド").
				Tooltip("終了ラウンド（1〜" + fmt.Sprintf("%d", lastRound+1) + "）")
		})
		// A reversed range is swapped rather than rejected, as React's range
		// memo swaps it; say so instead of quietly exporting another range.
		if st.fromRound > st.toRound && st.fromRound >= 1 && st.toRound >= 1 {
			ui.Textf(c, "開始が終了より後です（%d〜%d として書き出します）",
				int(st.toRound), int(st.fromRound)).
				FontSize(fontSizeSmall).TextColor(ui.Hex(colorWarn))
		}
	}
	if frames > 0 {
		// Only the information the radios and subtitle no longer carry: how long
		// the output will be and how many frames it takes. The FPS, resolution
		// and codec are already the selected choices above.
		ui.Textf(c, "約 %s · %d フレーム",
			formatExportDuration(exportDuration(frames, settings.fps)), frames).
			FontSize(fontSizeMeta).TextColor(ui.Hex(colorAccentStrong))
	}

	// 購入フェーズ: React's skip-2s / 3× fast-forward / normal radios (EXP-4).
	ui.Text(c, "購入フェーズ").FontSize(fontSizeMeta).Bold().TextColor(t.TextMuted)
	ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Wrap().Children(func() {
		for _, choice := range exportBuyModes {
			if exportChoice(c, fmt.Sprintf("export-buy-%d", choice.mode), choice.label, choice.hint,
				settings.buyMode == choice.mode, busy) {
				st.buyMode = choice.mode
				c.Invalidate()
			}
		}
	})

	// 再生速度: React's 1× / 1.5× / 2× frame-step multiplier (EXP-5).
	ui.Text(c, "再生速度").FontSize(fontSizeMeta).Bold().TextColor(t.TextMuted)
	ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
		for _, speed := range exportSpeedChoices {
			if exportChoice(c, fmt.Sprintf("export-speed-%g", speed), fmt.Sprintf("%gx", speed),
				"書き出す再生速度（フレーム間隔の倍率）", exportSpeedEquals(settings.speed, speed), busy) {
				st.speed = speed
				c.Invalidate()
			}
		}
		if label := exportSpeedLabel(settings.speed); label != "" {
			ui.Text(c, "動画に焼き込む速度ラベル: "+label).FontSize(fontSizeSmall).TextColor(t.TextMuted)
		}
	})

	// 解像度.
	ui.Text(c, "解像度").FontSize(fontSizeMeta).Bold().TextColor(t.TextMuted)
	ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
		for i, size := range exportSizes {
			if exportChoice(c, fmt.Sprintf("export-size-%d", i), size.label, "", i == st.sizeIndex(), busy) {
				st.size = i
				c.Invalidate()
			}
		}
	})

	// FPS and quality on one row: 30/24, then the three CRF presets.
	ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Gap(spaceXS).Children(func() {
			ui.Text(c, "FPS").FontSize(fontSizeMeta).Bold().TextColor(t.TextMuted)
			ui.Row(c).Gap(spaceXS).Children(func() {
				for _, fps := range exportFPSChoices {
					supported := exportFPSSupported(st.caps, fps)
					if exportChoice(c, fmt.Sprintf("export-fps-%d", fps), fmt.Sprintf("%d fps", fps),
						"この環境のエンコーダはこの FPS に対応していません", fps == settings.fps && supported,
						busy || !supported) {
						st.fps = fps
						c.Invalidate()
					}
				}
			})
		})
		ui.Column(c).Gap(spaceXS).Children(func() {
			ui.Text(c, "品質").FontSize(fontSizeMeta).Bold().TextColor(t.TextMuted)
			ui.Row(c).Gap(spaceXS).Children(func() {
				for i, q := range exportQualities {
					if exportChoice(c, fmt.Sprintf("export-quality-%d", i), q.label, q.hint,
						i == st.qualityIndex(), busy) {
						st.quality = i
						c.Invalidate()
					}
				}
			})
		})
	})
	if st.caps.Available && !exportFPSSupported(st.caps, exportFPSChoices[len(exportFPSChoices)-1]) {
		supported := make([]string, 0, len(st.caps.FPS))
		for _, fps := range st.caps.FPS {
			supported = append(supported, fmt.Sprintf("%d", fps))
		}
		ui.Textf(c, "この環境のエンコーダは %d fps に対応していません（対応: %s fps）",
			exportFPSChoices[len(exportFPSChoices)-1], strings.Join(supported, " / ")).
			FontSize(fontSizeSmall).TextColor(t.TextMuted)
	}

	// チーム名: the DEF/ATK start team names the burned-in scoreboard prints,
	// swapped by round the same way React's drawScoreboard swaps them (EXP-9).
	ui.Text(c, "チーム名（任意・攻守交代に自動追従）").FontSize(fontSizeMeta).Bold().TextColor(t.TextMuted)
	ui.Column(c).Gap(4).Children(func() {
		ui.TextInput(c, &st.defName).FillWidth().MaxLength(24).Disabled(busy).
			Label("DEF開始チーム名").
			Placeholder("DEF開始チーム名 例: OZE").
			Tooltip("ラウンド1でディフェンダーだったチームの名前")
		ui.TextInput(c, &st.atkName).FillWidth().MaxLength(24).Disabled(busy).
			Label("ATK開始チーム名").
			Placeholder("ATK開始チーム名 例: CGA").
			Tooltip("ラウンド1でアタッカーだったチームの名前")
	})

	// Overlay options. The drawings checkbox only shows when the export would
	// actually burn a stroke or ruler (EXP-10), as React hides it when there is
	// nothing to draw.
	ui.Text(c, "焼き込む内容").FontSize(fontSizeMeta).Bold().TextColor(t.TextMuted)
	ui.Column(c).Gap(2).Children(func() {
		if a.exportHasDrawings(p) {
			ui.Checkbox(c, &st.includeDrawings, "注釈（ドローイング）を含める").
				Disabled(busy).Tooltip("このラウンドのフリー・直線・定規を焼き込む")
		}
		ui.Checkbox(c, &st.includeHUD, "スコア/時計を焼き込む").
			Disabled(busy).Tooltip("チーム名・スコア・ラウンド・フェーズ時計と選手カードを焼き込む")
		ui.Checkbox(c, &st.includeKillFeed, "キルフィードを焼き込む").
			Disabled(busy).Tooltip("直近のキルをテキストで焼き込む")
		// The one genuinely non-obvious fact the old subtitle carried: the MP4
		// has no audio track.
		ui.Text(c, "音声なし").FontSize(fontSizeMeta).TextColor(t.TextMuted).
			Tooltip("この書き出しに音声トラックは含まれません")
	})

	// Output file name hint, derived from the team names, the replay title and
	// the range, as React derives its download name.
	if span.ok {
		name := exportFilenameHint(exportTitle(p), p.mapName, span, exportTeamLabel(settings))
		ui.Text(c, "ファイル名: "+exportFileHint(name)).FontSize(fontSizeMeta).TextColor(t.TextMuted).FillWidth()
	}
}

// exportStatusBody is the progress/result half of the dialog: the running
// export's bar with its percent and ETA and キャンセル, the finished MP4's path and
// size with 保存, or the error.
func (a *App) exportStatusBody(c *ui.Context) {
	t := a.theme
	st := &a.export
	switch st.phase {
	case exportRendering, exportFinalizing:
		pct := 0
		if st.total > 0 {
			pct = int(math.Round(float64(st.done) / float64(st.total) * 100))
		}
		ui.Box(c).FillWidth().Height(10).Background(ui.Hex(colorBGDeep)).Radius(5).
			Draw(func(pt *ui.Painter, r ui.Rect) {
				pt.Fill(r, ui.Hex(colorBGDeep), 5)
				if st.total > 0 && st.done > 0 {
					frac := float32(math.Min(1, float64(st.done)/float64(st.total)))
					pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * frac, H: r.H}, ui.Hex(colorAccent), 5)
				}
			})
		// EXP-12: one read-out under the bar — the percentage and the ETA, as
		// React's progress does. The frame counts, the round and the encoder's
		// stage words are not printed; the bar and this line already say where
		// the export is.
		elapsed := 0.0
		if !st.started.IsZero() && st.started.Before(time.Now()) {
			elapsed = time.Since(st.started).Seconds()
		}
		eta := ""
		switch {
		case st.phase == exportFinalizing:
			eta = "エンコード待ち"
		case st.done <= 0 || elapsed <= 0:
			eta = "残り時間を計算中…"
		case st.total > st.done:
			remaining := elapsed / float64(st.done) * float64(st.total-st.done)
			if !finite(remaining) || remaining < 0 {
				remaining = 0
			}
			eta = "残り約 " + formatExportDuration(remaining)
		}
		line := fmt.Sprintf("%d%%", pct)
		if eta != "" {
			line += " · " + eta
		}
		ui.Text(c, line).FontSize(fontSizeMeta).TextColor(t.TextMuted)
		if ui.Button(c.Key("export-cancel"), "キャンセル").Clicked() {
			a.cancelExport(c)
		}
	case exportDone:
		ui.Text(c, "書き出し完了").FontSize(fontSizeBody).Bold().TextColor(ui.Hex(colorDefender))
		ui.Text(c, exportFileHint(st.name)).FontSize(fontSizeMeta).Bold().TextColor(t.Text)
		ui.Textf(c, "%.1f MB · %d フレーム", float64(st.sizeBytes)/(1024*1024), st.frames).
			FontSize(fontSizeMeta).TextColor(t.TextMuted)
		if st.path != "" {
			ui.Text(c, "保存先: "+st.path).FontSize(fontSizeMeta).TextColor(t.TextMuted).FillWidth()
		}
		if st.saveBusy {
			ui.Text(c, "保存先を選択しています…").FontSize(fontSizeSmall).TextColor(t.TextMuted)
		} else if ui.Button(c.Key("export-save"), "名前を付けて保存").
			Tooltip("書き出した MP4 を好きな場所に保存").Clicked() {
			a.saveExport(c)
		}
		if st.savedTo != "" {
			ui.Text(c, "保存しました: "+st.savedTo).FontSize(fontSizeMeta).TextColor(ui.Hex(colorDefender)).FillWidth()
		}
		if st.saveErr != "" {
			statusErrorLine(c, st.saveErr)
		}
		if ui.Button(c.Key("export-folder"), "書き出しフォルダを開く").
			Tooltip("書き出し先のフォルダをエクスプローラーで開く").Clicked() {
			a.openExportFolder()
			c.Invalidate()
		}
	case exportFailed:
		ui.Text(c, "書き出しに失敗しました").FontSize(fontSizeBody).Bold().TextColor(ui.Hex(colorDanger))
		if st.errMsg != "" {
			ui.Text(c, st.errMsg).FontSize(fontSizeMeta).TextColor(ui.Hex(colorDanger)).FillWidth()
		}
		// The header's 閉じる already dismisses the dialog (and Esc with it), so
		// the failed state adds no second close button.
	}
}

// exportFooter is the dialog's bottom row: the 書き出し button (disabled while
// ffmpeg is missing or an export runs) and the finished export's 新しい書き出し.
func (a *App) exportFooter(c *ui.Context) {
	t := a.theme
	st := &a.export
	busy := st.phase.busy()
	decorativeRule(c)
	ui.Row(c).FillWidth().Gap(spaceS).AlignItems(ui.Center).Children(func() {
		ui.Spacer(c)
		switch {
		case st.phase == exportDone:
			if ui.Button(c.Key("export-new"), "新しい書き出し").
				Tooltip("結果を閉じて次の書き出しへ（設定はそのまま）").Clicked() {
				st.phase = exportIdle
				st.errMsg, st.name, st.path, st.sizeBytes, st.frames = "", "", "", 0, 0
				st.savedTo, st.saveErr = "", ""
				c.Invalidate()
			}
		default:
			start := ui.Button(c.Key("export-start"), "書き出しを開始")
			reason := ""
			if busy {
				reason = "書き出し中です"
			}
			if !st.caps.Available {
				reason = "ffmpeg が見つからないため書き出せません"
			}
			start = disabledControl(start, busy || !st.caps.Available,
				"選択した設定で MP4 を書き出す (Ctrl+Enter)", reason)
			ctrlEnter := start.OverlayShortcut(ui.Cmd, ui.KeyEnter)
			enter := !c.FocusTakesText() && start.OverlayShortcut(0, ui.KeyEnter)
			if (start.Clicked() || ctrlEnter || enter) && !busy && st.caps.Available {
				a.startExport(c)
			}
		}
		if !st.caps.Available {
			ui.Text(c, "ffmpeg なし").FontSize(fontSizeMeta).TextColor(t.TextMuted)
		}
	})
}

// exportChoice builds one radio-style choice button and reports whether it was
// clicked this frame. The pressed face is the theme's primary button, as the
// picker's selected filter chip. To assistive technology it is a radio button
// with a checked state — the ARIA pattern for a choice among a set — rather than
// a plain button with an undefined "selected" flag (I-13).
func exportChoice(c *ui.Context, key any, label, tooltip string, active, disabled bool) bool {
	var button ui.Element
	if active {
		button = ui.PrimaryButton(c.Key(key), label)
	} else {
		button = ui.Button(c.Key(key), label)
	}
	button.Role(ui.RoleRadio).Checked(active).Tooltip(tooltip)
	if disabled {
		button = button.Disabled(true)
		if !active {
			// A disabled choice reads as "off" through a neutral face, not only
			// the theme's half-opacity (F-27).
			button = button.Background(ui.Hex(colorDisabledFill))
		}
	}
	return button.Clicked()
}

// exportTitle is the title the export's file name hint starts from.
func exportTitle(p *replaySession) string {
	if p == nil {
		return ""
	}
	return p.title
}

// exportFPS is the frame rate the last started export runs at.
func (st *exportState) exportFPS() int {
	if st.fps <= 0 {
		return exportFPSChoices[0]
	}
	return st.fps
}

// sizeIndex is the exportSizes index currentSettings resolved (0 when the state
// holds an out-of-range index), for the dialog's pressed button.
func (st *exportState) sizeIndex() int {
	if st.size >= 0 && st.size < len(exportSizes) {
		return st.size
	}
	return 0
}

// qualityIndex is the exportQualities index currentSettings resolved.
func (st *exportState) qualityIndex() int {
	if st.quality >= 0 && st.quality < len(exportQualities) {
		return st.quality
	}
	return 0
}

// exportFileHint appends the manager's ".mp4" to a name hint unless it is there
// already, so the dialog shows the file the export will produce.
func exportFileHint(name string) string {
	if name == "" {
		return "replay.mp4"
	}
	if len(name) >= 4 && name[len(name)-4:] == ".mp4" {
		return name
	}
	return name + ".mp4"
}

// exportHasDrawings reports whether the export would burn any tactical drawing:
// the open session's current-round marks or a stored round's, ruler included
// (it is a mark like any other). The dialog hides the 注釈 checkbox when there
// is nothing to draw (EXP-10), as React does.
func (a *App) exportHasDrawings(p *replaySession) bool {
	if p == nil {
		return false
	}
	for _, drawing := range a.exportDrawings(p) {
		if len(drawing.annotations) > 0 {
			return true
		}
	}
	return false
}

// exportSpeedEquals compares the dialog's speed with one of its choices, so a
// hand-set 1.5 matches the 1.5× button.
func exportSpeedEquals(a, b float64) bool {
	return math.Abs(exportSpeedOrDefault(a)-b) < 1e-9
}

// formatExportDuration formats seconds as "m:ss", the dialog's duration format.
func formatExportDuration(sec float64) string {
	if !finite(sec) || sec < 0 {
		sec = 0
	}
	total := int(math.Round(sec))
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}
