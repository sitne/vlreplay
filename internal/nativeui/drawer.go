package nativeui

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/session"
)

// The coaching drawer: the native counterpart of src/components/CoachingDrawer.tsx.
// It docks to the right of the map (or floats over it in a narrow window) and
// shows the three WebView tabs:
//
//   - 仮説・メモ: the coach hypotheses and timestamped notes, edited and stored
//     through session.SessionData (the same store, keys and save path as the
//     drawing layer's per-round drawings),
//   - 戦術分析: the current round's v2t analytics (economy matchup, formation
//     with its legend, state summary, localized key swings and the playbook
//     rows), read-only,
//   - スライド: the current round's key-frame slides, decoded from the v2t
//     library's slides directory and seeking to the slide's replay time.
//
// The drawer's own state (open, tab, text being typed, per-tab scroll, slide
// selection and decoded bitmaps) lives on App, so it survives frames and the
// double view pass MyGo may run; only the replay-owned data lives in
// replaySession. Slide bitmaps are decoded once and cached, never per frame.
type drawerState struct {
	open bool
	tab  int

	// hypothesisInput and noteInput are the text boxes being edited.
	hypothesisInput string
	noteInput       string

	// slideRound is the 1-based round slideIndex belongs to; when the drawer
	// shows another round the slides tab starts again at its first slide.
	slideRound int
	slideIndex int
	// slideBitmaps caches the decoded slide images by absolute path, and
	// slideMisses the paths that could not be decoded, so neither is retried
	// on every frame.
	slideBitmaps map[string]*ui.Bitmap
	slideMisses  map[string]bool

	// A scroll position per tab, so switching tabs does not move the others.
	scroll [drawerTabCount]ui.ScrollState

	textFocused  bool
	blurOnEscape bool

	// confirmHypothesisDelete and confirmNoteDelete hold the entry whose delete
	// button was pressed once: the drawer asks 削除しますか？ like the picker's
	// rows before it removes anything (F-19, one delete rule for both surfaces).
	confirmHypothesisDelete string
	confirmNoteDelete       string
}

// Drawer layout constants.
const (
	drawerTabNotes = iota
	drawerTabAnalytics
	drawerTabWatchparty
	drawerTabSlides
	drawerTabCount
)

const (
	// drawerWidth is the docked panel's width, in the WebView's 312 px rail
	// range but a little wider for the native controls (the milestone asks
	// for ~330–360).
	drawerWidth = 344
	// drawerNarrowWidth is the content width under which the drawer floats
	// over the map instead of taking room from it. It is the full-label rung of
	// the responsive scale (960 / 1100 / 1280, F-28): below 1280 the docked
	// panel would leave the map — the object every insight refers to — less
	// than a readable canvas, so the drawer overlays it and the map keeps its
	// full width (F-05; the old 980 threshold dated from the WebView's
	// three-quarter split). Context.Size is the window's content size, so this
	// is a real measurement rather than a guess at the layout.
	drawerNarrowWidth = 1280
	// drawerOverlayMargin is the room the floating panel leaves around itself
	// inside the map box.
	drawerOverlayMargin = 10
	// drawerSlideImageHeight is the height of the slide preview: the images
	// are 1483×855 (about 1.73:1), so this fits the drawer width with room
	// for the controls under it.
	drawerSlideImageHeight = 176
	// drawerSlideBitmapMaxSide caps a decoded slide bitmap's longer side: the
	// drawer shows it ~320 DIPs wide, so a 1024 px image is plenty and keeps
	// the bitmap cache small (a full-size WebP would be ~5 MB each).
	drawerSlideBitmapMaxSide = 1024
)

// Hypothesis statuses, as src/types/replay.ts and src/app/useCoachingNotes.ts
// spell them.
const (
	hypothesisStatusUnverified = "unverified"
	hypothesisStatusSupported  = "supported"
	hypothesisStatusRefuted    = "refuted"
)

// drawerTabs are the tab labels, in the WebView's order and tone.
var drawerTabs = [drawerTabCount]string{"仮説・メモ", "戦術分析", "動画・検索", "スライド"}

// drawerSeq numbers hypotheses and notes made in this process, so two made in
// the same nanosecond still get distinct IDs (as the WebView's Date.now IDs do
// not).
var drawerSeq atomic.Uint64

// newDrawerID returns an ID with the WebView's prefix for the entry kind, made
// unique by the process clock plus a counter.
func newDrawerID(prefix string) string {
	return prefix + strconv.FormatInt(time.Now().UnixNano(), 36) + "_" +
		strconv.FormatUint(drawerSeq.Add(1), 36)
}

// SetDrawerOpen opens or closes the coaching drawer. It is exported so a
// startup flag can open the drawer for screenshot verification; pressing 分析
// in the replay top bar toggles the same state. The flag is part of the app
// state, so a restart comes back with the drawer as the user left it.
func (a *App) SetDrawerOpen(open bool) {
	if a.drawer.open != open {
		a.drawer.open = open
		a.saveNativeState()
	}
}

