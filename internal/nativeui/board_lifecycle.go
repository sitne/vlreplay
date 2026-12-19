package nativeui

// Saved-board lifecycle: reopening the board a session left on screen, and
// deleting a board from the board manager without leaving its document behind.
//
// Boards are stored in their own BoardStore (stratboards/*.json) and are opened
// as workspace documents. That makes them separate from the replay library in
// two places the app has to honour: restart state names a board by its ID just
// as it names a replay, and a board can be open in the workspace while it is
// deleted from the manager.

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/tactical"
)

// savedStratBoard loads id from the board store when it names a saved board,
// and returns nil otherwise. A replay with the same id wins: replays are the
// primary document kind, and board IDs are generated with a board- prefix.
func (a *App) savedStratBoard(id string) *tactical.StratBoard {
	id = strings.TrimSpace(id)
	if id == "" || a.summary(id) != nil {
		return nil
	}
	board, err := a.stratBoardStore().Load(id)
	if err != nil {
		return nil
	}
	return board
}

// openSavedStratBoard opens id when it names a saved board, reporting whether
// it did. Open and openReplayAsync try it before the replay loader, so a board
// ID opens the board document without the loading overlay or an async replay
// load. A missing or unreadable board leaves id to the replay-open path, which
// reports that failure; restore callers check existence first.
func (a *App) openSavedStratBoard(id string) bool {
	board := a.savedStratBoard(id)
	if board == nil {
		return false
	}
	a.cancelOpening()
	a.OpenStratBoard(board)
	return true
}

// recordActiveDocument persists the document currently on screen when it
// differs from the one native_state.json already names. Opening a replay and a
// board records itself directly; this catches the other switch — moving
// between workspace tabs — so a restart returns to the tab the user was on.
func (a *App) recordActiveDocument() {
	if a.screen != screenReplay || a.rep == nil {
		return
	}
	if a.lastScreen == screenReplay && a.lastReplayID == a.rep.id {
		return
	}
	a.recordReplayOpened(a.rep.id)
}

// stratBoardOpenInWorkspace reports whether the saved board id is currently a
// document in the workspace, so the board manager can tell the user that
// deleting it also closes its tab.
func (a *App) stratBoardOpenInWorkspace(id string) bool {
	for _, b := range a.workspace.boards {
		if b != nil && b.stratBoard != nil && b.stratBoard.ID == id {
			return true
		}
	}
	return false
}

// deleteStratBoard removes the saved board id and closes it wherever it is
// open in the workspace. Deleting the document on screen selects the document
// to its left (the match when the board was the first tab), or returns to the
// library when nothing is left; a background tab is simply dropped. The tab is
// detached before any fallback selection or save runs, so neither a pending
// save nor a later workspace reset can write the deleted board back to disk.
func (a *App) deleteStratBoard(c *ui.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("戦術ボード ID が空です")
	}
	// Find the open document before touching disk so a failed delete never
	// leaves the workspace half-detached.
	openIdx := -1
	for i, b := range a.workspace.boards {
		if b != nil && b.stratBoard != nil && b.stratBoard.ID == id {
			openIdx = i
			break
		}
	}
	if err := a.stratBoardStore().Delete(id); err != nil {
		return err
	}
	// The state file must not keep naming a board that no longer exists. If
	// the user is on the library, persist that immediately; if a workspace is
	// still showing another document, the next frame's recordActiveDocument
	// fills in that document's ID.
	if a.lastReplayID == id {
		a.lastReplayID = ""
		if a.screen == screenLibrary {
			a.recordReplayClosed()
		}
	}
	if openIdx < 0 {
		return nil
	}

	ws := &a.workspace
	deleted := ws.boards[openIdx]
	offset := 0
	if ws.match != nil {
		offset = 1
	}
	oldDoc := openIdx + offset
	copy(ws.boards[openIdx:], ws.boards[openIdx+1:])
	ws.boards[len(ws.boards)-1] = nil
	ws.boards = ws.boards[:len(ws.boards)-1]

	if a.rep != deleted {
		// A background tab: the active document stays; its index only moves
		// when the removed tab sat before it.
		if oldDoc < ws.activeDoc {
			ws.activeDoc--
		}
		return nil
	}

	// The active board is gone. Pick the document to its left when one is
	// left; with nothing left, close the workspace back to the library.
	docs := ws.documents()
	if len(docs) == 0 {
		a.closeVODPreview()
		a.resetWorkspace()
		a.rep = nil
		a.screen = screenLibrary
		a.player.open = false
		a.annotPresets.reset()
		a.recordReplayClosed()
		if c != nil {
			c.Invalidate()
		}
		return nil
	}
	next := oldDoc - 1
	if next < 0 {
		next = 0
	}
	if next >= len(docs) {
		next = len(docs) - 1
	}
	// Clear the active session first: the selection saves the outgoing
	// document, and the outgoing document has just been deleted.
	a.rep = nil
	a.selectWorkspaceDoc(c, next)
	if a.rep != nil {
		// Persist the fallback now rather than waiting for the next frame's
		// recordActiveDocument: the deleted board must not remain the ID a
		// restart would try to restore.
		a.recordReplayOpened(a.rep.id)
	}
	return nil
}
