package rounds

import "testing"

// BenchmarkSegments measures one full estimation over a synthetic 24-round
// stream sampled at 2 FPS: two seconds of buy phase, four seconds of live
// countdown and the score increase per round.
func BenchmarkSegments(b *testing.B) {
	var (
		observations []Observation
		tMs          int64
	)
	atk, def := 0, 0
	for round := 0; round < 24; round++ {
		winner := WinnerAtk
		if round%2 == 1 {
			winner = WinnerDef
		}
		observations = addRound(observations, &tMs, atk, def, winner)
		if winner == WinnerAtk {
			atk++
		} else {
			def++
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rounds, err := Estimate(observations, Options{})
		if err != nil {
			b.Fatal(err)
		}
		if len(rounds) != 24 {
			b.Fatalf("got %d rounds, want 24", len(rounds))
		}
	}
}