// resetDrawerForReplay clears the per-replay part of the drawer when another
// replay opens: the WebView remounts the drawer with a new replay, so the tab
// starts on 仮説・メモ and the slide cache belongs to the old replay. The open
// flag itself is the user's, and survives opening another replay.
func (a *App) resetDrawerForReplay() {
	a.drawer.tab = drawerTabNotes
	a.drawer.hypothesisInput = ""
	a.drawer.noteInput = ""
	a.drawer.slideRound = 0
	a.drawer.slideIndex = 0
	a.drawer.slideBitmaps = map[string]*ui.Bitmap{}
	a.drawer.slideMisses = map[string]bool{}
	a.drawer.scroll = [drawerTabCount]ui.ScrollState{}
	a.drawer.confirmHypothesisDelete = ""
	a.drawer.confirmNoteDelete = ""
	a.drawer.textFocused = false
	a.drawer.blurOnEscape = false
	a.watchparty = watchpartyState{}
}

// drawerOverlay reports whether the drawer should float over the map. The
// content width comes from Context.Size, which in a test is the tester's
// window size and in the app the window's content size.
func (a *App) drawerOverlay(c *ui.Context) bool {
	width, _ := c.Size()
	return width < drawerNarrowWidth
}

// drawerPanel builds the drawer: the tab row with the close button, then the
// active tab's body in a scroll container that keeps its own position per tab.
func (a *App) drawerPanel(c *ui.Context, p *replaySession, overlay bool) {
	panel := ui.Column(c).Width(drawerWidth).Padding(spaceS).Gap(spaceS).
		Background(ui.Hex(colorBGPanel)).Radius(8).
		Border(1, decorativeBorder(0.16))
	if overlay {
		// Absolute inside the map box: right/top/bottom margins, so the map
		// keeps its full width and the panel floats over it.
		panel.Absolute().Top(drawerOverlayMargin).Bottom(drawerOverlayMargin).
			Right(drawerOverlayMargin)
	} else {
		panel.FillHeight()
	}
	panel.Children(func() {
		// DRS-8: the スライド tab only exists while the replay carries a slide
		// manifest, as CoachingDrawer.tsx hides it for a replay without slides.
		// A tab left on スライド by a previous replay falls back to 仮説・メモ,
		// so the drawer is never left on an unavailable tab.
		hasSlides := p.extras != nil && len(p.extras.Slides) > 0
		if !hasSlides && a.drawer.tab == drawerTabSlides {
			a.drawer.tab = drawerTabNotes
		}
		tabs := drawerTabs[:]
		if !hasSlides {
			tabs = drawerTabs[:drawerTabSlides]
		}
		ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			ui.Tabs(c, &a.drawer.tab, tabs...)
			ui.Spacer(c)
			// One close affordance for every dialog and the drawer: the ✕ icon
			// with Label("閉じる") and the Esc shortcut (F-35).
			close := closeButton(c, "drawer-close", "分析ドロワーを閉じる (Esc)", false, func() {
				a.drawer.open = false
				a.saveNativeState()
			})
			if a.drawer.blurOnEscape {
				close.Focus()
				a.drawer.blurOnEscape = false
			}
		})
		a.drawer.textFocused = false
		body := ui.Scroll(c).Grow(1).Scrollbars(true)
		body.TrackScroll(&a.drawer.scroll[a.drawer.tab])
		body.Children(func() {
			ui.Column(c).FillWidth().Gap(spaceS).Children(func() {
				switch a.drawer.tab {
				case drawerTabAnalytics:
					a.drawerAnalytics(c, p)
				case drawerTabWatchparty:
					a.drawerWatchparty(c, p)
				case drawerTabSlides:
					a.drawerSlides(c, p)
				default:
					a.drawerNotes(c, p)
				}
			})
		})
	})
}

// drawerRoundLabel is the current round as the drawer shows it: "R1", or "—"
// when the replay has no rounds.
func drawerRoundLabel(p *replaySession) string {
	if p.bundle == nil || len(p.bundle.Rounds) == 0 || p.roundNumber <= 0 {
		return "—"
	}
	return "R" + strconv.Itoa(p.roundNumber)
}

// roundLocalMs is the playhead's position inside the showing round.
func (p *replaySession) roundLocalMs() float64 {
	if p.bundle == nil || p.roundIndex < 0 || p.roundIndex >= len(p.bundle.Rounds) {
		return 0
	}
	return p.tMs - float64(p.bundle.Rounds[p.roundIndex].ResetMs)
}

// roundResetMs returns the global start of a 1-based round number: the
// analytics companion's timeline offsets when present, else the bundle's round
// resets. It reports false when neither knows the round.
func (p *replaySession) roundResetMs(roundNum int) (int64, bool) {
	if roundNum >= 1 {
		if p.extras != nil && roundNum-1 < len(p.extras.RoundTimeOffsets) {
			return p.extras.RoundTimeOffsets[roundNum-1], true
		}
		if p.bundle != nil && roundNum-1 < len(p.bundle.Rounds) {
			return p.bundle.Rounds[roundNum-1].ResetMs, true
		}
	}
	return 0, false
}

// canRecord reports whether the current round and playhead exist, so a
// hypothesis or note can be stamped with them.
func (p *replaySession) canRecord() bool {
	return p.bundle != nil && len(p.bundle.Rounds) > 0 && p.roundNumber > 0
}

