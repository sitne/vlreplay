package nativeui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/decision2"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/tactical"
)

// workspaceLayout is how a Match workspace splits its two panes. The VOD
// player and the active document (Match map or Board) are views of one
// workspace, never separate screens: switching tabs or layouts keeps both
// sessions alive.
type workspaceLayout int

const (
	workspaceSplit workspaceLayout = iota
	workspaceDocumentFocus
	workspaceVideoFocus
)

// workspaceState holds the documents opened for the current match. match is
// the VOD/replay session; boards are linked Board documents. activeDoc indexes
// documents() (0 is the match when one exists, otherwise the first board).
type workspaceState struct {
	active    bool
	match     *replaySession
	boards    []*replaySession
	activeDoc int
	layout    workspaceLayout
	// vodShare is the split percentage the VOD pane takes; the divider writes
	// it directly. vodShareUser keeps a drag across tab switches.
	vodShare     float32
	vodShareUser bool
	// narrow is the viewport state that chooses a smaller default VOD share,
	// so the map keeps enough width for labels on 1280-wide windows.
	narrow   bool
	aiBusy   bool
	aiResult *decision2.FrameDecision
	aiErr    string
	aiAtMs   float64
}

func workspaceHasVOD(p *replaySession) bool {
	if p == nil || p.bundle == nil {
		return false
	}
	b := p.bundle
	return strings.TrimSpace(b.SourceVODURL) != "" ||
		strings.TrimSpace(b.SourceVODFile) != "" ||
		strings.TrimSpace(b.SourceVODProxyFile) != ""
}

func (ws *workspaceState) documents() []*replaySession {
	docs := make([]*replaySession, 0, len(ws.boards)+1)
	if ws.match != nil {
		docs = append(docs, ws.match)
	}
	docs = append(docs, ws.boards...)
	return docs
}

func (a *App) beginWorkspaceForMatch(p *replaySession) {
	a.workspace = workspaceState{match: p, active: workspaceHasVOD(p), layout: workspaceDocumentFocus}
	if a.workspace.active {
		a.workspace.layout = workspaceSplit
		a.workspace.vodShare = workspaceDefaultVODShare(false)
	}
}

// workspaceDefaultVODShare gives the video the larger half while watching the
// match, and leaves a board more room for its palette. A user drag overrides it.
func workspaceDefaultVODShare(boardActive bool) float32 {
	if boardActive {
		return 38
	}
	return 46
}

func (ws *workspaceState) applyDefaultShare() {
	if !ws.vodShareUser {
		ws.vodShare = workspaceDefaultVODShare(ws.activeDoc != 0)
		if ws.narrow {
			if ws.activeDoc != 0 {
				ws.vodShare = 34
			} else {
				ws.vodShare = 36
			}
		}
	}
}

func (a *App) resetWorkspace() {
	a.destroyVODWeb()
	for _, b := range a.workspace.boards {
		if b != nil && b.stratBoard != nil {
			a.saveStratBoard(b)
		}
	}
	a.workspace = workspaceState{}
}

// ensureWorkspaceMatch promotes the current match to a workspace before a
// board is created from its VOD preview (or from a replay without a VOD).
func (a *App) ensureWorkspaceMatch(p *replaySession) {
	if p == nil {
		return
	}
	if a.workspace.match != p {
		a.resetWorkspace()
		a.workspace.match = p
		a.workspace.layout = workspaceDocumentFocus
		if workspaceHasVOD(p) {
			a.workspace.layout = workspaceSplit
		}
	}
	a.workspace.active = true
}

// openBoardDocument makes the board a linked document inside the current
// workspace. keepMatch keeps the match session (and its VOD) alive beside it;
// a standalone board from the library has no match.
func (a *App) openBoardDocument(board *tactical.StratBoard, keepMatch bool) {
	if board == nil {
		return
	}
	if !keepMatch {
		a.resetWorkspace()
		a.workspace.active = true
	}
	ws := &a.workspace
	ws.active = true

	idx := -1
	for i, b := range ws.boards {
		if b != nil && b.stratBoard != nil && b.stratBoard.ID == board.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		session := a.newStratBoardSession(board)
		ws.boards = append(ws.boards, session)
		idx = len(ws.boards) - 1
	}
	offset := 0
	if ws.match != nil {
		offset = 1
	}
	ws.activeDoc = idx + offset
	ws.applyDefaultShare()
	a.rep = ws.boards[idx]
	a.screen = screenReplay
	a.stratPicker.open = false
	a.errMsg = ""
	a.announce("戦術ボードを開きました: " + board.Title)
	a.publishShare(a.rep)
}

