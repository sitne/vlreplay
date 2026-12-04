package nativeui

// Tests for HUD-2, the replay top bar's inline title rename: the pencil opens an
// editor on the custom title in force, Enter and a blur commit the draft through
// the picker's deferred rename (pickerAPI.setTitle), Escape cancels it, an empty
// draft clears the custom title, and a failed write raises the toast without
// changing what the bar shows. They drive a real replay through the shared dialog
// harness, and skip when the local library has none.

import (
	"errors"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/service"
)

// recordTitleWrites fakes the replay service's title write on the app's picker
// API, recording every call and answering with the trimmed title, as
// service.SetReplayTitle does. It returns the recorder.
func recordTitleWrites(h *dialogHarness) *[]pickerRename {
	calls := &[]pickerRename{}
	h.app.api.setTitle = func(id, title string) (service.ReplayTitleResult, error) {
		*calls = append(*calls, pickerRename{id: id, title: title})
		return service.ReplayTitleResult{ReplayID: id, CustomTitle: strings.TrimSpace(title)}, nil
	}
	return calls
}

// customTitleOf returns the library entry's custom title for id.
func customTitleOf(h *dialogHarness, id string) string {
	if summary := h.app.summary(id); summary != nil {
		return summary.CustomTitle
	}
	return ""
}

// openTitleEditor clicks the top bar's pencil and returns the frame, checking the
// editor really opened and took the keyboard.
func openTitleEditor(t *testing.T, h *dialogHarness) {
	t.Helper()
	clickLabel(t, h.tt, "タイトルを変更")
	h.tt.Frame()
	if !h.app.rep.titleEditing {
		t.Fatalf("the pencil did not open the inline title editor; texts: %q", h.tt.Texts())
	}
}

// TestReplayTopBarInlineRenameCommits renames the open replay from the top bar:
// the pencil opens an editor on the custom title, typing and Enter write the
// title through pickerAPI.setTitle exactly once, and the library entry, the
// session title, the bar and the native window title all follow.
func TestReplayTopBarInlineRenameCommits(t *testing.T) {
	h := newPortableDialogHarness(t, 1280, 800)
	calls := recordTitleWrites(h)
	var nativeTitles []string
	h.app.shell.setTitle = func(title string) { nativeTitles = append(nativeTitles, title) }
	h.app.shell.nativeTitle = ""

	openTitleEditor(t, h)
	// The draft starts from the custom title in force (none here), so typing
	// builds the new one from empty.
	if got := h.app.rep.titleDraft; got != "" {
		t.Errorf("the editor's draft = %q, want empty for a replay with no custom title", got)
	}
	h.tt.Type("大会リプレイ")
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame() // commit, then applyPending's rename
	h.tt.Frame()

	if len(*calls) != 1 {
		t.Fatalf("pickerAPI.setTitle called %d times, want once: %+v", len(*calls), *calls)
	}
	if got := (*calls)[0]; got.id != h.item.ID || got.title != "大会リプレイ" {
		t.Errorf("setTitle(%q, %q), want (%q, 大会リプレイ)", got.id, got.title, h.item.ID)
	}
	if got := customTitleOf(h, h.item.ID); got != "大会リプレイ" {
		t.Errorf("the library entry's custom title = %q, want 大会リプレイ", got)
	}
	if got := h.app.rep.title; got != "大会リプレイ" {
		t.Errorf("the session title = %q, want 大会リプレイ", got)
	}
	if h.app.rep.titleEditing {
		t.Error("the editor is still open after Enter")
	}
	if !h.tt.HasText("大会リプレイ") {
		t.Errorf("the top bar does not show the new title; texts: %q", h.tt.Texts())
	}
	found := false
	wantTitle := "大会リプレイ — " + shellAppName
	for _, got := range nativeTitles {
		if got == wantTitle {
			found = true
		}
	}
	if !found {
		t.Errorf("the native window title never became %q; titles: %q", wantTitle, nativeTitles)
	}
	// The success notice is the same one the picker raises.
	if !h.tt.HasText("名前を変更しました") {
		t.Errorf("no 名前を変更しました toast; texts: %q", h.tt.Texts())
	}
	// The picker dialog is closed, so its own inline notice/error lines are
	// cleared: the next open must not greet the user with this rename's line.
	if h.app.picker.notice != "" || h.app.picker.err != "" {
		t.Errorf("the closed picker kept the rename's notice/error: %q / %q",
			h.app.picker.notice, h.app.picker.err)
	}
	// A repaint does not write the title again.
	h.tt.Frame()
	if len(*calls) != 1 {
		t.Errorf("a repaint wrote the title again: %+v", *calls)
	}
}