// formatDrawerClock formats milliseconds as the drawer's round-local "m:ss".
func formatDrawerClock(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	sec := ms / 1000
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

// formatDrawerClockPtr formats an optional timestamp, or "—" when it is absent.
func formatDrawerClockPtr(ms *int64) string {
	if ms == nil {
		return "—"
	}
	return formatDrawerClock(*ms)
}

// formatDrawerDelta formats a win-probability change as the WebView does:
// "+14%" or "-13%", with no decimal.
func formatDrawerDelta(delta float64) string {
	return fmt.Sprintf("%+.0f%%", delta*100)
}

// drawerDeltaColor colors a win-probability change: up is the defenders' green
// (the WebView's --state-ok), down is danger red.
func drawerDeltaColor(delta float64) ui.Color {
	switch {
	case delta > 0:
		return ui.Hex(colorDefender)
	case delta < 0:
		return ui.Hex(colorDanger)
	default:
		return ui.Hex(colorTextMuted)
	}
}

// drawerStatusLabel is the Japanese badge of a hypothesis status.
func drawerStatusLabel(status string) (string, ui.Color) {
	switch status {
	case hypothesisStatusSupported:
		return "支持", ui.Hex(colorDefender)
	case hypothesisStatusRefuted:
		return "棄却", ui.Hex(colorDanger)
	default:
		return "未検証", ui.Hex(colorTextMuted)
	}
}

// drawerTeamLabels labels the two teams' economy by which one attacked, as the
// WebView's drawer does.
func drawerTeamLabels(attackerTeam string) (teamA, teamB string) {
	switch attackerTeam {
	case "A":
		return "攻め(ATK) Team A", "守り(DEF) Team B"
	case "B":
		return "守り(DEF) Team A", "攻め(ATK) Team B"
	default:
		return "Team A", "Team B"
	}
}

// dashIfEmpty returns value, or "-" when it is blank (the WebView shows
// `buyTypeA || '-'`).
func dashIfEmpty(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}

// 仮説・メモ ---------------------------------------------------------------

// drawerNotes builds the hypotheses tracker and the timestamped notes: the
// same entries, handlers and auto-save as src/app/useCoachingNotes.ts, stored
// in session.SessionData.Hypotheses and .Annotations.
func (a *App) drawerNotes(c *ui.Context, p *replaySession) {
	t := a.theme
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		ui.Text(c, "仮説トラッカー").FontSize(fontSizeSmall).Bold().TextColor(t.Accent)
		if p.saveErr != "" {
			// A session-save failure is a persistent status line with an icon,
			// not the muted auto-save hint (F-48).
			statusErrorLine(c, p.saveErr)
			return
		}
		ui.Text(c, "変更は自動保存されます。").FontSize(fontSizeSmall).
			TextColor(t.TextMuted).SingleLine()
	})
	hypothesisInputFocused := false
	if p.canRecord() {
		ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			input := ui.TextInput(c, &a.drawer.hypothesisInput)
			input.Grow(1).Placeholder("仮説を追加 (例: 相手A前詰め傾向)").
				Label("仮説を追加")
			hypothesisInputFocused = input.Focused()
			submitted := input.Submitted()
			// One verb for adding a text entry, in both sections (F-43): the
			// label and tooltip say which list it goes to.
			if ui.Button(c.Key("hypothesis-add"), "追加").
				Label("追加（仮説）").
				Tooltip("入力した仮説をこのラウンドに追加").
				Clicked() || submitted {
				if a.addHypothesis(p) {
					c.Invalidate()
				}
			}
		})
	}
	hyps := p.sess.Hypotheses
	// The empty state repeats what the placeholder already says while the
	// field has the focus; show it only to someone who has not started typing
	// (F-43).
	if len(hyps) == 0 && !hypothesisInputFocused {
		ui.Text(c, "仮説はまだ登録されていません。").FontSize(fontSizeSmall).TextColor(t.TextMuted)
	}
	for i := range hyps {
		a.hypothesisRow(c, p, hyps[i])
	}

	decorativeRule(c)
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		if p.canRecord() {
			ui.Textf(c, "タイムスタンプメモ (現在 %s %s)",
				drawerRoundLabel(p), formatDrawerClock(int64(p.roundLocalMs()))).
				FontSize(fontSizeSmall).Bold().TextColor(t.Accent)
		} else {
			ui.Text(c, "タイムスタンプメモ").FontSize(fontSizeSmall).Bold().TextColor(t.Accent)
		}
	})
	noteInputFocused := false
	if p.canRecord() {
		ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			input := ui.TextInput(c, &a.drawer.noteInput)
			input.Grow(1).Placeholder("現在時刻にメモを追加...").
				Label("メモを追加")
			noteInputFocused = input.Focused()
			submitted := input.Submitted()
			if ui.Button(c.Key("note-add"), "追加").
				Label("追加（メモ）").
				Tooltip("入力したメモを現在の再生位置に追加").
				Clicked() || submitted {
				if a.addNote(p) {
					c.Invalidate()
				}
			}
		})
	}
	notes := p.sess.Annotations
	a.drawer.textFocused = hypothesisInputFocused || noteInputFocused
	if len(notes) == 0 {
		if !noteInputFocused {
			ui.Text(c, "メモはまだありません。").FontSize(fontSizeSmall).TextColor(t.TextMuted)
		}
		return
	}
	for i := range notes {
		a.noteRow(c, p, notes[i])
	}
}

