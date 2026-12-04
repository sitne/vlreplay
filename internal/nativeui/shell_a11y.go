package nativeui

// Screen-reader live announcements (NTF-4 / A11Y-1): the changes that matter
// but move no focus are queued where they happen and read out once, on the
// next frame, by c.Announce (docs/ui/accessibility.md, "Announcements": VoiceOver
// and Orca announcements, and a live region Narrator and NVDA read).
//
// What is announced, and what is not, is chosen against the app's toast system
// (toast.go): MyGo reads every toast's title and description out itself
// (ui/toast.go calls c.Announce for both as the toast shows), so the app's
// toasts already announce an export that finished or failed, an import job
// that finished, a rename/delete/copy, an unreadable replay, a saved export
// and the like. Announcing those again here would read every one twice. The
// queue below therefore carries the changes that never raise a toast — a
// replay opening, the return to the library, and an explicit round jump — and
// the export/import paths keep their single announcement, from their toast.
//
// The queue is drained once per frame in View, after the frame's background
// results and the toast flush, and because View may run twice per frame the
// drain (like flushToasts) leaves the second pass nothing to say.
//
// Each text is queued by the event, never by the frame: a text queued once is
// read once, even if the state that caused it stays. State transitions
// (a replay opening) are detected where they happen — applyShell compares the
// open replay with the previous frame's — so a paused replay does not repeat
// its announcement on every repaint.

import (
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
)

// announceState is the queue of texts waiting for the next frame's c.Announce.
// The mutex makes announce safe from any goroutine (a background load applies
// its result through the app's background plumbing, but an announce queued
// there is still safe); every current call site is on the UI thread.
type announceState struct {
	mu      sync.Mutex
	pending []string
}

// announce queues text for screen readers, once. Empty text is dropped, and a
// text already waiting is not queued twice, so two paths reporting one change
// (a startup open and a restored session, say) read once.
func (a *App) announce(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	q := &a.shell.announce
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, queued := range q.pending {
		if queued == text {
			return
		}
	}
	q.pending = append(q.pending, text)
}

// flushAnnouncements hands the queued texts to MyGo once per frame pass.
func (a *App) flushAnnouncements(c *ui.Context) {
	q := &a.shell.announce
	q.mu.Lock()
	pending := q.pending
	q.pending = nil
	q.mu.Unlock()
	for _, text := range pending {
		c.Announce(text)
	}
}

// announceReplayOpened queues the open announcement: the replay's title and,
// when the bundle read, its round count, so a screen-reader user knows what
// opened without hunting the title bar.
func (a *App) announceReplayOpened() {
	p := a.rep
	if p == nil {
		return
	}
	title := strings.TrimSpace(p.title)
	if title == "" {
		title = p.id
	}
	text := "リプレイを開きました: " + title
	if p.bundle != nil && len(p.bundle.Rounds) > 0 {
		text += "（" + strconv.Itoa(len(p.bundle.Rounds)) + " ラウンド）"
	}
	a.announce(text)
}

// announceRoundSeek queues where an explicit round jump landed: the round's
// number, how many there are, and the round's outcome when it has one. Only
// explicit jumps announce — playback crossing a round boundary must not talk
// over the replay while it plays.
func (a *App) announceRoundSeek(p *replaySession) {
	if p == nil || p.roundCount <= 0 {
		return
	}
	text := "ラウンド " + strconv.Itoa(p.roundNumber) + " / " +
		strconv.Itoa(p.roundCount) + " に移動しました"
	if round := p.currentRound(); round != nil {
		if outcome := roundOutcomeOf(round); outcome.kind != roundOutcomeNone {
			text += ": " + outcome.winLabel
			if outcome.reasonLabel != "" && outcome.reasonLabel != "未決" {
				text += "（" + outcome.reasonLabel + "）"
			}
		}
	}
	a.announce(text)
}

// announcePlayerInspection queues the player the keyboard inspection (F /
// Shift+F) just named: their name and HP/weapon/money/ult summary, which is the
// text useA11yStatus.ts reads for the hovered or inspected entity (A11Y-1). An
// unnamed or dead target says nothing.
func (a *App) announcePlayerInspection(p *replaySession, slot int) {
	target, ok := p.inspectionTarget(slot)
	if !ok {
		return
	}
	a.announce(target.title + "。" + target.subtitle)
}
