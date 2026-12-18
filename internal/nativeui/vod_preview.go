package nativeui

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/vod"
)

type vodPreviewState struct {
	open bool
	// size is 1 + an index into vodPreviewSizes; zero is the default size.
	size       int
	attached   string
	input      string
	sessionID  string
	source     string
	local      bool
	startSec   float64
	decoder    *vod.PreviewDecoder
	bitmap     *ui.Bitmap
	frameImage *image.RGBA
	frameKey   int64
	frameSec   float64
	err        string
}

// vodPreviewSizes are the floating VOD preview's selectable 16:9 widths. The
// size button cycles through the ones that fit the current window, so a large
// preview is one click away on a desktop window and still usable at the
// 960x600 floor.
var vodPreviewSizes = []struct {
	width  float32
	height float32
}{
	{320, 180},
	{480, 270},
	{640, 360},
	{800, 450},
	{960, 540},
	{1280, 720},
}

const defaultVODPreviewSize = 2

// vodPreviewSizeIndex resolves the stored choice (zero means the default) to a
// valid index.
func vodPreviewSizeIndex(st *vodPreviewState) int {
	if st == nil || st.size == 0 {
		return defaultVODPreviewSize
	}
	idx := st.size - 1
	if idx >= len(vodPreviewSizes) {
		return len(vodPreviewSizes) - 1
	}
	return idx
}

// fittedVODPreviewSize picks the requested preview size, or the largest one
// that leaves room for the team panel and the preview's own controls. Returns
// the dimensions, the index actually used and the largest fitting index, so
// the cycling button knows where to wrap on the next click.
func fittedVODPreviewSize(contentW, contentH float32, requested int) (float32, float32, int, int) {
	if requested < 0 {
		requested = 0
	}
	if requested >= len(vodPreviewSizes) {
		requested = len(vodPreviewSizes) - 1
	}
	maxW := contentW - 300
	maxH := contentH - 250
	if maxW < vodPreviewSizes[0].width {
		maxW = vodPreviewSizes[0].width
	}
	if maxH < vodPreviewSizes[0].height {
		maxH = vodPreviewSizes[0].height
	}
	fit := 0
	for i, s := range vodPreviewSizes {
		if s.width <= maxW && s.height <= maxH {
			fit = i
		}
	}
	if requested > fit {
		requested = fit
	}
	return vodPreviewSizes[requested].width, vodPreviewSizes[requested].height, requested, fit
}

func vodPreviewTimeSec(startSec, tMs float64) float64 {
	return startSec + tMs/1000
}

func formatVODClock(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	total := int(sec)
	return fmt.Sprintf("%02d:%02d:%02d", total/3600, total/60%60, total%60)
}