// drawerEntryClock formats an entry's timestamp as the drawer's round-local
// clock: the global time the session stores minus its round's reset. Round 1
// starts at zero, so this is the same value the WebView shows there; for later
// rounds it reads as the round's own clock ("R2 · 0:01") instead of the
// replay's global one.
func (p *replaySession) drawerEntryClock(roundNum int, timeMs int64) string {
	if resetMs, ok := p.roundResetMs(roundNum); ok {
		return formatDrawerClock(timeMs - resetMs)
	}
	return formatDrawerClock(timeMs)
}

// hypothesisRow is one hypothesis card: its title and delete control, its
// status badge and the round/time it was recorded at (clicking the time chip
// seeks there). The status badge is itself the control (F-18): a three-state
// button that cycles 未検証 → 支持 → 棄却 with Role(Button) and a Label naming
// the cycle, so the status is never changed by a hidden card-wide click.
func (a *App) hypothesisRow(c *ui.Context, p *replaySession, h session.Hypothesis) {
	t := a.theme
	row := ui.Column(c).FillWidth().Gap(spaceXS).Padding(spaceXS, spaceS).Radius(5).
		Background(ui.Hex(colorBGCard))
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			ui.Text(c, h.Title).FontSize(fontSizeMeta).TextColor(t.Text).Grow(1).SingleLine()
			if a.drawer.confirmHypothesisDelete == h.ID {
				ui.Text(c, "削除しますか？").FontSize(fontSizeMeta).TextColor(t.TextMuted)
				if ui.Button(c.Key("hypothesis-delete-yes-"+h.ID), "削除する").FontSize(fontSizeMeta).Clicked() {
					a.deleteHypothesis(p, h.ID)
					a.drawer.confirmHypothesisDelete = ""
					c.Invalidate()
				}
				if ui.Button(c.Key("hypothesis-delete-no-"+h.ID), "取消").FontSize(fontSizeMeta).Clicked() {
					a.drawer.confirmHypothesisDelete = ""
					c.Invalidate()
				}
				return
			}
			if ui.Button(c.Key("hypothesis-delete-"+h.ID), "削除").FontSize(fontSizeMeta).
				Label("仮説を削除").Tooltip("仮説を削除（確認あり）").Clicked() {
				a.drawer.confirmHypothesisDelete = h.ID
				c.Invalidate()
			}
		})
		ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			label, color := drawerStatusLabel(h.Status)
			statusButton := ui.Button(c.Key("hypothesis-status-"+h.ID), label).
				FontSize(fontSizeMeta).Bold().Padding(1, 4).
				TextColor(color).
				Background(color.Alpha(0.16)).
				Role(ui.RoleButton).
				Label("状態: " + label + "（クリックで変更）").
				Tooltip("状態を変更（未検証→支持→棄却）")
			if statusButton.Clicked() {
				a.cycleHypothesisStatus(p, h.ID)
				c.Invalidate()
			}
			if h.TimeMs != nil {
				roundNum := 0
				chipLabel := p.drawerEntryClock(roundNum, *h.TimeMs)
				if h.RoundNum != nil {
					roundNum = *h.RoundNum
					chipLabel = "R" + strconv.Itoa(roundNum) + " · " +
						p.drawerEntryClock(roundNum, *h.TimeMs)
				}
				seek := ui.Button(c.Key("hypothesis-seek-"+h.ID), chipLabel).FontSize(fontSizeMeta).
					Tooltip("この仮説を記録した時点へ移動")
				if seek.Clicked() {
					a.seekGlobal(c, p, float64(*h.TimeMs))
				}
			}
			ui.Spacer(c)
		})
	})
}

// noteRow is one timestamped note: its round and time (a 移動 chip that seeks
// to it), the note's delete control with its two-step confirmation, and the
// note's text.
func (a *App) noteRow(c *ui.Context, p *replaySession, n session.NoteAnnotation) {
	t := a.theme
	ui.Column(c).FillWidth().Gap(spaceXS).Padding(spaceXS, spaceS).Radius(5).
		Background(ui.Hex(colorBGCard)).Children(func() {
		ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			chip := ui.Button(c.Key("note-seek-"+n.ID),
				"R"+strconv.Itoa(n.RoundNum)+" · "+p.drawerEntryClock(n.RoundNum, n.TimeMs)).
				FontSize(fontSizeMeta).Tooltip("このメモの時点へ移動")
			if chip.Clicked() {
				a.seekGlobal(c, p, float64(n.TimeMs))
			}
			ui.Spacer(c)
			if a.drawer.confirmNoteDelete == n.ID {
				ui.Text(c, "削除しますか？").FontSize(fontSizeMeta).TextColor(t.TextMuted)
				if ui.Button(c.Key("note-delete-yes-"+n.ID), "削除する").FontSize(fontSizeMeta).Clicked() {
					a.deleteNote(p, n.ID)
					a.drawer.confirmNoteDelete = ""
					c.Invalidate()
				}
				if ui.Button(c.Key("note-delete-no-"+n.ID), "取消").FontSize(fontSizeMeta).Clicked() {
					a.drawer.confirmNoteDelete = ""
					c.Invalidate()
				}
				return
			}
			if ui.Button(c.Key("note-delete-"+n.ID), "削除").FontSize(fontSizeMeta).
				Label("メモを削除").Tooltip("メモを削除（確認あり）").Clicked() {
				a.drawer.confirmNoteDelete = n.ID
				c.Invalidate()
			}
		})
		ui.Text(c, n.Text).FontSize(fontSizeSmall).TextColor(t.Text)
	})
}

