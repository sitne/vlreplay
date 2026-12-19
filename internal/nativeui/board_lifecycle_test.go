package nativeui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/tactical"
)

// Board lifecycle tests: a saved board is the document the app reopens after a
// restart when it was the last thing on screen, and deleting a board from the
// board manager closes the document wherever it is open — never leaving a
// deleted tab behind or writing the deleted board back to disk.

// newBoardTestApp opens the synthetic v2t replay of the picker harness, which
// makes the board opened from it a linked document beside the match.
func newBoardTestApp(t *testing.T) (*pickerHarness, *ui.Tester) {
	t.Helper()
	h := newPickerHarness(t)
	if err := h.app.Open(pickerTestLotus); err != nil {
		t.Fatalf("Open(%q): %v", pickerTestLotus, err)
	}
	tt := ui.NewTester(h.app.View, 1200, 800)
	tt.Frame()
	return h, tt
}

// openBoardManager opens the 戦術ボード modal from the board top bar.
func openBoardManager(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("ボード一覧"); err != nil {
		t.Fatalf("click ボード一覧: %v", err)
	}
	tt.Frame()
}

// deleteBoardViaManager walks the board manager's two-step delete: 削除 arms
// the row, the prompt names the deletion as irreversible, and 本当に削除 runs
// it. The caller has already opened the manager.
func deleteBoardViaManager(t *testing.T, tt *ui.Tester, title string) {
	t.Helper()
	if err := tt.Click("戦術ボードを削除: " + title); err != nil {
		t.Fatalf("click 削除 for %q: %v", title, err)
	}
	tt.Frame()
	if !tt.HasText("元に戻せません") {
		t.Fatalf("the delete confirmation does not say the board cannot be restored; texts: %q", tt.Texts())
	}
	if err := tt.Click("本当に削除"); err != nil {
		t.Fatalf("click 本当に削除 for %q: %v", title, err)
	}
	tt.Frame()
}

// boardWithID returns the workspace board session for id, or nil.
func boardWithID(a *App, id string) *replaySession {
	for _, b := range a.workspace.boards {
		if b != nil && b.stratBoard != nil && b.stratBoard.ID == id {
			return b
		}
	}
	return nil
}

// boardSessionID names a document for a test failure without dumping a whole
// replaySession.
func boardSessionID(p *replaySession) string {
	if p == nil {
		return "<nil>"
	}
	if p.stratBoard != nil {
		return "board:" + p.stratBoard.ID
	}
	return "replay:" + p.id
}

// boardIDs lists the open board tab IDs for a test failure.
func boardIDs(a *App) []string {
	ids := make([]string, 0, len(a.workspace.boards))
	for _, b := range a.workspace.boards {
		if b != nil && b.stratBoard != nil {
			ids = append(ids, b.stratBoard.ID)
		} else {
			ids = append(ids, "<nil>")
		}
	}
	return ids
}

// writeBoardTestState writes a native_state.json as a previous session would
// have left it, for the restore paths that must cope with a stale file.
func writeBoardTestState(t *testing.T, paths config.Paths, screen, lastID string) {
	t.Helper()
	doc := defaultNativeState()
	doc.Screen = screen
	doc.LastReplayID = lastID
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatalf("encode native state: %v", err)
	}
	if err := os.MkdirAll(paths.DataDir, 0o755); err != nil {
		t.Fatalf("mkdir data dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(paths.DataDir, nativeStateFilename), raw, 0o644); err != nil {
		t.Fatalf("write native state: %v", err)
	}
}

