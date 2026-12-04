package replay

import (
	"errors"
	"testing"
)

// TestLoadVLRRSortsAbilityTracks pins the sort the frame state needs: abilityPose
// binary-searches a track, so an out-of-order payload used to sample the wrong
// segment with no error.
func TestLoadVLRRSortsAbilityTracks(t *testing.T) {
	raw := []byte(`{"version":7,"mapUrl":"/Game/Maps/Jam/Jam","durationMs":60000,` +
		`"players":[{"slot":0,"agentName":"Omen"}],` +
		`"rounds":[{"index":0,"roundNumber":0,"resetMs":0,"startMs":0,"buyEndMs":10000,"endMs":60000}],` +
		`"abilities":[{"id":"a","round":0,"tracks":[` +
		`{"t":5000,"x":2,"y":2,"z":0},{"t":1000,"x":1,"y":1,"z":0},{"t":3000,"x":1.5,"y":1.5,"z":0}],` +
		`"wallPoints":[{"t":4000,"x":4,"y":4,"z":0},{"t":2000,"x":2,"y":2,"z":0}]}]}`)
	b, err := LoadVLRR(raw)
	if err != nil {
		t.Fatalf("LoadVLRR: %v", err)
	}
	if len(b.Abilities) != 1 {
		t.Fatalf("abilities = %d, want 1", len(b.Abilities))
	}
	trackTimes := make([]int64, len(b.Abilities[0].Tracks))
	for i, p := range b.Abilities[0].Tracks {
		trackTimes[i] = p.T
	}
	if want := []int64{1000, 3000, 5000}; !equalTimes(trackTimes, want) {
		t.Errorf("track times = %v, want %v", trackTimes, want)
	}
	wallTimes := make([]int64, len(b.Abilities[0].WallPoints))
	for i, p := range b.Abilities[0].WallPoints {
		wallTimes[i] = p.T
	}
	if want := []int64{2000, 4000}; !equalTimes(wallTimes, want) {
		t.Errorf("wall times = %v, want %v", wallTimes, want)
	}
}

// TestLoadVLRRRejectsUnorderedRounds pins the other half: the frame state finds
// the round with a binary search, so a bundle whose rounds are not in time order
// used to play the wrong round silently.
func TestLoadVLRRRejectsUnorderedRounds(t *testing.T) {
	raw := []byte(`{"version":7,"mapUrl":"/Game/Maps/Jam/Jam","durationMs":60000,` +
		`"players":[{"slot":0}],"rounds":[` +
		`{"index":0,"roundNumber":0,"resetMs":50000,"startMs":50000,"buyEndMs":51000,"endMs":60000},` +
		`{"index":1,"roundNumber":1,"resetMs":0,"startMs":0,"buyEndMs":1000,"endMs":9000}]}`)
	if _, err := LoadVLRR(raw); !errors.Is(err, ErrInvalidReplay) {
		t.Fatalf("LoadVLRR(unordered rounds) = %v, want ErrInvalidReplay", err)
	}
}

func equalTimes(got, want []int64) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