// addHypothesis stores the typed hypothesis at the current round and playhead.
// It returns whether anything was added (the text was not blank).
func (a *App) addHypothesis(p *replaySession) bool {
	title := strings.TrimSpace(a.drawer.hypothesisInput)
	if title == "" || !p.canRecord() {
		return false
	}
	roundNum := p.roundNumber
	timeMs := int64(p.tMs)
	h := session.Hypothesis{
		ID:       newDrawerID("hyp_"),
		Title:    title,
		Status:   hypothesisStatusUnverified,
		RoundNum: &roundNum,
		TimeMs:   &timeMs,
	}
	// Newest first, as the WebView prepends.
	p.sess.Hypotheses = append([]session.Hypothesis{h}, p.sess.Hypotheses...)
	a.drawer.hypothesisInput = ""
	p.pendingSave = true
	return true
}

// cycleHypothesisStatus moves a hypothesis unverified → supported → refuted →
// unverified, as useCoachingNotes' cycle does, and asks the session to save.
func (a *App) cycleHypothesisStatus(p *replaySession, id string) bool {
	for i := range p.sess.Hypotheses {
		if p.sess.Hypotheses[i].ID != id {
			continue
		}
		switch p.sess.Hypotheses[i].Status {
		case hypothesisStatusUnverified:
			p.sess.Hypotheses[i].Status = hypothesisStatusSupported
		case hypothesisStatusSupported:
			p.sess.Hypotheses[i].Status = hypothesisStatusRefuted
		default:
			p.sess.Hypotheses[i].Status = hypothesisStatusUnverified
		}
		p.pendingSave = true
		return true
	}
	return false
}

// deleteHypothesis removes a hypothesis and asks the session to save. It
// builds a new slice rather than filtering in place, so the rows being built in
// the same frame still iterate the list they started with.
func (a *App) deleteHypothesis(p *replaySession, id string) bool {
	kept := make([]session.Hypothesis, 0, len(p.sess.Hypotheses))
	found := false
	for _, h := range p.sess.Hypotheses {
		if h.ID == id {
			found = true
			continue
		}
		kept = append(kept, h)
	}
	if !found {
		return false
	}
	p.sess.Hypotheses = kept
	p.pendingSave = true
	return true
}

// addNote stores the typed note at the current round and playhead.
func (a *App) addNote(p *replaySession) bool {
	text := strings.TrimSpace(a.drawer.noteInput)
	if text == "" || !p.canRecord() {
		return false
	}
	n := session.NoteAnnotation{
		ID:       newDrawerID("note_"),
		RoundNum: p.roundNumber,
		TimeMs:   int64(p.tMs),
		Text:     text,
	}
	p.sess.Annotations = append([]session.NoteAnnotation{n}, p.sess.Annotations...)
	a.drawer.noteInput = ""
	p.pendingSave = true
	return true
}

// deleteNote removes a note and asks the session to save. Like
// deleteHypothesis, it does not filter in place, so the frame still building
// the notes iterates the list it started with.
func (a *App) deleteNote(p *replaySession, id string) bool {
	kept := make([]session.NoteAnnotation, 0, len(p.sess.Annotations))
	found := false
	for _, n := range p.sess.Annotations {
		if n.ID == id {
			found = true
			continue
		}
		kept = append(kept, n)
	}
	if !found {
		return false
	}
	p.sess.Annotations = kept
	p.pendingSave = true
	return true
}

// seekGlobal seeks the replay clock to a global timeline position and prepares
// the frame the drawer's seek controls land on.
func (a *App) seekGlobal(c *ui.Context, p *replaySession, globalMs float64) {
	p.clock.seek(globalMs, c.Now())
	p.prepare(p.clock.T())
	c.Invalidate()
}

// 戦術分析 -----------------------------------------------------------------