// TestBoardOpenPersistsRestartState pins both halves of reopening a saved
// board after a restart: opening a board records it as the active document in
// native_state.json, and a new App over the same data directory restores that
// board rather than the match that was open before it or the library.
func TestBoardOpenPersistsRestartState(t *testing.T) {
	h, tt := newBoardTestApp(t)
	board, err := h.app.CreateAndOpenStratBoard("復元ボード", "ascent", tactical.SideAttack)
	if err != nil {
		t.Fatalf("CreateAndOpenStratBoard: %v", err)
	}
	tt.Frame()
	if h.app.rep == nil || h.app.rep.stratBoard == nil || h.app.rep.stratBoard.ID != board.ID {
		t.Fatalf("the created board is not the active document: %+v", h.app.rep)
	}

	doc := readNativeState(t, h.paths)
	if doc.Screen != "replay" || doc.LastReplayID != board.ID {
		t.Fatalf("native_state.json = screen %q / last replay %q, want replay / the board %q",
			doc.Screen, doc.LastReplayID, board.ID)
	}

	restarted := New(h.paths)
	restarted.runBackground = func(fn func()) { fn() }
	restarted.RestoreLastReplay()
	if restarted.screen != screenReplay || restarted.rep == nil {
		t.Fatalf("after a restart the board was not reopened: screen=%v rep=%s", restarted.screen, boardSessionID(restarted.rep))
	}
	if restarted.rep.stratBoard == nil || restarted.rep.stratBoard.ID != board.ID {
		t.Fatalf("after a restart the restored document is %s, want the saved board %q",
			boardSessionID(restarted.rep), board.ID)
	}
	if restarted.rep.stratBoard.Title != "復元ボード" {
		t.Errorf("restored board title = %q, want 復元ボード", restarted.rep.stratBoard.Title)
	}
	if !restarted.workspace.active || len(restarted.workspace.boards) != 1 {
		t.Errorf("restored board is not the workspace's document: active=%v boards=%d",
			restarted.workspace.active, len(restarted.workspace.boards))
	}
	// It is a standalone board document: no match session is invented for it.
	if restarted.workspace.match != nil {
		t.Errorf("a restored standalone board grew a match session: %+v", restarted.workspace.match)
	}
	tt2 := ui.NewTester(restarted.View, 1200, 800)
	tt2.Frame()
	if !tt2.HasText("復元ボード") {
		t.Errorf("the restored board's title is not drawn; texts: %q", tt2.Texts())
	}
}

// TestWorkspaceTabSwitchPersistsActiveDocument checks that moving between the
// match and a linked board tab records the document on screen, so a restart
// returns to the tab the user was actually looking at.
func TestWorkspaceTabSwitchPersistsActiveDocument(t *testing.T) {
	h, tt := newBoardTestApp(t)
	board, err := h.app.CreateAndOpenStratBoard("切替ボード", "ascent", tactical.SideAttack)
	if err != nil {
		t.Fatalf("CreateAndOpenStratBoard: %v", err)
	}
	tt.Frame()

	// Back to the match tab: the match is now the active document.
	if err := tt.Click("試合"); err != nil {
		t.Fatalf("click 試合 tab: %v", err)
	}
	tt.Frame()
	if h.app.rep == nil || h.app.rep.id != pickerTestLotus || h.app.workspace.activeDoc != 0 {
		t.Fatalf("after clicking 試合: rep=%s activeDoc=%d, want the match at 0", boardSessionID(h.app.rep), h.app.workspace.activeDoc)
	}
	if doc := readNativeState(t, h.paths); doc.Screen != "replay" || doc.LastReplayID != pickerTestLotus {
		t.Fatalf("state after switching to the match = screen %q / last replay %q, want replay / %q",
			doc.Screen, doc.LastReplayID, pickerTestLotus)
	}
	restartedMatch := New(h.paths)
	restartedMatch.runBackground = func(fn func()) { fn() }
	restartedMatch.RestoreLastReplay()
	if restartedMatch.rep == nil || restartedMatch.rep.id != pickerTestLotus || restartedMatch.rep.stratBoard != nil {
		t.Fatalf("restart with the match last active reopened %s, want the match %q",
			boardSessionID(restartedMatch.rep), pickerTestLotus)
	}

	// Back to the board tab: the board becomes the document to restore.
	if err := tt.Click("1 切替ボード"); err != nil {
		t.Fatalf("click the board tab: %v", err)
	}
	tt.Frame()
	if h.app.rep == nil || h.app.rep.stratBoard == nil || h.app.rep.stratBoard.ID != board.ID || h.app.workspace.activeDoc != 1 {
		t.Fatalf("after clicking the board tab: rep=%s activeDoc=%d, want the board at 1", boardSessionID(h.app.rep), h.app.workspace.activeDoc)
	}
	if doc := readNativeState(t, h.paths); doc.Screen != "replay" || doc.LastReplayID != board.ID {
		t.Fatalf("state after switching to the board = screen %q / last replay %q, want replay / %q",
			doc.Screen, doc.LastReplayID, board.ID)
	}
	restartedBoard := New(h.paths)
	restartedBoard.runBackground = func(fn func()) { fn() }
	restartedBoard.RestoreLastReplay()
	if restartedBoard.rep == nil || restartedBoard.rep.stratBoard == nil || restartedBoard.rep.stratBoard.ID != board.ID {
		t.Fatalf("restart with the board tab last active reopened %s, want the board %q",
			boardSessionID(restartedBoard.rep), board.ID)
	}
}

