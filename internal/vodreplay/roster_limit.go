package vodreplay

import (
	"fmt"

	"github.com/sitne/vlreplay/internal/replay"
)

// bundleRosterPlayers is the number of player slots replay's state arrays
// address. A movement binary can carry more, but the viewer draws a bundle
// against these ten slots, so writing a larger roster would trade a loud build
// error for a silently incomplete replay.
const bundleRosterPlayers = replay.RosterSize

// checkBundleRoster refuses a roster the bundle cannot address.
func checkBundleRoster(players []replay.Player) error {
	if len(players) > bundleRosterPlayers {
		return fmt.Errorf("%w: %d tracked players, the bundle holds %d",
			ErrTooManyPlayers, len(players), bundleRosterPlayers)
	}
	for i := range players {
		if slot := players[i].Slot; slot < 0 || slot >= bundleRosterPlayers {
			return fmt.Errorf("%w: player %d (%s) has slot %d outside 0..%d",
				ErrTooManyPlayers, i, players[i].Subject, slot, bundleRosterPlayers-1)
		}
	}
	return nil
}
