package nativeui

import (
	"fmt"
	"strings"

	"github.com/sitne/vlreplay/internal/tactical"
)

// createBoardFromVODRound turns the round under the VOD playhead into a
// multi-step StratBoard and opens it in the board editor. The VOD preview's
// button calls this so a coach watching a round never has to leave the VOD
// view to look for a separate board-creation screen.
func (a *App) createBoardFromVODRound(p *replaySession) error {
	if p == nil || p.bundle == nil {
		return fmt.Errorf("再生中の VOD リプレイがありません")
	}
	round := p.bundle.RoundAt(float64(p.tMs))
	if round == nil {
		return fmt.Errorf("現在位置に対応するラウンドがありません")
	}
	mapName := strings.TrimSpace(p.mapName)
	if mapName == "" {
		mapName = "VOD"
	}
	draft, err := tactical.BuildStratBoardFromReplay(p.bundle, round.RoundNumber, tactical.ReplayBoardOptions{
		Title:         fmt.Sprintf("%s R%d (VOD)", mapName, round.RoundNumber+1),
		Side:          tactical.SideBoth,
		IncludeTrails: true,
		MapKey:        p.bundle.MapURL,
		MapName:       p.mapName,
	})
	if err != nil {
		return err
	}
	if err := a.stratBoardStore().Save(draft.Board); err != nil {
		return err
	}
	// Keep the match session beside the board: the VOD pane and the Board tab
	// are documents in one workspace, so creating a board never closes the VOD.
	a.ensureWorkspaceMatch(p)
	a.openBoardDocument(draft.Board, true)
	if a.rep != nil {
		a.recordReplayOpened(a.rep.id)
	}
	return nil
}