// TestRestoreLastReplayIgnoresDeletedBoard keeps a stale state file harmless:
// when the board it names is no longer on disk, startup leaves the library
// showing instead of failing or inventing an empty board.
func TestRestoreLastReplayIgnoresDeletedBoard(t *testing.T) {
	h := newPickerHarness(t)
	writeBoardTestState(t, h.paths, "replay", "board-does-not-exist-123")
	a := New(h.paths)
	a.runBackground = func(fn func()) { fn() }
	a.RestoreLastReplay()
	if a.screen != screenLibrary || a.rep != nil {
		t.Fatalf("a stale board state opened %s on screen %v, want the library", boardSessionID(a.rep), a.screen)
	}
	if a.errMsg != "" {
		t.Errorf("a stale board state left an error message: %q", a.errMsg)
	}
}

// TestBootRestoresSavedBoard drives the desktop boot gate's restore with a
// window attached (the interactive path a real launch takes): the last screen
// was a saved board, so it must open after the boot turns ready.
func TestBootRestoresSavedBoard(t *testing.T) {
	h := newPickerHarness(t)
	board, err := h.app.CreateAndOpenStratBoard("ブート復元", "ascent", tactical.SideAttack)
	if err != nil {
		t.Fatalf("CreateAndOpenStratBoard: %v", err)
	}
	doc := readNativeState(t, h.paths)
	if doc.LastReplayID != board.ID {
		t.Fatalf("native_state.json last replay = %q, want the board %q", doc.LastReplayID, board.ID)
	}

	a := New(h.paths)
	a.runBackground = func(fn func()) { fn() }
	a.interactive = true // a window is attached by the time the boot load lands
	a.prepareBoot(bootRequest{restore: true})
	tt := ui.NewTester(a.View, 1200, 800)
	runBootFrames(tt)
	if a.rep == nil || a.rep.stratBoard == nil || a.rep.stratBoard.ID != board.ID {
		t.Fatalf("the boot restore opened %s, want the saved board %q", boardSessionID(a.rep), board.ID)
	}
	if a.screen != screenReplay {
		t.Errorf("screen after the boot restore = %v, want replay", a.screen)
	}
	if a.opening.active {
		t.Error("the boot-restored board left the loading overlay up")
	}
	if !tt.HasText("ブート復元") {
		t.Errorf("the boot-restored board is not drawn; texts: %q", tt.Texts())
	}
}