// drawerAnalytics builds the read-only analytics tab: the current round's
// summary (economy matchup, formation and legend, state summary), its localized
// key swings, the playbook summary rows, and any companion parse warnings.
func (a *App) drawerAnalytics(c *ui.Context, p *replaySession) {
	t := a.theme
	if p.extrasErr != "" {
		statusErrorLine(c, "分析データの読み込みに失敗しました: "+p.extrasErr)
	}
	if p.extras == nil || p.extras.Analytics == nil {
		ui.Text(c, "このリプレイには戦術アナリティクス JSON が添付されていません。").
			FontSize(fontSizeSmall).TextColor(t.TextMuted)
		a.drawerWarnings(c, p)
		return
	}
	if !p.canRecord() {
		ui.Text(c, "ラウンドが読み込まれていないため、戦術分析を表示できません。").
			FontSize(fontSizeSmall).TextColor(t.TextMuted)
		a.drawerWarnings(c, p)
		return
	}
	round := p.extras.AnalyticsRound(p.roundNumber)
	if round == nil {
		ui.Textf(c, "ラウンド %d のアナリティクスはありません。", p.roundNumber).
			FontSize(fontSizeSmall).TextColor(t.TextMuted)
		a.drawerWarnings(c, p)
		return
	}

	a.drawerAnalyticsSummary(c, p, round)
	a.drawerKeySwings(c, p)
	a.drawerPlaybook(c, p)
	a.drawerWarnings(c, p)
}

// drawerAnalyticsSummary is the round's summary card: the economy matchup with
// the attacking team labelled, the formation line with its legend, and the
// producer's state summary.
func (a *App) drawerAnalyticsSummary(c *ui.Context, p *replaySession, round *replay.AnalyticsRound) {
	t := a.theme
	ui.Column(c).FillWidth().Gap(spaceXS).Padding(spaceS, spaceM).Radius(6).
		Background(ui.Hex(colorBGCard)).Children(func() {
		ui.Textf(c, "ラウンド %d サマリー", p.roundNumber).FontSize(fontSizeSmall).Bold().
			TextColor(t.Accent)
		teamA, teamB := drawerTeamLabels(round.AttackerTeam)
		ui.Row(c).FillWidth().Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "エコ:").FontSize(fontSizeMeta).TextColor(t.TextMuted)
			ui.Textf(c, "%s %s", teamA, dashIfEmpty(round.BuyTypeA)).
				FontSize(fontSizeMeta).TextColor(t.Text)
			ui.Text(c, "/").FontSize(fontSizeMeta).TextColor(t.TextMuted)
			ui.Textf(c, "%s %s", teamB, dashIfEmpty(round.BuyTypeB)).
				FontSize(fontSizeMeta).TextColor(t.Text)
		})
		class := round.Classification
		if class == nil {
			return
		}
		atk := strings.TrimSpace(class.AtkFormation)
		def := strings.TrimSpace(class.DefFormation)
		formation := ""
		switch {
		case atk != "" && def != "":
			formation = "攻め形 " + atk + " vs 守り形 " + def
		case atk != "":
			formation = "攻め形 " + atk
		case def != "":
			formation = "守り形 " + def
		}
		if site := strings.TrimSpace(class.TargetSite); site != "" {
			if formation != "" {
				formation += " · 目標 " + site
			} else {
				formation = "目標 " + site
			}
		}
		if formation != "" {
			ui.Text(c, formation).FontSize(fontSizeMeta).Bold().TextColor(t.Text)
		}
		legend := replay.FormatFormationLegend(replay.FormationMeta{
			AtkFormation:   class.AtkFormation,
			DefFormation:   class.DefFormation,
			FormationLanes: class.FormationLanes,
			AtkShape:       class.AtkShape,
			DefShape:       class.DefShape,
		})
		ui.Text(c, legend).FontSize(fontSizeSmall).TextColor(t.TextMuted)
		if state := strings.TrimSpace(class.StateText); state != "" {
			ui.Text(c, "状態サマリー").FontSize(fontSizeSmall).Bold().TextColor(t.TextMuted)
			for _, line := range strings.Split(state, "\n") {
				if strings.TrimSpace(line) == "" {
					continue
				}
				ui.Text(c, line).FontSize(fontSizeMeta).TextColor(t.TextMuted)
			}
		}
	})
}

// drawerKeySwings lists the round's localized key swings, each with its
// round-local time and win-probability change, seeking to it when clicked.
func (a *App) drawerKeySwings(c *ui.Context, p *replaySession) {
	swings := p.extras.LocalizedSwings(p.roundNumber)
	if len(swings) == 0 {
		return
	}
	t := a.theme
	ui.Text(c, "主要スイングイベント").FontSize(fontSizeMeta).Bold().TextColor(t.Accent)
	resetMs, haveReset := p.roundResetMs(p.roundNumber)
	for _, swing := range swings {
		row := ui.Row(c).FillWidth().Gap(spaceXS).Padding(spaceXS, spaceS).Radius(5).
			Background(ui.Hex(colorBGCard)).AlignItems(ui.Center).
			Cursor(ui.CursorPointer)
		row.Children(func() {
			ui.Text(c, formatDrawerClock(swing.T)).FontSize(fontSizeMeta).Bold().
				TextColor(t.Accent).Width(34).SingleLine()
			ui.Text(c, formatDrawerDelta(swing.DeltaWinProb)).FontSize(fontSizeMeta).Bold().
				TextColor(drawerDeltaColor(swing.DeltaWinProb)).Width(38).SingleLine()
			ui.Text(c, swing.Text).FontSize(fontSizeMeta).TextColor(t.Text).Grow(1).SingleLine()
		})
		if row.Clicked() && haveReset {
			a.seekGlobal(c, p, float64(resetMs+swing.T))
		}
	}
}

