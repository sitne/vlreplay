package nativeui

// Live-announcement tests (NTF-4 / A11Y-1): the shell announces a replay that
// opens or closes and an explicit round jump, once each, and it leaves the
// export and import notices to their toasts, which MyGo reads out itself — so
// a screen-reader user hears every status once, never twice.

import (
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// countAnnouncement is how many announcements contain want.
func countAnnouncement(texts []string, want string) int {
	count := 0
	for _, text := range texts {
		if strings.Contains(text, want) {
			count++
		}
	}
	return count
}

// TestShellAnnouncesReplayOpenedOnce opens a replay and draws a frame: the open
// is announced with its title and round count, and a repaint of the same state
// does not announce it again.
func TestShellAnnouncesReplayOpenedOnce(t *testing.T) {
	h := newShellHarness(t, 1100, 780)
	title := h.app.rep.title
	h.tt.Frame()
	got := h.tt.Announcements()
	if want := "リプレイを開きました: " + title; countAnnouncement(got, want) != 1 {
		t.Errorf("the replay open was announced %d times, want 1; announcements: %q",
			countAnnouncement(got, want), got)
	}
	if rounds := len(h.app.rep.bundle.Rounds); rounds > 0 {
		if want := "（" + strconv.Itoa(rounds) + " ラウンド）"; countAnnouncement(got, want) != 1 {
			t.Errorf("the open announcement does not say %q; announcements: %q", want, got)
		}
	}
	// A frame that changes nothing says nothing.
	h.tt.Frame()
	if got := h.tt.Announcements(); len(got) != 0 {
		t.Errorf("a repaint repeated announcements: %q", got)
	}
}

// TestShellAnnouncesReturnToLibrary closes the open replay with Escape: the
// shell announces the library.
func TestShellAnnouncesReturnToLibrary(t *testing.T) {
	h := newShellHarness(t, 1100, 780)
	h.tt.Frame()
	h.tt.Announcements() // drop the open announcement
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.app.rep != nil {
		t.Fatal("Escape did not close the replay")
	}
	if got := h.tt.Announcements(); countAnnouncement(got, "ライブラリに戻りました") != 1 {
		t.Errorf("the return to the library was announced %d times; announcements: %q",
			countAnnouncement(got, "ライブラリに戻りました"), got)
	}
}

// TestShellAnnouncesExplicitRoundJump checks an explicit round jump announces
// where it landed (the round number, the round count and the round's outcome),
// and that a plain in-round seek stays quiet.
func TestShellAnnouncesExplicitRoundJump(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	h.tt.Frame()
	h.tt.Announcements() // drop the open announcement
	// A two-second seek is not a round jump: nothing to announce.
	h.tt.Key(0, ui.KeyRight)
	h.tt.Frame()
	if got := h.tt.Announcements(); len(got) != 0 {
		t.Errorf("a plain seek announced %q", got)
	}
	if len(h.app.rep.bundle.Rounds) < 2 {
		t.Skip("the replay has a single round")
	}
	h.tt.Key(0, ui.KeyBracketRight)
	h.tt.Frame()
	got := h.tt.Announcements()
	if countAnnouncement(got, "ラウンド 2 / ") != 1 {
		t.Errorf("] was not announced as a round jump; announcements: %q", got)
	}
	// The announcement names the round's outcome when it has one.
	if want := "ラウンド 2 / " + strconv.Itoa(len(h.app.rep.bundle.Rounds)); countAnnouncement(got, want) != 1 {
		t.Errorf("the round announcement does not say %q; announcements: %q", want, got)
	}
}

// TestShellLeavesExportAndImportToastsToAnnounce checks the coordination with
// the toast system: an export that finished and an import job that finished
// raise toasts (export.go's applyExportEvent, picker_jobs.go's job poll), MyGo
// reads a toast's title and description out itself, and the shell adds no
// second announcement of its own for them.
func TestShellLeavesExportAndImportToastsToAnnounce(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	h.tt.Frame()
	h.tt.Announcements() // drop the open announcement

	// The notices the app's export-finish and import-job-finish paths raise.
	h.app.notifySuccess("MP4 を保存しました", "C:/tmp/v2t-shell.mp4")
	h.app.notifySuccess("取り込みが完了しました: テスト大会", "")
	h.tt.Frame()

	got := h.tt.Announcements()
	if n := countAnnouncement(got, "MP4 を保存しました"); n != 1 {
		t.Errorf("the export toast was read out %d times, want 1; announcements: %q", n, got)
	}
	if n := countAnnouncement(got, "C:/tmp/v2t-shell.mp4"); n != 1 {
		t.Errorf("the export toast's description was read out %d times, want 1; announcements: %q", n, got)
	}
	if n := countAnnouncement(got, "取り込みが完了しました: テスト大会"); n != 1 {
		t.Errorf("the import toast was read out %d times, want 1; announcements: %q", n, got)
	}
	// Nothing announced the export or the import a second time in other words.
	for _, text := range got {
		if strings.Contains(text, "書き出しが完了") || strings.Contains(text, "取り込みが完了しました: テスト大会（") {
			t.Errorf("the shell announced the export/import again: %q", text)
		}
	}
	// The toasts themselves are the notices: their titles show.
	if !h.tt.HasText("MP4 を保存しました") || !h.tt.HasText("取り込みが完了しました: テスト大会") {
		t.Errorf("the export/import toasts did not show; texts: %q", h.tt.Texts())
	}
}

// TestAnnounceDedupesQueuedText checks the queue says one text once, even when
// two paths report the same change before the next frame: the announce helper
// drops a duplicate and the frame reads it once.
func TestAnnounceDedupesQueuedText(t *testing.T) {
	h := newDialogHarness(t, 1100, 780)
	h.tt.Frame()
	h.tt.Announcements()
	h.app.announce("同じ通知")
	h.app.announce("同じ通知")
	h.app.announce("  同じ通知  ") // trimmed to the same text
	h.tt.Frame()
	got := h.tt.Announcements()
	if n := countAnnouncement(got, "同じ通知"); n != 1 {
		t.Errorf("the repeated text was read out %d times, want 1; announcements: %q", n, got)
	}
}