// TestDeleteStandaloneBoardClosesWorkspaceAndReturnsToLibrary covers an open
// board with no match beside it: deleting it from the manager closes its tab,
// returns to the library, and the deleted board never reappears from a later
// workspace reset or a restart.
func TestDeleteStandaloneBoardClosesWorkspaceAndReturnsToLibrary(t *testing.T) {
	h := newPickerHarness(t)
	a := h.app
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Frame()
	board, err := a.CreateAndOpenStratBoard("消すボード", "ascent", tactical.SideAttack)
	if err != nil {
		t.Fatalf("CreateAndOpenStratBoard: %v", err)
	}
	tt.Frame()
	if a.rep == nil || a.rep.stratBoard == nil || a.rep.stratBoard.ID != board.ID {
		t.Fatalf("the board did not open: %s", boardSessionID(a.rep))
	}

	openBoardManager(t, tt)
	deleteBoardViaManager(t, tt, "消すボード")

	if _, err := a.stratBoardStore().Load(board.ID); err == nil {
		t.Fatalf("deleted board %q is still on disk", board.ID)
	}
	if a.rep != nil {
		t.Errorf("the deleted open board is still the active document: id=%q", a.rep.id)
	}
	if a.screen != screenLibrary {
		t.Errorf("screen after deleting the only open board = %v, want the library", a.screen)
	}
	if len(a.workspace.boards) != 0 || a.workspace.match != nil || a.workspace.active {
		t.Errorf("the deleted board is still in the workspace: match=%v boards=%d active=%v",
			a.workspace.match, len(a.workspace.boards), a.workspace.active)
	}
	if a.stratPicker.open && len(a.stratPicker.boards) != 0 {
		t.Errorf("the board manager still lists %d boards after deleting the only one", len(a.stratPicker.boards))
	}
	doc := readNativeState(t, h.paths)
	if doc.LastReplayID == board.ID {
		t.Errorf("native_state.json still names the deleted board id: %+v", doc)
	}
	if doc.Screen != "library" {
		t.Errorf("native_state.json screen after deleting the open board = %q, want library", doc.Screen)
	}

	// Leaving the workspace (or any later workspace reset) must not save the
	// detached board back to disk.
	a.resetWorkspace()
	if _, err := a.stratBoardStore().Load(board.ID); err == nil {
		t.Fatalf("a workspace reset after the delete wrote the deleted board %q back to disk", board.ID)
	}

	// A restart must not reopen the deleted board.
	restarted := New(h.paths)
	restarted.runBackground = func(fn func()) { fn() }
	restarted.RestoreLastReplay()
	if restarted.rep != nil || restarted.screen != screenLibrary {
		t.Fatalf("a restart after deleting the open board reopened %s on screen %v, want the library",
			boardSessionID(restarted.rep), restarted.screen)
	}
}