// drawerPlaybook lists the analytics document's playbook summary rows, compactly.
func (a *App) drawerPlaybook(c *ui.Context, p *replaySession) {
	rows := p.extras.Analytics.PlaybookSummary
	if len(rows) == 0 {
		return
	}
	t := a.theme
	ui.Text(c, "プレイブック概要").FontSize(fontSizeMeta).Bold().TextColor(t.Accent)
	for _, row := range rows {
		count := row.Count
		if count == 0 {
			count = len(row.Rounds)
		}
		ui.Textf(c, "%s %s · %s · %s · %d/%d (%.0f%%)",
			row.Team, row.Side, dashIfEmpty(row.EconMatchup), dashIfEmpty(row.Formation),
			row.Wins, count, row.WinRate*100).
			FontSize(fontSizeMeta).TextColor(t.TextMuted).SingleLine()
	}
}

// drawerWarnings shows companion parse warnings as a small warning line with an
// icon, rather than failing the drawer: LoadExtras reports skipped companions
// this way. The ⚠ text glyph and the 8 px size are gone (F-25/F-39).
func (a *App) drawerWarnings(c *ui.Context, p *replaySession) {
	if p.extras == nil || len(p.extras.Warnings) == 0 {
		return
	}
	for _, warning := range p.extras.Warnings {
		line := ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).
			Role(ui.RoleStatus).Label(warning)
		line.Children(func() {
			ui.Icon(c, uiIconWarning).Size(13, 13).TextColor(ui.Hex(colorWarn)).
				Role(ui.RoleImage).Label("警告")
			ui.Text(c, warning).FontSize(fontSizeSmall).
				TextColor(ui.Hex(colorWarn).Alpha(0.9)).SingleLine()
		})
	}
}

// スライド -----------------------------------------------------------------

// drawerSlides builds the slides tab: the current round's key-frame slides, a
// fitted preview of the chosen one with prev/next, the seek button and the
// slide list.
func (a *App) drawerSlides(c *ui.Context, p *replaySession) {
	t := a.theme
	if p.extras == nil || len(p.extras.Slides) == 0 {
		ui.Text(c, "このリプレイにはスライドが添付されていません。").FontSize(fontSizeSmall).
			TextColor(t.TextMuted)
		return
	}
	if !p.canRecord() {
		ui.Text(c, "ラウンドが読み込まれていないため、スライドを表示できません。").
			FontSize(fontSizeSmall).TextColor(t.TextMuted)
		return
	}
	ui.Textf(c, "ラウンド %d のキーフレームスライド", p.roundNumber).FontSize(fontSizeSmall).Bold().
		TextColor(t.Accent)
	slides := p.roundSlides()
	if len(slides) == 0 {
		ui.Textf(c, "ラウンド %d のキーフレームスライドはありません。", p.roundNumber).
			FontSize(fontSizeSmall).TextColor(t.TextMuted)
		return
	}
	selected := a.drawerSlideIndex(p, len(slides))
	entry := slides[selected]

	if bitmap := a.slideBitmap(p.extras, entry); bitmap != nil {
		ui.Image(c, bitmap).FillWidth().Height(drawerSlideImageHeight).
			Fit(ui.Contain).Radius(4).
			Background(ui.Hex(colorBGDeep).Alpha(0.65))
	} else {
		ui.Box(c).FillWidth().Height(60).Radius(4).
			Background(ui.Hex(colorBGCard)).Children(func() {
			ui.Text(c, "スライド画像を読み込めません").FontSize(fontSizeSmall).
				TextColor(t.TextMuted)
		})
	}
	ui.Textf(c, "%s · %s", drawerSlideTitle(entry), formatDrawerClockPtr(entry.TMs)).
		FontSize(fontSizeMeta).TextColor(t.TextMuted).SingleLine()
	ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
		if ui.Button(c.Key("slide-prev"), "◀ 前").Clicked() {
			a.selectSlide(p, len(slides), selected-1)
			c.Invalidate()
		}
		if ui.Button(c.Key("slide-next"), "次 ▶").Clicked() {
			a.selectSlide(p, len(slides), selected+1)
			c.Invalidate()
		}
		seek := ui.Button(c.Key("slide-seek"), "このスライドへ移動")
		seek = disabledControl(seek, entry.TMs == nil,
			"このスライドのリプレイ時刻へ移動", "このスライドには再生時刻がありません")
		if seek.Clicked() {
			a.seekSlide(c, p, entry)
		}
	})

	for i := range slides {
		slide := slides[i]
		row := ui.Row(c).FillWidth().Gap(spaceXS).Padding(spaceXS, spaceS).Radius(4).
			AlignItems(ui.Center).Cursor(ui.CursorPointer)
		if i == selected {
			row.Background(ui.Hex(colorBGHover))
		}
		row.Children(func() {
			ui.Text(c, drawerSlideTitle(slide)).FontSize(fontSizeMeta).TextColor(t.Text).
				Grow(1).SingleLine()
			if slide.TMs != nil {
				ui.Text(c, formatDrawerClock(*slide.TMs)).FontSize(fontSizeMeta).
					TextColor(t.TextMuted)
			}
		})
		if row.Clicked() {
			a.selectSlide(p, len(slides), i)
			c.Invalidate()
		}
	}
}