func (a *App) selectWorkspaceDoc(c *ui.Context, index int) {
	ws := &a.workspace
	docs := ws.documents()
	if index < 0 || index >= len(docs) {
		return
	}
	if a.rep != nil && a.rep.stratBoard != nil {
		a.saveStratBoard(a.rep)
	}
	if ws.match != nil && ws.match.clock.isPlaying() {
		ws.match.clock.pause(c.Now())
	}
	a.pauseVODWeb()
	ws.activeDoc = index
	ws.applyDefaultShare()
	a.rep = docs[index]
	a.screen = screenReplay
	a.errMsg = ""
	a.player.open = false
	a.applyDisplayPrefs(a.rep)
	c.Invalidate()
}

func shortWorkspaceLabel(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if maxRunes > 0 && len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return s
}

func (a *App) workspaceTabBar(c *ui.Context) {
	ws := &a.workspace
	docs := ws.documents()
	if ws.match == nil || len(docs) == 0 {
		return
	}
	ui.Row(c).FillWidth().Padding(5, 12).Gap(8).AlignItems(ui.Center).
		Background(ui.Hex(colorBGPanel).Alpha(0.72)).
		Children(func() {
			ui.Text(c, "WORKSPACE").FontSize(fontSizeSmall).Bold().
				TextColor(ui.Hex(colorAccentStrong))
			for i, doc := range docs {
				label := "試合"
				title := "試合"
				if doc.stratBoard != nil {
					title = "戦術ボード: " + doc.stratBoard.Title
					label = fmt.Sprintf("%d %s", i, shortWorkspaceLabel(doc.stratBoard.Title, 18))
					if label == "" {
						label = "ボード"
					}
				}
				btn := ui.Button(c.Key(fmt.Sprintf("workspace-doc-%d", i)), label).
					FontSize(fontSizeBody).Padding(6, 10).Radius(6).MinHeight(34).
					Tooltip(title)
				if i == ws.activeDoc {
					btn = btn.Background(ui.Hex(colorAccentStrong).Alpha(0.28)).
						Border(1, ui.Hex(colorAccentStrong).Alpha(0.55)).
						TextColor(ui.Hex(colorText))
				}
				if btn.Clicked() {
					a.selectWorkspaceDoc(c, i)
				}
			}
			add := ui.Button(c.Key("workspace-add-board"), "＋ ボード").
				FontSize(fontSizeBody).Padding(6, 10).Radius(6).MinHeight(34).
				Tooltip("現在のラウンドから戦術ボードを作成")
			if add.Clicked() {
				_ = a.createBoardFromVODRound(ws.match)
				c.Invalidate()
			}
			ui.Spacer(c)
			if workspaceHasVOD(ws.match) {
				layouts := []struct {
					key   string
					label string
					tip   string
				}{
					{"workspace-layout-split", "並べて表示", "動画と地図を左右に表示（境界をドラッグで幅調整）"},
					{"workspace-layout-doc", "地図を広く", "動画を隠して地図だけを大きく表示"},
					{"workspace-layout-video", "動画を広く", "地図を隠して動画だけを大きく表示"},
				}
				for i, l := range layouts {
					b := ui.Button(c.Key(l.key), l.label).
						FontSize(fontSizeBody).Padding(6, 10).Radius(6).MinHeight(34).
						Tooltip(l.tip)
					if int(ws.layout) == i {
						b = b.Background(ui.Hex(colorAccentStrong).Alpha(0.28)).
							Border(1, ui.Hex(colorAccentStrong).Alpha(0.55)).
							TextColor(ui.Hex(colorText))
					}
					if b.Clicked() {
						ws.layout = workspaceLayout(i)
						if ws.layout == workspaceDocumentFocus {
							if ws.match != nil && ws.match.clock.isPlaying() {
								ws.match.clock.pause(c.Now())
							}
							a.pauseVODWeb()
						}
						c.Invalidate()
					}
				}
			}
		})
}