// TestReplayTopBarInlineRenameCancel checks Escape: the editor closes without
// writing anything, the title is untouched and the replay screen stays open.
func TestReplayTopBarInlineRenameCancel(t *testing.T) {
	h := newPortableDialogHarness(t, 1280, 800)
	calls := recordTitleWrites(h)
	before := h.app.rep.title

	openTitleEditor(t, h)
	h.tt.Type("破棄するタイトル")
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()

	if h.app.rep.titleEditing {
		t.Fatal("Escape did not close the inline title editor")
	}
	if len(*calls) != 0 {
		t.Errorf("Escape wrote a title: %+v", *calls)
	}
	if got := h.app.rep.title; got != before {
		t.Errorf("the title changed to %q after Escape, want %q", got, before)
	}
	if h.app.screen != screenReplay || h.app.rep == nil {
		t.Fatalf("Escape closed the replay instead of the editor: screen %v", h.app.screen)
	}
	if !h.tt.HasText(before) {
		t.Errorf("the bar does not show the title again; texts: %q", h.tt.Texts())
	}
}

// TestReplayTopBarInlineRenameBlurCommits checks that leaving the field with Tab
// commits the draft, as the WebView input's onBlur does.
func TestReplayTopBarInlineRenameBlurCommits(t *testing.T) {
	h := newPortableDialogHarness(t, 1280, 800)
	calls := recordTitleWrites(h)

	openTitleEditor(t, h)
	h.tt.Type("ブラー保存")
	h.tt.Frame()
	h.tt.Key(0, ui.KeyTab) // move the focus out of the field
	h.tt.Frame()
	h.tt.Frame()

	if len(*calls) != 1 {
		t.Fatalf("blurring the editor wrote the title %d times, want once: %+v", len(*calls), *calls)
	}
	if got := (*calls)[0].title; got != "ブラー保存" {
		t.Errorf("the blur wrote %q, want ブラー保存", got)
	}
	if h.app.rep.titleEditing {
		t.Error("the editor is still open after the focus left it")
	}
}