// roundSlides returns the showing round's slides in manifest order, cached for
// the round so the drawer does not filter the manifest each frame.
func (p *replaySession) roundSlides() []replay.SlideEntry {
	if p.extras == nil || len(p.extras.Slides) == 0 {
		return nil
	}
	if p.slidesRound == p.roundNumber && p.slidesForRound != nil {
		return p.slidesForRound
	}
	var slides []replay.SlideEntry
	for i := range p.extras.Slides {
		if p.extras.Slides[i].Round == p.roundNumber {
			slides = append(slides, p.extras.Slides[i])
		}
	}
	p.slidesRound = p.roundNumber
	p.slidesForRound = slides
	return slides
}

// drawerSlideIndex is the chosen slide of the showing round, clamped into the
// round's slides: another round starts at its first slide.
func (a *App) drawerSlideIndex(p *replaySession, count int) int {
	if count <= 0 {
		return 0
	}
	index := 0
	if a.drawer.slideRound == p.roundNumber {
		index = a.drawer.slideIndex
	}
	return max(0, min(index, count-1))
}

// selectSlide records the chosen slide, wrapping around the round's list.
func (a *App) selectSlide(p *replaySession, count, index int) {
	if count <= 0 {
		return
	}
	index = (index%count + count) % count
	a.drawer.slideRound = p.roundNumber
	a.drawer.slideIndex = index
}

// slideBitmap returns the decoded image of a slide, decoding it once and
// caching the bitmap (and a miss, so a missing file is not re-read per frame).
func (a *App) slideBitmap(extras *replay.Extras, entry replay.SlideEntry) *ui.Bitmap {
	if extras == nil || extras.SlidesDir == "" {
		return nil
	}
	rel := strings.TrimSpace(entry.File)
	if rel == "" {
		rel = strings.TrimSpace(entry.Path)
	}
	if rel == "" {
		return nil
	}
	path, ok := slideImagePath(extras.SlidesDir, rel)
	if !ok {
		return nil
	}
	if bitmap, ok := a.drawer.slideBitmaps[path]; ok {
		return bitmap
	}
	if a.drawer.slideMisses[path] {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		a.slideMiss(path)
		return nil
	}
	bitmap := decodeSlideBitmap(raw)
	if bitmap == nil {
		a.slideMiss(path)
		return nil
	}
	if a.drawer.slideBitmaps == nil {
		a.drawer.slideBitmaps = map[string]*ui.Bitmap{}
	}
	a.drawer.slideBitmaps[path] = bitmap
	return bitmap
}

// slideMiss remembers an image that could not be read or decoded.
func (a *App) slideMiss(path string) {
	if a.drawer.slideMisses == nil {
		a.drawer.slideMisses = map[string]bool{}
	}
	a.drawer.slideMisses[path] = true
}

// slideImagePath joins a manifest file name onto the slides directory, refusing
// a name that climbs out of it.
func slideImagePath(slidesDir, rel string) (string, bool) {
	rel = strings.ReplaceAll(rel, "\\", "/")
	rel = strings.TrimLeft(rel, "/")
	if rel == "" || strings.Contains(rel, "..") {
		return "", false
	}
	base, err := filepath.Abs(slidesDir)
	if err != nil {
		return "", false
	}
	path, err := filepath.Abs(filepath.Join(slidesDir, filepath.FromSlash(rel)))
	if err != nil {
		return "", false
	}
	inside, err := filepath.Rel(base, path)
	if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
		return "", false
	}
	return path, true
}

// decodeSlideBitmap decodes one slide image, scaled down to the drawer's
// preview size so the bitmap cache stays small, with the same WebP fallback the
// map art uses in app.go: ui.DecodeBitmap handles the formats it knows, and
// image.Decode (with the x/image/webp decoder registered by app.go's import)
// covers the rest.
func decodeSlideBitmap(raw []byte) *ui.Bitmap {
	if bitmap, err := ui.DecodeBitmapScaled(raw, drawerSlideBitmapMaxSide); err == nil {
		return bitmap
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	return ui.NewBitmap(img)
}

// drawerSlideTitle is a slide's list label: its sequence number and its label
// (falling back to the producer's kind), as "#0 開始配置".
func drawerSlideTitle(entry replay.SlideEntry) string {
	label := strings.TrimSpace(entry.Label)
	if label == "" {
		label = strings.TrimSpace(entry.Kind)
	}
	if label == "" {
		label = "スライド"
	}
	return "#" + strconv.Itoa(entry.Seq) + " " + label
}

// seekSlide seeks the replay to a slide's global time: its 1-based round's
// reset plus the round-local tMs.
func (a *App) seekSlide(c *ui.Context, p *replaySession, entry replay.SlideEntry) {
	if entry.TMs == nil {
		return
	}
	resetMs, ok := p.roundResetMs(entry.Round)
	if !ok {
		return
	}
	a.seekGlobal(c, p, float64(resetMs+*entry.TMs))
}