func fitWorkspaceVideo(maxW, maxH float32) (float32, float32) {
	if maxW < 160 {
		maxW = 160
	}
	if maxH < 90 {
		maxH = 90
	}
	w := maxW
	h := w * 9 / 16
	if h > maxH {
		h = maxH
		w = h * 16 / 9
	}
	return w, h
}

func workspaceSplitVideoWidth(contentW, contentH float32, boardActive bool) float32 {
	share := float32(0.37)
	minW := float32(300)
	if boardActive {
		// The board's palette and tool rail need room; keep the VOD reference
		// visible without squeezing the canvas to a thumbnail.
		share, minW = 0.29, 260
	}
	desired := contentW * share
	if desired < minW {
		desired = minW
	}
	if desired > 620 {
		desired = 620
	}
	w, _ := fitWorkspaceVideo(desired, contentH-190)
	return w
}

func (a *App) workspaceVODPane(c *ui.Context, p *replaySession, maxW float32) {
	ws := &a.workspace
	a.syncWorkspaceVOD(p)
	st := &a.vodPreview
	webActive := a.vodWebReady(p)
	sec := vodPreviewTimeSec(st.startSec, p.tMs)
	var bitmap *ui.Bitmap
	if !webActive {
		bitmap = a.vodPreviewFrame(sec)
	}
	cw, ch := c.Size()
	if maxW <= 0 {
		if ws.layout == workspaceSplit {
			maxW = cw - 44
		} else {
			maxW = cw - 28
		}
	}
	w, h := fitWorkspaceVideo(maxW, ch-190)
	if ws.layout == workspaceVideoFocus {
		w, h = fitWorkspaceVideo(cw-28, ch-150)
	}

	ui.Column(c).Width(w+spaceS*2).Padding(spaceS).Gap(spaceXS).
		Background(ui.Hex(colorBGPanel).Alpha(0.97)).Radius(8).
		Border(1, controlBorder().Alpha(0.55)).
		Children(func() {
			ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "VOD").FontSize(fontSizeSmall).Bold().
					TextColor(ui.Hex(colorAccentStrong))
				if webActive {
					ui.Text(c, "YouTube").FontSize(fontSizeSmall).
						TextColor(ui.Hex(colorTextMuted))
				}
				ui.Spacer(c)
				if ws.layout == workspaceSplit && w >= 500 {
					ui.Text(c, "↔ 境界をドラッグで幅調整").FontSize(fontSizeSmall).
						TextColor(ui.Hex(colorTextMuted))
				}
				ui.Text(c, formatVODClock(sec)).FontSize(fontSizeBody).Bold().
					TextColor(ui.Hex(colorText)).Label("VOD タイムスタンプ " + formatVODClock(sec))
			})
			if webActive {
				// A WebView stretches to its container; without a fixed-size Box it
				// would eat the whole pane height and crush the controls below it.
				ui.Box(c).Width(w).Height(h).Shrink(0).Radius(4).Clip().Children(func() {
					ui.WebView(c, a.vodWeb.web).Fill()
				})
			} else if bitmap != nil {
				ui.Image(c, bitmap).Width(w).Height(h).Radius(4)
			} else {
				ui.Column(c).Width(w).Height(h).Radius(4).
					Background(ui.Hex(colorBGCard)).Border(1, decorativeBorder(0.25)).
					Justify(ui.Center).AlignItems(ui.Center).Gap(spaceXS).Children(func() {
					message := "VOD が未接続です"
					if st.decoder != nil {
						message = "フレームを読み込み中…"
					}
					if st.err != "" {
						message = st.err
					}
					ui.Text(c, message).FontSize(fontSizeMeta).
						TextColor(ui.Hex(colorTextMuted)).MaxWidth(w - spaceL)
					if st.source == "" {
						ui.Row(c).Gap(spaceXS).AlignItems(ui.Center).Children(func() {
							input := ui.TextInput(c, &st.input)
							input.Grow(1).Placeholder(".mp4 のパス / ストリーム URL").
								Label("VOD のパスまたは URL")
							submitted := input.Submitted()
							attach := ui.Button(c.Key("workspace-vod-attach"), "接続").
								FontSize(fontSizeMeta).Padding(2, spaceS).Radius(4)
							if attach.Clicked() || submitted {
								a.applyVODAttachment(p)
								c.Invalidate()
							}
							file := ui.Button(c.Key("workspace-vod-file"), "ファイル…").
								FontSize(fontSizeMeta).Padding(2, spaceS).Radius(4)
							if file.Clicked() {
								a.pickVODPreviewFile(c, p)
							}
						})
					}
					if st.decoder != nil {
						c.AnimationFrame()
					}
				})
			}
			now := c.Now()
			if !webActive {
				playing := p.clock.isPlaying()
				ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
					playLabel := "再生"
					if playing {
						playLabel = "一時停止"
					}
					play := ui.Button(c.Key("workspace-vod-play"), playLabel).
						FontSize(fontSizeBody).Padding(5, 10).Radius(6).MinHeight(32)
					if play.Clicked() {
						if playing {
							p.clock.pause(now)
						} else {
							p.clock.play(now)
						}
						c.Invalidate()
					}
					seekMs := float64(p.tMs)
					slider := ui.Slider(c, &seekMs, 0, p.durationMs).
						Grow(1).MinWidth(90).Label("VOD シーク").
						Tooltip("VOD の再生位置")
					if slider.Changed() {
						p.clock.pause(now)
						p.clock.seek(seekMs, now)
						p.prepare(seekMs)
						c.Invalidate()
					}
				})
			}
			ui.Row(c).FillWidth().Gap(spaceS).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "R"+strconvItoa(roundNumberAt(p))).FontSize(fontSizeBody).Bold().
					TextColor(ui.Hex(colorTextMuted))
				ui.Spacer(c)
				aiLabel := "AIでHUD確認"
				if ws.aiBusy {
					aiLabel = "AI確認中…"
				}
				ai := ui.Button(c.Key("workspace-ai-hud"), aiLabel).
					FontSize(fontSizeBody).Padding(5, 10).Radius(6).MinHeight(32).
					Tooltip("いま映っているHUDのスコア・タイマー・スパイクをAIが読み取ります")
				if ai.Clicked() {
					a.runWorkspaceAIHUD(c, p)
				}
				if st.source != "" {
					// The header already shows the absolute VOD clock. This
					// read-out is the clip time, so its two sides share one
					// denominator (the old 06:09:47 / 00:51:58 mixed an
					// absolute VOD time with a clip duration).
					ui.Text(c, "クリップ "+formatVODClock(p.tMs/1000)+" / "+formatVODClock(p.durationMs/1000)).
						FontSize(fontSizeBody).TextColor(ui.Hex(colorTextMuted))
				}
			})
			if result := ws.aiResult; result != nil {
				text := aiHUDResultText(result)
				color := colorText
				if math.Abs(p.tMs-ws.aiAtMs) > 1500 {
					// An AI reading is about the frame at request time. After
					// seeking or playing on, label it as previous rather than
					// letting it look like the current frame's verdict.
					text = "前回のAI結果: " + text
					color = colorTextMuted
				}
				ui.Text(c, text).FontSize(fontSizeBody).TextColor(ui.Hex(color)).
					SingleLine().Ellipsis("…").MaxWidth(w)
			} else if ws.aiErr != "" {
				ui.Text(c, "AI: "+ws.aiErr).FontSize(fontSizeBody).
					TextColor(ui.Hex(colorWarn)).MaxWidth(w)
			}
			if a.vodWeb.err != "" {
				ui.Text(c, "YouTube: "+a.vodWeb.err).FontSize(fontSizeBody).
					TextColor(ui.Hex(colorWarn)).MaxWidth(w)
			}
			if webActive && a.vodWeb.muted && p.clock.isPlaying() {
				ui.Text(c, "YouTubeが音声付きの自動再生を許可しなかったため、ミュートで再生しています（YouTubeの音量ボタンで解除できます）").
					FontSize(fontSizeSmall).TextColor(ui.Hex(colorWarn)).MaxWidth(w)
			}
			if webActive && a.vodWeb.outOfRange {
				rangeStart := a.vodPreview.startSec
				if rangeStart == 0 {
					rangeStart = p.bundle.SourceVODStartSec
				}
				rangeEnd := rangeStart + p.durationMs/1000
				ui.Row(c).FillWidth().Gap(spaceS).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "YouTubeの位置がリプレイ範囲外です（解析範囲 "+formatVODClock(rangeStart)+"〜"+formatVODClock(rangeEnd)+"）").
						FontSize(fontSizeSmall).TextColor(ui.Hex(colorWarn)).SingleLine().Ellipsis("…").MaxWidth(w - 150)
					ui.Spacer(c)
					back := ui.Button(c.Key("workspace-vod-back-in-range"), "リプレイ位置へ戻す").
						FontSize(fontSizeSmall).Padding(5, 10).MinHeight(30).
						Tooltip("YouTubeの再生位置を、いまのリプレイ位置へ戻します")
					if back.Clicked() {
						a.seekVODWeb(p.tMs)
						if !p.clock.isPlaying() {
							a.beginPausedSeek(now)
						}
						a.vodWeb.outOfRange = false
						c.Invalidate()
					}
				})
			}
			a.workspaceRoundList(c, p)
		})
}