// TestReplayTopBarInlineRenameEmptyClears checks the empty draft: the editor
// starts from the custom title in force, and committing an emptied field clears
// the override, so the library's generated title comes back.
func TestReplayTopBarInlineRenameEmptyClears(t *testing.T) {
	h := newPortableDialogHarness(t, 1280, 800)
	calls := recordTitleWrites(h)
	if err := h.app.Open(h.item.ID); err != nil {
		t.Fatalf("reopen the replay: %v", err)
	}
	// A custom title in force, as an earlier rename would leave.
	for i := range h.app.items {
		if h.app.items[i].ID == h.item.ID {
			h.app.items[i].CustomTitle = "大会リプレイ"
		}
	}
	h.app.rep.title = "大会リプレイ"
	h.tt.Frame()

	openTitleEditor(t, h)
	if got := h.app.rep.titleDraft; got != "大会リプレイ" {
		t.Fatalf("the editor's draft = %q, want the custom title in force", got)
	}
	// Empty the field the way the user does: select all, then delete.
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Key(0, ui.KeyBackspace)
	h.tt.Frame()
	if got := h.app.rep.titleDraft; got != "" {
		t.Fatalf("the field holds %q after clearing it, want empty", got)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	h.tt.Frame()

	if len(*calls) != 1 || (*calls)[0].title != "" {
		t.Fatalf("clearing the title wrote %+v, want one empty title", *calls)
	}
	if got := customTitleOf(h, h.item.ID); got != "" {
		t.Errorf("the custom title survived the empty commit: %q", got)
	}
	libraryTitle := ""
	if summary := h.app.summary(h.item.ID); summary != nil {
		libraryTitle = summary.Title
	}
	if libraryTitle == "" {
		t.Fatal("the library entry has no generated title")
	}
	if got := h.app.rep.title; got != libraryTitle {
		t.Errorf("the session title = %q after clearing, want the library title %q", got, libraryTitle)
	}
	if h.tt.HasText("大会リプレイ") {
		t.Errorf("the bar still shows the cleared custom title; texts: %q", h.tt.Texts())
	}
	if !h.tt.HasText(libraryTitle) {
		t.Errorf("the bar does not show the library title %q; texts: %q", libraryTitle, h.tt.Texts())
	}
}

// TestReplayTopBarInlineRenameUnchangedIsNotWritten checks the WebView's
// titleSettled rule: committing the title already in force closes the editor
// without calling the service.
func TestReplayTopBarInlineRenameUnchangedIsNotWritten(t *testing.T) {
	h := newPortableDialogHarness(t, 1280, 800)
	calls := recordTitleWrites(h)
	for i := range h.app.items {
		if h.app.items[i].ID == h.item.ID {
			h.app.items[i].CustomTitle = "そのままのタイトル"
		}
	}
	h.tt.Frame()

	openTitleEditor(t, h)
	if got := h.app.rep.titleDraft; got != "そのままのタイトル" {
		t.Fatalf("the draft = %q, want the custom title", got)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if h.app.rep.titleEditing {
		t.Error("Enter did not close the editor")
	}
	if len(*calls) != 0 {
		t.Errorf("an unchanged title was written: %+v", *calls)
	}
}

// TestReplayTopBarInlineRenameFailureToasts checks a failed write: the toast
// reports it, the custom title and the bar keep what they showed, and no
// picker-dialog notice leaks out of the closed dialog.
func TestReplayTopBarInlineRenameFailureToasts(t *testing.T) {
	h := newPortableDialogHarness(t, 1280, 800)
	h.app.api.setTitle = func(id, title string) (service.ReplayTitleResult, error) {
		return service.ReplayTitleResult{}, errors.New("タイトルを保存できません")
	}
	before := h.app.rep.title

	openTitleEditor(t, h)
	h.tt.Type("失敗するタイトル")
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	h.tt.Frame()

	if !h.tt.HasText("タイトルを保存できませんでした") {
		t.Errorf("no failure toast; texts: %q", h.tt.Texts())
	}
	if got := h.app.rep.title; got != before {
		t.Errorf("the title changed to %q after a failed write, want %q", got, before)
	}
	if got := customTitleOf(h, h.item.ID); got != "" {
		t.Errorf("a failed write left a custom title: %q", got)
	}
	if h.app.picker.err != "" || h.app.picker.notice != "" {
		t.Errorf("the closed picker dialog kept the rename's notice/error: %q / %q",
			h.app.picker.notice, h.app.picker.err)
	}
}

// TestReplayTopBarInlineRenameMaxLength checks the field's 120-character cap, as
// the WebView input's maxLength is: typing stops at 120 runes, and a longer
// draft (which only a stored title from outside the editor could leave) is
// trimmed before the service ever sees it.
func TestReplayTopBarInlineRenameMaxLength(t *testing.T) {
	h := newPortableDialogHarness(t, 1280, 800)
	calls := recordTitleWrites(h)
	openTitleEditor(t, h)
	h.tt.Type(strings.Repeat("あ", 130))
	if got := len([]rune(h.app.rep.titleDraft)); got != replayTitleMaxLen {
		t.Errorf("the draft holds %d runes, want the %d-character cap", got, replayTitleMaxLen)
	}
	h.app.rep.titleDraft = strings.Repeat("い", 130)
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	h.tt.Frame()
	if len(*calls) != 1 {
		t.Fatalf("the capped draft wrote %d times, want once: %+v", len(*calls), *calls)
	}
	if got := len([]rune((*calls)[0].title)); got != replayTitleMaxLen {
		t.Errorf("the committed title holds %d runes, want the cap %d", got, replayTitleMaxLen)
	}
}

// TestReplayTopBarInlineRenamePersistsThroughTheService renames with the real
// replay service (no fake API): the title store holds the new title, so a fresh
// app's library shows it, and the picker's own inline rename affordance is
// untouched.
func TestReplayTopBarInlineRenamePersistsThroughTheService(t *testing.T) {
	h := newPortableDialogHarness(t, 1280, 800)
	openTitleEditor(t, h)
	h.tt.Type("サービス保存")
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	h.tt.Frame()

	if got := h.app.rep.title; got != "サービス保存" {
		t.Fatalf("the session title = %q, want サービス保存", got)
	}
	if !h.tt.HasText("サービス保存") {
		t.Errorf("the top bar does not show the saved title; texts: %q", h.tt.Texts())
	}
	// The title store on disk has it, so a restarted app's library row does.
	a2 := New(h.paths)
	found := false
	for _, item := range a2.items {
		if item.ID != h.item.ID {
			continue
		}
		found = true
		if item.CustomTitle != "サービス保存" {
			t.Errorf("the rebuilt library's custom title = %q, want サービス保存", item.CustomTitle)
		}
		if got := listTitle(item); got != "サービス保存" {
			t.Errorf("the rebuilt library row title = %q, want サービス保存", got)
		}
	}
	if !found {
		t.Fatal("the renamed replay is missing from the rebuilt library")
	}

	// The picker's own inline rename is still there on a row.
	tt2 := ui.NewTester(a2.View, 1100, 780)
	tt2.Frame()
	if err := tt2.Click("ライブラリ"); err != nil {
		t.Fatalf("open the picker: %v", err)
	}
	tt2.Frame()
	if !a2.picker.open {
		t.Fatal("the picker did not open")
	}
	if err := tt2.Click("名前を変更"); err != nil {
		t.Fatalf("the picker lost its 名前を変更 action: %v", err)
	}
	tt2.Frame()
	if a2.picker.renamingID == "" {
		t.Errorf("the picker's inline rename did not open; texts: %q", tt2.Texts())
	}
}

// TestReplayTitleEditorStateIsPerReplay checks the editor's draft does not leak
// into the next replay: a new session starts closed with no draft.
func TestReplayTitleEditorStateIsPerReplay(t *testing.T) {
	h := newPortableDialogHarness(t, 1280, 800)
	openTitleEditor(t, h)
	h.tt.Type("書きかけ")
	if err := h.app.Open(h.item.ID); err != nil {
		t.Fatalf("reopen the replay: %v", err)
	}
	if h.app.rep.titleEditing || h.app.rep.titleDraft != "" {
		t.Errorf("a reopened replay starts with the editor open: editing=%v draft=%q",
			h.app.rep.titleEditing, h.app.rep.titleDraft)
	}
}