func vodPreviewFile(dir, file string) string {
	file = strings.TrimSpace(file)
	if file == "" {
		return ""
	}
	if info, err := os.Stat(file); err == nil && !info.IsDir() {
		return file
	}
	if dir != "" && !filepath.IsAbs(file) {
		candidate := filepath.Join(dir, file)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return file
}

func vodPreviewSource(p *replaySession, attached string) (string, float64, bool) {
	if p == nil || p.bundle == nil {
		return "", 0, false
	}
	startSec := p.bundle.SourceVODStartSec
	if source := strings.TrimSpace(attached); source != "" {
		if info, err := os.Stat(source); err == nil && !info.IsDir() {
			return source, startSec, true
		}
		return source, startSec, false
	}
	if file := vodPreviewFile(p.bundle.Dir, p.bundle.SourceVODProxyFile); file != "" {
		if info, err := os.Stat(file); err == nil && !info.IsDir() {
			return file, 0, true
		}
	}
	if file := vodPreviewFile(p.bundle.Dir, p.bundle.SourceVODFile); file != "" {
		if info, err := os.Stat(file); err == nil && !info.IsDir() {
			return file, startSec, true
		}
	}
	return strings.TrimSpace(p.bundle.SourceVODURL), startSec, false
}

func (a *App) toggleVODPreview(p *replaySession) {
	if a.vodPreview.open {
		a.closeVODPreview()
		return
	}
	a.vodPreview.open = true
	if p != nil {
		a.vodPreview.sessionID = p.id
	}
	a.refreshVODPreviewSource(p)
}

func (a *App) closeVODPreview() {
	a.destroyVODWeb()
	a.stopVODPreviewDecoder()
	a.vodPreview.open = false
	a.vodPreview.attached = ""
	a.vodPreview.input = ""
	a.vodPreview.sessionID = ""
	a.vodPreview.source = ""
	a.vodPreview.local = false
	a.vodPreview.startSec = 0
	a.vodPreview.err = ""
}

func (a *App) stopVODPreviewDecoder() {
	if a.vodPreview.decoder != nil {
		a.vodPreview.decoder.Close()
		a.vodPreview.decoder = nil
	}
	a.vodPreview.bitmap = nil
	a.vodPreview.frameImage = nil
	a.vodPreview.frameKey = 0
	a.vodPreview.frameSec = 0
}

func (a *App) refreshVODPreviewSource(p *replaySession) {
	source, startSec, local := vodPreviewSource(p, a.vodPreview.attached)
	if source == a.vodPreview.source && a.vodPreview.decoder != nil {
		a.vodPreview.local = local
		a.vodPreview.startSec = startSec
		return
	}
	a.stopVODPreviewDecoder()
	a.vodPreview.source = source
	a.vodPreview.local = local
	a.vodPreview.startSec = startSec
	a.vodPreview.err = ""
	if source == "" {
		return
	}
	dec := vod.NewPreviewDecoder(source)
	if managed := vod.ManagedYTDLPPath(a.paths.DataDir); managed != "" {
		if info, err := os.Stat(managed); err == nil && !info.IsDir() {
			dec.YTDLP = managed
		}
	}
	a.vodPreview.decoder = dec
}

func (a *App) syncVODPreview(p *replaySession) {
	if !a.vodPreview.open {
		return
	}
	id := ""
	if p != nil {
		id = p.id
	}
	if a.vodPreview.sessionID != id {
		a.closeVODPreview()
		a.vodPreview.open = true
		a.vodPreview.sessionID = id
	}
	a.refreshVODPreviewSource(p)
}

func (a *App) applyVODAttachment(p *replaySession) {
	source := strings.TrimSpace(a.vodPreview.input)
	if source == "" {
		return
	}
	a.vodPreview.attached = source
	a.vodPreview.input = ""
	a.refreshVODPreviewSource(p)
}

func (a *App) pickVODPreviewFile(c *ui.Context, p *replaySession) {
	opts := mygo.OpenDialogOptions{
		Parent:  a.windowHandle(),
		Title:   "VOD 映像を選択",
		Filters: []mygo.FileFilter{{Name: "動画ファイル", Extensions: []string{"mp4", "mkv", "webm", "mov", "m4v", "ts"}}},
	}
	a.runAsync(func() {
		paths, err := a.openFileDialog(opts)
		a.deferToUI(func() {
			if err != nil {
				a.vodPreview.err = "VOD 映像の選択に失敗しました: " + err.Error()
				return
			}
			if len(paths) == 0 {
				return
			}
			a.vodPreview.attached = paths[0]
			a.vodPreview.input = ""
			a.refreshVODPreviewSource(p)
		})
	})
	c.Invalidate()
}

func (a *App) vodPreviewFrame(sec float64) *ui.Bitmap {
	st := &a.vodPreview
	if st.decoder == nil {
		return nil
	}
	key := vod.PreviewFrameMs(sec)
	if key == st.frameKey && st.bitmap != nil {
		return st.bitmap
	}
	img, ok := st.decoder.FrameAt(sec)
	if !ok {
		if err := st.decoder.Err(); err != nil {
			st.err = err.Error()
		}
		return st.bitmap
	}
	if st.bitmap == nil {
		st.bitmap = ui.NewBitmap(img)
	} else {
		st.bitmap.Update(img)
	}
	st.frameKey = key
	st.frameImage = img
	st.frameSec = float64(key) / 1000
	st.err = ""
	return st.bitmap
}

func (a *App) vodPreviewControl(c *ui.Context, p *replaySession) {
	if p == nil || p.bundle == nil {
		return
	}
	if a.workspace.active && a.workspace.match == p {
		// The workspace owns the VOD pane; its layout buttons replace the old
		// floating preview toggle.
		return
	}
	word := "VOD 映像"
	if topBarLadder(c) == labelNarrow {
		word = "VOD"
	}
	var button ui.Element
	if a.vodPreview.open {
		button = topBarTextPill(c, "vod-preview-toggle", word,
			"VOD 映像プレビューを閉じる (Shift+V)", true).
			Role(ui.RoleToggleButton).Checked(true)
	} else {
		button = topBarTextPill(c, "vod-preview-toggle", word,
			"VOD 映像プレビューを表示 (Shift+V)", false).
			Role(ui.RoleToggleButton).Checked(false)
	}
	button.KeyShortcuts(ui.Shift, ui.KeyV)
	if button.Clicked() {
		a.toggleVODPreview(p)
		c.Invalidate()
	}
}

func (a *App) vodPreviewPanel(c *ui.Context, p *replaySession) {
	if !a.vodPreview.open || p == nil || p.bundle == nil {
		return
	}
	if a.workspace.active && a.workspace.match != nil {
		// A workspace renders the VOD in its own pane instead of floating over
		// the map, so the same video is never shown twice.
		return
	}
	a.syncVODPreview(p)
	st := &a.vodPreview

	sec := vodPreviewTimeSec(st.startSec, p.tMs)
	bitmap := a.vodPreviewFrame(sec)

	idx := vodPreviewSizeIndex(st)
	contentW, contentH := c.Size()
	width, height, shownIdx, fitIdx := fittedVODPreviewSize(contentW, contentH, idx)
	if idx > shownIdx {
		idx = shownIdx
	}
	sizeLabel := fmt.Sprintf("%d×%d", int(width), int(height))

	ui.Column(c).Key("vod-preview-panel").Absolute().Right(12).Bottom(12).
		Width(width+spaceS*2).Padding(spaceS).Gap(spaceXS).
		Background(ui.Hex(colorBGPanel).Alpha(0.97)).Radius(8).
		Border(1, controlBorder().Alpha(0.55)).
		Shadow(0, 6, 20, 0, ui.RGBA(0, 0, 0, 0.35)).
		Children(func() {
			ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "VOD").FontSize(fontSizeSmall).Bold().TextColor(ui.Hex(colorAccentStrong))
				ui.Spacer(c)
				size := ui.Button(c.Key("vod-preview-size"), sizeLabel).
					FontSize(fontSizeMeta).Padding(2, spaceS).Radius(4).
					Label("プレビューサイズ " + sizeLabel).
					Tooltip("クリックで拡大・縮小（320×180 → 480×270 → 640×360 → 800×450 → 960×540 → 1280×720）")
				if size.Clicked() {
					next := shownIdx + 1
					if next > fitIdx {
						next = 0
					}
					if next == 0 {
						st.size = 1 // index 0 (320×180), not the zero-value default
					} else {
						st.size = next + 1
					}
					c.Invalidate()
				}
				closeButton(c, "vod-preview-close", "VOD 映像プレビューを閉じる (Shift+V)", false, func() {
					a.closeVODPreview()
				})
			})
			if bitmap != nil {
				ui.Image(c, bitmap).Width(width).Height(height).Radius(4)
			} else {
				ui.Column(c).Width(width).Height(height).Radius(4).
					Background(ui.Hex(colorBGCard)).Border(1, decorativeBorder(0.25)).
					Justify(ui.Center).AlignItems(ui.Center).Children(func() {
					message := "VOD が未接続です"
					if st.decoder != nil {
						message = "フレームを読み込み中…"
					}
					if st.err != "" {
						message = st.err
					}
					ui.Text(c, message).FontSize(fontSizeMeta).TextColor(ui.Hex(colorTextMuted)).
						MaxWidth(width - spaceL)
					if st.decoder != nil {
						c.AnimationFrame()
					}
				})
			}
			ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				ui.Text(c, formatVODClock(sec)).FontSize(fontSizeMeta).Bold().
					TextColor(ui.Hex(colorText)).
					Label("VOD タイムスタンプ " + formatVODClock(sec))
				ui.Spacer(c)
				sourceLabel := "ストリーム"
				if st.local {
					sourceLabel = filepath.Base(st.source)
				}
				if st.source != "" {
					ui.Text(c, sourceLabel).FontSize(fontSizeMeta).TextColor(ui.Hex(colorTextMuted)).
						SingleLine().Ellipsis("…").MaxWidth(width / 2)
				}
			})
			boardBtn := ui.Button(c.Key("vod-preview-board"), "このラウンドをボードに").
				FillWidth().FontSize(fontSizeMeta).Padding(3, spaceS).Radius(4).
				Tooltip("いま表示中のラウンドの駒・能力・スパイク・動線から戦術ボードを作り、保存して開きます").
				Label("このラウンドの戦術ボードを作成")
			if boardBtn.Clicked() {
				if err := a.createBoardFromVODRound(p); err != nil {
					a.notifyWarning("戦術ボードを作成できませんでした", err.Error())
				}
				c.Invalidate()
			}
			if !st.local {
				if st.source == "" {
					ui.Text(c, "VOD のパスまたはストリーム URL を接続できます").
						FontSize(fontSizeMeta).TextColor(ui.Hex(colorTextMuted))
				}
				ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
					input := ui.TextInput(c, &st.input)
					input.Grow(1).Placeholder(".mp4 のパス / ストリーム URL").
						Label("VOD のパスまたは URL")
					submitted := input.Submitted()
					attach := ui.Button(c.Key("vod-preview-attach"), "接続").
						FontSize(fontSizeMeta).Padding(2, spaceS).Radius(4).
						Tooltip("入力した VOD をプレビューに接続")
					if attach.Clicked() || submitted {
						a.applyVODAttachment(p)
						c.Invalidate()
					}
					file := ui.Button(c.Key("vod-preview-file"), "ファイル…").
						FontSize(fontSizeMeta).Padding(2, spaceS).Radius(4).
						Tooltip("ローカルの .mp4 を選択")
					if file.Clicked() {
						a.pickVODPreviewFile(c, p)
					}
				})
			}
		})
}