// workspaceRoundList fills the space under the video with the thing a human
// actually needs there: a readable jump list of rounds. It replaces the old
// dead area below a small frame; the round rail along the bottom stays for
// glanceable match flow, while this list is the near-the-video navigator.
func (a *App) workspaceRoundList(c *ui.Context, p *replaySession) {
	if p == nil || p.bundle == nil || len(p.bundle.Rounds) == 0 {
		return
	}
	now := c.Now()
	ui.Column(c).FillWidth().Grow(1).Gap(4).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "ラウンド").FontSize(fontSizeBody).Bold().
				TextColor(ui.Hex(colorText))
			ui.Spacer(c)
			ui.Textf(c, "%d / %d", p.roundIndex+1, len(p.bundle.Rounds)).
				FontSize(fontSizeSmall).TextColor(ui.Hex(colorTextMuted))
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				for index := range p.bundle.Rounds {
					round := &p.bundle.Rounds[index]
					outcome := roundOutcomeOf(round)
					active := index == p.roundIndex
					length := float64(round.EndMs-round.ResetMs) / 1000
					row := ui.Row(c.Key(workspaceRoundKey{index})).FillWidth().Height(34).
						Padding(0, 8).Gap(8).Radius(5).AlignItems(ui.Center).
						Cursor(ui.CursorPointer).Role(ui.RoleButton).
						Label(fmt.Sprintf("ラウンド%d %s %s", round.RoundNumber+1, outcome.winLabel, replay.FormatClock(length))).
						Tooltip(fmt.Sprintf("ラウンド%d へ移動", round.RoundNumber+1))
					if active {
						row = row.Background(ui.Hex(colorAccentStrong).Alpha(0.20)).
							Border(1, ui.Hex(colorAccentStrong).Alpha(0.75))
					} else {
						row = row.Background(ui.Hex(colorBGCard).Alpha(0.55)).
							Border(1, ui.Hex(colorTextMuted).Alpha(0.14))
					}
					row.Children(func() {
						ui.Box(c).Width(3).Height(18).Radius(2).
							Background(ui.Hex(outcome.winColorHex()))
						numberColor := ui.Hex(colorTextMuted)
						if active {
							numberColor = ui.Hex(colorAccentStrong)
						}
						ui.Textf(c, "R%d", round.RoundNumber+1).FontSize(fontSizeBody).Bold().
							TextColor(numberColor)
						ui.Text(c, outcome.winLabel).FontSize(fontSizeSmall).
							TextColor(ui.Hex(colorTextMuted))
						ui.Spacer(c)
						ui.Text(c, replay.FormatClock(length)).FontSize(fontSizeSmall).
							TextColor(ui.Hex(colorTextMuted))
					})
					if row.Clicked() {
						p.seekTo(float64(round.ResetMs), now, c)
					}
				}
			})
		})
	})
}