// TestDeleteBoardCancelKeepsOpenBoard pins the confirmation: arming 削除 on an
// open board warns that its tab will close and that it cannot be undone, and
// 取消 backs out with the tab, the document, and the saved file untouched.
func TestDeleteBoardCancelKeepsOpenBoard(t *testing.T) {
	h := newPickerHarness(t)
	a := h.app
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Frame()
	board, err := a.CreateAndOpenStratBoard("残すボード", "ascent", tactical.SideAttack)
	if err != nil {
		t.Fatalf("CreateAndOpenStratBoard: %v", err)
	}
	tt.Frame()
	openBoardManager(t, tt)
	if err := tt.Click("戦術ボードを削除: 残すボード"); err != nil {
		t.Fatalf("click 削除: %v", err)
	}
	tt.Frame()
	if !tt.HasText("開いているタブも閉じます") || !tt.HasText("元に戻せません") {
		t.Errorf("the confirmation for an open board does not warn that its tab closes irreversibly; texts: %q", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click 取消: %v", err)
	}
	tt.Frame()
	if a.rep == nil || a.rep.stratBoard == nil || a.rep.stratBoard.ID != board.ID {
		t.Errorf("取消 left the open board = %s, want it still open", boardSessionID(a.rep))
	}
	if boardWithID(a, board.ID) == nil || len(a.workspace.boards) != 1 {
		t.Errorf("取消 dropped the board tab: boards=%v", boardIDs(a))
	}
	if _, err := a.stratBoardStore().Load(board.ID); err != nil {
		t.Errorf("取消 deleted the saved board: %v", err)
	}
	if _, ok := tt.Access("戦術ボードを削除: 残すボード"); !ok {
		t.Errorf("取消 did not return the row to its unarmed state; delete button missing")
	}
}

// TestDeleteActiveWorkspaceBoardClosesTabAndFallsBackToNeighbour deletes the
// active board from a [match, A, B] workspace while B is on screen: the tab
// disappears, the document to its left (A) becomes active, the match stays
// loaded, and the deleted board is not saved back later.
func TestDeleteActiveWorkspaceBoardClosesTabAndFallsBackToNeighbour(t *testing.T) {
	h, tt := newBoardTestApp(t)
	a := h.app
	boardA, err := a.CreateAndOpenStratBoard("ボードA", "ascent", tactical.SideAttack)
	if err != nil {
		t.Fatalf("create board A: %v", err)
	}
	tt.Frame()
	boardB, err := a.CreateAndOpenStratBoard("ボードB", "ascent", tactical.SideAttack)
	if err != nil {
		t.Fatalf("create board B: %v", err)
	}
	tt.Frame()
	match := a.workspace.match
	if match == nil || len(a.workspace.boards) != 2 || a.rep == nil || a.rep.stratBoard == nil || a.rep.stratBoard.ID != boardB.ID {
		t.Fatalf("workspace before delete: match=%v boards=%v rep=%s", match != nil, boardIDs(a), boardSessionID(a.rep))
	}
	if a.workspace.activeDoc != 2 {
		t.Fatalf("activeDoc before delete = %d, want 2 (board B)", a.workspace.activeDoc)
	}

	openBoardManager(t, tt)
	deleteBoardViaManager(t, tt, "ボードB")

	if _, err := a.stratBoardStore().Load(boardB.ID); err == nil {
		t.Fatalf("deleted board B %q is still on disk", boardB.ID)
	}
	if _, err := a.stratBoardStore().Load(boardA.ID); err != nil {
		t.Fatalf("deleting board B also removed board A: %v", err)
	}
	if boardWithID(a, boardB.ID) != nil {
		t.Error("deleted board B is still in workspace.boards")
	}
	if len(a.workspace.boards) != 1 || a.workspace.boards[0] == nil || a.workspace.boards[0].stratBoard == nil ||
		a.workspace.boards[0].stratBoard.ID != boardA.ID {
		t.Fatalf("workspace boards after deleting B = %v, want only A", boardIDs(a))
	}
	if a.workspace.match != match {
		t.Error("deleting board B dropped or replaced the match document")
	}
	if a.rep == nil || a.rep.stratBoard == nil || a.rep.stratBoard.ID != boardA.ID {
		t.Fatalf("fallback document after deleting B = %s, want board A", boardSessionID(a.rep))
	}
	if a.workspace.activeDoc != 1 {
		t.Errorf("activeDoc after deleting B = %d, want 1 (board A)", a.workspace.activeDoc)
	}
	if a.screen != screenReplay {
		t.Errorf("screen after deleting B = %v, want replay (the workspace)", a.screen)
	}
	if doc := readNativeState(t, h.paths); doc.LastReplayID != boardA.ID || doc.Screen != "replay" {
		t.Errorf("native_state.json after deleting B = screen %q / last replay %q, want replay / A %q",
			doc.Screen, doc.LastReplayID, boardA.ID)
	}

	// Clearing the workspace afterwards saves the surviving board, never B.
	a.resetWorkspace()
	if _, err := a.stratBoardStore().Load(boardB.ID); err == nil {
		t.Fatalf("a workspace reset after the delete wrote board B %q back to disk", boardB.ID)
	}
	if _, err := a.stratBoardStore().Load(boardA.ID); err != nil {
		t.Fatalf("a workspace reset lost the surviving board A: %v", err)
	}
}

// TestDeleteOnlyLinkedBoardFallsBackToMatch is the [match, A] workspace with A
// active: deleting A leaves the match on screen, so the user stays in the
// workspace instead of being dropped into a tabless replay or the library.
func TestDeleteOnlyLinkedBoardFallsBackToMatch(t *testing.T) {
	h, tt := newBoardTestApp(t)
	a := h.app
	board, err := a.CreateAndOpenStratBoard("唯一のボード", "ascent", tactical.SideAttack)
	if err != nil {
		t.Fatalf("create board: %v", err)
	}
	tt.Frame()
	match := a.workspace.match
	if match == nil {
		t.Fatal("opening a board beside the match dropped the match document")
	}

	openBoardManager(t, tt)
	deleteBoardViaManager(t, tt, "唯一のボード")

	if _, err := a.stratBoardStore().Load(board.ID); err == nil {
		t.Fatalf("deleted board %q is still on disk", board.ID)
	}
	if a.rep != match {
		t.Fatalf("fallback document after deleting the only board = %s, want the match %q",
			boardSessionID(a.rep), match.id)
	}
	if a.workspace.match != match || len(a.workspace.boards) != 0 || a.workspace.activeDoc != 0 {
		t.Errorf("workspace after deleting the only board: match kept=%v boards=%d activeDoc=%d, want kept/0/0",
			a.workspace.match == match, len(a.workspace.boards), a.workspace.activeDoc)
	}
	if a.screen != screenReplay {
		t.Errorf("screen after falling back to the match = %v, want replay", a.screen)
	}
	if doc := readNativeState(t, h.paths); doc.LastReplayID != pickerTestLotus || doc.Screen != "replay" {
		t.Errorf("native_state.json after fallback to the match = screen %q / last replay %q, want replay / %q",
			doc.Screen, doc.LastReplayID, pickerTestLotus)
	}

	a.resetWorkspace()
	if _, err := a.stratBoardStore().Load(board.ID); err == nil {
		t.Fatalf("a workspace reset after the delete wrote the deleted board %q back to disk", board.ID)
	}
}

// TestDeleteInactiveWorkspaceBoardKeepsActiveDocument deletes a background
// board tab from [match, A, B] while another document is active: only that
// tab closes and the active document (and its index) stays put.
func TestDeleteInactiveWorkspaceBoardKeepsActiveDocument(t *testing.T) {
	t.Run("tab before the active board", func(t *testing.T) {
		h, tt := newBoardTestApp(t)
		a := h.app
		boardA, err := a.CreateAndOpenStratBoard("ボードA", "ascent", tactical.SideAttack)
		if err != nil {
			t.Fatalf("create board A: %v", err)
		}
		tt.Frame()
		boardB, err := a.CreateAndOpenStratBoard("ボードB", "ascent", tactical.SideAttack)
		if err != nil {
			t.Fatalf("create board B: %v", err)
		}
		tt.Frame()
		activeBefore := a.rep
		if activeBefore == nil || activeBefore.stratBoard == nil || activeBefore.stratBoard.ID != boardB.ID {
			t.Fatalf("active board before delete = %s, want B", boardSessionID(a.rep))
		}

		openBoardManager(t, tt)
		deleteBoardViaManager(t, tt, "ボードA")

		if _, err := a.stratBoardStore().Load(boardA.ID); err == nil {
			t.Fatalf("deleted board A %q is still on disk", boardA.ID)
		}
		if a.rep != activeBefore {
			t.Fatalf("deleting background board A changed the active document: %s", boardSessionID(a.rep))
		}
		if len(a.workspace.boards) != 1 || a.workspace.boards[0] != boardWithID(a, boardB.ID) {
			t.Fatalf("workspace boards after deleting A = %v, want only B", boardIDs(a))
		}
		if a.workspace.activeDoc != 1 {
			t.Errorf("activeDoc after deleting the tab before B = %d, want 1", a.workspace.activeDoc)
		}
		if a.workspace.match == nil || a.screen != screenReplay {
			t.Errorf("deleting background board A disturbed the workspace: match=%v screen=%v", a.workspace.match, a.screen)
		}
		if doc := readNativeState(t, h.paths); doc.LastReplayID != boardB.ID {
			t.Errorf("native_state.json last replay = %q, want the still-active B %q", doc.LastReplayID, boardB.ID)
		}
		a.resetWorkspace()
		if _, err := a.stratBoardStore().Load(boardA.ID); err == nil {
			t.Fatalf("a workspace reset after the delete wrote deleted board A %q back to disk", boardA.ID)
		}
	})

	t.Run("tab after the active board", func(t *testing.T) {
		h, tt := newBoardTestApp(t)
		a := h.app
		boardA, err := a.CreateAndOpenStratBoard("ボードA", "ascent", tactical.SideAttack)
		if err != nil {
			t.Fatalf("create board A: %v", err)
		}
		tt.Frame()
		boardB, err := a.CreateAndOpenStratBoard("ボードB", "ascent", tactical.SideAttack)
		if err != nil {
			t.Fatalf("create board B: %v", err)
		}
		tt.Frame()
		// Make A active, leaving B as the background tab to the right.
		if err := tt.Click("1 ボードA"); err != nil {
			t.Fatalf("click board A tab: %v", err)
		}
		tt.Frame()
		if a.rep == nil || a.rep.stratBoard == nil || a.rep.stratBoard.ID != boardA.ID {
			t.Fatalf("active board after clicking A = %s, want A", boardSessionID(a.rep))
		}

		openBoardManager(t, tt)
		deleteBoardViaManager(t, tt, "ボードB")

		if _, err := a.stratBoardStore().Load(boardB.ID); err == nil {
			t.Fatalf("deleted board B %q is still on disk", boardB.ID)
		}
		if a.rep == nil || a.rep.stratBoard == nil || a.rep.stratBoard.ID != boardA.ID {
			t.Fatalf("deleting background board B changed the active document: %s", boardSessionID(a.rep))
		}
		if len(a.workspace.boards) != 1 || a.workspace.boards[0] == nil || a.workspace.boards[0].stratBoard == nil ||
			a.workspace.boards[0].stratBoard.ID != boardA.ID {
			t.Fatalf("workspace boards after deleting B = %v, want only A", boardIDs(a))
		}
		if a.workspace.activeDoc != 1 {
			t.Errorf("activeDoc after deleting the tab after A = %d, want 1", a.workspace.activeDoc)
		}
		if a.workspace.match == nil {
			t.Error("deleting background board B dropped the match document")
		}
		if doc := readNativeState(t, h.paths); doc.LastReplayID != boardA.ID {
			t.Errorf("native_state.json last replay = %q, want the still-active A %q", doc.LastReplayID, boardA.ID)
		}
	})
}

// TestDeleteClosedBoardFromLibraryKeepsOpenDoc checks the other half of the
// manager: deleting a saved board that is not open removes only its file, and
// the document that is open (the match) is untouched.
func TestDeleteClosedBoardFromLibraryKeepsOpenDoc(t *testing.T) {
	h := newPickerHarness(t)
	a := h.app
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Frame()
	saved, err := a.CreateAndOpenStratBoard("閉じたボード", "ascent", tactical.SideAttack)
	if err != nil {
		t.Fatalf("create board: %v", err)
	}
	tt.Frame()
	// Close the board back to the library: it stays saved, but is not open.
	clickLabel(t, tt, "ライブラリに戻る")
	tt.Frame()
	if a.rep != nil || a.screen != screenLibrary {
		t.Fatalf("closing the board left rep=%s screen=%v, want the library", boardSessionID(a.rep), a.screen)
	}
	if _, err := a.stratBoardStore().Load(saved.ID); err != nil {
		t.Fatalf("closing the board deleted its file: %v", err)
	}

	// Reopen the manager from the library and delete the closed board.
	if err := tt.Click("戦術ボード"); err != nil {
		t.Fatalf("click 戦術ボード from the library: %v", err)
	}
	tt.Frame()
	if !a.stratPicker.open {
		t.Fatal("the board manager did not open from the library")
	}
	deleteBoardViaManager(t, tt, "閉じたボード")
	if _, err := a.stratBoardStore().Load(saved.ID); err == nil {
		t.Fatalf("deleted closed board %q is still on disk", saved.ID)
	}
	if a.rep != nil || a.screen != screenLibrary {
		t.Errorf("deleting a closed board disturbed the library: rep=%s screen=%v", boardSessionID(a.rep), a.screen)
	}
	if a.stratPicker.err != "" {
		t.Errorf("deleting a closed board reported an error: %q", a.stratPicker.err)
	}
}

// TestOpenSavedBoardFromMatchWorkspaceKeepsVODLink checks the open path from
// the manager: a saved board opened while the match workspace is showing joins
// it as a tab beside the match (its VOD stays attached) instead of replacing
// the match or opening without a way back to it.
func TestOpenSavedBoardFromMatchWorkspaceKeepsVODLink(t *testing.T) {
	h, tt := newBoardTestApp(t)
	a := h.app
	// Give the match a VOD source so the workspace has a real VOD pane, the
	// state a user watching a VOD while building boards is in.
	dummy := filepath.Join(t.TempDir(), "proxy.mp4")
	if err := os.WriteFile(dummy, []byte("not a video"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.rep.bundle.SourceVODProxyFile = dummy
	a.beginWorkspaceForMatch(a.rep)
	tt.Frame()
	if !workspaceHasVOD(a.workspace.match) {
		t.Fatal("the test match has no VOD attached")
	}

	// Seed a saved board and make it the first board tab via the manager.
	if _, err := a.CreateAndOpenStratBoard("既存作戦", "ascent", tactical.SideAttack); err != nil {
		t.Fatalf("create board: %v", err)
	}
	tt.Frame()
	first := a.rep
	// Save another board directly, then open it from the manager while the
	// match workspace is showing.
	other := tactical.NewStratBoard("保存済み作戦", "ascent", "Ascent", tactical.SideAttack)
	other.Steps[0].Tokens = append(other.Steps[0].Tokens, tactical.BoardToken{
		ID: "tok-saved", Kind: tactical.TokenAgent, Team: "attack", X: 100, Y: 200,
	})
	if err := a.stratBoardStore().Save(other); err != nil {
		t.Fatalf("save second board: %v", err)
	}
	// Open the manager from the active board, then open the saved board.
	openBoardManager(t, tt)
	if err := tt.Click("戦術ボードを開く: 保存済み作戦"); err != nil {
		t.Fatalf("open saved board from manager: %v", err)
	}
	tt.Frame()
	if a.rep == nil || a.rep.stratBoard == nil || a.rep.stratBoard.ID != other.ID {
		t.Fatalf("opened document = %s, want the saved board %q", boardSessionID(a.rep), other.ID)
	}
	if a.workspace.match == nil || a.workspace.match.bundle == nil || !workspaceHasVOD(a.workspace.match) {
		t.Fatal("opening the saved board dropped the match/VOD workspace")
	}
	if boardWithID(a, first.stratBoard.ID) == nil {
		t.Error("opening the saved board dropped the other open board tab")
	}
	if len(a.workspace.boards) != 2 || a.workspace.activeDoc != 2 {
		t.Errorf("workspace after opening the saved board: boards=%d activeDoc=%d, want 2/2",
			len(a.workspace.boards), a.workspace.activeDoc)
	}
	if a.rep.stratBoard.Title != "保存済み作戦" || len(a.rep.stratBoard.Steps[0].Tokens) != 1 {
		t.Errorf("opened saved board content mismatch: title=%q tokens=%d",
			a.rep.stratBoard.Title, len(a.rep.stratBoard.Steps[0].Tokens))
	}
	if doc := readNativeState(t, h.paths); doc.LastReplayID != other.ID {
		t.Errorf("native_state.json last replay = %q, want the opened saved board %q", doc.LastReplayID, other.ID)
	}
	// The tab bar names the board and the match stays reachable.
	for _, want := range []string{"試合", "1 既存作戦", "2 保存済み作戦"} {
		if !tt.HasText(want) {
			t.Errorf("workspace tab bar does not show %q; texts: %q", want, tt.Texts())
		}
	}
}