type workspaceRoundKey struct{ index int }

func aiHUDResultText(d *decision2.FrameDecision) string {
	if d == nil {
		return ""
	}
	if !d.IsLiveMatch {
		return fmt.Sprintf("AI %s: 試合画面ではありません", formatVODClock(d.TimestampSec))
	}
	score := "?-?"
	if d.LeftScore != nil && d.RightScore != nil {
		score = fmt.Sprintf("%d-%d", *d.LeftScore, *d.RightScore)
	}
	clock := "タイマー?"
	if d.TimerSec != nil {
		clock = fmt.Sprintf("%d:%02d", *d.TimerSec/60, *d.TimerSec%60)
	}
	spike := "スパイクなし"
	if d.SpikePlanted {
		spike = "スパイク設置"
	}
	return fmt.Sprintf("AI %s: %s / %s / %s",
		formatVODClock(d.TimestampSec), score, clock, spike)
}

// cropWorkspaceHUD cuts the top-center broadcast scoreboard (the same 44% x
// 16% region RoundSeek reads) from a decoded VOD frame.
func cropWorkspaceHUD(frame *image.RGBA) (*image.RGBA, bool) {
	if frame == nil {
		return nil, false
	}
	b := frame.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 100 || h < 60 {
		return nil, false
	}
	x0 := b.Min.X + int(float64(w)*0.28)
	cw := int(float64(w) * 0.44)
	ch := int(float64(h) * 0.16)
	if cw < 2 || ch < 2 {
		return nil, false
	}
	rect := image.Rect(x0, b.Min.Y, x0+cw, b.Min.Y+ch).Intersect(b)
	if rect.Empty() {
		return nil, false
	}
	out := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	for y := 0; y < rect.Dy(); y++ {
		copy(out.Pix[y*out.Stride:y*out.Stride+rect.Dx()*4],
			frame.Pix[(rect.Min.Y+y-frame.Rect.Min.Y)*frame.Stride+(rect.Min.X-frame.Rect.Min.X)*4:])
	}
	return out, true
}

func (a *App) decision2Key() string {
	if key := decision2.APIKeyFromEnv(); key != "" {
		return key
	}
	if a.paths.DataDir == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(a.paths.DataDir, "gemini_key.txt"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func (a *App) runWorkspaceAIHUD(c *ui.Context, p *replaySession) {
	ws := &a.workspace
	if ws.aiBusy {
		return
	}
	ws.aiErr = ""
	ws.aiResult = nil
	ws.aiAtMs = p.tMs
	st := &a.vodPreview
	key := a.decision2Key()
	if key == "" {
		ws.aiErr = "GEMINI_API_KEY が未設定です"
		return
	}
	webActive := a.vodWebReady(p)
	var (
		crop *image.RGBA
		ok   bool
		sec  float64
	)
	if webActive {
		crop, ok = a.captureVODWebHUD()
		sec = vodPreviewTimeSec(st.startSec, p.tMs)
		if webSec, hasWebSec := a.vodWebCurrentSec(); hasWebSec {
			sec = webSec
		}
		if !ok {
			ws.aiErr = "VOD画面を取得できませんでした"
			return
		}
	} else {
		frame := st.frameImage
		if frame == nil {
			ws.aiErr = "先にVODフレームを読み込んでください"
			return
		}
		crop, ok = cropWorkspaceHUD(frame)
		if !ok {
			ws.aiErr = "HUDを切り出せませんでした"
			return
		}
		// Report the time of the decoded frame that was actually sent. The VOD
		// decoder may still be catching up to a just-changed playhead.
		sec = st.frameSec
		if sec <= 0 {
			sec = vodPreviewTimeSec(st.startSec, p.tMs)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, crop); err != nil {
		ws.aiErr = err.Error()
		return
	}
	imageBytes := buf.Bytes()
	ws.aiBusy = true
	a.runAsync(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		client := decision2.NewClient(key)
		client.ImageResolution = "medium"
		result, err := client.EvaluateHUD(ctx, imageBytes, "image/png", sec)
		a.deferToUI(func() {
			ws.aiBusy = false
			if err != nil {
				ws.aiErr = err.Error()
				ws.aiResult = nil
			} else {
				ws.aiErr = ""
				ws.aiResult = &result
			}
			c.Invalidate()
		})
	})
}

func roundNumberAt(p *replaySession) int {
	if p == nil || p.bundle == nil {
		return 0
	}
	if r := p.bundle.RoundAt(float64(p.tMs)); r != nil {
		return r.RoundNumber + 1
	}
	return 0
}

func strconvItoa(v int) string {
	return fmt.Sprintf("%d", v)
}

func (a *App) syncWorkspaceVOD(p *replaySession) {
	if p == nil || p.bundle == nil {
		return
	}
	if !a.vodPreview.open || a.vodPreview.sessionID != p.id {
		a.vodPreview.open = true
		a.vodPreview.sessionID = p.id
		a.refreshVODPreviewSource(p)
	}
	a.syncVODPreview(p)
}

// toggleWorkspaceVODLayout flips between the split view and hiding the VOD
// pane. It is the workspace counterpart of the old floating VOD preview key.
func (a *App) toggleWorkspaceVODLayout() {
	ws := &a.workspace
	if !ws.active || ws.match == nil {
		return
	}
	if ws.layout == workspaceDocumentFocus {
		ws.layout = workspaceSplit
	} else {
		ws.layout = workspaceDocumentFocus
	}
}

func (a *App) advanceWorkspaceMatch(c *ui.Context, p *replaySession) {
	if p == nil || p.bundle == nil {
		return
	}
	now := c.Now()
	if exporting := a.export.phase.busy(); exporting {
		if p.clock.isPlaying() {
			p.clock.pause(now)
		}
		return
	}
	if p.advanceZoom(now) || p.clock.isPlaying() {
		c.AnimationFrame()
	}
	t := p.clock.advance(now)
	p.prepare(t)
}

func (a *App) workspaceView(c *ui.Context) {
	ws := &a.workspace
	if ws.match == nil || a.rep == nil {
		a.replayView(c)
		return
	}
	if contentW, _ := c.Size(); (contentW < 1500) != ws.narrow {
		ws.narrow = contentW < 1500
		ws.applyDefaultShare()
	}
	// When the board is active (or the VOD pane hides the document pane), the
	// match clock still runs while the VOD player is visible.
	if ws.match.bundle != nil && (ws.activeDoc != 0 || ws.layout == workspaceVideoFocus) {
		a.advanceWorkspaceMatch(c, ws.match)
	}
	if ws.match.clock.isPlaying() || ws.layout == workspaceVideoFocus || ws.activeDoc != 0 {
		// Keep the dock's VOD decoder/frame state current even while hidden.
		if workspaceHasVOD(ws.match) {
			a.syncWorkspaceVOD(ws.match)
		}
	}
	if workspaceHasVOD(ws.match) {
		a.ensureWorkspaceVODWeb(ws.match)
		if ws.layout != workspaceDocumentFocus {
			a.syncWorkspaceVODWeb(c, ws.match)
		}
	}
	ui.Column(c).Fill().Gap(0).Children(func() {
		a.workspaceTabBar(c)
		if !workspaceHasVOD(ws.match) {
			ui.Box(c).Grow(1).Children(func() { a.replayView(c) })
			return
		}
		switch ws.layout {
		case workspaceVideoFocus:
			ui.Row(c).Grow(1).FillWidth().Padding(0, 10, 10, 10).Children(func() {
				a.workspaceVODPane(c, ws.match, 0)
			})
		case workspaceSplit:
			defaultShare := workspaceDefaultVODShare(ws.activeDoc != 0)
			contentW, _ := c.Size()
			vidW := contentW*ws.vodShare/100 - 40
			if vidW < 220 {
				vidW = 220
			}
			split := ui.SplitPercent(c, &ws.vodShare, func() {
				ui.Box(c).Fill().Padding(0, 10, 6, 10).Children(func() {
					a.workspaceVODPane(c, ws.match, vidW)
				})
			}, func() {
				ui.Box(c).Fill().Padding(0, 6, 10, 10).Children(func() {
					a.replayView(c)
				})
			}).Grow(1).FillWidth().SplitReset(defaultShare)
			if split.Changed() {
				ws.vodShareUser = true
				c.Invalidate()
			}
		default:
			ui.Box(c).Grow(1).Children(func() { a.replayView(c) })
		}
	})
}
